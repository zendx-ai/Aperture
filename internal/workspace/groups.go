package workspace

import (
	"encoding/json"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/theme"
)

func normalizeTags(tags []string) ([]string, error) {
	clean := dedup(tags)
	if len(clean) > 30 {
		return nil, fail("validation_error", "At most 30 tags are supported per profile.", 400)
	}
	for _, tag := range clean {
		if strings.TrimSpace(tag) == "" || domain.UTF16Len(tag) > 50 {
			return nil, fail("validation_error", "Each tag must be 1 to 50 characters.", 400)
		}
	}
	return clean, nil
}

func validateGroupFields(name, color string) (string, string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || domain.UTF16Len(trimmed) > 100 {
		return "", "", fail("validation_error", "Group name must be 1 to 100 characters.", 400)
	}
	if color == "" {
		color = theme.ProfileDefault()
	}
	if !colorPattern.MatchString(color) {
		return "", "", fail("validation_error", "Group color must be a #RRGGBB hex value.", 400)
	}
	return trimmed, color, nil
}

func (w *Workspace) createGroup(raw json.RawMessage) (*domain.Group, error) {
	var in domain.GroupInput
	if err := strict(raw, &in); err != nil {
		return nil, err
	}
	if in.Name == nil {
		return nil, fail("validation_error", "Group name is required.", 400)
	}
	color := theme.ProfileDefault()
	if in.Color != nil {
		color = *in.Color
	}
	name, cleanColor, err := validateGroupFields(*in.Name, color)
	if err != nil {
		return nil, err
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	var existing []domain.Group
	if err := w.store.List("group", &existing); err != nil {
		return nil, err
	}
	order := len(existing)
	if in.Order != nil {
		order = *in.Order
	}
	g := domain.Group{
		ID:    newID(),
		Name:  name,
		Color: cleanColor,
		Order: order,
	}
	if err := w.store.Set("group", g.ID, g, nil); err != nil {
		return nil, err
	}
	return &g, nil
}

func (w *Workspace) updateGroup(id string, raw json.RawMessage) (*domain.Group, error) {
	var in domain.GroupInput
	if err := strict(raw, &in); err != nil {
		return nil, err
	}
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	g, err := get[domain.Group](w.store, "group", id, "Group not found.")
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		g.Name = *in.Name
	}
	if in.Color != nil {
		g.Color = *in.Color
	}
	if in.Order != nil {
		g.Order = *in.Order
	}
	name, color, err := validateGroupFields(g.Name, g.Color)
	if err != nil {
		return nil, err
	}
	g.Name = name
	g.Color = color
	if err := w.store.Set("group", id, g, nil); err != nil {
		return nil, err
	}
	return &g, nil
}

func (w *Workspace) deleteGroup(id string) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()

	if _, err := get[domain.Group](w.store, "group", id, "Group not found."); err != nil {
		return err
	}
	var profiles []domain.Profile
	if err := w.store.List("profile", &profiles); err != nil {
		return err
	}
	var templates []domain.Template
	if err := w.store.List("template", &templates); err != nil {
		return err
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		for _, p := range profiles {
			if p.GroupID != nil && *p.GroupID == id {
				p.GroupID = nil
				p.UpdatedAt = now()
				if err := tx.Set("profile", p.ID, p, nil); err != nil {
					return err
				}
			}
		}
		for _, t := range templates {
			if t.Settings.GroupID != nil && *t.Settings.GroupID == id {
				t.Settings.GroupID = nil
				t.UpdatedAt = now()
				if err := tx.Set("template", t.ID, t, nil); err != nil {
					return err
				}
			}
		}
		return tx.Remove("group", id)
	})
}
