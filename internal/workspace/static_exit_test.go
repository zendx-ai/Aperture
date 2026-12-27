package workspace_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestExpectedProxyIPChecksEachBrowsingLaunch(t *testing.T) {
	var route atomic.Value
	route.Store("ip=198.51.100.41\nloc=US\n")
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, route.Load().(string))
	}))
	defer echo.Close()
	u, _ := url.Parse(echo.URL)
	scheme, host, port, calls := startForwardTestProxy(t, u.Host)
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	agent := domain.Principal{Kind: "agent", ID: "static-route", CredentialID: "demo"}
	px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "static-1", Input: raw(map[string]any{"name": "Assigned endpoint", "scheme": scheme, "host": host, "port": port})}, agent).Data.Proxy
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Fixed exit", "proxyId": px.ID, "expectedProxyIp": "::ffff:198.51.100.41"})}, agent).Data.Profile
	requireExpectedIP(t, profile, "198.51.100.41")
	start := domain.Command{Type: "session.start", ProfileID: profile.ID, Display: domain.DisplayHeadless}
	first := run(t, w, start, human).Data.Session
	if first.Route == nil || first.Route.ExitIP != "198.51.100.41" || first.Route.ProxyID != px.ID || first.Route.Revision != px.Revision || first.Route.Stale || calls.Load() != 1 {
		t.Fatalf("missing launch route or unexpected check count %d: %+v", calls.Load(), first.Route)
	}
	route.Store("ip=198.51.100.42\nloc=US\n")
	reopen := domain.Command{Type: "session.reopen", SessionID: first.ID, Display: domain.DisplayWindow}
	for i, c := range []domain.Command{reopen, start} {
		if _, err := w.Execute(context.Background(), c, human); code(err) != "proxy_ip_mismatch" {
			t.Fatalf("same-country change passed %s: %v", c.Type, err)
		}
		if len(browser.launches) != 1 || calls.Load() != int32(i+2) {
			t.Fatal("used a cached check or attempted to launch on mismatch")
		}
	}
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range state.Sessions {
		if s.ID == first.ID && s.Status != "stopped" {
			t.Fatalf("failed reopen retained a %s session", s.Status)
		}
	}
	for _, ambiguous := range []string{
		"not an address",
		"ip=198.51.100.42\nip=198.51.100.41\n",
		`{"ip":"198.51.100.42","i\u0070":"198.51.100.41"}`,
	} {
		route.Store(ambiguous)
		if _, err := w.Execute(context.Background(), start, human); code(err) != "proxy_ip_check_failed" || len(browser.launches) != 1 {
			t.Fatalf("unknown or ambiguous IP opened a browser: %v", err)
		}
	}
	route.Store("ip=198.51.100.41\nloc=US\n")
	run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, agent)
	run(t, w, domain.Command{Type: "proxy.acceptCountry", ProxyID: px.ID, Input: raw(map[string]any{"country": "US", "revision": px.Revision})}, human)
	run(t, w, domain.Command{Type: "profile.update", ProfileID: profile.ID, Input: raw(map[string]any{"strictProxy": true, "matchProxyLocale": true})}, agent)
	before := calls.Load()
	s := run(t, w, start, human).Data.Session
	if calls.Load() != before+1 || s.EffectiveLocale != "en-US" || s.Route == nil || s.Route.ExitIP != "198.51.100.41" {
		t.Fatal("address, country and region did not use one fresh check")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: s.ID}, human)
	route.Store("ip=198.51.100.41\nloc=CA\n")
	if _, err := w.Execute(context.Background(), start, human); code(err) != "strict_check_failed" || len(browser.launches) != 2 {
		t.Fatalf("accepted a correct address with the wrong country: %v", err)
	}
}

func requireExpectedIP(t *testing.T, p *domain.Profile, want string) {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(raw(p), &fields); err != nil {
		t.Fatal(err)
	}
	got, present := fields["expectedProxyIp"]
	if (want == "" && present) || (want != "" && got != want) {
		t.Fatalf("expectedProxyIp = %v, want %q", got, want)
	}
}

