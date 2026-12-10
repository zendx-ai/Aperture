package browser

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

const maxPreviewSnapshots = 64

type previewPageMetrics struct {
	docKey    string
	cssWidth  int
	cssHeight int
	scrollX   float64
	scrollY   float64
}

func previewMetricsEqual(a, b previewPageMetrics) bool {
	return a.docKey == b.docKey &&
		a.cssWidth == b.cssWidth &&
		a.cssHeight == b.cssHeight &&
		math.Abs(a.scrollX-b.scrollX) <= 2 &&
		math.Abs(a.scrollY-b.scrollY) <= 2
}

func (p *pageState) currentDocKey() string {
	s := p.owner
	var session proto.TargetSessionID = p.page.SessionID
	var epoch uint64
	if s != nil {
		s.mu.Lock()
		if t := s.targets[p.page.TargetID]; t != nil {
			if t.session != "" {
				session = t.session
			}
			epoch = t.documentEpoch
		}
		s.mu.Unlock()
	}
	return fmt.Sprintf("%s:%d:%d", session, epoch, p.rev())
}

func (s *running) capturePreviewMetrics(ctx context.Context, p *pageState) (previewPageMetrics, error) {
	topDoc, err := p.topDocument(ctx)
	if err != nil {
		return previewPageMetrics{}, err
	}
	var raw struct {
		W  float64 `json:"w"`
		H  float64 `json:"h"`
		SX float64 `json:"sx"`
		SY float64 `json:"sy"`
	}
	if err := frameJSON(ctx, p, topDoc, `function(){return {w:window.innerWidth||0,h:window.innerHeight||0,sx:window.scrollX||0,sy:window.scrollY||0}}`, nil, &raw); err != nil {
		return previewPageMetrics{}, err
	}
	return previewPageMetrics{
		docKey:    p.currentDocKey(),
		cssWidth:  int(math.Round(raw.W)),
		cssHeight: int(math.Round(raw.H)),
		scrollX:   raw.SX,
		scrollY:   raw.SY,
	}, nil
}

func (s *running) recordPreviewSnapshot(snap previewFrameSnapshot) {
	s.previewMu.Lock()
	defer s.previewMu.Unlock()
	if len(s.previewFrames) >= maxPreviewSnapshots {
		copy(s.previewFrames, s.previewFrames[1:])
		s.previewFrames[len(s.previewFrames)-1] = snap
		return
	}
	s.previewFrames = append(s.previewFrames, snap)
}

func (s *running) verifyPreviewSnapshot(ctx context.Context, p *pageState, pt domain.PickPoint) (previewFrameSnapshot, error) {
	if p.id != pt.PageID || p.currentDocKey() != pt.DocKey {
		return previewFrameSnapshot{}, failure("stale_preview", "The active page or document changed after this preview was captured. Refresh the preview and pick again.")
	}
	s.previewMu.Lock()
	var found *previewFrameSnapshot
	for i := len(s.previewFrames) - 1; i >= 0; i-- {
		if s.previewFrames[i].id == pt.PreviewFrameID {
			copySnap := s.previewFrames[i]
			found = &copySnap
			break
		}
	}
	s.previewMu.Unlock()
	if found == nil || found.pageID != pt.PageID || found.docKey != pt.DocKey {
		return previewFrameSnapshot{}, failure("stale_preview", "The preview frame expired or does not match the displayed page. Refresh the preview and pick again.")
	}
	live, err := s.capturePreviewMetrics(ctx, p)
	if err != nil {
		return previewFrameSnapshot{}, err
	}
	if live.docKey != found.docKey || live.cssWidth != found.cssWidth || live.cssHeight != found.cssHeight ||
		math.Abs(live.scrollX-found.scrollX) > 2 || math.Abs(live.scrollY-found.scrollY) > 2 {
		return previewFrameSnapshot{}, failure("stale_preview", "The page scrolled, resized, or navigated after this preview was captured. Refresh the preview and pick again.")
	}
	return *found, nil
}

