package browser

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"
	"unicode/utf16"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

const (
	screencastFrameQueueCap   = 3
	screencastFrameHistory    = 64
	screencastAckTimeout      = 2 * time.Second
	screencastStartAttempts   = 3
	screencastWatchInterval   = 120 * time.Millisecond
	screencastFirstFrameTicks = 10
)

type screencastKey struct {
	key       string
	code      string
	keyCode   int
	modifiers int
}

type rawScreencastMsg struct {
	sessionID    proto.TargetSessionID
	captureEpoch uint64
	ev           *proto.PageScreencastFrame
}

type screencastState struct {
	mu             sync.Mutex
	running        *running
	pageID         string
	sessionID      proto.TargetSessionID
	docKey         string
	origin         string
	width          int
	height         int
	dpr            float64
	allowedOrigins []string
	frameSet       map[string]bool
	frameOrder     []string
	frames         chan domain.ScreencastFrame
	rawFrames      chan rawScreencastMsg
	navCh          chan struct{}
	ctx            context.Context
	cancel         context.CancelFunc
	done           chan struct{}
	heldButton     proto.InputMouseButton
	heldX, heldY   float64
	pressedKeys    []screencastKey
	composing      bool
	// Owned by the watch loop after the first start.
	startsLeft     int
	frameTicksLeft int
}

// Only the stream owner issues start and stop commands. A new viewer must
// not start until the previous worker's last stop has returned.
func (sc *screencastState) close() {
	sc.cancel()
	<-sc.done
}

func (sc *screencastState) finish() {
	sc.cancel()
	sc.stopTargetScreencast()
	s := sc.running
	s.mu.Lock()
	if s.screencast == sc {
		s.screencast = nil
	}
	s.mu.Unlock()
	close(sc.frames)
	close(sc.done)
}

func (sc *screencastState) invalidateFramesLocked() {
	sc.running.screencastEpoch.Add(1)
	sc.docKey = ""
	clear(sc.frameSet)
	sc.frameOrder = nil
	// A slow consumer may still have images from the previous document.
	for {
		select {
		case <-sc.frames:
		default:
			return
		}
	}
}

func (sc *screencastState) stopTargetScreencast() {
	sc.frameTicksLeft = 0
	sc.mu.Lock()
	targetSess := sc.sessionID
	sc.sessionID = ""
	// The worker is the only receiver here. Frame producers use sc.mu.
	for range len(sc.rawFrames) {
		<-sc.rawFrames
	}
	sc.invalidateFramesLocked()
	sc.mu.Unlock()

	sc.releaseAllInputs()
	if targetSess == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = sc.running.browser.Call(ctx, string(targetSess), (proto.PageStopScreencast{}).ProtoReq(), proto.PageStopScreencast{})
}

func (sc *screencastState) releaseAllInputs() {
	sc.mu.Lock()
	r := sc.running
	pageID := sc.pageID
	heldBtn := sc.heldButton
	hx, hy := sc.heldX, sc.heldY
	keys := slices.Clone(sc.pressedKeys)
	composing := sc.composing
	sc.heldButton = ""
	sc.pressedKeys = nil
	sc.composing = false
	sc.mu.Unlock()

	if r == nil || pageID == "" {
		return
	}
	p, err := r.current(pageID)
	if err != nil {
		return
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	page := p.page.Context(cleanup)

	if composing {
		_ = (proto.InputImeSetComposition{Text: "", SelectionStart: 0, SelectionEnd: 0}).Call(page)
	}
	if heldBtn != "" {
		zero := 0
		_ = (proto.InputDispatchMouseEvent{
			Type:       proto.InputDispatchMouseEventTypeMouseReleased,
			X:          hx,
			Y:          hy,
			Button:     heldBtn,
			Buttons:    &zero,
			ClickCount: 1,
		}).Call(page)
	}
	for i := len(keys) - 1; i >= 0; i-- {
		k := keys[i]
		mod := k.modifiers
		_ = (proto.InputDispatchKeyEvent{
			Type:                  proto.InputDispatchKeyEventTypeKeyUp,
			Modifiers:             mod,
			Key:                   k.key,
			Code:                  k.code,
			WindowsVirtualKeyCode: k.keyCode,
			NativeVirtualKeyCode:  k.keyCode,
		}).Call(page)
	}
}

func screencastDocument(ctx context.Context, p *pageState, allowedOrigins []string) (frameDocument, error) {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return frameDocument{}, err
	}
	if len(allowedOrigins) > 0 && !p.permitsDocOrigins(doc, allowedOrigins) {
		return frameDocument{}, failure("SCOPE_VIOLATION", "This page origin is outside the allowed origins.")
	}
	return doc, nil
}

