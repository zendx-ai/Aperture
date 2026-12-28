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
	"time"

	"aperture/internal/api/apitest"
	"aperture/internal/buildinfo"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type fakeWorkspace struct {
	principal    domain.Principal
	command      domain.Command
	artifactPath string
}

func (f *fakeWorkspace) StateFor(context.Context, domain.Principal) (domain.WorkspaceState, error) {
	return domain.WorkspaceState{Version: buildinfo.Current().Version, Profiles: []domain.Profile{}}, nil
}
func (f *fakeWorkspace) CapacityFor(context.Context, domain.Principal) (domain.WorkspaceCapacity, error) {
	return domain.WorkspaceCapacity{Max: 3, Available: 3, Holders: []domain.CapacityHolder{}}, nil
}
func (f *fakeWorkspace) Execute(_ context.Context, c domain.Command, p domain.Principal) (domain.CommandResult, error) {
	f.command = c
	f.principal = p
	return domain.CommandResult{Data: domain.CommandData{}, State: &domain.WorkspaceState{Version: buildinfo.Current().Version}}, nil
}
func (f *fakeWorkspace) Preview(_ context.Context, _ string, p domain.Principal) ([]byte, error) {
	f.principal = p
	return []byte("\x89PNG\r\n\x1a\n"), nil
}
func (f *fakeWorkspace) PreviewWithMeta(context.Context, string, domain.Principal, domain.PreviewUse) (domain.PreviewFrame, error) {
	return domain.PreviewFrame{}, domain.ErrNotImplemented
}
func (f *fakeWorkspace) ArtifactFile(string) (string, string, string, error) {
	return f.artifactPath, "clip.webm", "video/webm", nil
}
func (f *fakeWorkspace) SubscribeEvents(string, domain.Principal, func(workspace.WorkspaceEvent, domain.Principal) (workspace.WorkspaceEvent, bool)) *workspace.EventSubscription {
	return nil
}
func (f *fakeWorkspace) ExternalTicket(context.Context, string, bool, time.Time, func(string) bool) (workspace.ExternalCDPAccess, error) {
	return workspace.ExternalCDPAccess{}, domain.ErrNotImplemented
}
func (f *fakeWorkspace) EndExternal(context.Context, string, int, string) error {
	return domain.ErrNotImplemented
}
func (f *fakeWorkspace) EndExternalAttachments(context.Context) error { return nil }
func (f *fakeWorkspace) PrepareArchiveWriter(context.Context, string, string, bool, domain.Principal) (func(io.Writer) error, error) {
	return nil, domain.ErrNotImplemented
}
func (f *fakeWorkspace) ImportArchiveFile(context.Context, string, string, domain.Principal) (*domain.Profile, *domain.Proxy, error) {
	return nil, nil, domain.ErrNotImplemented
}
func (f *fakeWorkspace) OpenScreencast(context.Context, string, domain.Principal) (*workspace.ScreencastSession, error) {
	return nil, domain.ErrNotImplemented
}
func (f *fakeWorkspace) Close() error { return nil }

func TestHTTPAuthOriginAndUITransport(t *testing.T) {
	fake := &fakeWorkspace{}
	service, err := New(fake, Options{DataDir: privateTempDir(t), MCPCommand: "/bin/aperture"})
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
	check(request("GET", "/api/state", nil, map[string]string{"Authorization": "Bearer " + apitest.GeneratedToken(t, service.options.DataDir), "Origin": "https://evil.test"}), 403)
	check(request("GET", "/api/state", nil, map[string]string{"Authorization": "Bearer " + apitest.GeneratedToken(t, service.options.DataDir), "Sec-Fetch-Site": "cross-site"}), 403)
	check(request("GET", "/api/state", nil, map[string]string{"Authorization": "Bearer " + apitest.GeneratedToken(t, service.options.DataDir), "Host": "evil.test"}), 403)
	check(request("GET", "/api/connection", nil, map[string]string{"Authorization": "Bearer " + apitest.GeneratedToken(t, service.options.DataDir)}), 403)
	// The origin alone, which a managed browser can load, grants no human cookie.
	for _, secret := range []string{"", strings.Repeat("0", len(service.uiSecret))} {
		response := request("GET", "/api/bootstrap", nil, map[string]string{"X-Aperture-Bootstrap": secret})
		if response.StatusCode != 401 || len(response.Cookies()) != 0 {
			t.Fatalf("bootstrap without the launch secret: %d %v", response.StatusCode, response.Cookies())
		}
		_ = response.Body.Close()
	}
	if launch := service.LaunchURL(httpServer.URL); launch != httpServer.URL+"/#bootstrap="+service.uiSecret {
		t.Fatalf("launch URL %q", launch)
	}
	response := request("GET", "/api/bootstrap", nil, map[string]string{"X-Aperture-Bootstrap": service.uiSecret})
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
	for _, body := range []string{
		`{"type":"profile.delete","profileId":"p","action":{"type":"reload"}}`,
		`{"type":"session.act","sessionId":"s","action":{"type":"reload","text":"ignored"}}`,
		`{"type":"session.act","sessionId":"s","action":{"type":"fill","selector":"input"}}`,
		`{"type":"session.act","sessionId":"s","requestId":"","action":{"type":"reload"}}`,
	} {
		check(request("POST", "/api/command", []byte(body), map[string]string{"Cookie": cookies[0].String()}), 400)
	}
	check(request("POST", "/api/command", []byte(`{"type":"profile.delete","profileId":"p"}`), map[string]string{"Authorization": "Bearer " + apitest.GeneratedToken(t, service.options.DataDir), "X-Aperture-Client": "test-agent"}), 200)
	if fake.principal.Kind != "agent" || fake.principal.ID != "test-agent" || fake.command.Type != "profile.delete" {
		t.Fatalf("wrong command principal: %#v %#v", fake.principal, fake.command)
	}
}

