package browser

import (
	"context"
	"fmt"
	"math"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

func defaultDisplay() domain.DisplayConfiguration {
	return domain.DisplayConfiguration{Physical: domain.Viewport{Width: 1920, Height: 1080}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 1920, Height: 1080}, Source: "default"}
}

// Chromium reads the --screen-info size and work-area insets in physical
// pixels and divides both by devicePixelRatio (headless SetDisplayGeometry).
// The host's work area and its offsets are logical, so scale the insets up.
func screenInfo(d domain.DisplayConfiguration) string {
	w := int(math.Round(float64(d.Physical.Width) / d.ScaleFactor))
	h := int(math.Round(float64(d.Physical.Height) / d.ScaleFactor))
	// Truncation keeps Chromium's ceiled division at the logical inset.
	px := func(logical int) int { return int(float64(max(0, logical)) * d.ScaleFactor) }
	return fmt.Sprintf("{0,0 %dx%d devicePixelRatio=%g workAreaLeft=%d workAreaTop=%d workAreaRight=%d workAreaBottom=%d}", d.Physical.Width, d.Physical.Height, d.ScaleFactor, px(d.Left), px(d.Top), px(w-d.Left-d.WorkArea.Width), px(h-d.Top-d.WorkArea.Height))
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

const geometryJS = `() => ({innerWidth,innerHeight,outerWidth,outerHeight,screenWidth:screen.width,screenHeight:screen.height,devicePixelRatio,availWidth:screen.availWidth,availHeight:screen.availHeight})`

func (s *running) correctGeometry(parent context.Context, p *rod.Page) domain.SessionGeometry {
	return s.measureGeometry(parent, p, false)
}

func (s *running) measureGeometry(parent context.Context, p *rod.Page, resize bool) domain.SessionGeometry {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	g := domain.SessionGeometry{Requested: s.input.Profile.Viewport}
	if s.worker() {
		g.VirtualDisplay = &domain.DisplayConfiguration{Physical: s.input.Profile.Viewport, ScaleFactor: 1, WorkArea: s.input.Profile.Viewport, Source: "xvfb"}
	}
	if (s.input.Display == domain.DisplayHeadless || s.virtual != nil) && !s.worker() {
		d := s.display
		g.VirtualDisplay = &d
	}
	var state *pageState
	var pageID string
	s.mu.Lock()
	for _, candidate := range s.pages {
		if candidate.page == p || (candidate.page != nil && candidate.page.TargetID == p.TargetID) {
			state = candidate
			pageID = candidate.id
			break
		}
	}
	s.mu.Unlock()
	if s.checkDialog() != nil {
		g.Reason = "dialog_open"
		s.mu.Lock()
		s.geometries[p.TargetID] = g
		s.mu.Unlock()
		return g
	}
	probeCtx, stopDialog := s.interruptOnDialog(ctx, pageID)
	defer stopDialog()

	var worldID proto.RuntimeExecutionContextID
	var frameID proto.PageFrameID
	evalGeometry := func() error {
		client := p.Context(probeCtx)
		if worldID == 0 && state != nil {
			state.mu.Lock()
			frameID = state.topFrame
			for id, doc := range state.documents {
				if doc.parent == "" && doc.session == p.SessionID && doc.world != 0 {
					frameID, worldID = id, doc.world
					break
				}
			}
			state.mu.Unlock()
		}
		for attempt := 0; attempt < 2; attempt++ {
			if worldID == 0 {
				if frameID == "" {
					tree, err := (proto.PageGetFrameTree{}).Call(client)
					if err != nil {
						return err
					}
					if tree == nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
						return failure("stale_observation", "Page frame metadata was unavailable.")
					}
					frameID = tree.FrameTree.Frame.ID
				}
				world, err := (proto.PageCreateIsolatedWorld{FrameID: frameID, WorldName: "aperture-observation"}).Call(client)
				if err != nil {
					return err
				}
				worldID = world.ExecutionContextID
			}
			res, err := (proto.RuntimeCallFunctionOn{
				ExecutionContextID:  worldID,
				FunctionDeclaration: geometryJS,
				ReturnByValue:       true,
				AwaitPromise:        true,
			}).Call(client)
			if err != nil {
				if attempt == 0 {
					worldID, frameID = 0, ""
					continue
				}
				return err
			}
			if res.ExceptionDetails != nil || res.Result == nil {
				return failure("browser_action_failed", "Geometry measurement failed.")
			}
			return res.Result.Value.Unmarshal(&g.Observed)
		}
		return failure("browser_action_failed", "Geometry measurement failed.")
	}

	for attempt := 0; attempt < 4; attempt++ {
		if s.checkDialog() != nil {
			g.Reason = "dialog_open"
			break
		}
		if err := evalGeometry(); err != nil {
			if s.checkDialog() != nil || (probeCtx.Err() != nil && ctx.Err() == nil && parent.Err() == nil) {
				g.Reason = "dialog_open"
			} else {
				g.Reason = "measurement_failed"
			}
			break
		}
		s.mu.Lock()
		humanWindow := s.humanWindow
		s.mu.Unlock()
		if humanWindow {
			g.Reason = "user_window_state"
			break
		}
		var window *proto.BrowserGetWindowForTargetResult
		if !s.worker() {
			var err error
			window, err = (proto.BrowserGetWindowForTarget{TargetID: p.TargetID}).Call(s.browser.Context(ctx))
			if err != nil || window == nil {
				g.Reason = "window_bounds_unavailable"
				break
			}
			if window.Bounds == nil {
				bounds, err := (proto.BrowserGetWindowBounds{WindowID: window.WindowID}).Call(s.browser.Context(ctx))
				if err != nil || bounds == nil || bounds.Bounds == nil {
					g.Reason = "window_bounds_unavailable"
					break
				}
				window.Bounds = bounds.Bounds
			}
			if window.Bounds.WindowState != "" && window.Bounds.WindowState != proto.BrowserWindowStateNormal {
				g.Reason = "user_window_state"
				break
			}
		}
		if !s.worker() && s.input.Display != domain.DisplayHeadless && ((g.Observed.AvailWidth > 0 && g.Requested.Width > g.Observed.AvailWidth) || (g.Observed.AvailHeight > 0 && g.Requested.Height > g.Observed.AvailHeight)) {
			g.Reason = "exceeds_display"
			break
		}
		if abs(g.Observed.InnerWidth-g.Requested.Width) <= 2 && abs(g.Observed.InnerHeight-g.Requested.Height) <= 2 {
			g.Verified = true
			break
		}
		g.Reason = "viewport_mismatch"
		if s.worker() {
			break
		}
		if !resize {
			g.Reason = "user_window_state"
			break
		}
		if window.Bounds.Width == nil || window.Bounds.Height == nil {
			g.Reason = "window_bounds_unavailable"
			break
		}
		w := *window.Bounds.Width + g.Requested.Width - g.Observed.InnerWidth
		h := *window.Bounds.Height + g.Requested.Height - g.Observed.InnerHeight
		s.windowMu.Lock()
		s.mu.Lock()
		humanWindow = s.humanWindow
		s.mu.Unlock()
		if humanWindow {
			s.windowMu.Unlock()
			g.Reason = "user_window_state"
			break
		}
		err := (proto.BrowserSetWindowBounds{WindowID: window.WindowID, Bounds: &proto.BrowserBounds{Width: &w, Height: &h}}).Call(s.browser.Context(ctx))
		s.windowMu.Unlock()
		if err != nil {
			g.Reason = "resize_failed"
			break
		}
		select {
		case <-ctx.Done():
			g.Reason = "resize_timeout"
		case <-time.After(80 * time.Millisecond):
		}
	}
	if g.Verified {
		g.Reason = ""
	}
	s.mu.Lock()
	if s.humanWindow {
		g.Verified = false
		g.Reason = "user_window_state"
	}
	s.geometries[p.TargetID] = g
	s.mu.Unlock()
	return g
}

