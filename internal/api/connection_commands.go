package api

import "strings"

// Build copyable commands for the machine running the local controller.
// Values can include spaces, quotes and characters significant to the shell.
// PowerShell's tokenizer also treats the high reversed quote as a delimiter.
var powerShellQuotes = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

func quoteForShell(platform, value string) string {
	if platform == "windows" {
		return "'" + powerShellQuotes.Replace(value) + "'"
	}
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}

type commandExamples struct {
	cli, curl string
	setup     map[string]string
}

func connectionCommands(platform, dataDir, endpoint, command, dockerDir string) commandExamples {
	quote := func(value string) string { return quoteForShell(platform, value) }
	env := func(key, value string) string {
		if platform == "windows" {
			return "$env:" + key + "=" + quote(value) + "; "
		}
		return key + "=" + quote(value) + " "
	}
	exe := quote(command)
	curl := "curl -H \"Authorization: Bearer $APERTURE_TOKEN\" "
	if platform == "windows" {
		exe = "& " + exe
		curl = "curl.exe -H \"Authorization: Bearer $env:APERTURE_TOKEN\" "
	}
	dir := env("APERTURE_DATA_DIR", dataDir)
	worker := dir
	if dockerDir != "" {
		worker += env("APERTURE_DOCKER_DIR", dockerDir)
	}
	return commandExamples{
		cli:  dir + env("APERTURE_URL", endpoint) + exe + " cli state",
		curl: curl + endpoint + "/api/state",
		setup: map[string]string{
			"chromium":           dir + exe + " setup-browser",
			"fingerprint":        worker + exe + " setup-fingerprint",
			"native-fingerprint": dir + exe + " setup-native-fingerprint " + quote("<path-to-build-export>"),
		},
	}
}

func clientCommand(platform, project, command string, env map[string]string) string {
	quote := func(value string) string { return quoteForShell(platform, value) }
	prefix := "export MCP_TOOL_TIMEOUT=120000\ncd " + quote(project)
	if platform == "windows" {
		prefix = "$env:MCP_TOOL_TIMEOUT=120000\nSet-Location -LiteralPath " + quote(project) + " -ErrorAction Stop"
	}
	result := prefix + "\nclaude mcp add --scope project"
	for _, key := range []string{"APERTURE_URL", "APERTURE_DATA_DIR", "APERTURE_TOKEN_FILE", "APERTURE_CLIENT"} {
		result += " --env " + quote(key+"="+env[key])
	}
	return result + " --transport stdio aperture -- " + quote(command) + " mcp"
}
