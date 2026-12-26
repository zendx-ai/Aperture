package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

func TestWorkerUploadMountAndPathAreSessionScoped(t *testing.T) {
	root := t.TempDir()
	uploads := filepath.Join(root, "uploads")
	sessionID := "session-one"
	in := domain.RuntimeLaunch{SessionID: sessionID, DataDir: filepath.Join(root, "profile"), UploadDir: uploads, Profile: domain.Profile{}}
	args := workerDockerArgs(in)
	wantMount := "type=bind,source=" + sessionUploadDirectory(uploads, sessionID) + ",target=/uploads,readonly"
	if !slices.Contains(args, wantMount) {
		t.Fatalf("worker does not mount the session staging directory: %q", args)
	}
	for _, arg := range args {
		if arg == "type=bind,source="+uploads+",target=/uploads,readonly" {
			t.Fatal("worker still exposes the shared upload root")
		}
	}

	display := filepath.Join(sessionUploadDirectory(uploads, sessionID), "file-123", "report.txt")
	remote, err := workerUploadPath(uploads, sessionID, display)
	if err != nil {
		t.Fatal(err)
	}
	if remote != "/uploads/file-123/report.txt" || strings.Contains(remote, sessionID) {
		t.Fatalf("container path escaped its session mount: %q", remote)
	}
}

