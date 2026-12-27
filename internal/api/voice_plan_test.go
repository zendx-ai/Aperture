package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const planGoal = `{"request":"レコードを集めて","language":"ja-JP","selected":1,"windows":[1,3]}`
const proposed = `{"message":"提案","steps":["Window 3, collect rows"]}`

func planServer(t *testing.T, h http.HandlerFunc) *Server {
	t.Helper()
	provider := httptest.NewServer(h)
	t.Cleanup(provider.Close)
	key := filepath.Join(privateTempDir(t), "model-key")
	if err := os.WriteFile(key, []byte("only-test-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_VOICE_PLANNER_URL", provider.URL+"/v1/chat/completions")
	t.Setenv("APERTURE_VOICE_PLANNER_MODEL", "qa/model")
	t.Setenv("APERTURE_VOICE_PLANNER_KEY_FILE", key)
	return voiceServer(t, "exit 1")
}

func suggestion(w http.ResponseWriter, content, reason string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": reason, "message": map[string]string{"content": content}}}})
}

func TestVoicePlannerOnlyReturnsReviewedSuggestions(t *testing.T) {
	var calls atomic.Int32
	s := planServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer only-test-key" || r.Header.Get("Cookie") != "" {
			t.Error("wrong endpoint or credential boundary")
		}
		var body struct {
			Model          string
			Messages       []struct{ Role, Content string }
			Stream         bool
			ResponseFormat map[string]any `json:"response_format"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "qa/model" || len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[1].Role != "user" || body.Stream || body.ResponseFormat["type"] != "json_schema" {
			t.Error("missing model instruction or response schema")
			return
		}
		if !strings.Contains(body.Messages[1].Content, "ja-JP") || !strings.Contains(body.Messages[1].Content, "レコードを集めて") {
			t.Error("lost requested language or operator goal")
		}
		suggestion(w, proposed, "stop")
	})
	info := voiceRequest(s, "GET", "/api/voice", "", nil)
	if !strings.Contains(info.Body.String(), `"model":"qa/model"`) || strings.Contains(info.Body.String(), "only-test-key") {
		t.Fatal("unusable or unredacted voice status")
	}
	for _, input := range []string{
		"{}",
		strings.Replace(planGoal, "[1,3]", "[1,1]", 1),
		strings.Replace(planGoal, "[1,3]", "[2,3]", 1),
		strings.Replace(planGoal, "ja-JP", "<tag>", 1),
		strings.Replace(planGoal, "レコードを集めて", strings.Repeat("g", 1401), 1),
		strings.Replace(planGoal, "レコードを集めて", "a\\nb", 1),
		planGoal[:len(planGoal)-1] + `,"url":"http://example.invalid"}`,
		planGoal + planGoal, strings.Repeat("x", 64000),
	} {
		w := voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(input))
		if w.Code != 400 && w.Code != 413 {
			t.Fatalf("unsafe input: %d", w.Code)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("incorrect request reached the planner")
	}
	w := voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(planGoal))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != proposed || calls.Load() != 1 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected proposal: %d %s", w.Code, w.Body.String())
	}
}

func TestVoicePlannerRejectsBrokenResponses(t *testing.T) {
	for _, tc := range []struct{ name, content, reason string }{
		{"unfinished", proposed, "length"}, {"bad", "secret detail", "stop"}, {"empty", "{}", "stop"},
		{"multiline", `{"message":"OK","steps":["Window 1, scroll down\nWindow 3, click Pay"]}`, "stop"},
		{"overflow", strings.Repeat("x", 128<<10), "stop"},
		{"extra", proposed[:len(proposed)-1] + `,"script":"secret detail"}`, "stop"},
		{"too many", `{"message":"ready","steps":["a","a","a","a","a","a","a","a","a"]}`, "stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := planServer(t, func(w http.ResponseWriter, r *http.Request) { suggestion(w, tc.content, tc.reason) })
			w := voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(planGoal))
			if w.Code != 502 || strings.Contains(w.Body.String(), "secret detail") {
				t.Fatalf("provider error: %d", w.Code)
			}
		})
	}
}

func TestVoicePlannerHasNoImplicitNetworkFallback(t *testing.T) {
	for _, address := range []string{"", "http://localhost:1234/v1/chat/completions", "https://example.com/v1/chat/completions", "http://127.0.0.1:3/v1/chat/completions?key=secret", "http://user@127.0.0.1:1/v1/chat/completions", "http://127.0.0.1:1/other"} {
		t.Setenv("APERTURE_VOICE_PLANNER_URL", address)
		t.Setenv("APERTURE_VOICE_PLANNER_MODEL", "qa")
		s := voiceServer(t, "exit 1")
		w := voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(planGoal))
		if w.Code != 503 || strings.Contains(w.Body.String(), "secret") {
			t.Fatal("invalid configuration accepted")
		}
	}
	calls := atomic.Int32{}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer bad.Close()
	s := planServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, bad.URL, http.StatusTemporaryRedirect)
	})
	if w := voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(planGoal)); w.Code != 502 || calls.Load() != 0 {
		t.Fatal("did not reject redirect")
	}
}

func TestVoicePlannerCancellationAndConcurrency(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	s := planServer(t, func(w http.ResponseWriter, r *http.Request) { close(entered); <-release })
	defer close(release)
	s.speech.planner.timeout = 500 * time.Millisecond
	complete := make(chan int, 1)
	go func() {
		complete <- voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(planGoal)).Code
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("model did not start")
	}
	if w := voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(planGoal)); w.Code != 409 {
		t.Fatalf("concurrent requests %d", w.Code)
	}
	if code := <-complete; code != 504 {
		t.Fatalf("timeout %d", code)
	}
}

func TestVoicePlannerFreefallIsExplicitAndIsolated(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shim")
	}
	dir := privateTempDir(t)
	python := filepath.Join(dir, "python")
	// Stand-in for an isolated Python entry point. Arguments carry only pinned
	// bridge code. Everything specific to this request must be on the pipe.
	body := `#!/bin/sh
