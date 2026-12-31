package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/tzdata"
)

const extensionsInventoryNote = "Local software inventory; this list is not exposed to websites, though extensions can change what pages observe."

func (w *Workspace) profileIdentity(ctx context.Context, profileID string, principal domain.Principal) (*domain.IdentityReport, error) {
	_ = principal
	profile, err := w.profile(profileID)
	if err != nil {
		return nil, err
	}
	if profile.Purging {
		return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
	}

	var proxyPtr *domain.Proxy
	var proxyObserved *domain.ObservedValue[string]
	var routePtr *domain.Route
	if profile.ProxyID != nil && *profile.ProxyID != "" {
		if px, pxErr := get[domain.Proxy](w.store, "proxy", *profile.ProxyID, "Proxy not found."); pxErr == nil {
			proxyPtr = &px
			obsAt := px.UpdatedAt
			cov := "configured, not checked"
			if px.LastCheck != nil {
				obsAt = px.LastCheck.CheckedAt
				cov = "checked proxy exit"
				routePtr = &domain.Route{
					ProxyID:   px.ID,
					Revision:  px.LastCheck.Revision,
					ExitIP:    px.LastCheck.ExitIP,
					Country:   px.LastCheck.Country,
					Timezone:  px.LastCheck.Timezone,
					CheckedAt: px.LastCheck.CheckedAt,
					Stale:     px.LastCheck.Revision != px.Revision || px.LastCheck.Error != "",
				}
			}
			proxyObserved = &domain.ObservedValue[string]{
				Value:      fmt.Sprintf("%s · %s", px.Name, px.String()),
				Source:     "configured",
				ObservedAt: obsAt,
				Coverage:   cov,
			}
		}
	}

	profileDir := filepath.Join(w.dataDir, "profiles", profile.ID)
	extensions := mergeManagedExtensions(readInstalledExtensions(profileDir), profile.ExtensionPins)

	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}
	var live *domain.Session
	for i := range sessions {
		s := sessions[i]
		if s.ProfileID == profileID && s.Status == "running" && !s.CleanupPending {
			live = &s
			break
		}
	}

	var referenceChromeVersion, selectedEngineVersion string
	if profile.Engine == domain.EngineLinuxWorker || profile.Engine == domain.EngineChromiumPersona {
		if engines, engErr := w.runtime.Engines(ctx); engErr == nil {
			for _, eng := range engines {
				if eng.ID == "chromium" && eng.Version != nil {
					referenceChromeVersion = *eng.Version
				}
				if eng.ID == profile.Engine && eng.Version != nil {
					selectedEngineVersion = *eng.Version
				}
			}
		}
	}

	if live == nil {
		return configuredIdentityReport(profile, proxyPtr, proxyObserved, routePtr, extensions, selectedEngineVersion, referenceChromeVersion), nil
	}
	sessionQueue := w.lock(live.ID)
	sessionQueue.Lock()
	defer sessionQueue.Unlock()

	w.controlMu.Lock()
	current, curErr := w.session(live.ID)
	if curErr != nil || current.Status != "running" || current.CleanupPending {
		w.controlMu.Unlock()
		return configuredIdentityReport(profile, proxyPtr, proxyObserved, routePtr, extensions, selectedEngineVersion, referenceChromeVersion), nil
	}
	if current.Purpose == domain.LaunchMaintenance {
		w.controlMu.Unlock()
		return nil, fail("maintenance_session", "This session is reserved for internal maintenance.", 409)
	}
	if current.Control == "external" {
		w.controlMu.Unlock()
		return nil, fail("externally_controlled", "Detach external control before inspecting live browser identity.", 409)
	}
	w.controlMu.Unlock()

	report, err := w.runtime.Identity(ctx, current.ID)
	if err != nil {
		return nil, asError(err)
	}
	if report.ActualEngine == "" {
		report.ActualEngine = current.EngineVersion
	}
	report.ProfileID = profile.ID
	report.SessionID = current.ID
	if current.Route != nil {
		rCopy := *current.Route
		routePtr = &rCopy
	}
	report.Proxy = proxyObserved
	report.Route = routePtr
	report.Extensions = extensions
	report.ExtensionsNote = extensionsInventoryNote
	effectiveTZ := profile.Timezone
	if report.Timezone.Value != "" {
		effectiveTZ = report.Timezone.Value
	}
	appendIdentityNotes(&report, identityHygieneNotes(profile.Engine, report.ActualEngine, referenceChromeVersion, effectiveTZ, routePtr, true))
	return &report, nil
}

func timezoneCountryWarning(timezone, proxyCountry string, stale bool) string {
	tz := strings.TrimSpace(timezone)
	cc := strings.ToUpper(strings.TrimSpace(proxyCountry))
	if tz == "" || !tzdata.IsAssignedCountry(cc) {
		return ""
	}
	zones := tzdata.TimezonesForCountry(cc)
	if len(zones) == 0 || tzdata.ZoneMatchesCountry(tz, cc) {
		return ""
	}
	hint := zones[0]
	suffix := ""
	if stale {
		suffix = " (from stale route check)"
	}
	return fmt.Sprintf("Configured timezone %s is outside representative proxy country %s zones%s (e.g. %s).", tz, cc, suffix, hint)
}

