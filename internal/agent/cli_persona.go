package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/persona"
)

func runPersonaCLI(ctx context.Context, client *Client, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: persona list|presets|get|import|create-preset|lint|delete|capture-kit")
	}
	switch args[0] {
	case "list":
		res, err := client.Send(ctx, domain.Command{Type: "persona.list", OmitState: true})
		if err != nil {
			return err
		}
		printJSON(out, res.Data.PersonaSummaries)
		return nil
	case "presets":
		res, err := client.Send(ctx, domain.Command{Type: "persona.presets", OmitState: true})
		if err != nil {
			return err
		}
		printJSON(out, res.Data.PersonaPresets)
		return nil
	case "get":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("usage: persona get <id>")
		}
		res, err := client.Send(ctx, domain.Command{Type: "persona.get", ID: args[1], OmitState: true})
		if err != nil {
			return err
		}
		printJSON(out, res.Data.Persona)
		return nil
	case "import":
		if len(args) != 2 {
			return fmt.Errorf("usage: persona import <json-file|->")
		}
		raw, err := readPersonaCLIInput(args[1])
		if err != nil {
			return err
		}
		res, err := client.Send(ctx, domain.Command{Type: "persona.import", Input: raw, OmitState: true})
		if err != nil {
			return err
		}
		printJSON(out, map[string]any{"persona": res.Data.PersonaSummary, "lintFindings": res.Data.LintFindings})
		return nil
	case "create-preset":
		if len(args) < 2 || len(args) > 3 {
			return fmt.Errorf("usage: persona create-preset <preset-id> [name]")
		}
		payload := map[string]any{"presetId": args[1]}
		if len(args) == 3 {
			payload["name"] = args[2]
		}
		res, err := client.Send(ctx, domain.Command{Type: "persona.createFromPreset", Input: jsonInput(payload), OmitState: true})
		if err != nil {
			return err
		}
		printJSON(out, res.Data.PersonaSummary)
		return nil
	case "lint":
		if len(args) != 2 {
			return fmt.Errorf("usage: persona lint <json-file|->")
		}
		raw, err := readPersonaCLIInput(args[1])
		if err != nil {
			return err
		}
		res, err := client.Send(ctx, domain.Command{Type: "persona.lint", Input: raw, OmitState: true})
		if err != nil {
			return err
		}
		printJSON(out, res.Data.LintFindings)
		return nil
	case "delete":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return fmt.Errorf("usage: persona delete <id>")
		}
		if _, err := client.Send(ctx, domain.Command{Type: "persona.delete", ID: args[1], OmitState: true}); err != nil {
			return err
		}
		printJSON(out, map[string]any{"deleted": args[1]})
		return nil
	case "capture-kit":
		if len(args) == 2 && args[1] == "--html" {
			_, err := io.WriteString(out, persona.CaptureKitHTML())
			return err
		}
		fmt.Fprintf(out, "%s/capture-kit\n", strings.TrimRight(client.Endpoint, "/"))
		return nil
	default:
		return fmt.Errorf("unknown persona subcommand %q", args[0])
	}
}

func readPersonaCLIInput(target string) (json.RawMessage, error) {
	var raw []byte
	var err error
	if target == "-" {
		raw, err = io.ReadAll(io.LimitReader(os.Stdin, persona.MaxDocumentBytes+1))
	} else {
		raw, err = os.ReadFile(target)
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > persona.MaxDocumentBytes {
		return nil, fmt.Errorf("persona input exceeds %d bytes", persona.MaxDocumentBytes)
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("persona input must be valid JSON")
	}
	return json.RawMessage(raw), nil
}
