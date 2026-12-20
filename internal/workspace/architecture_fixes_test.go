package workspace_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"

	_ "modernc.org/sqlite"
)

func TestCookieImportPreservesUploadWhenProfileRunning(t *testing.T) {
	dir := t.TempDir()
	b := newCookieFake()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Running Cookie Profile"})}, human).Data.Profile
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human).Data.Session
	payload := []byte(`[{"name":"a","value":"1","domain":"example.test","path":"/"}]`)
	fileID := stageUploadFile(t, dir, "cookies.json", payload)

	_, err = w.Execute(context.Background(), domain.Command{
		Type:      "cookie.import",
		ProfileID: prof.ID,
		RequestID: "imp-running-1",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": fileID}),
	}, human)
	if code(err) != "profile_running" {
		t.Fatalf("expected profile_running, got %v", err)
	}

	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)
	res := run(t, w, domain.Command{
		Type:      "cookie.import",
		ProfileID: prof.ID,
		RequestID: "imp-running-2",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": fileID}),
	}, human).Data.CookieImport
	if res == nil || res.Applied != 1 {
		t.Fatalf("expected preserved upload to import after stop, got %+v", res)
	}
}

func TestArchiveExportFailsWhenAssignedProxyIsMissing(t *testing.T) {
	dir := t.TempDir()
	b := newCookieFake()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}

	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "arch-px-1",
		Input:     raw(map[string]any{"name": "Archive Proxy", "server": "http://127.0.0.1:8080"}),
	}, human).Data.Proxy
	prof := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Archive Proxy Profile", "proxyId": px.ID}),
	}, human).Data.Profile
	// Trash the profile so PrepareArchiveExport skips maintenance session and exercises the export-specific proxy read.
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: prof.ID}, human)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	// Simulate corrupt/missing proxy secret payload after assignment.
	st, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Transaction(func(tx *store.Tx) error {
		empty := ""
		return tx.Set("proxy", px.ID, *px, &empty)
	}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	w, err = workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	if _, err := w.PrepareArchiveExport(context.Background(), prof.ID, "strong-passphrase", false, human); code(err) != "invalid_proxy" {
		t.Fatalf("expected invalid_proxy on missing proxy secret, got %v", err)
	}
	// Verify reservation was released after export failure.
	run(t, w, domain.Command{Type: "profile.restore", ProfileID: prof.ID}, human)
}

func TestProposalReplayConflictsAcrossPrincipals(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	agentA := domain.Principal{Kind: "agent", ID: "agent-a", CredentialID: "cred-a"}
	agentB := domain.Principal{Kind: "agent", ID: "agent-b", CredentialID: "cred-b"}
	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Proposal Scope"})}, human).Data.Profile
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, agentA)

	cmd := domain.Command{
		Type:         "proposal.create",
		SessionID:    sess.Data.Session.ID,
		Lease:        sess.Data.Lease,
		RequestID:    "shared-proposal-id",
		Title:        "Submit form",
		Action:       &domain.BrowserAction{Type: "click", Selector: "#submit"},
		Verification: &domain.Verification{Selector: "#done"},
	}
	first := run(t, w, cmd, agentA).Data.Proposal
	replay := run(t, w, cmd, agentA).Data.Proposal
	if first == nil || replay == nil || first.ID != replay.ID {
		t.Fatalf("same-principal replay failed: first=%v replay=%v", first, replay)
	}
	if _, err := w.Execute(context.Background(), cmd, agentB); code(err) != "request_conflict" {
		t.Fatalf("expected cross-principal request_conflict, got %v", err)
	}
}

type staleEngineBrowser struct {
	*cookieIdentityFakeBrowser
}

func (staleEngineBrowser) Engines(context.Context) ([]domain.EngineStatus, error) {
	ref := "159.0.8154.113"
	fp := "150.0.7871.186"
	return []domain.EngineStatus{
		{ID: "chromium", Name: "Chromium", Available: true, Version: &ref},
		{ID: "fingerprint", Name: "Fingerprint", Available: true, Version: &fp},
	}, nil
}

