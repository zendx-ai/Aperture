package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

const (
	challengeProviderBuiltin    = "built-in"
	challengePhaseDetected      = "detected"
	challengePhaseSolving       = "solving"
	challengePhaseSolved        = "solved"
	challengePhaseUnresolved    = "unresolved"
	challengeMaxFrameActions    = 3
	challengeWindow             = 2 * time.Minute
	challengeMaxWindowActions   = 12
	challengeActionSpacing      = 1200 * time.Millisecond
	challengeSettleAfterAction  = 8 * time.Second
	challengeInspectionTimeout  = 1500 * time.Millisecond
	challengeUnsupportedGrace   = 15 * time.Second
	challengeClickMaxDuration   = 850 * time.Millisecond
	challengeDragMaxDuration    = 1600 * time.Millisecond
	challengeScreenshotTimeout  = 4 * time.Second
	challengeMaxScreenshotBytes = 8 << 20
)

// challengeProfile is declarative detection metadata. Adding another
// verification family should require a new data entry, not a new solver path:
// the shared engine discovers the frame, reads its accessible affordances and
// clears it with the same click/drag/settle actions.
type challengeProfile struct {
	Kind                           string
	Label                          string
	FrameHostSuffixes              []string
	FramePathFragments             []string
	RetryPathFragments             []string
	InterstitialTitleParts         []string
	InterstitialURLParts           []string
	PassiveFramePathFragments      []string
	InterstitialResourceParts      []string
	ResponseTokenNames             []string
	ResponseCookieNames            []string
	InlineSelectors                []string
	InlineSuccessSelectors         []string
	InlineSuccessTextParts         []string
	InlineImageBackgroundSelectors []string
	InlineImagePieceSelectors      []string
	InlineImageHandleSelectors     []string
	InlineImageTrackSelectors      []string
}

var builtinChallengeProfiles = []challengeProfile{
	{
		Kind: "turnstile", Label: "Turnstile",
		FrameHostSuffixes:      []string{"challenges.cloudflare.com"},
		FramePathFragments:     []string{"/turnstile/", "/challenge-platform/"},
		RetryPathFragments:     []string{"failure_retry", "crashed_retry"},
		InterstitialTitleParts: []string{"just a moment", "performing security verification"},
		InterstitialURLParts:   []string{"__cf_chl"},
		ResponseTokenNames:     []string{"cf-turnstile-response"},
	},
	{
		Kind: "datadome", Label: "DataDome",
		FrameHostSuffixes:         []string{"captcha-delivery.com"},
		FramePathFragments:        []string{"/captcha/", "/interstitial/", "/blocker/"},
		PassiveFramePathFragments: []string{"/interstitial/"},
	},
	{
		Kind: "vercel", Label: "Vercel",
		InterstitialTitleParts: []string{"vercel security checkpoint", "we're verifying your browser", "failed to verify your browser"},
	},
	{
		Kind: "recaptcha", Label: "reCAPTCHA",
		FrameHostSuffixes:  []string{"google.com", "recaptcha.net"},
		FramePathFragments: []string{"/recaptcha/"},
		ResponseTokenNames: []string{"g-recaptcha-response"},
	},
	{
		Kind: "hcaptcha", Label: "hCaptcha",
		FrameHostSuffixes:  []string{"hcaptcha.com"},
		FramePathFragments: []string{"/captcha/", "/checkbox/"},
		ResponseTokenNames: []string{"h-captcha-response", "g-recaptcha-response"},
	},
	{
		Kind: "awswaf", Label: "AWS WAF",
		FrameHostSuffixes:         []string{"awswaf.com"},
		FramePathFragments:        []string{"/captcha", "/challenge"},
		InterstitialTitleParts:    []string{"verifying connection", "human verification", "aws waf"},
		InterstitialResourceParts: []string{"awswaf.com"},
		ResponseCookieNames:       []string{"aws-waf-token"},
	},
	{
		Kind: "geetest", Label: "GeeTest",
		FrameHostSuffixes:              []string{"geetest.com"},
		FramePathFragments:             []string{"/captcha", "/static/", "/v3/", "/v4/"},
		InlineSelectors:                []string{".geetest_box", ".geetest_panel", ".geetest_popup"},
		InlineSuccessSelectors:         []string{".geetest_lock_success", "[class*=\"geetest_lock_success\"]", ".geetest_success", ".geetest_success_animate", "[class*=\"geetest_success\"]"},
		InlineSuccessTextParts:         []string{"success", "验证成功"},
		InlineImageBackgroundSelectors: []string{".geetest_bg"},
		InlineImagePieceSelectors:      []string{".geetest_slice_bg"},
		InlineImageHandleSelectors:     []string{".geetest_btn"},
		InlineImageTrackSelectors:      []string{".geetest_track"},
	},
	{
		Kind:               "tencent",
		Label:              "Tencent Captcha",
		FrameHostSuffixes:  []string{"gtimg.com", "captcha.qq.com"},
		FramePathFragments: []string{"/static/template/", "/tcaptcha/"},
	},
	{
		Kind: "human", Label: "HUMAN",
		FrameHostSuffixes:  []string{"px-cdn.net", "px-cloud.net"},
		FramePathFragments: []string{"/captcha", "/hb/", "/px-captcha"},
		InlineSelectors:    []string{"#px-captcha", "[id*=\"px-captcha\" i]"},
	},
	{
		Kind: "arkose", Label: "Arkose",
		FrameHostSuffixes:  []string{"arkoselabs.com", "funcaptcha.com"},
		FramePathFragments: []string{"/fc/", "/fc2/"},
	},
}

type challengeSolver struct {
	s      *running
	mu     sync.Mutex
	status *domain.ChallengeState
	// attempts and actedAt are keyed by target and frame URL. A reload is a
	// fresh target; the same frame keeps a bounded three-action budget.
	attempts         map[string]int
	actedAt          map[string]time.Time
	unsupportedSince map[string]time.Time
	actions          []time.Time
	lastAction       time.Time
	lastActionDetail string
	wasInterstitial  bool
	llm              *challengeLLM
	visionTried      map[string]time.Time
	visionRuns       int
	scrolls          map[string]int
	templateTried    map[string]int
	wakeCh           chan struct{}
	cancel           context.CancelFunc
}

func newChallengeSolver(s *running) *challengeSolver {
	return &challengeSolver{
		s: s, attempts: map[string]int{}, actedAt: map[string]time.Time{}, unsupportedSince: map[string]time.Time{},
		llm: newChallengeLLMFromEnv(), visionTried: map[string]time.Time{}, scrolls: map[string]int{}, templateTried: map[string]int{},
		wakeCh: make(chan struct{}, 1),
	}
}

