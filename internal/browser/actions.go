package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aperture/internal/domain"
	"aperture/internal/uploads"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

var uuidPattern = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func (p *pageState) target(ctx context.Context, a domain.BrowserAction) (*targetGuard, error) {
	revision := p.rev()
	if a.Revision != nil && *a.Revision != revision {
		return nil, failure("stale_observation", "The page document changed. Observe again.")
	}
	node, err := p.resolve(ctx, domain.Locator{Ref: a.Ref, Selector: a.Selector, Frames: a.Frames, Shadow: a.Shadow})
	if err != nil {
		return nil, err
	}
	if revision != p.rev() {
		_ = node.element.Release()
		return nil, failure("stale_observation", "The page changed while resolving the target. Observe again.")
	}
	guard := newTargetGuard(p, node, revision)
	guard.requireStableFrame = a.Type == "click"
	return guard, nil
}

func (r *Runtime) Act(ctx context.Context, id string, a domain.BrowserAction, policies ...domain.InputPolicy) error {
	_, err := r.ActBatch(ctx, id, []domain.BrowserAction{a}, policies...)
	return err
}

// ActBatch executes actions sequentially under a single lease/scope check, stopping on the first failure.
func (r *Runtime) ActBatch(ctx context.Context, id string, actions []domain.BrowserAction, policies ...domain.InputPolicy) (completed int, err error) {
	s, e := r.get(id)
	if e != nil {
		return 0, &dispatchError{error: e, dispatched: false}
	}
	if s.controllerKind() == "attention" && !domain.IsHumanInput(ctx) {
		return 0, &dispatchError{error: failure("control_busy", "Review session attention before issuing input."), dispatched: false}
	}
	if e = s.checkDialog(); e != nil {
		return 0, &dispatchError{error: e, dispatched: false}
	}
	if !domain.IsHumanInput(ctx) {
		if e = s.verifyScope(ctx); e != nil {
			return 0, &dispatchError{error: e, dispatched: false}
		}
	}
	dispatched := false
	for _, a := range actions {
		stepErr, stepDispatched := r.actChecked(ctx, s, a, dispatched, policies...)
		dispatched = dispatched || stepDispatched
		if stepErr != nil {
			return completed, stepErr
		}
		completed++
	}
	return completed, nil
}

func (r *Runtime) actChecked(ctx context.Context, s *running, a domain.BrowserAction, priorDispatched bool, policies ...domain.InputPolicy) (err error, dispatched bool) {
	dispatch := &dispatchState{}
	ctx = context.WithValue(ctx, dispatchContextKey{}, dispatch)
	if _, guarded := domain.ExpectedTargetFromContext(ctx); guarded {
		ctx = context.WithValue(ctx, expectedDispatchKey{}, s)
	}
	defer func() {
		dispatched = dispatch.attempted
		if err != nil {
			err = &dispatchError{error: err, dispatched: dispatch.attempted || priorDispatched}
		}
	}()
	if e := s.checkDialog(); e != nil {
		return e, false
	}
	defer func() {
		if !domain.IsHumanInput(ctx) && (err == nil || dispatch.attempted) {
			checking, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			scopeErr := s.verifyScope(checking)
			if err == nil {
				err = scopeErr
			} else if scopeErr != nil {
				var coded interface{ CodeValue() string }
				if errors.As(scopeErr, &coded) && strings.EqualFold(coded.CodeValue(), "scope_violation") {
					// Cancellation in the input cause must not hide the scope violation.
					err = fmt.Errorf("%w (input failure: %v)", scopeErr, err)
				}
			}
		}
	}()
	if e := checkContext(ctx); e != nil {
		return e, false
	}
	s.mu.Lock()
	s.metrics.Actions++
	s.mu.Unlock()
	defer func() {
		if ctx.Err() != nil && dispatch.attempted && dispatch.stopPage != nil {
			_ = (proto.PageStopLoading{}).Call(dispatch.stopPage.page)
		}
	}()
	err = r.actOne(ctx, s, a, dispatch, policies...)
	return err, dispatch.attempted
}

