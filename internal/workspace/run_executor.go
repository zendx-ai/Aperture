package workspace

import (
	"aperture/internal/domain"
	"aperture/internal/store"
	"context"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"
)

type runner struct {
	archive    domain.RunCapture
	w          *Workspace
	r          domain.Run
	worker     *runWorker
	ctx        context.Context
	cancel     context.CancelFunc
	controller domain.Principal
	session    *domain.Session
	lease      *domain.Lease
	startURL   string
	step       int
	cleanup    bool
}

var runYield = &runStop{}

func (w *Workspace) executeRun(ctx context.Context, r domain.Run, worker *runWorker) {
	rn, out := w.claimRun(ctx, r, worker)
	if rn == nil {
		return
	}
	defer rn.cancel()
	if out == nil {
		out = rn.attachSession()
	}
	if rn.cleanup {
		defer w.cleanupFinishedRunSession(r.ID, rn.session.ID, rn.lease)
		defer func() {
			if rn.archive != nil {
				rn.archive.Close()
			}
		}()
	}
	if out == nil {
		out = rn.openSource()
	}
	for out == nil {
		out = rn.collectPage()
	}
	if out != runYield {
		if out.To == domain.RunCompleted && archivePending(rn.r) {
			rn.finishWithArchive(*out)
			return
		}
		_ = w.finishRun(r.ID, r.Epoch, *out)
	}
}

func (w *Workspace) claimRun(ctx context.Context, initial domain.Run, worker *runWorker) (*runner, *runStop) {
	rn := &runner{w: w, r: initial, worker: worker, ctx: ctx, cancel: func() {}, controller: runController(initial.ID)}
	remaining := time.Duration(initial.Config.Limits.ActiveSeconds)*time.Second - time.Duration(initial.Clocks.ActiveMS)*time.Millisecond
	if remaining <= 0 {
		return rn, &runStop{To: domain.RunCompleted, Reason: "active_limit"}
	}
	activeCtx, cancel := context.WithTimeout(ctx, remaining)
	runCtx, authCancel := context.WithDeadline(activeCtx, mustTime(initial.Clocks.AuthorizationExpiresAt))
	rn.ctx, rn.cancel = runCtx, func() { authCancel(); cancel() }
	w.runMu.Lock()
	r, updated, err := w.updateRunLocked(initial.ID, atEpoch(initial.Epoch, domain.RunQueued), func(r *domain.Run) error {
		r.Status = domain.RunRunning
		r.Progress.Stage = "starting"
		if r.StartedAt == "" {
			r.StartedAt = now()
		}
		r.Clocks.ActiveStartedAt = now()
		return nil
	}, func(tx *store.Tx, r domain.Run) error {
		return tx.AddRunEvent(runEvent(r, "started", "Starting the saved recipe."))
	})
	if updated {
		worker.activeStart = time.Now()
		worker.activeBase = r.Clocks.ActiveMS
	}
	w.runMu.Unlock()
	if err != nil || !updated {
		rn.cancel()
		return nil, nil
	}
	rn.r = r
	return rn, nil
}

func (rn *runner) stepContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(rn.ctx, time.Duration(rn.r.Config.Limits.StepSeconds)*time.Second)
}

func (rn *runner) act(a domain.BrowserAction) error {
	return rn.actWithCheck(a, nil)
}

func (rn *runner) actWithCheck(a domain.BrowserAction, check domain.ClickCheck) error {
	rn.step++
	stepCtx, stop := rn.stepContext()
	defer stop()
	if e := rn.w.runFence(rn.r.ID, rn.r.Epoch); e != nil {
		return e
	}
	if check != nil {
		stepCtx = domain.WithClickCheck(stepCtx, check)
	}
	_, e := rn.w.executeData(stepCtx, domain.Command{Type: "session.act", SessionID: rn.session.ID, Lease: rn.lease, Action: &a, RequestID: fmt.Sprintf("run:%s:%d:%d", rn.r.ID, rn.r.Epoch, rn.step)}, rn.controller)
	return e
}

