package workspace_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestAttentionSessionRoutesByViewer(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	agent := domain.Principal{Kind: "agent", ID: "inbox-agent", CredentialID: "credential"}
	started := run(t, w, domain.Command{Type: "session.quick"}, agent)
	result := run(t, w, domain.Command{Type: "session.attention", SessionID: started.Data.Session.ID, Reason: "Sign in to continue.", Lease: started.Data.Lease}, agent)
	if result.State.Attention == nil || result.State.Attention.Count != 1 {
		t.Fatalf("missing attention: %+v", result.State.Attention)
	}
	page := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention
	if page == nil || len(page.Items) != 1 {
		t.Fatalf("missing inbox: %+v", page)
	}
	item := page.Items[0]
	if item.ID != "session:"+started.Data.Session.ID || item.Reason != "Sign in to continue." || item.Revision < 1 {
		t.Fatalf("invalid item: %+v", item)
	}
	if len(item.Actions) != 2 || item.Actions[0] != "session.resume.agent" || item.Actions[1] != "session.takeover" {
		t.Fatalf("human actions: %+v", item.Actions)
	}
	agentPage := run(t, w, domain.Command{Type: "attention.list"}, agent).Data.Attention
	if len(agentPage.Items[0].Actions) != 0 || len(result.State.Attention.Items[0].Actions) != 0 {
		t.Fatal("agent received human actions")
	}
}

func TestAttentionRunSessionUsesRunResume(t *testing.T) {
	w, db := attentionFixture(t)
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	run(t, w, domain.Command{Type: "session.attention", SessionID: s.ID, Reason: "Sign in."}, human)
	r := domain.Run{ID: "owning-run", Name: "Collect", SessionID: s.ID, Status: domain.RunWaitingHuman, Epoch: 2, CreatedAt: "2026-10-11T00:00:00.000Z", Attention: &domain.RunAttention{ID: "login", CreatedAt: "2026-10-11T00:00:00.000Z", Message: "Sign in.", Deadline: "2099-01-01T00:00:00Z"}}
	if _, err := db.Exec("INSERT INTO documents(kind,id,data) VALUES('run',?,?)", r.ID, string(raw(r))); err != nil {
		t.Fatal(err)
	}
	page := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("waiting Run duplicated: %#v", page)
	}
	item := page.Items[0]
	if item.ID != "run:"+r.ID || item.SessionID != s.ID || !slices.Contains(item.Actions, "run.resume") || !slices.Contains(item.Actions, "session.takeover") {
		t.Fatalf("Run recovery: %#v", item)
	}
}

func TestAttentionCleanStopLeavesNoItem(t *testing.T) {
	w, _ := attentionFixture(t)
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	result := run(t, w, domain.Command{Type: "session.stop", SessionID: s.ID}, human)
	if result.State.Attention.Count != 0 || len(result.State.Attention.Items) != 0 {
		t.Fatalf("clean Stop left attention: %+v", result.State.Attention)
	}
}

func TestAttentionAgentDoesNotAdvertiseVerifyWithoutScope(t *testing.T) {
	w, _ := attentionFixture(t)
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	p := run(t, w, domain.Command{Type: "proposal.create", SessionID: s.ID, Title: "Review write", Action: &domain.BrowserAction{Type: "click", Selector: "#publish"}, Verification: &domain.Verification{Selector: "#receipt"}}, human).Data.Proposal
	run(t, w, domain.Command{Type: "proposal.approve", ProposalID: p.ID}, human)
	page := run(t, w, domain.Command{Type: "attention.list"}, agent).Data.Attention
	for _, item := range page.Items {
		if len(item.Actions) != 0 {
			t.Fatalf("scope-less agent was offered restricted actions: %+v", item)
		}
	}
}

