package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/persona"
	"aperture/internal/store"
)

func (w *Workspace) Execute(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandResult, error) {
	var out domain.CommandResult
	if err := ctx.Err(); err != nil {
		return out, err
	}
	ctx, done, callErr := w.beginCall(ctx)
	if callErr != nil {
		return out, callErr
	}
	defer done()
	if (p.Kind != "human" && p.Kind != "agent") || p.ID == "" {
		return out, fail("validation_error", "Authenticated principal is required.", 400)
	}
	data, err := w.executeData(ctx, c, p)
	var replayedErr replayedError
	replayed := errors.As(err, &replayedErr)
	if replayed {
		err = replayedErr.err
	}
	if data.Lease != nil {
		w.rememberDiagnosticSecrets(data.Lease.SessionID, data.Lease.Token)
	}
	if data.Attachment != nil {
		w.rememberDiagnosticSecrets(c.SessionID, data.Attachment.Ticket, data.Attachment.HTTPURL, data.Attachment.WSURL)
	}
	if !replayed {
		if scopeErr := w.attentionForScopeError(c.SessionID, err); scopeErr != nil {
			return out, scopeErr
		}
	}
	if err != nil {
		if !replayed && domain.CommandAuthorityFor(c) != domain.AuthorityRead && (data.OperationID != "" || (data.Batch != nil && data.Batch.Completed > 0)) {
			w.publishCommandCommitted(c, data)
		}
		if data.Batch != nil {
			out.Data.Batch = data.Batch
			out.Data.OperationID = data.OperationID
		}
		return out, err
	}
	// The mutation is committed. A failed summary refresh must never invite
	// another dispatch or discard the original operation ID or private grant.
	if !c.OmitState && !domain.IsOfflineCapture(c.Type) {
		// Live refresh can correct window geometry. A report must not trigger it.
		inspectLiveWindows := !domain.CommandSkipsLiveWindowRefresh(c.Type)
		state, stateErr := w.state(ctx, p, inspectLiveWindows)
		if stateErr == nil {
			out.State = &state
		} else if data.Rows != nil || data.Overrides != nil || domain.CommandAuthorityFor(c) == domain.AuthorityRead {
			return out, stateErr
		}
		// A full refresh may wait on other windows after the capture lock is
		// released. Never pair a revoked grant's rows with a later generation.
		if data.Rows != nil {
			if err := w.checkGeneration(c.SessionID, p, data.Rows.Generation, c.Lease); err != nil {
				return domain.CommandResult{}, err
			}
		}
	}
	if data.Session != nil && c.Type != "session.act" && c.Type != "session.batch" && c.Type != "session.waitForChallenge" {
		if out.State != nil {
			for _, session := range out.State.Sessions {
				if session.ID == data.Session.ID {
					data.Session = new(session)
					break
				}
			}
		} else if c.OmitState {
			if e := w.refreshLiveSession(inspectionContext(ctx, p), data.Session); e != nil && domain.CommandAuthorityFor(c) == domain.AuthorityRead {
				return out, e
			}
		}
	}
	if !replayed {
		w.publishCommandCommitted(c, data)
	}
	out.Data = w.publicData(data)
	if f := data.Fetch; f != nil && f.ControlGeneration != nil {
		// The full state refresh above can outlive ownership of a public read.
		if err := w.checkGeneration(c.SessionID, p, *f.ControlGeneration, c.Lease); err != nil {
			return domain.CommandResult{}, err
		}
		f.ControlGeneration = nil
	}
	if data.Overrides != nil {
		if err := w.checkGeneration(c.SessionID, p, data.Overrides.Generation, c.Lease); err != nil {
			return domain.CommandResult{}, err
		}
	}
	return out, err
}
func (w *Workspace) executeData(ctx context.Context, c domain.Command, p domain.Principal) (domain.CommandData, error) {
	if err := domain.ValidateCommand(c); err != nil {
		problem := fail("validation_error", "Command settings are invalid: "+err.Error(), 400)
		var field interface{ FieldPathValue() string }
		var blockers interface{ BlockersValue() []domain.Blocker }
		var details domain.ValidationDetails
		var hasDetails bool
		if errors.As(err, &field) && field.FieldPathValue() != "" {
			details.Field = field.FieldPathValue()
			hasDetails = true
		}
		if errors.As(err, &blockers) && len(blockers.BlockersValue()) > 0 {
			details.Blockers = blockers.BlockersValue()
			hasDetails = true
		}
		if hasDetails {
			problem.Details = &details
		}
		return domain.CommandData{}, problem
	}
	authority := domain.CommandAuthorityFor(c)
	if !authority.Valid() {
		return domain.CommandData{}, fail("authority_required", "This command has no declared authority.", 403)
	}
	if authority == domain.AuthorityHuman {
		if err := human(p); err != nil {
			return domain.CommandData{}, err
		}
	}
	if c.Capture != nil {
		policy, err := domain.NormalizeCapture(c.Capture, commandOrigins(c))
		if err != nil {
			return domain.CommandData{}, fail("validation_error", err.Error(), 400)
		}
		c.Capture = policy
	}
	if err := w.rejectExternalCommand(c); err != nil {
		return domain.CommandData{}, err
	}
	if isTaskCommand(c.Type) {
		return w.taskCommand(ctx, c, p)
	}
	var data domain.CommandData
	var err error
	switch c.Type {
	case "attention.list":
		data.Attention, err = w.listAttention(c, p)
	case "outcome.reconcile":
		data.Reconciliation, err = w.reconcileOutcome(c, p)
	case "session.overrides":
		var input domain.PageOverrideInput
		if err = strict(c.Input, &input); err == nil {
			data.Overrides, err = w.pageOverrides(c, p, input)
		}
	case "pageLoading.preview":
		var in domain.LoadingPreview
		if err = strict(c.Input, &in); err == nil {
			data.Decision, err = in.Preview()
			if err != nil {
				err = fail("validation_error", err.Error(), 400)
			}
		}
	case "profile.create":
		var input domain.ProfileInput
		if err = strict(c.Input, &input); err == nil {
			data.Profile, err = w.createProfileFromRaw(input, c.Input, p)
		}
	case "profile.update":
		var input domain.ProfileInput
		if err = strict(c.Input, &input); err == nil {
			data.Profile, err = w.updateProfileWithContext(ctx, c.ProfileID, input, c.Input, p, c.ExpectedProfile, nil)
		}
	case "profile.keep":
		data.Profile, err = w.keepProfile(c, p)
	case "profile.duplicate":
		data.Profile, err = w.duplicateProfile(c.ProfileID, p)
	case "profile.cloneWarm":
		data.Profile, err = w.cloneWarmProfile(c.ProfileID, p)
	case "profile.open":
		data, err = w.openProfile(ctx, c, p)
	case "profile.delete":
		data.Profile, err = w.trashProfile(ctx, c.ProfileID)
	case "session.start":
		var loadingOverride *domain.PageLoading
		if c.Preset != "" {
			presetPolicy, ok := domain.PageLoadingPreset(c.Preset)
			if !ok {
				return domain.CommandData{}, fail("validation_error", "Unknown pageLoading preset. Supported presets: minimal-ssr, direct-static.", 400)
			}
			if c.PageLoading != nil {
				return domain.CommandData{}, fail("validation_error", "Choose either preset or pageLoading, not both.", 400)
			}
			loadingOverride = presetPolicy
		} else if c.PageLoading != nil {
			if _, compileErr := c.PageLoading.Compile(); compileErr != nil {
				return domain.CommandData{}, fail("validation_error", compileErr.Error(), 400)
			}
			loadingOverride = c.PageLoading
		}
		data, err = w.startScoped(ctx, c.ProfileID, p, commandDisplay(c, p), c.InputMode, commandOrigins(c), "", sessionStartOptions{Capture: c.Capture, ExpectedProfile: c.ExpectedProfile, ConsoleCapture: c.ConsoleCapture, Dialogs: c.Dialogs, OpenStartURL: true, WaitMS: c.WaitMS, PageLoadingOverride: loadingOverride})
	case "session.quick":
		name, start := "Quick session", "about:blank"
		if c.URL != "" {
			start = c.URL
		}
		loading := c.PageLoading
		if c.Preset != "" {
			presetPolicy, ok := domain.PageLoadingPreset(c.Preset)
			if !ok {
				return domain.CommandData{}, fail("validation_error", "Unknown pageLoading preset. Supported presets: minimal-ssr, direct-static.", 400)
			}
			if loading != nil {
				return domain.CommandData{}, fail("validation_error", "Choose either preset or pageLoading, not both.", 400)
			}
			loading = presetPolicy
			if _, compileErr := loading.Compile(); compileErr != nil {
				return domain.CommandData{}, fail("validation_error", compileErr.Error(), 400)
			}
		}
		input := domain.ProfileInput{Name: &name, StartURL: &start, PageLoading: loading}
		if c.Engine != "" {
			input.Engine = &c.Engine
		}
		// Check or wait for admission BEFORE creating a disposable profile so
		// capacity exhaustion never leaves throwaway profiles or trash noise,
		// and stay within one shared waitMs budget across precheck and launch.
		var deadline time.Time
		if c.WaitMS > 0 {
			deadline = time.Now().Add(time.Duration(c.WaitMS) * time.Millisecond)
		}
		if err = w.waitForCapacityBeforeCreate(ctx, c.WaitMS); err == nil {
			var profile *domain.Profile
			profile, err = w.createProfileWithLifetime(input, p, true)
			if err == nil {
				remainingWaitMS := 0
				if !deadline.IsZero() {
					remainingWaitMS = max(0, int(time.Until(deadline).Milliseconds()))
				}
				data, err = w.startScoped(ctx, profile.ID, p, commandDisplay(c, p), c.InputMode, commandOrigins(c), "", sessionStartOptions{Capture: c.Capture, ConsoleCapture: c.ConsoleCapture, Dialogs: c.Dialogs, OpenStartURL: true, WaitMS: remainingWaitMS})
				if err != nil {
					err = w.rollbackQuickStart(profile.ID, err)
				}
			}
		}
	case "session.stop":
		data.Session, err = w.stopAuthorized(ctx, c.SessionID, &p, c.Lease, nil)
	case "session.stopIdle":
		data.StopIdle, err = w.stopIdleSessions(ctx, c, p)
	case "session.reopen":
		data, err = w.reopen(ctx, c, p)
	case "session.restart":
		data, err = w.restartSession(ctx, c, p)
	case "session.show":
		data.Session, err = w.show(ctx, c.SessionID, p)
	case "persona.list":
		data.PersonaSummaries, err = w.listPersonas()
	case "persona.presets":
		data.PersonaPresets = persona.PresetSummaries()
	case "persona.get":
		data.Persona, err = w.getPersona(c.ID)
	case "persona.lint":
		data.LintFindings, err = w.lintPersona(c.Input)
	case "persona.import":
		data.PersonaSummary, data.LintFindings, err = w.importPersona(c.Input)
	case "persona.createFromPreset":
		data.PersonaSummary, err = w.createPersonaFromPreset(c.Input)
	case "persona.delete":
		err = w.deletePersona(c.ID)
	case "extension.list":
		data.ManagedExtensions, err = w.listManagedExtensions()
	case "extension.import":
		data.ManagedExtension, err = w.importManagedExtension(c, p)
	case "extension.pin":
		data.Profile, err = w.pinProfileExtensions(c, p)
	case "extension.delete":
		err = w.deleteManagedExtension(c.ID, c.Input)
	case "sync.list":
		data.SyncGroups, err = w.listSyncGroups()
	case "sync.create":
		data.SyncGroup, err = w.createSyncGroup(c, p)
	case "sync.pause":
		data.SyncGroup, err = w.setSyncGroupStatus(c.ID, "paused", "operator_paused")
	case "sync.resume":
		data.SyncGroup, err = w.setSyncGroupStatus(c.ID, "active", "")
	case "sync.delete":
		err = w.deleteSyncGroup(c.ID)
	case "sync.dispatch":
		data.SyncDispatch, err = w.syncDispatch(ctx, c, p)
	case "warmup.recipe":
		data.WarmupRecipe, err = w.buildWarmupRecipe(c.Input)
	case "schedule.list":
		data.Schedules, err = w.listSchedules()
	case "schedule.save":
		data.Schedule, err = w.saveSchedule(c, p)
	case "schedule.setEnabled":
		data.Schedule, err = w.setScheduleEnabled(c, p)
	case "schedule.delete":
		err = w.deleteSchedule(c.ID)
	case "schedule.triggerNow":
		data.Run, err = w.triggerScheduleNow(ctx, c.ID, c.RequestID, p)
	case "device.list":
		data.Devices, err = w.listDevices()
	case "device.discover":
		data.Devices, err = w.discoverDevices(ctx)
	case "device.bind":
		data.Device, err = w.bindDevice(c, p)
	case "device.unbind":
		data.Device, err = w.unbindDevice(c, p)
	case "cache.stats":
		stats := w.runtime.PublicCacheStats()
		data.CacheStats = &stats
	case "session.health":
		data.Health, err = w.SessionHealth(ctx, c.SessionID)
	case "session.waitForChallenge":
		data.Challenge, data.Session, err = w.WaitForChallenge(ctx, c.SessionID, c.TimeoutMS)
	case "session.fetch":
		data.Fetch, err = w.sessionFetch(ctx, c, p)
	case "session.pageLoading":
		data.PageLoading, err = w.sessionSetPageLoading(ctx, c, p)
	case "session.acquire":
		data.Lease, err = w.acquire(c.SessionID, c.Owner, p, c.InputMode)
		if err == nil {
			data.Session, err = w.sessionPointer(c.SessionID)
		}
	case "session.pacing":
		data.Session, err = w.setInputMode(ctx, c, p)
	case "session.attach":
		data, err = w.attachExternal(ctx, c, p)
	case "session.detach":
		data.Session, err = w.detachExternal(ctx, c, p)
	case "session.recover":
		data, err = w.recoverGrant(ctx, c, p)
	case "session.takeover", "session.resume", "session.release", "session.attention":
		var changed bool
		data.Session, changed, err = w.changeControl(c, p)
		if h := w.authorityScheduling; err == nil && h != nil && h.control != nil {
			h.control(c)
		}
		// Every control change, release included, revokes a running Run's lease.
		if err == nil && changed {
			err = w.pauseRunForSession(c.SessionID)
		}
		if err == nil {
			m := w.lock(c.SessionID)
			m.Lock()
			m.Unlock()
			if data.Session != nil && data.Session.AttentionReason != nil && (*data.Session.AttentionReason == "external_control_ended" || strings.HasPrefix(*data.Session.AttentionReason, "external_control_ended: ")) {
				if err = w.waitExternalClosed(ctx, c.SessionID); err != nil {
					break
				}
			}
			data.Session, err = w.sessionPointer(c.SessionID)
		}
	case "session.observe":
		_, err = w.running(c.SessionID)
		if err == nil {
			var o domain.Observation
			o, err = w.runtime.Observe(ctx, c.SessionID, c.PageID, domain.ObserveOptions{
				Find: c.Find, Scope: c.Scope, InteractiveOnly: c.InteractiveOnly,
				MaxElements: c.MaxElements, Diff: c.Diff, ToFile: c.ToFile,
				RegisterArtifact: w.observeArtifactRegistrar(c.SessionID),
			})
			if err != nil {
				err = asError(err)
			}
			if err == nil {
				data.Observation = &o
				w.touch(c.SessionID)
			}
		}
	case "session.evaluate":
		data, err = w.evaluateCommand(ctx, c, p)
	case "session.console":
		data.Console, err = w.diagnosticCommand(ctx, c)
	case "session.network":
		data.Network, err = w.diagnosticCommand(ctx, c)
	case "session.capture.stats":
		data.CaptureStats, err = w.captureStats(ctx, c.SessionID)
	case "session.capture.export":
		data, err = w.exportCapture(ctx, c, p)
	case "capture.replay":
		data.CaptureReplay, err = w.replayCapture(ctx, c)
	case "capture.lookup":
		data.CapturedResponse, err = w.lookupCapture(ctx, c)
	case "session.files":
		data.Files, err = w.pageFiles(ctx, c)
	case "session.act":
		data, err = w.actCommand(ctx, c, p)
	case "session.batch":
		data, err = w.batchCommand(ctx, c, p)
	case "session.dialog":
		w.rememberDiagnosticCommand(c)
		data.Session, err = w.answerDialog(ctx, c)
	case "session.downloads":
		data, err = w.downloadCommandData(ctx, c.SessionID)
	case "session.pick":
		data, err = w.pickCommand(ctx, c, p)
	case "session.rows":
		data.Rows, err = w.readRows(ctx, c, p)
	case "session.extract":
		var input domain.ExtractInput
		if err = strict(c.Input, &input); err == nil {
			data, err = w.extract(ctx, c, input, p)
		}
	case "session.screenshot":
		var s domain.Session
		s, err = w.running(c.SessionID)
		if err == nil {
			var bytes []byte
			bytes, err = w.runtime.Screenshot(ctx, s.ID)
			if err != nil {
				err = asError(err)
			}
			if err == nil {
				if c.Image != nil && *c.Image {
					data.Image, err = screenshotImage(bytes)
				}
			}
			if err == nil {
				data.Artifact, err = w.saveArtifact("screenshot.png", "screenshot", new(s.ProfileID), &domain.ArtifactOwner{Kind: "profile", ID: s.ProfileID}, "image/png", bytes)
			}
		}
	case "session.record":
		data, err = w.record(ctx, c, p)
	case "proposal.create":
		data, err = w.propose(ctx, c, p)
	case "proposal.approve":
		err = human(p)
		if err == nil {
			data.Proposal, err = w.dispatchProposal(ctx, c.ProposalID, p, nil)
		}
	case "proposal.reject":
		err = human(p)
		if err == nil {
			data.Proposal, err = w.rejectProposal(c.ProposalID)
		}
	case "proposal.verify":
		data.Proposal, err = w.verifyProposal(ctx, c.ProposalID)
	case "collection.records":
		data, err = w.readCollectionRecords(c)
	case "operation.list":
		data, err = w.listOperations(c)
	case "collection.export":
		data.Artifact, err = w.exportCollection(c.CollectionID, c.Format)
	case "collection.delete":
		err = w.deleteCollection(c.CollectionID)
	case "checkpoint.create":
		data.Checkpoint, err = w.checkpoint(ctx, c.ProfileID)
	case "checkpoint.restore":
		data.Profile, err = w.restore(c.CheckpointID, c.Name, c.NameProvided || c.Name != "")
	case "settings.update":
		err = human(p)
		if err == nil {
			var input map[string]json.RawMessage
			err = strict(c.Input, &input)
			if err == nil {
				err = w.updateSettings(input)
			}
		}
	case "retention.update":
		data.Retention, err = w.updateRetention(c, p)
	case "retention.preview":
		data.RetentionPreview, err = w.previewRetention(c, p)
	case "retention.prune":
		data.RetentionPrune, err = w.pruneRetention(ctx, c, p)
	case "proxy.list":
		data.Proxies, err = w.listProxies(ctx, c)
	case "proxy.check":
		data, err = w.checkProxy(ctx, c.ProxyID)
	case "proxy.create":
		data, err = w.createProxy(c, p)
	case "proxy.update":
		data.Proxy, err = w.updateProxy(c.ProxyID, c.Input)
	case "proxy.delete":
		err = w.deleteProxy(c.ProxyID)
	case "proxy.paste":
		data, err = w.pasteProxies(c, p)
	case "proxy.rotate":
		data, err = w.rotateProxy(ctx, c, p)
	case "proxy.acceptCountry":
		data.Proxy, err = w.acceptProxyCountry(c.ProxyID, c.Input, p)
	case "group.create":
		data.Group, err = w.createGroup(c.Input)
	case "group.update":
		data.Group, err = w.updateGroup(c.GroupID, c.Input)
	case "group.delete":
		err = w.deleteGroup(c.GroupID)
	case "profile.bulk":
		data, err = w.startBulkProfileOp(c, p)
	case "bulk.get":
		data.Bulk, err = w.getBulk(c.OperationID)
	case "template.create":
		data.Template, err = w.createTemplate(c.Input)
	case "template.update":
		data.Template, err = w.updateTemplate(c.TemplateID, c.Input)
	case "template.delete":
		err = w.deleteTemplate(c.TemplateID)
	case "template.instantiate":
		data, err = w.instantiateTemplate(c, p)
	case "profile.trash":
		data.Profile, err = w.trashProfile(ctx, c.ProfileID)
	case "profile.restore":
		data.Profile, err = w.restoreProfile(c.ProfileID)
	case "profile.cleanupPlan":
		data.CleanupPlan, err = w.profileCleanupPlan(ctx, c.ProfileID)
	case "profile.purge":
		data, err = w.purgeProfile(ctx, c, p)
	case "task.delete":
		err = w.deleteTask(c.TaskID)
	case "run.delete":
		err = w.deleteRun(c.RunID)
	case "run.unaccept":
		data.Run, err = w.unacceptRun(c.RunID)
	case "checkpoint.delete":
		err = w.deleteCheckpoint(c.CheckpointID)
	case "artifact.delete":
		err = w.deleteArtifact(c.ArtifactID)
	case "cookie.export":
		data.CookieExport, err = w.exportCookies(ctx, c.ProfileID, c.Format, p)
	case "cookie.import":
		data.CookieImport, err = w.importCookies(ctx, c, p)
	case "profile.importCsv":
		data, err = w.importProfilesCSV(c, p)
	case "profile.identity":
		data.Identity, err = w.profileIdentity(ctx, c.ProfileID, p)
	case "account.list", "account.save", "account.remove", "account.find":
		data, err = w.accountCommand(ctx, c)
	default:
		err = fail("unsupported_command", "This command is not implemented.", 400)
	}
	return data, err
}

