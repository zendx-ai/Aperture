package workspace_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/uploads"
	"aperture/internal/workspace"
)

type retainedUploadRuntime struct {
	*collectingBrowser
	root     string
	files    []domain.BindingFile
	attached int
}

func (b *retainedUploadRuntime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.root = in.UploadDir
	b.files = nil
	return b.collectingBrowser.Launch(ctx, in)
}
func (b *retainedUploadRuntime) Act(ctx context.Context, sid string, a domain.BrowserAction, p ...domain.InputPolicy) error {
	if a.Type != "upload" {
		return b.collectingBrowser.Act(ctx, sid, a, p...)
	}
	f, release, err := uploads.Open(b.root, a.FileID)
	if err != nil {
		return err
	}
	defer release()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	digest := sha256.New()
	if _, err = f.WriteTo(digest); err != nil {
		return err
	}
	b.files = []domain.BindingFile{{Name: "report.txt", Size: info.Size(), Digest: hex.EncodeToString(digest.Sum(nil))}}
	b.attached++
	return uploads.Consume(b.root, a.FileID)
}
func (b *retainedUploadRuntime) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{Kind: "file", PageID: "page-1", Revision: 1, Files: b.files}, nil
}
func (b *retainedUploadRuntime) Verify(context.Context, string, domain.Verification) (domain.VerificationResult, error) {
	return domain.VerificationResult{Confirmed: b.attached > 0}, nil
}

func stageReviewUpload(t *testing.T, dir string) domain.ValueRef {
	t.Helper()
	id := "00000000-0000-4000-8000-000000000011"
	root := filepath.Join(dir, "uploads")
	data := []byte("retained upload")
	sum := sha256.Sum256(data)
	if err := os.WriteFile(filepath.Join(root, id), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, id+".json"), []byte(`{"name":"report.txt","mimeType":"text/plain"}`), 0600); err != nil {
		t.Fatal(err)
	}
	return domain.ValueRef{Kind: "file", FileID: id, Digest: hex.EncodeToString(sum[:]), SizeBytes: int64(len(data))}
}

func TestReviewBTaskUploadSurvivesRepeatAndExpiry(t *testing.T) {
	dir := t.TempDir()
	b := &retainedUploadRuntime{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Files"})}, human).Data.Profile
	v := stageReviewUpload(t, dir)
	config := taskConfig(p.ID)
	config.Source.Bindings = []domain.FieldBinding{{Selector: "input[type=file]", Value: v}}
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Files", "config": config})}, human).Data.Task
	for i := 0; i < 3; i++ {
		if i == 2 {
			if err = uploads.Sweep(filepath.Join(dir, "uploads"), time.Now().Add(25*time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		b.mu.Lock()
		b.captures = 0
		b.mu.Unlock()
		r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: fmt.Sprintf("run-%d", i)}, human).Data.Run
		waitRun(t, w, r.ID, "completed")
	}
	if b.attached != 3 {
		t.Fatalf("file binding not repeated: %d", b.attached)
	}
}

func TestReviewBProposalUploadSurvivesExpiry(t *testing.T) {
	dir := t.TempDir()
	b := &retainedUploadRuntime{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	v := stageReviewUpload(t, dir)
	started := run(t, w, domain.Command{Type: "session.quick"}, human)
	p := run(t, w, domain.Command{Type: "proposal.create", SessionID: started.Data.Session.ID, Title: "Attach file", Action: &domain.BrowserAction{Type: "upload", Selector: "input[type=file]", FileID: v.FileID}, Verification: &domain.Verification{Selector: "#receipt"}}, human).Data.Proposal
	if err = uploads.Sweep(filepath.Join(dir, "uploads"), time.Now().Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	result := run(t, w, domain.Command{Type: "proposal.approve", ProposalID: p.ID}, human)
	if result.Data.Proposal.Status != "confirmed" || b.attached != 1 {
		t.Fatalf("pending file unavailable: %+v", result.Data.Proposal)
	}
}

func TestReviewBLastTaskReferenceRemovalRestartsExpiry(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]string{"name": "Retention"})}, human).Data.Profile
	v := stageReviewUpload(t, dir)
	path := filepath.Join(dir, "uploads", v.FileID)
	old := time.Now().Add(-25 * time.Hour)
	if err = os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	config := taskConfig(p.ID)
	config.Source.Bindings = []domain.FieldBinding{{Selector: "input[type=file]", Value: v}}
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "retain", Input: raw(map[string]any{"name": "Retention", "config": config})}, human).Data.Task
	config.Source.Bindings = nil
	run(t, w, domain.Command{Type: "task.save", RequestID: "release-reference", Input: raw(map[string]any{"id": task.ID, "expectedRevision": task.Revision, "name": "Retention", "config": config})}, human)
	if err = uploads.Sweep(filepath.Dir(path), time.Now().Add(23*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatalf("last removal did not restart expiry: %v", err)
	}
	if err = uploads.Sweep(filepath.Dir(path), time.Now().Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unreferenced upload never expired: %v", err)
	}
}
