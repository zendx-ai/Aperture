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
	writeJSON(w, 200, map[string]any{"token": secret, "metadata": metadata})
}

func scopeAllows(r *http.Request, required domain.Scope) bool {
	access, ok := r.Context().Value(tokenContextKey{}).(tokenAccess)
	if !ok {
		return true
	}
	rank := map[string]int{"read": 1, "run": 2, "admin": 3}
	return rank[access.scope] >= rank[string(required)]
}
func requireScope(w http.ResponseWriter, r *http.Request, scope domain.Scope) bool {
	if scopeAllows(r, scope) {
		return true
	}
	writeError(w, 403, "SCOPE_REQUIRED", fmt.Sprintf("This operation requires %s token scope.", scope), "")
	return false
}

type tokenContextKey struct{}
