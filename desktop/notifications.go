package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

func registerNotifications(bundleID string, register func(*notifications.NotificationService)) bool {
	if bundleID == "" {
		log.Print("desktop notifications unavailable: this process has no bundle identifier")
		return false
	}
	register(notifications.New())
	return true
}

type NotificationPermission struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type notificationNative interface {
	ServiceStartup(context.Context, application.ServiceOptions) error
	ServiceShutdown() error
	CheckNotificationAuthorization() (bool, error)
	RequestNotificationAuthorization() (bool, error)
	SendNotification(notifications.NotificationOptions) error
}

// Startup failures disable notifications without preventing the workspace from opening.
type NotificationBridge struct {
	native notificationNative
	mu     sync.Mutex
	active bool
}

func (b *NotificationBridge) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	err := b.native.ServiceStartup(ctx, options)
	b.mu.Lock()
	b.active = err == nil
	b.mu.Unlock()
	if err != nil {
		log.Print("desktop notifications unavailable: service initialization failed")
	}
	return nil
}

func (b *NotificationBridge) ServiceShutdown() error {
	b.mu.Lock()
	active := b.active
	b.active = false
	b.mu.Unlock()
	if active {
		if err := b.native.ServiceShutdown(); err != nil {
			log.Print("desktop notifications shutdown failed")
		}
	}
	return nil
}

func (b *NotificationBridge) permission(request bool) NotificationPermission {
	b.mu.Lock()
	active := b.active
	b.mu.Unlock()
	if !active {
		return NotificationPermission{State: "unavailable", Message: "Notifications are unavailable in this desktop build."}
	}
	var allowed bool
	var err error
	if request {
		allowed, err = b.native.RequestNotificationAuthorization()
	} else {
		allowed, err = b.native.CheckNotificationAuthorization()
	}
	if err != nil {
		return NotificationPermission{State: "unavailable", Message: "Notification permission could not be checked. Try again."}
	}
	if allowed {
		return NotificationPermission{State: "allowed"}
	}
	return NotificationPermission{State: "not_allowed"}
}

func (b *NotificationBridge) Status() NotificationPermission  { return b.permission(false) }
func (b *NotificationBridge) Request() NotificationPermission { return b.permission(true) }

type attentionPoller struct {
	seen map[string]bool
	send func(notifications.NotificationOptions) error
}

func (p *attentionPoller) poll(ids []string, focused, allowed bool) error {
	first := p.seen == nil
	if first {
		p.seen = map[string]bool{}
	}
	newIDs := []string{}
	current := map[string]bool{}
	for _, id := range ids {
		current[id] = true
		if !p.seen[id] {
			newIDs = append(newIDs, id)
		}
	}
	p.seen = current
	if first || focused || !allowed || len(newIDs) == 0 {
		return nil
	}
	body := "A new item needs your attention."
	if len(newIDs) > 1 {
		body = fmt.Sprintf("%d new items need your attention.", len(newIDs))
	}
	return p.send(notifications.NotificationOptions{ID: newIDs[0], Title: "Aperture needs attention", Body: body, Data: map[string]interface{}{"attentionId": newIDs[0]}, ThreadID: "aperture-attention"})
}

func pollAttention(ctx context.Context, read func(context.Context) ([]string, error), focused func() bool, bridge *NotificationBridge, wakes ...<-chan struct{}) {
	p := attentionPoller{send: bridge.native.SendNotification}
	var changes <-chan struct{}
	var eventWakes <-chan struct{}
	if len(wakes) > 0 {
		changes = wakes[0]
	}
	if len(wakes) > 1 {
		eventWakes = wakes[1]
	}
	pollInterval := 2 * time.Second
	if eventWakes != nil {
		pollInterval = 15 * time.Second
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	var checked time.Time
	allowed, active, lastFocused := false, false, focused()
	checkPermission := true
	for {
		isFocused := focused()
		if checkPermission || isFocused != lastFocused || time.Since(checked) >= time.Minute {
			allowed = bridge.Status().State == "allowed"
			checked = time.Now()
			checkPermission = false
		}
		eligible := allowed && !isFocused
		if eligible != active {
			p.seen = nil
			active = eligible
		}
		lastFocused = isFocused
		if eligible {
			ids, err := read(ctx)
			if err == nil {
				if err := p.poll(ids, false, true); err != nil {
					log.Print("desktop attention notification could not be delivered")
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case _, ok := <-eventWakes:
			if !ok {
				eventWakes = nil
			}
		case _, ok := <-changes:
			if !ok {
				changes = nil
			} else {
				checkPermission = true
			}
		}
	}
}

// The shell loads an HTTP URL, so relative Wails runtime imports would reach the API server.
const desktopNotificationBridge = `(()=>{
  const pending=new Map();
  let resolveReady;
  const ready=new Promise(resolve=>{resolveReady=resolve});
  function initialize(){
    const runtime=window._wails;
    if(typeof runtime?.invoke!=='function'){setTimeout(initialize,30);return;}
    runtime.dispatchWailsEvent=runtime.dispatchWailsEvent||((event)=>window.dispatchEvent(new CustomEvent(event.name,{detail:event.data})));
    runtime.invoke('wails:runtime:ready');resolveReady();
  }
  initialize();
  window.addEventListener('aperture:notifications:result',event=>{
    const reply=event.detail;
    const entry=pending.get(reply?.operation);
    if(!entry)return;
    clearTimeout(entry.timer);pending.delete(reply.operation);entry.resolve(reply.permission);
  });
  function call(operation){
    const current=pending.get(operation);if(current)return current.promise;
    let resolve,reject;
    const promise=new Promise((yes,no)=>{resolve=yes;reject=no});
    const timer=setTimeout(()=>{pending.delete(operation);reject(new Error('Notification permission timed out.'))},operation==='request'?185000:20000);
    pending.set(operation,{promise,resolve,reject,timer});
    ready.then(()=>{
      if(!pending.has(operation))return;
      try{window._wails.invoke('wails:event:emit:aperture:notifications:'+operation)}
      catch(error){clearTimeout(timer);pending.delete(operation);reject(error)}
    });
    return promise;
  }
  window.apertureNotifications={status:()=>call('status'),request:()=>call('request')};
})();`

func installNotificationPermissionHandlers(app *application.App, window *application.WebviewWindow, bridge *NotificationBridge) {
	for _, operation := range []string{"status", "request"} {
		app.Event.On("aperture:notifications:"+operation, func(event *application.CustomEvent) {
			if event.Sender != window.Name() {
				return
			}
			var permission NotificationPermission
			if operation == "request" {
				permission = bridge.Request()
			} else {
				permission = bridge.Status()
			}
			encoded, _ := json.Marshal(struct {
				Operation  string                 `json:"operation"`
				Permission NotificationPermission `json:"permission"`
			}{operation, permission})
			window.ExecJS("window.dispatchEvent(new CustomEvent('aperture:notifications:result',{detail:" + string(encoded) + "}));")
		})
	}
}
