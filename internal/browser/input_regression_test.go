package browser

import (
	"aperture/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
			capture, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#events"})
			if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "[]" {
				t.Fatalf("file rejection dispatched focus or input: %+v %v", capture.Records, err)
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
			capture, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#selected"})
			if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "b" {
				t.Fatalf("select result: %+v %v", capture.Records, err)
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
			capture, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#events"})
			if err != nil || len(capture.Records) != 1 {
				t.Fatalf("select events: %+v %v", capture.Records, err)
			}
			var events [][]json.RawMessage
			if err = json.Unmarshal([]byte(capture.Records[0].Text), &events); err != nil || capture.Records[0].Text != `[["input",["a","b"]],["change",["a","b"]]]` {
				t.Fatalf("select events or multiple selection changed: %s %v", capture.Records[0].Text, err)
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

func TestFillFocusReplacementRefusesBeforeInsert(t *testing.T) {
	r, id, ctx := inputRegressionSession(t, "instant", `<input id="draft" onfocus="const next=document.createElement('input');next.id='other';this.replaceWith(next);next.focus()"><script>window.addEventListener('input',()=>document.body.dataset.mutated='1',true)</script>`)
	err := r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "leaked"})
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || (coded.CodeValue() != "stale_observation" && coded.CodeValue() != "STALE_OBSERVATION" && coded.CodeValue() != "target_not_found") {
		t.Fatalf("fill accepted or returned unexpected error on focus-replaced input: %v", err)
	}
	ev, evErr := r.Evaluate(ctx, id, domain.EvaluateInput{Expression: `({otherExists:Boolean(document.querySelector('#other')),val:document.querySelector('#other')?.value||'',mutated:document.body.dataset.mutated||''})`})
	if evErr != nil || !strings.Contains(string(ev.Value), `"otherExists":true`) || !strings.Contains(string(ev.Value), `"val":""`) || !strings.Contains(string(ev.Value), `"mutated":""`) {
		t.Fatalf("replacement missing or received inserted text: %+v %v", ev, evErr)
	}
}

func TestClickHoverOverlayRefusesPress(t *testing.T) {
	r, id, ctx := inputRegressionSession(t, "instant", `<style>#wrap{position:relative;display:inline-block}#wrap:hover #shield{display:block}#shield{display:none;position:fixed;inset:0;z-index:10}</style><div id="wrap"><button id="target" onclick="document.querySelector('#receipt').textContent='WRONG'">Target</button><div id="shield" onclick="document.querySelector('#shield-receipt').textContent='HIT'"></div></div><p id="receipt">clean</p><p id="shield-receipt">clean</p>`)
	err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#target"})
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "target_not_found") {
		t.Fatalf("hover overlay did not reject click: %v", err)
	}
	for _, sel := range []string{"#receipt", "#shield-receipt"} {
		capture, extErr := r.Extract(ctx, id, domain.ExtractInput{Selector: sel})
		if extErr != nil || len(capture.Records) != 1 || capture.Records[0].Text != "clean" {
			t.Fatalf("hover overlay click altered %s: %+v %v", sel, capture.Records, extErr)
		}
	}
}

func TestNavigateClientRedirectAndDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><script>location.replace('/dest')</script><p>bounce</p>`)
		case "/meta":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><meta http-equiv="refresh" content="0;url=/dest"><p>meta</p>`)
		case "/dest":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><title>Landed</title><p id="landed">arrived</p>`)
		case "/download":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="report.txt"`)
			_, _ = io.WriteString(w, "report payload")
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><title>Home</title><p>home</p>`)
		}
	}))
	t.Cleanup(server.Close)
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	t.Cleanup(cancel)
	id := "nav-redirect-download"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Interaction: "instant", StartURL: server.URL + "/"}, func(in *domain.RuntimeLaunch) {
		in.Run = true
		in.AllowedOrigins = []string{server.URL}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/start", "/meta"} {
		navCtx, navCancel := context.WithTimeout(ctx, 5*time.Second)
		err := r.Act(navCtx, id, domain.BrowserAction{Type: "navigate", URL: server.URL + path})
		navCancel()
		if err != nil {
			t.Fatalf("navigate %s failed: %v", path, err)
		}
		capture, extErr := r.Extract(ctx, id, domain.ExtractInput{Selector: "#landed"})
		if extErr != nil || len(capture.Records) != 1 || capture.Records[0].Text != "arrived" {
			t.Fatalf("navigate %s landing mismatch: %+v %v", path, capture.Records, extErr)
		}
		navCtx, navCancel = context.WithTimeout(ctx, 5*time.Second)
		err = r.Act(navCtx, id, domain.BrowserAction{Type: "navigate", URL: server.URL + "/"})
		navCancel()
		if err != nil {
			t.Fatalf("reset navigate failed: %v", err)
		}
	}
	dlCtx, dlCancel := context.WithTimeout(ctx, 5*time.Second)
	err = r.Act(dlCtx, id, domain.BrowserAction{Type: "navigate", URL: server.URL + "/download"})
	dlCancel()
	if err != nil {
		t.Fatalf("download navigate failed: %v", err)
	}
}

func TestCheckedClickRevalidatesTheHitPoint(t *testing.T) {
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			rt, id, ctx := inputRegressionSession(t, mode, `<!doctype html>
      <style>button{position:absolute;left:80px;top:100px;width:160px;height:50px}</style>
      <button id="other">Other</button><button id="target">Approved</button>
      <p id="receipt">untouched</p>
      <script>window.onmousedown=event=>document.getElementById("receipt").textContent=event.target.id</script>`)
			session, err := rt.get(id)
			if err != nil {
				t.Fatal(err)
			}
			checked := false
			ctx = domain.WithClickCheck(ctx, func(ctx context.Context, pageID string) error {
				p, err := session.current(pageID)
				if err != nil {
					return err
				}
				checked = true
				// Reflow during the last form read leaves the node in the same
				// document but places a different button at the former coordinates.
				_, err = p.page.Context(ctx).Eval(`() => document.getElementById("target").style.left = "400px"`)
				return err
			})
			err = rt.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#target"})
			var coded interface{ CodeValue() string }
			if !checked || !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "target_not_found") {
				t.Fatalf("moved target was not rejected after validation, checked=%v err=%v", checked, err)
			}
			capture, err := rt.Extract(ctx, id, domain.ExtractInput{Selector: "#receipt"})
			if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "untouched" {
				t.Fatalf("unexpected press after reflow: %v %v", capture.Records, err)
			}
		})
	}
}