func (s *running) startChallengeWatcher(parent context.Context) {
	solver := s.solver
	if solver == nil || s.input.Purpose == domain.LaunchMaintenance {
		return
	}
	solver.mu.Lock()
	if solver.cancel != nil {
		solver.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(parent)
	solver.cancel = cancel
	solver.mu.Unlock()
	go solver.run(ctx)
}

func (s *running) stopChallengeWatcher() {
	if s.solver != nil {
		s.solver.stop()
	}
}

func (s *running) challengeSnapshot() *domain.ChallengeState {
	if s.solver == nil {
		return nil
	}
	return s.solver.snapshot()
}

func (solver *challengeSolver) stop() {
	solver.mu.Lock()
	cancel := solver.cancel
	solver.cancel = nil
	solver.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (solver *challengeSolver) snapshot() *domain.ChallengeState {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	return domain.CloneChallengeState(solver.status)
}

func (solver *challengeSolver) wakeFor(method string) {
	switch method {
	case "Target.attachedToTarget", "Target.detachedFromTarget", "Target.targetDestroyed", "Target.targetInfoChanged",
		"Page.frameNavigated", "Page.documentOpened", "Page.navigatedWithinDocument", "Page.domContentEventFired":
		solver.wake()
	}
}

func (solver *challengeSolver) wake() {
	select {
	case solver.wakeCh <- struct{}{}:
	default:
	}
}

func (solver *challengeSolver) run(ctx context.Context) {
	timer := time.NewTimer(350 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-solver.wakeCh:
		case <-timer.C:
		}
		solver.poll(ctx)
		delay := 2 * time.Second
		if phase := solver.phase(); phase == challengePhaseDetected || phase == challengePhaseSolving {
			delay = 220 * time.Millisecond
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(delay)
	}
}

func (solver *challengeSolver) phase() string {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.status == nil {
		return ""
	}
	return solver.status.Phase
}

func profileByKind(kind string) (challengeProfile, bool) {
	for _, profile := range builtinChallengeProfiles {
		if profile.Kind == kind {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func pathMatchesAny(path string, fragments []string) bool {
	for _, fragment := range fragments {
		if strings.Contains(path, strings.ToLower(fragment)) {
			return true
		}
	}
	return false
}

func hostMatchesSuffix(host string, suffixes []string) bool {
	for _, suffix := range suffixes {
		suffix = strings.ToLower(suffix)
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (solver *challengeSolver) trustedTestOrigin(origin string) bool {
	return solver.s != nil && solver.s.runtime != nil && solver.s.runtime.challengeTestOrigins[origin]
}

func (solver *challengeSolver) profileForFrameURL(raw string) (challengeProfile, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return challengeProfile{}, false
	}
	host := strings.ToLower(parsed.Hostname())
	origin := strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
	path := strings.ToLower(parsed.Path)
	testOrigin := solver.trustedTestOrigin(origin)
	for _, profile := range builtinChallengeProfiles {
		if !testOrigin && (!strings.EqualFold(parsed.Scheme, "https") || !hostMatchesSuffix(host, profile.FrameHostSuffixes)) {
			continue
		}
		if pathMatchesAny(path, profile.FramePathFragments) {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func (solver *challengeSolver) profileForInterstitial(info *proto.TargetTargetInfo) (challengeProfile, bool) {
	if info == nil {
		return challengeProfile{}, false
	}
	title := strings.ToLower(strings.TrimSpace(info.Title))
	rawURL := strings.ToLower(info.URL)
	for _, profile := range builtinChallengeProfiles {
		if pathMatchesAny(title, profile.InterstitialTitleParts) || pathMatchesAny(rawURL, profile.InterstitialURLParts) {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func profileInterstitial(profile challengeProfile, info *proto.TargetTargetInfo) bool {
	if info == nil {
		return false
	}
	title := strings.ToLower(strings.TrimSpace(info.Title))
	rawURL := strings.ToLower(info.URL)
	return pathMatchesAny(title, profile.InterstitialTitleParts) || pathMatchesAny(rawURL, profile.InterstitialURLParts)
}

func (solver *challengeSolver) pageResourceText(ctx context.Context, p *pageState) string {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return ""
	}
	expression := `function(){return [...document.scripts].map(s=>s.src||"").join("\n").toLowerCase()}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	if err != nil || value == nil {
		return ""
	}
	return value.Value.Str()
}

func (solver *challengeSolver) profileForPageChallenge(ctx context.Context, p *pageState, info *proto.TargetTargetInfo) (challengeProfile, bool) {
	if profile, ok := solver.profileForInterstitial(info); ok {
		return profile, true
	}
	resources := solver.pageResourceText(ctx, p)
	if resources == "" {
		return challengeProfile{}, false
	}
	for _, profile := range builtinChallengeProfiles {
		if pathMatchesAny(resources, profile.InterstitialResourceParts) {
			return profile, true
		}
	}
	return challengeProfile{}, false
}

func (solver *challengeSolver) pageMatchesPassiveProfile(ctx context.Context, p *pageState, info *proto.TargetTargetInfo, profile challengeProfile) bool {
	if profileInterstitial(profile, info) {
		return true
	}
	if len(profile.InterstitialResourceParts) == 0 {
		return false
	}
	return pathMatchesAny(solver.pageResourceText(ctx, p), profile.InterstitialResourceParts)
}

func profilePassiveFrame(profile challengeProfile, raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return pathMatchesAny(strings.ToLower(parsed.Path), profile.PassiveFramePathFragments)
}

func isRetryFrame(profile challengeProfile, raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return pathMatchesAny(strings.ToLower(parsed.Path), profile.RetryPathFragments)
}

type challengeFrameCandidate struct {
	targetID     proto.TargetTargetID
	sessionID    proto.TargetSessionID
	parentTarget proto.TargetTargetID
	parent       proto.TargetSessionID
	page         *pageState
	url          string
	profile      challengeProfile
	visibility   int
	inline       bool
}

func (solver *challengeSolver) poll(ctx context.Context) {
	s := solver.s
	if s == nil || ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	stopping := s.stopping
	s.mu.Unlock()
	if stopping || s.controllerKind() == "external" || s.controllerKind() == "attention" {
		return
	}
	if err := s.checkDialog(); err != nil {
		return
	}
	p, err := s.current("")
	if err != nil {
		return
	}
	candidates, err := solver.findAllFrames(ctx, p)
	if err != nil {
		return
	}
	if len(candidates) == 0 {
		if inline, ok := solver.findInlineCandidate(ctx, p); ok {
			candidates = []challengeFrameCandidate{inline}
		} else {
			solver.handleNoFrame(ctx, p)
			return
		}
	}
	candidate := candidates[0]
	for _, possible := range candidates {
		if !isRetryFrame(possible.profile, possible.url) {
			candidate = possible
			break
		}
	}
	if candidate.inline {
		pageInfo, _ := p.page.Context(ctx).Info()
		pageOrigin, frameOrigin := originOf(candidate.url), originOf(candidate.url)
		if pageInfo != nil {
			if origin := originOf(pageInfo.URL); origin != "" {
				pageOrigin, frameOrigin = origin, origin
			}
		}
		if solver.inlineSuccess(ctx, p, candidate.profile) {
			solver.markSolved(candidate.profile, pageOrigin, frameOrigin, candidate.profile.Label+" reported verification success.")
			return
		}
		if solver.tryImageTemplateSlider(ctx, p, candidate, pageOrigin, frameOrigin) {
			return
		}
		key := solver.visionKey(p, candidate.profile)
		if solver.trySolveWithVision(ctx, p, candidate, pageOrigin, frameOrigin, false) {
			return
		}
		if !solver.visionAlreadyTried(key) {
			solver.markUnresolved(candidate.profile, pageOrigin, frameOrigin, "Configured BYOK LLM budget is unavailable for the inline "+candidate.profile.Label+" challenge.")
		}
		return
	}
	if candidate.parentTarget != p.page.TargetID {
		return
	}
	if isRetryFrame(candidate.profile, candidate.url) {
		solver.setPending(p, candidate.url, candidate.profile, "The verification frame is recovering; waiting for a fresh challenge.")
		return
	}
	observation, frameID, err := solver.inspectFrame(ctx, candidate)
	if err != nil {
		solver.setPending(p, candidate.url, candidate.profile, "Waiting for the verification frame to become ready.")
		return
	}
	pageInfo, infoErr := p.page.Context(ctx).Info()
	pageOrigin := originOf(candidate.url)
	frameOrigin := originOf(candidate.url)
	if infoErr == nil && pageInfo != nil {
		if origin := originOf(pageInfo.URL); origin != "" {
			pageOrigin = origin
		}
	}
	interstitial := profileInterstitial(candidate.profile, pageInfo) || profilePassiveFrame(candidate.profile, candidate.url)
	visionFallback := func() bool {
		if solver.llm == nil {
			return false
		}
		if solver.trySolveWithVision(ctx, p, candidate, pageOrigin, frameOrigin, interstitial) {
			return true
		}
		return solver.visionAlreadyTried(solver.visionKey(p, candidate.profile))
	}
	key := candidateKey(candidate)
	if observation.Success || (observation.Height > 0 && solver.wasActed(key) && solver.hasResponseToken(ctx, p, candidate.profile)) {
		solver.markSolved(candidate.profile, pageOrigin, frameOrigin, candidate.profile.Label+" reported verification success.")
		return
	}
	if observation.Width < 1 || observation.Height < 1 {
		solver.setPending(p, candidate.url, candidate.profile, "Waiting for the visible "+candidate.profile.Label+" verification surface.")
		return
	}
	if observation.Ready != "complete" {
		solver.setPending(p, candidate.url, candidate.profile, "Waiting for the "+candidate.profile.Label+" interaction controls to finish loading.")
		return
	}
	if solver.llm != nil && solver.visionCandidate(candidates) && visionFallback() {
		return
	}
	actionKind := ""
	if observation.Hold != nil {
		actionKind = "hold"
	} else if observation.Drag != nil {
		actionKind = "drag"
	} else if observation.Click != nil {
		actionKind = "click"
	}
	if actionKind == "" {
		if visionFallback() {
			return
		}
		solver.mu.Lock()
		started, existed := solver.unsupportedSince[key]
		if !existed {
			started = time.Now()
			solver.unsupportedSince[key] = started
		}
		solver.mu.Unlock()
		if observation.Failure || time.Since(started) >= challengeUnsupportedGrace {
			solver.markUnresolved(candidate.profile, pageOrigin, frameOrigin, candidate.profile.Label+" exposed no supported click or slider interaction.")
		} else {
			solver.setPending(p, candidate.url, candidate.profile, candidate.profile.Label+" is visible; waiting for a supported verification control.")
		}
		return
	}
	solver.mu.Lock()
	delete(solver.unsupportedSince, key)
	solver.mu.Unlock()

	actions, lastAction, withinWindow := solver.actionAllowance(key)
	if actions >= challengeMaxFrameActions {
		if visionFallback() {
			return
		}
		if lastAction.IsZero() || time.Since(lastAction) >= challengeSettleAfterAction {
			solver.markUnresolved(candidate.profile, pageOrigin, frameOrigin, candidate.profile.Label+" did not confirm success after the bounded frame actions.")
		} else {
			solver.setSolving(candidate.profile, pageOrigin, frameOrigin, "Waiting for "+candidate.profile.Label+" to confirm the interaction.")
		}
		return
	}
	if !withinWindow {
		if visionFallback() {
			return
		}
		solver.markUnresolved(candidate.profile, pageOrigin, frameOrigin, "Automatic verification actions reached the session budget; retry after the challenge window.")
		return
	}
	if !lastAction.IsZero() {
		elapsed := time.Since(lastAction)
		if elapsed < challengeActionSpacing {
			solver.setSolving(candidate.profile, pageOrigin, frameOrigin, "Waiting for "+candidate.profile.Label+" to process the interaction.")
			return
		}
		if elapsed < challengeSettleAfterAction {
			solver.setSolving(candidate.profile, pageOrigin, frameOrigin, "Waiting for "+candidate.profile.Label+" to confirm the interaction.")
			return
		}
	}
	offset, viewport, err := solver.frameOffset(ctx, p, candidate, frameID, observation.Width, observation.Height)
	if err != nil {
		solver.setPending(p, candidate.url, candidate.profile, "The verification control moved or is outside the visible page.")
		return
	}
	var clickPlan, holdPlan point
	var dragPlan challengeDragPlan
	holdDuration := time.Duration(0)
	detail := ""
	if actionKind == "hold" {
		holdPlan = point{offset.x + observation.Hold.X, offset.y + observation.Hold.Y}
		if !viewport.contains(holdPlan) {
			if solver.tryScrollFrameIntoView(ctx, key, candidate, frameID) {
				solver.setPending(p, candidate.url, candidate.profile, "Scrolled the "+candidate.profile.Label+" press-and-hold control into view.")
				return
			}
			solver.setPending(p, candidate.url, candidate.profile, "The press-and-hold control is outside the visible viewport.")
			return
		}
		holdDuration = time.Duration(6500+variable(0, 1500)) * time.Millisecond
		detail = fmt.Sprintf("Held the %s verification control for %.1f seconds with trusted pointer input.", candidate.profile.Label, holdDuration.Seconds())
	} else if actionKind == "drag" {
		plan, ok, reason := solver.buildDragPlan(ctx, p, offset, viewport, candidate, observation)
		if !ok {
			if strings.Contains(reason, "outside the visible viewport") && solver.tryScrollFrameIntoView(ctx, key, candidate, frameID) {
				reason = "Scrolled the " + candidate.profile.Label + " verification surface into view; waiting for its slider."
			}
			solver.setPending(p, candidate.url, candidate.profile, reason)
			return
		}
		dragPlan = plan
		detail = plan.Detail
	} else {
		clickPlan = point{offset.x + observation.Click.X, offset.y + observation.Click.Y}
		if !viewport.contains(clickPlan) {
			if solver.tryScrollFrameIntoView(ctx, key, candidate, frameID) {
				solver.setPending(p, candidate.url, candidate.profile, "Scrolled the "+candidate.profile.Label+" verification surface into view; waiting for its control.")
				return
			}
			solver.setPending(p, candidate.url, candidate.profile, "The verification control is outside the visible viewport.")
			return
		}
		detail = "Clicked the " + candidate.profile.Label + " verification control with trusted pointer input."
	}
	revision := p.rev()
	record := func() {
		solver.recordAttempt(key, candidate.profile, pageOrigin, frameOrigin, interstitial, detail)
	}
	if actionKind == "hold" {
		_, err = solver.moveAndHold(ctx, p, revision, holdPlan, holdDuration, record)
	} else if actionKind == "drag" {
		_, err = solver.moveAndDrag(ctx, p, revision, dragPlan, record)
	} else {
		_, err = solver.moveAndClick(ctx, p, revision, clickPlan, record)
	}
	if err != nil {
		if errors.Is(err, errChallengeFrameMoved) || ctx.Err() != nil {
			return
		}
		if solver.wasActed(key) {
			solver.setUnresolvedIfNotSolved(candidate.profile, pageOrigin, frameOrigin, "The automatic verification gesture did not finish cleanly.")
		} else {
			solver.setPending(p, candidate.url, candidate.profile, "The automatic verification gesture could not be dispatched.")
		}
	}
}

func (solver *challengeSolver) findAllFrames(ctx context.Context, p *pageState) ([]challengeFrameCandidate, error) {
	s := solver.s
	list, err := (proto.TargetGetTargets{}).Call(s.browser.Context(ctx))
	if err != nil {
		return nil, err
	}
	var candidates []challengeFrameCandidate
	seen := map[string]bool{}
	s.mu.Lock()
	for _, info := range list.TargetInfos {
		if info.Type != "iframe" {
			continue
		}
		profile, ok := solver.profileForFrameURL(info.URL)
		if !ok {
			continue
		}
		tracked := s.targets[info.TargetID]
		if tracked == nil || !tracked.included || tracked.session == "" {
			continue
		}
		parent := s.targetSessions[tracked.parent]
		if parent == nil || parent.info == nil || parent.info.Type != proto.TargetTargetInfoTypePage || parent.info.TargetID != p.page.TargetID {
			continue
		}
		seen[string(info.TargetID)] = true
		candidates = append(candidates, challengeFrameCandidate{targetID: info.TargetID, sessionID: tracked.session, parentTarget: parent.info.TargetID, parent: tracked.parent, page: p, url: info.URL, profile: profile})
	}
	s.mu.Unlock()
	// Same-process child frames have no separate iframe target. Page.getFrameTree
	// exposes their frame IDs in the owning page session so the same capability
	// probe and point conversion still apply.
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err == nil && tree != nil && tree.FrameTree != nil && tree.FrameTree.Frame != nil {
		var visit func(children []*proto.PageFrameTree)
		visit = func(children []*proto.PageFrameTree) {
			for _, child := range children {
				if child == nil || child.Frame == nil || seen[string(child.Frame.ID)] {
					continue
				}
				if profile, ok := solver.profileForFrameURL(child.Frame.URL); ok {
					candidates = append(candidates, challengeFrameCandidate{
						targetID: proto.TargetTargetID(child.Frame.ID), sessionID: p.page.SessionID,
						parentTarget: p.page.TargetID, parent: p.page.SessionID, page: p, url: child.Frame.URL, profile: profile,
					})
				}
				visit(child.ChildFrames)
			}
		}
		visit(tree.FrameTree.ChildFrames)
	}
	return solver.rankFrameCandidates(ctx, p, candidates), nil
}

func visibleInlineExpression(selectors []string) string {
	encoded, _ := json.Marshal(selectors)
	return `function(){const sels=` + string(encoded) + `;for(const s of sels){for(const el of document.querySelectorAll(s)){const r=el.getBoundingClientRect();const st=getComputedStyle(el);if(r.width>=120&&r.height>=80&&st.display!=="none"&&st.visibility!=="hidden"&&parseFloat(st.opacity||"1")>0&&r.bottom>0&&r.top<innerHeight&&r.right>0&&r.left<innerWidth)return true;}}return false;}`
}

func (solver *challengeSolver) findInlineCandidate(ctx context.Context, p *pageState) (challengeFrameCandidate, bool) {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return challengeFrameCandidate{}, false
	}
	info, err := p.page.Context(ctx).Info()
	if err != nil || info == nil {
		return challengeFrameCandidate{}, false
	}
	for _, profile := range builtinChallengeProfiles {
		if len(profile.InlineSelectors) == 0 {
			continue
		}
		value, _, evalErr := p.evalOnDocument(ctx, doc, visibleInlineExpression(profile.InlineSelectors), nil, true)
		if evalErr != nil || value == nil || !value.Value.Bool() {
			continue
		}
		tree, treeErr := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
		if treeErr != nil || tree == nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
			continue
		}
		return challengeFrameCandidate{
			targetID: proto.TargetTargetID(tree.FrameTree.Frame.ID), sessionID: p.page.SessionID,
			parentTarget: p.page.TargetID, parent: p.page.SessionID, page: p, url: info.URL, profile: profile, visibility: 3, inline: true,
		}, true
	}
	return challengeFrameCandidate{}, false
}

func (solver *challengeSolver) inlineRect(ctx context.Context, p *pageState, profile challengeProfile) (challengeLLMViewport, bool) {
	if len(profile.InlineSelectors) == 0 {
		return challengeLLMViewport{}, false
	}
	doc, err := p.topDocument(ctx)
	if err != nil {
		return challengeLLMViewport{}, false
	}
	encoded, _ := json.Marshal(profile.InlineSelectors)
	expression := `function(){const sels=` + string(encoded) + `;let best=null,area=0;for(const s of sels){for(const el of document.querySelectorAll(s)){const r=el.getBoundingClientRect();const st=getComputedStyle(el);if(r.width<120||r.height<80||st.display==="none"||st.visibility==="hidden"||parseFloat(st.opacity||"1")<=0||r.bottom<=0||r.top>=innerHeight||r.right<=0||r.left>=innerWidth)continue;const a=r.width*r.height;if(a>area){area=a;best=[r.left,r.top,r.width,r.height];}}}return best?JSON.stringify(best):"";}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	if err != nil || value == nil {
		return challengeLLMViewport{}, false
	}
	var rect []float64
	if err := json.Unmarshal([]byte(value.Value.Str()), &rect); err != nil || len(rect) != 4 || rect[2] <= 0 || rect[3] <= 0 {
		return challengeLLMViewport{}, false
	}
	full, err := fullLLMViewport(ctx, p)
	if err != nil {
		return challengeLLMViewport{}, false
	}
	left := math.Max(0, rect[0]-8)
	top := math.Max(0, rect[1]-8)
	right := math.Min(full.width, rect[0]+rect[2]+8)
	bottom := math.Min(full.height, rect[1]+rect[3]+8)
	if right-left < 48 || bottom-top < 32 {
		return challengeLLMViewport{}, false
	}
	return challengeLLMViewport{left: left, top: top, width: right - left, height: bottom - top}, true
}

func (solver *challengeSolver) inlineSuccess(ctx context.Context, p *pageState, profile challengeProfile) bool {
	if len(profile.InlineSuccessSelectors) == 0 && len(profile.InlineSuccessTextParts) == 0 {
		return false
	}
	doc, err := p.topDocument(ctx)
	if err != nil {
		return false
	}
	selectors, _ := json.Marshal(profile.InlineSuccessSelectors)
	parts, _ := json.Marshal(profile.InlineSuccessTextParts)
	roots, _ := json.Marshal(profile.InlineSelectors)
	expression := `function(){const sels=` + string(selectors) + `;const parts=` + string(parts) + `;const roots=` + string(roots) + `;const visible=el=>{const r=el.getBoundingClientRect();const st=getComputedStyle(el);return r.width>1&&r.height>1&&st.display!=="none"&&st.visibility!=="hidden"&&parseFloat(st.opacity||"1")>0;};for(const s of sels){for(const el of document.querySelectorAll(s)){if(visible(el))return true;}}for(const s of roots){for(const root of document.querySelectorAll(s)){if(!visible(root))continue;const text=(root.innerText||"").toLowerCase();if(parts.some(p=>text.includes(p.toLowerCase())))return true;}}return false;}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	return err == nil && value != nil && value.Value.Bool()
}

func (solver *challengeSolver) rankFrameCandidates(ctx context.Context, p *pageState, candidates []challengeFrameCandidate) []challengeFrameCandidate {
	if len(candidates) == 0 {
		return candidates
	}
	width, height := 1440.0, 900.0
	if metrics, err := (proto.PageGetLayoutMetrics{}).Call(p.page.Context(ctx)); err == nil && metrics != nil && metrics.CSSLayoutViewport != nil {
		width, height = float64(metrics.CSSLayoutViewport.ClientWidth), float64(metrics.CSSLayoutViewport.ClientHeight)
	}
	type ranked struct {
		candidate challengeFrameCandidate
		score     int
		order     int
	}
	items := make([]ranked, len(candidates))
	for i, candidate := range candidates {
		score := 0
		parent := targetSession{solver.s, candidate.parent, ctx}
		if owner, err := (proto.DOMGetFrameOwner{FrameID: proto.PageFrameID(candidate.targetID)}).Call(parent); err == nil && owner != nil && owner.BackendNodeID != 0 {
			if box, boxErr := (proto.DOMGetBoxModel{BackendNodeID: owner.BackendNodeID}).Call(parent); boxErr == nil && box.Model != nil && len(box.Model.Content) == 8 {
				q := box.Model.Content
				w, h := q[2]-q[0], q[7]-q[1]
				if w > 0 && h > 0 {
					score = 1
					if q[0] > -5000 && q[1] > -5000 && q[0] < 5000 && q[1] < 5000 {
						score = 2
						if q[0]+w > 0 && q[1]+h > 0 && q[0] < width && q[1] < height {
							score = 3
						}
					}
				}
			}
		}
		candidate.visibility = score
		candidates[i] = candidate
		items[i] = ranked{candidate: candidate, score: score, order: i}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].score > items[j].score })
	rankedCandidates := make([]challengeFrameCandidate, len(items))
	for i, item := range items {
		rankedCandidates[i] = item.candidate
	}
	return rankedCandidates
}

func (solver *challengeSolver) inspectFrame(ctx context.Context, candidate challengeFrameCandidate) (challengeObservation, proto.PageFrameID, error) {
	var observation challengeObservation
	callCtx, cancel := context.WithTimeout(ctx, challengeInspectionTimeout)
	defer cancel()
	client := targetSession{solver.s, candidate.sessionID, callCtx}
	frameID := proto.PageFrameID(candidate.targetID)
	world, err := (proto.PageCreateIsolatedWorld{FrameID: frameID, WorldName: "aperture-challenge"}).Call(client)
	if err != nil {
		tree, treeErr := (proto.PageGetFrameTree{}).Call(client)
		if treeErr != nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
			return observation, frameID, err
		}
		frameID = tree.FrameTree.Frame.ID
		world, err = (proto.PageCreateIsolatedWorld{FrameID: frameID, WorldName: "aperture-challenge"}).Call(client)
		if err != nil {
			return observation, frameID, err
		}
	}
	result, err := (proto.RuntimeEvaluate{Expression: challengeInspectionScript, ContextID: world.ExecutionContextID, ReturnByValue: true}).Call(client)
	if err != nil {
		return observation, frameID, err
	}
	if result.ExceptionDetails != nil || result.Result == nil {
		return observation, frameID, errors.New("challenge frame inspection failed")
	}
	if err := json.Unmarshal([]byte(result.Result.Value.Str()), &observation); err != nil {
		return observation, frameID, err
	}
	return observation, frameID, nil
}

type challengeClick struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Label string  `json:"label"`
}

type challengeRect struct {
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type challengeDragObservation struct {
	Handle challengeRect   `json:"handle"`
	Track  challengeRect   `json:"track"`
	Target *challengeClick `json:"target"`
	Panel  *challengeRect  `json:"panel"`
	Label  string          `json:"label"`
}

type challengeObservation struct {
	Title   string                    `json:"title"`
	Ready   string                    `json:"ready"`
	Text    string                    `json:"text"`
	Width   float64                   `json:"width"`
	Height  float64                   `json:"height"`
	Success bool                      `json:"success"`
	Failure bool                      `json:"failure"`
	Click   *challengeClick           `json:"click"`
	Hold    *challengeClick           `json:"hold"`
	Drag    *challengeDragObservation `json:"drag"`
}

// challengeInspectionScript is intentionally capability-based. It reports
// visible verification state, a labelled click control, or a draggable handle
// with its track/target/visual panel. It contains no site or vendor selectors.
const challengeInspectionScript = `(function(){
 const width=Math.max(0,innerWidth||0),height=Math.max(0,innerHeight||0);
 const clean=value=>String(value||"").replace(/\s+/g," ").trim();
 const out={title:clean(document.title),ready:document.readyState,text:"",width:width,height:height,success:false,failure:false,click:null,hold:null,drag:null};
 const body=document.body;
 if(!body)return JSON.stringify(out);
 out.text=clean(body.innerText).slice(0,600);
 if(/\b(success|solved|verified|passed)\b|验证成功|已验证|通过验证/i.test(out.text)){out.success=true;}
 if(/\b(failed|failure|incorrect|not correct|error|blocked|denied)\b|验证失败|不正确|拒绝访问/i.test(out.text)){out.failure=true;}
 const rectOf=el=>{
  if(!el||!el.isConnected)return null;
  const r=el.getBoundingClientRect(),s=getComputedStyle(el);
  if(r.width<1||r.height<1||s.display==="none"||s.visibility==="hidden"||parseFloat(s.opacity||"1")<=0.05)return null;
  return {left:r.left,top:r.top,width:r.width,height:r.height,right:r.right,bottom:r.bottom,cx:r.left+r.width/2,cy:r.top+r.height/2};
 };
 for(const el of document.querySelectorAll('[class*="success" i],[class*="solved" i],[class*="passed" i],[data-result="success" i],[data-state="success" i],[data-status="success" i]')){if(rectOf(el)){out.success=true;break;}}
 for(const el of document.querySelectorAll('input[type="checkbox"]:checked,[role="checkbox"][aria-checked="true"],[role="switch"][aria-checked="true"]')){if(rectOf(el)){out.success=true;break;}}
 let handle=null;
 for(const el of document.querySelectorAll('*')){
  const tag=el.tagName;if(tag==='SCRIPT'||tag==='STYLE'||tag==='NOSCRIPT'||tag==='META'||tag==='LINK'||tag==='HEAD')continue;
  const r=rectOf(el);if(!r)continue;
  const role=(el.getAttribute('role')||'').toLowerCase();
  const isRange=el.matches('input[type="range"]');
  const css=getComputedStyle(el);
  let score=0;
  if(role==='slider'||isRange)score+=12;
  if(el.draggable===true||el.getAttribute('draggable')==='true')score+=5;
  const cursor=css.cursor||"";
  if(/(^|[-_ ])(grab|grabbing)([-_ ]|$)/i.test(cursor))score+=8;
  const tokens=clean([el.id,typeof el.className==='string'?el.className:'',el.getAttribute('aria-label'),el.getAttribute('title'),el.getAttribute('data-testid')].filter(Boolean).join(' '));
  if(/(^|[^a-z])(slider|handle|knob|thumb|drag)([^a-z]|$)/i.test(tokens))score+=3;
  if(/(container|target|mask|text|icon|track|rail|background|puzzle|wrapper|label)/i.test(tokens)&&role!=='slider'&&!isRange&&!/grab|grabbing/i.test(cursor))score-=6;
  let hr=r;
  const rangeLike=isRange||(role==='slider'&&r.width>r.height*2.5&&r.width<=900);
  if(rangeLike){
   const min=Number(el.min||0),max=Number(el.max||100),val=Number(el.value||0);
   const ratio=max>min?Math.min(1,Math.max(0,(val-min)/(max-min))):0;
   const thumbW=Math.min(28,Math.max(14,r.height));
   const left=r.left+(r.width-thumbW)*ratio;
   hr={left:left,top:r.top,width:thumbW,height:r.height,right:left+thumbW,bottom:r.bottom,cx:left+thumbW/2,cy:r.cy};
  }
  if(hr.width<14||hr.height<12||hr.width>220||hr.height>180)continue;
  if(!handle||score>handle.score||(score===handle.score&&hr.width*hr.height<handle.rect.width*handle.rect.height)){handle={el:el,rect:hr,score:score,range:rangeLike};}
 }
 if(handle&&handle.score>0){
  let trackEl=handle.el,trackRect=null;
  if(handle.range){trackRect=rectOf(handle.el);}
  else{
   for(let depth=0,a=handle.el.parentElement;a&&depth<5;a=a.parentElement,depth++){
    const ar=rectOf(a);if(!ar)continue;
    if(ar.width>=handle.rect.width*1.8&&ar.width<=1200&&ar.height>=handle.rect.height*0.65&&ar.height<=Math.max(handle.rect.height*3.6,96)){trackEl=a;trackRect=ar;break;}
   }
  }
  if(trackRect){
   let target=null;
   if(!handle.range&&trackEl){
    for(const el of trackEl.querySelectorAll('*')){
     if(el===handle.el||handle.el.contains(el)||el.contains(handle.el))continue;
     const er=rectOf(el);if(!er||er.width<8||er.height<8)continue;
     const txt=clean([el.id,typeof el.className==='string'?el.className:'',el.getAttribute('aria-label'),el.getAttribute('title')].filter(Boolean).join(' '));
     if(!/(target|slot|goal|dest|end)([^a-z]|$)/i.test(txt))continue;
     if(er.cx<=handle.rect.cx+4)continue;
     if(!target||er.cx<target.x)target={x:er.cx,y:er.cy};
    }
   }
   let panel=null;
   if(!target){
    let scope=trackEl;for(let k=0;k<5&&scope.parentElement;k++)scope=scope.parentElement;
    const nodes=scope?scope.querySelectorAll('canvas,img,[style*="background-image"],[class*="puzzle" i],[class*="image" i],[class*="background" i]'):[];
    for(const el of nodes){
     const er=rectOf(el);if(!er||er.width<trackRect.width*0.8||er.width>trackRect.width*1.8||er.height<30||er.height>trackRect.width*1.2)continue;
     if(er.bottom>trackRect.top+2)continue;
     if(!panel||er.width*er.height>panel.width*panel.height)panel={left:er.left,top:er.top,width:er.width,height:er.height};
    }
   }
   out.drag={handle:{left:handle.rect.left,top:handle.rect.top,width:handle.rect.width,height:handle.rect.height},track:{left:trackRect.left,top:trackRect.top,width:trackRect.width,height:trackRect.height},target:target,panel:panel,label:clean(handle.el.getAttribute('aria-label')||handle.el.getAttribute('title')||"slider")};
  }
 }
 if(!out.drag){
  const holdPattern=/(press\s*&\s*hold|press\s+and\s+hold|hold\s+to\s+(confirm|verify|continue|prove)|按住|长按)/i;
  const holdNegative=/(cancel|close|feedback|support|privacy|terms|reload|refresh|try again|dismiss|关闭|取消|重试|刷新)/i;
  let holdBest=null;
  for(const el of document.querySelectorAll('button,[role="button"],input[type="button"],input[type="submit"],canvas,[id*="captcha" i],[class*="captcha" i]')){
   const r=rectOf(el);if(!r||r.width<8||r.height<8||el.disabled||el.getAttribute('aria-disabled')==='true')continue;
   const label=clean([el.getAttribute('aria-label'),el.getAttribute('title'),el.innerText,el.value].filter(Boolean).join(' ')).slice(0,160);
   if(!holdPattern.test(label)||holdNegative.test(label))continue;
   const score=(el.matches('button,[role="button"],input')?3:0)+(r.width*r.height<200000?2:0);
   if(!holdBest||score>holdBest.score)holdBest={score:score,x:r.cx,y:r.cy,label:label};
  }
  if(holdBest)out.hold={x:holdBest.x,y:holdBest.y,label:holdBest.label};
 }
 if(!out.drag&&!out.hold){
  const positive=/(verify|verification|human|robot|security|confirm|continue|proceed|check|start|slide|drag|hold|press|验证|确认|继续|真人|人类|安全)/i;
  const negative=/(cancel|close|feedback|contact|support|privacy|term|policy|reload|refresh|retry|try again|audio|listen|language|help|more info|dismiss|decline|拒绝|关闭|重试|刷新|联系|隐私|音频|帮助)/i;
  let best=null;
  for(const el of document.querySelectorAll('button,input[type="checkbox"],input[type="button"],input[type="submit"],[role="checkbox"],[role="button"],[role="switch"]')){
   const r=rectOf(el);if(!r||r.width<8||r.height<8)continue;
   if(el.disabled||el.getAttribute('aria-disabled')==='true')continue;
   const label=clean([el.getAttribute('aria-label'),el.getAttribute('title'),el.innerText,el.value].filter(Boolean).join(' ')).slice(0,140);
   if(negative.test(label))continue;
   let score=0;
   if(el.matches('input[type="checkbox"],[role="checkbox"],[role="switch"]'))score+=5;
   if(positive.test(label))score+=4;
   if(el.matches('button,input[type="submit"],input[type="button"],[role="button"]'))score+=1;
   if(score<4)continue;
   if(!best||score>best.score)best={score:score,x:r.cx,y:r.cy,label:label};
  }
  if(best)out.click={x:best.x,y:best.y,label:best.label};
  if(!out.click&&!out.success&&width>=120&&width<=700&&height>=24&&height<=180){out.click={x:Math.min(32,width/2),y:height/2,label:"compact verification area"};}
 }
 return JSON.stringify(out);
})()`

type challengeViewport struct {
	left, top, right, bottom float64
}

func (viewport challengeViewport) contains(value point) bool {
	return value.x >= viewport.left && value.x < viewport.right && value.y >= viewport.top && value.y < viewport.bottom
}

func (solver *challengeSolver) frameOffset(ctx context.Context, p *pageState, candidate challengeFrameCandidate, frameID proto.PageFrameID, innerWidth, innerHeight float64) (point, challengeViewport, error) {
	parent := targetSession{solver.s, candidate.parent, ctx}
	owner, err := (proto.DOMGetFrameOwner{FrameID: frameID}).Call(parent)
	if err != nil && owner == nil {
		return point{}, challengeViewport{}, err
	}
	if owner == nil || owner.BackendNodeID == 0 {
		return point{}, challengeViewport{}, errors.New("frame owner unavailable")
	}
	box, err := (proto.DOMGetBoxModel{BackendNodeID: owner.BackendNodeID}).Call(parent)
	if err != nil || box.Model == nil || len(box.Model.Content) != 8 {
		return point{}, challengeViewport{}, errors.New("frame layout unavailable")
	}
	q := box.Model.Content
	if innerWidth <= 0 || innerHeight <= 0 ||
		math.Abs(q[2]-q[0]-innerWidth) > 1.5 || math.Abs(q[7]-q[1]-innerHeight) > 1.5 ||
		math.Abs(q[3]-q[1]) > 1.5 || math.Abs(q[6]-q[0]) > 1.5 ||
		math.Abs(q[4]-q[2]) > 1.5 || math.Abs(q[5]-q[7]) > 1.5 {
		return point{}, challengeViewport{}, errors.New("frame is scaled or transformed")
	}
	metrics, err := (proto.PageGetLayoutMetrics{}).Call(p.page.Context(ctx))
	if err != nil || metrics == nil || metrics.CSSLayoutViewport == nil {
		return point{}, challengeViewport{}, errors.New("page viewport unavailable")
	}
	viewport := metrics.CSSLayoutViewport
	// DOM.getBoxModel reports viewport-relative quads; keep the visible bounds in
	// the same coordinate space so scrolling an offscreen frame does not move
	// the target outside an imaginary page-offset viewport.
	return point{q[0], q[1]}, challengeViewport{
		left: 0, top: 0,
		right: float64(viewport.ClientWidth), bottom: float64(viewport.ClientHeight),
	}, nil
}

func (solver *challengeSolver) tryScrollFrameIntoView(ctx context.Context, key string, candidate challengeFrameCandidate, frameID proto.PageFrameID) bool {
	solver.mu.Lock()
	attempts := solver.scrolls[key]
	if attempts >= 2 {
		solver.mu.Unlock()
		return false
	}
	solver.scrolls[key] = attempts + 1
	solver.mu.Unlock()
	parent := targetSession{solver.s, candidate.parent, ctx}
	owner, err := (proto.DOMGetFrameOwner{FrameID: frameID}).Call(parent)
	if err != nil || owner == nil || owner.BackendNodeID == 0 {
		return false
	}
	if err := (proto.DOMScrollIntoViewIfNeeded{BackendNodeID: owner.BackendNodeID}).Call(parent); err != nil {
		return false
	}
	return true
}

type challengeDragPlan struct {
	Start, End point
	Detail     string
}

func (solver *challengeSolver) buildDragPlan(ctx context.Context, p *pageState, offset point, viewport challengeViewport, candidate challengeFrameCandidate, observation challengeObservation) (challengeDragPlan, bool, string) {
	drag := observation.Drag
	if drag == nil {
		return challengeDragPlan{}, false, "No slider target was identified."
	}
	handle, track := drag.Handle, drag.Track
	if handle.Width < 8 || handle.Height < 8 || track.Width < handle.Width*1.2 || track.Height < 8 {
		return challengeDragPlan{}, false, "The slider geometry is not usable yet."
	}
	start := point{offset.x + handle.Left + handle.Width/2, offset.y + handle.Top + handle.Height/2}
	minCenter := offset.x + track.Left + handle.Width/2
	maxCenter := offset.x + track.Left + track.Width - handle.Width/2
	end := point{maxCenter, start.y}
	detail := "Dragged the " + candidate.profile.Label + " slider handle toward the end of its track with trusted pointer input."
	if drag.Target != nil {
		end = point{offset.x + drag.Target.X, offset.y + drag.Target.Y}
		detail = "Dragged the " + candidate.profile.Label + " slider handle to the visible target with trusted pointer input."
	} else if drag.Panel != nil {
		panel := *drag.Panel
		if panel.Width < 16 || panel.Height < 8 {
			return challengeDragPlan{}, false, "The visual verification panel is too small to inspect."
		}
		clip := &proto.PageViewport{X: offset.x + panel.Left, Y: offset.y + panel.Top, Width: panel.Width, Height: panel.Height, Scale: 1}
		shot, err := p.page.Context(ctx).Timeout(challengeScreenshotTimeout).Screenshot(false, &proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatPng, Clip: clip, FromSurface: true})
		if err != nil || len(shot) == 0 || len(shot) > challengeMaxScreenshotBytes {
			return challengeDragPlan{}, false, "Waiting for the visual verification image to become available."
		}
		leftFraction := math.Min(0.35, math.Max(0.06, handle.Width/math.Max(1, panel.Width)))
		fraction, confidence, found := sliderGapOffset(shot, leftFraction)
		if !found {
			return challengeDragPlan{}, false, "No confident visual target was found in the verification image."
		}
		end.x = offset.x + panel.Left + fraction*panel.Width
		end.y = start.y
		detail = fmt.Sprintf("Dragged the %s slider to the visual gap at %.0f%% width (confidence %.2f).", candidate.profile.Label, fraction*100, confidence)
	}
	if drag.Target == nil {
		end.x = math.Min(maxCenter, math.Max(minCenter, end.x))
	}
	if end.x <= start.x+2 {
		return challengeDragPlan{}, false, "The slider target is at or left of its resting handle."
	}
	if !viewport.contains(start) || !viewport.contains(end) {
		return challengeDragPlan{}, false, "The slider gesture is outside the visible viewport."
	}
	return challengeDragPlan{Start: start, End: end, Detail: detail}, true, ""
}

func (solver *challengeSolver) hasResponseToken(ctx context.Context, p *pageState, profile challengeProfile) bool {
	if len(profile.ResponseTokenNames) == 0 {
		return false
	}
	doc, err := p.topDocument(ctx)
	if err != nil {
		return false
	}
	var selector strings.Builder
	for i, name := range profile.ResponseTokenNames {
		if i > 0 {
			selector.WriteByte(',')
		}
		selector.WriteString(`input[name="`)
		selector.WriteString(strings.ReplaceAll(name, `"`, ``))
		selector.WriteString(`"],textarea[name="`)
		selector.WriteString(strings.ReplaceAll(name, `"`, ``))
		selector.WriteString(`"]`)
	}
	expression := `function(){const nodes=[...document.querySelectorAll("` + selector.String() + `")];return nodes.some(node=>typeof node.value==="string"&&node.value.length>0)}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	if err == nil && value != nil && value.Value.Bool() {
		return true
	}
	if len(profile.ResponseCookieNames) > 0 {
		cookies, cookieErr := (proto.NetworkGetCookies{}).Call(p.page.Context(ctx))
		if cookieErr == nil && cookies != nil {
			for _, cookie := range cookies.Cookies {
				if cookie == nil || strings.TrimSpace(cookie.Value) == "" {
					continue
				}
				for _, name := range profile.ResponseCookieNames {
					if strings.EqualFold(cookie.Name, name) {
						return true
					}
				}
			}
		}
	}
	return false
}

func (solver *challengeSolver) movePointerTrajectory(ctx context.Context, p *pageState, revision int, target point, width float64) error {
	start, known := p.pointerState()
	pageWidth := float64(max(320, p.owner.input.Profile.Viewport.Width))
	pageHeight := float64(max(240, p.owner.input.Profile.Viewport.Height))
	if !known || start.x < 0 || start.y < 0 || start.x > pageWidth || start.y > pageHeight {
		start = point{x: variable(pageWidth*0.16, pageWidth*0.42), y: variable(pageHeight*0.18, pageHeight*0.46)}
		zero := 0
		if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: start.x, Y: start.y, Button: proto.InputMouseButtonNone, Buttons: &zero}).Call(p.page.Context(ctx)); err != nil {
			return err
		}
		p.setPointer(start)
	}
	dx, dy := target.x-start.x, target.y-start.y
	distance := math.Hypot(dx, dy)
	if distance < 2 {
		return nil
	}
	page := p.page.Context(ctx)
	zero := 0
	duration := math.Min(float64(challengeClickMaxDuration), math.Max(320, 180+140*math.Log2(1+distance/18)))
	bend := min(46, distance*variable(0.055, 0.15))
	if rand.Intn(2) == 0 {
		bend = -bend
	}
	firstAlong, secondAlong := variable(0.20, 0.38), variable(0.62, 0.82)
	first := point{start.x + dx*firstAlong - dy/distance*bend, start.y + dy*firstAlong + dx/distance*bend}
	second := point{start.x + dx*secondAlong - dy/distance*(bend*0.6), start.y + dy*secondAlong + dx/distance*(bend*0.6)}
	started := time.Now()
	samples := 24
	for sample := 0; sample < samples; sample++ {
		if err := pauseInput(ctx, time.Duration(variable(12, 24))*time.Millisecond); err != nil {
			return err
		}
		elapsed := min(max(float64(time.Since(started).Milliseconds())/duration, 0), 1)
		progress := math.Pow(elapsed, 3) * (10 - 15*elapsed + 6*elapsed*elapsed)
		inverse := 1 - progress
		pos := point{
			math.Pow(inverse, 3)*start.x + 3*inverse*inverse*progress*first.x + 3*inverse*progress*progress*second.x + math.Pow(progress, 3)*target.x,
			math.Pow(inverse, 3)*start.y + 3*inverse*inverse*progress*first.y + 3*inverse*progress*progress*second.y + math.Pow(progress, 3)*target.y,
		}
		if elapsed >= 1 || sample == samples-1 {
			pos = target
		}
		if p.rev() != revision {
			return errChallengeFrameMoved
		}
		if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: pos.x, Y: pos.y, Button: proto.InputMouseButtonNone, Buttons: &zero}).Call(page); err != nil {
			return err
		}
		p.setPointer(pos)
	}
	return nil
}

func (solver *challengeSolver) moveAndClick(ctx context.Context, p *pageState, revision int, target point, onPressed func()) (bool, error) {
	if err := solver.movePointerTrajectory(ctx, p, revision, target, 18); err != nil {
		return false, err
	}
	page := p.page.Context(ctx)
	if err := pauseInput(ctx, time.Duration(variable(70, 150))*time.Millisecond); err != nil {
		return false, err
	}
	if p.rev() != revision {
		return false, errChallengeFrameMoved
	}
	buttons := 1
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMousePressed, X: target.x, Y: target.y, Button: proto.InputMouseButtonLeft, Buttons: &buttons, ClickCount: 1}).Call(page); err != nil {
		return false, err
	}
	solver.s.mu.Lock()
	solver.s.metrics.Actions++
	solver.s.mu.Unlock()
	if onPressed != nil {
		onPressed()
	}
	release := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		zero := 0
		_ = (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: target.x, Y: target.y, Button: proto.InputMouseButtonLeft, Buttons: &zero, ClickCount: 1}).Call(p.page.Context(cleanup))
	}
	if err := pauseInput(ctx, time.Duration(variable(55, 110))*time.Millisecond); err != nil {
		release()
		return true, err
	}
	zero := 0
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: target.x, Y: target.y, Button: proto.InputMouseButtonLeft, Buttons: &zero, ClickCount: 1}).Call(page); err != nil {
		return true, err
	}
	return true, nil
}

func (solver *challengeSolver) moveAndHold(ctx context.Context, p *pageState, revision int, target point, duration time.Duration, onPressed func()) (bool, error) {
	if duration < 500*time.Millisecond {
		duration = 500 * time.Millisecond
	}
	if duration > 15*time.Second {
		duration = 15 * time.Second
	}
	if err := solver.movePointerTrajectory(ctx, p, revision, target, 20); err != nil {
		return false, err
	}
	page := p.page.Context(ctx)
	if err := pauseInput(ctx, time.Duration(variable(90, 170))*time.Millisecond); err != nil {
		return false, err
	}
	if p.rev() != revision {
		return false, errChallengeFrameMoved
	}
	buttons := 1
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMousePressed, X: target.x, Y: target.y, Button: proto.InputMouseButtonLeft, Buttons: &buttons, ClickCount: 1}).Call(page); err != nil {
		return false, err
	}
	solver.s.mu.Lock()
	solver.s.metrics.Actions++
	solver.s.mu.Unlock()
	if onPressed != nil {
		onPressed()
	}
	release := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		zero := 0
		_ = (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: target.x, Y: target.y, Button: proto.InputMouseButtonLeft, Buttons: &zero, ClickCount: 1}).Call(p.page.Context(cleanup))
	}
	deadline := time.Now().Add(duration)
	last := target
	// Keep the pointer down with tiny bounded hand tremor; the release stays
	// in a cleanup-safe path so cancellation never leaves a stuck mouse button.
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		step := time.Duration(variable(70, 120)) * time.Millisecond
		if step > remaining {
			step = remaining
		}
		if err := pauseInput(ctx, step); err != nil {
			release()
			return true, err
		}
		if p.rev() != revision {
			release()
			return true, errChallengeFrameMoved
		}
		jitter := point{target.x + variable(-0.35, 0.35), target.y + variable(-0.35, 0.35)}
		if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: jitter.x, Y: jitter.y, Button: proto.InputMouseButtonLeft, Buttons: &buttons}).Call(page); err != nil {
			release()
			return true, err
		}
		last = jitter
		p.setPointer(jitter)
	}
	zero := 0
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: last.x, Y: last.y, Button: proto.InputMouseButtonLeft, Buttons: &zero, ClickCount: 1}).Call(page); err != nil {
		return true, err
	}
	return true, nil
}

func (solver *challengeSolver) moveAndDrag(ctx context.Context, p *pageState, revision int, plan challengeDragPlan, onPressed func()) (bool, error) {
	if err := solver.movePointerTrajectory(ctx, p, revision, plan.Start, 30); err != nil {
		return false, err
	}
	page := p.page.Context(ctx)
	if err := pauseInput(ctx, time.Duration(variable(70, 150))*time.Millisecond); err != nil {
		return false, err
	}
	if p.rev() != revision {
		return false, errChallengeFrameMoved
	}
	buttons := 1
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMousePressed, X: plan.Start.x, Y: plan.Start.y, Button: proto.InputMouseButtonLeft, Buttons: &buttons, ClickCount: 1}).Call(page); err != nil {
		return false, err
	}
	solver.s.mu.Lock()
	solver.s.metrics.Actions++
	solver.s.mu.Unlock()
	if onPressed != nil {
		onPressed()
	}
	release := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		zero := 0
		_ = (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: plan.Start.x, Y: plan.Start.y, Button: proto.InputMouseButtonLeft, Buttons: &zero, ClickCount: 1}).Call(p.page.Context(cleanup))
	}
	if err := pauseInput(ctx, time.Duration(variable(35, 85))*time.Millisecond); err != nil {
		release()
		return true, err
	}
	dx, dy := plan.End.x-plan.Start.x, plan.End.y-plan.Start.y
	distance := math.Abs(dx)
	if distance < 2 {
		release()
		return true, errors.New("slider drag has no horizontal travel")
	}
	duration := math.Min(float64(challengeDragMaxDuration), math.Max(460, 480+distance*3.6+variable(-120, 180)))
	bend := math.Min(5.5, math.Max(0.8, distance*0.018)) * variable(-1, 1)
	if math.Abs(bend) < 0.35 {
		bend = 0.35
	}
	first := point{plan.Start.x + dx*0.24, plan.Start.y + dy*0.24 + bend}
	second := point{plan.Start.x + dx*0.72, plan.Start.y + dy*0.72 + bend*0.35}
	started := time.Now()
	last := plan.Start
	samples := max(28, int(duration/16))
	for sample := 0; sample < samples; sample++ {
		if err := pauseInput(ctx, time.Duration(variable(10, 22))*time.Millisecond); err != nil {
			release()
			return true, err
		}
		elapsed := min(max(float64(time.Since(started).Milliseconds())/duration, 0), 1)
		// A slight human lead-in and a bounded correction near the target.
		progress := math.Pow(elapsed, 3) * (10 - 15*elapsed + 6*elapsed*elapsed)
		if elapsed > 0.92 {
			progress = 1 - (1-progress)*(1-progress)*0.15
		}
		if elapsed >= 1 || sample == samples-1 {
			progress = 1
		}
		inverse := 1 - progress
		pos := point{
			inverse*inverse*inverse*plan.Start.x + 3*inverse*inverse*progress*first.x + 3*inverse*progress*progress*second.x + progress*progress*progress*plan.End.x,
			inverse*inverse*inverse*plan.Start.y + 3*inverse*inverse*progress*first.y + 3*inverse*progress*progress*second.y + progress*progress*progress*plan.End.y,
		}
		if elapsed >= 1 || sample == samples-1 {
			pos = plan.End
		} else {
			pos.y += math.Sin(float64(sample)*0.87) * variable(0.15, 0.55)
			pos.x += variable(-0.35, 0.35)
			pos.x = min(plan.End.x, max(plan.Start.x, pos.x))
		}
		if p.rev() != revision {
			release()
			return true, errChallengeFrameMoved
		}
		if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: pos.x, Y: pos.y, Button: proto.InputMouseButtonLeft, Buttons: &buttons}).Call(page); err != nil {
			release()
			return true, err
		}
		p.setPointer(pos)
		last = pos
	}
	if err := pauseInput(ctx, time.Duration(variable(110, 220))*time.Millisecond); err != nil {
		release()
		return true, err
	}
	if p.rev() != revision {
		release()
		return true, errChallengeFrameMoved
	}
	zero := 0
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: last.x, Y: last.y, Button: proto.InputMouseButtonLeft, Buttons: &zero, ClickCount: 1}).Call(page); err != nil {
		return true, err
	}
	return true, nil
}

func (solver *challengeSolver) actionAllowance(key string) (int, time.Time, bool) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-challengeWindow)
	kept := solver.actions[:0]
	for _, action := range solver.actions {
		if action.After(cutoff) {
			kept = append(kept, action)
		}
	}
	solver.actions = kept
	return solver.attempts[key], solver.actedAt[key], len(solver.actions) < challengeMaxWindowActions
}

func (solver *challengeSolver) wasActed(key string) bool {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	_, ok := solver.actedAt[key]
	return ok
}

func (solver *challengeSolver) recordAttempt(key string, profile challengeProfile, pageOrigin, frameOrigin string, interstitial bool, detail string) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	at := time.Now()
	if solver.status == nil || solver.status.Phase == challengePhaseSolved || solver.status.Kind != profile.Kind || solver.status.PageOrigin != pageOrigin {
		solver.status = &domain.ChallengeState{Kind: profile.Kind, Label: profile.Label, Provider: challengeProviderBuiltin, PageOrigin: pageOrigin, FrameOrigin: frameOrigin}
		solver.attempts = map[string]int{}
		solver.actedAt = map[string]time.Time{}
	}
	solver.status.Phase = challengePhaseSolving
	solver.status.Provider = challengeProviderBuiltin
	solver.status.FrameOrigin = frameOrigin
	solver.status.Attempts++
	solver.status.UpdatedAt = now()
	solver.status.SolvedAt = ""
	solver.status.Detail = detail
	solver.attempts[key]++
	solver.actedAt[key] = at
	solver.lastAction = at
	solver.lastActionDetail = detail
	solver.wasInterstitial = interstitial
	solver.actions = append(solver.actions, at)
}

func (solver *challengeSolver) statusForChallenge(profile challengeProfile, pageOrigin, frameOrigin string) *domain.ChallengeState {
	if solver.status == nil || solver.status.Phase == challengePhaseSolved || solver.status.Kind != profile.Kind || solver.status.PageOrigin != pageOrigin {
		solver.status = &domain.ChallengeState{Kind: profile.Kind, Label: profile.Label, Provider: challengeProviderBuiltin, PageOrigin: pageOrigin, FrameOrigin: frameOrigin}
	}
	if solver.status.Label == "" {
		solver.status.Label = profile.Label
	}
	return solver.status
}

func (solver *challengeSolver) setPending(p *pageState, frameURL string, profile challengeProfile, detail string) {
	frameOrigin := originOf(frameURL)
	pageOrigin := frameOrigin
	interstitial := false
	if p != nil && p.page != nil {
		if info, err := p.page.Info(); err == nil && info != nil {
			if origin := originOf(info.URL); origin != "" {
				pageOrigin = origin
			}
			interstitial = profileInterstitial(profile, info)
		}
	}
	solver.mu.Lock()
	defer solver.mu.Unlock()
	status := solver.statusForChallenge(profile, pageOrigin, frameOrigin)
	solver.wasInterstitial = interstitial || profilePassiveFrame(profile, frameURL)
	status.FrameOrigin = frameOrigin
	status.UpdatedAt = now()
	if status.Phase != challengePhaseSolving {
		status.Phase = challengePhaseDetected
	}
	status.Detail = detail
}

func (solver *challengeSolver) setSolving(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.status == nil || solver.status.Phase == challengePhaseSolved {
		return
	}
	solver.status.FrameOrigin = frameOrigin
	solver.status.UpdatedAt = now()
	solver.status.Phase = challengePhaseSolving
	solver.status.Detail = detail
}

func (solver *challengeSolver) markSolved(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.status != nil && solver.status.Phase == challengePhaseSolved && solver.status.Kind == profile.Kind && solver.status.PageOrigin == pageOrigin {
		return
	}
	if solver.status == nil {
		solver.status = &domain.ChallengeState{Kind: profile.Kind, Label: profile.Label, Provider: challengeProviderBuiltin, PageOrigin: pageOrigin, FrameOrigin: frameOrigin}
	}
	nowValue := now()
	solver.status.Kind = profile.Kind
	solver.status.Label = profile.Label
	solver.status.Phase = challengePhaseSolved
	solver.status.Provider = challengeProviderBuiltin
	solver.status.FrameOrigin = frameOrigin
	solver.status.UpdatedAt = nowValue
	solver.status.SolvedAt = nowValue
	solver.status.Detail = detail
}

func (solver *challengeSolver) markUnresolved(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.status == nil {
		solver.status = &domain.ChallengeState{Kind: profile.Kind, Label: profile.Label, Provider: challengeProviderBuiltin, PageOrigin: pageOrigin, FrameOrigin: frameOrigin}
	}
	solver.status.Phase = challengePhaseUnresolved
	solver.status.UpdatedAt = now()
	solver.status.Detail = detail
}

func (solver *challengeSolver) setUnresolvedIfNotSolved(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if solver.status != nil && solver.status.Phase == challengePhaseSolved {
		return
	}
	if solver.status == nil {
		solver.status = &domain.ChallengeState{Kind: profile.Kind, Label: profile.Label, Provider: challengeProviderBuiltin, PageOrigin: pageOrigin, FrameOrigin: frameOrigin}
	}
	solver.status.Phase = challengePhaseUnresolved
	solver.status.UpdatedAt = now()
	solver.status.Detail = detail
}

func (solver *challengeSolver) handleNoFrame(ctx context.Context, p *pageState) {
	info, err := p.page.Context(ctx).Info()
	if err != nil || info == nil {
		return
	}
	pageOrigin := originOf(info.URL)
	solver.mu.Lock()
	status := domain.CloneChallengeState(solver.status)
	wasInterstitial := solver.wasInterstitial
	solver.mu.Unlock()
	if status == nil {
		profile, recognized := solver.profileForPageChallenge(ctx, p, info)
		if !recognized {
			return
		}
		solver.mu.Lock()
		if solver.status == nil {
			solver.status = &domain.ChallengeState{
				Kind: profile.Kind, Label: profile.Label, Provider: challengeProviderBuiltin, Phase: challengePhaseDetected,
				PageOrigin: pageOrigin, UpdatedAt: now(), Detail: profile.Label + " verification detected; waiting for it to clear.",
			}
			solver.wasInterstitial = true
		}
		solver.mu.Unlock()
		return
	}
	if status.Phase == challengePhaseSolved {
		return
	}
	profile, known := profileByKind(status.Kind)
	if !known {
		return
	}
	if solver.pageMatchesPassiveProfile(ctx, p, info, profile) {
		solver.mu.Lock()
		if solver.status != nil && solver.status.Phase != challengePhaseSolved {
			solver.status.Phase = challengePhaseDetected
			solver.status.UpdatedAt = now()
			solver.status.Detail = "Waiting for " + profile.Label + " verification to complete."
		}
		solver.mu.Unlock()
		return
	}
	if status.Phase == challengePhaseUnresolved {
		return
	}
	if solver.hasResponseToken(ctx, p, profile) {
		solver.markSolved(profile, pageOrigin, status.FrameOrigin, "A non-empty verification response token is present.")
		return
	}
	if wasInterstitial && (status.Phase == challengePhaseDetected || status.Phase == challengePhaseSolving) {
		solver.markSolved(profile, pageOrigin, status.FrameOrigin, profile.Label+" verification cleared to the normal page.")
		return
	}
	if status.Phase == challengePhaseSolving && solver.settledLongEnough() {
		solver.markUnresolved(profile, pageOrigin, status.FrameOrigin, "The verification frame closed before it confirmed success.")
	}
}

func (solver *challengeSolver) settledLongEnough() bool {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	return !solver.lastAction.IsZero() && time.Since(solver.lastAction) >= challengeSettleAfterAction
}

func candidateKey(candidate challengeFrameCandidate) string {
	return string(candidate.targetID) + "|" + candidate.url
}

func originOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return strings.ToLower(parsed.Scheme) + "://" + strings.ToLower(parsed.Host)
}

var errChallengeFrameMoved = errors.New("challenge frame changed before input")
