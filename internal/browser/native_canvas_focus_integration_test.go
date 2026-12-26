package browser_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
)

// A browser that never answers page RAF must still handle public input actions.
// Exercise each configured export in a separate, disposable workspace.
func TestRealNativeCanvasActionsDoNotWaitForPageRAF(t *testing.T) {
	published := os.Getenv("APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT")
	configured := os.Getenv("APERTURE_TEST_NATIVE_CANVAS_EXPORT")
	if published == "" && configured == "" {
		t.Skip("set APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT or APERTURE_TEST_NATIVE_CANVAS_EXPORT to a real export")
	}
	if published != "" {
		t.Run("published-v1", func(t *testing.T) {
			runRealBrowserActionsWithoutPageRAF(t, "native-fingerprint", published)
		})
	}
	if configured != "" && configured != published {
		t.Run("configured", func(t *testing.T) {
			runRealBrowserActionsWithoutPageRAF(t, "native-fingerprint", configured)
		})
	}
}

func TestRegularBrowserActionsDoNotWaitForPageRAF(t *testing.T) {
	probe := browser.New(t.TempDir())
	engines, err := probe.Engines(context.Background())
	_ = probe.Close()
	if err != nil {
		t.Fatal(err)
	}
	available := false
	for _, engine := range engines {
		if engine.ID == "chromium" && engine.Available {
			available = true
		}
	}
	if !available {
		t.Skip("ordinary native Chromium is unavailable")
	}
	runRealBrowserActionsWithoutPageRAF(t, "chromium", "")
}

