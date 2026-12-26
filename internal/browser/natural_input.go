package browser

import (
	"context"
	"math"
	"math/rand"
	"strings"
	"time"
	"unicode"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
)

type inputSession struct {
	p         *pageState
	guard     *targetGuard
	revision  int
	persona   *motorPersona
	pressed   []input.Key
	held      proto.InputMouseButton
	heldAt    point
	composing bool
}

func newInputSession(p *pageState, guard *targetGuard) *inputSession {
	return &inputSession{p: p, guard: guard, revision: p.rev()}
}

type point struct{ x, y float64 }
type desktopKey struct {
	x, y   float64
	finger int
	hand   string
}

var desktopKeys = func() map[string]*desktopKey {
	keys := map[string]*desktopKey{}
	rows := []struct {
		plain, shifted string
		offset         float64
		fingers        []int
	}{
		{"`1234567890-=", "~!@#$%^&*()_+", 0, []int{0, 0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9, 9}},
		{"qwertyuiop[]\\", "QWERTYUIOP{}|", 1.5, []int{0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9, 9, 9}},
		{"asdfghjkl;'", `ASDFGHJKL:"`, 1.75, []int{0, 1, 2, 3, 3, 6, 6, 7, 8, 9, 9}},
		{"zxcvbnm,./", "ZXCVBNM<>?", 2.25, []int{0, 1, 2, 3, 3, 6, 6, 7, 8, 9}},
	}
	for y, row := range rows {
		plain, shifted := []rune(row.plain), []rune(row.shifted)
		for x, ch := range plain {
			hand := "left"
			if row.fingers[x] >= 5 {
				hand = "right"
			}
			key := &desktopKey{x: row.offset + float64(x), y: float64(y), finger: row.fingers[x], hand: hand}
			keys[string(ch)] = key
			keys[string(shifted[x])] = key
		}
	}
	keys[" "] = &desktopKey{x: 6, y: 4, finger: 4, hand: "thumb"}
	return keys
}()

func reachCost(current, previous *desktopKey) float64 {
	if current == nil || previous == nil || current.hand == "thumb" || previous.hand == "thumb" {
		return 0
	}
	if current.hand != previous.hand {
		return -5
	}
	cost := math.Min(28, math.Hypot(current.x-previous.x, current.y-previous.y)*5)
	if current.finger == previous.finger {
		cost += 17
	}
	return cost
}

func variable(min, max float64) float64 { return min + rand.Float64()*(max-min) }
func pauseInput(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return checkContext(ctx)
	case <-timer.C:
		return nil
	}
}

func (p *pageState) inputCheck(ctx context.Context, guard *targetGuard, revision int) error {
	if e := checkContext(ctx); e != nil {
		return e
	}
	changed := p.rev() != revision
	if changed {
		return failure("STALE_OBSERVATION", "The page changed during input. Observe again.")
	}
	return guard.verifyDispatch(ctx)
}

func (p *pageState) move(ctx context.Context, guard *targetGuard, revision int, target point, width float64) error {
	return p.moveWithPersona(ctx, guard, revision, target, width, nil)
}

func (p *pageState) moveWithPersona(ctx context.Context, guard *targetGuard, revision int, target point, width float64, persona *motorPersona) error {
	if persona != nil {
		if err := p.ensureEdgeCursor(ctx, guard, revision, persona); err != nil {
			return err
		}
		if !persona.shortBudget(ctx) {
			start := p.pointer()
			dx, dy := target.x-start.x, target.y-start.y
			distance := math.Hypot(dx, dy)
			r := persona.rng()
			if distance > 140 && width < 48 && r.Float64() < persona.overshootRate {
				overshootDist := min(28, max(8, distance*persona.overshootFrac))
				vp := p.owner.input.Profile.Viewport
				maxX, maxY := float64(max(320, vp.Width))-2, float64(max(240, vp.Height))-2
				perpX, perpY := -dy/distance, dx/distance
				jitter := (r.Float64()*2 - 1) * min(8, width*0.35)
				aim := point{
					x: min(max(2, target.x+dx/distance*overshootDist+perpX*jitter), maxX),
					y: min(max(2, target.y+dy/distance*overshootDist+perpY*jitter), maxY),
				}
				if err := p.moveTrajectory(ctx, guard, revision, aim, width, persona); err != nil {
					return err
				}
				if err := pauseInput(ctx, time.Duration(35+r.Float64()*40)*time.Millisecond); err != nil {
					return err
				}
			}
		}
	}
	return p.moveTrajectory(ctx, guard, revision, target, width, persona)
}

