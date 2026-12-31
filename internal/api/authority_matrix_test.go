package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"
)

// This is the browser boundary; every command uses the real Workspace and Store.
type matrixBrowser struct {
	domain.UnimplementedWave3Runtime
}

func (matrixBrowser) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{}, nil
}
func (matrixBrowser) Launch(context.Context, domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{}, &workspace.Error{Code: "engine_unavailable", Message: "No test browser.", StatusCode: 409}
}
func (matrixBrowser) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) { return nil, nil }
func (matrixBrowser) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{}, nil
}
func (matrixBrowser) Observe(context.Context, string, string, ...domain.ObserveOptions) (domain.Observation, error) {
	return domain.Observation{}, nil
}
func (matrixBrowser) DraftDigest(context.Context, string, ...domain.Locator) (string, error) {
	return "", nil
}
func (matrixBrowser) Act(context.Context, string, domain.BrowserAction, ...domain.InputPolicy) error {
	return nil
}
func (matrixBrowser) Extract(context.Context, string, domain.ExtractInput) (domain.Extraction, error) {
	return domain.Extraction{}, nil
}
func (matrixBrowser) Verify(context.Context, string, domain.Verification) (domain.VerificationResult, error) {
	return domain.VerificationResult{}, nil
}
func (matrixBrowser) Screenshot(context.Context, string) ([]byte, error) { return nil, nil }
func (matrixBrowser) Pick(context.Context, string, domain.PickInput) (domain.PickResult, error) {
	return domain.PickResult{}, nil
}
func (matrixBrowser) Record(context.Context, string, bool) (*domain.RuntimeArtifact, error) {
	return nil, nil
}
func (matrixBrowser) CapturePage(context.Context, string, domain.PageCaptureInput) (domain.PageCapture, error) {
	return domain.PageCapture{}, nil
}
func (matrixBrowser) ReadBindingTarget(context.Context, string, domain.BindingTarget) (domain.BindingValue, error) {
	return domain.BindingValue{}, nil
}
func (matrixBrowser) SetRunScope(context.Context, string, []string) error { return nil }
func (matrixBrowser) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (matrixBrowser) ConfigureProfileEngine(context.Context, string, domain.ProfileEnginePolicy) error {
	return nil
}
func (matrixBrowser) DiscoverAndroidDevices(context.Context) ([]domain.Device, error) {
	return []domain.Device{}, nil
}
func (matrixBrowser) Close() error { return nil }

