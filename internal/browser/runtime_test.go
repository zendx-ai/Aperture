package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestRealNativeBrowserWorkspaceFlow(t *testing.T) {
	if os.Getenv("APERTURE_TEST_RECORDING") == "1" && !recordingAvailable() {
		t.Fatal("APERTURE_TEST_RECORDING requires ffmpeg or APERTURE_FFMPEG_PATH")
	}
	if len((&Runtime{dataDir: t.TempDir()}).nativeExecutables()) == 0 {
		t.Skip("native Chrome unavailable")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>Practice</title><main><input id="draft"><button id="publish" onclick="document.querySelector('#result').textContent='Published '+document.querySelector('#draft').value">Publish</button><p id="result"></p><article data-record><a href="/source">中文 source</a></article></main>`))
	}))
	defer server.Close()
	root := t.TempDir()
	for _, dir := range []string{"profile", "artifacts", "uploads"} {
		if e := os.MkdirAll(filepath.Join(root, dir), 0700); e != nil {
			t.Fatal(e)
		}
	}
	r := New(root)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	id := randomID()
	launch := domain.RuntimeLaunch{SessionID: id, Profile: domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: server.URL}, DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"), Headless: true}
	info, e := r.Launch(ctx, launch)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if info.Version == "" || info.ActivePageID == nil {
		t.Fatalf("incomplete runtime info: %+v", info)
	}
	if info.Metrics.Requests == 0 || info.Metrics.ResponseBytes == 0 {
		t.Fatalf("network metrics were not collected: %+v", info.Metrics)
	}
	ob, e := r.Observe(ctx, id, "")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(ob.Text, "中文 source") {
		t.Fatalf("observation missed source: %+v", ob)
	}
	var draftRef string
	for _, element := range ob.Elements {
		if element.Tag == "input" {
			draftRef = element.Ref
		}
	}
	if draftRef == "" {
		t.Fatalf("missing input ref: %+v", ob.Elements)
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Ref: draftRef, Revision: &ob.Revision, Text: "Hello 中文 👋"}); e != nil {
		t.Fatal(e)
	}
	before, e := r.DraftDigest(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	if before == "" {
		t.Fatal("empty digest")
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#publish", Revision: &ob.Revision}); e != nil {
		t.Fatal(e)
	}
	verified, e := r.Verify(ctx, id, domain.Verification{Selector: "#result", Text: "Hello 中文 👋"})
	if e != nil || !verified.Confirmed {
		t.Fatalf("verification: %+v, %v", verified, e)
	}
	records, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "[data-record]"})
	if e != nil || len(records) != 1 || records[0].SourceURL == "" {
		t.Fatalf("records: %+v, %v", records, e)
	}
	shot, e := r.Screenshot(ctx, id)
	if e != nil || len(shot) < 1000 {
		t.Fatalf("screenshot: %d bytes, %v", len(shot), e)
	}
	if recordingAvailable() {
		if _, e = r.Record(ctx, id, true); e != nil {
			t.Fatal(e)
		}
		time.Sleep(500 * time.Millisecond)
		asset, e := r.Record(ctx, id, false)
		if e != nil || asset == nil || asset.Bytes < 100 {
			t.Fatalf("recording: %+v, %v", asset, e)
		}
	}
	if _, e = r.Stop(ctx, id); e != nil {
		t.Fatal(e)
	}
}

func TestRealPagesAndUpload(t *testing.T) {
	for _, engine := range []string{"chromium", "fingerprint"} {
		t.Run(engine, func(t *testing.T) {
			if engine == "fingerprint" {
				if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
					t.Skip("set APERTURE_TEST_FINGERPRINT=1 to test worker uploads")
				}
				if status := fingerprintAvailability(context.Background()); !status.available {
					t.Fatalf("fingerprint worker unavailable: %s", status.reason)
				}
			} else if len((&Runtime{dataDir: t.TempDir()}).nativeExecutables()) == 0 {
				t.Skip("native Chrome unavailable")
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(`<!doctype html><title>Upload</title><input id="upload" type="file" onchange="document.querySelector('#file-name').textContent=this.files[0].name"><p id="file-name"></p>`))
			}))
			defer server.Close()
			root := t.TempDir()
			for _, dir := range []string{"profile", "artifacts", "uploads"} {
				if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
					t.Fatal(err)
				}
			}
			fileID := "92f84ee5-69db-4523-9c57-8da8a3c87171"
			if err := os.WriteFile(filepath.Join(root, "uploads", fileID), []byte("中文 document"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "uploads", fileID+".json"), []byte(`{"name":"report.txt","mimeType":"text/plain"}`), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			runtime := New(root)
			defer runtime.Close()
			sessionID := "upload-" + engine
			input := domain.RuntimeLaunch{SessionID: sessionID, Profile: domain.Profile{Engine: domain.EngineKind(engine), Seed: 1440, Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 700}, Interaction: "instant", StartURL: server.URL}, DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"), Headless: true}
			if _, err := runtime.Launch(ctx, input); err != nil {
				t.Fatal(err)
			}
			initial, err := runtime.Observe(ctx, sessionID, "")
			if err != nil {
				t.Fatal(err)
			}
			var fileRef string
			for _, element := range initial.Elements {
				if element.Tag == "input" {
					fileRef = element.Ref
				}
			}
			if fileRef == "" {
				t.Fatal("file input reference missing")
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "newPage", URL: server.URL + "/second"}); err != nil {
				t.Fatal(err)
			}
			pages, err := runtime.Info(ctx, sessionID)
			if err != nil || len(pages.Pages) != 2 || pages.ActivePageID == nil || *pages.ActivePageID == initial.PageID {
				t.Fatalf("new page not active: %+v, %v", pages, err)
			}
			secondPage := *pages.ActivePageID
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "click", Ref: fileRef}); err == nil || !strings.Contains(err.Error(), "reference") {
				t.Fatalf("old-page reference was accepted on new page: %v", err)
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "switchPage", PageID: initial.PageID}); err != nil {
				t.Fatal(err)
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "upload", Selector: "#upload", FileID: fileID}); err != nil {
				t.Fatal(err)
			}
			timeout := 3000
			verified, err := runtime.Verify(ctx, sessionID, domain.Verification{Selector: "#file-name", Text: "report.txt", TimeoutMS: &timeout})
			if err != nil || !verified.Confirmed {
				t.Fatalf("upload was not visible: %+v, %v", verified, err)
			}
			if err := runtime.Act(ctx, sessionID, domain.BrowserAction{Type: "closePage", PageID: secondPage}); err != nil {
				t.Fatal(err)
			}
			pages, err = runtime.Info(ctx, sessionID)
			if err != nil || len(pages.Pages) != 1 || pages.ActivePageID == nil || *pages.ActivePageID != initial.PageID {
				t.Fatalf("page cleanup failed: %+v, %v", pages, err)
			}
			if _, err := runtime.Stop(ctx, sessionID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRealFingerprintWorkerFlow(t *testing.T) {
	if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
		t.Skip("set APERTURE_TEST_FINGERPRINT=1 to run the Docker worker test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if status := fingerprintAvailability(ctx); !status.available {
		t.Fatalf("fingerprint worker unavailable: %s", status.reason)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>Worker</title><main><p id="identity"></p><p id="visits"></p><input id="draft"><button id="save" onclick="localStorage.setItem('draft',document.querySelector('#draft').value);document.querySelector('#result').textContent='Saved'">Save</button><p id="result"></p><article data-record>中文 source</article></main><script>document.querySelector('#identity').textContent=JSON.stringify({hardwareConcurrency:navigator.hardwareConcurrency,locale:Intl.DateTimeFormat().resolvedOptions().locale,timezone:Intl.DateTimeFormat().resolvedOptions().timeZone});const visits=Number(localStorage.getItem('visits')||0)+1;localStorage.setItem('visits',visits);document.querySelector('#visits').textContent='Visit '+visits</script>`))
	}))
	defer server.Close()
	root := t.TempDir()
	for _, dir := range []string{"profile", "other", "artifacts", "uploads"} {
		if e := os.MkdirAll(filepath.Join(root, dir), 0700); e != nil {
			t.Fatal(e)
		}
	}
	r := New(root)
	defer r.Close()
	start := func(id, dir string, seed int) {
		t.Helper()
		_, e := r.Launch(ctx, domain.RuntimeLaunch{SessionID: id, Profile: domain.Profile{Engine: "fingerprint", Seed: seed, Locale: "zh-CN", Timezone: "Asia/Singapore", Viewport: domain.Viewport{Width: 1024, Height: 768}, Interaction: "instant", StartURL: server.URL}, DataDir: filepath.Join(root, dir), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"), Headless: true})
		if e != nil {
			t.Fatal(e)
		}
	}
	identity := func(id string) struct {
		HardwareConcurrency int    `json:"hardwareConcurrency"`
		Locale              string `json:"locale"`
		Timezone            string `json:"timezone"`
	} {
		t.Helper()
		records, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#identity"})
		if e != nil || len(records) != 1 {
			t.Fatalf("identity records %+v: %v", records, e)
		}
		var value struct {
			HardwareConcurrency int    `json:"hardwareConcurrency"`
			Locale              string `json:"locale"`
			Timezone            string `json:"timezone"`
		}
		if e = json.Unmarshal([]byte(records[0].Text), &value); e != nil {
			t.Fatal(e)
		}
		return value
	}
	start("worker-1", "profile", 1000)
	ob, e := r.Observe(ctx, "worker-1", "")
	if e != nil || !strings.Contains(ob.Text, "中文 source") {
		t.Fatalf("observation %+v: %v", ob, e)
	}
	before := identity("worker-1")
	if before.Locale != "zh-CN" || before.Timezone != "Asia/Singapore" {
		t.Fatalf("identity %+v", before)
	}
	if e = r.Act(ctx, "worker-1", domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "中文 👋"}); e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, "worker-1", domain.BrowserAction{Type: "click", Selector: "#save"}); e != nil {
		t.Fatal(e)
	}
	result, e := r.Verify(ctx, "worker-1", domain.Verification{Selector: "#result", Text: "Saved"})
	if e != nil || !result.Confirmed {
		t.Fatalf("verification %+v: %v", result, e)
	}
	image, e := r.Screenshot(ctx, "worker-1")
	if e != nil || len(image) < 1000 {
		t.Fatalf("screenshot %d bytes: %v", len(image), e)
	}
	if _, e = r.Stop(ctx, "worker-1"); e != nil {
		t.Fatal(e)
	}
	start("worker-2", "profile", 1000)
	after := identity("worker-2")
	if after != before {
		t.Fatalf("seed changed after restart: %+v %+v", before, after)
	}
	visits, e := r.Verify(ctx, "worker-2", domain.Verification{Text: "Visit 2"})
	if e != nil || !visits.Confirmed {
		t.Fatalf("persistent state failed: %+v %v", visits, e)
	}
	if _, e = r.Stop(ctx, "worker-2"); e != nil {
		t.Fatal(e)
	}
	start("worker-other", "other", 2000)
	different := identity("worker-other")
	if different.HardwareConcurrency == before.HardwareConcurrency {
		t.Fatalf("seed did not change measured hardwareConcurrency: %+v %+v", before, different)
	}
	if _, e = r.Stop(ctx, "worker-other"); e != nil {
		t.Fatal(e)
	}
}

