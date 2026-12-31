package launch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostServiceRejectsUnsafeSettings(t *testing.T) {
	valid := hostService{User: "aperture", DataDir: "/var/lib/aperture", Port: 4318}
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*hostService){
		"root":            func(h *hostService) { h.User = "root" },
		"user injection":  func(h *hostService) { h.User = "a\nExecStart=/bin/sh" },
		"relative data":   func(h *hostService) { h.DataDir = "data" },
		"filesystem root": func(h *hostService) { h.DataDir = "/" },
		"shallow data":    func(h *hostService) { h.DataDir = "/home" },
		"traversal":       func(h *hostService) { h.DataDir = "/var/lib/../../etc" },
		"shell data":      func(h *hostService) { h.DataDir = "/var/lib/$(id)" },
		"program folder":  func(h *hostService) { h.DataDir = "/opt/aperture/data" },
		"private tmp":     func(h *hostService) { h.DataDir = "/tmp/aperture" },
		"read-only tree":  func(h *hostService) { h.DataDir = "/etc/aperture" },
		"port":            func(h *hostService) { h.Port = 0 },
	} {
		h := valid
		change(&h)
		if h.validate() == nil {
			t.Errorf("%s was accepted: %+v", name, h)
		}
	}
}

func TestHostServiceUnitKeepsChromeSandbox(t *testing.T) {
	unit := hostService{User: "ops", DataDir: "/srv/ap/data", Port: 4400}.unit()
	for _, want := range []string{"User=ops\n", "Environment=APERTURE_DATA_DIR=/srv/ap/data\n", "Environment=HOME=/srv/ap/data\n", "--port 4400 --link-file /run/aperture/launch-link\n", "OOMPolicy=continue\n"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit is missing %q", want)
		}
	}
	// Each of these implies NoNewPrivileges, which disables Chrome's setuid sandbox helper.
	for _, blocked := range []string{"NoNewPrivileges", "SystemCallFilter", "RestrictNamespaces", "PrivateDevices", "RestrictSUIDSGID", "MemoryDenyWriteExecute"} {
		if strings.Contains(unit, blocked) {
			t.Errorf("unit disables the browser sandbox with %s", blocked)
		}
	}
}

func TestHostServiceWrapperIsValidShell(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no POSIX shell")
	}
	path := filepath.Join(t.TempDir(), "aperture")
	if err := os.WriteFile(path, []byte(hostService{User: "aperture", DataDir: "/var/lib/aperture", Port: 4318}.wrapper()), 0700); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(shell, "-n", path).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
}
