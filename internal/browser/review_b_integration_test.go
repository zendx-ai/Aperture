package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

// Written for the parent's approved browser batch. Implementers compile only.
func TestReviewBRealHumanInputCanResolveExcludedFrame(t *testing.T) {
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<!doctype html><input id="field">`) }))
	defer outside.Close()
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `<!doctype html><iframe id="outside" src="%s"></iframe>`, outside.URL)
	}))
	info, err := r.Info(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := domain.CanonicalOrigin(info.Pages[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetRunScope(ctx, id, []string{origin}); err != nil {
		t.Fatal(err)
	}
	action := domain.BrowserAction{Type: "fill", Selector: "#field", Frames: []string{"#outside"}, Text: "human value"}
	if err = r.Act(domain.HumanInputContext(ctx), id, action); err != nil {
		t.Fatal(err)
	}
	value, err := r.ReadBindingTarget(domain.HumanInputContext(ctx), id, domain.BindingTarget{Selector: "#field", Frames: []string{"#outside"}})
	if err != nil || value.Value != "human value" {
		t.Fatalf("human read-back: %v %#v", err, value)
	}
	err = r.Act(ctx, id, action)
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "frame_out_of_scope" {
		t.Fatalf("agent frame scope was bypassed: %v", err)
	}
}

func TestReviewBRealWaitRemovedReferenceAndLongText(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><button id="spinner">Spinner</button><button id="remove" onclick="document.querySelector('#spinner').remove()">Remove</button><p>`+strings.Repeat("prefix ", 4000)+`needle   with spaces</p>`)
	}))
	ob, err := r.Observe(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	ref := ""
	for _, el := range ob.Elements {
		if el.Name == "Spinner" {
			ref = el.Ref
		}
	}
	if ref == "" {
		t.Fatal("spinner reference missing")
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#remove"}); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"hidden", "detached"} {
		if err = r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Ref: ref, State: state}, TimeoutMS: new(1000)}); err != nil {
			t.Fatalf("removed reference %s: %v", state, err)
		}
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "needle \n with   spaces", State: "visible"}, TimeoutMS: new(1000)}); err != nil {
		t.Fatal(err)
	}
	err = r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "needle with spaces", State: "hidden"}, TimeoutMS: new(300)})
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "wait_timeout" {
		t.Fatalf("limited text falsely hidden: %v", err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "reload"}); err != nil {
		t.Fatal(err)
	}
	err = r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Ref: ref, State: "detached"}, TimeoutMS: new(1000)})
	if !errors.As(err, &coded) || coded.CodeValue() != "stale_observation" {
		t.Fatalf("changed document treated as missing: %v", err)
	}
}

func TestReviewBRealDownloadPublishingDoesNotBlockOtherSession(t *testing.T) {
	blocked, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	r, id, root, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/file" {
			w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape("invoice\u202efdp\u200b.exe"))
			fmt.Fprint(w, "bytes")
			return
		}
		fmt.Fprint(w, `<!doctype html><a href="/file">Download</a><button onclick="window.open('about:blank')">Popup</button><p>Ready</p>`)
	}), func(in *domain.RuntimeLaunch) {
		in.RegisterDownload = func(d domain.Download, _ domain.RuntimeArtifact) error {
			if d.Status == "completed" {
				close(blocked)
				<-release
			}
			return nil
		}
	})
	second := "independent-download-observer"
	if _, err := r.Launch(ctx, sessionLaunch(root, second, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}}, func(in *domain.RuntimeLaunch) {
		in.Display = domain.DisplayHeadless
		in.DataDir = root + "/independent-profile"
	})); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.Stop(context.Background(), second) })
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "a"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked:
	case <-ctx.Done():
		t.Fatal("download publication did not begin")
	}
	checking, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if _, err := r.Observe(checking, second, ""); err != nil {
		t.Fatalf("another session waits behind publication: %v", err)
	}
	if err := r.Act(checking, id, domain.BrowserAction{Type: "click", Selector: "button"}); err != nil {
		t.Fatalf("coordinator blocked during publication: %v", err)
	}
	if _, err := r.Info(checking, id); err != nil {
		t.Fatalf("popup coordination blocked: %v", err)
	}
	downloads, err := r.Downloads(checking, id)
	// Chrome substitutes "_" for the bidi and zero-width runes before Aperture
	// sees the name; TestDownloadNameDropsFormatRunes covers Aperture's own drop.
	if err != nil || len(downloads) != 1 || strings.ContainsFunc(downloads[0].SuggestedName, func(r rune) bool { return unicode.Is(unicode.Cf, r) || unicode.IsControl(r) }) || !strings.HasPrefix(downloads[0].SuggestedName, "invoice") || !strings.HasSuffix(downloads[0].SuggestedName, ".exe") {
		t.Fatalf("download name/reporting: %+v %v", downloads, err)
	}
}

