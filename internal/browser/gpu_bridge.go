package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"aperture/internal/domain"
)

func gpuBridgeHealthURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid bridge url")
	}
	switch strings.ToLower(u.Scheme) {
	case "wss":
		u.Scheme = "https"
	case "ws":
		u.Scheme = "http"
	default:
		return "", fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	u.Path = "/health"
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// ProbeGPUBridgeHealth checks HTTP(S) /health on the configured GPU bridge host.
func ProbeGPUBridgeHealth(ctx context.Context, bridgeURL, token string) error {
	healthURL, err := gpuBridgeHealthURL(bridgeURL)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, healthURL, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GPU bridge health check returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// BuildGPUBridgeSwitches validates, health-probes, and emits the opt-in
// canvas-bridge Chromium flags for persona.gpu == "bridge". Default fallback is
// "block" so unreachable bridges fail closed rather than leaking host pixels.
func BuildGPUBridgeSwitches(ctx context.Context, in domain.RuntimeLaunch) ([]string, error) {
	if in.Profile.Persona == nil || in.Profile.Persona.GPU != domain.GPUBridge {
		return nil, nil
	}
	bridgeURL, mode, fallback, err := domain.NormalizeAndValidateGPUBridge(in.GPUBridgeURL, in.GPUBridgeMode, in.GPUBridgeFallback)
	if err != nil {
		return nil, err
	}
	if mode != "off" {
		if err := ProbeGPUBridgeHealth(ctx, bridgeURL, in.GPUBridgeToken); err != nil && fallback == "block" {
			return nil, failure("GPU_BRIDGE_UNAVAILABLE", "Self-hosted GPU bridge is unreachable and fallback=block refuses host pixel fallback.")
		}
	}
	args := []string{
		"--canvas-bridge-url=" + bridgeURL,
		"--canvas-bridge-mode=" + mode,
		"--canvas-bridge-fallback=" + fallback,
	}
	if len(in.GPUBridgeAllow) > 0 {
		args = append(args, "--canvas-bridge-allow="+strings.Join(in.GPUBridgeAllow, ","))
	}
	if len(in.GPUBridgeDeny) > 0 {
		args = append(args, "--canvas-bridge-deny="+strings.Join(in.GPUBridgeDeny, ","))
	}
	return args, nil
}
