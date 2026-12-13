package browser

import (
	"context"
	"encoding/json"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func (p *pageState) resolve(ctx context.Context, locator domain.Locator) (locatedNode, error) {
	if err := locator.Validate(); err != nil {
		return locatedNode{}, failure("validation_error", err.Error())
	}
	if locator.Ref != "" {
		p.mu.Lock()
		node, exists := p.nodes[locator.Ref]
		staleEpoch := false
		if exists {
			if cur, ok := p.documents[node.document.frame]; ok && cur.epoch != node.document.epoch {
				staleEpoch = true
			} else {
				node.used = time.Now()
				p.nodes[locator.Ref] = node
			}
		}
		p.mu.Unlock()
		if !exists {
			return locatedNode{}, failure("stale_observation", "The reference expired. Observe again.")
		}
		if staleEpoch {
			return locatedNode{}, failure("stale_observation", "The frame document changed. Observe again.")
		}
		if !domain.IsHumanInput(ctx) && !p.permitsFrame(node.document) {
			code := "frame_out_of_scope"
			if node.document.parent == "" {
				code = "scope_violation"
			}
			return locatedNode{}, failure(code, "The target frame is outside allowedOrigins.")
		}
		element, err := p.documentObject(ctx, node.document, node.backend)
		if err != nil {
			return locatedNode{}, err
		}
		checkedDoc, err := p.recheckDocument(ctx, locatedNode{element: element, document: node.document, backend: node.backend})
		if err != nil {
			_ = element.Release()
			return locatedNode{}, err
		}
		return locatedNode{element: element, document: checkedDoc, backend: node.backend}, nil
	}
	doc, _, err := p.resolveDocument(ctx, locator.Frames, locator.Shadow, nil)
	if err != nil {
		return locatedNode{}, err
	}
	element, _, err := p.queryUnique(ctx, doc, locator.Selector, locator.Shadow)
	if err != nil {
		return locatedNode{}, err
	}
	node, err := element.Context(ctx).Describe(0, false)
	if err != nil {
		_ = element.Release()
		return locatedNode{}, err
	}
	checkedDoc, err := p.currentDocument(ctx, doc)
	if err != nil {
		_ = element.Release()
		return locatedNode{}, err
	}
	return locatedNode{element: element, document: checkedDoc, backend: node.BackendNodeID}, nil
}

func (p *pageState) query(ctx context.Context, doc frameDocument, selector, shadow string) ([]*nodeHandle, error) {
	array, client, err := p.evalOnDocument(ctx, doc, `function(selector,pierce){`+jsQuery+`return query(document,selector,pierce)}`, []any{selector, shadow == "open"}, false)
	if err != nil {
		return nil, err
	}
	root := &nodeHandle{client: client, page: p.page}
	return collectNodeArray(ctx, root, array)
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
	result, client, err := p.evalOnDocument(ctx, doc, `function(selector,pierce){`+jsQuery+`
   const matches=query(document,selector,pierce);
   if(matches.length!==1) return matches.length;
   const el=matches[0];
   return el.isConnected&&el.ownerDocument===document ? el : 0
 }`, []any{selector, shadow == "open"}, false)
	if err != nil {
		return nil, 0, err
	}
	if result.Subtype == proto.RuntimeRemoteObjectSubtypeNode {
		return &nodeHandle{Object: result, client: client, page: p.page}, 1, nil
	}
	if result.Type != proto.RuntimeRemoteObjectTypeNumber {
		p.releaseObject(ctx, client, result.ObjectID)
		return nil, 0, failure("browser_action_failed", "The page returned an invalid element.")
	}
	count := result.Value.Int()
	if count == 0 {
		return nil, 0, failure("target_not_found", "The locator did not match an element.")
	}
	return nil, count, failure("target_ambiguous", "The locator matched several elements. Use a unique selector.")
}

func (p *pageState) recheck(ctx context.Context, node locatedNode) error {
	_, err := p.recheckDocument(ctx, node)
	return err
}

func (p *pageState) recheckDocument(ctx context.Context, node locatedNode) (frameDocument, error) {
	current, err := p.currentDocument(ctx, node.document)
	if err != nil {
		return current, err
	}
	result, err := (proto.RuntimeCallFunctionOn{ObjectID: node.element.Object.ObjectID, FunctionDeclaration: `function(){return this.isConnected&&this.ownerDocument===document}`, ReturnByValue: true}).Call(node.element.Context(ctx))
	if err != nil {
		return current, err
	}
	if result.ExceptionDetails != nil {
		return current, failure("browser_action_failed", "The page could not be inspected.")
	}
	if result.Result == nil || !result.Result.Value.Bool() {
		return current, failure("stale_observation", "The target was replaced. Observe again.")
	}
	return current, nil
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

func (p *pageState) releaseObject(ctx context.Context, client targetSession, id proto.RuntimeRemoteObjectID) {
	if id == "" {
		return
	}
	_ = (proto.RuntimeReleaseObject{ObjectID: id}).Call(client)
}
