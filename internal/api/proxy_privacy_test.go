package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestSavedProxySecretsStayPrivateAcrossHTTPInterfaces(t *testing.T) {
	for _, actor := range []string{"human", "agent"} {
		t.Run(actor, func(t *testing.T) {
			dir := privateTempDir(t)
			ws, err := workspace.New(dir, browser.New(dir))
			if err != nil {
				t.Fatal(err)
			}
			defer ws.Close()
			service, err := New(ws, Options{DataDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			defer service.Close()
			server := httptest.NewServer(service.Handler())
			defer server.Close()
			cookie := bootstrapUI(t, service, server.URL)
			var token string
			if actor == "agent" {
				token, _, err = service.tokens.Create("Proxy privacy fixture", "admin")
				if err != nil {
					t.Fatal(err)
				}
			}
			secrets := []string{"fixture-private-user-A", "fixture-private-pass-A", "fixture-private-user-B", "fixture-private-pass-B", "fixture-private-rotation-A", "fixture-private-rotation-B"}
			request := func(method, path string, body any, human bool, want int) []byte {
				t.Helper()
				encoded, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				req, err := http.NewRequest(method, server.URL+path, strings.NewReader(string(encoded)))
				if err != nil {
					t.Fatal("could not construct fixture request")
				}
				req.Header.Set("Content-Type", "application/json")
				if token == "" || human {
					req.AddCookie(cookie)
				} else {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				response, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal("fixture request failed")
				}
				defer response.Body.Close()
				raw, err := io.ReadAll(response.Body)
				if err != nil {
					t.Fatal("could not read fixture response")
				}
				for _, secret := range secrets {
					if strings.Contains(string(raw), secret) {
						t.Fatalf("%s %s exposed a private fixture value", method, path)
					}
				}
				if response.StatusCode != want {
					t.Fatalf("%s %s returned %d, want %d", method, path, response.StatusCode, want)
				}
				return raw
			}
			create := map[string]any{"type": "proxy.create", "requestId": "privacy-create", "input": map[string]any{
				"server": "http://proxy.invalid:8080", "username": secrets[0], "password": secrets[1], "changeIpUrl": "https://rotation.invalid/" + secrets[4],
			}}
			var created domain.CommandResult
			if err := json.Unmarshal(request("POST", "/api/command", create, false, 200), &created); err != nil {
				t.Fatal(err)
			}
			if created.Data.Proxy == nil || !created.Data.Proxy.HasUsername || !created.Data.Proxy.HasPassword || !created.Data.Proxy.ChangeIPURLSet {
				t.Fatal("saved proxy did not expose credential presence metadata")
			}
			id := created.Data.Proxy.ID
			request("POST", "/api/command", create, false, 200)
			request("POST", "/api/command", map[string]any{"type": "proxy.update", "proxyId": id, "input": map[string]any{
				"username": secrets[2], "password": secrets[3], "changeIpUrl": "https://rotation.invalid/?key=" + secrets[5],
			}}, false, 200)
			for _, invalid := range []map[string]any{
				{"line": "http://" + secrets[0] + ":" + secrets[1] + "@proxy.invalid:not-a-port"},
				{"changeIpUrl": "https://rotation.invalid/%invalid?key=" + secrets[5]},
				{"password": map[string]string{"value": secrets[3]}},
			} {
				request("POST", "/api/command", map[string]any{"type": "proxy.update", "proxyId": id, "input": invalid}, false, 400)
			}
			paste := map[string]any{"type": "proxy.paste", "requestId": "privacy-paste", "input": map[string]any{"lines": []string{
				"http://" + secrets[2] + ":" + secrets[3] + "@proxy.invalid:8080",
				"http://" + secrets[0] + ":" + secrets[1] + "@proxy.invalid:not-a-port",
			}}}
			var pasted domain.CommandResult
			if err := json.Unmarshal(request("POST", "/api/command", paste, false, 200), &pasted); err != nil {
				t.Fatal(err)
			}
			if len(pasted.Data.PasteOutcomes) != 2 || pasted.Data.PasteOutcomes[0].Status != "duplicate" || pasted.Data.PasteOutcomes[1].Status != "invalid" {
				t.Fatal("paste did not exercise duplicate and failed validation outcomes")
			}
			request("POST", "/api/command", paste, false, 200)
			for _, human := range []bool{false, true} {
				request("GET", "/api/state", nil, human, 200)
				for _, command := range []string{"proxy.list", "operation.list"} {
					request("POST", "/api/command", map[string]string{"type": command}, human, 200)
				}
			}
			request("GET", "/api/diagnostics/preview", nil, true, 200)
			request("POST", "/api/diagnostics/export", map[string]any{}, true, 200)
		})
	}
}
