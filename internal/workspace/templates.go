package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/theme"
)

func (w *Workspace) validateTemplateSettings(s *domain.TemplateSettings, raw map[string]json.RawMessage) error {
	if _, err := s.PageLoading.Compile(); err != nil {
		return fail("validation_error", err.Error(), 400)
	}
	if s.StrictProxy != nil && *s.StrictProxy && s.PageLoading.HasDirectStatic() {
		return fail("strict_proxy_conflict", "directStatic cannot be enabled while strictProxy is true because direct static fetches bypass the assigned proxy and reveal the host IP.", 409)
	}
	if s.PageLoading.Normal() {
		s.PageLoading = nil
	}
	if s.Engine != nil && !s.Engine.Valid() {
		return fail("validation_error", "Template engine is invalid.", 400)
	}
	if s.Viewport != nil {
		v := s.Viewport
		if v.Width < 320 || v.Width > 3840 || v.Height < 240 || v.Height > 2160 {
			return fail("validation_error", "Template viewport is out of bounds.", 400)
		}
	}
	if s.Locale != nil {
		loc := strings.TrimSpace(*s.Locale)
		if !localePattern.MatchString(loc) || domain.UTF16Len(loc) > 60 {
			return fail("invalid_locale", "Template locale is invalid.", 400)
		}
		*s.Locale = loc
	}
	if s.Timezone != nil {
		tz, err := domain.CanonicalTimezone(*s.Timezone)
		if err != nil {
			return fail("invalid_locale", "Template timezone is invalid.", 400)
		}
		*s.Timezone = tz
	}
	if s.Interaction != nil && *s.Interaction != "instant" && *s.Interaction != "natural" {
		return fail("validation_error", "Template interaction mode is invalid.", 400)
	}
	if s.HardwareMode != nil && *s.HardwareMode != "" && !s.HardwareMode.Valid() {
		return fail("validation_error", "Template hardware mode is invalid.", 400)
	}
	if s.Engine != nil && *s.Engine == "fingerprint" && s.HardwareMode != nil && *s.HardwareMode == domain.HardwareSameClass {
		return fail("validation_error", "Same-class hardware mode is not supported on the Linux fingerprint worker engine.", 400)
	}
	if s.BehaviorMode != nil && *s.BehaviorMode != "" && !s.BehaviorMode.Valid() {
		return fail("validation_error", "Template behavioral simulation mode is invalid.", 400)
	}
	if s.StartURL != nil && *s.StartURL != "" {
		if domain.UTF16Len(*s.StartURL) > 8000 {
			return fail("invalid_url", "Start URL exceeds limits.", 400)
		}
		if err := validURL(*s.StartURL); err != nil {
			return err
		}
	}
	if _, hasGroup := raw["groupId"]; hasGroup && s.GroupID == nil {
		s.GroupID = nil
	} else if s.GroupID != nil {
		gid := strings.TrimSpace(*s.GroupID)
		if gid == "" {
			s.GroupID = nil
		} else {
			if _, err := get[domain.Group](w.store, "group", gid, "Group not found."); err != nil {
				return err
			}
			s.GroupID = &gid
		}
	}
	if s.Tags != nil {
		cleanTags, err := normalizeTags(s.Tags)
		if err != nil {
			return err
		}
		s.Tags = cleanTags
	}
	if err := validatePersonaPolicy(s.Persona); err != nil {
		return err
	}
	if s.Geolocation != nil {
		if err := s.Geolocation.Validate(); err != nil {
			return fail("validation_error", err.Error(), 400)
		}
	}
	return nil
}

func templateFromProfile(p domain.Profile) domain.TemplateSettings {
	eng := p.Engine
	vp := p.Viewport
	loc := p.Locale
	tz := p.Timezone
	inter := p.Interaction
	hw := p.EffectiveHardwareMode()
	bh := p.EffectiveBehaviorMode()
	start := p.StartURL
	strictProxy := p.StrictProxy
	out := domain.TemplateSettings{
		PageLoading:  p.PageLoading,
		Engine:       &eng,
		Viewport:     &vp,
		Locale:       &loc,
		Timezone:     &tz,
		Interaction:  &inter,
		HardwareMode: &hw,
		BehaviorMode: &bh,
		Persona:      clonePersonaPolicy(p.Persona),
		StartURL:     &start,
		GroupID:      p.GroupID,
		Tags:         append([]string{}, p.Tags...),
		StrictProxy:  &strictProxy,
	}
	// Copy explicit reusable geolocation policy; proxy provenance and secrets are excluded.
	if p.Geolocation != nil {
		g := *p.Geolocation
		out.Geolocation = &g
	}
	return out
}

func numberedTemplateName(base string, idx int) string {
	suffix := " " + itoa(idx)
	limit := 100 - domain.UTF16Len(suffix)
	runes := []rune(strings.TrimSpace(base))
	var prefix strings.Builder
	used := 0
	for _, r := range runes {
		u := domain.UTF16Len(string(r))
		if used+u > limit {
			break
		}
		prefix.WriteRune(r)
		used += u
	}
	return strings.TrimSpace(prefix.String()) + suffix
}

