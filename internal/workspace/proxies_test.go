package workspace_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestProxyEntityRevisionsBlockersAndPrivacy(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	created := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "proxy-create-1",
		Input: raw(map[string]any{
			"name":        "Residential EU",
			"line":        "http://eu-user:eu-pass@proxy-eu.test:8080",
			"changeIpUrl": "https://rotate.example.test/api?token=rotate-secret",
			"tags":        []string{"eu", "residential", "eu"},
		}),
	}, human).Data.Proxy
	if created == nil || created.Revision != 1 || created.Name != "Residential EU" || !created.HasUsername || !created.HasPassword || !created.ChangeIPURLSet || len(created.Tags) != 2 {
		t.Fatalf("unexpected created proxy: %+v", created)
	}
	replayed := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "proxy-create-1",
		Input: raw(map[string]any{
			"name":        "Residential EU",
			"line":        "http://eu-user:eu-pass@proxy-eu.test:8080",
			"changeIpUrl": "https://rotate.example.test/api?token=rotate-secret",
			"tags":        []string{"eu", "residential", "eu"},
		}),
	}, human).Data.Proxy
	if replayed == nil || replayed.ID != created.ID {
		t.Fatalf("proxy.create replay created duplicate: %+v vs %+v", replayed, created)
	}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "proxy.create",
		RequestID: "proxy-create-1",
		Input:     raw(map[string]any{"line": "http://other.test:8080"}),
	}, human); code(err) != "idempotency_conflict" {
		t.Fatalf("expected idempotency_conflict, got %v", err)
	}

	second := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "proxy-create-2",
		Input:     raw(map[string]any{"name": "SOCKS Native", "line": "socks5://socks-user:socks-pass@socks.test:1080"}),
	}, human).Data.Proxy
	if second == nil || second.Scheme != "socks5" || second.Port != 1080 {
		t.Fatalf("unexpected second proxy: %+v", second)
	}

	limit := 1
	page1 := run(t, w, domain.Command{Type: "proxy.list", Limit: &limit}, human).Data.Proxies
	if page1 == nil || len(page1.Items) != 1 || page1.Total != 2 || page1.NextCursor == "" {
		t.Fatalf("unexpected proxy.list page 1: %+v", page1)
	}
	page2 := run(t, w, domain.Command{Type: "proxy.list", Cursor: page1.NextCursor, Limit: &limit}, human).Data.Proxies
	if page2 == nil || len(page2.Items) != 1 || page2.NextCursor != "" || page2.Items[0].ID == page1.Items[0].ID {
		t.Fatalf("unexpected proxy.list page 2: %+v", page2)
	}

	if _, err := w.Execute(context.Background(), domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Worker Profile", "engine": "fingerprint", "proxyId": second.ID}),
	}, human); code(err) != "proxy_unsupported" {
		t.Fatalf("expected worker engine to reject authenticated SOCKS5, got %v", err)
	}
	workerProf := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Worker HTTP", "engine": "fingerprint", "proxyId": created.ID}),
	}, human).Data.Profile
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:    "proxy.update",
		ProxyID: created.ID,
		Input:   raw(map[string]any{"scheme": "socks5", "username": "u", "password": "p"}),
	}, human); code(err) != "proxy_unsupported" {
		t.Fatalf("expected proxy.update to block worker-incompatible scheme, got %v", err)
	}
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: workerProf.ID}, human)
	run(t, w, domain.Command{Type: "profile.purge", ProfileID: workerProf.ID, RequestID: "purge-worker"}, human)

	nativeProf := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Native EU", "engine": "chromium", "proxyId": created.ID}),
	}, human).Data.Profile
	dupProf := run(t, w, domain.Command{Type: "profile.duplicate", ProfileID: nativeProf.ID}, human).Data.Profile
	if dupProf == nil || dupProf.ProxyID == nil || *dupProf.ProxyID != created.ID {
		t.Fatalf("duplicate did not share proxyId: %+v", dupProf)
	}

	_, err = w.Execute(context.Background(), domain.Command{Type: "proxy.delete", ProxyID: created.ID}, human)
	var wsErr *workspace.Error
	if !errors.As(err, &wsErr) || wsErr.Code != "proxy_in_use" || wsErr.Details == nil || len(wsErr.Details.Blockers) != 2 {
		t.Fatalf("expected 2 profile blockers on proxy.delete, got err=%v", err)
	}

	sess := run(t, w, domain.Command{Type: "session.start", ProfileID: nativeProf.ID}, human).Data.Session
	if sess.ProxyID != created.ID || sess.ProxyRevision != 1 {
		t.Fatalf("session did not record proxyId and revision: %+v", sess)
	}
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:    "proxy.update",
		ProxyID: created.ID,
		Input:   raw(map[string]any{"port": 8081, "username": "eu-user", "password": "eu-pass"}),
	}, human); code(err) != "proxy_in_use" {
		t.Fatalf("expected proxy_in_use on connection edit while running, got %v", err)
	}
	renamed := run(t, w, domain.Command{
		Type:    "proxy.update",
		ProxyID: created.ID,
		Input:   raw(map[string]any{"name": "Residential EU Renamed", "tags": []string{"renamed"}}),
	}, human).Data.Proxy
	if renamed.Revision != 1 || renamed.Name != "Residential EU Renamed" {
		t.Fatalf("metadata edit bumped revision or failed: %+v", renamed)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess.ID}, human)

	edited := run(t, w, domain.Command{
		Type:    "proxy.update",
		ProxyID: created.ID,
		Input:   raw(map[string]any{"host": "proxy-eu-v2.test", "username": "new-user", "password": "new-password"}),
	}, human).Data.Proxy
	if edited.Revision != 2 || edited.Host != "proxy-eu-v2.test" {
		t.Fatalf("connection edit did not bump revision: %+v", edited)
	}
	sess2 := run(t, w, domain.Command{Type: "session.start", ProfileID: nativeProf.ID}, human).Data.Session
	if sess2.ProxyRevision != 2 || len(browser.launches) < 2 || browser.launches[1].Proxy == nil || browser.launches[1].Proxy.Username != "new-user" || browser.launches[1].Proxy.Server != "http://proxy-eu-v2.test:8080" {
		t.Fatalf("launch did not pick up revision 2 credentials: sess=%+v launches=%+v", sess2, browser.launches)
	}
	run(t, w, domain.Command{Type: "session.stop", SessionID: sess2.ID}, human)

	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	stateJSON, _ := json.Marshal(state)
	for _, secret := range []string{"eu-user", "eu-pass", "new-user", "new-password", "socks-user", "socks-pass", "rotate-secret", "rotate.example.test"} {
		if strings.Contains(string(stateJSON), secret) {
			t.Fatalf("secret %q leaked into workspace state: %s", secret, stateJSON)
		}
	}

	run(t, w, domain.Command{Type: "profile.trash", ProfileID: nativeProf.ID}, human)
	run(t, w, domain.Command{Type: "profile.purge", ProfileID: nativeProf.ID, RequestID: "purge-native"}, human)
	run(t, w, domain.Command{Type: "profile.trash", ProfileID: dupProf.ID}, human)
	run(t, w, domain.Command{Type: "profile.purge", ProfileID: dupProf.ID, RequestID: "purge-dup"}, human)
	run(t, w, domain.Command{Type: "proxy.delete", ProxyID: created.ID}, human)
	run(t, w, domain.Command{Type: "proxy.delete", ProxyID: second.ID}, human)
}

