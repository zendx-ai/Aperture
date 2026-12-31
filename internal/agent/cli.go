package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"aperture/internal/domain"
)

const Usage = `Aperture CLI

  aperture cli [--client NAME] COMMAND

  state
  sessions [--mine]
  challenge <session-id>
  health <session-id>
  cache-stats
  persona list | presets | get <id> | delete <id> | capture-kit
  persona import <json-file|-> | create-preset <preset-id> [name] | lint <json-file|->
  wait-for-challenge <session-id> [--timeout-ms N]
  capacity [--wait-ms N]
  cleanup-plan <profile-id>
  doctor [--project ABSOLUTE_FOLDER]
  create <name>
  account list <profile-id> | account find -
  account save <profile-id> - | account remove <profile-id> -
  start <profile-id> [--preset minimal-ssr|direct-static | --page-loading JSON] [--wait-ms N] [--display window|background|headless] [--dialogs auto|attention] [--console-capture] [--allowed-origin https://example.test]
  quick [url] [--save-bandwidth | --preset minimal-ssr|direct-static | --page-loading JSON] [--wait-ms N] [--display window|background|headless] [--dialogs auto|attention] [--console-capture] [--allowed-origin https://example.test]
  restart <session-id> [--wait-ms N]
  page-loading <session-id> (--preset minimal-ssr|direct-static | --clear | -)
  fetch <session-id> -
  clone-warm <profile-id>
  start|quick ... --capture metadata|documents|all --allowed-origin ORIGIN [--capture-variant NAME]
  capture-stats <session-id>
  capture-export <session-id> [--request-id ID]
  capture-lookup <artifact-id> -
  capture-replay <artifact-id> [-]
  loading preview - | loading block <profile-id> - | loading set <profile-id> - | loading reset <profile-id>
  overrides <session-id> list | source <source-id> | disable <source-id> | clear | discard
  overrides <session-id> preview-file <source-id> <file or -> | preview-replace <source-id> -
  overrides <session-id> enable <preview-id>
  open <profile-id> <url> [--request-id ID]
  acquire <session-id>
  recover <session-id>
  attach <session-id> [--request-id ID]
  detach <session-id>
  release <session-id>
  observe <session-id> [--page page-id] [--find text] [--scope-ref ref|--scope-selector selector] [--interactive-only true|false] [--max-elements 1..500] [--diff] [--to-file]
  evaluate <session-id> <expression> [--page ID] [--frame SELECTOR] [--world isolated|page] [--timeout 1..30000] [--request-id ID]
  console|network <session-id> [--page ID] [--cursor CURSOR] [--limit 1..200]
  files <session-id> [--page ID] [--find URL_TEXT] [--limit 1..500] [--wait-ms 1..30000]
  act <session-id> <action-json> [--request-id ID] [--expected-target JSON]
  batch <session-id> <batch-json> [--request-id ID]
  upload <absolute-path>
  downloads <session-id>
  rows <session-id> <selector> [--limit 1..500] [--offset N] [--expected-target JSON]
  collect <session-id> [selector] [--limit 1..500] [--name TEXT] [--query TEXT] [--append COLLECTION_ID] [--expected-count N] [--expected-target JSON]
  stop <session-id>
  tasks [search]
  task-defaults
  task <task-id>
  task-save <task-input-json|->
  run <task-id> [--capture-revision N]
  runs [task-id]
  run-status <run-id>
  records <run-id> [cursor]
  events <run-id> [cursor]
  compare <run-id> [baseline-run-id]
  repeat <run-id> [--capture-revision N]
  pause|cancel <run-id>
  resume <run-id> <epoch> [note]
  run-export <run-id> <json|csv|markdown>
  command <command-json>
  command -    read one JSON command from stdin (up to 2 MiB). Use for private inputs.

Open the Aperture workspace first. APERTURE_URL, APERTURE_DATA_DIR and APERTURE_CLIENT select the connection. Account commands with - read private JSON from stdin. Declared submissions use proposal.create; review pending proposals in the app.
Admins can opt in to response evidence for authorized public content. Use command - for advanced capture settings. Export, lookup and offline replay require an admin connection. For a Task with response evidence, review its saved policy and pass --capture-revision N on run or repeat with admin access. Export also requires the current control grant. Lookup reads a JSON key with method GET, url, resource (document, xhr or fetch) and optional variant from stdin.
`