func (w *Workspace) createTemplate(raw json.RawMessage) (*domain.Template, error) {
	var in domain.TemplateInput
	if err := strict(raw, &in); err != nil {
		return nil, err
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" || domain.UTF16Len(strings.TrimSpace(*in.Name)) > 100 {
		return nil, fail("validation_error", "Template name must be 1 to 100 characters.", 400)
	}
	hasSource := in.FromProfileID != nil && strings.TrimSpace(*in.FromProfileID) != ""
	if hasSource && in.Settings != nil {
		return nil, fail("validation_error", "Provide either fromProfileId or settings, not both.", 400)
	}
	if !hasSource && in.Settings == nil {
		return nil, fail("validation_error", "Provide either fromProfileId or settings.", 400)
	}

	var topFields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &topFields)
	var settingsFields map[string]json.RawMessage
	if sRaw, ok := topFields["settings"]; ok {
		_ = json.Unmarshal(sRaw, &settingsFields)
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	var settings domain.TemplateSettings
	if hasSource {
		p, err := w.profile(strings.TrimSpace(*in.FromProfileID))
		if err != nil {
			return nil, err
		}
		if p.Purging {
			return nil, fail("profile_purging", "Profile is being permanently deleted.", 409)
		}
		settings = templateFromProfile(p)
	} else {
		settings = *in.Settings
	}
	if err := w.validateTemplateSettings(&settings, settingsFields); err != nil {
		return nil, err
	}

	ts := now()
	t := domain.Template{
		ID:        newID(),
		Name:      strings.TrimSpace(*in.Name),
		Settings:  settings,
		CreatedAt: ts,
		UpdatedAt: ts,
	}
	if err := w.store.Set("template", t.ID, t, nil); err != nil {
		return nil, err
	}
	return &t, nil
}

func (w *Workspace) updateTemplate(id string, raw json.RawMessage) (*domain.Template, error) {
	var in domain.TemplateInput
	if err := strict(raw, &in); err != nil {
		return nil, err
	}
	if in.FromProfileID != nil {
		return nil, fail("validation_error", "fromProfileId is only supported on template.create.", 400)
	}
	var topFields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &topFields)
	var settingsFields map[string]json.RawMessage
	if sRaw, ok := topFields["settings"]; ok {
		_ = json.Unmarshal(sRaw, &settingsFields)
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	t, err := get[domain.Template](w.store, "template", id, "Template not found.")
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || domain.UTF16Len(name) > 100 {
			return nil, fail("validation_error", "Template name must be 1 to 100 characters.", 400)
		}
		t.Name = name
	}
	if in.Settings != nil {
		copyPtr(&t.Settings.Engine, in.Settings.Engine)
		copyPtr(&t.Settings.Viewport, in.Settings.Viewport)
		copyPtr(&t.Settings.Locale, in.Settings.Locale)
		copyPtr(&t.Settings.Timezone, in.Settings.Timezone)
		copyPtr(&t.Settings.Interaction, in.Settings.Interaction)
		copyPtr(&t.Settings.HardwareMode, in.Settings.HardwareMode)
		copyPtr(&t.Settings.BehaviorMode, in.Settings.BehaviorMode)
		if _, hasPersona := settingsFields["persona"]; hasPersona || in.Settings.Persona != nil {
			t.Settings.Persona = clonePersonaPolicy(in.Settings.Persona)
		}
		if _, present := settingsFields["pageLoading"]; present {
			t.Settings.PageLoading = in.Settings.PageLoading
		}
		copyPtr(&t.Settings.StartURL, in.Settings.StartURL)
		copyPtr(&t.Settings.StrictProxy, in.Settings.StrictProxy)
		if in.Settings.Tags != nil {
			t.Settings.Tags = append([]string{}, in.Settings.Tags...)
		}
		if _, hasGroup := settingsFields["groupId"]; hasGroup || in.Settings.GroupID != nil {
			t.Settings.GroupID = in.Settings.GroupID
		}
		if _, hasGeo := settingsFields["geolocation"]; hasGeo || in.Settings.Geolocation != nil {
			if in.Settings.Geolocation == nil {
				t.Settings.Geolocation = nil
			} else {
				g := *in.Settings.Geolocation
				t.Settings.Geolocation = &g
			}
		}
	}
	if err := w.validateTemplateSettings(&t.Settings, settingsFields); err != nil {
		return nil, err
	}
	t.UpdatedAt = now()
	if err := w.store.Set("template", id, t, nil); err != nil {
		return nil, err
	}
	return &t, nil
}

func (w *Workspace) deleteTemplate(id string) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if _, err := get[domain.Template](w.store, "template", id, "Template not found."); err != nil {
		return err
	}
	return w.store.Remove("template", id)
}

func copyPtr[T any](dst **T, src *T) {
	if src != nil {
		v := *src
		*dst = &v
	}
}

