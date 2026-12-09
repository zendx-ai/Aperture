//go:build darwin

package browser

import (
	"context"
	"encoding/json"
	"os/exec"
	"sync"
	"time"

	"aperture/internal/domain"
)

var hostDisplayCache struct {
	mu      sync.Mutex
	value   domain.DisplayConfiguration
	expires time.Time
}

func hostMainDisplay(parent context.Context) domain.DisplayConfiguration {
	hostDisplayCache.mu.Lock()
	if !hostDisplayCache.expires.IsZero() && time.Now().Before(hostDisplayCache.expires) {
		cached := hostDisplayCache.value
		hostDisplayCache.mu.Unlock()
		return cached
	}
	hostDisplayCache.mu.Unlock()

	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	// AppKit returns logical frame/work-area units; CoreGraphics returns the
	// display's physical pixels. Do not substitute either for the other.
	const script = `ObjC.import('AppKit');ObjC.import('CoreGraphics');const id=$.CGMainDisplayID(),screens=$.NSScreen.screens;let s;for(let i=0;i<screens.count;i++){const q=screens.objectAtIndex(i);if(ObjC.unwrap(q.deviceDescription.objectForKey('NSScreenNumber'))===id){s=q;break}}if(!s)throw Error('main display unavailable');const f=s.frame,v=s.visibleFrame;JSON.stringify({physical:{width:Math.round(f.size.width*s.backingScaleFactor),height:Math.round(f.size.height*s.backingScaleFactor)},scaleFactor:s.backingScaleFactor,workArea:{width:Math.round(v.size.width),height:Math.round(v.size.height)},left:Math.round(v.origin.x-f.origin.x),top:Math.round(f.origin.y+f.size.height-v.origin.y-v.size.height),source:'host'})`
	data, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script).Output()
	var d domain.DisplayConfiguration
	if err != nil || json.Unmarshal(data, &d) != nil || d.Physical.Width <= 0 || d.Physical.Height <= 0 || d.ScaleFactor < 0.5 || d.WorkArea.Width <= 0 || d.WorkArea.Height <= 0 {
		return defaultDisplay()
	}

	hostDisplayCache.mu.Lock()
	hostDisplayCache.value = d
	hostDisplayCache.expires = time.Now().Add(5 * time.Second)
	hostDisplayCache.mu.Unlock()
	return d
}
