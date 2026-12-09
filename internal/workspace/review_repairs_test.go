package workspace_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestProxyCredentialsAreRedactedAndRequireAnExplicitServerChangeChoice(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	created := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{
		"name":      "Private proxy",
		"proxyLine": "http://saved-user:saved-password@proxy-one.test:8080",
	})}, human).Data.Profile
	if created == nil || created.ProxyID == nil {
		t.Fatalf("profile did not reference saved proxy: %+v", created)
	}
	publicJSON, err := json.Marshal(created)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(publicJSON), "saved-user") || strings.Contains(string(publicJSON), "saved-password") {
		t.Fatalf("public profile exposed proxy credentials: %s", publicJSON)
	}

	kept := run(t, w, domain.Command{Type: "profile.update", ProfileID: created.ID, Input: raw(map[string]any{
		"name": "Kept proxy",
	})}, human).Data.Profile
	if kept == nil || kept.ProxyID == nil || *kept.ProxyID != *created.ProxyID {
		t.Fatalf("unrelated profile update did not keep proxyId: %+v", kept)
	}
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: created.ID}, human).Data.Session
	if len(browser.launches) != 1 || browser.launches[0].Proxy == nil || browser.launches[0].Proxy.Username != "saved-user" || browser.launches[0].Proxy.Password != "saved-password" {
		t.Fatalf("runtime did not receive kept credentials: %+v", browser.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.ID}, human)

	cleared := run(t, w, domain.Command{Type: "profile.update", ProfileID: created.ID, Input: raw(map[string]any{
		"proxyId": nil,
	})}, human).Data.Profile
	if cleared == nil || cleared.ProxyID != nil {
		t.Fatalf("explicit proxyId clear failed: %+v", cleared)
	}
	started = run(t, w, domain.Command{Type: "session.start", ProfileID: created.ID}, human).Data.Session
	if len(browser.launches) != 2 || browser.launches[1].Proxy != nil {
		t.Fatalf("runtime received proxy after explicit clear: %+v", browser.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.ID}, human)

	replaced := run(t, w, domain.Command{Type: "profile.update", ProfileID: created.ID, Input: raw(map[string]any{
		"proxyLine": "http://next-user:next-password@proxy-three.test:8080",
	})}, human).Data.Profile
	if replaced == nil || replaced.ProxyID == nil || *replaced.ProxyID == *created.ProxyID {
		t.Fatalf("replacement proxy was not linked: %+v", replaced)
	}
	started = run(t, w, domain.Command{Type: "session.start", ProfileID: created.ID}, human).Data.Session
	if len(browser.launches) != 3 || browser.launches[2].Proxy == nil || browser.launches[2].Proxy.Username != "next-user" || browser.launches[2].Proxy.Password != "next-password" {
		t.Fatalf("runtime did not receive replacement credentials: %+v", browser.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.ID}, human)

	if _, err = w.Execute(context.Background(), domain.Command{
		Type:    "proxy.update",
		ProxyID: *replaced.ProxyID,
		Input:   raw(map[string]any{"scheme": "https"}),
	}, human); code(err) != "proxy_credentials_required" {
		t.Fatalf("endpoint scheme change without credential decision returned %v", err)
	}
	clearedProxy := run(t, w, domain.Command{
		Type:    "proxy.update",
		ProxyID: *replaced.ProxyID,
		Input:   raw(map[string]any{"scheme": "https", "clearCredentials": true}),
	}, human).Data.Proxy
	if clearedProxy == nil || clearedProxy.Scheme != "https" || clearedProxy.Revision != 2 || clearedProxy.HasUsername || clearedProxy.HasPassword {
		t.Fatalf("proxy.update did not clear credentials and bump revision: %+v", clearedProxy)
	}
}

func TestWebsiteRulePreconditionRejectsAStaleReplacement(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	initial := []domain.InputRule{{Hostname: "example.test", Mode: "natural"}}
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": initial})}, human)
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{
		"inputRules": []domain.InputRule{{Hostname: "other.test", Mode: "instant"}},
	})}, human)

	_, err = w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: raw(map[string]any{
		"expectedInputRules": initial,
		"inputRules":         []domain.InputRule{{Hostname: "third.test", Mode: "natural"}},
		"maxSessions":        7,
	})}, human)
	var conflict *workspace.Error
	if !errors.As(err, &conflict) || conflict.Code != "settings_conflict" || conflict.StatusCode != 409 || conflict.Message != "Website rules changed elsewhere; review and save again." {
		t.Fatalf("stale rules returned %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Settings.MaxSessions == 7 || len(state.Settings.InputRules) != 1 || state.Settings.InputRules[0].Hostname != "other.test" {
		t.Fatalf("conflicting replacement partially saved: %+v", state.Settings)
	}

	updated := run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{
		"expectedInputRules": []domain.InputRule{{Hostname: "https://OTHER.test/path", Mode: "instant"}},
		"inputRules":         []domain.InputRule{{Hostname: "third.test", Mode: "natural"}},
	})}, human)
	if len(updated.State.Settings.InputRules) != 1 || updated.State.Settings.InputRules[0].Hostname != "third.test" {
		t.Fatalf("matching normalized precondition did not save: %+v", updated.State.Settings.InputRules)
	}
}
