package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

type cleanupGrant struct {
	Owner      string `json:"owner"`
	Generation int    `json:"generation"`
	Hash       string `json:"hash"`
}

func (w *Workspace) retainCleanupGrant(s domain.Session) {
	if s.Control != "agent" || s.Owner == nil {
		return
	}
	var prior cleanupGrant
	if ok, _ := w.store.Get("cleanup-grant", s.ID, &prior); ok {
		return
	}
	var current domain.Session
	_, h, err := w.store.Session(s.ID, &current)
	if err == nil && h != "" {
		w.store.Set("cleanup-grant", s.ID, cleanupGrant{Owner: *s.Owner, Generation: s.Generation, Hash: h}, nil)
	}
}
func (w *Workspace) stopGrantLocked(s domain.Session, p domain.Principal, lease *domain.Lease) error {
	if p.Kind == "run-cleanup" {
		if s.CredentialID != p.CredentialID || !runMayStopSession(s, strings.TrimPrefix(p.ID, "run:")) {
			return fail("control_busy", "Session control changed; cleanup requires current human control.", 409)
		}
		return nil
	}
	if p.Kind == "human" || !reserved(s) {
		return nil
	}
	if s.CredentialID != p.CredentialID {
		return fail("stale_lease", "This cleanup lease belongs to another credential. Ask a person to recover the session.", 403)
	}
	if !s.CleanupPending {
		_, err := w.grantLocked(s.ID, p, lease)
		return err
	}
	if lease == nil {
		return fail("lease_required", "Provide the original control lease to retry cleanup, or ask a person to stop the session.", 403)
	}
	var g cleanupGrant
	ok, err := w.store.Get("cleanup-grant", s.ID, &g)
	if err != nil {
		return err
	}
	if !ok || lease.SessionID != s.ID || lease.Owner != p.ID || g.Owner != p.ID || lease.Generation != g.Generation || !equalHash(g.Hash, hash([]byte(lease.Token))) {
		return fail("stale_lease", "This lease cannot authorize cleanup. Ask a person to retry Stop.", 409)
	}
	return nil
}
func (w *Workspace) stopCrashedSessions(ctx context.Context, sessions []domain.Session, profileID string) error {
	for _, s := range sessions {
		if s.ProfileID == profileID && s.Status == "crashed" && !confirmedClean(s) {
			if _, err := w.runtime.Stop(ctx, s.ID); err != nil {
				return fail("browser_stop_failed", "Previous browser cleanup is incomplete. Retry Stop before reopening this profile.", 502)
			}
		}
	}
	return nil
}
func commandDisplay(c domain.Command, p domain.Principal) domain.DisplayMode {
	if c.Display != "" {
		return c.Display
	}
	if c.Headless != nil {
		if *c.Headless {
			return domain.DisplayHeadless
		}
		return domain.DisplayWindow
	}
	if p.Kind == "agent" {
		return domain.DisplayHeadless
	}
	return domain.DisplayWindow
}

func commandOrigins(c domain.Command) []string {
	if c.AllowedOrigins == nil {
		return nil
	}
	return *c.AllowedOrigins
}

type sessionStartOptions struct {
	Capture             *domain.CapturePolicy
	ExpectedProfile     *domain.ExpectedProfile
	ConsoleCapture      bool
	Dialogs             domain.DialogPolicy
	OpenStartURL        bool
	DigestVersion       int
	Purpose             domain.LaunchPurpose
	PinnedLocale        string
	PinnedTimezone      string
	PinnedProxyID       string
	PinnedProxyRevision int
}

// A persistent runtime must establish the pre-launch state before the
// reservation becomes visible to startup recovery.
func (w *Workspace) reserveLaunch(id string) error {
	return w.runtime.ReserveLaunch(id)
}

