package workspace_test

import (
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"os"
	"os/exec"
	"testing"
)

func TestPersistedTaskRejectsEphemeralReferences(t *testing.T) {
	for _, field := range []string{"binding", "ready", "auth", "empty", "filter", "next", "detail"} {
		t.Run(field, func(t *testing.T) {
			w, err := workspace.New(t.TempDir(), newFake())
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Task source"})}, human).Data.Profile
			config := taskConfig(profile.ID)
			condition := &domain.PageCondition{Ref: "ephemeral", State: "visible", TimeoutMS: 100}
			switch field {
			case "binding":
				config.Source.Bindings = []domain.FieldBinding{{Ref: "ephemeral", Value: domain.ValueRef{Kind: "text", Text: new("draft")}}}
			case "ready":
				config.Source.Ready = condition
			case "auth":
				config.Source.AuthAttention = condition
			case "empty":
				config.Collection.Empty = condition
			case "filter":
				config.Source.ApplyFilter = &domain.FilterAction{Selector: "#apply", Ready: condition}
			case "next":
				config.Collection.Next.Ready = condition
			case "detail":
				config.Collection.Detail = detailTaskConfig(profile.ID).Collection.Detail
				config.Collection.Detail.Ready = condition
			}
			_, err = w.Execute(t.Context(), domain.Command{Type: "task.save", RequestID: "ref-task", Input: raw(map[string]any{"name": "Ref Task", "config": config})}, human)
			if code(err) != "invalid_request" {
				t.Fatalf("persisted %s reference accepted: %v", field, err)
			}
		})
	}
}

func TestStoppingAgentSessionClearsResumeHandoff(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started := run(t, w, domain.Command{Type: "session.quick"}, domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"})
	sid := started.Data.Session.ID
	run(t, w, domain.Command{Type: "session.attention", SessionID: sid, Lease: started.Data.Lease, Reason: "Sign in"}, domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"})
	run(t, w, domain.Command{Type: "session.stop", SessionID: sid}, human)
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if state.Sessions[0].AgentResumeAvailable {
		t.Fatalf("stopped session retained agent handoff: %+v", state.Sessions[0])
	}
}

func TestRestartCleanupClearsAgentResumeHandoff(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestReviewCrashWorkspaceProcess$", "-test.timeout=30s")
	cmd.Env = append(os.Environ(), "APERTURE_REVIEW_CRASH_CONTEXT=1", "APERTURE_REVIEW_CRASH_DIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("crash fixture: %v %s", err, out)
	}
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err := w.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if state.Sessions[0].Status != "stopped" || state.Sessions[0].AgentResumeAvailable {
		t.Fatalf("restart kept a stopped agent handoff: %+v", state.Sessions[0])
	}
}

func TestReviewCrashWorkspaceProcess(t *testing.T) {
	if os.Getenv("APERTURE_REVIEW_CRASH_CONTEXT") != "1" {
		return
	}
	w, err := workspace.New(os.Getenv("APERTURE_REVIEW_CRASH_DIR"), newFake())
	if err != nil {
		t.Fatal(err)
	}
	p := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	started := run(t, w, domain.Command{Type: "session.quick"}, p)
	run(t, w, domain.Command{Type: "session.attention", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Reason: "Sign in"}, p)
	os.Exit(0)
}
