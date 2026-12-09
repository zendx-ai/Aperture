package workspace_test

import (
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScopedTaskRunPreservesProfileStartURL(t *testing.T) {
	b := &collectingBrowser{fakeBrowser: newFake()}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	startURL := "https://example.test/saved-start"
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Saved URL", "startUrl": startURL})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Collect", "config": taskConfig(profile.ID)})}, human).Data.Task
	r := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "run"}, human).Data.Run
	waitRun(t, w, r.ID, "completed")
	state := run(t, w, domain.Command{Type: "task.get", TaskID: task.ID}, human).State
	if state.Profiles[0].StartURL != startURL {
		t.Fatalf("saved Start URL changed: %q", state.Profiles[0].StartURL)
	}
}

func TestCleanLaunchFailuresSettleAndSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	b := &failingTaskLaunch{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, e := workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Fails"})}, human).Data.Profile
	for n := 0; n < 20; n++ {
		_, e = w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: p.ID}, human)
		if e == nil {
			t.Fatal("launch succeeded")
		}
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	original := map[string]domain.Session{}
	for _, s := range state.Sessions {
		var fields map[string]any
		encoded, _ := json.Marshal(s)
		json.Unmarshal(encoded, &fields)
		if s.Status != "stopped" || fields["failureReason"] == nil {
			t.Fatalf("unsettled failure: %s", encoded)
		}
		original[s.ID] = s
	}
	if len(original) != 20 {
		t.Fatalf("lost failures %d", len(original))
	}
	for n := 0; n < 2; n++ {
		w.Close()
		w, e = workspace.New(dir, b)
		if e != nil {
			t.Fatal(e)
		}
		state, e = w.State(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		for _, s := range state.Sessions {
			before, _ := json.Marshal(original[s.ID])
			after, _ := json.Marshal(s)
			if string(before) != string(after) {
				t.Fatalf("restart rewrote settled failure: %s / %s", before, after)
			}
		}
	}
	w.Close()
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	var id string
	for key := range original {
		id = key
		break
	}
	_, e = db.Exec(`UPDATE sessions SET status='crashed',data=json_set(json_remove(data,'$.failureReason'),'$.status','crashed','$.cleanupPending',json('true'),'$.stoppedAt',NULL,'$.attentionReason','Waiting for login') WHERE id=?`, id)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	retryBrowser := newFake()
	retryBrowser.stopFailure = true
	w, e = workspace.New(dir, retryBrowser)
	if e != nil {
		t.Fatal(e)
	}
	state, e = w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	for _, session := range state.Sessions {
		if session.ID == id && (session.FailureReason == nil || *session.FailureReason != "Workspace restarted before the browser session finished.") {
			t.Fatalf("unconfirmed recovery copied attention into failure: %+v", session)
		}
	}
	for n := 0; n < 2; n++ {
		w.Close()
		w, e = workspace.New(dir, retryBrowser)
		if e != nil {
			t.Fatal(e)
		}
		state, e = w.State(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		for _, session := range state.Sessions {
			if session.ID == id && (session.FailureReason == nil || *session.FailureReason != "Workspace restarted before the browser session finished." || !session.CleanupPending) {
				t.Fatalf("restart changed unconfirmed crash reason: %+v", session)
			}
		}
	}

	retryBrowser.stopFailure = false
	run(t, w, domain.Command{Type: "session.stop", SessionID: id}, human)

	run(t, w, domain.Command{Type: "profile.trash", ProfileID: p.ID}, human)
	run(t, w, domain.Command{Type: "profile.purge", ProfileID: p.ID, RequestID: "purge-stopped"}, human)
	w.Close()
	w, e = workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	state, e = w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	for _, s := range state.Sessions {
		if s.ProfileID == p.ID {
			t.Fatalf("deleted profile retains session: %+v", s)
		}
	}
}

func TestAttentionTruncationPreservesUnicode(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	// 496 bytes plus an emoji reaches the exact boundary; trailing marks must not split.
	for i, reason := range []string{strings.Repeat("界", 300), strings.Repeat("a", 496) + "😀e\u0301", strings.Repeat("a", 497) + "e\u0301界"} {
		result := run(t, w, domain.Command{Type: "session.attention", SessionID: q.Data.Session.ID, Reason: reason}, human)
		got := *result.Data.Session.AttentionReason
		expected := []string{strings.Repeat("界", 166), strings.Repeat("a", 496) + "😀", strings.Repeat("a", 497) + "e\u0301"}
		if got != expected[i] {
			t.Fatalf("truncation changed text: %q", got)
		}
		if !utf8.ValidString(got) || strings.ContainsRune(got, '\uFFFD') || len(got) > 500 {
			t.Fatalf("invalid truncation: %q", got)
		}
		run(t, w, domain.Command{Type: "session.resume", SessionID: q.Data.Session.ID}, human)
	}
}

func TestCheckpointRestoreRejectsInvalidName(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Checkpoint"})}, human).Data.Profile
	checkpoint := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: p.ID}, human).Data.Checkpoint
	for _, name := range []string{"", "   ", strings.Repeat("x", 101)} {
		var c domain.Command
		if e = json.Unmarshal(raw(map[string]any{"type": "checkpoint.restore", "checkpointId": checkpoint.ID, "name": name}), &c); e != nil {
			t.Fatal(e)
		}
		_, e = w.Execute(context.Background(), c, human)
		if code(e) != "validation_error" || !strings.Contains(e.Error(), "name") {
			t.Fatalf("invalid name: %v", e)
		}
	}
}
func TestArchivedTaskRepeatUsesHistoricalConfiguration(t *testing.T) {
	b := &collectingBrowser{fakeBrowser: newFake()}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Archived"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "task", Input: raw(map[string]any{"name": "Original", "config": taskConfig(p.ID)})}, human).Data.Task
	original := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "start"}, human).Data.Run
	waitRun(t, w, original.ID, "completed")
	config := task.Config
	config.Parameters = map[string]string{"query": "later revision"}
	run(t, w, domain.Command{Type: "task.save", RequestID: "edit", Input: raw(map[string]any{"id": task.ID, "name": "Updated", "expectedRevision": task.Revision, "config": config})}, human)
	run(t, w, domain.Command{Type: "task.archive", TaskID: task.ID, RequestID: "archive", Input: raw(map[string]any{"archived": true, "expectedRevision": task.Revision + 1})}, human)
	_, e = w.Execute(context.Background(), domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "archived-start"}, human)
	if code(e) != "task_archived" {
		t.Fatalf("archived start: %v", e)
	}
	repeated := run(t, w, domain.Command{Type: "run.repeat", RunID: original.ID, RequestID: "repeat"}, human).Data.Run
	encoded, _ := json.Marshal(repeated)
	var fields map[string]any
	json.Unmarshal(encoded, &fields)
	if fields["archivedSource"] != true || repeated.Config.Parameters["query"] != "000123中文" || repeated.TaskRevision != original.TaskRevision {
		t.Fatalf("repeat lost historical config: %s", encoded)
	}
	waitRun(t, w, repeated.ID, "completed")
	latest := run(t, w, domain.Command{Type: "task.get", TaskID: task.ID}, human).Data.Task
	run(t, w, domain.Command{Type: "task.archive", TaskID: task.ID, RequestID: "restore-task", Input: raw(map[string]any{"archived": false, "expectedRevision": latest.Revision})}, human)
	afterRestore := run(t, w, domain.Command{Type: "run.repeat", RunID: repeated.ID, RequestID: "repeat-restored"}, human).Data.Run
	if afterRestore.ArchivedSource {
		t.Fatal("restored Task's repeat still marked archivedSource")
	}
	if afterRestore.Config.Parameters["query"] != "000123中文" {
		t.Fatal("repeat lost historical configuration")
	}
	waitRun(t, w, afterRestore.ID, "completed")

}

