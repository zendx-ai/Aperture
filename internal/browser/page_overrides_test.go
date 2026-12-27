package browser

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestLocalTestResponseEligibility(t *testing.T) {
	base := "https://test.example"
	if !offeredURL(base, base+"/index.html") {
		t.Fatal("direct script path not eligible")
	}
	for _, raw := range []string{base + ".invalid/file.js", "https://other.invalid/app.js", base + ":8443/", base + "/test?key=secret", base + "/#fragment", "https://person@test.example/"} {
		if offeredURL(base, raw) {
			t.Error("accepted an ambiguous address")
		}
	}
	event := func() *proto.FetchRequestPaused {
		return &proto.FetchRequestPaused{ResponseStatusCode: new(200), Request: &proto.NetworkRequest{Method: "GET"}, ResponseHeaders: []*proto.FetchHeaderEntry{
			{Name: "X-Aperture-Overrides", Value: "allow"}, {Name: "Cache-Control", Value: "private, no-store"},
			{Name: "content-type", Value: "text/javascript; charset=utf-8"}, {Name: "Content-Length", Value: "512"},
		}}
	}
	if n, ok := offeredResponse(event(), "script"); !ok || n != 512 {
		t.Fatal("eligible test script rejected")
	}
	if _, ok := offeredResponse(event(), "document"); ok {
		t.Fatal("MIME confusion")
	}
	for _, kind := range []string{"Set-Cookie", "Content-Disposition", "Content-Encoding", "Content-Range", "Transfer-Encoding", "Digest", "Signature", "WWW-Authenticate", "Content-Length", "X-Aperture-Overrides"} {
		e := event()
		e.ResponseHeaders = append(e.ResponseHeaders, &proto.FetchHeaderEntry{Name: kind, Value: "other"})
		if _, ok := offeredResponse(e, "script"); ok {
			t.Errorf("accepted header %s", kind)
		}
	}
	for _, key := range []string{"Cookie", "Authorization", "Proxy-Authorization", "Range"} {
		e := event()
		e.Request.Headers = proto.NetworkHeaders{key: {}}
		if _, ok := offeredResponse(e, "script"); ok {
			t.Errorf("accepted request %s", key)
		}
	}
	for _, edit := range []func(*proto.FetchRequestPaused){
		func(e *proto.FetchRequestPaused) { e.ResponseStatusCode = new(302) },
		func(e *proto.FetchRequestPaused) { e.Request.Method = "POST" },
		func(e *proto.FetchRequestPaused) { e.ResponseHeaders[0].Value = "deny" },
		func(e *proto.FetchRequestPaused) { e.ResponseHeaders[1].Value = "private" },
		func(e *proto.FetchRequestPaused) { e.ResponseHeaders[2].Value = "text/javascript; charset=utf-16" },
		func(e *proto.FetchRequestPaused) { e.ResponseHeaders[3].Value = "131073" },
		func(e *proto.FetchRequestPaused) { e.ResponseHeaders = e.ResponseHeaders[:3] },
	} {
		e := event()
		edit(e)
		if _, ok := offeredResponse(e, "script"); ok {
			t.Fatal("ineligible response passed")
		}
	}
}

func TestOverrideCatalogBoundaryAndExpiry(t *testing.T) {
	p := newPageOverrides("https://fixture.test")
	p.handoff(1)
	epoch := p.epoch
	raw := strings.Repeat("a", domain.MaxOverrideBytes)
	url := p.origin + "/script.js"
	if selected := p.observe(epoch, "script", url, &raw); selected != nil {
		t.Fatal("first sighting changed")
	}
	ask := func(in domain.PageOverrideInput) *domain.PageOverrideResult {
		t.Helper()
		res, e := p.command(1, in)
		if e != nil {
			t.Fatal(e)
		}
		return res
	}
	reject := func(in domain.PageOverrideInput) {
		t.Helper()
		if res, e := p.command(1, in); e == nil || res != nil {
			t.Fatal("unexpected acceptance")
		}
	}
	list := domain.PageOverrideInput{Operation: "list"}
	id := ask(list).Resources[0].ID
	reject(domain.PageOverrideInput{Operation: "preview", SourceID: id, Mode: "replace", Find: "a", Content: &raw})
	reject(domain.PageOverrideInput{Operation: "preview", SourceID: id, Mode: "map", Content: new("bad\x00body")})
	reject(domain.PageOverrideInput{Operation: "source", SourceID: id, Content: &raw})
	v := domain.PageOverrideInput{Operation: "preview", SourceID: id, Mode: "map", Content: new("reviewed")}
	expire := ask(v).Preview
	p.expires = time.Now().Add(-time.Second)
	reject(domain.PageOverrideInput{Operation: "enable", PreviewID: expire.ID})
	a, b := ask(v).Preview, ask(v).Preview
	reject(domain.PageOverrideInput{Operation: "enable", PreviewID: a.ID})
	b.After = "tampered"
	ask(domain.PageOverrideInput{Operation: "enable", PreviewID: b.ID})
	selected := p.observe(epoch, "script", url, &raw)
	if selected == nil || selected.replacement != "reviewed" {
		t.Fatal("client changed the approved snapshot")
	}
	if ask(list).Active != nil {
		t.Fatal("list included private edit")
	}
	if x := ask(domain.PageOverrideInput{Operation: "source", SourceID: id}); x.Active == nil || *x.Active != "reviewed" {
		t.Fatal("active version missing")
	}
	p.observe(epoch, "script", url, nil)
	if len(ask(list).Resources) != 0 {
		t.Fatal("revoked resource remained visible")
	}
	p.handoff(2)
	p.observe(epoch, "script", url, &raw)
	current, err := p.command(2, list)
	if err != nil || len(current.Resources) != 0 {
		t.Fatal("old response crossed the handoff")
	}
	reject(list)
}

