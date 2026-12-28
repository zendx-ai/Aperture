package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestChallengeFrameProfiles(t *testing.T) {
	runtime := &Runtime{}
	solver := newChallengeSolver(&running{runtime: runtime})
	allowed := []string{
		"https://challenges.cloudflare.com/cdn-cgi/challenge-platform/h/g/turnstile/f/abc/new/normal?lang=auto",
		"https://challenges.cloudflare.com/turnstile/v0/g/abc/api.js",
	}
	for _, raw := range allowed {
		profile, found := solver.profileForFrameURL(raw)
		if !found || profile.Kind != "turnstile" {
			t.Errorf("expected trusted Turnstile frame: %s", raw)
		}
	}
	blocked := []string{
		"http://challenges.cloudflare.com/cdn-cgi/challenge-platform/h/g/turnstile/f/abc",
		"https://example.test/cdn-cgi/challenge-platform/h/g/turnstile/f/abc",
		"https://challenges.cloudflare.com/privacy",
		"https://challenges.cloudflare.com/turnstile-not-a-path",
		"about:blank",
	}
	for _, raw := range blocked {
		if _, found := solver.profileForFrameURL(raw); found {
			t.Errorf("unexpected trusted frame: %s", raw)
		}
	}
	runtime.challengeTestOrigins = map[string]bool{"http://localhost:4399": true}
	if profile, found := solver.profileForFrameURL("http://localhost:4399/cdn-cgi/challenge-platform/h/g/turnstile/f/test"); !found || profile.Kind != "turnstile" {
		t.Fatal("explicit loopback test origin was not trusted")
	}
	profile, _ := profileByKind("turnstile")
	if !isRetryFrame(profile, "https://challenges.cloudflare.com/cdn-cgi/challenge-platform/h/g/turnstile/f/x/failure_retry/normal") || !isRetryFrame(profile, "https://challenges.cloudflare.com/cdn-cgi/challenge-platform/h/g/turnstile/f/x/crashed_retry/normal") {
		t.Fatal("Turnstile retry frames were not classified")
	}
	if isRetryFrame(profile, "https://challenges.cloudflare.com/cdn-cgi/challenge-platform/h/g/turnstile/f/x/new/normal") {
		t.Fatal("fresh Turnstile frame was misclassified as retry")
	}
	if dataDome, found := solver.profileForFrameURL("https://geo.captcha-delivery.com/captcha/?initialCid=test"); !found || dataDome.Kind != "datadome" {
		t.Fatal("DataDome captcha frame was not classified")
	}
	if dataDome, found := solver.profileForFrameURL("http://localhost:4399/captcha/?initialCid=test"); !found || dataDome.Kind != "datadome" {
		t.Fatal("loopback DataDome-profile frame was not classified")
	}
	if _, found := solver.profileForFrameURL("https://example.test/captcha/?initialCid=test"); found {
		t.Fatal("untrusted host was classified as a challenge frame")
	}
}