func identityHygieneNotes(engine domain.EngineKind, engineVersion, referenceVersion, timezone string, route *domain.Route, live bool) []string {
	var notes []string
	if engine == domain.EngineLinuxWorker || engine == domain.EngineChromiumPersona {
		if warn := domain.EngineStalenessWarning(engineVersion, referenceVersion); warn != "" {
			notes = append(notes, warn)
		}
	}
	if route != nil {
		if route.Timezone != "" && timezone != "" && tzdata.CanonicalZoneAlias(route.Timezone) != tzdata.CanonicalZoneAlias(timezone) {
			suffix := ""
			if route.Stale {
				suffix = " (from stale route check)"
			}
			label := "Configured"
			if live {
				label = "Effective"
			}
			notes = append(notes, fmt.Sprintf("%s timezone %s differs from observed proxy IP timezone %s%s.", label, timezone, route.Timezone, suffix))
		} else if route.Country != "" {
			if warn := timezoneCountryWarning(timezone, route.Country, route.Stale); warn != "" {
				notes = append(notes, warn)
			}
		}
	}
	return notes
}

func appendIdentityNotes(report *domain.IdentityReport, notes []string) {
	if report == nil || len(notes) == 0 {
		return
	}
	if report.HardwareCoherence == nil {
		report.HardwareCoherence = &domain.ObservedValue[string]{Source: "configured"}
	}
	existing := report.HardwareCoherence.Value
	for _, note := range notes {
		if strings.Contains(existing, note) {
			continue
		}
		if existing == "" {
			existing = note
		} else {
			existing += " " + note
		}
	}
	report.HardwareCoherence.Value = existing
}

func configuredIdentityReport(
	profile domain.Profile,
	proxy *domain.Proxy,
	proxyObserved *domain.ObservedValue[string],
	route *domain.Route,
	extensions []domain.ExtensionInfo,
	selectedEngineVersion string,
	referenceChromeVersion string,
) *domain.IdentityReport {
	canvasMode := profile.Engine.DescribeCanvasMode(profile.Seed)
	geo := "auto"
	if profile.Geolocation != nil {
		if profile.Geolocation.Mode == "manual" && profile.Geolocation.Latitude != nil && profile.Geolocation.Longitude != nil {
			geo = fmt.Sprintf("manual (%.4f, %.4f)", *profile.Geolocation.Latitude, *profile.Geolocation.Longitude)
		} else {
			geo = string(profile.Geolocation.Mode)
		}
	} else if proxy != nil {
		geo = "deny (proxied default)"
	}
	webrtcMode := "Browser default"
	if proxy != nil {
		webrtcMode = "disable_non_proxied_udp"
	}

	const notObserved = "configured, not observed"
	acceptLang := profile.Locale
	if base, _, ok := strings.Cut(profile.Locale, "-"); ok && base != "" {
		acceptLang = profile.Locale + ", " + base
	}
	report := &domain.IdentityReport{
		ProfileID:    profile.ID,
		ActualEngine: string(profile.Engine),
		UserAgent: domain.ObservedValue[string]{
			Value:    fmt.Sprintf("Configured by %s engine (start session to observe)", profile.Engine),
			Source:   "configured",
			Coverage: notObserved,
		},
		WebGLRenderer: domain.ObservedValue[string]{
			Value:    "Start session to observe live GPU/WebGL renderer",
			Source:   "configured",
			Coverage: notObserved,
		},
		CanvasMode: domain.ObservedValue[string]{
			Value:    canvasMode,
			Source:   "configured",
			Coverage: notObserved,
		},
		Language: domain.ObservedValue[string]{
			Value:    profile.Locale,
			Source:   "configured",
			Coverage: notObserved,
		},
		Languages: &domain.ObservedValue[[]string]{
			Value:    []string{profile.Locale},
			Source:   "configured",
			Coverage: notObserved,
		},
		AcceptLanguage: &domain.ObservedValue[string]{
			Value:    acceptLang,
			Source:   "configured",
			Coverage: notObserved,
		},
		Timezone: domain.ObservedValue[string]{
			Value:    profile.Timezone,
			Source:   "configured",
			Coverage: notObserved,
		},
		Geolocation: domain.ObservedValue[string]{
			Value:    geo,
			Source:   "configured",
			Coverage: notObserved,
		},
		Screen: &domain.ObservedValue[string]{
			Value:    fmt.Sprintf("%dx%d (configured viewport)", profile.Viewport.Width, profile.Viewport.Height),
			Source:   "configured",
			Coverage: notObserved,
		},
		WebRTC: domain.WebRTCIdentity{
			Mode: domain.ObservedValue[string]{
				Value:    webrtcMode,
				Source:   "configured",
				Coverage: notObserved,
			},
		},
		HardwareMode: &domain.ObservedValue[string]{
			Value:    configuredHardwareLabel(profile),
			Source:   "configured",
			Coverage: notObserved,
		},
		HardwareCoherence: &domain.ObservedValue[string]{
			Value:    "Start a session to observe live CPU/WebGL/screen coherence and hardware limits.",
			Source:   "configured",
			Coverage: notObserved,
		},
		Proxy:          proxyObserved,
		Route:          route,
		Extensions:     extensions,
		ExtensionsNote: extensionsInventoryNote,
	}
	appendIdentityNotes(report, identityHygieneNotes(profile.Engine, selectedEngineVersion, referenceChromeVersion, profile.Timezone, route, false))
	return report
}

func configuredHardwareLabel(p domain.Profile) string {
	if p.Engine == "fingerprint" {
		return fmt.Sprintf("Linux worker (--fingerprint=%d)", p.Seed)
	}
	if p.EffectiveHardwareMode() == domain.HardwareSameClass {
		return fmt.Sprintf("Same-class coherence (seed %d)", p.Seed)
	}
	return "Native host hardware"
}
