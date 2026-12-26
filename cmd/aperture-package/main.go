// Command aperture-package creates a local Wails 3 macOS app bundle from the
// built React assets and Go desktop host. It does not embed Node or Electron.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"aperture/internal/release"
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
<key>CFBundleShortVersionString</key><string>%s</string>
<key>CFBundleVersion</key><string>%s</string>
<key>LSMinimumSystemVersion</key><string>15.0</string>
<key>NSHighResolutionCapable</key><true/>
<key>NSMicrophoneUsageDescription</key><string>Aperture records your voice only when you choose to dictate a workspace command.</string>
<key>NSSpeechRecognitionUsageDescription</key><string>Aperture transcribes speech when you choose voice control.</string>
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
	if runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" {
		return fmt.Errorf("this candidate target is macOS Intel; other platforms need native qualification")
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
	info, err := release.SourceIdentity()
	if err != nil {
		return err
	}
	sourceHash, err := release.SourceHash()
	if err != nil {
		return err
	}
	var metadata struct {
		Version string `json:"version"`
	}
	packageData, err := os.ReadFile("package.json")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(packageData, &metadata); err != nil {
		return err
	}
	if metadata.Version != info.Version {
		return fmt.Errorf("package.json version must mirror internal/buildinfo/VERSION")
	}
	uiBuild := exec.Command(filepath.Join("node_modules", ".bin", "vp"), "build")
	uiBuild.Stdout = os.Stdout
	uiBuild.Stderr = os.Stderr
	if err = uiBuild.Run(); err != nil {
		return fmt.Errorf("build current UI assets: %w", err)
	}
	for _, needed := range []string{filepath.Join("dist", "index.html"), filepath.Join("docker", "Dockerfile"), filepath.Join("docker", "entrypoint.sh"), filepath.Join("docker", "ENGINE-NOTICE.md"), filepath.Join("docker", "FINGERPRINT-LICENSE.txt"), "THIRD_PARTY_NOTICES.md", "LICENSE"} {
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
	for _, sidecar := range []string{release.SourceSnapshotPath(root), release.ManifestPath(root)} {
		if _, err := os.Lstat(sidecar); err == nil && !*overwrite {
			return fmt.Errorf("%s already exists; pass --overwrite to replace the candidate", sidecar)
		}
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
	stagedSource := filepath.Join(temp, "source")
	if err = release.CaptureSource(stagedSource, info, sourceHash); err != nil {
		return err
	}
	bundle := filepath.Join(temp, "Aperture.app")
	macOS := filepath.Join(bundle, "Contents", "MacOS")
	resources := filepath.Join(bundle, "Contents", "Resources")
	if err := os.MkdirAll(macOS, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(resources, 0755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(fmt.Sprintf(infoPlist, html.EscapeString(info.Version), html.EscapeString(strings.Split(info.Version, "-")[0]))), 0644); err != nil {
		return err
	}
	// Wails' Objective-C objects on this toolchain target macOS 15. Align the
	// final binary and bundle metadata instead of advertising older systems.
	if err := release.Build(filepath.Join(macOS, "Aperture"), true, info); err != nil {
		return err
	}
	if err := release.WriteJSON(filepath.Join(resources, "build.json"), info); err != nil {
		return err
	}
	if err := release.Notices(filepath.Join(resources, "notices")); err != nil {
		return err
	}
	if err := copyTree("dist", filepath.Join(resources, "dist")); err != nil {
		return err
	}
	for _, name := range []string{"Dockerfile", "entrypoint.sh", "ENGINE-NOTICE.md", "FINGERPRINT-LICENSE.txt"} {
		if err := copyTree(filepath.Join("docker", name), filepath.Join(resources, "docker", name)); err != nil {
			return err
		}
	}
	relayBuild := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", filepath.Join(resources, "docker", "aperture-worker-relay"), "./cmd/aperture-worker-relay")
	relayBuild.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	relayBuild.Stdout = os.Stdout
	relayBuild.Stderr = os.Stderr
	if err := relayBuild.Run(); err != nil {
		return fmt.Errorf("build worker proxy relay: %w", err)
	}
	for _, name := range []string{"THIRD_PARTY_NOTICES.md", "LICENSE"} {
		if err := copyTree(name, filepath.Join(resources, name)); err != nil {
			return err
		}
	}
	afterHash, err := release.SourceHash()
	if err != nil {
		return err
	}
	if afterHash != sourceHash {
		return fmt.Errorf("source changed during candidate build; rebuild after edits settle")
	}
	inventory, err := release.Inventory(bundle, info)
	if err != nil {
		return err
	}
	inventory.SourceSHA256 = sourceHash
	inventory.SourceSnapshot = filepath.Base(release.SourceSnapshotPath(root))
	stagedManifest := filepath.Join(temp, "manifest.json")
	if err = release.WriteJSON(stagedManifest, inventory); err != nil {
		return err
	}
	if _, statErr := os.Lstat(root); statErr == nil {
		data, err := os.ReadFile(filepath.Join(root, "Contents", "Info.plist"))
		if err != nil || !strings.Contains(string(data), "<string>app.aperture.browser</string>") {
			return fmt.Errorf("refusing to overwrite an unrecognized application bundle")
		}
	}
	if _, statErr := os.Lstat(release.ManifestPath(root)); statErr == nil {
		prior, err := release.ReadManifest(root)
		if err != nil || prior.SchemaVersion != 1 || len(prior.Files) == 0 || len(prior.SourceSHA256) != 64 {
			return fmt.Errorf("refusing to overwrite an unrecognized candidate manifest")
		}
	}
	sourcePath := release.SourceSnapshotPath(root)
	if _, statErr := os.Lstat(sourcePath); statErr == nil {
		prior, err := release.ReadSourceSnapshot(sourcePath)
		if err != nil {
			return err
		}
		if err = release.VerifySourceSnapshot(sourcePath, prior.SHA256, prior.Build); err != nil {
			return fmt.Errorf("refusing to overwrite an unrecognized source snapshot: %w", err)
		}
	}
	if err = promote([]replacement{{staged: bundle, target: root, backup: filepath.Join(temp, "previous.app")}, {staged: stagedSource, target: sourcePath, backup: filepath.Join(temp, "previous.source")}, {staged: stagedManifest, target: release.ManifestPath(root), backup: filepath.Join(temp, "previous.manifest")}}); err != nil {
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
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			_ = input.Close()
			return err
		}
		_, err = io.Copy(output, input)
		_ = input.Close()
		closeErr := output.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}

type replacement struct {
	staged, target, backup string
	hadPrevious, promoted  bool
}

func promote(items []replacement) error {
	rollback := func(cause error) error {
		for i := len(items) - 1; i >= 0; i-- {
			item := items[i]
			if item.promoted {
				cause = errors.Join(cause, os.Rename(item.target, item.staged))
			}
			if item.hadPrevious {
				cause = errors.Join(cause, os.Rename(item.backup, item.target))
			}
		}
		return cause
	}
	for i := range items {
		if _, err := os.Lstat(items[i].target); err == nil {
			if err = os.Rename(items[i].target, items[i].backup); err != nil {
				return rollback(err)
			}
			items[i].hadPrevious = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return rollback(err)
		}
	}
	for i := range items {
		if err := os.Rename(items[i].staged, items[i].target); err != nil {
			return rollback(err)
		}
		items[i].promoted = true
	}
	return nil
}
