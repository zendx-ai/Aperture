package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

func (r *Runtime) Evaluate(ctx context.Context, id string, input domain.EvaluateInput) (value domain.EvaluationResult, err error) {
	var releases objectReleases
	defer releases.wait(ctx, 250*time.Millisecond)
	dispatched := false
	defer func() {
		if err != nil {
			err = &dispatchError{err, dispatched}
		}
	}()
	if input.World == "" {
		input.World = domain.WorldIsolated
	}
	if input.TimeoutMS == 0 {
		input.TimeoutMS = 5000
	}
	if input.TimeoutMS < 1 || input.TimeoutMS > 30000 || input.Expression == "" || (input.World != domain.WorldIsolated && input.World != domain.WorldPage) {
		return value, failure("validation_error", "Provide an expression, isolated or page world, and timeoutMs from 1 to 30000.")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(input.TimeoutMS)*time.Millisecond+time.Second)
	defer cancel()
	s, err := r.get(id)
	if err != nil {
		return value, err
	}
	defer func() {
		if !dispatched {
			return
		}
		checking, done := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer done()
		if scopeErr := s.verifyScope(checking); scopeErr != nil {
			var coded interface{ CodeValue() string }
			if errors.As(scopeErr, &coded) && strings.EqualFold(coded.CodeValue(), "scope_violation") {
				err = scopeErr
			} else {
				value.ScopeVerification = "unverified"
			}
		}
	}()
	if err = s.verifyScope(ctx); err != nil {
		return value, err
	}
	p, err := s.current(input.PageID)
	if err != nil {
		return value, err
	}
	if err = s.checkDialog(); err != nil {
		return value, err
	}
	if s.hasRunOriginRestrictions() {
		if err = p.checkBlankEvaluation(ctx); err != nil {
			return value, err
		}
	}
	p.attachLocator(s)
	doc, err := p.topDocument(ctx)
	if err != nil {
		return value, err
	}
	for _, selector := range input.Frame {
		if !p.permitsFrame(doc) {
			return value, failure("frame_out_of_scope", "The target frame is outside allowedOrigins.")
		}
		element, _, e := p.queryUnique(ctx, doc, selector, "")
		if e != nil {
			return value, e
		}
		next, e := p.enterFrame(ctx, doc, element, append(doc.path, selector))
		_ = element.Release()
		if e != nil {
			return value, e
		}
		doc = next
	}
	if !s.evaluationOrigin(doc) {
		return value, evaluationScopeError(doc, "The evaluation frame has an unknown or disallowed security origin.")
	}
	client, _ := p.frameClient(ctx, doc.frame, doc.session)
	request := proto.RuntimeEvaluate{Expression: input.Expression, ObjectGroup: "aperture-evaluate-" + uuid.NewString(), AwaitPromise: true, Timeout: proto.RuntimeTimeDelta(input.TimeoutMS), ReturnByValue: false, ReplMode: false}
	if input.World == domain.WorldIsolated {
		world, e := (proto.PageCreateIsolatedWorld{FrameID: doc.frame, WorldName: fmt.Sprintf("aperture-evaluate-%d", doc.epoch)}).Call(client)
		if e != nil {
			return value, contextAcquisitionError(e)
		}
		request.ContextID = world.ExecutionContextID
	} else {
		if err = s.enableRuntime(ctx); err != nil {
			return value, err
		}
		request.UniqueContextID, err = s.pageExecutionContext(ctx, doc)
		if err != nil {
			return value, err
		}
		if err = verifyPageExecutionContext(client, doc, request.UniqueContextID); err != nil {
			return value, err
		}
	}
	if doc, err = p.currentDocument(ctx, doc); err != nil {
		return value, err
	}
	if !s.evaluationOrigin(doc) {
		return value, evaluationScopeError(doc, "The evaluation frame is outside allowedOrigins.")
	}
	if input.BeforeDispatch != nil {
		if err = input.BeforeDispatch(); err != nil {
			return value, err
		}
	}
	if err = ctx.Err(); err != nil {
		return value, err
	}
	defer func() {
		if !dispatched {
			return
		}
		checking, done := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer done()
		_, documentErr := p.currentDocument(checking, doc)
		var coded interface{ CodeValue() string }
		if documentErr != nil && (err == nil || errors.As(documentErr, &coded) && coded.CodeValue() == "stale_observation") {
			err = documentErr
		}
	}()
	defer func() {
		var coded interface{ CodeValue() string }
		if dispatched && (ctx.Err() != nil || errors.As(err, &coded) && coded.CodeValue() == "browser_timeout") {
			terminating, done := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
			defer done()
			_ = (proto.RuntimeTerminateExecution{}).Call(evaluationSession{targetSession{s, doc.session, terminating}})
		}
	}()
	calling, finish := context.WithTimeout(ctx, time.Duration(input.TimeoutMS)*time.Millisecond)
	defer finish()
	client.ctx = calling
	dispatched = true
	defer func() {
		if err == nil && ctx.Err() == nil {
			releases.send(client, request.ObjectGroup)
			return
		}
		releasing, done := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
		defer done()
		_ = (proto.RuntimeReleaseObjectGroup{ObjectGroup: request.ObjectGroup}).Call(evaluationSession{targetSession{s, doc.session, releasing}})
	}()
	result, e := request.Call(evaluationSession{client})
	if e == nil {
		e = calling.Err()
	}
	if e != nil {
		return value, evaluationCallError(ctx, e)
	}
	if result.ExceptionDetails != nil {
		return value, evaluationException(s, result.ExceptionDetails)
	}
	value, err = serializeEvaluationResult(client, s, result.Result)
	if err == nil {
		err = calling.Err()
	}
	if err != nil {
		return value, evaluationCallError(ctx, err)
	}
	return value, err
}
func (s *running) evaluationOrigin(doc frameDocument) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.runOrigins) == 0 || s.runOrigins[doc.origin]
}

