package apitest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func GeneratedToken(t testing.TB, dataDir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dataDir, "agent-token"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}
