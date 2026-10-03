package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"aperture/internal/domain"
)

const Usage = `Aperture CLI

  state
  create <name>
  start <profile-id>
  quick [url]
  acquire <session-id>
  release <session-id>
  observe <session-id>
  act <session-id> <action-json>
  collect <session-id> [selector]
  stop <session-id>
  command <command-json>

Open the Aperture workspace first. APERTURE_URL, APERTURE_DATA_DIR and APERTURE_CLIENT select the connection. Declared submissions use proposal.create; review pending proposals in the app.
`

func RunCLI(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Fprint(out, Usage)
		return 0
	}
	client, err := NewClient("", true)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	if args[0] == "state" {
		state, err := client.State(ctx)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		printJSON(out, CompactState(state))
		return 0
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
		command = domain.Command{Type: "session.start", ProfileID: arg(1)}
	case "quick":
		command = domain.Command{Type: "session.quick", URL: arg(1)}
	case "acquire":
		command = domain.Command{Type: "session.acquire", SessionID: arg(1), Owner: client.Owner}
	case "release":
		command = domain.Command{Type: "session.release", SessionID: arg(1)}
	case "observe":
		command = domain.Command{Type: "session.observe", SessionID: arg(1)}
	case "act":
		var action domain.BrowserAction
		if err := strictJSON(arg(2), &action); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
		command = domain.Command{Type: "session.act", SessionID: arg(1), Action: &action}
	case "collect":
		selector := arg(2)
		if selector == "" {
			selector = "article"
		}
		input, _ := json.Marshal(domain.ExtractInput{Selector: selector, Name: "CLI collection"})
		command = domain.Command{Type: "session.extract", SessionID: arg(1), Input: input}
	case "stop":
		command = domain.Command{Type: "session.stop", SessionID: arg(1)}
	case "command":
		if err := strictJSON(arg(1), &command); err != nil {
			fmt.Fprintln(errOut, err)
			return 1
		}
	default:
		fmt.Fprintln(errOut, "Unknown command. Run with --help.")
		return 1
	}
	result, err := client.Send(ctx, command)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	printJSON(out, PublicResult(result))
	return 0
}

func strictJSON(input string, target any) error {
	decoder := json.NewDecoder(strings.NewReader(input))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("provide one JSON object")
	}
	return nil
}
func printJSON(w io.Writer, value any) {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}