func TestProfileIdentityReportsStalenessAndTimezoneCountryMismatch(t *testing.T) {
	dir := t.TempDir()
	fb := staleEngineBrowser{cookieIdentityFakeBrowser: newCookieFake()}
	w, err := workspace.New(dir, fb)
	if err != nil {
		t.Fatal(err)
	}

	pxJP := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "id-px-jp",
		Input:     raw(map[string]any{"name": "JP Proxy", "server": "http://127.0.0.1:8080"}),
	}, human).Data.Proxy
	pxUS := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "id-px-us",
		Input:     raw(map[string]any{"name": "US Proxy", "server": "http://127.0.0.1:8081"}),
	}, human).Data.Proxy
	profJP := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "TZ Mismatch", "engine": "fingerprint", "timezone": "America/New_York", "proxyId": pxJP.ID}),
	}, human).Data.Profile
	profUS := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "TZ Match US", "engine": "chromium", "timezone": "America/Los_Angeles", "proxyId": pxUS.ID}),
	}, human).Data.Profile
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	pxJP.LastCheck = &domain.ProxyCheck{Revision: pxJP.Revision, ExitIP: "203.0.113.10", Country: "JP", CheckedAt: "2026-12-19T00:00:00Z"}
	pxUS.LastCheck = &domain.ProxyCheck{Revision: pxUS.Revision, ExitIP: "198.51.100.10", Country: "US", CheckedAt: "2026-12-19T00:00:00Z"}
	if err := st.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("proxy", pxJP.ID, *pxJP, nil); err != nil {
			return err
		}
		return tx.Set("proxy", pxUS.ID, *pxUS, nil)
	}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	w, err = workspace.New(dir, fb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	repJP := run(t, w, domain.Command{Type: "profile.identity", ProfileID: profJP.ID}, human).Data.Identity
	if repJP == nil || repJP.HardwareCoherence == nil {
		t.Fatalf("expected hardwareCoherence on JP profile, got %+v", repJP)
	}
	if !strings.Contains(repJP.HardwareCoherence.Value, "9 major versions") {
		t.Fatalf("expected staleness warning on fingerprint profile, got %q", repJP.HardwareCoherence.Value)
	}
	if !strings.Contains(repJP.HardwareCoherence.Value, "outside representative proxy country JP") {
		t.Fatalf("expected JP timezone mismatch warning, got %q", repJP.HardwareCoherence.Value)
	}
	if !strings.Contains(repJP.CanvasMode.Value, "unverified") {
		t.Fatalf("expected worker CanvasMode to note unverified upstream patches, got %q", repJP.CanvasMode.Value)
	}

	repUS := run(t, w, domain.Command{Type: "profile.identity", ProfileID: profUS.ID}, human).Data.Identity
	if repUS == nil || repUS.HardwareCoherence == nil {
		t.Fatalf("expected hardwareCoherence on US profile, got %+v", repUS)
	}
	if strings.Contains(repUS.HardwareCoherence.Value, "trails installed Chrome") {
		t.Fatalf("unexpected staleness warning on chromium profile: %q", repUS.HardwareCoherence.Value)
	}
	if strings.Contains(repUS.HardwareCoherence.Value, "outside representative proxy country") {
		t.Fatalf("unexpected mismatch warning on valid multi-zone US profile: %q", repUS.HardwareCoherence.Value)
	}
}

type launchCaptureBrowser struct {
	*fakeBrowser
	lastLaunch domain.RuntimeLaunch
}

func (b *launchCaptureBrowser) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.lastLaunch = in
	return b.fakeBrowser.Launch(ctx, in)
}

