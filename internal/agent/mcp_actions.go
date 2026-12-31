package agent

import (
	"context"
	"encoding/json"

	"aperture/internal/domain"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type screenshotInput struct {
	SessionID string `json:"sessionId"`
	Image     *bool  `json:"image,omitempty"`
}

func screenshotTool(client *Client) func(context.Context, *mcp.CallToolRequest, screenshotInput) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *mcp.CallToolRequest, input screenshotInput) (*mcp.CallToolResult, any, error) {
		r, err := client.Send(ctx, domain.Command{Type: "session.screenshot", SessionID: input.SessionID, Image: input.Image})
		if err != nil {
			return toolError(err)
		}
		if r.Data.Image == nil {
			return nil, PublicResult(r), nil
		}
		img := r.Data.Image
		r.Data.Image = nil
		metadata := map[string]any{"artifact": r.Data.Artifact, "image": map[string]any{"mimeType": img.MIMEType, "width": img.Width, "height": img.Height}}
		if len(r.Data.RecoveryNotices) != 0 {
			metadata["recoveryNotices"] = r.Data.RecoveryNotices
		}
		if len(r.Data.ResumeNotes) != 0 {
			metadata["resumeNotes"] = r.Data.ResumeNotes
		}
		b, err := json.Marshal(metadata)
		if err != nil {
			return toolError(err)
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}, &mcp.ImageContent{Data: img.Data, MIMEType: img.MIMEType}}}, metadata, nil
	}
}

func actionSchema() *jsonschema.Schema {
	schema, err := jsonschema.For[domain.BrowserAction](nil)
	if err != nil {
		panic(err)
	}
	schema.Properties["type"].Enum = []any{"navigate", "click", "fill", "type", "press", "scroll", "back", "forward", "reload", "newPage", "switchPage", "closePage", "pointer", "upload", "wait", "hover", "select", "dialog"}
	condition, err := jsonschema.For[domain.WaitCondition](nil)
	if err != nil {
		panic(err)
	}
	condition.Properties["state"].Enum = []any{"visible", "hidden", "attached", "detached", "enabled"}
	schema.Properties["condition"] = condition
	schema.Properties["policy"].Enum = []any{"auto", "attention"}
	if wu, ok := schema.Properties["waitUntil"]; ok && wu != nil {
		wu.Enum = []any{"domcontentloaded", "commit", "none"}
	}
	return schema
}
