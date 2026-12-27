package workspace_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type fileReadBrowser struct {
	externalBrowser
	entered, finish, external chan struct{}
	once                      sync.Once
}

func (b *fileReadBrowser) PageFiles(ctx context.Context, _, page string) (*domain.PageFiles, error) {
	select {
	case b.entered <- struct{}{}:
	default:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-b.finish:
		return &domain.PageFiles{PageID: page}, nil
	}
}

func (b *fileReadBrowser) ControlChanged(_ string, kind string, _ int) {
	if kind == "external" {
		b.once.Do(func() { close(b.external) })
	}
}

func TestPageFilesDrainsBeforeExternalControl(t *testing.T) {
	b := &fileReadBrowser{externalBrowser: externalBrowser{newFake()}, entered: make(chan struct{}, 1), finish: make(chan struct{}), external: make(chan struct{})}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := domain.Principal{Kind: "agent", ID: "file-client", CredentialID: "file-credential"}
	id := run(t, w, domain.Command{Type: "session.quick"}, p).Data.Session.ID
	read := domain.Command{Type: "session.files", SessionID: id, OmitState: true}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	type outcome struct {
		hasFiles bool
		err      error
	}
	finished := make(chan outcome, 1)
	go func() { r, e := w.Execute(ctx, read, p); finished <- outcome{r.Data.Files != nil, e} }()
	select {
	case <-b.entered:
	case <-ctx.Done():
		t.Fatal("inspection did not start")
	}
	attached := make(chan error, 1)
	go func() {
		_, e := w.Execute(ctx, domain.Command{Type: "session.attach", SessionID: id, RequestID: "file-attach"}, p)
		attached <- e
	}()
	select {
	case <-b.external:
	case <-ctx.Done():
		t.Fatal("attachment was not reserved")
	}
	close(b.finish)
	if r := <-finished; r.hasFiles || code(r.err) != "externally_controlled" {
		t.Fatalf("inspection crossed an attachment: %+v", r)
	}
	if e := <-attached; e != nil {
		t.Fatal(e)
	}
	run(t, w, domain.Command{Type: "session.detach", SessionID: id}, p)
	run(t, w, domain.Command{Type: "session.stop", SessionID: id}, human)
	if _, e := w.Execute(ctx, read, p); code(e) != "session_not_running" {
		t.Fatalf("stopped inspection: %v", e)
	}
	select {
	case <-b.entered:
		t.Fatal("stopped session reached browser")
	default:
	}
}

type failedVersionBrowser struct {
	*fakeBrowser
	message string
}

func (b *failedVersionBrowser) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{}, &browser.Error{Code: "ENGINE_VERSION_UNAVAILABLE", Message: b.message}
}

func TestVersionProbeFailureOnlyExposesKnownReasons(t *testing.T) {
	for _, message := range []string{domain.VersionProbeStart, domain.VersionProbeExit, domain.VersionProbeFormat, domain.VersionProbeTimeout, domain.VersionProbeExit + " /private/executable"} {
		w, err := workspace.New(t.TempDir(), &failedVersionBrowser{newFake(), message})
		if err != nil {
			t.Fatal(err)
		}
		profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Version check"})}, human).Data.Profile
		_, err = w.Execute(t.Context(), domain.Command{Type: "session.start", ProfileID: profile.ID}, human)
		w.Close()
		if code(err) != "engine_version_unavailable" || strings.Contains(err.Error(), "/private/") {
			t.Fatalf("version check returned an unsafe or incorrect error: %v", err)
		}
		if !strings.Contains(message, "/private/") && !strings.Contains(err.Error(), message) {
			t.Errorf("lost safe version check explanation %q: %v", message, err)
		}
	}
}

type overrideRefreshBrowser struct{ *changingEngineLookup }

func (b *overrideRefreshBrowser) PageOverrides(string, int, domain.PageOverrideInput) (*domain.PageOverrideResult, error) {
	return &domain.PageOverrideResult{Original: new("private fixture")}, nil
}

func TestOverrideReadDiscardsRevokedReply(t *testing.T) {
	b := &overrideRefreshBrowser{&changingEngineLookup{fakeBrowser: newFake()}}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	start := run(t, w, domain.Command{Type: "session.quick"}, agent).Data
	b.update = func() error {
		_, err := w.Execute(t.Context(), domain.Command{Type: "session.takeover", SessionID: start.Session.ID, OmitState: true}, human)
		return err
	}
	result, err := w.Execute(t.Context(), domain.Command{Type: "session.overrides", SessionID: start.Session.ID, Lease: start.Lease, Input: raw(domain.PageOverrideInput{Operation: "source", SourceID: "test"})}, agent)
	if code(err) != "stale_lease" || result.Data.Overrides != nil || result.State != nil {
		t.Fatalf("override published after takeover: %v", err)
	}
}

