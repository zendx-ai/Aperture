package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestCapacityCLIWithWorkspaceAPI(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, &openRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	quick, err := w.Execute(t.Context(), domain.Command{Type: "session.quick"}, domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { service.Close() })
	server := httptest.NewServer(service.Handler())
	t.Cleanup(server.Close)
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
	t.Setenv("APERTURE_CLIENT", "capacity-test")

	var out bytes.Buffer
	if err := RunCLI(t.Context(), dir, []string{"capacity"}, &out); err != nil {
		t.Fatal(err)
	}
	var capacity domain.WorkspaceCapacity
	if err := json.Unmarshal(out.Bytes(), &capacity); err != nil || capacity.Reserved != 1 ||
		len(capacity.Holders) != 1 || capacity.Holders[0].SessionID != quick.Data.Session.ID ||
		capacity.Holders[0].Control != "human" {
		t.Fatalf("unexpected CLI capacity: %s, %v", &out, err)
	}
}

func newCapacityTestClient(t *testing.T, serve http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/state/capacity" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Errorf("unexpected capacity request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		serve(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "synthetic")
	client, err := NewClient(t.TempDir(), "capacity-test", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func TestCapacityCLIReadsOnceOrWaitsWithBackoff(t *testing.T) {
	var calls atomic.Int32
	client := newCapacityTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			_, _ = io.WriteString(w, `{"capacity":{"max":1,"active":1,"reserved":1,"available":0,"holders":[{"sessionId":"occupied","status":"running"}]}}`)
			return
		}
		_, _ = io.WriteString(w, `{"capacity":{"max":1,"active":0,"reserved":0,"available":1,"holders":[]}}`)
	})
	var out bytes.Buffer
	if err := runCapacity(t.Context(), client, nil, &out); err != nil || calls.Load() != 1 {
		t.Fatalf("snapshot made %d requests: %v", calls.Load(), err)
	}
	var capacity domain.WorkspaceCapacity
	if err := json.Unmarshal(out.Bytes(), &capacity); err != nil || capacity.Available != 0 || capacity.Reserved != 1 {
		t.Fatalf("incorrect snapshot: %s, %v", &out, err)
	}
	out.Reset()
	began := time.Now()
	if err := runCapacity(t.Context(), client, []string{"--wait-ms", "3000"}, &out); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || time.Since(began) < 200*time.Millisecond {
		t.Fatalf("wait did not back off: %d requests in %s", calls.Load()-1, time.Since(began))
	}
	if err := json.Unmarshal(out.Bytes(), &capacity); err != nil || capacity.Available != 1 || capacity.Reserved != 0 {
		t.Fatalf("incorrect wait result: %s, %v", &out, err)
	}
}

func TestCapacityCLIWaitSucceedsImmediatelyWhenUnlimited(t *testing.T) {
	var calls atomic.Int32
	client := newCapacityTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"capacity":{"unlimited":true,"max":0,"active":2,"reserved":2,"available":0,"holders":[{"sessionId":"s1","status":"running"},{"sessionId":"s2","status":"running"}]}}`)
	})
	var out bytes.Buffer
	if err := runCapacity(t.Context(), client, []string{"--wait-ms", "1500"}, &out); err != nil {
		t.Fatalf("unlimited capacity wait failed: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("unlimited capacity wait polled %d times, want 1", calls.Load())
	}
	var capacity domain.WorkspaceCapacity
	if err := json.Unmarshal(out.Bytes(), &capacity); err != nil || !capacity.Unlimited || capacity.Reserved != 2 {
		t.Fatalf("unexpected unlimited capacity output: %s, %v", &out, err)
	}
}

func TestCapacityCLITimeoutAndCancellation(t *testing.T) {
	t.Run("occupied", func(t *testing.T) {
		client := newCapacityTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"capacity":{"max":1,"active":0,"reserved":1,"available":0,"holders":[{"sessionId":"launching","status":"starting"}]}}`)
		})
		err := runCapacity(t.Context(), client, []string{"--wait-ms", "500"}, io.Discard)
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "1 reserved, limit 1") {
			t.Fatalf("missing timeout or last observed capacity: %v", err)
		}
	})
	t.Run("cancel in-flight request", func(t *testing.T) {
		entered := make(chan struct{})
		client := newCapacityTestClient(t, func(_ http.ResponseWriter, r *http.Request) {
			close(entered)
			<-r.Context().Done()
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		result := make(chan error, 1)
		go func() { result <- runCapacity(ctx, client, []string{"--wait-ms", "3000"}, io.Discard) }()
		select {
		case <-entered:
			cancel()
		case err := <-result:
			t.Fatalf("wait failed before requesting state: %v", err)
		}
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatalf("expected caller cancellation: %v", err)
		}
	})
}

