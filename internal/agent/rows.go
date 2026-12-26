package agent

import (
	"fmt"
	"strconv"
	"strings"

	"aperture/internal/domain"
)

type rowsInput struct {
	SessionID      string                 `json:"sessionId"`
	ExpectedTarget *domain.ExpectedTarget `json:"expectedTarget,omitempty"`
	Selector       string                 `json:"selector"`
	Limit          *int                   `json:"limit,omitempty"`
	Offset         int                    `json:"offset,omitempty"`
}

func rowsCommand(input rowsInput) (domain.Command, error) {
	query := domain.RowQuery{Selector: input.Selector, Limit: input.Limit, Offset: input.Offset}
	if _, err := query.Bounds(); err != nil {
		return domain.Command{}, err
	}
	return domain.Command{Type: "session.rows", SessionID: input.SessionID, Input: jsonInput(query), ExpectedTarget: input.ExpectedTarget}, nil
}

func cliRowsCommand(args []string) (domain.Command, error) {
	if len(args) < 2 || args[0] == "" || strings.HasPrefix(args[0], "--") || strings.HasPrefix(args[1], "--") {
		return domain.Command{}, fmt.Errorf("rows requires session-id and selector")
	}
	options, target, err := targetOptions(args[2:], "--limit", "--offset")
	if err != nil {
		return domain.Command{}, err
	}
	input := rowsInput{SessionID: args[0], Selector: args[1], ExpectedTarget: target}
	if raw, ok := options["--limit"]; ok {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return domain.Command{}, fmt.Errorf("--limit requires an integer")
		}
		input.Limit = &n
	}
	if raw, ok := options["--offset"]; ok {
		input.Offset, err = strconv.Atoi(raw)
		if err != nil {
			return domain.Command{}, fmt.Errorf("--offset requires an integer")
		}
	}
	return rowsCommand(input)
}
