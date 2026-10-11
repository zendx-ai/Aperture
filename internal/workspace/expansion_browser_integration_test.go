package workspace_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// Parent-run qualification only. Implementers must exclude this test because it launches Chromium.
func TestRealActDispatchClassification(t *testing.T) {
	if os.Getenv("APERTURE_TEST_DISPATCH_CLASSIFICATION") != "1" {
		t.Skip("parent-run browser qualification requires explicit opt-in")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<input id="first"><input id="second"><button id="button">Click</button><button id="hidden" style="display:none">Hidden</button><button id="disabled" disabled>Disabled</button><button id="covered" style="position:fixed;left:0;top:0;width:80px;height:30px">Covered</button><div style="position:fixed;left:0;top:0;width:80px;height:30px;z-index:10">Overlay</div><input id="focus-trap" onfocus="document.querySelector('#second').focus()"><script>document.querySelector('#first').addEventListener('input',()=>document.querySelector('#second').focus())</script>`))
	}))
	defer site.Close()
	dir := t.TempDir()
	w, e := workspace.New(dir, browser.New(dir))
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Dispatch evidence", "startUrl": site.URL, "interaction": "instant"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID, Headless: new(true)}, human).Data.Session
	// Expired references reject before input.
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: s.ID, RequestID: "expired", Action: &domain.BrowserAction{Type: "click", Ref: "expired-reference", Revision: new(0)}}, human)
	if code(e) != "stale_observation" {
		t.Fatalf("expired reference: %v", e)
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if state.Operations[0].Status != "failed" {
		t.Fatalf("pre-dispatch receipt: %+v", state.Operations[0])
	}
	// Scroll and focus preparation do not turn rejected clicks or fills uncertain.
	for _, mode := range []domain.InputMode{"instant", "natural"} {
		run(t, w, domain.Command{Type: "session.pacing", SessionID: s.ID, InputMode: mode}, human)
		for _, target := range []string{"#hidden", "#disabled", "#covered", "#focus-trap"} {
			action := &domain.BrowserAction{Type: "click", Selector: target}
			if target == "#focus-trap" {
				action.Type, action.Text = "fill", "value"
			}
			_, err := w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: s.ID, RequestID: string(mode) + target, Action: action}, human)
			var receipt interface{ OperationIDValue() string }
			if !errors.As(err, &receipt) || receipt.OperationIDValue() == "" {
				t.Fatalf("missing failed receipt for %s/%s: %v", mode, target, err)
			}
			state, e := w.State(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			found := false
			for _, op := range state.Operations {
				if op.ID == receipt.OperationIDValue() {
					found = true
					if op.Status != "failed" {
						t.Fatalf("%s/%s rejected before input: %+v", mode, target, op)
					}
				}
			}
			if !found {
				t.Fatal("rejected action receipt was omitted")
			}
		}
	}
	run(t, w, domain.Command{Type: "session.pacing", SessionID: s.ID, InputMode: "instant"}, human)

	// The first character moves focus, so the next character must fail after an effect.
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: s.ID, RequestID: "partial-type", Action: &domain.BrowserAction{Type: "type", Selector: "#first", Text: "ab"}}, human)
	if code(e) != "stale_observation" {
		t.Fatalf("partial type: %v", e)
	}
	state, e = w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, op := range state.Operations {
		if op.Status == "uncertain" {
			found = true
		}
	}
	if !found {
		t.Fatalf("post-dispatch receipt missing: %+v", state.Operations)
	}
}