func RunCLI(ctx context.Context, dataDir string, args []string, out io.Writer) error {
	explicit := len(args) > 0 && args[0] == "--client"
	owner, args, err := clientArguments(args, clientOwner("cli"))
	if err != nil {
		return err
	}
	if explicit && len(args) == 0 {
		return fmt.Errorf("provide a command after --client NAME")
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Fprint(out, Usage)
		return nil
	}
	if args[0] == "doctor" {
		if explicit {
			return runDoctor(ctx, dataDir, args[1:], out, owner)
		}
		return RunDoctor(ctx, dataDir, args[1:], out)
	}
	client, err := NewClient(dataDir, owner, args[0] != "account")
	if err != nil {
		return err
	}
	defer client.Close()
	if args[0] == "capacity" {
		return runCapacity(ctx, client, args[1:], out)
	}
	if args[0] == "sessions" {
		if len(args) > 2 || (len(args) == 2 && args[1] != "--mine") {
			return fmt.Errorf("usage: sessions [--mine]")
		}
		list, err := client.sessions(ctx, len(args) == 2)
		if err != nil {
			return err
		}
		printJSON(out, list)
		return nil
	}
	if args[0] == "state" {
		state, err := client.State(ctx)
		if err != nil {
			return err
		}
		printJSON(out, CompactState(state))
		return nil
	}
	if args[0] == "persona" {
		return runPersonaCLI(ctx, client, args[1:], out)
	}
	if args[0] == "challenge" {
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" || strings.HasPrefix(args[1], "-") {
			return fmt.Errorf("usage: challenge <session-id>")
		}
		state, err := client.State(ctx)
		if err != nil {
			return err
		}
		for _, session := range state.Sessions {
			if session.ID == args[1] {
				printJSON(out, session.Challenge)
				return nil
			}
		}
		return fmt.Errorf("session not found: %s", args[1])
	}
	if args[0] == "upload" {
		if len(args) != 2 {
			return fmt.Errorf("upload requires one absolute file path")
		}
		result, err := client.Upload(ctx, args[1])
		if err != nil {
			return err
		}
		printJSON(out, result)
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
	case "cleanup-plan":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" || strings.HasPrefix(args[1], "-") {
			return fmt.Errorf("cleanup-plan expects a profile ID")
		}
		command = domain.Command{Type: "profile.cleanupPlan", ProfileID: args[1], OmitState: true}
	case "cache-stats":
		if len(args) != 1 {
			return fmt.Errorf("usage: cache-stats")
		}
		command = domain.Command{Type: "cache.stats", OmitState: true}
	case "health":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" || strings.HasPrefix(args[1], "-") {
			return fmt.Errorf("usage: health <session-id>")
		}
		command = domain.Command{Type: "session.health", SessionID: args[1], OmitState: true}
	case "wait-for-challenge":
		if len(args) != 2 && (len(args) != 4 || args[2] != "--timeout-ms" || args[3] == "") {
			return fmt.Errorf("usage: wait-for-challenge <session-id> [--timeout-ms N]")
		}
		command = domain.Command{Type: "session.waitForChallenge", SessionID: args[1], OmitState: true}
		if len(args) == 4 {
			n, err := strconv.Atoi(args[3])
			if err != nil || n < 100 || n > 120000 {
				return fmt.Errorf("--timeout-ms requires an integer from 100 to 120000")
			}
			command.TimeoutMS = &n
		}
	case "restart":
		if len(args) != 2 && (len(args) != 4 || args[2] != "--wait-ms" || args[3] == "") {
			return fmt.Errorf("usage: restart <session-id> [--wait-ms N]")
		}
		command = domain.Command{Type: "session.restart", SessionID: args[1]}
		if len(args) == 4 {
			n, err := strconv.Atoi(args[3])
			if err != nil || n < 0 || n > 60000 {
				return fmt.Errorf("--wait-ms requires an integer from 0 to 60000")
			}
			command.WaitMS = n
		}
	case "page-loading":
		if len(args) < 3 || strings.TrimSpace(args[1]) == "" || strings.HasPrefix(args[1], "-") {
			return fmt.Errorf("usage: page-loading <session-id> (--preset minimal-ssr|direct-static | --clear | -)")
		}
		switch {
		case len(args) == 3 && args[2] == "--clear":
			command = domain.Command{Type: "session.pageLoading", SessionID: args[1], Input: json.RawMessage(`{"pageLoading":null}`), OmitState: true}
		case len(args) == 4 && args[2] == "--preset":
			if _, ok := domain.PageLoadingPreset(args[3]); !ok {
				return fmt.Errorf("usage: page-loading <session-id> (--preset minimal-ssr|direct-static | --clear | -)")
			}
			raw, _ := json.Marshal(map[string]string{"preset": args[3]})
			command = domain.Command{Type: "session.pageLoading", SessionID: args[1], Input: raw, OmitState: true}
		case len(args) == 3 && args[2] == "-":
			rawInput, readErr := privateJSONInput(os.Stdin, &json.RawMessage{})
			if readErr != nil {
				return readErr
			}
			command = domain.Command{Type: "session.pageLoading", SessionID: args[1], Input: rawInput, OmitState: true}
		default:
			return fmt.Errorf("usage: page-loading <session-id> (--preset minimal-ssr|direct-static | --clear | -)")
		}
	case "fetch":
		if len(args) != 3 || strings.TrimSpace(args[1]) == "" || args[2] != "-" {
			return fmt.Errorf("usage: fetch <session-id> -")
		}
		rawInput, readErr := privateJSONInput(os.Stdin, &json.RawMessage{})
		if readErr != nil {
			return readErr
		}
		command = domain.Command{Type: "session.fetch", SessionID: args[1], Input: rawInput, OmitState: true}
	case "clone-warm":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" || strings.HasPrefix(args[1], "-") {
			return fmt.Errorf("usage: clone-warm <profile-id>")
		}
		command = domain.Command{Type: "profile.cloneWarm", ProfileID: args[1], OmitState: true}
	case "create":
		name := arg(1)
		if name == "" {
			name = "New profile"
		}
		input, _ := json.Marshal(map[string]any{"name": name})
		command = domain.Command{Type: "profile.create", Input: input}
	case "account":
		command, err = cliAccount(args[1:], os.Stdin)
	case "start":
		var input startInput
		input, err = cliStartInput(args[1:], true)
		if err == nil {
			command, err = startCommand(input)
		}
	case "open":
		if len(args) != 3 && (len(args) != 5 || args[3] != "--request-id" || args[4] == "") {
			return fmt.Errorf("open requires profile-id, URL, and optional --request-id ID")
		}
		command, err = openCommand(openInput{ProfileID: arg(1), URL: arg(2), RequestID: arg(4)})
	case "loading":
		if arg(1) == "block" {
			command, err = cliBlockFile(ctx, client, args[2:], os.Stdin)
		} else {
			command, err = cliLoading(args[1:], os.Stdin)
		}
	case "overrides":
		command, err = cliOverrides(args[1:], os.Stdin)
	case "quick":
		var input startInput
		input, err = cliStartInput(args[1:], false)
		if err == nil {
			command, err = startCommand(input)
		}
	case "acquire":
		command, err = controlCommand(client.Owner)(controlInput{Operation: "acquire", SessionID: arg(1)})
	case "recover":
		if len(args) != 2 && (len(args) != 4 || args[2] != "--request-id" || args[3] == "") {
			return fmt.Errorf("recover requires session-id and optional --request-id ID")
		}
		command, err = controlCommand(client.Owner)(controlInput{Operation: "recover", SessionID: arg(1), RequestID: arg(3)})
	case "attach":
		if len(args) != 2 && (len(args) != 4 || args[2] != "--request-id" || args[3] == "") {
			return fmt.Errorf("attach requires session-id and optional --request-id ID")
		}
		command, err = controlCommand(client.Owner)(controlInput{Operation: "attach", SessionID: arg(1), RequestID: arg(3)})
	case "detach":
		if len(args) != 2 {
			return fmt.Errorf("detach requires session-id")
		}
		command, err = controlCommand(client.Owner)(controlInput{Operation: "detach", SessionID: arg(1)})
	case "release":
		command, err = controlCommand(client.Owner)(controlInput{Operation: "release", SessionID: arg(1)})
	case "observe":
		command, err = cliObserveCommand(args[1:])
	case "evaluate":
		command, err = cliEvaluateCommand(args[1:])
	case "console", "network":
		command, err = cliDiagnosticCommand(args[0], args[1:])
	case "files":
		command, err = cliFiles(args[1:])
	case "capture-stats", "capture-export", "capture-lookup", "capture-replay":
		command, err = cliCapture(args[0], args[1:], os.Stdin)
	case "act":
		command, err = cliActCommand(args[1:])
	case "batch":
		if len(args) != 3 && (len(args) != 5 || args[3] != "--request-id" || args[4] == "") {
			return fmt.Errorf("batch requires session-id, batch JSON, and optional --request-id ID")
		}
		var batch domain.BatchInput
		if err := domain.DecodeStrict(strings.NewReader(arg(2)), &batch); err != nil {
			return err
		}
		raw, _ := json.Marshal(batch)
		command = domain.Command{Type: "session.batch", SessionID: arg(1), Input: raw, RequestID: arg(4)}
	case "downloads":
		command = domain.Command{Type: "session.downloads", SessionID: arg(1)}
	case "rows":
		command, err = cliRowsCommand(args[1:])
	case "collect":
		command, err = cliCollectCommand(args[1:])
	case "stop":
		command, err = controlCommand(client.Owner)(controlInput{Operation: "stop", SessionID: arg(1)})
	case "command":
		command, err = cliJSONCommand(args[1:], os.Stdin)
	case "tasks":
		command, err = taskCommand(taskToolInput{Operation: "list", Query: arg(1)})
	case "task-defaults":
		command, err = taskCommand(taskToolInput{Operation: "defaults"})
	case "task":
		command, err = taskCommand(taskToolInput{Operation: "get", TaskID: arg(1)})
	case "task-save":
		if len(args) != 2 {
			return fmt.Errorf("task-save expects a JSON object or - for stdin")
		}
		command.Type = "task.save"
		// Keep the original JSON so the service can reject duplicate opt-ins.
		if arg(1) == "-" {
			command.Input, err = privateJSONInput(os.Stdin, &json.RawMessage{})
		} else {
			err = domain.DecodeStrict(strings.NewReader(arg(1)), &command.Input)
		}
	case "run", "repeat":
		if (len(args) != 2 && len(args) != 4) || strings.TrimSpace(arg(1)) == "" || strings.HasPrefix(arg(1), "-") || (len(args) == 4 && args[2] != "--capture-revision") {
			return fmt.Errorf("%s expects an ID and optional --capture-revision N", args[0])
		}
		in := runToolInput{Operation: "start", TaskID: arg(1)}
		if args[0] == "repeat" {
			in = runToolInput{Operation: "repeat", RunID: arg(1)}
		}
		if len(args) == 4 {
			v, e := strconv.Atoi(args[3])
			if e != nil || v < 1 {
				return fmt.Errorf("--capture-revision requires the positive revision reviewed for this Run")
			}
			in.CaptureRevision = &v
		}
		command, err = runCommand(in)
	case "runs":
		command, err = runOutputCommand(runOutputInput{View: "list", TaskID: arg(1)})
	case "run-status":
		command, err = runOutputCommand(runOutputInput{View: "get", RunID: arg(1)})
	case "records", "events":
		command, err = runOutputCommand(runOutputInput{View: args[0], RunID: arg(1), Cursor: arg(2)})
	case "compare":
		command, err = runOutputCommand(runOutputInput{View: "compare", RunID: arg(1), BaselineRunID: arg(2)})
	case "pause", "cancel":
		if len(args) != 2 || strings.TrimSpace(arg(1)) == "" || strings.HasPrefix(arg(1), "-") {
			return fmt.Errorf("%s expects only RUN_ID", args[0])
		}
		command, err = runCommand(runToolInput{Operation: args[0], RunID: arg(1)})
	case "resume":
		var epoch int
		epoch, err = strconv.Atoi(arg(2))
		if err != nil || epoch < 1 || arg(1) == "" {
			return fmt.Errorf("resume requires run-id, current epoch and an optional note")
		}
		if len(args) > 4 {
			return fmt.Errorf("a person must resolve attention in the Aperture app")
		}
		command, err = runCommand(runToolInput{Operation: "resume", RunID: arg(1), ExpectedEpoch: epoch, Note: arg(3)})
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

