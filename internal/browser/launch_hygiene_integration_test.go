package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestAuthenticatedProxyPopupAtSessionStart(t *testing.T) {
	requireNativeChrome(t)
	var authenticated atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if request.URL.Path == "/start" {
			_, _ = io.WriteString(w, `<title>Start</title><button id="popup" onclick="window.open('/popup')">Open popup</button>`)
			return
		}
		if request.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("popup-user:popup-secret")) {
			w.Header().Set("Proxy-Authenticate", `Basic realm="popup"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		authenticated.Add(1)
		_, _ = io.WriteString(w, `<title>Authenticated popup</title><p>Popup loaded through the proxy</p>`)
	}))
	defer proxy.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	const id = "proxy-popup"
	// Workspace profiles always carry a viewport; without one the headless
	// popup lays out at 0x0 and observation finds no visible text.
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Interaction: "instant", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: "http://aperture-popup.invalid/start"}, func(in *domain.RuntimeLaunch) {
		in.Proxy = &domain.ProxyConfig{Server: proxy.URL, Username: "popup-user", Password: "popup-secret"}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#popup"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		info, err := r.Info(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, page := range info.Pages {
			if page.Title == "Authenticated popup" {
				observation, err := r.Observe(ctx, id, page.ID)
				if err != nil || !strings.Contains(observation.Text, "Popup loaded through the proxy") || authenticated.Load() == 0 {
					t.Fatalf("popup did not load through its proxy: %+v, %v", observation, err)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("popup hung waiting for proxy authentication")
}

func TestObservationCapsVisibleControls(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>Visible form</title>`+strings.Repeat(`<a href="/hidden" hidden>Hidden link</a><input disabled style="display:none">`, 300)+`<form><label for="draft">Draft</label><input id="draft"><button type="button">Save draft</button></form>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	const id = "visible-controls"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Interaction: "instant", StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	observation, err := r.Observe(ctx, id, "", domain.ObserveOptions{InteractiveOnly: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(observation.Elements) != 2 {
		t.Fatalf("visible form controls were lost behind hidden elements: %+v", observation.Elements)
	}
	for _, element := range observation.Elements {
		if element.Tag == "input" && element.Name == "Draft" && element.Ref != "" {
			if err = r.Act(ctx, id, domain.BrowserAction{Type: "fill", Ref: element.Ref, Revision: &observation.Revision, Text: "Referenced control"}); err != nil {
				t.Fatal(err)
			}
			updated, err := r.Observe(ctx, id, "")
			if err != nil {
				t.Fatal(err)
			}
			for _, value := range updated.Elements {
				if value.Tag == "input" && value.Value == "Referenced control" {
					return
				}
			}
			t.Fatalf("referenced form control did not receive input: %+v", updated.Elements)
		}
	}
	t.Fatalf("visible draft field has no reference: %+v", observation.Elements)
}

func TestRecordingSurvivesActiveTabClosure(t *testing.T) {
	requireNativeChrome(t)
	if !recordingAvailable() {
		t.Skip("recording requires ffmpeg")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if request.URL.Path == "/popup" {
			_, _ = io.WriteString(w, `<title>Recorded popup</title><button id="close" onclick="setTimeout(()=>window.close(),100)">Close this tab</button>`)
			return
		}
		_, _ = io.WriteString(w, `<title>Remaining page</title><button id="popup" onclick="window.open('/popup')">Open popup</button>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	const id = "record-tab-close"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Interaction: "instant", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#popup"}); err != nil {
		t.Fatal(err)
	}
	var popup string
	deadline := time.Now().Add(5 * time.Second)
	for popup == "" && time.Now().Before(deadline) {
		info, err := r.Info(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, page := range info.Pages {
			if page.Title == "Recorded popup" {
				popup = page.ID
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if popup == "" {
		t.Fatal("recording popup did not load")
	}
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "switchPage", PageID: popup}); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Record(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if err = r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#close"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	artifact, err := r.Record(ctx, id, false)
	if err != nil || artifact == nil || artifact.Bytes == 0 {
		t.Fatalf("recording was discarded after a tab closed: %+v, %v", artifact, err)
	}
	if stat, err := os.Stat(artifact.Path); err != nil || stat.Size() != artifact.Bytes {
		t.Fatalf("recording file was not retained: %v", err)
	}
	data, err := json.Marshal(artifact)
	if err != nil {
		t.Fatal(err)
	}
	var reported struct {
		SkippedFrames int `json:"skippedFrames"`
	}
	if err = json.Unmarshal(data, &reported); err != nil || reported.SkippedFrames == 0 {
		t.Fatalf("recording did not report skipped frames: %s, %v", data, err)
	}
	observation, err := r.Observe(ctx, id, "")
	if err != nil || observation.Title != "Remaining page" {
		t.Fatalf("capture did not recover to the remaining page: %+v, %v", observation, err)
	}
}

func TestHeadlessIdentityKeepsActualEngineVersion(t *testing.T) {
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>Identity</title><pre id="identity"></pre><script>
(async()=>{const data=navigator.userAgentData;const high=await data.getHighEntropyValues(['fullVersionList']);document.querySelector('#identity').textContent=JSON.stringify({ua:navigator.userAgent,brands:data.brands,fullVersionList:high.fullVersionList})})()
</script>`)
	}))
	defer server.Close()
	// A missing locale must not bypass the headless UA correction.
	for _, locale := range []string{"", "en-US"} {
		t.Run("locale="+locale, func(t *testing.T) {
			root := t.TempDir()
			prepareTestDirectories(t, root)
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			const id = "headless-identity"
			r, info, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: locale, StartURL: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			verified, err := r.Verify(ctx, id, domain.Verification{Selector: "#identity", Text: "fullVersionList"})
			if err != nil || !verified.Confirmed {
				t.Fatalf("identity fixture did not finish: %+v, %v", verified, err)
			}
			records, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#identity"})
			if err != nil || len(records) != 1 {
				t.Fatalf("identity capture: %+v, %v", records, err)
			}
			var identity struct {
				UA              string                            `json:"ua"`
				Brands          []struct{ Brand, Version string } `json:"brands"`
				FullVersionList []struct{ Brand, Version string } `json:"fullVersionList"`
			}
			if err = json.Unmarshal([]byte(records[0].Text), &identity); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(records[0].Text, "Headless") {
				t.Fatalf("headless marker remains visible: %s", records[0].Text)
			}
			version := strings.SplitN(info.Version, "/", 2)
			if len(version) != 2 {
				t.Fatalf("unrecognized launched version %q", info.Version)
			}
			major := strings.SplitN(version[1], ".", 2)[0]
			uaVersion := regexp.MustCompile(`Chrome/([0-9]+)\.`).FindStringSubmatch(identity.UA)
			if len(uaVersion) != 2 || uaVersion[1] != major {
				t.Fatalf("UA and engine disagree: %q, %q", identity.UA, info.Version)
			}
			brandMatches, fullMatches := false, false
			for _, brand := range identity.Brands {
				if strings.Contains(brand.Brand, "Chrom") && brand.Version == major {
					brandMatches = true
				}
			}
			for _, brand := range identity.FullVersionList {
				if strings.Contains(brand.Brand, "Chrom") && brand.Version == version[1] {
					fullMatches = true
				}
			}
			if !brandMatches || !fullMatches {
				t.Fatalf("client hints lost the launched version: %+v, %q", identity, info.Version)
			}
		})
	}
}