func (r *Runtime) Show(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	s, err := r.get(id)
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	if s.worker() {
		return domain.RuntimeSessionInfo{}, failure("DISPLAY_UNSUPPORTED", "The worker window is inside Xvfb. Use the workspace preview; it has no native host window.")
	}
	if s.virtual != nil {
		return domain.RuntimeSessionInfo{}, failure("DISPLAY_UNSUPPORTED", "This window runs on the server's virtual display. Use the workspace preview.")
	}
	if s.input.Display == domain.DisplayHeadless {
		return domain.RuntimeSessionInfo{}, failure("DISPLAY_UNSUPPORTED", "Reopen this headless session in a window to show it.")
	}
	p, err := s.current("")
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	showing, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	window, err := (proto.BrowserGetWindowForTarget{TargetID: p.page.TargetID}).Call(s.browser.Context(showing))
	if err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	if window != nil && window.Bounds != nil && window.Bounds.WindowState == proto.BrowserWindowStateMinimized {
		err = (proto.BrowserSetWindowBounds{WindowID: window.WindowID, Bounds: &proto.BrowserBounds{WindowState: proto.BrowserWindowStateNormal}}).Call(s.browser.Context(showing))
		if err != nil {
			return domain.RuntimeSessionInfo{}, err
		}
	}
	if err = (proto.TargetActivateTarget{TargetID: p.page.TargetID}).Call(s.browser.Context(showing)); err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	if err = (proto.PageBringToFront{}).Call(p.page.Context(showing)); err != nil {
		return domain.RuntimeSessionInfo{}, err
	}
	s.measureGeometry(showing, p.page, true)
	return r.Info(showing, id)
}

// WindowTakenOver stops viewport correction for the rest of this session.
func (r *Runtime) ControlChanged(id, controller string, generation int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s := r.sessions[id]; s != nil {
		if loading := s.currentLoading(); loading != nil && loading.overrides != nil {
			loading.overrides.handoff(generation)
		}
	}
	if r.controllers == nil {
		r.controllers = map[string]string{}
	}
	if r.dialogFaults[id] && controller == "agent" {
		return
	}
	if controller == "human" {
		delete(r.dialogFaults, id)
	}
	r.controllers[id] = controller
}

func (r *Runtime) DialogAttentionResolved(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.dialogFaults, id)
}

func (r *Runtime) dialogStateFailed(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.controllers == nil {
		r.controllers = map[string]string{}
	}
	if r.dialogFaults == nil {
		r.dialogFaults = map[string]bool{}
	}
	r.dialogFaults[id] = true
	r.controllers[id] = "attention"
}

func (s *running) controllerKind() string {
	if s.runtime != nil {
		s.runtime.mu.Lock()
		controller := s.runtime.controllers[s.input.SessionID]
		s.runtime.mu.Unlock()
		if controller != "" {
			return controller
		}
	}
	if s.input.Controller == "" {
		return "agent"
	}
	return s.input.Controller
}

func (r *Runtime) WindowTakenOver(id string) {
	if s, err := r.get(id); err == nil {
		// Serialize takeover with a resize already dispatched to the window.
		s.windowMu.Lock()
		defer s.windowMu.Unlock()
		s.mu.Lock()
		s.humanWindow = true
		for id, geometry := range s.geometries {
			geometry.Verified, geometry.Reason = false, "user_window_state"
			s.geometries[id] = geometry
		}
		s.mu.Unlock()
	}
}