func (w *Workspace) startScoped(ctx context.Context, profileID string, p domain.Principal, display domain.DisplayMode, inputMode domain.InputMode, origins []string, expectedProfileDigest string, options ...sessionStartOptions) (domain.CommandData, error) {
	return w.startReserved(ctx, profileID, p, display, inputMode, origins, expectedProfileDigest, false, options...)
}
func (w *Workspace) startReserved(ctx context.Context, profileID string, p domain.Principal, display domain.DisplayMode, inputMode domain.InputMode, origins []string, expectedProfileDigest string, reopening bool, options ...sessionStartOptions) (domain.CommandData, error) {
	var startOptions sessionStartOptions
	if len(options) > 0 {
		startOptions = options[0]
	}
	var data domain.CommandData
	var profile domain.Profile
	var err error
	var proxyMu *sync.Mutex
	var proxyLocked bool
	unlockProxy := func() {
		if proxyLocked && proxyMu != nil {
			proxyMu.Unlock()
			proxyLocked = false
		}
	}
	for {
		w.lifecycleMu.Lock()
		profile, err = w.profile(profileID)
		if err != nil {
			w.lifecycleMu.Unlock()
			return data, err
		}
		if startOptions.Capture != nil {
			if _, ok := w.runtime.(domain.CaptureRuntime); !ok {
				w.lifecycleMu.Unlock()
				return data, fail("capture_unavailable", "This browser runtime cannot provide response evidence.", 409)
			}
		}
		if profile.Purging {
			w.lifecycleMu.Unlock()
			return data, fail("profile_purging", "Profile is being permanently deleted.", 409)
		}
		if profile.TrashedAt != nil {
			w.lifecycleMu.Unlock()
			return data, fail("profile_trashed", "Restore this trashed profile before starting a session.", 409)
		}
		if err = w.checkProfileReview(profile, startOptions.ExpectedProfile); err != nil {
			w.lifecycleMu.Unlock()
			return data, err
		}
		if profile.ProxyID != nil && *profile.ProxyID != "" {
			w.mu.Lock()
			busyCh := w.proxyBusy[*profile.ProxyID]
			w.mu.Unlock()
			if busyCh != nil {
				w.lifecycleMu.Unlock()
				select {
				case <-busyCh:
					continue
				case <-ctx.Done():
					return data, asError(ctx.Err())
				}
			}
			proxyMu = w.proxyLock(*profile.ProxyID)
			proxyMu.Lock()
			proxyLocked = true
		}
		break
	}
	if display == "" && startOptions.Purpose == domain.LaunchMaintenance {
		display = maintenanceDisplayFor(profile.Engine)
	}
	resolvedProxyEntity, resolvedRuntimeProxy, resolvedProxySecret, err := w.resolveRuntimeProxyWithSecret(profile)
	if err == nil {
		err = validateCaptureMetadata(startOptions.Capture, origins, resolvedRuntimeProxy)
	}
	if err != nil {
		unlockProxy()
		w.lifecycleMu.Unlock()
		return data, err
	}
	if startOptions.OpenStartURL && len(origins) > 0 && profile.StartURL != "" && profile.StartURL != "about:blank" {
		origin, originErr := domain.CanonicalOrigin(profile.StartURL)
		allowed := false
		for _, value := range origins {
			candidate, e := domain.CanonicalOrigin(value)
			allowed = allowed || originErr == nil && e == nil && origin == candidate
		}
		if !allowed {
			cause := fail("scope_violation", "Choose a start URL within allowedOrigins.", 403)
			op := w.operation("", domain.Session{ProfileID: profileID}, p, "session.start", cause.Message, "failed")
			op.CompletedAt = new(now())
			err = w.store.Set("operation", op.ID, op, nil)
			unlockProxy()
			w.lifecycleMu.Unlock()
			if err != nil {
				return data, err
			}
			w.publishOperation(op)
			return data, cause
		}
	}
	if expectedProfileDigest != "" {
		digest, e := w.profileExecutionDigestWithSnapshot(profile, startOptions.DigestVersion, resolvedProxyEntity, &resolvedProxySecret)
		if e != nil {
			unlockProxy()
			w.lifecycleMu.Unlock()
			return data, e
		}
		if digest != expectedProfileDigest {
			unlockProxy()
			w.lifecycleMu.Unlock()
			return data, fail("profile_changed", "Profile identity or connection changed after this Run was queued. Repeat with the reviewed profile.", 409)
		}
	}
	if !reopening {
		err = w.inactive(profileID)
	} else {
		var existing []domain.Session
		existing, err = w.sessions()
		for _, s := range existing {
			if s.ProfileID == profileID && reserved(s) {
				err = fail("profile_busy", "Stop this profile before opening another session.", 409)
				break
			}
		}
	}
	if err != nil {
		if startOptions.Purpose == domain.LaunchMaintenance && hasErrorCode(err, "profile_busy") {
			err = fail("profile_running", "Stop this profile's active session before performing maintenance.", 409)
		}
		unlockProxy()
		w.lifecycleMu.Unlock()
		return data, err
	}
	settings, err := w.settings()
	if err != nil {
		unlockProxy()
		w.lifecycleMu.Unlock()
		return data, err
	}
	sessions, err := w.sessionsForAdmission(settings)
	if err != nil {
		unlockProxy()
		w.lifecycleMu.Unlock()
		return data, err
	}
	var launchRoute *domain.Route
	var matchedTimezone, matchedLocale string
	proxyUnchanged := reopening && ((startOptions.PinnedProxyID == "" && resolvedProxyEntity == nil) || (startOptions.PinnedProxyID != "" && resolvedProxyEntity != nil && resolvedProxyEntity.ID == startOptions.PinnedProxyID && resolvedProxyEntity.Revision == startOptions.PinnedProxyRevision))
	pinTimezone := proxyUnchanged && startOptions.PinnedTimezone != ""
	pinLocale := proxyUnchanged && startOptions.PinnedLocale != ""
	if pinTimezone {
		matchedTimezone = startOptions.PinnedTimezone
	}
	if pinLocale {
		matchedLocale = startOptions.PinnedLocale
	}
	wantsRegionMatch := (profile.MatchProxyTimezone && !pinTimezone) || (profile.MatchProxyLocale && !pinLocale)
	if (profile.StrictProxy || profile.ExpectedProxyIP != "" || wantsRegionMatch) && startOptions.Purpose != domain.LaunchMaintenance {
		if resolvedProxyEntity == nil {
			unlockProxy()
			w.lifecycleMu.Unlock()
			if profile.StrictProxy {
				return data, fail("strict_check_failed", "Strict proxy mode requires an assigned proxy.", 409)
			}
			if profile.ExpectedProxyIP != "" {
				return data, fail("proxy_ip_check_failed", "An expected exit IP requires an assigned proxy.", 409)
			}
			return data, fail("proxy_match_failed", "Matching proxy timezone or locale requires an assigned proxy.", 409)
		}
		var expectedCountry string
		if profile.StrictProxy {
			acc := resolvedProxyEntity.AcceptedProxyCountry
			if acc == nil || acc.Revision != resolvedProxyEntity.Revision || !isValidISO2Country(acc.Country) {
				unlockProxy()
				w.lifecycleMu.Unlock()
				return data, fail("strict_check_failed", "Accept the observed proxy exit country on the current revision before starting in strict mode.", 409)
			}
			expectedCountry = acc.Country
		}
		snapProxyID := resolvedProxyEntity.ID
		snapRev := resolvedProxyEntity.Revision
		snapEP := resolvedProxyEntity.ProxyEndpoint
		snapPS := resolvedProxySecret

		releaseProfile := w.reserveProfile(profileID)
		unlockProxy()
		w.lifecycleMu.Unlock()

		doneBusy, busyErr := w.acquireProxyBusy(ctx, snapProxyID)
		if busyErr != nil {
			releaseProfile()
			return data, busyErr
		}
		check := w.performProxyCheck(ctx, snapRev, snapEP, snapPS, settings)

		w.lifecycleMu.Lock()
		proxyMu = w.proxyLock(snapProxyID)
		proxyMu.Lock()
		proxyLocked = true
		if err := ctx.Err(); err != nil {
			doneBusy()
			releaseProfile()
			unlockProxy()
			w.lifecycleMu.Unlock()
			return data, asError(err)
		}
		curProxy, curSec, readErr := w.readProxySecret(snapProxyID)
		_, curSettings, commitErr := w.commitProxyCheckLocked(snapProxyID, settings, check)
		if commitErr == nil {
			// The observation remains visible even when a mismatch prevents
			// session creation, so there might be no session event to refresh it.
			w.events.Publish("state", map[string]any{"command": "proxy.check"})
		}
		doneBusy()
		releaseProfile()

		curProfile, profErr := w.profile(profileID)
		if commitErr != nil || readErr != nil || profErr != nil || !sameProxyPolicy(profile, curProfile, curProxy, snapRev, expectedCountry) {
			unlockProxy()
			w.lifecycleMu.Unlock()
			if profile.ExpectedProxyIP != "" {
				return data, fail("proxy_ip_check_failed", "Could not confirm the current proxy and exit IP check. Review the connection and check it again.", 409)
			}
			if profile.StrictProxy {
				return data, fail("strict_check_failed", "Proxy configuration or country acceptance changed during strict launch verification.", 409)
			}
			return data, fail("proxy_match_failed", "Proxy or profile configuration changed during launch region check.", 409)
		}
		if accErr := curProfile.Engine.AcceptsProxy(curProxy.Scheme, curSec.Username != "" || curSec.Password != ""); accErr != nil {
			unlockProxy()
			w.lifecycleMu.Unlock()
			return data, asCodedWorkspaceError(accErr, "proxy_unsupported", 400)
		}
		settings = curSettings
		sessions, err = w.sessionsForAdmission(settings)
		if err != nil {
			unlockProxy()
			w.lifecycleMu.Unlock()
			return data, err
		}
		profile = curProfile
		resolvedProxyEntity = &curProxy
		resolvedProxySecret = curSec
		resolvedRuntimeProxy = runtimeProxyFrom(curProxy, curSec)
		if check.Error != "" {
			unlockProxy()
			w.lifecycleMu.Unlock()
			if profile.ExpectedProxyIP != "" {
				return data, fail("proxy_ip_check_failed", "Could not verify the expected proxy IP. "+check.Error, 409)
			}
			if profile.StrictProxy {
				return data, fail("strict_check_failed", "Strict proxy check failed: "+check.Error, 409)
			}
			return data, fail("proxy_match_failed", "Proxy region check failed: "+check.Error, 409)
		}
		if !reopening {
			if err = w.inactive(profileID); err != nil {
				unlockProxy()
				w.lifecycleMu.Unlock()
				return data, err
			}
		}
		if profile.StrictProxy && (check.Country == "" || check.Country != expectedCountry) {
			unlockProxy()
			w.lifecycleMu.Unlock()
			return data, fail("strict_check_failed", "Strict proxy country mismatch: expected "+expectedCountry+", got "+check.Country+".", 409)
		}
		if profile.ExpectedProxyIP != "" && check.ExitIP != profile.ExpectedProxyIP {
			unlockProxy()
			w.lifecycleMu.Unlock()
			problem := fail("proxy_ip_mismatch", "Exit IP mismatch. Review the assignment in Proxies before starting again.", 409)
			problem.Details = &domain.ValidationDetails{ProxyIPMismatch: &domain.ProxyIPMismatch{
				Expected: profile.ExpectedProxyIP, Observed: check.ExitIP, CheckedAt: check.CheckedAt,
			}}
			return data, problem
		}
		launchRoute = &domain.Route{
			ProxyID:   snapProxyID,
			Revision:  snapRev,
			ExitIP:    check.ExitIP,
			Country:   check.Country,
			Timezone:  check.Timezone,
			CheckedAt: check.CheckedAt,
			Stale:     false,
		}
		if profile.MatchProxyTimezone && !pinTimezone {
			if check.Timezone != "" {
				canon, tzErr := domain.CanonicalTimezone(check.Timezone)
				if tzErr != nil {
					unlockProxy()
					w.lifecycleMu.Unlock()
					return data, fail("proxy_match_failed", "Proxy check returned an invalid timezone.", 409)
				}
				matchedTimezone = canon
			} else if sug := suggestIdentityForCheck(check.Country, ""); sug != nil && len(sug.Timezones) > 0 {
				matchedTimezone = sug.Timezones[0]
			} else {
				unlockProxy()
				w.lifecycleMu.Unlock()
				return data, fail("proxy_match_failed", "Could not resolve an IANA timezone from the proxy exit check.", 409)
			}
		}
		if profile.MatchProxyLocale && !pinLocale {
			if sug := suggestIdentityForCheck(check.Country, ""); sug != nil && sug.Locale != "" {
				matchedLocale = sug.Locale
			} else {
				unlockProxy()
				w.lifecycleMu.Unlock()
				return data, fail("proxy_match_failed", "Could not resolve a locale from the proxy exit country.", 409)
			}
		}
	}
	token := make([]byte, 32)
	rand.Read(token)
	leaseToken := base64.RawURLEncoding.EncodeToString(token)
	session := domain.Session{CredentialID: p.CredentialID, ID: newID(), ProfileID: profileID, Engine: profile.Engine, Status: "starting", Control: p.Kind, Owner: new(p.ID), Generation: 1, Pages: []domain.PageInfo{}, StartedAt: now(), Metrics: defaultMetrics()}
	if startOptions.Purpose != "" {
		session.Purpose = startOptions.Purpose
	}
	if startOptions.Purpose == domain.LaunchMaintenance {
		session.Control = "maintenance"
		session.Owner = nil
		session.CredentialID = ""
	}
	if resolvedRuntimeProxy != nil {
		session.ProxyID = resolvedRuntimeProxy.ID
		session.ProxyRevision = resolvedRuntimeProxy.Revision
	}
	if launchRoute != nil {
		session.Route = launchRoute
	}
	if startOptions.Purpose != domain.LaunchMaintenance {
		session.EffectiveLocale = profile.Locale
		if matchedLocale != "" {
			session.EffectiveLocale = matchedLocale
		}
		session.EffectiveTimezone = profile.Timezone
		if matchedTimezone != "" {
			session.EffectiveTimezone = matchedTimezone
		}
	}
	session.ConsoleCapture = startOptions.ConsoleCapture
	session.InputMode = inputMode
	session.Dialogs = domain.DialogAuto
	if startOptions.Dialogs != "" {
		session.Dialogs = startOptions.Dialogs
	}
	session.AllowedOrigins = origins
	session.Capture = startOptions.Capture
	session.Display = display
	session.Identity = domain.IdentityCoverage{Coverage: "complete", Gaps: []domain.IdentityGap{}}
	lease := &domain.Lease{SessionID: session.ID, Owner: p.ID, Generation: 1, Token: leaseToken}
	h := ""
	if startOptions.Purpose != domain.LaunchMaintenance && p.Kind == "agent" {
		h = hash([]byte(leaseToken))
	}
	if err = w.reserveLaunch(session.ID); err != nil {
		unlockProxy()
		w.lifecycleMu.Unlock()
		return data, asError(err)
	}
	if err = w.saveSession(session, &h); err != nil {
		unlockProxy()
		w.lifecycleMu.Unlock()
		if strings.Contains(err.Error(), "UNIQUE") {
			if startOptions.Purpose == domain.LaunchMaintenance {
				return data, fail("profile_running", "Stop this profile's active session before performing maintenance.", 409)
			}
			return data, fail("profile_busy", "Stop this profile before opening another session.", 409)
		}
		return data, err
	}
	data.Session = &session
	if startOptions.Purpose != domain.LaunchMaintenance {
		data.Lease = lease
	}
	unlockProxy()
	w.lifecycleMu.Unlock()
	m := w.lock(session.ID)
	m.Lock()
	defer m.Unlock()
	if !profile.Engine.SupportsDisplay(display) {
		cause := fail("display_unsupported", "Choose a display mode supported by this engine.", 400)
		op := w.operation("", session, p, "session.start", "Display mode is unsupported", "failed")
		op.CompletedAt = new(now())
		if err = w.store.Set("operation", op.ID, op, nil); err != nil {
			return data, w.launchFailure(ctx, session.ID, false, err)
		}
		w.publishOperation(op)
		return data, w.launchFailure(ctx, session.ID, false, cause)
	}
	for _, previous := range sessions {
		if previous.ProfileID == profileID && previous.Status == "crashed" && !confirmedClean(previous) {
			if _, e := w.runtime.Stop(ctx, previous.ID); e != nil {
				return data, w.launchFailure(ctx, session.ID, false, fail("browser_stop_failed", "Previous browser cleanup is incomplete. Retry Stop before reopening this profile.", 502))
			}
			previous.CleanupPending = false
			previous.StoppedAt = new(now())
			w.saveSession(previous, new(""))
		}
	}
	// Launch validates the selected engine. Discovering optional engines must
	// never delay or reject a native session.
	diagSecrets := []string{leaseToken}
	if resolvedRuntimeProxy != nil {
		diagSecrets = append(diagSecrets, resolvedRuntimeProxy.Username, resolvedRuntimeProxy.Password)
	}
	launchProfile := profile
	if matchedTimezone != "" {
		launchProfile.Timezone = matchedTimezone
	}
	if matchedLocale != "" {
		launchProfile.Locale = matchedLocale
	}
	sessionID := session.ID
	if (len(origins) > 0 || startOptions.Purpose == domain.LaunchMaintenance) && !startOptions.OpenStartURL {
		launchProfile.StartURL = "about:blank"
	}
	var geoCopy *domain.GeolocationPolicy
	if profile.Geolocation != nil {
		g := *profile.Geolocation
		geoCopy = &g
	}
	var startupScopeViolated bool
	info, e := w.runtime.Launch(ctx, domain.RuntimeLaunch{ConsoleCapture: session.ConsoleCapture, DiagnosticSecrets: diagSecrets, DownloadMaxBytes: settings.DownloadMaxBytes, RegisterDownload: func(d domain.Download, a domain.RuntimeArtifact) error {
		return w.registerDownload(sessionID, profileID, d, a)
	}, OnScopeViolation: func(diagnostic domain.ScopeDiagnostic) error {
		startupScopeViolated = true
		return w.startupScopeAttention(sessionID, diagnostic)
	}, Controller: p.Kind, Run: p.Kind == "agent" && p.CredentialID == p.ID && strings.HasPrefix(p.ID, "run:"), Purpose: startOptions.Purpose, Geolocation: geoCopy, Dialogs: session.Dialogs, OnDialog: func(d domain.Dialog) error { return w.dialogAttention(sessionID, d) }, OnDialogError: func() error { return w.dialogFailure(sessionID) }, OnDialogClosed: func(closed string, next *domain.Dialog) error { return w.dialogClosed(sessionID, closed, next) }, OnDialogEvent: func(e domain.DialogEvent) error { return w.recordDialogEvidence(sessionID, e.At, nil, &e) }, AllowedOrigins: origins, Capture: session.Capture, SessionID: sessionID, Profile: launchProfile, Proxy: resolvedRuntimeProxy, DataDir: filepath.Join(w.dataDir, "profiles", profileID), Display: display, ArtifactDir: filepath.Join(w.dataDir, "artifacts"), UploadDir: filepath.Join(w.dataDir, "uploads")})
	if e != nil {
		if info.Identity.Coverage != "" || info.Version != "" {
			if _, err = w.updateSession(session.ID, nil, func(s *domain.Session) {
				s.EngineVersion = info.Version
				s.EngineFamily = info.EngineFamily
				s.Qualification = info.Qualification
				s.KeychainMode = info.KeychainMode
				if info.Identity.Coverage != "" {
					s.Identity = info.Identity
				}
				s.Geometry = info.Geometry
			}); err != nil {
				return data, w.launchFailure(ctx, session.ID, true, err)
			}
		}
		return data, w.launchFailure(ctx, session.ID, true, e)
	}
	updated, err := w.updateSession(session.ID, nil, func(s *domain.Session) {
		s.Status = "running"
		// A later check of the same proxy can replace the live Route on every
		// connected session. Keep this profile's own preflight with its session.
		if !profile.Disposable && launchRoute != nil && launchRoute.ExitIP != "" {
			s.LaunchExit = &domain.LaunchExit{
				ExitIP: launchRoute.ExitIP, Country: launchRoute.Country, CheckedAt: launchRoute.CheckedAt,
			}
		}
		s.EngineVersion = info.Version
		s.EngineFamily = info.EngineFamily
		s.Qualification = info.Qualification
		s.KeychainMode = info.KeychainMode
		s.Challenge = domain.CloneChallengeState(info.Challenge)
		s.Pages = info.Pages
		s.ActivePageID = info.ActivePageID
		if startupScopeViolated {
			// The human inspection may already have stripped URL userinfo.
			// Honor the denial based on the original browser address.
			s.Pages = []domain.PageInfo{}
			s.ActivePageID = nil
		} else {
			hideExcludedPageSnapshot(s)
		}
		s.Metrics = info.Metrics
		s.Recording = info.Recording
		if info.Identity.Coverage != "" {
			s.Identity = info.Identity
		}
		s.Geometry = info.Geometry
	})
	if err != nil {
		return data, w.launchFailure(ctx, session.ID, true, err)
	}
	session = *updated
	w.lifecycleMu.Lock()
	stored, saveErr := w.profile(profile.ID)
	if saveErr == nil {
		stored.LastUsedAt = new(now())
		saveErr = w.store.Set("profile", stored.ID, stored, nil)
	}
	w.lifecycleMu.Unlock()
	if saveErr != nil {
		return data, w.launchFailure(ctx, session.ID, true, saveErr)
	}
	w.touch(session.ID)
	data.Session = &session
	data.Lease = nil
	if p.Kind == "agent" && session.Generation == lease.Generation && session.Owner != nil && *session.Owner == p.ID {
		data.Lease = lease
	}
	return data, nil
}

