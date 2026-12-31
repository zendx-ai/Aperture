package launch

import (
	"aperture/internal/privatefs"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func poolFixture(t *testing.T, endpoint string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "pool")
	if err := privatefs.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"pid": 123456789, "url": endpoint, "tokenFile": "secret-token-path", "dataDir": "private-path"})
	if err := privatefs.WriteFile(filepath.Join(dir, "worker.json"), raw); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestWorkerPoolStatusReport(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/api/health" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected request")
		}
		w.Write([]byte(`{"ok":true,"version":"fixture","ignored":"secret-response"}`))
	}))
	defer server.Close()
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	good := poolFixture(t, server.URL)
	invalid := poolFixture(t, "http://example.invalid:80")
	missing := filepath.Join(t.TempDir(), "absent")
	bad := poolFixture(t, server.URL)
	os.WriteFile(filepath.Join(bad, "worker.json"), []byte("{"), 0600)
	var out bytes.Buffer
	if err := workerPoolStatus([]string{"status", "--data-dir", good, "--data-dir", missing, "--data-dir", invalid, "--data-dir", bad}, &out); err != nil {
		t.Fatal(err)
	}
	var report workerPoolReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Total != 4 || report.Reachable != 1 || report.Missing != 1 || report.Invalid != 2 || hits.Load() != 1 {
		t.Fatalf("unexpected report: %+v", report)
	}
	for i, e := range report.Workers {
		if e.Index != i+1 {
			t.Fatal("order")
		}
	}
	if report.Workers[0].RecordedPID != 123456789 || report.Workers[0].ProbeDurationMS <= 0 {
		t.Fatal("missing probe observations")
	}
	for _, secret := range []string{good, missing, server.URL, "secret", "private-path"} {
		if strings.Contains(out.String(), secret) {
			t.Fatal("private output")
		}
	}
}

func TestWorkerPoolProbeBounds(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer target.Close()
	for _, kind := range []string{"redirect", "large", "slow", "failure", "wrong-service"} {
		t.Run(kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch kind {
				case "wrong-service":
					w.Write([]byte("unrelated loopback service"))
				case "redirect":
					http.Redirect(w, r, target.URL, 302)
				case "large":
					w.Write([]byte(strings.Repeat("x", 4097)))
				case "slow":
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
				case "failure":
					w.WriteHeader(503)
				}
			}))
			defer server.Close()
			entry := inspectPoolWorker(1, poolFixture(t, server.URL))
			if entry.Health != "unreachable" || entry.ProbeDurationMS > 1500 {
				t.Fatalf("unexpected result %+v", entry)
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("followed redirect")
	}
}

func TestWorkerPoolRejectsUnsafeInputs(t *testing.T) {
	for _, endpoint := range []string{"http://localhost:80", "http://192.0.2.1:80", "https://127.0.0.1:80", "http://user:secret@127.0.0.1:80", "http://127.0.0.1:80/path", "http://127.0.0.1:80?secret", "http://127.0.0.1:80#secret", "http://127.0.0.1", "http://[::1%25zone]:80"} {
		if _, ok := poolHealthURL(endpoint); ok {
			t.Errorf("accepted %s", endpoint)
		}
	}
	for _, endpoint := range []string{"http://127.0.0.1:80", "http://[::1]:80"} {
		if _, ok := poolHealthURL(endpoint); !ok {
			t.Errorf("rejected %s", endpoint)
		}
	}
	args := []string{"status"}
	for i := 0; i < 33; i++ {
		args = append(args, "--data-dir", "private")
	}
	for _, input := range [][]string{{"status"}, {"status", "--data-dir", ""}, {"status", "private"}, {"status", "--unknown=secret"}, args} {
		var out bytes.Buffer
		if err := workerPoolStatus(input, &out); err == nil || out.Len() != 0 {
			t.Fatal("accepted bad args")
		} else if strings.Contains(err.Error(), "secret") {
			t.Fatal("private diagnostic")
		}
	}
	dir := t.TempDir()
	outside := poolFixture(t, "http://127.0.0.1:1")
	if err := os.Symlink(filepath.Join(outside, "worker.json"), filepath.Join(dir, "worker.json")); err != nil {
		t.Fatal(err)
	}
	if entry := inspectPoolWorker(1, dir); entry.Health != "invalid" {
		t.Fatal(entry)
	}
	os.Remove(filepath.Join(dir, "worker.json"))
	os.WriteFile(filepath.Join(dir, "worker.json"), []byte(strings.Repeat("x", 16385)), 0600)
	if entry := inspectPoolWorker(1, dir); entry.Health != "invalid" {
		t.Fatal(entry)
	}
}

func TestWorkerPoolCommandRequiresExplicitDirectories(t *testing.T) {
	// Dispatch must not inherit even a valid default directory.
	dir := poolFixture(t, "http://127.0.0.1:1")
	if err := Worker([]string{"pool", "status"}, dir, "", ""); err == nil {
		t.Fatal("pool inherited default directory")
	}
}

func TestWorkerPoolParallelismAndOrder(t *testing.T) {
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		w.Write([]byte(`{"ok":true,"version":"fixture"}`))
	}))
	defer server.Close()
	dir := poolFixture(t, server.URL)
	args := []string{"status"}
	for i := 0; i < 12; i++ {
		args = append(args, "--data-dir", dir)
	}
	var out bytes.Buffer
	if err := workerPoolStatus(args, &out); err != nil {
		t.Fatal(err)
	}
	if peak.Load() > 4 || peak.Load() < 2 {
		t.Fatalf("unexpected concurrency %d", peak.Load())
	}
	var report workerPoolReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Reachable != 12 {
		t.Fatal(report)
	}
	for i, e := range report.Workers {
		if e.Index != i+1 {
			t.Fatal("order")
		}
	}
}
