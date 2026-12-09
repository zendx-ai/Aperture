package workspace_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
	_ "modernc.org/sqlite"
)

type batchTestBrowser struct {
	*fakeBrowser
	calls      int
	failAfter  int
	failErr    error
	observeErr error
	secrets    []string
	livePages  []domain.PageInfo
}

func (b *batchTestBrowser) RememberDiagnosticSecrets(_ string, values ...string) {
	b.secrets = append(b.secrets, values...)
}

func (b *batchTestBrowser) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	info, err := b.fakeBrowser.Info(ctx, id)
	if len(b.livePages) > 0 {
		info.Pages = b.livePages
	}
	return info, err
}

func (b *batchTestBrowser) Observe(ctx context.Context, sessionID, pageID string, options ...domain.ObserveOptions) (domain.Observation, error) {
	if b.observeErr != nil {
		return domain.Observation{}, b.observeErr
	}
	obs, err := b.fakeBrowser.Observe(ctx, sessionID, pageID, options...)
	obs.Text = "UNTRUSTED-PAGE-BODY-SENTINEL"
	return obs, err
}

func (b *batchTestBrowser) ActBatch(_ context.Context, _ string, actions []domain.BrowserAction, _ ...domain.InputPolicy) (int, error) {
	completed := 0
	for range actions {
		b.calls++
		if b.failErr != nil && b.calls > b.failAfter {
			return completed, b.failErr
		}
		completed++
	}
	return completed, nil
}

func rawJSON(v any) json.RawMessage {
	data, _ := json.Marshal(v)
	return data
}

func TestSessionBatchExecuteObserveReplayAndUncertainty(t *testing.T) {
	b := &batchTestBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	agent := domain.Principal{Kind: "agent", ID: "mcp", CredentialID: "tok-1"}
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	sessionID := started.Data.Session.ID
	lease := started.Data.Lease

	cmd := domain.Command{
		Type:      "session.batch",
		SessionID: sessionID,
		Lease:     lease,
		RequestID: "batch-ok-1",
		OmitState: true,
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{
				{Type: "navigate", URL: "https://example.test"},
				{Type: "fill", Selector: "#name", Text: "secret-text"},
				{Type: "click", Selector: "#submit"},
			},
			Observe: &domain.BatchObserveOptions{InteractiveOnly: new(true)},
		}),
	}
	first, err := w.Execute(context.Background(), cmd, agent)
	if err != nil {
		t.Fatalf("batch execute failed: %v", err)
	}
	if first.State != nil {
		t.Fatalf("expected OmitState=true to omit workspace state, got %+v", first.State)
	}
	if encoded := rawJSON(first); bytes.Contains(encoded, []byte(`"state"`)) {
		t.Fatalf("expected wire JSON with OmitState=true to omit state field, got %s", encoded)
	}
	if first.Data.Batch == nil || first.Data.Batch.Completed != 3 || first.Data.Batch.Total != 3 {
		t.Fatalf("unexpected batch result: %+v", first.Data.Batch)
	}
	if first.Data.Observation == nil {
		t.Fatal("expected trailing observation from batch")
	}

	replayed, err := w.Execute(context.Background(), cmd, agent)
	if err != nil || replayed.Data.OperationID != first.Data.OperationID || b.calls != 3 {
		t.Fatalf("replay should return original result without re-dispatch: calls=%d err=%v", b.calls, err)
	}

	b.calls = 0
	b.failAfter = 1
	b.failErr = &workspace.Error{Code: "target_not_found", Message: "Missing", StatusCode: 409}
	partial, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sessionID,
		Lease:     lease,
		RequestID: "batch-partial",
		OmitState: true,
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{
				{Type: "click", Selector: "#step1"},
				{Type: "click", Selector: "#step2"},
			},
		}),
	}, agent)
	if err == nil {
		t.Fatal("expected step 2 failure")
	}
	if partial.Data.Batch == nil || partial.Data.Batch.Completed != 1 || partial.Data.Batch.Total != 2 {
		t.Fatalf("expected Completed=1 after step 2 failure, got %+v", partial.Data.Batch)
	}
	state, stateErr := w.State(context.Background())
	if stateErr != nil {
		t.Fatal(stateErr)
	}
	var opStatus string
	for _, op := range state.Operations {
		if op.ID == partial.Data.OperationID {
			opStatus = op.Status
			break
		}
	}
	if opStatus != "uncertain" {
		t.Fatalf("expected uncertain operation after partial batch execution, got %q", opStatus)
	}

	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sessionID,
		Lease:     lease,
		RequestID: "batch-dialog-agent",
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{{Type: "dialog", Policy: domain.DialogAuto}},
		}),
	}, agent); err == nil {
		t.Fatal("expected agent batch with auto dialog policy to require human authority")
	}
}

