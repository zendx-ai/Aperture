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
		"name": "Private proxy",
		"proxy": map[string]any{
			"server": "http://proxy-one.test:8080", "username": "saved-user", "password": "saved-password",
		},
	})}, human).Data.Profile
	if created == nil || created.Proxy == nil || !created.Proxy.HasUsername || !created.Proxy.HasPassword {
		t.Fatalf("public profile did not report saved credentials: %+v", created)
	}
	publicJSON, err := json.Marshal(created)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(publicJSON), "saved-user") || strings.Contains(string(publicJSON), "saved-password") {
		t.Fatalf("public profile exposed proxy credentials: %s", publicJSON)
	}

	kept := run(t, w, domain.Command{Type: "profile.update", ProfileID: created.ID, Input: raw(map[string]any{
		"proxy": map[string]any{"server": "http://proxy-one.test:8080"},
	})}, human).Data.Profile
	if kept == nil || kept.Proxy == nil || !kept.Proxy.HasUsername || !kept.Proxy.HasPassword {
		t.Fatalf("same-server update did not keep credentials: %+v", kept)
	}
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: created.ID}, human).Data.Session
	if len(browser.launches) != 1 || browser.launches[0].Proxy == nil || browser.launches[0].Proxy.Username != "saved-user" || browser.launches[0].Proxy.Password != "saved-password" {
		t.Fatalf("runtime did not receive kept credentials: %+v", browser.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.ID}, human)

	_, err = w.Execute(context.Background(), domain.Command{Type: "profile.update", ProfileID: created.ID, Input: raw(map[string]any{
		"proxy": map[string]any{"server": "http://proxy-two.test:8080"},
	})}, human)
	if code(err) != "proxy_credentials_required" {
		t.Fatalf("server change without a credential choice returned %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Profiles[0].Proxy == nil || state.Profiles[0].Proxy.Server != "http://proxy-one.test:8080" {
		t.Fatalf("rejected server change mutated the profile: %+v", state.Profiles[0].Proxy)
	}

	cleared := run(t, w, domain.Command{Type: "profile.update", ProfileID: created.ID, Input: raw(map[string]any{
		"proxy": map[string]any{
			"server": "http://proxy-two.test:8080", "username": "", "password": "",
		},
	})}, human).Data.Profile
	if cleared == nil || cleared.Proxy == nil || cleared.Proxy.HasUsername || cleared.Proxy.HasPassword {
		t.Fatalf("explicit no-credentials choice was not saved: %+v", cleared)
	}
	started = run(t, w, domain.Command{Type: "session.start", ProfileID: created.ID}, human).Data.Session
	if len(browser.launches) != 2 || browser.launches[1].Proxy == nil || browser.launches[1].Proxy.Username != "" || browser.launches[1].Proxy.Password != "" {
		t.Fatalf("runtime received credentials after explicit clear: %+v", browser.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.ID}, human)

	replaced := run(t, w, domain.Command{Type: "profile.update", ProfileID: created.ID, Input: raw(map[string]any{
		"proxy": map[string]any{
			"server": "http://proxy-three.test:8080", "username": "next-user", "password": "next-password",
		},
	})}, human).Data.Profile
	if replaced == nil || replaced.Proxy == nil || !replaced.Proxy.HasUsername || !replaced.Proxy.HasPassword {
		t.Fatalf("replacement credentials were not saved: %+v", replaced)
	}
	started = run(t, w, domain.Command{Type: "session.start", ProfileID: created.ID}, human).Data.Session
	if len(browser.launches) != 3 || browser.launches[2].Proxy == nil || browser.launches[2].Proxy.Username != "next-user" || browser.launches[2].Proxy.Password != "next-password" {
		t.Fatalf("runtime did not receive replacement credentials: %+v", browser.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: started.ID}, human)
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
