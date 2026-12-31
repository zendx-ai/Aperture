package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"aperture/internal/domain"
)

// SetSessionPageLoading applies a PageLoading policy to a running session
// without restarting Chromium. Existing parsed documents stay intact; new
// requests and subsequent navigations use the new policy.
func (w *Workspace) sessionSetPageLoading(ctx context.Context, c domain.Command, p domain.Principal) (*domain.PageLoading, error) {
	s, err := w.running(c.SessionID)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(c.Input, &raw); err != nil {
		return nil, fail("validation_error", "Supply one JSON object with pageLoading or preset.", 400)
	}
	value, present := raw["pageLoading"]
	presetRaw, hasPreset := raw["preset"]
	if !present && !hasPreset {
		return nil, fail("validation_error", "pageLoading or preset is required; pass {\"pageLoading\":null} to clear the session policy.", 400)
	}
	if present && hasPreset {
		return nil, fail("validation_error", "Choose either pageLoading or preset, not both.", 400)
	}
	var settings *domain.PageLoading
	if hasPreset {
		var preset string
		if err := strict(presetRaw, &preset); err != nil {
			return nil, fail("validation_error", "preset must be minimal-ssr or direct-static.", 400)
		}
		presetPolicy, ok := domain.PageLoadingPreset(preset)
		if !ok {
			return nil, fail("validation_error", "preset must be minimal-ssr or direct-static.", 400)
		}
		settings = presetPolicy
	} else if string(value) != "null" {
		var decoded domain.PageLoading
		if err := strict(value, &decoded); err != nil {
			return nil, err
		}
		if _, err := decoded.Compile(); err != nil {
			return nil, fail("validation_error", err.Error(), 400)
		}
		settings = &decoded
	}
	if settings.HasDirectStatic() {
		if prof, profErr := w.profile(s.ProfileID); profErr == nil && prof.StrictProxy {
			return nil, fail("strict_proxy_conflict", "directStatic cannot be enabled while strictProxy is true because direct static fetches bypass the assigned proxy and reveal the host IP.", 409)
		}
	}
	if _, err := w.grant(c.SessionID, p, c.Lease); err != nil {
		return nil, err
	}
	if err = w.ensureRuntimeHealth(ctx, s); err != nil {
		return nil, err
	}
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return nil, err
	}
	inputCtx, cancel, err := w.beginInput(ctx, c.SessionID, p, generation, c.Lease)
	if err != nil {
		return nil, err
	}
	defer cancel()
	applied, err := w.runtime.SetPageLoading(inputCtx, c.SessionID, settings)
	if errors.Is(err, domain.ErrNotImplemented) {
		return nil, fail("not_implemented", "This runtime does not support live pageLoading updates.", 501)
	}
	if err != nil {
		return nil, asError(err)
	}
	w.touch(c.SessionID)
	return applied, nil
}

// CloneWarmProfile duplicates a stopped, already-warmed profile together with
// its browser user-data directory (cookies, localStorage, IndexedDB and cache
// files), excluding Chromium Singleton/DevTools transient files. The new
// profile has a distinct seed/identity and is intended to be bound to a
// distinct proxy sticky session by the caller before launch.
func (w *Workspace) cloneWarmProfile(profileID string, p domain.Principal) (*domain.Profile, error) {
	w.lifecycleMu.Lock()
	if err := w.inactive(profileID); err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	sourceProfile, err := w.profile(profileID)
	if err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	if sourceProfile.Disposable {
		w.lifecycleMu.Unlock()
		return nil, fail("warm_clone_requires_saved_profile", "Keep a disposable profile before cloning its warmed state.", 409)
	}
	releaseSource := w.reserveProfile(profileID)
	w.lifecycleMu.Unlock()
	defer releaseSource()

	sourceDir := filepath.Join(w.dataDir, "profiles", profileID)
	entries, err := listFiles(sourceDir)
	if err != nil || len(entries) == 0 {
		return nil, fail("profile_not_warm", "The source profile has no saved browser state to clone. Warm it once and stop it first.", 409)
	}
	w.lifecycleMu.Lock()
	created, err := w.duplicateProfileLocked(profileID, p)
	if err != nil {
		w.lifecycleMu.Unlock()
		return nil, err
	}
	releaseTarget := w.reserveProfile(created.ID)
	w.lifecycleMu.Unlock()
	defer releaseTarget()

	targetDir := filepath.Join(w.dataDir, "profiles", created.ID)
	cleanup := func(cause error) (*domain.Profile, error) {
		_ = os.RemoveAll(targetDir)
		_ = w.store.Remove("profile", created.ID)
		return nil, cause
	}
	if err := copySaved(sourceDir, targetDir, entries); err != nil {
		return cleanup(fail("warm_clone_failed", "The warmed browser state could not be copied. The source profile was left unchanged.", 409))
	}
	// Reserve/ensure the target directory is owner-private like every profile.
	if err := os.Chmod(targetDir, 0700); err != nil {
		return cleanup(fail("warm_clone_failed", "The cloned profile directory permissions could not be secured.", 500))
	}
	created.UpdatedAt = now()
	if err := w.store.Set("profile", created.ID, *created, nil); err != nil {
		return cleanup(err)
	}
	return created, nil
}
