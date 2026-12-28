package browser

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

const (
	jsDocIdentityCheck = `(function(){return globalThis.__apertureDoc===document&&(!globalThis.__apertureRoot||document.documentElement===globalThis.__apertureRoot)})()`
	jsDocBind          = `(function(){globalThis.__apertureDoc=document;globalThis.__apertureRoot=document.documentElement||null;return document})()`
)

type frameDocument struct {
	frame    proto.PageFrameID
	parent   proto.PageFrameID
	session  proto.TargetSessionID
	target   proto.TargetTargetID
	epoch    uint64
	backend  proto.DOMBackendNodeID
	world    proto.RuntimeExecutionContextID
	loaderID proto.NetworkLoaderID
	origin   string
	url      string
	path     []string
}

func (p *pageState) attachLocator(s *running) {
	p.mu.Lock()
	if p.locatorAttached {
		p.mu.Unlock()
		return
	}
	p.locatorAttached = true
	if p.documents == nil {
		p.documents = map[proto.PageFrameID]frameDocument{}
	}
	if p.pageEnabled == nil {
		p.pageEnabled = map[proto.TargetSessionID]bool{}
	}
	if p.nodes == nil {
		p.nodes = map[string]nodeReference{}
	}
	if p.nodeRefs == nil {
		p.nodeRefs = map[nodeKey]string{}
	}
	if p.baselines == nil {
		p.baselines = map[string]observationBaseline{}
	}
	listening, cancel := s.browser.WithCancel()
	p.eventsCancel = cancel
	events := listening.Event()
	p.mu.Unlock()
	go func() {
		for message := range events {
			var ownsSession bool
			if message.Method == "Page.frameNavigated" || message.Method == "Page.navigatedWithinDocument" {
				if s != nil {
					ownsSession = s.ownsSession(p, message.SessionID)
				} else if p.page != nil {
					ownsSession = message.SessionID == p.page.SessionID
				}
			}
			p.mu.Lock()
			switch message.Method {
			case "Page.frameNavigated":
				var event proto.PageFrameNavigated
				if message.Load(&event) && event.Frame != nil {
					_, knownFrame := p.documents[event.Frame.ID]
					if event.Frame.ParentID == "" && p.page != nil && message.SessionID == p.page.SessionID {
						p.topFrame = event.Frame.ID
						p.topNavSeq++
						p.anyNavSeq++
						if event.Frame.LoaderID != "" {
							p.lastTopLoader = event.Frame.LoaderID
						}
					} else if ownsSession || knownFrame {
						p.anyNavSeq++
					}
					p.invalidateFrameLocked(event.Frame.ID)
				}
			case "Page.navigatedWithinDocument":
				var event proto.PageNavigatedWithinDocument
				if message.Load(&event) {
					doc, exists := p.documents[event.FrameID]
					ownTopSess := p.page != nil && message.SessionID == p.page.SessionID
					if ownTopSess && (event.FrameID == p.topFrame || (exists && doc.parent == "")) {
						p.topNavSeq++
						p.anyNavSeq++
					} else if ownsSession || exists {
						p.anyNavSeq++
					}
					if exists && (ownTopSess || ownsSession) {
						doc.url = event.URL
						p.documents[event.FrameID] = doc
					}
				}
			case "Page.documentOpened":
				var event proto.PageDocumentOpened
				if message.Load(&event) && event.Frame != nil {
					p.invalidateFrameLocked(event.Frame.ID)
				}
			case "Page.frameDetached":
				var event proto.PageFrameDetached
				if message.Load(&event) {
					p.removeFrameLocked(event.FrameID)
				}
			case "Target.detachedFromTarget":
				var event proto.TargetDetachedFromTarget
				if message.Load(&event) {
					delete(p.pageEnabled, event.SessionID)
					for id, doc := range p.documents {
						if doc.session == event.SessionID {
							p.invalidateFrameLocked(id)
						}
					}
				}
			case "Runtime.executionContextDestroyed":
				var event proto.RuntimeExecutionContextDestroyed
				if message.Load(&event) {
					for id, doc := range p.documents {
						if doc.session == message.SessionID && doc.world == event.ExecutionContextID {
							doc.world = 0
							p.documents[id] = doc
						}
					}
				}
			case "Runtime.executionContextsCleared":
				for id, doc := range p.documents {
					if doc.session == message.SessionID {
						p.invalidateFrameLocked(id)
					}
				}
			}
			p.mu.Unlock()
		}
	}()
}