func TestWorkerProxyMountAndSecretHandoff(t *testing.T) {
	root := t.TempDir()
	prepareTestDirectories(t, root)
	uploads := filepath.Join(root, "uploads")
	sessionID := "worker-proxy-session"
	in := domain.RuntimeLaunch{
		SessionID: sessionID,
		DataDir:   filepath.Join(root, "profile"),
		UploadDir: uploads,
		Profile:   domain.Profile{Engine: "fingerprint"},
		Proxy:     &domain.RuntimeProxy{Server: "socks5://127.0.0.1:1080", Username: "alice", Password: "super-secret-password"},
	}
	args := workerDockerArgs(in)
	wantMount := "type=bind,source=" + sessionProxyDirectory(uploads, sessionID) + ",target=/run/aperture-proxy"
	if !slices.Contains(args, wantMount) {
		t.Fatalf("worker args missing private proxy mount %q: %v", wantMount, args)
	}
	if !slices.Contains(args, "APERTURE_PROXY_REQUIRED=1") {
		t.Fatalf("worker args missing non-secret APERTURE_PROXY_REQUIRED=1: %v", args)
	}
	joined := strings.Join(args, " ")
	for _, leaked := range []string{"APERTURE_PROXY=", "alice", "super-secret-password"} {
		if strings.Contains(joined, leaked) {
			t.Fatalf("docker run args exposed proxy metadata/secret %q: %s", leaked, joined)
		}
	}
	if err := prepareWorkerProxyConfig(in); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(sessionProxyDirectory(uploads, sessionID), "proxy.json")
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("proxy config file mode = %o, want 0600", info.Mode().Perm())
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"socks5://host.docker.internal:1080"`) || !strings.Contains(string(raw), `"super-secret-password"`) {
		t.Fatalf("unexpected staged proxy config: %s", raw)
	}
	r := New(root)
	defer r.Close()
	if _, err := r.beginLaunch(sessionID, "fingerprint", in.DataDir, "", uploads); err != nil {
		t.Fatal(err)
	}
	if err := r.finishLaunch(sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sessionProxyDirectory(uploads, sessionID)); !os.IsNotExist(err) {
		t.Fatalf("finishLaunch did not remove proxy staging dir: %v", err)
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
		_, _ = io.WriteString(w, `<!doctype html><title>Worker</title><main><p id="identity"></p><p id="language-header">`+html.EscapeString(r.Header.Get("Accept-Language"))+`</p><p id="visits"></p><input id="draft"><button id="save" onclick="localStorage.setItem('draft',document.querySelector('#draft').value);document.querySelector('#result').textContent='Saved'">Save</button><p id="result"></p><article data-record>中文 source</article></main><script>document.querySelector('#identity').textContent=JSON.stringify({hardwareConcurrency:navigator.hardwareConcurrency,userAgent:navigator.userAgent,language:navigator.language,locale:Intl.DateTimeFormat().resolvedOptions().locale,timezone:Intl.DateTimeFormat().resolvedOptions().timeZone});const visits=Number(localStorage.getItem('visits')||0)+1;localStorage.setItem('visits',visits);document.querySelector('#visits').textContent='Visit '+visits</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	r := testRuntime(t, root)
	for _, dir := range []string{"profile", "other", "artifacts", "uploads"} {
		if e := os.MkdirAll(filepath.Join(root, dir), 0700); e != nil {
			t.Fatal(e)
		}
	}

	start := func(id, dir string, seed int) domain.RuntimeSessionInfo {
		t.Helper()
		info, e := r.Launch(ctx, sessionLaunch(root, id, domain.Profile{Engine: "fingerprint", Seed: seed, Locale: "zh-CN", Timezone: "Asia/Singapore", Viewport: domain.Viewport{Width: 1024, Height: 768}, Interaction: "instant", StartURL: server.URL}, func(in *domain.RuntimeLaunch) { in.DataDir = filepath.Join(root, dir) }))
		if e != nil {
			t.Fatal(e)
		}
		return info
	}
	identity := func(id string) struct {
		HardwareConcurrency int    `json:"hardwareConcurrency"`
		UserAgent           string `json:"userAgent"`
		Language            string `json:"language"`
		Locale              string `json:"locale"`
		Timezone            string `json:"timezone"`
	} {
		t.Helper()
		capture, e := r.Extract(ctx, id, domain.ExtractInput{Selector: "#identity"})
		if e != nil || len(capture.Records) != 1 {
			t.Fatalf("identity records %+v: %v", capture.Records, e)
		}
		var value struct {
			HardwareConcurrency int    `json:"hardwareConcurrency"`
			UserAgent           string `json:"userAgent"`
			Language            string `json:"language"`
			Locale              string `json:"locale"`
			Timezone            string `json:"timezone"`
		}
		if e = json.Unmarshal([]byte(capture.Records[0].Text), &value); e != nil {
			t.Fatal(e)
		}
		return value
	}
	assertVisiblePage := func() {
		t.Helper()
		visible, err := r.Evaluate(ctx, "worker-1", domain.EvaluateInput{Expression: `document.visibilityState === "visible" && outerWidth > 0 && outerHeight > 0 && navigator.webdriver === false && matchMedia('(pointer: fine)').matches === true`})
		if err != nil || string(visible.Value) != "true" {
			t.Fatalf("worker active page is hidden, has zero outer dimensions, or exposed webdriver: %+v, %v", visible, err)
		}
	}
	workerInfo := start("worker-1", "profile", 1000)
	if len(workerInfo.Pages) != 1 || workerInfo.ActivePageID == nil || *workerInfo.ActivePageID != workerInfo.Pages[0].ID {
		t.Fatalf("fresh worker did not start with its only page active: %+v", workerInfo)
	}
	assertVisiblePage()
	idReport, e := r.Identity(ctx, "worker-1")
	if e != nil || !strings.Contains(idReport.CanvasMode.Value, "disable-spoofing=canvas") {
		t.Fatalf("worker Identity reported wrong CanvasMode: %+v err=%v", idReport.CanvasMode, e)
	}
	ob, e := r.Observe(ctx, "worker-1", "")
	if e != nil || !strings.Contains(ob.Text, "中文 source") {
		t.Fatalf("observation %+v: %v", ob, e)
	}
	before := identity("worker-1")
	major := ""
	if parts := strings.SplitN(workerInfo.Version, "/", 2); len(parts) == 2 {
		major = strings.SplitN(parts[1], ".", 2)[0]
	}
	if major == "" || !strings.Contains(before.UserAgent, "Chrome/"+major+".") {
		t.Fatalf("worker UA does not identify its actual engine: version=%q ua=%q", workerInfo.Version, before.UserAgent)
	}
	if before.Language != "zh-CN" || before.Locale != "zh-CN" || before.Timezone != "Asia/Singapore" {
		t.Fatalf("identity %+v", before)
	}
	header, e := r.Extract(ctx, "worker-1", domain.ExtractInput{Selector: "#language-header"})
	if e != nil || len(header.Records) != 1 || !strings.HasPrefix(header.Records[0].Text, "zh-CN") {
		t.Fatalf("worker HTTP language header %+v: %v", header.Records, e)
	}
	if e = r.Act(ctx, "worker-1", domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "中文 👋"}); e != nil {
		t.Fatal(e)
	}
	clickCtx, cancelClick := context.WithTimeout(ctx, 2*time.Second)
	e = r.Act(clickCtx, "worker-1", domain.BrowserAction{Type: "click", Selector: "#save"})
	cancelClick()
	if e != nil {
		t.Fatalf("worker save click: %v", e)
	}
	result, e := r.Verify(ctx, "worker-1", domain.Verification{Selector: "#result", Text: "Saved"})
	if e != nil || !result.Confirmed {
		t.Fatalf("verification %+v: %v", result, e)
	}
	image, e := r.Screenshot(ctx, "worker-1")
	if e != nil || len(image) < 1000 {
		t.Fatalf("screenshot %d bytes: %v", len(image), e)
	}
	if e = r.Act(ctx, "worker-1", domain.BrowserAction{Type: "newPage"}); e != nil {
		t.Fatal(e)
	}
	if e = r.Act(ctx, "worker-1", domain.BrowserAction{Type: "closePage"}); e != nil {
		t.Fatal(e)
	}
	remaining, e := r.Info(ctx, "worker-1")
	if e != nil || len(remaining.Pages) != 1 || remaining.ActivePageID == nil || *remaining.ActivePageID != *workerInfo.ActivePageID {
		t.Fatalf("closing the active tab did not return to the initial page: %+v, %v", remaining, e)
	}
	assertVisiblePage()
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
	prepareTestDirectories(t, root)

	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "fingerprint", Seed: 3000, Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 800, Height: 600}, StartURL: target.URL}, func(in *domain.RuntimeLaunch) {
		in.Proxy = &domain.RuntimeProxy{Server: proxy.URL, Username: "worker-user", Password: "worker-secret"}
	})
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
	// Verify handoff secret was unlinked from host mount and omitted from docker env.
	cfgPath := filepath.Join(sessionProxyDirectory(filepath.Join(root, "uploads"), id), "proxy.json")
	if _, statErr := os.Stat(cfgPath); !os.IsNotExist(statErr) {
		t.Fatalf("worker proxy handoff config remained on disk after startup: %v", statErr)
	}
	if _, e = r.Stop(ctx, id); e != nil {
		t.Fatal(e)
	}
}

