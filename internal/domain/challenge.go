package domain

import "context"

// ChallengeProvider is the optional external-provider contract. The built-in
// challenge solver runs inside BrowserRuntime and does not register an external
// provider; any future adapter must preserve ownership, cancellation and
// outcome verification.
type ChallengeProvider interface {
	ID() string
	Capabilities() []string
	Submit(context.Context, ChallengeRequest) (string, error)
	Status(context.Context, string) (ChallengeStatus, error)
	Cancel(context.Context, string) error
}
type ChallengeRequest struct{ SessionID, URL, Kind string }
type ChallengeStatus struct{ State, Evidence string }

// ChallengeState is the public, evidence-labelled view of the local solver.
// Phase is detected, solving, solved or unresolved. Attempts counts trusted
// pointer clicks, not passive observations.
type ChallengeState struct {
	Kind            string `json:"kind"`
	Label           string `json:"label,omitempty"`
	Provider        string `json:"provider"`
	Model           string `json:"model,omitempty"`
	Phase           string `json:"phase"`
	Attempts        int    `json:"attempts"`
	PageOrigin      string `json:"pageOrigin,omitempty"`
	FrameOrigin     string `json:"frameOrigin,omitempty"`
	UpdatedAt       string `json:"updatedAt"`
	SolvedAt        string `json:"solvedAt,omitempty"`
	Detail          string `json:"detail,omitempty"`
	ManualAttention bool   `json:"manualAttention,omitempty"`
}

func CloneChallengeState(value *ChallengeState) *ChallengeState {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