type documentReadiness struct {
	frame  proto.PageFrameID
	loader proto.NetworkLoaderID
	ready  chan struct{}
}

// The coordinator serializes frame changes and readiness notifications.
func (d *documentReadiness) signal() {
	select {
	case <-d.ready:
	default:
		close(d.ready)
	}
}

func (s *running) documentReady(ctx context.Context, session proto.TargetSessionID, frame proto.PageFrameID, loader proto.NetworkLoaderID) bool {
	s.mu.Lock()
	t := s.targetSessions[session]
	if t == nil || t.loading == nil || t.loading.frame != frame || t.loading.loader != loader {
		s.mu.Unlock()
		return false
	}
	current := t.loading
	s.mu.Unlock()
	// A missed event, a replacement or a slowly deferred script falls
	// back to the normal isolated-world ready-state probe.
	select {
	case <-current.ready:
	default:
		const grace = 350 * time.Millisecond
		// Never spend the last part of the caller's budget on an optional
		// event. A page may be interactive before DOMContentLoaded fires.
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 2*grace {
			return false
		}
		select {
		case <-current.ready:
		case <-ctx.Done():
			return false
		case <-time.After(grace):
			return false
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.targetSessions[session] == t && t.loading == current
}

func (p *pageState) invalidateFrameLocked(id proto.PageFrameID) {
	doc, exists := p.documents[id]
	if !exists {
		return
	}
	p.documentCounter++
	doc.epoch = p.documentCounter
	doc.backend = 0
	doc.world = 0
	doc.loaderID = ""
	p.documents[id] = doc
	if p.owner != nil {
		p.owner.screencastEpoch.Add(1)
	}
	for ref, node := range p.nodes {
		if node.document.frame == id {
			delete(p.nodeRefs, nodeKey{node.document.frame, node.document.epoch, node.backend})
			delete(p.nodes, ref)
		}
	}
	for child, v := range p.documents {
		if v.parent == id {
			p.invalidateFrameLocked(child)
		}
	}
}

func (p *pageState) removeFrameLocked(id proto.PageFrameID) {
	p.invalidateFrameLocked(id)
	for child, doc := range p.documents {
		if doc.parent == id {
			p.removeFrameLocked(child)
		}
	}
	delete(p.documents, id)
}

func (p *pageState) frameClient(ctx context.Context, frame proto.PageFrameID, fallback proto.TargetSessionID) (targetSession, proto.TargetTargetID) {
	s := p.owner
	s.mu.Lock()
	target := s.targets[proto.TargetTargetID(frame)]
	if target != nil && target.included {
		fallback = target.session
	}
	targetID := p.page.TargetID
	if ancestor := s.targetSessions[fallback]; ancestor != nil && ancestor.included {
		targetID = ancestor.info.TargetID
	}
	if target != nil && target.included {
		targetID = target.info.TargetID
	}
	s.mu.Unlock()
	return targetSession{s, fallback, ctx}, targetID
}

func (p *pageState) isolatedWorld(ctx context.Context, client targetSession, frame proto.PageFrameID, cached proto.RuntimeExecutionContextID) (proto.RuntimeExecutionContextID, error) {
	if cached != 0 {
		return cached, nil
	}
	world, err := (proto.PageCreateIsolatedWorld{FrameID: frame, WorldName: "aperture-observation"}).Call(client)
	if err != nil {
		return 0, err
	}
	return world.ExecutionContextID, nil
}

func (p *pageState) document(ctx context.Context, frame proto.PageFrameID, parent proto.PageFrameID, path []string, fallback proto.TargetSessionID) (frameDocument, error) {
	return p.documentTree(ctx, frame, parent, path, fallback, nil)
}

func (p *pageState) documentTree(ctx context.Context, frame proto.PageFrameID, parent proto.PageFrameID, path []string, fallback proto.TargetSessionID, tree *proto.PageGetFrameTreeResult) (frameDocument, error) {
	client, target := p.frameClient(ctx, frame, fallback)
	p.mu.Lock()
	enabled := p.pageEnabled[client.id]
	cachedDoc, hasCached := p.documents[frame]
	startCounter := p.documentCounter
	p.mu.Unlock()
	if !enabled {
		if err := (proto.PageEnable{}).Call(client); err != nil {
			return frameDocument{}, err
		}
		p.mu.Lock()
		if p.pageEnabled == nil {
			p.pageEnabled = map[proto.TargetSessionID]bool{}
		}
		p.pageEnabled[client.id] = true
		p.mu.Unlock()
	}
	var (
		identityProbed  bool
		identityMatched bool
		identityBroken  bool
	)
	canFastCheck := tree == nil && hasCached && cachedDoc.session == client.id && cachedDoc.backend != 0 && cachedDoc.world != 0 && cachedDoc.loaderID != "" && (domain.IsHumanInput(ctx) || p.permitsFrame(cachedDoc))
	if canFastCheck && p.owner != nil && p.owner.sendCDP != nil {
		waitTree := p.owner.sendCDP(string(client.id), "Page.getFrameTree", proto.PageGetFrameTree{})
		waitIdentity := p.owner.sendCDP(string(client.id), "Runtime.evaluate", proto.RuntimeEvaluate{
			Expression:    jsDocIdentityCheck,
			ContextID:     cachedDoc.world,
			ReturnByValue: true,
		})
		callCtx, cancelCall := context.WithTimeout(ctx, 2*time.Second)
		treeRaw, treeErr := waitTree(callCtx)
		idRaw, idErr := waitIdentity(callCtx)
		cancelCall()
		if treeErr != nil {
			return frameDocument{}, treeErr
		}
		if ctxErr := checkContext(ctx); ctxErr != nil {
			return frameDocument{}, ctxErr
		}
		var parsedTree proto.PageGetFrameTreeResult
		if err := json.Unmarshal(treeRaw, &parsedTree); err != nil {
			return frameDocument{}, err
		}
		tree = &parsedTree
		identityProbed = true
		if idErr != nil {
			identityBroken = true
		} else {
			var evalRes proto.RuntimeEvaluateResult
			if json.Unmarshal(idRaw, &evalRes) == nil && evalRes.ExceptionDetails == nil && evalRes.Result != nil && evalRes.Result.Type == proto.RuntimeRemoteObjectTypeBoolean {
				identityMatched = evalRes.Result.Value.Bool()
			} else {
				identityBroken = true
			}
		}
	}
	if tree == nil {
		var err error
		tree, err = (proto.PageGetFrameTree{}).Call(client)
		if err != nil {
			return frameDocument{}, err
		}
	}
	metadata := findFrameMetadata(tree.FrameTree, frame)
	if metadata == nil {
		p.owner.mu.Lock()
		known := p.owner.targets[proto.TargetTargetID(frame)]
		unavailable := known != nil && !known.included
		p.owner.mu.Unlock()
		if unavailable {
			return frameDocument{frame: frame, parent: parent, path: slices.Clone(path)}, failure("stale_observation", "The frame is not available yet. Observe again.")
		}
		p.mu.Lock()
		p.removeFrameLocked(frame)
		p.mu.Unlock()
		return frameDocument{}, failure("stale_observation", "The frame is no longer attached. Observe again.")
	}
	effective := metadata.SecurityOrigin
	if canonical, e := domain.CanonicalOrigin(effective); e == nil {
		effective = canonical
	}
	candidate := frameDocument{frame: frame, parent: parent, path: slices.Clone(path), session: client.id, target: target, origin: effective, url: metadata.URL, loaderID: metadata.LoaderID}
	if !domain.IsHumanInput(ctx) && !p.permitsFrame(candidate) {
		p.mu.Lock()
		if prior, exists := p.documents[frame]; exists && (prior.session != candidate.session || prior.origin != candidate.origin) {
			p.invalidateFrameLocked(frame)
		}
		p.mu.Unlock()
		return candidate, nil
	}
	if identityMatched && hasCached && cachedDoc.origin == effective && cachedDoc.loaderID == metadata.LoaderID {
		p.mu.Lock()
		counterChanged := p.documentCounter != startCounter
		if cur, ok := p.documents[frame]; ok && !counterChanged && cur.session == client.id && cur.backend == cachedDoc.backend && cur.world == cachedDoc.world && cur.origin == effective {
			cur.url = metadata.URL
			cur.path = slices.Clone(path)
			cur.loaderID = metadata.LoaderID
			p.documents[frame] = cur
			p.mu.Unlock()
			return cur, nil
		}
		p.mu.Unlock()
		if counterChanged {
			freshTree, err := (proto.PageGetFrameTree{}).Call(client)
			if err != nil {
				return frameDocument{}, err
			}
			return p.documentTree(ctx, frame, parent, path, fallback, freshTree)
		}
	}
	if hasCached && cachedDoc.backend != 0 && ((identityProbed && !identityMatched) || cachedDoc.session != client.id || cachedDoc.origin != effective || (cachedDoc.loaderID != "" && cachedDoc.loaderID != metadata.LoaderID)) {
		p.mu.Lock()
		if cur, ok := p.documents[frame]; ok && cur.epoch == cachedDoc.epoch {
			p.invalidateFrameLocked(frame)
		}
		p.mu.Unlock()
	}
	bindCounter := p.docCounter()
	var cachedWorld proto.RuntimeExecutionContextID
	if !identityBroken && hasCached && cachedDoc.session == client.id && cachedDoc.origin == effective && (cachedDoc.loaderID == "" || cachedDoc.loaderID == metadata.LoaderID) {
		cachedWorld = cachedDoc.world
	}
	worldID, err := p.isolatedWorld(ctx, client, frame, cachedWorld)
	if err != nil {
		return candidate, contextAcquisitionError(err)
	}
	value, err := (proto.RuntimeEvaluate{Expression: jsDocBind, ContextID: worldID}).Call(client)
	if err != nil && cachedWorld != 0 {
		worldID, err = p.isolatedWorld(ctx, client, frame, 0)
		if err == nil {
			value, err = (proto.RuntimeEvaluate{Expression: jsDocBind, ContextID: worldID}).Call(client)
		}
	}
	if err != nil {
		return candidate, contextAcquisitionError(err)
	}
	if value.ExceptionDetails != nil {
		return candidate, failure("stale_observation", "The frame document is unavailable. Observe again.")
	}
	defer func() { p.releaseObject(ctx, client, value.Result.ObjectID) }()
	desc, err := (proto.DOMDescribeNode{ObjectID: value.Result.ObjectID}).Call(client)
	if err != nil {
		return candidate, contextAcquisitionError(err)
	}
	saved, published := p.saveFrameDocumentChecked(frame, parent, path, client.id, target, metadata, effective, desc.Node.BackendNodeID, worldID, bindCounter)
	if !published {
		if err := checkContext(ctx); err != nil {
			return frameDocument{}, err
		}
		freshTree, err := (proto.PageGetFrameTree{}).Call(client)
		if err != nil {
			return frameDocument{}, err
		}
		return p.documentTree(ctx, frame, parent, path, fallback, freshTree)
	}
	return saved, nil
}

func findFrameMetadata(tree *proto.PageFrameTree, frame proto.PageFrameID) *proto.PageFrame {
	if tree == nil || tree.Frame == nil {
		return nil
	}
	if tree.Frame.ID == frame {
		return tree.Frame
	}
	for _, child := range tree.ChildFrames {
		if found := findFrameMetadata(child, frame); found != nil {
			return found
		}
	}
	return nil
}

func (p *pageState) docCounter() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.documentCounter
}

func (p *pageState) saveDocumentLocked(frame, parent proto.PageFrameID, path []string, session proto.TargetSessionID, target proto.TargetTargetID, metadata *proto.PageFrame, effective string, backend proto.DOMBackendNodeID, worldID proto.RuntimeExecutionContextID) frameDocument {
	if p.documents == nil {
		p.documents = map[proto.PageFrameID]frameDocument{}
	}
	doc, exists := p.documents[frame]
	if exists && doc.backend != 0 && (doc.session != session || doc.backend != backend || doc.origin != effective) {
		p.invalidateFrameLocked(frame)
		doc = p.documents[frame]
	}
	if !exists {
		p.documentCounter++
		doc.epoch = p.documentCounter
	}
	doc.frame = frame
	doc.parent = parent
	doc.path = slices.Clone(path)
	doc.session = session
	doc.target = target
	doc.backend = backend
	doc.world = worldID
	doc.loaderID = metadata.LoaderID
	doc.origin = effective
	doc.url = metadata.URL
	if parent == "" {
		p.topFrame = frame
		if metadata.LoaderID != "" {
			p.lastTopLoader = metadata.LoaderID
		}
	}
	p.documents[frame] = doc
	return doc
}

func (p *pageState) saveFrameDocumentChecked(frame, parent proto.PageFrameID, path []string, session proto.TargetSessionID, target proto.TargetTargetID, metadata *proto.PageFrame, effective string, backend proto.DOMBackendNodeID, worldID proto.RuntimeExecutionContextID, startCounter uint64) (frameDocument, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.documentCounter != startCounter {
		return frameDocument{}, false
	}
	return p.saveDocumentLocked(frame, parent, path, session, target, metadata, effective, backend, worldID), true
}

func (p *pageState) saveReadyDocument(metadata *proto.PageFrame, session proto.TargetSessionID, target proto.TargetTargetID, effective string, backend proto.DOMBackendNodeID, worldID proto.RuntimeExecutionContextID, startCounter uint64) bool {
	if metadata == nil || backend == 0 || worldID == 0 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.documentCounter != startCounter {
		return false
	}
	p.saveDocumentLocked(metadata.ID, "", nil, session, target, metadata, effective, backend, worldID)
	return true
}

func (p *pageState) permitsFrame(doc frameDocument) bool {
	s := p.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runOrigins) == 0 || s.runOrigins[doc.origin] || doc.parent == "" && doc.url == "about:blank"
}