func (w *Workspace) observeArtifactRegistrar(sessionID string) func(*domain.Artifact) error {
	return func(a *domain.Artifact) error {
		session, err := w.session(sessionID)
		if err != nil {
			return err
		}
		a.ProfileID = new(session.ProfileID)
		a.Owner = &domain.ArtifactOwner{Kind: "profile", ID: session.ProfileID}
		path := filepath.Join(w.dataDir, "artifacts", a.ID)
		return w.store.Transaction(func(tx *store.Tx) error {
			if err := tx.Set("artifact", a.ID, *a, nil); err != nil {
				return err
			}
			return tx.Set("artifact-path", a.ID, path, nil)
		})
	}
}

func (w *Workspace) attentionForScopeError(sessionID string, cause error) error {
	if cause == nil || sessionID == "" {
		return nil
	}
	problem := asError(cause)
	if problem.Code != "scope_violation" {
		return nil
	}
	w.runMu.Lock()
	defer w.runMu.Unlock()
	w.controlMu.Lock()
	session, err := w.running(sessionID)
	if err == nil && session.Control != "agent" {
		w.controlMu.Unlock()
		return nil
	}
	if err == nil {
		_, err = w.revokeLocked(session, "attention", nil, problem.Message)
	}
	w.controlMu.Unlock()
	if err != nil {
		return err
	}
	runs, err := w.store.ActiveRuns()
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r.SessionID != sessionID || r.Status != domain.RunRunning {
			continue
		}
		if _, _, err := w.updateRunLocked(r.ID, atEpoch(r.Epoch, domain.RunRunning), func(r *domain.Run) error {
			w.applyStopLocked(r, runStop{To: domain.RunWaitingHuman, Reason: "scope_violation", Cause: problem, Fence: true})
			return nil
		}, func(tx *store.Tx, r domain.Run) error {
			return tx.AddRunEvent(runEvent(r, string(domain.RunWaitingHuman), attentionMessage("scope_violation")))
		}); err != nil {
			return err
		}
		if worker := w.runWorkers[r.ID]; worker != nil {
			worker.cancel()
		}
	}
	return nil
}

