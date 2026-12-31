package workspace

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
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
	WaitMS              int
	PageLoadingOverride *domain.PageLoading
}

// A persistent runtime must establish the pre-launch state before the
// reservation becomes visible to startup recovery.
func (w *Workspace) reserveLaunch(id string) error {
	return w.runtime.ReserveLaunch(id)
}

func (w *Workspace) startScoped(ctx context.Context, profileID string, p domain.Principal, display domain.DisplayMode, inputMode domain.InputMode, origins []string, expectedProfileDigest string, options ...sessionStartOptions) (domain.CommandData, error) {
	return w.startReserved(ctx, profileID, p, display, inputMode, origins, expectedProfileDigest, false, options...)
}
func (w *Workspace) waitForCapacityBeforeCreate(ctx context.Context, waitMS int) error {
	if waitMS < 0 || waitMS > 60000 {
		return fail("validation_error", "waitMs must be an integer from 0 to 60000.", 400)
	}
	check := func() (domain.WorkspaceCapacity, error) {
		capCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		return w.Capacity(capCtx)
	}
	capacity, err := check()
	if err != nil {
		return err
	}
	if capacity.Unlimited || capacity.Available > 0 {
		return nil
	}
	if waitMS == 0 {
		return fail("capacity_exceeded", "Workspace session limit reached. Check capacity for current holders before retrying.", 409)
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(waitMS)*time.Millisecond)
	defer cancel()
	for {
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return asError(ctx.Err())
			}
			last, _ := check()
			return fail("capacity_exceeded", fmt.Sprintf("Timed out after %d ms waiting for workspace capacity (last read: %d reserved, limit %d). Check capacity before retrying.", waitMS, last.Reserved, last.Max), 409)
		case <-time.After(100 * time.Millisecond):
		}
		capacity, err = check()
		if err != nil {
			return err
		}
		if capacity.Unlimited || capacity.Available > 0 {
			return nil
		}
	}
}

