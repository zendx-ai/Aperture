package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

func TestInputPolicyUsesActualPageAfterRedirectAndPageSwitch(t *testing.T) {
	requireNativeChrome(t)
	var localURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, localURL+"/fixture", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><title>Input policy fixture</title><textarea id="draft"></textarea><pre id="state"></pre><script>const events=[];for(const type of ['keydown','keyup','input'])document.addEventListener(type,e=>{events.push({type,key:e.key,trusted:e.isTrusted});document.querySelector('#state').textContent=JSON.stringify({value:document.querySelector('#draft').value,events})},{capture:true})</script>`)
	}))
	defer server.Close()
	localURL = strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, info, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, Interaction: "instant", StartURL: server.URL + "/fixture"})
	if err != nil {
		t.Fatal(err)
	}
	firstPage := *info.ActivePageID
	policy := domain.InputPolicy{Mode: "rules", Default: "instant", Rules: []domain.InputRule{{Hostname: "localhost", Mode: "natural"}}}
	act := func(action domain.BrowserAction, p domain.InputPolicy) {
		t.Helper()
		if err := r.Act(ctx, id, action, p); err != nil {
			t.Fatal(err)
		}
	}
	assertTyped := func(wantNatural bool) {
		t.Helper()
		state := inputState(t, r, ctx, id)
		if state.Value != "pace" {
			t.Fatalf("text changed: %q", state.Value)
		}
		natural := false
		for _, event := range state.Events {
			if event.Type == "keydown" && event.Key == "p" {
				natural = true
			}
			if (event.Type == "keydown" || event.Type == "keyup") && !event.Trusted {
				t.Fatal("untrusted event")
			}
		}
		if natural != wantNatural {
			t.Fatalf("physical letter keydown=%v, want=%v; events=%+v", natural, wantNatural, state.Events)
		}
	}
	act(domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "pace"}, policy)
	assertTyped(false)
	act(domain.BrowserAction{Type: "navigate", URL: server.URL + "/redirect"}, policy)
	act(domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "pace"}, policy)
	assertTyped(true)
	act(domain.BrowserAction{Type: "newPage", URL: server.URL + "/fixture"}, policy)
	act(domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "pace"}, policy)
	assertTyped(false)
	act(domain.BrowserAction{Type: "switchPage", PageID: firstPage}, policy)
	act(domain.BrowserAction{Type: "reload"}, policy)
	act(domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "pace"}, policy)
	assertTyped(true)
	act(domain.BrowserAction{Type: "reload"}, policy)
	policy.Mode = "instant"
	act(domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "pace"}, policy)
	assertTyped(false)
	act(domain.BrowserAction{Type: "navigate", URL: server.URL + "/fixture"}, policy)
	policy.Mode = "natural"
	act(domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "pace"}, policy)
	assertTyped(true)
	act(domain.BrowserAction{Type: "reload"}, policy)
	policy = domain.InputPolicy{Mode: "rules", Default: "natural", Rules: []domain.InputRule{{Hostname: "127.0.0.1", Mode: "instant"}}}
	act(domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "pace"}, policy)
	assertTyped(false)
}

func TestInputModeChangesPreservePointerPosition(t *testing.T) {
	for _, engine := range []domain.EngineKind{"chromium", "fingerprint"} {
		t.Run(string(engine), func(t *testing.T) {
			if engine == "fingerprint" && os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
				t.Skip("set APERTURE_TEST_FINGERPRINT=1 to verify fingerprint pacing")
			}
			if engine == "chromium" {
				requireNativeChrome(t)
			}
			testInputModeChangesPreservePointerPosition(t, engine)
		})
	}
}

func testInputModeChangesPreservePointerPosition(t *testing.T, engine domain.EngineKind) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><style>body{height:3000px}#state{position:fixed;top:0;pointer-events:none;font-size:1px}</style><button id="hidden" hidden>Hidden</button><pre id="state"></pre><script>const events=[];for(const type of ['pointermove','pointerdown','pointerup','wheel'])document.addEventListener(type,e=>{events.push({type,x:e.clientX,y:e.clientY,trusted:e.isTrusted});document.querySelector('#state').textContent=JSON.stringify({value:'',events})},{capture:true})</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: engine, Seed: 1440, Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, Interaction: "instant", StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	hostname := "127.0.0.1"
	if engine == "fingerprint" {
		hostname = "host.docker.internal"
	}
	fast := domain.InputPolicy{Mode: "instant"}
	natural := domain.InputPolicy{Mode: "rules", Default: "instant", Rules: []domain.InputRule{{Hostname: hostname, Mode: "natural"}}}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "pointer", X: floatPtr(600), Y: floatPtr(400)}, fast); err != nil {
		t.Fatal(err)
	}
	before := inputState(t, r, ctx, id)
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "pointer", X: floatPtr(100), Y: floatPtr(100)}, natural); err != nil {
		t.Fatal(err)
	}
	after := inputState(t, r, ctx, id)
	var moves int
	for _, event := range after.Events[len(before.Events):] {
		if event.Type == "pointermove" {
			if moves == 0 && math.Hypot(event.X-600, event.Y-400) > 80 {
				t.Fatalf("Natural started from stale coordinates after Fast: (%v,%v)", event.X, event.Y)
			}
			moves++
		}
	}
	if moves < 3 {
		t.Fatalf("Natural path did not run: %d moves", moves)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "scroll", Y: floatPtr(30)}, fast); err != nil {
		t.Fatal(err)
	}
	if result, err := r.Verify(ctx, id, domain.Verification{Selector: "#state", Text: `"type":"wheel"`}); err != nil || !result.Confirmed {
		t.Fatalf("wheel event did not arrive: %+v %v", result, err)
	}
	state := inputState(t, r, ctx, id)
	var wheel bool
	for _, event := range state.Events[len(after.Events):] {
		if event.Type == "wheel" {
			wheel = true
			if event.X != 100 || event.Y != 100 {
				t.Fatalf("Fast wheel used stale position after Natural: (%v,%v)", event.X, event.Y)
			}
		}
	}
	if !wheel {
		t.Fatal("Fast wheel missing")
	}
	// Failed actionability must not restore Rod's older Fast-mode position.
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#hidden"}, fast); err == nil {
		t.Fatal("hidden target unexpectedly clicked")
	}
	beforeFailedClick := inputState(t, r, ctx, id)
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "pointer", X: floatPtr(200), Y: floatPtr(200)}, natural); err != nil {
		t.Fatal(err)
	}
	assertFirstMove := func(offset int, originX, originY float64) {
		t.Helper()
		state := inputState(t, r, ctx, id)
		for _, event := range state.Events[offset:] {
			if event.Type == "pointermove" {
				if math.Hypot(event.X-originX, event.Y-originY) > 80 {
					t.Fatalf("failed Fast action replaced the last acknowledged cursor: (%v,%v), expected near (%v,%v)", event.X, event.Y, originX, originY)
				}
				return
			}
		}
		t.Fatal("next Natural action did not move the mouse")
	}
	assertFirstMove(len(beforeFailedClick.Events), 100, 100)
}

func TestQWERTYHandAndFingerReachPacing(t *testing.T) {
	// The same left pinky moves between A and Q; switching from A to J changes hands.
	// Natural typing adds this cost to its browser-observed key flight delay.
	a, q, j := desktopKeys["a"], desktopKeys["q"], desktopKeys["j"]
	if a == nil || q == nil || j == nil || a.finger != q.finger || a.hand == j.hand {
		t.Fatal("US-QWERTY hand/finger map changed")
	}
	sameFinger := reachCost(q, a)
	oppositeHand := reachCost(j, a)
	if sameFinger < 20 || oppositeHand != -5 || sameFinger-oppositeHand < 25 {
		t.Fatalf("QWERTY reach cost lost: same finger %.1f ms, opposite hand %.1f ms", sameFinger, oppositeHand)
	}
	if reachCost(desktopKeys["!"], desktopKeys["1"]) != 17 {
		t.Fatal("shifted punctuation lost its physical key position")
	}
	if reachCost(desktopKeys["a"], desktopKeys[" "]) != 0 {
		t.Fatal("space must not impose a hand reach cost")
	}
}

func TestNaturalInputTrustedEventsAndCancellation(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Input</title><textarea id="draft"></textarea><div style="height:1200px"></div><button id="bottom" onclick="document.querySelector('#outcome').textContent='clicked'">Bottom</button><p id="outcome"></p><button id="reset" onclick="events.length=0;keyTimes.length=0;document.querySelector('#state').textContent=JSON.stringify({value:document.querySelector('#draft').value,events})">Reset</button><pre id="state"></pre><pre id="timing"></pre><script>const events=[],keyTimes=[];for(const type of ['keydown','keyup','pointermove','pointerdown','pointerup','click','wheel'])document.addEventListener(type,e=>{events.push({type,key:e.key,shift:e.shiftKey,trusted:e.isTrusted,x:e.clientX,y:e.clientY,at:e.timeStamp});if(type==='keydown'){keyTimes.push({key:e.key,at:e.timeStamp});document.querySelector('#timing').textContent=JSON.stringify(keyTimes)}document.querySelector('#state').textContent=JSON.stringify({value:document.querySelector('#draft').value,events})},{capture:true})</script>`))
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, Interaction: "natural", StartURL: server.URL})
	if e != nil {
		t.Fatal(e)
	}
	text := "Ab!+ 中文 👩‍💻\n"
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#draft", Text: text}); e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "press", Key: "+"}); e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "scroll", Y: floatPtr(180)}); e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#bottom"}); e != nil {
		t.Fatal(e)
	}
	verified, e := r.Verify(ctx, id, domain.Verification{Selector: "#outcome", Text: "clicked"})
	if e != nil || !verified.Confirmed {
		t.Fatalf("natural click: %+v %v", verified, e)
	}
	state := inputState(t, r, ctx, id)
	if state.Value != text+"+" {
		t.Fatalf("natural input changed text: %q", state.Value)
	}
	var moves, wheels int
	var shifted, plus bool
	var lastMoveX, lastMoveY float64
	var movedBeforePress, checkedPress bool
	down := map[string]int{}
	for _, event := range state.Events {
		if !event.Trusted {
			t.Fatalf("synthetic event: %+v", event)
		}
		if event.Type == "pointermove" {
			moves++
			lastMoveX, lastMoveY = event.X, event.Y
			movedBeforePress = true
		}
		if event.Type == "pointerdown" && movedBeforePress {
			if math.Abs(event.X-lastMoveX) > 2 || math.Abs(event.Y-lastMoveY) > 2 {
				t.Fatalf("pointer press missed the final natural move: move=(%.1f,%.1f) down=(%.1f,%.1f)", lastMoveX, lastMoveY, event.X, event.Y)
			}
			checkedPress = true
		}
		if event.Type == "wheel" {
			wheels++
		}
		if event.Type == "keydown" {
			down[event.Key]++
			if event.Key == "A" && event.Shift {
				shifted = true
			}
			if event.Key == "+" {
				plus = true
			}
		}
		if event.Type == "keyup" {
			down[event.Key]--
		}
	}
	if moves < 5 || wheels < 2 || !shifted || !plus || !checkedPress {
		t.Fatalf("natural event coverage moves=%d wheels=%d shifted=%v plus=%v press=%v", moves, wheels, shifted, plus, checkedPress)
	}
	for key, count := range down {
		if count != 0 {
			t.Fatalf("held key %q after action: %d", key, count)
		}
	}
	// Interleave the compared reaches so browser load and local tempo drift
	// affect adjacent samples, rather than two separate blocks of typing.
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#draft", Text: strings.Repeat("aqaj", 16)}); e != nil {
		t.Fatal(e)
	}
	timingRecords, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#timing"})
	if e != nil || len(timingRecords.Records) != 1 {
		t.Fatalf("timing extraction: %+v %v", timingRecords.Records, e)
	}
	var keyTimes []struct {
		Key string  `json:"key"`
		At  float64 `json:"at"`
	}
	if e = json.Unmarshal([]byte(timingRecords.Records[0].Text), &keyTimes); e != nil {
		t.Fatal(e)
	}
	var sameTotal, oppositeTotal float64
	var sameCount, oppositeCount int
	for i := 1; i < len(keyTimes); i++ {
		if keyTimes[i-1].Key != "a" {
			continue
		}
		gap := keyTimes[i].At - keyTimes[i-1].At
		if keyTimes[i].Key == "q" {
			sameTotal += gap
			sameCount++
		}
		if keyTimes[i].Key == "j" {
			oppositeTotal += gap
			oppositeCount++
		}
	}
	if sameCount < 12 || oppositeCount < 12 || sameTotal/float64(sameCount) <= oppositeTotal/float64(oppositeCount)+8 {
		t.Fatalf("browser key timing lost QWERTY reach difference: same %.1f ms (%d), opposite %.1f ms (%d)", sameTotal/float64(sameCount), sameCount, oppositeTotal/float64(oppositeCount), oppositeCount)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#reset"}); e != nil {
		t.Fatal(e)
	}
	short, cancelTyping := context.WithCancel(ctx)
	go func() { time.Sleep(130 * time.Millisecond); cancelTyping() }()
	err := r.Act(short, id, domain.BrowserAction{Type: "type", Selector: "#draft", Text: strings.Repeat("a", 150)})
	var coded *Error
	if !errors.As(err, &coded) || coded.Code != "ACTION_CANCELLED" {
		t.Fatalf("cancellation: %v", err)
	}
	state = inputState(t, r, ctx, id)
	down = map[string]int{}
	for _, event := range state.Events {
		if event.Type == "keydown" {
			down[event.Key]++
		}
		if event.Type == "keyup" {
			down[event.Key]--
		}
	}
	for key, count := range down {
		if count != 0 {
			t.Fatalf("held key %q after cancellation: %d", key, count)
		}
	}
}

