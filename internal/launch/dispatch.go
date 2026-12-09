package launch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"aperture/internal/agent"
	"aperture/internal/browser"
	"aperture/internal/buildinfo"
)

type Command func([]string) error

func Shared(name string, dataDir, dockerDir func() (string, error)) map[string]Command {
	version := func([]string) error { return json.NewEncoder(os.Stdout).Encode(buildinfo.Current()) }
	return map[string]Command{
		"version":   version,
		"--version": version,
		"doctor": func(args []string) error {
			dir, err := dataDir()
			if err != nil {
				return err
			}
			return agent.RunDoctor(context.Background(), dir, args, os.Stdout)
		},
		"mcp": func(args []string) error {
			dir, err := dataDir()
			if err != nil {
				return err
			}
			if len(args) == 1 && args[0] == "--diagnostic" {
				return agent.RunDiagnosticMCP(context.Background(), dir)
			}
			if len(args) != 0 {
				return fmt.Errorf("usage: %s mcp [--diagnostic]", name)
			}
			return agent.RunMCP(context.Background(), dir)
		},
		"cli": func(args []string) error {
			dir, err := dataDir()
			if err != nil {
				return err
			}
			return agent.RunCLI(context.Background(), dir, args, os.Stdout)
		},
		"setup-browser": func([]string) error {
			dir, err := dataDir()
			if err != nil {
				return err
			}
			path, err := browser.SetupBrowser(context.Background(), dir)
			if err != nil {
				return err
			}
			fmt.Println("Installed Chrome for Testing:", path)
			return nil
		},
		"setup-fingerprint": func([]string) error {
			dir, err := dockerDir()
			if err != nil {
				return err
			}
			if err := browser.SetupFingerprint(context.Background(), dir); err != nil {
				return err
			}
			fmt.Println("Fingerprint Chromium worker is ready.")
			return nil
		},
		"setup-native-fingerprint": func(args []string) error {
			if len(args) != 1 {
				return fmt.Errorf("usage: %s setup-native-fingerprint PATH_TO_BUILD_EXPORT", name)
			}
			dir, err := dataDir()
			if err != nil {
				return err
			}
			path, err := browser.SetupNativeCanvas(context.Background(), dir, args[0])
			if err != nil {
				return err
			}
			fmt.Println("Installed native Chromium Canvas privacy engine:", path)
			return nil
		},
	}
}

func Main(args []string, commands map[string]Command, fallback func() error) error {
	if len(args) == 0 {
		return fallback()
	}
	if command, ok := commands[args[0]]; ok {
		return command(args[1:])
	}
	names := make([]string, 0, len(commands))
	for name := range commands {
		names = append(names, name)
	}
	sort.Strings(names)
	return fmt.Errorf("unknown command %q; use %s", args[0], strings.Join(names, ", "))
}
