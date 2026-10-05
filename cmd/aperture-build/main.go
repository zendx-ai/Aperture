package main

import (
	"fmt"
	"os"
	"runtime"

	"aperture/internal/release"
)

func main() {
	info, err := release.SourceIdentity()
	if err == nil {
		err = release.Build("build/aperture", false, info)
	}
	if err == nil && runtime.GOOS == "darwin" {
		err = release.Build("build/aperture-desktop", true, info)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