func TestExpectedProxyIPConfigurationAndRestore(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if w != nil {
			_ = w.Close()
		}
	}()
	agent := domain.Principal{Kind: "agent", ID: "static-admin", CredentialID: "admin-2"}
	for _, v := range []any{"", "   ", "198.51.100.7:90", "example.test", "198.51.100.0/24", "2001:db8::1%en0", "0.0.0.0", "::1", "255.255.255.255", true} {
		c := domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Invalid", "expectedProxyIp": v, "proxyLine": "http://test.invalid:3128"})}
		if _, err := w.Execute(context.Background(), c, agent); code(err) != "validation_error" {
			t.Fatalf("accepted invalid address %q: %v", v, err)
		}
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Missing endpoint", "expectedProxyIp": "203.0.113.4"})}, agent); code(err) != "validation_error" {
		t.Fatalf("saved address without proxy: %v", err)
	}
	st, err := w.State(context.Background())
	if err != nil || len(st.Profiles) != 0 || st.ProxyCount != 0 {
		t.Fatal("rejected input created partial profiles or proxies")
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "IPv6", "proxyLine": "http://proxy.test:8080", "expectedProxyIp": " 2001:0DB8:0::4 "})}, agent).Data.Profile
	requireExpectedIP(t, p, "2001:db8::4")
	update := func(fields any) domain.Command {
		return domain.Command{Type: "profile.update", ProfileID: p.ID, Input: raw(fields)}
	}
	for _, invalid := range []map[string]any{
		{"proxyId": *p.ProxyID, "proxyLine": nil, "expectedProxyIp": nil},
		{"proxyId": nil, "proxyLine": "http://unused.invalid:80", "expectedProxyIp": nil},
		{"proxyId": *p.ProxyID, "proxyLine": ""},
	} {
		if _, err := w.Execute(t.Context(), update(invalid), agent); code(err) != "validation_error" {
			t.Fatalf("accepted competing assignments: %v", err)
		}
	}
	if _, err := w.Execute(context.Background(), update(map[string]any{"proxyId": nil}), agent); code(err) != "validation_error" {
		t.Fatalf("silently detached the proxy: %v", err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	saved := run(t, w, update(map[string]any{"notes": "updated"}), agent).Data.Profile
	requireExpectedIP(t, saved, "2001:db8::4")
	if saved.ProxyID == nil || *saved.ProxyID != *p.ProxyID {
		t.Fatal("lost assigned endpoint")
	}
	clone := run(t, w, domain.Command{Type: "profile.duplicate", ProfileID: p.ID}, agent).Data.Profile
	requireExpectedIP(t, clone, "2001:db8::4")
	cp := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: p.ID}, human).Data.Checkpoint
	restored := run(t, w, domain.Command{Type: "checkpoint.restore", CheckpointID: cp.ID, Name: "Restored exit"}, human).Data.Profile
	requireExpectedIP(t, restored, "2001:db8::4")
	cleared := run(t, w, update(map[string]any{"expectedProxyIp": nil}), agent).Data.Profile
	requireExpectedIP(t, cleared, "")
	if cleared.ProxyID == nil || *cleared.ProxyID != *p.ProxyID {
		t.Fatal("removing expectation disconnected the endpoint")
	}
}

func TestExpectedProxyIPStopsChangedQueuedRun(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	held := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Occupy capacity"})}, human).Data.Profile
	session := run(t, w, domain.Command{Type: "session.start", ProfileID: held.ID}, human).Data.Session
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Run policy", "proxyLine": "http://127.0.0.1:9", "expectedProxyIp": "203.0.113.21"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "fixed-save", Input: raw(map[string]any{"name": "Policy check", "config": taskConfig(p.ID)})}, human).Data.Task
	queued := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "fixed-run"}, human).Data.Run
	if queued.Status != "queued" {
		t.Fatalf("wanted a queued run, got %s", queued.Status)
	}
	run(t, w, domain.Command{Type: "profile.update", ProfileID: p.ID, Input: raw(map[string]any{"expectedProxyIp": "203.0.113.22"})}, human)
	run(t, w, domain.Command{Type: "session.stop", SessionID: session.ID}, human)
	waiting := waitRun(t, w, queued.ID, "waiting-human")
	if waiting.Result.StopReason != "profile_changed" || len(browser.launches) != 1 {
		t.Fatalf("run continued with an unreviewed IP: %s", waiting.Result.StopReason)
	}
}

