package workspace_test

import (
	"context"
	"encoding/json"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type pickerFakeBrowser struct {
	*fakeBrowser
	pickFn    func(context.Context, string, domain.PickInput) (domain.PickResult, error)
	pickCalls int
}

func (f *pickerFakeBrowser) Pick(ctx context.Context, sid string, input domain.PickInput) (domain.PickResult, error) {
	f.pickCalls++
	if f.pickFn != nil {
		return f.pickFn(ctx, sid, input)
	}
	return domain.PickResult{SessionID: sid, PageID: "p1", DocKey: "s1:1:1", Tag: "button"}, nil
}

func TestSessionPickRequiresHumanControlAndFencesGeneration(t *testing.T) {
	b := &pickerFakeBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	human := domain.Principal{Kind: "human", ID: "local-user", CredentialID: "ui"}
	agent := domain.Principal{Kind: "agent", ID: "agent-1", CredentialID: "tok-1"}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "PickTest"})}, human).Data.Profile

	// 1. Agent-owned session refuses both agent pick and admin/run pick.
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, agent)
	sid := started.Data.Session.ID
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.pick",
		SessionID: sid,
		PageID:    "p1",
		Point:     &domain.PickPoint{X: 10, Y: 10, PageID: "p1", DocKey: "s:1:1", PreviewFrameID: "f1"},
	}, agent); code(err) != "human_required" {
		t.Fatalf("expected human_required for agent, got %v", err)
	}
	// Human cannot pick while session is agent-controlled without taking control first.
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.pick",
		SessionID: sid,
		PageID:    "p1",
		Point:     &domain.PickPoint{X: 10, Y: 10, PageID: "p1", DocKey: "s:1:1", PreviewFrameID: "f1"},
	}, human); code(err) == "" {
		t.Fatalf("expected pick refusal while agent owns control, got %v", err)
	}

	// 2. Human takes control; generation change during pick cancels & refuses cleanly.
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	entered := make(chan struct{})
	b.pickFn = func(ctx context.Context, sid string, input domain.PickInput) (domain.PickResult, error) {
		close(entered)
		<-ctx.Done()
		return domain.PickResult{}, ctx.Err()
	}
	doneRelease := make(chan error, 1)
	go func() {
		<-entered
		_, relErr := w.Execute(context.Background(), domain.Command{Type: "session.release", SessionID: sid}, human)
		doneRelease <- relErr
	}()
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "session.pick",
		SessionID: sid,
		PageID:    "p1",
		Point:     &domain.PickPoint{X: 10, Y: 10, PageID: "p1", DocKey: "s:1:1", PreviewFrameID: "f1"},
	}, human); err == nil {
		t.Fatal("expected control revocation during pick to reject cleanly")
	}
	if relErr := <-doneRelease; relErr != nil {
		t.Fatal(relErr)
	}

	// 3. Reacquire human control, pick succeeds and never modifies any saved Task.
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	cfg := taskConfig(p.ID)
	saved := run(t, w, domain.Command{Type: "task.save", RequestID: "save-1", Input: raw(map[string]any{"name": "Saved Task", "config": cfg})}, human).Data.Task

	// Verify task.save persisted rows in {selector} object form.
	rawCfg, _ := json.Marshal(saved.Config.Collection)
	var wire map[string]any
	if err := json.Unmarshal(rawCfg, &wire); err != nil {
		t.Fatal(err)
	}
	rowsObj, ok := wire["rows"].(map[string]any)
	if !ok || rowsObj["selector"] != "[data-record]" {
		t.Fatalf("expected task.save to persist rows as {selector} object, got %s", string(rawCfg))
	}

	b.pickFn = nil
	res := run(t, w, domain.Command{
		Type:      "session.pick",
		SessionID: sid,
		PageID:    "p1",
		Point:     &domain.PickPoint{X: 12, Y: 24, PageID: "p1", DocKey: "s:1:1", PreviewFrameID: "f1"},
	}, human)
	if res.Data.Pick == nil || res.Data.Pick.Tag != "button" {
		t.Fatalf("unexpected pick response: %+v", res.Data)
	}
	reloaded := run(t, w, domain.Command{Type: "task.get", TaskID: saved.ID}, human).Data.Task
	if reloaded.Revision != saved.Revision || reloaded.Config.Collection.Rows != "[data-record]" {
		t.Fatalf("picking altered saved task: %+v vs %+v", reloaded, saved)
	}
}

func TestTaskRejectsObservationRefInPersistedLocators(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "local-user", CredentialID: "ui"}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "TaskRefCheck"})}, human).Data.Profile

	badInput := `{
		"name": "Bad Ref Task",
		"config": {
			"recipe": {"kind": "portal-collect", "version": 1},
			"profileId": "` + p.ID + `",
			"parameters": {},
			"source": {"url": "https://example.test/"},
			"collection": {
				"rows": {"selector": "article", "ref": "e1"},
				"identity": ["id"],
				"fields": [{"name": "id", "type": "string", "source": {"read": "text"}, "required": true, "normalize": "none"}],
				"next": {"kind": "none"}
			},
			"allowedOrigins": ["https://example.test"],
			"inputMode": "rules",
			"formats": ["json"]
		}
	}`
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "task.save",
		RequestID: "bad-ref-save",
		Input:     json.RawMessage(badInput),
	}, human); err == nil {
		t.Fatal("expected saved Task containing observation ref in rows locator to be rejected")
	}
}
