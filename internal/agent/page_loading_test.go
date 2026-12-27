package agent

import (
	"aperture/internal/domain"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIPageLoadingAndPrivateOverrides(t *testing.T) {
	calls := make(chan domain.Command, 12)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "fixture-admin", Client: "loading-client"})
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
}
