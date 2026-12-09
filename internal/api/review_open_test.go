package api

import (
	"aperture/internal/domain"
	"encoding/json"
	"strings"
	"testing"
)

func TestHTTPOpenErrorsCarryRedactedCopyURL(t *testing.T) {
	_, _, call := reviewClientAPI(t)
	status, data := call("/api/command", `{"type":"profile.create","input":{"name":"Copy link"}}`)
	var result domain.CommandResult
	wire, _ := json.Marshal(data)
	json.Unmarshal(wire, &result)
	if status != 200 || result.Data.Profile == nil {
		t.Fatalf("profile: %d %s", status, wire)
	}
	for _, tc := range []struct {
		url, code string
		canStart  bool
	}{
		{"https://example.test/path", "profile_stopped", true},
		{"ftp://user:private-password@example.test/path", "invalid_url", false},
	} {
		t.Run(tc.code, func(t *testing.T) {
			body, _ := json.Marshal(domain.Command{Type: "profile.open", ProfileID: result.Data.Profile.ID, URL: tc.url, RequestID: "copy-" + tc.code})
			_, data := call("/api/command", string(body))
			var problem struct {
				Code, URL string
				CanStart  bool `json:"canStart"`
			}
			if err := json.Unmarshal(data["error"], &problem); err != nil {
				t.Fatal(err)
			}
			if problem.Code != tc.code || problem.CanStart != tc.canStart || problem.URL == "" || strings.Contains(string(data["error"]), "private-") || strings.Contains(problem.URL, "user:") {
				t.Fatalf("copy error: %s", data["error"])
			}
		})
	}
	// Reusing the stopped request for a different URL must retain redaction.
	body, _ := json.Marshal(domain.Command{Type: "profile.open", ProfileID: result.Data.Profile.ID, URL: "https://user:private-password@example.test/changed", RequestID: "copy-profile_stopped"})
	_, data = call("/api/command", string(body))
	var conflict struct{ Code, URL string }
	json.Unmarshal(data["error"], &conflict)
	if conflict.Code != "request_conflict" || conflict.URL == "" || strings.Contains(string(data["error"]), "private-") {
		t.Fatalf("conflict copy: %s", data["error"])
	}
}