func TestBatchFixesDialogUploadPrincipalScopeReplayAndOmitState(t *testing.T) {
	dir := t.TempDir()
	b := &batchTestBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	uploadDir := filepath.Join(dir, "uploads")
	if err := os.MkdirAll(uploadDir, 0700); err != nil {
		t.Fatal(err)
	}
	fileID := "00000000-0000-4000-8000-000000000001"
	if err := os.WriteFile(filepath.Join(uploadDir, fileID), []byte("secret-file-body"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uploadDir, fileID+".json"), []byte(`{"name":"upload-secret-name.txt"}`), 0600); err != nil {
		t.Fatal(err)
	}

	// 1. Human partial batch: [dialog auto, click(fail)] persists Dialogs=auto on session.
	started := run(t, w, domain.Command{Type: "session.quick"}, human)
	sid := started.Data.Session.ID
	b.calls, b.failAfter, b.failErr = 0, 1, &workspace.Error{Code: "target_not_found", Message: "Missing", StatusCode: 409}
	_, err = w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sid,
		RequestID: "human-partial-dialog",
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{
				{Type: "dialog", Policy: domain.DialogAuto},
				{Type: "click", Selector: "#missing"},
			},
		}),
	}, human)
	if err == nil {
		t.Fatal("expected partial dialog batch failure")
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var gotDialog domain.DialogPolicy
	for _, s := range state.Sessions {
		if s.ID == sid {
			gotDialog = s.Dialogs
		}
	}
	if gotDialog != domain.DialogAuto {
		t.Fatalf("expected partial dialog prefix to persist Dialogs=auto, got %q", gotDialog)
	}

	// 2. Read-only wait before target_not_found fails cleanly as "failed", not "uncertain".
	b.calls, b.failAfter, b.failErr = 0, 1, &workspace.Error{Code: "target_not_found", Message: "Missing", StatusCode: 409}
	waitRes, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sid,
		RequestID: "human-wait-fail",
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{
				{Type: "wait", Condition: &domain.WaitCondition{Selector: "#ok", State: "visible"}, TimeoutMS: new(100)},
				{Type: "click", Selector: "#missing"},
			},
		}),
	}, human)
	if err == nil || waitRes.Data.Batch == nil || waitRes.Data.Batch.Completed != 1 {
		t.Fatalf("expected Completed=1 on wait-then-fail, got data=%+v err=%v", waitRes.Data, err)
	}
	state, _ = w.State(context.Background())
	for _, op := range state.Operations {
		if op.ID == waitRes.Data.OperationID && op.Status != "failed" {
			t.Fatalf("expected read-only prefix failure status=failed, got %q", op.Status)
		}
	}

	// 3. Upload in batch redacts staged file name and contents, and act-outcome strips untrusted observation text on disk.
	b.failErr = nil
	batchObs, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sid,
		RequestID: "upload-and-obs",
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{{Type: "upload", Selector: "#file", FileID: fileID}},
			Observe: &domain.BatchObserveOptions{InteractiveOnly: new(true)},
		}),
	}, human)
	if err != nil {
		t.Fatalf("upload batch failed: %v", err)
	}
	if !slices.Contains(b.secrets, "upload-secret-name.txt") || !slices.Contains(b.secrets, "secret-file-body") {
		t.Fatalf("batch upload missed secret redaction: %+v", b.secrets)
	}
	if batchObs.Data.Observation == nil || batchObs.Data.Observation.Text != "UNTRUSTED-PAGE-BODY-SENTINEL" {
		t.Fatalf("live response should include full observation: %+v", batchObs.Data.Observation)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var outcomeRaw string
	if err := db.QueryRow(`SELECT data FROM documents WHERE kind='act-outcome' AND id=?`, batchObs.Data.OperationID).Scan(&outcomeRaw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(outcomeRaw, "UNTRUSTED-PAGE-BODY-SENTINEL") {
		t.Fatalf("act-outcome persisted untrusted observation text on disk: %s", outcomeRaw)
	}

	// 4. Cross-principal replay with same requestId must conflict instead of leaking caller A's observation.
	agentA := domain.Principal{Kind: "agent", ID: "agent-a", CredentialID: "tok-a"}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sid,
		RequestID: "upload-and-obs",
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{{Type: "upload", Selector: "#file", FileID: fileID}},
			Observe: &domain.BatchObserveOptions{InteractiveOnly: new(true)},
		}),
	}, agentA); code(err) != "request_conflict" {
		t.Fatalf("expected cross-principal request_conflict, got %v", err)
	}

	// 5. Trailing observation failure settles op as "succeeded" while returning observation error and Completed=N.
	b.observeErr = &workspace.Error{Code: "page_closed", Message: "Closed during observe", StatusCode: 409}
	obsFailRes, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sid,
		RequestID: "obs-fail-after-act",
		Input: rawJSON(domain.BatchInput{
			Actions: []domain.BrowserAction{{Type: "click", Selector: "#ok"}},
			Observe: &domain.BatchObserveOptions{InteractiveOnly: new(true)},
		}),
	}, human)
	if code(err) != "page_closed" || obsFailRes.Data.Batch == nil || obsFailRes.Data.Batch.Completed != 1 {
		t.Fatalf("expected page_closed with Completed=1, got %+v err=%v", obsFailRes.Data, err)
	}
	state, _ = w.State(context.Background())
	for _, op := range state.Operations {
		if op.ID == obsFailRes.Data.OperationID && op.Status != "succeeded" {
			t.Fatalf("expected all-actions-completed batch with failed observe to settle succeeded, got %q", op.Status)
		}
	}
	b.observeErr = nil

	// 6. Historical scope_violation replay must NOT revoke restored agent control; OmitState refreshes data.Session.
	run(t, w, domain.Command{Type: "session.release", SessionID: sid}, human)
	b.livePages = []domain.PageInfo{{ID: "page-live", URL: "https://example.test/live", Title: "Live"}}
	acq, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.acquire",
		SessionID: sid,
		Owner:     "agent-b",
		OmitState: true,
	}, domain.Principal{Kind: "agent", ID: "agent-b", CredentialID: "tok-b"})
	if err != nil {
		t.Fatalf("acquire failed: %v", err)
	}
	if acq.State != nil || acq.Data.Session == nil || len(acq.Data.Session.Pages) != 1 || acq.Data.Session.Pages[0].URL != "https://example.test/live" {
		t.Fatalf("expected OmitState=true session.acquire to refresh live Session pages without State, got state=%+v session=%+v", acq.State, acq.Data.Session)
	}

	b.failAfter = 0
	b.failErr = &workspace.Error{Code: "scope_violation", Message: "Out of scope", StatusCode: 403}
	agentB := domain.Principal{Kind: "agent", ID: "agent-b", CredentialID: "tok-b"}
	scopeCmd := domain.Command{
		Type:      "session.batch",
		SessionID: sid,
		Lease:     acq.Data.Lease,
		RequestID: "scope-once",
		Input:     rawJSON(domain.BatchInput{Actions: []domain.BrowserAction{{Type: "click", Selector: "#ext"}}}),
	}
	_, err = w.Execute(context.Background(), scopeCmd, agentB)
	if code(err) != "scope_violation" {
		t.Fatalf("expected scope_violation, got %v", err)
	}
	run(t, w, domain.Command{Type: "session.resume", SessionID: sid, To: "agent"}, human)
	rec := run(t, w, domain.Command{Type: "session.recover", SessionID: sid, RequestID: "rec-scope"}, agentB)
	if _, err = w.Execute(context.Background(), scopeCmd, agentB); code(err) != "scope_violation" {
		t.Fatalf("expected historical scope_violation replay, got %v", err)
	}
	b.failErr = nil
	if _, err = w.Execute(context.Background(), domain.Command{
		Type:      "session.batch",
		SessionID: sid,
		Lease:     rec.Data.Lease,
		RequestID: "after-replay-ok",
		Input:     rawJSON(domain.BatchInput{Actions: []domain.BrowserAction{{Type: "click", Selector: "#ok"}}}),
	}, agentB); err != nil {
		t.Fatalf("replaying historical scope_violation must not revoke restored control: %v", err)
	}
}