// launchFailure records a failed start. Before Runtime.Launch is called no
// browser exists, so the session is clean without asking the runtime for proof.
func (w *Workspace) launchFailure(ctx context.Context, id string, launched bool, cause error) error {
	failure := asError(cause)
	w.controlMu.Lock()
	s, err := w.session(id)
	if err != nil {
		w.controlMu.Unlock()
		return err
	}
	w.retainCleanupGrant(s)
	w.controlMu.Unlock()
	var cleanupErr error
	if launched {
		_, cleanupErr = w.runtime.Stop(context.Background(), id)
	}
	_, err = w.updateSession(id, new(""), func(s *domain.Session) {
		s.LaunchFailed = true
		s.Status = "crashed"
		s.Control = "attention"
		s.Owner = nil
		s.Generation++
		s.CleanupPending = cleanupErr != nil
		s.FailureReason = new(domain.RedactText(failure.Message))
		if cleanupErr == nil {
			s.StoppedAt = new(now())
			s.AttentionReason = nil
		} else {
			s.AttentionReason = new("Launch failed and cleanup is incomplete. Retry Stop before reopening this profile.")
		}
	})
	if err != nil {
		return err
	}
	if cleanupErr == nil {
		if err = w.store.Remove("cleanup-grant", id); err != nil {
			return err
		}
	}
	return failure
}
func (w *Workspace) stop(ctx context.Context, id string) (*domain.Session, error) {
	return w.stopAuthorized(ctx, id, nil, nil, nil)
}
func (w *Workspace) stopAuthorized(ctx context.Context, id string, p *domain.Principal, lease *domain.Lease, idleCutoff *time.Time) (*domain.Session, error) {
	return w.stopWithLifetime(ctx, id, p, lease, idleCutoff, false)
}
func (w *Workspace) stopWithLifetime(ctx context.Context, id string, p *domain.Principal, lease *domain.Lease, idleCutoff *time.Time, preserveProfile bool) (*domain.Session, error) {
	w.controlMu.Lock()
	s, err := w.session(id)
	if err != nil {
		w.controlMu.Unlock()
		return nil, err
	}
	if preserveProfile && (s.Status != "running" || s.CleanupPending || s.Display != domain.DisplayHeadless || s.Owner != nil && strings.HasPrefix(*s.Owner, "run:")) {
		w.controlMu.Unlock()
		return nil, fail("reopen_unavailable", "Reopen requires an idle headless session with no Run controller or cleanup.", 409)
	}
	if idleCutoff != nil {
		w.mu.Lock()
		at, ok := w.activity[id]
		busy := w.inputs[id] != nil || w.stopping[id] != nil
		w.mu.Unlock()
		if !ok {
			at, _ = time.Parse(time.RFC3339Nano, s.StartedAt)
		}
		if s.Status != "running" || s.Control != "agent" || busy || !at.Before(*idleCutoff) {
			w.controlMu.Unlock()
			return &s, nil
		}
	}
	if p != nil {
		if s.Purpose == domain.LaunchMaintenance {
			w.controlMu.Unlock()
			return nil, fail("maintenance_session", "This session is reserved for internal maintenance.", 409)
		}
		if err = w.stopGrantLocked(s, *p, lease); err != nil {
			w.controlMu.Unlock()
			return nil, err
		}
	}
	if !reserved(s) {
		err = w.saveSession(s, nil)
		w.controlMu.Unlock()
		if err != nil {
			return nil, err
		}
		return w.sessionPointer(id)
	}
	w.mu.Lock()
	if done := w.stopping[id]; done != nil {
		w.mu.Unlock()
		w.controlMu.Unlock()
		select {
		case <-done:
			cur, e := w.sessionPointer(id)
			if e != nil {
				return nil, e
			}
			if cur != nil && cur.CleanupPending {
				return nil, fail("browser_stop_failed", "Cleanup did not complete. Retry Stop before reopening this profile.", 502)
			}
			return cur, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	done := make(chan struct{})
	w.stopping[id] = done
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.stopping, id); close(done); w.mu.Unlock() }()
	w.retainCleanupGrant(s)
	s.CleanupPending = true
	s.StoppedAt = nil
	_, err = w.revokeLocked(s, "attention", nil, "Stopping browser; waiting for cleanup.")
	w.controlMu.Unlock()
	if err != nil {
		return nil, err
	}
	m := w.lock(id)
	m.Lock()
	defer m.Unlock()
	if s.Purpose == domain.LaunchMaintenance {
		var record archiveImportCleanup
		if pending, e := w.store.Get("archive-import", s.ProfileID, &record); e != nil {
			return nil, e
		} else if pending && record.SessionID == id {
			if err := w.finishArchiveSession(ctx, record); err != nil {
				return nil, err
			}
			record.SessionID = ""
			if err := w.discardArchiveImport(record); err != nil {
				return nil, err
			}
			s.Status = "stopped"
			s.CleanupPending = false
			s.StoppedAt = new(now())
			return &s, nil
		}
	}
	artifacts, err := w.runtime.Stop(ctx, id)
	if err != nil {
		w.cleanupFailed(id)
		return nil, fail("browser_stop_failed", "Cleanup did not complete. Retry Stop before reopening this profile.", 502)
	}
	if err = w.interruptSavedDownloads(id, "session_stopped"); err != nil {
		return nil, err
	}
	for _, a := range artifacts {
		if _, e := w.runtimeArtifact(a, s.ProfileID); e != nil {
			op := w.operation("", s, domain.Principal{Kind: "human", ID: "workspace"}, "artifact.capture", "Recording could not be retained", "failed")
			op.CompletedAt = new(now())
			if err = w.store.Set("operation", op.ID, op, nil); err != nil {
				return nil, err
			}
			w.publishOperation(op)
		}
	}
	if profile, e := w.profile(s.ProfileID); !preserveProfile && e == nil && profile.Disposable {
		if err = os.RemoveAll(filepath.Join(w.dataDir, "profiles", profile.ID)); err != nil {
			w.cleanupFailed(id)
			return nil, fail("browser_stop_failed", "Cleanup did not complete. Retry Stop before reopening this profile.", 502)
		}
		if err = w.store.Remove("profile", profile.ID); err != nil {
			return nil, err
		}
	}
	stopped, err := w.updateSession(id, new(""), func(s *domain.Session) {
		s.Status = "stopped"
		s.CleanupPending = false
		s.Owner = nil
		s.StoppedAt = new(now())
		s.Recording = false
		s.AttentionReason = nil
		s.Dialog = nil
		s.AgentResumeAvailable = false
	})
	if err != nil {
		return nil, err
	}
	if err = w.store.Remove("cleanup-grant", id); err != nil {
		return nil, err
	}
	return stopped, nil
}