func TestOverrideRevocationBeforeDispatch(t *testing.T) {
	for _, revoke := range []string{"disable", "clear", "handoff", "replace"} {
		t.Run(revoke, func(t *testing.T) {
			p := newPageOverrides("https://fixture.test")
			p.handoff(1)
			url := p.origin + "/demo.js"
			body := "original"
			p.observe(0, "script", url, &body)
			id := p.sources["script "+url].resource.ID
			run := func(in domain.PageOverrideInput) *domain.PageOverrideResult {
				t.Helper()
				result, err := p.command(1, in)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			activate := func() {
				prev := run(domain.PageOverrideInput{Operation: "preview", Mode: "map", SourceID: id, Content: new("approved")}).Preview
				run(domain.PageOverrideInput{Operation: "enable", PreviewID: prev.ID})
			}
			activate()
			picked := p.observe(0, "script", url, &body)
			if picked == nil {
				t.Fatal("edit not selected")
			}
			client := targetSession{ctx: t.Context(), browser: &running{sendCDP: func(string, string, any) func(context.Context) ([]byte, error) {
				t.Fatal("a revoked edit reached the transport")
				return nil
			}}}
			switch revoke {
			case "disable":
				run(domain.PageOverrideInput{Operation: "disable", SourceID: id})
			case "clear":
				run(domain.PageOverrideInput{Operation: "clear"})
			case "handoff":
				p.handoff(2)
			case "replace":
				activate()
			}
			if p.dispatch(client, proto.FetchFulfillRequest{}, picked) != nil {
				t.Fatal("stale activation")
			}
		})
	}
}

func TestUnverifiedResponseRevokesPreviousApproval(t *testing.T) {
	for _, situation := range []string{"busy", "expired", "full", "old controller"} {
		t.Run(situation, func(t *testing.T) {
			const origin = "https://test.example"
			policy, err := newLoadingController(&domain.PageLoading{OverrideOrigin: origin})
			if err != nil {
				t.Fatal(err)
			}
			p := policy.overrides
			p.handoff(1)
			url, body := origin+"/index.html", "original"
			key := offeredRequest{"tab", "request", url, "document"}
			if situation == "old controller" {
				p.admit(key)
				p.handoff(2)
			}
			p.observe(p.epoch, "document", url, &body)
			source := p.sources["document "+url]
			preview := domain.PageOverrideInput{Operation: "preview", Mode: "map", SourceID: source.resource.ID, Content: new("reviewed")}
			command := func(in domain.PageOverrideInput) *domain.PageOverrideResult {
				res, err := p.command(p.generation, in)
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			enable := command(preview).Preview
			command(domain.PageOverrideInput{Operation: "enable", PreviewID: enable.ID})
			command(preview)
			switch situation {
			case "busy":
				p.admit(key)
			case "expired":
				p.pending[key] = time.Now().Add(-time.Second)
			case "full":
				for n := range 512 {
					other := key
					other.network = proto.NetworkRequestID(fmt.Sprint(n))
					p.pending[other] = time.Now().Add(time.Minute)
				}
			}
			for range cap(policy.slots) {
				policy.slots <- struct{}{}
			}
			s := &running{loading: policy, sendCDP: func(_, method string, _ any) func(context.Context) ([]byte, error) {
				if method != "Fetch.continueRequest" {
					t.Fatal("unverified response modified")
				}
				return func(context.Context) ([]byte, error) { return nil, nil }
			}}
			s.targetSessions = map[proto.TargetSessionID]*coordinatedTarget{"tab": {included: true, info: &proto.TargetTargetInfo{TargetID: "tab", Type: "page"}}}
			e := &proto.FetchRequestPaused{NetworkID: key.network, FrameID: "tab", RequestID: "id", ResourceType: "Document", Request: &proto.NetworkRequest{URL: url, Method: "GET"}}
			if situation != "full" {
				e.ResponseStatusCode = new(200)
			}
			s.handleLoadingPause(targetSession{ctx: t.Context(), id: key.target, browser: s}, e, nil)
			if situation == "old controller" {
				if p.enabledCount() != 1 || p.preview == nil {
					t.Fatal("a late response revoked a new controller's edit")
				}
			} else if p.preview != nil || p.observe(p.epoch, "document", url, &body) != nil {
				t.Fatal("unverified resource retained its old approval")
			}
		})
	}
}

func TestSaturatedLoadingStillResolvesPauses(t *testing.T) {
	policy, err := newLoadingController(&domain.PageLoading{Images: "placeholder", BlockMedia: true, OverrideOrigin: "https://test.example"})
	if err != nil {
		t.Fatal(err)
	}
	for range cap(policy.slots) {
		policy.slots <- struct{}{}
	}
	s := &running{loading: policy}
	sent := make(chan string, 3)
	s.sendCDP = func(session, method string, params any) func(context.Context) ([]byte, error) {
		sent <- method
		return func(ctx context.Context) ([]byte, error) { <-ctx.Done(); return nil, ctx.Err() }
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, kind := range []proto.NetworkResourceType{"Image", "Media", "Script"} {
			e := &proto.FetchRequestPaused{RequestID: "test", ResourceType: kind, Request: &proto.NetworkRequest{URL: "https://test.example/asset", Method: "GET"}}
			if kind == "Script" {
				e.ResponseStatusCode = new(200)
			}
			s.handleLoadingPause(targetSession{browser: s, id: "tab", ctx: t.Context()}, e, nil)
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("coordinator blocked behind a slow response")
	}
	if len(sent) != 3 || <-sent != "Fetch.fulfillRequest" || <-sent != "Fetch.failRequest" || <-sent != "Fetch.continueRequest" || s.metrics.LoadingErrors != 3 {
		t.Fatal("overflow changed a rule or left a pause unresolved without reporting it")
	}
}

func TestUnrelatedScriptCannotRevokeOnOverload(t *testing.T) {
	for _, full := range []bool{false, true} {
		policy, err := newLoadingController(&domain.PageLoading{OverrideOrigin: "https://first.example"})
		if err != nil {
			t.Fatal(err)
		}
		p := policy.overrides
		script, body := p.origin+"/a.js", "approved script"
		p.observe(0, "script", script, &body)
		item := p.sources["script "+script]
		item.resource.Enabled = true
		p.preview = &domain.OverridePreview{SourceID: item.resource.ID}
		if full {
			for i := range 512 {
				p.pending[offeredRequest{network: proto.NetworkRequestID(fmt.Sprint(i))}] = time.Now().Add(time.Minute)
			}
		}
		for range cap(policy.slots) {
			policy.slots <- struct{}{}
		}
		s := &running{loading: policy, targetSessions: map[proto.TargetSessionID]*coordinatedTarget{
			"other": {included: true, info: &proto.TargetTargetInfo{TargetID: "frame", Type: "page", URL: "https://other.example/"}},
		}}
		s.sendCDP = func(_, method string, _ any) func(context.Context) ([]byte, error) {
			if method != "Fetch.continueRequest" {
				t.Fatal("modified other site's request")
			}
			return func(context.Context) ([]byte, error) { return nil, nil }
		}
		client := targetSession{ctx: t.Context(), id: "other", browser: s}
		e := &proto.FetchRequestPaused{NetworkID: "first", FrameID: "frame", RequestID: "asset", ResourceType: "Script", Request: &proto.NetworkRequest{URL: script, Method: "GET"}}
		s.handleLoadingPause(client, e, nil)
		e.ResponseStatusCode = new(200)
		s.handleLoadingPause(client, e, nil)
		if p.enabledCount() != 1 || p.preview == nil {
			t.Errorf("unrelated inclusion revoked first site (admissions full=%v)", full)
		}
	}
}