func TestNaturalSequentialPracticeFieldsHeaded(t *testing.T) {
	if os.Getenv("APERTURE_TEST_HEADED") != "1" {
		t.Skip("set APERTURE_TEST_HEADED=1 to exercise a visible native browser")
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" {
		t.Skip("headed browser needs an X11 display")
	}
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><title>Practice fields</title><style>main{display:grid;grid-template-columns:2fr 1fr;gap:2rem;margin:2rem}input,textarea{display:block;width:100%;margin:1rem 0}textarea{height:8rem}</style><main><section><h1>Try a complete browser workflow.</h1><input id="search"></section><aside><form id="compose"><label for="post-title">Title</label><input id="post-title" name="title" required maxlength="200"><label for="post-content">Content</label><textarea id="post-content" name="content" required></textarea></form><pre id="events"></pre></aside></main><script>const events=[];for(const kind of ['focusin','focusout','keydown','keyup','input'])document.addEventListener(kind,e=>{if(e.target.id!=='post-title'&&e.target.id!=='post-content')return;events.push({kind,target:e.target.id,key:e.key||'',active:document.activeElement?.id||''});document.querySelector('#events').textContent=JSON.stringify(events)},{capture:true})</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1280, Height: 800}, Interaction: "natural", StartURL: server.URL}, func(in *domain.RuntimeLaunch) { in.Display = domain.DisplayWindow })
	if e != nil {
		t.Fatal(e)
	}
	pollCtx, stopPolling := context.WithCancel(ctx)
	pollDone := make(chan struct{})
	pollErrors := make(chan error, 1)
	go func() {
		defer close(pollDone)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				inspection, stop := context.WithTimeout(pollCtx, 1500*time.Millisecond)
				_, infoErr := r.Info(inspection, id)
				if infoErr == nil {
					_, infoErr = r.Screenshot(inspection, id)
				}
				stop()
				if infoErr != nil && pollCtx.Err() == nil {
					select {
					case pollErrors <- infoErr:
					default:
					}
					return
				}
			}
		}
	}()
	defer func() { stopPolling(); <-pollDone }()
	title := "Restart confirmation 1791018170866"
	content := "A real local practice note for restart verification."
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#post-title", Text: title}); e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#post-content", Text: content}); e != nil {
		s, _ := r.get(id)
		p, _ := s.current("")
		v, _ := p.page.Eval(`() => ({active:document.activeElement?.id,title:document.querySelector('#post-title').value,content:document.querySelector('#post-content').value,events:document.querySelector('#events').textContent.slice(-2000)})`)
		t.Fatalf("second natural fill: %v state=%s", e, v.Value.JSON("", ""))
	}
	verified, e := r.Verify(ctx, id, domain.Verification{Selector: "#events", Text: "post-content"})
	if e != nil || !verified.Confirmed {
		t.Fatalf("no content input events: %+v %v", verified, e)
	}
	select {
	case pollErr := <-pollErrors:
		t.Fatalf("concurrent preview/state polling failed: %v", pollErr)
	default:
	}
}

