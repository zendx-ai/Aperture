package browser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

func wave11Session(t *testing.T, handler http.Handler, options ...func(*domain.RuntimeLaunch)) (*Runtime, string, string, context.Context) {
	t.Helper()
	requireNativeChrome(t)
	site := httptest.NewServer(handler)
	t.Cleanup(site.Close)
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: site.URL}, options...)
	if err != nil {
		t.Fatal(err)
	}
	return r, id, root, ctx
}

func TestWave11RealWaitHoverAndSelect(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><style>#menu{display:none}#hover:hover #menu{display:block}</style><input id="guard"><div id="hover">Menu<span id="menu">Hover revealed</span></div><select id="choices" multiple onchange="document.querySelector('#result').textContent=Array.from(this.selectedOptions,o=>o.value).join(',')+' changed'"><option value="one" selected>One</option><option value="two">Two</option><option value="three" disabled>Three</option></select><output id="result"></output><output id="focus"></output><script>document.addEventListener('focusin',e=>document.querySelector('#focus').textContent='focus '+e.target.id);setTimeout(()=>{let p=document.createElement('p');p.id='ready';p.textContent='Ready';document.body.append(p)},500)</script>`)
	}))
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Selector: "#ready", State: "visible"}, TimeoutMS: new(2000)}); err != nil {
		t.Fatal(err)
	}
	err := r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Selector: "#missing", State: "visible"}, TimeoutMS: new(300)})
	var coded interface{ CodeValue() string }
	var dispatched interface{ DispatchedValue() bool }
	if !errors.As(err, &coded) || coded.CodeValue() != "wait_timeout" || !errors.As(err, &dispatched) || dispatched.DispatchedValue() {
		t.Fatalf("wait outcome: %v", err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "hover", Selector: "#hover"}); err != nil {
		t.Fatal(err)
	}
	ob, err := r.Observe(ctx, id, "")
	if err != nil || !strings.Contains(ob.Text, "Hover revealed") {
		t.Fatalf("hover menu: %v %#v", err, ob)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "select", Selector: "#choices", Labels: new([]string{"Two"})}); err != nil {
		t.Fatal(err)
	}
	ob, err = r.Observe(ctx, id, "")
	if err != nil || !strings.Contains(ob.Text, "two changed") || strings.Contains(ob.Text, "one,two changed") {
		t.Fatalf("select replacement/change: %v %#v", err, ob)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#guard"}); err != nil {
		t.Fatal(err)
	}
	err = r.Act(ctx, id, domain.BrowserAction{Type: "select", Selector: "#choices", Values: new([]string{"missing"})})
	if !errors.As(err, &coded) || coded.CodeValue() != "option_not_found" || !errors.As(err, &dispatched) || dispatched.DispatchedValue() {
		t.Fatalf("missing option: %v", err)
	}
	ob, err = r.Observe(ctx, id, "")
	if err != nil || !strings.Contains(ob.Text, "focus guard") {
		t.Fatalf("focus changed before option validation: %v %#v", err, ob)
	}
	err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#choices", Text: "one"})
	if !errors.As(err, &coded) || coded.CodeValue() != "invalid_action" {
		t.Fatalf("select-via-fill still exists: %v", err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "select", Selector: "#choices", Values: new([]string{})}); err != nil {
		t.Fatal(err)
	}
}

