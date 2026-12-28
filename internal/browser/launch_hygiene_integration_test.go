package browser

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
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
		in.Proxy = &domain.RuntimeProxy{Server: proxy.URL, Username: "popup-user", Password: "popup-secret"}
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
			capture, err := r.Extract(ctx, id, domain.ExtractInput{Selector: "#identity"})
			if err != nil || len(capture.Records) != 1 {
				t.Fatalf("identity capture: %+v, %v", capture.Records, err)
			}
			var identity struct {
				UA              string                            `json:"ua"`
				Brands          []struct{ Brand, Version string } `json:"brands"`
				FullVersionList []struct{ Brand, Version string } `json:"fullVersionList"`
			}
			if err = json.Unmarshal([]byte(capture.Records[0].Text), &identity); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(capture.Records[0].Text, "Headless") {
				t.Fatalf("headless marker remains visible: %s", capture.Records[0].Text)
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

func TestNativeRelaySOCKS5AuthPageWebSocketAndStopCleanup(t *testing.T) {
	requireNativeChrome(t)
	var authCount atomic.Int64
	var wsEchoed atomic.Int64
	socksLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socksLn.Close()
	go func() {
		for {
			conn, err := socksLn.Accept()
			if err != nil {
				return
			}
			go func(sc net.Conn) {
				defer sc.Close()
				var greet [2]byte
				if _, err := io.ReadFull(sc, greet[:]); err != nil || greet[0] != 0x05 {
					return
				}
				methods := make([]byte, greet[1])
				if _, err := io.ReadFull(sc, methods); err != nil {
					return
				}
				_, _ = sc.Write([]byte{0x05, 0x02})
				var ver [2]byte
				if _, err := io.ReadFull(sc, ver[:]); err != nil || ver[0] != 0x01 {
					return
				}
				u := make([]byte, ver[1])
				_, _ = io.ReadFull(sc, u)
				var pl [1]byte
				_, _ = io.ReadFull(sc, pl[:])
				p := make([]byte, pl[0])
				_, _ = io.ReadFull(sc, p)
				if string(u) != "socks-u" || string(p) != "socks-p" {
					_, _ = sc.Write([]byte{0x01, 0x01})
					return
				}
				authCount.Add(1)
				_, _ = sc.Write([]byte{0x01, 0x00})
				var reqHdr [4]byte
				if _, err := io.ReadFull(sc, reqHdr[:]); err != nil || reqHdr[1] != 0x01 {
					return
				}
				switch reqHdr[3] {
				case 0x03:
					var dl [1]byte
					_, _ = io.ReadFull(sc, dl[:])
					_, _ = io.CopyN(io.Discard, sc, int64(dl[0])+2)
				case 0x01:
					_, _ = io.CopyN(io.Discard, sc, 6)
				case 0x04:
					_, _ = io.CopyN(io.Discard, sc, 18)
				}
				_, _ = sc.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 80})

				br := bufio.NewReader(sc)
				for {
					line, err := br.ReadString('\n')
					if err != nil {
						return
					}
					trimmed := strings.TrimSpace(line)
					if trimmed == "" {
						continue
					}
					var wsKey string
					for {
						hl, err := br.ReadString('\n')
						if err != nil {
							return
						}
						ht := strings.TrimSpace(hl)
						if ht == "" {
							break
						}
						if strings.HasPrefix(strings.ToLower(ht), "sec-websocket-key:") {
							wsKey = strings.TrimSpace(strings.SplitN(ht, ":", 2)[1])
						}
					}
					if wsKey != "" {
						sum := sha1.Sum([]byte(wsKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
						accept := base64.StdEncoding.EncodeToString(sum[:])
						_, _ = io.WriteString(sc, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+accept+"\r\n\r\n")
						var fh [2]byte
						if _, err := io.ReadFull(br, fh[:]); err != nil {
							return
						}
						plen := int(fh[1] & 0x7f)
						var mask [4]byte
						if fh[1]&0x80 != 0 {
							_, _ = io.ReadFull(br, mask[:])
						}
						_, _ = io.CopyN(io.Discard, br, int64(plen))
						wsEchoed.Add(1)
						_, _ = sc.Write([]byte{0x81, 0x05, 'w', 's', '-', 'o', 'k'})
						return
					}
					var html string
					if strings.Contains(trimmed, "/popup") {
						html = `<title>SOCKS5 Popup</title><p>Popup via SOCKS5</p>`
					} else {
						html = `<title>SOCKS5 Start</title><button id="pop" onclick="window.open('/popup')">Pop</button>`
					}
					_, _ = io.WriteString(sc, "HTTP/1.1 200 OK\r\nCache-Control: public\r\nContent-Type: text/html\r\nContent-Length: "+strconv.Itoa(len(html))+"\r\nConnection: close\r\n\r\n"+html)
					return
				}
			}(conn)
		}
	}()

	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	const id = "socks5-relay"
	var direct atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { direct.Add(1); w.WriteHeader(403) }))
	t.Cleanup(origin.Close)
	r, _, err := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Interaction: "instant", Viewport: domain.Viewport{Width: 1000, Height: 800}, StartURL: "http://socks-remote.invalid/start"}, func(in *domain.RuntimeLaunch) {
		in.AllowedOrigins = []string{"http://socks-remote.invalid", origin.URL}
		in.Capture = &domain.CapturePolicy{Enabled: true, CaptureBodies: "documents"}
		in.Proxy = &domain.RuntimeProxy{Server: "socks5://" + socksLn.Addr().String(), Username: "socks-u", Password: "socks-p"}
	})
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.get(id)
	if err != nil || s.proxyRelay == nil {
		t.Fatalf("expected active relay on native authenticated SOCKS5 session: s=%+v err=%v", s, err)
	}
	relayAddr := strings.TrimPrefix(s.proxyRelay.Addr(), "http://")

	if err := r.Act(ctx, id, domain.BrowserAction{Type: "click", Selector: "#pop"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var popupOK bool
	for time.Now().Before(deadline) {
		info, _ := r.Info(ctx, id)
		for _, page := range info.Pages {
			if page.Title == "SOCKS5 Popup" {
				obs, err := r.Observe(ctx, id, page.ID)
				if err == nil && strings.Contains(obs.Text, "Popup via SOCKS5") {
					popupOK = true
					break
				}
			}
		}
		if popupOK {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !popupOK {
		t.Fatal("popup failed to load via authenticated SOCKS5 relay")
	}

	ev, err := r.Evaluate(ctx, id, domain.EvaluateInput{
		World:      domain.WorldIsolated,
		Expression: `new Promise((res, rej) => { const w = new WebSocket("ws://socks-remote.invalid/ws"); w.onopen = () => w.send("hi"); w.onmessage = (e) => res(e.data); w.onerror = () => rej("ws error"); })`,
		TimeoutMS:  5000,
	})
	if err != nil || !strings.Contains(string(ev.Value), "ws-ok") {
		t.Fatalf("WebSocket through SOCKS5 relay failed: ev=%+v err=%v", ev, err)
	}
	if authCount.Load() == 0 || wsEchoed.Load() == 0 {
		t.Fatalf("SOCKS5 relay counters invalid: auth=%d ws=%d", authCount.Load(), wsEchoed.Load())
	}

	// Chromium emits the public request proof on the loopback test origin.
	// Keep the .invalid popup and WebSocket path above as a separate route test.
	address := origin.URL + "/popup"
	if err := r.Act(ctx, id, domain.BrowserAction{Type: "newPage", URL: address}); err != nil {
		t.Fatal(err)
	}
	waitForCaptureDiagnostic(t, ctx, r, id, address)
	archive, err := r.CaptureEvidence(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	var public domain.CaptureRecord
	for _, record := range archive.Records {
		if record.URL == address {
			public = record
		}
	}
	if direct.Load() != 0 || public.State != "complete" || !strings.Contains(string(archive.Bodies[public.SHA256]), "Popup via SOCKS5") {
		t.Fatalf("SOCKS5 public archive state %q reason %q, direct visits %d", public.State, public.Reason, direct.Load())
	}
	if _, err := r.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if c, dialErr := net.DialTimeout("tcp", relayAddr, time.Second); dialErr == nil {
		_ = c.Close()
		t.Fatalf("relay listener %s remained open after Stop", relayAddr)
	}
}

func TestProxiedGeolocationDeniedManualGrantAndDirectCleanup(t *testing.T) {
	requireNativeChrome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>Geo Test</title><p>Ready</p>`)
	}))
	defer srv.Close()

	// Seed a proxy forwarding to srv so proxied navigation hits srv cleanly over HTTP proxy.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp, err := http.Get(srv.URL + r.URL.Path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.Copy(w, resp.Body)
	}))
	defer proxy.Close()

	root := t.TempDir()
	prepareTestDirectories(t, root)
	dataDir := filepath.Join(root, "profile")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// 1. Initialize profile on direct launch so engine policy is recorded, then seed a saved allow exception.
	const initID = "geo-init"
	r0, _, err := startSession(t, root, ctx, initID, domain.Profile{Engine: "chromium", Interaction: "instant", Viewport: domain.Viewport{Width: 1000, Height: 700}, StartURL: srv.URL}, func(in *domain.RuntimeLaunch) {
		in.DataDir = dataDir
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r0.Stop(ctx, initID); err != nil {
		t.Fatal(err)
	}
	prefsPath := filepath.Join(dataDir, "Default", "Preferences")
	prefsMap := map[string]any{}
	if existing, err := os.ReadFile(prefsPath); err == nil {
		_ = json.Unmarshal(existing, &prefsMap)
	}
	prefsMap["profile"] = map[string]any{
		"content_settings": map[string]any{
			"exceptions": map[string]any{
				"geolocation": map[string]any{
					srv.URL + ",*": map[string]any{"setting": 1},
				},
			},
		},
	}
	mergedPrefs, _ := json.Marshal(prefsMap)
	if err := os.WriteFile(prefsPath, mergedPrefs, 0600); err != nil {
		t.Fatal(err)
	}

	// 2. Proxied profile with auto geolocation must override saved exceptions and deny permission/getCurrentPosition.
	const proxiedID = "geo-proxied"
	r, _, err := startSession(t, root, ctx, proxiedID, domain.Profile{Engine: "chromium", Interaction: "instant", Viewport: domain.Viewport{Width: 1000, Height: 700}, StartURL: srv.URL + "/page"}, func(in *domain.RuntimeLaunch) {
		in.DataDir = dataDir
		in.Proxy = &domain.RuntimeProxy{Server: proxy.URL}
	})
	if err != nil {
		t.Fatal(err)
	}
	evDenied, err := r.Evaluate(ctx, proxiedID, domain.EvaluateInput{
		World: domain.WorldPage,
		Expression: `(async () => {
			const perm = await navigator.permissions.query({name: 'geolocation'});
			const code = await new Promise((res) => navigator.geolocation.getCurrentPosition(() => res(0), (e) => res(e.code), {timeout: 3000}));
			return {state: perm.state, code};
		})()`,
		TimeoutMS: 5000,
	})
	if err != nil || !strings.Contains(string(evDenied.Value), `"denied"`) || !strings.Contains(string(evDenied.Value), `"code":1`) {
		t.Fatalf("expected geolocation denied on proxied profile, got ev=%+v err=%v", evDenied, err)
	}
	if _, err := r.Stop(ctx, proxiedID); err != nil {
		t.Fatal(err)
	}

	// 3. Manual geolocation grants and overrides exact coordinates.
	const manualID = "geo-manual"
	lat, lon, acc := 35.6762, 139.6503, 25.0
	r2 := New(root)
	defer r2.Close()
	if _, err := r2.Launch(ctx, domain.RuntimeLaunch{
		SessionID:   manualID,
		DataDir:     dataDir,
		ArtifactDir: filepath.Join(root, "artifacts"),
		UploadDir:   filepath.Join(root, "uploads"),
		Display:     domain.DisplayHeadless,
		Profile: domain.Profile{
			Engine:      "chromium",
			Interaction: "instant",
			Viewport:    domain.Viewport{Width: 1000, Height: 700},
			StartURL:    srv.URL + "/manual",
			Geolocation: &domain.GeolocationPolicy{Mode: "manual", Latitude: &lat, Longitude: &lon, Accuracy: &acc},
		},
		Proxy: &domain.RuntimeProxy{Server: proxy.URL},
	}); err != nil {
		t.Fatal(err)
	}
	evManual, err := r2.Evaluate(ctx, manualID, domain.EvaluateInput{
		World: domain.WorldPage,
		Expression: `new Promise((res) => navigator.geolocation.getCurrentPosition(
			(p) => res({lat: p.coords.latitude, lon: p.coords.longitude}),
			(e) => res({code: e.code, msg: e.message}),
			{timeout: 3000}
		))`,
		TimeoutMS: 5000,
	})
	if err != nil || !strings.Contains(string(evManual.Value), "35.6762") || !strings.Contains(string(evManual.Value), "139.6503") {
		t.Fatalf("expected manual coordinates on proxied profile, got ev=%+v err=%v", evManual, err)
	}
	if _, err := r2.Stop(ctx, manualID); err != nil {
		t.Fatal(err)
	}

	// 4. Switching back to direct cleans up Preferences geolocation keys.
	const directID = "geo-direct"
	if _, err := r2.Launch(ctx, domain.RuntimeLaunch{
		SessionID:   directID,
		DataDir:     dataDir,
		ArtifactDir: filepath.Join(root, "artifacts"),
		UploadDir:   filepath.Join(root, "uploads"),
		Display:     domain.DisplayHeadless,
		Profile: domain.Profile{
			Engine:      "chromium",
			Interaction: "instant",
			Viewport:    domain.Viewport{Width: 1000, Height: 700},
			StartURL:    srv.URL,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := r2.Stop(ctx, directID); err != nil {
		t.Fatal(err)
	}
	rawPrefs, err := os.ReadFile(prefsPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsedPrefs struct {
		Profile struct {
			DefaultContentSettingValues map[string]any `json:"default_content_setting_values"`
			ContentSettings             struct {
				Exceptions struct {
					Geolocation map[string]any `json:"geolocation"`
				} `json:"exceptions"`
			} `json:"content_settings"`
		} `json:"profile"`
		WebRTC map[string]any `json:"webrtc"`
	}
	if err := json.Unmarshal(rawPrefs, &parsedPrefs); err != nil {
		t.Fatal(err)
	}
	if _, ok := parsedPrefs.Profile.DefaultContentSettingValues["geolocation"]; ok {
		t.Fatalf("direct switch left default geolocation override in Preferences: %s", rawPrefs)
	}
	if _, ok := parsedPrefs.Profile.ContentSettings.Exceptions.Geolocation[srv.URL+",*"]; !ok {
		t.Fatalf("direct switch wiped user saved geolocation site exception: %s", rawPrefs)
	}
	for _, key := range []string{"ip_handling_policy", "multiple_routes_enabled", "nonproxied_udp_enabled"} {
		if _, ok := parsedPrefs.WebRTC[key]; ok {
			t.Fatalf("direct switch left webrtc %s override in Preferences: %s", key, rawPrefs)
		}
	}
}