func (r *Runtime) StartScreencast(ctx context.Context, sessionID string, allowedOrigins []string) (<-chan domain.ScreencastFrame, func(), error) {
	s, err := r.get(sessionID)
	if err != nil {
		return nil, nil, err
	}
	if err := s.syncPages(ctx); err != nil {
		return nil, nil, err
	}
	p, err := s.current("")
	if err != nil {
		return nil, nil, err
	}
	p.attachLocator(s)
	doc, err := screencastDocument(ctx, p, allowedOrigins)
	if err != nil {
		return nil, nil, err
	}
	clearPickHighlight(ctx, s, p)
	viewW, viewH, _, _, dpr, err := inspectScreencastViewport(ctx, s, p, doc)
	if err != nil {
		return nil, nil, err
	}

	viewCtx, viewCancel := context.WithCancel(context.Background())
	sc := &screencastState{
		running:        s,
		pageID:         p.id,
		sessionID:      p.page.SessionID,
		docKey:         fmt.Sprintf("%s:%d", doc.frame, doc.epoch),
		origin:         doc.origin,
		width:          viewW,
		height:         viewH,
		dpr:            dpr,
		allowedOrigins: slices.Clone(allowedOrigins),
		frameSet:       map[string]bool{},
		frames:         make(chan domain.ScreencastFrame, screencastFrameQueueCap),
		rawFrames:      make(chan rawScreencastMsg, 4),
		navCh:          make(chan struct{}, 1),
		ctx:            viewCtx,
		cancel:         viewCancel,
		done:           make(chan struct{}),
		startsLeft:     screencastStartAttempts - 1,
		frameTicksLeft: screencastFirstFrameTicks,
	}

	// Register before starting to accept frames sent with the CDP reply.
	// Keep any outgoing viewer registered through its final cleanup.
	for {
		s.mu.Lock()
		if s.stopping || s.pages[s.active] != p {
			s.mu.Unlock()
			viewCancel()
			return nil, nil, failure("VIEWER_CLOSED", "The active tab changed while opening the preview.")
		}
		prior := s.screencast
		if prior == nil {
			s.screencastEpoch.Add(1)
			s.screencast = sc
			s.mu.Unlock()
			break
		}
		s.mu.Unlock()
		prior.close()
		// The previous viewer may have been stopping during a redirect.
		if _, err := screencastDocument(ctx, p, sc.allowedOrigins); err != nil {
			viewCancel()
			return nil, nil, err
		}
	}

	startCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	stopCancel := context.AfterFunc(viewCtx, cancel)
	err = startPageScreencast(startCtx, p)
	stopCancel()
	cancel()
	if err != nil || viewCtx.Err() != nil {
		sc.finish()
		if err == nil {
			err = failure("VIEWER_CLOSED", "The viewer closed while opening the preview.")
		}
		return nil, nil, err
	}

	go sc.runAckAndWatchLoop()
	return sc.frames, sc.close, nil
}

func startPageScreencast(ctx context.Context, p *pageState) error {
	page := p.page.Context(ctx)
	quality := 70
	every := 1
	maxW := 1920
	maxH := 1440
	return (proto.PageStartScreencast{
		Format:        proto.PageStartScreencastFormatJpeg,
		Quality:       &quality,
		EveryNthFrame: &every,
		MaxWidth:      &maxW,
		MaxHeight:     &maxH,
	}).Call(page)
}