func (r *Runtime) Pick(ctx context.Context, id string, input domain.PickInput) (domain.PickResult, error) {
	var out domain.PickResult
	if !domain.IsHumanInput(ctx) {
		return out, failure("human_required", "Only a human-controlled session can pick elements.")
	}
	s, err := r.get(id)
	if err != nil {
		return out, err
	}
	if err := s.checkDialog(); err != nil {
		return out, err
	}
	origins, err := effectivePickOrigins(s, input.AllowedOrigins)
	if err != nil {
		return out, err
	}

	var p *pageState
	var doc frameDocument
	var el *nodeHandle
	var frames []string
	var stepCounts []int
	var frameShadow bool
	var docKey string
	var previewFrameID string

	if input.Point != nil {
		p, err = s.current(input.Point.PageID)
		if err != nil {
			return out, err
		}
		p.attachLocator(s)
		active, aErr := s.current("")
		if aErr != nil || active.id != p.id {
			return out, failure("stale_preview", "The active tab changed after this preview was captured. Refresh the preview and pick again.")
		}
		snap, err := s.verifyPreviewSnapshot(ctx, p, *input.Point)
		if err != nil {
			return out, err
		}
		if input.Point.X > float64(snap.cssWidth)+1 || input.Point.Y > float64(snap.cssHeight)+1 {
			return out, failure("validation_error", "Pick point is outside the captured preview dimensions.")
		}
		docKey = snap.docKey
		previewFrameID = snap.id
		doc, el, frames, stepCounts, frameShadow, err = p.pickElementAtPoint(ctx, snap, input.Point.X, input.Point.Y, origins)
		if err != nil {
			return out, err
		}
	} else {
		p, err = s.current(input.PageID)
		if err != nil {
			return out, err
		}
		p.attachLocator(s)
		rev := p.rev()
		if input.Revision != nil && *input.Revision != rev {
			return out, failure("stale_observation", "The page document changed. Observe again.")
		}
		topDoc, err := p.topDocument(ctx)
		if err != nil {
			return out, err
		}
		if !p.permitsDocOrigins(topDoc, origins) {
			return out, failure("scope_violation", "The active page is outside allowedOrigins.")
		}
		located, err := p.resolve(ctx, domain.Locator{Ref: input.Ref})
		if err != nil {
			return out, err
		}
		el = located.element
		doc = located.document
		if !p.permitsDocOrigins(doc, origins) {
			_ = el.Release()
			return out, failure("frame_out_of_scope", "The target frame is outside allowedOrigins.")
		}
		if len(doc.path) > 0 {
			frames, stepCounts, frameShadow, err = p.resolveRefFrameChain(ctx, topDoc, doc, origins)
			if err != nil {
				_ = el.Release()
				return out, err
			}
		}
		docKey = p.currentDocKey()
	}
	defer el.Release()

	if input.Within != nil && input.Within.Selector != "" {
		if !domain.EqualFrameChains(frames, input.Within.Frames) {
			return out, failure("validation_error", "Field selectors run within each row; pick a field inside the row's document/frame.")
		}
	}

	// Best-effort highlight inside the target document overlay (never mutates target DOM).
	highlightPickedElement(ctx, s, doc, el)

	var inspected struct {
		Tag            string                     `json:"tag"`
		Role           string                     `json:"role"`
		AccessibleName string                     `json:"accessibleName"`
		InShadow       bool                       `json:"inShadow"`
		Sensitive      bool                       `json:"sensitive"`
		Candidates     []domain.PickCandidate     `json:"candidates"`
		RowSuggestions []domain.PickRowSuggestion `json:"rowSuggestions"`
	}
	if err := nodeJSON(ctx, el, pickInspectScript, []any{doc.origin, frames, stepCounts, input.Within}, &inspected); err != nil {
		return out, wrapAction(err, s.input.Proxy)
	}
	if curDoc, err := p.currentDocument(ctx, doc); err != nil {
		return out, err
	} else if !p.permitsDocOrigins(curDoc, origins) {
		return out, failure("frame_out_of_scope", "The target frame navigated outside allowedOrigins.")
	}
	if err := s.checkDialog(); err != nil {
		return out, err
	}

	inShadow := inspected.InShadow || frameShadow
	framesUnique := true
	for _, count := range stepCounts {
		if count != 1 {
			framesUnique = false
			break
		}
	}
	for i := range inspected.Candidates {
		c := &inspected.Candidates[i]
		c.FramesUnique = framesUnique
		c.FrameStepsCount = slices.Clone(stepCounts)
		c.Locator.Frames = slices.Clone(frames)
		if inShadow {
			c.Locator.Shadow = "open"
		}
		c.Label = domain.RedactText(c.Label)
		c.Description = domain.RedactText(c.Description)
	}
	for i := range inspected.RowSuggestions {
		row := &inspected.RowSuggestions[i]
		row.FrameUnique = framesUnique
		row.Locator.Frames = slices.Clone(frames)
		if inShadow {
			row.Locator.Shadow = "open"
		}
		for j := range row.Previews {
			row.Previews[j] = domain.RedactText(row.Previews[j])
		}
		for j := range row.Fields {
			f := &row.Fields[j]
			f.Name = domain.RedactText(f.Name)
			f.Sample = domain.RedactText(f.Sample)
		}
	}

	if inspected.Candidates == nil {
		inspected.Candidates = []domain.PickCandidate{}
	}
	if inspected.RowSuggestions == nil {
		inspected.RowSuggestions = []domain.PickRowSuggestion{}
	}

	return domain.PickResult{
		SessionID:      id,
		PageID:         p.id,
		DocKey:         docKey,
		PreviewFrameID: previewFrameID,
		Origin:         doc.origin,
		Tag:            inspected.Tag,
		Role:           domain.RedactText(inspected.Role),
		AccessibleName: domain.RedactText(inspected.AccessibleName),
		InShadow:       inShadow,
		Frames:         frames,
		Sensitive:      inspected.Sensitive,
		Candidates:     inspected.Candidates,
		RowSuggestions: inspected.RowSuggestions,
	}, nil
}

