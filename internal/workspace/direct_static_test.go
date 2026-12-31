package workspace_test

import (
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestDirectStaticStrictProxyConflictAndLivePreset(t *testing.T) {
	dir := t.TempDir()
	b := &advancedBrowser{fakeBrowser: newFake()}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })

	// profile.create rejects strictProxy: true + directStatic enabled.
	_, err = w.Execute(t.Context(), domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":        "strict conflict",
			"strictProxy": true,
			"pageLoading": domain.DirectStaticPageLoading(),
		}),
	}, human)
	if code(err) != "strict_proxy_conflict" {
		t.Fatalf("expected strict_proxy_conflict on profile.create, got %v", err)
	}

	// template.create rejects strictProxy: true + directStatic enabled.
	_, err = w.Execute(t.Context(), domain.Command{
		Type: "template.create",
		Input: raw(map[string]any{
			"name": "strict template",
			"settings": map[string]any{
				"strictProxy": true,
				"pageLoading": domain.DirectStaticPageLoading(),
			},
		}),
	}, human)
	if code(err) != "strict_proxy_conflict" {
		t.Fatalf("expected strict_proxy_conflict on template.create, got %v", err)
	}

	// Enabling strictProxy on a profile with directStatic also fails.
	dsProfile := run(t, w, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name":        "ds profile",
			"pageLoading": domain.DirectStaticPageLoading(),
		}),
	}, human).Data.Profile
	_, err = w.Execute(t.Context(), domain.Command{
		Type:      "profile.update",
		ProfileID: dsProfile.ID,
		Input:     raw(map[string]any{"strictProxy": true}),
	}, human)
	if code(err) != "strict_proxy_conflict" {
		t.Fatalf("expected strict_proxy_conflict enabling strictProxy on directStatic profile, got %v", err)
	}

	// Enabling directStatic on a strictProxy profile fails on both update and live session.pageLoading.
	strictProf := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "strict only", "strictProxy": true}),
	}, human).Data.Profile
	_, err = w.Execute(t.Context(), domain.Command{
		Type:      "profile.update",
		ProfileID: strictProf.ID,
		Input:     raw(map[string]any{"pageLoading": domain.DirectStaticPageLoading()}),
	}, human)
	if code(err) != "strict_proxy_conflict" {
		t.Fatalf("expected strict_proxy_conflict on profile.update, got %v", err)
	}

	// Quick session with direct-static preset succeeds and live session.pageLoading switches cleanly.
	started := run(t, w, domain.Command{
		Type:   "session.quick",
		URL:    "https://example.test",
		Preset: "direct-static",
	}, agent)
	sid, lease := started.Data.Session.ID, started.Data.Lease
	if started.Data.Session == nil || sid == "" {
		t.Fatal("missing quick session")
	}
	set := run(t, w, domain.Command{
		Type:      "session.pageLoading",
		SessionID: sid,
		Lease:     lease,
		Input:     raw(map[string]any{"preset": "direct-static"}),
	}, agent)
	if set.Data.PageLoading == nil || !set.Data.PageLoading.HasDirectStatic() || b.loading == nil || !b.loading.HasDirectStatic() {
		t.Fatalf("live direct-static preset failed: %+v / %+v", set.Data.PageLoading, b.loading)
	}
	custom := run(t, w, domain.Command{
		Type:      "session.pageLoading",
		SessionID: sid,
		Lease:     lease,
		Input: raw(map[string]any{"pageLoading": map[string]any{
			"directStatic": map[string]any{
				"enabled":   true,
				"resources": []string{"image"},
				"hosts":     []string{"*.cdn.example.test"},
			},
		}}),
	}, agent)
	if custom.Data.PageLoading == nil || len(custom.Data.PageLoading.DirectStatic.Hosts) != 1 {
		t.Fatalf("custom live directStatic failed: %+v", custom.Data.PageLoading)
	}

	// Agent (admin scope) can create and update profiles with pageLoading.directStatic.
	adminAgent := domain.Principal{Kind: "agent", ID: "admin-cli", CredentialID: "tok_admin"}
	plainProf := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "plain agent profile"}),
	}, adminAgent).Data.Profile
	updatedProf := run(t, w, domain.Command{
		Type:      "profile.update",
		ProfileID: plainProf.ID,
		Input:     raw(map[string]any{"pageLoading": domain.DirectStaticPageLoading()}),
	}, adminAgent).Data.Profile
	if updatedProf == nil || !updatedProf.PageLoading.HasDirectStatic() {
		t.Fatalf("admin agent could not enable directStatic on profile.update: %+v", updatedProf)
	}
	clearedProf := run(t, w, domain.Command{
		Type:      "profile.update",
		ProfileID: plainProf.ID,
		Input:     raw(map[string]any{"pageLoading": nil}),
	}, adminAgent).Data.Profile
	if clearedProf.PageLoading != nil {
		t.Fatalf("expected cleared pageLoading, got %+v", clearedProf.PageLoading)
	}

	// Agent (run scope) can opt in per-session on session.start without mutating saved profile.
	beforeCount := len(b.launches)
	overriddenStart := run(t, w, domain.Command{
		Type:      "session.start",
		ProfileID: plainProf.ID,
		Preset:    "direct-static",
	}, agent)
	if len(b.launches) != beforeCount+1 || !b.launches[len(b.launches)-1].Profile.PageLoading.HasDirectStatic() {
		t.Fatalf("session.start preset override did not reach runtime launch: %+v", b.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: overriddenStart.Data.Session.ID, Lease: overriddenStart.Data.Lease}, agent)
	reloaded := run(t, w, domain.Command{Type: "profile.update", ProfileID: plainProf.ID, Input: raw(map[string]any{"name": "plain agent profile"})}, adminAgent).Data.Profile
	if reloaded.PageLoading != nil {
		t.Fatalf("session.start override mutated saved profile: %+v", reloaded.PageLoading)
	}

	// Agent (run scope) starting a strictProxy profile with direct-static override fails closed.
	_, err = w.Execute(t.Context(), domain.Command{
		Type:      "session.start",
		ProfileID: strictProf.ID,
		Preset:    "direct-static",
	}, agent)
	if code(err) != "strict_proxy_conflict" {
		t.Fatalf("expected strict_proxy_conflict on session.start override, got %v", err)
	}
}
