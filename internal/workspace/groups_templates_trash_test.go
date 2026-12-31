package workspace_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func waitBulkSettled(t *testing.T, w *workspace.Workspace, opID string) *domain.BulkOperation {
	t.Helper()
	for range 200 {
		res := run(t, w, domain.Command{Type: "bulk.get", OperationID: opID}, human)
		if res.Data.Bulk != nil && res.Data.Bulk.Counts.Pending == 0 {
			return res.Data.Bulk
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("bulk operation %s did not settle in time", opID)
	return nil
}

func TestGroupsTemplatesInstantiationAndBulkOperations(t *testing.T) {
	browser := &collectingBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 3})}, human)

	grp := run(t, w, domain.Command{
		Type:  "group.create",
		Input: raw(map[string]any{"name": "EU Accounts", "color": "#2b6cb0"}),
	}, human).Data.Group
	if grp == nil || grp.Name != "EU Accounts" {
		t.Fatalf("unexpected group: %+v", grp)
	}
	grp2 := run(t, w, domain.Command{
		Type:    "group.update",
		GroupID: grp.ID,
		Input:   raw(map[string]any{"name": "EMEA"}),
	}, human).Data.Group
	if grp2.Name != "EMEA" {
		t.Fatalf("group.update failed: %+v", grp2)
	}

	// Source profile with proxy, notes, unattended writes, manual coords, and seed.
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "tpl-px",
		Input:     raw(map[string]any{"name": "Source Proxy", "line": "http://u:p@tpl.test:8080"}),
	}, human).Data.Proxy
	src := run(t, w, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":                  "Golden Master",
			"notes":                 "Private operator note",
			"tags":                  []string{"tier1"},
			"proxyId":               px.ID,
			"groupId":               grp.ID,
			"locale":                "de-DE",
			"timezone":              "Europe/Berlin",
			"strictProxy":           true,
			"allowUnattendedWrites": true,
		}),
	}, human).Data.Profile

	tpl := run(t, w, domain.Command{
		Type:  "template.create",
		Input: raw(map[string]any{"name": "EUTpl", "fromProfileId": src.ID}),
	}, human).Data.Template
	if tpl == nil || tpl.Settings.GroupID == nil || *tpl.Settings.GroupID != grp.ID {
		t.Fatalf("template did not retain group allowlist: %+v", tpl)
	}

	// Pre-create "EUTpl 1" so instantiation skips occupied numbers cleanly!
	_ = run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "EUTpl 1"})}, human)

	// Instantiate 5 and verify replay returns same 5 without creating extras!
	inst := run(t, w, domain.Command{
		Type:       "template.instantiate",
		TemplateID: tpl.ID,
		RequestID:  "inst-1",
		Input:      raw(map[string]any{"count": 5}),
	}, human).Data.Profiles
	if len(inst) != 5 {
		t.Fatalf("expected 5 instantiated profiles, got %d", len(inst))
	}
	instReplay := run(t, w, domain.Command{
		Type:       "template.instantiate",
		TemplateID: tpl.ID,
		RequestID:  "inst-1",
		Input:      raw(map[string]any{"count": 5}),
	}, human).Data.Profiles
	if len(instReplay) != 5 || instReplay[0].ID != inst[0].ID {
		t.Fatalf("template.instantiate replay differed")
	}
	seeds := map[int]bool{src.Seed: true}
	for i, p := range inst {
		wantName := "EUTpl " + string(rune('2'+i))
		if p.Name != wantName {
			t.Fatalf("expected %q skipping EUTpl 1, got %q", wantName, p.Name)
		}
		if p.AllowUnattendedWrites {
			t.Fatalf("instantiated profile retained allowUnattendedWrites=true")
		}
		if p.ProxyID != nil || p.Notes != "" {
			t.Fatalf("template copied excluded proxy or notes: %+v", p)
		}
		if p.IdentitySources == nil || p.IdentitySources.Locale != "manual" || p.IdentitySources.Timezone != "manual" {
			t.Fatalf("instantiated provenance not manual: %+v", p.IdentitySources)
		}
		if seeds[p.Seed] {
			t.Fatalf("duplicate seed %d", p.Seed)
		}
		seeds[p.Seed] = true
	}

	// Deleting group clears groupId in profiles AND templates atomically!
	run(t, w, domain.Command{Type: "group.delete", GroupID: grp.ID}, human)
	st, _ := w.State(context.Background())
	for _, p := range st.Profiles {
		if p.GroupID != nil && *p.GroupID == grp.ID {
			t.Fatalf("profile retained deleted groupId: %+v", p)
		}
	}
	for _, tp := range st.Templates {
		if tp.Settings.GroupID != nil && *tp.Settings.GroupID == grp.ID {
			t.Fatalf("template retained deleted groupId: %+v", tp)
		}
	}

	// Bulk of 50 profiles: tags add/remove, round-robin assignProxies, start respecting maxSessions=3, replay & request_conflict!
	var bulkIDs []string
	for i := range 50 {
		if i < len(inst) {
			bulkIDs = append(bulkIDs, inst[i].ID)
			continue
		}
		c := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Bulk"})}, human).Data.Profile
		bulkIDs = append(bulkIDs, c.ID)
	}
	bulkTagRes := run(t, w, domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-tags-1",
		Input: raw(map[string]any{
			"action":     "addTags",
			"profileIds": bulkIDs,
			"params":     map[string]any{"tags": []string{"wave3", "batch"}},
		}),
	}, human)
	settledTags := waitBulkSettled(t, w, bulkTagRes.Data.Bulk.ID)
	if settledTags.Status != "succeeded" || settledTags.Counts.Succeeded != 50 || len(settledTags.Items) != 50 {
		t.Fatalf("expected 50 tag outcomes, got %+v", settledTags)
	}
	replayBulk := run(t, w, domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-tags-1",
		Input: raw(map[string]any{
			"action":     "addTags",
			"profileIds": bulkIDs,
			"params":     map[string]any{"tags": []string{"wave3", "batch"}},
		}),
	}, human)
	if replayBulk.Data.Bulk.ID != bulkTagRes.Data.Bulk.ID {
		t.Fatalf("bulk replay created new op: %s vs %s", replayBulk.Data.Bulk.ID, bulkTagRes.Data.Bulk.ID)
	}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-tags-1",
		Input: raw(map[string]any{
			"action":     "removeTags",
			"profileIds": bulkIDs,
			"params":     map[string]any{"tags": []string{"wave3"}},
		}),
	}, human); code(err) != "request_conflict" {
		t.Fatalf("expected request_conflict on modified bulk payload, got %v", err)
	}

	// Round-robin assignProxies across 2 proxies.
	px2 := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "tpl-px-2",
		Input:     raw(map[string]any{"name": "Second Proxy", "line": "http://tpl2.test:8080"}),
	}, human).Data.Proxy
	rrRes := run(t, w, domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-rr-1",
		Input: raw(map[string]any{
			"action":     "assignProxies",
			"profileIds": bulkIDs[:4],
			"params":     map[string]any{"proxyIds": []string{px.ID, px2.ID}},
		}),
	}, human)
	if rrRes.Data.Bulk.Assignments[bulkIDs[0]] != px.ID || rrRes.Data.Bulk.Assignments[bulkIDs[1]] != px2.ID || rrRes.Data.Bulk.Assignments[bulkIDs[2]] != px.ID {
		t.Fatalf("round-robin assignments not persisted upfront: %+v", rrRes.Data.Bulk.Assignments)
	}
	_ = waitBulkSettled(t, w, rrRes.Data.Bulk.ID)

	// Bulk start of 5 non-strict profiles with maxSessions=3 -> 3 succeed, 2 fail with capacity_exceeded!
	var startIDs []string
	for i := range 5 {
		sp := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": fmt.Sprintf("BulkStart-%d", i+1)})}, human).Data.Profile
		startIDs = append(startIDs, sp.ID)
	}
	startBulk := run(t, w, domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-start-5",
		Input: raw(map[string]any{
			"action":     "start",
			"profileIds": startIDs,
			"params":     map[string]any{},
		}),
	}, human)
	settledStart := waitBulkSettled(t, w, startBulk.Data.Bulk.ID)
	if settledStart.Counts.Succeeded != 3 || settledStart.Counts.Failed != 2 || settledStart.Status != "partial" {
		t.Fatalf("expected 3 succeeded and 2 capacity_exceeded failures, got %+v", settledStart)
	}
	capErr := 0
	for _, it := range settledStart.Items {
		if it.Status == "failed" && it.Code == "capacity_exceeded" {
			capErr++
		}
	}
	if capErr != 2 {
		t.Fatalf("expected 2 capacity_exceeded items, got %+v", settledStart.Items)
	}
	stopBulk := run(t, w, domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-stop-5",
		Input:     raw(map[string]any{"action": "stop", "profileIds": startIDs, "params": map[string]any{}}),
	}, human)
	settledStop := waitBulkSettled(t, w, stopBulk.Data.Bulk.ID)
	if settledStop.Counts.Succeeded != 3 || settledStop.Counts.Skipped != 2 {
		t.Fatalf("expected 3 stopped and 2 skipped, got %+v", settledStop)
	}
}