func TestFingerprintAuthenticatedSOCKS5AndRelayFailure(t *testing.T) {
	if os.Getenv("APERTURE_TEST_FINGERPRINT") != "1" {
		t.Skip("set APERTURE_TEST_FINGERPRINT=1 to run the Docker worker SOCKS5 test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if status := fingerprintAvailability(ctx); !status.available {
		t.Fatalf("fingerprint worker unavailable: %s", status.reason)
	}
	var directAttempted atomic.Bool
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		directAttempted.Store(true)
		_, _ = io.WriteString(w, "direct bypass")
	}))
	defer directSrv.Close()

	socksLn, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socksLn.Close()
	_, socksPort, _ := net.SplitHostPort(socksLn.Addr().String())
	var authedVisits atomic.Int64
	go func() {
		for {
			conn, err := socksLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				hdr := make([]byte, 2)
				if _, err := io.ReadFull(c, hdr); err != nil || hdr[0] != 0x05 {
					return
				}
				methods := make([]byte, int(hdr[1]))
				if _, err := io.ReadFull(c, methods); err != nil {
					return
				}
				_, _ = c.Write([]byte{0x05, 0x02})
				authHdr := make([]byte, 2)
				if _, err := io.ReadFull(c, authHdr); err != nil || authHdr[0] != 0x01 {
					return
				}
				user := make([]byte, int(authHdr[1]))
				if _, err := io.ReadFull(c, user); err != nil {
					return
				}
				pLen := make([]byte, 1)
				if _, err := io.ReadFull(c, pLen); err != nil {
					return
				}
				pass := make([]byte, int(pLen[0]))
				if _, err := io.ReadFull(c, pass); err != nil {
					return
				}
				if string(user) != "socks-u" || string(pass) != "socks-p" {
					_, _ = c.Write([]byte{0x01, 0x01})
					return
				}
				_, _ = c.Write([]byte{0x01, 0x00})
				req := make([]byte, 4)
				if _, err := io.ReadFull(c, req); err != nil || req[0] != 0x05 || req[1] != 0x01 {
					return
				}
				switch req[3] {
				case 0x01:
					buf := make([]byte, 6)
					_, _ = io.ReadFull(c, buf)
				case 0x03:
					l := make([]byte, 1)
					_, _ = io.ReadFull(c, l)
					buf := make([]byte, int(l[0])+2)
					_, _ = io.ReadFull(c, buf)
				default:
					return
				}
				_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
				buf := make([]byte, 4096)
				n, err := c.Read(buf)
				if err != nil || n == 0 {
					return
				}
				authedVisits.Add(1)
				body := `<title>Worker SOCKS5</title><p id="status">ok</p>`
				if strings.HasPrefix(string(buf[:n]), "GET /worker.js ") {
					body = `self.postMessage("worker-socks-ok");`
				} else if strings.HasPrefix(string(buf[:n]), "GET / ") {
					body = `<!doctype html><title>Worker SOCKS5</title><p id="status">booting</p><script>const w = new Worker('/worker.js'); w.onmessage = e => document.getElementById('status').textContent = e.data;</script>`
				}
				ct := "text/html"
				if strings.HasPrefix(string(buf[:n]), "GET /worker.js ") {
					ct = "application/javascript"
				}
				_, _ = io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Type: "+ct+"\r\nContent-Length: "+strings.TrimSpace(jsonLen(len(body)))+"\r\nConnection: close\r\n\r\n"+body)
			}(conn)
		}
	}()

	root := t.TempDir()
	prepareTestDirectories(t, root)
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{
		Engine:   "fingerprint",
		Seed:     3050,
		Locale:   "en-US",
		Timezone: "UTC",
		Viewport: domain.Viewport{Width: 960, Height: 700},
		StartURL: "http://worker-socks.invalid/",
	}, func(in *domain.RuntimeLaunch) {
		in.Proxy = &domain.RuntimeProxy{
			Server:   "socks5://127.0.0.1:" + socksPort,
			Username: "socks-u",
			Password: "socks-p",
		}
	})
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _, _ = r.Stop(context.Background(), id) }()
	res, e := r.Verify(ctx, id, domain.Verification{Selector: "#status", Text: "worker-socks-ok", TimeoutMS: new(5000)})
	if e != nil || !res.Confirmed {
		t.Fatalf("dedicated worker failed through authenticated SOCKS5 relay: res=%+v err=%v", res, e)
	}
	if authedVisits.Load() < 2 {
		t.Fatalf("expected page + worker script via authenticated SOCKS5, got %d requests", authedVisits.Load())
	}
	// Verify container env does not contain proxy secrets and does enforce proxy requirement.
	envOut, envErr := docker(ctx, 5*time.Second, "inspect", containerName(id), "--format", "{{json .Config.Env}}")
	if envErr != nil {
		t.Fatalf("docker inspect failed: %v", envErr)
	}
	if strings.Contains(envOut, "socks-p") || strings.Contains(envOut, "socks-u") || strings.Contains(envOut, "APERTURE_PROXY=") {
		t.Fatalf("docker container env leaked proxy configuration: %s", envOut)
	}
	if !strings.Contains(envOut, "APERTURE_PROXY_REQUIRED=1") {
		t.Fatalf("expected non-secret APERTURE_PROXY_REQUIRED=1 in container env: %s", envOut)
	}
	// Verify relay process inside container, kill it unambiguously, and verify fail-closed shutdown/navigation failure.
	killedOut, killErr := docker(ctx, 5*time.Second, "exec", containerName(id), "sh", "-c",
		`killed=0; for p in /proc/[0-9]*; do arg0=$(tr '\0' '\n' < "$p/cmdline" 2>/dev/null | head -n1); if [ "$arg0" = "/usr/local/bin/aperture-worker-relay" ]; then echo "${p##*/}"; kill -9 "${p##*/}"; killed=$((killed+1)); fi; done; [ "$killed" -gt 0 ]`)
	if killErr != nil || strings.TrimSpace(killedOut) == "" {
		t.Fatalf("failed to identify and kill relay process in container: out=%q err=%v", killedOut, killErr)
	}
	if navErr := r.Act(ctx, id, domain.BrowserAction{Type: "navigate", URL: workerURL(directSrv.URL)}); navErr == nil {
		t.Fatal("expected navigation failure after killing container proxy relay")
	}
	if directAttempted.Load() {
		t.Fatal("worker bypassed killed container relay and connected directly to host server")
	}
	// Verify APERTURE_PROXY_REQUIRED=1 refuses startup if proxy.json is missing.
	reqOut, reqErr := docker(ctx, 10*time.Second, "run", "--rm", "--env", "APERTURE_PROXY_REQUIRED=1", fingerprintImage)
	if reqErr == nil {
		t.Fatalf("expected container with APERTURE_PROXY_REQUIRED=1 and missing proxy.json to fail closed, output=%q", reqOut)
	}
}