func effectivePickOrigins(s *running, explicit []string) ([]string, error) {
	s.mu.Lock()
	var runOrigins []string
	for k := range s.runOrigins {
		runOrigins = append(runOrigins, k)
	}
	s.mu.Unlock()
	if len(runOrigins) == 0 {
		return explicit, nil
	}
	if len(explicit) == 0 {
		return runOrigins, nil
	}
	allow := make([]string, 0, len(explicit))
	for _, o := range explicit {
		if slices.Contains(runOrigins, o) {
			allow = append(allow, o)
		}
	}
	if len(allow) == 0 {
		return nil, failure("scope_violation", "Requested origins do not intersect session allowedOrigins.")
	}
	return allow, nil
}

func frameIDPath(tree *proto.PageFrameTree, target proto.PageFrameID) []proto.PageFrameID {
	if tree == nil || tree.Frame == nil {
		return nil
	}
	if tree.Frame.ID == target {
		return []proto.PageFrameID{target}
	}
	for _, child := range tree.ChildFrames {
		if sub := frameIDPath(child, target); len(sub) > 0 {
			return append([]proto.PageFrameID{tree.Frame.ID}, sub...)
		}
	}
	return nil
}

func (p *pageState) resolveRefFrameChain(ctx context.Context, topDoc, targetDoc frameDocument, origins []string) ([]string, []int, bool, error) {
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err != nil {
		return nil, nil, false, err
	}
	idChain := frameIDPath(tree.FrameTree, targetDoc.frame)
	if len(idChain) <= 1 {
		return nil, nil, false, failure("stale_observation", "The frame chain is unavailable. Observe again.")
	}
	childIDs := idChain[1:]
	if len(childIDs) > 5 {
		return nil, nil, false, failure("frame_depth_exceeded", "Target exceeded maximum supported iframe nesting depth.")
	}
	curDoc := topDoc
	frames := make([]string, 0, len(childIDs))
	stepCounts := make([]int, 0, len(childIDs))
	anyShadow := false
	for idx, wantID := range childIDs {
		var chosen *nodeHandle
		candidates, qErr := p.query(ctx, curDoc, "iframe, frame", "open")
		if qErr != nil {
			return nil, nil, false, qErr
		}
		if idx < len(targetDoc.path) {
			if _, sel, ok := strings.Cut(targetDoc.path[idx], ":"); ok {
				p.releaseNodes(ctx, candidates...)
				shadowOpt := ""
				matched, mErr := p.query(ctx, curDoc, sel, "open")
				if mErr != nil {
					return nil, nil, false, mErr
				}
				stepCounts = append(stepCounts, len(matched))
				if len(matched) == 0 {
					return nil, nil, false, failure("target_not_found", "The target iframe is no longer attached.")
				}
				frames = append(frames, sel)
				frameEl, uErr := uniqueElement(matched, nil)
				if uErr != nil {
					return nil, nil, false, uErr
				}
				nextDoc, enterErr := p.enterFrame(ctx, curDoc, frameEl, append(slices.Clone(curDoc.path), fmt.Sprintf("%d:%s", idx, sel)))
				_ = frameEl.Release()
				if enterErr != nil {
					return nil, nil, false, enterErr
				}
				if !p.permitsDocOrigins(nextDoc, origins) {
					return nil, nil, false, failure("frame_out_of_scope", "The target frame is outside allowedOrigins.")
				}
				curDoc = nextDoc
				_ = shadowOpt
				continue
			}
		}
		for _, cand := range candidates {
			desc, dErr := cand.Context(ctx).Describe(1, false)
			if dErr == nil && desc != nil && desc.FrameID == wantID {
				chosen = cand
				break
			}
		}
		for _, cand := range candidates {
			if cand != chosen {
				_ = cand.Release()
			}
		}
		if chosen == nil {
			return nil, nil, false, failure("target_not_found", "The target iframe is no longer attached.")
		}
		var hit struct {
			IsFrame     bool   `json:"isFrame"`
			FrameSel    string `json:"frameSel"`
			FrameCount  int    `json:"frameCount"`
			FrameShadow bool   `json:"frameShadow"`
		}
		hErr := nodeJSON(ctx, chosen, pickHitDrillScript, nil, &hit)
		_ = chosen.Release()
		if hErr != nil {
			return nil, nil, false, hErr
		}
		if !hit.IsFrame || hit.FrameSel == "" || hit.FrameCount != 1 {
			return nil, nil, false, failure("frame_ambiguous", "The target iframe cannot be uniquely addressed from its parent document.")
		}
		shadowOpt := ""
		if hit.FrameShadow {
			shadowOpt = "open"
			anyShadow = true
		}
		matched, mErr := p.query(ctx, curDoc, hit.FrameSel, shadowOpt)
		stepCounts = append(stepCounts, len(matched))
		frameEl, fErr := uniqueElement(matched, mErr)
		if fErr != nil {
			return nil, nil, false, fErr
		}
		nextDoc, enterErr := p.enterFrame(ctx, curDoc, frameEl, append(slices.Clone(curDoc.path), fmt.Sprintf("%d:%s", idx, hit.FrameSel)))
		_ = frameEl.Release()
		if enterErr != nil {
			return nil, nil, false, enterErr
		}
		if !p.permitsDocOrigins(nextDoc, origins) {
			return nil, nil, false, failure("frame_out_of_scope", "The target frame is outside allowedOrigins.")
		}
		frames = append(frames, hit.FrameSel)
		curDoc = nextDoc
	}
	return frames, stepCounts, anyShadow, nil
}