func TestAttentionReconciliationPreservesEvidenceAndReplay(t *testing.T) {
	for _, kind := range []string{"operation", "proposal", "run"} {
		t.Run(kind, func(t *testing.T) {
			w, db := attentionFixture(t)
			id := "uncertain"
			stamp := "2026-10-11T00:00:00.000Z"
			var evidence any
			if kind == "operation" {
				evidence = domain.Operation{ID: id, Status: "uncertain", Summary: "Unknown write", CreatedAt: stamp, Detail: new("Original receipt")}
				_, err := db.Exec("INSERT INTO operations(id,created_at,status,data) VALUES(?,?,?,?)", id, stamp, "uncertain", string(raw(evidence)))
				if err != nil {
					t.Fatal(err)
				}
			} else {
				if kind == "proposal" {
					evidence = domain.Proposal{ID: id, Status: "uncertain", Title: "Unknown write", CreatedAt: stamp, Evidence: new("Original receipt"), Action: domain.BrowserAction{Type: "click", Selector: "#submit"}}
				} else {
					evidence = domain.Run{ID: id, Status: domain.RunUncertain, Epoch: 2, Name: "Partial run", CreatedAt: stamp, Result: domain.RunResult{Completeness: "partial", Revision: 1}}
				}
				if _, err := db.Exec("INSERT INTO documents(kind,id,data) VALUES(?,?,?)", kind, id, string(raw(evidence))); err != nil {
					t.Fatal(err)
				}
			}
			item := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
			c := domain.Command{Type: "outcome.reconcile", Kind: kind, ID: id, Outcome: domain.OutcomePartial, Reason: "Checked the saved result by hand.", ExpectedRevision: new(item.Revision), RequestID: "reconcile"}
			if _, err := w.Execute(context.Background(), c, agent); code(err) != "human_required" {
				t.Fatalf("agent reconciliation: %v", err)
			}
			stale := c
			stale.ExpectedRevision = new(item.Revision + 1)
			if _, err := w.Execute(context.Background(), stale, human); code(err) != "revision_conflict" {
				t.Fatalf("stale reconciliation: %v", err)
			}
			result := run(t, w, c, human)
			if result.Data.Reconciliation == nil || result.Data.Reconciliation.Actor != human.ID || result.Data.Reconciliation.At == "" || result.State.Attention.Count != 0 {
				t.Fatalf("reconciliation: %+v", result)
			}
			replay := run(t, w, c, human)
			if replay.Data.Reconciliation.ID != result.Data.Reconciliation.ID || replay.Data.Reconciliation.At != result.Data.Reconciliation.At {
				t.Fatal("replay created another reconciliation")
			}
			changed := c
			changed.Reason = "Changed reason"
			if _, err := w.Execute(context.Background(), changed, human); code(err) != "request_conflict" {
				t.Fatalf("conflicting replay: %v", err)
			}
			if len(result.State.Reconciliations) != 1 || result.State.Reconciliations[0].TargetID != id || result.State.Reconciliations[0].ItemID != item.ID {
				t.Fatalf("separate public reconciliation: %+v", result.State.Reconciliations)
			}
			switch original := evidence.(type) {
			case domain.Operation:
				saved := run(t, w, domain.Command{Type: "operation.list"}, human).Data.Operations.Items[0]
				if string(raw(saved)) != string(raw(original)) {
					t.Fatalf("operation evidence changed: %+v", saved)
				}
			case domain.Proposal:
				saved := result.State.Proposals[0]
				if string(raw(saved)) != string(raw(original)) {
					t.Fatalf("proposal evidence changed: %+v", saved)
				}
			case domain.Run:
				saved := run(t, w, domain.Command{Type: "run.get", RunID: id}, human).Data.Run
				if saved.Status != domain.RunUncertain || saved.Result.Completeness != "partial" || saved.Result.Revision != original.Result.Revision {
					t.Fatalf("Run evidence changed: %+v", saved)
				}
			}
		})
	}
}

func attentionFixture(t *testing.T) (*workspace.Workspace, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return w, db
}

