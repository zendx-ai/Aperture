package workspace_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestFreshWorkspaceUsesFastInputWithoutReplacingSavedChoices(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Settings.DefaultInteraction != "instant" {
		t.Fatalf("fresh default: %s", state.Settings.DefaultInteraction)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Fast by default"})}, human).Data.Profile
	if profile.Interaction != "instant" {
		t.Fatalf("fresh profile: %s", profile.Interaction)
	}
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"defaultInteraction": "natural"})}, human)
	run(t, w, domain.Command{Type: "profile.update", ProfileID: profile.ID, Input: raw(map[string]any{"interaction": "natural"})}, human)
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err = w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if state.Settings.DefaultInteraction != "natural" || state.Profiles[0].Interaction != "natural" {
		t.Fatal("saved natural choice was replaced")
	}
}

func TestWebsiteInputRulesAreCanonicalDurableAndHumanOwned(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	command := domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": []map[string]any{{"hostname": "https://BÜCHER.example:8443/private?q=secret", "includeSubdomains": true, "mode": "natural"}}})}
	result := run(t, w, command, human)
	rules := result.State.Settings.InputRules
	if len(rules) != 1 {
		t.Fatalf("rules missing: %+v", result.State.Settings)
	}
	if rules[0].Hostname != "xn--bcher-kva.example" || rules[0].Mode != "natural" {
		t.Fatalf("rule not normalized: %+v", rules[0])
	}
	if _, err = w.Execute(context.Background(), command, agent); code(err) != "human_required" {
		t.Fatalf("agent edited rules: %v", err)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw(state.Settings)) != string(raw(result.State.Settings)) {
		t.Fatal("rules did not survive restart")
	}
}

func TestInputPacingUsesControllerThenSpecificWebsiteThenProfile(t *testing.T) {
	browser := newFake()
	browser.url = "https://docs.example.test/research"
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Pacing", "interaction": "natural"})}, human).Data.Profile
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": []domain.InputRule{{Hostname: "example.test", IncludeSubdomains: true, Mode: "instant"}, {Hostname: "docs.example.test", Mode: "natural"}}})}, human)
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID, InputMode: "instant"}, human)
	sid := started.Data.Session.ID
	assertPacing(t, *started.Data.Session, "instant", "task", "instant")
	changed := run(t, w, domain.Command{Type: "session.pacing", SessionID: sid, InputMode: "rules"}, human)
	assertPacing(t, *changed.Data.Session, "natural", "website", "rules")
	if changed.Data.Session.Pacing.Rule == nil || changed.Data.Session.Pacing.Rule.Hostname != "docs.example.test" {
		t.Fatal("most specific website rule was not explained")
	}
	for _, item := range []struct{ url, mode, source string }{
		{"https://other.example.test/page", "instant", "website"},
		{"https://sub.docs.example.test/page", "instant", "website"},
		{"https://badexample.test/page", "natural", "profile"},
		{"https://example.test.evil.test/page", "natural", "profile"},
		{"about:blank", "natural", "profile"},
	} {
		browser.url = item.url
		state, err := w.State(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		assertPacing(t, state.Sessions[0], item.mode, item.source, "rules")
		current := state.Profiles[0]
		if current.Seed != profile.Seed || current.Engine != profile.Engine || current.Interaction != profile.Interaction || current.Viewport != profile.Viewport || state.Sessions[0].ID != sid {
			t.Fatal("pacing changed profile identity or replaced the session")
		}
	}
}

func assertPacing(t *testing.T, session domain.Session, mode, source, choice string) {
	t.Helper()
	if string(session.Pacing.Mode) != mode || session.Pacing.Source != source || string(session.InputMode) != choice {
		t.Fatalf("pacing: %+v; choice %q; want %s/%s/%s", session.Pacing, session.InputMode, mode, source, choice)
	}
}

