package workspace

import (
	"context"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestRRuleAnchoredOccurrenceAvoidsLateTickDrift(t *testing.T) {
	rule, err := parseRRule("FREQ=MINUTELY;INTERVAL=10")
	if err != nil {
		t.Fatal(err)
	}
	anchor := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	lateNow := time.Date(2026, 5, 1, 12, 13, 0, 0, time.UTC)
	got, ok := nextRRuleOccurrenceAnchored(rule, time.UTC, anchor, lateNow)
	if !ok {
		t.Fatal("expected next occurrence")
	}
	want := time.Date(2026, 5, 1, 12, 20, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("anchored occurrence = %v, want %v", got, want)
	}
}

func TestScheduleHonorsCountAndSkipsDeletedOrDisabledUpdates(t *testing.T) {
	w, err := New(t.TempDir(), wave3StubRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	ctx := context.Background()
	humanPrincipal := domain.Principal{Kind: "human", ID: "local-user"}
	profRes, err := w.Execute(ctx, domain.Command{
		Type:  "profile.create",
		Input: mustJSON(map[string]any{"name": "Sched Profile", "engine": "chromium"}),
	}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	taskRes, err := w.Execute(ctx, domain.Command{
		Type:      "task.save",
		RequestID: "task-sched-1",
		Input: mustJSON(map[string]any{
			"name":        "Daily check",
			"description": "Count-bounded schedule test",
			"config": domain.TaskConfig{
				Recipe:         domain.RecipeRef{Kind: "portal-collect", Version: 1},
				ProfileID:      profRes.Data.Profile.ID,
				Parameters:     map[string]string{},
				Source:         domain.SourceSpec{URL: "https://example.test/"},
				AllowedOrigins: []string{"https://example.test"},
				Limits:         domain.DefaultRunLimits(),
				InputMode:      "rules",
				Formats:        []string{"json"},
				Collection: domain.CollectionSpec{
					Rows:     "tr",
					Identity: []string{"id"},
					Fields: []domain.FieldSpec{{
						Name:      "id",
						Type:      "string",
						Required:  true,
						Normalize: "trim",
						Source:    domain.FieldSource{Selector: "td", Read: "text"},
					}},
					Next: domain.PaginationSpec{Kind: "none"},
				},
			},
		}),
	}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}

	schedRes, err := w.Execute(ctx, domain.Command{
		Type:      "schedule.save",
		RequestID: "sched-count-1",
		Input: mustJSON(map[string]any{
			"name":     "Once Only",
			"taskId":   taskRes.Data.Task.ID,
			"rrule":    "FREQ=MINUTELY;INTERVAL=1",
			"timezone": "UTC",
		}),
	}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	sched := *schedRes.Data.Schedule
	sched.RRule = "FREQ=MINUTELY;INTERVAL=1;COUNT=1"
	due := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
	sched.NextRunAt = &due
	if err := w.store.Set("schedule", sched.ID, sched, nil); err != nil {
		t.Fatal(err)
	}

	triggered, err := w.TickSchedules(ctx, time.Now().UTC())
	if err != nil || triggered != 1 {
		t.Fatalf("expected 1 triggered run, got %d err=%v", triggered, err)
	}
	updated, err := get[domain.Schedule](w.store, "schedule", sched.ID, "missing")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.NextRunAt != nil || updated.RunCount != 1 {
		t.Fatalf("COUNT=1 schedule should disable after first run: %+v", updated)
	}

	// updateScheduleIfPresent must not resurrect a disabled or deleted schedule.
	if err := w.updateScheduleIfPresent(sched.ID, true, func(cur *domain.Schedule) {
		cur.LastStatus = "wrong"
	}); err != nil {
		t.Fatal(err)
	}
	after, _ := get[domain.Schedule](w.store, "schedule", sched.ID, "missing")
	if after.LastStatus == "wrong" {
		t.Fatal("disabled schedule was overwritten")
	}
	if err := w.deleteSchedule(sched.ID); err != nil {
		t.Fatal(err)
	}
	if err := w.updateScheduleIfPresent(sched.ID, false, func(cur *domain.Schedule) {
		cur.LastStatus = "resurrected"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := get[domain.Schedule](w.store, "schedule", sched.ID, "missing"); err == nil {
		t.Fatal("deleted schedule was resurrected")
	}
}
