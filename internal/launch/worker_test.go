package launch

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkerInitAndStatus(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "isolated-worker")
	if err := Worker([]string{"init", "--data-dir", dir}, "", "", ""); err != nil {
		t.Fatalf("worker init failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent-token")); err != nil {
		t.Fatalf("worker init did not create private agent-token: %v", err)
	}
	if err := Worker([]string{"status", "--data-dir", dir}, "", "", ""); err != nil {
		t.Fatalf("worker status failed: %v", err)
	}
	if err := Worker([]string{"down", "--data-dir", dir}, "", "", ""); err != nil {
		t.Fatalf("worker down on stopped workspace failed: %v", err)
	}
}