func (w *Workspace) instantiateTemplate(c domain.Command, principal domain.Principal) (domain.CommandData, error) {
	var payload struct {
		Count int `json:"count"`
	}
	if err := strict(c.Input, &payload); err != nil {
		return domain.CommandData{}, err
	}
	if payload.Count < 1 || payload.Count > 100 {
		return domain.CommandData{}, fail("validation_error", "Template instantiation count must be between 1 and 100.", 400)
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		return domain.CommandData{}, e
	} else if retry != nil {
		return w.taskRequestResult(*retry)
	}

	tpl, err := get[domain.Template](w.store, "template", c.TemplateID, "Template not found.")
	if err != nil {
		return domain.CommandData{}, err
	}
	var existing []domain.Profile
	if err := w.store.List("profile", &existing); err != nil {
		return domain.CommandData{}, err
	}
	usedNames := make(map[string]bool, len(existing))
	usedSeeds := make(map[int]bool, len(existing))
	for _, p := range existing {
		usedNames[strings.ToLower(p.Name)] = true
		usedSeeds[p.Seed] = true
	}

	wsSettings, _ := w.settings()
	created := make([]domain.Profile, 0, payload.Count)
	createdDirs := make([]string, 0, payload.Count)
	createdIDs := make([]string, 0, payload.Count)
	ts := now()
	nextNum := 1

	for i := 0; i < payload.Count; i++ {
		name := numberedTemplateName(tpl.Name, nextNum)
		for usedNames[strings.ToLower(name)] {
			nextNum++
			name = numberedTemplateName(tpl.Name, nextNum)
		}
		usedNames[strings.ToLower(name)] = true
		nextNum++

		s := seed()
		for usedSeeds[s] {
			s = seed()
		}
		usedSeeds[s] = true

		p := domain.Profile{
			ID:           newID(),
			Name:         name,
			Tags:         append([]string{}, tpl.Settings.Tags...),
			Color:        theme.ProfileDefault(),
			Engine:       wsSettings.DefaultEngine,
			Locale:       "en-US",
			Timezone:     "UTC",
			Viewport:     domain.Viewport{Width: 1365, Height: 900},
			Seed:         s,
			Interaction:  wsSettings.DefaultInteraction,
			HardwareMode: wsSettings.DefaultHardwareMode,
			BehaviorMode: wsSettings.DefaultBehaviorMode,
			StartURL:     "about:blank",
			GroupID:      tpl.Settings.GroupID,
			IdentitySources: &domain.IdentityProvenance{
				Locale:   "manual",
				Timezone: "manual",
			},
			AllowUnattendedWrites: false,
			CreatedAt:             ts,
			UpdatedAt:             ts,
		}
		setIf(&p.Engine, tpl.Settings.Engine)
		setIf(&p.Viewport, tpl.Settings.Viewport)
		setIf(&p.Locale, tpl.Settings.Locale)
		setIf(&p.Timezone, tpl.Settings.Timezone)
		setIf(&p.Interaction, tpl.Settings.Interaction)
		setIf(&p.HardwareMode, tpl.Settings.HardwareMode)
		setIf(&p.BehaviorMode, tpl.Settings.BehaviorMode)
		if tpl.Settings.Persona != nil {
			p.Persona = clonePersonaPolicy(tpl.Settings.Persona)
		}
		p.PageLoading = tpl.Settings.PageLoading
		if !p.Engine.IsNative() && tpl.Settings.HardwareMode == nil && p.HardwareMode == domain.HardwareSameClass {
			p.HardwareMode = domain.HardwareNative
		}
		setIf(&p.StartURL, tpl.Settings.StartURL)
		setIf(&p.StrictProxy, tpl.Settings.StrictProxy)
		if tpl.Settings.Geolocation != nil {
			g := *tpl.Settings.Geolocation
			p.Geolocation = &g
		}
		cleanupCreated := func() {
			for _, d := range createdDirs {
				_ = os.RemoveAll(d)
			}
		}
		var canonicalErr error
		p.Timezone, canonicalErr = domain.CanonicalTimezone(p.Timezone)
		if canonicalErr != nil {
			cleanupCreated()
			return domain.CommandData{}, fail("invalid_locale", canonicalErr.Error(), 400)
		}
		if err := validateProfile(p); err != nil {
			cleanupCreated()
			return domain.CommandData{}, err
		}
		dir := filepath.Join(w.dataDir, "profiles", p.ID)
		if err := os.Mkdir(dir, 0700); err != nil {
			cleanupCreated()
			return domain.CommandData{}, err
		}
		createdDirs = append(createdDirs, dir)
		created = append(created, p)
		createdIDs = append(createdIDs, p.ID)
	}

	err = w.store.Transaction(func(tx *store.Tx) error {
		for _, p := range created {
			if e := tx.Set("profile", p.ID, p, new("")); e != nil {
				return e
			}
		}
		return w.saveTaskRequestLocked(tx, c, principal, taskRequest{InstantiatedIDs: createdIDs})
	})
	if err != nil {
		for _, d := range createdDirs {
			_ = os.RemoveAll(d)
		}
		return domain.CommandData{}, err
	}
	return domain.CommandData{Profiles: created}, nil
}
