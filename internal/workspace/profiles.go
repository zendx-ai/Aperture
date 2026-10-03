package workspace

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aperture/internal/domain"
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
	for textLength(name)+textLength(suffix) > 100 {
		r := []rune(name)
		if len(r) == 0 {
			break
		}
		name = string(r[:len(r)-1])
	}
	return strings.TrimSpace(name) + suffix
}
func validateProfile(p domain.Profile) error {
	if len(strings.TrimSpace(p.Name)) < 1 || textLength(p.Name) > 100 || len(p.Notes) > 4000 || len(p.Tags) > 30 {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	for _, tag := range p.Tags {
		if strings.TrimSpace(tag) == "" || textLength(tag) > 50 {
			return fail("validation_error", "Profile settings are invalid.", 400)
		}
	}
	if !colorPattern.MatchString(p.Color) || !localePattern.MatchString(p.Locale) {
		return fail("invalid_locale", "Locale or timezone is invalid.", 400)
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return fail("invalid_locale", "Locale or timezone is invalid.", 400)
	}
	if p.Engine != "chromium" && p.Engine != "fingerprint" {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	if p.Mode != "quick" && p.Mode != "persistent" && p.Mode != "inspect" {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	if p.Interaction != "instant" && p.Interaction != "natural" {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	if p.Viewport.Width < 320 || p.Viewport.Width > 3840 || p.Viewport.Height < 240 || p.Viewport.Height > 2160 || p.Seed < 1 || p.Seed > 2147483647 {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	return validURL(p.StartURL)
}
func (w *Workspace) createProfile(input domain.ProfileInput, principal domain.Principal) (*domain.Profile, error) {
	if input.Name == nil {
		return nil, fail("validation_error", "Profile name is required.", 400)
	}
	if input.AllowUnattendedWrites != nil && *input.AllowUnattendedWrites && principal.Kind != "human" {
		return nil, fail("human_required", "Only a person can enable unattended declared writes.", 403)
	}
	proxy, err := normalizeProxy(input.Proxy)
	if err != nil {
		return nil, err
	}
	at := now()
	settings, _ := w.settings()
	p := domain.Profile{ID: id(), Name: strings.TrimSpace(*input.Name), Notes: "", Tags: []string{}, Color: "#4f8a70", Engine: settings.DefaultEngine, Mode: "persistent", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1365, Height: 900}, Seed: seed(), Interaction: settings.DefaultInteraction, StartURL: "about:blank", CreatedAt: at, UpdatedAt: at}
	mergeProfile(&p, input)
	if proxy != nil {
		p.Proxy = &domain.PublicProxy{Server: proxy.Server, HasPassword: proxy.Password != ""}
	}
	p.Tags = dedup(p.Tags)
	if err = validateProfile(p); err != nil {
		return nil, err
	}
	path := filepath.Join(w.dataDir, "profiles", p.ID)
	if err = os.Mkdir(path, 0700); err != nil {
		return nil, err
	}
	var secret *string
	if proxy != nil {
		v, e := w.seal(proxy)
		if e != nil {
			os.RemoveAll(path)
			return nil, e
		}
		secret = &v
	} else {
		secret = ptr("")
	}
	if err = w.store.Set("profile", p.ID, p, secret); err != nil {
		os.RemoveAll(path)
		return nil, err
	}
	return &p, nil
}
func mergeProfile(p *domain.Profile, input domain.ProfileInput) {
	if input.Name != nil {
		p.Name = strings.TrimSpace(*input.Name)
	}
	if input.Notes != nil {
		p.Notes = *input.Notes
	}
	if input.Tags != nil {
		p.Tags = input.Tags
	}
	if input.Color != nil {
		p.Color = *input.Color
	}
	if input.Engine != nil {
		p.Engine = *input.Engine
	}
	if input.Mode != nil {
		p.Mode = *input.Mode
	}
	if input.Locale != nil {
		p.Locale = *input.Locale
	}
	if input.Timezone != nil {
		p.Timezone = *input.Timezone
	}
	if input.Viewport != nil {
		p.Viewport = *input.Viewport
	}
	if input.Seed != nil {
		p.Seed = *input.Seed
	}
	if input.Interaction != nil {
		p.Interaction = *input.Interaction
	}
	if input.StartURL != nil {
		p.StartURL = *input.StartURL
	}
	if input.AllowUnattendedWrites != nil {
		p.AllowUnattendedWrites = *input.AllowUnattendedWrites
	}
}
func (w *Workspace) updateProfile(id string, input domain.ProfileInput, raw []byte, principal domain.Principal) (*domain.Profile, error) {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if err := w.inactive(id); err != nil {
		return nil, err
	}
	p, err := w.profile(id)
	if err != nil {
		return nil, err
	}
	if input.AllowUnattendedWrites != nil && principal.Kind != "human" {
		return nil, fail("human_required", "Only a person can change unattended write policy.", 403)
	}
	oldProxy, err := w.proxy(id)
	if err != nil {
		return nil, err
	}
	nextProxy := oldProxy
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	if _, specified := fields["proxy"]; specified {
		nextProxy, err = normalizeProxy(input.Proxy)
		if err != nil {
			return nil, err
		}
		if nextProxy != nil && oldProxy != nil && nextProxy.Server == oldProxy.Server {
			var proxyFields map[string]json.RawMessage
			_ = json.Unmarshal(fields["proxy"], &proxyFields)
			if _, provided := proxyFields["username"]; !provided && nextProxy.Username == "" {
				nextProxy.Username = oldProxy.Username
			}
			if _, provided := proxyFields["password"]; !provided && nextProxy.Password == "" {
				nextProxy.Password = oldProxy.Password
			}
		}
	}
	mergeProfile(&p, input)
	p.Tags = dedup(p.Tags)
	p.UpdatedAt = now()
	if nextProxy != nil {
		p.Proxy = &domain.PublicProxy{Server: nextProxy.Server, HasPassword: nextProxy.Password != ""}
	} else {
		p.Proxy = nil
	}
	if err = validateProfile(p); err != nil {
		return nil, err
	}
	var secret *string
	if nextProxy != nil {
		v, e := w.seal(nextProxy)
		if e != nil {
			return nil, e
		}
		secret = &v
	} else {
		secret = ptr("")
	}
	if err = w.store.Set("profile", id, p, secret); err != nil {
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
	p, _ := w.profile(id)
	name := suffixedName(p.Name, " copy")
	seedValue := seed()
	for seedValue == p.Seed {
		seedValue = seed()
	}
	notes, mode, locale, timezone, color, start := p.Notes, p.Mode, p.Locale, p.Timezone, p.Color, p.StartURL
	engine, interaction := p.Engine, p.Interaction
	disabled := false
	proxy, _ := w.proxy(id)
	input := domain.ProfileInput{Name: &name, Notes: &notes, Tags: p.Tags, Color: &color, Engine: &engine, Mode: &mode, Locale: &locale, Timezone: &timezone, Viewport: &p.Viewport, Seed: &seedValue, Interaction: &interaction, Proxy: proxy, StartURL: &start, AllowUnattendedWrites: &disabled}
	return w.createProfile(input, principal)
}
func (w *Workspace) deleteProfile(id string) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if err := w.inactive(id); err != nil {
		return err
	}
	w.mu.Lock()
	w.profileLocks[id] = true
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(w.profileLocks, id); w.mu.Unlock() }()
	sessions, _ := w.sessions()
	for _, s := range sessions {
		if s.ProfileID == id && s.Status == "crashed" {
			if _, err := w.runtime.Stop(context.Background(), s.ID); err != nil {
				return fail("browser_stop_failed", "Previous browser cleanup is incomplete. Retry Stop before reopening this profile.", 502)
			}
		}
	}
	if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", id)); err != nil {
		return err
	}
	return w.store.Remove("profile", id)
}