func (p *pageState) permitsDocOrigins(doc frameDocument, origins []string) bool {
	if !p.permitsFrame(doc) {
		return false
	}
	if len(origins) == 0 {
		return true
	}
	return doc.origin != "" && slices.Contains(origins, doc.origin)
}

func (p *pageState) resolveDocument(ctx context.Context, frames []string, shadow string, origins []string) (frameDocument, []int, error) {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return frameDocument{}, nil, err
	}
	enforce := !domain.IsHumanInput(ctx) || len(origins) > 0
	if enforce && !p.permitsDocOrigins(doc, origins) {
		return frameDocument{}, nil, failure("scope_violation", "The target page is outside allowedOrigins.")
	}
	counts := make([]int, 0, len(frames))
	for i, selector := range frames {
		frame, count, frameErr := p.queryUnique(ctx, doc, selector, shadow)
		counts = append(counts, count)
		if frameErr != nil {
			return frameDocument{}, counts, frameErr
		}
		doc, err = p.enterFrame(ctx, doc, frame, append(slices.Clone(doc.path), strconv.Itoa(i)+":"+selector))
		_ = frame.Release()
		if err != nil {
			return frameDocument{}, counts, err
		}
		if enforce && !p.permitsDocOrigins(doc, origins) {
			return frameDocument{}, counts, failure("frame_out_of_scope", "The target frame is outside allowedOrigins.")
		}
	}
	return doc, counts, nil
}

