package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestAgentReplyKeepsExactIDsAndOmitsPrivateGrant(t *testing.T) {
	const id = int64(9007199254740993)
	result := domain.CommandResult{
		State: &domain.WorkspaceState{WorkspaceID: "not-part-of-the-command"},
		Data: domain.CommandData{
			Console: &domain.DiagnosticPage{Items: []domain.DiagnosticEntry{{ID: id}}},
			Lease:   &domain.Lease{SessionID: "window", Owner: "agent", Generation: 9, Token: "private-grant"},
		},
	}
	var out bytes.Buffer
	printJSON(&out, PublicResult(result))
	var reply struct {
		Console domain.DiagnosticPage `json:"console"`
		Control domain.Lease          `json:"control"`
		Lease   json.RawMessage       `json:"lease"`
	}
	if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Lease != nil || reply.Control != (domain.Lease{SessionID: "window", Owner: "agent", Generation: 9}) ||
		strings.Contains(out.String(), "private-grant") || strings.Contains(out.String(), "not-part-of-the-command") {
		t.Fatal("agent reply contained extra state or lost the public grant metadata")
	}
	if len(reply.Console.Items) != 1 || reply.Console.Items[0].ID != id {
		t.Fatal("agent reply rounded a 64-bit diagnostic ID")
	}
	if result.Data.Lease == nil || result.Data.Lease.Token != "private-grant" {
		t.Fatal("reply projection modified the client's private grant")
	}
}

func BenchmarkAgentRowReply(b *testing.B) {
	rows := &domain.RowPage{Generation: 1, PageID: "test", Matched: 30000, Scanned: 500, NextOffset: new(500)}
	for i := range 500 {
		rows.Items = append(rows.Items, domain.Row{Text: fmt.Sprintf("Public item %d", i), Href: new(fmt.Sprintf("https://example.test/items/%d", i))})
	}
	result := domain.CommandResult{Data: domain.CommandData{Rows: rows}}
	b.ReportAllocs()
	for b.Loop() {
		if encoded, err := json.Marshal(PublicResult(result)); err != nil || len(encoded) == 0 {
			b.Fatal("could not encode the row reply")
		}
	}
}

