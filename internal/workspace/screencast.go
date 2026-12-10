package workspace

import (
	"context"
	"slices"
	"sync"

	"aperture/internal/domain"
)

type ScreencastSession struct {
	w              *Workspace
	sessionID      string
	generation     int
	allowedOrigins []string
	rt             domain.ScreencastRuntime
	mu             sync.Mutex
	closed         bool
	frames         <-chan domain.ScreencastFrame
	stopRuntime    func()
	ctx            context.Context
	cancel         context.CancelFunc
}

func (s *ScreencastSession) Frames() <-chan domain.ScreencastFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frames
}

func (s *ScreencastSession) Done() <-chan struct{} { return s.ctx.Done() }

func (s *ScreencastSession) attachRuntime(frames <-chan domain.ScreencastFrame, stop func()) bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		if stop != nil {
			stop()
		}
		return false
	}
	s.frames = frames
	s.stopRuntime = stop
	s.mu.Unlock()
	return true
}

func (s *ScreencastSession) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	stop := s.stopRuntime
	hasRuntime := stop != nil || s.frames != nil
	s.stopRuntime = nil
	cancel := s.cancel
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.w.screencastMu.Lock()
	isCurrent := s.w.screencastViewers[s.sessionID] == s
	s.w.screencastMu.Unlock()
	if isCurrent && hasRuntime && s.rt != nil {
		s.rt.ReleaseScreencastInputs(s.sessionID)
	}
	if stop != nil {
		stop()
	}
	if isCurrent {
		s.w.screencastMu.Lock()
		if s.w.screencastViewers[s.sessionID] == s {
			delete(s.w.screencastViewers, s.sessionID)
		}
		s.w.screencastMu.Unlock()
	}
}

func (s *ScreencastSession) DispatchInput(ctx context.Context, in domain.ScreencastInput) error {
	if s.ctx.Err() != nil {
		return fail("viewer_closed", "Screencast viewer closed.", 409)
	}
	m := s.w.lock(s.sessionID)
	m.Lock()
	defer m.Unlock()
	if s.ctx.Err() != nil {
		return fail("viewer_closed", "Screencast viewer closed.", 409)
	}
	inputCtx, doneInput, err := s.w.beginInput(ctx, s.sessionID, domain.Principal{Kind: "human", ID: "local-user"}, s.generation, nil)
	if err != nil {
		return err
	}
	defer doneInput()
	s.w.touch(s.sessionID)
	if err := s.rt.ScreencastInput(inputCtx, s.sessionID, s.allowedOrigins, in); err != nil {
		return asError(err)
	}
	return nil
}

func (w *Workspace) OpenScreencast(ctx context.Context, sessionID string, p domain.Principal) (*ScreencastSession, error) {
	if err := human(p); err != nil {
		return nil, err
	}
	rt, ok := w.runtime.(domain.ScreencastRuntime)
	if !ok {
		return nil, fail("not_implemented", "Screencast viewer is not available on this runtime.", 501)
	}

	w.controlMu.Lock()
	s, err := w.session(sessionID)
	if err != nil {
		w.controlMu.Unlock()
		return nil, err
	}
	if s.Purpose == domain.LaunchMaintenance {
		w.controlMu.Unlock()
		return nil, fail("maintenance_session", "This session is reserved for internal maintenance.", 409)
	}
	if s.Status != "running" || s.CleanupPending {
		w.controlMu.Unlock()
		return nil, fail("session_not_running", "The browser session is not running.", 409)
	}
	if s.Control != "human" {
		w.controlMu.Unlock()
		return nil, fail("control_required", "Take control of this session before opening interactive screencast.", 409)
	}
	if _, err := w.grantLocked(sessionID, p, nil); err != nil {
		w.controlMu.Unlock()
		return nil, err
	}

	viewCtx, viewCancel := context.WithCancel(context.Background())
	viewer := &ScreencastSession{
		w:              w,
		sessionID:      sessionID,
		generation:     s.Generation,
		allowedOrigins: slices.Clone(s.AllowedOrigins),
		rt:             rt,
		ctx:            viewCtx,
		cancel:         viewCancel,
	}

	w.screencastMu.Lock()
	if existing := w.screencastViewers[sessionID]; existing != nil {
		w.screencastMu.Unlock()
		w.controlMu.Unlock()
		viewCancel()
		return nil, fail("viewer_active", "Another interactive screencast viewer is already connected to this session.", 409)
	}
	w.screencastViewers[sessionID] = viewer
	w.screencastMu.Unlock()
	w.controlMu.Unlock()

	frames, stopRuntime, err := rt.StartScreencast(domain.HumanInputContext(ctx), sessionID, viewer.allowedOrigins)
	if err != nil {
		viewer.Close()
		return nil, asError(err)
	}
	if !viewer.attachRuntime(frames, stopRuntime) {
		viewer.Close()
		return nil, fail("viewer_closed", "Screencast viewer closed while initializing.", 409)
	}

	// Re-verify control/session state did not shift while StartScreencast initialized.
	w.controlMu.Lock()
	cur, curErr := w.session(sessionID)
	stillValid := curErr == nil && cur.Status == "running" && !cur.CleanupPending && cur.Control == "human" && cur.Generation == viewer.generation
	w.controlMu.Unlock()
	if !stillValid {
		viewer.Close()
		return nil, fail("control_changed", "Session control changed while attaching screencast.", 409)
	}
	return viewer, nil
}

func (w *Workspace) syncScreencastControl(s domain.Session) {
	w.screencastMu.Lock()
	viewer := w.screencastViewers[s.ID]
	w.screencastMu.Unlock()
	if viewer == nil {
		return
	}
	if s.Status != "running" || s.CleanupPending || s.Control != "human" || s.Generation != viewer.generation {
		viewer.Close()
	}
}

func (w *Workspace) closeAllScreencasts() {
	w.screencastMu.Lock()
	viewers := make([]*ScreencastSession, 0, len(w.screencastViewers))
	for _, v := range w.screencastViewers {
		viewers = append(viewers, v)
	}
	w.screencastMu.Unlock()
	for _, v := range viewers {
		v.Close()
	}
}
