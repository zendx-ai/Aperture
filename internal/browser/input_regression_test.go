package browser

import (
	"aperture/internal/domain"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func inputRegressionSession(t *testing.T, mode domain.InteractionMode, markup string) (*Runtime, string, context.Context) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, markup)
	}))
	t.Cleanup(server.Close)
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	t.Cleanup(cancel)
	id := "input-regression"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Interaction: mode, StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return r, id, ctx
}

func TestFillFileControlRejectsBeforeDispatch(t *testing.T) {
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			r, id, ctx := inputRegressionSession(t, mode, `<input id="file" type="file"><p id="events">[]</p><script>const events=[];for(const type of ['focus','keydown','keyup','input','change'])document.addEventListener(type,e=>{events.push(type);document.querySelector('#events').textContent=JSON.stringify(events)},true)</script>`)
			err := r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#file", Text: "abc"})
			if ownerErrorCode(err) != "INVALID_FILE" {
				t.Errorf("file fill: %v", err)
			}
			rows, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#events"})
			if err != nil || len(rows) != 1 || rows[0].Text != "[]" {
				t.Fatalf("file rejection dispatched focus or input: %+v %v", rows, err)
			}
		})
	}
}

func TestSelectFillUsesCurrentContextForStoredReference(t *testing.T) {
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			r, id, ctx := inputRegressionSession(t, mode, `<select id="choice"><option value="a">A</option><option value="b">B</option></select><p id="selected">a</p><script>document.querySelector('#choice').addEventListener('change',e=>document.querySelector('#selected').textContent=e.target.value)</script>`)
			ob, err := r.Observe(ctx, id, "")
			if err != nil {
				t.Fatal(err)
			}
			var ref string
			for _, el := range ob.Elements {
				if el.Tag == "select" {
					ref = el.Ref
				}
			}
			if ref == "" {
				t.Fatal("select reference missing")
			}
			time.Sleep(3200 * time.Millisecond)
			action, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if err = r.Act(action, id, domain.BrowserAction{Type: "select", Ref: ref, Revision: &ob.Revision, Values: new([]string{"b"})}); err != nil {
				t.Fatalf("expired observation context affected action: %v", err)
			}
			rows, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#selected"})
			if err != nil || len(rows) != 1 || rows[0].Text != "b" {
				t.Fatalf("select result: %+v %v", rows, err)
			}
		})
	}
}

func TestSelectFillDoesNotWaitForPageRAF(t *testing.T) {
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			r, id, ctx := inputRegressionSession(t, mode, `<select id="choice" multiple><option value="a" selected>A</option><option value="b">B</option></select><p id="events">[]</p><script>window.stalledFrames=[];window.resumeFrames=()=>{window.requestAnimationFrame=window.originalRAF;for(const cb of window.stalledFrames)cb(performance.now());window.stalledFrames=[]};window.originalRAF=window.requestAnimationFrame;window.requestAnimationFrame=cb=>{window.stalledFrames.push(cb);return 0};const events=[];for(const type of ['input','change'])document.addEventListener(type,e=>{events.push([type,Array.from(e.target.selectedOptions).map(o=>o.value)]);document.querySelector('#events').textContent=JSON.stringify(events)})</script>`)
			session, err := r.get(id)
			if err != nil {
				t.Fatal(err)
			}
			page, err := session.current("")
			if err != nil {
				t.Fatal(err)
			}
			// Resume the stalled callbacks after the action deadline so a broken
			// Rod root-page context yields a failing assertion instead of hanging.
			resume := time.AfterFunc(3*time.Second, func() { _, _ = page.page.Eval(`()=>window.resumeFrames()`) })
			defer resume.Stop()
			action, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			if err := r.Act(action, id, domain.BrowserAction{Type: "select", Selector: "#choice", Values: new([]string{"a", "b"})}); err != nil {
				t.Fatalf("select waited for page RAF: %v", err)
			}
			rows, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#events"})
			if err != nil || len(rows) != 1 {
				t.Fatalf("select events: %+v %v", rows, err)
			}
			var events [][]json.RawMessage
			if err = json.Unmarshal([]byte(rows[0].Text), &events); err != nil || rows[0].Text != `[["input",["a","b"]],["change",["a","b"]]]` {
				t.Fatalf("select events or multiple selection changed: %s %v", rows[0].Text, err)
			}
		})
	}
}

func TestVerifySelectorRequiresOpacityVisibility(t *testing.T) {
	r, id, ctx := inputRegressionSession(t, "instant", `<p id="receipt" style="opacity:0">Receipt present</p><button id="show" onclick="document.querySelector('#receipt').style.opacity='1'">Show</button>`)
	zero := 0
	hidden, err := r.Verify(ctx, id, domain.Verification{Selector: "#receipt", Text: "Receipt present", TimeoutMS: &zero})
	if err != nil || hidden.Confirmed {
		t.Errorf("transparent selector verified: %+v %v", hidden, err)
	}
	text, err := r.Verify(ctx, id, domain.Verification{Text: "Receipt present", TimeoutMS: &zero})
	if err != nil || !text.Confirmed {
		t.Fatalf("selector-free verification changed: %+v %v", text, err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#show"}); err != nil {
		t.Fatal(err)
	}
	shown, err := r.Verify(ctx, id, domain.Verification{Selector: "#receipt", Text: "Receipt present", TimeoutMS: &zero})
	if err != nil || !shown.Confirmed {
		t.Fatalf("visible receipt not verified: %+v %v", shown, err)
	}
}