func TestQueuedRunProfileChangedAfterProxyRevisionAndCheckpointV2Reuse(t *testing.T) {
	browser := newFake()
	w, err := workspace.New(t.TempDir(), browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "p1",
		Input:     raw(map[string]any{"name": "Task Proxy", "line": "http://u1:p1@task-proxy.test:8080"}),
	}, human).Data.Proxy
	prof := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Runner", "proxyId": px.ID}),
	}, human).Data.Profile

	cp := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: prof.ID}, human).Data.Checkpoint
	restoredSame := run(t, w, domain.Command{Type: "checkpoint.restore", CheckpointID: cp.ID, Name: "Same Rev"}, human).Data.Profile
	if restoredSame.ProxyID == nil || *restoredSame.ProxyID != px.ID {
		t.Fatalf("checkpoint v2 restore did not reuse unmodified proxy %s: %+v", px.ID, restoredSame.ProxyID)
	}

	blocker := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Capacity Fill"})}, human).Data.Profile
	run(t, w, domain.Command{Type: "settings.update", Input: raw(map[string]any{"maxSessions": 1})}, human)
	blockSess := run(t, w, domain.Command{Type: "session.start", ProfileID: blocker.ID}, human).Data.Session

	cfg := taskConfig(prof.ID)
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "save-t", Input: raw(map[string]any{"name": "Run T", "config": cfg})}, human).Data.Task
	queued := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "run-q"}, human).Data.Run
	if queued.Status != "queued" || queued.Identity.ProxyID != px.ID || queued.Identity.ProxyRevision != 1 {
		t.Fatalf("queued Run did not record proxyId/revision: %+v", queued)
	}

	_, err = w.Execute(context.Background(), domain.Command{Type: "proxy.delete", ProxyID: px.ID}, human)
	var wsErr *workspace.Error
	if !errors.As(err, &wsErr) || wsErr.Code != "proxy_in_use" {
		t.Fatalf("expected proxy_in_use with active Run blocker, got %v", err)
	}
	foundRunBlocker := false
	for _, b := range wsErr.Details.Blockers {
		if b.Kind == "run" && b.ID == queued.ID {
			foundRunBlocker = true
		}
	}
	if !foundRunBlocker {
		t.Fatalf("expected nonterminal Run blocker in %+v", wsErr.Details.Blockers)
	}

	run(t, w, domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: raw(map[string]any{"name": "Still Rev 1"})}, human)
	run(t, w, domain.Command{Type: "proxy.update", ProxyID: px.ID, Input: raw(map[string]any{"port": 9090, "username": "u1", "password": "p1"})}, human)

	restoredMoved := run(t, w, domain.Command{Type: "checkpoint.restore", CheckpointID: cp.ID, Name: "New Proxy Rev"}, human).Data.Profile
	if restoredMoved.ProxyID == nil || *restoredMoved.ProxyID == px.ID {
		t.Fatalf("checkpoint restore after proxy revision change reused mutated proxy %s: %+v", px.ID, restoredMoved.ProxyID)
	}

	run(t, w, domain.Command{Type: "session.stop", SessionID: blockSess.ID}, human)
	var finalRun *domain.Run
	for range 120 {
		finalRun = run(t, w, domain.Command{Type: "run.get", RunID: queued.ID}, human).Data.Run
		if finalRun != nil && finalRun.Status != "queued" && finalRun.Progress.Stage != "starting" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if finalRun == nil || finalRun.Status != "waiting-human" || finalRun.Result.StopReason != "profile_changed" {
		t.Fatalf("expected queued Run to be refused with profile_changed, got %+v", finalRun)
	}
	if len(browser.launches) != 1 {
		t.Fatalf("refused Run unexpectedly launched a browser: launches=%d", len(browser.launches))
	}
}

