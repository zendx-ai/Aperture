package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

// Use a small, inert response. The image element, alt text and any sizing
// supplied by the site survive, but the original intrinsic dimensions are unknown.
const placeholderImage = `<svg xmlns="http://www.w3.org/2000/svg" width="160" height="90" viewBox="0 0 160 90"><rect width="160" height="90" fill="currentColor" opacity=".05"/><path d="M65 54l10-13 7 7 6-9 9 15z" fill="currentColor" opacity=".14"/></svg>`

type loadingController struct {
	overrides       *pageOverrides
	policy          *domain.LoadingPolicy
	missed          missedFileDecisions
	patterns        []*proto.FetchRequestPattern
	style           string
	slots           chan struct{}
	proxied         bool
	directSlots     chan struct{}
	directTransport *http.Transport
}

func (s *running) currentLoading() *loadingController {
	s.loadingMu.RLock()
	defer s.loadingMu.RUnlock()
	return s.loading
}

func (s *running) setLoading(c *loadingController) {
	s.loadingMu.Lock()
	s.loading = c
	s.loadingMu.Unlock()
}

func (s *running) hasActiveRequestInterception() bool {
	c := s.currentLoading()
	return c != nil && len(c.patterns) > 0
}

// shouldUseNativeImageBlock returns true on persona-chromium when the profile
// only blocks images natively without placeholders, custom rules, or overrides,
// avoiding CDP Fetch.enable IPC latency tells.
func shouldUseNativeImageBlock(engine domain.EngineKind, settings *domain.PageLoading) bool {
	if engine != domain.EngineChromiumPersona || settings == nil {
		return false
	}
	if settings.Images != "block" || settings.BlockMedia || settings.BlockAnalytics || settings.HasDirectStatic() || settings.OverrideOrigin != "" || len(settings.Rules) > 0 || len(settings.Hide) > 0 {
		return false
	}
	return true
}

func newLoadingController(settings *domain.PageLoading) (*loadingController, error) {
	return newLoadingControllerForSession(settings, false, nil)
}

func newLoadingControllerForSession(settings *domain.PageLoading, proxied bool, directTransport *http.Transport) (*loadingController, error) {
	policy, err := settings.Compile()
	if err != nil {
		return nil, failure("validation_error", err.Error())
	}
	if policy == nil {
		return nil, nil
	}
	c := &loadingController{
		policy:  policy,
		slots:   make(chan struct{}, 32),
		proxied: proxied,
	}
	if proxied && policy.HasDirectStatic() {
		if directTransport == nil {
			directTransport = newDirectStaticTransport(nil)
		}
		c.directTransport = directTransport
		c.directSlots = make(chan struct{}, directStaticConcurrency)
	}
	for _, kind := range []proto.NetworkResourceType{
		proto.NetworkResourceTypeImage, proto.NetworkResourceTypeMedia, proto.NetworkResourceTypeScript,
		proto.NetworkResourceTypeStylesheet, proto.NetworkResourceTypeFont, proto.NetworkResourceTypeXHR, proto.NetworkResourceTypeFetch,
		proto.NetworkResourceTypeOther,
	} {
		if policy.FiltersForSession(strings.ToLower(string(kind)), proxied) {
			for _, scheme := range []string{"https://*", "http://*"} {
				c.patterns = append(c.patterns, &proto.FetchRequestPattern{URLPattern: scheme, ResourceType: kind, RequestStage: proto.FetchRequestStageRequest})
			}
		}
	}
	if settings.OverrideOrigin != "" {
		c.overrides = newPageOverrides(settings.OverrideOrigin)
		for _, kind := range []proto.NetworkResourceType{proto.NetworkResourceTypeDocument, proto.NetworkResourceTypeScript} {
			if !policy.FiltersForSession(strings.ToLower(string(kind)), proxied) {
				c.patterns = append(c.patterns, &proto.FetchRequestPattern{URLPattern: settings.OverrideOrigin + "/*", ResourceType: kind, RequestStage: proto.FetchRequestStageRequest})
			}
		}
	}
	if len(settings.Hide) > 0 {
		// Only validated, simple selectors are accepted. No caller-supplied
		// JavaScript, CSS declarations or page-world bindings are installed.
		css, _ := json.Marshal(strings.Join(settings.Hide, ",") + "{display:none!important}")
		c.style = `(()=>{if(location.protocol!=='https:'&&location.protocol!=='http:')return;
    const sheet=new CSSStyleSheet();sheet.replaceSync(` + string(css) + `);
    document.adoptedStyleSheets=[...document.adoptedStyleSheets,sheet]})()`
	}
	return c, nil
}

