package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestCLITaskRunAndPagedOutput(t *testing.T) {
	var received []domain.Command
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var command domain.Command
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
			t.Error(err)
			http.Error(w, "invalid command", 400)
			return
		}
		received = append(received, command)
		_ = json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Run: &domain.Run{ID: "run-cli", Status: "queued"}}})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "cli-test-token")
	t.Setenv("APERTURE_DATA_DIR", t.TempDir())
	for _, args := range [][]string{{"run", "saved-task"}, {"records", "run-cli", "opaque-cursor"}, {"resume", "run-cli", "7", "Continue after pause"}} {
		var output bytes.Buffer
		if err := RunCLI(t.Context(), t.TempDir(), args, &output); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(output.String(), "run-cli") {
			t.Fatalf("missing public result: %s", output.String())
		}
	}
	if received[0].Type != "run.start" || received[0].TaskID != "saved-task" || received[0].RequestID == "" {
		t.Fatalf("missing durable start identity: %#v", received[0])
	}
	if received[1].Type != "run.records" || !strings.Contains(string(received[1].Input), "opaque-cursor") {
		t.Fatalf("cursor lost: %#v", received[1])
	}
	if received[2].Type != "run.resume" || !strings.Contains(string(received[2].Input), `"expectedEpoch":7`) || !strings.Contains(string(received[2].Input), "Continue after pause") || strings.Contains(string(received[2].Input), "attentionId") || domain.CommandAuthorityFor(received[2]) != domain.AuthorityRun {
		t.Fatalf("resume contract lost: %#v", received[2])
	}
}

func TestCLIRejectsMalformedTaskInputsBeforeSending(t *testing.T) {
	t.Setenv("APERTURE_DATA_DIR", t.TempDir())
	t.Setenv("APERTURE_URL", "http://127.0.0.1:1")
	for _, test := range []struct {
		args    []string
		message string
	}{
		{[]string{"task-save", `{} {}`}, "provide one JSON object\n"},
		{[]string{"task-save", `{} trailing`}, "provide one JSON object\n"},
		{[]string{"resume", "run-cli", "0"}, "resume requires run-id, current epoch and an optional note\n"},
		{[]string{"resume", "run-cli", "invalid"}, "resume requires run-id, current epoch and an optional note\n"},
		{[]string{"resume", "run-cli", "7", "Retry note", "attention-1"}, "a person must resolve attention in the Aperture app\n"},
		{[]string{"unknown"}, "Unknown command. Run with --help.\n"},
	} {
		var output bytes.Buffer
		if err := RunCLI(t.Context(), t.TempDir(), test.args, &output); err == nil || err.Error()+"\n" != test.message || output.Len() != 0 {
			t.Fatalf("%v: output=%q error=%v", test.args, output.String(), err)
		}
	}
}

func TestCLIQueriesOmitEmptyOptionalFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var command domain.Command
		if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
			t.Error(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(command.Input, &fields); err != nil {
			t.Error(err)
		}
		for _, field := range []string{"query", "cursor"} {
			if _, ok := fields[field]; ok {
				t.Errorf("%s sent empty optional %s: %s", command.Type, field, command.Input)
			}
		}
		_ = json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "cli-query-test")
	for _, args := range [][]string{{"tasks"}, {"records", "run-1"}, {"events", "run-1"}} {
		var out bytes.Buffer
		if err := RunCLI(t.Context(), t.TempDir(), args, &out); err != nil {
			t.Fatal(err)
		}
	}
}
