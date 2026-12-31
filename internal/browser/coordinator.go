package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

const (
	targetSetupTimeout = 2 * time.Second
	targetCallTimeout  = 5 * time.Second
)

type targetSession struct {
	browser *running
	id      proto.TargetSessionID
	ctx     context.Context
}

func (c targetSession) Call(ctx context.Context, session, method string, params any) ([]byte, error) {
	timeout := targetCallTimeout
	if d, ok := ctx.Deadline(); ok {
		if rem := time.Until(d); rem > 0 && rem < timeout {
			timeout = rem
		}
	}
	calling, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.browser.browser.Call(calling, session, method, params)
}
func (c targetSession) GetSessionID() proto.TargetSessionID { return c.id }
func (c targetSession) GetContext() context.Context         { return c.ctx }

// send writes req now when the ordered socket is available and returns the wait for its reply.
func (c targetSession) send(req proto.Request) func(context.Context) error {
	if err := checkIdentityRead(c.ctx, req.ProtoReq(), req); err != nil {
		return func(context.Context) error { return err }
	}
	if c.browser != nil {
		if err := checkFieldOwnership(c.browser.input.Profile.Engine, req.ProtoReq()); err != nil {
			return func(context.Context) error { return err }
		}
	}
	if c.browser == nil || c.browser.sendCDP == nil {
		return func(ctx context.Context) error {
			if c.browser == nil || c.browser.browser == nil {
				return errors.New("browser session unavailable")
			}
			_, err := targetSession{c.browser, c.id, ctx}.Call(ctx, string(c.id), req.ProtoReq(), req)
			return err
		}
	}
	wait := c.browser.sendCDP(string(c.id), req.ProtoReq(), req)
	return func(ctx context.Context) error { _, err := wait(ctx); return err }
}

type coordinatedTarget struct {
	loading        *documentReadiness
	documentEpoch  uint64
	offersScripts  bool
	topSite        string
	topLoader      proto.NetworkLoaderID
	info           *proto.TargetTargetInfo
	parent         proto.TargetSessionID
	session        proto.TargetSessionID
	included       bool
	waiting        bool
	resumed        bool
	bootstrap      bool
	runtimeEnabled bool
	done           chan struct{}
	err            error
}

type identityError struct {
	error
	field, reason string
}

func (e *identityError) Unwrap() error { return e.error }

func (s *running) reportIdentityError(kind proto.TargetTargetInfoType, err error, reason string) {
	var coded interface{ CodeValue() string }
	if errors.As(err, &coded) && coded.CodeValue() == "PROXY_ERROR" {
		return
	}
	field := "identity"
	var detail *identityError
	if errors.As(err, &detail) {
		field, reason = detail.field, detail.reason
	}
	s.identityGap(string(kind), field, reason)
}

func identityFilter() proto.TargetTargetFilter {
	return proto.TargetTargetFilter{{Type: "page"}, {Type: "iframe"}, {Type: "worker"}, {Type: "shared_worker"}, {Type: "service_worker"}, {Exclude: true}}
}

func (s *running) identityGap(contextName, field, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.coverage.Coverage = "partial"
	gaps := s.coverage.Gaps[:0]
	for _, gap := range s.coverage.Gaps {
		if gap.Context != contextName || gap.Field != field || gap.Reason != reason {
			gaps = append(gaps, gap)
		}
	}
	s.coverage.Gaps = append(gaps, domain.IdentityGap{Context: contextName, Field: field, Reason: reason, At: now()})
	if len(s.coverage.Gaps) > 20 {
		s.coverage.Gaps = s.coverage.Gaps[len(s.coverage.Gaps)-20:]
	}
}

func excludedTarget(t *proto.TargetTargetInfo) bool {
	switch t.Type {
	case "page", "iframe", "worker", "shared_worker", "service_worker":
		return strings.HasPrefix(t.URL, "chrome-extension://")
	default:
		return true
	}
}

