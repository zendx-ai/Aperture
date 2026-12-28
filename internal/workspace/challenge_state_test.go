package workspace

import (
	"testing"

	"aperture/internal/domain"
)

func TestChallengeStateTravelsWithLiveSessionWithoutSharedPointers(t *testing.T) {
	info := domain.RuntimeSessionInfo{
		Challenge: &domain.ChallengeState{
			Kind: "datadome", Label: "DataDome", Provider: "built-in", Phase: "solved", Attempts: 1,
			PageOrigin: "https://example.test", FrameOrigin: "https://challenges.cloudflare.com",
			UpdatedAt: "2026-12-28T00:00:00Z", SolvedAt: "2026-12-28T00:00:00Z",
			Detail: "Turnstile reported success in its challenge frame.",
		},
	}
	var session domain.Session
	applyLiveSession(&session, info)
	if session.Challenge == nil || session.Challenge.Phase != "solved" || session.Challenge.Attempts != 1 || session.Challenge.Label != "DataDome" {
		t.Fatalf("live session did not receive challenge state: %+v", session.Challenge)
	}
	info.Challenge.Phase = "unresolved"
	if session.Challenge.Phase != "solved" {
		t.Fatal("live session shared the runtime info challenge pointer")
	}
	public := publicSession(session)
	if public.Challenge == nil || public.Challenge.SolvedAt == "" {
		t.Fatalf("public session dropped challenge state: %+v", public.Challenge)
	}
	public.Challenge.Phase = "detected"
	if session.Challenge.Phase != "solved" {
		t.Fatal("public session shared the stored challenge pointer")
	}
}

func TestWorkspaceCapacitySnapshotClonesChallenge(t *testing.T) {
	sessions := []domain.Session{{ID: "s1", Status: "running", Control: "agent", Challenge: &domain.ChallengeState{
		Kind: "hcaptcha", Label: "hCaptcha", Provider: "byok-llm", Model: "deepseek-flash", Phase: "solved", Attempts: 4,
	}}}
	capacity := workspaceCapacity(3, sessions, domain.Principal{Kind: "agent"})
	if len(capacity.Holders) != 1 || capacity.Holders[0].Challenge == nil || capacity.Holders[0].Challenge.Provider != "byok-llm" {
		t.Fatalf("capacity dropped challenge state: %+v", capacity.Holders)
	}
	capacity.Holders[0].Challenge.Phase = "detected"
	if sessions[0].Challenge.Phase != "solved" {
		t.Fatal("capacity shared the stored challenge pointer")
	}
}
