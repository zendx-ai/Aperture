package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"aperture/internal/domain"
)

// Public reads omit website credentials. Bind reuse to the authenticated
// operator and immutable launch settings, never a client-supplied cache key.
func publicReadPartition(s domain.Session, p domain.Principal) [32]byte {
	parts := []string{"public-v1", p.Kind, p.ID, p.CredentialID, string(s.Engine), s.EngineVersion,
		s.EngineFamily, s.EffectiveLocale, s.EffectiveTimezone, s.ProxyID, strconv.Itoa(s.ProxyRevision)}
	if s.ProxyID != "" {
		if r := s.Route; r != nil && !r.Stale && r.ProxyID == s.ProxyID && r.Revision == s.ProxyRevision && r.Country != "" {
			parts = append(parts, r.Country, r.ExitIP)
		} else if e := s.LaunchExit; e != nil && e.ExitIP != "" {
			parts = append(parts, e.Country, e.ExitIP)
		} else {
			// Do not share across unverified routes.
			parts = append(parts, s.ID)
		}
	}
	if p.ID == "" || (p.Kind != "human" && p.CredentialID == "") || s.EngineVersion == "" {
		parts = append(parts, s.ID)
	}
	raw, _ := json.Marshal(parts)
	return sha256.Sum256(raw)
}

func (w *Workspace) sessionFetch(ctx context.Context, c domain.Command, p domain.Principal) (*domain.FetchResult, error) {
	var input domain.FetchInput
	if err := strict(c.Input, &input); err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.URL) == "" {
		return nil, fail("validation_error", "Fetch URL is required.", 400)
	}
	if input.Cache != "" {
		if input.Cache != "public" || input.Body != "" || len(input.Headers) != 0 ||
			(input.Method != "" && !strings.EqualFold(input.Method, "GET")) {
			return nil, fail("validation_error", "Public caching requires an anonymous GET without headers or a body.", 400)
		}
		address, err := domain.CaptureURL(input.URL)
		if err != nil {
			return nil, fail("validation_error", "Use a public HTTP(S) URL without credentials, query or fragment.", 400)
		}
		input.URL = address
	}
	s, err := w.running(c.SessionID)
	if err != nil {
		return nil, err
	}
	if _, err := w.grant(c.SessionID, p, c.Lease); err != nil {
		return nil, err
	}
	if err := w.ensureRuntimeHealth(ctx, s); err != nil {
		return nil, err
	}
	m := w.lock(c.SessionID)
	m.Lock()
	defer m.Unlock()
	generation, err := w.grant(c.SessionID, p, c.Lease)
	if err != nil {
		return nil, err
	}
	inputCtx, cancel, err := w.beginInput(ctx, c.SessionID, p, generation, c.Lease)
	if err != nil {
		return nil, err
	}
	defer cancel()
	if input.Cache == "public" {
		input.Partition = publicReadPartition(s, p)
	}
	result, err := w.runtime.Fetch(inputCtx, c.SessionID, input)
	if errors.Is(err, domain.ErrNotImplemented) {
		return nil, fail("not_implemented", "This runtime does not support lightweight session.fetch.", 501)
	}
	if err != nil {
		return nil, asError(err)
	}
	if input.Cache == "public" {
		if err := w.checkGeneration(c.SessionID, p, generation, c.Lease); err != nil {
			return nil, err
		}
		result.ControlGeneration = &generation
	}
	w.touch(c.SessionID)
	return &result, nil
}
