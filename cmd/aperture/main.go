package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	"aperture/internal/agent"
	"aperture/internal/api"
	"aperture/internal/browser"
	"aperture/internal/workspace"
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
		case "setup-browser":
			dataDir, err := dataDir()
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
			dockerDir := os.Getenv("APERTURE_DOCKER_DIR")
			if dockerDir == "" {
				dockerDir = "docker"
			}
			if err := browser.SetupFingerprint(context.Background(), dockerDir); err != nil {
				return err
			}
			fmt.Println("Fingerprint Chromium worker is ready.")
			return nil
		case "serve":
			return serve(args[1:])
		default:
			return fmt.Errorf("unknown command %q; use serve, cli, mcp, setup-browser or setup-fingerprint", args[0])
		}
	}
	return serve(nil)
}

func dataDir() (string, error) {
	value := os.Getenv("APERTURE_DATA_DIR")
	if value == "" {
		value = ".data"
	}
	return filepath.Abs(value)
}

func serve(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defaults, err := dataDir()
	if err != nil {
		return err
	}
	port := 4318
	if value := os.Getenv("APERTURE_PORT"); value != "" {
		port, err = strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("invalid APERTURE_PORT: %q", value)
		}
	}
	assetDir := os.Getenv("APERTURE_ASSET_DIR")
	if assetDir == "" {
		assetDir = "dist"
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.StringVar(&defaults, "data-dir", defaults, "private workspace data directory")
	flags.IntVar(&port, "port", port, "localhost service port")
	flags.StringVar(&assetDir, "asset-dir", assetDir, "built UI directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if len(flags.Args()) > 0 {
		return fmt.Errorf("unexpected serve arguments: %v", flags.Args())
	}
	if port < 0 || port > 65535 {
		return fmt.Errorf("invalid port: %d", port)
	}
	root, err := filepath.Abs(defaults)
	if err != nil {
		return err
	}
	runtime := browser.New(root)
	ws, err := workspace.New(root, runtime)
	if err != nil {
		_ = runtime.Close()
		return err
	}
	defer ws.Close()
	exe, _ := os.Executable()
	server, err := api.New(ws, api.Options{DataDir: root, AssetDir: assetDir, MCPCommand: exe, MCPArgs: []string{"mcp"}})
	if err != nil {
		return err
	}
	defer server.Close()
	endpoint, err := server.Listen(ctx, fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	fmt.Println(endpoint)
	<-ctx.Done()
	return nil
}
