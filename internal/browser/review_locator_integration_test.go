package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

// Written only by the implementer. The parent runs the real-browser batch.
func TestIsolatedLocatorInputByReferenceAndSelector(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><button id="click" onclick="document.querySelector('#receipt').textContent=String(++window.clicks)"><span>Submit</span></button><p id="receipt"></p><input id="draft"><select id="choice"><option value="one">One</option><option value="two">Two</option></select><p id="hover" onmouseenter="document.querySelector('#hoverReceipt').textContent='Hovered'">Hover target</p><p id="hoverReceipt"></p><script>window.clicks=0;window.requestAnimationFrame=()=>0</script>`)
	}))
	defer site.Close()
	for _, mode := range []domain.InputMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			root := t.TempDir()
			prepareTestDirectories(t, root)
			ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
			defer cancel()
			id := uuid.NewString()
			r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: domain.InteractionMode(mode), StartURL: site.URL})
			if err != nil {
				t.Fatal(err)
			}
			ob, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true)})
			if err != nil {
				t.Fatal(err)
			}
			var ref string
			for _, el := range ob.Elements {
				if el.Name == "Submit" {
					ref = el.Ref
				}
			}
			if ref == "" {
				t.Fatal("button reference missing")
			}
			for _, action := range []domain.BrowserAction{{Type: "click", Ref: ref}, {Type: "click", Selector: "#click"}, {Type: "fill", Selector: "#draft", Text: "Hello"}, {Type: "type", Selector: "#draft", Text: " World"}, {Type: "hover", Selector: "#hover"}, {Type: "select", Selector: "#choice", Values: new([]string{"two"})}} {
				if err := r.Act(ctx, id, action, domain.InputPolicy{Mode: mode}); err != nil {
					t.Fatalf("%s: %v", action.Type, err)
				}
			}
			for selector, text := range map[string]string{"#receipt": "2", "#hoverReceipt": "Hovered"} {
				verified, err := r.Verify(ctx, id, domain.Verification{Selector: selector, Text: text})
				if err != nil || !verified.Confirmed {
					t.Fatalf("%s: %+v %v", selector, verified, err)
				}
			}
			after, err := r.Observe(ctx, id, "", domain.ObserveOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var draft, selected bool
			for _, el := range after.Elements {
				draft = draft || el.Value == "Hello World"
				selected = selected || el.Value == "two"
			}
			if !draft || !selected {
				t.Fatalf("input did not reach isolated targets: %+v", after.Elements)
			}
			var draftRef string
			for _, el := range after.Elements {
				if el.Tag == "input" {
					draftRef = el.Ref
				}
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Ref: draftRef, Text: ""}, domain.InputPolicy{Mode: mode}); err != nil {
				t.Fatalf("empty fill: %v", err)
			}
			cleared, err := r.Observe(ctx, id, "", domain.ObserveOptions{Scope: &domain.ObservationScope{Ref: draftRef}})
			if err != nil || len(cleared.Elements) != 1 || cleared.Elements[0].Value != "" {
				t.Fatalf("empty fill did not clear the field: %+v %v", cleared, err)
			}
		})
	}
}

func TestIsolatedLocatorClickWithDifferentRootAndFrameScroll(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/frame" {
			fmt.Fprint(w, `<button style="margin-top:2500px" onclick="document.querySelector('#receipt').textContent=String(++window.clicks)"><span>Submit</span></button><p id="receipt"></p><script>window.clicks=0</script>`)
			return
		}
		fmt.Fprint(w, `<iframe id="frame" src="/frame" style="margin-top:900px;width:800px;height:180px"></iframe>`)
	}))
	defer site.Close()
	for _, mode := range []domain.InputMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			root := t.TempDir()
			prepareTestDirectories(t, root)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			id := uuid.NewString()
			r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: site.URL})
			if err != nil {
				t.Fatal(err)
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button", Frames: []string{"#frame"}}, domain.InputPolicy{Mode: mode}); err != nil {
				t.Fatalf("scrolled selector: %v", err)
			}
			ob, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true)})
			if err != nil {
				t.Fatal(err)
			}
			var ref string
			for _, el := range ob.Elements {
				if el.Name == "Submit" {
					ref = el.Ref
				}
			}
			if ref == "" {
				t.Fatal("scrolled frame reference missing")
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: ref}, domain.InputPolicy{Mode: mode}); err != nil {
				t.Fatalf("scrolled reference: %v", err)
			}
			verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#receipt", Frames: []string{"#frame"}, Text: "2"})
			if err != nil || !verified.Confirmed {
				t.Fatalf("scrolled click count: %+v %v", verified, err)
			}
		})
	}
}

func TestExcludedFrameLocatorsDoNotUseScopeViolation(t *testing.T) {
	requireNativeChrome(t)
	child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<button>Outside</button>`)
	}))
	defer child.Close()
	url := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<button>Allowed</button><iframe id="excluded" src="%s"></iframe>`, url)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetRunScope(ctx, id, []string{site.URL}); err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button", Frames: []string{"#excluded"}}); reviewBrowserCode(err) != "frame_out_of_scope" {
		t.Fatalf("excluded locator: %v", err)
	}
	if _, err = r.DraftDigest(ctx, id, domain.Locator{Selector: "button", Frames: []string{"#excluded"}}); reviewBrowserCode(err) != "frame_out_of_scope" {
		t.Fatalf("excluded draft: %v", err)
	}
	ob, err := r.Observe(ctx, id, "", domain.ObserveOptions{})
	if err != nil || ob.Coverage == nil || len(ob.Coverage.ExcludedOrigins) != 1 {
		t.Fatalf("allowed top remains observable: %+v %v", ob, err)
	}
}

func reviewBrowserCode(err error) string {
	var coded interface{ CodeValue() string }
	if errors.As(err, &coded) {
		return strings.ToLower(coded.CodeValue())
	}
	return ""
}

func TestCancelledLocatorInputRetainsLiveReference(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<p id="moved"></p><button style="position:fixed;right:20px;bottom:20px" onclick="document.querySelector('#receipt').textContent='Clicked'">Submit</button><p id="receipt"></p><script>document.addEventListener('mousemove',()=>document.querySelector('#moved').textContent='Moved')</script>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	ob, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	var ref string
	for _, el := range ob.Elements {
		if el.Name == "Submit" {
			ref = el.Ref
		}
	}
	if ref == "" {
		t.Fatal("button missing")
	}
	actionCtx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() {
		done <- r.Act(actionCtx, id, domain.BrowserAction{Type: "click", Ref: ref}, domain.InputPolicy{Mode: "natural"})
	}()
	verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#moved", Text: "Moved", TimeoutMS: new(3000)})
	if err != nil || !verified.Confirmed {
		t.Fatalf("pointer never moved: %+v %v", verified, err)
	}
	stop()
	if err := <-done; err == nil {
		t.Fatal("cancellation arrived after the press")
	}
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: ref}, domain.InputPolicy{Mode: "instant"}); err != nil {
		t.Fatalf("cancellation invalidated a live reference: %v", err)
	}
}

func TestObservationBoundsHostileMetadataAndKeepsLatestDiff(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><button onclick="for(const e of document.querySelectorAll('.huge'))e.setAttribute('role','r'.repeat(1024*1024));document.title='t'.repeat(1024*1024)">Expand metadata</button><button onclick="for(const e of document.querySelectorAll('.huge'))e.setAttribute('role','small')">Reset metadata</button><script>for(let i=0;i<6;i++){const e=document.createElement('x-'+ 'a'.repeat(100));e.className='huge';e.textContent='Record '+i;document.body.append(e)}</script>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Observe(ctx, id, "", domain.ObserveOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button:first-of-type"}); err != nil {
		t.Fatal(err)
	}
	expanded, err := r.Observe(ctx, id, "", domain.ObserveOptions{Diff: new(true), ToFile: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if expanded.Diff == nil || expanded.CacheStatus != "cached" && expanded.CacheStatus != "diff_uncached" {
		t.Fatalf("uncached diff lost its kind: %+v", expanded)
	}
	if len(expanded.Title) > 500 {
		t.Fatalf("unbounded title: %d", len(expanded.Title))
	}
	for _, el := range append(expanded.Diff.Added, expanded.Diff.Changed...) {
		if len(el.Role) > 64 || len(el.Tag) > 64 {
			t.Fatalf("unbounded element role=%d tag=%d", len(el.Role), len(el.Tag))
		}
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button:nth-of-type(2)"}); err != nil {
		t.Fatal(err)
	}
	reset, err := r.Observe(ctx, id, "", domain.ObserveOptions{Diff: new(true)})
	if err != nil || expanded.CacheStatus == "cached" && reset.BaseID != expanded.SnapshotID || expanded.CacheStatus == "diff_uncached" && reset.Baseline != "missing" {
		t.Fatalf("compared to an older snapshot: %+v %v", reset, err)
	}
}

func TestObservationSurvivesChildDocumentChurn(t *testing.T) {
	requireNativeChrome(t)
	child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<button>Child record</button><script>setTimeout(()=>location.replace(location.pathname==='/'?'/next':'/'),20)</script>`)
	}))
	defer child.Close()
	url := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<p>Root stays available</p><iframe src="%s"></iframe>`, url)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		ob, err := r.Observe(ctx, id, "", domain.ObserveOptions{})
		if err != nil || !strings.Contains(ob.Text, "Root stays available") || ob.Coverage == nil {
			t.Fatalf("child unavailability lost the root snapshot: %+v %v", ob, err)
		}
		for _, gap := range ob.Coverage.UnavailableFrames {
			if len(gap.Path) == 0 || gap.Reason == "" {
				t.Fatalf("unidentified coverage gap: %+v", gap)
			}
		}
	}
}

func TestConcurrentObservationAndInputKeepLiveReferences(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<button onclick="document.querySelector('#count').textContent=String(++window.clicks)">Submit</button><p id="count">0</p><script>window.clicks=0</script>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	first, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true)})
	if err != nil || len(first.Elements) != 1 {
		t.Fatalf("initial button: %+v %v", first, err)
	}
	ref := first.Elements[0].Ref
	var workers sync.WaitGroup
	errors := make(chan error, 5)
	for range 4 {
		workers.Go(func() {
			for range 8 {
				ob, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true)})
				if err != nil {
					errors <- err
					return
				}
				if len(ob.Elements) != 1 || ob.Elements[0].Ref != ref {
					errors <- fmt.Errorf("unchanged button lost its reference")
					return
				}
			}
		})
	}
	workers.Go(func() {
		for range 8 {
			if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: ref}); err != nil {
				errors <- err
				return
			}
		}
	})
	workers.Wait()
	close(errors)
	for err := range errors {
		t.Fatal(err)
	}
	verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#count", Text: "8"})
	if err != nil || !verified.Confirmed {
		t.Fatalf("serial input lost clicks during concurrent observation: %+v %v", verified, err)
	}
}