func TestConcurrentSendProtectsLeasesAndKeepsRequestsConcurrent(t *testing.T) {
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		if r.URL.Path == "/api/state" {
			json.NewEncoder(w).Encode(domain.WorkspaceState{})
			return
		}
		var command domain.Command
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
			t.Errorf("decode command: %v", err)
			return
		}
		current := active.Add(1)
		for {
			old := peak.Load()
			if current <= old || peak.CompareAndSwap(old, current) {
				break
			}
		}
		defer active.Add(-1)
		time.Sleep(2 * time.Millisecond)
		if command.Type == "session.act" && command.Lease == nil {
			t.Errorf("action %s has no retained lease", command.SessionID)
		}
		result := domain.CommandResult{State: &domain.WorkspaceState{Version: "0.1.0"}}
		if command.Type == "session.acquire" {
			result.Data.Lease = &domain.Lease{SessionID: command.SessionID, Owner: "race-test", Generation: 1, Token: "private"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	t.Setenv("APERTURE_DATA_DIR", t.TempDir())
	client, err := NewClient(os.Getenv("APERTURE_DATA_DIR"), "race-test", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.OwnGrants(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	run := func(makeCommand func(int) domain.Command, count int) {
		t.Helper()
		var group sync.WaitGroup
		errors := make(chan error, count)
		for i := 0; i < count; i++ {
			group.Add(1)
			go func(i int) {
				defer group.Done()
				_, err := client.Send(context.Background(), makeCommand(i))
				if err != nil {
					errors <- err
				}
			}(i)
		}
		group.Wait()
		close(errors)
		for err := range errors {
			t.Error(err)
		}
	}
	run(func(i int) domain.Command {
		return domain.Command{Type: "session.acquire", SessionID: fmt.Sprintf("session-%02d", i)}
	}, 50)
	run(func(i int) domain.Command {
		return domain.Command{Type: "session.act", SessionID: fmt.Sprintf("session-%02d", i), Action: &domain.BrowserAction{Type: "reload"}}
	}, 50)
	run(func(i int) domain.Command {
		return domain.Command{Type: "session.release", SessionID: fmt.Sprintf("session-%02d", i)}
	}, 25)
	if peak.Load() < 2 {
		t.Fatalf("network requests were serialized: peak=%d", peak.Load())
	}
	var saved grantFile
	grantFile := filepath.Join(os.Getenv("APERTURE_DATA_DIR"), "clients", "credential", "726163652d74657374.json")
	contents, readErr := os.ReadFile(grantFile)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if err := json.Unmarshal(contents, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Leases) != 25 {
		t.Fatalf("persisted %d leases, expected 25", len(saved.Leases))
	}
	for path, mode := range map[string]os.FileMode{grantFile: 0600, filepath.Dir(grantFile): 0700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Fatalf("%s permissions: %o", path, info.Mode().Perm())
		}
	}
	client.Close()
	reloaded, err := NewClient(os.Getenv("APERTURE_DATA_DIR"), "race-test", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reloaded.Send(t.Context(), domain.Command{Type: "session.act", SessionID: "session-49", Action: &domain.BrowserAction{Type: "reload"}}); err != nil {
		t.Fatal(err)
	}
}

func TestCompactStateKeepsCollectionReadLimits(t *testing.T) {
	view := CompactState(domain.WorkspaceState{Collections: []domain.CollectionSummary{
		{ID: "partial", OmittedByReadLimit: true, TextClipped: true},
	}})
	data, err := json.Marshal(view)
	if err != nil || !bytes.Contains(data, []byte(`"omittedByReadLimit":true`)) || !bytes.Contains(data, []byte(`"textClipped":true`)) {
		t.Fatal("compact agent state lost an omitted collection match")
	}
}

func TestCompactStateKeepsNewestBoundedHistory(t *testing.T) {
	state := domain.WorkspaceState{Proposals: []domain.Proposal{}, Operations: []domain.Operation{}}
	for i := 0; i < 30; i++ {
		state.Proposals = append(state.Proposals, domain.Proposal{ID: fmt.Sprintf("p-%02d", i), Status: "confirmed"})
		state.Operations = append(state.Operations, domain.Operation{ID: fmt.Sprintf("u-%02d", i), Status: "uncertain"}, domain.Operation{ID: fmt.Sprintf("c-%02d", i), Status: "succeeded"})
	}
	state.Proposals = append([]domain.Proposal{{ID: "pending", Status: "pending"}}, state.Proposals...)
	state.Operations = append([]domain.Operation{{ID: "running", Status: "running"}}, state.Operations...)
	state.OperationCount = len(state.Operations)
	compact := CompactState(state).(map[string]any)
	proposals := compact["proposals"].([]domain.Proposal)
	if len(proposals) != 21 || proposals[0].ID != "pending" || proposals[1].ID != "p-00" || proposals[20].ID != "p-19" {
		t.Fatalf("wrong proposal window: %#v", proposals)
	}
	operations := compact["operations"].([]domain.Operation)
	if len(operations) != 31 || operations[0].ID != "running" || operations[1].ID != "u-00" || operations[15].ID != "u-14" || operations[16].ID != "c-00" || operations[30].ID != "c-14" {
		t.Fatalf("wrong operation window: %#v", operations)
	}
	summary := compact["uncertainOperations"].(map[string]any)
	if summary["total"] != 30 || summary["shown"] != 15 {
		t.Fatalf("wrong uncertain summary: %#v", summary)
	}
}

func TestCompactStateOmitsTaskAndRunListsButKeepsCounts(t *testing.T) {
	state := domain.WorkspaceState{TaskCount: 7, RunCount: 12, TasksOmitted: 3, RunsOmitted: 4, UnresolvedRunCount: 2, Tasks: []domain.TaskSummary{{ID: "task"}}, Runs: []domain.RunSummary{{ID: "run"}}}
	data, err := json.Marshal(CompactState(state))
	if err != nil {
		t.Fatal(err)
	}
	var view map[string]json.RawMessage
	if err := json.Unmarshal(data, &view); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"tasks", "runs"} {
		if _, ok := view[key]; ok {
			t.Errorf("compact state includes %s list", key)
		}
	}
	for key, want := range map[string]string{"taskCount": "7", "runCount": "12", "tasksOmitted": "3", "runsOmitted": "4", "unresolvedRunCount": "2"} {
		if string(view[key]) != want {
			t.Errorf("%s=%s, want %s", key, view[key], want)
		}
	}
}

func TestSuccessfulResponseLargerThanFormerLimit(t *testing.T) {
	const count = 5000
	text := strings.Repeat("x", 7000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"collectionRecords":{"items":[`)
		record, _ := json.Marshal(domain.CollectionRecord{ResearchRecord: domain.ResearchRecord{Text: text}})
		for i := 0; i < count; i++ {
			if i > 0 {
				_, _ = io.WriteString(w, ",")
			}
			_, _ = w.Write(record)
		}
		_, _ = io.WriteString(w, `],"nextCursor":"","total":5000}},"state":{"collections":[{"id":"large","recordCount":5000}]}}`)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	client, err := NewClient(t.TempDir(), "large-test", false)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Send(context.Background(), domain.Command{Type: "session.observe", SessionID: "session"})
	if err != nil {
		t.Fatalf("valid response was truncated: %v", err)
	}
	if len(result.Data.CollectionRecords.Items) != count {
		t.Fatal("response records lost")
	}
	if result.State == nil {
		t.Fatal("missing state")
	}
	compact := CompactState(*result.State).(map[string]any)
	summaries := compact["collections"].([]map[string]any)
	if summaries[0]["recordCount"] != count {
		t.Fatal("compact count mismatch")
	}
	if _, found := summaries[0]["records"]; found {
		t.Fatal("compact state retained records")
	}
}

func TestLocalEndpointAcceptsTrailingSlash(t *testing.T) {
	t.Setenv("APERTURE_URL", "http://127.0.0.1:4318/")
	client, err := NewClient(t.TempDir(), "endpoint-test", false)
	if err != nil {
		t.Fatal(err)
	}
	if client.Endpoint != "http://127.0.0.1:4318" {
		t.Fatal("endpoint was not normalized")
	}
}

func TestCLIErrorRetainsOperationID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(409)
		io.WriteString(w, `{"error":{"code":"page_closed","message":"Observe another page.","operationId":"operation-123"}}`)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "test-token")
	var output strings.Builder
	err := RunCLI(t.Context(), t.TempDir(), []string{"act", "session-1", `{"type":"click","selector":"#target"}`}, &output)
	if err == nil || !strings.Contains(err.Error(), "operation-123") || !strings.Contains(err.Error(), "page_closed") {
		t.Fatalf("CLI lost operation ID: %v", err)
	}
}

func TestCompactStateBoundsAttentionAndOmitsReconciliationHistory(t *testing.T) {
	state := domain.WorkspaceState{Attention: &domain.AttentionSummary{Count: 73}, ReconciliationCount: 400, Reconciliations: []domain.Reconciliation{{ID: "private-history"}}}
	for i := 0; i < 73; i++ {
		state.Attention.Items = append(state.Attention.Items, domain.AttentionItem{ID: fmt.Sprintf("operation:%d", i)})
	}
	data, err := json.Marshal(CompactState(state))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Attention           domain.AttentionSummary
		ReconciliationCount int
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Attention.Count != 73 || len(got.Attention.Items) != 10 || got.ReconciliationCount != 400 || bytes.Contains(data, []byte("private-history")) {
		t.Fatalf("compact attention: %s", data)
	}
}
