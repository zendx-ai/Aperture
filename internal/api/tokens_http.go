package api

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"aperture/internal/domain"
)

func (s *Server) tokenRoutes(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	if p.Kind != "human" {
		writeError(w, 403, "HUMAN_REQUIRED", "Manage tokens from the local application.", "")
		return
	}
	if r.URL.Path == "/api/connection/tokens/clients" {
		s.clientRoutes(w, r)
		return
	}
	if r.URL.Path == "/api/connection/tokens" && r.Method == http.MethodGet {
		writeJSON(w, 200, map[string]any{"tokens": s.tokens.List()})
		return
	}
	if r.URL.Path == "/api/connection/tokens" && r.Method == http.MethodPost {
		var input struct {
			Name  string `json:"name"`
			Scope string `json:"scope"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		err := domain.DecodeStrict(r.Body, &input)
		if (err != nil && !errors.Is(err, domain.ErrTrailingJSON)) || !validToken(input.Name, input.Scope) {
			writeWorkspaceError(w, invalidToken)
			return
		}
		if err != nil {
			writeError(w, 400, "INVALID_TOKEN", "Supply one token configuration.", "")
			return
		}
		secret, metadata, err := s.tokens.Create(input.Name, input.Scope)
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"token": secret, "metadata": metadata})
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/connection/tokens/"), "/")
	if len(parts) != 2 || r.Method != http.MethodPost || (parts[1] != "rotate" && parts[1] != "revoke") {
		writeError(w, 404, "NOT_FOUND", "No such token action.", "")
		return
	}
	secret, metadata, err := s.tokens.changeCredential(parts[0], parts[1] == "rotate", func() error { return s.workspace.RevokeCredential(r.Context(), parts[0]) })
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	if parts[1] == "revoke" {
		writeJSON(w, 200, map[string]bool{"ok": true})
		return
	}
	if metadata.ClientID != "" {
		writeJSON(w, 200, map[string]any{"metadata": metadata})
		return
	}
	writeJSON(w, 200, map[string]any{"token": secret, "metadata": metadata})
}

func scopeAllows(r *http.Request, required domain.Scope) bool {
	rank := map[string]int{"read": 1, "run": 2, "admin": 3}
	requiredRank, known := rank[string(required)]
	if !known {
		return false
	}
	access, ok := r.Context().Value(tokenContextKey{}).(tokenAccess)
	if !ok {
		return true
	}
	return rank[access.scope] >= requiredRank
}
func requireScope(w http.ResponseWriter, r *http.Request, scope domain.Scope) bool {
	if scopeAllows(r, scope) {
		return true
	}
	writeError(w, 403, "SCOPE_REQUIRED", fmt.Sprintf("This operation requires %s token scope.", scope), "")
	return false
}

type tokenContextKey struct{}

func requireAuthority(w http.ResponseWriter, r *http.Request, p domain.Principal, authority domain.Authority) bool {
	if !authority.Valid() {
		writeError(w, 403, "AUTHORITY_REQUIRED", "This operation has no declared authority.", "")
		return false
	}
	if authority == domain.AuthorityHuman {
		if p.Kind == "human" {
			return true
		}
		writeError(w, 403, "HUMAN_REQUIRED", "Use the local application for this operation.", "")
		return false
	}
	return requireScope(w, r, domain.Scope(authority))
}
