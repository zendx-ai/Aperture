package browser

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

type challengeSolver struct {
	s      *running
	mu     sync.Mutex
	status *domain.ChallengeState
	// attempts and actedAt are keyed by target and frame URL. A reload is a
	// fresh target; the same frame keeps a bounded three-action budget.
	preClickActivated map[string]bool
	attempts          map[string]int
	actedAt           map[string]time.Time
	unsupportedSince  map[string]time.Time
	actions           []time.Time
	lastAction        time.Time
	lastActionDetail  string
	wasInterstitial   bool
	llm               *challengeLLM
	visionTried       map[string]time.Time
	visionRuns        int
	scrolls           map[string]int
	templateTried     map[string]int
	wakeCh            chan struct{}
	cancel            context.CancelFunc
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
		return solver.trySolveWithVision(ctx, p, candidate, pageOrigin, frameOrigin, interstitial)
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
	if observation.Blocked && observation.Click == nil && observation.Hold == nil && observation.Drag == nil {
		solver.markUnresolved(candidate.profile, pageOrigin, frameOrigin, candidate.profile.Label+" returned a block notice without a supported verification control.")
		return
	}
	if len(candidate.profile.PreClickSelectors) > 0 && observation.Click != nil {
		if solver.activatePreClickElement(ctx, candidate) {
			solver.setPending(p, candidate.url, candidate.profile, "Activated the "+candidate.profile.Label+" checkbox; waiting for the advanced challenge frame.")
			return
		}
	}
	if solver.llm != nil && solver.visionCandidate(candidates) && visionFallback() {
		return
	}
	actionKind := ""
	if observation.Hold != nil {
		actionKind = "hold"
	} else if observation.Click != nil && (candidate.profile.PreferClick || observation.Drag == nil) {
		actionKind = "click"
	} else if observation.Drag != nil && !candidate.profile.DisableDrag {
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
		if candidate.profile.ClickPointX > 0 && candidate.profile.ClickPointY > 0 {
			clickPlan = point{offset.x + observation.Width*candidate.profile.ClickPointX, offset.y + observation.Height*candidate.profile.ClickPointY}
		}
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

func (solver *challengeSolver) challengeHumanMode(p *pageState) bool {
	return p != nil && p.owner != nil && p.owner.input.Profile.EffectiveBehaviorMode() == domain.BehaviorHuman
}

func (solver *challengeSolver) gesturePersona(ctx context.Context) (*motorPersona, func()) {
	if solver.s == nil || !solver.challengeHumanMode(&pageState{owner: solver.s}) {
		return nil, func() {}
	}
	persona := newMotorPersona(solver.s.input.Profile.Seed, solver.s.macShortcuts())
	return persona, func() {}
}

func (solver *challengeSolver) movePointerHuman(ctx context.Context, p *pageState, revision int, target point, persona *motorPersona) error {
	start, known := p.pointerState()
	pageWidth := float64(max(320, p.owner.input.Profile.Viewport.Width))
	pageHeight := float64(max(240, p.owner.input.Profile.Viewport.Height))
	if !known || start.x < 0 || start.y < 0 || start.x > pageWidth || start.y > pageHeight {
		r := persona.rng()
		start = point{x: pageWidth * (0.14 + r.Float64()*0.30), y: pageHeight * (0.18 + r.Float64()*0.32)}
		p.setPointer(start)
	}
	zero := 0
	clamp := func(q point) point {
		return point{x: min(max(6, q.x), pageWidth-6), y: min(max(6, q.y), pageHeight-6)}
	}
	curve := func(from, to point, duration time.Duration, phase float64) error {
		return movePointerAlongCurve(ctx, p, from, to, duration, pointerMoveOptions{
			persona:       persona,
			tremorPhase:   phase,
			minDistance:   0.5,
			maxSamples:    360,
			bendCap:       72,
			bendMinFrac:   0.05,
			bendMaxFrac:   0.16,
			firstMin:      0.18,
			firstMax:      0.40,
			secondMin:     0.60,
			secondMax:     0.82,
			secondBendMin: 0.62,
			secondBendMax: 0.62,
			randSrc:       persona.rng(),
			button:        proto.InputMouseButtonNone,
			buttons:       &zero,
			beforeStep: func(context.Context, point, bool) error {
				if p.rev() != revision {
					return errChallengeFrameMoved
				}
				return nil
			},
		})
	}
	distance := math.Hypot(target.x-start.x, target.y-start.y)
	if distance < 8 {
		r := persona.rng()
		angle := r.Float64() * 2 * math.Pi
		away := 28 + r.Float64()*54
		drift := clamp(point{x: target.x + math.Cos(angle)*away, y: target.y + math.Sin(angle)*away*0.72})
		if math.Hypot(drift.x-target.x, drift.y-target.y) > 12 {
			if err := curve(start, drift, time.Duration(190+int(r.Float64()*160))*time.Millisecond, r.Float64()*2*math.Pi); err != nil {
				return err
			}
			if err := pauseInput(ctx, time.Duration(55+int(r.Float64()*90))*time.Millisecond); err != nil {
				return err
			}
			start = drift
		}
	}
	r := persona.rng()
	phase := r.Float64() * 2 * math.Pi
	distance = math.Hypot(target.x-start.x, target.y-start.y)
	duration := time.Duration(min(1400, max(220, 210+persona.baseTempoMS*0.95*math.Log2(1+distance/18)+distance*0.32))) * time.Millisecond
	if distance > 130 && r.Float64() < persona.overshootRate {
		over := min(24, max(7, distance*persona.overshootFrac))
		aim := clamp(point{x: target.x + (target.x-start.x)/distance*over, y: target.y + (target.y-start.y)/distance*over})
		if err := curve(start, aim, duration, phase); err != nil {
			return err
		}
		if err := pauseInput(ctx, time.Duration(30+r.Float64()*45)*time.Millisecond); err != nil {
			return err
		}
		return curve(aim, target, time.Duration(min(380, max(130, 120+distance*0.28)))*time.Millisecond, phase*0.7)
	}
	return curve(start, target, duration, phase)
}

func (solver *challengeSolver) movePointerTrajectory(ctx context.Context, p *pageState, revision int, target point, _ float64) error {
	persona, done := solver.gesturePersona(ctx)
	if persona != nil {
		defer done()
		return solver.movePointerHuman(ctx, p, revision, target, persona)
	}
	start, known := p.pointerState()
	pageWidth := float64(max(320, p.owner.input.Profile.Viewport.Width))
	pageHeight := float64(max(240, p.owner.input.Profile.Viewport.Height))
	zero := 0
	if !known || start.x < 0 || start.y < 0 || start.x > pageWidth || start.y > pageHeight {
		start = point{x: variable(pageWidth*0.16, pageWidth*0.42), y: variable(pageHeight*0.18, pageHeight*0.46)}
		if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: start.x, Y: start.y, Button: proto.InputMouseButtonNone, Buttons: &zero}).Call(p.page.Context(ctx)); err != nil {
			return err
		}
		p.setPointer(start)
	}
	distance := math.Hypot(target.x-start.x, target.y-start.y)
	if distance < 2 {
		return nil
	}
	duration := time.Duration(math.Min(float64(challengeClickMaxDuration), math.Max(320, 180+140*math.Log2(1+distance/18)))) * time.Millisecond
	return movePointerAlongCurve(ctx, p, start, target, duration, pointerMoveOptions{
		minDistance:   2,
		maxSamples:    24,
		intervalMinMS: 12,
		intervalMaxMS: 24,
		bendCap:       46,
		bendMinFrac:   0.055,
		bendMaxFrac:   0.15,
		firstMin:      0.20,
		firstMax:      0.38,
		secondMin:     0.62,
		secondMax:     0.82,
		secondBendMin: 0.6,
		secondBendMax: 0.6,
		button:        proto.InputMouseButtonNone,
		buttons:       &zero,
		beforeStep: func(context.Context, point, bool) error {
			if p.rev() != revision {
				return errChallengeFrameMoved
			}
			return nil
		},
	})
}