func TestOfficialChromeForTestingSetup(t *testing.T) {
	if os.Getenv("APERTURE_TEST_BROWSER_SETUP") != "1" {
		t.Skip("set APERTURE_TEST_BROWSER_SETUP=1 for an isolated official Chrome download")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	root := t.TempDir()
	path, err := SetupBrowser(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, filepath.Join(root, "engines", "chrome")+string(filepath.Separator)) {
		t.Fatalf("browser was installed outside private data: %s", path)
	}
	if found := nativeBrowserPath(root); found != path {
		t.Fatalf("installed browser failed digest verification: %s", found)
	}
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil || !strings.Contains(string(out), "Google Chrome for Testing") {
		t.Fatalf("installed browser version unavailable: %q %v", out, err)
	}
	status, err := New(root).Engines(ctx)
	if err != nil || !status[0].Available {
		t.Fatalf("installed engine not discoverable: %+v %v", status, err)
	}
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

func TestFingerprintAuthenticatedProxy(t *testing.T) {
	if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
		t.Skip("set APERTURE_TEST_FINGERPRINT=1 to run the Docker worker proxy test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if status := fingerprintAvailability(ctx); !status.available {
		t.Fatalf("fingerprint worker unavailable: %s", status.reason)
	}
	var authenticated atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<title>Proxied worker</title><p>Reached fixture</p>"))
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expected := "Basic " + base64.StdEncoding.EncodeToString([]byte("worker-user:worker-secret"))
		if r.Header.Get("Proxy-Authorization") != expected {
			w.Header().Set("Proxy-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(407)
			return
		}
		authenticated.Add(1)
		u, e := url.Parse(target.URL)
		if e != nil {
			w.WriteHeader(500)
			return
		}
		u.Path = r.URL.Path
		request, _ := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
		response, e := http.DefaultClient.Do(request)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer response.Body.Close()
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	}))
	defer proxy.Close()
	root := t.TempDir()
	for _, dir := range []string{"profile", "artifacts", "uploads"} {
		if e := os.MkdirAll(filepath.Join(root, dir), 0700); e != nil {
			t.Fatal(e)
		}
	}
	r := New(root)
	defer r.Close()
	id := randomID()
	_, e := r.Launch(ctx, domain.RuntimeLaunch{SessionID: id, Profile: domain.Profile{Engine: "fingerprint", Seed: 3000, Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: target.URL}, Proxy: &domain.ProxyConfig{Server: proxy.URL, Username: "worker-user", Password: "worker-secret"}, DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"), Headless: true})
	if e != nil {
		t.Fatal(e)
	}
	if authenticated.Load() == 0 {
		t.Fatal("fingerprint navigation bypassed authenticated proxy")
	}
	ob, e := r.Observe(ctx, id, "")
	if e != nil || ob.Title != "Proxied worker" {
		t.Fatalf("worker proxy observation %+v: %v", ob, e)
	}
	if _, e = r.Stop(ctx, id); e != nil {
		t.Fatal(e)
	}
}

func TestNaturalInputTrustedEventsAndCancellation(t *testing.T) {
	if len((&Runtime{dataDir: t.TempDir()}).nativeExecutables()) == 0 {
		t.Skip("native Chrome unavailable")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Input</title><textarea id="draft"></textarea><div style="height:1200px"></div><button id="bottom" onclick="document.querySelector('#outcome').textContent='clicked'">Bottom</button><p id="outcome"></p><button id="reset" onclick="events.length=0;keyTimes.length=0;document.querySelector('#state').textContent=JSON.stringify({value:document.querySelector('#draft').value,events})">Reset</button><pre id="state"></pre><pre id="timing"></pre><script>const events=[],keyTimes=[];for(const type of ['keydown','keyup','pointermove','pointerdown','pointerup','click','wheel'])document.addEventListener(type,e=>{events.push({type,key:e.key,shift:e.shiftKey,trusted:e.isTrusted,x:e.clientX,y:e.clientY,at:e.timeStamp});if(type==='keydown'){keyTimes.push({key:e.key,at:e.timeStamp});document.querySelector('#timing').textContent=JSON.stringify(keyTimes)}document.querySelector('#state').textContent=JSON.stringify({value:document.querySelector('#draft').value,events})},{capture:true})</script>`))
	}))
	defer server.Close()
	root := t.TempDir()
	for _, dir := range []string{"profile", "artifacts", "uploads"} {
		if e := os.MkdirAll(filepath.Join(root, dir), 0700); e != nil {
			t.Fatal(e)
		}
	}
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	id := randomID()
	_, e := r.Launch(ctx, domain.RuntimeLaunch{SessionID: id, Profile: domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, Interaction: "natural", StartURL: server.URL}, DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"), Headless: true})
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
	down := map[string]int{}
	for _, event := range state.Events {
		if !event.Trusted {
			t.Fatalf("synthetic event: %+v", event)
		}
		if event.Type == "pointermove" {
			moves++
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
	if moves < 5 || wheels < 2 || !shifted || !plus {
		t.Fatalf("natural event coverage moves=%d wheels=%d shifted=%v plus=%v", moves, wheels, shifted, plus)
	}
	for key, count := range down {
		if count != 0 {
			t.Fatalf("held key %q after action: %d", key, count)
		}
	}
	if e = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Selector: "#draft", Text: strings.Repeat("aq", 16) + " " + strings.Repeat("aj", 16)}); e != nil {
		t.Fatal(e)
	}
	timingRecords, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#timing"})
	if e != nil || len(timingRecords) != 1 {
		t.Fatalf("timing extraction: %+v %v", timingRecords, e)
	}
	var keyTimes []struct {
		Key string  `json:"key"`
		At  float64 `json:"at"`
	}
	if e = json.Unmarshal([]byte(timingRecords[0].Text), &keyTimes); e != nil {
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

func TestNativeAuthenticatedProxyNoDirectFallback(t *testing.T) {
	if len((&Runtime{dataDir: t.TempDir()}).nativeExecutables()) == 0 {
		t.Skip("native Chrome unavailable")
	}
	var viaProxy atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<title>Through proxy</title><p>Fetched</p>"))
	}))
	defer target.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("test-user:test-secret")) {
			w.Header().Set("Proxy-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(407)
			return
		}
		viaProxy.Add(1)
		u, e := url.Parse(r.URL.String())
		if e != nil {
			w.WriteHeader(400)
			return
		}
		u.Host = "127.0.0.1:" + strings.Split(strings.TrimPrefix(target.URL, "http://127.0.0.1:"), "/")[0]
		request, _ := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
		response, e := http.DefaultClient.Do(request)
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer response.Body.Close()
		_, _ = io.Copy(w, response.Body)
	}))
	defer proxy.Close()
	root := t.TempDir()
	for _, dir := range []string{"profile", "artifacts", "uploads"} {
		if e := os.MkdirAll(filepath.Join(root, dir), 0700); e != nil {
			t.Fatal(e)
		}
	}
	r := New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	id := randomID()
	_, e := r.Launch(ctx, domain.RuntimeLaunch{SessionID: id, Profile: domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: target.URL}, Proxy: &domain.ProxyConfig{Server: proxy.URL, Username: "test-user", Password: "test-secret"}, DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"), Headless: true})
	if e != nil {
		t.Fatal(e)
	}
	if viaProxy.Load() == 0 {
		t.Fatal("navigation bypassed configured proxy")
	}
	ob, e := r.Observe(ctx, id, "")
	if e != nil || ob.Title != "Through proxy" {
		t.Fatalf("proxy observation %+v: %v", ob, e)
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
	records, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#state"})
	if e != nil || len(records) != 1 {
		t.Fatalf("events extract: %+v %v", records, e)
	}
	var state struct {
		Value  string `json:"value"`
		Events []struct {
			Type, Key      string
			Shift, Trusted bool
			X, Y, At       float64
		} `json:"events"`
	}
	if e = json.Unmarshal([]byte(records[0].Text), &state); e != nil {
		t.Fatal(e)
	}
	return state
}