func (p *pageState) currentDocument(ctx context.Context, doc frameDocument) (frameDocument, error) {
	current, err := p.document(ctx, doc.frame, doc.parent, doc.path, doc.session)
	if err != nil {
		return current, err
	}
	if !domain.IsHumanInput(ctx) && !p.permitsFrame(current) {
		code := "frame_out_of_scope"
		if doc.parent == "" {
			code = "scope_violation"
		}
		return current, failure(code, "The target frame is outside allowedOrigins.")
	}
	if current.epoch != doc.epoch || current.backend != doc.backend || current.session != doc.session {
		return current, failure("stale_observation", "The frame document changed. Observe again.")
	}
	return current, nil
}

func (p *pageState) documentObject(ctx context.Context, doc frameDocument, backend proto.DOMBackendNodeID) (*nodeHandle, error) {
	client := targetSession{p.owner, doc.session, ctx}
	worldID, err := p.isolatedWorld(ctx, client, doc.frame, doc.world)
	if err != nil {
		return nil, contextAcquisitionError(err)
	}
	object, err := (proto.DOMResolveNode{BackendNodeID: backend, ExecutionContextID: worldID}).Call(client)
	if err != nil && doc.world != 0 {
		worldID, err = p.isolatedWorld(ctx, client, doc.frame, 0)
		if err == nil {
			object, err = (proto.DOMResolveNode{BackendNodeID: backend, ExecutionContextID: worldID}).Call(client)
		}
	}
	if err != nil {
		return nil, contextAcquisitionError(err)
	}
	if worldID != doc.world {
		p.mu.Lock()
		if cur, ok := p.documents[doc.frame]; ok && cur.session == doc.session && cur.epoch == doc.epoch {
			cur.world = worldID
			p.documents[doc.frame] = cur
		}
		p.mu.Unlock()
	}
	return &nodeHandle{Object: object.Object, client: client, page: p.page}, nil
}

