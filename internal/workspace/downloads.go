package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type savedDownload struct {
	SessionID string          `json:"sessionId"`
	Download  domain.Download `json:"download"`
}

func (w *Workspace) downloadCommandData(ctx context.Context, id string) (domain.CommandData, error) {
	downloads, err := w.sessionDownloads(ctx, id)
	if err != nil {
		return domain.CommandData{}, err
	}
	data := domain.CommandData{Downloads: downloads}
	s, err := w.session(id)
	if err != nil {
		return data, err
	}
	if s.Status == "running" {
		if runtime, ok := w.runtime.(interface {
			DialogHistory(context.Context, string) ([]domain.DialogEvent, error)
		}); ok {
			history, historyErr := runtime.DialogHistory(ctx, id)
			if historyErr == nil {
				data.DialogHistory = history
			}
		}
	}
	return data, err
}

func (w *Workspace) registerDownload(sid, profileID string, d domain.Download, source domain.RuntimeArtifact) error {
	w.downloadMu.Lock()
	defer w.downloadMu.Unlock()
	var artifact *domain.Artifact
	if d.Status == "completed" {
		expected := filepath.Join(w.dataDir, "artifacts", d.ArtifactID)
		info, err := os.Lstat(source.Path)
		if err != nil || !info.Mode().IsRegular() || filepath.Clean(source.Path) != expected || d.ArtifactID != d.ID || info.Size() != d.Bytes || len(d.SHA256) != 64 {
			return fail("invalid_artifact", "The download failed private-file verification.", 500)
		}
		if err = os.Chmod(source.Path, 0600); err != nil {
			return err
		}
		artifact = &domain.Artifact{ID: d.ArtifactID, Name: d.SuggestedName, Kind: "download", ProfileID: new(profileID), Owner: &domain.ArtifactOwner{Kind: "session", ID: sid}, MIMEType: source.MIMEType, Bytes: d.Bytes, SHA256: d.SHA256, CreatedAt: now()}
	}
	err := w.store.Transaction(func(tx *store.Tx) error {
		if artifact != nil {
			if err := tx.Set("artifact", artifact.ID, artifact, nil); err != nil {
				return err
			}
			if err := tx.Set("artifact-path", artifact.ID, source.Path, nil); err != nil {
				return err
			}
		}
		if err := tx.Set("download-session", sid, sid, nil); err != nil {
			return err
		}
		return tx.Set("download:"+sid, d.ID, savedDownload{SessionID: sid, Download: d}, nil)
	})
	if err == nil {
		w.events.Publish("state", map[string]any{"sessionId": sid})
	}
	return err
}

func (w *Workspace) sessionDownloads(ctx context.Context, id string) ([]domain.Download, error) {
	s, err := w.session(id)
	if err != nil {
		return nil, err
	}
	var saved []savedDownload
	if err = w.pruneDownloadSession(id); err != nil {
		return nil, err
	}
	if err = w.store.List("download:"+id, &saved); err != nil {
		return nil, err
	}
	items := map[string]domain.Download{}
	for _, d := range saved {
		if d.SessionID == id {
			items[d.Download.ID] = d.Download
		}
	}
	if s.Status == "running" {
		live, err := w.runtime.Downloads(ctx, id)
		if err != nil {
			return nil, asError(err)
		}
		for _, d := range live {
			items[d.ID] = d
		}
	}
	result := []domain.Download{}
	for _, d := range items {
		result = append(result, d)
	}
	slices.SortFunc(result, func(a, b domain.Download) int { return strings.Compare(a.ID, b.ID) })
	return result, nil
}

func (w *Workspace) interruptSavedDownloads(id, reason string) error {
	var saved []savedDownload
	if err := w.store.List("download:"+id, &saved); err != nil {
		return err
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		for _, d := range saved {
			if d.SessionID == id && d.Download.Status == "in_progress" {
				d.Download.Status = "interrupted"
				d.Download.Reason = reason
				if err := tx.Set("download:"+id, d.Download.ID, d, nil); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (w *Workspace) recoverDownloads() error {
	var legacy []savedDownload
	if err := w.store.List("download", &legacy); err != nil {
		return err
	}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		for _, d := range legacy {
			if err := tx.Set("download:"+d.SessionID, d.Download.ID, d, nil); err != nil {
				return err
			}
			if err := tx.Set("download-session", d.SessionID, d.SessionID, nil); err != nil {
				return err
			}
			if err := tx.Remove("download", d.Download.ID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	sessions, err := w.sessions()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.Status != "running" {
			if err = w.interruptSavedDownloads(s.ID, "workspace_restarted"); err != nil {
				return err
			}
			if confirmedClean(s) || s.Status == "stopped" && !s.CleanupPending {
				if err = os.RemoveAll(filepath.Join(w.dataDir, "sessions", s.ID, "downloads")); err != nil {
					return err
				}
			}
		}
	}
	return w.pruneDownloadRecords()
}

func (w *Workspace) pruneDownloadRecords() error {
	var ids []string
	if err := w.store.List("download-session", &ids); err != nil {
		return err
	}
	for _, id := range ids {
		if err := w.pruneDownloadSession(id); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) pruneDownloadSession(id string) error {
	w.downloadMu.Lock()
	defer w.downloadMu.Unlock()
	var s domain.Session
	found, _, err := w.store.Session(id, &s)
	if err != nil {
		return err
	}
	var saved []savedDownload
	if err := w.store.List("download:"+id, &saved); err != nil {
		return err
	}
	remove := []string{}
	for _, d := range saved {
		keep := found
		if keep && d.Download.Status == "completed" {
			var artifact domain.Artifact
			keep, err = w.store.Get("artifact", d.Download.ArtifactID, &artifact)
			if err != nil {
				return err
			}
		}
		if !keep {
			remove = append(remove, d.Download.ID)
		}
	}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		for _, did := range remove {
			if err := tx.Remove("download:"+id, did); err != nil {
				return err
			}
		}
		if len(remove) == len(saved) {
			return tx.Remove("download-session", id)
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}
