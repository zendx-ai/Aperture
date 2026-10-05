package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type stagedArtifact struct {
	domain.Artifact
	w          *Workspace
	path, temp string
	committed  bool
}

func (w *Workspace) stageArtifact(ctx context.Context, limit int64, write func(io.Writer) error) (*stagedArtifact, error) {
	a := &stagedArtifact{w: w, Artifact: domain.Artifact{ID: newID()}}
	a.path = filepath.Join(w.dataDir, "artifacts", a.ID)
	a.temp = a.path + ".tmp"
	intent := runExportIntent{ID: a.ID}
	if err := w.store.Set("run-export-intent", a.ID, intent, nil); err != nil {
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			a.discard()
		}
	}()
	file, err := os.OpenFile(a.temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	digest := sha256.New()
	out := &limitedExport{writer: io.MultiWriter(file, digest), ctx: ctx, limit: limit}
	err = write(out)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	a.SHA256 = fmt.Sprintf("%x", digest.Sum(nil))
	a.Bytes = out.bytes
	ready = true
	return a, nil
}

func (a *stagedArtifact) discard() {
	if !a.committed {
		_ = a.w.recoverRunExportIntent(runExportIntent{ID: a.ID})
	}
}
func (a *stagedArtifact) commit(tx *store.Tx) error {
	if err := os.Rename(a.temp, a.path); err != nil {
		return err
	}
	if err := tx.Set("artifact", a.ID, a.Artifact, nil); err != nil {
		return err
	}
	if err := tx.Set("artifact-path", a.ID, a.path, nil); err != nil {
		return err
	}
	return tx.Remove("run-export-intent", a.ID)
}
