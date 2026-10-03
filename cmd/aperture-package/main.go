// Command aperture-package creates a local Wails 3 macOS app bundle from the
// built React assets and Go desktop host. It does not embed Node or Electron.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleDevelopmentRegion</key><string>en</string>
<key>CFBundleDisplayName</key><string>Aperture</string>
<key>CFBundleExecutable</key><string>Aperture</string>
<key>CFBundleIdentifier</key><string>app.aperture.browser</string>
<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
<key>CFBundleName</key><string>Aperture</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>0.1.0</string>
<key>CFBundleVersion</key><string>1</string>
<key>LSMinimumSystemVersion</key><string>15.0</string>
<key>NSHighResolutionCapable</key><true/>
<key>NSPrincipalClass</key><string>NSApplication</string>
</dict></plist>
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("Aperture.app must be packaged on macOS")
	}
	flags := flag.NewFlagSet("aperture-package", flag.ContinueOnError)
	output := flags.String("output", filepath.Join("release", "Aperture.app"), "output app bundle")
	overwrite := flags.Bool("overwrite", false, "replace an existing generated app bundle")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if len(flags.Args()) != 0 {
		return fmt.Errorf("unexpected arguments: %v", flags.Args())
	}
	for _, needed := range []string{filepath.Join("dist", "index.html"), filepath.Join("docker", "Dockerfile"), filepath.Join("docker", "entrypoint.sh"), filepath.Join("docker", "ENGINE-NOTICE.md"), filepath.Join("docker", "FINGERPRINT-LICENSE.txt")} {
		if _, err := os.Stat(needed); err != nil {
			return fmt.Errorf("required build asset %s is missing: %w", needed, err)
		}
	}
	root, err := filepath.Abs(*output)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(root, ".app") {
		return fmt.Errorf("output must end in .app")
	}
	if _, err := os.Stat(root); err == nil && !(*overwrite) {
		return fmt.Errorf("%s already exists; pass --overwrite to replace it", root)
	}
	parent := filepath.Dir(root)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, ".Aperture-app-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	bundle := filepath.Join(temp, "Aperture.app")
	macOS := filepath.Join(bundle, "Contents", "MacOS")
	resources := filepath.Join(bundle, "Contents", "Resources")
	if err := os.MkdirAll(macOS, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(resources, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(infoPlist), 0644); err != nil {
		return err
	}
	// Wails' Objective-C objects on this toolchain target macOS 15. Align the
	// final binary and bundle metadata instead of advertising older systems.
	command := exec.Command("go", "build", "-tags", "production", "-ldflags", "-s -w -extldflags=-mmacosx-version-min=15.0", "-o", filepath.Join(macOS, "Aperture"), "./cmd/aperture-desktop")
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	if err := command.Run(); err != nil {
		return err
	}
	if err := copyTree("dist", filepath.Join(resources, "dist")); err != nil {
		return err
	}
	if err := copyTree("docker", filepath.Join(resources, "docker")); err != nil {
		return err
	}
	if *overwrite {
		if err := os.RemoveAll(root); err != nil {
			return err
		}
	}
	if err := os.Rename(bundle, root); err != nil {
		return err
	}
	fmt.Println(root)
	return nil
}

func copyTree(source, destination string) error {
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected non-regular asset: %s", path)
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		defer input.Close()
		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, err = io.Copy(output, input)
		closeErr := output.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}
