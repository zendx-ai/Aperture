package main

import (
	"fmt"
	"os"

	"aperture/desktop"
	"aperture/internal/launch"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	commands := launch.Shared("Aperture", desktop.DataDir, desktop.FindDockerDir)
	commands["verify-navigation-boundary"] = func([]string) error { return desktop.NavigationBoundarySmoke() }
	commands["serve"] = func([]string) error { return desktop.Serve() }
	return launch.Main(args, commands, desktop.Run)
}