func (p *pageState) pickElementAtPoint(ctx context.Context, snap previewFrameSnapshot, vx, vy float64, origins []string) (frameDocument, *nodeHandle, []string, []int, bool, error) {
	topDoc, err := p.topDocument(ctx)
	if err != nil {
		return frameDocument{}, nil, nil, nil, false, err
	}
	if !p.permitsDocOrigins(topDoc, origins) {
		return frameDocument{}, nil, nil, nil, false, failure("scope_violation", "The active page is outside allowedOrigins.")
	}
	curDoc := topDoc
	localX, localY := vx, vy
	scrollX, scrollY := snap.scrollX, snap.scrollY
	var frames []string
	var stepCounts []int
	frameShadow := false

	for depth := 0; depth < 5; depth++ {
		client := targetSession{p.owner, curDoc.session, ctx}
		if curDoc.frame != topDoc.frame {
			var frameScroll struct {
				SX float64 `json:"sx"`
				SY float64 `json:"sy"`
			}
			_ = frameJSON(ctx, p, curDoc, `function(){return {sx:window.scrollX||0,sy:window.scrollY||0}}`, nil, &frameScroll)
			scrollX, scrollY = frameScroll.SX, frameScroll.SY
		}

		var candidateEl *nodeHandle
		// DOM.getNodeForLocation always hit-tests the main frame of curDoc.session.
		// Same-origin child frames share topDoc.session, so use frame-local elementFromPoint directly.
		if curDoc.frame == topDoc.frame || curDoc.session != topDoc.session {
			locRes, locErr := (proto.DOMGetNodeForLocation{
				X:                         int(math.Round(localX + scrollX)),
				Y:                         int(math.Round(localY + scrollY)),
				IncludeUserAgentShadowDOM: false,
			}).Call(client)
			if locErr == nil && locRes != nil && locRes.BackendNodeID != 0 && (locRes.FrameID == "" || locRes.FrameID == curDoc.frame) {
				if resolved, rErr := p.documentObject(ctx, curDoc, locRes.BackendNodeID); rErr == nil {
					candidateEl = resolved
				}
			}
		}

		if candidateEl != nil {
			if drilled, dErr := p.resolveDeepestAtPoint(ctx, curDoc, candidateEl, localX, localY); dErr == nil && drilled != nil {
				if drilled != candidateEl {
					_ = candidateEl.Release()
				}
				candidateEl = drilled
			}
		} else {
			if resolved, rErr := p.resolveElementAtPointInDoc(ctx, curDoc, localX, localY); rErr == nil {
				candidateEl = resolved
			}
		}
		if candidateEl == nil {
			return frameDocument{}, nil, nil, nil, false, failure("target_not_found", "No element found at the selected coordinates.")
		}

		var hit struct {
			IsFrame     bool    `json:"isFrame"`
			FrameSel    string  `json:"frameSel"`
			FrameCount  int     `json:"frameCount"`
			FrameShadow bool    `json:"frameShadow"`
			ContentLeft float64 `json:"contentLeft"`
			ContentTop  float64 `json:"contentTop"`
		}
		if err = nodeJSON(ctx, candidateEl, pickHitDrillScript, nil, &hit); err != nil {
			_ = candidateEl.Release()
			return frameDocument{}, nil, nil, nil, false, err
		}
		if !hit.IsFrame {
			return curDoc, candidateEl, frames, stepCounts, frameShadow, nil
		}
		_ = candidateEl.Release()

		if hit.FrameSel == "" || hit.FrameCount != 1 {
			return frameDocument{}, nil, nil, nil, false, failure("frame_ambiguous", "The target iframe cannot be uniquely addressed from its parent document.")
		}
		shadowOpt := ""
		if hit.FrameShadow {
			shadowOpt = "open"
			frameShadow = true
		}
		matched, qErr := p.query(ctx, curDoc, hit.FrameSel, shadowOpt)
		stepCounts = append(stepCounts, len(matched))
		frameEl, fErr := uniqueElement(matched, qErr)
		if fErr != nil {
			return frameDocument{}, nil, nil, nil, false, fErr
		}
		nextDoc, enterErr := p.enterFrame(ctx, curDoc, frameEl, append(slices.Clone(curDoc.path), fmt.Sprintf("%d:%s", len(frames), hit.FrameSel)))
		_ = frameEl.Release()
		if enterErr != nil {
			return frameDocument{}, nil, nil, nil, false, enterErr
		}
		if !p.permitsDocOrigins(nextDoc, origins) {
			return frameDocument{}, nil, nil, nil, false, failure("frame_out_of_scope", "The target frame is outside allowedOrigins.")
		}
		frames = append(frames, hit.FrameSel)
		curDoc = nextDoc
		localX -= hit.ContentLeft
		localY -= hit.ContentTop
		if localX < 0 {
			localX = 0
		}
		if localY < 0 {
			localY = 0
		}
	}
	return frameDocument{}, nil, nil, nil, false, failure("frame_depth_exceeded", "Target exceeded maximum supported iframe nesting depth.")
}