func (w *Workspace) startReserved(ctx context.Context, profileID string, p domain.Principal, display domain.DisplayMode, inputMode domain.InputMode, origins []string, expectedProfileDigest string, reopening bool, options ...sessionStartOptions) (domain.CommandData, error) {
	var startOptions sessionStartOptions
	if len(options) > 0 {
		startOptions = options[0]
	}
	if startOptions.WaitMS < 0 || startOptions.WaitMS > 60000 {
		return domain.CommandData{}, fail("validation_error", "waitMs must be an integer from 0 to 60000.", 400)
	}
	if startOptions.WaitMS == 0 {
		return w.startReservedOnce(ctx, profileID, p, display, inputMode, origins, expectedProfileDigest, reopening, startOptions)
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(startOptions.WaitMS)*time.Millisecond)
	defer cancel()
	for {
		// Use parent ctx for the actual launch so waiting for a slot does not
		// shorten the browser startup deadline once admission succeeds.
		data, err := w.startReservedOnce(ctx, profileID, p, display, inputMode, origins, expectedProfileDigest, reopening, startOptions)
		if err == nil || !hasErrorCode(err, "capacity_exceeded") {
			return data, err
		}
		if waitCtx.Err() != nil {
			if ctx.Err() != nil {
				return data, asError(ctx.Err())
			}
			capCtx, capCancel := context.WithTimeout(ctx, 2*time.Second)
			capacity, capErr := w.Capacity(capCtx)
			capCancel()
			if capErr != nil {
				return data, fail("capacity_exceeded", fmt.Sprintf("Timed out after %d ms waiting for workspace capacity. Check capacity for current holders before retrying.", startOptions.WaitMS), 409)
			}
			holderSummary := ""
			if len(capacity.Holders) > 0 {
				parts := make([]string, 0, min(5, len(capacity.Holders)))
				for _, h := range capacity.Holders[:min(5, len(capacity.Holders))] {
					parts = append(parts, fmt.Sprintf("%s(%s/%s)", h.SessionID, h.Status, h.Control))
				}
				holderSummary = " Holders: " + strings.Join(parts, ", ") + "."
			}
			problem := fail("capacity_exceeded", fmt.Sprintf("Timed out after %d ms waiting for workspace capacity (last read: %d reserved, limit %d).%s Check capacity before retrying.", startOptions.WaitMS, capacity.Reserved, capacity.Max, holderSummary), 409)
			return data, problem
		}
		select {
		case <-waitCtx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type launchPlan struct {
	profile              domain.Profile
	display              domain.DisplayMode
	settings             domain.WorkspaceSettings
	sessions             []domain.Session
	resolvedProxyEntity  *domain.Proxy
	resolvedRuntimeProxy *domain.RuntimeProxy
	resolvedProxySecret  domain.ProxySecret
	launchRoute          *domain.Route
	matchedTimezone      string
	matchedLocale        string
	pinTimezone          bool
	pinLocale            bool
	needsPreflight       bool
	expectedCountry      string
	snapProxyID          string
	snapRev              int
	snapEP               domain.ProxyEndpoint
	snapPS               domain.ProxySecret
}

// planAndReserve checks the profile and session limit, then reserves the
// session under the same locks. Releasing them in between would let two starts
// share the last slot, or launch a profile that changed after its check. A plan
// that still needs a proxy check returns unreserved; preflightAndReserve
// repeats the checks when it commits.
func (w *Workspace) planAndReserve(ctx context.Context, profileID string, p domain.Principal, display domain.DisplayMode, inputMode domain.InputMode, origins []string, expectedProfileDigest string, reopening bool, startOptions sessionStartOptions, leaseToken string) (launchPlan, domain.Session, *domain.Lease, error) {
	var plan launchPlan
	var session domain.Session
	var lease *domain.Lease
	for {
		w.lifecycleMu.Lock()
		profile, err := w.profile(profileID)
		if err != nil {
			w.lifecycleMu.Unlock()
			return plan, session, lease, err
		}
		if profile.Purging {
			w.lifecycleMu.Unlock()
			return plan, session, lease, fail("profile_purging", "Profile is being permanently deleted.", 409)
		}
		if profile.TrashedAt != nil {
			w.lifecycleMu.Unlock()
			return plan, session, lease, fail("profile_trashed", "Restore this trashed profile before starting a session.", 409)
		}
		if err = w.checkProfileReview(profile, startOptions.ExpectedProfile); err != nil {
			w.lifecycleMu.Unlock()
			return plan, session, lease, err
		}
		if startOptions.PageLoadingOverride != nil && profile.StrictProxy && startOptions.PageLoadingOverride.HasDirectStatic() {
			w.lifecycleMu.Unlock()
			return plan, session, lease, fail("strict_proxy_conflict", "directStatic cannot be enabled while strictProxy is true because direct static fetches bypass the assigned proxy and reveal the host IP.", 409)
		}
		var proxyMu *sync.Mutex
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
					return plan, session, lease, asError(ctx.Err())
				}
			}
			proxyMu = w.proxyLock(*profile.ProxyID)
			proxyMu.Lock()
		}
		plan, err = w.buildLaunchPlanUnderLocks(profile, profileID, p, display, origins, expectedProfileDigest, reopening, startOptions)
		if err == nil && !plan.needsPreflight {
			session, lease, err = w.reserveSessionUnderLocks(profileID, p, inputMode, origins, startOptions, plan, leaseToken)
		}
		if proxyMu != nil {
			proxyMu.Unlock()
		}
		w.lifecycleMu.Unlock()
		return plan, session, lease, err
	}
}