func TestMigratedV1RunLaunchAndV1CheckpointRestore(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "legacy-p",
		Input:     raw(map[string]any{"name": "Legacy Proxy", "line": "http://u1:p1@legacy-proxy.test:8080"}),
	}, human).Data.Proxy
	prof := run(t, w, domain.Command{
		Type:  "profile.create",
		Input: raw(map[string]any{"name": "Legacy Profile", "proxyId": px.ID}),
	}, human).Data.Profile
	cp := run(t, w, domain.Command{Type: "checkpoint.create", ProfileID: prof.ID}, human).Data.Checkpoint
	cfg := taskConfig(prof.ID)
	task := run(t, w, domain.Command{Type: "task.save", RequestID: "legacy-task", Input: raw(map[string]any{"name": "Legacy Run Task", "config": cfg})}, human).Data.Task
	v1Run := run(t, w, domain.Command{Type: "run.start", TaskID: task.ID, RequestID: "legacy-run"}, human).Data.Run
	// Stop the queued/running Run by cancelling cleanly isn't queued unless we create a capacity blocker; instead create a queued Run or pause it, or insert queued directly in DB.
	_ = v1Run
	w.Close()

	keyBytes, err := os.ReadFile(filepath.Join(dir, "workspace.key"))
	if err != nil {
		t.Fatal(err)
	}
	mPath := filepath.Join(dir, "checkpoints", cp.ID, "manifest.json")
	mRaw, err := os.ReadFile(mPath)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(mRaw, &m); err != nil {
		t.Fatal(err)
	}
	encProxy, _ := m["encryptedProxy"].(string)
	if encProxy == "" {
		t.Fatal("missing encryptedProxy in checkpoint manifest")
	}

	m["version"] = 1
	delete(m, "proxy")
	pMap := m["profile"].(map[string]any)
	pMap["proxy"] = map[string]any{"server": "http://legacy-proxy.test:8080", "hasUsername": true, "hasPassword": true}
	delete(pMap, "proxyId")
	v1Bytes, _ := json.Marshal(m)
	if err := os.WriteFile(mPath, v1Bytes, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(v1Bytes)

	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	cpJSON, _ := json.Marshal(cp)
	var cpMap map[string]any
	_ = json.Unmarshal(cpJSON, &cpMap)
	cpMap["integrity"] = hex.EncodeToString(sum[:])
	newCPBytes, _ := json.Marshal(cpMap)
	if _, err := db.Exec(`UPDATE documents SET data=? WHERE kind='checkpoint' AND id=?`, string(newCPBytes), cp.ID); err != nil {
		t.Fatal(err)
	}

	// Simulate a v4 -> v5 migrated proxy + profile + queued v1 Run with legacy v1 HMAC digest.
	legacyProxyID := "proxy-legacy-" + prof.ID
	var pRaw, pxRaw string
	if err := db.QueryRow(`SELECT data FROM documents WHERE kind='profile' AND id=?`, prof.ID).Scan(&pRaw); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT data FROM documents WHERE kind='proxy' AND id=?`, px.ID).Scan(&pxRaw); err != nil {
		t.Fatal(err)
	}
	var pxDoc map[string]any
	_ = json.Unmarshal([]byte(pxRaw), &pxDoc)
	pxDoc["id"] = legacyProxyID
	pxDoc["legacy"] = true
	pxDoc["revision"] = 1
	newPxBytes, _ := json.Marshal(pxDoc)
	var profDoc map[string]any
	_ = json.Unmarshal([]byte(pRaw), &profDoc)
	profDoc["proxyId"] = legacyProxyID
	newProfBytes, _ := json.Marshal(profDoc)

	// Recompute canonical v1 digest matching run_executor.go v1 formula over legacyProxy.
	v1Raw, _ := json.Marshal(map[string]any{
		"engine":   prof.Engine,
		"locale":   prof.Locale,
		"timezone": prof.Timezone,
		"viewport": map[string]any{"width": prof.Viewport.Width, "height": prof.Viewport.Height},
		"seed":     prof.Seed,
		"proxy": map[string]any{
			"server":   "http://legacy-proxy.test:8080",
			"username": "u1",
			"password": "p1",
		},
	})
	var v1CanonAny any
	_ = json.Unmarshal(v1Raw, &v1CanonAny)
	v1Payload, _ := json.Marshal(v1CanonAny)
	mac := hmac.New(sha256.New, keyBytes)
	mac.Write(v1Payload)
	v1Digest := hex.EncodeToString(mac.Sum(nil))

	if _, err := db.Exec(`DELETE FROM documents WHERE kind='proxy' AND id=?`, px.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO documents(kind,id,data,secret) VALUES('proxy',?,?,?)`, legacyProxyID, string(newPxBytes), encProxy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE documents SET data=? WHERE kind='profile' AND id=?`, string(newProfBytes), prof.ID); err != nil {
		t.Fatal(err)
	}
	var runRaw string
	if err := db.QueryRow(`SELECT data FROM documents WHERE kind='run' AND id=?`, v1Run.ID).Scan(&runRaw); err != nil {
		t.Fatal(err)
	}
	var runDoc map[string]any
	_ = json.Unmarshal([]byte(runRaw), &runDoc)
	runDoc["status"] = "queued"
	runDoc["digestVersion"] = 1
	runDoc["profileDigest"] = v1Digest
	runIdent := runDoc["identity"].(map[string]any)
	runIdent["proxyId"] = ""
	runIdent["proxyRevision"] = 0
	newRunBytes, _ := json.Marshal(runDoc)
	if _, err := db.Exec(`UPDATE documents SET data=? WHERE kind='run' AND id=?`, string(newRunBytes), v1Run.ID); err != nil {
		t.Fatal(err)
	}
	db.Close()

	w2, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w2.Close()

	restoredV1 := run(t, w2, domain.Command{Type: "checkpoint.restore", CheckpointID: cp.ID, Name: "From V1"}, human).Data.Profile
	if restoredV1.ProxyID == nil || *restoredV1.ProxyID == legacyProxyID || *restoredV1.ProxyID == "" {
		t.Fatalf("v1 checkpoint restore did not allocate a fresh proxy ID: old=%s new=%+v", legacyProxyID, restoredV1.ProxyID)
	}

	migratedRun := run(t, w2, domain.Command{Type: "run.get", RunID: v1Run.ID}, human).Data.Run
	if migratedRun == nil || migratedRun.Status != "paused" {
		t.Fatalf("expected restarted migrated v1 Run in paused state, got %+v", migratedRun)
	}
	run(t, w2, domain.Command{
		Type:      "run.resume",
		RunID:     v1Run.ID,
		RequestID: "resume-v1",
		Input:     raw(map[string]any{"expectedEpoch": migratedRun.Epoch}),
	}, human)

	for range 80 {
		migratedRun = run(t, w2, domain.Command{Type: "run.get", RunID: v1Run.ID}, human).Data.Run
		if migratedRun != nil && (migratedRun.Status == domain.RunCompleted || migratedRun.Status == domain.RunRunning || migratedRun.Status.Terminal()) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if migratedRun == nil || (migratedRun.Status != domain.RunCompleted && migratedRun.Status != domain.RunRunning) {
		t.Fatalf("migrated v1 Run failed to launch: %+v", migratedRun)
	}
	foundLegacyLaunch := false
	for _, l := range browser.launches {
		if l.Profile.ID == prof.ID && l.Proxy != nil && l.Proxy.Server == "http://legacy-proxy.test:8080" && l.Proxy.Username == "u1" && l.Proxy.Password == "p1" {
			foundLegacyLaunch = true
		}
	}
	if !foundLegacyLaunch {
		t.Fatalf("migrated v1 Run did not launch with migrated proxy credentials: %+v", browser.launches)
	}
}

func TestProxyCredentialRedirectSOCKS5LimitsAndLegacyRename(t *testing.T) {
	dir := t.TempDir()
	browser := newFake()
	w, err := workspace.New(dir, browser)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	px := run(t, w, domain.Command{
		Type:      "proxy.create",
		RequestID: "redir-c1",
		Input:     raw(map[string]any{"name": "Cred Redirect", "line": "http://olduser:oldpass@one.example:8080"}),
	}, human).Data.Proxy

	// Changing endpoint with only username (omitting password / clearCredentials) must refuse instead of keeping oldpass.
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:    "proxy.update",
		ProxyID: px.ID,
		Input:   raw(map[string]any{"host": "two.example", "port": 9090, "username": "newuser"}),
	}, human); code(err) != "proxy_credentials_required" {
		t.Fatalf("expected proxy_credentials_required on partial credential update with changed host, got %v", err)
	}

	// Complete credential pair on endpoint change succeeds and drops old password.
	updated := run(t, w, domain.Command{
		Type:    "proxy.update",
		ProxyID: px.ID,
		Input:   raw(map[string]any{"host": "two.example", "port": 9090, "username": "newuser", "password": ""}),
	}, human).Data.Proxy
	if updated.HasPassword || !updated.HasUsername || updated.Host != "two.example" {
		t.Fatalf("expected clean replaced credentials without forwarding old password, got %+v", updated)
	}

	// SOCKS5 >255-byte username or password must be rejected on save.
	longCred := strings.Repeat("a", 256)
	if _, err := w.Execute(context.Background(), domain.Command{
		Type:      "proxy.create",
		RequestID: "socks-long",
		Input:     raw(map[string]any{"name": "Long SOCKS5", "scheme": "socks5", "host": "socks.example", "port": 1080, "username": "u", "password": longCred}),
	}, human); code(err) != "invalid_proxy" {
		t.Fatalf("expected invalid_proxy on >255 byte SOCKS5 password, got %v", err)
	}
}