func TestCapacityCLIRejectsInvalidWaitWithoutRequest(t *testing.T) {
	for _, args := range [][]string{{"--wait-ms"}, {"--wait-ms", "0"}, {"--wait-ms", "60001"}, {"--wait-ms", "NaN"}} {
		if err := runCapacity(t.Context(), nil, args, io.Discard); err == nil {
			t.Fatalf("accepted invalid arguments: %v", args)
		}
	}
}

func TestPurgeBlockersIncludeSafeIdentifiers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var cmd domain.Command
		if r.Method != http.MethodPost || r.URL.Path != "/api/command" || json.NewDecoder(r.Body).Decode(&cmd) != nil || cmd.Type != "profile.purge" || cmd.ProfileID != "test-profile" {
			t.Error("unexpected cleanup request")
			w.WriteHeader(400)
			return
		}
		w.WriteHeader(409)
		_, _ = io.WriteString(w, `{"error":{"code":"purge_blocked","message":"Review blockers","details":{"blockers":[{"kind":"task","id":"5ad-b39","label":"private title","reason":"active"},{"kind":"artifact","id":"https://private.example/test","reason":"secret\nvalue"}]}}}`)
	}))
	defer server.Close()
	t.Setenv("APERTURE_TOKEN", "synthetic")
	t.Setenv("APERTURE_URL", server.URL)
	err := RunCLI(t.Context(), t.TempDir(), []string{"command", `{"type":"profile.purge","profileId":"test-profile","requestId":"test-purge"}`}, io.Discard)
	if err == nil {
		t.Fatal("purge unexpectedly succeeded")
	}
	for _, safe := range []string{"task", "5ad-b39", "active", "cleanup-plan"} {
		if !strings.Contains(err.Error(), safe) {
			t.Errorf("no %s in %s", safe, err)
		}
	}
	for _, private := range []string{"private", "secret", "\n"} {
		if strings.Contains(err.Error(), private) {
			t.Errorf("unexpected metadata %q in %s", private, err)
		}
	}
}