func (w *Workspace) buildLaunchPlanUnderLocks(profile domain.Profile, profileID string, p domain.Principal, display domain.DisplayMode, origins []string, expectedProfileDigest string, reopening bool, startOptions sessionStartOptions) (launchPlan, error) {
	plan := launchPlan{profile: profile, display: display}
	if plan.display == "" && startOptions.Purpose == domain.LaunchMaintenance {
		plan.display = maintenanceDisplayFor(profile.Engine)
	}
	resolvedProxyEntity, resolvedRuntimeProxy, resolvedProxySecret, err := w.resolveRuntimeProxyWithSecret(profile)
	if err == nil {
		err = validateCaptureMetadata(startOptions.Capture, origins, resolvedRuntimeProxy)
	}
	if err != nil {
		return plan, err
	}
	plan.resolvedProxyEntity = resolvedProxyEntity
	plan.resolvedRuntimeProxy = resolvedRuntimeProxy
	plan.resolvedProxySecret = resolvedProxySecret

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
			if err = w.store.Set("operation", op.ID, op, nil); err != nil {
				return plan, err
			}
			w.publishOperation(op)
			return plan, cause
		}
	}
	if expectedProfileDigest != "" {
		digest, e := w.profileExecutionDigestWithSnapshot(profile, startOptions.DigestVersion, resolvedProxyEntity, &resolvedProxySecret)
		if e != nil {
			return plan, e
		}
		if digest != expectedProfileDigest {
			return plan, fail("profile_changed", "Profile identity or connection changed after this Run was queued. Repeat with the reviewed profile.", 409)
		}
	}
	if err = w.checkProfileLaunchInactive(profileID, reopening, startOptions.Purpose); err != nil {
		return plan, err
	}
	settings, err := w.settings()
	if err != nil {
		return plan, err
	}
	sessions, err := w.sessionsForAdmission(settings)
	if err != nil {
		return plan, err
	}
	plan.settings = settings
	plan.sessions = sessions

	proxyUnchanged := reopening && ((startOptions.PinnedProxyID == "" && resolvedProxyEntity == nil) || (startOptions.PinnedProxyID != "" && resolvedProxyEntity != nil && resolvedProxyEntity.ID == startOptions.PinnedProxyID && resolvedProxyEntity.Revision == startOptions.PinnedProxyRevision))
	plan.pinTimezone = proxyUnchanged && startOptions.PinnedTimezone != ""
	plan.pinLocale = proxyUnchanged && startOptions.PinnedLocale != ""
	if plan.pinTimezone {
		plan.matchedTimezone = startOptions.PinnedTimezone
	}
	if plan.pinLocale {
		plan.matchedLocale = startOptions.PinnedLocale
	}
	if profile.ProxyPolicy == "required" && startOptions.Purpose != domain.LaunchMaintenance && resolvedProxyEntity == nil {
		return plan, fail("proxy_required", "This profile requires an assigned proxy (proxyPolicy=required) and fails closed without one.", 409)
	}
	wantsRegionMatch := (profile.MatchProxyTimezone && !plan.pinTimezone) || (profile.MatchProxyLocale && !plan.pinLocale)
	if (profile.StrictProxy || profile.ExpectedProxyIP != "" || wantsRegionMatch) && startOptions.Purpose != domain.LaunchMaintenance {
		if resolvedProxyEntity == nil {
			if profile.StrictProxy {
				return plan, fail("strict_check_failed", "Strict proxy mode requires an assigned proxy.", 409)
			}
			if profile.ExpectedProxyIP != "" {
				return plan, fail("proxy_ip_check_failed", "An expected exit IP requires an assigned proxy.", 409)
			}
			return plan, fail("proxy_match_failed", "Matching proxy timezone or locale requires an assigned proxy.", 409)
		}
		if profile.StrictProxy {
			acc := resolvedProxyEntity.AcceptedProxyCountry
			if acc == nil || acc.Revision != resolvedProxyEntity.Revision || !isValidISO2Country(acc.Country) {
				return plan, fail("strict_check_failed", "Accept the observed proxy exit country on the current revision before starting in strict mode.", 409)
			}
			plan.expectedCountry = acc.Country
		}
		plan.needsPreflight = true
		plan.snapProxyID = resolvedProxyEntity.ID
		plan.snapRev = resolvedProxyEntity.Revision
		plan.snapEP = resolvedProxyEntity.ProxyEndpoint
		plan.snapPS = resolvedProxySecret
	}
	return plan, nil
}

