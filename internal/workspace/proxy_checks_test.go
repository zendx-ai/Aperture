package workspace_test

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/proxyrelay"
	"aperture/internal/workspace"
)

func startForwardTestProxy(t *testing.T, routeTo string) (scheme, host string, port int, count *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if r.Method == http.MethodConnect {
			up, err := net.Dial("tcp", routeTo)
			if err != nil {
				http.Error(w, "connect failed", http.StatusBadGateway)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				_ = up.Close()
				return
			}
			cli, _, err := hj.Hijack()
			if err != nil {
				_ = up.Close()
				return
			}
			_, _ = io.WriteString(cli, "HTTP/1.1 200 Connection Established\r\n\r\n")
			go func() { _, _ = io.Copy(up, cli); _ = up.Close() }()
			_, _ = io.Copy(cli, up)
			_ = cli.Close()
			return
		}
		target := r.URL.String()
		if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
			target = "http://" + routeTo + r.URL.RequestURI()
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		resp, err := (&http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}).Do(req)
		if err != nil {
			http.Error(w, "upstream error", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	h, pStr, _ := net.SplitHostPort(u.Host)
	pNum, _ := strconv.Atoi(pStr)
	return "http", h, pNum, &n
}

// Keep unused bufio import away; ensure net.Conn pipe test works cleanly if needed.
var _ = bufio.NewReader

func TestProxyPasteDuplicatesAndPrivacy(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	res := run(t, w, domain.Command{
		Type:      "proxy.paste",
		RequestID: "paste-1",
		Input: raw(map[string]any{
			"lines": []string{
				"http://alice:secret1@proxy-a.test:8080",
				"alice:secret2@proxy-a.test:8080",
				"bob:secret3@proxy-a.test:8080",
				"not a valid proxy line!",
			},
		}),
	}, human)
	outcomes := res.Data.PasteOutcomes
	if len(outcomes) != 4 {
		t.Fatalf("expected 4 outcomes, got %+v", outcomes)
	}
	if outcomes[0].Status != "created" || outcomes[1].Status != "duplicate" || outcomes[1].DuplicateOf != outcomes[0].ID || outcomes[2].Status != "created" || outcomes[3].Status != "invalid" {
		t.Fatalf("unexpected paste outcomes: %+v", outcomes)
	}
	outJSON, _ := json.Marshal(outcomes)
	for _, secret := range []string{"alice", "bob", "secret1", "secret2", "secret3"} {
		if strings.Contains(string(outJSON), secret) {
			t.Fatalf("paste outcomes leaked credential %q: %s", secret, outJSON)
		}
	}

	replay := run(t, w, domain.Command{
		Type:      "proxy.paste",
		RequestID: "paste-1",
		Input: raw(map[string]any{
			"lines": []string{
				"http://alice:secret1@proxy-a.test:8080",
				"alice:secret2@proxy-a.test:8080",
				"bob:secret3@proxy-a.test:8080",
				"not a valid proxy line!",
			},
		}),
	}, human)
	if len(replay.Data.PasteOutcomes) != 4 || replay.Data.PasteOutcomes[0].ID != outcomes[0].ID {
		t.Fatalf("paste replay differed: %+v", replay.Data.PasteOutcomes)
	}

	createDup := run(t, w, domain.Command{
		Type:      "proxy.paste",
		RequestID: "paste-2",
		Input: raw(map[string]any{
			"lines":      []string{"http://alice:secret1@proxy-a.test:8080"},
			"duplicates": "create",
		}),
	}, human)
	if createDup.Data.PasteOutcomes[0].Status != "created" {
		t.Fatalf("duplicates=create did not create proxy: %+v", createDup.Data.PasteOutcomes)
	}
}

func TestProxyCheckCloudflareJSONRedirectAndRevisionPin(t *testing.T) {
	var mode atomic.Int32
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "fl=1\nip=203.0.113.10\nloc=JP\n")
		case 1:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"exitIp":"198.51.100.7","countryCode":"DE"}`)
		case 2:
			http.Redirect(w, r, "https://other.test/", http.StatusFound)
		case 3:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "ip=203.0.113.11\nloc=XX\n")
		}
	}))
	defer echo.Close()
	echoU, _ := url.Parse(echo.URL)
	scheme, host, port, proxyHits := startForwardTestProxy(t, echoU.Host)

	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "px-check",
		Input:     raw(map[string]any{"name": "Checkable", "scheme": scheme, "host": host, "port": port}),
	}, human).Data.Proxy

	checked := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if checked.Data.Proxy.LastCheck == nil || checked.Data.Proxy.LastCheck.ExitIP != "203.0.113.10" || checked.Data.Proxy.LastCheck.Country != "JP" || checked.Data.Proxy.LastCheck.Error != "" {
		t.Fatalf("unexpected Cloudflare trace check result: %+v", checked.Data.Proxy.LastCheck)
	}
	if checked.Data.Suggestions == nil || len(checked.Data.Suggestions.Timezones) != 1 || checked.Data.Suggestions.Timezones[0] != "Asia/Tokyo" || checked.Data.Suggestions.Locale != "ja-JP" {
		t.Fatalf("unexpected JP identity suggestions: %+v", checked.Data.Suggestions)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("expected 1 proxied echo request, got %d", proxyHits.Load())
	}

	// Custom JSON fields.
	mode.Store(1)
	run(t, w, domain.Command{
		Type: "settings.update",
		Input: raw(map[string]any{
			"echoIpField":      "exitIp",
			"echoCountryField": "countryCode",
		}),
	}, human)
	checkedJSON := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if checkedJSON.Data.Proxy.LastCheck == nil || checkedJSON.Data.Proxy.LastCheck.ExitIP != "198.51.100.7" || checkedJSON.Data.Proxy.LastCheck.Country != "DE" {
		t.Fatalf("unexpected JSON echo check: %+v", checkedJSON.Data.Proxy.LastCheck)
	}

	// Multi-timezone suggestion for US and redirect rejection.
	mode.Store(2)
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoIpField": nil, "echoCountryField": nil})}, human)
	redirected := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if redirected.Data.Proxy.LastCheck == nil || !strings.Contains(redirected.Data.Proxy.LastCheck.Error, "redirect") {
		t.Fatalf("expected redirect rejection error on LastCheck, got %+v", redirected.Data.Proxy.LastCheck)
	}

	// Unknown country code XX becomes empty string.
	mode.Store(3)
	unk := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if unk.Data.Proxy.LastCheck == nil || unk.Data.Proxy.LastCheck.Country != "" || unk.Data.Suggestions != nil {
		t.Fatalf("expected unknown country to clear Suggestions, got check=%+v sug=%+v", unk.Data.Proxy.LastCheck, unk.Data.Suggestions)
	}
}

func TestProxyCheckDoesNotPublishReflectedAuthenticationSecrets(t *testing.T) {
	const credential = "fixture-private-reflected-authentication"
	var hits atomic.Int32
	var mode atomic.Int32
	challenges := []string{credential, `Digest realm="fixture", nonce="fixture", algorithm="` + credential + `"`}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Proxy-Authenticate", challenges[mode.Load()])
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer proxy.Close()
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	// The proxy rejects CONNECT locally; the echo destination is never dialed.
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": "https://echo.invalid/"})}, human)
	px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "reflected-auth", Input: raw(map[string]any{
		"server": proxy.URL, "username": credential, "password": credential,
	})}, human).Data.Proxy
	for i := range challenges {
		mode.Store(int32(i))
		before := hits.Load()
		checked := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
		if hits.Load() == before || checked.Data.Proxy.LastCheck == nil || checked.Data.Proxy.LastCheck.Error == "" {
			t.Fatal("fixture did not exercise an upstream authentication refusal")
		}
		for _, result := range []domain.CommandResult{checked, run(t, w, domain.Command{Type: "proxy.list"}, human), run(t, w, domain.Command{Type: "operation.list"}, human)} {
			encoded, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), credential) {
				t.Fatal("proxy check published a credential reflected by the upstream challenge")
			}
		}
	}
}

type reflectedProxyAuthLaunch struct{ *fakeBrowser }

func (*reflectedProxyAuthLaunch) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{}, &proxyrelay.AuthUnsupportedError{Scheme: "fixture-private-launch-authentication"}
}

func TestSessionLaunchDoesNotPublishReflectedProxyAuthentication(t *testing.T) {
	w, err := workspace.New(t.TempDir(), &reflectedProxyAuthLaunch{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Launch privacy fixture"})}, human).Data.Profile
	_, err = w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
	if code(err) != "proxy_auth_unsupported" {
		t.Fatal("launch did not retain the authentication failure category")
	}
	if strings.Contains(err.Error(), "fixture-private-launch-authentication") {
		t.Fatal("session launch published reflected upstream authentication data")
	}
	result := run(t, w, domain.Command{Type: "operation.list"}, human)
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "fixture-private-launch-authentication") {
		t.Fatal("session launch retained reflected upstream authentication data in public state/history")
	}
}

func TestProxyRotationSSRFRefusalRunningSessionStaleRoutesAndSeparation(t *testing.T) {
	var rotMu sync.Mutex
	var rotMethods []string
	var rotTimeout atomic.Bool
	rotSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rotMu.Lock()
		rotMethods = append(rotMethods, r.Method)
		rotMu.Unlock()
		if rotTimeout.Load() {
			time.Sleep(150 * time.Millisecond)
		}
		_, _ = io.WriteString(w, "ROTATE_SECRET_BODY_DO_NOT_LOG")
	}))
	defer rotSrv.Close()

	var echoFails atomic.Bool
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if echoFails.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, "ip=198.51.100.22\nloc=US\n")
	}))
	defer echo.Close()
	echoU, _ := url.Parse(echo.URL)
	scheme, host, port, _ := startForwardTestProxy(t, echoU.Host)

	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "rot-px",
		Input: raw(map[string]any{
			"name":        "Rotatable",
			"scheme":      scheme,
			"host":        host,
			"port":        port,
			"changeIpUrl": rotSrv.URL + "/rotate?key=secret-token",
		}),
	}, human).Data.Proxy

	// SSRF default dialer must block loopback rotation URL!
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "proxy.rotate",
		ProxyID:   px.ID,
		RequestID: "rot-ssrf",
	}, human); code(err) != "invalid_url" {
		t.Fatalf("expected SSRF rejection against loopback changeIpUrl, got %v", err)
	}

	// Install test dialer pointing to local rotSrv so we verify real HTTP rotation, route stale, replay & active-session refusal.
	workspace.SetRotationDialerForTest(w, (&net.Dialer{Timeout: 5 * time.Second}).DialContext)

	// Start a session -> check updates Route -> rotation refused while session runs -> stop -> rotate marks Route stale!
	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Rotate Prof", "proxyId": px.ID})}, human).Data.Profile
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human).Data.Session
	checked := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if len(checked.Data.Suggestions.Timezones) < 10 {
		t.Fatalf("expected multiple US timezone suggestions, got %+v", checked.Data.Suggestions)
	}
	state, _ := w.State(context.Background())
	if len(state.Sessions) != 1 || state.Sessions[0].Route == nil || state.Sessions[0].Route.Stale {
		t.Fatalf("expected active non-stale Route after proxy.check: %+v", state.Sessions)
	}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "proxy.rotate",
		ProxyID:   px.ID,
		RequestID: "rot-while-running",
	}, human); code(err) != "proxy_in_use" {
		t.Fatalf("expected proxy_in_use during active session, got %v", err)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)

	echoFails.Store(true)
	rotRes := run(t, w, domain.Command{
		Type:      "proxy.rotate",
		ProxyID:   px.ID,
		RequestID: "rot-post-1",
		Input:     raw(map[string]any{"method": "POST"}),
	}, human)
	if rotRes.Data.Rotation == nil || !rotRes.Data.Rotation.Dispatched || rotRes.Data.Rotation.Method != "POST" || rotRes.Data.Rotation.StatusCode != 200 || rotRes.Data.Rotation.RoutesMarkedStale != 1 {
		t.Fatalf("unexpected rotation outcome: %+v", rotRes.Data.Rotation)
	}
	rotResJSON, _ := json.Marshal(rotRes)
	if strings.Contains(string(rotResJSON), "ROTATE_SECRET_BODY") || strings.Contains(string(rotResJSON), "secret-token") {
		t.Fatalf("rotation response leaked body or URL secret: %s", rotResJSON)
	}
	if check := rotRes.Data.Proxy.LastCheck; check == nil || check.Error == "" {
		t.Fatal("missing failed follow-up check")
	}
	echoFails.Store(false)
	newer := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if check := newer.Data.Proxy.LastCheck; check == nil || check.Error != "" {
		t.Fatal("later check must succeed")
	}
	// A replay keeps the original failed check, even after a newer success.
	replay := run(t, w, domain.Command{
		Type:      "proxy.rotate",
		ProxyID:   px.ID,
		RequestID: "rot-post-1",
		Input:     raw(map[string]any{"method": "POST"}),
	}, human)
	if !reflect.DeepEqual(replay.Data.Proxy, rotRes.Data.Proxy) || !reflect.DeepEqual(replay.Data.Rotation, rotRes.Data.Rotation) {
		t.Fatal("replay substituted newer route evidence")
	}
	rotMu.Lock()
	methodCount := len(rotMethods)
	rotMu.Unlock()
	if methodCount != 1 {
		t.Fatalf("expected 1 rotation HTTP dispatch across replay, got %d", methodCount)
	}

	// Simulate rotation timeout after dispatch: must still mark active/previous routes stale.
	workspace.SetRotationDialerForTest(w, func(ctx context.Context, _, _ string) (net.Conn, error) {
		return nil, context.DeadlineExceeded
	})
	sess2 := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human).Data.Session
	_ = run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess2.ID}, human)
	rotTimeoutRes := run(t, w, domain.Command{
		Type:      "proxy.rotate",
		ProxyID:   px.ID,
		RequestID: "rot-timeout-1",
	}, human)
	if rotTimeoutRes.Data.Rotation == nil || !rotTimeoutRes.Data.Rotation.Dispatched || !strings.Contains(rotTimeoutRes.Data.Rotation.Error, "timed out") || rotTimeoutRes.Data.Rotation.RoutesMarkedStale != 1 {
		t.Fatalf("expected timeout rotation to report error and mark 1 route stale: %+v", rotTimeoutRes.Data.Rotation)
	}
}

func TestStrictProxyLaunchAcceptanceAndProvenance(t *testing.T) {
	var echoMode atomic.Int32
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch echoMode.Load() {
		case 0:
			_, _ = io.WriteString(w, "ip=198.51.100.30\nloc=JP\n")
		case 1:
			_, _ = io.WriteString(w, "ip=198.51.100.31\nloc=DE\n")
		case 2:
			_, _ = io.WriteString(w, "ip=198.51.100.32\nloc=XX\n")
		case 3:
			http.Error(w, "down", http.StatusBadGateway)
		}
	}))
	defer echo.Close()
	echoU, _ := url.Parse(echo.URL)
	scheme, host, port, _ := startForwardTestProxy(t, echoU.Host)

	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "strict-p",
		Input:     raw(map[string]any{"name": "Strict JP", "scheme": scheme, "host": host, "port": port}),
	}, human).Data.Proxy

	// Set manual provenance on create; verify strictProxy:true blocks until country accepted.
	prof := run(t, w, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":        "Strict Profile",
			"proxyId":     px.ID,
			"locale":      "en-US",
			"timezone":    "America/New_York",
			"strictProxy": true,
		}),
	}, human).Data.Profile
	if prof.IdentitySources == nil || prof.IdentitySources.Locale != "manual" || prof.IdentitySources.Timezone != "manual" {
		t.Fatalf("expected manual provenance on explicit locale/timezone create, got %+v", prof.IdentitySources)
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: prof.ID}, human); code(err) != "strict_check_failed" {
		t.Fatalf("expected strict_check_failed without accepted country, got %v", err)
	}

	// Agent cannot disable strictProxy once enabled on profile.
	agent := domain.Principal{Kind: "agent", ID: "agent-1", CredentialID: "cred-1"}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "profile.update",
		ProfileID: prof.ID,
		Input:     raw(map[string]any{"strictProxy": false}),
	}, agent); code(err) != "human_required" {
		t.Fatalf("expected human_required for disabling strictProxy as agent, got %v", err)
	}
	// Agent cannot accept country (human only).
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:    "proxy.acceptCountry",
		ProxyID: px.ID,
		Input:   raw(map[string]any{"revision": 1, "country": "JP"}),
	}, agent); code(err) != "human_required" {
		t.Fatalf("expected human_required for proxy.acceptCountry as agent, got %v", err)
	}

	// Cannot accept country before a matching check has been observed on this revision.
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:    "proxy.acceptCountry",
		ProxyID: px.ID,
		Input:   raw(map[string]any{"revision": 1, "country": "JP"}),
	}, human); code(err) != "country_not_observed" {
		t.Fatalf("expected country_not_observed before running check, got %v", err)
	}

	run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)

	run(t, w, domain.Command{
		Type:    "proxy.acceptCountry",
		ProxyID: px.ID,
		Input:   raw(map[string]any{"revision": 1, "country": "JP"}),
	}, human)

	// Country mismatch, unknown country, and echo HTTP failure all block before Runtime.Launch!
	echoMode.Store(1)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: prof.ID}, human); code(err) != "strict_check_failed" {
		t.Fatalf("expected strict_check_failed on country mismatch, got %v", err)
	}
	echoMode.Store(2)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: prof.ID}, human); code(err) != "strict_check_failed" {
		t.Fatalf("expected strict_check_failed on unknown country, got %v", err)
	}
	echoMode.Store(3)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: prof.ID}, human); code(err) != "strict_check_failed" {
		t.Fatalf("expected strict_check_failed on echo failure, got %v", err)
	}
	if len(browser.launches) != 0 {
		t.Fatalf("strict failures must not invoke browser launch, got %d", len(browser.launches))
	}

	// Matching country succeeds and records Route on Session!
	echoMode.Store(0)
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human).Data.Session
	if sess == nil || sess.Route == nil || sess.Route.Country != "JP" || sess.Route.ExitIP != "198.51.100.30" || sess.Route.Stale {
		t.Fatalf("expected verified Route on strict session start: %+v", sess)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)
}

func TestRotationOutcomeWriteFailureCannotRedispatch(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { calls.Add(1); rw.WriteHeader(204) }))
	defer provider.Close()
	echo := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "ip=198.51.100.22\nloc=US\n") }))
	defer echo.Close()
	target, _ := url.Parse(echo.URL)
	scheme, host, port, _ := startForwardTestProxy(t, target.Host)
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "px", Input: raw(map[string]any{"name": "Test", "scheme": scheme, "host": host, "port": port, "changeIpUrl": provider.URL})}, human).Data.Proxy
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Test", "proxyId": px.ID})}, human).Data.Profile
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human).Data.Session
	run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)
	dial := (&net.Dialer{Timeout: time.Second}).DialContext
	workspace.SetRotationDialerForTest(w, dial)
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TRIGGER reject_completion BEFORE UPDATE ON requests BEGIN SELECT RAISE(ABORT,'receipt error'); END"); err != nil {
		t.Fatal(err)
	}
	c := domain.Command{Type: "proxy.rotate", ProxyID: px.ID, RequestID: "rotate", Input: raw(map[string]any{"method": "POST"})}
	if _, err = w.Execute(context.Background(), c, human); code(err) != "rotation_uncertain" || calls.Load() != 1 {
		t.Fatalf("first outcome=%v, calls=%d", err, calls.Load())
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DROP TRIGGER reject_completion"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	workspace.SetRotationDialerForTest(restored, dial)
	st, err := restored.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Sessions) != 1 || st.Sessions[0].Route == nil || !st.Sessions[0].Route.Stale || st.Proxies[0].LastCheck != nil {
		t.Fatal("rotation retained current-looking route evidence after restart")
	}
	if _, err = restored.Execute(context.Background(), c, human); code(err) != "rotation_uncertain" || calls.Load() != 1 {
		t.Fatalf("replay=%v, calls=%d", err, calls.Load())
	}
	c.Input = nil
	if _, err = restored.Execute(context.Background(), c, human); code(err) != "idempotency_conflict" || calls.Load() != 1 {
		t.Fatalf("changed replay=%v, calls=%d", err, calls.Load())
	}
}

func TestRotationSnapshotSurvivesConcurrentEditAndUpgrade(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer provider.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "ip=198.51.100.22\nloc=US\n")
	}))
	defer echo.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	target, _ := url.Parse(echo.URL)
	scheme, host, port, _ := startForwardTestProxy(t, target.Host)
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "initial", Input: raw(map[string]any{"name": "Initial", "scheme": scheme, "host": host, "port": port, "changeIpUrl": provider.URL})}, human).Data.Proxy
	workspace.SetRotationDialerForTest(w, (&net.Dialer{Timeout: time.Second}).DialContext)
	rotate := domain.Command{Type: "proxy.rotate", ProxyID: px.ID, RequestID: "pending"}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var result domain.CommandResult
	done := make(chan error, 1)
	go func() { r, e := w.Execute(ctx, rotate, human); result = r; done <- e }()
	select {
	case <-entered:
	case e := <-done:
		t.Fatalf("rotation finished without a check: %v", e)
	case <-ctx.Done():
		t.Fatal("follow-up check did not start")
	}
	newer := run(t, w, domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: raw(map[string]any{"host": "updated.test"})}, human).Data.Proxy
	unblock()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if newer.Revision == px.Revision || result.Data.Proxy == nil || result.Data.Proxy.Revision != px.Revision || result.Data.Proxy.LastCheck == nil || result.Data.Proxy.LastCheck.ExitIP != "198.51.100.22" {
		t.Fatal("original check was attributed to a different revision")
	}
	if current := result.State.Proxies[0]; current.Host != "updated.test" || current.LastCheck != nil {
		t.Fatal("a stale check overwrote the live endpoint")
	}
	run(t, w, domain.Command{Type: "proxy.delete", ProxyID: px.ID}, human)
	replay := run(t, w, rotate, human)
	if !reflect.DeepEqual(replay.Data.Proxy, result.Data.Proxy) || calls.Load() != 1 {
		t.Fatal("lost saved evidence on replay after deletion")
	}
	// Receipts recorded before snapshots retained the provider outcome only.
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE requests SET result=json_remove(result,'$.rotationProxy') WHERE id LIKE 'task:%:pending'"); err != nil {
		t.Fatal(err)
	}
	legacy, err := w.Execute(ctx, rotate, human)
	if err != nil || legacy.Data.Proxy != nil || legacy.Data.Rotation == nil || legacy.Data.Rotation.StatusCode != 204 || !legacy.Data.Rotation.HistoricalCheckUnavailable || calls.Load() != 1 {
		t.Fatalf("legacy receipt lost its original outcome: %v", err)
	}
}

func TestProxyCheckRetriesTransientServerErrors(t *testing.T) {
	var attempts atomic.Int32
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) < 3 {
			http.Error(w, "temporary overload", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ip=203.0.113.77\nloc=US\n"))
	}))
	defer echo.Close()
	echoU, _ := url.Parse(echo.URL)
	scheme, host, port, _ := startForwardTestProxy(t, echoU.Host)

	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "retry-proxy",
		Input:     raw(map[string]any{"name": "Retry US", "scheme": scheme, "host": host, "port": port}),
	}, human).Data.Proxy
	checked := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human).Data.Proxy
	if checked == nil || checked.LastCheck == nil || checked.LastCheck.Error != "" || checked.LastCheck.ExitIP != "203.0.113.77" {
		t.Fatalf("expected transient retry to succeed, got %+v", checked)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts.Load())
	}
}

func TestProxyPolicyRequiredFailsClosedAndReportsEnforced(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// Required policy without proxy fails closed before launch.
	unassigned := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Proxy Required", "proxyPolicy": "required"}),
	}, human).Data.Profile
	if unassigned.ProxyPolicy != "required" {
		t.Fatalf("expected proxyPolicy=required, got %+v", unassigned)
	}
	if _, err := w.Execute(t.Context(), domain.Command{Type: "session.start", ProfileID: unassigned.ID}, human); code(err) != "proxy_required" {
		t.Fatalf("expected proxy_required fail-closed error, got %v", err)
	}

	// Agent cannot relax required proxyPolicy.
	agentP := domain.Principal{Kind: "agent", ID: "agent-1", CredentialID: "cred-1"}
	if _, err := w.Execute(t.Context(), domain.Command{
		Type:      "profile.update",
		ProfileID: unassigned.ID,
		Input:     raw(map[string]any{"proxyPolicy": "optional"}),
	}, agentP); code(err) != "human_required" {
		t.Fatalf("expected human_required when agent tries to relax proxyPolicy, got %v", err)
	}

	// With a proxy assigned, launch succeeds and marks session.ProxyEnforced=true.
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "enforced-px",
		Input:     raw(map[string]any{"name": "Enforced", "scheme": "http", "host": "127.0.0.1", "port": 8080}),
	}, human).Data.Proxy
	run(t, w, domain.Command{
		Type:      "profile.update",
		ProfileID: unassigned.ID,
		Input:     raw(map[string]any{"proxyId": px.ID}),
	}, human)
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: unassigned.ID}, human).Data.Session
	if started == nil || !started.ProxyEnforced || started.ProxyPolicy != "required" {
		t.Fatalf("expected proxyEnforced=true and proxyPolicy=required, got %+v", started)
	}
}
