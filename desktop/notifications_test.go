package desktop

import (
	"context"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"os/exec"
	"testing"
	"time"
)

func TestNotificationsRequireBundleIdentifier(t *testing.T) {
	registered := 0
	register := func(*notifications.NotificationService) { registered++ }
	if registerNotifications("", register) || registered != 0 {
		t.Fatal("unbundled service registered")
	}
	if !registerNotifications("app.aperture.browser", register) || registered != 1 {
		t.Fatal("packaged service not registered")
	}
}

func TestNotificationSettingsUsesNativeTransportForHTTPWindow(t *testing.T) {
	fixture := `
const listeners = new Map();
const calls = [];
let nativeReady = false;
const queuedReplies = [];
globalThis.window = {
  addEventListener: (name, callback) => listeners.set(name, callback),
  _wails: {invoke: (message) => {
    calls.push(message);
    if(message === 'wails:runtime:ready') { nativeReady = true; queuedReplies.splice(0).forEach((reply) => reply()); return; }
    const operation = message.split(':').at(-1);
    const reply = () => queueMicrotask(() => listeners.get('aperture:notifications:result')({detail: {operation, permission: {state:'allowed'}}}));
    if(nativeReady) reply(); else queuedReplies.push(reply);
  }},
};
`
	checks := `
if(calls.some((call) => call.includes('aperture:notifications:request'))) throw new Error('Permission was requested at startup');
const status = await Promise.race([window.apertureNotifications.status(), new Promise((_,reject) => setTimeout(() => reject(new Error('Native replies remained queued without runtime readiness')),100))]);
const permissionCalls = calls.filter((call) => call.includes('aperture:notifications:'));
if(status.state !== 'allowed' || permissionCalls[0] !== 'wails:event:emit:aperture:notifications:status') throw new Error('HTTP-hosted Settings cannot read native permission');
const requested = await window.apertureNotifications.request();
if(requested.state !== 'allowed' || calls.at(-1) !== 'wails:event:emit:aperture:notifications:request') throw new Error('Settings cannot request permission through native transport');
`
	if output, err := exec.Command("node", "--input-type=module", "-e", fixture+desktopNotificationBridge+checks).CombinedOutput(); err != nil {
		t.Fatalf("notification settings bridge: %v\n%s", err, output)
	}
}

func TestAttentionNotificationsUseNewIDsAndCoalesce(t *testing.T) {
	var sent []notifications.NotificationOptions
	p := attentionPoller{send: func(n notifications.NotificationOptions) error { sent = append(sent, n); return nil }}
	if err := p.poll([]string{"run:old"}, false, true); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 0 {
		t.Fatal("startup resent existing attention")
	}
	p.poll([]string{"run:old", "session:a", "operation:b"}, false, true)
	if len(sent) != 1 || sent[0].Body != "2 new items need your attention." || sent[0].Data["attentionId"] != "session:a" {
		t.Fatalf("not coalesced: %+v", sent)
	}
	p.poll([]string{"session:a"}, false, true)
	p.poll([]string{"run:old", "session:a", "operation:b"}, false, true)
	if len(sent) != 2 {
		t.Fatal("re-entering attention did not notify")
	}
	p.poll([]string{"run:focused"}, true, true)
	p.poll([]string{"run:focused"}, false, true)
	p.poll([]string{"run:disabled"}, false, false)
	p.poll([]string{"run:disabled"}, false, true)
	if len(sent) != 2 {
		t.Fatal("focused or unauthorized attention was replayed")
	}
	p.poll([]string{"run:new"}, false, true)
	if len(sent) != 3 {
		t.Fatal("new ID did not notify at equal count")
	}
}

type pollingNative struct {
	allowed bool
	checks  int
}

func (n *pollingNative) ServiceStartup(context.Context, application.ServiceOptions) error { return nil }
func (n *pollingNative) ServiceShutdown() error                                           { return nil }
func (n *pollingNative) CheckNotificationAuthorization() (bool, error) {
	n.checks++
	return n.allowed, nil
}
func (n *pollingNative) RequestNotificationAuthorization() (bool, error)          { return n.allowed, nil }
func (n *pollingNative) SendNotification(notifications.NotificationOptions) error { return nil }
func TestAttentionPollingSkipsInactiveWindowAndPermission(t *testing.T) {
	for _, test := range []struct {
		name             string
		focused, allowed bool
	}{{"focused", true, true}, {"denied", false, false}} {
		t.Run(test.name, func(t *testing.T) {
			native := &pollingNative{allowed: test.allowed}
			bridge := &NotificationBridge{native: native, active: true}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			reads := 0
			pollAttention(ctx, func(context.Context) ([]string, error) { reads++; return nil, nil }, func() bool { return test.focused }, bridge)
			if reads != 0 {
				t.Fatalf("inactive polling read attention %d times", reads)
			}
		})
	}
}

func TestAttentionPollingWakesOnChannelAndStopsOnClosedWake(t *testing.T) {
	native := &pollingNative{allowed: true}
	bridge := &NotificationBridge{native: native, active: true}
	focus := make(chan struct{}, 1)
	eventWake := make(chan struct{}, 1)
	done := make(chan struct{})
	reads := make(chan int, 8)
	count := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer close(done)
		pollAttention(ctx, func(context.Context) ([]string, error) {
			count++
			select {
			case reads <- count:
			default:
			}
			return nil, nil
		}, func() bool { return false }, bridge, focus, eventWake)
	}()

	select {
	case <-reads:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for initial attention poll")
	}
	eventWake <- struct{}{}
	select {
	case <-reads:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event-wake attention poll")
	}
	close(eventWake) // closing wake must not busy-loop or panic
	time.Sleep(30 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("pollAttention did not stop cleanly")
	}
}
