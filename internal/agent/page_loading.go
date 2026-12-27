package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"aperture/internal/domain"
)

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
