package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/persona"
)

func (w *Workspace) personaUsageCounts() map[string]int {
	counts := map[string]int{}
	var profiles []domain.Profile
	if err := w.store.List("profile", &profiles); err != nil {
		return counts
	}
	for _, p := range profiles {
		if p.Purging || p.Persona == nil || p.Persona.Ref == nil {
			continue
		}
		counts[p.Persona.Ref.ID]++
	}
	return counts
}

func (w *Workspace) listPersonas() ([]domain.PersonaSummary, error) {
	return persona.NewStore(w.dataDir).ListSummaries(w.personaUsageCounts())
}

func (w *Workspace) getPersona(id string) (json.RawMessage, error) {
	if strings.TrimSpace(id) == "" {
		return nil, fail("validation_error", "Persona id is required.", 400)
	}
	doc, err := persona.NewStore(w.dataDir).LoadLatest(id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fail("not_found", "Persona not found.", 404)
		}
		return nil, fail("validation_error", err.Error(), 400)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (w *Workspace) importPersona(raw json.RawMessage) (*domain.PersonaSummary, []domain.PersonaLintFinding, error) {
	doc, err := persona.ParseAndVerify(raw)
	if err != nil {
		return nil, nil, fail("validation_error", err.Error(), 400)
	}
	saved, err := persona.NewStore(w.dataDir).Save(*doc)
	if err != nil {
		return nil, nil, fail("validation_error", err.Error(), 400)
	}
	summary := persona.Summarize(saved, w.personaUsageCounts()[saved.ID])
	policy := domain.PersonaPolicy{Class: domain.PersonaHostSameClass, Noise: domain.NoiseProfile, GPU: domain.GPUHost, Ref: &domain.PersonaRef{ID: saved.ID, Revision: saved.Revision, Digest: saved.Digest}}
	if saved.Platform == "android" {
		policy.Class = domain.PersonaMobileEmulated
	} else if saved.Platform != runtime.GOOS {
		policy.Class = domain.PersonaCrossOS
	}
	findings := persona.Lint(&saved, policy, domain.EngineChromiumPersona, saved.Browser.Major, runtime.GOOS, false)
	return &summary, findings, nil
}

type presetCreateInput struct {
	PresetID string `json:"presetId"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
}

func (w *Workspace) createPersonaFromPreset(raw json.RawMessage) (*domain.PersonaSummary, error) {
	var in presetCreateInput
	if err := strict(raw, &in); err != nil {
		return nil, fail("validation_error", "Provide presetId (and optional id, name).", 400)
	}
	doc, ok := persona.LookupPreset(strings.TrimSpace(in.PresetID))
	if !ok {
		return nil, fail("not_found", "Unknown persona preset.", 404)
	}
	if strings.TrimSpace(in.ID) != "" {
		doc.ID = strings.TrimSpace(in.ID)
	} else {
		doc.ID = doc.ID + "-" + newID()[:8]
	}
	if strings.TrimSpace(in.Name) != "" {
		doc.Name = strings.TrimSpace(in.Name)
	}
	doc.Digest = ""
	doc.CapturedAt = now()
	saved, err := persona.NewStore(w.dataDir).Save(doc)
	if err != nil {
		return nil, fail("validation_error", err.Error(), 400)
	}
	summary := persona.Summarize(saved, 0)
	return &summary, nil
}

func (w *Workspace) deletePersona(id string) error {
	if strings.TrimSpace(id) == "" {
		return fail("validation_error", "Persona id is required.", 400)
	}
	if used := w.personaUsageCounts()[id]; used > 0 {
		return fail("persona_in_use", "Persona is still referenced by saved profiles and cannot be deleted.", 409)
	}
	if err := persona.NewStore(w.dataDir).Delete(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fail("not_found", "Persona not found.", 404)
		}
		return fail("validation_error", err.Error(), 400)
	}
	return nil
}

type personaLintInput struct {
	ProfileID           string               `json:"profileId,omitempty"`
	Engine              domain.EngineKind    `json:"engine,omitempty"`
	EngineMajor         int                  `json:"engineMajor,omitempty"`
	Policy              domain.PersonaPolicy `json:"policy"`
	PersonaID           string               `json:"personaId,omitempty"`
	ProxyVerifiedStatic bool                 `json:"proxyVerifiedStatic,omitempty"`
}

func (w *Workspace) lintPersona(raw json.RawMessage) ([]domain.PersonaLintFinding, error) {
	var in personaLintInput
	if err := strict(raw, &in); err != nil {
		return nil, fail("validation_error", "Provide a valid persona lint input.", 400)
	}
	engine := in.Engine
	policy := in.Policy
	proxyVerified := in.ProxyVerifiedStatic
	if in.ProfileID != "" {
		prof, err := w.profile(in.ProfileID)
		if err != nil {
			return nil, err
		}
		if engine == "" {
			engine = prof.Engine
		}
		if policy.Class == "" && prof.Persona != nil {
			policy = *prof.Persona
		}
		if prof.ExpectedProxyIP != "" {
			proxyVerified = true
		}
	}
	if engine == "" {
		engine = domain.EngineChromiumPersona
	}
	var doc *persona.PersonaDocument
	if in.PersonaID != "" {
		loaded, err := persona.NewStore(w.dataDir).LoadLatest(in.PersonaID)
		if err != nil {
			return nil, fail("not_found", "Persona not found.", 404)
		}
		doc = loaded
	} else if policy.Ref != nil && policy.Ref.ID != "" {
		loaded, err := persona.NewStore(w.dataDir).Load(policy.Ref.ID, max(1, policy.Ref.Revision))
		if err != nil {
			return nil, fail("not_found", "Referenced persona not found.", 404)
		}
		doc = loaded
	}
	return persona.Lint(doc, policy, engine, in.EngineMajor, runtime.GOOS, proxyVerified), nil
}

func (w *Workspace) profileHasStateForEngine(id string, engine domain.EngineKind) bool {
	return domain.ProfileHasBrowserStateForLayout(filepath.Join(w.dataDir, "profiles", id), engine.CheckpointLayout())
}

func (w *Workspace) needsIdentityChangeCheckpoint(oldProfile, nextProfile domain.Profile) bool {
	identityChanged := oldProfile.Seed != nextProfile.Seed || !oldProfile.Persona.Equal(nextProfile.Persona)
	return identityChanged && w.profileHasStateForEngine(oldProfile.ID, oldProfile.Engine)
}
