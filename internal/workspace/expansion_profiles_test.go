package workspace_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestSavedProfilesRejectModeAndDisposable(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "saved"})}, human).Data.Profile
	for _, field := range []string{"mode", "disposable"} {
		_, e = w.Execute(context.Background(), domain.Command{Type: "profile.update", ProfileID: p.ID, Input: raw(map[string]any{field: map[string]any{"mode": "quick", "disposable": true}[field]})}, agent)
		if code(e) != "validation_error" {
			t.Fatalf("%s accepted: %v", field, e)
		}
	}
}
func TestQuickKeepSurvivesStop(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	for _, keep := range []bool{false, true} {
		q := run(t, w, domain.Command{Type: "session.quick"}, human)
		if keep {
			run(t, w, domain.Command{Type: "profile.keep", ProfileID: q.Data.Session.ProfileID, Name: "Saved identity", RequestID: "keep-1"}, agent)
		}
		result := run(t, w, domain.Command{Type: "session.stop", SessionID: q.Data.Session.ID}, human)
		if len(result.State.Profiles) != map[bool]int{false: 0, true: 1}[keep] {
			t.Fatalf("keep=%v profiles: %+v", keep, result.State.Profiles)
		}
		if keep && result.State.Profiles[0].Name != "Saved identity" {
			t.Fatal("name not saved")
		}
	}
}
func TestProxyLineFormatsAndSaveRejections(t *testing.T) {
	b := newFake()
	dir := t.TempDir()
	w, e := workspace.New(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	for _, server := range []string{"http://user:pass@proxy.test:8080", "user:pass@proxy.test:8080", "proxy.test:8080:user:pass"} {
		p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "proxy", "proxyLine": server})}, human).Data.Profile
		q := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human)
		got := b.launches[len(b.launches)-1].Proxy
		if got.Server != "http://proxy.test:8080" || got.Username != "user" || got.Password != "pass" {
			t.Fatalf("%s: %+v", server, got)
		}
		public, _ := json.Marshal(q)
		if strings.Contains(string(public), `"pass"`) {
			t.Fatal("credentials exposed")
		}
		run(t, w, domain.Command{Type: "session.stop", SessionID: q.Data.Session.ID}, human)
	}
	for _, tc := range []struct {
		input map[string]any
		want  string
	}{
		{map[string]any{"name": "proxy-ok", "engine": "fingerprint", "proxyLine": "socks5://user:pass@proxy.test:1080"}, ""},
		{map[string]any{"name": "bad", "proxyId": "x", "proxyLine": "http://user:pass@proxy.test:8080"}, "validation_error"},
	} {
		_, e = w.Execute(context.Background(), domain.Command{Type: "profile.create", Input: raw(tc.input)}, human)
		if tc.want == "" {
			if e != nil {
				t.Fatalf("expected save to accept worker SOCKS5, got %v", e)
			}
		} else if code(e) != tc.want {
			t.Fatalf("save code %s: %v", tc.want, e)
		}
	}
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "used"})}, human).Data.Profile
	if e = os.WriteFile(filepath.Join(dir, "profiles", p.ID, ".aperture-engine.json"), []byte(`{"schema":1,"family":"regular","keychainMode":"system"}`), 0600); e != nil {
		t.Fatal(e)
	}
	_, e = w.Execute(context.Background(), domain.Command{Type: "profile.update", ProfileID: p.ID, Input: raw(map[string]any{"engine": "fingerprint"})}, human)
	if code(e) != "engine_policy_invalid" {
		t.Fatalf("engine changed: %v", e)
	}
}

type stoppingQuickBrowser struct {
	*fakeBrowser
	once             sync.Once
	entered, release chan struct{}
}

func (b *stoppingQuickBrowser) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	b.once.Do(func() { close(b.entered); <-b.release })
	return nil, nil
}
func TestKeepRacingStopNeverKeepsDeletedIdentity(t *testing.T) {
	b := &stoppingQuickBrowser{fakeBrowser: newFake(), entered: make(chan struct{}), release: make(chan struct{})}
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	q := run(t, w, domain.Command{Type: "session.quick"}, human)
	stopped := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "session.stop", SessionID: q.Data.Session.ID}, human)
		stopped <- e
	}()
	<-b.entered
	kept := make(chan error, 1)
	go func() {
		_, e := w.Execute(context.Background(), domain.Command{Type: "profile.keep", ProfileID: q.Data.Session.ProfileID, Name: "Saved", RequestID: "racing"}, agent)
		kept <- e
	}()

	select {
	case e := <-kept:
		if code(e) != "profile_not_found" {
			close(b.release)
			t.Fatalf("kept stopping identity: %v", e)
		}
	case <-time.After(time.Second):
		close(b.release)
		<-stopped
		<-kept
		t.Fatal("Keep waited for Stop instead of rejecting the already stopping identity")
	}
	close(b.release)
	if e := <-stopped; e != nil {
		t.Fatal(e)
	}
	state, e := w.State(context.Background())
	if e != nil || len(state.Profiles) != 0 {
		t.Fatalf("partial keep: %+v %v", state.Profiles, e)
	}
}

type failingQuickBrowser struct {
	*fakeBrowser
	launched chan string
	release  chan struct{}
}

