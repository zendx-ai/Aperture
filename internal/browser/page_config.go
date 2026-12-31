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
	platform      string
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
	// The cold browser can still be loading its internal page. Bound this
	// handshake separately from live calls and keep the overall probe deadline.
	enabling, done := context.WithTimeout(ctx, 8*time.Second)
	_, err = browser.Call(enabling, string(target.session), (proto.PageEnable{}).ProtoReq(), proto.PageEnable{})
	done()
	if err != nil {
		return nil, err
	}
	page, err := browser.PageFromTarget(created.TargetID)
	if err != nil {
		return nil, fmt.Errorf("probe attach: %w", err)
	}

	value, err := page.Context(ctx).Evaluate(rod.Eval(`async () => {const data=navigator.userAgentData;const platform=String(navigator.platform||'');if(!data)return {ua:navigator.userAgent,platform,metadata:null};const high=await data.getHighEntropyValues(['architecture','bitness','model','platformVersion','fullVersionList','wow64','uaFullVersion']);return {ua:navigator.userAgent,platform,metadata:{...data.toJSON(),...high,fullVersion:high.uaFullVersion||''}}}`).ByPromise())
	if err != nil {
		return nil, fmt.Errorf("probe evaluate: %w", err)
	}
	var identity struct {
		UA       string                            `json:"ua"`
		Platform string                            `json:"platform"`
		Metadata *proto.EmulationUserAgentMetadata `json:"metadata"`
	}
	if err = value.Value.Unmarshal(&identity); err != nil || identity.UA == "" {
		return nil, failure("ENGINE_LAUNCH_FAILED", "The browser identity could not be read before locale setup.")
	}
	return &nativeIdentity{identity.UA, identity.Platform, identity.Metadata, created.TargetID, now()}, nil
}
func resolveIdentityUA(identity *nativeIdentity) (string, string, *proto.EmulationUserAgentMetadata) {
	if identity == nil {
		return "", "", nil
	}
	return identity.ua, identity.platform, identity.metadata
}

func sendHardwareConcurrencyOverride(c targetSession, profile domain.Profile) func(context.Context) error {
	if domain.EngineOwnsField(profile.Engine, domain.FieldHardwareConcurrency) {
		return nil
	}
	if !profile.Engine.IsNative() || profile.EffectiveHardwareMode() != domain.HardwareSameClass {
		return nil
	}
	send := c.send(proto.EmulationSetHardwareConcurrencyOverride{HardwareConcurrency: sameClassHardwareConcurrency(profile.Seed)})
	return func(ctx context.Context) error {
		if err := send(ctx); err != nil {
			return &identityError{err, "hardware_concurrency", "override_failed"}
		}
		return nil
	}
}

func sendPageConfig(c targetSession, in domain.RuntimeLaunch, identity *nativeIdentity, kind proto.TargetTargetInfoType) func(context.Context) error {
	var metrics func(context.Context) error
	if in.Profile.Engine == domain.EngineLinuxWorker && kind == "page" && !domain.EngineOwnsField(in.Profile.Engine, domain.FieldScreenMetrics) {
		view := in.Profile.Viewport
		if view.Width > 0 && view.Height > 0 {
			metrics = c.send(proto.EmulationSetDeviceMetricsOverride{Width: view.Width, Height: view.Height, DeviceScaleFactor: 1})
		}
	}
	concurrency := sendHardwareConcurrencyOverride(c, in.Profile)
	var ua func(context.Context) error
	if !domain.EngineOwnsField(in.Profile.Engine, domain.FieldUA) {
		uaString, platform, metadata := resolveIdentityUA(identity)
		ua = c.send(proto.EmulationSetUserAgentOverride{UserAgent: uaString, AcceptLanguage: in.Profile.Locale, Platform: platform, UserAgentMetadata: metadata})
	}
	return func(ctx context.Context) error {
		var err error
		if metrics != nil {
			err = metrics(ctx)
		}
		if concurrency != nil {
			if hcErr := concurrency(ctx); err == nil {
				err = hcErr
			}
		}
		if ua != nil {
			if uaErr := ua(ctx); err == nil {
				err = uaErr
			}
		}
		return err
	}
}
