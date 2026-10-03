package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"aperture/internal/domain"
)

type fakeWorkspace struct {
	principal domain.Principal
	command   domain.Command
}

func (f *fakeWorkspace) State(context.Context) (domain.WorkspaceState, error) {
	return domain.WorkspaceState{Version: Version, Profiles: []domain.Profile{}}, nil
}
func (f *fakeWorkspace) Execute(_ context.Context, c domain.Command, p domain.Principal) (domain.CommandResult, error) {
	f.command = c
	f.principal = p
	return domain.CommandResult{Data: domain.CommandData{}, State: domain.WorkspaceState{Version: Version}}, nil
}
func (f *fakeWorkspace) Preview(context.Context, string) ([]byte, error) {
	return []byte("\x89PNG\r\n\x1a\n"), nil
}
func (f *fakeWorkspace) ArtifactFile(string) (string, string, string, error) { return "", "", "", nil }
func (f *fakeWorkspace) Close() error                                        { return nil }

func TestHTTPAuthOriginAndUITransport(t *testing.T) {
	fake := &fakeWorkspace{}
	service, err := New(fake, Options{DataDir: t.TempDir(), Token: strings.Repeat("a", 32), MCPCommand: "/bin/aperture", MCPArgs: []string{"mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	httpServer := httptest.NewServer(service.Handler())
	defer httpServer.Close()
	request := func(method, path string, body []byte, headers map[string]string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, httpServer.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range headers {
			if name == "Host" {
				req.Host = value
			} else {
				req.Header.Set(name, value)
			}
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	check := func(response *http.Response, want int) {
		t.Helper()
		defer response.Body.Close()
		if response.StatusCode != want {
			data, _ := io.ReadAll(response.Body)
			t.Fatalf("status %d, want %d: %s", response.StatusCode, want, data)
		}
	}
	check(request("GET", "/api/health", nil, nil), 200)
	check(request("GET", "/api/state", nil, nil), 401)
	check(request("GET", "/api/state", nil, map[string]string{"Authorization": "Bearer " + strings.Repeat("a", 32), "Origin": "https://evil.test"}), 403)
	check(request("GET", "/api/state", nil, map[string]string{"Authorization": "Bearer " + strings.Repeat("a", 32), "Sec-Fetch-Site": "cross-site"}), 403)
	check(request("GET", "/api/state", nil, map[string]string{"Authorization": "Bearer " + strings.Repeat("a", 32), "Host": "evil.test"}), 403)
	check(request("GET", "/api/connection", nil, map[string]string{"Authorization": "Bearer " + strings.Repeat("a", 32)}), 403)
	response := request("GET", "/api/bootstrap", nil, nil)
	if response.StatusCode != 200 {
		t.Fatalf("bootstrap: %d", response.StatusCode)
	}
	cookies := response.Cookies()
	_ = response.Body.Close()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected UI cookie %#v", cookies)
	}
	check(request("GET", "/api/state", nil, map[string]string{"Cookie": cookies[0].String()}), 200)
	check(request("GET", "/api/connection", nil, map[string]string{"Cookie": cookies[0].String()}), 200)
	check(request("POST", "/api/command", []byte(`{"type":"profile.delete","profileId":"p","extra":true}`), map[string]string{"Cookie": cookies[0].String()}), 400)
	check(request("POST", "/api/command", []byte(`{"type":"profile.delete","profileId":"p"}`), map[string]string{"Authorization": "Bearer " + strings.Repeat("a", 32), "X-Aperture-Client": "test-agent"}), 200)
	if fake.principal.Kind != "agent" || fake.principal.ID != "test-agent" || fake.command.Type != "profile.delete" {
		t.Fatalf("wrong command principal: %#v %#v", fake.principal, fake.command)
	}
}

func TestPracticePostsPersistAndUncertainCommit(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeWorkspace{}
	service, err := New(fake, Options{DataDir: dir, Token: strings.Repeat("b", 32)})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(service.Handler())
	post := map[string]string{"id": "a9608b8f-2b51-4fb7-95a9-84c41de90f4e", "title": "中文 🌱", "body": "Draft retained", "mode": "uncertain"}
	payload, _ := json.Marshal(post)
	response, err := http.Post(httpServer.URL+"/lab/posts", "application/json", bytes.NewReader(payload))
	if err == nil {
		response.Body.Close()
		t.Fatalf("uncertain mode unexpectedly returned HTTP %d", response.StatusCode)
	}
	httpServer.Close()
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	service, err = New(fake, Options{DataDir: dir, Token: strings.Repeat("b", 32)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	httpServer = httptest.NewServer(service.Handler())
	defer httpServer.Close()
	response, err = http.Get(httpServer.URL + "/lab/posts")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var result struct {
		Posts []practicePost `json:"posts"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if len(result.Posts) != 1 || result.Posts[0].Title != "中文 🌱" {
		t.Fatalf("posts did not persist: %#v", result.Posts)
	}
}

func TestUploadStoredPrivatelyWithUUID(t *testing.T) {
	dir := t.TempDir()
	service, err := New(&fakeWorkspace{}, Options{DataDir: dir, Token: strings.Repeat("c", 32)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	httpServer := httptest.NewServer(service.Handler())
	defer httpServer.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("file", "note.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write([]byte("private file"))
	_ = writer.Close()
	request, err := http.NewRequest(http.MethodPost, httpServer.URL+"/api/uploads", &body)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+strings.Repeat("c", 32))
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		raw, _ := io.ReadAll(response.Body)
		t.Fatalf("upload status %d: %s", response.StatusCode, raw)
	}
	var uploaded struct {
		FileID string `json:"fileId"`
		Bytes  int64  `json:"bytes"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(uploaded.FileID) || uploaded.Bytes != 12 {
		t.Fatalf("upload response %#v", uploaded)
	}
	stored, err := os.ReadFile(filepath.Join(dir, "uploads", uploaded.FileID))
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != "private file" {
		t.Fatalf("stored contents: %q", stored)
	}
	info, err := os.Stat(filepath.Join(dir, "uploads", uploaded.FileID))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("upload permissions: %o", info.Mode().Perm())
	}
}

func TestMissingStaticAssetDoesNotReturnAppHTML(t *testing.T) {
	assets := t.TempDir()
	if err := os.WriteFile(filepath.Join(assets, "index.html"), []byte("<title>Aperture</title>"), 0600); err != nil {
		t.Fatal(err)
	}
	service, err := New(&fakeWorkspace{}, Options{DataDir: t.TempDir(), AssetDir: assets, Token: strings.Repeat("d", 32)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	httpServer := httptest.NewServer(service.Handler())
	defer httpServer.Close()
	response, err := http.Get(httpServer.URL + "/assets/missing.js")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != 404 || bytes.Contains(body, []byte("<title>Aperture")) {
		t.Fatalf("missing asset returned status %d: %s", response.StatusCode, body)
	}
	request, err := http.NewRequest(http.MethodGet, httpServer.URL+"/browser/session", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ = io.ReadAll(response.Body)
	if response.StatusCode != 200 || !bytes.Contains(body, []byte("<title>Aperture")) {
		t.Fatalf("SPA route returned status %d: %s", response.StatusCode, body)
	}
}
