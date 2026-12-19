package main

import (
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
	assetDir := os.Getenv("APERTURE_ASSET_DIR")
	if assetDir == "" {
		assetDir = "dist"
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
	return launch.Serve(args, api.Options{DataDir: defaults, AssetDir: assetDir, DockerDir: workerDir})
}