func (r *Runtime) actOne(ctx context.Context, s *running, a domain.BrowserAction, dispatch *dispatchState, policies ...domain.InputPolicy) (err error) {
	var e error
	if a.Type == "newPage" {
		if err := markDispatch(ctx); err != nil {
			return err
		}
		state, err := s.openPage(ctx)
		if err != nil {
			return wrapAction(err, s.input.Proxy)
		}
		s.mu.Lock()
		s.active = state.id
		s.mu.Unlock()
		if a.URL != "" {
			dispatch.stopPage = state
			return r.navigate(ctx, s, state, a.URL, a.WaitUntil)
		}
		return nil
	}
	if a.Type == "switchPage" || a.Type == "closePage" {
		state, err := s.current(a.PageID)
		if err != nil {
			return err
		}
		if a.Type == "closePage" {
			s.mu.Lock()
			wasActive := s.active == state.id
			s.mu.Unlock()
			if err := markDispatch(ctx); err != nil {
				return err
			}
			if err = state.page.Context(ctx).Close(); err != nil {
				return wrapAction(err, s.input.Proxy)
			}
			s.mu.Lock()
			s.dropPageLocked(state.id)
			s.mu.Unlock()
			// Chromium can select a different tab from Aperture's fallback.
			if wasActive && s.shouldActivateTab() {
				if err := s.syncPages(ctx); err != nil {
					return wrapAction(err, s.input.Proxy)
				}
				s.mu.Lock()
				replacement := s.pages[s.active]
				s.mu.Unlock()
				if replacement != nil {
					if err := (proto.TargetActivateTarget{TargetID: replacement.page.TargetID}).Call(s.browser.Context(ctx)); err != nil {
						return wrapAction(err, s.input.Proxy)
					}
				}
			}
		} else {
			if _, guarded := domain.ExpectedTargetFromContext(ctx); guarded {
				if err := markDispatch(ctx); err != nil {
					return err
				}
			}
			s.mu.Lock()
			s.active = state.id
			s.mu.Unlock()
			if s.input.Display != domain.DisplayBackground {
				_, err = state.page.Context(ctx).Activate()
				if err != nil {
					return wrapAction(err, s.input.Proxy)
				}
			}
			if err := markDispatch(ctx); err != nil {
				return err
			}
			s.correctGeometry(ctx, state.page)
		}
		return nil
	}
	p, e := s.current(expectedPageID(ctx))
	if e != nil {
		return e
	}
	dispatch.stopPage = p
	p.attachLocator(s)
	page := p.page.Context(ctx)
	switch a.Type {
	case "wait":
		return waitCondition(ctx, s, p, a)
	case "dialog":
		if err := markDispatch(ctx); err != nil {
			return err
		}
		s.mu.Lock()
		s.dialogPolicy = a.Policy
		s.mu.Unlock()
		return nil
	case "select":
		guard, err := p.target(ctx, a)
		if err != nil {
			return err
		}
		defer guard.node.element.Release()
		if err := dispatch.verifyReview(ctx, guard, a); err != nil {
			return err
		}
		return wrapAction(selectOptions(ctx, guard, a), s.input.Proxy)
	case "navigate":
		return r.navigate(ctx, s, p, a.URL, a.WaitUntil)
	case "back":
		e = r.navigateHistory(ctx, s, p, -1)
	case "forward":
		e = r.navigateHistory(ctx, s, p, 1)
	case "reload":
		e = r.reloadPage(ctx, s, p)
	case "upload":
		guard, err := p.target(ctx, a)
		if err != nil {
			return err
		}
		defer guard.node.element.Release()
		e = uploadElement(ctx, s, guard, a.FileID)
	case "click", "fill", "type", "press", "scroll", "pointer", "hover":
		policy := domain.InputPolicy{Default: s.input.Profile.Interaction}
		if len(policies) > 0 {
			policy = policies[0]
		}
		mode := policy.Resolve("").Mode
		if len(policy.Rules) > 0 && policy.Mode != "instant" && policy.Mode != "natural" {
			info, err := page.Info()
			if err != nil {
				return wrapAction(err, s.input.Proxy)
			}
			mode = policy.Resolve(info.URL).Mode
		}
		var guard *targetGuard
		if a.Type == "click" || a.Type == "fill" || a.Type == "type" || a.Type == "hover" {
			guard, e = p.target(ctx, a)
			if e != nil {
				return e
			}
			defer guard.node.element.Release()
		}
		if err := dispatch.verifyReview(ctx, guard, a); err != nil {
			return err
		}
		var refused error
		if check := domain.ClickCheckFromContext(ctx); a.Type == "click" && check != nil {
			guard.beforePress = func(ctx context.Context) error {
				refused = check(ctx, p.id)
				return refused
			}
		}
		if mode == "natural" {
			e = naturalAction(ctx, s, p, guard, a)
		} else {
			e = instantAction(ctx, s, p, guard, a)
		}
		// Preserve the workspace's typed refusal, including binding_mismatch.
		if refused != nil {
			return refused
		}
	default:
		return failure("BROWSER_ACTION_FAILED", "Unsupported browser action.")
	}
	if e != nil {
		return wrapAction(e, s.input.Proxy)
	}
	return checkContext(ctx)
}

