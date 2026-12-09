package agent

import "aperture/internal/domain"

type attentionInput struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
}

func attentionCommand(input attentionInput) (domain.Command, error) {
	return domain.Command{Type: "attention.list", Cursor: input.Cursor, Limit: input.Limit}, nil
}