func TestRunComparisonRequiresSameLoadingPolicy(t *testing.T) {
	w, err := workspace.New(t.TempDir(), &collectingBrowser{fakeBrowser: newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Policy comparison"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "policy-save", Input: raw(map[string]any{"name": "Compare", "config": taskConfig(p.ID)})}, human).Data.Task
	first := run(t, w, domain.Command{Type: "run.start", RequestID: "policy-first", TaskID: task.ID}, human).Data.Run
	waitRun(t, w, first.ID, "completed")
	// Results can be complete while the Run is still releasing its browser.
	// Wait for the same stopped-profile condition required by the editor.
	until := time.Now().Add(5 * time.Second)
	for {
		state, err := w.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(state.Sessions, func(s domain.Session) bool {
			return s.ProfileID == p.ID && (s.Status == "starting" || s.Status == "running" || s.CleanupPending)
		}) {
			break
		}
		if time.Now().After(until) {
			t.Fatal("completed Run did not release its browser")
		}
		time.Sleep(10 * time.Millisecond)
	}
	run(t, w, domain.Command{Type: "profile.update", ProfileID: p.ID, Input: raw(map[string]any{"pageLoading": domain.PageLoading{Rules: []domain.ResourceRule{{Action: "block", Resource: "script", Pattern: "*"}}}})}, human)
	second := run(t, w, domain.Command{Type: "run.repeat", RequestID: "policy-repeat", RunID: first.ID}, human).Data.Run
	waitRun(t, w, second.ID, "completed")
	compare := run(t, w, domain.Command{Type: "run.compare", RunID: second.ID, Input: raw(map[string]any{"baselineRunId": first.ID})}, human).Data.Comparison
	if compare.Compatible || !strings.Contains(compare.Reason, "page loading") || compare.Counts["removed"] != 0 {
		t.Fatal("compared records gathered under different loading policies")
	}
}

func TestPageLoadingPolicyAndQuickSessions(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	settings := map[string]any{"images": "placeholder", "blockMedia": true, "hide": []string{".promotion", "#sponsor"}, "rules": []any{
		map[string]any{"action": "allow", "resource": "image", "pattern": "https://assets.example.test/logo.png"},
		map[string]any{"action": "block", "resource": "script", "pattern": "https://*.example.test/promos/*"},
	}}
	create := domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Research", "pageLoading": settings})}
	p := run(t, w, create, human).Data.Profile
	verify := func(p *domain.Profile, on bool) {
		t.Helper()
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw(p), &obj); err != nil {
			t.Fatal(err)
		}
		var actual any
		if on {
			if json.Unmarshal(obj["pageLoading"], &actual) != nil || string(raw(actual)) != string(raw(settings)) {
				t.Fatalf("policy not retained: %s", obj["pageLoading"])
			}
		} else if _, ok := obj["pageLoading"]; ok {
			t.Fatal("expected standard loading")
		}
	}
	verify(p, true)
	copy := run(t, w, domain.Command{Type: "profile.duplicate", ProfileID: p.ID}, human).Data.Profile
	verify(copy, true)
	first := run(t, w, domain.Command{Type: "session.start", ProfileID: p.ID}, human).Data.Session
	verify(&b.launches[0].Profile, true)
	clear := domain.Command{Type: "profile.update", ProfileID: p.ID, Input: raw(map[string]any{"pageLoading": nil})}
	if _, err = w.Execute(t.Context(), clear, human); err == nil {
		t.Fatal("changed a live session")
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: first.ID}, human)
	verify(run(t, w, clear, human).Data.Profile, false)
	var quick domain.Command
	if err = json.Unmarshal(raw(map[string]any{"type": "session.quick", "pageLoading": settings}), &quick); err != nil {
		t.Fatal(err)
	}
	opened := run(t, w, quick, human).Data.Session
	verify(&b.launches[1].Profile, true)
	run(t, w, domain.Command{Type: "session.stop", SessionID: opened.ID}, human)
}

