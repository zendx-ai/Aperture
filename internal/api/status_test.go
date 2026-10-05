package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/api/apitest"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type statusWorkspace struct {
	fakeWorkspace
	err error
}

func (w *statusWorkspace) Execute(context.Context, domain.Command, domain.Principal) (domain.CommandResult, error) {
	return domain.CommandResult{}, w.err
}

func TestHTTPHonorsTypedWorkspaceStatus(t *testing.T) {
	for _, test := range []struct {
		code   string
		status int
	}{
		{"target_not_found", 409},
		{"session_not_found", 404},
		{"validation_error", 400},
	} {
		t.Run(test.code, func(t *testing.T) {
			dir := privateTempDir(t)
			service, err := New(&statusWorkspace{err: &workspace.Error{Code: test.code, Message: "Pinned workspace message.", StatusCode: test.status}}, Options{DataDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			defer service.Close()
			server := httptest.NewServer(service.Handler())
			defer server.Close()
			request, _ := http.NewRequest("POST", server.URL+"/api/command", strings.NewReader(`{"type":"session.act","sessionId":"session-1","action":{"type":"click","selector":"#gone"}}`))
			request.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, dir))
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var body struct {
				Error struct{ Code, Message string }
			}
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != test.status || body.Error.Code != test.code || body.Error.Message != "Pinned workspace message." {
				t.Fatalf("workspace error changed: status=%d body=%+v", response.StatusCode, body)
			}
		})
	}
}