func (w *Workspace) reopen(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	if err := human(p); err != nil {
		return domain.CommandData{}, err
	}
	w.runMu.Lock()
	s, err := w.session(c.SessionID)
	if err != nil {
		w.runMu.Unlock()
		return domain.CommandData{}, err
	}
	runs, err := w.store.ActiveRuns()
	if err != nil {
		w.runMu.Unlock()
		return domain.CommandData{}, err
	}
	for _, run := range runs {
		if run.SessionID == s.ID && !run.Status.Terminal() {
			w.runMu.Unlock()
			return domain.CommandData{}, fail("run_controls_session", "Pause and finish this Run before reopening its browser.", 409)
		}
	}
	w.lifecycleMu.Lock()
	w.mu.Lock()
	busy := w.profileLocks[s.ProfileID]
	w.mu.Unlock()
	if busy {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return domain.CommandData{}, fail("profile_busy", "This profile is being changed. Retry when it finishes.", 409)
	}
	if !s.Engine.SupportsDisplay(c.Display) {
		w.lifecycleMu.Unlock()
		w.runMu.Unlock()
		return domain.CommandData{}, fail("display_unsupported", "Choose a display mode supported by this engine.", 400)
	}
	release := w.reserveProfile(s.ProfileID)
	w.lifecycleMu.Unlock()
	defer func() {
		if release != nil {
			release()
		}
	}()
	// Lock order is the session queue, then runMu; Stop must not hold runMu.
	w.runMu.Unlock()
	_, err = w.stopWithLifetime(ctx, s.ID, &p, nil, nil, true)
	if err != nil {
		return domain.CommandData{}, err
	}
	data, err := w.startReserved(ctx, s.ProfileID, p, c.Display, s.InputMode, s.AllowedOrigins, "", true, sessionStartOptions{
		Dialogs:             s.Dialogs,
		OpenStartURL:        true,
		PinnedLocale:        s.EffectiveLocale,
		PinnedTimezone:      s.EffectiveTimezone,
		PinnedProxyID:       s.ProxyID,
		PinnedProxyRevision: s.ProxyRevision,
	})
	if err != nil {
		release()
		release = nil
		err = w.rollbackQuickStart(s.ProfileID, err)
	}
	return data, err
}
func (w *Workspace) cleanupFailed(id string) {
	_, _ = w.updateSession(id, new(""), func(s *domain.Session) {
		s.Status = "crashed"
		s.CleanupPending = true
		s.Owner = nil
		s.Control = "attention"
		s.StoppedAt = nil
		s.AttentionReason = new("Cleanup is incomplete. Retry Stop before reopening or changing this profile.")
	})
}
func validateAction(a *domain.BrowserAction) error {
	if a == nil {
		return fail("invalid_action", "Browser action is invalid.", 400)
	}
	bad := func() error { return fail("invalid_action", "Browser action is invalid.", 400) }
	if a.Revision != nil && *a.Revision < 0 {
		return bad()
	}
	switch a.Type {
	case "navigate":
		if a.URL == "" || textLength(a.URL) > 8000 {
			return bad()
		}
		return validURL(a.URL)
	case "newPage":
		if textLength(a.URL) > 8000 {
			return bad()
		}
		if a.URL != "" {
			return validURL(a.URL)
		}
	case "click", "fill", "type", "upload", "hover", "select":
		if a.Ref == "" && a.Selector == "" {
			return fail("invalid_action", "Provide an observed reference or selector.", 400)
		}
		if !validSelector(a.Selector) || textLength(a.Ref) > 500 || textLength(a.Text) > 16000 {
			return bad()
		}
		if a.Type == "upload" && !managedFileID.MatchString(a.FileID) {
			return bad()
		}
	case "wait":
		if a.TimeoutMS == nil || *a.TimeoutMS < 1 || *a.TimeoutMS > 60000 || a.Condition == nil {
			return bad()
		}
		if err := a.Condition.Validate(); err != nil {
			return fail("invalid_action", err.Error(), 400)
		}
	case "dialog":
		if a.Policy != domain.DialogAuto && a.Policy != domain.DialogAttention {
			return bad()
		}
	case "press":
		if a.Key == "" || textLength(a.Key) > 100 {
			return bad()
		}
	case "scroll":
		if a.Y == nil || *a.Y < -50000 || *a.Y > 50000 || a.X != nil && (*a.X < -50000 || *a.X > 50000) {
			return bad()
		}
	case "back", "forward", "reload":
	case "switchPage", "closePage":
		if a.PageID == "" || textLength(a.PageID) > 200 {
			return bad()
		}
	case "pointer":
		if a.X == nil || a.Y == nil || *a.X < 0 || *a.Y < 0 || *a.X > 100000 || *a.Y > 100000 || a.Button != "" && a.Button != "left" && a.Button != "right" {
			return bad()
		}
	default:
		return fail("invalid_action", "Browser action is invalid.", 400)
	}
	return nil
}

