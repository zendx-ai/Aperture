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
	"unicode/utf8"

	"aperture/internal/domain"
)

func cliFiles(args []string) (domain.Command, error) {
	if len(args) == 0 || args[0] == "" || strings.HasPrefix(args[0], "--") {
		return domain.Command{}, fmt.Errorf("files requires a session ID")
	}
	c := domain.Command{Type: "session.files", SessionID: args[0], OmitState: true}
	seen := map[string]bool{}
	for i := 1; i < len(args); i += 2 {
		flag := args[i]
		if i+1 >= len(args) || seen[flag] || strings.TrimSpace(args[i+1]) == "" {
			return domain.Command{}, fmt.Errorf("provide each files option once with a value")
		}
		seen[flag] = true
		value := args[i+1]
		switch flag {
		case "--page":
			c.PageID = value
		case "--find":
			c.Find = value
		case "--limit":
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > 500 {
				return domain.Command{}, fmt.Errorf("--limit requires 1 to 500")
			}
			c.Limit = &n
		case "--wait-ms":
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 || n > 30000 {
				return domain.Command{}, fmt.Errorf("--wait-ms requires 1 to 30000")
			}
			c.TimeoutMS = &n
		default:
			return domain.Command{}, fmt.Errorf("files accepts --page, --find, --limit and --wait-ms")
		}
	}
	return c, nil
}

// Read, merge and update under the profile revision guard. Do not save a
// partial policy or silently change which rule wins after a concurrent edit.
func cliBlockFile(ctx context.Context, client *Client, args []string, stdin io.Reader) (domain.Command, error) {
	var zero domain.Command
	if len(args) != 2 || args[0] == "" || args[1] != "-" {
		return zero, fmt.Errorf("use loading block PROFILE_ID - with a single file rule on stdin")
	}
	var rule domain.ResourceRule
	raw, err := privateJSONInput(stdin, &rule)
	if err != nil || domain.CheckConfigFields(raw, &rule) != nil || rule.Site == nil || rule.Action != "block" || strings.Contains(rule.Pattern, "*") {
		return zero, fmt.Errorf("supply one exact blockRule with its website from files")
	}
	file := domain.PageFile{Method: "GET", Resource: rule.Resource, URL: rule.Pattern}
	if file.SuggestBlock(*rule.Site) == nil {
		return zero, fmt.Errorf("use an exact file address and its website from files")
	}
	state, err := client.State(ctx)
	if err != nil {
		return zero, err
	}
	for _, profile := range state.Profiles {
		if profile.ID != args[0] || profile.TrashedAt != nil || profile.Disposable {
			continue
		}
		guard := &domain.ExpectedProfile{ID: profile.ID, UpdatedAt: profile.UpdatedAt}
		if profile.ProxyID != nil {
			guard.ProxyID = *profile.ProxyID
			guard.ProxyRevision, err = client.fileRuleProxyRevision(ctx, state, guard.ProxyID)
			if err != nil {
				return zero, err
			}
		}
		var policy domain.PageLoading
		if profile.PageLoading != nil {
			policy = *profile.PageLoading
		}
		// Reapplying an identical first rule should not consume a second slot.
		if len(policy.Rules) == 0 || !bytes.Equal(jsonInput(policy.Rules[0]), jsonInput(rule)) {
			policy.Rules = append([]domain.ResourceRule{rule}, policy.Rules...)
		}
		if _, err = policy.Compile(); err != nil {
			return zero, err
		}
		return domain.Command{Type: "profile.update", ProfileID: profile.ID, ExpectedProfile: guard, Input: jsonInput(map[string]any{"pageLoading": policy}), OmitState: true}, nil
	}
	return zero, fmt.Errorf("select a saved profile and stop its browser before adding a file rule")
}

func (c *Client) fileRuleProxyRevision(ctx context.Context, state domain.WorkspaceState, id string) (int, error) {
	for _, p := range state.Proxies {
		if p.ID == id {
			return p.Revision, nil
		}
	}
	// State intentionally omits older entries in large inventories.
	for cursor := ""; ; {
		response, err := c.Send(ctx, domain.Command{Type: "proxy.list", Cursor: cursor, Limit: new(500), OmitState: true})
		if err != nil {
			return 0, err
		}
		list := response.Data.Proxies
		if list == nil {
			break
		}
		for _, p := range list.Items {
			if p.ID == id {
				return p.Revision, nil
			}
		}
		if list.NextCursor == "" || list.NextCursor == cursor {
			break
		}
		cursor = list.NextCursor
	}
	return 0, fmt.Errorf("the saved connection changed. Review the profile again")
}