func (w *Workspace) checkProfileLaunchInactive(profileID string, reopening bool, purpose domain.LaunchPurpose) error {
	var err error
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
	if err != nil && purpose == domain.LaunchMaintenance && hasErrorCode(err, "profile_busy") {
		return fail("profile_running", "Stop this profile's active session before performing maintenance.", 409)
	}
	return err
}

func (w *Workspace) preflightAndReserve(ctx context.Context, profileID string, p domain.Principal, inputMode domain.InputMode, origins []string, reopening bool, startOptions sessionStartOptions, plan launchPlan, leaseToken string) (launchPlan, domain.Session, *domain.Lease, error) {
	w.lifecycleMu.Lock()
	releaseProfile := w.reserveProfile(profileID)
	w.lifecycleMu.Unlock()
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			releaseProfile()
		}
	}
	defer releaseOnce()

	doneBusy, busyErr := w.acquireProxyBusy(ctx, plan.snapProxyID)
	if busyErr != nil {
		return plan, domain.Session{}, nil, busyErr
	}
	check := w.performProxyCheck(ctx, plan.snapRev, plan.snapEP, plan.snapPS, plan.settings)
	return w.commitPreflightAndReserveLocked(ctx, profileID, p, inputMode, origins, reopening, startOptions, plan, leaseToken, check, doneBusy, releaseOnce)
}

