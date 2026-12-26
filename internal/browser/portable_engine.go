package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"aperture/internal/domain"
)

// PreparePortableProfileEngine rebinds a known compatibility description to a
// trusted local regular executable. Archived executable paths are never used.
// The staging-only restriction prevents this from becoming a policy override.
func (r *Runtime) PreparePortableProfileEngine(ctx context.Context, dir string, portable *domain.PortableProfileEngine) error {
	root, err := filepath.Abs(filepath.Join(r.dataDir, "profiles"))
	if err != nil {
		return err
	}
	stage, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if filepath.Dir(stage) != root || !strings.HasPrefix(filepath.Base(stage), ".archive-import-") {
		return failure("ENGINE_POLICY_INVALID", "Portable compatibility can only be restored in an unpublished archive directory.")
	}
	if _, err := os.Lstat(enginePolicyPath(stage)); err == nil || !os.IsNotExist(err) {
		return failure("ENGINE_POLICY_INVALID", "An archive must not supply host engine policy.")
	}
	if portable == nil {
		if domain.ProfileHasBrowserState(stage) {
			return failure("LEGACY_ENGINE_REVIEW_REQUIRED", "The archive has browser state without portable engine compatibility metadata. Review its source engine policy and export a new archive.")
		}
		return nil
	}
	if err := portable.Validate(); err != nil {
		return failure("ENGINE_POLICY_INVALID", "The archive does not declare supported portable engine compatibility.")
	}
	stateVersion, err := portableStateVersion(stage)
	if err != nil {
		return err
	}
	paths := r.nativeCandidates("regular")
	if len(paths) == 0 {
		return failure("ENGINE_UNAVAILABLE", "Install regular Google Chrome before importing this browser profile.")
	}
	// Both pieces of untrusted version evidence constrain the destination. A
	// newer recorded version must not be hidden by an older Last Version file.
	if err := checkBrowserDowngrade(ctx, paths[0], portable.Version); err != nil {
		return err
	}
	if stateVersion != "" {
		if err := checkBrowserDowngrade(ctx, paths[0], stateVersion); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return privateJSON(enginePolicyPath(stage), nativeProfilePolicy{Schema: 1, Executable: paths[0], Family: "regular", KeychainMode: "system", LastVersion: portable.Version})
}

// DescribePortableProfileEngine fails before writing an archive that could not
// be reopened. This includes trashed profiles where maintenance never ran.
func (r *Runtime) DescribePortableProfileEngine(dir string) (*domain.PortableProfileEngine, error) {
	if !domain.ProfileHasBrowserState(dir) {
		return nil, nil
	}
	saved, valid, err := domain.ReadStoredProfileEngine(dir)
	if err != nil || !valid || domain.ValidateProfileEngine("chromium", saved) != nil {
		return nil, failure("LEGACY_ENGINE_REVIEW_REQUIRED", "Review the source profile’s browser compatibility before exporting. Restore a trashed profile before reviewing it.")
	}
	portable := &domain.PortableProfileEngine{Schema: 1, Family: saved.Family, KeychainMode: saved.KeychainMode, Version: strings.TrimPrefix(saved.LastVersion, "Chrome/")}
	if err := portable.Validate(); err != nil {
		return nil, failure("ENGINE_POLICY_UNSUPPORTED", "Portable Chrome archives require regular Chrome and the system keychain. Keep a checkpoint for this profile instead.")
	}
	if _, err := portableStateVersion(dir); err != nil {
		return nil, err
	}
	return portable, nil
}

// Browser state can come from an untrusted archive. Bound the version file
// before using the shared reader and never follow a link in a staged profile.
func portableStateVersion(dir string) (string, error) {
	info, err := os.Lstat(filepath.Join(dir, "Last Version"))
	if os.IsNotExist(err) && !domain.ProfileHasBrowserState(dir) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 128 {
		return "", failure("ENGINE_POLICY_INVALID", "The profile’s browser-state version is missing or invalid.")
	}
	version, err := lastVersion(dir, "")
	if err != nil || !domain.ValidPortableBrowserVersion(version) {
		return "", failure("ENGINE_POLICY_INVALID", "The profile’s browser-state version is invalid.")
	}
	return version, nil
}
