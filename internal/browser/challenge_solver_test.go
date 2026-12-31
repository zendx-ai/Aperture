package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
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
	if recaptcha, found := solver.profileForFrameURL("https://www.google.com/recaptcha/api2/anchor?k=test"); !found || recaptcha.Kind != "recaptcha" {
		t.Fatal("reCAPTCHA anchor frame was not classified")
	}
	if hcaptcha, found := solver.profileForFrameURL("https://newassets.hcaptcha.com/captcha/v1/test/static/index.html"); !found || hcaptcha.Kind != "hcaptcha" {
		t.Fatal("hCaptcha frame was not classified")
	}
	vercel := &proto.TargetTargetInfo{Title: "Vercel Security Checkpoint", URL: "https://www.example.com/"}
	if vercelProfile, found := solver.profileForInterstitial(vercel); !found || vercelProfile.Kind != "vercel" {
		t.Fatal("Vercel Security Checkpoint was not classified")
	}
	if tencentProfile, found := solver.profileForFrameURL("https://captcha.gtimg.com/static/template/drag_ele.9a57c7b9.html"); !found || tencentProfile.Kind != "tencent" {
		t.Fatal("Tencent TCaptcha template frame was not classified")
	}
	if friendly, found := solver.profileForFrameURL("https://eu.frcapi.com/api/v2/captcha/widget?origin=https%3A%2F%2Ffriendlycaptcha.com"); !found || friendly.Kind != "friendlycaptcha" {
		t.Fatal("Friendly Captcha widget frame was not classified")
	}
	if mtcaptcha, found := solver.profileForFrameURL("https://service2.mtcaptcha.com/mtcv1/client/iframe.html?sitekey=test"); !found || mtcaptcha.Kind != "mtcaptcha" {
		t.Fatal("MTCaptcha widget frame was not classified")
	}
	if altcha, found := profileByKind("altcha"); !found || altcha.Label != "ALTCHA" {
		t.Fatal("ALTCHA profile was not registered")
	}
	for url, kind := range map[string]string{
		"https://captcha-api.yandex.ru/checkbox.en.html?sitekey=test": "yandex",
		"https://api.capy.me/puzzle/get_iframe/?k=test":               "capy",
		"https://service.captchafox.com/captcha/widget?sitekey=test":  "captchafox",
	} {
		if profile, found := solver.profileForFrameURL(url); !found || profile.Kind != kind {
			t.Fatalf("frame %s was not classified as %s: %+v", url, kind, profile)
		}
	}
	for _, kind := range []string{"arcaptcha", "atbcaptcha", "cutcaptcha", "prosopo", "shumei", "vaptcha", "vk", "cap", "amazon", "botdetect"} {
		if _, found := profileByKind(kind); !found {
			t.Fatalf("%s profile was not registered", kind)
		}
	}
	for _, kind := range []string{"yandex", "lemin", "capy", "yidun", "captchafox", "aliyun", "imperva"} {
		if _, found := profileByKind(kind); !found {
			t.Fatalf("%s profile was not registered", kind)
		}
	}
	if awsProfile, found := solver.profileForFrameURL("https://abc123.token.awswaf.com/abc/captcha/v1/index.html"); !found || awsProfile.Kind != "awswaf" {
		t.Fatal("AWS WAF frame was not classified")
	}
	if geetestProfile, found := solver.profileForFrameURL("https://gcaptcha4.geetest.com/captcha/v4/index.html"); !found || geetestProfile.Kind != "geetest" {
		t.Fatal("GeeTest frame was not classified")
	}
	if arkoseProfile, found := solver.profileForFrameURL("https://client-api.arkoselabs.com/fc/gt2/public_key/demo"); !found || arkoseProfile.Kind != "arkose" {
		t.Fatal("Arkose frame was not classified")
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

func TestChallengeSolverReportsPassiveTopLevelCheckpoint(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Vercel Security Checkpoint</title></head>
<body><h1>We're verifying your browser</h1><p>This can take a few seconds.</p>
<script>setTimeout(function(){history.replaceState(null,"","/ready");document.title="Destination ready";document.body.innerHTML="<h1>Protected destination</h1>";}, 2200);</script></body></html>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	id := "vercel-passive"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 760}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch passive checkpoint fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(10 * time.Second)
	sawDetected := false
	for time.Now().Before(deadline) {
		info, err = runtime.Info(ctx, id)
		if err == nil && info.Challenge != nil {
			if info.Challenge.Kind == "vercel" && info.Challenge.Phase == challengePhaseDetected {
				sawDetected = true
			}
			if info.Challenge.Phase == challengePhaseSolved {
				break
			}
		}
		time.Sleep(45 * time.Millisecond)
	}
	if !sawDetected || err != nil || info.Challenge == nil || info.Challenge.Phase != challengePhaseSolved {
		t.Fatalf("passive Vercel checkpoint was not detected then cleared: sawDetected=%v info=%+v err=%v", sawDetected, info.Challenge, err)
	}
	if info.Challenge.Kind != "vercel" || info.Challenge.Label != "Vercel" || info.Challenge.Attempts != 0 || info.RuntimeEnabled {
		t.Fatalf("unexpected Vercel state: challenge=%+v runtimeEnabled=%v", *info.Challenge, info.RuntimeEnabled)
	}
	if !strings.Contains(info.Challenge.Detail, "normal page") {
		t.Fatalf("Vercel solved state lacks clearance evidence: %+v", *info.Challenge)
	}
}