func TestAttentionChangedEvidenceCanBeReconciledAgain(t *testing.T) {
	w, db := attentionFixture(t)
	op := domain.Operation{ID: "changed", Status: "uncertain", CreatedAt: "2026-10-11T00:00:00.000Z"}
	if _, err := db.Exec("INSERT INTO operations(id,created_at,status,data) VALUES(?,?,?,?)", op.ID, op.CreatedAt, op.Status, string(raw(op))); err != nil {
		t.Fatal(err)
	}
	first := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	run(t, w, domain.Command{Type: "outcome.reconcile", Kind: "operation", ID: op.ID, Outcome: domain.OutcomeUnresolved, Reason: "No receipt yet.", ExpectedRevision: new(first.Revision), RequestID: "first"}, human)
	op.Detail = new("A later receipt arrived.")
	if _, err := db.Exec("UPDATE operations SET data=? WHERE id=?", string(raw(op)), op.ID); err != nil {
		t.Fatal(err)
	}
	second := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	if second.ID != first.ID || second.Revision == first.Revision {
		t.Fatal("changed evidence did not retain ID and change revision")
	}
	result := run(t, w, domain.Command{Type: "outcome.reconcile", Kind: "operation", ID: op.ID, Outcome: domain.OutcomeApplied, Reason: "Checked the later receipt.", ExpectedRevision: new(second.Revision), RequestID: "second"}, human)
	if result.State.Attention.Count != 0 || len(result.State.Reconciliations) != 2 {
		t.Fatalf("later reconciliation did not clear inbox: %+v", result.State.Attention)
	}
}