func TestDownloadNameDropsFormatRunes(t *testing.T) {
	if name := downloadName("../invoice\u202efdp\u200b\x07.exe"); name != "invoicefdp.exe" {
		t.Fatalf("download name kept format or control runes: %q", name)
	}
}

func TestReviewBRealObservationEventSummaries(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/file" {
			w.Header().Set("Content-Disposition", `attachment; filename="file.txt"`)
			fmt.Fprint(w, "bytes")
			return
		}
		fmt.Fprint(w, `<!doctype html><button onclick="alert('event')">Alert</button><a href="/file">Download</a>`)
	}))
	for i := 0; i < 7; i++ {
		if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button"}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 12; i++ {
		if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "a"}); err != nil {
			t.Fatal(err)
		}
		for {
			items, err := r.Downloads(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			settled := len(items) == i
			for _, d := range items {
				settled = settled && d.Status != "in_progress"
			}
			if settled {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal("download did not finish")
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	ob, err := r.Observe(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ob.DialogHistory) != 5 || ob.DialogHistoryTotal != 7 || len(ob.Downloads) != 10 || ob.DownloadsTotal != 12 {
		t.Fatalf("unbounded or incorrect summary: %+v", ob)
	}
	history, err := r.DialogHistory(ctx, id)
	if err != nil || len(history) != 7 {
		t.Fatalf("full history unavailable: %v %+v", err, history)
	}
}

func TestReviewBRealHumanHeadlessPromptAndEmptyAnswer(t *testing.T) {
	opened := make(chan domain.Dialog, 1)
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><button onclick="document.querySelector('#result').textContent='answer=['+prompt('Answer','default')+']'">Prompt</button><output id="result"></output>`)
	}), func(in *domain.RuntimeLaunch) {
		in.Controller = "human"
		in.Display = domain.DisplayHeadless
		in.OnDialog = func(d domain.Dialog) error { opened <- d; return nil }
	})
	done := make(chan error, 1)
	go func() {
		done <- r.Act(domain.HumanInputContext(ctx), id, domain.BrowserAction{Type: "click", Selector: "button"})
	}()
	var dialog domain.Dialog
	select {
	case dialog = <-opened:
	case <-ctx.Done():
		t.Fatal("human headless dialog not surfaced")
	}
	if dialog.DefaultPrompt != "default" {
		t.Fatalf("prompt default: %+v", dialog)
	}
	if err := r.RespondDialog(ctx, id, domain.DialogResponse{DialogID: dialog.ID, Accept: true, PromptText: new("")}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "answer=[]", State: "visible"}, TimeoutMS: new(1000)}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewBRealDialogStoreFailureKeepsBrowserAlive(t *testing.T) {
	attention := make(chan struct{}, 1)
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><button onclick="alert('hello');document.querySelector('#result').textContent='answered'">Alert</button><output id="result"></output>`)
	}), func(in *domain.RuntimeLaunch) {
		in.Controller = "agent"
		in.OnDialogEvent = func(domain.DialogEvent) error { return fmt.Errorf("store unavailable") }
		in.OnDialogError = func() error { attention <- struct{}{}; return fmt.Errorf("store still unavailable") }
	})
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-attention:
	case <-ctx.Done():
		t.Fatal("store failure did not degrade to attention")
	}
	if _, err := r.Info(ctx, id); err != nil {
		t.Fatalf("dialog callback killed browser: %v", err)
	}
	err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button"})
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "control_busy" {
		t.Fatalf("input resumed after unsaved dialog attention: %v", err)
	}
	r.ControlChanged(id, "agent", 2)
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "button"}); !errors.As(err, &coded) || coded.CodeValue() != "control_busy" {
		t.Fatalf("unchanged stored controller cleared dialog fault: %v", err)
	}
}

