package browser

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/google/uuid"
)

// Browser regressions are compiled here; the parent runs them in its approved batch.
func TestObservationV2NestedOOPInputAndTargetedDigest(t *testing.T) {
	requireNativeChrome(t)
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `<!doctype html><style>body{padding:18px}button{width:100px;height:40px}</style><input id="draft"><button id="submit" onclick="document.querySelector('#receipt').textContent='Submitted'">Nested Submit</button><p id="receipt"></p>`)
			}))
			defer inner.Close()
			child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/noise") {
					fmt.Fprintf(w, `<!doctype html><input value="%s"><p id="noise-marker">%s</p>`, r.URL.Path, r.URL.Path)
					return
				}
				fmt.Fprintf(w, `<!doctype html><style>body{margin:0;padding:20px}iframe{margin-left:35px;border:9px solid blue;width:400px;height:200px}</style><iframe id="nested" src="%s"></iframe>`, inner.URL)
			}))
			defer child.Close()
			childURL := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
			top := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `<!doctype html><style>body{margin:0}#pay{position:absolute;left:170px;top:120px;border:13px solid red;width:520px;height:300px}#noise{position:absolute;left:10px;top:500px}</style><input id="top-draft"><button id="change-noise" onclick="document.querySelector('#noise').src='%s/noise2'">Change unrelated frame</button><iframe id="pay" src="%s"></iframe><iframe id="noise" src="%s/noise1"></iframe>`, childURL, childURL, childURL)
			}))
			defer top.Close()
			root := t.TempDir()
			prepareTestDirectories(t, root)
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			id := uuid.NewString()
			r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: mode, StartURL: top.URL})
			if err != nil {
				t.Fatal(err)
			}
			observed, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true), Diff: new(true)})
			if err != nil || observed.Baseline != "missing" {
				t.Fatalf("initial baseline: %+v %v", observed, err)
			}
			var ref string
			for _, element := range observed.Elements {
				if element.Name == "Nested Submit" {
					ref = element.Ref
					if len(element.Frame.Path) != 2 || element.Frame.Origin != inner.URL {
						t.Fatalf("nested frame metadata: %+v", element)
					}
				}
			}
			if ref == "" {
				t.Fatal("nested button missing")
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: ref}); err != nil {
				t.Fatal(err)
			}
			frames := []string{"iframe#pay", "iframe#nested"}
			verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#receipt", Frames: frames, Text: "Submitted"})
			if err != nil || !verified.Confirmed {
				t.Fatalf("nested OOP click: %+v %v", verified, err)
			}
			locator := domain.Locator{Selector: "#draft", Frames: frames}
			before, err := r.DraftDigest(ctx, id, locator)
			if err != nil {
				t.Fatal(err)
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#change-noise"}); err != nil {
				t.Fatal(err)
			}
			verified, err = r.Verify(ctx, id, domain.Verification{Selector: "#noise-marker", Frames: []string{"iframe#noise"}, Text: "/noise2"})
			if err != nil || !verified.Confirmed {
				t.Fatalf("unrelated frame navigation: %+v %v", verified, err)
			}
			unrelated, err := r.DraftDigest(ctx, id, locator)
			if err != nil || unrelated != before {
				t.Fatalf("unrelated document changed target digest: %q %q %v", before, unrelated, err)
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#draft", Frames: frames, Text: "Target draft"}); err != nil {
				t.Fatal(err)
			}
			after, err := r.DraftDigest(ctx, id, locator)
			if err != nil || after == before {
				t.Fatalf("target draft was not covered: %q %q %v", before, after, err)
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#top-draft", Text: "Main draft"}); err != nil {
				t.Fatal(err)
			}
			mainChanged, err := r.DraftDigest(ctx, id, locator)
			if err != nil || mainChanged == after {
				t.Fatalf("main draft binding was not retained: %q %q %v", after, mainChanged, err)
			}
			page, err := r.PageInfo(ctx, id, observed.PageID)
			if err != nil || page.ID != observed.PageID || page.Revision != observed.Revision || page.URL != top.URL+"/" {
				t.Fatalf("cheap page identity: %+v %v", page, err)
			}
		})
	}
}