func TestAttentionSourcesAndStablePages(t *testing.T) {
	w, db := attentionFixture(t)
	stamp := "2026-10-11T00:00:00.000Z"
	set := func(kind, id string, value any) {
		t.Helper()
		var err error
		if op, ok := value.(domain.Operation); ok {
			_, err = db.Exec("INSERT INTO operations(id,created_at,status,session_id,data) VALUES(?,?,?,?,?)", id, op.CreatedAt, op.Status, op.SessionID, string(raw(value)))
		} else {
			_, err = db.Exec("INSERT INTO documents(kind,id,data) VALUES(?,?,?)", kind, id, string(raw(value)))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	set("run", "waiting", domain.Run{ID: "waiting", Name: "Collect records", Status: domain.RunWaitingHuman, Epoch: 2, CreatedAt: stamp, Attention: &domain.RunAttention{ID: "login", Message: "Sign in.", CreatedAt: stamp, Deadline: "2099-01-01T00:00:00Z"}})
	set("run", "uncertain", domain.Run{ID: "uncertain", Name: "Partial run", Status: domain.RunUncertain, Epoch: 3, CreatedAt: stamp, Result: domain.RunResult{Completeness: "partial", Revision: 1}})
	set("proposal", "pending", domain.Proposal{Action: domain.BrowserAction{Type: "click", Selector: "#submit"}, ID: "pending", Title: "Review submission", Status: "pending", CreatedAt: stamp})
	set("proposal", "proposal-only", domain.Proposal{Action: domain.BrowserAction{Type: "click", Selector: "#submit"}, ID: "proposal-only", Title: "Unknown submission", Status: "uncertain", CreatedAt: stamp})
	set("proposal", "linked", domain.Proposal{Action: domain.BrowserAction{Type: "click", Selector: "#submit"}, ID: "linked", Title: "Linked submission", Status: "uncertain", CreatedAt: stamp})
	set("operation", "linked", domain.Operation{ID: "linked", Summary: "Linked submission", Status: "uncertain", CreatedAt: stamp})
	for i := range 103 {
		id := fmt.Sprintf("op-%03d", i)
		set("operation", id, domain.Operation{ID: id, Summary: "Unknown effect", Status: "uncertain", CreatedAt: stamp})
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Attention == nil || state.Attention.Count != 108 || len(state.Attention.Items) != 100 {
		t.Fatalf("exact bounded summary: %+v", state.Attention)
	}
	seen := map[string]bool{}
	cursor := ""
	for {
		page := run(t, w, domain.Command{Type: "attention.list", Limit: new(17), Cursor: cursor}, human).Data.Attention
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("repeat: %s", item.ID)
			}
			seen[item.ID] = true
			if item.ProposalID == "linked" && item.OperationID != "linked" {
				t.Fatal("linked evidence was split")
			}
			if item.RunID == "waiting" && !slices.Contains(item.Actions, "run.resume") {
				t.Fatal("waiting Run lacks resume")
			}
		}
		if cursor == "" {
			set("operation", "newer", domain.Operation{ID: "newer", Status: "uncertain", CreatedAt: "2099-01-01T00:00:00.000Z"})
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(seen) != 108 || seen["operation:newer"] {
		t.Fatalf("unstable paging: %d", len(seen))
	}
	ids, err := w.AttentionIDs(context.Background())
	if err != nil || len(ids) != 109 {
		t.Fatalf("lightweight IDs: %v %v", ids, err)
	}
}

func TestAttentionEvaluationGroupsExcludeNotifications(t *testing.T) {
	w, db := attentionFixture(t)
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("eval-%d", i)
		op := domain.Operation{ID: id, SessionID: new("ended-session"), Type: "session.evaluate", Status: "uncertain", CreatedAt: fmt.Sprintf("2026-10-11T00:00:0%dZ", i), Detail: new("Evaluation did not complete")}
		if _, err := db.Exec("INSERT INTO operations(id,created_at,status,session_id,data) VALUES(?,?,?,?,?)", id, op.CreatedAt, op.Status, op.SessionID, string(raw(op))); err != nil {
			t.Fatal(err)
		}
	}
	page := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != "evaluations:ended-session" || page.Items[0].Kind != "evaluations" {
		t.Fatalf("evaluation group: %#v", page)
	}
	ids, err := w.AttentionIDs(context.Background())
	if err != nil || len(ids) != 0 {
		t.Fatalf("evaluations notified: %v %v", ids, err)
	}
}

func TestAttentionRevisionIgnoresLabelsButTracksEvidence(t *testing.T) {
	w, db := attentionFixture(t)
	op := domain.Operation{ID: "projection", Type: "session.act", Status: "uncertain", Summary: "Old label", CreatedAt: "2026-10-11T00:00:00Z", Detail: new("No receipt")}
	if _, err := db.Exec("INSERT INTO operations(id,created_at,status,data) VALUES(?,?,?,?)", op.ID, op.CreatedAt, op.Status, string(raw(op))); err != nil {
		t.Fatal(err)
	}
	first := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	if first.Revision != 1499761981246786 {
		t.Fatalf("evidence projection changed: %d", first.Revision)
	}
	op.Summary = "New label"
	op.Actor = "Renamed actor"
	if _, err := db.Exec("UPDATE operations SET data=? WHERE id=?", string(raw(op)), op.ID); err != nil {
		t.Fatal(err)
	}
	second := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	if second.Revision != first.Revision {
		t.Fatalf("label changed evidence revision: %d vs %d", first.Revision, second.Revision)
	}
	op.Detail = new("Later receipt")
	if _, err := db.Exec("UPDATE operations SET data=? WHERE id=?", string(raw(op)), op.ID); err != nil {
		t.Fatal(err)
	}
	third := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	if third.Revision == first.Revision {
		t.Fatal("changed evidence retained revision")
	}
}

func TestAttentionSessionOccurrenceTimeAndDialogRoute(t *testing.T) {
	w, db := attentionFixture(t)
	s := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	result := run(t, w, domain.Command{Type: "session.attention", SessionID: s.ID, Reason: "Review"}, human)
	if result.Data.Session.AttentionStartedAt == "" {
		t.Fatal("attention occurrence time missing")
	}
	s = result.Data.Session
	s.Dialog = &domain.Dialog{ID: "dialog", PageID: "page", Type: "confirm"}
	if _, err := db.Exec("UPDATE sessions SET data=? WHERE id=?", string(raw(s)), s.ID); err != nil {
		t.Fatal(err)
	}
	item := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	if item.CreatedAt != s.AttentionStartedAt || !slices.Contains(item.Actions, "session.dialog") {
		t.Fatalf("occurrence/dialog route: %#v", item)
	}
}

func TestAttentionEvaluationBatchIsAtomicAndSnapshotBound(t *testing.T) {
	w, db := attentionFixture(t)
	seed := func(id, stamp string) {
		op := domain.Operation{ID: id, SessionID: new("ended"), Type: "session.evaluate", Status: "uncertain", CreatedAt: stamp}
		if _, err := db.Exec("INSERT INTO operations(id,created_at,status,session_id,data) VALUES(?,?,?,?,?)", id, stamp, "uncertain", op.SessionID, string(raw(op))); err != nil {
			t.Fatal(err)
		}
	}
	seed("a", "2026-10-11T00:00:00Z")
	seed("b", "2026-10-11T00:00:01Z")
	group := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	if group.Count != 2 || group.Members[0].ID != "b" {
		t.Fatalf("members: %#v", group)
	}
	c := domain.Command{Type: "outcome.reconcile", Kind: "evaluations", SessionID: "ended", Members: group.Members, Outcome: domain.OutcomeUnresolved, Reason: "Inspected the effects", RequestID: "batch"}
	stale := c
	stale.Members = append([]domain.EvaluationMember{}, c.Members...)
	stale.Members[1].ExpectedRevision++
	if _, err := w.Execute(context.Background(), stale, human); code(err) != "revision_conflict" {
		t.Fatalf("stale batch: %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Reconciliations) != 0 || state.Attention.Count != 1 {
		t.Fatal("stale batch partially applied")
	}
	seed("new", "2026-10-11T00:00:02Z")
	result := run(t, w, c, human)
	if len(result.State.Reconciliations) != 2 || result.State.Attention.Count != 1 || result.State.Attention.Items[0].Count != 1 || result.State.Attention.Items[0].Members[0].ID != "new" {
		t.Fatalf("snapshot reconciliation: %#v", result.State.Attention)
	}
	replay := run(t, w, c, human)
	if string(raw(replay.Data.Reconciliation)) != string(raw(result.Data.Reconciliation)) || len(replay.State.Reconciliations) != 2 {
		t.Fatal("batch replay changed records")
	}
	c.Reason = "different"
	if _, err := w.Execute(context.Background(), c, human); code(err) != "request_conflict" {
		t.Fatalf("conflict: %v", err)
	}
	for _, op := range run(t, w, domain.Command{Type: "operation.list"}, human).Data.Operations.Items {
		if op.Status != "uncertain" {
			t.Fatal("reconciliation changed original evidence")
		}
	}
}

func TestAttentionIndividualEvaluationReconciliationPrecedesGrouping(t *testing.T) {
	w, db := attentionFixture(t)
	for _, id := range []string{"first", "second"} {
		op := domain.Operation{ID: id, Type: "session.evaluate", SessionID: new("ended"), Status: "uncertain", CreatedAt: "2026-10-11T00:00:00Z"}
		if _, err := db.Exec("INSERT INTO operations(id,created_at,status,session_id,data) VALUES(?,?,?,?,?)", id, op.CreatedAt, op.Status, op.SessionID, string(raw(op))); err != nil {
			t.Fatal(err)
		}
	}
	item := run(t, w, domain.Command{Type: "attention.list"}, human).Data.Attention.Items[0]
	member := item.Members[0]
	result := run(t, w, domain.Command{Type: "outcome.reconcile", Kind: "operation", ID: member.ID, ExpectedRevision: new(member.ExpectedRevision), Outcome: domain.OutcomeNotApplied, Reason: "Inspected the individual operation", RequestID: "individual"}, human)
	if result.State.Attention.Count != 1 || result.State.Attention.Items[0].Count != 1 || result.State.Attention.Items[0].Members[0].ID == member.ID {
		t.Fatalf("individual decision was grouped again: %#v", result.State.Attention)
	}
}