func inspectScreencastViewport(ctx context.Context, s *running, p *pageState, doc frameDocument) (w, h int, sx, sy, dpr float64, err error) {
	client := targetSession{s, doc.session, ctx}
	metrics, err := (proto.PageGetLayoutMetrics{}).Call(client)
	if err != nil {
		return 0, 0, 0, 0, 1, err
	}
	switch {
	case metrics.CSSLayoutViewport != nil && metrics.CSSLayoutViewport.ClientWidth > 0 && metrics.CSSLayoutViewport.ClientHeight > 0:
		w = metrics.CSSLayoutViewport.ClientWidth
		h = metrics.CSSLayoutViewport.ClientHeight
		sx = float64(metrics.CSSLayoutViewport.PageX)
		sy = float64(metrics.CSSLayoutViewport.PageY)
	case metrics.CSSVisualViewport != nil && metrics.CSSVisualViewport.ClientWidth > 0:
		w = int(math.Round(metrics.CSSVisualViewport.ClientWidth))
		h = int(math.Round(metrics.CSSVisualViewport.ClientHeight))
		sx = metrics.CSSVisualViewport.PageX
		sy = metrics.CSSVisualViewport.PageY
	}
	dpr = 1
	var inner struct {
		W, H int
		DPR  float64
	}
	if res, e := (proto.RuntimeEvaluate{
		Expression:    `({w: window.innerWidth || 0, h: window.innerHeight || 0, dpr: window.devicePixelRatio || 1})`,
		ContextID:     doc.world,
		ReturnByValue: true,
	}).Call(client); e == nil && res != nil && res.Result != nil {
		_ = res.Result.Value.Unmarshal(&inner)
		if inner.W > 0 {
			w = inner.W
		}
		if inner.H > 0 {
			h = inner.H
		}
		if inner.DPR > 0 {
			dpr = inner.DPR
		}
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	return w, h, sx, sy, dpr, nil
}

func (sc *screencastState) runAckAndWatchLoop() {
	defer sc.finish()
	ticker := time.NewTicker(screencastWatchInterval)
	defer ticker.Stop()
	for sc.ctx.Err() == nil {
		select {
		case <-sc.ctx.Done():
			return
		case raw := <-sc.rawFrames:
			sc.processRawFrame(sc.ctx, raw)
		case <-sc.navCh:
			sc.reconcileActiveTarget(true)
		case <-ticker.C:
			sc.reconcileActiveTarget(false)
		}
	}
}

func (sc *screencastState) notifyTopNavigated(targetID proto.TargetTargetID) {
	p, err := sc.running.current("")
	if err != nil || p.page.TargetID != targetID {
		return
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.ctx.Err() != nil {
		return
	}
	sc.invalidateFramesLocked()
	// A burst of redirects needs only one fresh lookup of the active page.
	select {
	case sc.navCh <- struct{}{}:
	default:
	}
}

func (sc *screencastState) isCurrent(p *pageState) bool {
	active, err := sc.running.current("")
	return err == nil && active == p && sc.ctx.Err() == nil && len(sc.navCh) == 0
}

func (sc *screencastState) reconcileActiveTarget(navigated bool) {
	p, err := sc.running.current("")
	if err != nil || sc.ctx.Err() != nil {
		return
	}
	sc.mu.Lock()
	pageID, sessionID := sc.pageID, sc.sessionID
	sc.mu.Unlock()
	switch {
	case navigated || p.id != pageID || sessionID != "" && p.page.SessionID != sessionID:
		sc.stopTargetScreencast()
		sc.mu.Lock()
		sc.pageID = p.id
		sc.mu.Unlock()
		sc.startsLeft = screencastStartAttempts
		sc.restartStream(p)
	case sessionID == "" && sc.startsLeft > 0:
		sc.restartStream(p)
	case sc.frameTicksLeft > 0:
		// A static page may send only one frame, and that frame may be
		// unusable. Only a validated, published frame ends recovery.
		sc.frameTicksLeft--
		switch sc.frameTicksLeft {
		case screencastFirstFrameTicks - 2:
			sc.nudgeHeadlessCompositor(p)
		case 0:
			sc.stopTargetScreencast()
			sc.finishAttempt(p)
		}
	}
}

// A failed attempt belongs to its tab. Forget the stopped binding on a
// switch, even if that tab becomes active again before the next watch tick.
func (sc *screencastState) checkRestartTarget(p *pageState) bool {
	if sc.isCurrent(p) {
		return true
	}
	sc.mu.Lock()
	sc.pageID = ""
	sc.mu.Unlock()
	return false
}

func (sc *screencastState) finishAttempt(p *pageState) {
	if sc.checkRestartTarget(p) && sc.startsLeft == 0 {
		sc.cancel()
	}
}

func (sc *screencastState) restartStream(p *pageState) {
	if !sc.checkRestartTarget(p) {
		return
	}
	sc.startsLeft--
	ctx, cancel := context.WithTimeout(sc.ctx, 2*time.Second)
	defer cancel()
	p.attachLocator(sc.running)
	doc, err := p.topDocument(ctx)
	if err != nil {
		sc.finishAttempt(p)
		return
	}
	if !sc.checkRestartTarget(p) {
		return
	}
	if len(sc.allowedOrigins) > 0 && !p.permitsDocOrigins(doc, sc.allowedOrigins) {
		sc.startsLeft = 0
		return
	}
	sc.mu.Lock()
	sc.sessionID = p.page.SessionID
	sc.mu.Unlock()
	if err := startPageScreencast(ctx, p); err != nil {
		sc.stopTargetScreencast()
		sc.finishAttempt(p)
		return
	}
	sc.frameTicksLeft = screencastFirstFrameTicks
}

func (sc *screencastState) nudgeHeadlessCompositor(p *pageState) {
	ctx, cancel := context.WithTimeout(sc.ctx, time.Second)
	defer cancel()
	if _, err := screencastDocument(ctx, p, sc.allowedOrigins); err != nil || !sc.isCurrent(p) {
		return
	}
	// Wake the hidden compositor, never publish the screenshot itself.
	q := 65
	_, _ = (proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatJpeg, Quality: &q}).Call(p.page.Context(ctx))
}

func (s *running) screencastFrameEvent(sessionID proto.TargetSessionID, ev *proto.PageScreencastFrame) {
	s.mu.Lock()
	sc := s.screencast
	s.mu.Unlock()
	if sc == nil || ev == nil || sc.ctx.Err() != nil {
		return
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.sessionID == "" || sc.sessionID != sessionID || len(sc.navCh) != 0 {
		return
	}
	msg := rawScreencastMsg{sessionID: sessionID, captureEpoch: s.screencastEpoch.Load(), ev: ev}
	select {
	case sc.rawFrames <- msg:
	default:
		select {
		case <-sc.rawFrames:
		default:
		}
		select {
		case sc.rawFrames <- msg:
		default:
		}
	}
}

func (sc *screencastState) processRawFrame(parent context.Context, raw rawScreencastMsg) {
	if parent.Err() != nil {
		return
	}
	sc.mu.Lock()
	s := sc.running
	activeSess := sc.sessionID
	pageID := sc.pageID
	allowedOrigins := sc.allowedOrigins
	sc.mu.Unlock()
	if s == nil || activeSess != raw.sessionID || raw.ev == nil {
		return
	}
	// Ack immediately on the screencast worker so headless Chromium keeps compositor credit.
	ackCtx, ackCancel := context.WithTimeout(parent, screencastAckTimeout)
	_, _ = s.browser.Call(ackCtx, string(raw.sessionID), (proto.PageScreencastFrameAck{SessionID: raw.ev.SessionID}).ProtoReq(), proto.PageScreencastFrameAck{SessionID: raw.ev.SessionID})
	ackCancel()

	if parent.Err() != nil || s.screencastEpoch.Load() != raw.captureEpoch || len(raw.ev.Data) == 0 {
		return
	}
	p, err := s.current("")
	if err != nil || p.id != pageID {
		return
	}
	p.attachLocator(s)
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	ctx = domain.HumanInputContext(ctx)
	doc, err := screencastDocument(ctx, p, allowedOrigins)
	if err != nil {
		return
	}
	viewW, viewH, sx, sy, dpr, err := inspectScreencastViewport(ctx, s, p, doc)
	if err != nil {
		return
	}
	if !sc.isCurrent(p) {
		return
	}
	pageScale := 1.0
	var offsetTop float64
	if raw.ev.Metadata != nil {
		if raw.ev.Metadata.PageScaleFactor > 0 {
			pageScale = raw.ev.Metadata.PageScaleFactor
		}
		offsetTop = raw.ev.Metadata.OffsetTop
	}
	docKey := fmt.Sprintf("%s:%d", doc.frame, doc.epoch)
	frameID := uuid.NewString()

	sc.mu.Lock()
	if s.screencastEpoch.Load() != raw.captureEpoch || len(sc.navCh) != 0 {
		sc.mu.Unlock()
		return
	}
	stateChanged := sc.docKey != docKey || sc.width != viewW || sc.height != viewH || sc.pageID != p.id
	if stateChanged {
		sc.docKey = docKey
		sc.origin = doc.origin
		sc.width = viewW
		sc.height = viewH
		sc.dpr = dpr
		sc.frameSet = map[string]bool{}
		sc.frameOrder = nil
	} else if dpr > 0 {
		sc.dpr = dpr
	}
	sc.frameSet[frameID] = true
	sc.frameOrder = append(sc.frameOrder, frameID)
	for len(sc.frameOrder) > screencastFrameHistory {
		oldest := sc.frameOrder[0]
		sc.frameOrder = sc.frameOrder[1:]
		delete(sc.frameSet, oldest)
	}
	sc.mu.Unlock()
	if stateChanged {
		sc.releaseAllInputs()
	}

	frame := domain.ScreencastFrame{
		Type:              "frame",
		PageID:            p.id,
		DocKey:            docKey,
		FrameID:           frameID,
		Origin:            doc.origin,
		Width:             viewW,
		Height:            viewH,
		DeviceScaleFactor: dpr,
		PageScaleFactor:   pageScale,
		OffsetTop:         offsetTop,
		ScrollX:           sx,
		ScrollY:           sy,
		MIMEType:          "image/jpeg",
		Data:              base64.StdEncoding.EncodeToString(raw.ev.Data),
	}

	sc.mu.Lock()
	defer sc.mu.Unlock()
	if parent.Err() != nil || s.screencastEpoch.Load() != raw.captureEpoch || len(sc.navCh) != 0 {
		return
	}
	sc.frameTicksLeft = 0
	select {
	case sc.frames <- frame:
	default:
		select {
		case <-sc.frames:
		default:
		}
		select {
		case sc.frames <- frame:
		default:
		}
	}
}

func (s *running) hasRunOriginRestrictions() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runOrigins) > 0
}

