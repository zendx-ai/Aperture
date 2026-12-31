package workspace_test

import (
	"errors"
	"path/filepath"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"
)

// Workspaces can hold profiles from an engine that Aperture no longer ships.
// They must stay visible and removable, and never open in another browser.
func TestProfileOfRetiredEngineStaysReadableAndRemovable(t *testing.T) {
	dir := t.TempDir()
	open := func() *workspace.Workspace {
		w, err := workspace.New(dir, browser.New(dir))
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := open()
	profile := *run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Old engine", "seed": 2000})}, human).Data.Profile
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	profile.Engine = "native-fingerprint"
	err = errors.Join(db.Set("profile", profile.ID, profile, nil), db.Close())
	if err != nil {
		t.Fatal(err)
	}
	w = open()
	defer w.Close()
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Profiles) != 1 || state.Profiles[0].Engine != "native-fingerprint" || state.Profiles[0].Seed != 2000 {
		t.Fatalf("retired profile changed: %+v", state.Profiles)
	}
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
	var unavailable *workspace.Error
	if !errors.As(err, &unavailable) || unavailable.Code != "engine_unavailable" {
		t.Fatalf("retired engine start = %v", err)
	}
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: profile.ID}, human)
	run(t, w, domain.Command{Type: "profile.purge", ProfileID: profile.ID, RequestID: "purge-retired"}, human)
	if state, err = w.State(t.Context()); err != nil || len(state.Profiles) != 0 {
		t.Fatalf("retired profile was not removed: %v", err)
	}
}