func (p *pageState) moveTrajectory(ctx context.Context, guard *targetGuard, revision int, target point, width float64, persona *motorPersona) error {
	start := p.pointer()
	dx, dy := target.x-start.x, target.y-start.y
	distance := math.Hypot(dx, dy)
	if distance < 0.5 {
		return nil
	}
	duration := min(max((90+95*math.Log2(1+distance/math.Max(8, width)))*variable(.83, 1.2), 110), 1000)
	bend := math.Min(90, distance*variable(.045, .13))
	if rand.Intn(2) == 0 {
		bend = -bend
	}
	firstAlong, secondAlong := variable(.2, .4), variable(.6, .8)
	secondBend := bend * variable(.5, 1)
	first := point{start.x + dx*firstAlong - dy/distance*bend, start.y + dy*firstAlong + dx/distance*bend}
	second := point{start.x + dx*secondAlong - dy/distance*secondBend, start.y + dy*secondAlong + dx/distance*secondBend}
	var tremorPhase float64
	if persona != nil {
		r := persona.rng()
		tremorPhase = r.Float64() * 2 * math.Pi
	}
	maxSamples := 100
	if persona != nil {
		maxSamples = 120
	}
	started := time.Now()
	for sample := 0; sample < maxSamples; sample++ {
		intervalMS := variable(9, 20)
		if persona != nil {
			intervalMS = max(5, persona.reportIntervalMS*variable(0.8, 1.25))
		}
		if e := pauseInput(ctx, time.Duration(intervalMS)*time.Millisecond); e != nil {
			return e
		}
		elapsed := min(max(float64(time.Since(started).Milliseconds())/duration, 0), 1)
		var progress float64
		if persona != nil {
			progress = warpAsymmetricProgress(elapsed, persona.jerkSkew)
		} else {
			progress = math.Pow(elapsed, 3) * (10 - 15*elapsed + 6*elapsed*elapsed)
		}
		inverse := 1 - progress
		pos := point{math.Pow(inverse, 3)*start.x + 3*inverse*inverse*progress*first.x + 3*inverse*progress*progress*second.x + math.Pow(progress, 3)*target.x, math.Pow(inverse, 3)*start.y + 3*inverse*inverse*progress*first.y + 3*inverse*progress*progress*second.y + math.Pow(progress, 3)*target.y}
		if persona != nil && elapsed < 1 && sample < maxSamples-1 {
			tSec := float64(time.Since(started).Milliseconds()) / 1000.0
			tremor := persona.tremorAmp * math.Pow(1-progress, 2) * math.Sin(2*math.Pi*persona.tremorFreqHz*tSec+tremorPhase)
			pos.x += (-dy / distance) * tremor
			pos.y += (dx / distance) * tremor
		}
		if elapsed >= 1 || sample == maxSamples-1 {
			pos = target
		}
		if e := p.inputCheck(ctx, guard, revision); e != nil {
			return e
		}
		if elapsed >= 1 || sample == maxSamples-1 {
			if err := guard.verifyDocument(ctx); err != nil {
				return err
			}
		}
		if err := markDispatch(ctx); err != nil {
			return err
		}
		if e := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: pos.x, Y: pos.y, Button: proto.InputMouseButtonNone}).Call(p.page.Context(ctx)); e != nil {
			return e
		}
		p.setPointer(pos)
		if elapsed >= 1 {
			return nil
		}
	}
	return nil
}

