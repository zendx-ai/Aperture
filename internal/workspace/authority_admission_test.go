package workspace_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func awaitAuthority(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out: %s", what)
	}
}

func TestRevokedHTTPAdmissionCannotEnqueueRun(t *testing.T) {
	for _, operation := range []string{"run.start", "run.repeat", "run.resume"} {
		for _, revocation := range []string{"rotate", "revoke"} {
			t.Run(operation+"/"+revocation, func(t *testing.T) {
				dir := t.TempDir()
				b := &collectingBrowser{fakeBrowser: newFake()}
				w, err := workspace.New(dir, b)
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				entered, release := make(chan struct{}), make(chan struct{})
				var releaseOnce sync.Once
				releaseGate := func() { releaseOnce.Do(func() { close(release) }) }
				workspace.SetAuthoritySchedulingForTest(w, func(c domain.Command) {
					if c.RequestID == "delayed" {
						close(entered)
						<-release
					}
				}, nil, nil, nil)
				profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Admission"})}, human).Data.Profile
				task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Admission", "config": taskConfig(profile.ID)})}, human).Data.Task
				service, err := api.New(w, api.Options{DataDir: dir})
				if err != nil {
					t.Fatal(err)
				}
				defer service.Close()
				tokenBytes, err := os.ReadFile(filepath.Join(dir, "agent-token"))
				if err != nil {
					t.Fatal(err)
				}
				original := strings.TrimSpace(string(tokenBytes))
				server := httptest.NewServer(service.Handler())
				defer server.Close()
				defer releaseGate()
				cookie := bootstrapHuman(t, service, server.URL)
				send := func(path string, c any, humanRequest bool) (int, []byte) {
					data, _ := json.Marshal(c)
					request, _ := http.NewRequest("POST", server.URL+path, bytes.NewReader(data))
					request.Header.Set("Content-Type", "application/json")
					if humanRequest {
						request.AddCookie(cookie)
					} else {
						request.Header.Set("Authorization", "Bearer "+original)
						request.Header.Set("X-Aperture-Client", "same-agent")
					}
					response, err := http.DefaultClient.Do(request)
					if err != nil {
						t.Error(err)
						return 0, nil
					}
					defer response.Body.Close()
					body, _ := io.ReadAll(response.Body)
					return response.StatusCode, body
				}
				command := domain.Command{Type: operation, TaskID: task.ID, RequestID: "delayed"}
				baseline := 0
				heldSession := ""
				if operation == "run.resume" {
					heldSession = run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human).Data.Session.ID
				}
				if operation != "run.start" {
					status, body := send("/api/command", domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "seed"}, false)
					if status != 200 {
						t.Fatalf("seed: %d %s", status, body)
					}
					var seeded domain.CommandResult
					json.Unmarshal(body, &seeded)
					if operation == "run.repeat" {
						waitRun(t, w, seeded.Data.Run.ID, "completed")
					} else {
						paused := run(t, w, domain.Command{Type: "run.pause", RunID: seeded.Data.Run.ID, RequestID: "seed-pause"}, human).Data.Run
						command.Input = raw(map[string]any{"expectedEpoch": paused.Epoch})
					}
					command.RunID = seeded.Data.Run.ID
					command.TaskID = ""
					baseline = 1
				}
				b.mu.Lock()
				launches, captures := len(b.launches), b.captures
				b.mu.Unlock()
				finished := make(chan int, 1)
				go func() { status, _ := send("/api/command", command, false); finished <- status }()
				awaitAuthority(t, entered, "old request admission")
				status, body := send("/api/connection/tokens/default/"+revocation, map[string]any{}, true)
				releaseGate()
				if status != 200 {
					t.Fatalf("revocation: %d %s", status, body)
				}
				select {
				case status = <-finished:
					if status == 200 {
						t.Fatal("revoked request succeeded")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("request did not finish")
				}
				got := run(t, w, domain.Command{Type: "run.list"}, human).Data.Runs
				if got.Total != baseline {
					t.Fatalf("revoked admission saved autonomous run: %+v", got)
				}
				b.mu.Lock()
				unchanged := len(b.launches) == launches && b.captures == captures
				b.mu.Unlock()
				if !unchanged {
					t.Fatal("revoked admission performed browser work")
				}
				if revocation == "rotate" {
					var rotated struct {
						Token string `json:"token"`
					}
					if err = json.Unmarshal(body, &rotated); err != nil || rotated.Token == "" {
						t.Fatal("replacement token missing", err)
					}
					if heldSession != "" {
						run(t, w, domain.Command{Type: "session.stop", SessionID: heldSession}, human)
					}
					original = rotated.Token
					status, body = send("/api/command", domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "new-secret"}, false)
					if status != 200 {
						t.Fatalf("new secret was over-fenced: %d %s", status, body)
					}
					var fresh domain.CommandResult
					if err = json.Unmarshal(body, &fresh); err != nil || fresh.Data.Run == nil {
						t.Fatal("replacement run missing", err)
					}
					waitRun(t, w, fresh.Data.Run.ID, "completed")
				}
			})
		}
	}
}