func (rn *runner) fail(cause error) *runStop {
	reason := asError(cause).Code
	if rn.ctx.Err() != nil {
		if rn.w.callContext.Err() != nil {
			return &runStop{To: domain.RunPaused, Reason: "workspace_stopped"}
		}
		reason = "active_limit"
		if !time.Now().Before(mustTime(rn.r.Clocks.AuthorizationExpiresAt)) {
			reason = "authority_expired"
		}
		status := domain.RunCompleted
		if reason == "authority_expired" {
			status = domain.RunFailed
		}
		return &runStop{To: status, Reason: reason, Cause: cause}
	}
	return &runStop{To: domain.RunWaitingHuman, Reason: reason, Cause: cause}
}

func (rn *runner) attachSession() *runStop {
	var e error
	// Resume reuses only this Run's prior Session after explicit human release.
	if rn.r.SessionID != "" {
		s, se := rn.w.session(rn.r.SessionID)
		if se == nil && reusableRunSession(s, rn.r) {
			rn.lease, e = rn.w.acquire(s.ID, rn.controller.ID, rn.controller, rn.r.Config.InputMode)
			if e == nil {
				rn.session = &s
			}
		}
	}
	if rn.session == nil {
		digestVer := rn.r.DigestVersion
		if digestVer == 0 {
			digestVer = 1
		}
		opts := sessionStartOptions{DigestVersion: digestVer}
		if archivePending(rn.r) && rn.r.Epoch == 1 && len(rn.r.SessionHistory) == 0 {
			opts.Capture = rn.r.Config.Capture
		}
		var data domain.CommandData
		data, e = rn.w.startScoped(rn.ctx, rn.r.Config.ProfileID, rn.controller, domain.DisplayWindow, rn.r.Config.InputMode, rn.r.Config.AllowedOrigins, rn.r.ProfileDigest, opts)
		rn.session, rn.lease = data.Session, data.Lease
		if e != nil && rn.session != nil {
			rn.w.runMu.Lock()
			_, _, _ = rn.w.updateRunLocked(rn.r.ID, atEpoch(rn.r.Epoch), func(r *domain.Run) error {
				r.SessionID = rn.session.ID
				r.SessionHistory = append(r.SessionHistory, rn.session.ID)
				if actual, err := rn.w.session(rn.session.ID); err == nil {
					r.CleanupPending = actual.CleanupPending
				}
				return nil
			}, nil)
			rn.w.runMu.Unlock()
		}
	}
	if e != nil {
		if code := asError(e).Code; code == "profile_busy" || code == "capacity_exceeded" {
			rn.w.runMu.Lock()
			_, _, _ = rn.w.updateRunLocked(rn.r.ID, atEpoch(rn.r.Epoch, domain.RunRunning), func(r *domain.Run) error {
				rn.w.applyStopLocked(r, runStop{To: domain.RunQueued, Stage: "waiting-for-profile"})
				return nil
			}, nil)
			rn.w.runMu.Unlock()
			return runYield
		}
		return &runStop{To: domain.RunWaitingHuman, Reason: asError(e).Code, Cause: e}
	}
	effLocale := rn.session.EffectiveLocale
	effTZ := rn.session.EffectiveTimezone
	if rn.r.Identity.IdentityPinned && ((effLocale != "" && rn.r.Identity.Locale != "" && effLocale != rn.r.Identity.Locale) || (effTZ != "" && rn.r.Identity.Timezone != "" && effTZ != rn.r.Identity.Timezone)) {
		prevSessionID := rn.r.SessionID
		rn.w.runMu.Lock()
		_, _, firstErr := rn.w.updateRunLocked(rn.r.ID, func(current domain.Run) bool {
			return current.Epoch == rn.r.Epoch || !slices.Contains(current.SessionHistory, rn.session.ID)
		}, func(r *domain.Run) error {
			if !slices.Contains(r.SessionHistory, rn.session.ID) {
				r.SessionHistory = append(r.SessionHistory, rn.session.ID)
			}
			if r.Epoch == rn.r.Epoch || r.SessionID == "" || r.SessionID == prevSessionID || r.SessionID == rn.session.ID {
				r.SessionID = rn.session.ID
				r.CleanupPending = true
			}
			return nil
		}, nil)
		rn.w.runMu.Unlock()
		if firstErr != nil {
			log.Print("failed to persist mismatch session association before stop")
		}
		_, stopErr := rn.w.stopAuthorized(context.Background(), rn.session.ID, &rn.controller, rn.lease, nil)
		cleanupPending := stopErr != nil
		epochChanged := false
		rn.w.runMu.Lock()
		_, _, secondErr := rn.w.updateRunLocked(rn.r.ID, func(current domain.Run) bool {
			if current.Epoch != rn.r.Epoch {
				epochChanged = true
			}
			return current.SessionID == rn.session.ID || current.Epoch == rn.r.Epoch || current.SessionID == "" || current.SessionID == prevSessionID
		}, func(r *domain.Run) error {
			if !slices.Contains(r.SessionHistory, rn.session.ID) {
				r.SessionHistory = append(r.SessionHistory, rn.session.ID)
			}
			if r.SessionID == "" || r.SessionID == prevSessionID || r.Epoch == rn.r.Epoch {
				r.SessionID = rn.session.ID
			}
			r.CleanupPending = cleanupPending
			return nil
		}, nil)
		rn.w.runMu.Unlock()
		if secondErr != nil {
			log.Print("failed to persist mismatch session cleanup status")
		}
		if epochChanged {
			return runYield
		}
		return &runStop{To: domain.RunWaitingHuman, Reason: "proxy_region_changed", Cause: fail("proxy_region_changed", "The matched proxy locale or timezone changed since this Run first launched. Review before resuming.", 409)}
	}
	rn.cleanup = true
	rn.r.SessionID = rn.session.ID
	rn.r.SessionHistory = append(rn.r.SessionHistory, rn.session.ID)
	rn.r.Identity.EngineVersion = rn.session.EngineVersion
	rn.r.Identity.EngineFamily = rn.session.EngineFamily
	rn.r.Identity.Qualification = rn.session.Qualification
	rn.r.Identity.KeychainMode = rn.session.KeychainMode
	if effLocale != "" {
		rn.r.Identity.Locale = effLocale
	}
	if effTZ != "" {
		rn.r.Identity.Timezone = effTZ
	}
	rn.r.Identity.IdentityPinned = true
	rn.w.runMu.Lock()
	_, updated, e := rn.w.updateRunLocked(rn.r.ID, atEpoch(rn.r.Epoch, domain.RunRunning), func(r *domain.Run) error {
		r.SessionID = rn.r.SessionID
		r.SessionHistory = rn.r.SessionHistory
		r.Identity = rn.r.Identity
		r.CleanupPending = false
		return nil
	}, nil)
	if !updated && e == nil {
		e = fail("run_state_conflict", "Run control changed before browser startup completed.", 409)
	}
	rn.w.runMu.Unlock()
	if e != nil {
		_, _ = rn.w.stopAuthorized(context.Background(), rn.session.ID, &rn.controller, rn.lease, nil)
		return runYield
	}
	if e = rn.w.runtime.SetRunScope(rn.ctx, rn.session.ID, rn.r.Config.AllowedOrigins); e != nil {
		return &runStop{To: domain.RunWaitingHuman, Reason: asError(e).Code, Cause: e}
	}

	return nil
}