func TestEnhancedDefaultsAndProxyRegionMatchAtLaunch(t *testing.T) {
	var step atomic.Int32
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch step.Load() {
		case 0:
			_, _ = io.WriteString(w, `{"ip":"203.0.113.55","loc":"US","timezone":"America/Chicago"}`)
		case 1:
			_, _ = io.WriteString(w, `{"ip":"198.51.100.77","loc":"DE"}`)
		default:
			_, _ = io.WriteString(w, `{"ip":"203.0.113.55","loc":"US","timezone":"Mars/Olympus"}`)
		}
	}))
	defer echo.Close()
	echoU, _ := url.Parse(echo.URL)
	scheme, host, port, _ := startForwardTestProxy(t, echoU.Host)

	cb := &launchCaptureBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), cb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// Master toggle + per-field override in one atomic settings.update call.
	res := run(t, w, domain.Command{
		Type: "settings.update",
		Input: raw(map[string]any{
			"enableAllEnhancedDefaults": true,
			"defaultBehaviorMode":       "standard",
			"echoUrl":                   echo.URL,
			"echoTimezoneField":         "timezone",
		}),
	}, human)
	st := res.State.Settings
	if st.DefaultHardwareMode != domain.HardwareSameClass || st.DefaultBehaviorMode != domain.BehaviorStandard || !st.DefaultMatchProxyTimezone || !st.DefaultMatchProxyLocale {
		t.Fatalf("unexpected enhanced settings after override: %+v", st)
	}

	// Proxyless and quick profiles must not inherit MatchProxy* flags that would fail launch.
	noProxy := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "No Proxy"})}, human).Data.Profile
	if noProxy.MatchProxyTimezone || noProxy.MatchProxyLocale {
		t.Fatalf("proxyless profile inherited match flags: %+v", noProxy)
	}
	if noProxy.HardwareMode != domain.HardwareSameClass {
		t.Fatalf("expected inherited same-class hardwareMode, got %q", noProxy.HardwareMode)
	}

	// Linux worker profile falls back from default same-class to native cleanly.
	workerProf := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Worker Default", "engine": "fingerprint"})}, human).Data.Profile
	if workerProf.HardwareMode != domain.HardwareNative {
		t.Fatalf("worker profile should fall back to native hardwareMode, got %q", workerProf.HardwareMode)
	}

	// Exact IP timezone from echoTimezoneField wins over country default on multi-zone US exit.
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "match-px-1",
		Input:     raw(map[string]any{"name": "Match Proxy", "scheme": scheme, "host": host, "port": port}),
	}, human).Data.Proxy
	prof := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Matched US", "proxyId": px.ID, "timezone": "UTC", "locale": "fr-FR"}),
	}, human).Data.Profile
	if !prof.MatchProxyTimezone || !prof.MatchProxyLocale {
		t.Fatalf("proxied profile did not inherit match flags: %+v", prof)
	}

	started := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human)
	if cb.lastLaunch.Profile.Timezone != "America/Chicago" || cb.lastLaunch.Profile.Locale != "en-US" {
		t.Fatalf("expected ephemeral US match (America/Chicago, en-US), got (%q, %q)", cb.lastLaunch.Profile.Timezone, cb.lastLaunch.Profile.Locale)
	}
	if started.Data.Session.Route == nil || started.Data.Session.Route.Timezone != "America/Chicago" {
		t.Fatalf("expected session route to carry exact timezone, got %+v", started.Data.Session.Route)
	}
	// Saved profile stays untouched (no silent mutation).
	for _, p := range started.State.Profiles {
		if p.ID == prof.ID && (p.Timezone != "UTC" || p.Locale != "fr-FR") {
			t.Fatalf("saved profile mutated on launch: tz=%q locale=%q", p.Timezone, p.Locale)
		}
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID}, human)

	// Country fallback when echo omits timezone field (DE -> Europe/Berlin + de-DE).
	step.Store(1)
	checked := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if checked.Data.Suggestions == nil || checked.Data.Suggestions.Timezones[0] != "Europe/Berlin" || checked.Data.Suggestions.Locale != "de-DE" {
		t.Fatalf("unexpected DE suggestions: %+v", checked.Data.Suggestions)
	}
	startedDE := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human)
	if cb.lastLaunch.Profile.Timezone != "Europe/Berlin" || cb.lastLaunch.Profile.Locale != "de-DE" {
		t.Fatalf("expected ephemeral DE match (Europe/Berlin, de-DE), got (%q, %q)", cb.lastLaunch.Profile.Timezone, cb.lastLaunch.Profile.Locale)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: startedDE.Data.Session.ID}, human)

	// Invalid echoTimezoneField value fails check visibly.
	step.Store(2)
	badCheck := run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	if badCheck.Data.Proxy.LastCheck == nil || badCheck.Data.Proxy.LastCheck.Error == "" {
		t.Fatalf("expected invalid echo timezone to record check error, got %+v", badCheck.Data.Proxy.LastCheck)
	}

	// Non-strict matching always performs a fresh check (rotating proxy cannot reuse stale US check).
	step.Store(0)
	run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	step.Store(1)
	rotatedStart := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human)
	if cb.lastLaunch.Profile.Timezone != "Europe/Berlin" || cb.lastLaunch.Profile.Locale != "de-DE" {
		t.Fatalf("expected fresh check on rotating proxy launch (Europe/Berlin, de-DE), got (%q, %q)", cb.lastLaunch.Profile.Timezone, cb.lastLaunch.Profile.Locale)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: rotatedStart.Data.Session.ID}, human)

	// Explicit validation & null reset for echoTimezoneField.
	if _, err := w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoTimezoneField": "loc"})}, human); code(err) != "validation_error" {
		t.Fatalf("expected validation_error for conflicting echoTimezoneField, got %v", err)
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoCountryField": nil, "echoTimezoneField": "loc"})}, human); code(err) != "validation_error" {
		t.Fatalf("expected validation_error for echoCountryField:null + echoTimezoneField:loc, got %v", err)
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoIpField": nil, "echoTimezoneField": "ip"})}, human); code(err) != "validation_error" {
		t.Fatalf("expected validation_error for echoIpField:null + echoTimezoneField:ip, got %v", err)
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoTimezoneField": "a=b"})}, human); code(err) != "validation_error" {
		t.Fatalf("expected validation_error for '=' in echoTimezoneField, got %v", err)
	}
	cleared := run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoTimezoneField": nil})}, human)
	if cleared.State.Settings.EchoTimezoneField != "" {
		t.Fatalf("expected echoTimezoneField:null to clear setting, got %q", cleared.State.Settings.EchoTimezoneField)
	}

	// Non-proxy profile rejects explicitly enabling matching; detaching clears inherited matching flags.
	if _, err := w.Execute(context.Background(), domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Bad Match", "matchProxyTimezone": true})}, human); code(err) != "validation_error" {
		t.Fatalf("expected validation_error for proxyless matching profile, got %v", err)
	}
	detached := run(t, w, domain.Command{Type: "profile.update", ProfileID: prof.ID, Input: raw(map[string]any{"proxyId": nil})}, human).Data.Profile
	if detached.MatchProxyTimezone || detached.MatchProxyLocale {
		t.Fatalf("expected detaching proxy to clear matching flags, got %+v", detached)
	}
}