func jsonLen(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestSlowDockerHelper(t *testing.T) {
	if os.Getenv("APERTURE_SLOW_DOCKER_HELPER") != "1" {
		t.Skip("Docker helper")
	}
	if marker := os.Getenv("APERTURE_DOCKER_PROBE_MARKER"); marker != "" {
		_ = os.WriteFile(marker, []byte("started"), 0600)
	}
	time.Sleep(time.Minute)
}

func TestNativeEngineStatusDoesNotWaitForSlowDocker(t *testing.T) {
	requireNativeChrome(t)
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	shim := t.TempDir()
	marker := filepath.Join(shim, "probe-started")
	t.Setenv("APERTURE_DOCKER_TEST_BINARY", bin)
	t.Setenv("APERTURE_SLOW_DOCKER_HELPER", "1")
	t.Setenv("APERTURE_DOCKER_PROBE_MARKER", marker)
	if e = os.WriteFile(filepath.Join(shim, "docker"), []byte("#!/bin/sh\nexec \"$APERTURE_DOCKER_TEST_BINARY\" -test.run=TestSlowDockerHelper -test.timeout=2m\n"), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := testRuntime(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	status, e := r.Engines(ctx)
	elapsed := time.Since(start)
	if e != nil || elapsed > time.Second || !status[0].Available || status[1].Available || !strings.Contains(status[1].Reason, "Checking") {
		t.Fatalf("native engine status waited for Docker: elapsed=%s status=%+v err=%v", elapsed, status, e)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		if _, e = os.Stat(marker); e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("asynchronous Docker probe did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	start = time.Now()
	if e = r.Close(); e != nil {
		t.Fatal(e)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("runtime did not cancel its Docker probe promptly")
	}
}