func TestStateCLIReportsAttentionReservation(t *testing.T) {
	const snapshot = `"settings":{"maxSessions":3},"sessions":[{"id":"wait","profileId":"p","status":"running","control":"attention","attentionReason":"private detail"}]`
	for _, tc := range []struct {
		name         string
		extra        string
		fromSessions bool
	}{
		{"older service", "", true},
		{"service reports totals", `,"capacity":{"max":3,"active":1,"reserved":1,"available":2,"holders":[{"sessionId":"wait","profileId":"p","status":"running","control":"attention","reason":"Reported by service."}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/api/state" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				reads.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, "{"+snapshot+tc.extra+"}")
			}))
			t.Cleanup(server.Close)
			t.Setenv("APERTURE_URL", server.URL)
			t.Setenv("APERTURE_TOKEN", "synthetic")
			var out bytes.Buffer
			if err := RunCLI(t.Context(), t.TempDir(), []string{"state"}, &out); err != nil {
				t.Fatal(err)
			}
			var view struct {
				Capacity struct {
					domain.WorkspaceCapacity
					Source string `json:"source"`
				} `json:"capacity"`
			}
			if err := json.Unmarshal(out.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
			got := view.Capacity
			if reads.Load() != 1 || got.Max != 3 || got.Active != 1 || got.Reserved != 1 || got.Available != 2 || len(got.Holders) != 1 {
				t.Fatalf("one running session in attention, limit 3: got %+v, reads %d", got, reads.Load())
			}
			holder := got.Holders[0]
			if holder.SessionID != "wait" || holder.Control != "attention" || holder.Mine || holder.Reason == "" || strings.Contains(holder.Reason, "private detail") {
				t.Fatal("incorrect holder or private data reflected")
			}
			if tc.fromSessions {
				if got.Source != "sessions" {
					t.Error("derived capacity was not labeled")
				}
			} else if got.Source != "" || holder.Reason != "Reported by service." {
				t.Error("overwrote the server's capacity report")
			}
		})
	}
}

func TestCompactCapacityDoesNotGuessFromIncompleteState(t *testing.T) {
	stale := domain.WorkspaceCapacity{Max: 3, Active: 2, Reserved: 1, Available: 2}
	conflict := domain.WorkspaceCapacity{Max: 1, Available: 1, Holders: []domain.CapacityHolder{{SessionID: "waiting", Status: "running", Control: "attention"}}}
	for _, state := range []domain.WorkspaceState{
		{Settings: domain.WorkspaceSettings{MaxSessions: 3}},
		{Settings: domain.WorkspaceSettings{MaxSessions: -1}, Sessions: []domain.Session{}},
		{Settings: domain.WorkspaceSettings{MaxSessions: 3}, Sessions: []domain.Session{{ID: "s", Status: "unknown"}}},
		{Settings: domain.WorkspaceSettings{MaxSessions: 3}, Sessions: []domain.Session{{Status: "running"}}},
		{Settings: domain.WorkspaceSettings{MaxSessions: 3}, Sessions: []domain.Session{}, Capacity: stale},
		{Capacity: conflict},
		{Capacity: domain.WorkspaceCapacity{Max: 3, Available: 3}},
	} {
		if got := CompactState(state).(map[string]any)["capacity"]; got != nil {
			t.Errorf("incomplete state presented as a usable report: %+v", got)
		}
	}
}

func TestCompactCapacitySupportsUnlimitedAndLargeLimits(t *testing.T) {
	view := func(state domain.WorkspaceState) domain.WorkspaceCapacity {
		raw, err := json.Marshal(CompactState(state).(map[string]any)["capacity"])
		if err != nil {
			t.Fatal(err)
		}
		var capacity domain.WorkspaceCapacity
		if err := json.Unmarshal(raw, &capacity); err != nil {
			t.Fatal(err)
		}
		return capacity
	}
	unlimited := view(domain.WorkspaceState{Settings: domain.WorkspaceSettings{MaxSessions: 0}, Sessions: []domain.Session{}})
	if !unlimited.Unlimited || unlimited.Max != 0 || unlimited.Reserved != 0 {
		t.Fatalf("unlimited state was not reported: %+v", unlimited)
	}
	large := view(domain.WorkspaceState{Settings: domain.WorkspaceSettings{MaxSessions: 250}, Sessions: []domain.Session{}})
	if large.Unlimited || large.Max != 250 || large.Available != 250 {
		t.Fatalf("large explicit limit was not reported: %+v", large)
	}
	validUnlimited := domain.WorkspaceCapacity{Unlimited: true, Max: 0, Active: 0, Reserved: 0, Available: 0, Holders: []domain.CapacityHolder{}}
	if !consistentCapacity(validUnlimited) {
		t.Fatal("consistent unlimited capacity was rejected")
	}
}

func TestCapacityWaitRejectsInconsistentSnapshot(t *testing.T) {
	for _, reply := range []string{
		`{"capacity":{"max":0,"active":0,"reserved":0,"available":1}}`,
		`{"capacity":{"max":3,"active":2,"reserved":1,"available":2}}`,
		`{"capacity":{"max":3,"active":1,"reserved":3,"available":1}}`,
		`{"capacity":{"max":1,"active":0,"reserved":0,"available":1,"holders":[{"sessionId":"waiting","status":"running","control":"attention"}]}}`,
		`{"capacity":{"max":1,"active":0,"reserved":0,"available":1}}`,
		`{"capacity":{"max":3,"active":1,"reserved":1,"available":2,"holders":[]}}`,
		`{"capacity":{"max":3,"active":0,"reserved":1,"available":2,"holders":[{"sessionId":"unclassified"}]}}`,
		`{"capacity":{"max":3,"active":1,"reserved":1,"available":2,"holders":[{"sessionId":"opening","status":"starting"}]}}`,
		`{"capacity":{"max":3,"active":0,"reserved":2,"available":1,"holders":[{"sessionId":"duplicate","status":"starting"},{"sessionId":"duplicate","status":"starting"}]}}`,
	} {
		var calls atomic.Int32
		client := newCapacityTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			_, _ = io.WriteString(w, reply)
		})
		var out bytes.Buffer
		if err := runCapacity(t.Context(), client, []string{"--wait-ms", "1000"}, &out); err == nil || errors.Is(err, context.DeadlineExceeded) || out.Len() != 0 || calls.Load() != 1 {
			t.Errorf("inconsistent capacity satisfied or retried a wait: %v, %d requests", err, calls.Load())
		}
	}
}

func TestCompactCapacityKeepsOverLimitReservations(t *testing.T) {
	want := domain.WorkspaceCapacity{Max: 1, Active: 1, Reserved: 2, Available: 0, Holders: []domain.CapacityHolder{
		{SessionID: "current", Status: "running", Control: "agent", Mine: true},
		{SessionID: "closing", Status: "running", Control: "attention", Reason: "Cleanup is pending."},
	}}
	got, ok := CompactState(domain.WorkspaceState{Capacity: want}).(map[string]any)["capacity"].(domain.WorkspaceCapacity)
	if !ok || got.Reserved != 2 || got.Available != 0 || len(got.Holders) != 2 || !got.Holders[0].Mine {
		t.Fatal("a lowered limit or pending cleanup hid the service's reservation report")
	}
}
