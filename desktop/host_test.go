package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"aperture/internal/api"
	"aperture/internal/api/apitest"
	"aperture/internal/domain"
	"aperture/internal/launch"
	"aperture/internal/workspace"
)

type waitingBrowser struct {
	domain.UnimplementedWave3Runtime
	entered chan struct{}
	once    sync.Once
}

func (b *waitingBrowser) Engines(context.Context) ([]domain.EngineStatus, error) {
	v := "test"
	return []domain.EngineStatus{{ID: "chromium", Name: "Chromium", Available: true, Version: &v}}, nil
}
func (b *waitingBrowser) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return b.Info(ctx, in.SessionID)
}
func (b *waitingBrowser) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (b *waitingBrowser) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	p := "page-1"
	return domain.RuntimeSessionInfo{Version: "test", Pages: []domain.PageInfo{{ID: p, URL: "https://example.test", Title: "Test"}}, ActivePageID: &p, Metrics: domain.SessionMetrics{MemorySource: "unavailable"}}, nil
}
func (b *waitingBrowser) Observe(_ context.Context, id, _ string, options ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{SessionID: id, PageID: "page-1", URL: "https://example.test", Revision: 1, Elements: []domain.ElementReference{}}, nil
}

var errWave2 = &workspace.Error{Code: "not_implemented", Message: "Wave 2 runtime is not implemented.", StatusCode: 501}

func (b *waitingBrowser) PageInfo(context.Context, string, string) (domain.PageInfo, error) {
	return domain.PageInfo{ID: "page-1", Revision: 1, URL: "https://example.test", Title: "Test"}, nil
}
func (b *waitingBrowser) Evaluate(context.Context, string, domain.EvaluateInput) (domain.EvaluationResult, error) {
	return domain.EvaluationResult{}, errWave2
}
func (b *waitingBrowser) Console(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{}, errWave2
}
func (b *waitingBrowser) Network(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{}, errWave2
}
func (b *waitingBrowser) Downloads(context.Context, string) ([]domain.Download, error) {
	return nil, errWave2
}
func (b *waitingBrowser) RespondDialog(context.Context, string, domain.DialogResponse) error {
	return errWave2
}
func (b *waitingBrowser) CDPEndpoint(context.Context, string) (string, error) { return "", errWave2 }
func (b *waitingBrowser) DraftDigest(context.Context, string, ...domain.Locator) (string, error) {
	return "digest", nil
}
func (b *waitingBrowser) Act(ctx context.Context, _ string, _ domain.BrowserAction, _ ...domain.InputPolicy) error {
	b.once.Do(func() { close(b.entered) })
	<-ctx.Done()
	return ctx.Err()
}
func (b *waitingBrowser) Extract(context.Context, string, domain.ExtractInput) (domain.Extraction, error) {
	return domain.Extraction{}, nil
}
func (b *waitingBrowser) Verify(context.Context, string, domain.Verification) (domain.VerificationResult, error) {
	return domain.VerificationResult{}, nil
}
func (b *waitingBrowser) Screenshot(context.Context, string) ([]byte, error) { return nil, nil }
func (b *waitingBrowser) Record(context.Context, string, bool) (*domain.RuntimeArtifact, error) {
	return nil, nil
}
func (b *waitingBrowser) CapturePage(context.Context, string, domain.PageCaptureInput) (domain.PageCapture, error) {
	return domain.PageCapture{}, nil
}
func (b *waitingBrowser) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{}, nil
}
func (b *waitingBrowser) SetRunScope(context.Context, string, []string) error { return nil }
func (b *waitingBrowser) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (b *waitingBrowser) ConfigureProfileEngine(context.Context, string, domain.ProfileEnginePolicy) error {
	return nil
}
func (b *waitingBrowser) Close() error { return nil }

func TestShutdownCancelsActiveRequestBeforeHTTPDrain(t *testing.T) {
	dir := t.TempDir()
	runtime := &waitingBrowser{entered: make(chan struct{})}
	ws, err := workspace.New(dir, runtime)
	if err != nil {
		t.Fatal(err)
	}
	name, _ := json.Marshal(map[string]string{"name": "Shutdown test"})
	human := domain.Principal{Kind: "human", ID: "local-user"}
	agent := domain.Principal{Kind: "agent", ID: "shutdown-test", CredentialID: "default"}
	created, err := ws.Execute(context.Background(), domain.Command{Type: "profile.create", Input: name}, human)
	if err != nil {
		t.Fatal(err)
	}
	started, err := ws.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: created.Data.Profile.ID}, agent)
	if err != nil {
		t.Fatal(err)
	}
	server, err := api.New(ws, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := server.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := &launch.Service{Server: server, Workspace: ws, URL: endpoint}
	defer service.Close()
	command := domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "#button"}}
	body, _ := json.Marshal(command)
	request, err := http.NewRequest(http.MethodPost, endpoint+"/api/command", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, dir))
	request.Header.Set("X-Aperture-Client", agent.ID)
	request.Header.Set("Content-Type", "application/json")
	requestDone := make(chan error, 1)
	go func() {
		response, err := http.DefaultClient.Do(request)
		if err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
		}
		requestDone <- err
	}()
	select {
	case <-runtime.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("browser action did not begin")
	}
	closed := make(chan error, 1)
	start := time.Now()
	go func() { closed <- service.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
		if time.Since(start) > 3*time.Second {
			t.Fatal("shutdown waited for HTTP drain before cancelling the action")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("active request held shutdown past the cancellation bound")
	}
	select {
	case <-requestDone:
	case <-time.After(time.Second):
		t.Fatal("cancelled HTTP request did not finish")
	}
}