func TestRecoveryFailureReasonDoesNotExposeAttentionCredentials(t *testing.T) {
	dir := t.TempDir()
	w, e := workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Private attention"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	w.Close()
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`UPDATE sessions SET status='crashed',data=json_set(data,'$.status','crashed','$.cleanupPending',json('true'),'$.stoppedAt',NULL,'$.attentionReason','Inspect https://private-user:private-password@example.test/') WHERE id=?`, s.ID)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	w, e = workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	encoded, _ := json.Marshal(state)
	if strings.Contains(string(encoded), "private-user") || strings.Contains(string(encoded), "private-password") {
		t.Fatalf("recovered failure leaked credentials: %s", encoded)
	}
}

func TestCrashReasonSurvivesStopRetry(t *testing.T) {
	b := newFake()
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Crash retry"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	b.closed = true
	b.stopFailure = true
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	reason := state.Sessions[0].FailureReason
	if reason == nil {
		t.Fatal("crash reason missing before cleanup")
	}
	b.stopFailure = false
	stopped := run(t, w, domain.Command{Type: "session.stop", SessionID: s.ID}, human).Data.Session
	if stopped.Status != "stopped" || stopped.FailureReason == nil || *stopped.FailureReason != *reason {
		t.Fatalf("Stop lost original crash reason: %+v", stopped)
	}
}

func TestSuccessfulStopRetryHasNoCleanupFailureReason(t *testing.T) {
	b := newFake()
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Retry"})}, human).Data.Profile
	session := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	b.stopFailure = true
	_, e = w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: session.ID}, human)
	if e == nil {
		t.Fatal("expected stop failure")
	}
	b.stopFailure = false
	stopped := run(t, w, domain.Command{Type: "session.stop", SessionID: session.ID}, human).Data.Session
	if stopped.FailureReason != nil {
		t.Fatalf("cleanup became permanent failure: %q", *stopped.FailureReason)
	}
}

func TestTruncationKeepsCompleteCharactersAtCut(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	session := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	for _, test := range []struct{ text, want string }{
		{strings.Repeat("a", 498) + "é界", strings.Repeat("a", 498) + "é"},
		{strings.Repeat("a", 497) + "e\u0301界", strings.Repeat("a", 497) + "e\u0301"},
		{strings.Repeat("a", 497) + "e\u0301\u0308界", strings.Repeat("a", 497) + "e"},
	} {
		result := run(t, w, domain.Command{Type: "session.attention", SessionID: session.ID, Reason: test.text}, human)
		if got := *result.Data.Session.AttentionReason; got != test.want {
			t.Fatalf("cut changed character: %q want %q", got, test.want)
		}
		run(t, w, domain.Command{Type: "session.resume", SessionID: session.ID}, human)
	}
}

func TestCheckpointRestoreOmittedNameKeepsDefault(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Original"})}, human).Data.Profile
	checkpoint := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: profile.ID}, human).Data.Checkpoint
	restored := run(t, w, domain.Command{Type: "checkpoint.restore", CheckpointID: checkpoint.ID}, human).Data.Profile
	if restored.Name != "Original restored" {
		t.Fatalf("default name changed: %q", restored.Name)
	}
}
