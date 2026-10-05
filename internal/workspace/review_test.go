package workspace_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestConcurrentAcquireHasOneWinner(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Lease race"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
	sid := started.Data.Session.ID
	run(t, w, domain.Command{Type: "session.release", SessionID: sid}, human)
	gate := make(chan struct{})
	var group sync.WaitGroup
	var winners atomic.Int32
	for range 24 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-gate
			_, err := w.Execute(context.Background(), domain.Command{Type: "session.acquire", SessionID: sid, Owner: agent.ID}, agent)
			if err == nil {
				winners.Add(1)
			} else if code(err) != "control_busy" {
				t.Errorf("unexpected acquire error: %v", err)
			}
		}()
	}
	close(gate)
	group.Wait()
	if winners.Load() != 1 {
		t.Fatalf("concurrent acquire returned %d successful grants", winners.Load())
	}
}

type appendBrowser struct {
	*fakeBrowser
}

func (b *appendBrowser) Extract(ctx context.Context, _ string, input domain.ExtractInput) ([]domain.ResearchRecord, error) {
	return []domain.ResearchRecord{{Text: input.Query, SourceURL: "https://example.test/", CapturedAt: "2026-10-03T00:00:00Z"}}, nil
}
func TestConcurrentCollectionAppendsPreserveBothCaptures(t *testing.T) {
	b := &appendBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Research"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	collection := run(t, w, domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{Query: "initial"})}, human).Data.Collection
	var group sync.WaitGroup
	for _, query := range []string{"first append", "second append"} {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := w.Execute(context.Background(), domain.Command{Type: "session.extract", SessionID: s.ID, Input: raw(domain.ExtractInput{CollectionID: collection.ID, Query: query})}, human)
			if err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := len(state.Collections[0].Records); got != 3 {
		t.Fatalf("concurrent append lost a capture: got %d records", got)
	}
}

type recordLossBrowser struct {
	*fakeBrowser
	lost atomic.Bool
}

func (b *recordLossBrowser) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	if b.lost.Load() {
		return domain.RuntimeSessionInfo{}, fakeCodeError{}
	}
	return b.fakeBrowser.Info(ctx, id)
}
func (b *recordLossBrowser) Record(context.Context, string, bool) (*domain.RuntimeArtifact, error) {
	b.lost.Store(true)
	return nil, nil
}
func TestRecordingBrowserLossDoesNotDeadlockState(t *testing.T) {
	b := &recordLossBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Record"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	enabled := true
	done := make(chan error, 1)
	go func() {
		_, err := w.Execute(context.Background(), domain.Command{Type: "session.record", SessionID: s.ID, Enabled: &enabled}, human)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("recording command deadlocked while reconciling a closed browser")
	}
}

func TestArtifactMetadataFailureRollsBackListing(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Capture"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER fail_artifact_path BEFORE INSERT ON documents WHEN NEW.kind='artifact-path' BEGIN SELECT RAISE(FAIL,'fixture disk failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.screenshot", SessionID: s.ID}, human)
	if err == nil {
		t.Fatal("expected fixture storage error")
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Artifacts) != 0 {
		t.Fatal("failed artifact metadata left an undownloadable listing")
	}
}

func TestCloseCancelsActiveCommandsBeforeReleasingStore(t *testing.T) {
	b := newFake()
	b.wait = true
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Close"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, agent)
	done := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: s.Data.Session.ID, Lease: s.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "button"}}, agent)
		done <- e
	}()
	<-b.entered
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || errors.Is(err, sql.ErrConnDone) {
		t.Fatalf("unexpected shutdown result: %v", err)
	}
}

func TestCommandValidationRejectsIrrelevantFieldsAndNullInput(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	cases := []domain.Command{
		{Type: "profile.create", Input: raw(map[string]any{"name": "invalid"}), SessionID: "ignored"},
		{Type: "settings.update", Input: raw(nil)},
		{Type: "settings.update", Input: raw(map[string]any{"idleTimeoutMinutes": nil})},
		{Type: "profile.create", Input: raw(map[string]any{"name": "bad null", "proxy": map[string]any{"server": "http://proxy.test:8080", "password": nil}})},
		{Type: "profile.update", ProfileID: "missing", Input: raw(nil)},
	}
	for _, command := range cases {
		if _, err := w.Execute(context.Background(), command, human); code(err) != "validation_error" {
			t.Errorf("%s: %v", command.Type, err)
		}
	}
}