func (rn *runner) openSource() *runStop {
	var e error
	rn.startURL = rn.r.Config.Source.URL
	u, _ := url.Parse(rn.startURL)
	q := u.Query()
	for key, param := range rn.r.Config.Source.QueryBindings {
		q.Set(key, rn.r.Config.Parameters[param])
	}
	u.RawQuery = q.Encode()
	rn.startURL = u.String()
	if rn.r.Cursor != nil && rn.r.Config.Collection.Next.Kind == "next-link" && rn.r.Cursor.NextURL != "" {
		rn.startURL = rn.r.Cursor.NextURL
	}
	if rn.r.Cursor != nil && statefulPagination(rn.r.Config.Collection.Next) {
		rn.w.runMu.Lock()
		_, _, _ = rn.w.updateRunLocked(rn.r.ID, atEpoch(rn.r.Epoch), func(r *domain.Run) error {
			r.Result.Issues = appendUnique(r.Result.Issues, "stateful_pagination_restarted")
			r.Cursor.RestartRequired = false
			r.Cursor.PageDigests = []string{}
			r.Cursor.Visited = []string{}
			return nil
		}, func(tx *store.Tx, r domain.Run) error {
			return tx.AddRunEvent(runEvent(r, "restart-traversal", "Stateful pagination restarts from the configured source and deduplicates saved records."))
		})
		rn.w.runMu.Unlock()
	}
	if !containsOrigin(rn.r.Config.AllowedOrigins, rn.startURL) {
		return &runStop{To: domain.RunWaitingHuman, Reason: "destination_blocked"}
	}
	if e = rn.act(domain.BrowserAction{Type: "navigate", URL: rn.startURL}); e != nil {
		return rn.fail(e)
	}
	// Source identity is mandatory even when a recipe has no optional DOM
	// readiness or authentication condition. A same-origin login redirect must
	// never receive saved filter values merely because its selectors match.
	sourceCtx, sourceDone := rn.stepContext()
	observed, sourceErr := rn.w.runtime.PageInfo(sourceCtx, rn.session.ID, "")
	sourceDone()
	if sourceErr != nil {
		return rn.fail(sourceErr)
	}
	if !expectedSourceAt(rn.r.Config, observed.URL, rn.startURL) {
		return &runStop{To: domain.RunWaitingHuman, Reason: "source_mismatch"}
	}
	// Readiness and login are pre-input conditions. This bounded snapshot is
	// deliberately unsaved: filters have not been applied yet.
	if rn.r.Config.Source.Ready != nil || rn.r.Config.Source.AuthAttention != nil {
		readyCtx, end := rn.stepContext()
		preflight, err := rn.w.captureAuthorized(readyCtx, rn.session.ID, rn.lease, rn.controller, domain.PageCaptureInput{Collection: rn.r.Config.Collection, Ready: rn.r.Config.Source.Ready, AuthAttention: rn.r.Config.Source.AuthAttention, AllowedOrigins: rn.r.Config.AllowedOrigins, Limit: 1})
		end()
		if err != nil {
			return rn.fail(err)
		}
		if !expectedSourceAt(rn.r.Config, preflight.URL, rn.startURL) {
			return &runStop{To: domain.RunWaitingHuman, Reason: "source_mismatch"}
		}
	}
	for _, binding := range rn.r.Config.Source.Bindings {
		stepCtx, stop := rn.stepContext()
		_, e = rn.w.bindValue(stepCtx, rn.session.ID, rn.lease, rn.controller, binding, rn.r.Config.Parameters, "")
		stop()
		if e != nil {
			return rn.fail(e)
		}
	}
	if len(rn.r.Config.Source.Bindings) > 0 {
		stepCtx, stop := rn.stepContext()
		e = rn.w.verifyBindings(stepCtx, rn.session.ID, rn.lease, rn.controller, rn.r.Config.Source.Bindings, rn.r.Config.Parameters, observed.ID, observed.Revision)
		stop()
		if e != nil {
			return rn.fail(e)
		}
	}
	if f := rn.r.Config.Source.ApplyFilter; f != nil {
		var check domain.ClickCheck
		if bindings := rn.r.Config.Source.Bindings; len(bindings) > 0 {
			check = func(input context.Context, pageID string) error {
				if pageID != observed.ID {
					return fail("source_mismatch", "The active page changed before Apply.", 409)
				}
				return rn.w.checkBindingSet(input, rn.session.ID, rn.session.ProfileID, bindings, rn.r.Config.Parameters, pageID, observed.Revision)
			}
		}
		apply := domain.BrowserAction{Type: "click", Selector: f.Selector, Frames: f.Frames, Shadow: f.Shadow}
		if e = rn.actWithCheck(apply, check); e != nil {
			return rn.fail(e)
		}
	}

	return nil
}