func TestWave11RealWaitStopCancellation(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<!doctype html><p>Waiting</p>`) }))
	done := make(chan error, 1)
	go func() {
		done <- r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Selector: "#never", State: "visible"}, TimeoutMS: new(60000)})
	}()
	time.Sleep(150 * time.Millisecond)
	if _, err := r.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stopped wait succeeded")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Stop did not cancel wait")
	}
}

func TestWave11RealDialogs(t *testing.T) {
	for _, policy := range []domain.DialogPolicy{domain.DialogAuto, domain.DialogAttention} {
		t.Run(string(policy), func(t *testing.T) {
			opened := make(chan domain.Dialog, 1)
			r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprint(w, `<!doctype html><button id="confirm" onclick="document.querySelector('#result').textContent=confirm('Proceed?')?'Accepted':'Dismissed'">Confirm</button><p id="result"></p>`)
			}), func(in *domain.RuntimeLaunch) {
				in.Dialogs = policy
				in.OnDialog = func(d domain.Dialog) error { opened <- d; return nil }
			})
			done := make(chan error, 1)
			go func() { done <- r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#confirm"}) }()
			if policy == domain.DialogAuto {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if err := r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "Dismissed", State: "visible"}, TimeoutMS: new(2000)}); err != nil {
					t.Fatal(err)
				}
				ob, err := r.Observe(ctx, id, "")
				if err != nil || len(ob.DialogHistory) != 1 || ob.DialogHistory[0].Action != "dismiss" {
					t.Fatalf("auto dialog log: %v %#v", err, ob)
				}
				return
			}
			var dialog domain.Dialog
			select {
			case dialog = <-opened:
			case <-ctx.Done():
				t.Fatal("dialog event missing")
			}
			ob, err := r.Observe(ctx, id, "")
			if err != nil || ob.Dialog == nil || ob.Dialog.ID != dialog.ID {
				t.Fatalf("blocked-page observation: %v %#v", err, ob)
			}
			err = r.RespondDialog(ctx, id, domain.DialogResponse{DialogID: "stale", Accept: true})
			var coded interface{ CodeValue() string }
			if !errors.As(err, &coded) || coded.CodeValue() != "stale_dialog" {
				t.Fatalf("stale answer: %v", err)
			}
			if err = r.RespondDialog(ctx, id, domain.DialogResponse{DialogID: dialog.ID, Accept: true}); err != nil {
				t.Fatal(err)
			}
			if err = <-done; err != nil {
				t.Fatal(err)
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "Accepted", State: "visible"}, TimeoutMS: new(2000)}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWave11RealDownloadDigestAndLimit(t *testing.T) {
	for _, limit := range []int64{2 << 20, 512 << 10} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			payload := strings.Repeat("D", 1<<20)
			r, id, root, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/file" {
					w.Header().Set("Content-Disposition", `attachment; filename="report.bin"`)
					w.Header().Set("Content-Type", "application/octet-stream")
					w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
					fmt.Fprint(w, payload)
					return
				}
				fmt.Fprint(w, `<!doctype html><a href="/file">Download</a>`)
			}), func(in *domain.RuntimeLaunch) { in.DownloadMaxBytes = limit })
			if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "a"}); err != nil {
				t.Fatal(err)
			}
			var download domain.Download
			for {
				items, err := r.Downloads(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if len(items) == 1 && items[0].Status != "in_progress" {
					download = items[0]
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("download did not settle")
				case <-time.After(50 * time.Millisecond):
				}
			}
			if limit > int64(len(payload)) {
				sum := sha256.Sum256([]byte(payload))
				if download.Status != "completed" || download.Bytes != 1<<20 || download.SHA256 != hex.EncodeToString(sum[:]) {
					t.Fatalf("download verification: %#v", download)
				}
				if _, err := os.Stat(filepath.Join(root, "artifacts", download.ArtifactID)); err != nil {
					t.Fatal(err)
				}
			} else {
				if download.Status != "interrupted" {
					t.Fatalf("over-limit download: %#v", download)
				}
				time.Sleep(100 * time.Millisecond)
				entries, err := os.ReadDir(filepath.Join(root, "sessions", id, "downloads"))
				if err != nil || len(entries) != 0 {
					t.Fatalf("partial files remain: %v %#v", err, entries)
				}
			}
		})
	}
}

func TestWave11RealAdHocScope(t *testing.T) {
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "outside") }))
	defer outside.Close()
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/redirect" {
			http.Redirect(w, req, outside.URL, 302)
			return
		}
		fmt.Fprint(w, `<!doctype html><p>Allowed</p>`)
	}))
	defer inside.Close()
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<!doctype html>`) }), func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{inside.URL}
		in.Profile.StartURL = "about:blank"
	})
	for _, url := range []string{outside.URL, inside.URL + "/redirect"} {
		err := r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: url})
		var coded interface{ CodeValue() string }
		if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "scope_violation") {
			t.Fatalf("scope permitted %s: %v", url, err)
		}
	}
}

func TestWave11RealPopupDialogBeforeFirstObservation(t *testing.T) {
	opened := make(chan domain.Dialog, 1)
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/popup" {
			fmt.Fprint(w, `<!doctype html><script>alert('Popup dialog')</script><p>Popup answered</p>`)
			return
		}
		fmt.Fprint(w, `<!doctype html><button id="open" onclick="window.open('/popup')">Open</button>`)
	}), func(in *domain.RuntimeLaunch) {
		in.Dialogs = domain.DialogAttention
		in.OnDialog = func(d domain.Dialog) error { opened <- d; return nil }
	})
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#open"}); err != nil {
		t.Fatal(err)
	}
	var d domain.Dialog
	select {
	case d = <-opened:
	case <-ctx.Done():
		t.Fatal("popup dialog was lost")
	}
	if d.PageID == "" || d.DocumentID == "" {
		t.Fatalf("popup identity missing: %#v", d)
	}
	ob, err := r.Observe(ctx, id, d.PageID)
	if err != nil || ob.Dialog == nil || ob.Dialog.ID != d.ID {
		t.Fatalf("popup cached observation: %v %#v", err, ob)
	}
	if err = r.RespondDialog(ctx, id, domain.DialogResponse{DialogID: d.ID, Accept: true}); err != nil {
		t.Fatal(err)
	}
}

