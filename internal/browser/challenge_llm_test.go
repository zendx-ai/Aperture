package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestChallengeLLMConfigReadsPrivateKeyFileAndParsesAction(t *testing.T) {
	root := t.TempDir()
	keyPath := filepath.Join(root, "llm-key")
	if err := os.WriteFile(keyPath, []byte("fixture-secret-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var gotAuth, gotImage bool
	var requestBody map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization") == "Bearer fixture-secret-key"
		var body struct {
			Model           string `json:"model"`
			ReasoningEffort string `json:"reasoning_effort"`
			Messages        []struct {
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
				gotImage = true
			}
		}
		requestBody = map[string]any{"model": body.Model, "effort": body.ReasoningEffort}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"click\",\"x\":750,\"y\":500,\"reason\":\"blue tile\"}"}}]}`))
	}))
	defer server.Close()
	t.Setenv("APERTURE_CHALLENGE_LLM_API_KEY", "")
	t.Setenv("APERTURE_CHALLENGE_LLM_KEY_FILE", keyPath)
	t.Setenv("APERTURE_CHALLENGE_LLM_URL", server.URL)
	t.Setenv("APERTURE_CHALLENGE_LLM_MODEL", "fixture-vision")
	t.Setenv("APERTURE_CHALLENGE_LLM_REASONING_EFFORT", "low")
	t.Setenv("APERTURE_CHALLENGE_LLM_STEPS", "4")
	t.Setenv("APERTURE_CHALLENGE_LLM_RUNS", "1")
	client := newChallengeLLMFromEnv()
	if client == nil || client.apiKey != "fixture-secret-key" || client.model != "fixture-vision" || client.maxSteps != 4 || client.maxRuns != 1 {
		t.Fatalf("unexpected LLM config: %+v", client)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	action, err := client.nextAction(ctx, "solve the image", []byte{0xff, 0xd8, 0xff, 0xd9})
	if err != nil {
		t.Fatalf("nextAction: %v", err)
	}
	if !gotAuth || !gotImage || requestBody["model"] != "fixture-vision" || requestBody["effort"] != "low" {
		t.Fatalf("LLM request was incomplete: auth=%v image=%v body=%v", gotAuth, gotImage, requestBody)
	}
	if action.Action != "click" || action.X != 750 || action.Y != 500 || action.Reason != "blue tile" {
		t.Fatalf("unexpected parsed action: %+v", action)
	}
}

func TestChallengeLLMErrorRedactsKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "provider rejected key super-secret-token", http.StatusUnauthorized)
	}))
	defer server.Close()
	client := &challengeLLM{endpoint: server.URL, model: "fixture", apiKey: "super-secret-token", client: &http.Client{Timeout: 3 * time.Second}}
	_, err := client.nextAction(context.Background(), "prompt", []byte{0xff, 0xd8, 0xff, 0xd9})
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("expected HTTP error, got %v", err)
	}
	if strings.Contains(err.Error(), "super-secret-token") {
		t.Fatalf("LLM error leaked the key: %v", err)
	}
}

func TestChallengeLLMConfigReadsWorkspaceDefaultKeyFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "challenge-llm.key"), []byte("workspace-secret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_CHALLENGE_LLM_API_KEY", "")
	t.Setenv("APERTURE_CHALLENGE_LLM_KEY_FILE", "")
	t.Setenv("APERTURE_DATA_DIR", root)
	client := newChallengeLLMFromEnv()
	if client == nil || client.apiKey != "workspace-secret" || client.endpoint != challengeLLMDefaultURL || client.model != challengeLLMDefaultModel {
		t.Fatalf("workspace default key was not loaded: %+v", client)
	}
}

func TestPackagedAppDefaultKeyPath(t *testing.T) {
	root := t.TempDir()
	paths := challengeLLMKeyPaths("", "/Applications/Aperture.app/Contents/MacOS/Aperture", "darwin", root)
	if len(paths) != 1 || paths[0] != filepath.Join(root, "Library", "Application Support", "aperture-browser", "workspace", "challenge-llm.key") {
		t.Fatalf("unexpected packaged key paths: %v", paths)
	}
	paths = challengeLLMKeyPaths(root, "/usr/local/bin/aperture", "darwin", root)
	if len(paths) != 1 || paths[0] != filepath.Join(root, "challenge-llm.key") {
		t.Fatalf("unexpected workspace key paths: %v", paths)
	}
}

func TestLLMViewportPointMappingUsesCroppedRegion(t *testing.T) {
	region := challengeLLMViewport{left: 322, top: 172, width: 356, height: 376}
	got := region.point(500, 686)
	if got.x < 499 || got.x > 501 || got.y < 429 || got.y > 431 {
		t.Fatalf("cropped normalized mapping = %+v, want about (500,430)", got)
	}
	clamped := region.point(-100, 2000)
	if clamped.x != 323 || clamped.y != 547 {
		t.Fatalf("clamped cropped point = %+v", clamped)
	}
}