func TestWebsiteInputRuleValidationDoesNotPartiallySave(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": []domain.InputRule{{Hostname: "example.test", Mode: "natural"}}})}, human)
	invalid := []any{
		[]domain.InputRule{{Hostname: "example.test", Mode: "turbo"}},
		[]domain.InputRule{{Hostname: "https://private:credential@example.test", Mode: "natural"}},
		[]domain.InputRule{{Hostname: "file:///private/path", Mode: "natural"}},
		[]domain.InputRule{{Hostname: "*.example.test", Mode: "natural"}},
		[]domain.InputRule{{Hostname: "co.uk", IncludeSubdomains: true, Mode: "natural"}},
		[]domain.InputRule{{Hostname: "github.io", IncludeSubdomains: true, Mode: "natural"}},
		[]domain.InputRule{{Hostname: "localhost", IncludeSubdomains: true, Mode: "natural"}},
		[]domain.InputRule{{Hostname: "127.0.0.1", IncludeSubdomains: true, Mode: "natural"}},
		[]domain.InputRule{{Hostname: "EXAMPLE.test.", Mode: "natural"}, {Hostname: "https://example.test/a", Mode: "instant"}},
		[]domain.InputRule{{Hostname: strings.Repeat("a", 64) + ".test", Mode: "natural"}},
		[]map[string]any{{"hostname": "example.test", "mode": "natural", "unexpected": true}},
		nil,
	}
	for i, rules := range invalid {
		_, err := w.Execute(context.Background(), domain.Command{Type: "settings.update", Input: raw(map[string]any{"defaultInteraction": "natural", "inputRules": rules})}, human)
		if code(err) != "validation_error" {
			t.Fatalf("invalid rule %d accepted: %v", i, err)
		}
		if strings.Contains(err.Error(), "credential") && strings.Contains(err.Error(), "private:") {
			t.Fatal("error leaked pasted credentials")
		}
		state, err := w.State(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if state.Settings.DefaultInteraction != "instant" || len(state.Settings.InputRules) != 1 || state.Settings.InputRules[0].Hostname != "example.test" {
			t.Fatal("invalid update partially saved")
		}
	}
	for _, hostname := range []string{"http://localhost:4318/practice", "127.0.0.1", "http://[::1]:4318/practice"} {
		result := run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": []domain.InputRule{{Hostname: hostname, Mode: "natural"}}})}, human)
		if len(result.State.Settings.InputRules) != 1 {
			t.Fatal("exact local website rule rejected")
		}
	}
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": []domain.InputRule{}})}, human)
}

func TestInputPacingOverrideEndsWithTheControllerGrant(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Grant scoped", "interaction": "instant"})}, human).Data.Profile
	started := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID, InputMode: "natural"}, agent)
	sid, first := started.Data.Session.ID, started.Data.Lease
	assertPacing(t, *started.Data.Session, "natural", "task", "natural")
	for _, principal := range []domain.Principal{human, {Kind: "agent", ID: "other-agent"}} {
		_, err = w.Execute(context.Background(), domain.Command{Type: "session.pacing", SessionID: sid, InputMode: "instant", Lease: first}, principal)
		if err == nil {
			t.Fatal("another controller changed input pacing")
		}
	}
	released := run(t, w, domain.Command{Type: "session.release", SessionID: sid, Lease: first}, agent)
	assertPacing(t, *released.Data.Session, "instant", "profile", "rules")
	acquired := run(t, w, domain.Command{Type: "session.acquire", SessionID: sid, Owner: agent.ID, InputMode: "natural"}, agent)
	assertPacing(t, *acquired.Data.Session, "natural", "task", "natural")
	if _, err = w.Execute(context.Background(), domain.Command{Type: "session.pacing", SessionID: sid, InputMode: "instant", Lease: first}, agent); code(err) != "stale_lease" {
		t.Fatalf("old grant edited mode: %v", err)
	}
	taken := run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	assertPacing(t, *taken.Data.Session, "instant", "profile", "rules")
	run(t, w, domain.Command{Type: "session.pacing", SessionID: sid, InputMode: "natural"}, human)
	attention := run(t, w, domain.Command{Type: "session.attention", SessionID: sid, Reason: "Manual review"}, human)
	assertPacing(t, *attention.Data.Session, "instant", "profile", "rules")
	run(t, w, domain.Command{Type: "session.resume", SessionID: sid}, human)
	run(t, w, domain.Command{Type: "session.pacing", SessionID: sid, InputMode: "natural"}, human)
	browser.closed = true
	crashed, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if crashed.Sessions[0].Status != "stopped" {
		t.Fatal("browser loss was not observed")
	}
	assertPacing(t, crashed.Sessions[0], "instant", "profile", "rules")
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertPacing(t, state.Sessions[0], "instant", "profile", "rules")
	restarted := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, agent)
	assertPacing(t, *restarted.Data.Session, "instant", "profile", "rules")
}