func (w *Workspace) commitPreflightAndReserveLocked(ctx context.Context, profileID string, p domain.Principal, inputMode domain.InputMode, origins []string, reopening bool, startOptions sessionStartOptions, plan launchPlan, leaseToken string, check domain.ProxyCheck, doneBusy, releaseProfile func()) (launchPlan, domain.Session, *domain.Lease, error) {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	proxyMu := w.proxyLock(plan.snapProxyID)
	proxyMu.Lock()
	defer proxyMu.Unlock()

	if err := ctx.Err(); err != nil {
		doneBusy()
		return plan, domain.Session{}, nil, asError(err)
	}
	curProxy, curSec, readErr := w.readProxySecret(plan.snapProxyID)
	_, curSettings, commitErr := w.commitProxyCheckLocked(plan.snapProxyID, plan.settings, check)
	if commitErr == nil {
		// The observation remains visible even when a mismatch prevents
		// session creation, so there might be no session event to refresh it.
		w.events.Publish("state", map[string]any{"command": "proxy.check"})
	}
	doneBusy()
	releaseProfile()

	curProfile, profErr := w.profile(profileID)
	if commitErr != nil || readErr != nil || profErr != nil || !sameProxyPolicy(plan.profile, curProfile, curProxy, plan.snapRev, plan.expectedCountry) {
		if plan.profile.ExpectedProxyIP != "" {
			return plan, domain.Session{}, nil, fail("proxy_ip_check_failed", "Could not confirm the current proxy and exit IP check. Review the connection and check it again.", 409)
		}
		if plan.profile.StrictProxy {
			return plan, domain.Session{}, nil, fail("strict_check_failed", "Proxy configuration or country acceptance changed during strict launch verification.", 409)
		}
		return plan, domain.Session{}, nil, fail("proxy_match_failed", "Proxy or profile configuration changed during launch region check.", 409)
	}
	if accErr := curProfile.Engine.AcceptsProxy(curProxy.Scheme, curSec.Username != "" || curSec.Password != ""); accErr != nil {
		return plan, domain.Session{}, nil, asCodedWorkspaceError(accErr, "proxy_unsupported", 400)
	}
	if startOptions.PageLoadingOverride != nil && curProfile.StrictProxy && startOptions.PageLoadingOverride.HasDirectStatic() {
		return plan, domain.Session{}, nil, fail("strict_proxy_conflict", "directStatic cannot be enabled while strictProxy is true because direct static fetches bypass the assigned proxy and reveal the host IP.", 409)
	}
	sessions, err := w.sessionsForAdmission(curSettings)
	if err != nil {
		return plan, domain.Session{}, nil, err
	}
	plan.settings = curSettings
	plan.sessions = sessions
	plan.profile = curProfile
	plan.resolvedProxyEntity = &curProxy
	plan.resolvedProxySecret = curSec
	plan.resolvedRuntimeProxy = runtimeProxyFrom(curProxy, curSec)

	if check.Error != "" {
		if plan.profile.ExpectedProxyIP != "" {
			return plan, domain.Session{}, nil, fail("proxy_ip_check_failed", "Could not verify the expected proxy IP. "+check.Error, 409)
		}
		if plan.profile.StrictProxy {
			return plan, domain.Session{}, nil, fail("strict_check_failed", "Strict proxy check failed: "+check.Error, 409)
		}
		return plan, domain.Session{}, nil, fail("proxy_match_failed", "Proxy region check failed: "+check.Error, 409)
	}
	if !reopening {
		if err = w.inactive(profileID); err != nil {
			return plan, domain.Session{}, nil, err
		}
	}
	if plan.profile.StrictProxy && (check.Country == "" || check.Country != plan.expectedCountry) {
		return plan, domain.Session{}, nil, fail("strict_check_failed", "Strict proxy country mismatch: expected "+plan.expectedCountry+", got "+check.Country+".", 409)
	}
	if plan.profile.ExpectedProxyIP != "" && check.ExitIP != plan.profile.ExpectedProxyIP {
		problem := fail("proxy_ip_mismatch", "Exit IP mismatch. Review the assignment in Proxies before starting again.", 409)
		problem.Details = &domain.ValidationDetails{ProxyIPMismatch: &domain.ProxyIPMismatch{
			Expected: plan.profile.ExpectedProxyIP, Observed: check.ExitIP, CheckedAt: check.CheckedAt,
		}}
		return plan, domain.Session{}, nil, problem
	}
	plan.launchRoute = &domain.Route{
		ProxyID:   plan.snapProxyID,
		Revision:  plan.snapRev,
		ExitIP:    check.ExitIP,
		Country:   check.Country,
		Timezone:  check.Timezone,
		CheckedAt: check.CheckedAt,
		Stale:     false,
	}
	if plan.profile.MatchProxyTimezone && !plan.pinTimezone {
		if check.Timezone != "" {
			canon, tzErr := domain.CanonicalTimezone(check.Timezone)
			if tzErr != nil {
				return plan, domain.Session{}, nil, fail("proxy_match_failed", "Proxy check returned an invalid timezone.", 409)
			}
			plan.matchedTimezone = canon
		} else if sug := suggestIdentityForCheck(check.Country, ""); sug != nil && len(sug.Timezones) > 0 {
			plan.matchedTimezone = sug.Timezones[0]
		} else {
			return plan, domain.Session{}, nil, fail("proxy_match_failed", "Could not resolve an IANA timezone from the proxy exit check.", 409)
		}
	}
	if plan.profile.MatchProxyLocale && !plan.pinLocale {
		if sug := suggestIdentityForCheck(check.Country, ""); sug != nil && sug.Locale != "" {
			plan.matchedLocale = sug.Locale
		} else {
			return plan, domain.Session{}, nil, fail("proxy_match_failed", "Could not resolve a locale from the proxy exit country.", 409)
		}
	}
	session, lease, err := w.reserveSessionUnderLocks(profileID, p, inputMode, origins, startOptions, plan, leaseToken)
	return plan, session, lease, err
}