func (p *pageState) movePointerInstant(ctx context.Context, guard *targetGuard, x, y float64) error {
	if err := guard.verifyDispatch(ctx); err != nil {
		return err
	}
	zero := 0
	if err := markDispatch(ctx); err != nil {
		return err
	}
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: x, Y: y, Button: proto.InputMouseButtonNone, Buttons: &zero}).Call(p.page.Context(ctx)); err != nil {
		return err
	}
	p.setPointer(point{x, y})
	return nil
}

func (in *inputSession) click(ctx context.Context, x, y float64, button proto.InputMouseButton, hold time.Duration) error {
	if err := in.guard.verifyDocument(ctx); err != nil {
		return err
	}
	if err := in.p.inputCheck(ctx, in.guard, in.revision); err != nil {
		return err
	}
	buttons := 1
	if button == proto.InputMouseButtonRight {
		buttons = 2
	}
	page := in.p.page.Context(ctx)
	if err := markDispatch(ctx); err != nil {
		return err
	}
	// A timed-out press may have reached Chrome, so retain its release before dispatch.
	in.held, in.heldAt = button, point{x, y}
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMousePressed, X: x, Y: y, Button: button, Buttons: &buttons, ClickCount: 1}).Call(page); err != nil {
		return err
	}
	if hold > 0 {
		if in.persona != nil && hold >= 30*time.Millisecond {
			half := hold / 2
			if err := pauseInput(ctx, half); err != nil {
				return err
			}
			r := in.persona.rng()
			driftX := x + (r.Float64()*2-1)*0.9
			driftY := y + (r.Float64()*2-1)*0.9
			if err := in.p.inputCheck(ctx, in.guard, in.revision); err != nil {
				return err
			}
			if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: driftX, Y: driftY, Button: proto.InputMouseButtonNone, Buttons: &buttons}).Call(page); err != nil {
				return err
			}
			in.heldAt = point{driftX, driftY}
			in.p.setPointer(in.heldAt)
			if err := pauseInput(ctx, hold-half); err != nil {
				return err
			}
			x, y = in.heldAt.x, in.heldAt.y
		} else {
			if err := pauseInput(ctx, hold); err != nil {
				return err
			}
		}
	}
	zero := 0
	if err := (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseReleased, X: x, Y: y, Button: button, Buttons: &zero, ClickCount: 1}).Call(page); err != nil {
		return err
	}
	in.held = ""
	return nil
}

func naturalAction(ctx context.Context, s *running, p *pageState, guard *targetGuard, a domain.BrowserAction) error {
	in := newInputSession(p, guard)
	if s.input.Profile.EffectiveBehaviorMode() == domain.BehaviorHuman {
		in.persona = newMotorPersona(s.input.Profile.Seed, s.macShortcuts())
	}
	defer in.release()
	if err := p.inputCheck(ctx, in.guard, in.revision); err != nil {
		return err
	}
	switch a.Type {
	case "click":
		return naturalClick(ctx, in)
	case "hover":
		return hoverElementWithPersona(ctx, guard, true, in.persona)
	case "pointer":
		return naturalPointer(ctx, in, a)
	case "scroll":
		return naturalScroll(ctx, in, a)
	case "press":
		return naturalPress(ctx, in, a.Key, s.macShortcuts())
	case "fill", "type":
		return naturalType(ctx, in, a.Text, a.Type == "fill", s.macShortcuts())
	}
	return failure("BROWSER_ACTION_FAILED", "Unsupported natural browser action.")
}