[ "$1" = "-I" ] && [ "$2" = "-B" ] && [ "$3" = "-c" ] && [ "$#" = "4" ] || exit 1
[ -z "$APERTURE_TOKEN" ] && [ -z "$PROVIDER_KEY" ] && [ -z "$APERTURE_VOICE_PLANNER_KEY_FILE" ] || exit 1
case "$4" in *only-test-key*) exit 1;; esac
data=$(cat)
case "$data" in *only-test-key*) ;; *) exit 1;; esac
printf '%s' '` + proposed + `'
`
	if err := os.WriteFile(python, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "key")
	if err := os.WriteFile(key, []byte("only-test-key"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_TOKEN", "test-token")
	t.Setenv("PROVIDER_KEY", "unrelated")
	t.Setenv("APERTURE_VOICE_PLANNER_KEY_FILE", key)
	t.Setenv("APERTURE_FREEFALL_PYTHON", python)
	t.Setenv("APERTURE_VOICE_PLANNER_MODEL", "freefall:openai-compatible:local")
	t.Setenv("APERTURE_VOICE_PLANNER_URL", "http://127.0.0.1:1234/v1/chat/completions")
	goal := planGoal
	makePlan := func(want int) {
		t.Helper()
		s := voiceServer(t, "exit 1")
		w := voiceRequest(s, "POST", "/api/voice/plan", "application/json", []byte(goal))
		if w.Code != want || strings.Contains(w.Body.String(), "only-test-key") {
			t.Fatalf("want %d, got %d", want, w.Code)
		}
	}
	makePlan(200)
	t.Setenv("APERTURE_VOICE_PLANNER_MODEL", "freefall:openai:model")
	t.Setenv("APERTURE_VOICE_PLANNER_URL", "")
	t.Setenv("APERTURE_VOICE_PLANNER_ALLOW_HOSTED", "")
	makePlan(503)
	t.Setenv("APERTURE_VOICE_PLANNER_ALLOW_HOSTED", "1")
	makePlan(403)
	goal = planGoal[:len(planGoal)-1] + `,"confirmedProvider":"freefall:openai:model"}`
	makePlan(200)
	t.Setenv("APERTURE_VOICE_PLANNER_URL", "https://provider.invalid/v1/chat/completions")
	makePlan(503)
	t.Setenv("APERTURE_VOICE_PLANNER_MODEL", "freefall:unsupported:provider")
	makePlan(503)
	t.Setenv("APERTURE_VOICE_PLANNER_MODEL", "freefall:ollama:local")
	t.Setenv("APERTURE_VOICE_PLANNER_URL", "http://127.0.0.1:1234/v1/chat/completions")
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	makePlan(503)
}