func BenchmarkWorkspaceStateResearch(b *testing.B) {
	dir := b.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		b.Fatal(err)
	}
	defer w.Close()
	records := make([]domain.CollectionRecord, 1000)
	query := "research"
	for i := range records {
		records[i] = domain.CollectionRecord{ResearchRecord: domain.ResearchRecord{ID: fmt.Sprint(i), Text: strings.Repeat("research ", 60), SourceURL: "https://user:secret@example.test/post", CapturedAt: "2026-10-03T00:00:00Z"}, Query: &query}
	}
	data, _ := json.Marshal(domain.Collection{ID: "benchmark", Records: records})
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO documents(kind,id,data) VALUES('collection','benchmark',?)", string(data)); err != nil {
		b.Fatal(err)
	}
	_ = db.Close()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := w.State(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPublicProjectionRedactsCopiesWithoutChangingPrivateReceipts(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	privateURL := "https://private-user:private-password@example.test/path"
	evidence := "Observed " + privateURL
	proposal := domain.Proposal{ID: "privacy", SessionID: "stopped", Status: "confirmed", Destination: privateURL, Action: domain.BrowserAction{Type: "navigate", URL: privateURL}, Verification: domain.Verification{URLIncludes: privateURL}, Evidence: &evidence}
	encoded, _ := json.Marshal(proposal)
	if _, err := db.Exec("INSERT INTO documents(kind,id,data) VALUES('proposal','privacy',?)", string(encoded)); err != nil {
		t.Fatal(err)
	}
	result := run(t, w, domain.Command{Type: "proposal.verify", ProposalID: "privacy"}, human)
	output, _ := json.Marshal(result)
	if strings.Contains(string(output), "private-password") || strings.Contains(string(output), "private-user") {
		t.Fatal("credentials escaped public projection")
	}
	var persisted string
	if err := db.QueryRow("SELECT data FROM documents WHERE kind='proposal' AND id='privacy'").Scan(&persisted); err != nil {
		t.Fatal(err)
	}
	if persisted != string(encoded) {
		t.Fatal("public projection modified private receipt identity")
	}
}

func TestDispatchDoesNotClaimSuccessWhenReceiptStorageFails(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Receipt"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER fail_receipt BEFORE UPDATE ON documents WHEN NEW.kind='operation' AND json_extract(NEW.data,'$.status')='succeeded' BEGIN SELECT RAISE(FAIL,'fixture storage failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: s.ID, Action: &domain.BrowserAction{Type: "click", Selector: "button"}}, human)
	if code(err) != "receipt_failed" {
		t.Fatalf("dispatch reported success despite failed receipt: %v", err)
	}
}

func TestProfileNotesKeepUnicodeCharacterLimit(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	notes := strings.Repeat("中文", 1500)
	result := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Notes", "notes": notes})}, human)
	if result.Data.Profile.Notes != notes {
		t.Fatal("Unicode notes changed")
	}
}

func TestLegacyCheckpointFileOrderIsNotCorruption(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Legacy files"})}, human).Data.Profile
	root := filepath.Join(dir, "profiles", p.ID)
	if err := os.Mkdir(filepath.Join(root, "A"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"A/file", "A.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkpoint := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: p.ID}, human).Data.Checkpoint
	path := filepath.Join(dir, "checkpoints", checkpoint.ID, "manifest.json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]json.RawMessage
	if err = json.Unmarshal(original, &manifest); err != nil {
		t.Fatal(err)
	}
	var files []json.RawMessage
	if err = json.Unmarshal(manifest["files"], &files); err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatal("fixture file count")
	}
	files[0], files[1] = files[1], files[0]
	manifest["files"], _ = json.Marshal(files)
	encoded, _ := json.Marshal(manifest)
	if err = os.WriteFile(path, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(encoded)
	checkpoint.Integrity = hex.EncodeToString(digest[:])
	record, _ := json.Marshal(checkpoint)
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE documents SET data=? WHERE kind='checkpoint' AND id=?", string(record), checkpoint.ID); err != nil {
		t.Fatal(err)
	}
	restored := run(t, w, domain.Command{Type: "checkpoint.restore", CheckpointID: checkpoint.ID}, human).Data.Profile
	if _, err = os.Stat(filepath.Join(dir, "profiles", restored.ID, "A", "file")); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspacePollingDoesNotRewriteLiveSession(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Status"})}, human).Data.Profile
	run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human)
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE state_writes(n INTEGER);CREATE TRIGGER record_state_writes AFTER UPDATE ON sessions BEGIN INSERT INTO state_writes VALUES(1); END`)
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if _, err := w.State(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	var writes int
	if err := db.QueryRow("SELECT COUNT(*) FROM state_writes").Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if writes != 0 {
		t.Fatalf("status polling rewrote session %d times", writes)
	}
}

func TestConcurrentProposalRetryReturnsOnePreparedIntent(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Idempotent proposal"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, agent)
	command := domain.Command{Type: "proposal.create", SessionID: s.Data.Session.ID, Lease: s.Data.Lease, RequestID: "shared-intent", Title: "Publish", Action: &domain.BrowserAction{Type: "click", Selector: "button"}, Verification: &domain.Verification{Text: "receipt"}}
	gate := make(chan struct{})
	ids := make(chan string, 16)
	var group sync.WaitGroup
	for range 16 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-gate
			result, err := w.Execute(context.Background(), command, agent)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- result.Data.Proposal.ID
		}()
	}
	close(gate)
	group.Wait()
	close(ids)
	unique := map[string]bool{}
	for id := range ids {
		unique[id] = true
	}
	if len(unique) != 1 {
		t.Fatalf("prepared %d intents", len(unique))
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Proposals) != 1 {
		t.Fatalf("stored %d proposals", len(state.Proposals))
	}
}

func TestConcurrentSettingsPatchesPreserveIndependentFields(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var group sync.WaitGroup
	group.Add(2)
	gate := make(chan struct{})
	for _, input := range []map[string]any{{"maxSessions": 7}, {"idleTimeoutMinutes": 0}} {
		go func() {
			defer group.Done()
			<-gate
			if _, err := w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: raw(input)}, human); err != nil {
				t.Error(err)
			}
		}()
	}
	close(gate)
	group.Wait()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Settings.MaxSessions != 7 || state.Settings.IdleTimeoutMinutes != 0 {
		t.Fatalf("lost settings patch: %+v", state.Settings)
	}
}