func TestChallengeSolverHandlesSameProcessVerificationFrame(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Checkbox verification fixture</title>
<style>#anchor{margin:100px auto;display:block;width:304px;height:78px;border:0}</style></head><body>
<iframe id="anchor" title="reCAPTCHA" src="/recaptcha/api2/anchor?k=fixture"></iframe><p id="status">waiting</p>
<script>window.addEventListener("message",function(event){if(event.data&&event.data.type==="aperture-recaptcha-fixture"){document.querySelector("#status").textContent="verified:"+event.data.trusted;}});</script></body></html>`)
		case "/recaptcha/api2/anchor":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA</title><style>html,body{margin:0;width:304px;height:78px}#check{width:290px;height:70px;margin:4px;cursor:pointer}</style></head>
<body><div id="check" role="checkbox" aria-checked="false" aria-label="I'm not a robot">I'm not a robot</div>
<script>document.getElementById("check").addEventListener("click",function(event){this.setAttribute("aria-checked","true");this.className="success";parent.postMessage({type:"aperture-recaptcha-fixture",trusted:event.isTrusted},"*");});</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{site.URL: true}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	id := "same-process-recaptcha"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 760}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch same-process fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(12 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		observed, evalErr := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
		if evalErr == nil {
			status = testEvalString(observed.Value)
			if status == "verified:true" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if status != "verified:true" {
		latest, _ := runtime.Info(ctx, id)
		t.Fatalf("same-process verification frame was not clicked: status=%q challenge=%+v", status, latest.Challenge)
	}
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(70 * time.Millisecond)
	}
	if info.Challenge == nil || info.Challenge.Kind != "recaptcha" || info.Challenge.Label != "reCAPTCHA" || info.Challenge.Phase != challengePhaseSolved || info.Challenge.Attempts != 1 {
		t.Fatalf("unexpected same-process profile state: %+v", info.Challenge)
	}
	if info.RuntimeEnabled {
		t.Fatal("same-process solving enabled Runtime")
	}
}

func TestChallengeSolverSelectsVisibleRecaptchaFrameAmongHiddenOnes(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA challenge fixture</title>
<style>
body{margin:0;width:1000px;height:800px}
#hidden-anchor{width:0;height:0;border:0}
#badge-anchor{position:absolute;left:700px;top:700px;width:256px;height:60px;border:0}
#preload-bframe{position:absolute;left:1px;top:1px;width:983px;height:150px;border:0;visibility:hidden}
#visible-bframe{position:absolute;left:300px;top:40px;width:400px;height:580px;border:0}
</style></head><body>
<iframe id="hidden-anchor" title="reCAPTCHA" src="/recaptcha/api2/anchor?case=hidden"></iframe>
<iframe id="badge-anchor" title="reCAPTCHA" src="/recaptcha/api2/anchor?case=badge"></iframe>
<iframe id="preload-bframe" title="reCAPTCHA" src="/recaptcha/api2/bframe?case=preload"></iframe>
<iframe id="visible-bframe" title="reCAPTCHA" src="/recaptcha/api2/bframe?case=visible"></iframe>
<p id="status">waiting</p>
<script>window.addEventListener("message",function(event){if(event.data&&event.data.type==="aperture-recaptcha-grid-fixture"){document.querySelector("#status").textContent="verified:"+event.data.trusted;}});</script>
</body></html>`)
		case "/recaptcha/api2/anchor":
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA</title><style>html,body{margin:0}</style></head><body><span>protected by reCAPTCHA</span></body></html>`)
		case "/recaptcha/api2/bframe":
			if r.URL.Query().Get("case") == "preload" {
				fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA</title><style>html,body{margin:0;width:983px;height:150px}</style></head><body><button role="button">Verify</button></body></html>`)
				return
			}
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA</title><style>html,body{margin:0;width:400px;height:580px}#verify{position:absolute;left:280px;top:500px;width:90px;height:36px}</style></head><body>
<div id="grid">Select all images with buses</div>
<button id="verify" role="button" aria-label="Verify">Verify</button>
<script>document.getElementById("verify").addEventListener("click",function(event){document.body.innerHTML='<div class="success">Verified</div>';parent.postMessage({type:"aperture-recaptcha-grid-fixture",trusted:event.isTrusted},"*");});</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{site.URL: true}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	id := "recaptcha-duplicate-frames"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch duplicate-frame fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(14 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		observed, evalErr := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
		if evalErr == nil {
			status = testEvalString(observed.Value)
			if status == "verified:true" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if status != "verified:true" {
		latest, _ := runtime.Info(ctx, id)
		t.Fatalf("visible reCAPTCHA frame was not selected: status=%q challenge=%+v", status, latest.Challenge)
	}
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(70 * time.Millisecond)
	}
	if info.Challenge == nil || info.Challenge.Kind != "recaptcha" || info.Challenge.Phase != challengePhaseSolved || info.Challenge.Attempts != 1 {
		t.Fatalf("unexpected duplicate-frame challenge state: %+v", info.Challenge)
	}
}