func (rn *runner) collectPage() *runStop {
	var current domain.Run
	var e error
	if e = rn.w.runFence(rn.r.ID, rn.r.Epoch); e != nil {
		return runYield
	}
	rn.w.runMu.Lock()
	current, e = rn.w.getRun(rn.r.ID)
	rn.w.runMu.Unlock()
	if e != nil {
		return runYield
	}
	rn.r = current
	if reason := collectionLimit(rn.r); reason != "" {
		return &runStop{To: domain.RunCompleted, Reason: reason}
	}
	stepCtx, stop := rn.stepContext()
	ready := rn.r.Config.Source.Ready
	if rn.r.Progress.Pages > 0 && rn.r.Config.Collection.Next.Ready != nil {
		ready = rn.r.Config.Collection.Next.Ready
	} else if rn.r.Config.Source.ApplyFilter != nil && rn.r.Config.Source.ApplyFilter.Ready != nil {
		ready = rn.r.Config.Source.ApplyFilter.Ready
	}
	// Capture a bounded page before deduplicating. In a load-more view the
	// existing rows remain at the front of the DOM; slicing to the remaining
	// unique budget would discard fitting new rows behind those duplicates.
	captureLimit := 500
	if rn.r.Config.Collection.Next.Kind == "load-more" {
		captureLimit = domain.MaximumRunLimits().MaxRecords
	}
	input := domain.PageCaptureInput{Collection: rn.r.Config.Collection, Ready: ready, AuthAttention: rn.r.Config.Source.AuthAttention, AllowedOrigins: rn.r.Config.AllowedOrigins, Limit: captureLimit}
	capture, e := rn.w.captureAuthorized(stepCtx, rn.session.ID, rn.lease, rn.controller, input)
	stop()
	if e != nil {
		return rn.fail(e)
	}
	if !expectedSourceAt(rn.r.Config, capture.URL, rn.startURL) {
		return &runStop{To: domain.RunWaitingHuman, Reason: "source_mismatch"}
	}

	details, detailFailed, e := rn.enrichDetails(&capture)
	if e != nil {
		return rn.fail(e)
	}
	captureDigest := pageContentDigest(capture)

	rn.w.runMu.Lock()
	rn.r, e = rn.w.getRun(rn.r.ID)
	if e == nil && (rn.r.Epoch != rn.worker.epoch || rn.r.Status != "running") {
		e = fail("run_state_conflict", "Run control changed.", 409)
	}
	rn.w.authorityScheduling.atCommit()
	// Run epoch and Session authority fence one durable page transition.
	// Keep runMu -> controlMu order; takeover releases controlMu before
	// waiting for runMu. No browser calls or drains occur here.
	rn.w.controlMu.Lock()
	if e == nil {
		_, e = rn.w.grantLocked(rn.session.ID, rn.controller, rn.lease)
	}
	if e == nil {
		rn.w.authorityScheduling.atValidated()
	}
	if e == nil && rn.r.Cursor != nil && slices.Contains(rn.r.Cursor.PageDigests, captureDigest) {
		e = fail("pagination_loop", "The page produced no new pagination state.", 409)
	}
	var outcome *runStop
	if e == nil {
		rn.w.chargeActiveLocked(&rn.r)
		rn.r.Progress.Details += details
		rn.r.Progress.FailedDetails += detailFailed
		outcome, e = rn.w.commitRunPageLocked(&rn.r, capture, captureDigest)
	}
	rn.w.controlMu.Unlock()
	rn.w.runMu.Unlock()
	if e != nil {
		// A newer Run epoch owns the transition. A lost Session lease at the
		// same epoch must still stop the Run, or it stays running without a worker.
		if asError(e).Code == "run_state_conflict" {
			return runYield
		}
		return rn.fail(e)
	}
	if outcome != nil {
		return outcome
	}
	next := rn.r.Config.Collection.Next
	if next.Kind == "next-link" {
		if !containsOrigin(rn.r.Config.AllowedOrigins, capture.NextURL) {
			return &runStop{To: domain.RunWaitingHuman, Reason: "destination_blocked"}
		}
		if slices.Contains(rn.r.Cursor.Visited, capture.NextURL) {
			return &runStop{To: domain.RunWaitingHuman, Reason: "pagination_loop"}
		}
		rn.startURL = capture.NextURL
		e = rn.act(domain.BrowserAction{Type: "navigate", URL: capture.NextURL})
	} else {
		e = rn.act(domain.BrowserAction{Type: "click", Selector: next.Selector, Frames: next.Frames, Shadow: next.Shadow})
	}
	if e != nil {
		return rn.fail(e)
	}
	return nil
}

