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
}

func probeNativeIdentity(parent context.Context, browser *rod.Browser) (*nativeIdentity, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	created, err := (proto.TargetCreateTarget{URL: "about:blank", Background: true}).Call(browser.Context(ctx))
	if err != nil {
		return nil, fmt.Errorf("probe target: %w", err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_, _ = (proto.TargetCloseTarget{TargetID: created.TargetID}).Call(browser.Context(cleanup))
	}()
	page, err := browser.Context(ctx).PageFromTarget(created.TargetID)
	if err != nil {
		return nil, fmt.Errorf("probe attach: %w", err)
	}
	if err = page.Context(ctx).Navigate("chrome://version"); err != nil {
		return nil, fmt.Errorf("probe navigate: %w", err)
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
	return &nativeIdentity{identity.UA, identity.Metadata, created.TargetID}, nil
}
func configurePage(ctx context.Context, page *rod.Page, in domain.RuntimeLaunch, identity *nativeIdentity) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	page = page.Context(ctx)
	view := in.Profile.Viewport
	if view.Width > 0 && view.Height > 0 {
		if e := page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: view.Width, Height: view.Height, DeviceScaleFactor: 1, Mobile: false}); e != nil {
			return e
		}
	}
	if in.Profile.Locale != "" {
		if identity != nil {
			if e := (proto.EmulationSetUserAgentOverride{UserAgent: identity.ua, AcceptLanguage: in.Profile.Locale, UserAgentMetadata: identity.metadata}).Call(page); e != nil {
				return e
			}
		}
		if e := (proto.EmulationSetLocaleOverride{Locale: in.Profile.Locale}).Call(page); e != nil {
			return e
		}
	}
	if in.Profile.Timezone != "" {
		if e := (proto.EmulationSetTimezoneOverride{TimezoneID: in.Profile.Timezone}).Call(page); e != nil {
			return e
		}
	}
	if in.Proxy != nil && (in.Proxy.Username != "" || in.Proxy.Password != "") {
		if e := (proto.FetchEnable{HandleAuthRequests: true}).Call(page); e != nil {
			return e
		}
	}
	return nil
}
