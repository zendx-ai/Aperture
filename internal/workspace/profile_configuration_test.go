package workspace_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestProfileConfigurationRejectsAmbiguousFields(t *testing.T) {
	for _, input := range []string{
		`{"name":"First","name":"Second"}`,
		`{"name":"First","na\u006de":"Second"}`,
		`{"name":"First","startUlr":"about:blank"}`,
		`{"name":"First","notes":null}`,
		`{"name":"First","Name":"Second"}`,
		`{"name":"First","naMe":"Second"}`,
		`{"name":"First","viewport":{"width":800,"height":600,"width":900}}`,
		`{"name":"First","viewport":{"Width":800,"height":600}}`,
		`{"name":"First","startURL":"about:blank"}`,
		`{"name":"First","groupID":""}`,
	} {
		t.Run(input, func(t *testing.T) {
			w, err := workspace.New(t.TempDir(), newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			original := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Original", "notes": "Keep"})}, human).Data.Profile
			for _, commandType := range []string{"profile.create", "profile.update"} {
				_, err = w.Execute(context.Background(), domain.Command{Type: commandType, ProfileID: map[string]string{"profile.update": original.ID}[commandType], Input: json.RawMessage(input)}, human)
				if code(err) != "validation_error" {
					t.Errorf("%s accepted ambiguous input: %v", commandType, err)
				}
			}
			state, err := w.StateFor(context.Background(), human)
			if err != nil {
				t.Fatal(err)
			}
			if len(state.Profiles) != 1 || !reflect.DeepEqual(state.Profiles[0], *original) {
				t.Fatal("rejected configuration changed profiles")
			}
		})
	}
}

func TestProfileConfigurationRoundTripAndOmittedFields(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	group := run(t, w, domain.Command{Type: "group.create", Input: raw(map[string]any{"name": "Group", "color": "#2b6cb0"})}, human).Data.Group
	first := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"groupId": group.ID, "name": "First", "notes": "Keep", "tags": []string{"work"}, "viewport": map[string]int{"width": 900, "height": 700}, "startUrl": "https://example.test/"})}, human).Data.Profile
	other := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Other"})}, human).Data.Profile
	updated := run(t, w, domain.Command{Type: "profile.update", ProfileID: first.ID, Input: raw(map[string]any{"name": "Renamed"})}, human).Data.Profile
	if updated.Name != "Renamed" || updated.Notes != first.Notes || !reflect.DeepEqual(updated.Tags, first.Tags) || updated.Viewport != first.Viewport || updated.StartURL != first.StartURL || !reflect.DeepEqual(updated.GroupID, first.GroupID) {
		t.Fatal("partial update lost omitted fields")
	}
	cleared := run(t, w, domain.Command{Type: "profile.update", ProfileID: first.ID, Input: raw(map[string]any{"groupId": nil, "tags": []string{}})}, human).Data.Profile
	if cleared.GroupID != nil || len(cleared.Tags) != 0 || cleared.Notes != first.Notes || cleared.Viewport != first.Viewport {
		t.Fatal("clearable settings or omitted fields changed")
	}
	state, err := w.StateFor(context.Background(), human)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range state.Profiles {
		if p.ID == other.ID && !reflect.DeepEqual(p, *other) {
			t.Fatal("update changed another profile")
		}
	}
}