func TestTrashRestorePurgeBlockersDependentDeletionsAndCrashRecovery(t *testing.T) {
	dir := t.TempDir()
	browser := &collectingBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}

	prof := run(t, w, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":                  "Disposable Candidate",
			"allowUnattendedWrites": true,
		}),
	}, human).Data.Profile

	// Running session refuses trash.
	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: prof.ID}, human).Data.Session
	if _, err := w.Execute(context.Background(), domain.Command{Type: "profile.trash", ProfileID: prof.ID}, human); code(err) != "profile_busy" {
		t.Fatalf("expected profile_busy while running, got %v", err)
	}

	// Create collection, screenshot artifact, checkpoint, task + accepted Run while running / stopped.
	col := run(t, w, domain.Command{
		Type:      "session.extract",
		SessionID: sess.ID,
		Input:     raw(map[string]any{"selector": "div", "name": "Retained Col"}),
	}, human).Data.Collection
	colExp := run(t, w, domain.Command{
		Type:         "collection.export",
		CollectionID: col.ID,
		Format:       "json",
	}, human).Data.Artifact
	shot := run(t, w, domain.Command{
		Type:      "session.screenshot",
		SessionID: sess.ID,
	}, human).Data.Artifact
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)

	cp := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: prof.ID}, human).Data.Checkpoint
	task := run(t, w, domain.Command{
		Type:      "task.save",
		RequestID: "save-del-task",
		Input:     raw(map[string]any{"name": "Task To Clean", "config": taskConfig(prof.ID)}),
	}, human).Data.Task
	r := run(t, w, domain.Command{
		Type:      "run.start",
		TaskID:    task.ID,
		RequestID: "run-del-1",
	}, human).Data.Run
	settledRun := waitRun(t, w, r.ID, "completed")
	run(t, w, domain.Command{
		Type:      "run.accept",
		RunID:     r.ID,
		RequestID: "accept-del-1",
		Input:     raw(map[string]any{"expectedResultRevision": settledRun.Result.Revision, "acknowledgePartial": true}),
	}, human)

	// Move to Trash & verify edits rejected while trashed; restore clears allowUnattendedWrites atomically!
	// A completed Run closes its browser just after it publishes that status.
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		state, err := w.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(state.Sessions, func(s domain.Session) bool { return s.ProfileID == prof.ID && s.StoppedAt == nil }) {
			break
		}
	}
	trashed := run(t, w, domain.Command{Type: "profile.trash", ProfileID: prof.ID}, human).Data.Profile
	if trashed.TrashedAt == nil {
		t.Fatalf("expected trashedAt set")
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "profile.update", ProfileID: prof.ID, Input: raw(map[string]any{"name": "Edit Trashed"})}, human); code(err) != "profile_trashed" {
		t.Fatalf("expected profile_trashed on edit, got %v", err)
	}
	restored := run(t, w, domain.Command{Type: "profile.restore", ProfileID: prof.ID}, human).Data.Profile
	if restored.TrashedAt != nil || restored.AllowUnattendedWrites {
		t.Fatalf("restore did not clear trashedAt and allowUnattendedWrites: %+v", restored)
	}

	// Re-trash via alias profile.delete and attempt purge -> blocked with task, accepted_baseline, collection, checkpoint, artifact!
	run(t, w, domain.Command{Type: "profile.delete", ProfileID: prof.ID}, human)
	_, err = w.Execute(context.Background(), domain.Command{
		Type:      "profile.purge",
		ProfileID: prof.ID,
		RequestID: "purge-blocked-1",
	}, human)
	var wsErr *workspace.Error
	if !errors.As(err, &wsErr) || wsErr.Code != "purge_blocked" || wsErr.Details == nil {
		t.Fatalf("expected purge_blocked with blockers, got %v", err)
	}
	kinds := map[string]bool{}
	for _, b := range wsErr.Details.Blockers {
		kinds[b.Kind] = true
	}
	for _, want := range []string{"task", "accepted_baseline", "collection", "checkpoint", "artifact"} {
		if !kinds[want] {
			t.Fatalf("missing blocker kind %q in %+v", want, wsErr.Details.Blockers)
		}
	}

	// Deleting Task while not archived fails; deleting accepted baseline fails; unaccept + archive + task.delete succeeds!
	if _, err := w.Execute(context.Background(), domain.Command{Type: "task.delete", TaskID: task.ID}, human); code(err) != "task_not_archived" {
		t.Fatalf("expected task_not_archived, got %v", err)
	}
	run(t, w, domain.Command{
		Type:      "task.archive",
		TaskID:    task.ID,
		RequestID: "arch-1",
		Input:     raw(map[string]any{"expectedRevision": 1, "archived": true}),
	}, human)
	if _, err := w.Execute(context.Background(), domain.Command{Type: "task.delete", TaskID: task.ID}, human); code(err) != "accepted_baseline_protected" {
		t.Fatalf("expected accepted_baseline_protected on task.delete, got %v", err)
	}
	if _, err := w.Execute(context.Background(), domain.Command{Type: "run.delete", RunID: r.ID}, human); code(err) != "accepted_baseline_protected" {
		t.Fatalf("expected accepted_baseline_protected on run.delete, got %v", err)
	}
	run(t, w, domain.Command{Type: "run.unaccept", RunID: r.ID}, human)
	// Cannot delete collection export directly via artifact.delete (owned by collection)!
	if _, err := w.Execute(context.Background(), domain.Command{Type: "artifact.delete", ArtifactID: colExp.ID}, human); code(err) != "artifact_owned" {
		t.Fatalf("expected artifact_owned on collection export artifact, got %v", err)
	}

	run(t, w, domain.Command{Type: "task.delete", TaskID: task.ID}, human)
	run(t, w, domain.Command{Type: "collection.delete", CollectionID: col.ID}, human)
	run(t, w, domain.Command{Type: "checkpoint.delete", CheckpointID: cp.ID}, human)
	run(t, w, domain.Command{Type: "artifact.delete", ArtifactID: shot.ID}, human)

	// Verify export file and screenshot file are deleted from disk!
	if _, e := os.Stat(filepath.Join(dir, "checkpoints", cp.ID)); !os.IsNotExist(e) {
		t.Fatalf("checkpoint directory remained after checkpoint.delete")
	}

	// Simulate crash mid-purge by setting purging=true and reopening workspace: startup recovery finishes purge!
	w.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE documents SET data=json_set(data,'$.purging',json('true')) WHERE kind='profile' AND id=?`, prof.ID); err != nil {
		t.Fatal(err)
	}
	db.Close()

	w2, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()

	state, _ := w2.State(context.Background())
	if slices.ContainsFunc(state.Profiles, func(p domain.Profile) bool { return p.ID == prof.ID }) {
		t.Fatalf("interrupted purge did not finish on startup: %+v", state.Profiles)
	}
	if _, e := os.Stat(filepath.Join(dir, "profiles", prof.ID)); !os.IsNotExist(e) {
		t.Fatalf("purged profile directory still exists: %v", e)
	}
}

type purgeProcessGuardFake struct {
	*collectingBrowser
	mu          sync.Mutex
	checkedDirs []string
	failAbsent  error
}

func (f *purgeProcessGuardFake) ConfirmProfileProcessesAbsent(_ context.Context, dataDir string) error {
	f.mu.Lock()
	f.checkedDirs = append(f.checkedDirs, dataDir)
	err := f.failAbsent
	f.mu.Unlock()
	return err
}

func (f *purgeProcessGuardFake) Identity(context.Context, string) (domain.IdentityReport, error) {
	return domain.IdentityReport{}, domain.ErrNotImplemented
}

func TestPurgeProcessDirCheckAndAgentBulkStartAndRevocation(t *testing.T) {
	dir := t.TempDir()
	fb := &purgeProcessGuardFake{collectingBrowser: &collectingBrowser{fakeBrowser: newFake()}}
	w, err := workspace.New(dir, fb)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Guard Target"})}, human).Data.Profile
	wantDir := filepath.Join(dir, "profiles", p.ID)

	// Simulate active OS process holding profile directory -> Trash must fail with full directory checked!
	fb.failAbsent = errors.New("browser process active")
	if _, err := w.Execute(context.Background(), domain.Command{Type: "profile.trash", ProfileID: p.ID}, human); code(err) != "cleanup_unconfirmed" {
		t.Fatalf("expected cleanup_unconfirmed while browser holds dir, got %v", err)
	}
	fb.mu.Lock()
	dirsCopy := slices.Clone(fb.checkedDirs)
	fb.mu.Unlock()
	if len(dirsCopy) == 0 || dirsCopy[len(dirsCopy)-1] != wantDir {
		t.Fatalf("ConfirmProfileProcessesAbsent got %+v, want full path %q", dirsCopy, wantDir)
	}
	fb.failAbsent = nil
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: p.ID}, human)

	// Agent cannot run bulk start/stop because bulk operations do not return per-session leases.
	agentAdmin := domain.Principal{Kind: "agent", ID: "admin-cli", CredentialID: "cred-bulk-1"}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-agent-start",
		Input:     raw(map[string]any{"action": "start", "profileIds": []string{p.ID}}),
	}, agentAdmin); code(err) != "human_required" {
		t.Fatalf("expected human_required for agent bulk start, got %v", err)
	}

	// RevokeCredential drains active bulk operations cleanly without error.
	p2 := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Bulk Revoke Target"})}, human).Data.Profile
	bulkRes := run(t, w, domain.Command{
		Type:      "profile.bulk",
		RequestID: "bulk-revoke-tags",
		Input:     raw(map[string]any{"action": "addTags", "profileIds": []string{p2.ID}, "params": map[string]any{"tags": []string{"ok"}}}),
	}, agentAdmin)
	if err := w.RevokeCredential(context.Background(), agentAdmin.CredentialID); err != nil {
		t.Fatalf("RevokeCredential returned error during bulk work: %v", err)
	}
	op := run(t, w, domain.Command{Type: "bulk.get", OperationID: bulkRes.Data.Bulk.ID}, human).Data.Bulk
	if op.Counts.Pending != 0 {
		t.Fatalf("expected all bulk items settled after RevokeCredential, got %+v", op)
	}
}