func TestObservationV2ScopeCheckedAfterDispatchedFailure(t *testing.T) {
	requireNativeChrome(t)
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><input autofocus><p>Outside scope</p>`)
	}))
	defer denied.Close()
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<!doctype html><input id="draft" oninput="location.href='%s'">`, denied.URL)
	}))
	defer allowed.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "natural", StartURL: allowed.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetRunScope(ctx, id, []string{allowed.URL}); err != nil {
		t.Fatal(err)
	}
	err = r.Act(ctx, id, domain.BrowserAction{Type: "type", Selector: "#draft", Text: "Long draft after redirect"})
	var coded interface{ CodeValue() string }
	var dispatched interface{ DispatchedValue() bool }
	if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "scope_violation") || !errors.As(err, &dispatched) || !dispatched.DispatchedValue() {
		t.Fatalf("failed dispatched input lost scope or uncertainty: %v", err)
	}
}

func TestObservationV2CancelledInputStillChecksScope(t *testing.T) {
	requireNativeChrome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	input, cancelInput := context.WithCancel(ctx)
	defer cancelInput()
	var order, cancelledAt atomic.Int64
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cancel" {
			cancelledAt.Store(order.Add(1))
			cancelInput()
			return
		}
		fmt.Fprint(w, `<!doctype html><input autofocus><script>fetch('/cancel')</script>`)
	}))
	defer denied.Close()
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<!doctype html><input id="draft" oninput="location.href='%s'">`, denied.URL)
	}))
	defer allowed.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "natural", StartURL: allowed.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetRunScope(ctx, id, []string{allowed.URL}); err != nil {
		t.Fatal(err)
	}
	type returnedAction struct {
		err       error
		order     int64
		cancelled bool
	}
	finished := make(chan returnedAction, 1)
	go func() {
		err := r.Act(input, id, domain.BrowserAction{Type: "type", Selector: "#draft", Text: "Long draft after redirect"})
		finished <- returnedAction{err: err, order: order.Add(1), cancelled: input.Err() == context.Canceled}
	}()
	var result returnedAction
	select {
	case result = <-finished:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !result.cancelled || cancelledAt.Load() == 0 || cancelledAt.Load() >= result.order {
		t.Fatal("fixture did not cancel input before the action returned")
	}
	err = result.err
	var coded interface{ CodeValue() string }
	var dispatched interface{ DispatchedValue() bool }
	if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "scope_violation") || !errors.As(err, &dispatched) || !dispatched.DispatchedValue() || errors.Is(err, context.Canceled) {
		t.Fatalf("input cancellation hid the post-dispatch scope violation: %v", err)
	}
}

func TestObservationV2FrameReplacementDuringTyping(t *testing.T) {
	requireNativeChrome(t)
	child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><input id="draft" oninput="parent.postMessage('original','*');document.open();document.write('&lt;input autofocus oninput=&quot;parent.postMessage(\'replacement\',\'*\')&quot;&gt;');document.close()">`)
	}))
	defer child.Close()
	childURL := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
	top := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<!doctype html><p id="counts">original:0 replacement:0</p><iframe src="%s"></iframe><script>let original=0,replacement=0;onmessage=e=>{if(e.data==='original')original++;if(e.data==='replacement')replacement++;document.querySelector('#counts').textContent='original:'+original+' replacement:'+replacement}</script>`, childURL)
	}))
	defer top.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "natural", StartURL: top.URL})
	if err != nil {
		t.Fatal(err)
	}
	observed, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	var ref string
	for _, element := range observed.Elements {
		if element.Tag == "input" {
			ref = element.Ref
		}
	}
	if ref == "" {
		t.Fatal("frame input missing")
	}
	err = r.Act(ctx, id, domain.BrowserAction{Type: "type", Ref: ref, Text: "Ab😀"})
	var dispatched interface{ DispatchedValue() bool }
	if err == nil || !errors.As(err, &dispatched) || !dispatched.DispatchedValue() {
		t.Fatalf("replacement must stop an already dispatched action: %v", err)
	}
	verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#counts", Text: "original:1 replacement:0"})
	if err != nil || !verified.Confirmed {
		t.Fatalf("input continued into replacement document: %+v %v", verified, err)
	}
	page, err := r.PageInfo(ctx, id, "")
	if err != nil || page.Revision != observed.Revision {
		t.Fatalf("frame replacement changed main revision: %+v %v", page, err)
	}
}

func TestObservationV2MovingAncestorRefusesClick(t *testing.T) {
	requireNativeChrome(t)
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			child := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `<!doctype html><button onclick="parent.postMessage('clicked','*')">Moving Submit</button>`)
			}))
			defer child.Close()
			childURL := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
			top := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Chrome sends no hover boundary events to an out-of-process iframe's
				// owner, so the ancestor moves by animation instead of on pointerenter.
				fmt.Fprintf(w, `<!doctype html><style>iframe{position:absolute;left:180px;top:150px;width:350px;height:180px;animation:slide .4s linear infinite alternate}@keyframes slide{to{left:500px}}</style><p id="receipt">No click</p><iframe src="%s"></iframe><script>onmessage=e=>{if(e.data==='clicked')document.querySelector('#receipt').textContent='Wrong click'}</script>`, childURL)
			}))
			defer top.Close()
			root := t.TempDir()
			prepareTestDirectories(t, root)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			id := uuid.NewString()
			r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: mode, StartURL: top.URL})
			if err != nil {
				t.Fatal(err)
			}
			observed, err := r.Observe(ctx, id, "", domain.ObserveOptions{Find: "Moving Submit", InteractiveOnly: new(true)})
			if err != nil || len(observed.Elements) != 1 {
				t.Fatalf("moving target observation: %+v %v", observed, err)
			}
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Ref: observed.Elements[0].Ref}); err == nil {
				t.Fatal("moving ancestor allowed a click at the old coordinate")
			}
			verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#receipt", Text: "No click"})
			if err != nil || !verified.Confirmed {
				t.Fatalf("moving ancestor dispatched wrong click: %+v %v", verified, err)
			}
		})
	}
}

func TestFrameClickRejectsActiveMotionBetweenSteps(t *testing.T) {
	requireNativeChrome(t)
	submit := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><button id="submit">Submit</button><output id="result">Untouched</output>
<script>
 const events = [];
 for (const type of ["pointerdown", "pointerup", "click"]) {
   document.querySelector('#submit').addEventListener(type, () => {
     events.push(type);
     document.querySelector('#result').textContent = events.length > 3 ? "Duplicate" : events.join(" ");
   });
 }
</script>`)
	})
	child := httptest.NewServer(submit)
	defer child.Close()
	childURL := strings.Replace(child.URL, "127.0.0.1", "localhost", 1)
	top := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		frameURL := childURL
		switch req.URL.Path {
		case "/mixed":
			frameURL = "/middle"
		case "/middle":
			fmt.Fprintf(w, `<!doctype html><iframe src="%s"></iframe>`, childURL)
			return
		case "/same":
			frameURL = "/local"
		case "/local":
			submit.ServeHTTP(w, req)
			return
		}
		// Within a step even two correct coordinate samples will agree. The
		// unrelated color effect remains active after the motion is paused.
		fmt.Fprintf(w, `<!doctype html><style>
 @keyframes jump { from {transform:translateX(0)} to {transform:translateX(100px)} }
 @keyframes tint { from {color:black} to {color:blue} }
 section {animation:jump 30s steps(2,end) infinite alternate}
 form {animation:tint 1s linear infinite alternate}
</style>
<button id="pause" onclick="document.querySelector('section').style.animationPlayState='paused'">Pause movement</button>
<section><form><input type="hidden" name="parentNode"><input type="hidden" name="getAnimations">
<iframe width="480" height="280" src="%s"></iframe></form></section>`, frameURL)
	}))
	defer top.Close()
	for _, tc := range []struct {
		path   string
		frames []string
	}{
		{"cross", []string{"iframe"}},
		{"mixed", []string{"iframe", "iframe"}},
		{"same", []string{"iframe"}},
	} {
		for _, mode := range []domain.InteractionMode{"instant", "natural"} {
			t.Run(tc.path+"/"+string(mode), func(t *testing.T) {
				root := t.TempDir()
				prepareTestDirectories(t, root)
				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				id := uuid.NewString()
				r, _, err := startSession(t, root, ctx, id, domain.Profile{
					Engine: "chromium", Locale: "en-US", Timezone: "UTC", Interaction: mode,
					Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: top.URL + "/" + tc.path,
				})
				if err != nil {
					t.Fatal(err)
				}
				click := domain.BrowserAction{Type: "click", Frames: tc.frames, Selector: "#submit"}
				check := func(text string) {
					t.Helper()
					got, err := r.Verify(ctx, id, domain.Verification{Selector: "#result", Frames: click.Frames, Text: text})
					if err != nil || !got.Confirmed {
						t.Fatalf("expected %q in child: %+v, %v", text, got, err)
					}
				}
				if err := r.Act(ctx, id, domain.BrowserAction{Type: "hover", Frames: click.Frames, Selector: click.Selector}); err != nil {
					t.Fatalf("hover without a press: %v", err)
				}
				err = r.Act(ctx, id, click)
				var coded interface{ CodeValue() string }
				if !errors.As(err, &coded) || !strings.EqualFold(coded.CodeValue(), "target_not_found") {
					t.Fatalf("click during stepped movement: %v", err)
				}
				var dispatched interface{ DispatchedValue() bool }
				if !errors.As(err, &dispatched) || dispatched.DispatchedValue() {
					t.Fatalf("initial motion refusal must precede input dispatch: %v", err)
				}
				check("Untouched")
				if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#pause"}); err != nil {
					t.Fatal(err)
				}
				if err := r.Act(ctx, id, click); err != nil {
					t.Fatalf("paused frame with a color animation: %v", err)
				}
				check("pointerdown pointerup click")
			})
		}
	}
}

