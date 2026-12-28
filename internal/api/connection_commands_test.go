package api

import (
	"strings"
	"testing"
)

func TestPowerShellPathLiteral(t *testing.T) {
	if got := quoteForShell("windows", "O’Brien ‘draft’ ‚test‛"); got != "'O’’Brien ‘‘draft’’ ‚‚test‛‛'" {
		t.Errorf("PowerShell path literal = %s", got)
	}
}

func TestConnectionCommandsSelectLocalShell(t *testing.T) {
	for _, platform := range []string{"windows", "darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			commands := connectionCommands(platform, "A new 'folder' $test", "http://127.0.0.1:4318", "Aperture CLI", "Docker dir")
			client := clientCommand(platform, "O'Brien Studio", "Aperture CLI", map[string]string{
				"APERTURE_DATA_DIR": "O'Brien", "APERTURE_CLIENT": "work", "APERTURE_TOKEN_FILE": "private file",
			})
			if platform == "windows" {
				if !strings.Contains(commands.cli, "$env:APERTURE_DATA_DIR='A new ''folder'' $test'") ||
					!strings.Contains(commands.cli, "& 'Aperture CLI' cli state") ||
					!strings.Contains(commands.curl, "curl.exe") || !strings.Contains(commands.curl, "$env:APERTURE_TOKEN") ||
					!strings.Contains(client, "Set-Location -LiteralPath 'O''Brien Studio'") ||
					!strings.Contains(client, "'APERTURE_DATA_DIR=O''Brien'") || strings.Contains(client, "export ") {
					t.Fatal("PowerShell command lost the literal path or environment")
				}
				for _, cmd := range commands.setup {
					if !strings.Contains(cmd, "& 'Aperture CLI' setup-") {
						t.Fatal("setup command requires a PowerShell call operator")
					}
				}
			} else if !strings.Contains(commands.cli, "APERTURE_DATA_DIR='A new '\\''folder'\\'' $test'") ||
				!strings.Contains(client, "export MCP_TOOL_TIMEOUT=120000") {
				t.Fatal("Unix command quoting changed")
			}
		})
	}
}
