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
			_, _ = io.WriteString(w, `{"capacity":{"max":1,"active":1,"reserved":1,"available":0,"holders":[]}}`)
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

func TestCapacityCLITimeoutAndCancellation(t *testing.T) {
	t.Run("occupied", func(t *testing.T) {
		client := newCapacityTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"capacity":{"max":1,"reserved":1}}`)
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