func naturalClick(ctx context.Context, in *inputSession) error {
	p, revision := in.p, in.revision
	var e error
	guard := in.guard
	if guard == nil || guard.node.element == nil {
		return failure("TARGET_NOT_FOUND", "Choose an element before clicking.")
	}
	el := guard.node.element
	if e = waitActionReady(ctx, el, true, true); e != nil {
		return e
	}
	if e = scrollActionElement(ctx, guard); e != nil {
		return e
	}
	safePoint, shape, e := actionElementPointWithShape(ctx, guard, true)
	if e != nil {
		return e
	}
	quads := make([]proto.DOMQuad, 0, len(shape.Quads))
	for _, quad := range shape.Quads {
		if len(quad) == 8 && quad.Area() >= 1 {
			quads = append(quads, quad)
		}
	}
	if len(quads) == 0 {
		return failure("STALE_OBSERVATION", "Click target is no longer visible.")
	}
	index := int(variable(0, float64(len(quads))))
	quad := quads[index]
	elemWidth := 18.0
	if in.persona != nil {
		if minDim := math.Min(math.Hypot(quad[2]-quad[0], quad[3]-quad[1]), math.Hypot(quad[6]-quad[0], quad[7]-quad[1])); minDim >= 4 {
			elemWidth = minDim
		}
	}
	u, v := variable(.35, .65), variable(.35, .65)
	x := (1-u)*(1-v)*quad[0] + u*(1-v)*quad[2] + u*v*quad[4] + (1-u)*v*quad[6]
	y := (1-u)*(1-v)*quad[1] + u*(1-v)*quad[3] + u*v*quad[5] + (1-u)*v*quad[7]
	global, e := locatorPagePoint(ctx, guard, x, y)
	if e != nil {
		return e
	}
	if e = p.moveWithPersona(ctx, guard, revision, global, elemWidth, in.persona); e != nil {
		return e
	}
	if e = p.inputCheck(ctx, guard, revision); e != nil {
		return e
	}
	if e = guard.validateClick(ctx); e != nil {
		return e
	}
	if e = hitTestActionPoint(ctx, guard, x, y); e != nil {
		x, y = safePoint.X, safePoint.Y
		global, e = locatorPagePoint(ctx, guard, x, y)
		if e != nil {
			return e
		}
		if e = p.moveWithPersona(ctx, guard, revision, global, elemWidth, in.persona); e != nil {
			return e
		}
		if e = guard.validateClick(ctx); e != nil {
			return e
		}
		if e = hitTestActionPoint(ctx, guard, x, y); e != nil {
			return e
		}
	}
	current, e := locatorPagePoint(ctx, guard, x, y)
	if e != nil {
		return e
	}
	if current != global {
		return failure("target_not_found", "The target frame moved before input. Inspect it again.")
	}
	return in.click(ctx, global.x, global.y, proto.InputMouseButtonLeft, time.Duration(variable(42, 108))*time.Millisecond)
}

func naturalPointer(ctx context.Context, in *inputSession, a domain.BrowserAction) error {
	p, revision := in.p, in.revision
	var e error
	if a.X == nil || a.Y == nil {
		return failure("TARGET_NOT_FOUND", "Pointer coordinates are required.")
	}
	if e = p.moveWithPersona(ctx, in.guard, revision, point{*a.X, *a.Y}, 18, in.persona); e != nil {
		return e
	}
	button := proto.InputMouseButtonLeft
	if a.Button == "right" {
		button = proto.InputMouseButtonRight
	}
	return in.click(ctx, *a.X, *a.Y, button, time.Duration(variable(42, 108))*time.Millisecond)
}