func collectionPageOutcome(r domain.Run, page domain.PageCapture, reason string) *runStop {
	switch {
	case reason != "":
		return &runStop{To: domain.RunCompleted, Reason: reason}
	case !page.SchemaMatched:
		return &runStop{To: domain.RunWaitingHuman, Reason: "schema_mismatch"}
	case len(page.Records) == 0 && !page.EmptyVerified:
		return &runStop{To: domain.RunWaitingHuman, Reason: "unverified_empty"}
	case r.Config.Collection.Next.Kind == "none":
		reason = "single_page"
	case !page.NextAvailable:
		reason = "source_exhausted"
	default:
		reason = collectionLimit(r)
		if reason == "" {
			return nil
		}
	}
	return &runStop{To: domain.RunCompleted, Reason: reason}
}

func collectionLimit(r domain.Run) string {
	if r.Config.Limits.MaxPages > 0 && r.Progress.Pages >= r.Config.Limits.MaxPages {
		return "page_limit"
	}
	if r.Config.Limits.MaxRecords > 0 && r.Progress.Records >= r.Config.Limits.MaxRecords {
		return "record_limit"
	}
	return ""
}

func (rn *runner) enrichDetails(capture *domain.PageCapture) (int, int, error) {
	detailFailed, details := 0, 0
	if spec := rn.r.Config.Collection.Detail; spec != nil {
		// Cumulative views and restarted traversal repeat list rows. Reuse
		// pinned detail evidence only for the same stable list observation
		// and destination, retaining its original field provenance.
		saved, readErr := rn.w.store.AllRunRecords(rn.r.ID)
		if readErr != nil {
			return 0, 0, readErr
		}
		pinned := map[string]domain.CapturedRecord{}
		for _, old := range saved {
			if signature := reusableDetailSignature(old, rn.r.Config.Collection); signature != "" {
				pinned[signature] = old
			}
		}
		for i := range capture.Records {
			row := &capture.Records[i]
			if old, ok := pinned[listObservationSignature(*row, rn.r.Config.Collection)]; ok {
				for _, field := range spec.Fields {
					row.Fields[field.Name] = old.Fields[field.Name]
				}
				continue
			}
			if row.DetailURL == "" || rn.r.Progress.Details+details >= rn.r.Config.Limits.MaxDetails {
				reason := "detail_limit"
				if row.DetailURL == "" {
					reason = "detail_destination_missing"
				}
				markDetailUnavailable(row, spec, reason)
				continue
			}
			if !containsOrigin(rn.r.Config.AllowedOrigins, row.DetailURL) {
				markDetailUnavailable(row, spec, "detail_destination_blocked")
				capture.Issues = appendUnique(capture.Issues, "detail_destination_blocked")
				continue
			}
			details++
			detail, err := func() (domain.PageCapture, error) {
				if err := rn.act(domain.BrowserAction{Type: "newPage", URL: row.DetailURL}); err != nil {
					return domain.PageCapture{}, err
				}
				observation, err := rn.w.runtime.PageInfo(rn.ctx, rn.session.ID, "")
				if err != nil {
					return domain.PageCapture{}, err
				}
				defer func() {
					_ = rn.act(domain.BrowserAction{Type: "closePage", PageID: observation.ID})
					_ = rn.act(domain.BrowserAction{Type: "switchPage", PageID: capture.PageID})
				}()
				detailCtx, end := rn.stepContext()
				defer end()
				page, readErr := rn.w.captureAuthorized(detailCtx, rn.session.ID, rn.lease, rn.controller, domain.PageCaptureInput{Collection: domain.CollectionSpec{Rows: "body", Fields: spec.Fields, Next: domain.PaginationSpec{Kind: "none"}}, Ready: spec.Ready, AuthAttention: rn.r.Config.Source.AuthAttention, AllowedOrigins: rn.r.Config.AllowedOrigins, Limit: 1, Detail: true})
				if readErr == nil && page.PageID == observation.ID && page.SchemaMatched {
					rn.retainDetailPage(detailCtx, page.PageID)
				}
				return page, readErr
			}()
			if err != nil || len(detail.Records) != 1 || !detail.SchemaMatched {
				markDetailUnavailable(row, spec, "detail_read_failed")
				detailFailed++
				continue
			}
			for _, field := range spec.Fields {
				value, ok := detail.Records[0].Fields[field.Name]
				if !ok {
					value = domain.CapturedField{MissingReason: "detail_read_failed"}
				}
				value.Source = field.Source
				value.SourceURL = domain.PublicURL(detail.URL)
				value.CapturedAt = detail.CapturedAt
				row.Fields[field.Name] = value
			}
		}
	}

	return details, detailFailed, nil
}
func (w *Workspace) captureAuthorized(ctx context.Context, sid string, lease *domain.Lease, p domain.Principal, input domain.PageCaptureInput) (domain.PageCapture, error) {
	var empty domain.PageCapture
	generation, e := w.grant(sid, p, lease)
	if e != nil {
		return empty, e
	}
	m := w.lock(sid)
	m.Lock()
	defer m.Unlock()
	call, cancel, e := w.beginInput(ctx, sid, p, generation, lease)
	if e != nil {
		return empty, e
	}
	defer cancel()
	out, e := w.runtime.CapturePage(call, sid, input)
	if e == nil {
		e = call.Err()
	}
	if e == nil {
		e = w.checkGeneration(sid, p, generation, lease)
	}
	return out, e
}