func (s *running) includedTarget(t *proto.TargetTargetInfo, parent proto.TargetSessionID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if excludedTarget(t) || t.BrowserContextID != "" && t.BrowserContextID != s.browserContextID {
		return false
	}
	// All profile pages are configured, including new tabs before navigation.
	if t.Type == "page" {
		return true
	}
	if included, known := s.classifications[t.TargetID]; known {
		return included
	}
	if ancestor := s.targetSessions[parent]; ancestor != nil {
		return ancestor.included
	}
	if t.OpenerID != "" {
		return s.classifications[t.OpenerID]
	}
	return t.URL != "" || t.BrowserContextID != ""
}

func (s *running) installCoordinator(ctx context.Context) error {
	listening, cancel := s.browser.WithCancel()
	s.coordinatorCancel = cancel
	events := listening.Event()
	diagnostics := s.startDiagnostics(listening.GetContext())
	go func() {
		for message := range events {
			if proof := s.publicProof.Load(); proof != nil && proof.target == message.SessionID {
				proof.observe(message)
			}
			s.executionEvent(message)
			s.queueDiagnostic(diagnostics, message)
			if s.solver != nil {
				s.solver.wakeFor(message.Method)
			}
			switch message.Method {
			case "Fetch.requestPaused":
				s.loadingPaused(listening.GetContext(), message, diagnostics)
			case "Page.domContentEventFired":
				s.mu.Lock()
				if t := s.targetSessions[message.SessionID]; t != nil && t.loading != nil {
					t.loading.signal()
				}
				s.mu.Unlock()
			case "Page.navigatedWithinDocument":
				// History and hash changes keep the DOM alive, but a reviewed
				// destination and the address on a preview can now be stale.
				var e proto.PageNavigatedWithinDocument
				if !message.Load(&e) {
					continue
				}
				s.mu.Lock()
				if t := s.targetSessions[message.SessionID]; t != nil {
					for _, p := range s.pages {
						if p.page.TargetID == t.info.TargetID {
							p.routeChanged(e.FrameID)
						}
					}
				}
				s.mu.Unlock()
			case "Page.frameNavigated", "Page.documentOpened":
				var frame *proto.PageFrame
				if message.Method == "Page.frameNavigated" {
					var e proto.PageFrameNavigated
					if message.Load(&e) {
						frame = e.Frame
					}
				} else {
					var e proto.PageDocumentOpened
					if message.Load(&e) {
						frame = e.Frame
					}
				}
				var navigatedTarget proto.TargetTargetID
				s.mu.Lock()
				if t := s.targetSessions[message.SessionID]; t != nil && frame != nil && (frame.ParentID == "" || string(frame.ID) == string(t.info.TargetID)) {
					t.documentEpoch++
					t.loading = nil
					if t.info.Type == "page" && frame.ParentID == "" {
						t.topSite, _ = domain.CanonicalOrigin(frame.URL)
						t.topLoader = frame.LoaderID
					}
					if loading := s.currentLoading(); loading != nil && loading.overrides != nil {
						origin, err := domain.CanonicalOrigin(frame.SecurityOrigin)
						t.offersScripts = frame.ParentID == "" && err == nil && origin == loading.overrides.origin
					}
					if s.input.ConsoleCapture && message.Method == "Page.frameNavigated" && frame.ParentID == "" && frame.LoaderID != "" {
						t.loading = &documentReadiness{frame: frame.ID, loader: frame.LoaderID, ready: make(chan struct{})}
					}
					for _, p := range s.pages {
						if p.page.TargetID == t.info.TargetID {
							p.navigated()
						}
					}
					if frame.ParentID == "" {
						navigatedTarget = t.info.TargetID
					}
				}
				sc := s.screencast
				s.mu.Unlock()
				if sc != nil && navigatedTarget != "" {
					sc.notifyTopNavigated(navigatedTarget)
				}
			case "Browser.downloadWillBegin":
				var e proto.BrowserDownloadWillBegin
				if message.Load(&e) && s.runtime != nil {
					s.runtime.downloadBegin(listening.GetContext(), s, &e)
				}
			case "Browser.downloadProgress":
				var e proto.BrowserDownloadProgress
				if message.Load(&e) && s.runtime != nil {
					s.runtime.downloadProgress(listening.GetContext(), s, &e)
				}
			case "Page.javascriptDialogOpening":
				var e proto.PageJavascriptDialogOpening
				if message.Load(&e) {
					s.dialogOpened(listening.GetContext(), message.SessionID, &e)
				}
			case "Page.screencastFrame":
				var e proto.PageScreencastFrame
				if message.Load(&e) {
					s.screencastFrameEvent(message.SessionID, &e)
				}
			case "Page.javascriptDialogClosed":
				s.closeDialogs(message.SessionID, "")
			case "Inspector.targetCrashed":
				s.closeDialogs(message.SessionID, "")
			case "Target.targetCrashed":
				var e proto.TargetTargetCrashed
				if message.Load(&e) {
					s.closeDialogs("", e.TargetID)
				}
			case "Target.attachedToTarget":
				var e proto.TargetAttachedToTarget
				if !message.Load(&e) || e.TargetInfo == nil {
					continue
				}
				t := &coordinatedTarget{documentEpoch: 1, info: e.TargetInfo, parent: message.SessionID, session: e.SessionID, waiting: e.WaitingForDebugger, done: make(chan struct{})}
				s.mu.Lock()
				s.targets[e.TargetInfo.TargetID] = t
				s.targetSessions[e.SessionID] = t
				s.mu.Unlock()
				go s.configureTarget(listening.GetContext(), t)
			case "Target.detachedFromTarget":
				var e proto.TargetDetachedFromTarget
				if !message.Load(&e) {
					continue
				}
				s.closeDialogs(e.SessionID, "")
				s.mu.Lock()
				t := s.targetSessions[e.SessionID]
				delete(s.targetSessions, e.SessionID)
				if t != nil && s.targets[t.info.TargetID] == t {
					delete(s.targets, t.info.TargetID)
				}
				s.mu.Unlock()
			case "Target.targetDestroyed":
				var e proto.TargetTargetDestroyed
				if !message.Load(&e) {
					continue
				}
				s.closeDialogs("", e.TargetID)
				s.mu.Lock()
				delete(s.classifications, e.TargetID)
				delete(s.targets, e.TargetID)
				s.mu.Unlock()
			}
		}
	}()
	if err := (proto.TargetSetAutoAttach{AutoAttach: true, WaitForDebuggerOnStart: true, Flatten: true, Filter: identityFilter()}).Call(s.browser.Context(ctx)); err != nil {
		cancel()
		return err
	}
	if err := (proto.TargetSetDiscoverTargets{Discover: true, Filter: identityFilter()}).Call(s.browser.Context(ctx)); err != nil {
		cancel()
		return err
	}
	return nil
}