// The network call must not hold the lifecycle lock. Its result must not
// authorize a launch or publish a "fresh" route after configuration changes.
func TestProxyCheckRejectsConfigurationChangeInFlight(t *testing.T) {
	for _, op := range []string{"session.start", "proxy.check", "proxy.rotate"} {
		for _, change := range []string{"echo", "connection", "cancel"} {
			t.Run(op+"/"+change, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				var first atomic.Bool
				first.Store(change == "cancel")
				started, release := make(chan struct{}), make(chan struct{})
				echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if first.Swap(false) {
						_, _ = io.WriteString(w, "ip=198.51.100.41\nloc=JP\n")
						return
					}
					close(started)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
					_, _ = io.WriteString(w, "ip=198.51.100.41\nloc=JP\n")
				}))
				defer echo.Close()
				u, _ := url.Parse(echo.URL)
				scheme, host, port, _ := startForwardTestProxy(t, u.Host)
				browser := newFake()
				w, err := workspace.New(t.TempDir(), browser)
				if err != nil {
					t.Fatal(err)
				}
				defer w.Close()
				run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
				provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
				defer provider.Close()
				px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "test-px", Input: raw(map[string]any{"name": "Static test", "scheme": scheme, "host": host, "port": port, "changeIpUrl": provider.URL})}, human).Data.Proxy
				p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Guarded", "proxyId": px.ID, "expectedProxyIp": "198.51.100.41"})}, human).Data.Profile
				check := domain.Command{Type: op, ProxyID: px.ID}
				want := "proxy_check_changed"
				if op == "proxy.rotate" {
					workspace.SetRotationDialerForTest(w, (&net.Dialer{Timeout: time.Second}).DialContext)
					check.RequestID = "synthetic-once"
					want = "" // The operation receipt survives, the stale check must not become current.
				}
				if op == "session.start" {
					check = domain.Command{Type: op, ProfileID: p.ID}
					want = "proxy_ip_check_failed"
				}
				var prior *domain.ProxyCheck
				if change == "cancel" {
					prior = run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human).Data.Proxy.LastCheck
					if prior == nil || prior.ExitIP != "198.51.100.41" {
						t.Fatal("missing initial success")
					}
					want = "action_cancelled"
					if op == "proxy.rotate" {
						want = "rotation_uncertain"
						prior = nil
					}
				}
				done := make(chan error, 1)
				unblock := sync.OnceFunc(func() { close(release) })
				defer unblock()
				go func() {
					_, err := w.Execute(ctx, check, human)
					done <- err
				}()
				select {
				case <-started:
				case err := <-done:
					t.Fatalf("check never reached echo: %v", err)
				case <-time.After(5 * time.Second):
					t.Fatal("no proxied echo request")
				}
				if change == "cancel" {
					cancel()
				} else if change == "echo" {
					run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoIpField": "address"})}, human)
				} else {
					run(t, w, domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: raw(map[string]any{"port": port%65535 + 1})}, human)
				}
				unblock()
				if err := <-done; code(err) != want || (want == "" && err != nil) {
					t.Fatalf("expected %s, got %v", want, err)
				}
				state, err := w.State(context.Background())
				if err != nil || len(state.Proxies) != 1 || !reflect.DeepEqual(state.Proxies[0].LastCheck, prior) || len(browser.launches) > 0 {
					t.Fatal("published an obsolete check or opened the browser")
				}
			})
		}
	}
}

