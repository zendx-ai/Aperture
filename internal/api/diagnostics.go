package api

import (
	"net/http"
	"time"

	"aperture/internal/buildinfo"
	"aperture/internal/domain"
)

// This is an allowlist. Never serialize WorkspaceState, arbitrary errors,
// paths, URLs, names, logs, task configuration, row data or credential metadata.
func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	if p.Kind != "human" {
		writeError(w, 403, "HUMAN_REQUIRED", "Preview diagnostics in the local application.", "")
		return
	}
	if (r.URL.Path == "/api/diagnostics/preview" && r.Method != http.MethodGet) || (r.URL.Path == "/api/diagnostics/export" && r.Method != http.MethodPost) {
		writeError(w, 405, "METHOD_NOT_ALLOWED", "Use the diagnostics preview or export action.", "")
		return
	}
	summary, err := s.workspace.Diagnostics(r.Context())
	if err != nil {
		writeError(w, 500, "DIAGNOSTICS_UNAVAILABLE", "Workspace counts are unavailable.", "")
		return
	}

	engines := []string{}
	for _, kind := range summary.EngineKinds {
		if kind.Valid() {
			engines = append(engines, string(kind))
		}
	}
	counts := map[string]int{"profiles": summary.Profiles, "sessions": summary.Sessions, "tasks": summary.Tasks, "runs": summary.Runs, "activeRuns": summary.ActiveRuns}
	payload := map[string]any{"schemaVersion": 1, "generatedAt": time.Now().UTC().Format(time.RFC3339), "build": buildinfo.Current(), "counts": counts, "engineKinds": engines, "privacy": "Only build identity, aggregate counts and engine kinds are included."}
	if r.URL.Path == "/api/diagnostics/export" {
		w.Header().Set("Content-Disposition", `attachment; filename="aperture-diagnostics.json"`)
	}
	writeJSON(w, 200, payload)
}