func (r *Runtime) navigateHistory(ctx context.Context, s *running, p *pageState, delta int) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if dErr := s.checkDialog(); dErr != nil {
		return dErr
	}
	navCtx, stopDialog := s.interruptOnDialog(ctx, p.id)
	defer stopDialog()
	dialogInterrupted := func(err error) error {
		if dErr := s.checkDialog(); dErr != nil {
			return dErr
		}
		if err != nil && navCtx.Err() != nil && ctx.Err() == nil {
			if dErr := s.checkDialog(); dErr != nil {
				return dErr
			}
		}
		return err
	}
	page := p.page.Context(navCtx)
	hist, err := (proto.PageGetNavigationHistory{}).Call(page)
	if err != nil {
		return dialogInterrupted(err)
	}
	if hist == nil || len(hist.Entries) == 0 {
		return failure("BROWSER_ACTION_FAILED", "No browser navigation history entry is available.")
	}
	idx := hist.CurrentIndex + delta
	if idx < 0 || idx >= len(hist.Entries) {
		if delta < 0 {
			return failure("BROWSER_ACTION_FAILED", "No previous browser history entry.")
		}
		return failure("BROWSER_ACTION_FAILED", "No next browser history entry.")
	}
	entry := hist.Entries[idx]
	if !domain.IsHumanInput(ctx) && entry.URL != "" {
		if err := s.checkScopeURL(entry.URL, scopeURLRequested); err != nil {
			return err
		}
	}
	prevLoader, err := p.topLoader(page)
	if err != nil {
		return dialogInterrupted(err)
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	if dErr := s.checkDialog(); dErr != nil {
		return dErr
	}
	startTopSeq, startAnySeq := p.navCounters()
	if err := markDispatch(ctx); err != nil {
		return err
	}
	if err := (proto.PageNavigateToHistoryEntry{EntryID: entry.ID}).Call(page); err != nil {
		return dialogInterrupted(err)
	}
	return waitNavigationCommit(navCtx, s, p, prevLoader, startTopSeq, startAnySeq, entry.ID, true)
}

func (r *Runtime) reloadPage(ctx context.Context, s *running, p *pageState) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if dErr := s.checkDialog(); dErr != nil {
		return dErr
	}
	navCtx, stopDialog := s.interruptOnDialog(ctx, p.id)
	defer stopDialog()
	dialogInterrupted := func(err error) error {
		if dErr := s.checkDialog(); dErr != nil {
			return dErr
		}
		return err
	}
	page := p.page.Context(navCtx)
	prevLoader, err := p.topLoader(page)
	if err != nil {
		return dialogInterrupted(err)
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	if dErr := s.checkDialog(); dErr != nil {
		return dErr
	}
	startTopSeq, startAnySeq := p.navCounters()
	if err := markDispatch(ctx); err != nil {
		return err
	}
	if err := (proto.PageReload{LoaderID: prevLoader}).Call(page); err != nil {
		return dialogInterrupted(err)
	}
	return waitNavigationCommit(navCtx, s, p, prevLoader, startTopSeq, startAnySeq, 0, false)
}

