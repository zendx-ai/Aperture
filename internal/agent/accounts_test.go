package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestCLIAccountDirectory(t *testing.T) {
	dir := t.TempDir()
	w, err := workspace.New(dir, &openRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	createProfile := func(name string) string {
		t.Helper()
		result, err := w.Execute(t.Context(), domain.Command{Type: "profile.create", OmitState: true, Input: jsonInput(map[string]string{"name": name})}, domain.Principal{Kind: "human", ID: "synthetic-human"})
		if err != nil {
			t.Fatal(err)
		}
		return result.Data.Profile.ID
	}
	zulu, alpha := createProfile("Zulu"), createProfile("Alpha")

	const token = "synthetic-account-cli-token"
	const uiSecret = "synthetic-account-cli-ui-bootstrap-secret"
	if err := domain.WritePrivateFile(filepath.Join(dir, "agent-token"), []byte(token)); err != nil {
		t.Fatal(err)
	}
	service, err := api.New(w, api.Options{DataDir: dir, UISecret: uiSecret})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	handler := service.Handler()
	bootstrap := httptest.NewRequest(http.MethodGet, "http://localhost/api/bootstrap", nil)
	bootstrap.Header.Set("X-Aperture-Bootstrap", uiSecret)
	bootstrapReply := httptest.NewRecorder()
	handler.ServeHTTP(bootstrapReply, bootstrap)
	cookies := bootstrapReply.Result().Cookies()
	if bootstrapReply.Code != http.StatusOK || len(cookies) != 1 {
		t.Fatal("could not bootstrap the synthetic workspace")
	}
	createToken := httptest.NewRequest(http.MethodPost, "http://localhost/api/connection/tokens", strings.NewReader(`{"name":"Synthetic reader","scope":"read"}`))
	createToken.Header.Set("Content-Type", "application/json")
	createToken.AddCookie(cookies[0])
	tokenReply := httptest.NewRecorder()
	handler.ServeHTTP(tokenReply, createToken)
	var reader struct{ Token string }
	if tokenReply.Code != http.StatusOK || json.Unmarshal(tokenReply.Body.Bytes(), &reader) != nil || reader.Token == "" {
		t.Fatal("could not create a synthetic read credential")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/command" {
			t.Error("unexpected account CLI request")
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		var command domain.Command
		if err != nil || json.Unmarshal(body, &command) != nil || !command.OmitState || command.Lease != nil || command.SessionID != "" || !strings.HasPrefix(command.Type, "account.") {
			t.Error("account CLI request is outside the directory command contract")
			http.Error(w, "invalid command", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", token)
	t.Setenv("APERTURE_CLIENT", "account-cli-test")

	run := func(input string, args ...string) string {
		t.Helper()
		out, err := runAccountCLI(t, dir, input, args...)
		if err != nil {
			t.Fatal(err)
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(out)); err != nil {
			t.Fatal(err)
		}
		return compact.String()
	}
	assertOutput := func(actual, expected string) {
		t.Helper()
		var actualJSON, expectedJSON any
		if json.Unmarshal([]byte(actual), &actualJSON) != nil || json.Unmarshal([]byte(expected), &expectedJSON) != nil || !reflect.DeepEqual(actualJSON, expectedJSON) {
			t.Fatalf("output = %s, want %s", actual, expected)
		}
	}
	assertOutput(run("", "account", "list", zulu), `{"accounts":{"profileId":"`+zulu+`","items":[]}}`)
	const find = `{"platform":"EXAMPLE","username":"synthetic-user","email":"synthetic@example.test"}`
	assertOutput(run(find, "account", "find", "-"), `{"accountMatches":{"items":[],"total":0,"truncated":false}}`)
	const save = `{"platform":"Example","username":"Synthetic-User","email":"synthetic@example.test"}`
	saved := run(save, "account", "save", zulu, "-")
	var result struct {
		Accounts struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(saved), &result); err != nil || len(result.Accounts.Items) != 1 || result.Accounts.Items[0].ID == "" {
		t.Fatalf("invalid saved account reply: %s", saved)
	}
	id := result.Accounts.Items[0].ID
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(saved), &fields); err != nil || len(fields) != 1 {
		t.Fatalf("unexpected save reply: %s", saved)
	}
	for _, field := range []string{zulu, `"revision":1`, `"platform":"Example"`, `"username":"Synthetic-User"`, `"email":"synthetic@example.test"`} {
		if !strings.Contains(saved, field) {
			t.Fatalf("save reply lacks %s: %s", field, saved)
		}
	}
	assertOutput(run("", "account", "list", zulu), saved)
	run(save, "account", "save", alpha, "-")
	assertOutput(run(find, "account", "find", "-"), `{"accountMatches":{"items":[{"profileId":"`+alpha+`","profileName":"Alpha","platform":"Example"},{"profileId":"`+zulu+`","profileName":"Zulu","platform":"Example"}],"total":2,"truncated":false}}`)
	edit := `{"id":"` + id + `","expectedRevision":1,"platform":"Example","email":"edited@example.test"}`
	edited := run(edit, "account", "save", zulu, "-")
	if !strings.Contains(edited, `"revision":2`) || !strings.Contains(edited, `"email":"edited@example.test"`) || strings.Contains(edited, "Synthetic-User") {
		t.Fatalf("unexpected edited reply: %s", edited)
	}
	if out, err := runAccountCLI(t, dir, edit, "account", "save", zulu, "-"); err == nil || strings.Contains(err.Error(), "edited@example.test") || out != "" {
		t.Fatal("stale account edit did not fail privately")
	}
	assertOutput(run(`{"id":"`+id+`","expectedRevision":2}`, "account", "remove", zulu, "-"), `{"accounts":{"profileId":"`+zulu+`","items":[]}}`)

	t.Setenv("APERTURE_TOKEN", reader.Token)
	single := `{"accountMatches":{"items":[{"profileId":"` + alpha + `","profileName":"Alpha","platform":"Example"}],"total":1,"truncated":false}}`
	assertOutput(run(find, "account", "find", "-"), single)
	assertOutput(run(`{"type":"account.find","input":`+find+`}`, "command", "-"), single)
	for _, denied := range []struct {
		input string
		args  []string
	}{
		{"", []string{"account", "list", alpha}},
		{save, []string{"account", "save", alpha, "-"}},
		{`{"id":"` + id + `","expectedRevision":2}`, []string{"account", "remove", alpha, "-"}},
		{`{"type":"account.find","input":{"query":"Synthetic-User"}}`, []string{"command", "-"}},
	} {
		out, err := runAccountCLI(t, dir, denied.input, denied.args...)
		var problem *requestError
		if !errors.As(err, &problem) || problem.status != http.StatusForbidden || strings.Contains(err.Error(), "Synthetic-User") || out != "" {
			t.Fatal("agent permissions did not reject the account command privately")
		}
	}
}

func TestCLIAccountRejectsPrivateInputBeforeDispatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid account command reached the server")
		http.Error(w, "unexpected request", http.StatusBadRequest)
	}))
	defer server.Close()
	t.Setenv("APERTURE_URL", server.URL)
	t.Setenv("APERTURE_TOKEN", "synthetic-account-cli-token")
	const marker = "synthetic-private-marker"
	dir := t.TempDir()
	for _, test := range []struct {
		input string
		args  []string
	}{
		{`{"query":"` + marker + `"}`, []string{"find", "-"}},
		{`{"` + marker + `":"test"}`, []string{"save", "profile", "-"}},
		{`{"username":"` + marker + `"}`, []string{"remove", "profile", "-"}},
		{`{"Platform":"` + marker + `"}`, []string{"find", "-"}},
		{`{"platform":"` + marker + `","platform":"Example"}`, []string{"find", "-"}},
		{`{"platform":"Example","username":["` + marker + `"]}`, []string{"find", "-"}},
		{`{} {"platform":"` + marker + `"}`, []string{"save", "profile", "-"}},
		{`null`, []string{"find", "-"}},
		{strings.Repeat(" ", domain.MaxCommandBytes+1), []string{"find", "-"}},
		{"", []string{"find", marker}},
		{"", []string{"save", "profile", marker}},
		{"", []string{"remove", "profile", marker}},
		{"", []string{"list", "profile", marker}},
	} {
		out, err := runAccountCLI(t, dir, test.input, append([]string{"account"}, test.args...)...)
		if err == nil || strings.Contains(err.Error(), marker) || out != "" {
			t.Fatalf("account %s did not reject the input privately", test.args[0])
		}
	}
}

func runAccountCLI(t *testing.T, dir, input string, args ...string) (string, error) {
	t.Helper()
	file, err := os.CreateTemp(dir, "stdin")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err = file.WriteString(input); err != nil {
		t.Fatal(err)
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = file
	defer func() { os.Stdin = original }()
	var out bytes.Buffer
	err = RunCLI(t.Context(), dir, args, &out)
	return out.String(), err
}