func (b *failingQuickBrowser) Launch(_ context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.launched <- in.Profile.ID
	<-b.release
	return domain.RuntimeSessionInfo{}, errors.New("launch failed")
}
func TestKeepRacingFailedQuickLaunchRetainsSuccessfulKeep(t *testing.T) {
	for n := 0; n < 20; n++ {
		b := &failingQuickBrowser{fakeBrowser: newFake(), launched: make(chan string, 1), release: make(chan struct{})}
		w, e := workspace.New(t.TempDir(), b)
		if e != nil {
			t.Fatal(e)
		}
		launched := make(chan error, 1)
		go func() {
			_, e := w.Execute(context.Background(), domain.Command{Type: "session.quick"}, human)
			launched <- e
		}()
		id := <-b.launched
		kept := make(chan error, 1)
		go func() {
			_, e := w.Execute(context.Background(), domain.Command{Type: "profile.keep", ProfileID: id, Name: "Retained", RequestID: "keep-failure"}, human)
			kept <- e
		}()
		close(b.release)
		if e := <-launched; e == nil {
			t.Fatal("launch unexpectedly succeeded")
		}
		keepErr := <-kept
		state, e := w.State(context.Background())
		if e != nil {
			t.Fatal(e)
		}
		if keepErr == nil {
			if len(state.Profiles) != 1 || state.Profiles[0].Name != "Retained" || state.Profiles[0].Disposable {
				t.Fatalf("successful Keep was deleted: %+v", state.Profiles)
			}
		} else if code(keepErr) != "profile_not_found" {
			t.Fatalf("unexpected Keep failure: %v", keepErr)
		}
		w.Close()
	}
}

func TestKeepRejectsAlreadySavedProfile(t *testing.T) {
	w, e := workspace.New(t.TempDir(), newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Saved"})}, human).Data.Profile
	run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human)
	_, e = w.Execute(context.Background(), domain.Command{Type: "profile.keep", ProfileID: p.ID, Name: "Bypass", RequestID: "saved-keep"}, human)
	if code(e) != "invalid_action" || e.Error() != "This profile is already saved; use profile.update to rename it." {
		t.Fatalf("saved profile accepted Keep: %v", e)
	}
	state, e := w.State(context.Background())
	if e != nil || state.Profiles[0].Name != "Saved" {
		t.Fatalf("saved profile renamed: %+v %v", state.Profiles, e)
	}
}

func TestProxyLinesWithCredentialDelimiters(t *testing.T) {
	b := newFake()
	w, e := workspace.New(t.TempDir(), b)
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	for _, line := range []string{"proxy.test:8080:user:abc@evil.example", "proxy.test:8080:user:abc:def@evil.example", "user:abc:def@proxy.test:8080", "proxy.test:8080:user:abc://evil.example"} {
		p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Proxy", "proxyLine": line})}, human).Data.Profile
		session := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
		got := b.launches[len(b.launches)-1].Proxy
		password := map[string]string{"proxy.test:8080:user:abc@evil.example": "abc@evil.example", "proxy.test:8080:user:abc:def@evil.example": "abc:def@evil.example", "user:abc:def@proxy.test:8080": "abc:def", "proxy.test:8080:user:abc://evil.example": "abc://evil.example"}[line]
		if got.Server != "http://proxy.test:8080" || got.Username != "user" || got.Password != password {
			t.Fatalf("proxy line redirected or changed credentials: %+v", got)
		}
		run(t, w, domain.Command{Type: "session.stop", SessionID: session.ID}, human)
	}
	for _, line := range []string{"proxy.test:8080:user:abc@other.test:9000", "proxy.test:0:user:pass", "user:pass@proxy.test:65536", "proxy.test:noport:user:pass", "user:pass@proxy.test"} {
		_, e = w.Execute(context.Background(), domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Invalid", "proxyLine": line})}, human)
		if code(e) != "validation_error" {
			t.Fatalf("ambiguous or invalid line %q accepted: %v", line, e)
		}
		if line == "proxy.test:8080:user:abc@other.test:9000" && !strings.Contains(e.Error(), "URL") {
			t.Fatalf("ambiguity needs URL guidance: %v", e)
		}
	}
}

func TestUnsupportedProxySchemeLaunchUsesSaveCode(t *testing.T) {
	runtime := browser.New(t.TempDir())
	defer runtime.Close()
	_, err := runtime.Launch(context.Background(), domain.RuntimeLaunch{SessionID: "unsupported", Profile: domain.Profile{Engine: "fingerprint"}, Proxy: &domain.RuntimeProxy{Server: "ftp://proxy.test:21"}})
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || strings.ToLower(coded.CodeValue()) != "proxy_error" {
		t.Fatalf("unexpected error for invalid proxy scheme: %v", err)
	}
	if err := domain.EngineKind("fingerprint").AcceptsProxy("socks5", true); err != nil {
		t.Fatalf("worker engine should accept authenticated SOCKS5 via local relay: %v", err)
	}
}

func TestRecoveryRemovesOrphanedDisposableProfilesOnly(t *testing.T) {
	dir := t.TempDir()
	w, e := workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	saved := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Saved"})}, human).Data.Profile
	orphan := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Interrupted Quick"})}, human).Data.Profile
	w.Close()
	db, e := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`UPDATE documents SET data=json_set(data,'$.disposable',json('true')) WHERE kind='profile' AND id=?`, orphan.ID)
	if e != nil {
		t.Fatal(e)
	}
	db.Close()
	w, e = workspace.New(dir, newFake())
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	state, e := w.State(context.Background())
	if e != nil || len(state.Profiles) != 1 || state.Profiles[0].ID != saved.ID {
		t.Fatalf("orphan survived recovery or saved identity lost: %+v %v", state.Profiles, e)
	}
	if _, e := os.Stat(filepath.Join(dir, "profiles", orphan.ID)); !os.IsNotExist(e) {
		t.Fatalf("orphan browser state retained: %v", e)
	}
}