func (r *Runtime) navigate(ctx context.Context, s *running, p *pageState, raw, waitUntil string) error {
	u, e := navigationURL(raw)
	if e != nil {
		return e
	}
	if !domain.IsHumanInput(ctx) {
		if e = s.checkScopeURL(u, scopeURLRequested); e != nil {
			return e
		}
	}
	u = s.browserURL(u)
	if dErr := s.checkDialog(); dErr != nil {
		return dErr
	}
	navCtx, stopDialog := s.interruptOnDialog(ctx, p.id)
	defer stopDialog()
	dialogInterrupted := func(err error) error {
		if dErr := s.checkDialog(); dErr != nil {
			return dErr
		}
		return err
	}
	page := p.page.Context(navCtx)
	prevLoader, e := p.topLoader(page)
	if e != nil {
		return wrapAction(dialogInterrupted(e), s.input.Proxy)
	}
	if e := checkContext(ctx); e != nil {
		return e
	}
	if dErr := s.checkDialog(); dErr != nil {
		return dErr
	}
	if err := markDispatch(ctx); err != nil {
		return err
	}
	_ = page.StopLoading()
	rawRes, e := s.browser.Call(page.GetContext(), string(p.page.SessionID), (proto.PageNavigate{URL: u}).ProtoReq(), proto.PageNavigate{URL: u})
	var navRes struct {
		FrameID    proto.PageFrameID     `json:"frameId"`
		LoaderID   proto.NetworkLoaderID `json:"loaderId"`
		ErrorText  string                `json:"errorText"`
		IsDownload bool                  `json:"isDownload"`
	}
	if e == nil && len(rawRes) > 0 {
		e = json.Unmarshal(rawRes, &navRes)
	}
	if e == nil && navRes.ErrorText != "" && (!navRes.IsDownload || navRes.ErrorText != "net::ERR_ABORTED") {
		e = &rod.NavigationError{Reason: navRes.ErrorText}
	}
	if e == nil && !navRes.IsDownload {
		switch waitUntil {
		case "none":
			// Non-waiting navigation: dispatch completed; post-dispatch verifyScope still runs in actChecked.
		case "commit":
			e = waitFrameCommitOnly(navCtx, s, p, navRes.LoaderID, prevLoader)
		default:
			e = waitDocumentFor(navCtx, p, navRes.LoaderID, prevLoader)
		}
	}
	return wrapAction(dialogInterrupted(e), s.input.Proxy)
}

func waitFrameCommitOnly(ctx context.Context, s *running, p *pageState, expectedLoader, prevLoader proto.NetworkLoaderID) error {
	waiting, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	client := p.page.Context(waiting)
	for step := 0; ; step++ {
		if err := checkContext(waiting); err != nil {
			return err
		}
		if s != nil {
			if dErr := s.checkDialog(); dErr != nil {
				return dErr
			}
		}
		tree, err := (proto.PageGetFrameTree{}).Call(client)
		if err == nil && tree != nil && tree.FrameTree != nil && tree.FrameTree.Frame != nil {
			cur := tree.FrameTree.Frame.LoaderID
			if loaderCommitted(cur, expectedLoader, prevLoader, "") {
				return nil
			}
		}
		if err := pauseInput(waiting, waitInterval(step)); err != nil {
			return err
		}
	}
}

func waitInterval(step int) time.Duration {
	switch {
	case step < 4:
		return 4 * time.Millisecond
	case step < 8:
		return 10 * time.Millisecond
	default:
		return 25 * time.Millisecond
	}
}

func loaderCommitted(cur, expected, prev, seen proto.NetworkLoaderID) bool {
	if expected == "" {
		return true
	}
	if cur == expected {
		return true
	}
	if prev != "" && cur != "" && cur != prev {
		return true
	}
	return seen != "" && cur != "" && cur != seen
}

func waitDocumentFor(ctx context.Context, p *pageState, expectedLoader, prevLoader proto.NetworkLoaderID) error {
	return waitDocumentCommit(ctx, p.owner, p, expectedLoader, prevLoader, 0, 0, 0, true, expectedLoader == "")
}

func waitNavigationCommit(ctx context.Context, s *running, p *pageState, prevLoader proto.NetworkLoaderID, startTopSeq, startAnySeq uint64, targetEntryID int, allowSameDoc bool) error {
	return waitDocumentCommit(ctx, s, p, "", prevLoader, startTopSeq, startAnySeq, targetEntryID, allowSameDoc, false)
}

