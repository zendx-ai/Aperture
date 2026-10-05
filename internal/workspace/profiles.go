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
	if len(strings.TrimSpace(p.Name)) < 1 || textLength(p.Name) > 100 || textLength(p.Notes) > 4000 || len(p.Tags) > 30 || textLength(p.StartURL) > 8000 {
		return fail("validation_error", "Profile settings are invalid.", 400)
	}
	for _, tag := range p.Tags {
		if strings.TrimSpace(tag) == "" || textLength(tag) > 50 {
			return fail("validation_error", "Profile settings are invalid.", 400)
		}
	}
	if !colorPattern.MatchString(p.Color) || !localePattern.MatchString(p.Locale) || textLength(p.Locale) > 60 || textLength(p.Timezone) > 100 {
		return fail("invalid_locale", "Locale or timezone is invalid.", 400)
	}
	if _, err := time.LoadLocation(p.Timezone); err != nil {
		return fail("invalid_locale", "Locale or timezone is invalid.", 400)
	}
	if !p.Engine.Valid() {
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
	p := domain.Profile{ID: newID(), Name: strings.TrimSpace(*input.Name), Notes: "", Tags: []string{}, Color: "#4f8a70", Engine: settings.DefaultEngine, Mode: "persistent", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1365, Height: 900}, Seed: seed(), Interaction: settings.DefaultInteraction, StartURL: "about:blank", CreatedAt: at, UpdatedAt: at}
	mergeProfile(&p, input)
	if proxy != nil {
		p.Proxy = &domain.PublicProxy{Server: proxy.Server, HasUsername: proxy.Username != "", HasPassword: proxy.Password != ""}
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
		secret = new("")
	}
	if err = w.store.Set("profile", p.ID, p, secret); err != nil {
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
func mergeProfile(p *domain.Profile, input domain.ProfileInput) {
	if input.Name != nil {
		p.Name = strings.TrimSpace(*input.Name)
	}
	setIf(&p.Notes, input.Notes)
	if input.Tags != nil {
		p.Tags = input.Tags
	}
	setIf(&p.Color, input.Color)
	setIf(&p.Engine, input.Engine)
	setIf(&p.Mode, input.Mode)
	setIf(&p.Locale, input.Locale)
	setIf(&p.Timezone, input.Timezone)
	setIf(&p.Viewport, input.Viewport)
	setIf(&p.Seed, input.Seed)
	setIf(&p.Interaction, input.Interaction)
	setIf(&p.StartURL, input.StartURL)
	setIf(&p.AllowUnattendedWrites, input.AllowUnattendedWrites)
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
		if nextProxy != nil && oldProxy != nil {
			var proxyFields map[string]json.RawMessage
			_ = json.Unmarshal(fields["proxy"], &proxyFields)
			_, usernameProvided := proxyFields["username"]
			_, passwordProvided := proxyFields["password"]
			if nextProxy.Server != oldProxy.Server {
				replacement := usernameProvided && passwordProvided && nextProxy.Username != "" && nextProxy.Password != ""
				noCredentials := usernameProvided && passwordProvided && nextProxy.Username == "" && nextProxy.Password == ""
				if !replacement && !noCredentials {
					return nil, fail("proxy_credentials_required", "Choose replacement proxy credentials or explicitly use no credentials when changing the proxy server.", 400)
				}
			} else {
				if !usernameProvided && nextProxy.Username == "" {
					nextProxy.Username = oldProxy.Username
				}
				if !passwordProvided && nextProxy.Password == "" {
					nextProxy.Password = oldProxy.Password
				}
			}
		}
	}
	mergeProfile(&p, input)
	p.Tags = dedup(p.Tags)
	p.UpdatedAt = now()
	if nextProxy != nil {
		p.Proxy = &domain.PublicProxy{Server: nextProxy.Server, HasUsername: nextProxy.Username != "", HasPassword: nextProxy.Password != ""}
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
		secret = new("")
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
	if err := w.inactive(id); err != nil {
		w.runMu.Unlock()
		return err
	}
	release := w.reserveProfile(id)
	w.runMu.Unlock()
	defer release()
	sessions, _ := w.sessions()
	if err := w.stopCrashedSessions(context.Background(), sessions, id); err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(w.dataDir, "profiles", id)); err != nil {
		return err
	}
	return w.store.Remove("profile", id)
}
