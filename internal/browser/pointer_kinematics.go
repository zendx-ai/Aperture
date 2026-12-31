package browser

import (
	"context"
	"math"
	"math/rand"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

type point struct{ x, y float64 }

type pointerSample struct {
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	Timestamp float64 `json:"timestamp"`
}

type pointerMoveOptions struct {
	persona       *motorPersona
	tremorPhase   float64
	minDistance   float64
	maxSamples    int
	intervalMinMS float64
	intervalMaxMS float64
	bendCap       float64
	bendMinFrac   float64
	bendMaxFrac   float64
	firstMin      float64
	firstMax      float64
	secondMin     float64
	secondMax     float64
	secondBendMin float64
	secondBendMax float64
	randSrc       *rand.Rand
	useBatch      bool
	button        proto.InputMouseButton
	buttons       *int
	// beforeStep runs before each dispatched mouse move; final is true on the terminal point.
	beforeStep func(ctx context.Context, pos point, final bool) error
	// onDispatched runs after a move succeeds.
	onDispatched func(pos point)
}

func smoothstep5(t float64) float64 {
	return math.Pow(t, 3) * (10 - 15*t + 6*t*t)
}

func cubicBezierPoint(start, first, second, end point, t float64) point {
	inv := 1 - t
	return point{
		x: inv*inv*inv*start.x + 3*inv*inv*t*first.x + 3*inv*t*t*second.x + t*t*t*end.x,
		y: inv*inv*inv*start.y + 3*inv*inv*t*first.y + 3*inv*t*t*second.y + t*t*t*end.y,
	}
}

func randFloat(r *rand.Rand, lo, hi float64) float64 {
	if r != nil {
		return lo + r.Float64()*(hi-lo)
	}
	return variable(lo, hi)
}

func randInt2(r *rand.Rand) int {
	if r != nil {
		return r.Intn(2)
	}
	return rand.Intn(2)
}

func computeCubicControlPoints(from, to point, opts pointerMoveOptions) (point, point, float64, float64, float64) {
	dx, dy := to.x-from.x, to.y-from.y
	distance := math.Hypot(dx, dy)
	bend := math.Min(opts.bendCap, distance*randFloat(opts.randSrc, opts.bendMinFrac, opts.bendMaxFrac))
	if randInt2(opts.randSrc) == 0 {
		bend = -bend
	}
	firstAlong := randFloat(opts.randSrc, opts.firstMin, opts.firstMax)
	secondAlong := randFloat(opts.randSrc, opts.secondMin, opts.secondMax)
	secondBend := bend * randFloat(opts.randSrc, opts.secondBendMin, opts.secondBendMax)
	first := point{x: from.x + dx*firstAlong - dy/distance*bend, y: from.y + dy*firstAlong + dx/distance*bend}
	second := point{x: from.x + dx*secondAlong - dy/distance*secondBend, y: from.y + dy*secondAlong + dx/distance*secondBend}
	return first, second, dx, dy, distance
}

func movePointerAlongCurve(ctx context.Context, p *pageState, from, to point, duration time.Duration, opts pointerMoveOptions) error {
	dx, dy := to.x-from.x, to.y-from.y
	distance := math.Hypot(dx, dy)
	minDist := opts.minDistance
	if minDist <= 0 {
		minDist = 0.5
	}
	if distance < minDist {
		return nil
	}
	first, second, dx, dy, distance := computeCubicControlPoints(from, to, opts)
	maxSamples := opts.maxSamples
	if maxSamples <= 0 {
		maxSamples = 100
	}
	durationMS := float64(max(1, duration.Milliseconds()))
	started := time.Now()
	button := opts.button
	if button == "" {
		button = proto.InputMouseButtonNone
	}
	for sample := 0; sample < maxSamples; sample++ {
		var intervalMS float64
		if opts.persona != nil {
			intervalMS = max(5, opts.persona.reportIntervalMS*randFloat(opts.randSrc, 0.8, 1.25))
		} else {
			intervalMS = randFloat(opts.randSrc, opts.intervalMinMS, opts.intervalMaxMS)
		}
		if err := pauseInput(ctx, time.Duration(intervalMS)*time.Millisecond); err != nil {
			return err
		}
		elapsed := min(max(float64(time.Since(started).Milliseconds())/durationMS, 0), 1)
		progress := smoothstep5(elapsed)
		if opts.persona != nil {
			progress = warpAsymmetricProgress(elapsed, opts.persona.jerkSkew)
		}
		final := elapsed >= 1 || sample == maxSamples-1
		pos := to
		if !final {
			pos = cubicBezierPoint(from, first, second, to, progress)
			if opts.persona != nil {
				tSec := float64(time.Since(started).Milliseconds()) / 1000.0
				tremor := opts.persona.tremorAmp * math.Pow(1-progress, 2) * math.Sin(2*math.Pi*opts.persona.tremorFreqHz*tSec+opts.tremorPhase)
				pos.x += (-dy / distance) * tremor
				pos.y += (dx / distance) * tremor
			}
		}
		if opts.beforeStep != nil {
			if err := opts.beforeStep(ctx, pos, final); err != nil {
				return err
			}
		}
		if opts.useBatch && p.owner != nil && p.owner.input.Profile.Engine == domain.EngineChromiumPersona && opts.persona != nil && !p.owner.inputBatchUnsupported.Load() && !final {
			samples := buildInterpolatedPointerBatch(p.pointer(), pos, float64(time.Now().UnixMilli()), 3)
			if err := dispatchMouseMoveBatch(ctx, p, samples); err != nil {
				return err
			}
		} else {
			if err := (proto.InputDispatchMouseEvent{
				Type:    proto.InputDispatchMouseEventTypeMouseMoved,
				X:       pos.x,
				Y:       pos.y,
				Button:  button,
				Buttons: opts.buttons,
			}).Call(p.page.Context(ctx)); err != nil {
				return err
			}
		}
		if opts.onDispatched != nil {
			opts.onDispatched(pos)
		} else {
			p.setPointer(pos)
		}
		if final {
			return nil
		}
	}
	return nil
}

func releaseMouseButton(p *pageState, pos point, button proto.InputMouseButton) {
	cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	zero := 0
	_ = (proto.InputDispatchMouseEvent{
		Type:       proto.InputDispatchMouseEventTypeMouseReleased,
		X:          pos.x,
		Y:          pos.y,
		Button:     button,
		Buttons:    &zero,
		ClickCount: 1,
	}).Call(p.page.Context(cleanup))
}

func buildInterpolatedPointerBatch(prev, next point, endTimeMS float64, count int) []pointerSample {
	if count < 2 {
		return []pointerSample{{X: next.x, Y: next.y, Timestamp: endTimeMS / 1000.0}}
	}
	samples := make([]pointerSample, count)
	stepMS := 2.5
	startMS := endTimeMS - stepMS*float64(count-1)
	for i := 0; i < count; i++ {
		t := float64(i+1) / float64(count)
		samples[i] = pointerSample{
			X:         prev.x + (next.x-prev.x)*t,
			Y:         prev.y + (next.y-prev.y)*t,
			Timestamp: (startMS + stepMS*float64(i)) / 1000.0,
		}
	}
	return samples
}

func isCDPMethodUnsupported(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "-32601") || strings.Contains(msg, "wasn't found") || strings.Contains(msg, "method not found")
}

