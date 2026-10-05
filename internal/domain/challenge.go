package domain

import "context"

// ChallengeProvider is the reserved extension contract. The shipped workspace
// implements manual attention/resume only; no automatic provider is registered.
// A future adapter must preserve ownership, cancellation and outcome verification.
type ChallengeProvider interface {
	ID() string
	Capabilities() []string
	Submit(context.Context, ChallengeRequest) (string, error)
	Status(context.Context, string) (ChallengeStatus, error)
	Cancel(context.Context, string) error
}
type ChallengeRequest struct{ SessionID, URL, Kind string }
type ChallengeStatus struct{ State, Evidence string }