func (w *Workspace) reserveSessionUnderLocks(profileID string, p domain.Principal, inputMode domain.InputMode, origins []string, startOptions sessionStartOptions, plan launchPlan, leaseToken string) (domain.Session, *domain.Lease, error) {

	session := domain.Session{
		CredentialID: p.CredentialID,
		ID:           newID(),
		ProfileID:    profileID,
		Engine:       plan.profile.Engine,
		Status:       "starting",
		Control:      p.Kind,
		Owner:        new(p.ID),
		Generation:   1,
		Pages:        []domain.PageInfo{},
		StartedAt:    now(),
		Metrics:      defaultMetrics(),
	}
	if startOptions.Purpose != "" {
		session.Purpose = startOptions.Purpose
	}
	if startOptions.Purpose == domain.LaunchMaintenance {
		session.Control = "maintenance"
		session.Owner = nil
		session.CredentialID = ""
	}
	if plan.resolvedRuntimeProxy != nil {
		session.ProxyID = plan.resolvedRuntimeProxy.ID
		session.ProxyRevision = plan.resolvedRuntimeProxy.Revision
		session.ProxyEnforced = true
	}
	if plan.profile.ProxyPolicy == "required" {
		session.ProxyPolicy = "required"
	}
	if plan.launchRoute != nil {
		session.Route = plan.launchRoute
	}
	if startOptions.Purpose != domain.LaunchMaintenance {
		session.EffectiveLocale = plan.profile.Locale
		if plan.matchedLocale != "" {
			session.EffectiveLocale = plan.matchedLocale
		}
		session.EffectiveTimezone = plan.profile.Timezone
		if plan.matchedTimezone != "" {
			session.EffectiveTimezone = plan.matchedTimezone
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
	session.Display = plan.display
	session.Identity = domain.IdentityCoverage{Coverage: "complete", Gaps: []domain.IdentityGap{}}

	lease := &domain.Lease{SessionID: session.ID, Owner: p.ID, Generation: 1, Token: leaseToken}
	h := ""
	if startOptions.Purpose != domain.LaunchMaintenance && p.Kind == "agent" {
		h = hash([]byte(leaseToken))
	}
	if err := w.reserveLaunch(session.ID); err != nil {
		return session, nil, asError(err)
	}
	if err := w.saveSession(session, &h); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			if startOptions.Purpose == domain.LaunchMaintenance {
				return session, nil, fail("profile_running", "Stop this profile's active session before performing maintenance.", 409)
			}
			return session, nil, fail("profile_busy", "Stop this profile before opening another session.", 409)
		}
		return session, nil, err
	}
	return session, lease, nil
}

