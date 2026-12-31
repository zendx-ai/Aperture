package agent

import (
	"encoding/json"
	"fmt"

	"aperture/internal/domain"
)

func startCommand(input startInput) (domain.Command, error) {
	if input.Dialogs != "" && input.Dialogs != domain.DialogAuto && input.Dialogs != domain.DialogAttention {
		return domain.Command{}, fmt.Errorf("dialogs must be auto or attention")
	}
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
	if input.Capture != nil {
		if err := validateCaptureStart(input.Capture, input.AllowedOrigins); err != nil {
			return domain.Command{}, err
		}
	}
	if input.Preset != "" {
		if _, ok := domain.PageLoadingPreset(input.Preset); !ok {
			return domain.Command{}, fmt.Errorf("preset must be minimal-ssr or direct-static")
		}
	}
	if input.Preset != "" && input.PageLoading != nil {
		return domain.Command{}, fmt.Errorf("choose either preset or pageLoading, not both")
	}
	if input.Preset != "" && input.lowBandwidth {
		return domain.Command{}, fmt.Errorf("choose either --preset or --save-bandwidth")
	}
	if input.lowBandwidth && input.PageLoading != nil {
		return domain.Command{}, fmt.Errorf("choose either --save-bandwidth or --page-loading")
	}
	if input.WaitMS == -1 {
		input.WaitMS = 0
	}
	if input.WaitMS < 0 || input.WaitMS > 60000 {
		return domain.Command{}, fmt.Errorf("waitMs must be an integer from 0 to 60000")
	}
	if input.ProfileID != "" || input.savedProfile {
		return domain.Command{Type: "session.start", WaitMS: input.WaitMS, Preset: input.Preset, PageLoading: input.PageLoading, Capture: input.Capture, ExpectedProfile: input.ExpectedProfile, ConsoleCapture: input.ConsoleCapture, ProfileID: input.ProfileID, Display: input.Display, InputMode: input.InputMode, Dialogs: input.Dialogs, AllowedOrigins: input.AllowedOrigins}, nil
	}
	if input.ExpectedProfile != nil {
		return domain.Command{}, fmt.Errorf("expectedProfile requires a saved profileId")
	}
	loading := input.PageLoading
	if input.lowBandwidth {
		loading = &domain.PageLoading{Images: "placeholder", BlockMedia: true}
	}
	if input.Preset != "" {
		loading = nil
	}
	return domain.Command{Type: "session.quick", WaitMS: input.WaitMS, Preset: input.Preset, Capture: input.Capture, PageLoading: loading, ConsoleCapture: input.ConsoleCapture, URL: input.URL, Engine: input.Engine, Display: input.Display, InputMode: input.InputMode, Dialogs: input.Dialogs, AllowedOrigins: input.AllowedOrigins}, nil
}

func controlCommand(owner string) func(controlInput) (domain.Command, error) {
	return func(input controlInput) (domain.Command, error) {
		if input.InputMode != "" && input.Operation != "acquire" {
			return domain.Command{}, fmt.Errorf("inputMode is only supported when acquiring control; choose rules, instant or natural")
		}
		command := domain.Command{SessionID: input.SessionID}
		if input.RequestID != "" && input.Operation != "recover" && input.Operation != "attach" {
			return domain.Command{}, fmt.Errorf("requestId is only supported when recovering or attaching control")
		}
		switch input.Operation {
		case "acquire":
			command.Type = "session.acquire"
			command.Owner = owner
			command.InputMode = input.InputMode
		case "recover", "attach", "detach", "release", "stop":
			command.Type = "session." + input.Operation
			command.RequestID = input.RequestID
		case "resume":
			return domain.Command{}, fmt.Errorf("a person must resume the session in the Aperture app; session resume is not available to agents")
		case "attention":
			command.Type = "session.attention"
			command.Reason = input.Reason
			if command.Reason == "" {
				command.Reason = "The agent needs human assistance."
			}
		default:
			return domain.Command{}, fmt.Errorf("operation must be acquire, recover, attach, detach, release, stop or attention")
		}
		return command, nil
	}
}

func collectCommand(input collectInput) (domain.Command, error) {
	extract := domain.ExtractInput{Selector: input.Selector, Limit: input.Limit, Name: input.Name, Query: input.Query, CollectionID: input.CollectionID, ExpectedCount: input.ExpectedCount}
	raw, _ := json.Marshal(extract)
	return domain.Command{Type: "session.extract", SessionID: input.SessionID, ExpectedTarget: input.ExpectedTarget, Input: raw}, nil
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
	if input.Operation != "start" && (input.ExpectedProfile != nil || input.TaskRevision != nil) {
		return domain.Command{}, fmt.Errorf("expectedProfile and taskRevision apply only to start")
	}
	if input.TaskRevision != nil && *input.TaskRevision <= 0 {
		return domain.Command{}, fmt.Errorf("taskRevision must be positive when provided")
	}
	if input.CaptureRevision != nil && (*input.CaptureRevision < 1 || (input.Operation != "start" && input.Operation != "repeat")) {
		return domain.Command{}, fmt.Errorf("captureRevision must be positive and applies only to start or repeat")
	}
	command := domain.Command{Type: "run." + input.Operation, RequestID: input.RequestID, CaptureRevision: input.CaptureRevision}
	switch input.Operation {
	case "start":
		command.TaskID = input.TaskID
		command.ExpectedProfile = input.ExpectedProfile
		if input.TaskRevision != nil {
			command.Input = jsonInput(map[string]int{"taskRevision": *input.TaskRevision})
		}
	case "repeat", "pause", "cancel":
		command.RunID = input.RunID
	case "resume":
		command.RunID = input.RunID
		command.Input = jsonInput(map[string]any{"expectedEpoch": input.ExpectedEpoch, "note": input.Note})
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

func openCommand(input openInput) (domain.Command, error) {
	if input.ProfileID == "" || input.URL == "" {
		return domain.Command{}, fmt.Errorf("open requires a profile ID and an HTTP or HTTPS URL")
	}
	return domain.Command{Type: "profile.open", ProfileID: input.ProfileID, URL: input.URL, RequestID: input.RequestID}, nil
}
