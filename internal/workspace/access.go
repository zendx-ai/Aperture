package workspace

import (
	"aperture/internal/buildinfo"
	"aperture/internal/domain"
	"context"
	"time"
)

// RevokeCredential drains only the named bearer credential's mediated work.
// Internal Run browser controllers have separate identities and are reached
// through their creator Run, never by a caller-chosen client label.
func (w *Workspace) RevokeCredential(ctx context.Context, credentialID string) error {
	if credentialID == "" {
		return fail("validation_error", "Credential identity is required.", 400)
	}
	ctx, done, e := w.beginCall(ctx)
	if e != nil {
		return e
	}
	defer done()
	w.runMu.Lock()
	runs, e := w.store.ActiveRuns()
	w.runMu.Unlock()
	if e != nil {
		return e
	}
	for _, r := range runs {
		if r.CredentialID != credentialID || r.Status.Terminal() {
			continue
		}
		result, e := w.controlRun(ctx, domain.Command{Type: "run.cancel", RunID: r.ID, RequestID: "credential-revoke:" + r.ID + ":" + fmtInt(r.Epoch)}, domain.Principal{Kind: "human", ID: "credential-administrator"})
		if e != nil {
			return e
		}
		if result.Run.Status != "cancelled" || result.Run.CleanupPending {
			return fail("revocation_pending", "Credential revoked; browser work is still draining.", 503)
		}
	}
	sessions, e := w.sessions()
	if e != nil {
		return e
	}
	drain := []string{}
	externalEnded := map[string]bool{}
	w.controlMu.Lock()
	for _, prior := range sessions {
		s, e := w.session(prior.ID)
		if e != nil {
			w.controlMu.Unlock()
			return e
		}
		if s.CredentialID == credentialID && reserved(s) && (s.Control == "agent" || s.Control == "external" || s.CleanupPending) {
			// Rotation can retain the same registry ID. Remove the independent
			// failed-stop capability as well as revoking the live input grant;
			// generation alone cannot revoke that original cleanup receipt.
			if e = w.store.Remove("cleanup-grant", s.ID); e != nil {
				w.controlMu.Unlock()
				return e
			}
			reason := "Agent credential revoked. Human control is available."
			if s.Control == "external" {
				reason = "external_control_ended"
				externalEnded[s.ID] = true
			}
			var revoked *domain.Session
			if revoked, e = w.revokeLocked(s, "attention", nil, reason); e != nil {
				w.controlMu.Unlock()
				return e
			}
			s = *revoked
			drain = append(drain, s.ID)
		}
		if s.CredentialID == credentialID {
			if e = w.store.Remove("agent-handoff", s.ID); e != nil {
				w.controlMu.Unlock()
				return e
			}
			s.AgentResumeAvailable = false
			if e = w.saveSession(s, nil); e != nil {
				w.controlMu.Unlock()
				return e
			}
		}
	}
	w.controlMu.Unlock()
	for _, id := range drain {
		finished := make(chan struct{})
		go func(id string) { m := w.lock(id); m.Lock(); m.Unlock(); close(finished) }(id)
		select {
		case <-finished:
			if externalEnded[id] {
				if err := w.waitExternalClosed(ctx, id); err != nil {
					return err
				}
			}
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return fail("revocation_pending", "Credential revoked; an interrupted action is still draining.", 503)
		}
	}
	var bulkDone []chan struct{}
	w.mu.Lock()
	for _, bw := range w.bulkWorkers {
		if bw.credentialID == credentialID {
			bw.revoked.Store(true)
			bw.cancel()
			bulkDone = append(bulkDone, bw.done)
		}
	}
	w.mu.Unlock()
	for _, ch := range bulkDone {
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return fail("revocation_pending", "Credential revoked; a bulk operation is still draining.", 503)
		}
	}
	return nil
}
func (w *Workspace) Diagnostics(ctx context.Context) (domain.WorkspaceDiagnostics, error) {
	ctx, done, e := w.beginCall(ctx)
	if e != nil {
		return domain.WorkspaceDiagnostics{}, e
	}
	defer done()
	if e = ctx.Err(); e != nil {
		return domain.WorkspaceDiagnostics{}, e
	}
	var profiles []domain.Profile
	var tasks []domain.Task
	var runs []domain.Run
	if e = w.store.List("profile", &profiles); e != nil {
		return domain.WorkspaceDiagnostics{}, e
	}
	if e = w.store.List("task", &tasks); e != nil {
		return domain.WorkspaceDiagnostics{}, e
	}
	if e = w.store.List("run", &runs); e != nil {
		return domain.WorkspaceDiagnostics{}, e
	}
	sessions, e := w.sessions()
	if e != nil {
		return domain.WorkspaceDiagnostics{}, e
	}
	d := domain.WorkspaceDiagnostics{Version: buildinfo.Current().Version, Profiles: len(profiles), Sessions: len(sessions), Tasks: len(tasks), Runs: len(runs), EngineKinds: []domain.EngineKind{}}
	seen := map[domain.EngineKind]bool{}
	for _, p := range profiles {
		if !seen[p.Engine] {
			d.EngineKinds = append(d.EngineKinds, p.Engine)
			seen[p.Engine] = true
		}
	}
	for _, r := range runs {
		if !r.Status.Terminal() {
			d.ActiveRuns++
		}
	}
	return d, nil
}
