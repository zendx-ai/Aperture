package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"aperture/internal/domain"
)

type pinnedBundleReceipt struct {
	SchemaVersion int
	Version       string
	Platform      string
	Executable    string
	Bundle        string
	BuildID       string
	MetadataFiles []string
}

type pinnedBundleSpec struct {
	label                   string
	rootDir                 func(dataDir string) string
	pinFilename             string
	pinTempPrefix           string
	setupHint               func(platform string) string
	verifyErrorText         string
	existingVerifyErrorText string
	readReceipt             func(root string) (pinnedBundleReceipt, []byte, error)
	hostMatch               func(receipt pinnedBundleReceipt) error
}

func verifyPinnedBundle(ctx context.Context, spec pinnedBundleSpec, root string) (pinnedBundleReceipt, error) {
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return pinnedBundleReceipt{}, err
	}
	root, err = filepath.Abs(canonical)
	if err != nil {
		return pinnedBundleReceipt{}, err
	}
	receipt, manifest, err := spec.readReceipt(root)
	if err != nil {
		return receipt, err
	}
	var entries []bundleEntry
	if json.Unmarshal(manifest, &entries) != nil || len(entries) == 0 || len(entries) > 100000 {
		return receipt, fmt.Errorf("%s bundle manifest is invalid", spec.label)
	}
	bundle := filepath.Join(root, receipt.Bundle)
	if info, err := os.Lstat(bundle); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return receipt, fmt.Errorf("%s app must be a directory inside its export", spec.label)
	}
	seenTypes := make(map[string]string, len(entries))
	seenFolded := map[string]bool{}
	type verifyFileJob struct {
		index int
		entry bundleEntry
		path  string
	}
	fileJobs := make([]verifyFileJob, 0, len(entries))
	for i, entry := range entries {
		if err = ctx.Err(); err != nil {
			return receipt, err
		}
		if _, seen := seenTypes[entry.Path]; !safeBundlePath(entry.Path) || seen {
			return receipt, fmt.Errorf("%s bundle contains an invalid or duplicate path", spec.label)
		}
		if receipt.Platform == "windows-amd64" {
			folded := strings.ToLower(entry.Path)
			if seenFolded[folded] || invalidWindowsBundlePath(entry.Path) {
				return receipt, fmt.Errorf("%s bundle contains a Windows path collision or invalid name", spec.label)
			}
			seenFolded[folded] = true
		}
		seenTypes[entry.Path] = entry.Type
		path := filepath.Join(bundle, filepath.FromSlash(entry.Path))
		switch entry.Type {
		case "file":
			fileJobs = append(fileJobs, verifyFileJob{index: i, entry: entry, path: path})
		case "symlink":
			info, err := os.Lstat(path)
			if err != nil {
				return receipt, fmt.Errorf("%s bundle file is missing: %s", spec.label, entry.Path)
			}
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil || !withinBundle(bundle, resolved) {
				return receipt, fmt.Errorf("%s file escapes the bundle", spec.label)
			}
			actual, err := os.Readlink(path)
			if err != nil || info.Mode()&os.ModeSymlink == 0 || actual != entry.Target || filepath.IsAbs(actual) {
				return receipt, fmt.Errorf("%s bundle has an invalid symlink", spec.label)
			}
		default:
			return receipt, fmt.Errorf("%s bundle has an unsupported file type", spec.label)
		}
	}
	// Schedule largest files first so the 625 MiB framework overlaps small files.
	sort.Slice(fileJobs, func(i, j int) bool {
		if fileJobs[i].entry.Size != fileJobs[j].entry.Size {
			return fileJobs[i].entry.Size > fileJobs[j].entry.Size
		}
		return fileJobs[i].index < fileJobs[j].index
	})
	entryErrs := make([]error, len(entries))
	var nextIdx sync.Mutex
	jobCursor := 0
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()
	workers := min(runtime.GOMAXPROCS(0), 8, max(1, len(fileJobs)))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 256<<10)
			for {
				if workerCtx.Err() != nil {
					return
				}
				nextIdx.Lock()
				if jobCursor >= len(fileJobs) {
					nextIdx.Unlock()
					return
				}
				job := fileJobs[jobCursor]
				jobCursor++
				nextIdx.Unlock()
				if err := verifyBundleFile(workerCtx, ctx, bundle, job.path, job.entry, buf); err != nil {
					entryErrs[job.index] = err
				}
			}
		}()
	}
	walkErr := filepath.WalkDir(bundle, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(bundle, path)
		if _, seen := seenTypes[filepath.ToSlash(relative)]; err != nil || !seen {
			return fmt.Errorf("%s bundle contains an unrecorded file", spec.label)
		}
		return workerCtx.Err()
	})
	if walkErr != nil {
		cancelWorkers()
	}
	wg.Wait()
	if err = ctx.Err(); err != nil {
		return receipt, err
	}
	if walkErr != nil {
		return receipt, walkErr
	}
	for _, err := range entryErrs {
		if err != nil {
			return receipt, err
		}
	}
	executableRelative := strings.TrimPrefix(receipt.Executable, receipt.Bundle+"/")
	if _, seen := seenTypes[executableRelative]; !seen {
		return receipt, fmt.Errorf("%s executable is missing from the manifest", spec.label)
	}
	return receipt, verifyBundleLayout(bundle, receipt, seenTypes)
}