func (p *pageState) resolveDeepestAtPoint(ctx context.Context, doc frameDocument, start *nodeHandle, vx, vy float64) (*nodeHandle, error) {
	client := targetSession{p.owner, doc.session, ctx}
	args := []*proto.RuntimeCallArgument{
		{Value: gson.New(vx)},
		{Value: gson.New(vy)},
	}
	out, err := (proto.RuntimeCallFunctionOn{
		ObjectID: start.Object.ObjectID,
		FunctionDeclaration: `function(vx, vy){
			let cur = this;
			while (cur && cur.shadowRoot) {
				const inner = cur.shadowRoot.elementFromPoint(vx, vy);
				if (!inner || inner === cur) break;
				cur = inner;
			}
			return cur;
		}`,
		Arguments:     args,
		ReturnByValue: false,
	}).Call(client)
	if err != nil || out.ExceptionDetails != nil || out.Result == nil || out.Result.ObjectID == "" {
		return start, nil
	}
	return &nodeHandle{Object: out.Result, client: client, page: p.page}, nil
}

func (p *pageState) resolveElementAtPointInDoc(ctx context.Context, doc frameDocument, vx, vy float64) (*nodeHandle, error) {
	client := targetSession{p.owner, doc.session, ctx}
	worldID, err := p.isolatedWorld(ctx, client, doc.frame, doc.world)
	if err != nil {
		return nil, err
	}
	args := []*proto.RuntimeCallArgument{
		{Value: gson.New(vx)},
		{Value: gson.New(vy)},
	}
	out, err := (proto.RuntimeCallFunctionOn{
		FunctionDeclaration: `function(vx, vy){
			let cur = document.elementFromPoint(vx, vy);
			while (cur && cur.shadowRoot) {
				const inner = cur.shadowRoot.elementFromPoint(vx, vy);
				if (!inner || inner === cur) break;
				cur = inner;
			}
			return cur;
		}`,
		ExecutionContextID: worldID,
		Arguments:          args,
		ReturnByValue:      false,
	}).Call(client)
	if err != nil || out.ExceptionDetails != nil || out.Result == nil || out.Result.ObjectID == "" {
		return nil, failure("target_not_found", "No element found at the selected coordinates.")
	}
	return &nodeHandle{Object: out.Result, client: client, page: p.page}, nil
}

