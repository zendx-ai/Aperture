package workspace_test

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRunExportFormatBytesRemainStable(t *testing.T) {
	for _, format := range []string{"json", "csv", "markdown"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			w, err := workspace.New(dir, newFake())
			if err != nil {
				t.Fatal(err)
			}
			if err = w.Close(); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			r := domain.Run{ID: "fixture", Name: "Export | fixture", Status: domain.RunCompleted, Epoch: 1, Config: taskConfig("profile"), CreatedAt: "2026-10-03T00:00:00Z", FinishedAt: "2026-10-03T00:01:00Z", Progress: domain.RunProgress{Stage: "completed", Pages: 1, Records: 1}, Result: domain.RunResult{Completeness: "complete-within-scope", StopReason: "source_exhausted", Revision: 1, ArtifactIDs: []string{}, Issues: []string{}}}
			value, title := "00123", "=1+2\n中文|title"
			row := domain.CapturedRecord{ID: "record", SourceKey: "key", KeyStatus: "stable", SourceURL: "https://example.test/research", CapturedAt: "2026-10-03T00:00:30Z", Fields: map[string]domain.CapturedField{"id": {Value: &value}, "title": {Value: &title}, "missing": {MissingReason: "absent"}}, ContentDigest: "digest", PageID: "page", Revision: 1, PageSequence: 1}
			err = st.Transaction(func(tx *store.Tx) error {
				if e := tx.Set("run", r.ID, r, nil); e != nil {
					return e
				}
				return tx.AddRunRecord(r.ID, row)
			})
			if err != nil {
				t.Fatal(err)
			}
			if err = st.Close(); err != nil {
				t.Fatal(err)
			}
			w, err = workspace.New(dir, newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			artifact := run(t, w, domain.Command{Type: "run.export", RunID: r.ID, RequestID: "export", Format: format}, human).Data.Artifact
			path, _, _, err := w.ArtifactFile(artifact.ID)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if format == "csv" && !bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
				t.Fatal("Run CSV is missing the UTF-8 byte order mark")
			}
			if format == "csv" {
				data = data[3:]
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(data))
			want := map[string]string{"json": "ae37d3fff8cd722e626cde6f21ff00497b418bc4f1c8d11ccf75e8f0d0e81418", "csv": "3c532c1f31798d5e6b18c86e3a4de709a914970ff900124ed49e6981441ed398", "markdown": "cdc860b5a1cbaf60ad9c22ddcd644212ec0dc88966fec6d312d6f1722641097d"}[format]
			if digest != want {
				t.Fatalf("%s bytes SHA256 = %s, want %s", format, digest, want)
			}
			artifactData, _ := os.ReadFile(path)
			if fmt.Sprintf("%x", sha256.Sum256(artifactData)) != artifact.SHA256 || int64(len(artifactData)) != artifact.Bytes {
				t.Fatalf("artifact integrity metadata: %+v", artifact)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0600 {
				t.Fatalf("artifact mode = %o, want 600", info.Mode().Perm())
			}
		})
	}
}