func (c *loadingController) install(client targetSession) error {
	if len(c.patterns) != 0 {
		if err := (proto.FetchEnable{Patterns: c.patterns}).Call(client); err != nil {
			return failure("page_loading_failed", "Could not apply request rules before navigation.")
		}
	}
	if c.style != "" {
		_, err := (proto.PageAddScriptToEvaluateOnNewDocument{WorldName: "aperture-page-styles", Source: c.style, RunImmediately: true}).Call(client)
		if err != nil {
			return failure("page_loading_failed", "Could not install page visibility rules before navigation.")
		}
	}
	return nil
}

func (s *running) loadingPaused(ctx context.Context, msg *rod.Message, diagnostics chan queuedDiagnostic) {
	c := s.currentLoading()
	if c == nil {
		return
	}
	var event proto.FetchRequestPaused
	if !msg.Load(&event) || event.RequestID == "" {
		return
	}
	s.handleLoadingPause(targetSession{s, msg.SessionID, ctx}, &event, diagnostics)
}

func (s *running) loadingSite(session proto.TargetSessionID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for t := s.targetSessions[session]; t != nil; t = s.targetSessions[t.parent] {
		if !t.included || t.info == nil {
			break
		}
		if t.info.Type == "page" {
			return t.topSite
		}
		if t.parent == "" {
			break
		}
	}
	return ""
}

func (s *running) handleLoadingPause(client targetSession, event *proto.FetchRequestPaused, diagnostics chan<- queuedDiagnostic) {
	c := s.currentLoading()
	if c == nil {
		return
	}
	response := event.ResponseStatusCode != nil || event.ResponseErrorReason != ""
	var epoch uint64
	var checkResponse bool
	var decision domain.LoadingDecision
	if req := event.Request; req != nil {
		if !response {
			site := ""
			if c.policy.NeedsSite() {
				site = s.loadingSite(client.id)
			}
			decision = c.policy.Decide(strings.ToLower(string(event.ResourceType)), req.Method, req.URL, site)
		}
		if decision.Action == "direct" {
			if !c.proxied || c.directSlots == nil || (c.overrides != nil && event.ResourceType == proto.NetworkResourceTypeScript && offeredURL(c.overrides.origin, req.URL)) {
				decision = domain.LoadingDecision{Action: "allow"}
			} else {
				var evidence queuedDiagnostic
				if diagnostics != nil && event.NetworkID != "" {
					evidence = queuedDiagnostic{page: s.diagnosticLocation(client.id).page, requestID: string(event.NetworkID)}
					evidence.decision.Action = "unconfirmed"
					s.recordFileDecision(diagnostics, evidence)
				}
				select {
				case c.directSlots <- struct{}{}:
					go func() {
						defer func() { <-c.directSlots }()
						s.resolveDirectStatic(client, c, event, diagnostics, evidence)
					}()
				default:
					s.mu.Lock()
					s.metrics.DirectStaticErrors++
					s.mu.Unlock()
					if evidence.page != "" {
						evidence.decision = domain.LoadingDecision{}
						evidence.clearDecision = true
						s.recordFileDecision(diagnostics, evidence)
					}
					wait := client.send(proto.FetchContinueRequest{RequestID: event.RequestID})
					ctx, cancel := context.WithTimeout(client.ctx, targetCallTimeout)
					_ = wait(ctx)
					cancel()
				}
				return
			}
		}
		if c.overrides != nil && req.Method == "GET" && (event.ResourceType == proto.NetworkResourceTypeDocument || event.ResourceType == proto.NetworkResourceTypeScript) {
			key := offeredRequest{client.id, event.NetworkID, req.URL, strings.ToLower(string(event.ResourceType))}
			if response {
				epoch, checkResponse = c.overrides.consume(key)
			} else if decision.Action != "block" && s.offerFrame(client.id, event) {
				checkResponse = c.overrides.admit(key)
			}
		}
	}
	// A synthetic response can look like a normal HTTP 200 to Network.
	// Mark it before dispatch, then replace that mark only on acknowledgement.
	var evidence queuedDiagnostic
	if diagnostics != nil && event.NetworkID != "" && (decision.Action == "block" || decision.Action == "placeholder") {
		evidence = queuedDiagnostic{page: s.diagnosticLocation(client.id).page, requestID: string(event.NetworkID)}
		evidence.decision.Action = "unconfirmed"
		s.recordFileDecision(diagnostics, evidence)
	}
	// Saturated readers must never stall target or dialog events. Always send
	// a decision. On overflow skip inspection and report the unconfirmed reply.
	select {
	case c.slots <- struct{}{}:
		go func() {
			defer func() { <-c.slots }()
			var edit *overrideSource
			if response && checkResponse {
				edit = s.offeredOverride(client, event, epoch)
			}
			if s.resolveLoading(client, event, decision, edit, !response && checkResponse, false) && evidence.page != "" {
				evidence.decision = decision
				s.recordFileDecision(diagnostics, evidence)
			}
		}()
	default:
		// A missing check cannot preserve an earlier offer. Revoke the
		// exact resource before forwarding the original response. A stale
		// response is never admitted, so it cannot erase a successor's edit.
		if response && checkResponse {
			c.overrides.observe(epoch, strings.ToLower(string(event.ResourceType)), event.Request.URL, nil)
		}
		s.resolveLoading(client, event, decision, nil, !response && checkResponse, true)
	}
}