func TestObservationV2PreparationFailuresAreNotDispatch(t *testing.T) {
	requireNativeChrome(t)
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		t.Run(string(mode), func(t *testing.T) {
			site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `<!doctype html><p id="events">0</p><button disabled id="disabled" onclick="document.querySelector('#events').textContent='1'">Disabled Submit</button><input readonly id="readonly" oninput="document.querySelector('#events').textContent='1'">`)
			}))
			defer site.Close()
			root := t.TempDir()
			prepareTestDirectories(t, root)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			id := uuid.NewString()
			r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: mode, StartURL: site.URL})
			if err != nil {
				t.Fatal(err)
			}
			for _, action := range []domain.BrowserAction{{Type: "click", Selector: "#disabled"}, {Type: "fill", Selector: "#readonly", Text: "Forbidden"}, {Type: "type", Selector: "#readonly", Text: "Forbidden"}} {
				err := r.Act(ctx, id, action)
				var tracked interface{ DispatchedValue() bool }
				if err == nil || !errors.As(err, &tracked) || tracked.DispatchedValue() {
					t.Fatalf("preparation dispatched %s input: metadata=%v error=%v", action.Type, tracked, err)
				}
			}
			verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#events", Text: "0"})
			if err != nil || !verified.Confirmed {
				t.Fatalf("preparation changed page inputs: %+v %v", verified, err)
			}
		})
	}
}