type replayedError struct{ err error }

func (e replayedError) Error() string { return e.err.Error() }
func (e replayedError) Unwrap() error { return e.err }

type actOutcome struct {
	Data       domain.CommandData `json:"data"`
	Error      *Error             `json:"error,omitempty"`
	StatusCode int                `json:"statusCode,omitempty"`
}

func (w *Workspace) rememberBatchObservation(opID string, obs domain.Observation) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.batchObs == nil {
		w.batchObs = map[string]domain.Observation{}
	}
	if _, exists := w.batchObs[opID]; !exists {
		w.batchObsOrder = append(w.batchObsOrder, opID)
		for len(w.batchObsOrder) > 32 {
			evict := w.batchObsOrder[0]
			w.batchObsOrder = w.batchObsOrder[1:]
			delete(w.batchObs, evict)
		}
	}
	w.batchObs[opID] = obs
}

func (w *Workspace) batchObservation(opID string) (domain.Observation, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	obs, ok := w.batchObs[opID]
	return obs, ok
}

func (w *Workspace) replayAct(record requestRecord) (domain.CommandData, error) {
	data := domain.CommandData{OperationID: record.OperationID}
	if record.PrunedAt != "" {
		problem := fail("replay_expired", "The operation receipt expired under workspace retention. Inspect current state before retrying.", 409)
		problem.OperationID = record.OperationID
		return data, problem
	}
	var outcome actOutcome
	if ok, err := w.store.Get("act-outcome", record.OperationID, &outcome); err != nil {
		return data, err
	} else if ok {
		if outcome.Data.Observation == nil {
			if obs, hasObs := w.batchObservation(record.OperationID); hasObs {
				outcome.Data.Observation = &obs
			}
		}
		if outcome.Error != nil {
			outcome.Error.StatusCode = outcome.StatusCode
			return outcome.Data, replayedError{outcome.Error}
		}
		return outcome.Data, nil
	}
	op, err := get[domain.Operation](w.store, "operation", record.OperationID, "Operation receipt is unavailable.")
	if err != nil {
		return data, err
	}
	w.mu.Lock()
	attempting := w.actAttempts[op.ID]
	w.mu.Unlock()
	if op.Status == "running" && attempting {
		problem := fail("request_in_progress", "This request is still running. Use this ID to read its first outcome.", 409)
		problem.OperationID = record.OperationID
		return data, problem
	}
	problem := fail("operation_uncertain", "The original outcome is unavailable. Inspect the operation before preparing another action.", 409)
	problem.OperationID = record.OperationID
	return data, problem
}
func (w *Workspace) settleAct(op domain.Operation, data domain.CommandData, status string, cause error, replayable bool) (domain.CommandData, error) {
	liveData := w.publicData(data)
	var liveErr *Error
	if cause != nil {
		safe := *asError(cause)
		safe.OperationID = op.ID
		if data.Batch != nil {
			safe.Batch = data.Batch
		}
		liveErr = &safe
	}
	storedData := liveData
	if storedData.Observation != nil {
		if replayable {
			w.rememberBatchObservation(op.ID, *storedData.Observation)
		}
		// Never persist untrusted page text or element values inside act-outcome.
		storedData.Observation = nil
	}
	outcome := actOutcome{Data: storedData}
	if liveErr != nil {
		copyErr := *liveErr
		outcome.Error = &copyErr
		outcome.StatusCode = copyErr.StatusCode
	}
	op.Status = status
	op.CompletedAt = new(now())
	if liveErr != nil {
		op.Detail = new(liveErr.Message)
	} else {
		op.Detail = new("Input dispatch completed; this is not a website transaction confirmation.")
	}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		var current domain.Operation
		if found, err := tx.Operation(op.ID, &current); err != nil {
			return err
		} else if found {
			op.Dialog = current.Dialog
			op.DialogEvents = current.DialogEvents
		}
		if e := tx.Set("operation", op.ID, op, nil); e != nil {
			return e
		}
		if replayable {
			return tx.Set("act-outcome", op.ID, outcome, nil)
		}
		return nil
	}); err != nil {
		problem := fail("receipt_failed", "The action receipt could not be saved. Inspect before preparing another action.", 500)
		problem.OperationID = op.ID
		return data, problem
	}
	w.publishOperation(op)
	if liveErr != nil {
		return liveData, liveErr
	}
	return liveData, nil
}
func (w *Workspace) actCommand(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	return w.executeInputOp(ctx, c, p, inputOpSpec{
		kind:    "session.act",
		summary: "Browser " + c.Action.Type,
		payload: c.Action,
		actions: []domain.BrowserAction{*c.Action},
		validate: func() error {
			return validateAction(c.Action)
		},
	})
}

