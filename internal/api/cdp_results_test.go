package api

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"aperture/internal/workspace"
)

func TestCDPResultRetainsOnlyTheAdmittedSessionEnvelope(t *testing.T) {
	p := newCDPPolicy(workspace.ExternalCDPAccess{})
	const id = "owned"
	p.sessions[id] = cdpSession{target: "tab"}
	const input = `{"id":1,"sessionId":"owned","method":"Runtime.evaluate","params":{"expression":"value"}}`
	// Nested names are page data. Preserve their bytes and exact numeric values,
	// but never forward unknown fields from the protocol envelope.
	result := `{"result":{"type":"object","value":{"id":1234567890123456789,"extra":"<data>&","sessionId":"in-page","rows":"` + strings.Repeat("内容", 4096) + `"}}}`
	reply := []byte(`{"id":1,"sessionId":"owned","Ignored":"omit","SessionID":"omit","result":` + result + `}`)
	admit := func() {
		t.Helper()
		if _, reason := p.command([]byte(input)); reason != "" {
			t.Fatal(reason)
		}
	}
	admit()
	got := p.reply(reply, nil, t.Context())
	if len(got) != 1 {
		t.Fatalf("expected one response, got %d", len(got))
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(got[0], &envelope) != nil || len(envelope) != 3 || string(envelope["sessionId"]) != `"owned"` || string(envelope["id"]) != "1" {
		t.Fatal("unexpected response envelope")
	}
	var text struct {
		Result struct {
			Value struct {
				ID                     json.Number
				Extra, SessionID, Rows string
			}
		}
	}
	if json.Unmarshal(envelope["result"], &text) != nil || text.Result.Value.ID != "1234567890123456789" || text.Result.Value.Extra != "<data>&" || text.Result.Value.SessionID != "in-page" || text.Result.Value.Rows != strings.Repeat("内容", 4096) {
		t.Fatal("corrupted result")
	}
	if len(p.reply(reply, nil, t.Context())) != 0 {
		t.Fatal("a second response for one request was accepted")
	}
	admit()
	delete(p.sessions, id)
	if len(p.reply(reply, nil, t.Context())) != 0 {
		t.Fatal("a detached session received a response")
	}
}

func BenchmarkCDPRowResult(b *testing.B) {
	p := newCDPPolicy(workspace.ExternalCDPAccess{})
	p.sessions["owned"] = cdpSession{target: "tab"}
	items := make([][2]string, 100)
	for i := range items {
		items[i] = [2]string{"Synthetic title with visible research text for a reading list.", "https://example.test/detail/entry"}
	}
	payload, err := json.Marshal(map[string]any{"id": 1, "sessionId": "owned", "result": map[string]any{"result": map[string]any{"type": "object", "value": items}}})
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	for b.Loop() {
		p.pending[1] = cdpPending{method: "Runtime.evaluate", parent: "owned"}
		out := p.reply(payload, nil, b.Context())
		if len(out) != 1 || len(out[0]) != len(payload) || !bytes.Contains(out[0], []byte("example.test/detail/entry")) {
			b.Fatal("missing result")
		}
	}
}