func TestPracticePostsPersistAndUncertainCommit(t *testing.T) {
	dir := privateTempDir(t)
	fake := &fakeWorkspace{}
	service, err := New(fake, Options{DataDir: dir})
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
	service, err = New(fake, Options{DataDir: dir})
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
	dir := privateTempDir(t)
	service, err := New(&fakeWorkspace{}, Options{DataDir: dir})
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
	request.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, service.options.DataDir))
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
		SHA256 string `json:"sha256"`
		Bytes  int64  `json:"bytes"`
	}
	if err := json.NewDecoder(response.Body).Decode(&uploaded); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(uploaded.FileID) || uploaded.Bytes != 12 {
		t.Fatalf("upload response %#v", uploaded)
	}
	if uploaded.SHA256 != "d55950afe0265feca77a3a811912ef5eb050856afc8e2cf8a6b10f5072ebee68" {
		t.Fatalf("upload digest missing or incorrect: %s", uploaded.SHA256)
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
	service, err := New(&fakeWorkspace{}, Options{DataDir: privateTempDir(t), AssetDir: assets})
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

func TestArtifactFileSupportsByteRanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clip.webm")
	if err := os.WriteFile(path, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	service, err := New(&fakeWorkspace{artifactPath: path}, Options{DataDir: privateTempDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	httpServer := httptest.NewServer(service.Handler())
	defer httpServer.Close()
	request, err := http.NewRequest(http.MethodGet, httpServer.URL+"/api/artifacts/artifact-1/file", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, service.options.DataDir))
	request.Header.Set("Range", "bytes=2-5")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != 206 || string(body) != "2345" || response.Header.Get("Content-Range") != "bytes 2-5/10" || response.Header.Get("Content-Type") != "video/webm" {
		t.Fatalf("range response %d %q %#v", response.StatusCode, body, response.Header)
	}
}

func TestHumanExternalOpenAndQuotedSetupCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "work space's")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var opened string
	service, err := New(&fakeWorkspace{}, Options{DataDir: dir, MCPCommand: "/tmp/Aperture App's/Aperture", DockerDir: "/tmp/docker files", OpenExternal: func(value string) error { opened = value; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	httpServer := httptest.NewServer(service.Handler())
	defer httpServer.Close()
	cookie := bootstrapUI(t, service, httpServer.URL)
	request, err := http.NewRequest(http.MethodGet, httpServer.URL+"/api/connection", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.AddCookie(cookie)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var connection struct {
		Setup map[string]string `json:"setup"`
	}
	if err := json.NewDecoder(response.Body).Decode(&connection); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(connection.Setup["chromium"], "work space'\\''s") || !strings.Contains(connection.Setup["fingerprint"], "docker files") || !strings.Contains(connection.Setup["fingerprint"], "setup-fingerprint") {
		t.Fatalf("setup commands %#v", connection.Setup)
	}
	post := func(body string, agent bool) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, httpServer.URL+"/api/open-external", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if agent {
			req.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, service.options.DataDir))
		} else {
			req.AddCookie(cookie)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	response = post(`{"url":"https://example.org/article?q=1"}`, true)
	_ = response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatalf("agent external open status %d", response.StatusCode)
	}
	response = post(`{"url":"javascript:alert(1)"}`, false)
	_ = response.Body.Close()
	if response.StatusCode != 400 {
		t.Fatalf("script external open status %d", response.StatusCode)
	}
	response = post(`{"url":"https://example.org/article?q=1"}`, false)
	_ = response.Body.Close()
	if response.StatusCode != 200 || opened != "https://example.org/article?q=1" {
		t.Fatalf("external open status %d URL %q", response.StatusCode, opened)
	}
}

func privateTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func (f *fakeWorkspace) RevokeCredential(context.Context, string) error { return nil }
func (f *fakeWorkspace) Diagnostics(context.Context) (domain.WorkspaceDiagnostics, error) {
	return domain.WorkspaceDiagnostics{Version: buildinfo.Current().Version}, nil
}

func bootstrapUI(t *testing.T, s *Server, base string) *http.Cookie {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+"/api/bootstrap", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Aperture-Bootstrap", s.uiSecret)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || len(response.Cookies()) != 1 {
		t.Fatalf("bootstrap: %d", response.StatusCode)
	}
	return response.Cookies()[0]
}

func TestSuppliedLaunchSecretMustBeStrong(t *testing.T) {
	for _, weak := range []string{"short", strings.Repeat("a", 31) + "+"} {
		if _, err := New(&fakeWorkspace{}, Options{DataDir: privateTempDir(t), UISecret: weak}); err == nil {
			t.Fatalf("unsafe supplied launch secret %q was accepted", weak)
		}
	}
	secret := strings.Repeat("s", 32)
	service, err := New(&fakeWorkspace{}, Options{DataDir: privateTempDir(t), UISecret: secret})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if !strings.HasSuffix(service.LaunchURL("http://127.0.0.1:1"), "#bootstrap="+secret) {
		t.Fatal("supplied launch secret was not used")
	}
}

func TestStrictJSONRoutesPreserveErrorBodies(t *testing.T) {
	service, err := New(&fakeWorkspace{}, Options{DataDir: privateTempDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)
	for _, test := range []struct{ path, body, code, message, details string }{
		{"/api/command", `{"type":"profile.delete","profileId":"p"} {}`, "INVALID_COMMAND", "Supply one JSON command.", "command"},
		{"/api/command", `{"type":"profile.delete","profileId":"p"} trailing`, "INVALID_COMMAND", "Supply one JSON command.", "command"},
		{"/api/command", `null {}`, "INVALID_COMMAND", `unsupported type ""`, "command"},
		{"/api/command", `{"type":"profile.delete","profileId":"p","extra":true} {}`, "INVALID_COMMAND", `json: unknown field "extra"`, "command"},
		{"/api/command", `{"type":"profile.update","profileId":"a","profile\u0049d":"b","input":{"name":"Renamed"}}`, "INVALID_COMMAND", "Repeated fields are not allowed.", "command"},
		{"/api/command", `{"type":"profile.create","input":{"name":"First"},"input":{"name":"Second"}}`, "INVALID_COMMAND", "Repeated fields are not allowed.", "command"},
		{"/api/command", `{"type":"session.observe","sessionId":"s","scope":{"selector":"#one","selector":"#two"}}`, "INVALID_COMMAND", "Repeated fields are not allowed.", "command"},
		{"/api/command", `{"type":"session.act","sessionId":"s","action":{"type":"wait","condition":{"text":"first","text":"second","state":"visible"},"timeoutMs":1000}}`, "INVALID_COMMAND", "Repeated fields are not allowed.", "command"},
		{"/api/command", `{"type":"session.act","sessionId":"s","action":{"type":"fill","selector":"#one","selector":"#two","text":"test"}}`, "INVALID_COMMAND", "Repeated fields are not allowed.", "command"},
		{"/api/connection/tokens", `{"name":"Reader","scope":"read"} {}`, "INVALID_TOKEN", "Supply one token configuration.", ""},
		{"/api/connection/tokens", `{"name":"Reader","scope":"read"} trailing`, "INVALID_TOKEN", "Supply one token configuration.", ""},
		{"/api/connection/tokens", `{"name":"Reader","scope":"invalid"} {}`, "INVALID_TOKEN", "Choose a name and read, run or admin scope.", ""},
		{"/api/connection/tokens", `{"name":"Reader","scope":"read","extra":true} {}`, "INVALID_TOKEN", "Choose a name and read, run or admin scope.", ""},
	} {
		t.Run(test.body+test.path, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodPost, server.URL+test.path, strings.NewReader(test.body))
			if err != nil {
				t.Fatal(err)
			}
			request.AddCookie(cookie)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var body struct {
				Error map[string]string `json:"error"`
			}
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != 400 || body.Error["code"] != test.code || body.Error["message"] != test.message || body.Error["details"] != test.details {
				t.Fatalf("HTTP %d: %#v", response.StatusCode, body.Error)
			}
			if test.details == "" {
				if _, exists := body.Error["details"]; exists {
					t.Fatal("empty details field was added")
				}
			}
		})
	}
}

func TestPreviewPassesAuthenticatedPrincipal(t *testing.T) {
	fake := &fakeWorkspace{}
	service, err := New(fake, Options{DataDir: privateTempDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()

	readSecret, _, err := service.tokens.Create("Reader", "read")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/sessions/session-1/preview.jpg", nil)
	req.Header.Set("Authorization", "Bearer "+readSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || fake.principal.Kind != "agent" {
		t.Fatalf("expected read bearer principal kind=agent, status=%d principal=%+v", resp.StatusCode, fake.principal)
	}

	cookie := bootstrapUI(t, service, server.URL)
	uiReq, _ := http.NewRequest(http.MethodGet, server.URL+"/api/sessions/session-1/preview.jpg", nil)
	uiReq.AddCookie(cookie)
	uiResp, err := http.DefaultClient.Do(uiReq)
	if err != nil {
		t.Fatal(err)
	}
	uiResp.Body.Close()
	if uiResp.StatusCode != 200 || fake.principal.Kind != "human" {
		t.Fatalf("expected UI principal kind=human, status=%d principal=%+v", uiResp.StatusCode, fake.principal)
	}
}