func (p *pageState) topDocument(ctx context.Context) (frameDocument, error) {
	var topFrame proto.PageFrameID
	p.mu.Lock()
	for id, doc := range p.documents {
		if doc.parent == "" {
			topFrame = id
			break
		}
	}
	p.mu.Unlock()
	if topFrame != "" {
		doc, err := p.document(ctx, topFrame, "", nil, p.page.SessionID)
		if err == nil {
			return doc, nil
		}
		var coded *Error
		if !errors.As(err, &coded) || coded.Code != "stale_observation" {
			return frameDocument{}, err
		}
	}
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err != nil {
		return frameDocument{}, err
	}
	return p.documentTree(ctx, tree.FrameTree.Frame.ID, "", nil, p.page.SessionID, tree)
}

// Read browser metadata before binding a document or dispatching an expression.
func (p *pageState) checkBlankEvaluation(ctx context.Context) error {
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err != nil {
		return err
	}
	if tree == nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil || tree.FrameTree.Frame.URL != "about:blank" {
		return nil
	}
	origin := tree.FrameTree.Frame.SecurityOrigin
	if canonical, err := domain.CanonicalOrigin(origin); err == nil {
		origin = canonical
	}
	if p.owner.evaluationOrigin(frameDocument{origin: origin}) {
		return nil
	}
	return scopeFailure("frame_out_of_scope", domain.BlankEvaluationDiagnostic())
}

