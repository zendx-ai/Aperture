package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"aperture/internal/api"
	"aperture/internal/launch"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	commands := launch.Shared("aperture", dataDir, dockerDir)
	commands["serve"] = serve
	return launch.Main(args, commands, func() error { return serve(nil) })
}

func dockerDir() (string, error) {
	value := os.Getenv("APERTURE_DOCKER_DIR")
	if value == "" {
		value = "docker"
	}
	return value, nil
}

func dataDir() (string, error) {
	value := os.Getenv("APERTURE_DATA_DIR")
	if value == "" {
		value = ".data"
	}
	return filepath.Abs(value)
}

func serve(args []string) error {
	defaults, err := dataDir()
	if err != nil {
		return err
	}
	port, err := launch.Port()
	if err != nil {
		return err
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
	workerDir, err := dockerDir()
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(filepath.Join(workerDir, "Dockerfile")); statErr == nil {
		workerDir, _ = filepath.Abs(workerDir)
	} else {
		workerDir = ""
	}
	service, err := launch.Start(api.Options{DataDir: root, AssetDir: assetDir, DockerDir: workerDir}, port)
	if err != nil {
		return err
	}
	return launch.ServeUntilSignal(service)
}
