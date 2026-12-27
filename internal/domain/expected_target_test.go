package domain

import (
	"encoding/json"
	"testing"
)

func TestExpectedTargetWireContract(t *testing.T) {
	for _, tc := range []struct {
		kind, action, snapshot string
		valid                  bool
	}{
		{"session.act", `,"action":{"type":"click","ref":"control"}`, `"receipt"`, true},
		{"session.act", `,"action":{"type":"fill","ref":"control","text":"demo"}`, `"receipt"`, true},
		{"session.act", `,"action":{"type":"click","ref":"control"}`, `""`, false},
		{"session.act", `,"action":{"type":"click","ref":"control"}`, `null`, false},
		{"session.act", `,"action":{"type":"click","selector":"button"}`, `"receipt"`, false},
		{"session.act", `,"action":{"type":"back"}`, `"receipt"`, false},
		{"session.act", `,"action":{"type":"hover","ref":"control"}`, `"receipt"`, true},
		{"session.act", `,"action":{"type":"select","ref":"control","labels":["First"]}`, `"receipt"`, true},
		{"session.act", `,"action":{"type":"select","ref":"control","labels":["A","B"]}`, `"receipt"`, false},
		{"session.act", `,"action":{"type":"select","ref":"control","values":["A"]}`, `"receipt"`, false},
		{"session.extract", `,"input":{}`, `"receipt"`, false},
	} {
		var c Command
		wire := `{"type":"` + tc.kind + `","sessionId":"s"` + tc.action + `,"expectedTarget":{"generation":1,"pageId":"p","revision":1,"reviewedSnapshotId":` + tc.snapshot + `}}`
		if err := json.Unmarshal([]byte(wire), &c); (err == nil) != tc.valid {
			t.Errorf("unexpected review guard validation for %s: %v", wire, err)
		}
	}
	for _, kind := range []string{"session.act", "session.extract", "session.rows"} {
		payload := `,"action":{"type":"reload"}`
		if kind != "session.act" {
			payload = `,"input":{}`
		}
		for _, target := range []string{`{"generation":1,"pageId":"page-1","revision":0}`, `{"generation":2,"pageId":"page-1","revision":7}`} {
			var command Command
			if err := json.Unmarshal([]byte(`{"type":"`+kind+`","sessionId":"s"`+payload+`,"expectedTarget":`+target+`}`), &command); err != nil {
				t.Errorf("valid target rejected for %s: %v", kind, err)
			}
		}
		for _, target := range []string{`null`, `{}`, `{"generation":1,"pageId":"page-1"}`, `{"generation":0,"pageId":"page-1","revision":0}`, `{"generation":1,"pageId":"","revision":0}`, `{"generation":1,"pageId":"page-1","revision":-1}`, `{"generation":1,"pageId":"page-1","revision":0,"extra":true}`, `{"generation":1,"pageId":"page-1","revision":0,"revision":1}`, `{"generation":1,"pageId":"page-1","revision":null}`, `{"generation":1.5,"pageId":"page-1","revision":0}`} {
			var command Command
			if err := json.Unmarshal([]byte(`{"type":"`+kind+`","sessionId":"s"`+payload+`,"expectedTarget":`+target+`}`), &command); err == nil {
				t.Errorf("invalid target accepted for %s: %s", kind, target)
			}
		}
	}
	var command Command
	if err := json.Unmarshal([]byte(`{"type":"session.batch","sessionId":"s","input":{"actions":[{"type":"reload"}]},"expectedTarget":{"generation":1,"pageId":"page-1","revision":0}}`), &command); err == nil {
		t.Fatal("guard accepted on batch")
	}
}
