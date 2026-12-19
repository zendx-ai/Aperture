package browser

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

type targetGuard struct {
	beforePress func(context.Context) error
	page        *pageState
	node        locatedNode
	revision    int
}

// Pointer entry can change the form. The check can also take long enough
// for the target to move, so hit testing and frame mapping must follow it.
func (g *targetGuard) validateClick(ctx context.Context) error {
	if g.beforePress == nil {
		return nil
	}
	return g.beforePress(ctx)
}

func newTargetGuard(p *pageState, node locatedNode, revision int) *targetGuard {
	return &targetGuard{page: p, node: node, revision: revision}
}

// Pointer samples and keystrokes check the cached epoch and exact backend node.
func (g *targetGuard) verifyCachedState(ctx context.Context) error {
	if g == nil {
		return nil
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	p := g.page
	p.mu.Lock()
	current, exists := p.documents[g.node.document.frame]
	changed := p.revision != g.revision || !exists || current.epoch != g.node.document.epoch || current.backend != g.node.document.backend || current.session != g.node.document.session
	p.mu.Unlock()
	if changed {
		return failure("stale_observation", "The page document changed before input. Observe again.")
	}
	return nil
}

func (g *targetGuard) verifyDispatch(ctx context.Context) error {
	if err := g.verifyCachedState(ctx); err != nil {
		return err
	}
	if g == nil {
		return nil
	}
	node, err := g.node.element.Context(ctx).Describe(0, false)
	if err != nil {
		return err
	}
	if node.BackendNodeID != g.node.backend {
		return failure("stale_observation", "The target was replaced. Observe again.")
	}
	return nil
}

func (g *targetGuard) verifyDocument(ctx context.Context) error {
	return g.verifyDocumentState(ctx, false)
}

func (g *targetGuard) verifyDocumentAndFocus(ctx context.Context) error {
	return g.verifyDocumentState(ctx, true)
}

func (g *targetGuard) verifyDocumentState(ctx context.Context, requireFocus bool) error {
	if g == nil {
		return nil
	}
	if err := checkContext(ctx); err != nil {
		return err
	}
	p := g.page
	doc := g.node.document
	p.mu.Lock()
	current, exists := p.documents[doc.frame]
	startCounter := p.documentCounter
	changed := p.revision != g.revision || !exists || current.epoch != doc.epoch || current.backend != doc.backend || current.session != doc.session
	p.mu.Unlock()
	if changed {
		return failure("stale_observation", "The page document changed before input. Observe again.")
	}
	if p.owner != nil && p.owner.sendCDP != nil && doc.world != 0 && doc.loaderID != "" && (domain.IsHumanInput(ctx) || p.permitsFrame(doc)) {
		client := targetSession{p.owner, doc.session, ctx}
		fn := `function(requireFocus){const docOk=globalThis.__apertureDoc===document&&(!globalThis.__apertureRoot||document.documentElement===globalThis.__apertureRoot);const elOk=this.isConnected&&this.ownerDocument===document;let focused=true;if(requireFocus){const root=this.getRootNode();const active=root.activeElement||document.activeElement;focused=active===this||this.contains(active)}return {docOk,elOk,focused}}`
		waitTree := p.owner.sendCDP(string(client.id), "Page.getFrameTree", proto.PageGetFrameTree{})
		waitNode := p.owner.sendCDP(string(client.id), "Runtime.callFunctionOn", proto.RuntimeCallFunctionOn{
			ObjectID:            g.node.element.Object.ObjectID,
			FunctionDeclaration: fn,
			Arguments:           []*proto.RuntimeCallArgument{{Value: gson.New(requireFocus)}},
			ReturnByValue:       true,
		})
		callCtx, cancelCall := context.WithTimeout(ctx, 2*time.Second)
		treeRaw, treeErr := waitTree(callCtx)
		nodeRaw, nodeErr := waitNode(callCtx)
		cancelCall()
		if err := checkContext(ctx); err != nil {
			return err
		}
		if treeErr == nil && nodeErr == nil {
			var tree proto.PageGetFrameTreeResult
			var callRes proto.RuntimeCallFunctionOnResult
			if json.Unmarshal(treeRaw, &tree) == nil && json.Unmarshal(nodeRaw, &callRes) == nil && callRes.ExceptionDetails == nil && callRes.Result != nil {
				var state struct {
					DocOk   bool `json:"docOk"`
					ElOk    bool `json:"elOk"`
					Focused bool `json:"focused"`
				}
				if callRes.Result.Value.Unmarshal(&state) == nil {
					metadata := findFrameMetadata(tree.FrameTree, doc.frame)
					if metadata != nil {
						effective := metadata.SecurityOrigin
						if canonical, e := domain.CanonicalOrigin(effective); e == nil {
							effective = canonical
						}
						candidate := frameDocument{frame: doc.frame, parent: doc.parent, path: doc.path, session: client.id, target: doc.target, origin: effective, url: metadata.URL, loaderID: metadata.LoaderID}
						if !domain.IsHumanInput(ctx) && !p.permitsFrame(candidate) {
							code := "frame_out_of_scope"
							if doc.parent == "" {
								code = "scope_violation"
							}
							return failure(code, "The target frame is outside allowedOrigins.")
						}
						if p.docCounter() == startCounter && doc.origin == effective && doc.loaderID == metadata.LoaderID && state.DocOk {
							if !state.ElOk {
								return failure("stale_observation", "The target was replaced. Observe again.")
							}
							if requireFocus && !state.Focused {
								return failure("STALE_OBSERVATION", "Input focus changed while selecting text.")
							}
							return checkContext(ctx)
						}
					}
				}
			}
		}
	}
	if err := g.verifyDispatch(ctx); err != nil {
		return err
	}
	if err := p.recheck(ctx, g.node); err != nil {
		return err
	}
	if requireFocus {
		if focused, err := actionElementFocused(ctx, g.node.element); err != nil {
			return err
		} else if !focused {
			return failure("STALE_OBSERVATION", "Input focus changed while selecting text.")
		}
	}
	return nil
}

// Convert an OOP target's local CDP point to the top page's input viewport.
func locatorPagePoint(ctx context.Context, guard *targetGuard, x, y float64) (point, error) {
	if guard == nil {
		return point{x, y}, nil
	}
	p, doc := guard.page, guard.node.document
	if doc.target == p.page.TargetID {
		return point{x, y}, nil
	}
	if err := guard.verifyDispatch(ctx); err != nil {
		return point{}, err
	}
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

// Recheck the exact press coordinate after mouse movement. Hover can move a
// layout or expose an overlay after the earlier actionability check.
func hitTestActionPoint(ctx context.Context, guard *targetGuard, x, y float64) error {
	return hitTestActionPointWithMetrics(ctx, guard, x, y, nil)
}

func hitTestActionPointWithMetrics(ctx context.Context, guard *targetGuard, x, y float64, metrics *proto.PageGetLayoutMetricsResult) error {
	if guard == nil {
		return failure("invalid_target", "Resolve a target before checking its input point.")
	}
	client := targetSession{guard.page.owner, guard.node.document.session, ctx}
	if metrics == nil {
		var err error
		// Quads use this CDP target's viewport, including for same-process child frames.
		metrics, err = (proto.PageGetLayoutMetrics{}).Call(client)
		if err != nil {
			return err
		}
	}
	if metrics.CSSLayoutViewport == nil {
		return failure("target_not_found", "The target viewport is unavailable. Inspect again.")
	}
	hit, err := (proto.DOMGetNodeForLocation{X: int(x) + metrics.CSSLayoutViewport.PageX, Y: int(y) + metrics.CSSLayoutViewport.PageY}).Call(client)
	if err != nil {
		return err
	}
	if hit.BackendNodeID == 0 {
		return failure("target_not_found", "The target was covered or moved. Inspect it again.")
	}
	if hit.FrameID != "" && hit.FrameID != guard.node.document.frame {
		return failure("target_not_found", "The target frame is covered or moved. Inspect it again.")
	}
	if hit.BackendNodeID == guard.node.backend {
		return nil
	}
	worldID := guard.node.document.world
	if worldID == 0 {
		world, err := (proto.PageCreateIsolatedWorld{FrameID: guard.node.document.frame, WorldName: "aperture-observation"}).Call(client)
		if err != nil {
			return err
		}
		worldID = world.ExecutionContextID
	}
	object, err := (proto.DOMResolveNode{BackendNodeID: hit.BackendNodeID, ExecutionContextID: worldID}).Call(client)
	if err != nil && guard.node.document.world != 0 {
		if world, worldErr := (proto.PageCreateIsolatedWorld{FrameID: guard.node.document.frame, WorldName: "aperture-observation"}).Call(client); worldErr == nil {
			object, err = (proto.DOMResolveNode{BackendNodeID: hit.BackendNodeID, ExecutionContextID: world.ExecutionContextID}).Call(client)
		}
	}
	if err != nil {
		return err
	}
	defer func() { guard.page.releaseObject(ctx, client, object.Object.ObjectID) }()
	result, err := (proto.RuntimeCallFunctionOn{ObjectID: guard.node.element.Object.ObjectID, FunctionDeclaration: `function(hit){return this===hit||this.contains(hit)}`, Arguments: []*proto.RuntimeCallArgument{{ObjectID: object.Object.ObjectID}}, ReturnByValue: true}).Call(client)
	if err != nil {
		return err
	}
	if result.ExceptionDetails != nil || !result.Result.Value.Bool() {
		return failure("target_not_found", "The target was covered or moved. Inspect it again.")
	}
	return nil
}
