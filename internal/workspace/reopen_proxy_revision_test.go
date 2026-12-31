package workspace

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"aperture/internal/domain"
)

type whiteboxBaseRuntime struct{ domain.BrowserRuntime }

type whiteboxTestBrowser struct {
	whiteboxBaseRuntime
	domain.UnimplementedWave3Runtime
}

func (whiteboxTestBrowser) Engines(context.Context) ([]domain.EngineStatus, error) {
	v := "test"
	return []domain.EngineStatus{{ID: "chromium", Name: "Chromium", Available: true, Version: &v}}, nil
}
func (whiteboxTestBrowser) ReserveLaunch(string) error { return nil }
func (whiteboxTestBrowser) Launch(_ context.Context, _ domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	active := "page-1"
	return domain.RuntimeSessionInfo{
		Version:      "test",
		ActivePageID: &active,
		Pages:        []domain.PageInfo{{ID: "page-1", URL: "about:blank", Title: "Blank"}},
		Identity:     domain.IdentityCoverage{Coverage: "complete", Gaps: []domain.IdentityGap{}},
	}, nil
}
func (whiteboxTestBrowser) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	active := "page-1"
	return domain.RuntimeSessionInfo{
		Version:      "test",
		ActivePageID: &active,
		Pages:        []domain.PageInfo{{ID: "page-1", URL: "about:blank", Title: "Blank"}},
		Identity:     domain.IdentityCoverage{Coverage: "complete", Gaps: []domain.IdentityGap{}},
	}, nil
}
func (whiteboxTestBrowser) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (whiteboxTestBrowser) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return map[string]domain.EngineAvailability{}, nil
}
func (whiteboxTestBrowser) Close() error { return nil }

func TestStartReservedReopenRejectsPinnedIdentityAfterProxyRevisionChange(t *testing.T) {
	var step atomic.Int32
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if step.Load() == 0 {
			_, _ = io.WriteString(w, `{"ip":"203.0.113.55","loc":"US","timezone":"America/Chicago"}`)
		} else {
			_, _ = io.WriteString(w, `{"ip":"198.51.100.77","loc":"DE","timezone":"Europe/Berlin"}`)
		}
	}))
	defer echo.Close()
	echoU, _ := url.Parse(echo.URL)
	proxyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			up, err := net.Dial("tcp", echoU.Host)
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
		req, err := http.NewRequestWithContext(r.Context(), r.Method, echo.URL, nil)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		_, _ = io.Copy(w, resp.Body)
	})
	proxySrv := httptest.NewServer(proxyHandler)
	defer proxySrv.Close()
	proxyU, _ := url.Parse(proxySrv.URL)
	proxySrv2 := httptest.NewServer(proxyHandler)
	defer proxySrv2.Close()
	proxyU2, _ := url.Parse(proxySrv2.URL)

	rawJSON := func(v any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	human := domain.Principal{Kind: "human", ID: "local-user"}
	w, err := New(t.TempDir(), whiteboxTestBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	exec := func(c domain.Command) domain.CommandResult {
		t.Helper()
		res, e := w.Execute(context.Background(), c, human)
		if e != nil {
			t.Fatalf("%s: %v", c.Type, e)
		}
		return res
	}
	exec(domain.Command{Type: "settings.update", Input: rawJSON(map[string]any{"echoUrl": echo.URL, "echoTimezoneField": "timezone"})})
	px := exec(domain.Command{Type: "proxy.create", RequestID: "wb-rev-px", Input: rawJSON(map[string]any{"name": "Rev Proxy", "server": "http://" + proxyU.Host})}).Data.Proxy
	prof := exec(domain.Command{Type: "profile.create", Input: rawJSON(map[string]any{"name": "Rev Profile", "proxyId": px.ID, "matchProxyTimezone": true, "matchProxyLocale": true})}).Data.Profile

	started := exec(domain.Command{Type: "session.start", ProfileID: prof.ID, Display: domain.DisplayHeadless}).Data.Session
	if started.EffectiveTimezone != "America/Chicago" || started.EffectiveLocale != "en-US" {
		t.Fatalf("unexpected initial effective identity: %+v", started)
	}
	exec(domain.Command{Type: "session.stop", SessionID: started.ID})

	// Simulate proxy revision changing between reopen's Stop and startReserved.
	step.Store(1)
	updated := exec(domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: rawJSON(map[string]any{"name": "Rev Proxy Updated", "server": "http://" + proxyU2.Host})}).Data.Proxy
	if updated.Revision <= started.ProxyRevision {
		t.Fatalf("expected revision bump, got before=%d after=%d", started.ProxyRevision, updated.Revision)
	}
	reopened, err := w.startReserved(context.Background(), prof.ID, human, domain.DisplayWindow, "rules", nil, "", true, sessionStartOptions{
		OpenStartURL:        true,
		PinnedLocale:        started.EffectiveLocale,
		PinnedTimezone:      started.EffectiveTimezone,
		PinnedProxyID:       started.ProxyID,
		PinnedProxyRevision: started.ProxyRevision,
	})
	if err != nil {
		t.Fatalf("startReserved reopen failed: %v", err)
	}
	if reopened.Session.EffectiveTimezone != "Europe/Berlin" || reopened.Session.EffectiveLocale != "de-DE" {
		t.Fatalf("expected reopen on changed proxy revision to re-match DE/Europe/Berlin, got %+v", reopened.Session)
	}
}
