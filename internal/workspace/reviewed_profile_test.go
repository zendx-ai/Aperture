package workspace_test

import (
	"encoding/json"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestReviewedProfileRejectsStaleCommandsBeforeEffects(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	px := run(t, w, domain.Command{Type: "proxy.create", RequestID: "gateway", Input: raw(map[string]any{"name": "Office", "server": "http://127.0.0.1:9"})}, human).Data.Proxy
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Reviewed", "proxyId": px.ID})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Read", "config": taskConfig(p.ID)})}, human).Data.Task
	review := map[string]any{"id": p.ID, "updatedAt": p.UpdatedAt, "proxyId": px.ID, "proxyRevision": px.Revision}
	decode := func(cmd map[string]any) domain.Command {
		t.Helper()
		cmd["expectedProfile"] = review
		var c domain.Command
		if err := json.Unmarshal(raw(cmd), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	update := map[string]any{"type": "profile.update", "profileId": p.ID, "input": map[string]any{"name": "Updated"}}
	reject := func() {
		t.Helper()
		for _, cmd := range []map[string]any{
			update,
			{"type": "session.start", "profileId": p.ID},
			{"type": "run.start", "taskId": task.ID, "requestId": "start", "input": map[string]any{"taskRevision": task.Revision}},
		} {
			if _, err := w.Execute(t.Context(), decode(cmd), human); code(err) != "profile_changed" {
				t.Fatalf("%s allowed stale review: %v", cmd["type"], err)
			}
		}
		state, err := w.State(t.Context())
		if err != nil || len(browser.launches) > 0 || state.RunCount != 0 || state.Profiles[0].Name != p.Name {
			t.Fatal("stale command had an effect")
		}
	}
	changed := run(t, w, domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: raw(map[string]any{"port": 10})}, human).Data.Proxy
	reject()
	review["proxyRevision"] = changed.Revision
	p = run(t, w, decode(update), human).Data.Profile
	if review["updatedAt"] == p.UpdatedAt {
		t.Fatal("an immediate edit must invalidate a previous review")
	}
	reject()
	review["updatedAt"] = p.UpdatedAt
	update["input"] = map[string]any{"proxyId": nil}
	p = run(t, w, decode(update), human).Data.Profile
	review = map[string]any{"id": p.ID, "updatedAt": p.UpdatedAt}
	opened := run(t, w, decode(map[string]any{"type": "session.start", "profileId": p.ID}), human).Data.Session
	if opened == nil || len(browser.launches) != 1 {
		t.Fatal("a current review should be accepted")
	}
}

func TestReviewedRunOwnsOneConnectionSnapshot(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	held := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Occupy slot"})}, human).Data.Profile
	run(t, w, domain.Command{Type: "session.start", ProfileID: held.ID}, human)
	proxy := run(t, w, domain.Command{Type: "proxy.create", RequestID: "gw", Input: raw(map[string]any{"name": "Fixture", "server": "http://127.0.0.1:1234"})}, human).Data.Proxy
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Review", "proxyId": proxy.ID})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "reviewed-recipe", Input: raw(map[string]any{"name": "Test", "config": taskConfig(profile.ID)})}, human).Data.Task
	edited := make(chan struct{})
	var editErr error
	workspace.SetReviewedRunScheduleForTest(w, func() {
		defer close(edited)
		_, editErr = w.Execute(t.Context(), domain.Command{Type: "proxy.update", ProxyID: proxy.ID, Input: raw(map[string]any{"port": 1235}), OmitState: true}, human)
	}, edited)
	review := &domain.ExpectedProfile{ID: profile.ID, UpdatedAt: profile.UpdatedAt, ProxyID: proxy.ID, ProxyRevision: proxy.Revision}
	queued := run(t, w, domain.Command{Type: "run.start", RequestID: "voice-1", TaskID: task.ID, Input: raw(map[string]any{"taskRevision": task.Revision}), ExpectedProfile: review}, human).Data.Run
	awaitAuthority(t, edited, "concurrent edit")
	if editErr != nil {
		t.Fatal(editErr)
	}
	if queued.Identity.ProxyRevision != review.ProxyRevision {
		t.Fatal("the run adopted the concurrent edit instead of the reviewed connection")
	}
}

func TestReviewedRunRejectsProfileOpenedAfterReview(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Review"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Test", "config": taskConfig(profile.ID)})}, human).Data.Task
	review := &domain.ExpectedProfile{ID: profile.ID, UpdatedAt: profile.UpdatedAt}
	run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
	start := domain.Command{Type: "run.start", RequestID: "voice-2", TaskID: task.ID, ExpectedProfile: review}
	if _, e := w.Execute(t.Context(), start, human); code(e) != "profile_busy" {
		t.Fatalf("expected a stopped profile: %v", e)
	}
	start.ExpectedProfile = nil
	start.RequestID = "normal-queue"
	if r := run(t, w, start, human).Data.Run; r == nil || r.Status != "queued" {
		t.Fatal("ordinary queue behavior changed")
	}
}
