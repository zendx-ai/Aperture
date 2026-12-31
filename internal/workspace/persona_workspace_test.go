package workspace_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/persona"
	"aperture/internal/workspace"
)

func TestPersonaWorkspaceCommandsAndIdentityChangeCheckpoint(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// List presets.
	presetsRes := run(t, w, domain.Command{Type: "persona.presets", OmitState: true}, human)
	if len(presetsRes.Data.PersonaPresets) != 6 {
		t.Fatalf("expected 6 persona presets, got %d", len(presetsRes.Data.PersonaPresets))
	}

	// Create persona from preset and verify reuse tracking + delete refusal.
	created := run(t, w, domain.Command{
		Type:      "persona.createFromPreset",
		Input:     raw(map[string]any{"presetId": "windows-11-intel-uhd", "id": "win-uhd-test", "name": "Test Win UHD"}),
		OmitState: true,
	}, adminPrincipal).Data.PersonaSummary
	if created == nil || created.ID != "win-uhd-test" || len(created.Digest) != 64 {
		t.Fatalf("unexpected created persona summary: %+v", created)
	}

	prof := run(t, w, domain.Command{
		Type: "profile.create",
		Input: raw(map[string]any{
			"name": "Persona Profile",
			"persona": map[string]any{
				"class": "cross-os",
				"noise": "profile",
				"gpu":   "host",
				"ref": map[string]any{
					"id":       created.ID,
					"revision": created.Revision,
					"digest":   created.Digest,
				},
			},
		}),
	}, adminPrincipal).Data.Profile
	if prof == nil || prof.Persona == nil || prof.Persona.Ref == nil || prof.Persona.Ref.ID != created.ID {
		t.Fatalf("expected persona attached to profile: %+v", prof)
	}

	// Deletion refused while referenced.
	if _, err := w.Execute(context.Background(), domain.Command{Type: "persona.delete", ID: created.ID, OmitState: true}, adminPrincipal); code(err) != "persona_in_use" {
		t.Fatalf("expected persona_in_use on delete, got %s: %v", code(err), err)
	}

	// Seed/persona edit on profile with browser state requires explicit confirmation + takes checkpoint.
	if err := os.WriteFile(filepath.Join(dir, "profiles", prof.ID, "Local State"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "profile.update",
		ProfileID: prof.ID,
		Input:     raw(map[string]any{"seed": prof.Seed + 1}),
	}, adminPrincipal); code(err) != "identity_change_confirmation_required" {
		t.Fatalf("expected identity_change_confirmation_required, got %s: %v", code(err), err)
	}
	updated := run(t, w, domain.Command{
		Type:      "profile.update",
		ProfileID: prof.ID,
		Input:     raw(map[string]any{"seed": prof.Seed + 1, "confirmIdentityChange": true}),
	}, adminPrincipal).Data.Profile
	if updated == nil || updated.Seed != prof.Seed+1 {
		t.Fatalf("expected updated seed, got %+v", updated)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Checkpoints) == 0 {
		t.Fatalf("expected automatic safety checkpoint on confirmed identity change")
	}

	// Archive rejects unknown engine kinds instead of falling back to chromium.
	badProf := *updated
	badProf.Engine = domain.EngineKind("unknown-engine")
	badArchive := portablePolicyFixture(t, badProf, `{"schema":1,"family":"regular","keychainMode":"system","version":"1.0.0.0"}`, map[string][]byte{"Default/Preferences": []byte(`{}`), "Last Version": []byte("1.0.0.0")}, domain.EngineKind("unknown-engine"), "unknown-engine")
	if _, _, err := w.ImportArchiveFile(context.Background(), badArchive, "portable-policy-fixture", adminPrincipal); code(err) != "engine_unsupported" && code(err) != "invalid_archive" {
		t.Fatalf("expected engine_unsupported or invalid_archive for unknown archive engine, got %s: %v", code(err), err)
	}

	// Lint command returns structured findings.
	lintRes := run(t, w, domain.Command{
		Type: "persona.lint",
		Input: raw(map[string]any{
			"engine":      "persona-chromium",
			"engineMajor": 150,
			"personaId":   created.ID,
			"policy": map[string]any{
				"class": "cross-os",
				"noise": "site",
				"gpu":   "host",
			},
		}),
		OmitState: true,
	}, human)
	foundSiteWarn := false
	for _, f := range lintRes.Data.LintFindings {
		if f.Code == "SITE_NOISE_ACCOUNT_WARNING" && f.Severity == "warn" {
			foundSiteWarn = true
		}
	}
	if !foundSiteWarn {
		t.Fatalf("expected SITE_NOISE_ACCOUNT_WARNING, got %+v", lintRes.Data.LintFindings)
	}

	// Verify persona.get returns full PersonaDocument.
	gotRaw := run(t, w, domain.Command{Type: "persona.get", ID: created.ID, OmitState: true}, human).Data.Persona
	var doc persona.PersonaDocument
	if err := json.Unmarshal(gotRaw, &doc); err != nil || doc.ID != created.ID {
		t.Fatalf("persona.get decode failed: err=%v doc=%+v", err, doc)
	}
}