func collectFrameTreeDocs(tree *proto.PageFrameTree) []*proto.PageFrame {
	if tree == nil || tree.Frame == nil {
		return nil
	}
	out := []*proto.PageFrame{tree.Frame}
	for _, child := range tree.ChildFrames {
		out = append(out, collectFrameTreeDocs(child)...)
	}
	return out
}

func framePermitted(s *running, origin string, allowedOrigins []string) bool {
	if origin == "" {
		return false
	}
	canon := origin
	if c, err := domain.CanonicalOrigin(origin); err == nil {
		canon = c
	}
	s.mu.Lock()
	hasRun := len(s.runOrigins) > 0
	runOK := !hasRun || s.runOrigins[canon]
	s.mu.Unlock()
	if !runOK {
		return false
	}
	if len(allowedOrigins) > 0 && !slices.Contains(allowedOrigins, canon) {
		return false
	}
	return true
}

func verifyScreencastTargetOrigin(ctx context.Context, s *running, p *pageState, topDoc frameDocument, allowedOrigins []string, in domain.ScreencastInput) error {
	if len(allowedOrigins) == 0 && !s.hasRunOriginRestrictions() {
		return nil
	}
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err != nil {
		return err
	}
	frames := collectFrameTreeDocs(tree.FrameTree)
	allAllowed := true
	for _, f := range frames {
		if f.ParentID == "" && f.URL == "about:blank" {
			continue
		}
		if f.ParentID != "" && !framePermitted(s, f.SecurityOrigin, allowedOrigins) {
			allAllowed = false
			break
		}
	}
	if allAllowed {
		return nil
	}
	switch in.Type {
	case "mouseDown", "mouseMove", "mouseUp", "wheel":
		metrics, mErr := s.capturePreviewMetrics(ctx, p)
		if mErr != nil {
			return mErr
		}
		_, hitEl, _, _, _, pErr := p.pickElementAtPoint(ctx, previewFrameSnapshot{
			pageID:    p.id,
			docKey:    metrics.docKey,
			cssWidth:  metrics.cssWidth,
			cssHeight: metrics.cssHeight,
			scrollX:   metrics.scrollX,
			scrollY:   metrics.scrollY,
		}, in.X, in.Y, allowedOrigins)
		if hitEl != nil {
			_ = hitEl.Release()
		}
		return pErr
	default:
		// Reject key/IME input while focus is inside a disallowed child iframe.
		cur := topDoc
		for depth := 0; depth < 5; depth++ {
			var info struct {
				IsFrame bool `json:"isFrame"`
			}
			res, evalErr := (proto.RuntimeEvaluate{
				Expression:    `(() => { const a = document.activeElement; return { isFrame: !!a && (a.tagName === 'IFRAME' || a.tagName === 'FRAME') }; })()`,
				ContextID:     cur.world,
				ReturnByValue: true,
			}).Call(targetSession{s, cur.session, ctx})
			if evalErr == nil && res != nil && res.Result != nil {
				_ = res.Result.Value.Unmarshal(&info)
			}
			if !info.IsFrame {
				return nil
			}
			client := targetSession{s, cur.session, ctx}
			worldID, wErr := p.isolatedWorld(ctx, client, cur.frame, cur.world)
			if wErr != nil {
				return failure("frame_out_of_scope", "Focused frame origin could not be verified.")
			}
			obj, oErr := (proto.RuntimeEvaluate{Expression: `document.activeElement`, ContextID: worldID}).Call(client)
			if oErr != nil || obj == nil || obj.Result == nil || obj.Result.ObjectID == "" {
				return failure("frame_out_of_scope", "Focused frame is unavailable.")
			}
			el := &nodeHandle{Object: obj.Result, client: client, page: p.page}
			nextDoc, enterErr := p.enterFrame(ctx, cur, el, append(slices.Clone(cur.path), "active"))
			_ = el.Release()
			if enterErr != nil {
				return enterErr
			}
			if !p.permitsDocOrigins(nextDoc, allowedOrigins) {
				return failure("frame_out_of_scope", "The focused frame is outside allowedOrigins.")
			}
			cur = nextDoc
		}
		return nil
	}
}