func evaluationScopeError(doc frameDocument, message string) error {
	if doc.parent == "" && doc.url == "about:blank" {
		return scopeFailure("frame_out_of_scope", domain.BlankEvaluationDiagnostic())
	}
	return failure("frame_out_of_scope", message)
}

func (p *pageState) topLoader(page *rod.Page) (proto.NetworkLoaderID, error) {
	p.mu.Lock()
	var loader proto.NetworkLoaderID
	hasTopFrame := p.topFrame != ""
	if p.page != nil && p.pageEnabled[p.page.SessionID] {
		for id, doc := range p.documents {
			if doc.parent == "" {
				if p.topFrame == "" {
					p.topFrame = id
					hasTopFrame = true
				}
				if doc.loaderID != "" {
					loader = doc.loaderID
				}
				break
			}
		}
		if loader == "" {
			loader = p.lastTopLoader
		}
	}
	p.mu.Unlock()
	if (loader != "" && hasTopFrame) || page == nil {
		return loader, nil
	}
	tree, err := (proto.PageGetFrameTree{}).Call(page)
	if err != nil {
		return "", err
	}
	if tree != nil && tree.FrameTree != nil && tree.FrameTree.Frame != nil {
		p.mu.Lock()
		if p.topFrame == "" {
			p.topFrame = tree.FrameTree.Frame.ID
		}
		if p.lastTopLoader == "" && tree.FrameTree.Frame.LoaderID != "" {
			p.lastTopLoader = tree.FrameTree.Frame.LoaderID
		}
		p.mu.Unlock()
		return tree.FrameTree.Frame.LoaderID, nil
	}
	return "", nil
}
