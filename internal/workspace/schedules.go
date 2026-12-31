package workspace

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func (w *Workspace) listSchedules() ([]domain.Schedule, error) {
	var schedules []domain.Schedule
	if err := w.store.List("schedule", &schedules); err != nil {
		return nil, err
	}
	sort.Slice(schedules, func(i, j int) bool { return schedules[i].CreatedAt < schedules[j].CreatedAt })
	return schedules, nil
}

func (w *Workspace) saveSchedule(c domain.Command, p domain.Principal) (*domain.Schedule, error) {
	if retry, e := w.taskRetry(c, p); e != nil {
		return nil, e
	} else if retry != nil {
		data, err := w.taskRequestResult(*retry)
		return data.Schedule, err
	}
	var in struct {
		ID              string                  `json:"id,omitempty"`
		Name            string                  `json:"name"`
		TaskID          string                  `json:"taskId"`
		TaskRevision    *int                    `json:"taskRevision,omitempty"`
		ExpectedProfile *domain.ExpectedProfile `json:"expectedProfile,omitempty"`
		RRule           string                  `json:"rrule"`
		Timezone        string                  `json:"timezone"`
		JitterSeconds   int                     `json:"jitterSeconds,omitempty"`
		MissedRunPolicy string                  `json:"missedRunPolicy,omitempty"`
		Enabled         *bool                   `json:"enabled,omitempty"`
	}
	if err := strict(c.Input, &in); err != nil {
		return nil, fail("validation_error", "Provide name, taskId, rrule, and timezone.", 400)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 120 {
		return nil, fail("validation_error", "Schedule name must be 1 to 120 characters.", 400)
	}
	rule, err := parseRRule(in.RRule)
	if err != nil {
		return nil, fail("validation_error", err.Error(), 400)
	}
	tz := strings.TrimSpace(in.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fail("validation_error", "Invalid IANA timezone: "+tz, 400)
	}
	if in.JitterSeconds < 0 || in.JitterSeconds > 3600 {
		return nil, fail("validation_error", "jitterSeconds must be between 0 and 3600.", 400)
	}
	policy := in.MissedRunPolicy
	if policy == "" {
		policy = "skip"
	}
	if policy != "skip" && policy != "run-once" && policy != "catch-up-latest" {
		return nil, fail("validation_error", "missedRunPolicy must be skip, run-once, or catch-up-latest.", 400)
	}
	task, err := w.task(in.TaskID)
	if err != nil {
		return nil, err
	}
	if task.Archived {
		return nil, fail("task_archived", "Restore this task before scheduling it.", 409)
	}
	rev := task.Revision
	if in.TaskRevision != nil {
		if *in.TaskRevision < 1 || *in.TaskRevision != task.Revision {
			return nil, fail("task_revision_conflict", "Task revision changed; review the latest revision.", 409)
		}
		rev = *in.TaskRevision
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	id := strings.TrimSpace(in.ID)
	nowTime := w.nowTime()
	createdAt := nowTime.UTC().Format(time.RFC3339Nano)
	anchor := nowTime
	runCount := 0
	if id != "" {
		if existing, gErr := get[domain.Schedule](w.store, "schedule", id, "Schedule not found."); gErr == nil {
			createdAt = existing.CreatedAt
			if existing.RRule == strings.TrimSpace(in.RRule) {
				runCount = existing.RunCount
			}
			if parsed, pErr := time.Parse(time.RFC3339Nano, existing.CreatedAt); pErr == nil {
				anchor = parsed
			}
		}
	} else {
		id = newID()
	}
	var nextPtr *string
	if enabled && (rule.count == 0 || runCount < rule.count) {
		if next, ok := nextRRuleOccurrenceAnchored(rule, loc, anchor, nowTime); ok {
			jittered := applyScheduleJitter(id, next, in.JitterSeconds)
			s := jittered.UTC().Format(time.RFC3339Nano)
			nextPtr = &s
		}
	}
	sched := domain.Schedule{
		ID:              id,
		Name:            name,
		TaskID:          task.ID,
		TaskRevision:    rev,
		ExpectedProfile: in.ExpectedProfile,
		RRule:           strings.TrimSpace(in.RRule),
		Timezone:        tz,
		JitterSeconds:   in.JitterSeconds,
		MissedRunPolicy: policy,
		Enabled:         enabled,
		NextRunAt:       nextPtr,
		RunCount:        runCount,
		CreatedAt:       createdAt,
		UpdatedAt:       now(),
	}
	if err := w.store.Transaction(func(tx *store.Tx) error {
		if err := tx.Set("schedule", sched.ID, sched, nil); err != nil {
			return err
		}
		if c.RequestID != "" {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{ScheduleID: sched.ID})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return &sched, nil
}

func (w *Workspace) setScheduleEnabled(c domain.Command, p domain.Principal) (*domain.Schedule, error) {
	if c.Enabled == nil {
		return nil, fail("validation_error", "enabled is required.", 400)
	}
	if retry, e := w.taskRetry(c, p); e != nil {
		return nil, e
	} else if retry != nil {
		data, err := w.taskRequestResult(*retry)
		return data.Schedule, err
	}
	id, enabled := c.ID, *c.Enabled
	var sched domain.Schedule
	err := w.store.Transaction(func(tx *store.Tx) error {
		ok, err := tx.Get("schedule", id, &sched)
		if err != nil {
			return err
		}
		if !ok {
			return fail("not_found", "Schedule not found.", 404)
		}
		sched.Enabled = enabled
		sched.UpdatedAt = now()
		if enabled {
			rule, err := parseRRule(sched.RRule)
			if err != nil {
				return err
			}
			loc, err := time.LoadLocation(sched.Timezone)
			if err != nil {
				return err
			}
			anchor := w.nowTime()
			if parsed, pErr := time.Parse(time.RFC3339Nano, sched.CreatedAt); pErr == nil {
				anchor = parsed
			}
			if rule.count > 0 && sched.RunCount >= rule.count {
				sched.NextRunAt = nil
			} else if next, ok := nextRRuleOccurrenceAnchored(rule, loc, anchor, w.nowTime()); ok {
				s := applyScheduleJitter(sched.ID, next, sched.JitterSeconds).UTC().Format(time.RFC3339Nano)
				sched.NextRunAt = &s
			}
		} else {
			sched.NextRunAt = nil
		}
		if err := tx.Set("schedule", sched.ID, sched, nil); err != nil {
			return err
		}
		if c.RequestID != "" {
			return w.saveTaskRequestLocked(tx, c, p, taskRequest{ScheduleID: sched.ID})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &sched, nil
}

func (w *Workspace) deleteSchedule(id string) error {
	if _, err := get[domain.Schedule](w.store, "schedule", id, "Schedule not found."); err != nil {
		return err
	}
	return w.store.Remove("schedule", id)
}

func (w *Workspace) profileHasActiveRun(profileID string) bool {
	runs, err := w.store.ActiveRuns()
	if err != nil {
		return false
	}
	for _, r := range runs {
		if r.Config.ProfileID == profileID && (r.Status == domain.RunQueued || r.Status == domain.RunRunning) {
			return true
		}
	}
	return false
}

func (w *Workspace) updateScheduleIfPresent(id string, requireEnabled bool, mutate func(*domain.Schedule)) error {
	return w.store.Transaction(func(tx *store.Tx) error {
		var cur domain.Schedule
		ok, err := tx.Get("schedule", id, &cur)
		if err != nil || !ok {
			return err
		}
		if requireEnabled && !cur.Enabled {
			return nil
		}
		mutate(&cur)
		return tx.Set("schedule", cur.ID, cur, nil)
	})
}

func (w *Workspace) triggerScheduleNow(ctx context.Context, id, reqID string, p domain.Principal) (*domain.Run, error) {
	sched, err := get[domain.Schedule](w.store, "schedule", id, "Schedule not found.")
	if err != nil {
		return nil, err
	}
	task, err := w.task(sched.TaskID)
	if err != nil {
		return nil, err
	}
	if w.profileHasActiveRun(task.Config.ProfileID) {
		return nil, fail("profile_busy", "Another run is already queued or running for this profile.", 409)
	}
	w.runMu.Lock()
	data, err := w.enqueueRunLocked(domain.Command{
		Type:            "run.start",
		TaskID:          sched.TaskID,
		ExpectedProfile: sched.ExpectedProfile,
		RequestID:       reqID,
		Input:           scheduleRevisionJSON(sched.TaskRevision),
	}, p)
	w.runMu.Unlock()
	if err != nil {
		code := asError(err).Code
		ts := now()
		if uErr := w.updateScheduleIfPresent(sched.ID, false, func(cur *domain.Schedule) {
			cur.LastStatus = "blocked"
			cur.LastSkipReason = code
			cur.UpdatedAt = ts
		}); uErr != nil {
			return nil, uErr
		}
		return nil, err
	}
	ts := now()
	var runID string
	if data.Run != nil {
		runID = data.Run.ID
	}
	if uErr := w.updateScheduleIfPresent(sched.ID, false, func(cur *domain.Schedule) {
		cur.LastRunAt = &ts
		cur.LastStatus = "queued"
		cur.LastSkipReason = ""
		if runID != "" {
			cur.LastRunID = runID
		}
		cur.UpdatedAt = ts
	}); uErr != nil {
		return nil, uErr
	}
	return data.Run, nil
}

// TickSchedules evaluates all enabled schedules against nowTime. Missed slots
// after sleep/downtime either skip cleanly or fire at most one catch-up run
// strictly bound to the saved TaskRevision and ExpectedProfile.
func (w *Workspace) TickSchedules(ctx context.Context, nowTime time.Time) (int, error) {
	_ = ctx
	schedules, err := w.listSchedules()
	if err != nil {
		return 0, err
	}
	triggered := 0
	for _, sched := range schedules {
		if !sched.Enabled || sched.NextRunAt == nil || *sched.NextRunAt == "" {
			continue
		}
		due, err := time.Parse(time.RFC3339Nano, *sched.NextRunAt)
		if err != nil {
			continue
		}
		if nowTime.Before(due) {
			continue
		}
		rule, rErr := parseRRule(sched.RRule)
		loc, lErr := time.LoadLocation(sched.Timezone)
		if rErr != nil || lErr != nil {
			ts := now()
			if uErr := w.updateScheduleIfPresent(sched.ID, true, func(cur *domain.Schedule) {
				cur.Enabled = false
				cur.LastStatus = "blocked"
				cur.LastSkipReason = "invalid_schedule"
				cur.UpdatedAt = ts
			}); uErr != nil {
				return triggered, uErr
			}
			continue
		}
		if rule.count > 0 && sched.RunCount >= rule.count {
			ts := nowTime.UTC().Format(time.RFC3339Nano)
			if uErr := w.updateScheduleIfPresent(sched.ID, true, func(cur *domain.Schedule) {
				cur.Enabled = false
				cur.NextRunAt = nil
				cur.LastStatus = "completed"
				cur.LastSkipReason = "count_reached"
				cur.UpdatedAt = ts
			}); uErr != nil {
				return triggered, uErr
			}
			continue
		}
		anchor := due
		if parsed, pErr := time.Parse(time.RFC3339Nano, sched.CreatedAt); pErr == nil {
			anchor = parsed
		}
		var nextPtr *string
		if next, ok := nextRRuleOccurrenceAnchored(rule, loc, anchor, nowTime); ok {
			s := applyScheduleJitter(sched.ID, next, sched.JitterSeconds).UTC().Format(time.RFC3339Nano)
			nextPtr = &s
		}

		// Determine if we were asleep past more than one occurrence window.
		missedMultiple := false
		if second, ok := nextRRuleOccurrenceAnchored(rule, loc, anchor, due); ok && !nowTime.Before(second) {
			missedMultiple = true
		}
		if missedMultiple && sched.MissedRunPolicy == "skip" {
			ts := now()
			if uErr := w.updateScheduleIfPresent(sched.ID, true, func(cur *domain.Schedule) {
				cur.NextRunAt = nextPtr
				cur.LastStatus = "skipped"
				cur.LastSkipReason = "missed_skipped"
				cur.UpdatedAt = ts
			}); uErr != nil {
				return triggered, uErr
			}
			continue
		}

		task, tErr := w.task(sched.TaskID)
		if tErr != nil {
			ts := now()
			if uErr := w.updateScheduleIfPresent(sched.ID, true, func(cur *domain.Schedule) {
				cur.NextRunAt = nextPtr
				cur.LastStatus = "blocked"
				cur.LastSkipReason = "task_unavailable"
				cur.UpdatedAt = ts
			}); uErr != nil {
				return triggered, uErr
			}
			continue
		}
		if w.profileHasActiveRun(task.Config.ProfileID) {
			ts := now()
			if uErr := w.updateScheduleIfPresent(sched.ID, true, func(cur *domain.Schedule) {
				cur.NextRunAt = nextPtr
				cur.LastStatus = "skipped"
				cur.LastSkipReason = "profile_busy"
				cur.UpdatedAt = ts
			}); uErr != nil {
				return triggered, uErr
			}
			continue
		}

		slotKey := "sched:" + sched.ID + ":" + due.UTC().Format("20060102T150405Z")
		schedPrincipal := domain.Principal{Kind: "agent", ID: "schedule:" + sched.ID, CredentialID: "schedule:" + sched.ID}
		w.runMu.Lock()
		data, qErr := w.enqueueRunLocked(domain.Command{
			Type:            "run.start",
			TaskID:          sched.TaskID,
			ExpectedProfile: sched.ExpectedProfile,
			RequestID:       slotKey,
			Input:           scheduleRevisionJSON(sched.TaskRevision),
		}, schedPrincipal)
		w.runMu.Unlock()
		ts := nowTime.UTC().Format(time.RFC3339Nano)
		var runID string
		if qErr == nil {
			triggered++
			if data.Run != nil {
				runID = data.Run.ID
			}
		}
		if uErr := w.updateScheduleIfPresent(sched.ID, true, func(cur *domain.Schedule) {
			cur.NextRunAt = nextPtr
			cur.UpdatedAt = ts
			if qErr != nil {
				cur.LastStatus = "blocked"
				cur.LastSkipReason = asError(qErr).Code
				return
			}
			cur.RunCount++
			cur.LastRunAt = &ts
			cur.LastStatus = "queued"
			cur.LastSkipReason = ""
			if runID != "" {
				cur.LastRunID = runID
			}
			if rule.count > 0 && cur.RunCount >= rule.count {
				cur.Enabled = false
				cur.NextRunAt = nil
			}
		}); uErr != nil {
			return triggered, uErr
		}
	}
	return triggered, nil
}

func scheduleRevisionJSON(rev int) json.RawMessage {
	b, _ := json.Marshal(map[string]int{"taskRevision": rev})
	return b
}
