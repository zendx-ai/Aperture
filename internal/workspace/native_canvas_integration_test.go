package workspace_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// This test intentionally needs a real verified export. The ungated installer
// tests cover fixture manifests; they do not replace this installed-browser run.
func TestRealNativeCanvasWorkspaceLifecycle(t *testing.T) {
	published := os.Getenv("APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT")
	configured := os.Getenv("APERTURE_TEST_NATIVE_CANVAS_EXPORT")
	if published == "" && configured == "" {
		t.Skip("set APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT to the published Intel v1 export, or APERTURE_TEST_NATIVE_CANVAS_EXPORT to another real export")
	}
	if published != "" {
		t.Run("published-v1", func(t *testing.T) {
			assertPublishedNativeCanvasV1Export(t, published)
			runNativeCanvasWorkspaceLifecycle(t, published)
		})
	}
	if configured != "" && configured != published {
		t.Run("configured", func(t *testing.T) {
			runNativeCanvasWorkspaceLifecycle(t, configured)
		})
	}
}

func runNativeCanvasWorkspaceLifecycle(t *testing.T, exportDir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	dataDir := t.TempDir()
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(nativeCanvasWorkspaceFixture))
	}))
	defer fixture.Close()

	openWorkspace := func() *workspace.Workspace {
		t.Helper()
		runtime := browser.New(dataDir)
		w, err := workspace.New(dataDir, runtime)
		if err != nil {
			_ = runtime.Close()
			t.Fatal(err)
		}
		return w
	}
	w := openWorkspace()
	t.Cleanup(func() {
		if w != nil {
			if err := w.Close(); err != nil {
				t.Errorf("close real Workspace: %v", err)
			}
		}
	})
	operator := domain.Principal{Kind: "human", ID: "native-canvas-integration"}
	execute := func(command domain.Command) domain.CommandResult {
		t.Helper()
		result, err := w.Execute(ctx, command, operator)
		if err != nil {
			t.Fatalf("%s: %v", command.Type, err)
		}
		return result
	}
	createProfile := func(name string, seed int) *domain.Profile {
		t.Helper()
		input, err := json.Marshal(map[string]any{
			"name": name, "engine": "native-fingerprint",
			"seed": seed, "interaction": "instant",
			"locale": "en-US", "timezone": "UTC", "startUrl": fixture.URL,
		})
		if err != nil {
			t.Fatal(err)
		}
		profile := execute(domain.Command{Type: "profile.create", Input: input}).Data.Profile
		if profile == nil || profile.Engine != "native-fingerprint" || profile.Seed != seed {
			t.Fatalf("native profile was not created with its explicit engine and seed: %+v", profile)
		}
		return profile
	}
	profile := createProfile("Native Canvas controlled fixture", 1000)
	headless := true
	_, err := w.Execute(ctx, domain.Command{Type: "session.start", ProfileID: profile.ID, Headless: &headless}, operator)
	var unavailable *workspace.Error
	if !errors.As(err, &unavailable) || unavailable.Code != "engine_unavailable" {
		t.Fatalf("a missing native engine must fail without ordinary-Chrome fallback: %v", err)
	}

	installed, err := browser.SetupNativeCanvas(ctx, dataDir, exportDir)
	if err != nil {
		t.Fatalf("install the supplied real export: %v", err)
	}
	if !filepath.IsAbs(installed) || !strings.HasPrefix(installed, dataDir+string(filepath.Separator)) {
		t.Fatalf("installation escaped this test's private data directory: %q", installed)
	}
	state, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var expectedVersion string
	for _, engine := range state.Engines {
		if engine.ID == "native-fingerprint" {
			if !engine.Available || engine.Version == nil || *engine.Version == "" {
				t.Fatalf("installed native engine is not reported available with a version: %+v", engine)
			}
			expectedVersion = *engine.Version
		}
	}
	if expectedVersion == "" {
		t.Fatal("native engine was omitted from public capabilities after installation")
	}

	readPin := func(profileID string) string {
		t.Helper()
		// Pin files are part of the profile/checkpoint lifecycle contract. Browser
		// behavior below is still observed only through Workspace commands.
		value, err := os.ReadFile(filepath.Join(dataDir, "profiles", profileID, ".aperture-native-build"))
		if err != nil {
			t.Fatalf("read profile's immutable engine pin: %v", err)
		}
		pin := strings.TrimSpace(string(value))
		if decoded, err := hex.DecodeString(pin); err != nil || len(decoded) != 32 {
			t.Fatalf("profile has no SHA-256 build pin: %q", pin)
		}
		return pin
	}
	start := func(profileID string) *domain.Session {
		t.Helper()
		result := execute(domain.Command{Type: "session.start", ProfileID: profileID, Headless: &headless})
		session := result.Data.Session
		if session == nil || session.Status != "running" || session.Engine != "native-fingerprint" {
			t.Fatalf("native session did not start with its explicit engine: %+v", session)
		}
		// EngineVersion is read from the running browser's CDP version response,
		// while expectedVersion comes from the installed engine's public metadata.
		if !strings.HasSuffix(session.EngineVersion, "/"+expectedVersion) {
			t.Fatalf("actual browser version %q does not match installed native engine %q", session.EngineVersion, expectedVersion)
		}
		if session.ActivePageID == nil || len(session.Pages) == 0 {
			t.Fatalf("native session did not expose its actual page: %+v", session)
		}
		return session
	}
	stop := func(sessionID string) {
		t.Helper()
		session := execute(domain.Command{Type: "session.stop", SessionID: sessionID}).Data.Session
		if session == nil || session.Status != "stopped" || session.CleanupPending {
			t.Fatalf("native session did not stop cleanly: %+v", session)
		}
	}
	hashPattern := regexp.MustCompile(`Canvas hash: ([0-9a-f]{8})`)
	observe := func(sessionID string) *domain.Observation {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			observation := execute(domain.Command{Type: "session.observe", SessionID: sessionID}).Data.Observation
			if observation != nil && observation.Title == "Owned native Canvas fixture" && hashPattern.MatchString(observation.Text) {
				// Chromium's native UA reduces minor/build/patch values to zero.
				if !strings.Contains(observation.Text, "Chrome/"+strings.Split(expectedVersion, ".")[0]+".") || !strings.Contains(observation.Text, "Navigator platform: MacIntel") {
					t.Fatalf("controller changed the page's native browser identity: %q", observation.Text)
				}
				return observation
			}
			if time.Now().After(deadline) {
				t.Fatalf("owned fixture did not render its observable state: %+v", observation)
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	fixtureHash := func(observation *domain.Observation) string {
		t.Helper()
		match := hashPattern.FindStringSubmatch(observation.Text)
		if len(match) != 2 {
			t.Fatalf("fixture Canvas hash missing from public observation: %q", observation.Text)
		}
		return match[1]
	}
	assertSaved := func(sessionID, note, wantedHash string) {
		t.Helper()
		observation := observe(sessionID)
		for _, prefix := range []string{"Saved note: ", "Cookie note: "} {
			if !strings.Contains(observation.Text, prefix+note) {
				t.Fatalf("website state did not survive: missing %q in %q", prefix+note, observation.Text)
			}
		}
		if got := fixtureHash(observation); got != wantedHash {
			t.Fatalf("same profile/site Canvas changed: got %s, want %s", got, wantedHash)
		}
	}
	save := func(sessionID, note string) {
		t.Helper()
		observation := observe(sessionID)
		var inputRef string
		for _, element := range observation.Elements {
			if element.Tag == "input" {
				inputRef = element.Ref
			}
		}
		if inputRef == "" {
			t.Fatal("public observation did not expose the fixture input")
		}
		execute(domain.Command{Type: "session.act", SessionID: sessionID, Action: &domain.BrowserAction{
			Type: "fill", Ref: inputRef, Revision: &observation.Revision, Text: note,
		}})
		execute(domain.Command{Type: "session.act", SessionID: sessionID, Action: &domain.BrowserAction{
			Type: "click", Selector: "#save",
		}})
	}

	first := start(profile.ID)
	originalPin := readPin(profile.ID)
	originalHash := fixtureHash(observe(first.ID))
	savedNote := "Saved through real input 中文 👩🏽‍💻"
	save(first.ID, savedNote)
	assertSaved(first.ID, savedNote, originalHash)
	stop(first.ID)
	if got := readPin(profile.ID); got != originalPin {
		t.Fatal("stopping the profile changed its build pin")
	}
	different := createProfile("Native Canvas second seed", 1001)
	differentSession := start(different.ID)
	if fixtureHash(observe(differentSession.ID)) == originalHash {
		t.Fatal("the selected different profile seeds did not vary Canvas through the controller")
	}
	stop(differentSession.ID)
	// Losing the default build must not disable a profile pinned to a healthy
	// independently installed build. New unpinned profiles remain unavailable.
	// Each workspace has exactly one installation. Check its actual default
	// before simulating loss so the test cannot create an unused pointer.
	pointer := filepath.Join(dataDir, "engines", "native-canvas", "current")
	current, err := os.ReadFile(pointer)
	if errors.Is(err, os.ErrNotExist) {
		pointer += "." + runtime.GOOS + "-" + runtime.GOARCH
		current, err = os.ReadFile(pointer)
	}
	if err != nil || strings.TrimSpace(string(current)) != originalPin {
		t.Fatal("installed default did not match the new profile's pin")
	}
	if err := os.WriteFile(pointer, []byte(strings.Repeat("0", 64)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pinnedState, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, engine := range pinnedState.Engines {
		if engine.ID == "native-fingerprint" && engine.Available {
			t.Fatal("missing default build was advertised as available for new profiles")
		}
	}
	if availability := pinnedState.ProfileEngines[profile.ID]; !availability.Available || availability.Version == nil || *availability.Version != expectedVersion {
		t.Fatalf("healthy pinned profile was disabled by missing default build: %+v", availability)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w = nil
	w = openWorkspace()
	reopenedState, err := w.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundProfile := false
	for _, candidate := range reopenedState.Profiles {
		if candidate.ID == profile.ID {
			foundProfile = true
			if candidate.Engine != profile.Engine || candidate.Seed != profile.Seed {
				t.Fatalf("controller restart changed profile identity: %+v", candidate)
			}
		}
	}
	if !foundProfile {
		t.Fatal("controller restart lost the saved native profile")
	}
	restarted := start(profile.ID)
	if restarted.ID == first.ID {
		t.Fatal("restart reused a stopped session instead of starting a new browser")
	}
	assertSaved(restarted.ID, savedNote, originalHash)
	if got := readPin(profile.ID); got != originalPin {
		t.Fatal("restarting the profile selected a different native build")
	}
	stop(restarted.ID)
	checkpoint := execute(domain.Command{Type: "checkpoint.create", ProfileID: profile.ID}).Data.Checkpoint
	if checkpoint == nil || checkpoint.Engine != "native-fingerprint" {
		t.Fatalf("checkpoint lost the native engine identity: %+v", checkpoint)
	}

	// Change the original after the checkpoint so restore must recover the saved
	// point in time instead of accidentally reusing the original's live state.
	changed := start(profile.ID)
	changedNote := "Original changed after checkpoint"
	save(changed.ID, changedNote)
	assertSaved(changed.ID, changedNote, originalHash)
	stop(changed.ID)
	restored := execute(domain.Command{Type: "checkpoint.restore", CheckpointID: checkpoint.ID, Name: "Native Canvas restored"}).Data.Profile
	if restored == nil || restored.ID == profile.ID || restored.Engine != profile.Engine || restored.Seed != profile.Seed {
		t.Fatalf("restore did not preserve the native engine and seed in a new profile: %+v", restored)
	}
	if got := readPin(restored.ID); got != originalPin {
		t.Fatal("checkpoint restore did not retain the recorded immutable build pin")
	}
	restoredSession := start(restored.ID)
	assertSaved(restoredSession.ID, savedNote, originalHash)
	if got := readPin(restored.ID); got != originalPin {
		t.Fatal("starting the restored profile changed its recorded build pin")
	}
	stop(restoredSession.ID)
	t.Logf("verified %s: native Workspace input, cookie/localStorage and Canvas stability, controller restart, checkpoint state and build pin", first.EngineVersion)
}

func assertPublishedNativeCanvasV1Export(t *testing.T, exportDir string) {
	t.Helper()
	const publishedManifest = "c504eb5ff4a2b2232ef83bc05dbfb4ce43fedf39f0e2c1a959c7a6f5cf67bf81"
	const publishedSource = "4ff4b64971c8097631a4f17d2f7fb050e8ede62b1b3c0f1ef0a1fffcac11bbb7"
	const publishedPatch = "33f01a111bb7178dd4cd3f9271227e46b5649f94486b6652cc386c6cdbb7a306"
	raw, err := os.ReadFile(filepath.Join(exportDir, "build-receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var receipt struct {
		SchemaVersion        int    `json:"schemaVersion"`
		Platform             string `json:"platform"`
		BundleManifestSHA256 string `json:"bundleManifestSha256"`
		SourceSHA256         string `json:"sourceSha256"`
		CanvasPatchSHA256    string `json:"canvasPatchSha256"`
	}
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(exportDir, "bundle-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(manifest)
	if receipt.SchemaVersion != 1 || receipt.Platform != "darwin-amd64" ||
		receipt.BundleManifestSHA256 != publishedManifest || receipt.SourceSHA256 != publishedSource ||
		receipt.CanvasPatchSHA256 != publishedPatch || hex.EncodeToString(sum[:]) != publishedManifest {
		t.Fatalf("real export is not the unchanged published Intel v1 candidate: %+v", receipt)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(manifest, &entries); err != nil || len(entries) != 474 {
		t.Fatalf("published v1 manifest differs from its 474-entry bundle: %d, %v", len(entries), err)
	}
}

const nativeCanvasWorkspaceFixture = `<!doctype html>
<meta charset="utf-8"><title>Owned native Canvas fixture</title>
<main>
<h1>Native Canvas profile fixture</h1>
<label for="note">Saved research note</label><input id="note">
<button id="save" type="button">Save locally</button>
<p id="saved"></p><p id="cookie"></p><p id="rendering"></p><p id="identity"></p>
<canvas id="canvas" width="400" height="90"></canvas>
</main>
<script>
const storageKey = 'aperture-native-canvas-note';
const note = document.getElementById('note');
document.getElementById('identity').textContent = 'Browser user agent: ' + navigator.userAgent + '; Navigator platform: ' + navigator.platform;
function display() {
  document.getElementById('saved').textContent = 'Saved note: ' + (localStorage.getItem(storageKey) || '(empty)');
  const item = document.cookie.split('; ').find(value => value.startsWith('aperture_native_note='));
  document.getElementById('cookie').textContent = 'Cookie note: ' + (item ? decodeURIComponent(item.slice(item.indexOf('=') + 1)) : '(empty)');
}
note.value = localStorage.getItem(storageKey) || '';
document.getElementById('save').onclick = () => {
  localStorage.setItem(storageKey, note.value);
  document.cookie = 'aperture_native_note=' + encodeURIComponent(note.value) + '; Max-Age=3600; Path=/; SameSite=Lax';
  display();
};
const canvas = document.getElementById('canvas');
const context = canvas.getContext('2d', {willReadFrequently:true});
context.fillStyle = '#f4e8ce'; context.fillRect(0, 0, 400, 90);
context.font = '24px sans-serif'; context.fillStyle = '#173e62';
context.fillText('Aperture 123 中文', 14, 48);
let hash = 2166136261;
for (const value of context.getImageData(0, 0, 400, 90).data) hash = Math.imul(hash ^ value, 16777619);
document.getElementById('rendering').textContent = 'Canvas hash: ' + (hash >>> 0).toString(16).padStart(8, '0');
display();
</script>`
