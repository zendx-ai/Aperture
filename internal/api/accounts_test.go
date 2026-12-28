package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestHTTPWebsiteAccountLookup(t *testing.T) {
	dir := privateTempDir(t)
	ws, err := workspace.New(dir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	handler := service.Handler()
	tokens := map[string]string{}
	for _, scope := range []string{"read", "run", "admin"} {
		token, _, err := service.tokens.Create("Account fixture "+scope, scope)
		if err != nil {
			t.Fatal(err)
		}
		tokens[scope] = token
	}
	request := func(scope, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://localhost/api/command", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token := tokens[scope]; token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-Aperture-Client", "account-fixture")
		}
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != status {
			t.Fatalf("scope %q returned HTTP %d, want %d: %s", scope, out.Code, status, out.Body)
		}
		return out
	}

	created := request("admin", `{"type":"profile.create","input":{"name":"Fixture Browser"},"omitState":true}`, http.StatusOK)
	var result domain.CommandResult
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || result.Data.Profile == nil {
		t.Fatalf("decode profile: %v", err)
	}
	profileID := result.Data.Profile.ID
	save := fmt.Sprintf(`{"type":"account.save","profileId":%q,"input":{"platform":"Fixture Portal","username":"FixturePrivateUser","email":"FixturePrivateEmail@example.test"},"omitState":true}`, profileID)
	saved := request("admin", save, http.StatusOK)
	result = domain.CommandResult{}
	if err := json.Unmarshal(saved.Body.Bytes(), &result); err != nil || result.Data.Accounts == nil || len(result.Data.Accounts.Items) != 1 {
		t.Fatalf("decode account: %v", err)
	}
	label := result.Data.Accounts.Items[0]
	if result.State != nil || result.Data.Accounts.ProfileID != profileID || label.Revision != 1 || label.Username != "FixturePrivateUser" || label.Email != "FixturePrivateEmail@example.test" {
		t.Fatalf("unexpected admin account response: %s", saved.Body)
	}

	find := `{"type":"account.find","input":{"platform":" fixture portal ","username":"fixtureprivateuser","email":"fixtureprivateemail@example.test"},"omitState":true}`
	request("", find, http.StatusUnauthorized)
	matched := request("read", find, http.StatusOK)
	want := fmt.Sprintf(`{"data":{"accountMatches":{"items":[{"profileId":%q,"profileName":"Fixture Browser","platform":"Fixture Portal"}],"total":1,"truncated":false}}}`, profileID)
	if got := strings.TrimSpace(matched.Body.String()); got != want {
		t.Fatalf("lookup response = %s, want %s", got, want)
	}
	missing := request("read", `{"type":"account.find","input":{"platform":"Fixture Portal","username":"fixtureprivate"},"omitState":true}`, http.StatusOK)
	if got := strings.TrimSpace(missing.Body.String()); got != `{"data":{"accountMatches":{"items":[],"total":0,"truncated":false}}}` {
		t.Fatalf("partial exact lookup returned %s", got)
	}
	for _, body := range []string{
		`{"type":"account.find","input":{"username":"FixturePrivateUser"},"omitState":true}`,
		`{"type":"account.find","input":{"platform":"Fixture Portal"},"omitState":true}`,
		`{"type":"account.find","input":{"platform":"Fixture Portal","FixturePrivateUser":"invalid"},"omitState":true}`,
	} {
		if invalid := request("read", body, http.StatusBadRequest); strings.Contains(invalid.Body.String(), "FixturePrivateUser") {
			t.Fatalf("error echoed an account identifier: %s", invalid.Body)
		}
	}
	list := fmt.Sprintf(`{"type":"account.list","profileId":%q,"omitState":true}`, profileID)
	remove := fmt.Sprintf(`{"type":"account.remove","profileId":%q,"input":{"id":%q,"expectedRevision":1},"omitState":true}`, profileID, label.ID)
	loose := `{"type":"account.find","input":{"query":"FixturePrivate"},"omitState":true}`
	for _, scope := range []string{"read", "run", "admin"} {
		request(scope, loose, http.StatusForbidden)
		if scope != "admin" {
			for _, body := range []string{list, save, remove} {
				if reply := request(scope, body, http.StatusForbidden); strings.Contains(reply.Body.String(), "FixturePrivate") {
					t.Fatalf("forbidden reply disclosed labels: %s", reply.Body)
				}
			}
		}
	}
	removed := request("admin", remove, http.StatusOK)
	want = fmt.Sprintf(`{"data":{"accounts":{"profileId":%q,"items":[]}}}`, profileID)
	if got := strings.TrimSpace(removed.Body.String()); got != want {
		t.Fatalf("removal response = %s, want %s", got, want)
	}
}