func TestChallengeSolverClicksTrustedCheckbox(t *testing.T) {
	requireNativeChrome(t)
	var frameOrigin string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>Turnstile fixture</title>
<style>#frame{margin:90px;width:300px;height:65px;border:0}#turnstile-widget{display:block}</style></head>
<body><h1>Turnstile fixture</h1><iframe id="frame" title="Widget containing a Cloudflare security challenge" src="%s/cdn-cgi/challenge-platform/h/g/turnstile/f/av0/fixture/new/normal?lang=auto"></iframe>
<input type="hidden" name="cf-turnstile-response" value=""><p id="status">waiting</p><p id="frame-status">loading</p>
<script>
window.addEventListener("message", function(event) {
  if (event.data && event.data.type === "aperture-turnstile-fixture") {
    document.querySelector("#status").textContent = "verified:" + event.data.trusted;
    document.querySelector("#frame-status").textContent = "success";
    document.querySelector('input[name="cf-turnstile-response"]').value = "fixture-token";
  }
});
</script></body></html>`, frameOrigin)
		case "/cdn-cgi/challenge-platform/h/g/turnstile/f/av0/fixture/new/normal":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Verify</title>
<style>html,body{margin:0;width:300px;height:65px;background:#fff;font:14px system-ui}button{box-sizing:border-box;width:298px;height:63px;margin:1px;border:1px solid #bbb;background:#fafafa;text-align:left;padding-left:22px}</style></head>
<body><button id="challenge" role="button" aria-label="Verify you are human"><span aria-hidden="true">□</span> Verify you are human</button><p id="result" aria-live="polite"></p>
<script>
const button = document.getElementById("challenge");
button.addEventListener("click", function(event) {
  const trusted = event.isTrusted;
  document.getElementById("result").textContent = trusted ? "Success!" : "untrusted";
  document.getElementById("challenge").setAttribute("aria-checked", trusted ? "true" : "false");
  parent.postMessage({type: "aperture-turnstile-fixture", trusted: trusted}, "*");
});
</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	parsed, err := url.Parse(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	frameOrigin = "http://localhost:" + parsed.Port()

	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{frameOrigin: true}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := "turnstile-fixture"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 760}, Interaction: "instant", StartURL: site.URL}
	in := sessionLaunch(root, id, profile, func(input *domain.RuntimeLaunch) {
		input.Display = domain.DisplayHeadless
		input.DataDir = filepath.Join(root, "profile")
	})
	info, err := runtime.Launch(ctx, in)
	if err != nil {
		t.Fatalf("launch fixture: %v", err)
	}
	t.Cleanup(func() {
		if _, stopErr := runtime.Stop(context.Background(), id); stopErr != nil {
			t.Errorf("stop fixture: %v", stopErr)
		}
	})
	if info.RuntimeEnabled {
		t.Fatal("fixture launch unexpectedly enabled Runtime")
	}

	var status string
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		observed, evalErr := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
		if evalErr == nil {
			status = testEvalString(observed.Value)
			if status == "verified:true" {
				break
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
	if status != "verified:true" {
		latest, _ := runtime.Info(ctx, id)
		t.Fatalf("automatic solver did not click the trusted fixture checkbox: status=%q challenge=%+v", status, latest.Challenge)
	}

	for time.Now().Before(deadline) {
		info, err = runtime.Info(ctx, id)
		if err == nil && info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("read runtime info: %v", err)
	}
	if info.RuntimeEnabled {
		t.Fatal("automatic Turnstile solving enabled Runtime")
	}
	if info.Challenge == nil {
		t.Fatal("session did not report challenge state")
	}
	if info.Challenge.Phase != challengePhaseSolved || info.Challenge.Kind != "turnstile" || info.Challenge.Label != "Turnstile" || info.Challenge.Provider != challengeProviderBuiltin {
		t.Fatalf("unexpected solved challenge state: %+v", *info.Challenge)
	}
	if info.Challenge.Attempts < 1 {
		t.Fatalf("solver reported no trusted pointer attempts: %+v", *info.Challenge)
	}
	if info.Challenge.PageOrigin != site.URL || info.Challenge.FrameOrigin != frameOrigin {
		t.Fatalf("challenge origins did not stay scoped: %+v", *info.Challenge)
	}
	if info.Challenge.SolvedAt == "" || !strings.Contains(info.Challenge.Detail, "success") {
		t.Fatalf("solved challenge lacks evidence: %+v", *info.Challenge)
	}
	if info.Metrics.Actions < 1 {
		t.Fatalf("trusted pointer action was not reflected in session metrics: %+v", info.Metrics)
	}
	token, err := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector('input[name="cf-turnstile-response"]').value`})
	if err != nil || testEvalString(token.Value) != "fixture-token" {
		t.Fatalf("fixture did not issue a token after trusted click: value=%s err=%v", token.Value, err)
	}
}