func TestLegacyProposalReceiptReturnsReplayExpired(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	agentA := domain.Principal{Kind: "agent", ID: "agent-a", CredentialID: "cred-a"}
	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Legacy Proposal"})}, human).Data.Profile
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, agentA)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Transaction(func(tx *store.Tx) error {
		if err := tx.SaveRequest("legacy-prop-1", "deadbeef", map[string]string{"sessionId": sess.Data.Session.ID, "proposalId": "old-prop-id"}); err != nil {
			return err
		}
		if err := tx.SaveRequest("legacy-prop-pruned", "cafebabe", map[string]string{"sessionId": sess.Data.Session.ID, "command": "proposal.submit", "prunedAt": "2026-12-01T00:00:00Z"}); err != nil {
			return err
		}
		return tx.SaveRequest("legacy-act-pruned", "feedface", map[string]string{"sessionId": sess.Data.Session.ID, "command": "session.act", "prunedAt": "2026-12-01T00:00:00Z"})
	}); err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	w, err = workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	_, err = w.Execute(context.Background(), domain.Command{
		Type:         "proposal.create",
		SessionID:    sess.Data.Session.ID,
		Lease:        sess.Data.Lease,
		RequestID:    "legacy-prop-1",
		Title:        "Submit form",
		Action:       &domain.BrowserAction{Type: "click", Selector: "#submit"},
		Verification: &domain.Verification{Selector: "#done"},
	}, agentA)
	if code(err) != "replay_expired" {
		t.Fatalf("expected replay_expired on legacy proposal receipt, got %v", err)
	}
	_, err = w.Execute(context.Background(), domain.Command{
		Type:         "proposal.create",
		SessionID:    sess.Data.Session.ID,
		Lease:        sess.Data.Lease,
		RequestID:    "legacy-prop-pruned",
		Title:        "Submit form",
		Action:       &domain.BrowserAction{Type: "click", Selector: "#submit"},
		Verification: &domain.Verification{Selector: "#done"},
	}, agentA)
	if code(err) != "replay_expired" {
		t.Fatalf("expected replay_expired on pruned legacy proposal receipt, got %v", err)
	}
	_, err = w.Execute(context.Background(), domain.Command{
		Type:         "proposal.create",
		SessionID:    sess.Data.Session.ID,
		Lease:        sess.Data.Lease,
		RequestID:    "legacy-act-pruned",
		Title:        "Submit form",
		Action:       &domain.BrowserAction{Type: "click", Selector: "#submit"},
		Verification: &domain.Verification{Selector: "#done"},
	}, agentA)
	if code(err) != "request_conflict" {
		t.Fatalf("expected request_conflict on pruned non-proposal tombstone, got %v", err)
	}
}

func TestConcurrentCookieImportSameRequestIDAcrossProfiles(t *testing.T) {
	dir := t.TempDir()
	b := &countingCookieBrowser{cookieIdentityFakeBrowser: newCookieFake()}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	p1 := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cookie P1"})}, human).Data.Profile
	p2 := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cookie P2"})}, human).Data.Profile
	payload := []byte(`[{"name":"a","value":"1","domain":"example.test","path":"/"}]`)
	f1 := stageUploadFile(t, dir, "c1.json", payload)
	f2 := stageUploadFile(t, dir, "c2.json", payload)

	start := make(chan struct{})
	errs := make(chan error, 2)
	go func() {
		<-start
		_, e := w.Execute(context.Background(), domain.Command{
			Type:      "cookie.import",
			ProfileID: p1.ID,
			RequestID: "shared-cookie-req",
			Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": f1}),
		}, human)
		errs <- e
	}()
	go func() {
		<-start
		_, e := w.Execute(context.Background(), domain.Command{
			Type:      "cookie.import",
			ProfileID: p2.ID,
			RequestID: "shared-cookie-req",
			Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": f2}),
		}, human)
		errs <- e
	}()
	close(start)
	e1, e2 := <-errs, <-errs
	if (e1 == nil) == (e2 == nil) {
		t.Fatalf("expected exactly one import to succeed across profiles with same requestId, got e1=%v e2=%v", e1, e2)
	}
	loser := e1
	if loser == nil {
		loser = e2
	}
	if got := code(loser); got != "request_in_progress" && got != "idempotency_conflict" {
		t.Fatalf("expected losing import error request_in_progress or idempotency_conflict, got %q (%v)", got, loser)
	}
	if got := b.setCalls.Load(); got != 1 {
		t.Fatalf("expected exactly 1 SetCookies call, got %d", got)
	}
}

func TestSessionAndReopenKeepIdentityWhileStrictProxyPinsCountry(t *testing.T) {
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
	scheme, host, port, _ := startForwardTestProxy(t, echoU.Host)

	cb := &launchCaptureBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), cb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{
		Type:  "settings.update",
		Input: raw(map[string]any{"echoUrl": echo.URL, "echoTimezoneField": "timezone"}),
	}, human)
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "pin-px-1",
		Input:     raw(map[string]any{"name": "Pin Proxy", "scheme": scheme, "host": host, "port": port}),
	}, human).Data.Proxy
	prof := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Session Pin", "proxyId": px.ID, "matchProxyTimezone": true, "matchProxyLocale": true}),
	}, human).Data.Profile

	// Initial launch matches US / America/Chicago / en-US.
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID, Display: domain.DisplayHeadless}, human)
	sid := started.Data.Session.ID
	if started.Data.Session.EffectiveTimezone != "America/Chicago" || started.Data.Session.EffectiveLocale != "en-US" {
		t.Fatalf("unexpected initial effective identity: %+v", started.Data.Session)
	}

	// Rotating exit to DE mid-session must not alter the active session's effective timezone/locale.
	step.Store(1)
	run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	st, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range st.Sessions {
		if s.ID == sid && (s.EffectiveTimezone != "America/Chicago" || s.EffectiveLocale != "en-US") {
			t.Fatalf("active session identity drifted on proxy.check: %+v", s)
		}
	}

	// Reopening the session without strictProxy preserves the pinned timezone and locale.
	reopened := run(t, w, domain.Command{Type: "session.reopen", SessionID: sid, Display: domain.DisplayWindow}, human)
	if cb.lastLaunch.Profile.Timezone != "America/Chicago" || cb.lastLaunch.Profile.Locale != "en-US" {
		t.Fatalf("reopen switched identity to (%q, %q), want (America/Chicago, en-US)", cb.lastLaunch.Profile.Timezone, cb.lastLaunch.Profile.Locale)
	}
	if reopened.Data.Session.EffectiveTimezone != "America/Chicago" || reopened.Data.Session.EffectiveLocale != "en-US" {
		t.Fatalf("reopened session recorded wrong effective identity: %+v", reopened.Data.Session)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: reopened.Data.Session.ID}, human)

	// Opt-in strictProxy pins the profile to the accepted country (US) and rejects DE on reopen/start.
	step.Store(0)
	run(t, w, domain.Command{Type: "proxy.check", ProxyID: px.ID}, human)
	run(t, w, domain.Command{Type: "proxy.acceptCountry", ProxyID: px.ID, Input: raw(map[string]any{"revision": px.Revision, "country": "US"})}, human)
	run(t, w, domain.Command{Type: "profile.update", ProfileID: prof.ID, Input: raw(map[string]any{"strictProxy": true})}, human)

	strictStart := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID, Display: domain.DisplayHeadless}, human)
	step.Store(1)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "session.reopen", SessionID: strictStart.Data.Session.ID, Display: domain.DisplayWindow}, human); code(err) != "strict_check_failed" {
		t.Fatalf("expected strict_check_failed on reopen after country drift to DE, got %v", err)
	}
}

