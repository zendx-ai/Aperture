package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"aperture/internal/domain"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type captureToolInput struct {
	Operation  string                `json:"operation" jsonschema:"Use stats for a session, export with its current control grant, lookup for saved bytes, or replay for offline browsing"`
	SessionID  string                `json:"sessionId,omitempty" jsonschema:"Required for stats and export"`
	RequestID  string                `json:"requestId,omitempty" jsonschema:"Optional idempotency key for export"`
	ArtifactID string                `json:"artifactId,omitempty" jsonschema:"Required for lookup and replay"`
	Input      *domain.CaptureLookup `json:"input,omitempty" jsonschema:"Exact offline lookup key, required for lookup, optional for replay"`
}

func validateCaptureStart(policy *domain.CapturePolicy, allowedOrigins *[]string) error {
	if allowedOrigins == nil {
		return fmt.Errorf("capture requires explicit allowedOrigins")
	}
	origins := *allowedOrigins
	if len(origins) > 32 {
		return fmt.Errorf("provide at most 32 allowed origins")
	}
	if _, err := domain.NormalizeCapture(policy, origins); err != nil {
		return err
	}
	seen := make(map[string]bool, len(origins))
	for _, origin := range origins {
		canonical, _ := domain.CanonicalOrigin(origin)
		if seen[canonical] {
			return fmt.Errorf("provide each allowed origin once")
		}
		seen[canonical] = true
	}
	return nil
}

func captureCommand(input captureToolInput) (domain.Command, error) {
	command := domain.Command{OmitState: true}
	switch input.Operation {
	case "stats", "export":
		if !validCaptureID(input.SessionID, 120) {
			return domain.Command{}, fmt.Errorf("provide a sessionId of 1 to 120 bytes")
		}
		command.Type = "session.capture." + input.Operation
		command.SessionID = input.SessionID
		if input.Operation == "export" {
			if input.RequestID != "" && !validCaptureID(input.RequestID, 200) {
				return domain.Command{}, fmt.Errorf("provide a requestId of 1 to 200 bytes")
			}
			command.RequestID = input.RequestID
		}
	case "lookup", "replay":
		if !validCaptureID(input.ArtifactID, 120) || input.Input == nil && input.Operation == "lookup" {
			return domain.Command{}, fmt.Errorf("provide an artifactId and an exact lookup input")
		}
		command.Type = "capture." + input.Operation
		command.ArtifactID = input.ArtifactID
		if input.Input != nil {
			if _, err := input.Input.Normalize(); err != nil {
				return domain.Command{}, err
			}
			command.Input = jsonInput(input.Input)
		}
	default:
		return domain.Command{}, fmt.Errorf("operation must be stats, export, lookup or replay")
	}
	return command, nil
}

func validCaptureID(id string, maxBytes int) bool {
	return id != "" && id == strings.TrimSpace(id) && len(id) <= maxBytes
}

func cliCapture(name string, args []string, stdin io.Reader) (domain.Command, error) {
	operation := strings.TrimPrefix(name, "capture-")
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return domain.Command{}, fmt.Errorf("%s requires an ID", name)
	}
	input := captureToolInput{Operation: operation}
	switch operation {
	case "stats":
		if len(args) != 1 {
			return domain.Command{}, fmt.Errorf("usage: capture-stats SESSION_ID")
		}
		input.SessionID = args[0]
	case "export":
		input.SessionID = args[0]
		if len(args) != 1 {
			if len(args) != 3 || args[1] != "--request-id" || !validCaptureID(args[2], 200) || strings.HasPrefix(args[2], "--") {
				return domain.Command{}, fmt.Errorf("usage: capture-export SESSION_ID [--request-id ID]")
			}
			input.RequestID = args[2]
		}
	case "lookup", "replay":
		input.ArtifactID = args[0]
		if len(args) == 1 && operation == "replay" {
			break
		}
		if len(args) != 2 || args[1] != "-" {
			return domain.Command{}, fmt.Errorf("provide %s ARTIFACT_ID - with the exact key on stdin", name)
		}
		lookup, err := captureLookupStdin(stdin)
		if err != nil {
			return domain.Command{}, err
		}
		input.Input = &lookup
	}
	return captureCommand(input)
}

func captureLookupStdin(stdin io.Reader) (domain.CaptureLookup, error) {
	const maxBytes = 16 << 10
	invalid := fmt.Errorf("provide one JSON lookup object on stdin within 16 KiB, with method, url, resource and optional variant")
	data, err := io.ReadAll(io.LimitReader(stdin, maxBytes+1))
	if err != nil || len(data) > maxBytes || !utf8.Valid(data) {
		return domain.CaptureLookup{}, invalid
	}
	var fields map[string]*string
	if json.Unmarshal(data, &fields) != nil || domain.CheckConfigFields(data, domain.CaptureLookup{}) != nil ||
		fields["method"] == nil || fields["url"] == nil || fields["resource"] == nil {
		return domain.CaptureLookup{}, invalid
	}
	lookup := domain.CaptureLookup{Method: *fields["method"], URL: *fields["url"], Resource: *fields["resource"]}
	if variant, supplied := fields["variant"]; supplied {
		if variant == nil {
			return domain.CaptureLookup{}, invalid
		}
		lookup.Variant = *variant
	}
	return lookup, nil
}