func TestObservationV2RegistrationFailureKeepsAcknowledgedBaseline(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><input id="draft">`)
	}))
	defer site.Close()
	root := t.TempDir()
	r := New(root)
	w, err := workspace.New(root, r)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	human := domain.Principal{Kind: "human", ID: "observation-test"}
	execute := func(c domain.Command) domain.CommandResult {
		t.Helper()
		result, err := w.Execute(ctx, c, human)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	input, _ := json.Marshal(map[string]any{"name": "Diff baseline", "engine": "chromium", "startUrl": site.URL, "interaction": "instant"})
	profile := execute(domain.Command{Type: "profile.create", Input: input}).Data.Profile
	started := execute(domain.Command{Type: "session.start", ProfileID: profile.ID, Display: domain.DisplayHeadless})
	sid := started.Data.Session.ID
	command := domain.Command{Type: "session.observe", SessionID: sid, InteractiveOnly: new(true), Diff: new(true)}
	first := execute(command).Data.Observation
	execute(domain.Command{Type: "session.act", SessionID: sid, Action: &domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "Changed"}})
	db, err := sql.Open("sqlite", filepath.Join(root, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER reject_observation_path BEFORE INSERT ON documents WHEN NEW.kind='artifact-path' BEGIN SELECT RAISE(ABORT,'artifact registration failed'); END`); err != nil {
		t.Fatal(err)
	}
	command.ToFile = new(true)
	if _, err := w.Execute(ctx, command, human); err == nil {
		t.Fatal("registration failure was acknowledged")
	}
	if _, err := db.Exec(`DROP TRIGGER reject_observation_path`); err != nil {
		t.Fatal(err)
	}
	command.ToFile = new(false)
	retry := execute(command).Data.Observation
	if retry.BaseID != first.SnapshotID || retry.Diff == nil || len(retry.Diff.Changed) != 1 || retry.Diff.Changed[0].Value != "Changed" {
		t.Fatalf("failed command advanced baseline: first=%s retry=%+v", first.SnapshotID, retry)
	}
}
