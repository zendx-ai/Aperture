package browser

import (
	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

func configurePage(page *rod.Page, in domain.RuntimeLaunch) error {
	view := in.Profile.Viewport
	if view.Width > 0 && view.Height > 0 {
		if e := page.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: view.Width, Height: view.Height, DeviceScaleFactor: 1, Mobile: false}); e != nil {
			return e
		}
	}
	if in.Profile.Locale != "" {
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