func cliJSONCommand(args []string, stdin io.Reader) (domain.Command, error) {
	var cmd domain.Command
	if len(args) != 1 {
		return cmd, fmt.Errorf("command requires one JSON argument or - for stdin")
	}
	if args[0] != "-" {
		if err := domain.DecodeStrict(strings.NewReader(args[0]), &cmd); err != nil {
			return cmd, err
		}
	} else {
		data, err := io.ReadAll(io.LimitReader(stdin, domain.MaxCommandBytes+1))
		if err != nil || len(data) > domain.MaxCommandBytes {
			return cmd, fmt.Errorf("cannot read command from stdin within the 2 MiB limit")
		}
		if domain.DecodeStrict(bytes.NewReader(data), &cmd) != nil {
			// Decoder errors can quote private input, including an invalid field name.
			return domain.Command{}, fmt.Errorf("expected one valid Aperture JSON command on stdin, including requestId where required")
		}
	}
	if cmd.Capture != nil {
		if err := validateCaptureStart(cmd.Capture, cmd.AllowedOrigins); err != nil {
			return domain.Command{}, err
		}
	}
	return cmd, nil
}

func cliStartInput(args []string, saved bool) (startInput, error) {
	input := startInput{savedProfile: saved}
	position := ""
	variant := ""
	seenDisplay, seenHeadless := false, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--wait-ms" || strings.HasPrefix(arg, "--wait-ms="):
			if input.WaitMS != 0 {
				return input, fmt.Errorf("provide --wait-ms once")
			}
			value := strings.TrimPrefix(arg, "--wait-ms=")
			if arg == "--wait-ms" {
				i++
				if i == len(args) {
					return input, fmt.Errorf("--wait-ms requires an integer from 0 to 60000")
				}
				value = args[i]
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 || n > 60000 {
				return input, fmt.Errorf("--wait-ms requires an integer from 0 to 60000")
			}
			input.WaitMS = n
			if input.WaitMS == 0 {
				input.WaitMS = -1 // mark explicitly supplied; validated below
			}
		case arg == "--page-loading" || strings.HasPrefix(arg, "--page-loading="):
			if input.PageLoading != nil {
				return input, fmt.Errorf("provide --page-loading once")
			}
			value := strings.TrimPrefix(arg, "--page-loading=")
			if arg == "--page-loading" {
				i++
				if i == len(args) {
					return input, fmt.Errorf("--page-loading requires a JSON object")
				}
				value = args[i]
			}
			var pl domain.PageLoading
			if err := domain.DecodeStrict(strings.NewReader(value), &pl); err != nil {
				return input, fmt.Errorf("--page-loading must be a valid PageLoading JSON object: %w", err)
			}
			if _, err := pl.Compile(); err != nil {
				return input, fmt.Errorf("--page-loading: %w", err)
			}
			input.PageLoading = &pl
		case arg == "--preset" || strings.HasPrefix(arg, "--preset="):
			value := strings.TrimPrefix(arg, "--preset=")
			if arg == "--preset" {
				i++
				if i == len(args) {
					return input, fmt.Errorf("--preset requires minimal-ssr or direct-static")
				}
				value = args[i]
			}
			if _, ok := domain.PageLoadingPreset(value); !ok {
				return input, fmt.Errorf("--preset supports minimal-ssr or direct-static")
			}
			input.Preset = value
		case arg == "--save-bandwidth":
			if saved || input.lowBandwidth {
				return input, fmt.Errorf("use --save-bandwidth once on a quick session")
			}
			input.lowBandwidth = true
		case arg == "--console-capture":
			if input.ConsoleCapture {
				return input, fmt.Errorf("provide --console-capture once")
			}
			input.ConsoleCapture = true
		case arg == "--capture":
			i++
			if i == len(args) || input.Capture != nil {
				return input, fmt.Errorf("provide --capture once with metadata, documents or all")
			}
			mode := args[i]
			switch mode {
			case "metadata":
				mode = "none"
			case "documents", "all":
			default:
				return input, fmt.Errorf("--capture must be metadata, documents or all")
			}
			input.Capture = &domain.CapturePolicy{Enabled: true, CaptureBodies: mode}
		case arg == "--capture-variant":
			i++
			if i == len(args) || variant != "" || strings.TrimSpace(args[i]) == "" || strings.HasPrefix(args[i], "--") {
				return input, fmt.Errorf("provide --capture-variant once with a name")
			}
			variant = args[i]
		case arg == "--dialogs":
			i++
			if i == len(args) || input.Dialogs != "" {
				return input, fmt.Errorf("provide --dialogs once with auto or attention")
			}
			input.Dialogs = domain.DialogPolicy(args[i])
			if input.Dialogs != domain.DialogAuto && input.Dialogs != domain.DialogAttention {
				return input, fmt.Errorf("dialogs must be auto or attention")
			}
		case arg == "--allowed-origin":
			i++
			if i == len(args) {
				return input, fmt.Errorf("--allowed-origin requires an HTTP or HTTPS origin")
			}
			if input.AllowedOrigins == nil {
				input.AllowedOrigins = new([]string{})
			}
			*input.AllowedOrigins = append(*input.AllowedOrigins, args[i])
			if len(*input.AllowedOrigins) > 32 {
				return input, fmt.Errorf("provide at most 32 allowed origins")
			}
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
	if input.Capture != nil {
		if input.AllowedOrigins == nil {
			return input, fmt.Errorf("--capture requires --allowed-origin")
		}
		input.Capture.Variant = variant
	} else if variant != "" {
		return input, fmt.Errorf("--capture-variant requires --capture")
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

func observeCommand(input observeInput) (domain.Command, error) {
	if input.SessionID == "" {
		return domain.Command{}, fmt.Errorf("sessionId is required")
	}
	if input.InteractiveOnly == nil {
		input.InteractiveOnly = new(true)
	}
	if input.MaxElements != nil && (*input.MaxElements < 1 || *input.MaxElements > 500) {
		return domain.Command{}, fmt.Errorf("maxElements must be 1 to 500")
	}
	if input.Scope != nil {
		if err := (domain.Locator{Ref: input.Scope.Ref, Selector: input.Scope.Selector}).Validate(); err != nil {
			return domain.Command{}, fmt.Errorf("scope: %w", err)
		}
	}
	return domain.Command{Type: "session.observe", SessionID: input.SessionID, PageID: input.PageID, Find: input.Find, Scope: input.Scope, InteractiveOnly: input.InteractiveOnly, MaxElements: input.MaxElements, Diff: input.Diff, ToFile: input.ToFile}, nil
}

func cliObserveCommand(args []string) (domain.Command, error) {
	var input observeInput
	if len(args) == 0 {
		return domain.Command{}, fmt.Errorf("observe requires a session-id")
	}
	input.SessionID = args[0]
	for i := 1; i < len(args); i++ {
		flag := args[i]
		if flag == "--diff" {
			input.Diff = new(true)
			continue
		}
		if flag == "--to-file" {
			input.ToFile = new(true)
			continue
		}
		if i+1 >= len(args) {
			return domain.Command{}, fmt.Errorf("%s requires a value", flag)
		}
		i++
		value := args[i]
		switch flag {
		case "--page":
			input.PageID = value
		case "--find":
			input.Find = value
		case "--scope-ref", "--scope-selector":
			if input.Scope != nil {
				return domain.Command{}, fmt.Errorf("provide one scope")
			}
			input.Scope = &domain.ObservationScope{}
			if flag == "--scope-ref" {
				input.Scope.Ref = value
			} else {
				input.Scope.Selector = value
			}
		case "--interactive-only":
			if value != "true" && value != "false" {
				return domain.Command{}, fmt.Errorf("interactiveOnly must be true or false")
			}
			input.InteractiveOnly = new(value == "true")
		case "--max-elements":
			n, err := strconv.Atoi(value)
			if err != nil {
				return domain.Command{}, fmt.Errorf("maxElements must be 1 to 500")
			}
			input.MaxElements = &n
		default:
			return domain.Command{}, fmt.Errorf("unknown observe option %s", flag)
		}
	}
	return observeCommand(input)
}
