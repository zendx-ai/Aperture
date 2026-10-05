package workspace_test

import (
	"context"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestTaskSelectorsUseUTF16UnitsAndNameInvalidPath(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Selectors"})}, human).Data.Profile
	for _, test := range []struct {
		name, selector string
		valid          bool
	}{
		{"ascii", strings.Repeat("a", 4000), true},
		{"CJK", strings.Repeat("界", 4000), true},
		{"astral", strings.Repeat("🌿", 2000), true},
		{"over", strings.Repeat("🌿", 2001), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := taskConfig(profile.ID)
			config.Collection.Rows = test.selector
			_, err := w.Execute(context.Background(), domain.Command{Type: "task.save", RequestID: test.name, Input: raw(map[string]any{"name": "Selectors", "config": config})}, human)
			if test.valid && err != nil {
				t.Fatalf("4000 UTF-16 units rejected: %v", err)
			}
			if !test.valid && (code(err) != "validation_error" || err.Error() != "Task configuration is invalid at collection.rows.") {
				t.Fatalf("invalid selector diagnostic: %v", err)
			}
		})
	}
}

func TestTaskValidationNamesTheLimitPath(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Limits"})}, human).Data.Profile
	config := taskConfig(profile.ID)
	config.Limits.MaxPages = 0
	_, err = w.Execute(context.Background(), domain.Command{Type: "task.save", RequestID: "limit", Input: raw(map[string]any{"name": "Limits", "config": config})}, human)
	if code(err) != "validation_error" || err.Error() != "Task configuration is invalid at limits.maxPages." {
		t.Fatalf("invalid limit diagnostic: %v", err)
	}
}
