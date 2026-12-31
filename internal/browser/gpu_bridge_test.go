package browser

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestGPUBridgeValidationHealthAndFallback(t *testing.T) {
	if err := domain.ValidateGPUBridgeURL("ws://gpu.example.com/ws"); err == nil {
		t.Fatal("public ws:// URL must be rejected")
	}
	if err := domain.ValidateGPUBridgeURL("wss://user:pass@gpu.example.com/ws"); err == nil {
		t.Fatal("URL with embedded credentials must be rejected")
	}
	if err := domain.ValidateGPUBridgeURL("wss://gpu.example.com/ws"); err != nil {
		t.Fatalf("valid wss:// URL rejected: %v", err)
	}
	if err := domain.ValidateGPUBridgeURL("ws://127.0.0.1:9000/ws"); err != nil {
		t.Fatalf("loopback ws:// URL rejected: %v", err)
	}

	var sawAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			http.NotFound(w, r)
			return
		}
		sawAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/bridge"

	in := domain.RuntimeLaunch{
		Profile: domain.Profile{
			Persona: &domain.PersonaPolicy{Class: domain.PersonaCrossOS, Noise: domain.NoiseOff, GPU: domain.GPUBridge},
		},
		GPUBridgeURL:   wsURL,
		GPUBridgeToken: "super-secret-token",
	}
	args, err := BuildGPUBridgeSwitches(context.Background(), in)
	if err != nil {
		t.Fatalf("BuildGPUBridgeSwitches failed: %v", err)
	}
	if sawAuth != "Bearer super-secret-token" {
		t.Fatalf("expected bearer auth header on /health, got %q", sawAuth)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--canvas-bridge-fallback=block") {
		t.Fatalf("expected default fallback=block, got %s", joined)
	}
	if strings.Contains(joined, "super-secret-token") {
		t.Fatalf("bridge bearer token must NEVER appear in Chromium CLI args: %s", joined)
	}

	// Unreachable bridge with fallback=block fails closed.
	srv.Close()
	if _, err := BuildGPUBridgeSwitches(context.Background(), in); err == nil {
		t.Fatal("unreachable bridge with fallback=block must fail closed")
	}
	// Explicit fallback=local permits launch even when health fails.
	in.GPUBridgeFallback = "local"
	if _, err := BuildGPUBridgeSwitches(context.Background(), in); err != nil {
		t.Fatalf("explicit fallback=local should allow launch: %v", err)
	}
}