func TestRevocationCancelsRunCommittedBeforeScan(t *testing.T) {
	b := &collectingBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Committed"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Committed", "config": taskConfig(profile.ID)})}, human).Data.Task
	// A human-held Session reserves the Profile, keeping this Run queued
	// without relying on the admission ticker's relative timing.
	run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
	p := domain.Principal{Kind: "agent", ID: "owner", CredentialID: "revoked"}
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, p).Data.Run
	if err = w.RevokeCredential(context.Background(), p.CredentialID); err != nil {
		t.Fatal(err)
	}
	got := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
	if got.Status != "cancelled" {
		t.Fatalf("committed run escaped revocation: %+v", got)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.launches) != 1 || b.captures != 0 {
		t.Fatal("cancelled queue performed browser work")
	}
}

func TestCancelledAdmittedRunControlDoesNotChangeAuthority(t *testing.T) {
	for _, operation := range []string{"run.pause", "run.cancel", "run.resume"} {
		t.Run(operation, func(t *testing.T) {
			b := &collectingBrowser{fakeBrowser: newFake()}
			w, err := workspace.New(t.TempDir(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			releaseGate := func() { releaseOnce.Do(func() { close(release) }) }
			defer releaseGate()
			workspace.SetAuthoritySchedulingForTest(w, func(c domain.Command) {
				if c.RequestID == "delayed-control" {
					close(entered)
					<-release
				}
			}, nil, nil, nil)
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cancelled control"})}, human).Data.Profile
			run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
			task := run(t, w, domain.Command{Type: "task.save", RequestID: "save", Input: raw(map[string]any{"name": "Cancelled control", "config": taskConfig(profile.ID)})}, human).Data.Task
			r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
			paused := run(t, w, domain.Command{Type: "run.pause", RunID: r.ID, RequestID: "pause"}, human).Data.Run
			command := domain.Command{Type: operation, RunID: r.ID, RequestID: "delayed-control"}
			if operation == "run.resume" {
				command.Input = raw(map[string]any{"expectedEpoch": paused.Epoch})
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			finished := make(chan error, 1)
			go func() { _, e := w.Execute(ctx, command, human); finished <- e }()
			awaitAuthority(t, entered, "delayed run control")
			cancel()
			releaseGate()
			select {
			case e := <-finished:
				if e != context.Canceled {
					t.Fatalf("cancelled admission did not reject context: %v", e)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("control did not complete")
			}
			got := run(t, w, domain.Command{Type: "run.get", RunID: r.ID}, human).Data.Run
			if got.Status != paused.Status || got.Epoch != paused.Epoch {
				t.Fatalf("cancelled control changed authority: before=%+v after=%+v", paused, got)
			}
		})
	}
}