func TestExpectedProxyIPRefusesFailedConnectionAndNotifies(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Proxy-Authenticate", `Basic realm="fixture"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer upstream.Close()
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": "https://echo.invalid/check"})}, human)
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "No connection", "proxyLine": upstream.URL, "expectedProxyIp": "203.0.113.77"})}, human).Data.Profile
	agent := domain.Principal{Kind: "agent", ID: "test", CredentialID: "release"}
	sub := w.SubscribeEvents("", human, nil)
	defer sub.Close()
	if _, err := w.Execute(t.Context(), domain.Command{Type: "session.start", ProfileID: p.ID, OmitState: true}, agent); code(err) != "proxy_ip_check_failed" || len(browser.launches) != 0 || calls.Load() == 0 {
		t.Fatalf("failed upstream did not block launch: %v", err)
	}
	select {
	case event := <-sub.Events():
		if event.Type != "state" || event.Data["command"] != "proxy.check" {
			t.Fatalf("unexpected state event: %s", event.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("a committed failure did not notify the operator")
	}
	state, err := w.State(t.Context())
	if err != nil || len(state.Proxies) != 1 || state.Proxies[0].LastCheck == nil || state.Proxies[0].LastCheck.Error == "" {
		t.Fatal("operator cannot see the failed check")
	}
}

// An administrative batch must obey the same per-profile gate as an
// individual edit. In particular, a bulk clear cannot remove the gate.
func TestExpectedProxyIPBulkChangesPreserveRequirement(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": "https://echo.invalid/check"})}, human)
	next := run(t, w, domain.Command{Type: "proxy.create", RequestID: "new-connection", Input: raw(map[string]any{"name": "New route", "server": proxy.URL})}, human).Data.Proxy
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Protected office", "proxyLine": "http://127.0.0.1:9", "expectedProxyIp": "198.51.100.88"})}, human).Data.Profile
	batch := func(id, action string, params map[string]any) *domain.BulkOperation {
		t.Helper()
		started := run(t, w, domain.Command{Type: "profile.bulk", RequestID: id, Input: raw(map[string]any{"action": action, "profileIds": []string{p.ID}, "params": params})}, human).Data.Bulk
		return waitBulkSettled(t, w, started.ID)
	}
	cleared := batch("clear", "assignProxies", map[string]any{"proxyIds": []string{}})
	if cleared.Counts.Failed != 1 || cleared.Items[0].Code != "validation_error" {
		t.Fatal("batch stripped the requirement")
	}
	changed := batch("change", "assignProxies", map[string]any{"proxyId": next.ID})
	if changed.Counts.Succeeded != 1 {
		t.Fatal("authorized endpoint change failed")
	}
	state, err := w.State(t.Context())
	if err != nil || len(state.Profiles) != 1 || state.Profiles[0].ProxyID == nil || *state.Profiles[0].ProxyID != next.ID || state.Profiles[0].ExpectedProxyIP != p.ExpectedProxyIP {
		t.Fatal("batch did not preserve the requirement")
	}
	opened := batch("launch", "start", map[string]any{"display": "headless"})
	if opened.Counts.Failed != 1 || opened.Items[0].Code != "proxy_ip_check_failed" || len(browser.launches) != 0 {
		t.Fatal("batch bypassed exit verification")
	}
}

func TestProxyGuardRejectsConcurrentProfileAndConnectionEdits(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	makeProxy := func(name string) *domain.Proxy {
		return run(t, w, domain.Command{Type: "proxy.create", RequestID: name, Input: raw(map[string]any{"name": name, "line": "http://" + name + ".invalid:8080"})}, human).Data.Proxy
	}
	a, b := makeProxy("first"), makeProxy("second")
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Edit", "proxyId": a.ID})}, human).Data.Profile
	update := func(params map[string]any) domain.Command {
		return domain.Command{Type: "profile.update", ProfileID: profile.ID, Input: raw(params)}
	}
	guard := map[string]any{"assignedId": a.ID, "selectedId": a.ID, "revision": a.Revision}
	run(t, w, update(map[string]any{"proxyGuard": guard, "notes": "unrelated edit"}), human)
	run(t, w, update(map[string]any{"proxyId": b.ID}), human)
	reject := func(input map[string]any) {
		t.Helper()
		if _, err := w.Execute(t.Context(), update(input), human); code(err) != "proxy_changed" {
			t.Fatalf("stale binding accepted: %v", err)
		}
	}
	reject(map[string]any{"proxyGuard": guard, "expectedProxyIp": "203.0.113.1"})
	run(t, w, update(map[string]any{"proxyId": a.ID}), human)
	run(t, w, domain.Command{Type: "proxy.update", ProxyID: a.ID, Input: raw(map[string]any{"host": "different.invalid"})}, human)
	reject(map[string]any{"proxyGuard": guard, "proxyLine": "http://fixture:test@first.invalid:8080"})
	guard["revision"] = a.Revision + 1
	run(t, w, update(map[string]any{"proxyGuard": guard, "expectedProxyIp": "203.0.113.1"}), human)
	reject(map[string]any{"proxyGuard": guard, "expectedProxyIp": nil})
	st, err := w.State(t.Context())
	if err != nil || st.ProxyCount != 2 || len(st.Profiles) != 1 || st.Profiles[0].ExpectedProxyIP != "203.0.113.1" || *st.Profiles[0].ProxyID != a.ID {
		t.Fatal("stale save had side effects")
	}
}
