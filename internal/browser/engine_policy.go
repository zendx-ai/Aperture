package browser

import (
	"aperture/internal/domain"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type nativeProfilePolicy domain.StoredProfileEngine

func enginePolicyPath(dir string) string { return filepath.Join(dir, ".aperture-engine.json") }

func lastVersion(dir, fallback string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "Last Version"))
	if err != nil {
		if os.IsNotExist(err) {
			return fallback, nil
		}
		return fallback, err
	}
	return strings.TrimSpace(string(data)), nil
}

func regularExecutables() []string {
	paths := []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable"}
	if runtime.GOOS == "windows" {
		for _, root := range []string{os.Getenv("PROGRAMFILES"), os.Getenv("PROGRAMFILES(X86)"), os.Getenv("LOCALAPPDATA")} {
			if root != "" {
				paths = append(paths, filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
	}
	return executablePaths(paths)
}
func executablePaths(paths []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		st, err := os.Stat(path)
		if err == nil && runnable(st) {
			out = append(out, path)
		}
	}
	return out
}
func testingExecutable(path string) bool {
	return strings.Contains(strings.ToLower(path), "for testing") || strings.Contains(filepath.ToSlash(path), "/engines/chrome/") || strings.Contains(strings.ToLower(path), "chrome-mac-") || strings.Contains(filepath.ToSlash(path), "/ms-playwright/")
}
func engineFamily(path string) string {
	if testingExecutable(path) {
		return "testing"
	}
	if slices.Contains(regularExecutables(), path) {
		return "regular"
	}
	return "custom"
}
func (p nativeProfilePolicy) qualification() string {
	if p.KeychainMode == "legacy-mock" {
		return "legacy"
	}
	if p.Family == "regular" {
		return "maintained"
	}
	if p.Family == "testing" {
		return "testing-only"
	}
	for _, spec := range engineSpecs {
		if spec.family != "" && spec.family == p.Family {
			return spec.qualification
		}
	}
	return "unqualified"
}

func (r *Runtime) selectNativePolicy(ctx context.Context, dir string) (nativeProfilePolicy, error) {
	saved, valid, err := domain.ReadStoredProfileEngine(dir)
	p := nativeProfilePolicy(saved)
	if err == nil {
		if !valid || domain.ValidateProfileEngine("chromium", domain.StoredProfileEngine(p)) != nil {
			return p, failure("ENGINE_POLICY_INVALID", "Saved browser policy is invalid; preserve the profile and restore its metadata.")
		}
		if len(executablePaths([]string{p.Executable})) != 1 {
			return p, failure("ENGINE_UNAVAILABLE", "The profile's selected browser is unavailable. Restore it or explicitly choose a recovery policy.")
		}
		if p.LastVersion, err = lastVersion(dir, p.LastVersion); err != nil {
			return p, err
		}
		if err = checkBrowserDowngrade(ctx, p.Executable, p.LastVersion); err != nil {
			return p, err
		}
		return p, nil
	}
	if !os.IsNotExist(err) {
		return p, err
	}
	if domain.ProfileHasBrowserState(dir) {
		return p, failure("LEGACY_ENGINE_REVIEW_REQUIRED", "This existing profile predates recorded browser/keychain policy. Create a checkpoint and explicitly choose its engine recovery policy before opening it.")
	}
	paths := r.nativeCandidates("new")
	if len(paths) == 0 {
		return p, failure("ENGINE_UNAVAILABLE", "Install regular Google Chrome for new profiles. Chrome for Testing requires an explicit testing policy.")
	}
	p = nativeProfilePolicy{Schema: 1, Executable: paths[0], Family: engineFamily(paths[0]), KeychainMode: "system"}
	return p, privateJSON(enginePolicyPath(dir), p)
}

// ConfigureProfileEngine is called only after the workspace has stopped and
// checkpointed a persistent profile and recorded explicit operator intent.
// No browser files are deleted or rewritten, and downgrades fail before launch.
func (r *Runtime) ConfigureProfileEngine(ctx context.Context, dir string, policy domain.ProfileEnginePolicy) error {
	if !policy.Acknowledged || (policy.Family != "regular" && policy.Family != "testing") || (policy.Keychain != "system" && policy.Keychain != "legacy-mock") {
		return failure("ENGINE_POLICY_INVALID", "Choose and acknowledge an explicit browser family and keychain recovery mode.")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	r.mu.Lock()
	for _, s := range r.sessions {
		if s.input.DataDir == abs {
			r.mu.Unlock()
			return failure("PROFILE_BUSY", "Stop the profile before changing its engine policy.")
		}
	}
	r.mu.Unlock()
	paths := r.nativeCandidates(policy.Family)
	if len(paths) == 0 {
		return failure("ENGINE_UNAVAILABLE", "The selected browser family is not installed; preserve the checkpoint and install it first.")
	}
	previous, valid, e := domain.ReadStoredProfileEngine(abs)
	if e == nil {
		if !valid {
			return failure("ENGINE_POLICY_INVALID", "Existing engine policy cannot be read.")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	version, _ := lastVersion(abs, previous.LastVersion)
	if err = checkBrowserDowngrade(ctx, paths[0], version); err != nil {
		return err
	}
	return privateJSON(enginePolicyPath(abs), nativeProfilePolicy{Schema: 1, Executable: paths[0], Family: policy.Family, KeychainMode: policy.Keychain, LastVersion: version})
}

var browserVersionPattern = regexp.MustCompile(`\b(\d+)\.(\d+)\.(\d+)\.(\d+)\b`)

func checkBrowserDowngrade(ctx context.Context, path, previous string) error {
	return probeBrowserDowngrade(ctx, path, previous, 15*time.Second)
}

func probeBrowserDowngrade(ctx context.Context, path, previous string, timeout time.Duration) error {
	old := browserVersionPattern.FindStringSubmatch(previous)
	if len(old) == 0 {
		return nil
	}
	check, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	version, err := browserVersionOutput(check, path, time.Second)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if check.Err() != nil || errors.Is(err, exec.ErrWaitDelay) {
		return failure("ENGINE_VERSION_UNAVAILABLE", domain.VersionProbeTimeout)
	}
	if err != nil {
		if runtime.GOOS == "windows" {
			return failure("ENGINE_VERSION_UNAVAILABLE", domain.VersionProbeFormat)
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return failure("ENGINE_VERSION_UNAVAILABLE", domain.VersionProbeExit)
		}
		return failure("ENGINE_VERSION_UNAVAILABLE", domain.VersionProbeStart)
	}
	return compareBrowserVersions(old, version)
}

func compareBrowserVersions(old []string, current string) error {
	next := browserVersionPattern.FindStringSubmatch(current)
	if len(next) == 0 {
		return failure("ENGINE_VERSION_UNAVAILABLE", domain.VersionProbeFormat)
	}
	for i := 1; i <= 4; i++ {
		a, _ := strconv.Atoi(old[i])
		b, _ := strconv.Atoi(next[i])
		if b < a {
			return failure("ENGINE_DOWNGRADE_BLOCKED", "The selected browser is older than this profile. Restore a compatible checkpoint into a new profile instead of downgrading its files.")
		}
		if b > a {
			break
		}
	}
	return nil
}

func (r *Runtime) resolvePolicy(ctx context.Context, in domain.RuntimeLaunch) (nativeProfilePolicy, error) {
	switch in.Profile.Engine {
	case "fingerprint":
		return workerPolicy(in.DataDir)
	case "native-fingerprint":
		return r.canvasPolicy(ctx, in.DataDir)
	default:
		return r.selectNativePolicy(ctx, in.DataDir)
	}
}
func workerPolicy(dir string) (nativeProfilePolicy, error) {
	policy := nativeProfilePolicy{Schema: 1, Family: "fingerprint-worker", KeychainMode: "container"}
	if prior, valid, readErr := domain.ReadStoredProfileEngine(dir); readErr == nil {
		if !valid || domain.ValidateProfileEngine("fingerprint", domain.StoredProfileEngine(prior)) != nil {
			return policy, failure("ENGINE_POLICY_INVALID", "A native browser profile cannot be opened in the Linux worker. Preserve it and create a separate worker profile.")
		}
	} else if !os.IsNotExist(readErr) {
		return policy, readErr
	}
	if e := privateJSON(enginePolicyPath(dir), policy); e != nil {
		return policy, e
	}
	return policy, nil
}
func (r *Runtime) canvasPolicy(ctx context.Context, dir string) (nativeProfilePolicy, error) {
	var policy nativeProfilePolicy
	prior, valid, readErr := domain.ReadStoredProfileEngine(dir)
	if readErr == nil {
		if !valid || domain.ValidateProfileEngine("native-fingerprint", domain.StoredProfileEngine(prior)) != nil {
			return policy, failure("ENGINE_POLICY_INVALID", "Restore or explicitly migrate this profile before changing its engine family.")
		}
	} else if !os.IsNotExist(readErr) {
		return policy, readErr
	} else if domain.ProfileHasBrowserState(dir) {
		// Without a recorded policy (written only after a successful
		// Canvas launch) the credentials' keychain is unknown; the system
		// keychain here could silently re-key them.
		return policy, failure("LEGACY_ENGINE_REVIEW_REQUIRED", "This profile has browser state without a recorded engine policy. Switch it back to its original engine and review its engine policy, or create a new native Canvas profile.")
	}
	path, err := prepareNativeCanvasProfileLaunch(ctx, r.dataDir, dir)
	if err != nil {
		return policy, failure("ENGINE_UNAVAILABLE", err.Error())
	}
	last, readErr := lastVersion(dir, prior.LastVersion)
	if readErr != nil {
		return policy, readErr
	}
	// The selected build has just passed verification of its pinned manifest
	// and all bundle files. Reuse a previously observed version only for the
	// same executable and a matching macOS bundle version. Still check the
	// profile's Last Version, which can be newer than the saved observation.
	if err = ctx.Err(); err != nil {
		return policy, err
	}
	if runtime.GOOS == "darwin" && prior.Executable == path && browserVersionPattern.FindString(prior.LastVersion) == nativeCanvasVersion && r.readBundleVersionCached(path) == nativeCanvasVersion {
		old := browserVersionPattern.FindStringSubmatch(last)
		if len(old) == 0 {
			return policy, failure("ENGINE_VERSION_UNAVAILABLE", domain.VersionProbeFormat)
		}
		err = compareBrowserVersions(old, nativeCanvasVersion)
	} else {
		err = checkBrowserDowngrade(ctx, path, last)
	}
	if err != nil {
		return policy, err
	}
	return nativeProfilePolicy{Schema: 1, Executable: path, Family: "native-fingerprint", KeychainMode: "system"}, nil
}

func (r *Runtime) nativeCandidates(policy string) []string {
	switch policy {
	case "testing":
		if path := os.Getenv("APERTURE_CHROMIUM_PATH"); path != "" && testingExecutable(path) {
			if paths := executablePaths([]string{path}); len(paths) > 0 {
				return paths
			}
		}
		return executablePaths([]string{r.installedNativePath(true)})
	case "new":
		if custom := os.Getenv("APERTURE_CHROMIUM_PATH"); custom != "" {
			return executablePaths([]string{custom})
		}
	}
	return regularExecutables()
}

func runnable(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0)
}