func (s *running) recordFileDecision(queue chan<- queuedDiagnostic, event queuedDiagnostic) {
	if event.page == "" {
		return
	}
	c := s.currentLoading()
	if c == nil {
		return
	}
	select {
	case queue <- event:
	default:
		if event.decision.Action == "unconfirmed" {
			// Do not wait for the diagnostic worker on the browser event loop.
			// A dropped acknowledgement already has an unconfirmed marker.
			c.missed.record(event.page, event.requestID)
		}
		s.diagnosticNetworkDrops.Add(1)
	}
}

func (s *running) resolveLoading(client targetSession, event *proto.FetchRequestPaused, decision domain.LoadingDecision, edit *overrideSource, inspect, overflow bool) bool {
	c := s.currentLoading()
	if c == nil {
		return false
	}
	id := event.RequestID
	var wait func(context.Context) error
	if edit != nil {
		content := []byte(edit.replacement)
		wait = c.overrides.dispatch(client, proto.FetchFulfillRequest{RequestID: id, ResponseCode: 200, ResponseHeaders: replacementHeaders(event.ResponseHeaders, len(content)), Body: content}, edit)
		if wait == nil {
			edit = nil
		}
	}
	if wait == nil {
		switch decision.Action {
		case "placeholder":
			wait = client.send(proto.FetchFulfillRequest{RequestID: id, ResponseCode: 200, Body: []byte(placeholderImage), ResponseHeaders: []*proto.FetchHeaderEntry{
				{Name: "Content-Type", Value: "image/svg+xml"}, {Name: "Cache-Control", Value: "no-store"}, {Name: "X-Content-Type-Options", Value: "nosniff"},
			}})
		case "block":
			wait = client.send(proto.FetchFailRequest{RequestID: id, ErrorReason: proto.NetworkErrorReasonBlockedByClient})
		default:
			wait = client.send(proto.FetchContinueRequest{RequestID: id, InterceptResponse: inspect})
		}
	}
	ctx, cancel := context.WithTimeout(client.ctx, targetCallTimeout)
	defer cancel()
	if overflow {
		cancel()
	}
	err := wait(ctx)
	if err == nil && edit != nil {
		c.overrides.applied(edit)
	}
	if err != nil && !overflow && client.ctx.Err() == nil && decision.Action != "block" {
		// Never forward a request whose local response could not be delivered.
		_ = (proto.FetchFailRequest{RequestID: id, ErrorReason: proto.NetworkErrorReasonAborted}).Call(client)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil || overflow:
		s.metrics.LoadingErrors++
	case decision.Action == "placeholder":
		s.metrics.PlaceholderImages++
	case decision.Action == "block":
		s.metrics.BlockedRequests++
	}
	return err == nil && !overflow
}

