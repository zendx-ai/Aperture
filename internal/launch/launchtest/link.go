package launchtest

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ServePrivateLink checks that a logged service never prints its sign-in secret.
func ServePrivateLink(t *testing.T, main func()) {
	if runtime.GOOS == "windows" {
		t.Skip("the link file serves Unix process managers")
	}
	if os.Getenv("APERTURE_TEST_LINK") != "" {
		os.Args = []string{"aperture", "serve", "--port", "0", "--link-file", os.Getenv("APERTURE_TEST_LINK")}
		main()
		os.Exit(0)
	}
	link := filepath.Join(t.TempDir(), "launch-link")
	secret := strings.Repeat("s", 40)
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "APERTURE_DATA_DIR="+filepath.Join(t.TempDir(), "data"), "APERTURE_TEST_LINK="+link, "APERTURE_UI_SECRET="+secret)
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	reader := bufio.NewReader(output)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(link)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("link mode = %v", info.Mode())
	}
	address, fragment, _ := strings.Cut(strings.TrimSpace(string(data)), "/#bootstrap=")
	if fragment != secret {
		t.Error("saved link cannot sign in")
	}
	if response, err := http.Get(address + "/api/health"); err != nil || response.StatusCode != http.StatusOK {
		t.Errorf("saved address did not answer: %v", err)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(reader)
	if err := cmd.Wait(); err != nil {
		t.Errorf("shutdown: %v", err)
	}
	if strings.Contains(line+string(rest), secret) {
		t.Error("output exposed the sign-in secret")
	}
	if _, err := os.Stat(link); !os.IsNotExist(err) {
		t.Error("the link outlived the service")
	}
}