func TestReviewBRealStartupRedirectAndHumanPreview(t *testing.T) {
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "outside") }))
	defer outside.Close()
	violations := make(chan struct{}, 1)
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { http.Redirect(w, req, outside.URL, 302) }), func(in *domain.RuntimeLaunch) {
		origin, _ := domain.CanonicalOrigin(in.Profile.StartURL)
		in.AllowedOrigins = []string{origin}
		in.Controller = "agent"
		in.OnScopeViolation = func(domain.ScopeDiagnostic) error { violations <- struct{}{}; return nil }
	})
	select {
	case <-violations:
	case <-ctx.Done():
		t.Fatal("startup redirect did not report scope violation")
	}
	if data, err := r.Preview(domain.HumanInputContext(ctx), id); err != nil || len(data) == 0 {
		t.Fatalf("human preview refused out-of-scope page: %v", err)
	}
	var previewCoded interface{ CodeValue() string }
	if _, err := r.Preview(ctx, id); !errors.As(err, &previewCoded) || !strings.EqualFold(previewCoded.CodeValue(), "scope_violation") {
		t.Fatalf("agent preview escaped scope: %v", err)
	}
	_, err := r.Screenshot(ctx, id)
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "scope_violation") {
		t.Fatalf("agent screenshot escaped scope: %v", err)
	}
	if err = r.Act(domain.HumanInputContext(ctx), id, domain.BrowserAction{Type: "navigate", URL: outside.URL}); err != nil {
		t.Fatalf("human navigation scope checked: %v", err)
	}
}

func TestReviewBRealPassiveWaitCancellationKeepsLoading(t *testing.T) {
	requestStarted := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	finish := func() { releaseOnce.Do(func() { close(release) }) }
	defer finish()
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/slow.js" {
			close(requestStarted)
			select {
			case <-release:
			case <-req.Context().Done():
			}
			fmt.Fprint(w, `document.body.append('load completed')`)
			return
		}
		fmt.Fprint(w, `<!doctype html><button onclick="location.href='/loading'">Load</button>`)
		if req.URL.Path == "/loading" {
			fmt.Fprint(w, `<script src="/slow.js"></script>`)
		}
	}))
	s, _ := r.get(id)
	p, _ := s.current("")
	info, _ := p.page.Info()
	url := strings.TrimRight(info.URL, "/") + "/loading"
	_, err := (proto.RuntimeEvaluate{Expression: fmt.Sprintf("location.href=%q", url)}).Call(p.page.Context(ctx))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-requestStarted:
	case <-ctx.Done():
		t.Fatal("slow navigation not started")
	}
	waitCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- r.Act(waitCtx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Selector: "#missing", State: "visible"}, TimeoutMS: new(60000)})
	}()
	time.Sleep(200 * time.Millisecond)
	cancel()
	<-done
	info, err = p.page.Context(ctx).Info()
	if err != nil {
		t.Fatal(err)
	}
	if info.URL != url {
		t.Fatalf("navigation changed: %s", info.URL)
	}
	// Completing the response must still run its script after wait cancellation.
	finish()
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "load completed", State: "visible"}, TimeoutMS: new(2000)}); err != nil {
		t.Fatalf("passive wait stopped loading: %v", err)
	}
}
