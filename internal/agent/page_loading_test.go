package agent

import (
	"aperture/internal/domain"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIFileWaitOption(t *testing.T) {
	for _, test := range []struct {
		value string
		want  int
	}{{"1", 1}, {"30000", 30000}} {
		cmd, err := cliFiles([]string{"session", "--wait-ms", test.value})
		if err != nil || cmd.TimeoutMS == nil || *cmd.TimeoutMS != test.want {
			t.Fatalf("files wait option %s: %+v %v", test.value, cmd.TimeoutMS, err)
		}
	}
	for _, args := range [][]string{
		{"session", "--wait-ms"}, {"session", "--wait-ms", "0"}, {"session", "--wait-ms", "30001"},
		{"session", "--wait-ms", "0.5"}, {"session", "--wait-ms", "30", "--wait-ms", "60"},
	} {
		if _, err := cliFiles(args); err == nil {
			t.Fatalf("accepted invalid file wait: %v", args)
		}
	}
}

func TestCLIPageLoadingAndPrivateOverrides(t *testing.T) {
	calls := make(chan domain.Command, 12)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "fixture-admin", Client: "loading-client"})
			return
		}
		if r.URL.Path == "/api/state" {
			io.WriteString(w, `{"profiles":[{"id":"owner","updatedAt":"2026-12-27T00:00:00Z","proxyId":"route","pageLoading":{"images":"placeholder","rules":[{"action":"allow","resource":"image","pattern":"*"}]}}],"proxies":[{"id":"route","revision":7}]}`)
			return
		}
		var cmd domain.Command
		if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
			t.Error(err)
			http.Error(w, "invalid", 400)
			return
		}
		calls <- cmd
		json.NewEncoder(w).Encode(domain.CommandResult{})
	}))
	defer server.Close()
	dir := t.TempDir()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "fixture")
	t.Setenv("APERTURE_CLIENT", "loading-client")
	t.Setenv("APERTURE_DATA_DIR", dir)
	run := func(stdin string, args ...string) domain.Command {
		t.Helper()
		input, err := os.CreateTemp(dir, "stdin")
		if err != nil {
			t.Fatal(err)
		}
		defer input.Close()
		if _, err = input.WriteString(stdin); err != nil {
			t.Fatal(err)
		}
		if _, err = input.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		old := os.Stdin
		os.Stdin = input
		defer func() { os.Stdin = old }()
		var out bytes.Buffer
		if err := RunCLI(t.Context(), dir, args, &out); err != nil {
			t.Fatalf("%s: %s", args[0], err)
		}
		select {
		case cmd := <-calls:
			return cmd
		default:
			t.Fatal("CLI did not send the command")
		}
		return domain.Command{}
	}
	q := run("", "quick", "https://example.test", "--save-bandwidth")
	if q.Type != "session.quick" || q.PageLoading == nil || q.PageLoading.Images != "placeholder" || !q.PageLoading.BlockMedia {
		t.Fatal("quick preset missing")
	}
	page := run("", "files", "session", "--page", "tab", "--limit", "500", "--find", "banner")
	if page.Type != "session.files" || page.PageID != "tab" || page.Find != "banner" || page.Limit == nil || *page.Limit != 500 || !page.OmitState {
		t.Fatalf("file query: %+v", page)
	}
	wait := run("", "files", "session", "--wait-ms", "150")
	if wait.Type != "session.files" || wait.TimeoutMS == nil || *wait.TimeoutMS != 150 {
		t.Fatalf("file query did not dispatch the wait: %+v", wait)
	}
	block := run(`{"site":"https://example.test","pattern":"https://cdn.test/banner.js","action":"block","resource":"script"}`, "loading", "block", "owner", "-")
	var savedRule domain.ProfileInput
	if json.Unmarshal(block.Input, &savedRule) != nil || block.ExpectedProfile == nil || block.ExpectedProfile.ProxyRevision != 7 || block.ExpectedProfile.ID != "owner" || savedRule.PageLoading == nil || savedRule.PageLoading.Images != "placeholder" || len(savedRule.PageLoading.Rules) != 2 || savedRule.PageLoading.Rules[0].Action != "block" || savedRule.PageLoading.Rules[1].Action != "allow" {
		t.Fatal("block lost the profile, first-match precedence, or review guard")
	}
	saved := run(`{"blockMedia":true}`, "loading", "set", "owner", "-")
	if saved.Type != "profile.update" || saved.ProfileID != "owner" || !strings.Contains(string(saved.Input), `"blockMedia":true`) {
		t.Fatal("loading settings missing")
	}
	if reset := run("", "loading", "reset", "owner"); !strings.Contains(string(reset.Input), `"pageLoading":null`) {
		t.Fatal("explicit reset missing")
	}
	if sample := run(`{"resource":"image","url":"https://sample.invalid/photo"}`, "loading", "preview", "-"); sample.Type != "pageLoading.preview" || !sample.OmitState {
		t.Fatal("bad dry run")
	}
	file := filepath.Join(dir, "hold.js")
	if err := os.WriteFile(file, []byte("test-only fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []domain.Command{
		run("", "overrides", "s", "preview-file", "id", file),
		run(`{"find":"old","content":"test-only fixture"}`, "overrides", "s", "preview-replace", "id", "-"),
	} {
		if cmd.Type != "session.overrides" || cmd.SessionID != "s" || !cmd.OmitState || !strings.Contains(string(cmd.Input), "test-only fixture") || strings.Contains(string(cmd.Input), dir) {
			t.Fatal("map must send content, never local paths")
		}
	}
	approval := run("", "overrides", "s", "enable", "preview")
	if !strings.Contains(string(approval.Input), `"previewId":"preview"`) {
		t.Fatal("missing preview binding")
	}
	for _, args := range [][]string{{"start", "saved", "--save-bandwidth"}, {"quick", "--save-bandwidth", "--save-bandwidth"}, {"loading", "set", "p", "{}"}, {"overrides", "s", "enable"}, {"overrides", "s", "enable", "one", "two"}, {"overrides", "s", "preview-replace", "id", "inline"}, {"overrides", "s", "preview-file", "id", dir}} {
		if err := RunCLI(t.Context(), dir, args, &bytes.Buffer{}); err == nil {
			t.Fatalf("invalid %s request sent", args[0])
		}
	}
	if len(calls) > 0 {
		t.Fatal("unexpected dispatch")
	}
	for _, args := range [][]string{{"files"}, {"files", "s", "--limit", "0"}, {"files", "s", "--limit", "501"}, {"files", "s", "--find", "abc", "--find", "x"}, {"files", "s", "--page", "p", "--cursor", "1"}, {"loading", "block", "missing", "{}"}} {
		if err := RunCLI(t.Context(), dir, args, &bytes.Buffer{}); err == nil {
			t.Fatal("dispatched an invalid file request")
		}
	}
	if len(calls) > 0 {
		t.Fatal("invalid file request reached the command API")
	}
}
