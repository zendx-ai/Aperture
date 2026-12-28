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
	for _, args := range [][]string{{"run", "saved-task"}, {"records", "run-cli", "opaque-cursor"}, {"resume", "run-cli", "7", "Continue after pause"}, {"run", "saved-task", "--capture-revision", "7"}, {"repeat", "run-cli", "--capture-revision", "5"}} {
		var output bytes.Buffer
		if err := RunCLI(t.Context(), t.TempDir(), args, &output); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if !strings.Contains(output.String(), "run-cli") {
			t.Fatalf("missing public result: %s", output.String())
		}
	}
	for i, rev := range []int{7, 5} {
		cmd := received[i+3]
		if cmd.CaptureRevision == nil || *cmd.CaptureRevision != rev || domain.CommandAuthorityFor(cmd) != domain.AuthorityAdmin || cmd.RequestID == "" {
			t.Fatalf("unapproved archive: %#v", cmd)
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

func TestRunShortcutRejectsUnusedReviewArguments(t *testing.T) {
	made := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		made++
		_ = json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "synthetic")
	var out bytes.Buffer
	if err := RunCLI(t.Context(), t.TempDir(), []string{"run", "task", "--expected-profile", "{}"}, &out); err == nil || made != 0 {
		t.Fatal("unknown review arguments were ignored")
	}
}

func TestMCPStartCarriesTaskAndProfileReview(t *testing.T) {
	var input runToolInput
	if err := json.Unmarshal([]byte(`{"operation":"start","taskId":"saved","taskRevision":3,"expectedProfile":{"id":"p","updatedAt":"u","proxyId":"px","proxyRevision":4}}`), &input); err != nil {
		t.Fatal(err)
	}
	c, err := runCommand(input)
	if err != nil || c.ExpectedProfile == nil || c.ExpectedProfile.ProxyRevision != 4 || !strings.Contains(string(c.Input), `"taskRevision":3`) {
		t.Fatal("review omitted from Run request")
	}
	input.Operation = "repeat"
	if _, err = runCommand(input); err == nil {
		t.Fatal("a repeat must reject an unexpected guard")
	}
}

func TestSavedProfileGuardStaysWithMCPStartAndAssignment(t *testing.T) {
	const review = `"expectedProfile":{"id":"p","updatedAt":"u","proxyId":"old","proxyRevision":4}`
	var start startInput
	if err := json.Unmarshal([]byte(`{"profileId":"p",`+review+`}`), &start); err != nil {
		t.Fatal(err)
	}
	cmd, err := startCommand(start)
	if err != nil || cmd.ExpectedProfile == nil || cmd.ExpectedProfile.ProxyRevision != 4 {
		t.Fatal("saved profile guard was omitted")
	}
	start.ProfileID = ""
	if _, err = startCommand(start); err == nil {
		t.Fatal("quick session took a saved profile guard")
	}
	var proxy proxyToolInput
	if err := json.Unmarshal([]byte(`{"operation":"bind","profileId":"p","proxyId":"new","expectedProxyIp":"203.0.113.7",`+review+`}`), &proxy); err != nil {
		t.Fatal(err)
	}
	cmd, err = proxyCommand(proxy)
	if err != nil || cmd.ExpectedProfile == nil || cmd.ExpectedProfile.ProxyID != "old" || !strings.Contains(string(cmd.Input), `"proxyId":"new"`) {
		t.Fatal("saved connection guard was omitted or replaced")
	}
	proxy.Operation = "list"
	proxy.ProfileID = ""
	proxy.ProxyID = ""
	proxy.ExpectedProxyIP = ""
	if _, err = proxyCommand(proxy); err == nil {
		t.Fatal("proxy list silently ignored review")
	}
}

func TestRunReviewNeverConvertsAnExplicitZeroToAnOmission(t *testing.T) {
	var in runToolInput
	if err := json.Unmarshal([]byte(`{"operation":"start","taskId":"task","taskRevision":0}`), &in); err != nil {
		t.Fatal(err)
	}
	if _, err := runCommand(in); err == nil {
		t.Fatal("zero task revision admitted a run")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("malformed shortcut reached server")
		w.WriteHeader(400)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "synthetic")
	for _, op := range []string{"repeat", "cancel", "pause"} {
		var out bytes.Buffer
		if err := RunCLI(t.Context(), t.TempDir(), []string{op, "R", "--task-revision", "3"}, &out); err == nil {
			t.Error("unexpected argument ignored")
		}
	}
}

func TestApprovalAppliesOnlyToReviewedRun(t *testing.T) {
	for _, operation := range []string{"pause", "cancel", "export", "resume", "start", "repeat"} {
		var input runToolInput
		if err := json.Unmarshal([]byte(`{"captureRevision":3}`), &input); err != nil {
			t.Fatal(err)
		}
		input.Operation = operation
		cmd, err := runCommand(input)
		if operation == "start" || operation == "repeat" {
			if err != nil || cmd.CaptureRevision == nil || *cmd.CaptureRevision != 3 || domain.CommandAuthorityFor(cmd) != domain.AuthorityAdmin {
				t.Errorf("%s lost admin approval", operation)
			}
		} else if err == nil {
			t.Errorf("%s ignored approval flag", operation)
		}
	}
}