func containsOrigin(origins []string, raw string) bool {
	o, e := origin(raw)
	if e != nil {
		return false
	}
	return slices.Contains(origins, o)
}

func expectedSource(config domain.TaskConfig, raw string) bool {
	return expectedSourceAt(config, raw, config.Source.URL)
}

func expectedSourceAt(config domain.TaskConfig, raw, expected string) bool {
	if !containsOrigin(config.AllowedOrigins, raw) {
		return false
	}
	actual, e := url.Parse(raw)
	if e != nil {
		return false
	}
	if prefix := config.Source.ExpectedPathPrefix; prefix != "" {
		return strings.HasPrefix(actual.EscapedPath(), prefix)
	}
	want, e := url.Parse(expected)
	if e != nil {
		return false
	}
	return strings.TrimRight(actual.EscapedPath(), "/") == strings.TrimRight(want.EscapedPath(), "/")
}

func baseProfileExecutionIdentity(p domain.Profile, proxy *domain.Proxy) domain.ProfileExecutionIdentity {
	ident := domain.ProfileExecutionIdentity{
		PageLoading:        p.PageLoading,
		Engine:             p.Engine,
		Locale:             p.Locale,
		Timezone:           p.Timezone,
		Viewport:           p.Viewport,
		Seed:               p.Seed,
		Geolocation:        p.Geolocation,
		StrictProxy:        p.StrictProxy,
		ExpectedProxyIP:    p.ExpectedProxyIP,
		MatchProxyTimezone: p.MatchProxyTimezone,
		MatchProxyLocale:   p.MatchProxyLocale,
	}
	if hw := p.EffectiveHardwareMode(); hw != domain.HardwareNative {
		ident.HardwareMode = hw
	}
	if bh := p.EffectiveBehaviorMode(); bh != domain.BehaviorStandard {
		ident.BehaviorMode = bh
	}
	if p.ProxyID != nil && *p.ProxyID != "" && proxy != nil {
		ident.ProxyID = proxy.ID
		ident.ProxyRevision = proxy.Revision
	}
	return ident
}