func verifyPageExecutionContext(client targetSession, doc frameDocument, uniqueID string) error {
	result, err := (proto.RuntimeEvaluate{Expression: "this.document", UniqueContextID: uniqueID, ReturnByValue: false}).Call(client)
	if err != nil {
		return contextAcquisitionError(err)
	}
	if result.ExceptionDetails != nil || result.Result == nil || result.Result.ObjectID == "" {
		return failure("stale_observation", "The page execution context is unavailable. Observe again.")
	}
	defer releaseEvaluationObject(client, result.Result.ObjectID)
	node, err := (proto.DOMDescribeNode{ObjectID: result.Result.ObjectID}).Call(client)
	if err != nil {
		return contextAcquisitionError(err)
	}
	if node.Node == nil || node.Node.BackendNodeID != doc.backend {
		return failure("stale_observation", "The page execution context changed. Observe again.")
	}
	return nil
}

func releaseEvaluationObject(client targetSession, id proto.RuntimeRemoteObjectID) {
	ctx, done := context.WithTimeout(context.WithoutCancel(client.ctx), 250*time.Millisecond)
	defer done()
	client.ctx = ctx
	_ = (proto.RuntimeReleaseObject{ObjectID: id}).Call(evaluationSession{client})
}

func evaluationCallError(ctx context.Context, err error) error {
	if ctx.Err() == context.Canceled || errors.Is(err, context.Canceled) {
		return failure("action_interrupted", "Evaluation was interrupted. Inspect before retrying.")
	}
	lower := strings.ToLower(err.Error())
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded || strings.Contains(lower, "timed out") || strings.Contains(lower, "terminated") {
		return failure("browser_timeout", "Evaluation timed out. Inspect before retrying.")
	}
	return err
}