func TestChallengeSolverReportsDataDomeBlockPageAsUnresolved(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Block fixture</title>
<style>html,body{margin:0;width:1000px;height:800px}#challenge-frame{position:fixed;left:0;top:0;width:1000px;height:800px;border:0}</style></head><body>
<iframe id="challenge-frame" title="Verification" src="/captcha/?initialCid=block&t=fe"></iframe>
<script>window.__logoDrag=0;window.addEventListener("message",function(event){if(event.data&&event.data.type==="aperture-block-fixture-logo-drag"){window.__logoDrag++;}});</script>
</body></html>`)
		case "/captcha/":
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>You have been blocked</title>
<style>html,body{margin:0;width:1000px;height:800px;font:14px system-ui;background:#fff}
.captcha__header__logo-wrapper{position:relative;width:780px;height:138px;margin:45px auto 0}
.captcha__header__logo{position:absolute;left:290px;top:0;width:200px;height:138px;display:block}</style></head>
<body class="dd-response-page--hard-block">
<div class="captcha__header"><div class="captcha__header__container"><div class="captcha__header__logo-wrapper">
<img class="captcha__header__logo" width="200" height="138" alt="Binoculars" src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7">
</div></div></div>
<h1>Sorry, your request has been blocked</h1>
<p>Sorry, your request has been blocked as it may cause potential threats to the server&rsquo;s security.</p>
<script>document.querySelector(".captcha__header__logo").addEventListener("mousedown",function(event){parent.postMessage({type:"aperture-block-fixture-logo-drag",trusted:event.isTrusted},"*");});</script>
</body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{site.URL: true}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	id := "datadome-block-logo"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch block fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseUnresolved {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if info.Challenge == nil || info.Challenge.Kind != "datadome" || info.Challenge.Phase != challengePhaseUnresolved || info.Challenge.Attempts != 0 || !strings.Contains(info.Challenge.Detail, "block notice") {
		t.Fatalf("unexpected DataDome block-page state: %+v", info.Challenge)
	}
	observed, evalErr := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `String(window.__logoDrag||0)`})
	if evalErr != nil || testEvalString(observed.Value) != "0" {
		t.Fatalf("block-page logo received pointer input: value=%v err=%v", observed.Value, evalErr)
	}
}

func TestChallengeSolverUsesBYOKVisionForImageGrid(t *testing.T) {
	requireNativeChrome(t)
	const gridWidth, gridHeight = 1000.0, 800.0
	var llmCalls atomic.Int32
	var llmAuth, llmImage bool
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		llmAuth = r.Header.Get("Authorization") == "Bearer test-key"
		var body struct {
			Messages []struct {
				Content []struct {
					Type     string `json:"type"`
					ImageURL *struct {
						URL string `json:"url"`
					} `json:"image_url"`
				} `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", 400)
			return
		}
		for _, part := range body.Messages[0].Content {
			if part.Type == "image_url" && part.ImageURL != nil && strings.HasPrefix(part.ImageURL.URL, "data:image/jpeg;base64,") {
				llmImage = true
			}
		}
		n := llmCalls.Add(1)
		var action string
		switch n {
		case 1:
			// Correct tile center in the cropped frame region: global (500, 430).
			action = `{"action":"click","x":500,"y":686,"reason":"click matching tile"}`
		case 2:
			// Verify control center in the cropped frame region: global (500, 505).
			action = `{"action":"click","x":500,"y":886,"reason":"verify selected tile"}`
		default:
			action = `{"action":"give_up","reason":"unexpected extra step"}`
		}
		response, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": action}}}})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(response)
	}))
	defer llm.Close()
	_ = gridWidth
	_ = gridHeight
	keyPath := filepath.Join(t.TempDir(), "byok.key")
	if err := os.WriteFile(keyPath, []byte("test-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_CHALLENGE_LLM_API_KEY", "")
	t.Setenv("APERTURE_CHALLENGE_LLM_KEY_FILE", keyPath)
	t.Setenv("APERTURE_CHALLENGE_LLM_URL", llm.URL)
	t.Setenv("APERTURE_CHALLENGE_LLM_MODEL", "fixture-vision")
	t.Setenv("APERTURE_CHALLENGE_LLM_STEPS", "5")
	t.Setenv("APERTURE_CHALLENGE_LLM_RUNS", "1")
	t.Setenv("APERTURE_CHALLENGE_LLM_SETTLE_MS", "250")
	t.Setenv("APERTURE_CHALLENGE_LLM_TIMEOUT_SECONDS", "10")

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Image verification fixture</title>
<style>html,body{margin:0;width:1000px;height:800px}#frame{position:absolute;left:330px;top:180px;width:340px;height:360px;border:0}</style></head>
<body><iframe id="frame" title="reCAPTCHA" src="/recaptcha/api2/anchor?k=fixture"></iframe><textarea id="token" name="g-recaptcha-response"></textarea><p id="status">waiting</p>
<script>window.addEventListener("message",function(event){if(event.data&&event.data.type==="aperture-vision-fixture"){document.querySelector("#status").textContent="verified:"+event.data.trusted;document.querySelector("#token").value="fixture-token";}});</script></body></html>`)
		case "/recaptcha/api2/anchor":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA</title><style>
html,body{margin:0;width:340px;height:360px;font:14px system-ui}#check{position:absolute;left:20px;top:20px;width:300px;height:60px;cursor:pointer;border:1px solid #555}
#grid{position:absolute;left:20px;top:100px;width:300px;height:198px;display:none;grid-template-columns:repeat(3,96px);gap:6px}
.tile{width:96px;height:96px;background:#bbb;cursor:pointer}.tile.selected{outline:4px solid #00aa55}
#verify{position:absolute;left:120px;top:310px;width:100px;height:30px;display:none;cursor:pointer;border:1px solid #555;text-align:center;line-height:30px}
#verify.success{background:#8f8}</style></head>
<body><div id="check" role="checkbox" aria-checked="false" aria-label="I'm not a robot">I'm not a robot</div>
<div id="grid"><div class="tile" data-index="0"></div><div class="tile" data-index="1"></div><div class="tile" data-index="2"></div><div class="tile" data-index="3"></div><div class="tile" data-index="4"></div><div class="tile" data-index="5"></div></div>
<div id="verify">Verify</div>
<script>
let selected=false;
document.querySelector("#check").addEventListener("click",function(event){if(!event.isTrusted)return;this.setAttribute("aria-checked","true");this.style.display="none";document.querySelector("#grid").style.display="grid";document.querySelector("#verify").style.display="block";});
for(const tile of document.querySelectorAll(".tile")){tile.addEventListener("click",function(event){if(!event.isTrusted)return;if(this.dataset.index==="4"){selected=true;this.classList.add("selected");}});}
document.querySelector("#verify").addEventListener("click",function(event){if(!event.isTrusted||!selected)return;this.classList.add("success");parent.postMessage({type:"aperture-vision-fixture",trusted:true},"*");});
</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{site.URL: true}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	id := "byok-vision-grid"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 800}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch BYOK fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(18 * time.Second)
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	status, _ := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
	if info.Challenge == nil || info.Challenge.Phase != challengePhaseSolved || testEvalString(status.Value) != "verified:true" {
		t.Fatalf("BYOK vision did not solve image grid: challenge=%+v status=%v", info.Challenge, status.Value)
	}
	if info.Challenge.Provider != challengeLLMProvider || info.Challenge.Model != "fixture-vision" || info.Challenge.Attempts != 3 {
		t.Fatalf("unexpected BYOK state: %+v", *info.Challenge)
	}
	if !strings.Contains(info.Challenge.Detail, "BYOK LLM") || strings.Contains(info.Challenge.Detail, "test-key") {
		t.Fatalf("BYOK detail lacked attribution or leaked key: %q", info.Challenge.Detail)
	}
	if info.RuntimeEnabled {
		t.Fatal("BYOK vision enabled Runtime")
	}
	if llmCalls.Load() != 2 || !llmAuth || !llmImage {
		t.Fatalf("LLM calls/auth/image mismatch: calls=%d auth=%v image=%v", llmCalls.Load(), llmAuth, llmImage)
	}
}

func TestChallengeSolverReportsPassiveAWSWAFChallengeFromScriptMetadata(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Please wait</title>
<script type="application/json" id="waf-marker" src="https://fixture.edge.sdk.awswaf.com/abc123/challenge.js"></script></head>
<body><h1>Verifying connection</h1><script>setTimeout(function(){var marker=document.querySelector("#waf-marker");if(marker)marker.remove();history.replaceState(null,"","/destination");document.title="Destination ready";document.body.innerHTML="<h1>Protected destination</h1>";},2200);</script></body></html>`)
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	id := "aws-passive"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 760}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch AWS WAF passive fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(10 * time.Second)
	sawDetected := false
	for time.Now().Before(deadline) {
		info, err = runtime.Info(ctx, id)
		if err == nil && info.Challenge != nil {
			if info.Challenge.Kind == "awswaf" && info.Challenge.Phase == challengePhaseDetected {
				sawDetected = true
			}
			if info.Challenge.Phase == challengePhaseSolved {
				break
			}
		}
		time.Sleep(45 * time.Millisecond)
	}
	if !sawDetected || err != nil || info.Challenge == nil || info.Challenge.Phase != challengePhaseSolved {
		t.Fatalf("AWS WAF passive challenge was not detected then cleared: sawDetected=%v info=%+v err=%v", sawDetected, info.Challenge, err)
	}
	if info.Challenge.Kind != "awswaf" || info.Challenge.Label != "AWS WAF" || info.Challenge.Attempts != 0 || info.RuntimeEnabled {
		t.Fatalf("unexpected AWS WAF state: challenge=%+v runtimeEnabled=%v", *info.Challenge, info.RuntimeEnabled)
	}
}