func (s *running) resolveDirectStatic(client targetSession, c *loadingController, event *proto.FetchRequestPaused, diagnostics chan<- queuedDiagnostic, evidence queuedDiagnostic) {
	outcome := fetchDirectStatic(client.ctx, c.directTransport, c.policy, event.Request, event.ResourceType)
	id := event.RequestID
	switch {
	case outcome.fulfill:
		wait := client.send(proto.FetchFulfillRequest{
			RequestID:       id,
			ResponseCode:    outcome.statusCode,
			ResponseHeaders: outcome.headers,
			Body:            outcome.body,
		})
		ctx, cancel := context.WithTimeout(client.ctx, directStaticFulfillTimeout)
		err := wait(ctx)
		cancel()
		if err != nil {
			if client.ctx.Err() == nil {
				_ = (proto.FetchFailRequest{RequestID: id, ErrorReason: proto.NetworkErrorReasonAborted}).Call(client)
				s.mu.Lock()
				s.metrics.DirectStaticErrors++
				s.metrics.LoadingErrors++
				s.mu.Unlock()
			}
			return
		}
		bytesLen := int64(len(outcome.body))
		s.mu.Lock()
		s.metrics.DirectStaticRequests++
		s.metrics.DirectStaticBytes += bytesLen
		s.mu.Unlock()
		if evidence.page != "" {
			evidence.decision = domain.LoadingDecision{Action: "direct"}
			evidence.directBytes = bytesLen
			s.recordFileDecision(diagnostics, evidence)
		}
	case outcome.failClosed:
		if client.ctx.Err() == nil {
			s.mu.Lock()
			s.metrics.DirectStaticErrors++
			s.mu.Unlock()
		}
		wait := client.send(proto.FetchFailRequest{RequestID: id, ErrorReason: proto.NetworkErrorReasonBlockedByClient})
		ctx, cancel := context.WithTimeout(client.ctx, targetCallTimeout)
		_ = wait(ctx)
		cancel()
		if evidence.page != "" {
			evidence.decision = domain.LoadingDecision{}
			evidence.clearDecision = true
			s.recordFileDecision(diagnostics, evidence)
		}
	default:
		if client.ctx.Err() == nil {
			s.mu.Lock()
			s.metrics.DirectStaticErrors++
			s.mu.Unlock()
		}
		if evidence.page != "" {
			evidence.decision = domain.LoadingDecision{}
			evidence.clearDecision = true
			s.recordFileDecision(diagnostics, evidence)
		}
		wait := client.send(proto.FetchContinueRequest{RequestID: id})
		ctx, cancel := context.WithTimeout(client.ctx, targetCallTimeout)
		_ = wait(ctx)
		cancel()
	}
}

// SetPageLoading updates the session-level request policy without restarting
// the browser. Existing documents keep their parsed state; new requests and
// subsequent navigations use the new policy. Fetch patterns are reinstalled on
// every existing frame target, and an empty policy disables the interceptor.
func (r *Runtime) SetPageLoading(ctx context.Context, id string, settings *domain.PageLoading) (*domain.PageLoading, error) {
	s, err := r.get(id)
	if err != nil {
		return nil, err
	}
	if s.input.Profile.StrictProxy && settings.HasDirectStatic() {
		return nil, failure("strict_proxy_conflict", "directStatic cannot be enabled while strictProxy is true because direct static fetches bypass the assigned proxy and reveal the host IP.")
	}
	controller, err := newLoadingControllerForSession(settings, s.input.Proxy != nil, r.directStaticTransportForSession())
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	ids := map[proto.TargetSessionID]bool{}
	for targetID, t := range s.targetSessions {
		if t.included && t.info != nil && (t.info.Type == "page" || t.info.Type == "iframe") {
			ids[targetID] = true
		}
	}
	for _, p := range s.pages {
		if p != nil && p.page != nil {
			ids[p.page.SessionID] = true
		}
	}
	s.mu.Unlock()
	prev := s.currentLoading()
	// Publish the controller BEFORE enabling Fetch on any frame so an immediate
	// Fetch.requestPaused event never sees a nil controller and strands a request.
	s.setLoading(controller)
	updated := make([]proto.TargetSessionID, 0, len(ids))
	for sessionID := range ids {
		client := targetSession{s, sessionID, ctx}
		if controller != nil && len(controller.patterns) > 0 {
			if err := (proto.FetchEnable{Patterns: controller.patterns}).Call(client); err != nil {
				// Roll back controller and already-updated targets to prev.
				s.setLoading(prev)
				rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				for _, prevID := range updated {
					rc := targetSession{s, prevID, rollbackCtx}
					if prev != nil && len(prev.patterns) > 0 {
						_ = (proto.FetchEnable{Patterns: prev.patterns}).Call(rc)
					} else {
						_ = (proto.FetchDisable{}).Call(rc)
					}
				}
				cancel()
				return nil, failure("page_loading_failed", "Could not apply the updated request rules to an existing frame.")
			}
		} else {
			_ = (proto.FetchDisable{}).Call(client)
		}
		if controller != nil && controller.style != "" {
			_, _ = (proto.PageAddScriptToEvaluateOnNewDocument{WorldName: "aperture-page-styles", Source: controller.style, RunImmediately: false}).Call(client)
		}
		updated = append(updated, sessionID)
	}
	if settings == nil {
		return nil, nil
	}
	copy := *settings
	return &copy, nil
}