type requestRecord struct {
	ProposalID   string `json:"proposalId,omitempty"`
	OperationID  string `json:"operationId,omitempty"`
	SessionID    string `json:"sessionId"`
	Command      string `json:"command,omitempty"`
	CredentialID string `json:"credentialId,omitempty"`
	Client       string `json:"client,omitempty"`
	OutcomeCode  string `json:"outcomeCode,omitempty"`
	PrunedAt     string `json:"prunedAt,omitempty"`
}

func (w *Workspace) previousRequest(key, h string) (*requestRecord, error) {
	stored, result, found, err := w.store.Request(key)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	if stored != h {
		if strings.HasPrefix(h, "v2:") && !strings.HasPrefix(stored, "v2:") {
			var legacy requestRecord
			if json.Unmarshal(result, &legacy) == nil && (legacy.ProposalID != "" || (legacy.PrunedAt != "" && (legacy.Command == "" || legacy.Command == "proposal.submit" || legacy.Command == "proposal.create"))) {
				return nil, fail("replay_expired", "This legacy proposal receipt predates principal-scoped request IDs. Inspect state before retrying.", 409)
			}
		}
		return nil, fail("request_conflict", "This request ID was already used with a different command.", 409)
	}
	var record requestRecord
	if err = json.Unmarshal(result, &record); err != nil {
		return nil, err
	}
	return &record, nil
}
func (w *Workspace) operation(id string, s domain.Session, p domain.Principal, kind, summary, status string) domain.Operation {
	if id == "" {
		id = newID()
	}
	return domain.Operation{ID: id, SessionID: new(s.ID), ProfileID: new(s.ProfileID), Actor: p.ID, Type: kind, Summary: summary, Status: status, CreatedAt: now()}
}
func (w *Workspace) finishOperation(id, status, detail string) error {
	var settled domain.Operation
	if err := w.store.Transaction(func(tx *store.Tx) error {
		var op domain.Operation
		ok, err := tx.Operation(id, &op)
		if err != nil {
			return err
		}
		if !ok {
			return fail("operation_missing", "Operation receipt is unavailable.", 500)
		}
		op.Status = status
		op.Detail = &detail
		op.CompletedAt = new(now())
		settled = op
		return tx.Set("operation", id, op, nil)
	}); err != nil {
		return err
	}
	w.publishOperation(settled)
	return nil
}
