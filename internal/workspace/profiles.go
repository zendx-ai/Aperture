package workspace

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/theme"
)

var colorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
var localePattern = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{2,8})*$`)

func seed() int {
	var b [4]byte
	rand.Read(b[:])
	return int(binary.BigEndian.Uint32(b[:])%2147483646) + 1
}
func dedup(v []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range v {
		if !seen[s] {
			out = append(out, s)
			seen[s] = true
		}
	}
	return out
}
func suffixedName(name, suffix string) string {
	for domain.UTF16Len(name)+domain.UTF16Len(suffix) > 100 {
		r := []rune(name)
		if len(r) == 0 {
			break
		}
		name = string(r[:len(r)-1])
	}
	return strings.TrimSpace(name) + suffix
}
func canonicalProxyIP(value string) (string, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(value))
	if err != nil || addr.Zone() != "" || !addr.Unmap().IsGlobalUnicast() {
		problem := fail("validation_error", "Enter one IPv4 or IPv6 address without a range, zone or port.", 400)
		problem.Details = &domain.ValidationDetails{Field: "input.expectedProxyIp"}
		return "", problem
	}
	return addr.Unmap().String(), nil
}

func validateProfile(p domain.Profile) error {
	if _, err := p.PageLoading.Compile(); err != nil {
		return fail("validation_error", err.Error(), 400)
	}
	if p.StrictProxy && p.PageLoading.HasDirectStatic() {
		return fail("strict_proxy_conflict", "directStatic cannot be enabled while strictProxy is true because direct static fetches bypass the assigned proxy and reveal the host IP. Disable strictProxy first if you accept host-IP visibility for static assets.", 409)
	}
	if p.ExpectedProxyIP != "" {
		if p.ProxyID == nil || *p.ProxyID == "" {
			return fail("validation_error", "Assign a proxy or explicitly remove the expected proxy IP first.", 400)
		}
		if ip, err := canonicalProxyIP(p.ExpectedProxyIP); err != nil || ip != p.ExpectedProxyIP {
			return fail("validation_error", "Invalid saved proxy exit IP.", 400)
		}
	}
	if len(strings.TrimSpace(p.Name)) < 1 || domain.UTF16Len(p.Name) > 100 || domain.UTF16Len(p.Notes) > 4000 || len(p.Tags) > 30 || domain.UTF16Len(p.StartURL) > 8000 {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	for _, tag := range p.Tags {
		if strings.TrimSpace(tag) == "" || domain.UTF16Len(tag) > 50 {
			return fail("validation_error", "Profile settings are invalid.", 400)
		}
	}
	if !colorPattern.MatchString(p.Color) || !localePattern.MatchString(p.Locale) || domain.UTF16Len(p.Locale) > 60 || domain.UTF16Len(p.Timezone) > 100 {
		return fail("invalid_locale", "Locale or timezone is invalid.", 400)
	}
	if _, err := domain.CanonicalTimezone(p.Timezone); err != nil {
		return fail("invalid_locale", "Locale or timezone is invalid.", 400)
	}
	if !p.Engine.Valid() {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	if p.Interaction != "instant" && p.Interaction != "natural" {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	if p.HardwareMode != "" && !p.HardwareMode.Valid() {
		return fail("validation_error", "Hardware mode must be native or same-class.", 400)
	}
	if p.Engine == "fingerprint" && p.EffectiveHardwareMode() == domain.HardwareSameClass {
		return fail("validation_error", "Same-class hardware mode is only supported on native engines; the Linux worker uses its fixed container identity.", 400)
	}
	if p.BehaviorMode != "" && !p.BehaviorMode.Valid() {
		return fail("validation_error", "Behavioral simulation mode must be standard or human.", 400)
	}
	if err := validatePersonaPolicy(p.Persona); err != nil {
		return err
	}
	if p.Viewport.Width < 320 || p.Viewport.Width > 3840 || p.Viewport.Height < 240 || p.Viewport.Height > 2160 || p.Seed < 1 || p.Seed > 2147483647 {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	if p.Geolocation != nil {
		if err := p.Geolocation.Validate(); err != nil {
			return fail("validation_error", err.Error(), 400)
		}
	}
	return validURL(p.StartURL)
}

// Call under lifecycleMu, before assembling a new connection from a draft.
func (w *Workspace) checkProxyEdit(p domain.Profile, input domain.ProfileInput) error {
	guard := input.ProxyGuard
	if guard == nil {
		return nil
	}
	var assigned string
	if p.ProxyID != nil {
		assigned = *p.ProxyID
	}
	if guard.AssignedID != assigned || guard.ExpectedProxyIP != p.ExpectedProxyIP {
		return fail("proxy_changed", "This profile’s proxy assignment changed. Reopen the profile to review it before saving.", 409)
	}
	if guard.SelectedID == "" {
		if guard.Revision != 0 || guard.Check != nil {
			return fail("validation_error", "A connection revision or check requires a selected proxy ID.", 400)
		}
		return nil
	}
	if guard.Revision < 1 || (input.ProxyID != nil && *input.ProxyID != guard.SelectedID) {
		return fail("validation_error", "Supply the selected proxy ID and its positive revision.", 400)
	}
	selected, err := get[domain.Proxy](w.store, "proxy", guard.SelectedID, "Proxy not found.")
	if err != nil || selected.Revision != guard.Revision {
		return fail("proxy_changed", "The selected connection changed. Review the current server and credentials before saving.", 409)
	}
	if guard.Check != nil && (selected.LastCheck == nil || *guard.Check != *selected.LastCheck ||
		selected.LastCheck.Revision != selected.Revision || selected.LastCheck.Error != "") {
		return fail("proxy_changed", "The proxy check changed. Review the latest check before using its suggestions.", 409)
	}
	return nil
}

func (w *Workspace) resolveProfileProxyInput(engine domain.EngineKind, input domain.ProfileInput, raw map[string]json.RawMessage) (proxyID *string, provided bool, createdProxy *domain.Proxy, createdSecret *string, err error) {
	_, idSpecified := raw["proxyId"]
	_, lineSpecified := raw["proxyLine"]
	if raw == nil {
		idSpecified = input.ProxyID != nil
		lineSpecified = input.ProxyLine != nil
	}
	if !idSpecified && !lineSpecified {
		return nil, false, nil, nil, nil
	}
	nonEmptyID := input.ProxyID != nil && strings.TrimSpace(*input.ProxyID) != ""
	nonEmptyLine := input.ProxyLine != nil && strings.TrimSpace(*input.ProxyLine) != ""
	if idSpecified && lineSpecified {
		return nil, true, nil, nil, fail("validation_error", "Provide either proxyId or proxyLine, not both.", 400)
	}
	if lineSpecified {
		if !nonEmptyLine {
			return nil, true, nil, nil, nil
		}
		ep, user, pass, parseErr := domain.ParseProxyLine(*input.ProxyLine)
		if parseErr != nil {
			var coded *domain.CodedError
			if errors.As(parseErr, &coded) {
				return nil, true, nil, nil, fail(coded.Code, coded.Message, coded.Status)
			}
			return nil, true, nil, nil, fail("validation_error", parseErr.Error(), 400)
		}
		if accErr := engine.AcceptsProxy(ep.Scheme, user != "" || pass != ""); accErr != nil {
			return nil, true, nil, nil, asCodedWorkspaceError(accErr, "proxy_unsupported", 400)
		}
		id := newID()
		ts := now()
		name := suffixedName(ep.Host, " proxy")
		pr := domain.Proxy{
			ID:            id,
			ProxyEndpoint: ep,
			Name:          name,
			HasUsername:   user != "",
			HasPassword:   pass != "",
			Tags:          []string{},
			Revision:      1,
			CreatedAt:     ts,
			UpdatedAt:     ts,
		}
		ps := domain.ProxySecret{
			V:        2,
			Username: user,
			Password: pass,
			DupKey:   w.dupKeyFor(ep, user),
		}
		sealed, sealErr := w.sealWithAD(ps, "proxy:"+id)
		if sealErr != nil {
			return nil, true, nil, nil, sealErr
		}
		return &id, true, &pr, &sealed, nil
	}
	if !nonEmptyID {
		return nil, true, nil, nil, nil
	}
	targetID := strings.TrimSpace(*input.ProxyID)
	pr, ps, readErr := w.readProxySecret(targetID)
	if readErr != nil {
		return nil, true, nil, nil, readErr
	}
	if accErr := engine.AcceptsProxy(pr.Scheme, ps.Username != "" || ps.Password != ""); accErr != nil {
		return nil, true, nil, nil, asCodedWorkspaceError(accErr, "proxy_unsupported", 400)
	}
	return &pr.ID, true, nil, nil, nil
}
func (w *Workspace) createProfile(input domain.ProfileInput, principal domain.Principal) (*domain.Profile, error) {
	return w.createProfileWithLifetime(input, principal, false)
}
func (w *Workspace) createProfileWithLifetime(input domain.ProfileInput, principal domain.Principal, disposable bool) (*domain.Profile, error) {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	return w.createProfileLocked(input, nil, principal, disposable)
}
func (w *Workspace) createProfileFromRaw(input domain.ProfileInput, raw []byte, principal domain.Principal) (*domain.Profile, error) {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	return w.createProfileLocked(input, fields, principal, false)
}
func (w *Workspace) createProfileLocked(input domain.ProfileInput, fields map[string]json.RawMessage, principal domain.Principal, disposable bool) (*domain.Profile, error) {
	if input.Name == nil {
		return nil, fail("validation_error", "Profile name is required.", 400)
	}
	if input.AllowUnattendedWrites != nil && *input.AllowUnattendedWrites && principal.Kind != "human" {
		return nil, fail("human_required", "Only a person can enable unattended declared writes.", 403)
	}
	if err := w.checkProxyEdit(domain.Profile{}, input); err != nil {
		return nil, err
	}
	at := now()
	settings, err := w.settings()
	if err != nil {
		return nil, err
	}
	p := domain.Profile{
		Disposable:   disposable,
		ID:           newID(),
		Name:         strings.TrimSpace(*input.Name),
		Notes:        "",
		Tags:         []string{},
		Color:        theme.ProfileDefault(),
		Engine:       settings.DefaultEngine,
		Locale:       "en-US",
		Timezone:     "UTC",
		Viewport:     domain.Viewport{Width: 1365, Height: 900},
		Seed:         seed(),
		Interaction:  settings.DefaultInteraction,
		HardwareMode: settings.DefaultHardwareMode,
		BehaviorMode: settings.DefaultBehaviorMode,
		StartURL:     "about:blank",
		CreatedAt:    at,
		UpdatedAt:    at,
	}
	if err := mergeProfile(&p, input, fields); err != nil {
		return nil, err
	}
	if !p.Engine.IsNative() && input.HardwareMode == nil && p.HardwareMode == domain.HardwareSameClass {
		p.HardwareMode = domain.HardwareNative
	}
	proxyID, proxySet, newProxy, newProxySecret, err := w.resolveProfileProxyInput(p.Engine, input, fields)
	if err != nil {
		return nil, err
	}
	if proxySet {
		p.ProxyID = proxyID
	}
	if p.ProxyID == nil || *p.ProxyID == "" {
		if p.MatchProxyTimezone || p.MatchProxyLocale {
			return nil, fail("validation_error", "Matching proxy timezone or locale requires an assigned proxy.", 400)
		}
	} else if !disposable {
		if input.MatchProxyTimezone == nil {
			p.MatchProxyTimezone = settings.DefaultMatchProxyTimezone
		}
		if input.MatchProxyLocale == nil {
			p.MatchProxyLocale = settings.DefaultMatchProxyLocale
		}
	}
	proxyRev := 0
	if p.ProxyID != nil && *p.ProxyID != "" {
		if newProxy != nil && newProxy.ID == *p.ProxyID {
			proxyRev = newProxy.Revision
		} else if pr, _, e := w.readProxySecret(*p.ProxyID); e == nil {
			proxyRev = pr.Revision
		}
	}
	if err = mergeProfileProvenance(&p, nil, input, fields, proxyRev); err != nil {
		return nil, err
	}
	if p.GroupID != nil && *p.GroupID != "" {
		if _, err := get[domain.Group](w.store, "group", *p.GroupID, "Group not found."); err != nil {
			return nil, err
		}
	}
	p.Tags = dedup(p.Tags)
	p.Timezone, err = domain.CanonicalTimezone(p.Timezone)
	if err != nil {
		return nil, fail("invalid_locale", err.Error(), 400)
	}
	if err = validateProfile(p); err != nil {
		return nil, err
	}
	// Avoid creating a disposable directory and record when the workspace is
	// already full. Launch rechecks admission when reserving the actual slot.
	if disposable {
		if _, err = w.sessionsForAdmission(settings); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(w.dataDir, "profiles", p.ID)
	if err = os.Mkdir(path, 0700); err != nil {
		return nil, err
	}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if newProxy != nil {
			if e := tx.Set("proxy", newProxy.ID, *newProxy, newProxySecret); e != nil {
				return e
			}
		}
		return tx.Set("profile", p.ID, p, new(""))
	})
	if err != nil {
		os.RemoveAll(path)
		return nil, err
	}
	return &p, nil
}
func setIf[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}
func mergeProfile(p *domain.Profile, input domain.ProfileInput, raw map[string]json.RawMessage) error {
	if input.ExpectedProxyIP != nil {
		ip, err := canonicalProxyIP(*input.ExpectedProxyIP)
		if err != nil {
			return err
		}
		p.ExpectedProxyIP = ip
	} else if _, present := raw["expectedProxyIp"]; present {
		p.ExpectedProxyIP = ""
	}
	if input.Name != nil {
		p.Name = strings.TrimSpace(*input.Name)
	}
	setIf(&p.Notes, input.Notes)
	if input.Tags != nil {
		p.Tags = input.Tags
	}
	setIf(&p.Color, input.Color)
	setIf(&p.Engine, input.Engine)
	setIf(&p.Locale, input.Locale)
	setIf(&p.Timezone, input.Timezone)
	setIf(&p.Viewport, input.Viewport)
	setIf(&p.Seed, input.Seed)
	if _, present := raw["pageLoading"]; present || input.PageLoading != nil {
		p.PageLoading = input.PageLoading
		if p.PageLoading.Normal() {
			p.PageLoading = nil
		}
	}
	setIf(&p.Interaction, input.Interaction)
	setIf(&p.HardwareMode, input.HardwareMode)
	setIf(&p.BehaviorMode, input.BehaviorMode)
	if _, hasPersona := raw["persona"]; hasPersona || input.Persona != nil {
		p.Persona = clonePersonaPolicy(input.Persona)
	}
	if input.DeviceID != nil && *input.DeviceID != p.DeviceID {
		return fail("validation_error", "Use device.bind or device.unbind to change a profile's bound Android device.", 400)
	}
	setIf(&p.StartURL, input.StartURL)
	setIf(&p.AllowUnattendedWrites, input.AllowUnattendedWrites)
	setIf(&p.StrictProxy, input.StrictProxy)
	if input.ProxyPolicy != nil {
		switch strings.TrimSpace(*input.ProxyPolicy) {
		case "", "optional":
			p.ProxyPolicy = ""
		case "required":
			p.ProxyPolicy = "required"
		default:
			return fail("validation_error", "proxyPolicy must be optional or required.", 400)
		}
	}
	setIf(&p.MatchProxyTimezone, input.MatchProxyTimezone)
	setIf(&p.MatchProxyLocale, input.MatchProxyLocale)
	if _, hasGroup := raw["groupId"]; hasGroup || input.GroupID != nil {
		if input.GroupID == nil || strings.TrimSpace(*input.GroupID) == "" {
			p.GroupID = nil
		} else {
			p.GroupID = new(strings.TrimSpace(*input.GroupID))
		}
	}
	if _, hasGeo := raw["geolocation"]; hasGeo || input.Geolocation != nil {
		if input.Geolocation == nil {
			p.Geolocation = nil
		} else {
			g := *input.Geolocation
			p.Geolocation = &g
		}
	}
	return nil
}

// The caller holds lifecycleMu. Never perform network preflight or start a
// Run using a saved connection that changed while its review was open.
func (w *Workspace) checkProfileReview(p domain.Profile, expected *domain.ExpectedProfile) error {
	if expected == nil {
		return nil
	}
	current := domain.ExpectedProfile{ID: p.ID, UpdatedAt: p.UpdatedAt}
	if p.ProxyID != nil {
		proxy, err := get[domain.Proxy](w.store, "proxy", *p.ProxyID, "Proxy not found.")
		if err != nil {
			return err
		}
		current.ProxyID = proxy.ID
		current.ProxyRevision = proxy.Revision
	}
	if *expected != current {
		return fail("profile_changed", "The profile or connection changed. Review it again before continuing.", 409)
	}
	return nil
}

// Two edits can land within the same millisecond. Keep the public timestamp
// format and ensure the second edit cannot reuse the first edit's review.
func profileEditTime(previous string) string {
	at := now()
	if at <= previous {
		if t, err := time.Parse(time.RFC3339Nano, previous); err == nil {
			return t.Add(time.Millisecond).UTC().Format("2006-01-02T15:04:05.000Z")
		}
	}
	return at
}

func (w *Workspace) updateProfile(id string, input domain.ProfileInput, raw []byte, principal domain.Principal, expected *domain.ExpectedProfile, saveReceipt func(*store.Tx) error) (*domain.Profile, error) {
	return w.updateProfileWithContext(context.Background(), id, input, raw, principal, expected, saveReceipt)
}

func (w *Workspace) updateProfileWithContext(ctx context.Context, id string, input domain.ProfileInput, raw []byte, principal domain.Principal, expected *domain.ExpectedProfile, saveReceipt func(*store.Tx) error) (*domain.Profile, error) {
	w.lifecycleMu.Lock()
	locked := true
	unlock := func() {
		if locked {
			w.lifecycleMu.Unlock()
			locked = false
		}
	}
	defer unlock()
	if err := w.inactive(id); err != nil {
		return nil, err
	}
	p, err := w.profile(id)
	if err != nil {
		return nil, err
	}
	oldSnapshot := p
	if p.TrashedAt != nil || p.Purging {
		return nil, fail("profile_trashed", "Restore this trashed profile before editing it.", 409)
	}
	if input.AllowUnattendedWrites != nil && principal.Kind != "human" {
		return nil, fail("human_required", "Only a person can change unattended write policy.", 403)
	}
	if p.StrictProxy && input.StrictProxy != nil && !*input.StrictProxy && principal.Kind != "human" {
		return nil, fail("human_required", "Only a person can disable strict proxy enforcement.", 403)
	}
	if p.ProxyPolicy == "required" && input.ProxyPolicy != nil && strings.TrimSpace(*input.ProxyPolicy) != "required" && principal.Kind != "human" {
		return nil, fail("human_required", "Only a person can relax required proxy policy.", 403)
	}
	if err = w.checkProfileReview(p, expected); err != nil {
		return nil, err
	}
	if err = w.checkProxyEdit(p, input); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	oldEngine := p.Engine
	oldProxyID := p.ProxyID
	if err = mergeProfile(&p, input, fields); err != nil {
		return nil, err
	}
	proxyID, proxySet, newProxy, newProxySecret, err := w.resolveProfileProxyInput(p.Engine, input, fields)
	if err != nil {
		return nil, err
	}
	if proxySet {
		p.ProxyID = proxyID
		if p.ProxyID == nil || *p.ProxyID == "" {
			if input.MatchProxyTimezone == nil {
				p.MatchProxyTimezone = false
			}
			if input.MatchProxyLocale == nil {
				p.MatchProxyLocale = false
			}
		}
	} else if p.Engine != oldEngine && p.ProxyID != nil && *p.ProxyID != "" {
		pr, ps, readErr := w.readProxySecret(*p.ProxyID)
		if readErr != nil {
			return nil, readErr
		}
		if accErr := p.Engine.AcceptsProxy(pr.Scheme, ps.Username != "" || ps.Password != ""); accErr != nil {
			return nil, asCodedWorkspaceError(accErr, "proxy_unsupported", 400)
		}
	}
	if (p.ProxyID == nil || *p.ProxyID == "") && (p.MatchProxyTimezone || p.MatchProxyLocale) {
		return nil, fail("validation_error", "Matching proxy timezone or locale requires an assigned proxy.", 400)
	}
	proxyRev := 0
	if p.ProxyID != nil && *p.ProxyID != "" {
		if newProxy != nil && newProxy.ID == *p.ProxyID {
			proxyRev = newProxy.Revision
		} else if pr, _, e := w.readProxySecret(*p.ProxyID); e == nil {
			proxyRev = pr.Revision
		}
	}
	if err = mergeProfileProvenance(&p, oldProxyID, input, fields, proxyRev); err != nil {
		return nil, err
	}
	if p.Engine != oldEngine {
		if err = w.validateEngineChange(p); err != nil {
			return nil, err
		}
	}
	if p.GroupID != nil && *p.GroupID != "" {
		if _, err := get[domain.Group](w.store, "group", *p.GroupID, "Group not found."); err != nil {
			return nil, err
		}
	}
	p.Tags = dedup(p.Tags)
	p.UpdatedAt = profileEditTime(p.UpdatedAt)
	p.Timezone, err = domain.CanonicalTimezone(p.Timezone)
	if err != nil {
		return nil, fail("invalid_locale", err.Error(), 400)
	}
	if err = validateProfile(p); err != nil {
		return nil, err
	}
	if w.needsIdentityChangeCheckpoint(oldSnapshot, p) {
		confirmed := input.ConfirmIdentityChange != nil && *input.ConfirmIdentityChange
		if !confirmed {
			return nil, fail("identity_change_confirmation_required", "Changing persona or seed on a profile with existing browser state requires confirmIdentityChange=true and takes a safety checkpoint first.", 409)
		}
		unlock()
		if _, cpErr := w.checkpoint(ctx, id); cpErr != nil {
			return nil, cpErr
		}
		w.lifecycleMu.Lock()
		locked = true
		if err = w.inactive(id); err != nil {
			return nil, err
		}
		latest, readErr := w.profile(id)
		if readErr != nil {
			return nil, readErr
		}
		if latest.UpdatedAt != oldSnapshot.UpdatedAt {
			return nil, fail("profile_changed", "The profile changed while saving the safety checkpoint. Review and retry.", 409)
		}
	}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if newProxy != nil {
			if e := tx.Set("proxy", newProxy.ID, *newProxy, newProxySecret); e != nil {
				return e
			}
		}
		if err := tx.Set("profile", id, p, new("")); err != nil {
			return err
		}
		if saveReceipt != nil {
			return saveReceipt(tx)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &p, nil
}
func (w *Workspace) duplicateProfile(id string, principal domain.Principal) (*domain.Profile, error) {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if err := w.inactive(id); err != nil {
		return nil, err
	}
	return w.duplicateProfileLocked(id, principal)
}

func (w *Workspace) duplicateProfileLocked(id string, principal domain.Principal) (*domain.Profile, error) {
	p, err := w.profile(id)
	if err != nil {
		return nil, err
	}
	if p.TrashedAt != nil || p.Purging {
		return nil, fail("profile_trashed", "Restore this trashed profile before duplicating it.", 409)
	}
	name := suffixedName(p.Name, " copy")
	seedValue := seed()
	for seedValue == p.Seed {
		seedValue = seed()
	}
	notes, locale, timezone, color, start := p.Notes, p.Locale, p.Timezone, p.Color, p.StartURL
	engine, interaction := p.Engine, p.Interaction
	hardwareMode, behaviorMode := p.EffectiveHardwareMode(), p.EffectiveBehaviorMode()
	disabled := false
	strictProxy := p.StrictProxy
	proxyPolicy := p.ProxyPolicy
	matchProxyTimezone := p.MatchProxyTimezone
	matchProxyLocale := p.MatchProxyLocale
	var geo *domain.GeolocationPolicy
	if p.Geolocation != nil {
		g := *p.Geolocation
		geo = &g
	}
	input := domain.ProfileInput{PageLoading: p.PageLoading, Name: &name, Notes: &notes, Tags: p.Tags, Color: &color, Engine: &engine, Locale: &locale, Timezone: &timezone, Viewport: &p.Viewport, Seed: &seedValue, Interaction: &interaction, HardwareMode: &hardwareMode, BehaviorMode: &behaviorMode, Persona: clonePersonaPolicy(p.Persona), ProxyID: p.ProxyID, GroupID: p.GroupID, StrictProxy: &strictProxy, ProxyPolicy: &proxyPolicy, MatchProxyTimezone: &matchProxyTimezone, MatchProxyLocale: &matchProxyLocale, Geolocation: geo, StartURL: &start, AllowUnattendedWrites: &disabled}
	if p.ExpectedProxyIP != "" {
		input.ExpectedProxyIP = &p.ExpectedProxyIP
	}
	created, err := w.createProfileLocked(input, nil, principal, false)
	if err != nil {
		return nil, err
	}
	if len(p.ExtensionPins) > 0 {
		created.ExtensionPins = append([]domain.ExtensionPin(nil), p.ExtensionPins...)
		if err := w.store.Set("profile", created.ID, *created, new("")); err != nil {
			_ = w.store.Remove("profile", created.ID)
			return nil, err
		}
	}
	return created, nil
}

func validatePersonaPolicy(policy *domain.PersonaPolicy) error {
	if policy == nil {
		return nil
	}
	if !policy.Class.Valid() {
		return fail("validation_error", "Persona class is invalid.", 400)
	}
	if !policy.Noise.Valid() {
		return fail("validation_error", "Persona noise scope must be off, profile, or site.", 400)
	}
	if !policy.GPU.Valid() {
		return fail("validation_error", "Persona GPU policy must be host, persona-string, or bridge.", 400)
	}
	return nil
}

func clonePersonaPolicy(policy *domain.PersonaPolicy) *domain.PersonaPolicy {
	if policy == nil {
		return nil
	}
	cp := *policy
	if policy.Ref != nil {
		r := *policy.Ref
		cp.Ref = &r
	}
	cp.NoiseSurfaces = append([]string(nil), policy.NoiseSurfaces...)
	return &cp
}
func (w *Workspace) rollbackQuickStart(profileID string, startErr error) error {
	if err := w.deleteProfile(profileID, true); err != nil && !hasErrorCode(err, "profile_not_found") {
		// Preserve the launch error code and any operation or review metadata.
		failure := *asError(startErr)
		failure.Message += " Cleanup could not be confirmed for profile " + profileID + ". Check capacity and ask a person to review the session and retry Stop. An admin can inspect cleanup-plan " + profileID + "."
		return &failure
	}
	return startErr
}

func (w *Workspace) deleteProfile(id string, disposableOnly bool) error {
	w.runMu.Lock()
	pending, err := w.store.ActiveRuns()
	if err != nil {
		w.runMu.Unlock()
		return err
	}
	for _, r := range pending {
		if r.Config.ProfileID == id && !r.Status.Terminal() {
			w.runMu.Unlock()
			return fail("profile_in_use", "Cancel or finish runs using this profile before deleting it.", 409)
		}
	}
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if disposableOnly {
		profile, e := w.profile(id)
		if e != nil || !profile.Disposable {
			w.runMu.Unlock()
			return e
		}
	}
	if err := w.inactive(id); err != nil {
		w.runMu.Unlock()
		return err
	}
	release := w.reserveProfile(id)
	w.runMu.Unlock()
	defer release()
	sessions, err := w.sessions()
	if err != nil {
		return err
	}
	if err := w.stopCrashedSessions(context.Background(), sessions, id); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", id)); err != nil {
		return err
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.RemoveSessionsForProfile(id); e != nil {
			return e
		}
		if e := tx.Remove(accountDocument, id); e != nil {
			return e
		}
		return tx.Remove("profile", id)
	})
}

func (w *Workspace) keepProfile(c domain.Command, principal domain.Principal) (*domain.Profile, error) {
	sessions, err := w.sessions()
	if err != nil {
		return nil, err
	}
	for _, s := range sessions {
		if s.ProfileID == c.ProfileID && reserved(s) {
			w.mu.Lock()
			stopping := w.stopping[s.ID] != nil
			w.mu.Unlock()
			if stopping || s.CleanupPending {
				return nil, fail("profile_not_found", "Quick session is stopping. Create a saved profile instead.", 404)
			}
			m := w.lock(s.ID)
			m.Lock()
			defer m.Unlock()
		}
	}
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		return nil, e
	} else if retry != nil {
		d, e := w.taskRequestResult(*retry)
		return d.Profile, e
	}
	p, err := w.profile(c.ProfileID)
	if err != nil {
		return nil, err
	}
	if !p.Disposable {
		return nil, fail("invalid_action", "This profile is already saved; use profile.update to rename it.", 400)
	}
	sessions, err = w.sessions()
	if err != nil {
		return nil, err
	}
	for _, s := range sessions {
		if s.ProfileID == p.ID {
			w.mu.Lock()
			stopping := w.stopping[s.ID] != nil
			w.mu.Unlock()
			if stopping || s.CleanupPending {
				return nil, fail("profile_not_found", "Quick session is stopping. Create a saved profile instead.", 404)
			}
		}
	}
	p.Name = strings.TrimSpace(c.Name)
	p.Disposable = false
	p.UpdatedAt = now()
	if err = validateProfile(p); err != nil {
		return nil, err
	}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("profile", p.ID, p, nil); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, principal, taskRequest{ProfileID: p.ID})
	})
	return &p, err
}
