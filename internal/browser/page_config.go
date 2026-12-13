package browser

import (
	"aperture/internal/domain"
	"context"
	"fmt"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"time"
)

type nativeIdentity struct {
	ua            string
	metadata      *proto.EmulationUserAgentMetadata
	probeTargetID proto.TargetTargetID
	capturedAt    string
}

func (s *running) probeNativeIdentity(parent context.Context) (*nativeIdentity, error) {
	browser := s.browser
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	request := s.newTarget()
	request.URL, request.Background, request.Focus = "chrome://version", true, new(false)
	created, err := request.Call(browser.Context(ctx))
	if err != nil {
		return nil, fmt.Errorf("probe target: %w", err)
	}
	s.mu.Lock()
	s.bootstrapTarget = created.TargetID
	s.mu.Unlock()
	close(s.bootstrapReady)
	target, err := s.waitTarget(ctx, created.TargetID)
	if err != nil {
		return nil, err
	}
	// Enable with the probe deadline before Rod retains a session-lifetime Page.
	if err = (proto.PageEnable{}).Call(targetSession{s, target.session, ctx}); err != nil {
		return nil, err
	}
	page, err := browser.PageFromTarget(created.TargetID)
	if err != nil {
		return nil, fmt.Errorf("probe attach: %w", err)
	}

	value, err := page.Context(ctx).Evaluate(rod.Eval(`async () => {const data=navigator.userAgentData;if(!data)return {ua:navigator.userAgent,metadata:null};const high=await data.getHighEntropyValues(['architecture','bitness','model','platformVersion','fullVersionList','wow64','uaFullVersion']);return {ua:navigator.userAgent,metadata:{...data.toJSON(),...high,fullVersion:high.uaFullVersion||''}}}`).ByPromise())
	if err != nil {
		return nil, fmt.Errorf("probe evaluate: %w", err)
	}
	var identity struct {
		UA       string                            `json:"ua"`
		Metadata *proto.EmulationUserAgentMetadata `json:"metadata"`
	}
	if err = value.Value.Unmarshal(&identity); err != nil || identity.UA == "" {
		return nil, failure("ENGINE_LAUNCH_FAILED", "The browser identity could not be read before locale setup.")
	}
	return &nativeIdentity{identity.UA, identity.Metadata, created.TargetID, now()}, nil
}
func sendPageConfig(c targetSession, in domain.RuntimeLaunch, identity *nativeIdentity, kind proto.TargetTargetInfoType) func(context.Context) error {
	var metrics, fetch func(context.Context) error
	if in.Profile.Engine == "fingerprint" && kind == "page" {
		view := in.Profile.Viewport
		if view.Width > 0 && view.Height > 0 {
			metrics = c.send(proto.EmulationSetDeviceMetricsOverride{Width: view.Width, Height: view.Height, DeviceScaleFactor: 1})
		}
	}
	ua := c.send(proto.EmulationSetUserAgentOverride{UserAgent: identity.ua, AcceptLanguage: in.Profile.Locale, UserAgentMetadata: identity.metadata})
	if !in.Profile.Engine.IsNative() && in.Proxy != nil && (in.Proxy.Username != "" || in.Proxy.Password != "") {
		fetch = c.send(proto.FetchEnable{HandleAuthRequests: true})
	}
	return func(ctx context.Context) error {
		var err error
		if metrics != nil {
			err = metrics(ctx)
		}
		if uaErr := ua(ctx); err == nil {
			err = uaErr
		}
		if fetch != nil {
			if fetchErr := fetch(ctx); fetchErr != nil && err == nil {
				return failure("PROXY_ERROR", "Proxy authentication could not be installed before traffic.")
			}
		}
		return err
	}
}
