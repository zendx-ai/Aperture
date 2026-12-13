package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

type frameDocument struct {
	frame   proto.PageFrameID
	parent  proto.PageFrameID
	session proto.TargetSessionID
	target  proto.TargetTargetID
	epoch   uint64
	backend proto.DOMBackendNodeID
	world   proto.RuntimeExecutionContextID
	origin  string
	url     string
	path    []string
}
type nodeReference struct {
	document frameDocument
	backend  proto.DOMBackendNodeID
	used     time.Time
}
type locatedNode struct {
	element  *nodeHandle
	document frameDocument
	backend  proto.DOMBackendNodeID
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
			p.mu.Lock()
			switch message.Method {
			case "Page.frameNavigated":
				var event proto.PageFrameNavigated
				if message.Load(&event) && event.Frame != nil {
					p.invalidateFrameLocked(event.Frame.ID)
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

func (p *pageState) invalidateFrameLocked(id proto.PageFrameID) {
	doc, exists := p.documents[id]
	if !exists {
		return
	}
	p.documentCounter++
	doc.epoch = p.documentCounter
	doc.backend = 0
	doc.world = 0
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

func (p *pageState) releaseObject(ctx context.Context, client targetSession, id proto.RuntimeRemoteObjectID) {
	if id == "" {
		return
	}
	_ = (proto.RuntimeReleaseObject{ObjectID: id}).Call(client)
}

func (p *pageState) describeNodes(ctx context.Context, client targetSession, items []*nodeHandle) ([]proto.DOMBackendNodeID, error) {
	ids := make([]proto.DOMBackendNodeID, len(items))
	if p.owner != nil && p.owner.sendCDP != nil && len(items) > 1 {
		waits := make([]func(context.Context) ([]byte, error), len(items))
		for i, el := range items {
			if el == nil || el.Object == nil || el.Object.ObjectID == "" {
				return nil, failure("target_not_found", "The element handle is invalid.")
			}
			waits[i] = p.owner.sendCDP(string(client.id), "DOM.describeNode", proto.DOMDescribeNode{ObjectID: el.Object.ObjectID, Depth: new(0), Pierce: false})
		}
		var firstErr error
		doneCtx, cancel := context.WithCancel(ctx)
		cancel()
		for i, wait := range waits {
			if firstErr != nil {
				_, _ = wait(doneCtx)
				continue
			}
			raw, err := wait(ctx)
			if err != nil {
				firstErr = err
				continue
			}
			var res proto.DOMDescribeNodeResult
			if err := json.Unmarshal(raw, &res); err != nil {
				firstErr = err
				continue
			}
			ids[i] = res.Node.BackendNodeID
		}
		return ids, firstErr
	}
	for i, el := range items {
		if err := checkContext(ctx); err != nil {
			return nil, err
		}
		node, err := el.Context(ctx).Describe(0, false)
		if err != nil {
			return nil, err
		}
		ids[i] = node.BackendNodeID
	}
	return ids, nil
}

func (p *pageState) releaseNodes(ctx context.Context, items ...*nodeHandle) {
	if len(items) == 0 {
		return
	}
	if p.owner != nil && p.owner.sendCDP != nil && len(items) > 1 {
		waits := make([]func(context.Context) ([]byte, error), 0, len(items))
		for _, el := range items {
			if el != nil && el.Object != nil && el.Object.ObjectID != "" {
				waits = append(waits, p.owner.sendCDP(string(el.client.id), "Runtime.releaseObject", proto.RuntimeReleaseObject{ObjectID: el.Object.ObjectID}))
			}
		}
		if len(waits) > 0 {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			for _, wait := range waits {
				_, _ = wait(releaseCtx)
			}
			cancel()
		}
		return
	}
	for _, el := range items {
		if el != nil {
			_ = el.Release()
		}
	}
}

func (p *pageState) document(ctx context.Context, frame proto.PageFrameID, parent proto.PageFrameID, path []string, fallback proto.TargetSessionID) (frameDocument, error) {
	return p.documentTree(ctx, frame, parent, path, fallback, nil)
}

func (p *pageState) documentTree(ctx context.Context, frame proto.PageFrameID, parent proto.PageFrameID, path []string, fallback proto.TargetSessionID, tree *proto.PageGetFrameTreeResult) (frameDocument, error) {
	client, target := p.frameClient(ctx, frame, fallback)
	p.mu.Lock()
	enabled := p.pageEnabled[client.id]
	cachedDoc, hasCached := p.documents[frame]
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
	if tree == nil {
		var err error
		tree, err = (proto.PageGetFrameTree{}).Call(client)
		if err != nil {
			return frameDocument{}, err
		}
	}
	var metadata *proto.PageFrame
	var find func(*proto.PageFrameTree)
	find = func(tree *proto.PageFrameTree) {
		if tree.Frame.ID == frame {
			metadata = tree.Frame
		}
		for _, child := range tree.ChildFrames {
			find(child)
		}
	}
	find(tree.FrameTree)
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
	candidate := frameDocument{frame: frame, parent: parent, path: slices.Clone(path), session: client.id, target: target, origin: effective, url: metadata.URL}
	if !domain.IsHumanInput(ctx) && !p.permitsFrame(candidate) {
		p.mu.Lock()
		if prior, exists := p.documents[frame]; exists && (prior.session != candidate.session || prior.origin != candidate.origin) {
			p.invalidateFrameLocked(frame)
		}
		p.mu.Unlock()
		return candidate, nil
	}
	var cachedWorld proto.RuntimeExecutionContextID
	if hasCached && cachedDoc.session == client.id && cachedDoc.origin == effective {
		cachedWorld = cachedDoc.world
	}
	worldID, err := p.isolatedWorld(ctx, client, frame, cachedWorld)
	if err != nil {
		return candidate, contextAcquisitionError(err)
	}
	value, err := (proto.RuntimeEvaluate{Expression: "document", ContextID: worldID}).Call(client)
	if err != nil && cachedWorld != 0 {
		worldID, err = p.isolatedWorld(ctx, client, frame, 0)
		if err == nil {
			value, err = (proto.RuntimeEvaluate{Expression: "document", ContextID: worldID}).Call(client)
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
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.documents == nil {
		p.documents = map[proto.PageFrameID]frameDocument{}
	}
	doc, exists := p.documents[frame]
	if exists && (doc.session != client.id || doc.backend != desc.Node.BackendNodeID || doc.origin != effective) {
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
	doc.session = client.id
	doc.target = target
	doc.backend = desc.Node.BackendNodeID
	doc.world = worldID
	doc.origin = effective
	doc.url = metadata.URL
	p.documents[frame] = doc
	return doc, nil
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
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err != nil {
		return frameDocument{}, err
	}
	return p.documentTree(ctx, tree.FrameTree.Frame.ID, "", nil, p.page.SessionID, tree)
}

func (p *pageState) query(ctx context.Context, doc frameDocument, selector, shadow string) ([]*nodeHandle, error) {
	root, err := p.documentObject(ctx, doc, doc.backend)
	if err != nil {
		return nil, err
	}
	defer root.Release()
	return root.ElementsByJS(rod.Eval(`function(selector,pierce){`+jsQuery+`return query(this,selector,pierce)}`, selector, shadow == "open"))
}

func (p *pageState) enterFrame(ctx context.Context, doc frameDocument, element *nodeHandle, path []string) (frameDocument, error) {
	node, err := element.Context(ctx).Describe(1, false)
	if err != nil {
		return frameDocument{}, err
	}
	if node.FrameID == "" {
		return frameDocument{}, failure("target_not_found", "The frame selector must match an iframe.")
	}
	return p.document(ctx, node.FrameID, doc.frame, path, doc.session)
}

// queryUnique returns the match count for frame diagnostics. Only a single
// match crosses CDP as a node, so broad selectors need no per-match releases.
func (p *pageState) queryUnique(ctx context.Context, doc frameDocument, selector, shadow string) (*nodeHandle, int, error) {
	root, err := p.documentObject(ctx, doc, doc.backend)
	if err != nil {
		return nil, 0, err
	}
	defer root.Release()
	opts := rod.Eval(`function(selector,pierce){`+jsQuery+`
   const matches=query(this,selector,pierce);
   return matches.length===1 ? matches[0] : matches.length
 }`, selector, shadow == "open")
	opts.ByValue = false
	result, err := root.Evaluate(opts)
	if err != nil {
		return nil, 0, err
	}
	if result.Subtype == proto.RuntimeRemoteObjectSubtypeNode {
		return &nodeHandle{Object: result, client: root.client, page: root.page}, 1, nil
	}
	if result.Type != proto.RuntimeRemoteObjectTypeNumber {
		p.releaseObject(ctx, root.client, result.ObjectID)
		return nil, 0, failure("browser_action_failed", "The page returned an invalid element.")
	}
	count := result.Value.Int()
	if count == 0 {
		return nil, 0, failure("target_not_found", "The locator did not match an element.")
	}
	return nil, count, failure("target_ambiguous", "The locator matched several elements. Use a unique selector.")
}

func (p *pageState) resolve(ctx context.Context, locator domain.Locator) (locatedNode, error) {
	if err := locator.Validate(); err != nil {
		return locatedNode{}, failure("validation_error", err.Error())
	}
	var doc frameDocument
	var element *nodeHandle
	var err error
	if locator.Ref != "" {
		p.mu.Lock()
		node, exists := p.nodes[locator.Ref]
		if exists {
			node.used = time.Now()
			p.nodes[locator.Ref] = node
		}
		p.mu.Unlock()
		if !exists {
			return locatedNode{}, failure("stale_observation", "The reference expired. Observe again.")
		}
		doc, err = p.currentDocument(ctx, node.document)
		if err == nil {
			element, err = p.documentObject(ctx, doc, node.backend)
		}
	} else {
		doc, _, err = p.resolveDocument(ctx, locator.Frames, locator.Shadow, nil)
		if err == nil {
			element, _, err = p.queryUnique(ctx, doc, locator.Selector, locator.Shadow)
		}
	}
	if err != nil {
		return locatedNode{}, err
	}
	result := locatedNode{element: element, document: doc}
	node, err := element.Context(ctx).Describe(0, false)
	if err == nil {
		result.backend = node.BackendNodeID
		err = p.recheck(ctx, result)
	}
	if err != nil {
		_ = element.Release()
		return locatedNode{}, err
	}
	return result, nil
}

func (p *pageState) recheck(ctx context.Context, node locatedNode) error {
	if _, err := p.currentDocument(ctx, node.document); err != nil {
		return err
	}
	connected, err := node.element.Context(ctx).Evaluate(rod.Eval(`function(){return this.isConnected&&this.ownerDocument===document}`))
	if err != nil {
		return err
	}
	if !connected.Value.Bool() {
		return failure("stale_observation", "The target was replaced. Observe again.")
	}
	return nil
}

func (p *pageState) keepNodeLocked(doc frameDocument, backend proto.DOMBackendNodeID, now time.Time) (string, error) {
	current := p.documents[doc.frame]
	if current.epoch != doc.epoch || current.backend != doc.backend {
		return "", failure("stale_observation", "The frame changed during observation. Observe again.")
	}
	if p.nodeRefs == nil {
		p.nodeRefs = map[nodeKey]string{}
	}
	key := nodeKey{frame: doc.frame, epoch: doc.epoch, backend: backend}
	if ref, exists := p.nodeRefs[key]; exists {
		if node, ok := p.nodes[ref]; ok {
			node.used = now
			p.nodes[ref] = node
			return ref, nil
		}
	}
	p.nodeCounter++
	ref := fmt.Sprintf("%s:%s-%d:%d", p.id, doc.frame, doc.epoch, p.nodeCounter)
	p.nodes[ref] = nodeReference{document: doc, backend: backend, used: now}
	p.nodeRefs[key] = ref
	return ref, nil
}

func (p *pageState) keepNode(doc frameDocument, backend proto.DOMBackendNodeID) (string, error) {
	p.mu.Lock()
	ref, err := p.keepNodeLocked(doc, backend, time.Now())
	needTrim := len(p.nodes) > domain.ReferencesPerPage
	p.mu.Unlock()
	if err == nil && needTrim && p.owner != nil {
		p.owner.trimObservationState()
	}
	return ref, err
}

func (p *pageState) keepNodes(doc frameDocument, backends []proto.DOMBackendNodeID) ([]string, error) {
	p.mu.Lock()
	base := time.Now()
	refs := make([]string, len(backends))
	for i, backend := range backends {
		ref, err := p.keepNodeLocked(doc, backend, base.Add(time.Duration(i)))
		if err != nil {
			p.mu.Unlock()
			return nil, err
		}
		refs[i] = ref
	}
	needTrim := len(p.nodes) > domain.ReferencesPerPage
	p.mu.Unlock()
	if needTrim && p.owner != nil {
		p.owner.trimObservationState()
	}
	return refs, nil
}

func nodeRefSequence(ref string) int64 {
	idx := strings.LastIndexByte(ref, ':')
	if idx < 0 {
		return 0
	}
	n, _ := strconv.ParseInt(ref[idx+1:], 10, 64)
	return n
}

func olderNodeRef(candidateRef string, candidateAt time.Time, bestRef string, bestAt time.Time) bool {
	if bestRef == "" || candidateAt.Before(bestAt) {
		return true
	}
	return candidateAt.Equal(bestAt) && nodeRefSequence(candidateRef) < nodeRefSequence(bestRef)
}

func (p *pageState) trimNodes(limit int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.nodes) > limit {
		var oldest string
		var at time.Time
		for ref, node := range p.nodes {
			if olderNodeRef(ref, node.used, oldest, at) {
				oldest = ref
				at = node.used
			}
		}
		if node, ok := p.nodes[oldest]; ok {
			delete(p.nodeRefs, nodeKey{node.document.frame, node.document.epoch, node.backend})
		}
		delete(p.nodes, oldest)
	}
}

func (s *running) trimObservationState() {
	s.mu.Lock()
	pages := make([]*pageState, 0, len(s.pages))
	for _, p := range s.pages {
		pages = append(pages, p)
	}
	s.mu.Unlock()
	for _, p := range pages {
		p.trimNodes(domain.ReferencesPerPage)
	}
	for {
		count := 0
		bytes := 0
		var refPage, cachePage *pageState
		var oldestRef, oldestCache string
		var refAt, cacheAt time.Time
		for _, p := range pages {
			p.mu.Lock()
			count += len(p.nodes)
			for ref, node := range p.nodes {
				if olderNodeRef(ref, node.used, oldestRef, refAt) {
					refPage = p
					oldestRef = ref
					refAt = node.used
				}
			}
			for key, base := range p.baselines {
				bytes += base.bytes
				if cachePage == nil || base.used.Before(cacheAt) {
					cachePage = p
					oldestCache = key
					cacheAt = base.used
				}
			}
			p.mu.Unlock()
		}
		if count <= domain.ReferencesPerSession && bytes <= domain.ObservationCacheBytes {
			return
		}
		if count > domain.ReferencesPerSession && refPage != nil {
			refPage.mu.Lock()
			if node, ok := refPage.nodes[oldestRef]; ok && node.used.Equal(refAt) {
				delete(refPage.nodeRefs, nodeKey{node.document.frame, node.document.epoch, node.backend})
				delete(refPage.nodes, oldestRef)
			}
			refPage.mu.Unlock()
		}
		if bytes > domain.ObservationCacheBytes && cachePage != nil {
			cachePage.mu.Lock()
			if base, ok := cachePage.baselines[oldestCache]; ok && base.used.Equal(cacheAt) {
				delete(cachePage.baselines, oldestCache)
			}
			cachePage.mu.Unlock()
		}
	}
}

func nodeJSON(ctx context.Context, node *nodeHandle, script string, args []any, out any) error {
	value, err := node.Context(ctx).Evaluate(rod.Eval(script, args...).ByPromise())
	if err != nil {
		return err
	}
	return value.Value.Unmarshal(out)
}

func frameJSON(ctx context.Context, p *pageState, doc frameDocument, script string, args []any, out any) error {
	client := targetSession{p.owner, doc.session, ctx}
	worldID, err := p.isolatedWorld(ctx, client, doc.frame, doc.world)
	if err != nil {
		return err
	}
	arguments := make([]*proto.RuntimeCallArgument, 0, len(args))
	for _, arg := range args {
		arguments = append(arguments, &proto.RuntimeCallArgument{Value: gson.New(arg)})
	}
	result, err := (proto.RuntimeCallFunctionOn{FunctionDeclaration: script, ExecutionContextID: worldID, Arguments: arguments, ReturnByValue: true, AwaitPromise: true}).Call(client)
	if err != nil && doc.world != 0 {
		worldID, err = p.isolatedWorld(ctx, client, doc.frame, 0)
		if err == nil {
			result, err = (proto.RuntimeCallFunctionOn{FunctionDeclaration: script, ExecutionContextID: worldID, Arguments: arguments, ReturnByValue: true, AwaitPromise: true}).Call(client)
		}
	}
	if err != nil {
		return err
	}
	if result.ExceptionDetails != nil {
		return failure("browser_action_failed", "The page could not be inspected.")
	}
	return result.Result.Value.Unmarshal(out)
}

type locatorInputKey struct{}
type locatorInput struct {
	page     *pageState
	node     locatedNode
	revision int
}

// Pointer samples and keystrokes check the cached epoch and exact backend node.
func checkLocatorDispatch(ctx context.Context) error {
	target, ok := ctx.Value(locatorInputKey{}).(locatorInput)
	if !ok {
		return nil
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	p := target.page
	p.mu.Lock()
	current, exists := p.documents[target.node.document.frame]
	changed := p.revision != target.revision || !exists || current.epoch != target.node.document.epoch || current.backend != target.node.document.backend || current.session != target.node.document.session
	p.mu.Unlock()
	if changed {
		return failure("stale_observation", "The page document changed before input. Observe again.")
	}
	node, err := target.node.element.Context(ctx).Describe(0, false)
	if err != nil {
		return err
	}
	if node.BackendNodeID != target.node.backend {
		return failure("stale_observation", "The target was replaced. Observe again.")
	}
	return nil
}

func checkLocatorDocument(ctx context.Context) error {
	target, ok := ctx.Value(locatorInputKey{}).(locatorInput)
	if !ok {
		return nil
	}
	if err := checkLocatorDispatch(ctx); err != nil {
		return err
	}
	return target.page.recheck(ctx, target.node)
}

// Convert an OOP target's local CDP point to the top page's input viewport.
func locatorPagePoint(ctx context.Context, x, y float64) (point, error) {
	target, ok := ctx.Value(locatorInputKey{}).(locatorInput)
	if !ok {
		return point{x, y}, nil
	}
	if err := checkLocatorDispatch(ctx); err != nil {
		return point{}, err
	}
	p, doc := target.page, target.node.document
	for depth := 0; doc.target != p.page.TargetID; depth++ {
		if depth >= domain.ObservationMaxFrameDepth {
			return point{}, failure("stale_observation", "The target frame chain exceeds its limit. Observe again.")
		}
		p.mu.Lock()
		root, exists := p.documents[proto.PageFrameID(doc.target)]
		parent, parentExists := p.documents[root.parent]
		p.mu.Unlock()
		if !exists || !parentExists {
			return point{}, failure("stale_observation", "The target frame's parent is unavailable. Observe again.")
		}
		if _, err := p.currentDocument(ctx, parent); err != nil {
			return point{}, err
		}
		owner, err := (proto.DOMGetFrameOwner{FrameID: root.frame}).Call(targetSession{p.owner, parent.session, ctx})
		if err != nil {
			return point{}, failure("stale_observation", "The target frame was replaced. Observe again.")
		}
		box, err := (proto.DOMGetBoxModel{BackendNodeID: owner.BackendNodeID}).Call(targetSession{p.owner, parent.session, ctx})
		if err != nil || box.Model == nil || len(box.Model.Content) != 8 {
			return point{}, failure("target_not_found", "The target frame has no visible layout.")
		}
		if _, err = p.currentDocument(ctx, root); err != nil {
			return point{}, err
		}
		var viewport struct{ Width, Height float64 }
		if err = frameJSON(ctx, p, root, `function(){return {width:innerWidth,height:innerHeight}}`, nil, &viewport); err != nil {
			return point{}, err
		}
		q := box.Model.Content
		if viewport.Width <= 0 || viewport.Height <= 0 || math.Abs(q[2]-q[0]-viewport.Width) > 1 || math.Abs(q[7]-q[1]-viewport.Height) > 1 || math.Abs(q[3]-q[1]) > 1 || math.Abs(q[6]-q[0]) > 1 || math.Abs(q[4]-q[2]) > 1 || math.Abs(q[5]-q[7]) > 1 {
			return point{}, failure("target_not_found", "The frame is scaled or transformed. Use an untransformed target.")
		}
		localX, localY := x, y
		x += q[0]
		y += q[1]
		element, err := p.documentObject(ctx, parent, owner.BackendNodeID)
		if err != nil {
			return point{}, err
		}
		var hit bool
		err = nodeJSON(ctx, element, `function(x,y){const r=this.getBoundingClientRect(),s=getComputedStyle(this);x+=r.left+parseFloat(s.borderLeftWidth||'0')+parseFloat(s.paddingLeft||'0');y+=r.top+parseFloat(s.borderTopWidth||'0')+parseFloat(s.paddingTop||'0');let e=document.elementFromPoint(x,y);while(e?.shadowRoot){const next=e.shadowRoot.elementFromPoint(x,y);if(!next||next===e)break;e=next}return e===this}`, []any{localX, localY}, &hit)
		_ = element.Release()
		if err != nil {
			return point{}, err
		}
		if !hit {
			return point{}, failure("target_not_found", "The target frame is covered or moved. Inspect it again.")
		}
		doc = parent
	}
	return point{x, y}, nil
}

// Node handles stay on the owning target session and never use Rod's context lookup or retry.
type nodeHandle struct {
	Object *proto.RuntimeRemoteObject
	client targetSession
	page   *rod.Page
}

func (n *nodeHandle) GetSessionID() proto.TargetSessionID { return n.client.id }
func (n *nodeHandle) GetContext() context.Context         { return n.client.ctx }
func (n *nodeHandle) Call(ctx context.Context, session, method string, params any) ([]byte, error) {
	return n.client.Call(ctx, session, method, params)
}
func (n *nodeHandle) Context(ctx context.Context) *nodeHandle {
	copy := *n
	copy.client.ctx = ctx
	return &copy
}
func (n *nodeHandle) Page() *rod.Page { copy := *n.page; copy.SessionID = n.client.id; return &copy }
func (n *nodeHandle) Release() error {
	return (proto.RuntimeReleaseObject{ObjectID: n.Object.ObjectID}).Call(n)
}
func (n *nodeHandle) Describe(depth int, pierce bool) (*proto.DOMNode, error) {
	result, err := (proto.DOMDescribeNode{ObjectID: n.Object.ObjectID, Depth: new(depth), Pierce: pierce}).Call(n)
	if err != nil {
		return nil, err
	}
	return result.Node, nil
}
func (n *nodeHandle) Shape() (*proto.DOMGetContentQuadsResult, error) {
	return (proto.DOMGetContentQuads{ObjectID: n.Object.ObjectID}).Call(n)
}
func (n *nodeHandle) SetFiles(files []string) error {
	return (proto.DOMSetFileInputFiles{ObjectID: n.Object.ObjectID, Files: files}).Call(n)
}
func (n *nodeHandle) Evaluate(opts *rod.EvalOptions) (*proto.RuntimeRemoteObject, error) {
	arguments := make([]*proto.RuntimeCallArgument, 0, len(opts.JSArgs))
	for _, arg := range opts.JSArgs {
		arguments = append(arguments, &proto.RuntimeCallArgument{Value: gson.New(arg)})
	}
	result, err := (proto.RuntimeCallFunctionOn{ObjectID: n.Object.ObjectID, FunctionDeclaration: "function(){return (" + opts.JS + ").apply(this,arguments)}", Arguments: arguments, ReturnByValue: opts.ByValue, AwaitPromise: opts.AwaitPromise, UserGesture: opts.UserGesture}).Call(n)
	if err != nil {
		return nil, err
	}
	if result.ExceptionDetails != nil {
		return nil, failure("browser_action_failed", "The page could not be inspected.")
	}
	return result.Result, nil
}
func (n *nodeHandle) ElementsByJS(opts *rod.EvalOptions) ([]*nodeHandle, error) {
	copy := *opts
	copy.ByValue = false
	array, err := n.Evaluate(&copy)
	if err != nil {
		return nil, err
	}
	defer (proto.RuntimeReleaseObject{ObjectID: array.ObjectID}).Call(n)
	if array.Subtype != proto.RuntimeRemoteObjectSubtypeArray {
		return nil, failure("browser_action_failed", "The page returned invalid elements.")
	}
	properties, err := (proto.RuntimeGetProperties{ObjectID: array.ObjectID, OwnProperties: true}).Call(n)
	if err != nil {
		return nil, err
	}
	elements := []*nodeHandle{}
	for _, property := range properties.Result {
		if _, err := strconv.Atoi(property.Name); err != nil {
			continue
		}
		if property.Value == nil || property.Value.Subtype != proto.RuntimeRemoteObjectSubtypeNode {
			for _, el := range elements {
				_ = el.Release()
			}
			return nil, failure("browser_action_failed", "The page returned an invalid element.")
		}
		elements = append(elements, &nodeHandle{Object: property.Value, client: n.client, page: n.page})
	}
	return elements, nil
}
func contextAcquisitionError(err error) error {
	if strings.Contains(strings.ToLower(err.Error()), "cannot find context with specified id") || strings.Contains(strings.ToLower(err.Error()), "cannot find context") || strings.Contains(strings.ToLower(err.Error()), "no node with given") {
		return failure("stale_observation", "The frame document changed. Observe again.")
	}
	return err
}

func pageJSON(ctx context.Context, page *rod.Page, script string, args []any, out any) error {
	client := page.Context(ctx)
	tree, err := (proto.PageGetFrameTree{}).Call(client)
	if err != nil {
		return err
	}
	world, err := (proto.PageCreateIsolatedWorld{FrameID: tree.FrameTree.Frame.ID, WorldName: "aperture-observation"}).Call(client)
	if err != nil {
		return contextAcquisitionError(err)
	}
	arguments := make([]*proto.RuntimeCallArgument, 0, len(args))
	for _, arg := range args {
		arguments = append(arguments, &proto.RuntimeCallArgument{Value: gson.New(arg)})
	}
	result, err := (proto.RuntimeCallFunctionOn{ExecutionContextID: world.ExecutionContextID, FunctionDeclaration: script, Arguments: arguments, ReturnByValue: true, AwaitPromise: true}).Call(client)
	if err != nil {
		return err
	}
	if result.ExceptionDetails != nil {
		return failure("browser_action_failed", "The page could not be inspected.")
	}
	return result.Result.Value.Unmarshal(out)
}