func TestInstanceIDIsScopedToWorkspace(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()
	if instanceID(first) != instanceID(first) {
		t.Fatal("same workspace changed instance ID")
	}
	if instanceID(first) == instanceID(second) {
		t.Fatal("different workspaces share an instance ID")
	}
}

func TestNewWorkspaceInstanceIDSurvivesSymlinkResolution(t *testing.T) {
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skip(err)
	}
	future := filepath.Join(alias, "new", "workspace")
	before := instanceID(future)
	if err := os.MkdirAll(filepath.Join(root, "new", "workspace"), 0700); err != nil {
		t.Fatal(err)
	}
	if before != instanceID(future) || before != instanceID(filepath.Join(root, "new", "workspace")) {
		t.Fatal("workspace changed instance identity after first creation")
	}
}

func TestTokenRotationCancelsInputAndFencesPriorLease(t *testing.T) {
	dir := t.TempDir()
	runtime := &waitingBrowser{entered: make(chan struct{})}
	ws, err := workspace.New(dir, runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	human := domain.Principal{Kind: "human", ID: "local-user"}
	agent := domain.Principal{Kind: "agent", ID: "rotation-agent", CredentialID: "default"}
	created, err := ws.Execute(context.Background(), domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Rotation"}`)}, human)
	if err != nil {
		t.Fatal(err)
	}
	started, err := ws.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: created.Data.Profile.ID}, agent)
	if err != nil {
		t.Fatal(err)
	}
	server, err := api.New(ws, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := server.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	action := domain.Command{Type: "session.act", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, Action: &domain.BrowserAction{Type: "click", Selector: "#button"}}
	body, _ := json.Marshal(action)
	request, _ := http.NewRequest("POST", endpoint+"/api/command", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, dir))
	request.Header.Set("X-Aperture-Client", agent.ID)
	done := make(chan struct{})
	go func() {
		response, err := http.DefaultClient.Do(request)
		if err == nil {
			io.Copy(io.Discard, response.Body)
			response.Body.Close()
		}
		close(done)
	}()
	select {
	case <-runtime.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("mediated input did not begin")
	}
	launch, err := url.Parse(server.LaunchURL(endpoint))
	if err != nil {
		t.Fatal(err)
	}
	bootstrapRequest, _ := http.NewRequest("GET", endpoint+"/api/bootstrap", nil)
	bootstrapRequest.Header.Set("X-Aperture-Bootstrap", strings.TrimPrefix(launch.Fragment, "bootstrap="))
	bootstrap, err := http.DefaultClient.Do(bootstrapRequest)
	if err != nil {
		t.Fatal(err)
	}
	cookie := bootstrap.Cookies()[0]
	bootstrap.Body.Close()
	rotate, _ := http.NewRequest("POST", endpoint+"/api/connection/tokens/default/rotate", strings.NewReader(`{}`))
	rotate.AddCookie(cookie)
	response, err := http.DefaultClient.Do(rotate)
	if err != nil {
		t.Fatal(err)
	}
	var rotated struct {
		Token string `json:"token"`
	}
	json.NewDecoder(response.Body).Decode(&rotated)
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatalf("rotation status %d", response.StatusCode)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("rotation did not cancel input")
	}
	pacing := domain.Command{Type: "session.pacing", SessionID: started.Data.Session.ID, Lease: started.Data.Lease, InputMode: "instant"}
	body, _ = json.Marshal(pacing)
	request, _ = http.NewRequest("POST", endpoint+"/api/command", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+rotated.Token)
	request.Header.Set("X-Aperture-Client", agent.ID)
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode == 200 {
		t.Fatal("replacement credential reused the revoked lease")
	}
}

func TestDesktopProfileLinkSkipsExternalHandoff(t *testing.T) {
	fixture := `
let click;
let opened = 0;
let prevented = 0;
globalThis.document = {addEventListener: (name, handler) => { click = handler; }};
globalThis.location = {href:'http://127.0.0.1:4318/', origin:'http://127.0.0.1:4318'};
globalThis.fetch = async () => { opened++; return {ok:true}; };
globalThis.window = {dispatchEvent: () => {}};
globalThis.Element = class {
  constructor(marked) {this.href = 'https://example.test/record';this.marked = marked;}
  closest(selector) {return selector==='a[href]' ? this : this.marked ? this : null;}
};
`
	checks := `
click({target:new Element(true), preventDefault:()=>{prevented++;}});
if (opened !== 0 || prevented !== 0) throw new Error('Open in profile was handed to the OS browser');
click({target:new Element(false), preventDefault:()=>{prevented++;}});
if (opened !== 1 || prevented !== 1) throw new Error('Ordinary external link did not use the OS handoff');
`
	command := exec.Command("node", "--input-type=module", "-e", fixture+desktopLinkInterceptor+checks)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("desktop interceptor: %v\n%s", err, output)
	}
}
