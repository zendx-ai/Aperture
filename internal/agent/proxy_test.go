package agent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"aperture/internal/domain"
)

func TestCLICommandReadsPrivateStdin(t *testing.T) {
	const marker = "private-ingress-value"
	const cmd = `{"type":"proxy.create","requestId":"test-once","input":{"name":"Assigned","host":"gateway.invalid","port":8080,"scheme":"http","username":"internal","password":"` + marker + `"}}`
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/whoami":
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "local"})
		case "/api/command":
			var c domain.Command
			if json.NewDecoder(r.Body).Decode(&c) != nil || c.Type != "proxy.create" || c.RequestID != "test-once" || !bytes.Contains(c.Input, []byte(marker)) {
				t.Error("proxy command did not reach the server intact")
			}
			calls.Add(1)
			json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Proxy: &domain.Proxy{ID: "saved-id"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "synthetic-cli")
	dir := t.TempDir()
	run := func(input string, args ...string) error {
		t.Helper()
		file, err := os.CreateTemp(dir, "private-command")
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err = file.WriteString(input); err != nil {
			t.Fatal(err)
		}
		if _, err = file.Seek(0, 0); err != nil {
			t.Fatal(err)
		}
		original := os.Stdin
		os.Stdin = file
		defer func() { os.Stdin = original }()
		var out bytes.Buffer
		err = RunCLI(t.Context(), dir, append([]string{"command", "-"}, args...), &out)
		if strings.Contains(out.String(), marker) || (err != nil && strings.Contains(err.Error(), marker)) {
			t.Fatal("private command appeared in client output")
		}
		if err == nil && !strings.Contains(out.String(), "saved-id") {
			t.Fatal("missing proxy result")
		}
		return err
	}
	if err := run(cmd + "\n"); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"", cmd + cmd, cmd + strings.Repeat(" ", 2<<20), `{"type":"` + marker + `"}`} {
		if err := run(body); err == nil {
			t.Fatal("invalid private command succeeded")
		}
	}
	if err := run(cmd, "unexpected"); err == nil || calls.Load() != 1 {
		t.Fatalf("unexpected private command count: %d", calls.Load())
	}
}