func privateJSONInput(stdin io.Reader, value any) (json.RawMessage, error) {
	data, err := io.ReadAll(io.LimitReader(stdin, domain.MaxCommandBytes+1))
	if err != nil || len(data) > domain.MaxCommandBytes || !utf8.Valid(data) || domain.DecodeStrict(bytes.NewReader(data), value) != nil {
		return nil, fmt.Errorf("supply one valid JSON object on stdin within 2 MiB")
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return nil, fmt.Errorf("supply one JSON object")
	}
	return data, nil
}

func cliLoading(args []string, stdin io.Reader) (domain.Command, error) {
	var cmd domain.Command
	switch {
	case len(args) == 2 && args[0] == "preview" && args[1] == "-":
		sample := domain.LoadingPreview{}
		data, err := privateJSONInput(stdin, &sample)
		if err != nil {
			return cmd, err
		}
		if _, err = sample.Preview(); err != nil {
			return cmd, err
		}
		return domain.Command{Type: "pageLoading.preview", Input: data, OmitState: true}, nil
	case len(args) == 3 && args[0] == "set" && args[1] != "" && args[2] == "-":
		var policy domain.PageLoading
		data, err := privateJSONInput(stdin, &policy)
		if err != nil {
			return cmd, err
		}
		if _, err = policy.Compile(); err != nil {
			return cmd, err
		}
		return domain.Command{Type: "profile.update", ProfileID: args[1], Input: jsonInput(map[string]any{"pageLoading": data}), OmitState: true}, nil
	case len(args) == 2 && args[0] == "reset" && args[1] != "":
		return domain.Command{Type: "profile.update", ProfileID: args[1], Input: jsonInput(map[string]any{"pageLoading": nil}), OmitState: true}, nil
	default:
		return cmd, fmt.Errorf("use loading preview -, set PROFILE_ID - or reset PROFILE_ID")
	}
}

func cliOverrides(args []string, stdin io.Reader) (domain.Command, error) {
	var cmd domain.Command
	invalid := fmt.Errorf("supply a session ID and a valid overrides operation. See --help")
	if len(args) < 2 || args[0] == "" {
		return cmd, invalid
	}
	in := domain.PageOverrideInput{Operation: args[1]}
	switch args[1] {
	case "list", "clear", "discard":
		if len(args) != 2 {
			return cmd, invalid
		}
	case "source", "disable", "enable":
		if len(args) != 3 || args[2] == "" {
			return cmd, invalid
		}
		if in.Operation == "enable" {
			in.PreviewID = args[2]
		} else {
			in.SourceID = args[2]
		}
	case "preview-file", "preview-replace":
		if len(args) != 4 || args[2] == "" {
			return cmd, invalid
		}
		in.Operation = "preview"
		in.SourceID = args[2]
		if args[1] == "preview-replace" {
			if args[3] != "-" {
				return cmd, invalid
			}
			var patch struct {
				Find    string  `json:"find"`
				Content *string `json:"content"`
			}
			if _, err := privateJSONInput(stdin, &patch); err != nil || patch.Find == "" || patch.Content == nil {
				return cmd, fmt.Errorf("provide find and content as JSON strings on stdin")
			}
			in.Mode, in.Find, in.Content = "replace", patch.Find, patch.Content
		} else {
			source := stdin
			if args[3] != "-" {
				info, err := os.Stat(args[3])
				if err != nil || !info.Mode().IsRegular() || info.Size() > domain.MaxOverrideBytes {
					return cmd, fmt.Errorf("choose a regular UTF-8 file up to 128 KiB")
				}
				file, err := os.Open(args[3])
				if err != nil {
					return cmd, fmt.Errorf("cannot read local file")
				}
				defer file.Close()
				source = file
			}
			data, err := io.ReadAll(io.LimitReader(source, domain.MaxOverrideBytes+1))
			if err != nil || len(data) > domain.MaxOverrideBytes || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
				return cmd, fmt.Errorf("expected up to 128 KiB of UTF-8 source")
			}
			in.Mode, in.Content = "map", new(string(data))
		}
	default:
		return cmd, invalid
	}
	return domain.Command{Type: "session.overrides", SessionID: args[0], Input: jsonInput(in), OmitState: true}, nil
}
