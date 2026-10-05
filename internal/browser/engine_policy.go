package browser

import (
	"aperture/internal/domain"
	"context"
	"encoding/json"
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

type nativeProfilePolicy struct {
	Schema       int    `json:"schema"`
	Executable   string `json:"executable"`
	Family       string `json:"family"`
	KeychainMode string `json:"keychainMode"`
	LastVersion  string `json:"lastVersion,omitempty"`
}

func enginePolicyPath(dir string) string { return filepath.Join(dir, ".aperture-engine.json") }
func readPolicy(dir string) (nativeProfilePolicy, bool, error) {
	var policy nativeProfilePolicy
	data, err := os.ReadFile(enginePolicyPath(dir))
	if err != nil {
		return policy, false, err
	}
	valid := json.Unmarshal(data, &policy) == nil
	return policy, valid, nil
}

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
func existingBrowserState(dir string) bool {
	for _, name := range []string{"Local State", "Last Version", "Default", "SingletonLock"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func (r *Runtime) selectNativePolicy(ctx context.Context, dir string) (nativeProfilePolicy, error) {
	p, valid, err := readPolicy(dir)
	if err == nil {
		if !valid || p.Schema != 1 || p.Executable == "" || (p.KeychainMode != "system" && p.KeychainMode != "legacy-mock") {
			return p, failure("ENGINE_POLICY_INVALID", "Saved browser policy is invalid; preserve the profile and restore its metadata.")
		}
		// A Canvas profile keeps its pinned, verified build; ordinary Chrome
		// launch must not run that executable without those checks.
		if p.Family == "native-fingerprint" {
			return p, failure("ENGINE_POLICY_INVALID", "Restore or explicitly migrate this profile before changing its engine family.")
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
	if existingBrowserState(dir) {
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
	previous, valid, e := readPolicy(abs)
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
	old := browserVersionPattern.FindStringSubmatch(previous)
	if len(old) == 0 {
		return nil
	}
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	b, err := exec.CommandContext(check, path, "--version").Output()
	if err != nil {
		return failure("ENGINE_VERSION_UNAVAILABLE", "The selected browser version could not be checked before opening the profile.")
	}
	next := browserVersionPattern.FindStringSubmatch(string(b))
	if len(next) == 0 {
		return failure("ENGINE_VERSION_UNAVAILABLE", "The selected browser returned an unrecognized version.")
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
	if prior, valid, readErr := readPolicy(dir); readErr == nil {
		if !valid || prior.Family != "fingerprint-worker" {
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
	prior, valid, readErr := readPolicy(dir)
	if readErr == nil {
		if !valid || prior.Schema != 1 || prior.Family != "native-fingerprint" || prior.KeychainMode != "system" {
			return policy, failure("ENGINE_POLICY_INVALID", "Restore or explicitly migrate this profile before changing its engine family.")
		}
	} else if !os.IsNotExist(readErr) {
		return policy, readErr
	} else if existingBrowserState(dir) {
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
	if err = checkBrowserDowngrade(ctx, path, last); err != nil {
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
