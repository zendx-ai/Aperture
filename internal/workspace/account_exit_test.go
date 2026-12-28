package workspace_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"aperture/internal/domain"
)

func TestAccountPanelUsesTheProfilesOwnVerifiedLaunch(t *testing.T) {
	var address atomic.Value
	address.Store("198.51.100.31")
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ip="+address.Load().(string)+"\nloc=US\n")
	}))
	defer echo.Close()
	u, _ := url.Parse(echo.URL)
	scheme, host, port, calls := startForwardTestProxy(t, u.Host)
	dir := t.TempDir()
	w := openAccountWorkspace(t, dir, newFake())
	defer func() { _ = w.Close() }()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL})}, human)
	px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "observed", Input: raw(map[string]any{"name": "Lab connection", "scheme": scheme, "host": host, "port": port})}, human).Data.Proxy
	makeProfile := func(name, expected string) string {
		input := map[string]any{"name": name, "proxyId": px.ID}
		if expected != "" {
			input["expectedProxyIp"] = expected
		}
		return run(t, w, domain.Command{Type: "profile.create", Input: raw(input)}, human).Data.Profile.ID
	}
	first, second := makeProfile("First", "198.51.100.31"), makeProfile("Second", "198.51.100.32")
	unchecked := makeProfile("Unchecked", "")
	verify := func(profile, expected string) {
		t.Helper()
		before := calls.Load()
		data := run(t, w, accountCommand("list", profile), human).Data.Accounts
		var result struct {
			Last *struct{ ExitIP, Country, CheckedAt string } `json:"lastVerifiedExit"`
		}
		if err := json.Unmarshal(raw(data), &result); err != nil {
			t.Fatal(err)
		}
		if expected == "" && result.Last != nil || expected != "" && (result.Last == nil || result.Last.ExitIP != expected || result.Last.Country != "US" || result.Last.CheckedAt == "") {
			t.Fatalf("incorrect profile launch history for %s: %s", profile, raw(data))
		}
		if calls.Load() != before {
			t.Fatal("opening the account panel requested a network check")
		}
	}
	start := func(profile string) string {
		return run(t, w, domain.Command{Type: "session.start", ProfileID: profile, Display: domain.DisplayHeadless}, human).Data.Session.ID
	}
	stop := func(id string) { run(t, w, domain.Command{Type: "session.stop", SessionID: id}, human) }
	verify(first, "")
	id := start(first)
	verify(first, "198.51.100.31")
	address.Store("198.51.100.32")
	// The connection can be rechecked independently while a profile is in use.
	run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	verify(first, "198.51.100.31")
	verify(second, "")
	stop(id)
	stop(start(second))
	stop(start(unchecked))
	verify(unchecked, "")
	if _, err := w.Execute(t.Context(), domain.Command{Type: "session.start", ProfileID: first}, human); code(err) != "proxy_ip_mismatch" {
		t.Fatalf("static exit guard changed: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w = openAccountWorkspace(t, dir, newFake())
	verify(first, "198.51.100.31")
	verify(second, "198.51.100.32")
	verify(unchecked, "")
	run(t, w, domain.Command{Type: "profile.update", ProfileID: first, Input: raw(map[string]any{"expectedProxyIp": nil, "proxyId": nil})}, human)
	verify(first, "")
	run(t, w, domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: raw(map[string]any{"name": "Renamed lab connection"})}, human)
	verify(second, "198.51.100.32")
	// A replacement endpoint can retain the same proxy ID. Its history starts empty.
	run(t, w, domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: raw(map[string]any{"host": "replacement.invalid"})}, human)
	verify(second, "")
}
