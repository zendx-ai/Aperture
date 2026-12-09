package workspace

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type limitedExport struct {
	writer io.Writer
	bytes  int64
	limit  int64
	ctx    context.Context
}

func (w *limitedExport) Write(p []byte) (int, error) {
	if e := w.ctx.Err(); e != nil {
		return 0, e
	}
	if int64(len(p))+w.bytes > w.limit {
		return 0, fail("output_limit", "Formatted export exceeds its output budget; saved rows remain available.", 409)
	}
	n, e := w.writer.Write(p)
	w.bytes += int64(n)
	return n, e
}
func (w *Workspace) exportRun(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	w.authorityScheduling.atAdmission(c)
	w.runMu.Lock()
	r, public, snapshot, cached, e := w.exportSnapshotLocked(ctx, c, p)
	w.runMu.Unlock()
	if e != nil || cached != nil {
		if cached != nil {
			return *cached, e
		}
		return d, e
	}
	cacheKey := runExportKey(r, c.Format)
	mime := ""
	artifact, e := w.stageArtifact(ctx, r.Config.Limits.MaxBytes+(1<<20), func(out io.Writer) error {
		w.authorityScheduling.atExportStage()
		encoder, contentType, e := newRecordEncoder(c.Format, out, r, public)
		if e != nil {
			return e
		}
		mime = contentType
		if e = encoder.Begin(); e != nil {
			return e
		}
		after := int64(0)
		// Zero is an explicitly empty snapshot here; RunRecords interprets it
		// as a request for a fresh watermark and must not be called for it.
		for snapshot > 0 {
			rows, last, _, _, e := w.store.RunRecords(r.ID, after, snapshot, 500)
			if e != nil {
				return e
			}
			for _, row := range rows {
				if e := encoder.Record(row); e != nil {
					return e
				}
			}
			after = last
			if len(rows) == 0 || after >= snapshot {
				break
			}
		}
		return encoder.End()
	})
	if e != nil {
		return d, e
	}
	defer artifact.discard()
	w.runMu.Lock()
	defer w.runMu.Unlock()
	if e = ctx.Err(); e != nil {
		return d, e
	}
	if retry, err := w.taskRetry(c, p); err != nil {
		return d, err
	} else if retry != nil {
		return w.taskRequestResult(*retry)
	}
	current, e := w.getRun(r.ID)
	if e != nil {
		return d, e
	}
	if data, found, err := w.cachedRunExportLocked(c, p, current); found || err != nil {
		return data, err
	}
	watermark, e := w.store.RunRecordWatermark(r.ID)
	if e != nil {
		return d, e
	}
	if watermark != snapshot || !bytes.Equal(canonicalJSON(current), canonicalJSON(r)) {
		return d, fail("run_state_conflict", "Run changed while the export was being staged. Retry from the saved result.", 409)
	}
	artifact.Name = "run-" + r.ID + "." + c.Format
	artifact.Kind = "run-result"
	artifact.ProfileID = &r.Config.ProfileID
	artifact.Owner = &domain.ArtifactOwner{Kind: "run", ID: r.ID}
	artifact.MIMEType = mime
	artifact.CreatedAt = now()
	r, _, e = w.updateRunLocked(r.ID, atEpoch(r.Epoch, r.Status), func(r *domain.Run) error {
		r.Result.ArtifactIDs = append(r.Result.ArtifactIDs, artifact.ID)
		return nil
	}, func(tx *store.Tx, r domain.Run) error {
		if e := artifact.commit(tx); e != nil {
			return e
		}
		if e := tx.Set("run-export", cacheKey, artifact.ID, nil); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, p, taskRequest{RunID: r.ID, ArtifactID: artifact.ID})
	})
	if e != nil {
		return d, e
	}
	artifact.committed = true
	d.Artifact = &artifact.Artifact
	d.Run = &r
	return d, nil
}

type runExportIntent struct {
	ID string `json:"id"`
}

func (w *Workspace) recoverRunExportIntent(intent runExportIntent) error {
	if !managedFileID.MatchString(intent.ID) {
		return fail("export_recovery_failed", "An export recovery record is invalid; original files were preserved.", 500)
	}
	var artifact domain.Artifact
	committed, e := w.store.Get("artifact", intent.ID, &artifact)
	if e != nil {
		return e
	}
	if !committed {
		for _, suffix := range []string{"", ".tmp"} {
			path := filepath.Join(w.dataDir, "artifacts", intent.ID+suffix)
			if e = os.Remove(path); e != nil && !os.IsNotExist(e) {
				return e
			}
			if _, e = os.Stat(path); e == nil || !os.IsNotExist(e) {
				if e == nil {
					return fail("export_recovery_failed", "An export artifact could not be confirmed absent; its recovery record was preserved.", 500)
				}
				return e
			}
		}
	}
	return w.store.Remove("run-export-intent", intent.ID)
}

func (w *Workspace) recoverRunExports() error {
	var intents []runExportIntent
	if e := w.store.List("run-export-intent", &intents); e != nil {
		return e
	}
	for _, intent := range intents {
		// An unresolved intent stays recorded and is retried on the next start;
		// an orphaned uncommitted export must not keep the workspace closed.
		_ = w.recoverRunExportIntent(intent)
	}
	return nil
}

func runExportKey(r domain.Run, format string) string {
	return fmt.Sprintf("%s:%d:%s:%s", r.ID, r.Result.Revision, r.Result.StopReason, format)
}

func (w *Workspace) cachedRunExportLocked(c domain.Command, p domain.Principal, r domain.Run) (domain.CommandData, bool, error) {
	var d domain.CommandData
	cacheKey := runExportKey(r, c.Format)
	var cached string
	if found, e := w.store.Get("run-export", cacheKey, &cached); e != nil {
		return d, true, e
	} else if found {
		var a domain.Artifact
		if ok, e := w.store.Get("artifact", cached, &a); e != nil {
			return d, true, e
		} else if ok {
			e = w.store.Transaction(func(tx *store.Tx) error {
				return w.saveTaskRequestLocked(tx, c, p, taskRequest{RunID: r.ID, ArtifactID: a.ID})
			})
			d.Artifact = &a
			d.Run = &r
			return d, true, e
		}
	}
	return d, false, nil
}

func (w *Workspace) exportSnapshotLocked(ctx context.Context, c domain.Command, p domain.Principal) (domain.Run, domain.Run, int64, *domain.CommandData, error) {
	var empty domain.Run
	if e := ctx.Err(); e != nil {
		return empty, empty, 0, nil, e
	}
	if retry, e := w.taskRetry(c, p); e != nil {
		return empty, empty, 0, nil, e
	} else if retry != nil {
		d, e := w.taskRequestResult(*retry)
		return empty, empty, 0, &d, e
	}
	if c.Format != "json" && c.Format != "csv" && c.Format != "markdown" {
		return empty, empty, 0, nil, fail("validation_error", "Choose json, csv or markdown.", 400)
	}
	r, e := w.getRun(c.RunID)
	if e != nil {
		return empty, empty, 0, nil, e
	}
	if data, found, e := w.cachedRunExportLocked(c, p, r); found || e != nil {
		return r, empty, 0, &data, e
	}
	snapshot, e := w.store.RunRecordWatermark(r.ID)
	return r, w.projectRunLocked(r), snapshot, nil, e
}
