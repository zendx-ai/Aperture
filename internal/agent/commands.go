package agent

import (
	"encoding/json"
	"fmt"

	"aperture/internal/domain"
)

func startCommand(input startInput) (domain.Command, error) {
	if input.Display != "" && !input.Display.Valid() {
		return domain.Command{}, fmt.Errorf("display must be window, background, or headless")
	}
	if input.Headless != nil {
		legacy := domain.DisplayWindow
		if *input.Headless {
			legacy = domain.DisplayHeadless
		}
		if input.Display != "" && input.Display != legacy {
			return domain.Command{}, fmt.Errorf("display conflicts with headless")
		}
		input.Display = legacy
	}
	if input.ProfileID != "" || input.savedProfile {
		return domain.Command{Type: "session.start", ProfileID: input.ProfileID, Display: input.Display, InputMode: input.InputMode}, nil
	}
	return domain.Command{Type: "session.quick", URL: input.URL, Engine: input.Engine, Display: input.Display, InputMode: input.InputMode}, nil
}

func controlCommand(owner string) func(controlInput) (domain.Command, error) {
	return func(input controlInput) (domain.Command, error) {
		if input.InputMode != "" && input.Operation != "acquire" {
			return domain.Command{}, fmt.Errorf("inputMode is only supported when acquiring control; choose rules, instant or natural")
		}
		command := domain.Command{SessionID: input.SessionID}
		switch input.Operation {
		case "acquire":
			command.Type = "session.acquire"
			command.Owner = owner
			command.InputMode = input.InputMode
		case "release", "stop":
			command.Type = "session." + input.Operation
		case "resume":
			return domain.Command{}, fmt.Errorf("a person must resume the session in the Aperture app; session resume is not available to agents")
		case "attention":
			command.Type = "session.attention"
			command.Reason = input.Reason
			if command.Reason == "" {
				command.Reason = "The agent needs human assistance."
			}
		default:
			return domain.Command{}, fmt.Errorf("operation must be acquire, release, stop or attention")
		}
		return command, nil
	}
}

func collectCommand(input collectInput) (domain.Command, error) {
	extract := domain.ExtractInput{Selector: input.Selector, Limit: input.Limit, Name: input.Name, Query: input.Query, CollectionID: input.CollectionID, ExpectedCount: input.ExpectedCount}
	raw, _ := json.Marshal(extract)
	return domain.Command{Type: "session.extract", SessionID: input.SessionID, Input: raw}, nil
}

func taskCommand(input taskToolInput) (domain.Command, error) {
	command := domain.Command{Type: "task." + input.Operation}
	switch input.Operation {
	case "defaults":
	case "list":
		fields := map[string]any{}
		if input.Query != "" {
			fields["query"] = input.Query
		}
		command.Input = paginatedInput(input.Cursor, input.Limit, fields)
	case "get":
		command.TaskID = input.TaskID
	case "preview":
		command.TaskID, command.SessionID = input.TaskID, input.SessionID
	case "archive":
		command.TaskID, command.RequestID = input.TaskID, input.RequestID
		command.Input = jsonInput(map[string]any{"expectedRevision": input.ExpectedRevision, "archived": input.Archived})
	default:
		return domain.Command{}, fmt.Errorf("operation must be defaults, list, get, preview or archive")
	}
	return command, nil
}

func runCommand(input runToolInput) (domain.Command, error) {
	command := domain.Command{Type: "run." + input.Operation, RequestID: input.RequestID}
	switch input.Operation {
	case "start":
		command.TaskID = input.TaskID
		if input.TaskRevision > 0 {
			command.Input = jsonInput(map[string]int{"taskRevision": input.TaskRevision})
		}
	case "repeat", "pause", "cancel":
		command.RunID = input.RunID
	case "resume":
		command.RunID = input.RunID
		command.Input = jsonInput(map[string]any{"expectedEpoch": input.ExpectedEpoch, "attentionId": input.AttentionID, "note": input.Note})
	case "export":
		command.RunID, command.Format = input.RunID, input.Format
	default:
		return domain.Command{}, fmt.Errorf("operation must be start, repeat, pause, cancel, resume or export; a person accepts baselines in the application")
	}
	return command, nil
}

func runOutputCommand(input runOutputInput) (domain.Command, error) {
	command := domain.Command{Type: "run." + input.View}
	switch input.View {
	case "list":
		command.Input = paginatedInput(input.Cursor, input.Limit, map[string]any{"taskId": input.TaskID})
	case "get":
		command.RunID = input.RunID
	case "records", "events":
		command.RunID = input.RunID
		command.Input = paginatedInput(input.Cursor, input.Limit, nil)
	case "compare":
		command.RunID = input.RunID
		command.Input = paginatedInput(input.Cursor, input.Limit, map[string]any{"baselineRunId": input.BaselineRunID})
	default:
		return domain.Command{}, fmt.Errorf("view must be list, get, records, events or compare")
	}
	return command, nil
}