type runRecoveryBrowser struct {
	*fakeBrowser
	mu              sync.Mutex
	failNextLaunch  bool
	failNextStop    bool
	pauseCapture    bool
	captureEntered  chan struct{}
	captureRelease  chan struct{}
	captureFinished atomic.Bool
}

func (b *runRecoveryBrowser) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.mu.Lock()
	fail := b.failNextLaunch
	b.failNextLaunch = false
	b.mu.Unlock()
	if fail {
		return domain.RuntimeSessionInfo{}, errors.New("injected launch failure")
	}
	return b.fakeBrowser.Launch(ctx, in)
}

func (b *runRecoveryBrowser) Stop(ctx context.Context, sid string) ([]domain.RuntimeArtifact, error) {
	b.mu.Lock()
	fail := b.failNextStop
	b.failNextStop = false
	b.mu.Unlock()
	if fail {
		return nil, errors.New("injected stop failure")
	}
	return b.fakeBrowser.Stop(ctx, sid)
}

func (b *runRecoveryBrowser) CapturePage(ctx context.Context, sid string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	b.mu.Lock()
	pause := b.pauseCapture
	b.pauseCapture = false
	entered := b.captureEntered
	release := b.captureRelease
	b.mu.Unlock()
	if pause && entered != nil {
		close(entered)
		select {
		case <-ctx.Done():
		case <-release:
		}
		return domain.PageCapture{}, ctx.Err()
	}
	b.captureFinished.Store(true)
	return domain.PageCapture{}, errors.New("stop after pin")
}

func TestRunFailedLaunchDoesNotPinIdentityAndRegionChangeStopsWithTracking(t *testing.T) {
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
	scheme, host, port, _ := startForwardTestProxy(t, echoU.Host)

	rb := &runRecoveryBrowser{
		fakeBrowser:    newFake(),
		failNextLaunch: true,
		pauseCapture:   true,
		captureEntered: make(chan struct{}),
		captureRelease: make(chan struct{}),
	}
	w, err := workspace.New(t.TempDir(), rb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{
		Type:  "settings.update",
		Input: raw(map[string]any{"echoUrl": echo.URL, "echoTimezoneField": "timezone"}),
	}, human)
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "run-rec-px",
		Input:     raw(map[string]any{"name": "Run Recovery Proxy", "scheme": scheme, "host": host, "port": port}),
	}, human).Data.Proxy
	prof := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Run Recovery", "proxyId": px.ID, "matchProxyTimezone": true, "matchProxyLocale": true}),
	}, human).Data.Profile
	task := run(t, w, domain.Command{
		Type:      "task.save",
		RequestID: "run-rec-task",
		Input:     raw(map[string]any{"name": "Recovery Task", "config": taskConfig(prof.ID)}),
	}, human).Data.Task

	// First launch fails: SessionHistory records the failed attempt, but IdentityPinned must remain false.
	started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "run-rec-start"}, human).Data.Run
	failed := waitRun(t, w, started.ID, "waiting-human")
	if failed.Identity.IdentityPinned {
		t.Fatalf("failed first launch must not pin identity: %+v", failed.Identity)
	}
	if len(failed.SessionHistory) != 1 {
		t.Fatalf("expected failed session in history, got %+v", failed.SessionHistory)
	}

	// Retry with the same US region: launch succeeds and pins US / America/Chicago.
	run(t, w, domain.Command{
		Type:      "run.resume",
		RunID:     started.ID,
		RequestID: "run-rec-resume-1",
		Input:     raw(map[string]any{"expectedEpoch": failed.Epoch, "attentionId": failed.Attention.ID, "note": "Retrying after launch failure."}),
	}, human)
	select {
	case <-rb.captureEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("capture did not start after retry")
	}
	run(t, w, domain.Command{Type: "run.pause", RunID: started.ID, RequestID: "run-rec-pause"}, human)
	close(rb.captureRelease)
	paused := waitRun(t, w, started.ID, "paused")
	if !paused.Identity.IdentityPinned || paused.Identity.Locale != "en-US" || paused.Identity.Timezone != "America/Chicago" {
		t.Fatalf("expected pinned US/America/Chicago identity after launch, got %+v", paused.Identity)
	}
	if paused.SessionID != "" {
		run(t, w, domain.Command{Type: "session.stop", SessionID: paused.SessionID}, human)
	}

	// Rotate proxy to DE and fail Stop on the mismatch cleanup path.
	step.Store(1)
	rb.mu.Lock()
	rb.failNextStop = true
	rb.mu.Unlock()
	run(t, w, domain.Command{
		Type:      "run.resume",
		RunID:     started.ID,
		RequestID: "run-rec-resume-2",
		Input:     raw(map[string]any{"expectedEpoch": paused.Epoch}),
	}, human)
	mismatched := waitRun(t, w, started.ID, "waiting-human")
	if mismatched.Attention == nil || mismatched.Attention.Code != "proxy_region_changed" {
		t.Fatalf("expected attention.code=proxy_region_changed, got %+v", mismatched)
	}
	if !mismatched.CleanupPending {
		t.Fatalf("expected CleanupPending=true when mismatch Stop fails, got %+v", mismatched)
	}
	if mismatched.SessionID == "" || len(mismatched.SessionHistory) < 3 {
		t.Fatalf("expected mismatched session tracked in SessionID and SessionHistory, got sid=%q history=%v", mismatched.SessionID, mismatched.SessionHistory)
	}
}

