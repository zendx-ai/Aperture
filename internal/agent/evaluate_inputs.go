package agent

import (
	"fmt"
	"strconv"

	"aperture/internal/domain"
)

type evaluateInput struct {
	SessionID  string                 `json:"sessionId"`
	PageID     string                 `json:"pageId,omitempty"`
	Frame      []string               `json:"frame,omitempty"`
	Expression string                 `json:"expression"`
	World      domain.EvaluationWorld `json:"world,omitempty"`
	TimeoutMS  *int                   `json:"timeoutMs,omitempty"`
	RequestID  string                 `json:"requestId,omitempty"`
}
type diagnosticInput struct {
	SessionID string `json:"sessionId"`
	PageID    string `json:"pageId,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
	Limit     *int   `json:"limit,omitempty"`
}

func evaluateCommand(input evaluateInput) (domain.Command, error) {
	if input.World == "" {
		input.World = domain.WorldIsolated
	}
	return domain.Command{Type: "session.evaluate", SessionID: input.SessionID, PageID: input.PageID, Frame: input.Frame, Expression: input.Expression, World: input.World, TimeoutMS: input.TimeoutMS, RequestID: input.RequestID}, nil
}
func diagnosticCommand(kind string) func(diagnosticInput) (domain.Command, error) {
	return func(input diagnosticInput) (domain.Command, error) {
		return domain.Command{Type: "session." + kind, SessionID: input.SessionID, PageID: input.PageID, Cursor: input.Cursor, Limit: input.Limit}, nil
	}
}
func cliEvaluateCommand(args []string) (domain.Command, error) {
	if len(args) < 2 {
		return domain.Command{}, fmt.Errorf("evaluate requires session-id and expression")
	}
	input := evaluateInput{SessionID: args[0], Expression: args[1]}
	for i := 2; i < len(args); i += 2 {
		if i+1 == len(args) {
			return domain.Command{}, fmt.Errorf("%s requires a value", args[i])
		}
		switch args[i] {
		case "--page":
			input.PageID = args[i+1]
		case "--frame":
			input.Frame = append(input.Frame, args[i+1])
		case "--world":
			input.World = domain.EvaluationWorld(args[i+1])
		case "--request-id":
			input.RequestID = args[i+1]
		case "--timeout":
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				return domain.Command{}, fmt.Errorf("--timeout requires milliseconds from 1 to 30000")
			}
			input.TimeoutMS = &n
		default:
			return domain.Command{}, fmt.Errorf("unknown evaluate option %s", args[i])
		}
	}
	return evaluateCommand(input)
}
func cliDiagnosticCommand(kind string, args []string) (domain.Command, error) {
	if len(args) < 1 {
		return domain.Command{}, fmt.Errorf("%s requires session-id", kind)
	}
	input := diagnosticInput{SessionID: args[0]}
	for i := 1; i < len(args); i += 2 {
		if i+1 == len(args) {
			return domain.Command{}, fmt.Errorf("%s requires a value", args[i])
		}
		switch args[i] {
		case "--page":
			input.PageID = args[i+1]
		case "--cursor":
			input.Cursor = args[i+1]
		case "--limit":
			n, err := strconv.Atoi(args[i+1])
			if err != nil {
				return domain.Command{}, fmt.Errorf("--limit requires 1 to 200")
			}
			input.Limit = &n
		default:
			return domain.Command{}, fmt.Errorf("unknown %s option %s", kind, args[i])
		}
	}
	return diagnosticCommand(kind)(input)
}