func testEvalString(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

func TestChallengeSolverIgnoresOrdinaryFrame(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><title>Ordinary frame fixture</title><iframe src="/ordinary-frame" width="300" height="65"></iframe><p id="status">idle</p>`)
		case "/ordinary-frame":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><title>Ordinary</title><button id="ordinary" aria-label="Verify you are human" onclick="this.textContent='clicked'">Verify you are human</button>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	id := "ordinary-frame"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 900, Height: 650}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch ordinary fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	if info.Challenge != nil {
		t.Fatalf("ordinary iframe was misclassified as a challenge: %+v", *info.Challenge)
	}
	time.Sleep(1800 * time.Millisecond)
	status, err := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
	if err != nil || testEvalString(status.Value) != "idle" {
		t.Fatalf("ordinary page was touched: value=%v err=%v", status.Value, err)
	}
	info, err = runtime.Info(ctx, id)
	if err != nil || info.Challenge != nil || info.Metrics.Actions != 0 {
		t.Fatalf("ordinary iframe got solver state or input: info=%+v err=%v", info, err)
	}
}

func TestChallengeSolverRecognizesInterstitialClearance(t *testing.T) {
	requireNativeChrome(t)
	var frameOrigin string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>Just a moment...</title>
<style>#frame{margin:120px;width:300px;height:65px;border:0}</style></head>
<body><p>Performing security verification</p><iframe id="frame" title="Widget containing a Cloudflare security challenge" src="%s/cdn-cgi/challenge-platform/h/g/turnstile/f/av0/interstitial/new/normal"></iframe>
<p id="status">challenged</p>
<script>
window.addEventListener("message", function(event) {
  if (event.data && event.data.type === "aperture-interstitial-fixture" && event.data.trusted) {
    document.querySelector("#frame").remove();
    history.replaceState(null, "", "/cleared");
    document.title = "Cleared destination";
    document.querySelector("#status").textContent = "cleared";
  }
});
</script></body></html>`, frameOrigin)
		case "/cdn-cgi/challenge-platform/h/g/turnstile/f/av0/interstitial/new/normal":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><title>Verify</title><style>html,body{margin:0;width:300px;height:65px}button{width:296px;height:61px;margin:2px}</style>
<button aria-label="Verify you are human">Verify you are human</button><p id="result"></p>
<script>document.querySelector("button").addEventListener("click", function(event){document.querySelector("#result").textContent="Success!";parent.postMessage({type:"aperture-interstitial-fixture",trusted:event.isTrusted},"*")});</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	parsed, err := url.Parse(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	frameOrigin = "http://localhost:" + parsed.Port()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{frameOrigin: true}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := "turnstile-interstitial"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 760}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch interstitial fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		info, err = runtime.Info(ctx, id)
		if err == nil && info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || info.Challenge == nil || info.Challenge.Phase != challengePhaseSolved || info.Challenge.Attempts != 1 {
		t.Fatalf("interstitial clearance was not recorded as solved: info=%+v err=%v", info.Challenge, err)
	}
	if info.Challenge.SolvedAt == "" || !strings.Contains(info.Challenge.Detail, "normal page") {
		t.Fatalf("interstitial solved state lacks clearance evidence: %+v", *info.Challenge)
	}
	if info.RuntimeEnabled {
		t.Fatal("interstitial solving enabled Runtime")
	}
}