func TestSiteSpecificFileRulesAndPreview(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	const site = "https://news.example"
	config := map[string]any{"rules": []any{
		map[string]any{"site": site, "action": "allow", "resource": "image", "pattern": "https://cdn.example/keep.png"},
		map[string]any{"site": site, "action": "block", "resource": "any", "pattern": "https://cdn.example/*"},
	}}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "News", "pageLoading": config})}, human).Data.Profile
	if !strings.Contains(string(raw(profile.PageLoading)), site) {
		t.Fatal("saved profile lost site")
	}
	for _, tc := range []struct {
		from, kind, path, want string
		rule                   int
	}{
		{site, "script", "banner.js", "block", 2},
		{site, "image", "keep.png?v=2", "allow", 1},
		{site, "other", "widget.bin", "block", 2},
		{site, "stylesheet", "banner.css", "block", 2},
		{site, "fetch", "catalog.json", "block", 2},
		{site, "document", "banner.js", "allow", 0},
		{"http://news.example", "script", "banner.js", "allow", 0},
		{"https://news.example:8443", "image", "other.png", "allow", 0},
		{"https://news.example.invalid", "script", "banner.js", "allow", 0},
	} {
		sample := map[string]any{"pageLoading": config, "site": tc.from, "resource": tc.kind, "url": "https://cdn.example/" + tc.path}
		result := run(t, w, domain.Command{Type: "pageLoading.preview", Input: raw(sample), OmitState: true}, agent).Data.Decision
		if result == nil || result.Action != tc.want || result.Rule != tc.rule {
			t.Errorf("preview %s %s: %+v", tc.from, tc.kind, result)
		}
	}
	for _, invalid := range []string{"", "https://news.example/path", "file:///Users/demo", "https://person:secret@example.org", "https://*.example.org", "https://news.example/?token=secret"} {
		sample := map[string]any{"pageLoading": config, "site": invalid, "resource": "image", "url": "https://cdn.example/keep.png"}
		if _, err = w.Execute(t.Context(), domain.Command{Type: "pageLoading.preview", Input: raw(sample)}, agent); code(err) != "validation_error" || strings.Contains(err.Error(), "secret") {
			t.Fatalf("bad sample site: %v", err)
		}
	}
}

func TestPageLoadingRejectsInvalidSettingsAndPreviewsWithoutNetwork(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	rule := func(action, resource, pattern string) map[string]any {
		return map[string]any{"action": action, "resource": resource, "pattern": pattern}
	}
	settings := map[string]any{"images": "placeholder", "blockMedia": true, "rules": []any{
		rule("allow", "image", "https://site.invalid/brand/*"),
		rule("block", "image", "https://site.invalid/*"),
		rule("block", "script", "https://*.site.invalid/ads/*"),
	}}
	for _, row := range []struct {
		kind, url, action string
		rule              int
	}{
		{"image", "https://site.invalid/brand/icon.svg?private=token", "allow", 1},
		{"image", "https://site.invalid/picture", "block", 2},
		{"image", "http://site.invalid/picture", "placeholder", 0},
		{"script", "https://static.site.invalid/ads/lib.js?x=3", "block", 3},
		{"script", "https://static.site.invalid.other/ads/lib.js", "allow", 0},
		{"script", "https://site.invalid/ads/lib.js", "allow", 0},
		{"media", "https://example.invalid/stream", "block", 0},
		{"document", "https://site.invalid/home", "allow", 0},
	} {
		input := raw(map[string]any{"pageLoading": settings, "resource": row.kind, "url": row.url})
		reply := run(t, w, domain.Command{Type: "pageLoading.preview", Input: input, OmitState: true}, human)
		var v struct {
			Decision struct {
				Action string
				Rule   int
			}
		}
		if err := json.Unmarshal(raw(reply.Data), &v); err != nil || v.Decision.Action != row.action || v.Decision.Rule != row.rule || strings.Contains(string(raw(reply)), "token") {
			t.Errorf("wrong decision for %s: %s", row.kind, raw(reply.Data))
		}
	}
	for _, v := range []map[string]any{
		{"images": "ignore"}, {"unknown": true}, {"hide": []string{"body { color: red }"}}, {"hide": []string{"script, input"}},
		{"rules": []any{rule("allow", "document", "*")}},
		{"rules": []any{rule("block", "script", "https://user:secret@example.test/*")}},
		{"rules": []any{rule("block", "script", "https://example.test/*?private=secret")}},
		{"rules": []any{rule("replace", "script", "*")}},
		{"rules": []any{rule("allow", "media", "*.invalid")}},
		{"rules": []any{rule("block", "fetch", "file:///tmp/secret")}},
	} {
		_, err := w.Execute(t.Context(), domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Invalid", "pageLoading": v})}, human)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unsafe settings accepted or exposed: %v", err)
		}
	}
	state, err := w.State(t.Context())
	if err != nil || len(state.Profiles) != 0 || len(b.launches) != 0 {
		t.Fatalf("dry run or rejected input caused side effects: %v", err)
	}
}

func TestQueuedRunRejectsLoadingPolicyChange(t *testing.T) {
	b := newFake()
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	held := run(t, w, domain.Command{Type: "session.quick"}, human).Data.Session
	p := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Reserved"})}, human).Data.Profile
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "loading-save", Input: raw(map[string]any{"name": "Original rules", "config": taskConfig(p.ID)})}, human).Data.Task
	queued := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "loading-run"}, human).Data.Run
	if queued.Status != "queued" {
		t.Fatal("Run not queued")
	}
	run(t, w, domain.Command{Type: "profile.update", ProfileID: p.ID, Input: raw(map[string]any{"pageLoading": map[string]any{"images": "placeholder"}})}, human)
	run(t, w, domain.Command{Type: "session.stop", SessionID: held.ID}, human)
	pending := waitRun(t, w, queued.ID, "waiting-human")
	if pending.Result.StopReason != "profile_changed" || len(b.launches) != 1 {
		t.Fatal("Run used an unreviewed configuration")
	}
}
