package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"context"
	"os"
	"path/filepath"
)

func (w *Workspace) configureEnginePolicy(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	var d domain.CommandData
	if e := human(p); e != nil {
		return d, e
	}
	var policy domain.ProfileEnginePolicy
	if e := strict(c.Input, &policy); e != nil {
		return d, e
	}
	if !policy.Acknowledged || (policy.Family != "regular" && policy.Family != "testing") || (policy.Keychain != "system" && policy.Keychain != "legacy-mock") {
		return d, fail("validation_error", "Explicitly acknowledge a supported browser family and keychain policy.", 400)
	}
	m := w.lock("engine-policy:" + c.ProfileID)
	m.Lock()
	defer m.Unlock()
	if retry, e := w.taskRetry(c, p); e != nil {
		return d, e
	} else if retry != nil {
		return w.taskRequestResult(*retry)
	}
	profile, e := w.profile(c.ProfileID)
	if e != nil {
		return d, e
	}
	if profile.Engine != "chromium" || profile.Disposable {
		return d, fail("engine_policy_unsupported", "Engine policy is supported for saved native Chromium profiles.", 409)
	}
	checkpoint, e := w.checkpoint(ctx, c.ProfileID)
	if e != nil {
		return d, e
	}
	d.Checkpoint = checkpoint
	w.lifecycleMu.Lock()
	cur, e := w.stoppedActiveProfileLocked(c.ProfileID)
	if e != nil {
		w.lifecycleMu.Unlock()
		return d, e
	}
	if cur.Engine != "chromium" || cur.Disposable {
		w.lifecycleMu.Unlock()
		return d, fail("engine_policy_unsupported", "Engine policy is supported for saved native Chromium profiles.", 409)
	}
	release := w.reserveProfile(c.ProfileID)
	w.lifecycleMu.Unlock()
	defer release()
	if e = w.runtime.ConfigureProfileEngine(ctx, filepath.Join(w.dataDir, "profiles", c.ProfileID), policy); e != nil {
		return d, asError(e)
	}
	e = w.store.Transaction(func(tx *store.Tx) error {
		return w.saveTaskRequestLocked(tx, c, p, taskRequest{ProfileID: cur.ID, CheckpointID: checkpoint.ID})
	})
	d.Profile = &cur
	return d, e
}

func (w *Workspace) validateEngineChange(p domain.Profile) error {
	dir := filepath.Join(w.dataDir, "profiles", p.ID)
	policy, valid, err := domain.ReadStoredProfileEngine(dir)
	if err == nil {
		if !valid || domain.ValidateProfileEngine(p.Engine, policy) != nil {
			return fail("engine_policy_invalid", safeRuntimeMessages["engine_policy_invalid"], 409)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	if p.Engine != "fingerprint" && domain.ProfileHasBrowserState(dir) {
		return fail("legacy_engine_review_required", safeRuntimeMessages["legacy_engine_review_required"], 409)
	}
	return nil
}