type pacingBrowser struct {
	*fakeBrowser
	policyMu       sync.Mutex
	policies       []domain.InputPolicy
	entered        chan struct{}
	continueAction chan struct{}
}

func (b *pacingBrowser) Act(ctx context.Context, id string, action domain.BrowserAction, policies ...domain.InputPolicy) error {
	b.policyMu.Lock()
	b.policies = append(b.policies, policies...)
	entered, proceed := b.entered, b.continueAction
	b.entered, b.continueAction = nil, nil
	b.policyMu.Unlock()
	if entered != nil {
		close(entered)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-proceed:
		}
	}
	return b.fakeBrowser.Act(ctx, id, action, policies...)
}

func TestInputPacingUpdatesWaitForActionAndRespectTakeover(t *testing.T) {
	b := &pacingBrowser{fakeBrowser: newFake(), entered: make(chan struct{}), continueAction: make(chan struct{})}
	entered := b.entered
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick", InputMode: "natural"}, agent)
	sid, lease := start.Data.Session.ID, start.Data.Lease
	actionDone := make(chan error, 1)
	go func() {
		_, err := w.Execute(context.Background(), domain.Command{Type: "session.act", SessionID: sid, Lease: lease, Action: &domain.BrowserAction{Type: "fill", Selector: "#draft", Text: "hello"}}, agent)
		actionDone <- err
	}()
	<-entered
	pacingDone := make(chan error, 1)
	go func() {
		_, err := w.Execute(context.Background(), domain.Command{Type: "session.pacing", SessionID: sid, Lease: lease, InputMode: "instant"}, agent)
		pacingDone <- err
	}()
	select {
	case err := <-pacingDone:
		t.Fatalf("pacing changed during an action: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	run(t, w, domain.Command{Type: "session.takeover", SessionID: sid}, human)
	if err := <-actionDone; code(err) != "action_interrupted" {
		t.Fatalf("action was not cancelled: %v", err)
	}
	if err := <-pacingDone; code(err) != "stale_lease" {
		t.Fatalf("queued mode reused old grant: %v", err)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	assertPacing(t, state.Sessions[0], "instant", "profile", "rules")
	if len(b.policies) != 1 || b.policies[0].Mode != "natural" {
		t.Fatalf("action did not receive its initial immutable policy: %+v", b.policies)
	}
}

func TestActionsAndApprovedProposalsReceiveCurrentInputPolicy(t *testing.T) {
	b := &pacingBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": []domain.InputRule{{Hostname: "example.test", Mode: "natural"}}})}, human)
	start := run(t, w, domain.Command{Type: "session.quick"}, human)
	sid := start.Data.Session.ID
	run(t, w, domain.Command{Type: "session.act", SessionID: sid, Action: &domain.BrowserAction{Type: "click", Selector: "button"}}, human)
	proposal := run(t, w, domain.Command{Type: "proposal.create", SessionID: sid, Title: "Test publish", Action: &domain.BrowserAction{Type: "click", Selector: "#publish"}, Verification: &domain.Verification{Text: "published"}}, human).Data.Proposal
	run(t, w, domain.Command{Type: "session.pacing", SessionID: sid, InputMode: "instant"}, human)
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"inputRules": []domain.InputRule{{Hostname: "example.test", Mode: "instant"}}})}, human)
	run(t, w, domain.Command{Type: "proposal.approve", ProposalID: proposal.ID}, human)
	if len(b.policies) != 2 {
		t.Fatalf("dispatch policies: %+v", b.policies)
	}
	if b.policies[0].Mode != "rules" || b.policies[0].Default != "instant" || b.policies[0].Rules[0].Mode != "natural" {
		t.Fatal("ordinary action missed the website policy")
	}
	if b.policies[1].Mode != "instant" || b.policies[1].Rules[0].Mode != "instant" {
		t.Fatal("proposal used stale pacing from preparation")
	}
}