func evaluationException(s *running, detail *proto.RuntimeExceptionDetails) error {
	message := detail.Text
	if detail.Exception != nil && detail.Exception.Description != "" {
		message = detail.Exception.Description
	}
	redactor := s.diagnosticRedactor()
	return failure("evaluation_error", domain.DiagnosticTextLimit(redactor.Text(domain.DiagnosticTextLimit(message, redactor.PreviewLimit())), 2048))
}

func serializeEvaluationResult(client targetSession, s *running, object *proto.RuntimeRemoteObject) (domain.EvaluationResult, error) {
	value := domain.EvaluationResult{Type: "json"}
	invalid := func() (domain.EvaluationResult, error) {
		return value, failure("serialization_error", "The evaluation result cannot be serialized. Return a JSON value.")
	}
	if object == nil {
		return invalid()
	}
	var text string
	switch object.Type {
	case proto.RuntimeRemoteObjectTypeUndefined:
		value.Type = "undefined"
		return value, nil
	case proto.RuntimeRemoteObjectTypeBigint:
		value.Type = "bigint"
		encoded, err := json.Marshal(strings.TrimSuffix(string(object.UnserializableValue), "n"))
		if err != nil {
			return invalid()
		}
		text = string(encoded)
	case proto.RuntimeRemoteObjectTypeString, proto.RuntimeRemoteObjectTypeBoolean, proto.RuntimeRemoteObjectTypeNumber:
		if object.Type == proto.RuntimeRemoteObjectTypeNumber && object.UnserializableValue == "-0" {
			text = "0"
			break
		}
		if object.UnserializableValue != "" {
			return invalid()
		}
		encoded, err := object.Value.MarshalJSON()
		if err != nil {
			return invalid()
		}
		text = string(encoded)
	case proto.RuntimeRemoteObjectTypeObject:
		if object.Subtype == proto.RuntimeRemoteObjectSubtypeNull {
			text = "null"
			break
		}
		if object.ObjectID == "" {
			return invalid()
		}
		result, err := (proto.RuntimeCallFunctionOn{ObjectID: object.ObjectID, FunctionDeclaration: boundedEvaluation, ReturnByValue: true, AwaitPromise: true}).Call(evaluationSession{client})
		if err != nil {
			return value, err
		}
		if result.ExceptionDetails != nil {
			return value, evaluationException(s, result.ExceptionDetails)
		}
		var envelope struct {
			Text               string
			Bytes              int
			SerializationError bool
		}
		if result.Result == nil || result.Result.Value.Unmarshal(&envelope) != nil || envelope.SerializationError || envelope.Bytes < len(envelope.Text) {
			return invalid()
		}
		text, value.Bytes = envelope.Text, envelope.Bytes
	default:
		return invalid()
	}
	if value.Bytes == 0 {
		value.Bytes = len(text)
	}
	if value.Bytes > 64<<10 {
		value.Truncated, value.Preview = true, domain.DiagnosticTextLimit(text, 2048)
	} else if json.Valid([]byte(text)) {
		value.Value = json.RawMessage(text)
	} else {
		return invalid()
	}
	return value, nil
}

// Object serialization is bounded before transport; primitive values arrive over
// CDP in full and are capped here only before publishing the command result.
const boundedEvaluation = `function(){
 try {
  const text=JSON.stringify(this);
  if(text===undefined)return {serializationError:true};
  const encoded=new TextEncoder().encode(text);
  if(encoded.length<=65536)return {text,bytes:encoded.length};
  const prefix=new TextDecoder().decode(encoded.subarray(0,65537),{stream:true});
  return {text:prefix,bytes:encoded.length};
 }catch{return {serializationError:true}}
}`

// Setup calls have a two-second coordinator budget; evaluation uses its requested deadline.
type evaluationSession struct{ targetSession }

func (c evaluationSession) Call(ctx context.Context, session, method string, params any) ([]byte, error) {
	return c.browser.browser.Call(ctx, session, method, params)
}