func (solver *challengeSolver) moveAndClick(ctx context.Context, p *pageState, revision int, target point, onPressed func()) (bool, error) {
	if err := solver.movePointerTrajectory(ctx, p, revision, target, 18); err != nil {
		return false, err
	}
	page := p.page.Context(ctx)
	preClick, holdClick := time.Duration(variable(70, 150))*time.Millisecond, time.Duration(variable(55, 110))*time.Millisecond
	if solver.challengeHumanMode(p) {
		preClick = time.Duration(variable(120, 340)) * time.Millisecond
		holdClick = time.Duration(variable(55, 150)) * time.Millisecond
		if rand.Float64() < 0.22 {
			holdClick += time.Duration(variable(30, 85)) * time.Millisecond
		}
	}
	if err := pauseInput(ctx, preClick); err != nil {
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
	if err := pauseInput(ctx, holdClick); err != nil {
		releaseMouseButton(p, target, proto.InputMouseButtonLeft)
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
	deadline := time.Now().Add(duration)
	last := target
	for time.Now().Before(deadline) {
		remaining := time.Until(deadline)
		step := time.Duration(variable(70, 120)) * time.Millisecond
		if step > remaining {
			step = remaining
		}
		if err := pauseInput(ctx, step); err != nil {
			releaseMouseButton(p, target, proto.InputMouseButtonLeft)
			return true, err
		}
		if p.rev() != revision {
			releaseMouseButton(p, target, proto.InputMouseButtonLeft)
			return true, errChallengeFrameMoved
		}
		jitter := point{target.x + variable(-0.35, 0.35), target.y + variable(-0.35, 0.35)}
		if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: jitter.x, Y: jitter.y, Button: proto.InputMouseButtonLeft, Buttons: &buttons}).Call(page); err != nil {
			releaseMouseButton(p, target, proto.InputMouseButtonLeft)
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
	if err := pauseInput(ctx, time.Duration(variable(35, 85))*time.Millisecond); err != nil {
		releaseMouseButton(p, plan.Start, proto.InputMouseButtonLeft)
		return true, err
	}
	dx, dy := plan.End.x-plan.Start.x, plan.End.y-plan.Start.y
	distance := math.Abs(dx)
	if distance < 2 {
		releaseMouseButton(p, plan.Start, proto.InputMouseButtonLeft)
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
			releaseMouseButton(p, plan.Start, proto.InputMouseButtonLeft)
			return true, err
		}
		elapsed := min(max(float64(time.Since(started).Milliseconds())/duration, 0), 1)
		progress := smoothstep5(elapsed)
		if elapsed > 0.92 {
			progress = 1 - (1-progress)*(1-progress)*0.15
		}
		if elapsed >= 1 || sample == samples-1 {
			progress = 1
		}
		pos := plan.End
		if elapsed < 1 && sample < samples-1 {
			pos = cubicBezierPoint(plan.Start, first, second, plan.End, progress)
			pos.y += math.Sin(float64(sample)*0.87) * variable(0.15, 0.55)
			pos.x += variable(-0.35, 0.35)
			pos.x = min(plan.End.x, max(plan.Start.x, pos.x))
		}
		if p.rev() != revision {
			releaseMouseButton(p, plan.Start, proto.InputMouseButtonLeft)
			return true, errChallengeFrameMoved
		}
		if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: pos.x, Y: pos.y, Button: proto.InputMouseButtonLeft, Buttons: &buttons}).Call(page); err != nil {
			releaseMouseButton(p, plan.Start, proto.InputMouseButtonLeft)
			return true, err
		}
		p.setPointer(pos)
		last = pos
	}
	if err := pauseInput(ctx, time.Duration(variable(110, 220))*time.Millisecond); err != nil {
		releaseMouseButton(p, plan.Start, proto.InputMouseButtonLeft)
		return true, err
	}
	if p.rev() != revision {
		releaseMouseButton(p, plan.Start, proto.InputMouseButtonLeft)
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
	cutoff := time.Now().Add(-challengeWindow)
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

type challengeTransitionOpts struct {
	preserveSolved   bool
	resetOnNewTarget bool
	keepSolving      bool
	setProvider      bool
	setKindAndLabel  bool
	setInterstitial  *bool
}

func (solver *challengeSolver) transitionState(profile challengeProfile, pageOrigin, frameOrigin, phase, detail string, opts challengeTransitionOpts) {
	solver.mu.Lock()
	defer solver.mu.Unlock()
	if opts.preserveSolved && solver.status != nil && solver.status.Phase == challengePhaseSolved {
		return
	}
	if phase == challengePhaseSolved && solver.status != nil && solver.status.Phase == challengePhaseSolved && solver.status.Kind == profile.Kind && solver.status.PageOrigin == pageOrigin {
		return
	}
	if solver.status == nil || (opts.resetOnNewTarget && (solver.status.Phase == challengePhaseSolved || solver.status.Kind != profile.Kind || solver.status.PageOrigin != pageOrigin)) {
		solver.status = &domain.ChallengeState{Kind: profile.Kind, Label: profile.Label, Provider: challengeProviderBuiltin, PageOrigin: pageOrigin, FrameOrigin: frameOrigin}
	}
	if solver.status.Label == "" {
		solver.status.Label = profile.Label
	}
	if opts.setKindAndLabel {
		solver.status.Kind = profile.Kind
		solver.status.Label = profile.Label
	}
	if opts.setProvider {
		solver.status.Provider = challengeProviderBuiltin
	}
	if opts.setInterstitial != nil {
		solver.wasInterstitial = *opts.setInterstitial
	}
	if frameOrigin != "" || opts.resetOnNewTarget || opts.setKindAndLabel {
		solver.status.FrameOrigin = frameOrigin
	}
	ts := now()
	solver.status.UpdatedAt = ts
	if !opts.keepSolving || solver.status.Phase != challengePhaseSolving {
		solver.status.Phase = phase
	}
	if phase == challengePhaseSolved {
		solver.status.SolvedAt = ts
	}
	solver.status.Detail = detail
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
	wasInterstitial := interstitial || profilePassiveFrame(profile, frameURL)
	solver.transitionState(profile, pageOrigin, frameOrigin, challengePhaseDetected, detail, challengeTransitionOpts{
		resetOnNewTarget: true,
		keepSolving:      true,
		setInterstitial:  &wasInterstitial,
	})
}

func (solver *challengeSolver) setSolving(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.transitionState(profile, pageOrigin, frameOrigin, challengePhaseSolving, detail, challengeTransitionOpts{
		preserveSolved: true,
	})
}

func (solver *challengeSolver) markSolved(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.transitionState(profile, pageOrigin, frameOrigin, challengePhaseSolved, detail, challengeTransitionOpts{
		setKindAndLabel: true,
		setProvider:     true,
	})
}

func (solver *challengeSolver) markUnresolved(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.transitionState(profile, pageOrigin, frameOrigin, challengePhaseUnresolved, detail, challengeTransitionOpts{})
}

func (solver *challengeSolver) setUnresolvedIfNotSolved(profile challengeProfile, pageOrigin, frameOrigin, detail string) {
	solver.transitionState(profile, pageOrigin, frameOrigin, challengePhaseUnresolved, detail, challengeTransitionOpts{
		preserveSolved: true,
	})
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
	// Verification can finish just after an attempt gave up. Report the accepted
	// result instead of a stale failure.
	if solver.hasResponseToken(ctx, p, profile) {
		solver.markSolved(profile, pageOrigin, status.FrameOrigin, "A non-empty verification response token is present.")
		return
	}
	if status.Phase == challengePhaseUnresolved {
		return
	}
	if wasInterstitial && (status.Phase == challengePhaseDetected || status.Phase == challengePhaseSolving) {
		if solver.looksLikeChallengeShell(ctx, p, info) {
			if solver.settledLongEnough() {
				solver.markUnresolved(profile, pageOrigin, status.FrameOrigin, profile.Label+" verification frame closed, but the top-level page remained an empty challenge shell. Reload the target or inspect manually.")
			} else {
				solver.setSolving(profile, pageOrigin, status.FrameOrigin, "Waiting for destination content after "+profile.Label+" verification frame closed.")
			}
			return
		}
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