func clearPickHighlight(ctx context.Context, s *running, p *pageState) {
	if s == nil || s.browser == nil || p == nil || p.page == nil {
		return
	}
	c, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	client := targetSession{s, p.page.SessionID, c}
	_ = (proto.OverlayHideHighlight{}).Call(client)
}

func highlightPickedElement(ctx context.Context, s *running, doc frameDocument, el *nodeHandle) {
	if el == nil || el.Object == nil || el.Object.ObjectID == "" {
		return
	}
	client := targetSession{s, doc.session, ctx}
	_ = (proto.DOMEnable{}).Call(client)
	_ = (proto.OverlayEnable{}).Call(client)
	_ = (proto.OverlayHighlightNode{
		ObjectID: el.Object.ObjectID,
		HighlightConfig: &proto.OverlayHighlightConfig{
			ShowInfo:     true,
			ContentColor: &proto.DOMRGBA{R: 79, G: 138, B: 112, A: new(0.32)},
			BorderColor:  &proto.DOMRGBA{R: 79, G: 138, B: 112, A: new(0.9)},
		},
	}).Call(client)
	time.AfterFunc(1200*time.Millisecond, func() {
		if s == nil || s.browser == nil {
			return
		}
		c, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = (proto.OverlayHideHighlight{}).Call(targetSession{s, doc.session, c})
	})
}
