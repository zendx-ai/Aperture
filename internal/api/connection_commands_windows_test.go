package api

import (
	"os"
	"os/exec"
	"testing"
)

func TestWindowsCopyablePowerShellPath(t *testing.T) {
	const path = "C:\\Aperture preview\\O’Brien's ‘draft’ ‚folder name‛example $file"
	script := "$value = " + quoteForShell("windows", path) + "; if ($value -cne $env:EXPECTED_PATH) { exit 1 }"
	shells := []string{"powershell.exe"}
	if pwsh, err := exec.LookPath("pwsh.exe"); err == nil {
		shells = append(shells, pwsh)
	}
	for _, shell := range shells {
		cmd := exec.CommandContext(t.Context(), shell, "-NoProfile", "-NonInteractive", "-Command", script)
		cmd.Env = append(os.Environ(), "EXPECTED_PATH="+path)
		if err := cmd.Run(); err != nil {
			t.Fatalf("the copied PowerShell literal changed its value in %s: %v", shell, err)
		}
	}
}