func checkedCaptureCall[In any](client *Client, build func(In) (domain.Command, error)) func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, any, error) {
	handle := call(client, build)
	return func(ctx context.Context, req *mcp.CallToolRequest, input In) (*mcp.CallToolResult, any, error) {
		// Schema validation works on a decoded map. Inspect the original
		// arguments too so duplicate fields cannot silently change an opt-in or key.
		if start, ok := any(input).(startInput); !ok || start.Capture != nil {
			if err := domain.CheckConfigFields(req.Params.Arguments, input); err != nil {
				return toolError(fmt.Errorf("capture arguments must use exact field names without duplicates"))
			}
		}
		return handle(ctx, req, input)
	}
}

func configureCaptureStartSchema(schema *jsonschema.Schema) {
	policy := schema.Properties["capture"]
	policy.Type, policy.Types = "object", nil
	policy.Description = "Opt in to authorized public response evidence for this session using an admin connection and explicit allowedOrigins."
	fields := policy.Properties
	fields["enabled"].Enum = []any{true}
	fields["captureBodies"].Enum = []any{"none", "documents", "all"}
	fields["captureBodies"].Description = "none collects metadata only (default). documents adds document bodies. all adds eligible document, XHR and fetch bodies."
	fields["variant"].Pattern = "^[a-zA-Z0-9_-]{0,48}$"
	fields["variant"].Description = "Optional nonsecret label for offline lookup."
	fields["maxBodyBytesPerResponse"].Minimum = new(float64(0))
	fields["maxBodyBytesPerResponse"].Maximum = new(float64(domain.CaptureBodyLimit))
	fields["maxTotalBytes"].Minimum = new(float64(0))
	fields["maxTotalBytes"].Maximum = new(float64(domain.CaptureTotalLimit))
	for _, name := range []string{"includeResourceTypes", "excludeResourceTypes", "includeMimeTypes"} {
		field := fields[name]
		field.Type, field.Types = "array", nil
		field.MinItems = new(1)
		field.UniqueItems = true
		if name != "includeMimeTypes" {
			field.Items.Enum = []any{"document", "xhr", "fetch"}
		}
	}
	schema.DependentSchemas = map[string]*jsonschema.Schema{"capture": {
		Required: []string{"allowedOrigins"},
		Properties: map[string]*jsonschema.Schema{"allowedOrigins": {
			Type: "array", MinItems: new(1), MaxItems: new(32), UniqueItems: true,
		}},
	}}
}

func captureToolSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[captureToolInput](nil)
	if err != nil {
		panic(err)
	}
	fields := schema.Properties
	fields["operation"].Enum = []any{"stats", "export", "lookup", "replay"}
	for name, limit := range map[string]int{"sessionId": 120, "artifactId": 120, "requestId": 200} {
		fields[name].MinLength = new(1)
		fields[name].MaxLength = new(limit)
	}
	lookup := fields["input"]
	lookup.Type, lookup.Types = "object", nil
	lookup.Properties["method"].Enum = []any{"GET"}
	lookup.Properties["resource"].Enum = []any{"document", "xhr", "fetch"}
	lookup.Properties["url"].MinLength = new(1)
	lookup.Properties["url"].MaxLength = new(2048)
	lookup.Properties["url"].Description = "Exact public HTTP(S) URL without credentials, query or fragment."
	lookup.Properties["variant"].Pattern = "^[a-zA-Z0-9_-]{0,48}$"
	lookup.Properties["variant"].Description = "The original nonsecret variant, if set."

	// The root describes the fields for clients. Each branch restricts which
	// fields may accompany its operation.
	branch := func(operation string, required []string, optional ...string) *jsonschema.Schema {
		properties := map[string]*jsonschema.Schema{"operation": {Enum: []any{operation}}}
		for _, name := range append(required, optional...) {
			properties[name] = &jsonschema.Schema{}
		}
		return &jsonschema.Schema{
			Required:             append([]string{"operation"}, required...),
			Properties:           properties,
			AdditionalProperties: schema.AdditionalProperties.CloneSchemas(),
		}
	}
	schema.OneOf = []*jsonschema.Schema{
		branch("stats", []string{"sessionId"}),
		branch("export", []string{"sessionId"}, "requestId"),
		branch("lookup", []string{"artifactId", "input"}),
		branch("replay", []string{"artifactId"}, "input"),
	}
	return schema
}