func runRealBrowserActionsWithoutPageRAF(t *testing.T, engine, export string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><title>Focus fixture</title><main>
<label for="draft">Draft</label><input id="draft" aria-label="Draft" oninput="document.querySelector('#result').textContent=this.value||'EMPTY'" onchange="document.querySelector('#change').textContent='changed:'+this.value"><button id="publish" onclick="document.querySelector('#result').textContent='clicked'">Publish</button><p id="result"></p><p id="change">unchanged</p><p id="keys">balance:0</p>
<div id="rich" contenteditable="true" oninput="document.querySelector('#rich-result').textContent=this.textContent">original</div><p id="rich-result"></p>
<canvas id="canvas" width="400" height="90"></canvas></main><script>
const context=document.getElementById('canvas').getContext('2d',{willReadFrequently:true});
context.fillStyle='#f4e8ce';context.fillRect(0,0,400,90);context.font='24px sans-serif';context.fillStyle='#173e62';
context.fillText('Aperture 123 中文',14,48);
let hash=2166136261;for(const value of context.getImageData(0,0,400,90).data)hash=Math.imul(hash^value,16777619);
document.body.dataset.canvasHash=(hash>>>0).toString(16);
let backspaceBalance=0;
document.addEventListener('keydown',event=>{if(event.key==='Backspace'){backspaceBalance++;document.getElementById('keys').textContent='balance:'+backspaceBalance}});
document.addEventListener('keyup',event=>{if(event.key==='Backspace'){backspaceBalance--;document.getElementById('keys').textContent='balance:'+backspaceBalance}});
window.requestAnimationFrame=()=>0;
</script>`))
	}))
	defer server.Close()
	if export != "" {
		if _, err := browser.SetupNativeCanvas(ctx, root, export); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"profile", "artifacts", "uploads"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	r := browser.New(root)
	defer r.Close()
	const sessionID = "bounded-browser-actions"
	if _, err := r.Launch(ctx, domain.RuntimeLaunch{
		SessionID: sessionID,
		Profile: domain.Profile{Engine: domain.EngineKind(engine), Seed: 1000, Locale: "en-US", Timezone: "UTC",
			Viewport: domain.Viewport{Width: 800, Height: 600}, Interaction: "instant", StartURL: server.URL},
		DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"),
		UploadDir: filepath.Join(root, "uploads"), Display: domain.DisplayHeadless,
	}); err != nil {
		t.Fatal(err)
	}
	observation, err := r.Observe(ctx, sessionID, "")
	if err != nil {
		t.Fatal(err)
	}
	observation, err = r.Observe(ctx, sessionID, "")
	if err != nil {
		t.Fatal(err)
	}
	var inputRef string
	for _, element := range observation.Elements {
		if element.Tag == "input" {
			inputRef = element.Ref
		}
	}
	if inputRef == "" {
		t.Fatal("fixture input was not in the public observation")
	}
	actionCtx, actionCancel := context.WithTimeout(ctx, 8*time.Second)
	defer actionCancel()
	if err := r.Act(actionCtx, sessionID, domain.BrowserAction{Type: "fill", Ref: inputRef, Revision: &observation.Revision, Text: "bounded focus"}); err != nil {
		t.Fatalf("%s fill stalled at focus/repaint: %v", engine, err)
	}
	confirmed, err := r.Verify(ctx, sessionID, domain.Verification{Selector: "#result", Text: "bounded focus"})
	if err != nil || !confirmed.Confirmed {
		t.Fatalf("%s fill did not reach its target: %+v, %v", engine, confirmed, err)
	}
	change, err := r.Extract(ctx, sessionID, domain.ExtractInput{Selector: "#change"})
	if err != nil || len(change.Records) != 1 || change.Records[0].Text != "unchanged" {
		t.Fatalf("%s text fill fired change before blur: %+v, %v", engine, change.Records, err)
	}
	clickCtx, clickCancel := context.WithTimeout(ctx, 8*time.Second)
	defer clickCancel()
	if err := r.Act(clickCtx, sessionID, domain.BrowserAction{Type: "click", Selector: "#publish"}); err != nil {
		t.Fatalf("%s click stalled at actionability/repaint: %v", engine, err)
	}
	confirmed, err = r.Verify(ctx, sessionID, domain.Verification{Selector: "#result", Text: "clicked"})
	if err != nil || !confirmed.Confirmed {
		t.Fatalf("%s click did not reach its target: %+v, %v", engine, confirmed, err)
	}
	change, err = r.Extract(ctx, sessionID, domain.ExtractInput{Selector: "#change"})
	if err != nil || len(change.Records) != 1 || change.Records[0].Text != "changed:bounded focus" {
		t.Fatalf("%s blur did not deliver native change: %+v, %v", engine, change.Records, err)
	}
	naturalClickCtx, naturalClickCancel := context.WithTimeout(ctx, 12*time.Second)
	defer naturalClickCancel()
	if err := r.Act(naturalClickCtx, sessionID, domain.BrowserAction{Type: "click", Selector: "#publish"}, domain.InputPolicy{Mode: "natural"}); err != nil {
		t.Fatalf("natural %s click stalled at actionability/repaint: %v", engine, err)
	}
	typeCtx, typeCancel := context.WithTimeout(ctx, 12*time.Second)
	defer typeCancel()
	if err := r.Act(typeCtx, sessionID, domain.BrowserAction{Type: "type", Selector: "#draft", Text: "X"}, domain.InputPolicy{Mode: "natural"}); err != nil {
		t.Fatalf("natural %s typing stalled at focus/repaint: %v", engine, err)
	}
	confirmed, err = r.Verify(ctx, sessionID, domain.Verification{Selector: "#result", Text: "X"})
	if err != nil || !confirmed.Confirmed {
		t.Fatalf("natural %s typing did not reach its target: %+v, %v", engine, confirmed, err)
	}
	clearCtx, clearCancel := context.WithTimeout(ctx, 8*time.Second)
	defer clearCancel()
	if err := r.Act(clearCtx, sessionID, domain.BrowserAction{Type: "fill", Selector: "#draft", Text: ""}); err != nil {
		t.Fatalf("%s empty fill stalled: %v", engine, err)
	}
	confirmed, err = r.Verify(ctx, sessionID, domain.Verification{Selector: "#result", Text: "EMPTY"})
	if err != nil || !confirmed.Confirmed {
		t.Fatalf("%s empty fill failed to clear its target: %+v, %v", engine, confirmed, err)
	}
	keys, err := r.Extract(ctx, sessionID, domain.ExtractInput{Selector: "#keys"})
	if err != nil || len(keys.Records) != 1 || keys.Records[0].Text != "balance:0" {
		t.Fatalf("%s empty fill left Backspace pressed: %+v, %v", engine, keys.Records, err)
	}
	richCtx, richCancel := context.WithTimeout(ctx, 8*time.Second)
	defer richCancel()
	if err := r.Act(richCtx, sessionID, domain.BrowserAction{Type: "fill", Selector: "#rich", Text: "replaced"}); err != nil {
		t.Fatalf("%s contenteditable fill stalled: %v", engine, err)
	}
	confirmed, err = r.Verify(ctx, sessionID, domain.Verification{Selector: "#rich-result", Text: "replaced"})
	if err != nil || !confirmed.Confirmed {
		t.Fatalf("%s contenteditable fill failed: %+v, %v", engine, confirmed, err)
	}
	capture, err := r.Extract(ctx, sessionID, domain.ExtractInput{Selector: "#rich"})
	if err != nil || len(capture.Records) != 1 || capture.Records[0].Text != "replaced" {
		t.Fatalf("%s contenteditable fill did not replace previous text: %+v, %v", engine, capture.Records, err)
	}
}