func waitDocumentCommit(ctx context.Context, s *running, p *pageState, expectedLoader, prevLoader proto.NetworkLoaderID, startTopSeq, startAnySeq uint64, targetEntryID int, allowSameDoc, immediate bool) error {
	if s == nil {
		s = p.owner
	}
	if e := checkContext(ctx); e != nil {
		if s != nil {
			if dErr := s.checkDialog(); dErr != nil {
				return dErr
			}
		}
		return e
	}
	waiting, done := context.WithTimeout(ctx, 15*time.Second)
	if s != nil {
		var stopDialog context.CancelFunc
		waiting, stopDialog = s.interruptOnDialog(waiting, p.id)
		defer stopDialog()
	}
	defer done()
	checkInterrupt := func() error {
		if s != nil {
			if dErr := s.checkDialog(); dErr != nil {
				return dErr
			}
		}
		return checkContext(waiting)
	}
	var frame *proto.PageFrame
	var frameID proto.PageFrameID
	var seenLoader proto.NetworkLoaderID
	var worldID proto.RuntimeExecutionContextID
	var startCounter uint64
	for step := 0; ; step++ {
		if s != nil {
			if dErr := s.checkDialog(); dErr != nil {
				return dErr
			}
		}
		client := p.page.Context(waiting)
		if frame == nil || expectedLoader != "" || p.docCounter() != startCounter {
			if tree, err := (proto.PageGetFrameTree{}).Call(client); err == nil && tree.FrameTree != nil && tree.FrameTree.Frame != nil {
				curFrame := tree.FrameTree.Frame
				committed := immediate
				if !committed {
					loaderChanged := curFrame.LoaderID != "" && ((prevLoader != "" && curFrame.LoaderID != prevLoader) || (seenLoader != "" && curFrame.LoaderID != seenLoader))
					if expectedLoader != "" {
						committed = loaderCommitted(curFrame.LoaderID, expectedLoader, prevLoader, seenLoader)
					} else if targetEntryID != 0 {
						curTopSeq, curAnySeq := p.navCounters()
						if loaderChanged {
							committed = true
						} else if curAnySeq > startAnySeq || (curTopSeq > startTopSeq && allowSameDoc) {
							if hist, hErr := (proto.PageGetNavigationHistory{}).Call(client); hErr == nil && hist != nil && hist.CurrentIndex >= 0 && hist.CurrentIndex < len(hist.Entries) {
								committed = hist.Entries[hist.CurrentIndex].ID == targetEntryID
							}
						}
					} else {
						curTopSeq, _ := p.navCounters()
						navSeqAdvanced := curTopSeq > startTopSeq
						committed = loaderChanged || (navSeqAdvanced && (allowSameDoc || prevLoader == ""))
					}
				}
				if !committed {
					frame, frameID, worldID = nil, "", 0
					if ctxErr := checkInterrupt(); ctxErr != nil {
						return ctxErr
					}
					if err := pauseInput(waiting, waitInterval(step)); err != nil {
						if s != nil {
							if dErr := s.checkDialog(); dErr != nil {
								return dErr
							}
						}
						return err
					}
					continue
				}
				if seenLoader != "" && curFrame.LoaderID != seenLoader {
					worldID = 0
				}
				seenLoader = curFrame.LoaderID
				frame = curFrame
				frameID = frame.ID
				startCounter = p.docCounter()
			} else {
				frame, frameID, worldID = nil, "", 0
				if ctxErr := checkInterrupt(); ctxErr != nil {
					return ctxErr
				}
				if err := pauseInput(waiting, waitInterval(step)); err != nil {
					if s != nil {
						if dErr := s.checkDialog(); dErr != nil {
							return dErr
						}
					}
					return err
				}
				continue
			}
		}
		effective := frame.SecurityOrigin
		if canonical, e := domain.CanonicalOrigin(effective); e == nil {
			effective = canonical
		}
		candidate := frameDocument{frame: frameID, origin: effective, url: frame.URL}
		if !domain.IsHumanInput(ctx) && !p.permitsFrame(candidate) {
			if frame.URL == "" {
				frame = nil
				if err := pauseInput(waiting, waitInterval(step)); err != nil {
					return err
				}
				continue
			}
			// Out-of-scope redirect: let actChecked's verifyScope report scope_violation without evaluating script.
			return nil
		}
		// With console capture, a large log can delay each additional
		// renderer round trip. Use the matching top-level readiness event
		// after verifying the committed frame and scope. Resolve DOM handles
		// lazily on the next actual inspection.
		if s != nil && s.input.ConsoleCapture && expectedLoader != "" && expectedLoader == seenLoader &&
			s.documentReady(waiting, p.page.SessionID, frameID, expectedLoader) {
			return checkInterrupt()
		}
		if worldID == 0 && seenLoader != "" {
			p.mu.Lock()
			if cur, ok := p.documents[frameID]; ok && cur.session == p.page.SessionID && cur.origin == effective && cur.loaderID == seenLoader {
				worldID = cur.world
			}
			p.mu.Unlock()
		}
		if worldID == 0 {
			if world, err := (proto.PageCreateIsolatedWorld{FrameID: frameID, WorldName: "aperture-observation"}).Call(client); err == nil {
				worldID = world.ExecutionContextID
			} else {
				frame, frameID = nil, ""
				if ctxErr := checkContext(waiting); ctxErr != nil {
					return ctxErr
				}
				if err := pauseInput(waiting, waitInterval(step)); err != nil {
					return err
				}
				continue
			}
		}
		const jsReadyBind = `(function(){if(document.readyState==='loading')return null;globalThis.__apertureDoc=document;globalThis.__apertureRoot=document.documentElement||null;return document})()`
		res, err := (proto.RuntimeEvaluate{Expression: jsReadyBind, ContextID: worldID, ReturnByValue: false}).Call(client)
		if err != nil {
			frame, frameID, worldID = nil, "", 0
			if ctxErr := checkInterrupt(); ctxErr != nil {
				return ctxErr
			}
			if err := pauseInput(waiting, waitInterval(step)); err != nil {
				if s != nil {
					if dErr := s.checkDialog(); dErr != nil {
						return dErr
					}
				}
				return err
			}
			continue
		}
		if res.ExceptionDetails != nil {
			return failure("browser_action_failed", "The page could not be inspected.")
		}
		if res.Result != nil && res.Result.Subtype != proto.RuntimeRemoteObjectSubtypeNull && res.Result.ObjectID != "" {
			saved := true
			if p.page != nil && p.owner != nil {
				saved = false
				if desc, descErr := (proto.DOMDescribeNode{ObjectID: res.Result.ObjectID}).Call(client); descErr == nil && desc.Node != nil {
					saved = p.saveReadyDocument(frame, p.page.SessionID, p.page.TargetID, effective, desc.Node.BackendNodeID, worldID, startCounter)
				}
			}
			_ = (proto.RuntimeReleaseObject{ObjectID: res.Result.ObjectID}).Call(client)
			if saved {
				return nil
			}
			frame, frameID, worldID = nil, "", 0
			if ctxErr := checkContext(waiting); ctxErr != nil {
				return ctxErr
			}
			continue
		}
		if err := pauseInput(waiting, waitInterval(step)); err != nil {
			return err
		}
	}
}

