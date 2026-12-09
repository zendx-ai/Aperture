package workspace_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"aperture/internal/api"
	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestHTTPInternalErrorsAreGenericAndServerFailures(t *testing.T) {
	dir := t.TempDir()
	w, e := workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	service, e := api.New(w, api.Options{DataDir: dir})
	if e != nil {
		t.Fatal(e)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapHuman(t, service, server.URL)
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec(`CREATE TRIGGER fail_profile BEFORE INSERT ON documents WHEN NEW.kind='profile' BEGIN SELECT RAISE(ABORT,'private database detail'); END;`); e != nil {
		t.Fatal(e)
	}
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/command", strings.NewReader(`{"type":"profile.create","input":{"name":"Fails"}}`))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 500 || strings.Contains(string(body), "private database detail") || !strings.Contains(string(body), `"code":"internal_error"`) {
		t.Fatalf("internal failure exposed: %d %s", res.StatusCode, body)
	}
}
func TestHTTPErrorTruncationPreservesUnicode(t *testing.T) {
	b := &outcomeBrowser{fakeBrowser: newFake(), failure: &workspace.Error{Code: "target_not_found", Message: strings.Repeat("界", 600) + "😀e\u0301", StatusCode: 409}}
	dir := t.TempDir()
	w, e := workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	service, e := api.New(w, api.Options{DataDir: dir})
	if e != nil {
		t.Fatal(e)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapHuman(t, service, server.URL)
	c := domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, RequestID: "unicode", Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/command", strings.NewReader(string(raw(c))))
	req.AddCookie(cookie)
	req.Header.Set("Content-Type", "application/json")
	res, e := http.DefaultClient.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	var problem struct {
		Error struct {
			Message     string `json:"message"`
			OperationID string `json:"operationId"`
		} `json:"error"`
	}
	if e = json.NewDecoder(res.Body).Decode(&problem); e != nil {
		t.Fatal(e)
	}
	if !utf8.ValidString(problem.Error.Message) || strings.ContainsRune(problem.Error.Message, '\uFFFD') || len(problem.Error.Message) > 1600 || problem.Error.OperationID == "" {
		t.Fatalf("invalid error outcome: %+v", problem)
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if state.Operations[0].ID != problem.Error.OperationID {
		t.Fatal("error operation cannot be inspected")
	}
	_, _ = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: q.Data.Session.ID}, human)
}

func TestUncodedRuntimeFailureReturnsInternalError(t *testing.T) {
	b := &outcomeBrowser{fakeBrowser: newFake(), failure: errors.New("private runtime detail")}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: q.Data.Session.ID, Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}, human)
	var problem *workspace.Error
	if !errors.As(e, &problem) || problem.Code != "internal_error" || problem.StatusCode != 500 || strings.Contains(problem.Message, "private runtime detail") {
		t.Fatalf("uncoded runtime error: %v", e)
	}
}

type readFailureBrowser struct{ *outcomeBrowser }

func (b *readFailureBrowser) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{}, b.failure
}
func (b *readFailureBrowser) Screenshot(context.Context, string) ([]byte, error) {
	return nil, b.failure
}
func (b *readFailureBrowser) Record(context.Context, string, bool) (*domain.RuntimeArtifact, error) {
	return nil, b.failure
}

func TestHTTPRuntimeErrorsMatchActAcrossReadCommands(t *testing.T) {
	for _, failure := range []struct {
		code   string
		status int
	}{{"PAGE_CLOSED", 409}, {"INVALID_FILE", 400}, {"PROXY_UNSUPPORTED", 400}, {"BROWSER_ACTION_FAILED", 400}} {
		t.Run(failure.code, func(t *testing.T) {
			b := &readFailureBrowser{outcomeBrowser: &outcomeBrowser{fakeBrowser: newFake(), failure: &browser.Error{Code: failure.code, Message: "The page closed. socks5://private-user:private-password@proxy.test:1080"}}}
			dir := t.TempDir()
			w, e := workspace.New(dir, b)
			if e != nil {
				t.Fatal(e)
			}
			defer w.Close()
			session := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
			service, e := api.New(w, api.Options{DataDir: dir})
			if e != nil {
				t.Fatal(e)
			}
			defer service.Close()
			server := httptest.NewServer(service.Handler())
			defer server.Close()
			cookie := bootstrapHuman(t, service, server.URL)
			for _, kind := range []string{"session.act", "session.observe", "session.screenshot", "session.record", "preview"} {
				c := domain.Command{Type: kind, SessionID: session.ID}
				if kind == "session.act" {
					c.Action = &domain.BrowserAction{Type: "click", Selector: "#target"}
				}
				if kind == "session.record" {
					enabled := true
					c.Enabled = &enabled
				}
				method, path, body := http.MethodPost, "/api/command", string(raw(c))
				if kind == "preview" {
					method, path, body = http.MethodGet, "/api/sessions/"+session.ID+"/preview.jpg", ""
				}
				req, _ := http.NewRequest(method, server.URL+path, strings.NewReader(body))
				req.AddCookie(cookie)
				req.Header.Set("Content-Type", "application/json")
				res, e := http.DefaultClient.Do(req)
				if e != nil {
					t.Fatal(e)
				}
				data, _ := io.ReadAll(res.Body)
				res.Body.Close()
				if res.StatusCode != failure.status || !strings.Contains(string(data), `"code":"`+strings.ToLower(failure.code)+`"`) {
					t.Errorf("%s: %d %s", kind, res.StatusCode, data)
				}
				if strings.Contains(string(data), "private-user") || strings.Contains(string(data), "private-password") {
					t.Errorf("%s exposed credentials: %s", kind, data)
				}
			}
		})
	}
}

func TestActLogsUncodedFailureOnceWithoutProxyCredentials(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	b := &outcomeBrowser{fakeBrowser: newFake(), failure: errors.New("unique runtime failure socks5://private-user:private-password@proxy.test:1080")}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	session := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: session.ID, Action: &domain.BrowserAction{Type: "click", Selector: "#target"}}, human)
	if code(e) != "internal_error" {
		t.Fatal(e)
	}
	if got := strings.Count(logs.String(), "unique runtime failure"); got != 1 {
		t.Fatalf("failure logged %d times: %s", got, logs.String())
	}
	if strings.Contains(logs.String(), "private-user") || strings.Contains(logs.String(), "private-password") {
		t.Fatal("logs exposed credentials")
	}
}

func TestHTTPCheckpointRestoreOptionalName(t *testing.T) {
	dir := t.TempDir()
	w, e := workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Original"})}, human).Data.Profile
	checkpoint := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: profile.ID}, human).Data.Checkpoint
	service, e := api.New(w, api.Options{DataDir: dir})
	if e != nil {
		t.Fatal(e)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapHuman(t, service, server.URL)
	for _, name := range []*string{nil, new(""), new("   "), new(strings.Repeat("x", 101))} {
		c := map[string]any{"type": "checkpoint.restore", "checkpointId": checkpoint.ID}
		if name != nil {
			c["name"] = *name
		}
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/api/command", strings.NewReader(string(raw(c))))
		req.AddCookie(cookie)
		req.Header.Set("Content-Type", "application/json")
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if name == nil {
			if res.StatusCode != 200 || !strings.Contains(string(body), `"name":"Original restored"`) {
				t.Errorf("default restore: %d %s", res.StatusCode, body)
			}
		} else if res.StatusCode != 400 || !strings.Contains(string(body), `"code":"validation_error"`) || !strings.Contains(string(body), "name") {
			t.Errorf("present invalid name: %d %s", res.StatusCode, body)
		}
	}
}