func dispatchMouseMoveBatch(ctx context.Context, p *pageState, samples []pointerSample) error {
	if len(samples) == 0 {
		return nil
	}
	if p.owner == nil || p.owner.input.Profile.Engine != domain.EngineChromiumPersona || p.owner.inputBatchUnsupported.Load() || len(samples) == 1 {
		last := samples[len(samples)-1]
		return (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: last.X, Y: last.Y, Button: proto.InputMouseButtonNone}).Call(p.page.Context(ctx))
	}
	return dispatchMouseMoveBatchVia(ctx, func(callCtx context.Context, payload any) error {
		_, callErr := p.owner.browser.Call(callCtx, string(p.page.SessionID), "Input.dispatchMouseMoveBatch", payload)
		return callErr
	}, p.owner, samples, func(s pointerSample) error {
		return (proto.InputDispatchMouseEvent{Type: proto.InputDispatchMouseEventTypeMouseMoved, X: s.X, Y: s.Y, Button: proto.InputMouseButtonNone}).Call(p.page.Context(ctx))
	})
}

func dispatchMouseMoveBatchVia(ctx context.Context, sendBatch func(context.Context, any) error, owner *running, samples []pointerSample, fallbackSingle func(pointerSample) error) error {
	payload := struct {
		Samples []pointerSample `json:"samples"`
	}{Samples: samples}
	err := sendBatch(ctx, payload)
	if err == nil {
		return nil
	}
	if !isCDPMethodUnsupported(err) {
		return err
	}
	if owner != nil {
		owner.inputBatchUnsupported.Store(true)
	}
	return fallbackSingle(samples[len(samples)-1])
}