func workerUploadPath(root, sessionID, display string) (string, error) {
	sessionRoot := sessionUploadDirectory(root, sessionID)
	relative, err := filepath.Rel(sessionRoot, display)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", failure("INVALID_FILE", "The staged upload is outside this browser session.")
	}
	return "/uploads/" + filepath.ToSlash(relative), nil
}

func uploadElement(ctx context.Context, s *running, guard *targetGuard, id string) error {
	if !uuidPattern.MatchString(id) {
		return failure("INVALID_FILE", "Choose a file uploaded to this workspace.")
	}
	root, e := filepath.EvalSymlinks(s.input.UploadDir)
	if e != nil {
		return failure("INVALID_FILE", "The upload directory is unavailable.")
	}
	file := filepath.Join(root, id)
	src, release, e := uploads.Open(root, id)
	if e != nil {
		return failure("invalid_file", "The staged upload is unavailable. Upload the file again.")
	}
	defer release()
	var meta struct {
		Name     string `json:"name"`
		MIMEType string `json:"mimeType"`
	}
	if b, e := os.ReadFile(file + ".json"); e == nil {
		_ = json.Unmarshal(b, &meta)
	}
	name := filepath.Base(strings.ReplaceAll(meta.Name, "\\", "/"))
	if name == "." || name == "/" || name == "" {
		name = "upload"
	}
	sessionStage := sessionUploadDirectory(root, s.input.SessionID)
	if e = os.MkdirAll(sessionStage, 0700); e != nil {
		return e
	}
	stage, e := os.MkdirTemp(sessionStage, "file-")
	if e != nil {
		return e
	}
	retained := false
	defer func() {
		if !retained {
			_ = os.RemoveAll(stage)
		}
	}()
	display := filepath.Join(stage, name)
	dst, e := os.OpenFile(display, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	n, e := io.Copy(dst, io.LimitReader(src, uploads.MaxBytes+1))
	ce := dst.Close()
	if e != nil {
		return e
	}
	if ce != nil {
		return ce
	}
	if n > uploads.MaxBytes {
		return failure("invalid_file", "Uploads must be at most 20 MiB.")
	}
	remote := display
	if s.worker() {
		remote, e = workerUploadPath(root, s.input.SessionID, display)
		if e != nil {
			return e
		}
	}
	if e = guard.verifyDocument(ctx); e != nil {
		return e
	}
	if err := markDispatch(ctx); err != nil {
		return err
	}
	// SetFiles may dispatch before a lost reply. Keep the copy until termination.
	retained = true
	if e = guard.node.element.Context(ctx).SetFiles([]string{remote}); e != nil {
		return e
	}
	// Chromium reads the selected file lazily during read-back/submission.
	// Keep this session-owned copy until confirmed browser termination.
	return uploads.Consume(root, id)
}