type countingCookieBrowser struct {
	*cookieIdentityFakeBrowser
	setCalls atomic.Int32
}

func (b *countingCookieBrowser) SetCookies(ctx context.Context, sid string, cookies []domain.Cookie) ([]domain.ItemOutcome, error) {
	b.setCalls.Add(1)
	return b.cookieIdentityFakeBrowser.SetCookies(ctx, sid, cookies)
}

func TestCookieImportReceiptFailureMarksUncertainAndBlocksRedispatch(t *testing.T) {
	dir := t.TempDir()
	cb := &countingCookieBrowser{cookieIdentityFakeBrowser: newCookieFake()}
	w, err := workspace.New(dir, cb)
	if err != nil {
		t.Fatal(err)
	}
	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Receipt Fail"})}, human).Data.Profile
	payload := []byte(`[{"name":"a","value":"1","domain":"example.test","path":"/"}]`)
	fileID := stageUploadFile(t, dir, "receipt.json", payload)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
CREATE TRIGGER fail_cookie_receipt BEFORE UPDATE ON requests
WHEN NEW.result LIKE '%"cookieImport"%'
BEGIN
  SELECT RAISE(ABORT, 'injected receipt failure');
END;`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	w, err = workspace.New(dir, cb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	cmd := domain.Command{
		Type:      "cookie.import",
		ProfileID: prof.ID,
		RequestID: "cookie-receipt-fail-1",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": fileID}),
	}
	if _, err := w.Execute(context.Background(), cmd, human); code(err) != "operation_uncertain" {
		t.Fatalf("expected operation_uncertain on receipt failure, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "uploads", fileID)); err != nil {
		t.Fatalf("expected staged upload preserved on uncertain receipt, got %v", err)
	}
	if _, err := w.Execute(context.Background(), cmd, human); code(err) != "operation_uncertain" {
		t.Fatalf("expected operation_uncertain on retry, got %v", err)
	}
	if got := cb.setCalls.Load(); got != 1 {
		t.Fatalf("expected SetCookies called exactly once across failed receipt + retry, got %d", got)
	}
}

func TestCSVAndTemplateInheritEnhancedDefaults(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, staleEngineBrowser{cookieIdentityFakeBrowser: newCookieFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{
		Type:  "settings.update",
		Input: raw(map[string]any{"enableAllEnhancedDefaults": true}),
	}, human)

	csvBody := strings.Join([]string{
		"name,group,tags,startUrl,locale,timezone,proxy,notes",
		"Proxied Row,Team,,https://example.test,en-US,UTC,http://csv.test:8080,with-proxy",
		"Direct Row,Team,,https://example.test,en-US,UTC,,no-proxy",
	}, "\n")
	fileID := stageUploadFile(t, dir, "defaults.csv", []byte(csvBody))
	run(t, w, domain.Command{
		Type:      "profile.importCsv",
		RequestID: "csv-defaults-1",
		Input:     raw(map[string]any{"fileId": fileID}),
	}, adminPrincipal)

	st, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]domain.Profile{}
	for _, p := range st.Profiles {
		byName[p.Name] = p
	}
	proxied := byName["Proxied Row"]
	if proxied.HardwareMode != domain.HardwareSameClass || proxied.BehaviorMode != domain.BehaviorHuman || !proxied.MatchProxyTimezone || !proxied.MatchProxyLocale {
		t.Fatalf("proxied CSV row did not inherit enhanced defaults: %+v", proxied)
	}
	direct := byName["Direct Row"]
	if direct.HardwareMode != domain.HardwareSameClass || direct.BehaviorMode != domain.BehaviorHuman || direct.MatchProxyTimezone || direct.MatchProxyLocale {
		t.Fatalf("proxyless CSV row should inherit hw/behavior only: %+v", direct)
	}

	tplChromium := run(t, w, domain.Command{
		Type:  "template.create",
		Input: raw(map[string]any{"name": "Chromium Defaults", "settings": map[string]any{"startUrl": "about:blank"}}),
	}, human).Data.Template
	fromChromium := run(t, w, domain.Command{
		Type:       "template.instantiate",
		TemplateID: tplChromium.ID,
		RequestID:  "tpl-defaults-chr",
		Input:      raw(map[string]any{"count": 1}),
	}, human).Data.Profiles[0]
	if fromChromium.HardwareMode != domain.HardwareSameClass || fromChromium.BehaviorMode != domain.BehaviorHuman {
		t.Fatalf("chromium template did not inherit enhanced defaults: %+v", fromChromium)
	}

	tplFP := run(t, w, domain.Command{
		Type:  "template.create",
		Input: raw(map[string]any{"name": "FP Defaults", "settings": map[string]any{"engine": "fingerprint", "startUrl": "about:blank"}}),
	}, human).Data.Template
	fromFP := run(t, w, domain.Command{
		Type:       "template.instantiate",
		TemplateID: tplFP.ID,
		RequestID:  "tpl-defaults-fp",
		Input:      raw(map[string]any{"count": 1}),
	}, human).Data.Profiles[0]
	if fromFP.HardwareMode != domain.HardwareNative || fromFP.BehaviorMode != domain.BehaviorHuman {
		t.Fatalf("fingerprint template should fall back to native hardwareMode while inheriting behaviorMode: %+v", fromFP)
	}
}

func TestFingerprintMaintenanceUsesSupportedDisplay(t *testing.T) {
	dir := t.TempDir()
	fb := staleEngineBrowser{cookieIdentityFakeBrowser: newCookieFake()}
	w, err := workspace.New(dir, fb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	prof := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "FP Maintenance", "engine": "fingerprint"}),
	}, human).Data.Profile

	payload := []byte(`[{"name":"fp","value":"1","domain":"example.test","path":"/"}]`)
	fileID := stageUploadFile(t, dir, "fp-cookies.json", payload)
	run(t, w, domain.Command{
		Type:      "cookie.import",
		ProfileID: prof.ID,
		RequestID: "fp-cookie-imp",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": fileID}),
	}, human)
	run(t, w, domain.Command{
		Type:      "cookie.export",
		ProfileID: prof.ID,
		Format:    "json",
	}, human)

	archivePath := filepath.Join(t.TempDir(), "fp-export.aperture")
	prep, err := w.PrepareArchiveExport(context.Background(), prof.ID, "strong-passphrase", false, human)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(archivePath)
	if err != nil {
		prep.Close()
		t.Fatal(err)
	}
	if err := prep.WriteArchive(f); err != nil {
		_ = f.Close()
		prep.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		prep.Close()
		t.Fatal(err)
	}
	prep.Close()

	if _, _, err := w.ImportArchiveFile(context.Background(), archivePath, "strong-passphrase", human); err != nil {
		t.Fatal(err)
	}

	fb.mu.Lock()
	defer fb.mu.Unlock()
	if len(fb.launches) != 4 {
		t.Fatalf("expected 4 maintenance launches (cookie import, export, archive export, archive import), got %d", len(fb.launches))
	}
	for i, l := range fb.launches {
		if l.Purpose != domain.LaunchMaintenance || l.Display != domain.DisplayWindow {
			t.Fatalf("launch %d used wrong purpose/display: purpose=%q display=%q", i, l.Purpose, l.Display)
		}
	}
}

type launchFailCookieBrowser struct {
	*countingCookieBrowser
	failNextLaunch atomic.Bool
}

func (b *launchFailCookieBrowser) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	if b.failNextLaunch.Swap(false) {
		return domain.RuntimeSessionInfo{}, errors.New("pre-mutation launch failure")
	}
	return b.countingCookieBrowser.Launch(ctx, in)
}

func TestCookieImportAbandonmentRecoveryAndPreMutationRelease(t *testing.T) {
	dir := t.TempDir()
	cb := &launchFailCookieBrowser{countingCookieBrowser: &countingCookieBrowser{cookieIdentityFakeBrowser: newCookieFake()}}
	w, err := workspace.New(dir, cb)
	if err != nil {
		t.Fatal(err)
	}

	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Cookie Recovery"})}, human).Data.Profile
	payload := []byte(`[{"name":"a","value":"1","domain":"example.test","path":"/"}]`)
	fileID := stageUploadFile(t, dir, "recover.json", payload)

	// Pre-mutation launch failure must release the reservation so the same requestId succeeds on retry.
	cb.failNextLaunch.Store(true)
	cmdRetry := domain.Command{
		Type:      "cookie.import",
		ProfileID: prof.ID,
		RequestID: "pre-mutation-retry-1",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": fileID}),
	}
	if _, err := w.Execute(context.Background(), cmdRetry, human); err == nil {
		t.Fatal("expected pre-mutation launch failure")
	}
	if res := run(t, w, cmdRetry, human).Data.CookieImport; res == nil || res.Applied != 1 {
		t.Fatalf("expected retry after pre-mutation launch failure to succeed, got %+v", res)
	}

	// Dual write failure (final receipt + uncertain marker) leaves cookie_import_in_progress,
	// which workspace startup recovery must convert to operation_uncertain.
	fileID2 := stageUploadFile(t, dir, "dual-fail.json", payload)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
CREATE TRIGGER fail_all_cookie_updates BEFORE UPDATE ON requests
WHEN NEW.result LIKE '%"cookieImport"%' OR NEW.result LIKE '%"operation_uncertain"%'
BEGIN
  SELECT RAISE(ABORT, 'injected dual write failure');
END;`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()

	w, err = workspace.New(dir, cb)
	if err != nil {
		t.Fatal(err)
	}
	cmdDual := domain.Command{
		Type:      "cookie.import",
		ProfileID: prof.ID,
		RequestID: "dual-fail-req-1",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": fileID2}),
	}
	beforeSets := cb.setCalls.Load()
	if _, err := w.Execute(context.Background(), cmdDual, human); code(err) != "operation_uncertain" {
		t.Fatalf("expected operation_uncertain on dual receipt write failure, got %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DROP TRIGGER fail_all_cookie_updates;`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()

	w, err = workspace.New(dir, cb)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Execute(context.Background(), cmdDual, human); code(err) != "operation_uncertain" {
		t.Fatalf("expected recovered abandoned reservation to return operation_uncertain, got %v", err)
	}
	if got := cb.setCalls.Load(); got != beforeSets+1 {
		t.Fatalf("expected no redispatch after recovery, setCalls=%d want=%d", got, beforeSets+1)
	}

	// Non-mutating empty merge whose receipt save fails must release (storage_error), not mark operation_uncertain.
	emptyID := stageUploadFile(t, dir, "empty.json", []byte(`[]`))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
CREATE TRIGGER fail_empty_receipt BEFORE UPDATE ON requests
WHEN NEW.result LIKE '%"cookieImport"%'
BEGIN
  SELECT RAISE(ABORT, 'injected empty receipt failure');
END;`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()
	w, err = workspace.New(dir, cb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	cmdEmpty := domain.Command{
		Type:      "cookie.import",
		ProfileID: prof.ID,
		RequestID: "empty-receipt-fail-1",
		Input:     raw(map[string]any{"format": "json", "mode": "merge", "fileId": emptyID}),
	}
	if _, err := w.Execute(context.Background(), cmdEmpty, human); code(err) != "storage_error" {
		t.Fatalf("expected storage_error for non-mutating empty merge receipt failure, got %v", err)
	}
}

type blockingStopRunBrowser struct {
	*runRecoveryBrowser
	stopEntered chan struct{}
	stopRelease chan struct{}
	blockStop   atomic.Bool
	failStops   atomic.Bool
}

func (b *blockingStopRunBrowser) Stop(ctx context.Context, sid string) ([]domain.RuntimeArtifact, error) {
	if b.blockStop.Swap(false) {
		close(b.stopEntered)
		<-b.stopRelease
		return nil, errors.New("injected stop failure during pause")
	}
	if b.failStops.Load() {
		return nil, errors.New("injected persistent stop failure")
	}
	return b.runRecoveryBrowser.Stop(ctx, sid)
}

func TestRunConcurrentPauseDuringMismatchCleanupTracksSessionAndCleanup(t *testing.T) {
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
	scheme, host, port, _ := startForwardTestProxy(t, echoU.Host)

	rb := &blockingStopRunBrowser{
		runRecoveryBrowser: &runRecoveryBrowser{
			fakeBrowser:    newFake(),
			pauseCapture:   true,
			captureEntered: make(chan struct{}),
			captureRelease: make(chan struct{}),
		},
		stopEntered: make(chan struct{}),
		stopRelease: make(chan struct{}),
	}
	w, err := workspace.New(t.TempDir(), rb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"echoUrl": echo.URL, "echoTimezoneField": "timezone"})}, human)
	px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "race-px", Input: raw(map[string]any{"name": "Race Proxy", "scheme": scheme, "host": host, "port": port})}, human).Data.Proxy
	prof := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Race Profile", "proxyId": px.ID, "matchProxyTimezone": true, "matchProxyLocale": true})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "race-task", Input: raw(map[string]any{"name": "Race Task", "config": taskConfig(prof.ID)})}, human).Data.Task

	started := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "race-start"}, human).Data.Run
	select {
	case <-rb.captureEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("capture did not start")
	}
	run(t, w, domain.Command{Type: "run.pause", RunID: started.ID, RequestID: "race-pause-1"}, human)
	close(rb.captureRelease)
	paused := waitRun(t, w, started.ID, "paused")
	if paused.SessionID != "" {
		run(t, w, domain.Command{Type: "session.stop", SessionID: paused.SessionID}, human)
	}

	// Rotate to DE, block inside mismatch Stop, issue run.pause concurrently, then fail Stop (and any cleanup retry).
	step.Store(1)
	rb.blockStop.Store(true)
	rb.failStops.Store(true)
	defer rb.failStops.Store(false)
	run(t, w, domain.Command{Type: "run.resume", RunID: started.ID, RequestID: "race-resume", Input: raw(map[string]any{"expectedEpoch": paused.Epoch})}, human)
	select {
	case <-rb.stopEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("mismatch stop did not start")
	}
	pauseErr := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "run.pause", RunID: started.ID, RequestID: "race-pause-2"}, human)
		pauseErr <- e
	}()
	// Give pause a moment to advance the epoch while Stop is blocked.
	time.Sleep(100 * time.Millisecond)
	close(rb.stopRelease)
	if e := <-pauseErr; e != nil {
		t.Fatal(e)
	}
	final := waitRun(t, w, started.ID, "paused")
	if !final.CleanupPending {
		t.Fatalf("expected CleanupPending=true when mismatch Stop failed across concurrent pause, got %+v", final)
	}
	if final.SessionID == "" || final.SessionID == paused.SessionID || len(final.SessionHistory) < 2 {
		t.Fatalf("expected mismatched session tracked after concurrent pause, got sid=%q history=%v", final.SessionID, final.SessionHistory)
	}
}
