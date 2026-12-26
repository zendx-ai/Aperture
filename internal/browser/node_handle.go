package browser

import (
	"context"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

// V8 assigns items returned by Runtime.getProperties to the queried
// object's group. Queue one release per frame as soon as its last handle
// is consumed, and drain all replies before returning to the caller.
type objectReleases []func(context.Context) error

func (q *objectReleases) send(client targetSession, group string) {
	*q = append(*q, client.send(proto.RuntimeReleaseObjectGroup{ObjectGroup: group}))
}

func (q *objectReleases) wait(ctx context.Context, timeout time.Duration) {
	if len(*q) == 0 {
		return
	}
	releasing, done := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer done()
	for _, wait := range *q {
		_ = wait(releasing)
	}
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
	return n.evaluateGrouped(opts, "")
}

func (n *nodeHandle) evaluateGrouped(opts *rod.EvalOptions, group string) (*proto.RuntimeRemoteObject, error) {
	arguments := make([]*proto.RuntimeCallArgument, 0, len(opts.JSArgs))
	for _, arg := range opts.JSArgs {
		arguments = append(arguments, &proto.RuntimeCallArgument{Value: gson.New(arg)})
	}
	result, err := (proto.RuntimeCallFunctionOn{ObjectGroup: group, ObjectID: n.Object.ObjectID, FunctionDeclaration: "function(){return (" + opts.JS + ").apply(this,arguments)}", Arguments: arguments, ReturnByValue: opts.ByValue, AwaitPromise: opts.AwaitPromise, UserGesture: opts.UserGesture}).Call(n)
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
	return collectNodeArray(n.client.ctx, n, array)
}

func collectNodeArray(ctx context.Context, clientNode *nodeHandle, array *proto.RuntimeRemoteObject) ([]*nodeHandle, error) {
	n := clientNode.Context(ctx)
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
		elements = append(elements, &nodeHandle{Object: property.Value, client: clientNode.client, page: clientNode.page})
	}
	return elements, nil
}

func nodeJSON(ctx context.Context, node *nodeHandle, script string, args []any, out any) error {
	value, err := node.Context(ctx).Evaluate(rod.Eval(script, args...).ByPromise())
	if err != nil {
		return err
	}
	return value.Value.Unmarshal(out)
}

func (p *pageState) evalOnDocument(ctx context.Context, doc frameDocument, script string, args []any, byValue bool) (*proto.RuntimeRemoteObject, targetSession, error) {
	return p.evalDocumentGrouped(ctx, doc, script, args, byValue, "")
}

func (p *pageState) evalDocumentGrouped(ctx context.Context, doc frameDocument, script string, args []any, byValue bool, group string) (*proto.RuntimeRemoteObject, targetSession, error) {
	client := targetSession{p.owner, doc.session, ctx}
	worldID, err := p.isolatedWorld(ctx, client, doc.frame, doc.world)
	if err != nil {
		return nil, client, contextAcquisitionError(err)
	}
	arguments := make([]*proto.RuntimeCallArgument, 0, len(args))
	for _, arg := range args {
		arguments = append(arguments, &proto.RuntimeCallArgument{Value: gson.New(arg)})
	}
	request := proto.RuntimeCallFunctionOn{FunctionDeclaration: script, ExecutionContextID: worldID, Arguments: arguments, ReturnByValue: byValue, AwaitPromise: true, ObjectGroup: group}
	result, err := request.Call(client)
	if err != nil && doc.world != 0 {
		fresh, docErr := p.currentDocument(ctx, doc)
		if docErr != nil {
			return nil, client, docErr
		}
		if !domain.IsHumanInput(ctx) && !p.permitsFrame(fresh) {
			return nil, client, failure("frame_out_of_scope", "The target frame is outside allowedOrigins.")
		}
		doc = fresh
		worldID, err = p.isolatedWorld(ctx, client, doc.frame, 0)
		if err == nil {
			request.ExecutionContextID = worldID
			result, err = request.Call(client)
		}
	}
	if err != nil {
		return nil, client, contextAcquisitionError(err)
	}
	if worldID != doc.world {
		p.mu.Lock()
		if cur, ok := p.documents[doc.frame]; ok && cur.session == doc.session && cur.epoch == doc.epoch {
			cur.world = worldID
			p.documents[doc.frame] = cur
		}
		p.mu.Unlock()
	}
	if result.ExceptionDetails != nil {
		return nil, client, failure("browser_action_failed", "The page could not be inspected.")
	}
	return result.Result, client, nil
}

func frameJSON(ctx context.Context, p *pageState, doc frameDocument, script string, args []any, out any) error {
	result, _, err := p.evalOnDocument(ctx, doc, script, args, true)
	if err != nil {
		return err
	}
	return result.Value.Unmarshal(out)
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

func contextAcquisitionError(err error) error {
	if strings.Contains(strings.ToLower(err.Error()), "cannot find context with specified id") || strings.Contains(strings.ToLower(err.Error()), "cannot find context") || strings.Contains(strings.ToLower(err.Error()), "no node with given") {
		return failure("stale_observation", "The frame document changed. Observe again.")
	}
	return err
}
