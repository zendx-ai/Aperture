package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestReviewedFillStopsWhenFocusOrSensitivityChanges(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Ready</title>
		<input aria-label="Reclassified" onfocus="this.autocomplete='one-time-code'" onkeyup="document.title='Unexpected release'">
		<input aria-label="Select" onkeydown="if(event.key.toLowerCase()==='a'){other.focus();other.select();document.title='Moved'}">
		<input aria-label="Shift" onkeydown="if(event.key==='Shift'){other.focus();document.title='Shift moved'}">
		<input id="other" type="password" value="synthetic" oninput="document.title='Wrong field'">`)
	}))
	ctx = domain.HumanInputContext(ctx)
	for _, test := range []struct {
		field, title string
		alreadySent  bool
	}{{"Reclassified", "Ready", false}, {"Select", "Moved", true}, {"Shift", "Shift moved", true}} {
		t.Run(test.field, func(t *testing.T) {
			o, err := r.Observe(ctx, id, "")
			if err != nil {
				t.Fatal(err)
			}
			var ref string
			for _, el := range o.Elements {
				if el.Name == test.field {
					ref = el.Ref
				}
			}
			if ref == "" || o.SnapshotID == "" {
				t.Fatal("missing fixture control")
			}
			guarded := domain.WithExpectedTarget(ctx, domain.ExpectedTarget{PageID: o.PageID, Revision: o.Revision, Generation: 1, ReviewedSnapshotID: o.SnapshotID})
			err = r.Act(guarded, id, domain.BrowserAction{Type: "fill", Ref: ref, Text: "X"}, domain.InputPolicy{Mode: "natural"})
			var dispatch *dispatchError
			if !errors.As(err, &dispatch) || dispatch.CodeValue() != "stale_target" || dispatch.DispatchedValue() != test.alreadySent {
				t.Errorf("unexpected dispatch outcome for changed input: %v", err)
			}
			after, err := r.Observe(ctx, id, "")
			if err != nil || after.Title != test.title {
				t.Errorf("unexpected keyboard event in %s (title %q, err %v)", test.field, after.Title, err)
			}
		})
	}
}

func TestRealExpectedTargetRejectsDelayedInput(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><button id="ready" onclick="document.querySelector('#result').textContent='clicked'">Ready</button><button id="delayed" style="visibility:hidden" onclick="document.querySelector('#result').textContent='wrong'">Delayed</button><p id="result">untouched</p>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	r, _, err := startSession(t, root, ctx, "guarded-target", domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx = domain.HumanInputContext(ctx)
	observe := func() domain.Observation {
		o, err := r.Observe(ctx, "guarded-target", "")
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	guard := func(o domain.Observation) context.Context {
		return domain.WithExpectedTarget(ctx, domain.ExpectedTarget{Generation: 1, PageID: o.PageID, Revision: o.Revision})
	}
	stale := func(err error) {
		t.Helper()
		var coded interface{ CodeValue() string }
		if !errors.As(err, &coded) || coded.CodeValue() != "stale_target" {
			t.Fatalf("expected stale_target, got %v", err)
		}
	}
	o := observe()
	info, err := r.Info(ctx, "guarded-target")
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range info.Pages {
		if page.ID == o.PageID && page.Revision != o.Revision {
			t.Fatalf("live page revision %d differs from observation %d", page.Revision, o.Revision)
		}
	}
	if err := r.Act(guard(o), "guarded-target", domain.BrowserAction{Type: "click", Selector: "#ready"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Act(guard(o), "guarded-target", domain.BrowserAction{Type: "reload"}); err != nil {
		t.Fatalf("guard rejected its own navigation: %v", err)
	}
	_, err = r.Extract(guard(o), "guarded-target", domain.ExtractInput{Selector: "#result"})
	stale(err)
	o = observe()
	if err := r.Act(ctx, "guarded-target", domain.BrowserAction{Type: "newPage", URL: server.URL}); err != nil {
		t.Fatal(err)
	}
	second := observe()
	stale(r.Act(guard(o), "guarded-target", domain.BrowserAction{Type: "click", Selector: "#ready"}))
	if err := r.Act(guard(second), "guarded-target", domain.BrowserAction{Type: "switchPage", PageID: o.PageID}); err != nil {
		t.Fatalf("guarded page switch rejected its own target change: %v", err)
	}
	o = observe()
	before, err := r.Info(ctx, "guarded-target")
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() {
		finished <- r.Act(guard(o), "guarded-target", domain.BrowserAction{Type: "click", Selector: "#delayed"})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		current, err := r.Info(ctx, "guarded-target")
		if err != nil {
			t.Fatal(err)
		}
		if current.Metrics.Actions > before.Metrics.Actions {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("delayed input did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// A native user can switch tabs while a mediated locator is waiting.
	if err := r.Act(ctx, "guarded-target", domain.BrowserAction{Type: "switchPage", PageID: second.PageID}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		stale(err)
		var dispatched interface{ DispatchedValue() bool }
		if !errors.As(err, &dispatched) || dispatched.DispatchedValue() {
			t.Fatalf("delayed command dispatched before rejecting: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delayed input ignored changed active page")
	}
	capture, err := r.Extract(guard(second), "guarded-target", domain.ExtractInput{Selector: "#result"})
	if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "untouched" {
		t.Fatalf("delayed action reached replacement page: %+v, %v", capture.Records, err)
	}
}