func (w *Workspace) profileExecutionDigestVersion(p domain.Profile, version int) (string, error) {
	if p.ProxyID == nil || *p.ProxyID == "" {
		return w.profileExecutionDigestWithSnapshot(p, version, nil, nil)
	}
	proxy, ps, err := w.readProxySecret(*p.ProxyID)
	if err != nil {
		return "", err
	}
	return w.profileExecutionDigestWithSnapshot(p, version, &proxy, &ps)
}

func (w *Workspace) profileExecutionDigestWithSnapshot(p domain.Profile, version int, proxy *domain.Proxy, secret *domain.ProxySecret) (string, error) {
	switch {
	case version == 0 || version == 1:
		if !p.PageLoading.Normal() || p.EffectiveHardwareMode() != domain.HardwareNative || p.EffectiveBehaviorMode() != domain.BehaviorStandard || p.MatchProxyTimezone || p.MatchProxyLocale || p.ExpectedProxyIP != "" {
			return "", fail("profile_changed", "Profile identity or connection changed after this Run was queued. Repeat with the reviewed profile.", 409)
		}
		var legacyProxy *domain.ProxyConfig
		if p.ProxyID != nil && *p.ProxyID != "" {
			if proxy == nil || secret == nil || !proxy.Legacy || proxy.Revision != 1 || secret.Server == "" {
				return "", fail("profile_changed", "Profile identity or connection changed after this Run was queued. Repeat with the reviewed profile.", 409)
			}
			expectedLegacyID := "proxy-legacy-" + p.ID
			if proxy.ID != expectedLegacyID && !(len(expectedLegacyID) > 120 && strings.HasPrefix(proxy.ID, "p5-")) {
				return "", fail("profile_changed", "Profile identity or connection changed after this Run was queued. Repeat with the reviewed profile.", 409)
			}
			legacyProxy = &domain.ProxyConfig{
				Server:   secret.Server,
				Username: secret.Username,
				Password: secret.Password,
			}
		}
		return w.hmacHex(canonicalJSON(map[string]any{
			"engine":   p.Engine,
			"locale":   p.Locale,
			"timezone": p.Timezone,
			"viewport": p.Viewport,
			"seed":     p.Seed,
			"proxy":    legacyProxy,
		})), nil
	case version == 2:
		return w.hmacHex(canonicalJSON(baseProfileExecutionIdentity(p, proxy))), nil
	case version == 3:
		ident := baseProfileExecutionIdentity(p, proxy)
		ident.Persona = p.Persona
		ident.DeviceID = p.DeviceID
		ident.ExtensionPins = p.ExtensionPins
		return w.hmacHex(canonicalJSON(ident)), nil
	default:
		return "", fail("profile_changed", "Run digest version is unsupported. Repeat the Run with the reviewed profile.", 409)
	}
}

func statefulPagination(spec domain.PaginationSpec) bool {
	return spec.Kind == "next-button" || spec.Kind == "load-more"
}