func (r *Runtime) ReleaseScreencastInputs(sessionID string) {
	s, err := r.get(sessionID)
	if err != nil {
		return
	}
	s.mu.Lock()
	sc := s.screencast
	s.mu.Unlock()
	if sc != nil {
		sc.releaseAllInputs()
	}
}

func utf16LenText(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func finitePoint(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func mouseButtonForScreencast(raw string) (proto.InputMouseButton, bool) {
	switch raw {
	case "", "none":
		return proto.InputMouseButtonNone, true
	case "left":
		return proto.InputMouseButtonLeft, true
	case "middle":
		return proto.InputMouseButtonMiddle, true
	case "right":
		return proto.InputMouseButtonRight, true
	default:
		return "", false
	}
}

func (r *Runtime) ScreencastInput(ctx context.Context, sessionID string, allowedOrigins []string, in domain.ScreencastInput) error {
	switch in.Type {
	case "mouseDown", "mouseMove", "mouseUp", "wheel", "keyDown", "keyUp", "imeSetComposition", "imeCommit", "imeCancel":
	default:
		return failure("INVALID_ACTION", "Unsupported screencast input event.")
	}
	if in.Modifiers < 0 || in.Modifiers > 15 {
		return failure("INVALID_ACTION", "Invalid key modifiers.")
	}
	if utf16LenText(in.Text) > 4000 || len(in.Key) > 64 || len(in.Code) > 64 {
		return failure("INVALID_ACTION", "Screencast input value exceeds maximum length.")
	}

	s, err := r.get(sessionID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	sc := s.screencast
	s.mu.Unlock()
	if sc == nil {
		return failure("VIEWER_CLOSED", "Screencast viewer is not active.")
	}

	p, err := s.current("")
	if err != nil {
		return err
	}
	p.attachLocator(s)
	doc, err := p.topDocument(ctx)
	if err != nil {
		return err
	}
	if len(allowedOrigins) > 0 && !p.permitsDocOrigins(doc, allowedOrigins) {
		sc.releaseAllInputs()
		return failure("SCOPE_VIOLATION", "This page origin is outside the allowed origins.")
	}
	liveW, liveH, _, _, _, err := inspectScreencastViewport(ctx, s, p, doc)
	if err != nil {
		return err
	}
	liveDocKey := fmt.Sprintf("%s:%d", doc.frame, doc.epoch)

	sc.mu.Lock()
	validFrame := sc.ctx.Err() == nil && sc.pageID == in.PageID &&
		p.id == in.PageID &&
		liveDocKey == in.DocKey &&
		sc.docKey == liveDocKey &&
		liveW == in.Width &&
		liveH == in.Height &&
		sc.width == liveW &&
		sc.height == liveH &&
		sc.frameSet[in.FrameID]
	sc.mu.Unlock()

	if !validFrame {
		return failure("STALE_SCREENCAST_FRAME", "The page navigated, resized, or switched tabs. Wait for the updated frame.")
	}
	if err := verifyScreencastTargetOrigin(ctx, s, p, doc, allowedOrigins, in); err != nil {
		sc.releaseAllInputs()
		return err
	}

	sc.mu.Lock()
	stillValid := sc.ctx.Err() == nil && sc.frameSet[in.FrameID]
	sc.mu.Unlock()
	if !stillValid || !sc.isCurrent(p) {
		return failure("STALE_SCREENCAST_FRAME", "The page changed while checking the input. Wait for the updated frame.")
	}
	page := p.page.Context(ctx)
	switch in.Type {
	case "mouseDown", "mouseMove", "mouseUp", "wheel":
		if !finitePoint(in.X) || !finitePoint(in.Y) || in.X < 0 || in.Y < 0 || in.X > float64(liveW) || in.Y > float64(liveH) {
			return failure("INVALID_ACTION", "Pointer coordinates must remain inside the displayed viewport.")
		}
		btn, ok := mouseButtonForScreencast(in.Button)
		if !ok {
			return failure("INVALID_ACTION", "Unsupported mouse button.")
		}
		clickCount := in.ClickCount
		if clickCount < 1 {
			clickCount = 1
		}
		if clickCount > 3 {
			clickCount = 3
		}
		buttons := in.Buttons
		switch in.Type {
		case "mouseDown":
			if btn == proto.InputMouseButtonNone {
				btn = proto.InputMouseButtonLeft
			}
			if buttons == 0 {
				buttons = 1
			}
			sc.mu.Lock()
			sc.heldButton, sc.heldX, sc.heldY = btn, in.X, in.Y
			sc.mu.Unlock()
			return (proto.InputDispatchMouseEvent{
				Type:       proto.InputDispatchMouseEventTypeMousePressed,
				X:          in.X,
				Y:          in.Y,
				Button:     btn,
				Buttons:    &buttons,
				ClickCount: clickCount,
				Modifiers:  in.Modifiers,
			}).Call(page)
		case "mouseMove":
			sc.mu.Lock()
			held := sc.heldButton
			if held != "" {
				sc.heldX, sc.heldY = in.X, in.Y
			}
			sc.mu.Unlock()
			return (proto.InputDispatchMouseEvent{
				Type:      proto.InputDispatchMouseEventTypeMouseMoved,
				X:         in.X,
				Y:         in.Y,
				Button:    held,
				Buttons:   &buttons,
				Modifiers: in.Modifiers,
			}).Call(page)
		case "mouseUp":
			if btn == proto.InputMouseButtonNone {
				btn = proto.InputMouseButtonLeft
			}
			sc.mu.Lock()
			sc.heldButton = ""
			sc.mu.Unlock()
			zero := 0
			return (proto.InputDispatchMouseEvent{
				Type:       proto.InputDispatchMouseEventTypeMouseReleased,
				X:          in.X,
				Y:          in.Y,
				Button:     btn,
				Buttons:    &zero,
				ClickCount: clickCount,
				Modifiers:  in.Modifiers,
			}).Call(page)
		case "wheel":
			if !finitePoint(in.DeltaX) || !finitePoint(in.DeltaY) {
				return failure("INVALID_ACTION", "Wheel deltas must be finite numbers.")
			}
			return (proto.InputDispatchMouseEvent{
				Type:      proto.InputDispatchMouseEventTypeMouseWheel,
				X:         in.X,
				Y:         in.Y,
				DeltaX:    in.DeltaX,
				DeltaY:    in.DeltaY,
				Modifiers: in.Modifiers,
			}).Call(page)
		}

	case "keyDown", "keyUp":
		kind := proto.InputDispatchKeyEventTypeKeyDown
		text := in.Text
		if in.Key == "Enter" && in.Type == "keyDown" && text == "" {
			text = "\r"
		}
		if in.Type == "keyUp" {
			kind = proto.InputDispatchKeyEventTypeKeyUp
			text = ""
		} else {
			sc.mu.Lock()
			updated := false
			for i := range sc.pressedKeys {
				if sc.pressedKeys[i].code == in.Code && sc.pressedKeys[i].key == in.Key {
					sc.pressedKeys[i].modifiers = in.Modifiers
					updated = true
					break
				}
			}
			if !updated {
				sc.pressedKeys = append(sc.pressedKeys, screencastKey{
					key:       in.Key,
					code:      in.Code,
					keyCode:   in.KeyCode,
					modifiers: in.Modifiers,
				})
			}
			sc.mu.Unlock()
		}
		if in.Type == "keyUp" {
			sc.mu.Lock()
			for i := len(sc.pressedKeys) - 1; i >= 0; i-- {
				if sc.pressedKeys[i].code == in.Code && sc.pressedKeys[i].key == in.Key {
					sc.pressedKeys = append(sc.pressedKeys[:i], sc.pressedKeys[i+1:]...)
					break
				}
			}
			sc.mu.Unlock()
		}
		return (proto.InputDispatchKeyEvent{
			Type:                  kind,
			Modifiers:             in.Modifiers,
			Key:                   in.Key,
			Code:                  in.Code,
			Text:                  text,
			UnmodifiedText:        text,
			WindowsVirtualKeyCode: in.KeyCode,
			NativeVirtualKeyCode:  in.KeyCode,
		}).Call(page)

	case "imeSetComposition":
		selStart := in.SelectionStart
		selEnd := in.SelectionEnd
		if selStart < 0 {
			selStart = 0
		}
		if selEnd < selStart {
			selEnd = selStart
		}
		sc.mu.Lock()
		sc.composing = in.Text != ""
		sc.mu.Unlock()
		return (proto.InputImeSetComposition{
			Text:           in.Text,
			SelectionStart: selStart,
			SelectionEnd:   selEnd,
		}).Call(page)

	case "imeCommit":
		sc.mu.Lock()
		sc.composing = false
		sc.mu.Unlock()
		if err := (proto.InputImeSetComposition{Text: "", SelectionStart: 0, SelectionEnd: 0}).Call(page); err != nil {
			return err
		}
		if in.Text != "" {
			return page.InsertText(in.Text)
		}
		return nil

	case "imeCancel":
		sc.mu.Lock()
		sc.composing = false
		sc.mu.Unlock()
		return (proto.InputImeSetComposition{Text: "", SelectionStart: 0, SelectionEnd: 0}).Call(page)
	}
	return nil
}