func TestChallengeSolverScrollsOffscreenVerificationIntoView(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Offscreen verification fixture</title>
<style>html,body{margin:0}#spacer{height:1400px}</style></head><body><div id="spacer"></div>
<iframe id="frame" title="reCAPTCHA" src="/recaptcha/api2/anchor?k=offscreen" style="display:block;width:304px;height:78px;border:0"></iframe><p id="status">waiting</p>
<script>window.addEventListener("message",function(event){if(event.data&&event.data.type==="aperture-offscreen-fixture"){document.querySelector("#status").textContent="verified:"+event.data.trusted;}});</script></body></html>`)
		case "/recaptcha/api2/anchor":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA</title><style>html,body{margin:0} #check{margin:4px;width:290px;height:70px;cursor:pointer}</style></head>
<body><div id="check" role="checkbox" aria-label="I'm not a robot">I'm not a robot</div>
<script>document.getElementById("check").addEventListener("click",function(event){if(!event.isTrusted)return;this.setAttribute("aria-checked","true");this.className="success";parent.postMessage({type:"aperture-offscreen-fixture",trusted:true},"*");});</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{site.URL: true}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	id := "offscreen-checkbox"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 700}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch offscreen fixture: %v", err)
	}
	t.Cleanup(func() { _, _ = runtime.Stop(context.Background(), id) })
	deadline := time.Now().Add(12 * time.Second)
	var status string
	for time.Now().Before(deadline) {
		observed, evalErr := runtime.Evaluate(ctx, id, domain.EvaluateInput{Expression: `document.querySelector("#status").textContent`})
		if evalErr == nil {
			status = testEvalString(observed.Value)
			if status == "verified:true" {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if status != "verified:true" {
		screenshot, _ := runtime.Info(ctx, id)
		t.Fatalf("offscreen verification control was not scrolled and clicked: status=%q challenge=%+v", status, screenshot.Challenge)
	}
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(70 * time.Millisecond)
	}
	if info.Challenge == nil || info.Challenge.Phase != challengePhaseSolved || info.Challenge.Attempts != 1 || info.RuntimeEnabled {
		t.Fatalf("unexpected offscreen state: %+v runtimeEnabled=%v", info.Challenge, info.RuntimeEnabled)
	}
}

func TestChallengeSolverHoldsVerificationControlWithTrustedPointer(t *testing.T) {
	requireNativeChrome(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>Press and hold fixture</title><style>iframe{display:block;margin:80px auto;width:360px;height:180px;border:0}</style></head><body><iframe title="reCAPTCHA" src="/recaptcha/api2/anchor?k=hold"></iframe><p id="status">waiting</p><script>addEventListener("message",e=>{if(e.data&&e.data.type==="hold-fixture")document.querySelector("#status").textContent="verified:"+e.data.trusted;});</script></body></html>`)
		case "/recaptcha/api2/anchor":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><meta charset="utf-8"><title>reCAPTCHA</title><style>html,body{margin:0;background:#fff}button{display:block;width:300px;height:100px;margin:30px;cursor:pointer;font-size:20px}button.success{background:#8f8}</style></head><body>
<button id="hold" aria-label="Press & Hold">Press & Hold</button>
<script>let down=0;const b=document.querySelector("#hold");b.addEventListener("pointerdown",e=>{if(e.isTrusted)down=Date.now();});b.addEventListener("pointerup",e=>{if(e.isTrusted&&down&&Date.now()-down>=1500){b.classList.add("success");parent.postMessage({type:"hold-fixture",trusted:true},"*");}});</script></body></html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)
	runtime := testRuntime(t, root)
	runtime.challengeTestOrigins = map[string]bool{site.URL: true}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	id := "trusted-hold"
	profile := domain.Profile{ID: id, Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1000, Height: 760}, Interaction: "instant", StartURL: site.URL}
	info, err := runtime.Launch(ctx, sessionLaunch(root, id, profile))
	if err != nil {
		t.Fatalf("launch hold fixture: %v", err)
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
		time.Sleep(150 * time.Millisecond)
	}
	if status != "verified:true" {
		latest, _ := runtime.Info(ctx, id)
		t.Fatalf("trusted hold did not complete: status=%q challenge=%+v", status, latest.Challenge)
	}
	for time.Now().Before(deadline) {
		info, _ = runtime.Info(ctx, id)
		if info.Challenge != nil && info.Challenge.Phase == challengePhaseSolved {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if info.Challenge == nil || info.Challenge.Phase != challengePhaseSolved || info.Challenge.Attempts != 1 || info.RuntimeEnabled {
		t.Fatalf("unexpected hold state: %+v runtimeEnabled=%v", info.Challenge, info.RuntimeEnabled)
	}
}

func TestChallengeSolverReportsLateSuccessAfterGivingUp(t *testing.T) {
	r, id, _, ctx := wave11Session(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<!doctype html><title>Results</title><textarea name="g-recaptcha-response"></textarea>`))
	}))
	s := r.sessions[id]
	s.solver.stop()
	page, err := s.current("")
	if err != nil {
		t.Fatal(err)
	}
	profile, ok := profileByKind("recaptcha")
	if !ok {
		t.Fatal("reCAPTCHA profile is missing")
	}
	s.solver.markUnresolved(profile, "", "", "verification did not complete")
	s.solver.handleNoFrame(ctx, page)
	if got := s.solver.snapshot(); got.Phase != challengePhaseUnresolved {
		t.Fatalf("an empty response became %q", got.Phase)
	}
	if _, err := page.page.Context(ctx).Eval(`() => { document.querySelector("textarea").value = "accepted" }`); err != nil {
		t.Fatal(err)
	}
	s.solver.handleNoFrame(ctx, page)
	if got := s.solver.snapshot(); got.Phase != challengePhaseSolved {
		t.Fatalf("an accepted response stayed %q", got.Phase)
	}
}