func naturalScroll(ctx context.Context, in *inputSession, a domain.BrowserAction) error {
	p := in.p
	var e error
	x := 0.0
	if a.X != nil {
		x = *a.X
	}
	y := 0.0
	if a.Y != nil {
		y = *a.Y
	}
	distance := math.Hypot(x, y)
	if distance == 0 {
		return nil
	}
	if in.persona != nil {
		if e = p.ensureEdgeCursor(ctx, in.guard, in.revision, in.persona); e != nil {
			return e
		}
	}
	var weights []float64
	notched := in.persona != nil && !in.persona.trackpad && x == 0 && y != 0
	if notched {
		notches := max(1, int(math.Round(distance/100.0)))
		notches = min(notches, 16)
		weights = make([]float64, notches)
		for i := range weights {
			weights[i] = 1.0 / float64(notches)
		}
	} else {
		count := int(min(max(math.Ceil(distance/variable(65, 115)), 3), 28))
		weights = make([]float64, count)
		total := 0.0
		for i := range weights {
			if in.persona != nil {
				u := (float64(i) + 0.5) / float64(count)
				weights[i] = math.Exp(-2.2*u) * (.15 + math.Sin(math.Pi*(0.15+0.85*u))) * variable(.85, 1.15)
			} else {
				weights[i] = (.12 + math.Pow(math.Sin(math.Pi*(float64(i)+.5)/float64(count)), variable(1.1, 1.8))) * variable(.85, 1.15)
			}
			total += weights[i]
		}
		for i := range weights {
			weights[i] /= total
		}
	}
	sentX, sentY := 0.0, 0.0
	count := len(weights)
	for i, w := range weights {
		delay := time.Duration(variable(17, 43)) * time.Millisecond
		if in.persona != nil {
			if notched {
				delay = time.Duration(variable(35, 80)) * time.Millisecond
			} else {
				delay = time.Duration(max(6, in.persona.reportIntervalMS*variable(0.9, 1.35))) * time.Millisecond
			}
		}
		if e = pauseInput(ctx, delay); e != nil {
			return e
		}
		dx, dy := x*w, y*w
		if i == count-1 {
			dx = x - sentX
			dy = y - sentY
		}
		cursor := p.pointer()
		if e = p.inputCheck(ctx, in.guard, in.revision); e != nil {
			return e
		}
		if err := markDispatch(ctx); err != nil {
			return err
		}
		if e = (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseWheel, X: cursor.x, Y: cursor.y, DeltaX: dx, DeltaY: dy, Button: proto.InputMouseButtonNone}).Call(p.page.Context(ctx)); e != nil {
			return e
		}
		sentX += dx
		sentY += dy
	}
	return pauseInput(ctx, time.Duration(variable(32, 58))*time.Millisecond)
}

func naturalPress(ctx context.Context, in *inputSession, spec string, mac bool) error {

	keys, e := resolveKeys(spec, mac)
	if e != nil {
		return e
	}
	for _, key := range keys {
		if e = in.keyDown(ctx, key); e != nil {
			return e
		}
		if e = pauseInput(ctx, time.Duration(variable(10, 31))*time.Millisecond); e != nil {
			return e
		}
	}
	if e = pauseInput(ctx, time.Duration(variable(42, 106))*time.Millisecond); e != nil {
		return e
	}
	for i := len(keys) - 1; i >= 0; i-- {
		if e = in.keyUp(keys[i]); e != nil {
			return e
		}
	}
	return nil
}

