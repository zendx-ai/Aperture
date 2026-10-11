package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"aperture/internal/domain"
)

const Usage = `Aperture CLI

  state
  create <name>
  start <profile-id> [--display window|background|headless]
  quick [url] [--display window|background|headless]
  acquire <session-id>
  release <session-id>
  observe <session-id>
  act <session-id> <action-json>
  collect <session-id> [selector]
  stop <session-id>
  tasks [search]
  task-defaults
  task <task-id>
  task-save <task-input-json>
  run <task-id>
  runs [task-id]
  run-status <run-id>
  records <run-id> [cursor]
  events <run-id> [cursor]
  compare <run-id> [baseline-run-id]
  repeat|pause|cancel <run-id>
  resume <run-id> <epoch> [note] [attention-id]
  run-export <run-id> <json|csv|markdown>
  command <command-json>

Open the Aperture workspace first. APERTURE_URL, APERTURE_DATA_DIR and APERTURE_CLIENT select the connection. Declared submissions use proposal.create; review pending proposals in the app.
`

func RunCLI(ctx context.Context, dataDir string, args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Fprint(out, Usage)
		return nil
	}
	client, err := NewClient(dataDir, clientOwner("cli"), true)
	if err != nil {
		return err
	}
	if args[0] == "state" {
		state, err := client.State(ctx)
		if err != nil {
			return err
		}
		printJSON(out, CompactState(state))
		return nil
	}
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	var command domain.Command
	switch args[0] {
	case "create":
		name := arg(1)
		if name == "" {
			name = "New profile"
		}
		input, _ := json.Marshal(map[string]any{"name": name})
		command = domain.Command{Type: "profile.create", Input: input}
	case "start":
		var input startInput
		input, err = cliStartInput(args[1:], true)
		if err == nil {
			command, err = startCommand(input)
		}
	case "quick":
		var input startInput
		input, err = cliStartInput(args[1:], false)
		if err == nil {
			command, err = startCommand(input)
		}
	case "acquire":
		command, err = controlCommand(client.Owner)(controlInput{Operation: "acquire", SessionID: arg(1)})
	case "release":
		command, err = controlCommand(client.Owner)(controlInput{Operation: "release", SessionID: arg(1)})
	case "observe":
		command = domain.Command{Type: "session.observe", SessionID: arg(1)}
	case "act":
		var action domain.BrowserAction
		if err := domain.DecodeStrict(strings.NewReader(arg(2)), &action); err != nil {
			return err
		}
		command = domain.Command{Type: "session.act", SessionID: arg(1), Action: &action}
	case "collect":
		selector := arg(2)
		if selector == "" {
			selector = "article"
		}
		command, err = collectCommand(collectInput{SessionID: arg(1), Selector: selector, Name: "CLI collection"})
	case "stop":
		command, err = controlCommand(client.Owner)(controlInput{Operation: "stop", SessionID: arg(1)})
	case "command":
		if err := domain.DecodeStrict(strings.NewReader(arg(1)), &command); err != nil {
			return err
		}
	case "tasks":
		command, err = taskCommand(taskToolInput{Operation: "list", Query: arg(1)})
	case "task-defaults":
		command, err = taskCommand(taskToolInput{Operation: "defaults"})
	case "task":
		command, err = taskCommand(taskToolInput{Operation: "get", TaskID: arg(1)})
	case "task-save":
		command.Type = "task.save"
		var input any
		if err := domain.DecodeStrict(strings.NewReader(arg(1)), &input); err != nil {
			return err
		}
		command.Input = jsonInput(input)
	case "run":
		command, err = runCommand(runToolInput{Operation: "start", TaskID: arg(1)})
	case "runs":
		command, err = runOutputCommand(runOutputInput{View: "list", TaskID: arg(1)})
	case "run-status":
		command, err = runOutputCommand(runOutputInput{View: "get", RunID: arg(1)})
	case "records", "events":
		command, err = runOutputCommand(runOutputInput{View: args[0], RunID: arg(1), Cursor: arg(2)})
	case "compare":
		command, err = runOutputCommand(runOutputInput{View: "compare", RunID: arg(1), BaselineRunID: arg(2)})
	case "repeat", "pause", "cancel":
		command, err = runCommand(runToolInput{Operation: args[0], RunID: arg(1)})
	case "resume":
		var epoch int
		epoch, err = strconv.Atoi(arg(2))
		if err != nil || epoch < 1 {
			return fmt.Errorf("resume requires run-id, current epoch, optional note and attention-id")
		}
		command, err = runCommand(runToolInput{Operation: "resume", RunID: arg(1), ExpectedEpoch: epoch, Note: arg(3), AttentionID: arg(4)})
	case "run-export":
		command, err = runCommand(runToolInput{Operation: "export", RunID: arg(1), Format: arg(2)})
	default:
		return fmt.Errorf("Unknown command. Run with --help.")
	}
	if err != nil {
		return err
	}
	result, err := client.Send(ctx, command)
	if err != nil {
		return err
	}
	printJSON(out, PublicResult(result))
	return nil
}

func cliStartInput(args []string, saved bool) (startInput, error) {
	input := startInput{savedProfile: saved}
	position := ""
	seenDisplay, seenHeadless := false, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--display" || strings.HasPrefix(arg, "--display="):
			if seenDisplay {
				return input, fmt.Errorf("display may be specified only once")
			}
			seenDisplay = true
			value := strings.TrimPrefix(arg, "--display=")
			if arg == "--display" {
				i++
				if i == len(args) {
					return input, fmt.Errorf("--display requires window, background, or headless")
				}
				value = args[i]
			}
			input.Display = domain.DisplayMode(value)
			if !input.Display.Valid() {
				return input, fmt.Errorf("display must be window, background, or headless")
			}
		case arg == "--headless" || strings.HasPrefix(arg, "--headless="):
			if seenHeadless {
				return input, fmt.Errorf("headless may be specified only once")
			}
			seenHeadless = true
			value := true
			if arg != "--headless" {
				var err error
				value, err = strconv.ParseBool(strings.TrimPrefix(arg, "--headless="))
				if err != nil {
					return input, fmt.Errorf("headless must be true or false")
				}
			}
			input.Headless = &value
		case strings.HasPrefix(arg, "--"):
			return input, fmt.Errorf("unknown start option %s", arg)
		default:
			if position != "" {
				return input, fmt.Errorf("supply one profile ID or Quick-session URL")
			}
			position = arg
		}
	}
	if saved {
		input.ProfileID = position
	} else {
		input.URL = position
	}
	return input, nil
}

func printJSON(w io.Writer, value any) {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}
