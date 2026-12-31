package browser

import (
	"context"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/ysmood/gson"
)

// Only user-requested anonymous reads enter this path. Returning an inert
// result here never fulfills a live navigation or alters the profile cache.
func (r *Runtime) fetchPublic(parent context.Context, s *running, p *pageState, in domain.FetchInput, limit, timeout int) (domain.FetchResult, error) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(parent, time.Duration(timeout+500)*time.Millisecond)
	defer cancel()
	address, ok := captureAddress(in.URL, s.diagnosticRedactor(), s.captureHasProxyCredentials())
	if !ok || address != in.URL {
		return domain.FetchResult{}, failure("validation_error", "A public URL without credentials, query or fragment is required.")
	}
	if err := s.checkDialog(); err != nil {
		return domain.FetchResult{}, err
	}
	p.attachLocator(s)
	doc, err := p.topDocument(ctx)
	if err != nil {
		return domain.FetchResult{}, inspectionError(ctx, err)
	}
	origin, err := domain.CanonicalOrigin(address)
	if err != nil || doc.origin != origin || !s.evaluationOrigin(doc) || doc.loaderID == "" {
		return domain.FetchResult{}, failure("fetch_not_same_origin", "Public reads require the current page's HTTP(S) origin.")
	}
	loading := s.currentLoading()
	if loading != nil && loading.policy.Decide("fetch", "GET", address, origin).Action != "allow" {
		return domain.FetchResult{}, failure("fetch_failed", "The current page loading policy blocks this request.")
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		active, err := s.current("")
		if err != nil {
			return err
		}
		if active != p || loading != s.currentLoading() {
			return failure("stale_observation", "The active page or request policy changed.")
		}
		fresh, err := p.currentDocument(ctx, doc)
		if err != nil {
			return inspectionError(ctx, err)
		}
		if fresh.loaderID != doc.loaderID || fresh.origin != origin || !s.evaluationOrigin(fresh) {
			return failure("stale_observation", "The current document changed.")
		}
		return s.allowsURL(address)
	}
	key := publicKey(in.Partition, address, limit)
	result, err := r.publicReads.read(ctx, key, func(headers map[string]string) (publicReply, error) {
		if err := check(); err != nil {
			return publicReply{}, err
		}
		proof := newPublicProof(doc, address, headers)
		if !s.publicProof.CompareAndSwap(nil, proof) {
			return publicReply{}, failure("fetch_failed", "Another public read is still active.")
		}
		defer s.publicProof.CompareAndSwap(proof, nil)
		reply, err := s.readAnonymous(ctx, doc, address, limit, timeout, headers)
		if err != nil {
			return publicReply{}, err
		}
		verified := !reply.Truncated && proof.confirmed(ctx, reply.Status)
		if err := check(); err != nil {
			return publicReply{}, err
		}
		if verified {
			verified = s.allowsPublicRead(ctx, reply)
		}
		return publicReply{value: reply, verified: verified}, nil
	})
	if err != nil {
		return domain.FetchResult{}, err
	}
	if err := check(); err != nil {
		return domain.FetchResult{}, err
	}
	if result.CacheStatus != "bypass" && !s.allowsPublicRead(ctx, result) {
		return domain.FetchResult{}, failure("fetch_failed", "The response is no longer eligible for public reuse.")
	}
	result.DurationMS = int(time.Since(started).Milliseconds())
	return result, nil
}

func (s *running) allowsPublicRead(ctx context.Context, res domain.FetchResult) bool {
	redactor := s.diagnosticRedactor()
	if _, safe := captureAddress(res.URL, redactor, s.captureHasProxyCredentials()); !safe {
		return false
	}
	checkEncoded := s.captureHasProxyCredentials()
	safe := func(text string) bool {
		return redactor.AllowsEvidence(ctx, text) && (!checkEncoded || captureEncodedContentSafe(ctx, text, redactor))
	}
	for _, value := range res.Headers {
		if !safe(value) {
			return false
		}
	}
	return safe(res.Body)
}

// Keep the original browser transport, route, decoding and request rules.
// Running in a separate world keeps the site's fetch() and JSON hooks out of
// this result. Do not replay an interrupted request on a replacement document.
func (s *running) readAnonymous(ctx context.Context, doc frameDocument, address string, limit, timeout int, headers map[string]string) (domain.FetchResult, error) {
	request := proto.RuntimeCallFunctionOn{ExecutionContextID: doc.world, FunctionDeclaration: anonymousReadScript, ReturnByValue: true, AwaitPromise: true}
	for _, arg := range []any{address, limit, timeout, headers} {
		request.Arguments = append(request.Arguments, &proto.RuntimeCallArgument{Value: gson.New(arg)})
	}
	client := evaluationSession{targetSession{s, doc.session, ctx}}
	evaluated, err := request.Call(client)
	if err != nil {
		return domain.FetchResult{}, inspectionError(ctx, err)
	}
	var answer struct {
		Status    int               `json:"status"`
		Headers   map[string]string `json:"headers"`
		Body      string            `json:"body"`
		Truncated bool              `json:"truncated"`
		TimedOut  bool              `json:"timedOut"`
	}
	if evaluated == nil || evaluated.ExceptionDetails != nil || evaluated.Result == nil || evaluated.Result.Value.Unmarshal(&answer) != nil {
		return domain.FetchResult{}, failure("fetch_failed", "Could not read the public response.")
	}
	if answer.TimedOut {
		return domain.FetchResult{}, failure("browser_timeout", "Public read timed out.")
	}
	if answer.Status < 100 || answer.Status > 599 || len(answer.Body) > limit {
		return domain.FetchResult{}, failure("fetch_failed", "The anonymous request failed or was redirected.")
	}
	result := domain.FetchResult{URL: address, Status: answer.Status, Body: answer.Body, Bytes: len(answer.Body), Truncated: answer.Truncated, Headers: answer.Headers}
	measureFetch(&result)
	return result, nil
}

const anonymousReadScript = `async function (url, limit, timeout, headers) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeout);
  try {
    const target = new URL(url);
    if (target.origin !== location.origin || target.href !== url || navigator.serviceWorker?.controller) return {};
    const response = await fetch(url, {
      method: "GET", credentials: "omit", mode: "same-origin", redirect: "error",
      cache: "no-store", referrerPolicy: "no-referrer", headers: headers || {}, signal: controller.signal
    });
    if (response.type !== "basic" || response.url !== url || response.redirected || navigator.serviceWorker?.controller) return {};
    const metadata = {};
    for (const name of ["content-type", "cache-control", "date", "age", "vary", "etag", "last-modified", "content-encoding", "content-length", "expires"]) {
      const value = response.headers.get(name);
      if (value !== null) {
        if (value.length > 2048) { controller.abort(); return {}; }
        metadata[name] = value;
      }
    }
    const {text,truncated} = await (` + boundedFetchBody + `)(response,limit,true);
    return {status: response.status, headers: metadata, body: text, truncated};
  } catch (error) {
    return {timedOut: error?.name === "AbortError"};
  } finally { clearTimeout(timer); controller.abort(); }
}`
