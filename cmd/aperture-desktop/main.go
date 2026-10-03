package main

import (
	"context"
	"fmt"
	"os"

	"aperture/desktop"
	"aperture/internal/agent"
	"aperture/internal/browser"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "mcp":
			return agent.RunMCP(context.Background())
		case "cli":
			if code := agent.RunCLI(context.Background(), args[1:], os.Stdout, os.Stderr); code != 0 {
				return fmt.Errorf("CLI failed")
			}
			return nil
		case "serve":
			return desktop.Serve()
		case "setup-browser":
			dataDir, err := desktop.DataDir()
			if err != nil {
				return err
			}
			path, err := browser.SetupBrowser(context.Background(), dataDir)
			if err != nil {
				return err
			}
			fmt.Println("Installed Chrome for Testing:", path)
			return nil
		case "setup-fingerprint":
			dockerDir, err := desktop.FindDockerDir()
			if err != nil {
				return err
			}
			if err := browser.SetupFingerprint(context.Background(), dockerDir); err != nil {
				return err
			}
			fmt.Println("Fingerprint Chromium worker is ready.")
			return nil
		default:
			return fmt.Errorf("unknown command %q; use desktop, serve, cli, mcp, setup-browser or setup-fingerprint", args[0])
		}
	}
	return desktop.Run()
}