func TestChallengeSolverDragsToExplicitTarget(t *testing.T) {
	requireNativeChrome(t)
	var frameOrigin string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>Slider verification fixture</title>
<style>#challenge-frame{display:block;margin:100px auto;width:340px;height:174px;border:0}</style></head>
<body><h1>Complete the verification</h1><iframe id="challenge-frame" title="Verification challenge" src="%s/captcha/?initialCid=fixture&t=fe"></iframe><p id="status">waiting</p>
<script>window.addEventListener("message", function(event){if(event.data&&event.data.type==="aperture-slider-fixture"){document.querySelector("#status").textContent="verified:"+event.data.trusted;}});</script></body></html>`, frameOrigin)
		case "/captcha/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Verification</title>
<style>html,body{margin:0;width:340px;height:174px;background:#fff;font:14px system-ui}
.sliderContainer{position:relative;width:280px;height:40px;margin:40px auto 0;background:#f7f9fa;border:1px solid #ddd}
.slider{position:absolute;left:0;top:0;width:63px;height:40px;background:#f7f7f7;border:1px solid #555;border-radius:10px;cursor:grab}
.sliderTarget{position:absolute;left:222px;top:0;width:63px;height:40px;background:#fff;border:1px solid #555;border-radius:10px}
.sliderMask{position:absolute;left:1px;top:1px;height:38px;background:#d1e9fe}
.sliderText{text-align:center;margin-top:10px}</style></head>
<body><div id="captcha__frame"><div id="captcha__element"><div class="sliderContainer"><div class="sliderMask"></div><div class="sliderTarget"><i class="sliderTargetIcon"></i></div><div class="slider"><i class="sliderIcon"></i></div></div><div class="sliderText">Slide right to secure your access</div></div></div>
<script>
const handle=document.querySelector(".slider"), mask=document.querySelector(".sliderMask"), container=document.querySelector(".sliderContainer");
let dragging=false,startX=0,startLeft=0,trustedDown=false;
handle.addEventListener("mousedown",function(e){dragging=true;startX=e.clientX;startLeft=parseFloat(handle.style.left||"0");trustedDown=e.isTrusted;});
document.addEventListener("mousemove",function(e){if(!dragging)return;const left=Math.min(222,Math.max(0,startLeft+e.clientX-startX));handle.style.left=left+"px";mask.style.width=(left+4)+"px";});
document.addEventListener("mouseup",function(){if(!dragging)return;dragging=false;const left=parseFloat(handle.style.left||"0");if(trustedDown&&left>=220){container.classList.add("slider-success");document.getElementById("captcha__element").classList.add("captcha-success");parent.postMessage({type:"aperture-slider-fixture",trusted:true},"*");}else{container.classList.add("slider-error");}});
</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	parsed, _ := url.Parse(site.URL)
	frameOrigin = "http://localhost:" + parsed.Port()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{frameOrigin: true}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id := "slider-explicit-target"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch slider fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(15 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		observed, evalErr := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
		if evalErr == nil {
			status = testEvalString(observed.Value)
			if status == "verified:true" {
				break
			}
		}
		time.Sleep(120 * time.Millisecond)
	}
	if status != "verified:true" {
		latest, _ := runtime.Info(ctx, id)
		t.Fatalf("slider was not dragged to its explicit target: status=%q challenge=%+v", status, latest.Challenge)
	}
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if info.Challenge == nil || info.Challenge.Kind != "datadome" || info.Challenge.Label != "DataDome" || info.Challenge.Phase != challengePhaseSolved || info.Challenge.Attempts != 1 {
		t.Fatalf("unexpected DataDome-profile state: %+v", info.Challenge)
	}
	if info.RuntimeEnabled {
		t.Fatal("slider solving enabled Runtime")
	}
}

func TestChallengeSolverUsesVisualGapForPuzzleSlider(t *testing.T) {
	requireNativeChrome(t)
	var frameOrigin string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, `<!doctype html><html><head><meta charset="utf-8"><title>Puzzle slider fixture</title>
<style>#challenge-frame{display:block;margin:80px auto;width:340px;height:242px;border:0}</style></head><body><iframe id="challenge-frame" title="Puzzle verification" src="%s/captcha/?initialCid=puzzle&t=fe"></iframe><p id="status">waiting</p>
<script>window.addEventListener("message", function(event){if(event.data&&event.data.type==="aperture-puzzle-fixture"){document.querySelector("#status").textContent="verified:"+event.data.trusted;}});</script></body></html>`, frameOrigin)
		case "/captcha/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Puzzle verification</title>
<style>html,body{margin:0;width:340px;height:242px;background:#fff}canvas{display:block;width:280px;height:155px;margin:0 auto}
.sliderContainer{position:relative;width:280px;height:40px;margin:12px auto 0;background:#f7f9fa;border:1px solid #ddd}
.slider{position:absolute;left:0;top:0;width:63px;height:40px;background:#f7f7f7;border:1px solid #555;border-radius:8px;cursor:grab}
.sliderMask{position:absolute;left:1px;top:1px;height:38px;background:#d1e9fe}</style></head>
<body><canvas id="puzzle-image" width="280" height="155"></canvas><div class="sliderContainer"><div class="sliderMask"></div><div class="slider"><i class="sliderIcon"></i></div></div>
<script>
const canvas=document.getElementById("puzzle-image"),ctx=canvas.getContext("2d");
const gradient=ctx.createLinearGradient(0,0,280,0);gradient.addColorStop(0,"#c8d6e5");gradient.addColorStop(1,"#dde7ef");ctx.fillStyle=gradient;ctx.fillRect(0,0,280,155);
ctx.fillStyle="#2f3b4a";ctx.fillRect(140,3,5,149); // the visual gap target
const handle=document.querySelector(".slider"),mask=document.querySelector(".sliderMask");
let dragging=false,startX=0,startLeft=0,trustedDown=false;
handle.addEventListener("mousedown",function(e){dragging=true;startX=e.clientX;startLeft=parseFloat(handle.style.left||"0");trustedDown=e.isTrusted;});
document.addEventListener("mousemove",function(e){if(!dragging)return;const left=Math.min(217,Math.max(0,startLeft+e.clientX-startX));handle.style.left=left+"px";mask.style.width=(left+4)+"px";});
document.addEventListener("mouseup",function(){if(!dragging)return;dragging=false;const left=parseFloat(handle.style.left||"0");if(trustedDown&&Math.abs(left-108.5)<=6){handle.closest(".sliderContainer").classList.add("slider-success");parent.postMessage({type:"aperture-puzzle-fixture",trusted:true},"*");}else{handle.closest(".sliderContainer").classList.add("slider-error");parent.postMessage({type:"aperture-puzzle-fixture",trusted:false},"*");}});
</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	parsed, _ := url.Parse(site.URL)
	frameOrigin = "http://localhost:" + parsed.Port()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{frameOrigin: true}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	id := "slider-visual-gap"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 840}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch puzzle fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(18 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		observed, evalErr := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
		if evalErr == nil {
			status = testEvalString(observed.Value)
			if status == "verified:true" {
				break
			}
		}
		time.Sleep(120 * time.Millisecond)
	}
	if status != "verified:true" {
		latest, _ := runtime.Info(ctx, id)
		t.Fatalf("visual gap was not solved: status=%q challenge=%+v", status, latest.Challenge)
	}
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if info.Challenge == nil || info.Challenge.Kind != "datadome" || info.Challenge.Phase != challengePhaseSolved || info.Challenge.Attempts != 1 {
		t.Fatalf("unexpected visual puzzle state: %+v", info.Challenge)
	}
	if info.RuntimeEnabled {
		t.Fatal("visual puzzle solving enabled Runtime")
	}
}