func (w *Workspace) sessionPointer(id string) (*domain.Session, error) {
	s, e := w.session(id)
	if e != nil {
		return nil, e
	}
	return &s, nil
}
func (w *Workspace) updateSettings(input map[string]json.RawMessage) error {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	s, err := w.settings()
	_, changingLimit := input["maxSessions"]
	if err != nil || (!changingLimit && !validSessionLimit(s.MaxSessions)) {
		return settingsUnavailable()
	}
	// A settings snapshot includes this server-owned migration marker. An
	// unchanged echo is safe. Never let a patch set or reset the marker.
	if supplied, ok := input["sessionLimitVersion"]; ok {
		var version int
		if strict(supplied, &version) != nil || version < 1 || version != s.SessionLimitVersion {
			return fail("validation_error", "The saved session limit version has changed. Refresh Settings before saving.", 400)
		}
	}
	if raw, ok := input["expectedInputRules"]; ok {
		var expected []domain.InputRule
		if err := strict(raw, &expected); err != nil || expected == nil {
			return fail("validation_error", "Provide the website input rules used for this edit.", 400)
		}
		expected, err := domain.NormalizeInputRules(expected)
		if err != nil {
			return fail("validation_error", err.Error(), 400)
		}
		current, err := domain.NormalizeInputRules(s.InputRules)
		if err != nil {
			return fail("validation_error", err.Error(), 400)
		}
		if !slices.Equal(current, expected) {
			return fail("settings_conflict", "Website rules changed elsewhere; review and save again.", 409)
		}
	}
	if rawAll, hasAll := input["enableAllEnhancedDefaults"]; hasAll {
		var enabled bool
		if err := strict(rawAll, &enabled); err != nil {
			return fail("validation_error", "enableAllEnhancedDefaults must be a boolean.", 400)
		}
		if enabled {
			s.DefaultHardwareMode = domain.HardwareSameClass
			s.DefaultBehaviorMode = domain.BehaviorHuman
			s.DefaultMatchProxyTimezone = true
			s.DefaultMatchProxyLocale = true
		} else {
			s.DefaultHardwareMode = domain.HardwareNative
			s.DefaultBehaviorMode = domain.BehaviorStandard
			s.DefaultMatchProxyTimezone = false
			s.DefaultMatchProxyLocale = false
		}
	}
	var bridgeTokenChanged, bridgeTokenRemove bool
	var bridgeTokenSealed string
	for key, raw := range input {
		switch key {
		case "expectedInputRules", "enableAllEnhancedDefaults", "sessionLimitVersion":
			continue
		case "maxSessions":
			var n int
			if strict(raw, &n) != nil || !validSessionLimit(n) {
				return fail("validation_error", "maxSessions must be 0 (unlimited) or a positive integer.", 400)
			}
			s.MaxSessions = n
			s.SessionLimitVersion = 1
		case "downloadMaxBytes":
			var n int64
			if err := strict(raw, &n); err != nil || n < 1 || n > domain.DownloadMaxBytes {
				return fail("validation_error", "downloadMaxBytes must be 1 to 209715200.", 400)
			}
			s.DownloadMaxBytes = n
		case "defaultEngine":
			var e domain.EngineKind
			if json.Unmarshal(raw, &e) != nil || !e.Valid() {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.DefaultEngine = e
		case "defaultInteraction":
			var v domain.InteractionMode
			if json.Unmarshal(raw, &v) != nil || (v != "instant" && v != "natural") {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.DefaultInteraction = v
		case "defaultHardwareMode":
			var v domain.HardwareMode
			if err := strict(raw, &v); err != nil || (v != "" && v != domain.HardwareNative && v != domain.HardwareSameClass) {
				return fail("validation_error", "defaultHardwareMode must be native or same-class.", 400)
			}
			s.DefaultHardwareMode = v
		case "defaultBehaviorMode":
			var v domain.BehaviorMode
			if err := strict(raw, &v); err != nil || (v != "" && v != domain.BehaviorStandard && v != domain.BehaviorHuman) {
				return fail("validation_error", "defaultBehaviorMode must be standard or human.", 400)
			}
			s.DefaultBehaviorMode = v
		case "defaultMatchProxyTimezone":
			var v bool
			if err := strict(raw, &v); err != nil {
				return fail("validation_error", "defaultMatchProxyTimezone must be a boolean.", 400)
			}
			s.DefaultMatchProxyTimezone = v
		case "defaultMatchProxyLocale":
			var v bool
			if err := strict(raw, &v); err != nil {
				return fail("validation_error", "defaultMatchProxyLocale must be a boolean.", 400)
			}
			s.DefaultMatchProxyLocale = v
		case "inputRules":
			var rules []domain.InputRule
			if err := strict(raw, &rules); err != nil || rules == nil {
				return fail("validation_error", "Provide a list of website input rules.", 400)
			}
			var err error
			s.InputRules, err = domain.NormalizeInputRules(rules)
			if err != nil {
				return fail("validation_error", err.Error(), 400)
			}
		case "idleTimeoutMinutes":
			var n int
			if json.Unmarshal(raw, &n) != nil || n < 0 || n > 1440 {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.IdleTimeoutMinutes = n
		case "gpuBridge":
			if string(raw) == "null" {
				s.GPUBridge = nil
				bridgeTokenChanged = true
				bridgeTokenRemove = true
				bridgeTokenSealed = ""
				continue
			}
			var cfg domain.GPUBridgeInput
			if err := strict(raw, &cfg); err != nil {
				return fail("validation_error", "Invalid gpuBridge settings.", 400)
			}
			cleanURL, mode, fallback, err := domain.NormalizeAndValidateGPUBridge(cfg.URL, cfg.Mode, cfg.Fallback)
			if err != nil {
				return asError(err)
			}
			hasToken := s.GPUBridge != nil && s.GPUBridge.HasToken
			if bridgeTokenChanged {
				hasToken = !bridgeTokenRemove
			}
			if cfg.Token != nil {
				tok := strings.TrimSpace(*cfg.Token)
				bridgeTokenChanged = true
				if tok == "" {
					bridgeTokenRemove = true
					bridgeTokenSealed = ""
					hasToken = false
				} else {
					sealed, sErr := w.sealWithAD(tok, "gpu_bridge")
					if sErr != nil {
						return sErr
					}
					bridgeTokenRemove = false
					bridgeTokenSealed = sealed
					hasToken = true
				}
			}
			s.GPUBridge = &domain.GPUBridgeConfig{
				URL:            cleanURL,
				Mode:           mode,
				AllowList:      cfg.AllowList,
				DenyList:       cfg.DenyList,
				Fallback:       fallback,
				HasToken:       hasToken,
				ClientCertPath: cfg.ClientCertPath,
				ClientKeyPath:  cfg.ClientKeyPath,
				CAPath:         cfg.CAPath,
			}
		case "echoUrl":
			if string(raw) == "null" {
				s.EchoURL = ""
				continue
			}
			var v string
			if json.Unmarshal(raw, &v) != nil {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			v = strings.TrimSpace(v)
			if v == "" {
				s.EchoURL = ""
				continue
			}
			cleaned, urlErr := validateChangeIPURL(v)
			if urlErr != nil {
				return urlErr
			}
			s.EchoURL = cleaned
		case "echoIpField":
			if string(raw) == "null" {
				s.EchoIPField = ""
				continue
			}
			var v string
			if json.Unmarshal(raw, &v) != nil || len(strings.TrimSpace(v)) > 100 {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.EchoIPField = strings.TrimSpace(v)
		case "echoCountryField":
			if string(raw) == "null" {
				s.EchoCountryField = ""
				continue
			}
			var v string
			if json.Unmarshal(raw, &v) != nil || len(strings.TrimSpace(v)) > 100 {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			s.EchoCountryField = strings.TrimSpace(v)
		case "echoTimezoneField":
			if string(raw) == "null" {
				s.EchoTimezoneField = ""
				continue
			}
			var v string
			if json.Unmarshal(raw, &v) != nil || len(strings.TrimSpace(v)) > 100 {
				return fail("validation_error", "Workspace settings are invalid.", 400)
			}
			trimmed := strings.TrimSpace(v)
			if strings.Contains(trimmed, "=") {
				return fail("validation_error", "echoTimezoneField cannot contain '='.", 400)
			}
			s.EchoTimezoneField = trimmed
		case "retention":
			return fail("validation_error", "Use retention.update to configure workspace retention.", 400)
		default:
			return fail("validation_error", "Workspace settings are invalid.", 400)
		}
	}
	effIP := s.EchoIPField
	if effIP == "" {
		effIP = "ip"
	}
	effCountry := s.EchoCountryField
	if effCountry == "" {
		effCountry = "loc"
	}
	if s.EchoTimezoneField != "" && (s.EchoTimezoneField == effIP || s.EchoTimezoneField == effCountry) {
		return fail("validation_error", "echoTimezoneField must differ from echoIpField and echoCountryField.", 400)
	}
	if !bridgeTokenChanged {
		return w.store.Set("settings", "default", s, nil)
	}
	return w.store.Transaction(func(tx *store.Tx) error {
		if bridgeTokenRemove {
			if err := tx.Remove("gpu_bridge_token", "default"); err != nil {
				return err
			}
		} else if err := tx.Set("gpu_bridge_token", "default", map[string]string{"sealed": bridgeTokenSealed}, nil); err != nil {
			return err
		}
		return tx.Set("settings", "default", s, nil)
	})
}