func TestHTTPAuthorityMatrix(t *testing.T) {
	commands := map[domain.Authority][]string{
		domain.AuthorityRead:  {`{"type":"pageLoading.preview","input":{"url":"https://fixture.invalid/pic","resource":"image"}}`, `{"type":"collection.records","collectionId":"missing"}`, `{"type":"operation.list"}`, `{"type":"session.observe","sessionId":"missing"}`, `{"type":"task.defaults"}`, `{"type":"task.list"}`, `{"type":"task.get","taskId":"missing"}`, `{"type":"run.get","runId":"missing"}`, `{"type":"run.list"}`, `{"type":"run.records","runId":"missing"}`, `{"type":"run.events","runId":"missing"}`, `{"type":"run.compare","runId":"missing"}`, `{"type":"session.downloads","sessionId":"missing"}`, `{"type":"session.console","sessionId":"missing"}`, `{"type":"session.network","sessionId":"missing"}`, `{"type":"session.files","sessionId":"missing"}`, `{"type":"attention.list"}`, `{"type":"proxy.list"}`, `{"type":"bulk.get","operationId":"missing"}`, `{"type":"profile.identity","profileId":"missing"}`, `{"type":"session.health","sessionId":"missing"}`, `{"type":"session.waitForChallenge","sessionId":"missing"}`},
		domain.AuthorityRun:   {`{"type":"session.bind","sessionId":"missing","input":{},"requestId":"bind"}`, `{"type":"session.start","profileId":"missing"}`, `{"type":"session.quick"}`, `{"type":"session.restart","sessionId":"missing"}`, `{"type":"session.stop","sessionId":"missing"}`, `{"type":"session.acquire","sessionId":"missing","owner":"matrix"}`, `{"type":"session.pacing","sessionId":"missing","inputMode":"rules"}`, `{"type":"session.release","sessionId":"missing"}`, `{"type":"session.attention","sessionId":"missing","reason":"test"}`, `{"type":"session.act","sessionId":"missing","action":{"type":"click","selector":"button"}}`, `{"type":"session.batch","sessionId":"missing","input":{"actions":[{"type":"click","selector":"button"}]}}`, `{"type":"session.rows","sessionId":"missing","input":{"selector":"main li"}}`, `{"type":"session.extract","sessionId":"missing","input":{}}`, `{"type":"session.screenshot","sessionId":"missing"}`, `{"type":"proposal.create","sessionId":"missing","title":"test","action":{"type":"click","selector":"button"},"verification":{}}`, `{"type":"proposal.verify","proposalId":"missing"}`, `{"type":"collection.export","collectionId":"missing","format":"json"}`, `{"type":"task.preview","sessionId":"missing"}`, `{"type":"run.start","taskId":"missing","requestId":"start"}`, `{"type":"run.repeat","runId":"missing","requestId":"repeat"}`, `{"type":"run.pause","runId":"missing","requestId":"pause"}`, `{"type":"run.cancel","runId":"missing","requestId":"cancel"}`, `{"type":"run.resume","runId":"missing","input":{},"requestId":"resume"}`, `{"type":"run.export","runId":"missing","format":"json","requestId":"export"}`, `{"type":"session.recover","sessionId":"missing","requestId":"recover"}`, `{"type":"session.evaluate","sessionId":"missing","expression":"1","world":"isolated","requestId":"evaluate"}`, `{"type":"profile.open","profileId":"missing","url":"https://example.test","requestId":"open"}`, `{"type":"proxy.check","proxyId":"missing"}`, `{"type":"session.fetch","sessionId":"missing","input":{"url":"https://example.test/data"}}`, `{"type":"session.pageLoading","sessionId":"missing","input":{"pageLoading":null}}`},
		domain.AuthorityAdmin: {`{"type":"session.overrides","sessionId":"missing","input":{"operation":"list"}}`, `{"type":"profile.keep","profileId":"missing","name":"kept","requestId":"keep"}`, `{"type":"profile.create","input":{"name":"Matrix"}}`, `{"type":"profile.update","profileId":"missing","input":{}}`, `{"type":"profile.duplicate","profileId":"missing"}`, `{"type":"profile.delete","profileId":"missing"}`, `{"type":"collection.delete","collectionId":"missing"}`, `{"type":"checkpoint.create","profileId":"missing"}`, `{"type":"checkpoint.restore","checkpointId":"missing"}`, `{"type":"retention.update","input":{"enabled":false,"operationsDays":90,"runsDays":180,"artifactsDays":90}}`, `{"type":"retention.preview"}`, `{"type":"retention.prune","previewId":"missing","requestId":"prune"}`, `{"type":"task.save","input":{},"requestId":"save"}`, `{"type":"task.archive","taskId":"missing","input":{},"requestId":"archive"}`, `{"type":"session.attach","sessionId":"missing","requestId":"attach"}`, `{"type":"session.detach","sessionId":"missing"}`, `{"type":"proxy.create","input":{"line":"http://proxy.test:8080"},"requestId":"pc"}`, `{"type":"proxy.update","proxyId":"missing","input":{"name":"X"}}`, `{"type":"proxy.delete","proxyId":"missing"}`, `{"type":"proxy.paste","input":{"lines":["http://proxy.test:8080"]},"requestId":"pp"}`, `{"type":"proxy.rotate","proxyId":"missing","requestId":"pr"}`, `{"type":"group.create","input":{"name":"G"}}`, `{"type":"group.update","groupId":"missing","input":{"name":"G"}}`, `{"type":"group.delete","groupId":"missing"}`, `{"type":"profile.bulk","input":{"action":"trash","profileIds":["missing"],"params":{}},"requestId":"pb"}`, `{"type":"template.create","input":{"name":"T","settings":{}}}`, `{"type":"template.update","templateId":"missing","input":{"name":"T"}}`, `{"type":"template.delete","templateId":"missing"}`, `{"type":"template.instantiate","templateId":"missing","input":{"count":1},"requestId":"ti"}`, `{"type":"profile.trash","profileId":"missing"}`, `{"type":"profile.restore","profileId":"missing"}`, `{"type":"profile.cleanupPlan","profileId":"missing"}`, `{"type":"profile.purge","profileId":"missing","requestId":"ppg"}`, `{"type":"task.delete","taskId":"missing"}`, `{"type":"run.delete","runId":"missing"}`, `{"type":"checkpoint.delete","checkpointId":"missing"}`, `{"type":"artifact.delete","artifactId":"missing"}`, `{"type":"cookie.export","profileId":"missing","format":"json"}`, `{"type":"cookie.import","profileId":"missing","input":{"format":"json","mode":"merge","fileId":"missing"},"requestId":"ci"}`, `{"type":"profile.importCsv","input":{"fileId":"missing"},"requestId":"csv"}`, `{"type":"profile.cloneWarm","profileId":"missing"}`},
		domain.AuthorityHuman: {`{"type":"outcome.reconcile","kind":"evaluations","sessionId":"ended","members":[{"id":"missing","expectedRevision":1}],"outcome":"unresolved","reason":"Checked","requestId":"batch"}`, `{"type":"session.show","sessionId":"missing"}`, `{"type":"session.reopen","sessionId":"missing","display":"window"}`, `{"type":"session.stopIdle","input":{}}`, `{"type":"session.takeover","sessionId":"missing"}`, `{"type":"session.resume","sessionId":"missing"}`, `{"type":"session.record","sessionId":"missing","enabled":false}`, `{"type":"session.pick","sessionId":"missing","ref":"r1"}`, `{"type":"profile.enginePolicy","profileId":"missing","input":{},"requestId":"policy"}`, `{"type":"proposal.approve","proposalId":"missing"}`, `{"type":"proposal.reject","proposalId":"missing"}`, `{"type":"settings.update","input":{}}`, `{"type":"run.accept","runId":"missing","input":{},"requestId":"accept"}`, `{"type":"session.dialog","sessionId":"missing","dialogId":"dialog","accept":false}`, `{"type":"outcome.reconcile","kind":"operation","id":"missing","outcome":"unresolved","reason":"Review","expectedRevision":1,"requestId":"reconcile"}`, `{"type":"proxy.acceptCountry","proxyId":"missing","input":{"revision":1,"country":"US"}}`, `{"type":"run.unaccept","runId":"missing"}`},
	}
	commands[domain.AuthorityRead] = append(commands[domain.AuthorityRead],
		`{"type":"cache.stats","omitState":true}`,
		`{"type":"persona.list","omitState":true}`,
		`{"type":"persona.presets","omitState":true}`,
		`{"type":"persona.get","id":"missing","omitState":true}`,
		`{"type":"persona.lint","input":{"policy":{"class":"host-same-class","noise":"profile","gpu":"host"}},"omitState":true}`,
		`{"type":"extension.list","omitState":true}`,
		`{"type":"sync.list","omitState":true}`,
		`{"type":"warmup.recipe","input":{},"omitState":true}`,
		`{"type":"schedule.list","omitState":true}`,
		`{"type":"device.list","omitState":true}`,
		`{"type":"session.capture.stats","sessionId":"missing"}`,
		`{"type":"account.find","input":{"platform":"Fixture Portal","username":"Tester"},"omitState":true}`,
	)
	commands[domain.AuthorityAdmin] = append(commands[domain.AuthorityAdmin],
		`{"type":"persona.import","input":{"schemaVersion":1,"id":"matrix-bad"}}`,
		`{"type":"persona.createFromPreset","input":{"presetId":"missing"}}`,
		`{"type":"persona.delete","id":"missing"}`,
		`{"type":"extension.import","input":{},"requestId":"ext-imp"}`,
		`{"type":"extension.pin","profileId":"missing","input":{},"requestId":"ext-pin"}`,
		`{"type":"extension.delete","id":"missing","input":{}}`,
		`{"type":"schedule.save","input":{},"requestId":"sch-save"}`,
		`{"type":"schedule.setEnabled","id":"missing","enabled":false,"requestId":"sch-en"}`,
		`{"type":"schedule.delete","id":"missing"}`,
		`{"type":"device.discover"}`,
		`{"type":"device.bind","input":{},"requestId":"dev-bind"}`,
		`{"type":"device.unbind","input":{},"requestId":"dev-unbind"}`,
		`{"type":"session.capture.export","sessionId":"missing","requestId":"export"}`,
		`{"type":"capture.lookup","artifactId":"missing","input":{"method":"GET","url":"https://example.test/record","resource":"document"}}`,
		`{"type":"capture.replay","artifactId":"missing"}`,
		`{"type":"account.list","profileId":"missing","omitState":true}`,
		`{"type":"account.save","profileId":"missing","input":{"platform":"Fixture Portal","username":"Tester"},"omitState":true}`,
		`{"type":"account.remove","profileId":"missing","input":{"id":"missing","expectedRevision":1},"omitState":true}`,
	)
	commands[domain.AuthorityRun] = append(commands[domain.AuthorityRun],
		`{"type":"sync.create","input":{},"requestId":"sync-cr"}`,
		`{"type":"sync.pause","id":"missing"}`,
		`{"type":"sync.resume","id":"missing"}`,
		`{"type":"sync.delete","id":"missing"}`,
		`{"type":"sync.dispatch","id":"missing","input":{},"requestId":"sync-dp"}`,
		`{"type":"schedule.triggerNow","id":"missing","requestId":"sch-now"}`,
	)
	type matrixCase struct {
		name, method, path, body string
		authority                domain.Authority
	}
	cases := []matrixCase{}
	seen := map[string]bool{}
	for authority, bodies := range commands {
		for _, body := range bodies {
			var c domain.Command
			if err := json.Unmarshal([]byte(body), &c); err != nil {
				t.Fatal(err)
			}
			if domain.CommandAuthority(c.Type) != authority {
				t.Errorf("%s authority differs from matrix", c.Type)
			}
			seen[c.Type] = true
			cases = append(cases, matrixCase{c.Type, "POST", "/api/command", body, authority})
		}
	}
	for kind := range domain.CommandSpecs() {
		if !seen[kind] {
			t.Errorf("%s is absent from HTTP matrix", kind)
		}
	}
	cases = append(cases,
		matrixCase{"archive Task", "POST", "/api/command", `{"type":"run.start","taskId":"missing","captureRevision":1,"requestId":"archive-start"}`, domain.AuthorityAdmin},
		matrixCase{"archive repeat", "POST", "/api/command", `{"type":"run.repeat","runId":"missing","captureRevision":1,"requestId":"archive-repeat"}`, domain.AuthorityAdmin},
		matrixCase{"capture start", "POST", "/api/command", `{"type":"session.start","profileId":"missing","capture":{"enabled":true},"allowedOrigins":["https://example.test"]}`, domain.AuthorityAdmin},
		matrixCase{"capture quick", "POST", "/api/command", `{"type":"session.quick","capture":{"enabled":true}}`, domain.AuthorityAdmin},
		matrixCase{"capacity", "GET", "/api/state/capacity", "", domain.AuthorityRead},
		matrixCase{"account find by query", "POST", "/api/command", `{"type":"account.find","input":{"query":"Fixture"},"omitState":true}`, domain.AuthorityHuman},
		matrixCase{"create unattended", "POST", "/api/command", `{"type":"profile.create","input":{"name":"Human write","allowUnattendedWrites":true}}`, domain.AuthorityHuman},
		matrixCase{"update unattended", "POST", "/api/command", `{"type":"profile.update","profileId":"missing","input":{"allowUnattendedWrites":true}}`, domain.AuthorityHuman},
		matrixCase{"resolve attention", "POST", "/api/command", `{"type":"run.resume","runId":"missing","input":{"attentionId":"attention","note":"Review","expectedEpoch":1},"requestId":"attention"}`, domain.AuthorityHuman},
		matrixCase{"empty find", "POST", "/api/command", `{"type":"session.observe","sessionId":"missing","find":""}`, domain.AuthorityRead},
		matrixCase{"observe options", "POST", "/api/command", `{"type":"session.observe","sessionId":"missing","diff":true}`, domain.AuthorityRead},
		matrixCase{"observe export", "POST", "/api/command", `{"type":"session.observe","sessionId":"missing","toFile":true}`, domain.AuthorityRun},
		matrixCase{"resume to agent", "POST", "/api/command", `{"type":"session.resume","sessionId":"missing","to":"agent","note":"Review"}`, domain.AuthorityHuman},
		matrixCase{"scoped start", "POST", "/api/command", `{"type":"session.start","profileId":"missing","allowedOrigins":["https://example.test"]}`, domain.AuthorityRun},
		matrixCase{"reconcile run", "POST", "/api/command", `{"type":"outcome.reconcile","kind":"run","id":"missing","outcome":"unresolved","reason":"Review","expectedRevision":1,"requestId":"run-reconcile"}`, domain.AuthorityHuman},
		matrixCase{"unresolved attention", "POST", "/api/command", `{"type":"run.resume","runId":"attention-IDENTITY","input":{"expectedEpoch":1},"requestId":"no-attention-id"}`, domain.AuthorityHuman},
		matrixCase{"health", "GET", "/api/health", "", domain.AuthorityRead},
		matrixCase{"bootstrap", "GET", "/api/bootstrap", "", domain.AuthorityRead},
		matrixCase{"whoami", "GET", "/api/whoami", "", domain.AuthorityRead},
		matrixCase{"state", "GET", "/api/state", "", domain.AuthorityRead},
		matrixCase{"events", "GET", "/api/events", "", domain.AuthorityRead},
		matrixCase{"screencast", "GET", "/api/sessions/missing/screencast", "", domain.AuthorityHuman},
		matrixCase{"preview", "GET", "/api/sessions/missing/preview.jpg", "", domain.AuthorityRead},
		matrixCase{"window preview", "GET", "/api/sessions/missing/preview.jpg?overview=1", "", domain.AuthorityHuman},
		matrixCase{"upload", "POST", "/api/uploads", "", domain.AuthorityRun},
		matrixCase{"voice", "GET", "/api/voice", "", domain.AuthorityHuman},
		matrixCase{"voice plan", "POST", "/api/voice/plan", "", domain.AuthorityHuman},
		matrixCase{"voice transcribe", "POST", "/api/voice/transcribe", "", domain.AuthorityHuman},
		matrixCase{"connection", "GET", "/api/connection", "", domain.AuthorityHuman},
		matrixCase{"reveal", "POST", "/api/connection/reveal-token", "", domain.AuthorityHuman},
		matrixCase{"tokens list", "GET", "/api/connection/tokens", "", domain.AuthorityHuman},
		matrixCase{"tokens create", "POST", "/api/connection/tokens", `{"name":"Matrix created","scope":"read"}`, domain.AuthorityHuman},
		matrixCase{"tokens rotate", "POST", "/api/connection/tokens/missing/rotate", "{}", domain.AuthorityHuman},
		matrixCase{"tokens revoke", "POST", "/api/connection/tokens/missing/revoke", "{}", domain.AuthorityHuman},
		matrixCase{"clients list", "GET", "/api/connection/tokens/clients", "", domain.AuthorityHuman},
		matrixCase{"clients connect", "POST", "/api/connection/tokens/clients", `{"client":"codex","scope":"run"}`, domain.AuthorityHuman},
		matrixCase{"diagnostics preview", "GET", "/api/diagnostics/preview", "", domain.AuthorityHuman},
		matrixCase{"diagnostics export", "POST", "/api/diagnostics/export", "{}", domain.AuthorityHuman},
		matrixCase{"external open", "POST", "/api/open-external", `{"url":"https://example.test"}`, domain.AuthorityHuman},
		matrixCase{"archive export", "POST", "/api/archives/missing", `{"passphrase":"test"}`, domain.AuthorityAdmin},
		matrixCase{"archive import", "POST", "/api/archives", "", domain.AuthorityAdmin},
	)
	for _, action := range []string{`{"type":"wait","condition":{"urlIncludes":"ready"},"timeoutMs":100}`, `{"type":"hover","ref":"current"}`, `{"type":"select","selector":"select","values":[]}`, `{"type":"dialog","policy":"attention"}`} {
		cases = append(cases, matrixCase{"action " + action, "POST", "/api/command", `{"type":"session.act","sessionId":"missing","action":` + action + `}`, domain.AuthorityRun})
	}
	cases = append(cases, matrixCase{"dialog automatic policy", "POST", "/api/command", `{"type":"session.act","sessionId":"missing","action":{"type":"dialog","policy":"auto"}}`, domain.AuthorityHuman})
	dir := privateTempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "workspace.key"), bytes.Repeat([]byte{9}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	artifactAuthorities := map[string]domain.Authority{
		domain.CaptureArtifactKind: domain.AuthorityAdmin,
		"screenshot":               domain.AuthorityRead, "recording": domain.AuthorityRead, "json": domain.AuthorityRead, "csv": domain.AuthorityRead, "markdown": domain.AuthorityRead, "run-result": domain.AuthorityRead, "download": domain.AuthorityRead, "observation": domain.AuthorityRead, "checkpoint": domain.AuthorityAdmin, "cookie-export": domain.AuthorityAdmin, "cookie-rollback": domain.AuthorityAdmin, "portable-archive": domain.AuthorityAdmin,
	}
	for _, kind := range []string{"screenshot", "recording", "json", "csv", "markdown", "run-result", "download", "observation", "checkpoint", "cookie-export", "cookie-rollback", "portable-archive", domain.CaptureArtifactKind, "unknown"} {
		id := "artifact-" + kind
		if err := os.MkdirAll(filepath.Join(dir, "artifacts"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "artifacts", id), []byte("private"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := st.Set("artifact", id, domain.Artifact{ID: id, Kind: kind, Name: id, MIMEType: "application/octet-stream"}, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.Set("artifact-path", id, filepath.Join(dir, "artifacts", id), nil); err != nil {
			t.Fatal(err)
		}
		cases = append(cases, matrixCase{"artifact " + kind, "GET", "/api/artifacts/" + id + "/file", "", artifactAuthorities[kind]})
	}
	manager, err := openTokens(dir)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{}
	for _, scope := range []string{"read", "run", "admin", "human"} {
		credential := ""
		if scope != "human" {
			secret, metadata, err := manager.Create("Matrix "+scope, scope)
			if err != nil {
				t.Fatal(err)
			}
			secrets[scope] = secret
			credential = metadata.ID
		}
		run := domain.Run{ID: "attention-" + scope, Status: domain.RunPaused, Epoch: 1, PrincipalID: "matrix", CredentialID: credential, Attention: &domain.RunAttention{ID: "attention", Deadline: time.Now().Add(time.Hour).UTC().Format(time.RFC3339), CreatedAt: time.Now().UTC().Format(time.RFC3339)}}
		if err := st.Set("run", run.ID, run, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.New(dir, matrixBrowser{})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	service, err := New(ws, Options{DataDir: dir, OpenExternal: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	cookie := bootstrapUI(t, service, server.URL)

	_, managedToken, err := service.tokens.Create("Matrix management", "run")
	if err != nil {
		t.Fatal(err)
	}
	for i := range cases {
		if cases[i].name == "tokens rotate" || cases[i].name == "tokens revoke" {
			cases[i].path = strings.ReplaceAll(cases[i].path, "/missing/", "/"+managedToken.ID+"/")
		}
	}
	ranks := map[string]int{"read": 1, "run": 2, "admin": 3}
	expectedStatus := map[string]int{
		"cache.stats": 200, "persona.list": 200, "persona.presets": 200, "persona.lint": 200, "persona.import": 400, "capture quick": 400, "capacity": 200,
		"extension.list": 200, "extension.import": 400, "extension.delete": 400,
		"sync.list": 200, "sync.create": 400, "sync.dispatch": 400,
		"warmup.recipe": 400,
		"schedule.list": 200, "schedule.save": 400,
		"device.list": 200, "device.discover": 200, "device.bind": 400, "device.unbind": 400,
		"attention.list": 200, "outcome.reconcile": 409, "reconcile run": 409,
		"profile.open": 404, "session.attach": 404, "session.detach": 404, "session.stopIdle": 200,
		"clients list": 200, "clients connect": 200,
		"window preview": 404, "voice": 200, "voice plan": 400, "voice transcribe": 415, "operation.list": 200, "task.defaults": 200, "task.list": 200, "run.list": 200, "profile.create": 200, "settings.update": 200, "create unattended": 200, "state": 200, "events": 200, "screencast": 400, "connection": 200, "reveal": 200, "tokens list": 200, "tokens create": 200, "diagnostics preview": 200, "diagnostics export": 200, "external open": 200,
		"session.bind": 400, "task.preview": 400, "task.save": 400, "profile.enginePolicy": 400, "upload": 400, "session.quick": 409,
		"health": 200, "bootstrap": 200, "whoami": 200, "unresolved attention": 400, "tokens rotate": 200, "tokens revoke": 200,
		"session.overrides": 404, "pageLoading.preview": 200, "proxy.list": 200, "bulk.get": 404, "profile.identity": 404, "proxy.check": 404,
		"proxy.create": 200, "proxy.update": 404, "proxy.delete": 404, "proxy.paste": 200, "proxy.rotate": 404, "proxy.acceptCountry": 404,
		"group.create": 200, "group.update": 404, "group.delete": 404, "profile.bulk": 200,
		"template.create": 200, "template.update": 404, "template.delete": 404, "template.instantiate": 404,
		"profile.trash": 404, "profile.restore": 404, "profile.cleanupPlan": 404, "profile.purge": 404,
		"account.list": 404, "account.save": 404, "account.remove": 404, "account.find": 200, "account find by query": 200,
		"retention.update": 200, "retention.preview": 200, "retention.prune": 404,
		"task.delete": 404, "run.delete": 404, "run.unaccept": 404, "checkpoint.delete": 404, "artifact.delete": 404,
		"cookie.export": 404, "cookie.import": 400, "profile.importCsv": 400,
		"archive export": 400, "archive import": 400,
	}
	for _, c := range cases {
		for _, identity := range []string{"read", "run", "admin", "human"} {
			t.Run(c.name+"/"+identity, func(t *testing.T) {
				bodyInput := strings.ReplaceAll(c.body, "attention-IDENTITY", "attention-"+identity)
				if c.name == "unresolved attention" {
					result, err := ws.Execute(context.Background(), domain.Command{Type: "run.get", RunID: "attention-" + identity}, domain.Principal{Kind: "human", ID: "local-user"})
					if err != nil {
						t.Fatal(err)
					}
					bodyInput = strings.ReplaceAll(bodyInput, `"expectedEpoch":1`, fmt.Sprintf(`"expectedEpoch":%d`, result.Data.Run.Epoch))
				}
				if c.name == "session.acquire" && identity == "human" {
					bodyInput = strings.ReplaceAll(bodyInput, `"matrix"`, `"local-user"`)
				}
				reqCtx := context.Background()
				reqCancel := func() {}
				if c.name == "events" {
					reqCtx, reqCancel = context.WithTimeout(reqCtx, 2*time.Second)
				}
				defer reqCancel()
				req, err := http.NewRequestWithContext(reqCtx, c.method, server.URL+c.path, strings.NewReader(bodyInput))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				if c.name == "bootstrap" {
					req.Header.Set("X-Aperture-Bootstrap", service.uiSecret)
				}
				if identity == "human" {
					req.AddCookie(cookie)
				} else {
					req.Header.Set("Authorization", "Bearer "+secrets[identity])
					req.Header.Set("X-Aperture-Client", "matrix")
				}
				response, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer response.Body.Close()
				var body bytes.Buffer
				if c.name == "events" && response.StatusCode == 200 {
					buf := make([]byte, 256)
					n, _ := response.Body.Read(buf)
					body.Write(buf[:n])
					reqCancel()
				} else {
					body.ReadFrom(response.Body)
				}
				permitted := c.authority.Valid() && (identity == "human" || c.authority != domain.AuthorityHuman && ranks[identity] >= ranks[string(c.authority)])
				if c.name == "whoami" {
					permitted = identity != "human"
				}
				if !permitted {
					if response.StatusCode != 403 {
						t.Fatalf("forbidden dispatch returned %d: %s", response.StatusCode, body.String())
					}
					if c.name == "unresolved attention" && identity != "read" && !strings.Contains(body.String(), `"human_required"`) {
						t.Fatalf("unresolved attention did not enforce human authority: %s", body.String())
					}
					return
				}
				wantStatus := expectedStatus[c.name]
				if wantStatus == 0 {
					wantStatus = 404
				}
				if strings.HasPrefix(c.name, "artifact ") {
					wantStatus = 200
				}
				if response.StatusCode != wantStatus {
					t.Fatalf("permitted dispatch want %d, got %d: %s", wantStatus, response.StatusCode, body.String())
				}
				if wantStatus >= 400 {
					var envelope struct {
						Error struct {
							Code string `json:"code"`
						} `json:"error"`
					}
					if err := json.Unmarshal(body.Bytes(), &envelope); err != nil {
						t.Fatal(err)
					}
					if envelope.Error.Code == "" || envelope.Error.Code == "NOT_FOUND" || envelope.Error.Code == "INVALID_COMMAND" {
						t.Fatalf("command or route did not reach its handler: %s", body.String())
					}
					if wantStatus == 501 && envelope.Error.Code != "not_implemented" {
						t.Fatalf("stub route returned wrong code %q: %s", envelope.Error.Code, body.String())
					}
				}
				if response.StatusCode == 403 || (response.StatusCode >= 500 && wantStatus != 501) {
					t.Fatalf("permitted dispatch was refused: %s", body.String())
				}
			})
		}
	}
	for _, scope := range []string{"read", "run", "admin"} {
		t.Run("whoami/"+scope, func(t *testing.T) {
			req, _ := http.NewRequest("GET", server.URL+"/api/whoami", nil)
			req.Header.Set("Authorization", "Bearer "+secrets[scope])
			req.Header.Set("X-Aperture-Client", "caller-label")
			response, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var info domain.CredentialInfo
			if err := json.NewDecoder(response.Body).Decode(&info); err != nil {
				t.Fatal(err)
			}
			if response.StatusCode != 200 || info.CredentialID == "" || info.Name != "Matrix "+scope || string(info.Scope) != scope || info.Client != "caller-label" || !strings.Contains(info.ClientNote, "caller-supplied") {
				t.Fatalf("invalid credential metadata: %+v, status %d", info, response.StatusCode)
			}
		})
	}
}

func TestUnknownAuthorityFailsClosed(t *testing.T) {
	r := httptest.NewRequest("GET", "http://127.0.0.1/api/state", nil)
	r = r.WithContext(context.WithValue(r.Context(), tokenContextKey{}, tokenAccess{id: "credential", scope: "admin"}))
	if scopeAllows(r, domain.Scope("unknown")) {
		t.Fatal("unknown authority authorized")
	}
}

func (f *fakeWorkspace) ArtifactAuthority(string) (domain.Authority, error) {
	if f.artifactPath != "" {
		return domain.AuthorityRead, nil
	}
	return "", &workspace.Error{Code: "artifact_not_found", Message: "Artifact not found.", StatusCode: 404}
}

func (matrixBrowser) PageInfo(context.Context, string, string) (domain.PageInfo, error) {
	return domain.PageInfo{}, wave2NotImplemented()
}
func (matrixBrowser) Evaluate(context.Context, string, domain.EvaluateInput) (domain.EvaluationResult, error) {
	return domain.EvaluationResult{}, wave2NotImplemented()
}
func (matrixBrowser) Console(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{}, wave2NotImplemented()
}
func (matrixBrowser) Network(context.Context, string, domain.DiagnosticQuery) (domain.DiagnosticPage, error) {
	return domain.DiagnosticPage{}, wave2NotImplemented()
}
func (matrixBrowser) Downloads(context.Context, string) ([]domain.Download, error) {
	return nil, wave2NotImplemented()
}
func (matrixBrowser) RespondDialog(context.Context, string, domain.DialogResponse) error {
	return wave2NotImplemented()
}
func (matrixBrowser) CDPEndpoint(context.Context, string) (string, error) {
	return "", wave2NotImplemented()
}
func wave2NotImplemented() error {
	return &workspace.Error{Code: "not_implemented", Message: "Wave 2 runtime is not implemented.", StatusCode: 501}
}