func naturalType(ctx context.Context, in *inputSession, text string, fill, mac bool) error {
	p := in.p
	page := p.page.Context(ctx)
	var e error
	guard := in.guard
	if guard == nil || guard.node.element == nil {
		return failure("TARGET_NOT_FOUND", "Choose an editable element before typing.")
	}
	el := guard.node.element
	if e = waitActionReady(ctx, el, false, false); e != nil {
		return e
	}
	if fill {
		pre, err := precheckFillElement(ctx, el)
		if err != nil {
			return err
		}
		if pre.Tag == "INPUT" && structuredInput(pre.Type) {
			return fillStructuredControl(ctx, guard, text)
		}
	} else {
		if e = ensureActionWritable(ctx, el); e != nil {
			return e
		}
	}
	if e = focusActionElement(ctx, guard); e != nil {
		return e
	}
	if fill {
		modifier := input.ControlLeft
		if mac {
			modifier = input.MetaLeft
		}
		if e = in.keyDown(ctx, modifier); e != nil {
			return e
		}
		if e = in.keyDown(ctx, input.KeyA); e != nil {
			return e
		}
		if e = in.keyUp(input.KeyA); e != nil {
			return e
		}
		if e = in.keyUp(modifier); e != nil {
			return e
		}
		if e = guard.verifyDocument(ctx); e != nil {
			return e
		}
		if e = in.keyDown(ctx, input.Backspace); e != nil {
			return e
		}
		if e = in.keyUp(input.Backspace); e != nil {
			return e
		}
	}
	previous := ""
	var previousKey *desktopKey
	tempo := variable(72, 113)
	if in.persona != nil {
		tempo = in.persona.baseTempoMS * variable(0.85, 1.15)
	}
	shiftHeld := false
	clusters := graphemeClusters(text)
	typoEligible := in.persona != nil && len(clusters) >= 8
	typoInjected := false
	var heldRolloverKey input.Key
	var heldRolloverActive bool
	releaseRollover := func() error {
		if !heldRolloverActive {
			return nil
		}
		err := in.keyUp(heldRolloverKey)
		heldRolloverActive = false
		return err
	}

	for index, cluster := range clusters {
		if e = checkContext(ctx); e != nil {
			return e
		}
		if in.persona != nil {
			tempo = tempo*.82 + variable(in.persona.baseTempoMS*.82, in.persona.baseTempoMS*1.25)*.18
		} else {
			tempo = tempo*.82 + variable(70, 115)*.18
		}
		flight := tempo * variable(.25, .52)
		currentKey := desktopKeys[cluster]
		flight += reachCost(currentKey, previousKey)
		if heldRolloverActive {
			flight = variable(14, 34)
		}
		if strings.TrimSpace(previous) == "" && previous != "" {
			flight += variable(55, 145)
		}
		if strings.ContainsAny(previous, ".!?,;:") {
			flight += variable(90, 245)
		}
		if e = pauseInput(ctx, time.Duration(max(8, flight))*time.Millisecond); e != nil {
			return e
		}
		if index == len(clusters)-1 {
			if err := guard.verifyDocumentAndFocus(ctx); err != nil {
				return err
			}
		} else {
			focused, fErr := actionElementFocused(ctx, el)
			if cancelled := checkContext(ctx); cancelled != nil {
				return cancelled
			}
			if fErr != nil {
				return failure("STALE_OBSERVATION", "Input focus could not be inspected while typing. Observe the page again.")
			}
			if !focused {
				return failure("STALE_OBSERVATION", "Input focus changed while typing.")
			}
		}
		ascii := len(cluster) == 1 && cluster[0] >= 32 && cluster[0] <= 126
		if ascii {
			ch := rune(cluster[0])
			shifted := unicode.IsUpper(ch) || strings.ContainsRune("~!@#$%^&*()_+{}|:\"<>?", ch)
			if shifted || shiftHeld {
				if e = releaseRollover(); e != nil {
					return e
				}
			}
			if shiftHeld && !shifted {
				if e = in.keyUp(input.ShiftLeft); e != nil {
					return e
				}
				shiftHeld = false
			}
			if shifted && !shiftHeld {
				if e = in.keyDown(ctx, input.ShiftLeft); e != nil {
					return e
				}
				shiftHeld = true
			}
			if typoEligible && !typoInjected && !shifted && !shiftHeld && index > 1 && index < len(clusters)-2 && !in.persona.shortBudget(ctx) {
				if typoRune, ok := adjacentTypoRune(ch); ok && in.persona.rng().Float64() < in.persona.typoRate {
					if state, sErr := inspectTypoField(ctx, el); sErr == nil && state.Safe {
						typoEligible = true
						if e = releaseRollover(); e != nil {
							return e
						}
						typoKey := input.Key(typoRune)
						if e = in.keyDown(ctx, typoKey); e != nil {
							return e
						}
						if e = pauseInput(ctx, time.Duration(tempo*variable(.4, .75))*time.Millisecond); e != nil {
							return e
						}
						if e = in.keyUp(typoKey); e != nil {
							return e
						}
						if e = pauseInput(ctx, time.Duration(variable(85, 155))*time.Millisecond); e != nil {
							return e
						}
						if e = guard.verifyDocumentAndFocus(ctx); e != nil {
							return e
						}
						afterTypo, readErr := readTypoValue(ctx, el)
						if readErr != nil {
							return failure("BROWSER_ACTION_FAILED", "The element could not be inspected during typo recovery.")
						}
						if afterTypo != state.Value {
							if e = in.keyDown(ctx, input.Backspace); e != nil {
								return e
							}
							if e = in.keyUp(input.Backspace); e != nil {
								return e
							}
							afterUndo, undoErr := readTypoValue(ctx, el)
							if undoErr != nil || afterUndo != state.Value {
								return failure("BROWSER_ACTION_FAILED", "The element value changed unexpectedly after typo recovery.")
							}
							if e = pauseInput(ctx, time.Duration(variable(55, 110))*time.Millisecond); e != nil {
								return e
							}
							typoInjected = true
						} else {
							typoEligible = false
						}
					} else if sErr == nil && !state.Safe {
						typoEligible = false
					}
				}
			}
			key := input.Key(ch)
			if e = in.keyDown(ctx, key); e != nil {
				return e
			}
			if e = releaseRollover(); e != nil {
				return e
			}
			canRollover := false
			if in.persona != nil && !shifted && !shiftHeld && currentKey != nil && index+1 < len(clusters) {
				nextCluster := clusters[index+1]
				if len(nextCluster) == 1 && nextCluster[0] >= 32 && nextCluster[0] <= 126 {
					nextCh := rune(nextCluster[0])
					nextShifted := unicode.IsUpper(nextCh) || strings.ContainsRune("~!@#$%^&*()_+{}|:\"<>?", nextCh)
					if nextKey := desktopKeys[nextCluster]; !nextShifted && nextKey != nil && nextCh != ch &&
						currentKey.hand != "thumb" && nextKey.hand != "thumb" && currentKey.hand != nextKey.hand &&
						in.persona.rng().Float64() < in.persona.rolloverRate {
						canRollover = true
					}
				}
			}
			if canRollover {
				heldRolloverKey = key
				heldRolloverActive = true
			} else {
				if e = pauseInput(ctx, time.Duration(tempo*variable(.43, .82))*time.Millisecond); e != nil {
					return e
				}
				if e = in.keyUp(key); e != nil {
					return e
				}
			}
		} else {
			if e = releaseRollover(); e != nil {
				return e
			}
			if shiftHeld {
				if e = in.keyUp(input.ShiftLeft); e != nil {
					return e
				}
				shiftHeld = false
			}
			if e = p.inputCheck(ctx, in.guard, in.revision); e != nil {
				return e
			}
			if index == len(clusters)-1 {
				if err := guard.verifyDocumentAndFocus(ctx); err != nil {
					return err
				}
			}
			if in.persona != nil {
				if e = imeComposeAndCommit(ctx, in, cluster, tempo); e != nil {
					return e
				}
			} else {
				if err := markDispatch(ctx); err != nil {
					return err
				}
				if e = page.InsertText(cluster); e != nil {
					return e
				}
				if e = pauseInput(ctx, time.Duration(tempo*variable(.5, 1.05))*time.Millisecond); e != nil {
					return e
				}
			}
		}
		previous = cluster
		previousKey = currentKey
	}
	if e = releaseRollover(); e != nil {
		return e
	}
	if shiftHeld {
		if e = in.keyUp(input.ShiftLeft); e != nil {
			return e
		}
	}
	return nil
}

func graphemeClusters(text string) []string {
	out := []string{}
	var current []rune
	joinNext := false
	for _, r := range text {
		combining := unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == 0xfe0f || r == 0xfe0e || r >= 0x1f3fb && r <= 0x1f3ff
		if len(current) == 0 || combining || joinNext || r == 0x200d {
			current = append(current, r)
		} else {
			out = append(out, string(current))
			current = []rune{r}
		}
		joinNext = r == 0x200d
	}
	if len(current) > 0 {
		out = append(out, string(current))
	}
	return out
}
