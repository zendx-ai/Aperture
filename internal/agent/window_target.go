package agent

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"aperture/internal/domain"
)

// An unrecognized option (especially a guard) must never silently turn a
// requested operation into an unguarded one on the currently active page.
func targetOptions(args []string, allowed ...string) (map[string]string, *domain.ExpectedTarget, error) {
	options := make(map[string]string)
	var target *domain.ExpectedTarget
	for len(args) > 0 {
		flag := args[0]
		if flag != "--expected-target" && !slices.Contains(allowed, flag) {
			return nil, nil, fmt.Errorf("unexpected option, check the command with --help")
		}
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" || strings.HasPrefix(args[1], "--") || options[flag] != "" {
			return nil, nil, fmt.Errorf("provide %s once with a value", flag)
		}
		options[flag] = args[1]
		if flag == "--expected-target" {
			target = new(domain.ExpectedTarget)
			if err := domain.DecodeStrict(strings.NewReader(args[1]), target); err != nil {
				return nil, nil, fmt.Errorf("invalid --expected-target: %w", err)
			}
		}
		args = args[2:]
	}
	return options, target, nil
}

func cliActCommand(args []string) (domain.Command, error) {
	if len(args) < 2 || args[0] == "" {
		return domain.Command{}, fmt.Errorf("act requires session-id and action JSON")
	}
	options, target, err := targetOptions(args[2:], "--request-id")
	if err != nil {
		return domain.Command{}, err
	}
	var action domain.BrowserAction
	if err := domain.DecodeStrict(strings.NewReader(args[1]), &action); err != nil {
		return domain.Command{}, err
	}
	return domain.Command{Type: "session.act", SessionID: args[0], Action: &action, RequestID: options["--request-id"], ExpectedTarget: target}, nil
}

func cliCollectCommand(args []string) (domain.Command, error) {
	if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "--") {
		return domain.Command{}, fmt.Errorf("collect requires session-id")
	}
	input := collectInput{SessionID: args[0], Selector: "article", Name: "CLI collection"}
	args = args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "--") {
		if args[0] != "" {
			input.Selector = args[0]
		}
		args = args[1:]
	}
	options, target, err := targetOptions(args, "--limit", "--append", "--name", "--query", "--expected-count")
	if err != nil {
		return domain.Command{}, err
	}
	input.ExpectedTarget = target
	input.CollectionID = options["--append"]
	input.Query = options["--query"]
	if name := options["--name"]; name != "" {
		input.Name = name
	}
	if raw := options["--limit"]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > domain.ExtractionMaxRecords {
			return domain.Command{}, fmt.Errorf("--limit must be 1 to %d", domain.ExtractionMaxRecords)
		}
		input.Limit = &n
	}
	if raw := options["--expected-count"]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > domain.ExtractionMaxExpectedCount {
			return domain.Command{}, fmt.Errorf("--expected-count must be 0 to %d", domain.ExtractionMaxExpectedCount)
		}
		input.ExpectedCount = &n
	}
	return collectCommand(input)
}