func (w *Workspace) executeRuntimeLaunch(ctx context.Context, p domain.Principal, startOptions sessionStartOptions, origins []string, plan launchPlan, session domain.Session, lease *domain.Lease, leaseToken string) (domain.CommandData, error) {
	data := domain.CommandData{Session: &session}
	if startOptions.Purpose != domain.LaunchMaintenance {
		data.Lease = lease
	}
	m := w.lock(session.ID)
	m.Lock()
	defer m.Unlock()

	profile := plan.profile
	if !profile.Engine.SupportsDisplay(plan.display) {
		cause := fail("display_unsupported", "Choose a display mode supported by this engine.", 400)
		op := w.operation("", session, p, "session.start", "Display mode is unsupported", "failed")
		op.CompletedAt = new(now())
		if err := w.store.Set("operation", op.ID, op, nil); err != nil {
			return data, w.launchFailure(ctx, session.ID, false, err)
		}
		w.publishOperation(op)
		return data, w.launchFailure(ctx, session.ID, false, cause)
	}
	for _, previous := range plan.sessions {
		if previous.ProfileID == profile.ID && previous.Status == "crashed" && !confirmedClean(previous) {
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
	if plan.resolvedRuntimeProxy != nil {
		diagSecrets = append(diagSecrets, plan.resolvedRuntimeProxy.Username, plan.resolvedRuntimeProxy.Password)
	}
	launchProfile := profile
	if startOptions.PageLoadingOverride != nil {
		launchProfile.PageLoading = startOptions.PageLoadingOverride
	}
	if plan.matchedTimezone != "" {
		launchProfile.Timezone = plan.matchedTimezone
	}
	if plan.matchedLocale != "" {
		launchProfile.Locale = plan.matchedLocale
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
	verifiedExitIP := ""
	if profile.ExpectedProxyIP != "" && plan.launchRoute != nil && plan.launchRoute.ExitIP == profile.ExpectedProxyIP {
		verifiedExitIP = plan.launchRoute.ExitIP
	}
	extDirs, extWARWarnings, extErr := resolveVerifiedExtensionDirs(w.dataDir, profile.ExtensionPins)
	if extErr != nil {
		return data, w.launchFailure(ctx, session.ID, false, extErr)
	}
	var deviceSerial string
	if profile.Engine == domain.EngineAndroidDevice {
		if profile.DeviceID == "" {
			return data, w.launchFailure(ctx, session.ID, false, fail("device_required", "Bind a physical Android device to this profile before launching android-device.", 409))
		}
		var devErr error
		deviceSerial, devErr = w.resolveBoundDeviceSerial(profile.DeviceID, profile.ID)
		if devErr != nil {
			return data, w.launchFailure(ctx, session.ID, false, devErr)
		}
	}
	var bridgeURL, bridgeMode, bridgeFallback, bridgeToken string
	var bridgeAllow, bridgeDeny []string
	if profile.Persona != nil && profile.Persona.GPU == domain.GPUBridge {
		if plan.settings.GPUBridge != nil {
			bridgeURL = plan.settings.GPUBridge.URL
			bridgeMode = plan.settings.GPUBridge.Mode
			bridgeFallback = plan.settings.GPUBridge.Fallback
			bridgeAllow = plan.settings.GPUBridge.AllowList
			bridgeDeny = plan.settings.GPUBridge.DenyList
		}
		if strings.TrimSpace(bridgeURL) == "" {
			bridgeURL = strings.TrimSpace(profile.Persona.BridgeURL)
		}
		var secretDoc struct {
			Sealed string `json:"sealed"`
		}
		if ok, _ := w.store.Get("gpu_bridge_token", "default", &secretDoc); ok && secretDoc.Sealed != "" {
			var tok string
			if w.unsealWithAD(secretDoc.Sealed, "gpu_bridge", &tok) == nil && tok != "" {
				bridgeToken = tok
				diagSecrets = append(diagSecrets, tok)
			}
		}
	}
	info, e := w.runtime.Launch(ctx, domain.RuntimeLaunch{
		VerifiedProxyExitIP:  verifiedExitIP,
		ExtensionDirs:        extDirs,
		ExtensionWARWarnings: extWARWarnings,
		DeviceSerial:         deviceSerial,
		GPUBridgeURL:         bridgeURL,
		GPUBridgeMode:        bridgeMode,
		GPUBridgeFallback:    bridgeFallback,
		GPUBridgeAllow:       bridgeAllow,
		GPUBridgeDeny:        bridgeDeny,
		GPUBridgeToken:       bridgeToken,
		ConsoleCapture:       session.ConsoleCapture,
		DiagnosticSecrets:    diagSecrets,
		DownloadMaxBytes:     plan.settings.DownloadMaxBytes,
		RegisterDownload: func(d domain.Download, a domain.RuntimeArtifact) error {
			return w.registerDownload(sessionID, profile.ID, d, a)
		},
		OnScopeViolation: func(diagnostic domain.ScopeDiagnostic) error {
			startupScopeViolated = true
			return w.startupScopeAttention(sessionID, diagnostic)
		},
		Controller:     p.Kind,
		Run:            p.Kind == "agent" && p.CredentialID == p.ID && strings.HasPrefix(p.ID, "run:"),
		Purpose:        startOptions.Purpose,
		Geolocation:    geoCopy,
		Dialogs:        session.Dialogs,
		OnDialog:       func(d domain.Dialog) error { return w.dialogAttention(sessionID, d) },
		OnDialogError:  func() error { return w.dialogFailure(sessionID) },
		OnDialogClosed: func(closed string, next *domain.Dialog) error { return w.dialogClosed(sessionID, closed, next) },
		OnDialogEvent:  func(e domain.DialogEvent) error { return w.recordDialogEvidence(sessionID, e.At, nil, &e) },
		AllowedOrigins: origins,
		Capture:        session.Capture,
		SessionID:      sessionID,
		Profile:        launchProfile,
		Proxy:          plan.resolvedRuntimeProxy,
		DataDir:        filepath.Join(w.dataDir, "profiles", profile.ID),
		Display:        plan.display,
		ArtifactDir:    filepath.Join(w.dataDir, "artifacts"),
		UploadDir:      filepath.Join(w.dataDir, "uploads"),
	})
	if e != nil {
		if info.Identity.Coverage != "" || info.Version != "" {
			if _, err := w.updateSession(session.ID, nil, func(s *domain.Session) {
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
		if !profile.Disposable && plan.launchRoute != nil && plan.launchRoute.ExitIP != "" {
			s.LaunchExit = &domain.LaunchExit{
				ExitIP: plan.launchRoute.ExitIP, Country: plan.launchRoute.Country, CheckedAt: plan.launchRoute.CheckedAt,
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

func (w *Workspace) startReservedOnce(ctx context.Context, profileID string, p domain.Principal, display domain.DisplayMode, inputMode domain.InputMode, origins []string, expectedProfileDigest string, reopening bool, startOptions sessionStartOptions) (domain.CommandData, error) {
	token := make([]byte, 32)
	_, _ = rand.Read(token)
	leaseToken := base64.RawURLEncoding.EncodeToString(token)
	plan, session, lease, err := w.planAndReserve(ctx, profileID, p, display, inputMode, origins, expectedProfileDigest, reopening, startOptions, leaseToken)
	if err == nil && plan.needsPreflight {
		plan, session, lease, err = w.preflightAndReserve(ctx, profileID, p, inputMode, origins, reopening, startOptions, plan, leaseToken)
	}
	if err != nil {
		return domain.CommandData{}, err
	}
	return w.executeRuntimeLaunch(ctx, p, startOptions, origins, plan, session, lease, leaseToken)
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

type idleStopPolicy struct {
	cutoff           *time.Time
	includeAttention bool
}

func (w *Workspace) stopIdleCandidate(ctx context.Context, id string, p domain.Principal, cutoff *time.Time, includeAttention bool) (bool, error) {
	stopped, err := w.stopWithPolicy(ctx, id, &p, nil, &idleStopPolicy{cutoff: cutoff, includeAttention: includeAttention}, false)
	if err != nil {
		return false, err
	}
	return stopped != nil && !reserved(*stopped), nil
}

func (w *Workspace) stopWithLifetime(ctx context.Context, id string, p *domain.Principal, lease *domain.Lease, idleCutoff *time.Time, preserveProfile bool) (*domain.Session, error) {
	var policy *idleStopPolicy
	if idleCutoff != nil {
		policy = &idleStopPolicy{cutoff: idleCutoff}
	}
	return w.stopWithPolicy(ctx, id, p, lease, policy, preserveProfile)
}

func (w *Workspace) stopWithPolicy(ctx context.Context, id string, p *domain.Principal, lease *domain.Lease, idlePolicy *idleStopPolicy, preserveProfile bool) (*domain.Session, error) {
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
	if idlePolicy != nil {
		w.mu.Lock()
		at, ok := w.activity[id]
		busy := w.inputs[id] != nil || w.stopping[id] != nil
		w.mu.Unlock()
		if !ok {
			at, _ = time.Parse(time.RFC3339Nano, s.StartedAt)
		}
		controlAllowed := s.Control == "agent" || (idlePolicy.includeAttention && s.Control == "attention")
		tooFresh := idlePolicy.cutoff != nil && !at.Before(*idlePolicy.cutoff)
		if !reserved(s) || s.Purpose == domain.LaunchMaintenance || !controlAllowed || busy || tooFresh || (!idlePolicy.includeAttention && s.Status != "running") {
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