func (s *running) configureTarget(parent context.Context, t *coordinatedTarget) {
	defer close(t.done)
	if excludedTarget(t.info) {
		if err := s.releaseTarget(parent, t); err != nil {
			t.err = err
			s.terminateForIdentityFailure()
		}
		return
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	select {
	case <-s.bootstrapReady:
	case <-ctx.Done():
		t.err = ctx.Err()
	}
	s.mu.Lock()
	t.bootstrap = t.info.TargetID == s.bootstrapTarget
	s.mu.Unlock()
	if t.bootstrap {
		if err := s.releaseTarget(parent, t); err != nil {
			t.err = err
			s.terminateForIdentityFailure()
		}
		return
	}
	if t.err == nil {
		select {
		case <-s.identityReady:
		case <-ctx.Done():
			t.err = ctx.Err()
		}
	}
	var collect func(context.Context) error
	var preVerified bool
	var preVerifyErr error
	if t.err == nil {
		included := s.includedTarget(t.info, t.parent)
		s.mu.Lock()
		t.included = included
		s.classifications[t.info.TargetID] = included
		s.mu.Unlock()
		if !included {
			if t.info.BrowserContextID != "" && t.info.BrowserContextID != s.browserContextID {
				if err := (proto.BrowserSetDownloadBehavior{Behavior: proto.BrowserSetDownloadBehaviorBehaviorDeny, BrowserContextID: t.info.BrowserContextID}).Call(s.browser.Context(ctx)); err != nil {
					t.err = err
					s.terminateForIdentityFailure()
					return
				}
			}
			if t.info.URL == "" && t.info.Type != "page" && t.info.Type != "iframe" {
				s.identityGap(string(t.info.Type), "identity", "unclassified_context")
			}
			if err := s.releaseTarget(parent, t); err != nil {
				t.err = err
				s.terminateForIdentityFailure()
			}
			return
		}
		c := targetSession{s, t.session, ctx}
		if workerTarget(t.info.Type) {
			t.err = (proto.TargetSetAutoAttach{AutoAttach: true, WaitForDebuggerOnStart: true, Flatten: true, Filter: identityFilter()}).Call(c)
			if t.err == nil {
				collect = s.sendWorkerIdentity(c)
			}
		} else {
			t.err = s.configurePausedTarget(ctx, c, t)
		}
	}
	if t.err != nil {
		if s.targetDisappeared(parent, t, t.err) {
			return
		}
		s.reportIdentityError(t.info.Type, t.err, "configuration_failed")
		if t.info.Type == "page" || t.info.Type == "iframe" {
			if err := s.closeOwningPage(parent, t); err != nil {
				s.terminateForIdentityFailure()
			}
		} else {
			if err := s.releaseTarget(parent, t); err != nil {
				s.terminateForIdentityFailure()
			}
		}
		return
	}
	if workerTarget(t.info.Type) && t.info.Type != "service_worker" && t.waiting {
		preCheck, stopPre := context.WithTimeout(parent, 500*time.Millisecond)
		preVerifyErr = s.verifyIdentity(targetSession{s, t.session, preCheck}, t.info.Type)
		stopPre()
		if preVerifyErr == nil {
			preVerified = true
		} else if pausedWorkerContextUnavailable(preVerifyErr) || (errors.Is(preCheck.Err(), context.DeadlineExceeded) && parent.Err() == nil) {
			preVerifyErr = nil
		}
	}
	// Termination closes the connection, which also ends any queued reply.
	if err := s.releaseTarget(parent, t); err != nil {
		t.err = err
		s.terminateForIdentityFailure()
		return
	}
	if t.included && (t.info.Type == "page" || t.info.Type == "iframe") && s.captureRequested() {
		s.configureCaptureDurability(parent, t.session)
	}
	if collect != nil {
		collecting, stop := context.WithTimeout(parent, 2*time.Second)
		err := collect(collecting)
		stop()
		if err != nil {
			if s.targetDisappeared(parent, t, err) {
				return
			}
			s.reportIdentityError(t.info.Type, err, "configuration_failed")
		}
	}
	if preVerified {
		return
	}
	err := preVerifyErr
	if err == nil {
		check, stop := context.WithTimeout(parent, 2*time.Second)
		err = s.verifyIdentity(targetSession{s, t.session, check}, t.info.Type)
		stop()
	}
	if err != nil {
		if s.targetDisappeared(parent, t, err) {
			return
		}
		if s.targetDialog(t.session) {
			s.identityGap(string(t.info.Type), "identity", "dialog_open")
			return
		}
		s.reportIdentityError(t.info.Type, err, "verification_failed")
		s.mu.Lock()
		launching := !s.launched
		s.mu.Unlock()
		if t.info.Type == "page" && launching {
			t.err = err
		}
	}
}

func workerTarget(kind proto.TargetTargetInfoType) bool { return kind != "page" && kind != "iframe" }

func (s *running) enableTargetRuntime(ctx context.Context, t *coordinatedTarget) error {
	s.runtimeEnableMu.Lock()
	defer s.runtimeEnableMu.Unlock()
	s.mu.Lock()
	if s.input.ConsoleCapture && !s.runtimeEnabled {
		s.runtimeEnabled, s.runtimeEnabledReason = true, domain.RuntimeConsoleCapture
	}
	enabled := s.runtimeEnabled
	s.mu.Unlock()
	if !enabled || t.runtimeEnabled {
		return nil
	}
	if err := (proto.RuntimeEnable{}).Call(targetSession{s, t.session, ctx}); err != nil {
		return err
	}
	t.runtimeEnabled = true
	return nil
}

func (s *running) enableRuntime(ctx context.Context) error {
	s.mu.Lock()
	if !s.runtimeEnabled {
		s.runtimeEnabled, s.runtimeEnabledReason = true, domain.RuntimePageEvaluation
	}
	var targets []*coordinatedTarget
	for _, target := range s.targetSessions {
		if target.included && (target.info.Type == "page" || target.info.Type == "iframe") {
			targets = append(targets, target)
		}
	}
	s.mu.Unlock()
	for _, target := range targets {
		if err := s.enableTargetRuntime(ctx, target); err != nil {
			return contextAcquisitionError(err)
		}
	}
	return nil
}

// configurePausedTarget pipelines paused frame configuration before resume so
// startup and subframe attaches pay one CDP round trip instead of sequential waits.
func (s *running) configurePausedTarget(ctx context.Context, c targetSession, t *coordinatedTarget) error {
	autoAttach := c.send(proto.TargetSetAutoAttach{AutoAttach: true, WaitForDebuggerOnStart: true, Flatten: true, Filter: identityFilter()})
	collectIdentity := s.sendIdentityOverrides(c, t.info.Type)
	var pageEnable, netEnable, acceptEncodings func(context.Context) error
	isPage := t.info.Type == "page"
	isFrame := isPage || t.info.Type == "iframe"
	if isPage {
		pageEnable = c.send(proto.PageEnable{})
	}
	if isFrame {
		netEnable = c.send(captureNetworkEnable(s.input))
		if s.input.Proxy != nil {
			// Let Chromium negotiate and decode the representation. Rewriting
			// headers in the relay would miss HTTPS tunnels and range requests.
			acceptEncodings = c.send(proto.NetworkSetAcceptedEncodings{Encodings: []proto.NetworkContentEncoding{
				proto.NetworkContentEncodingGzip, proto.NetworkContentEncodingDeflate,
				proto.NetworkContentEncodingBr, proto.NetworkContentEncodingZstd,
			}})
		}
	}
	timeout := targetSetupTimeout
	if isFrame {
		// A newly paused native tab may need a cold renderer even after
		// session startup. An attachment to an already running tab does not.
		s.mu.Lock()
		launching := !s.launched
		active := s.pages[s.active]
		s.mu.Unlock()
		freshNativeTab := isPage && t.waiting && s.input.Profile.Engine.IsNative()
		if freshNativeTab || launching && (isPage || s.ownsSession(active, t.parent)) {
			timeout = targetCallTimeout
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := autoAttach(waitCtx)
	if idErr := collectIdentity(waitCtx); err == nil {
		err = idErr
	}
	var pageEnableErr error
	if pageEnable != nil {
		pageEnableErr = pageEnable(waitCtx)
	}
	var netErr error
	if netEnable != nil {
		netErr = netEnable(waitCtx)
	}
	if acceptEncodings != nil {
		// An older engine can reject the optional method. Its normal
		// negotiation remains in effect. Page files reports actual results.
		_ = acceptEncodings(waitCtx)
	}
	if err != nil {
		return err
	}
	if isPage {
		if pageEnableErr != nil {
			return pageEnableErr
		}
		page, pageErr := s.browser.PageFromTarget(t.info.TargetID)
		if pageErr != nil {
			return pageErr
		}
		s.addPage(page)
	}
	if isFrame {
		if err := s.enableTargetRuntime(ctx, t); err != nil {
			return err
		}
		if netErr != nil {
			return netErr
		}
		if loading := s.currentLoading(); loading != nil {
			return loading.install(c)
		}
	}
	return nil
}

// configureIdentity configures a paused page or iframe before it is resumed.
func (s *running) configureIdentity(c targetSession, kind proto.TargetTargetInfoType) error {
	waitCtx, cancel := context.WithTimeout(c.ctx, 2*time.Second)
	defer cancel()
	return s.sendIdentityOverrides(c, kind)(waitCtx)
}

func (s *running) sendIdentityOverrides(c targetSession, kind proto.TargetTargetInfoType) func(context.Context) error {
	eng := s.input.Profile.Engine
	var timezone func(context.Context) error
	if !domain.EngineOwnsField(eng, domain.FieldTimezone) {
		timezone = c.send(proto.EmulationSetTimezoneOverride{TimezoneID: s.input.Profile.Timezone})
	}
	var locale func(context.Context) error
	if s.input.Profile.Locale != "" && !domain.EngineOwnsField(eng, domain.FieldLocale) {
		locale = c.send(proto.EmulationSetLocaleOverride{Locale: s.input.Profile.Locale})
	}
	geo := effectiveGeolocationPolicy(s.input)
	mode := resolveGeolocationMode(s.input.Proxy != nil, geo)
	var geoOverride, geoPerm func(context.Context) error
	if !domain.EngineOwnsField(eng, domain.FieldGeolocation) {
		switch mode {
		case "deny":
			geoPerm = c.send(proto.BrowserSetPermission{
				Permission: &proto.BrowserPermissionDescriptor{Name: "geolocation"},
				Setting:    proto.BrowserPermissionSettingDenied,
			})
		case "manual":
			lat := *geo.Latitude
			lon := *geo.Longitude
			acc := 100.0
			if geo.Accuracy != nil && *geo.Accuracy > 0 {
				acc = *geo.Accuracy
			}
			geoOverride = c.send(proto.EmulationSetGeolocationOverride{
				Latitude:  &lat,
				Longitude: &lon,
				Accuracy:  &acc,
			})
		}
	}
	pageCfg := sendPageConfig(c, s.input, s.identity, kind)
	return func(ctx context.Context) error {
		var tzErr error
		if timezone != nil {
			tzErr = timezone(ctx)
		}
		if locale != nil {
			_ = locale(ctx)
		}
		var geoOverrideErr, geoPermErr error
		if geoOverride != nil {
			geoOverrideErr = geoOverride(ctx)
		}
		if geoPerm != nil {
			geoPermErr = geoPerm(ctx)
		}
		cfgErr := pageCfg(ctx)
		if geoOverrideErr != nil {
			denyCtx, cancelDeny := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			_ = (proto.BrowserSetPermission{
				Permission: &proto.BrowserPermissionDescriptor{Name: "geolocation"},
				Setting:    proto.BrowserPermissionSettingDenied,
			}).Call(targetSession{s, c.id, denyCtx})
			cancelDeny()
		}
		if tzErr != nil {
			return &identityError{tzErr, "timezone", "override_failed"}
		}
		if geoOverrideErr != nil {
			return &identityError{geoOverrideErr, "geolocation", "override_failed"}
		}
		if mode == "manual" && !domain.EngineOwnsField(eng, domain.FieldGeolocation) {
			// Grant browser-wide geolocation only after coordinates override succeeds (default-deny contract).
			geoPermErr = (proto.BrowserSetPermission{
				Permission: &proto.BrowserPermissionDescriptor{Name: "geolocation"},
				Setting:    proto.BrowserPermissionSettingGranted,
			}).Call(targetSession{s, c.id, ctx})
		}
		if geoPermErr != nil {
			return &identityError{geoPermErr, "geolocation", "permission_failed"}
		}
		return cfgErr
	}
}

// sendWorkerIdentity writes a worker's overrides ahead of its resume and
// returns the wait for their replies. A paused service worker answers only
// after every session holding it has resumed it; Chrome applies the queued
// overrides before the worker's first script.
func (s *running) sendWorkerIdentity(c targetSession) func(context.Context) error {
	eng := s.input.Profile.Engine
	var timezone func(context.Context) error
	if !domain.EngineOwnsField(eng, domain.FieldTimezone) {
		timezone = c.send(proto.EmulationSetTimezoneOverride{TimezoneID: s.input.Profile.Timezone})
	}
	var locale func(context.Context) error
	if s.input.Profile.Locale != "" && !domain.EngineOwnsField(eng, domain.FieldLocale) {
		locale = c.send(proto.EmulationSetLocaleOverride{Locale: s.input.Profile.Locale})
	}
	concurrency := sendHardwareConcurrencyOverride(c, s.input.Profile)
	var agent func(context.Context) error
	if !domain.EngineOwnsField(eng, domain.FieldUA) {
		uaString, platform, metadata := resolveIdentityUA(s.identity)
		agent = c.send(proto.NetworkSetUserAgentOverride{UserAgent: uaString, AcceptLanguage: s.input.Profile.Locale, Platform: platform, UserAgentMetadata: metadata})
	}
	return func(ctx context.Context) error {
		var zoneErr error
		if timezone != nil {
			zoneErr = timezone(ctx)
		}
		if locale != nil {
			_ = locale(ctx) // A duplicate locale override is accepted after verification.
		}
		var hcErr error
		if concurrency != nil {
			hcErr = concurrency(ctx)
		}
		if agent != nil {
			if err := agent(ctx); err != nil {
				return err
			}
		}
		if zoneErr != nil {
			return &identityError{zoneErr, "timezone", "override_failed"}
		}
		if hcErr != nil {
			return hcErr
		}
		return nil
	}
}

func (s *running) ownsSession(p *pageState, sid proto.TargetSessionID) bool {
	if p == nil || p.page == nil || sid == "" {
		return false
	}
	if sid == p.page.SessionID {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.targetSessions[sid]
	for t != nil && t.info != nil {
		if t.session == p.page.SessionID || t.info.TargetID == p.page.TargetID {
			return true
		}
		if t.parent == "" {
			return false
		}
		t = s.targetSessions[t.parent]
	}
	return false
}

func pausedWorkerContextUnavailable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "paused") || strings.Contains(msg, "cannot find context") || strings.Contains(msg, "execution context")
}

func (s *running) verifyIdentity(c targetSession, kind proto.TargetTargetInfoType) error {
	// A duplicate locale override is accepted only after effective verification.
	check, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	c.ctx = check
	var contextID proto.RuntimeExecutionContextID
	if !workerTarget(kind) {
		tree, err := (proto.PageGetFrameTree{}).Call(c)
		if err != nil {
			return err
		}
		if tree == nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil || tree.FrameTree.Frame.ID == "" {
			return &identityError{errors.New("frame tree unavailable"), "identity", "verification_failed"}
		}
		world, err := (proto.PageCreateIsolatedWorld{FrameID: tree.FrameTree.Frame.ID, WorldName: "aperture-observation"}).Call(c)
		if err != nil {
			return err
		}
		if world == nil || world.ExecutionContextID == 0 {
			return &identityError{errors.New("isolated world unavailable"), "identity", "verification_failed"}
		}
		contextID = world.ExecutionContextID
	}
	r, err := (proto.RuntimeEvaluate{
		ContextID:     contextID,
		Expression:    `(() => ({timezone:Intl.DateTimeFormat().resolvedOptions().timeZone,locale:Intl.DateTimeFormat().resolvedOptions().locale,expectedLocale:new Intl.DateTimeFormat(` + localeArgument(s.input.Profile.Locale) + `).resolvedOptions().locale,hc:typeof navigator!=="undefined"?Number(navigator.hardwareConcurrency||0):0}))()`,
		ReturnByValue: true,
	}).Call(c)
	var effective struct {
		Timezone       string
		Locale         string
		ExpectedLocale string
		HC             int `json:"hc"`
	}
	if err == nil && r != nil && r.ExceptionDetails == nil && r.Result != nil {
		if r.Result.Type == proto.RuntimeRemoteObjectTypeString {
			err = json.Unmarshal([]byte(r.Result.Value.Str()), &effective)
		} else {
			err = r.Result.Value.Unmarshal(&effective)
		}
	} else if err == nil {
		err = errors.New("identity verification failed")
	}
	if err != nil {
		return err
	}
	zone, err := domain.CanonicalTimezone(effective.Timezone)
	expectedZone, expectedErr := domain.CanonicalTimezone(s.input.Profile.Timezone)
	if err != nil || expectedErr != nil || zone != expectedZone {
		return &identityError{errors.New("timezone was not accepted"), "timezone", "verification_failed"}
	}
	if !strings.EqualFold(effective.Locale, effective.ExpectedLocale) {
		return &identityError{errors.New("locale was not accepted"), "locale", "verification_failed"}
	}
	if s.input.Profile.Engine.IsNative() && !domain.EngineOwnsField(s.input.Profile.Engine, domain.FieldHardwareConcurrency) && s.input.Profile.EffectiveHardwareMode() == domain.HardwareSameClass {
		expectedHC := sameClassHardwareConcurrency(s.input.Profile.Seed)
		if effective.HC != expectedHC {
			return &identityError{errors.New("hardwareConcurrency override did not apply"), "hardware_concurrency", "verification_failed"}
		}
	}
	return nil
}

func stringJSON(s string) string { data, _ := json.Marshal(s); return string(data) }

func (s *running) releaseTarget(parent context.Context, t *coordinatedTarget) error {
	// A session attached to an already running target holds no pause. Chrome
	// forwards its resume to the target, which cannot answer while another
	// session still holds that target paused, as a service worker shared by the
	// browser and each controlled page is.
	if t.waiting {
		if err := (proto.RuntimeRunIfWaitingForDebugger{}).Call(targetSession{s, t.session, parent}); err != nil {
			if s.targetDisappeared(parent, t, err) {
				return nil
			}
			return err
		}
	}
	s.mu.Lock()
	t.resumed = true
	s.mu.Unlock()
	if !t.included && !t.bootstrap {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		err := (proto.TargetDetachFromTarget{SessionID: t.session}).Call(targetSession{s, t.parent, ctx})
		if err != nil && s.targetDisappeared(parent, t, err) {
			return nil
		}
		return err
	}
	return nil
}

func (s *running) closeOwningPage(parent context.Context, t *coordinatedTarget) error {
	if s.targetDisappeared(parent, t, nil) {
		return nil
	}
	owner := t
	s.mu.Lock()
	for owner.info.Type != "page" {
		next := s.targetSessions[owner.parent]
		if next == nil {
			next = s.targets[owner.info.OpenerID]
		}
		if next == nil {
			break
		}
		owner = next
	}
	s.mu.Unlock()
	if owner.info.Type != "page" {
		return errors.New("owning page unavailable")
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	closed, err := (proto.TargetCloseTarget{TargetID: owner.info.TargetID}).Call(s.browser.Context(ctx))
	if err != nil || !closed.Success {
		if s.targetDisappeared(parent, owner, err) {
			return nil
		}
		if err != nil {
			return err
		}
		return errors.New("page closure failed")
	}
	return nil
}

func targetGoneError(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	for _, gone := range []string{"session with given id not found", "no session with given id", "session closed", "session detached", "target closed", "no target with given id", "target not found"} {
		if strings.Contains(message, gone) {
			return true
		}
	}
	return false
}

func (s *running) targetDisappeared(parent context.Context, t *coordinatedTarget, err error) bool {
	// One target can be attached through several sessions; each session is
	// released on its own, so only this session's detachment means it is gone.
	s.mu.Lock()
	gone := s.targetSessions[t.session] != t
	s.mu.Unlock()
	gone = gone || targetGoneError(err)
	if !gone {
		ctx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		_, checkErr := (proto.TargetGetTargetInfo{TargetID: t.info.TargetID}).Call(s.browser.Context(ctx))
		gone = targetGoneError(checkErr)
	}
	if gone {
		s.mu.Lock()
		if s.targets[t.info.TargetID] == t {
			delete(s.targets, t.info.TargetID)
		}
		delete(s.targetSessions, t.session)
		s.mu.Unlock()
	}
	return gone
}

func (s *running) terminateForIdentityFailure() {
	s.terminateOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.browser.Context(ctx).Close()
		if s.launcher != nil {
			s.launcher.Kill()
		} else if s.worker() {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			_ = cleanupWorker(cleanup, s.input.SessionID)
		}
	})
}

func localeArgument(locale string) string {
	if locale == "" {
		return "undefined"
	}
	return stringJSON(locale)
}

func (s *running) waitTarget(ctx context.Context, id proto.TargetTargetID) (*coordinatedTarget, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		s.mu.Lock()
		target := s.targets[id]
		s.mu.Unlock()
		if target != nil {
			select {
			case <-target.done:
				return target, target.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}