func TestStructuredInputsFillInBothModes(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>Structured</title><main><input id="date" type="date"><input id="time" type="time"><input id="datetime" type="datetime-local"><input id="month" type="month"><input id="week" type="week"><input id="range" type="range"><input id="color" type="color"><input id="readonly-date" type="date" readonly value="2026-01-01"><input id="focus-lock" type="date" value="2026-01-01" onfocus="this.readOnly=true"><pre id="state"></pre></main><script>for(const input of document.querySelectorAll('input'))input.addEventListener('change',()=>{document.querySelector('#state').textContent=JSON.stringify(Object.fromEntries(Array.from(document.querySelectorAll('input'),e=>[e.id,e.value])))})</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	r := testRuntime(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	values := map[string]string{"date": "2026-10-03", "time": "13:45", "datetime": "2026-10-03T13:45", "month": "2026-10", "week": "2026-W40", "range": "42", "color": "#12ab34"}
	for _, mode := range []domain.InteractionMode{"instant", "natural"} {
		id := uuid.NewString()
		data := filepath.Join(root, string(mode))
		for _, dir := range []string{data, filepath.Join(root, "artifacts"), filepath.Join(root, "uploads")} {
			if e := os.MkdirAll(dir, 0700); e != nil {
				t.Fatal(e)
			}
		}
		_, e := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, Interaction: mode, StartURL: server.URL}, func(in *domain.RuntimeLaunch) { in.DataDir = data }))
		if e != nil {
			t.Fatal(e)
		}
		for _, kind := range []string{"date", "time", "datetime", "month", "week", "range", "color"} {
			if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#" + kind, Text: values[kind]}); e != nil {
				t.Fatalf("%s %s fill: %v", mode, kind, e)
			}
		}
		if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#readonly-date", Text: "2026-12-31"}); e == nil {
			t.Fatalf("%s fill mutated a readonly structured input", mode)
		}
		if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#focus-lock", Text: "2026-12-31"}); e == nil {
			t.Fatalf("%s fill mutated a structured input made readonly on focus", mode)
		}
		capture, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#state"})
		if e != nil || len(capture.Records) != 1 {
			t.Fatalf("%s state %+v: %v", mode, capture.Records, e)
		}
		var actual map[string]string
		if e = json.Unmarshal([]byte(capture.Records[0].Text), &actual); e != nil {
			t.Fatal(e)
		}
		for kind, want := range values {
			if actual[kind] != want {
				t.Fatalf("%s %s value=%q want=%q", mode, kind, actual[kind], want)
			}
		}
		if actual["readonly-date"] != "2026-01-01" {
			t.Fatalf("%s readonly date changed to %q", mode, actual["readonly-date"])
		}
		if actual["focus-lock"] != "2026-01-01" {
			t.Fatalf("%s focus-locked date changed to %q", mode, actual["focus-lock"])
		}
		if _, e = r.Stop(ctx, id); e != nil {
			t.Fatal(e)
		}
	}
}

func floatPtr(v float64) *float64 { return &v }

func inputState(t *testing.T, r *Runtime, ctx context.Context, id string) struct {
	Value  string `json:"value"`
	Events []struct {
		Type, Key      string
		Shift, Trusted bool
		X, Y, At       float64
	} `json:"events"`
} {
	t.Helper()
	capture, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#state"})
	if e != nil || len(capture.Records) != 1 {
		t.Fatalf("events extract: %+v %v", capture.Records, e)
	}
	var state struct {
		Value  string `json:"value"`
		Events []struct {
			Type, Key      string
			Shift, Trusted bool
			X, Y, At       float64
		} `json:"events"`
	}
	if e = json.Unmarshal([]byte(capture.Records[0].Text), &state); e != nil {
		t.Fatal(e)
	}
	return state
}