func TestWave11RealDialogQueueAndNativeClosure(t *testing.T) {
	opened := make(chan domain.Dialog, 2)
	type closedEvent struct {
		id   string
		next *domain.Dialog
	}
	closed := make(chan closedEvent, 4)
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><p>Two-page dialog fixture</p>`)
	}), func(in *domain.RuntimeLaunch) {
		in.Dialogs = domain.DialogAttention
		in.OnDialog = func(d domain.Dialog) error { opened <- d; return nil }
		in.OnDialogClosed = func(id string, next *domain.Dialog) error { closed <- closedEvent{id, next}; return nil }
	})
	info, err := r.Info(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	firstPage := *info.ActivePageID
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "newPage", URL: info.Pages[0].URL}); err != nil {
		t.Fatal(err)
	}
	s, err := r.get(id)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := s.current(firstPage)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := s.current("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p1.page.Context(ctx).Eval(`()=>{setTimeout(()=>confirm('First dialog'),0);return true}`); err != nil {
		t.Fatal(err)
	}
	var first domain.Dialog
	select {
	case first = <-opened:
	case <-ctx.Done():
		t.Fatal("first dialog missing")
	}
	if _, err = p2.page.Context(ctx).Eval(`()=>{setTimeout(()=>confirm('Second dialog'),0);return true}`); err != nil {
		t.Fatal(err)
	}
	checking, cancel := context.WithTimeout(ctx, 2*time.Second)
	ob, err := r.Observe(checking, id, p2.id)
	cancel()
	if err != nil || ob.Dialog == nil || ob.Dialog.ID == first.ID {
		t.Fatalf("second dialog was not retained: %v %#v", err, ob)
	}
	second := *ob.Dialog
	if err = r.RespondDialog(ctx, id, domain.DialogResponse{DialogID: first.ID, Accept: false}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-closed:
		if e.id != first.ID || e.next == nil || e.next.ID != second.ID {
			t.Fatalf("queued successor: %#v", e)
		}
	case <-ctx.Done():
		t.Fatal("successor was not exposed")
	}
	if err = (proto.PageHandleJavaScriptDialog{Accept: false}).Call(p2.page.Context(ctx)); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-closed:
		if e.id != second.ID || e.next != nil {
			t.Fatalf("native closure: %#v", e)
		}
	case <-ctx.Done():
		t.Fatal("native closure not reported")
	}
	ob, err = r.Observe(ctx, id, p2.id)
	if err != nil || ob.Dialog != nil {
		t.Fatalf("closed dialog remained cached: %v %#v", err, ob)
	}
}

func TestWave11RealWorkerDownloadToHost(t *testing.T) {
	if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
		t.Skip("worker qualification requires APERTURE_TEST_FINGERPRINT=1")
	}
	payload := strings.Repeat("W", 1<<20)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/file" {
			w.Header().Set("Content-Disposition", `attachment; filename="worker.bin"`)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			fmt.Fprint(w, payload)
			return
		}
		fmt.Fprint(w, `<!doctype html><a href="/file">Worker download</a>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "fingerprint", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: site.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "a"}); err != nil {
		t.Fatal(err)
	}
	for {
		items, err := r.Downloads(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) == 1 && items[0].Status != "in_progress" {
			d := items[0]
			sum := sha256.Sum256([]byte(payload))
			if d.Status != "completed" || d.SHA256 != hex.EncodeToString(sum[:]) {
				t.Fatalf("worker download: %#v", d)
			}
			data, err := os.ReadFile(filepath.Join(root, "artifacts", d.ArtifactID))
			if err != nil || string(data) != payload {
				t.Fatalf("worker artifact did not reach host: %v", err)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("worker download did not complete")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func TestWave11RealAttentionDialogDuringStartup(t *testing.T) {
	opened := make(chan domain.Dialog, 1)
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><script>prompt('Startup prompt','Suggested answer')</script><p>Startup completed</p>`)
	}), func(in *domain.RuntimeLaunch) {
		in.Dialogs = domain.DialogAttention
		in.OnDialog = func(d domain.Dialog) error { opened <- d; return nil }
	})
	var d domain.Dialog
	select {
	case d = <-opened:
	case <-ctx.Done():
		t.Fatal("startup did not expose its dialog")
	}
	ob, err := r.Observe(ctx, id, "")
	if err != nil || ob.Dialog == nil || ob.Dialog.ID != d.ID || d.DefaultPrompt != "Suggested answer" {
		t.Fatalf("startup dialog: %v %#v", err, ob)
	}
	text := "Answered"
	if err = r.RespondDialog(ctx, id, domain.DialogResponse{DialogID: d.ID, Accept: true, PromptText: &text}); err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "wait", Condition: &domain.WaitCondition{Text: "Startup completed", State: "visible"}, TimeoutMS: new(2000)}); err != nil {
		t.Fatal(err)
	}
}