func verifyPinnedBundleBuild(ctx context.Context, spec pinnedBundleSpec, root, expected string) (pinnedBundleReceipt, error) {
	receipt, err := verifyPinnedBundle(ctx, spec, root)
	if err == nil && receipt.BuildID != expected {
		err = fmt.Errorf("%s receipt does not match the selected immutable build", spec.label)
	}
	return receipt, err
}

func copyPinnedBundleFiles(ctx context.Context, source, destination string, metadataFiles []string) error {
	for _, name := range metadataFiles {
		err := filepath.WalkDir(filepath.Join(source, name), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			relative, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			target := filepath.Join(destination, relative)
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return os.MkdirAll(target, info.Mode().Perm())
			}
			if info.Mode()&os.ModeSymlink != 0 {
				link, err := os.Readlink(path)
				if err != nil {
					return err
				}
				return os.Symlink(link, target)
			}
			if !info.Mode().IsRegular() {
				return errors.New("unsupported engine artifact file")
			}
			return cloneOrCopyFile(path, target, info.Mode().Perm())
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func setupPinnedBundle(ctx context.Context, spec pinnedBundleSpec, dataDir, exportDir string) (string, error) {
	canonical, err := filepath.EvalSymlinks(exportDir)
	if err != nil {
		return "", err
	}
	exportDir, err = filepath.Abs(canonical)
	if err != nil {
		return "", err
	}
	receipt, _, err := spec.readReceipt(exportDir)
	if err != nil {
		return "", err
	}
	if err = spec.hostMatch(receipt); err != nil {
		return "", err
	}
	root := spec.rootDir(dataDir)
	if err = os.MkdirAll(filepath.Join(root, "builds"), 0700); err != nil {
		return "", err
	}
	buildID := receipt.BuildID
	destination := filepath.Join(root, "builds", buildID)
	if _, statErr := os.Lstat(destination); statErr == nil {
		if _, err = verifyPinnedBundle(ctx, spec, exportDir); err != nil {
			return "", err
		}
		if _, err = verifyPinnedBundleBuild(ctx, spec, destination, buildID); err != nil {
			return "", errors.New(spec.existingVerifyErrorText)
		}
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	} else {
		stage, err := os.MkdirTemp(filepath.Join(root, "builds"), ".install-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(stage)
		if err = copyPinnedBundleFiles(ctx, exportDir, stage, receipt.MetadataFiles); err != nil {
			return "", err
		}
		if _, err = verifyPinnedBundleBuild(ctx, spec, stage, buildID); err != nil {
			return "", err
		}
		if err = os.Rename(stage, destination); err != nil {
			// A simultaneous installer may have installed this same immutable build.
			if _, verifyErr := verifyPinnedBundleBuild(ctx, spec, destination, buildID); verifyErr != nil {
				return "", err
			}
		}
	}
	if err = domain.WritePrivateFile(filepath.Join(root, "current."+receipt.Platform), []byte(buildID+"\n")); err != nil {
		return "", err
	}
	return filepath.Join(destination, filepath.FromSlash(receipt.Executable)), nil
}

func selectPinnedBuild(spec pinnedBundleSpec, dataDir, profileDir string) (string, bool, error) {
	platform, err := engineHostPlatform()
	if err != nil {
		return "", false, err
	}
	if _, ok := bundleLayoutsFor("")[platform]; !ok {
		return "", false, fmt.Errorf("the %s engine has no build for %s", spec.label, platform)
	}
	if profileDir != "" {
		pin, readErr := readBundleMetadata(filepath.Join(profileDir, spec.pinFilename), 128)
		if readErr == nil {
			id := strings.TrimSpace(string(pin))
			if !isDigest(id) {
				return "", false, fmt.Errorf("the saved profile %s pin is invalid; restore a verified checkpoint or create a new profile", spec.label)
			}
			return id, false, nil
		}
		if !os.IsNotExist(readErr) {
			return "", false, fmt.Errorf("the saved profile %s pin could not be read; restore a verified checkpoint or create a new profile", spec.label)
		}
	}
	root := spec.rootDir(dataDir)
	current, err := readBundleMetadata(filepath.Join(root, "current."+platform), 128)
	if err != nil || !isDigest(strings.TrimSpace(string(current))) {
		return "", false, errors.New(spec.setupHint(platform))
	}
	return strings.TrimSpace(string(current)), true, nil
}

func pinnedBuildPath(ctx context.Context, spec pinnedBundleSpec, dataDir, buildID string, verify bool) (string, string, string, error) {
	build := filepath.Join(spec.rootDir(dataDir), "builds", buildID)
	receipt, _, err := spec.readReceipt(build)
	if err == nil && receipt.BuildID != buildID {
		err = fmt.Errorf("%s receipt does not match its selected build", spec.label)
	}
	if err == nil {
		if hostErr := spec.hostMatch(receipt); hostErr != nil {
			return "", "", "", hostErr
		}
	}
	if err == nil && verify {
		receipt, err = verifyPinnedBundleBuild(ctx, spec, build, buildID)
	}
	if err != nil {
		return "", "", "", errors.New(spec.verifyErrorText)
	}
	path := filepath.Join(build, filepath.FromSlash(receipt.Executable))
	if info, err := os.Stat(path); err != nil || !runnable(info) {
		return "", "", "", fmt.Errorf("the %s executable is unavailable", spec.label)
	}
	return path, receipt.Version, receipt.BuildID, nil
}

func pinProfileBuild(spec pinnedBundleSpec, profileDir, buildID string) error {
	file, err := os.CreateTemp(profileDir, spec.pinTempPrefix)
	if err != nil {
		return fmt.Errorf("the profile %s pin could not be created", spec.label)
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(buildID + "\n")
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return fmt.Errorf("the profile %s pin could not be saved", spec.label)
	}
	pinPath := filepath.Join(profileDir, spec.pinFilename)
	if err = os.Link(file.Name(), pinPath); err != nil {
		existing, readErr := readBundleMetadata(pinPath, 128)
		if readErr != nil || strings.TrimSpace(string(existing)) != buildID {
			return fmt.Errorf("the profile %s pin changed during launch; retry the operation", spec.label)
		}
	}
	return nil
}

func verifyBundleLayout(bundle string, receipt pinnedBundleReceipt, seenTypes map[string]string) error {
	layouts := bundleLayoutsFor(receipt.Version)
	layout := layouts[receipt.Platform]
	for _, required := range layout.required {
		if seenTypes[required] != "file" {
			return fmt.Errorf("native engine bundle is missing required %s file", required)
		}
	}
	for _, required := range layout.links {
		if seenTypes[required] != "symlink" {
			return fmt.Errorf("native engine bundle is missing required %s link", required)
		}
	}
	executable := strings.TrimPrefix(receipt.Executable, receipt.Bundle+"/")
	seen := map[string]bool{}
	for _, binaryPath := range append([]string{executable}, layout.binaries...) {
		if seen[binaryPath] {
			continue
		}
		seen[binaryPath] = true
		path := filepath.Join(bundle, filepath.FromSlash(binaryPath))
		if err := checkBundleBinary(path, receipt.Platform); err != nil {
			return err
		}
		if receipt.Platform != "windows-amd64" {
			info, err := os.Stat(path)
			if err != nil || !runnable(info) {
				if binaryPath == executable {
					return errors.New("native engine executable is not runnable")
				}
				return fmt.Errorf("native engine required executable is not runnable: %s", binaryPath)
			}
		}
	}
	return nil
}
