package domain

import (
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// GPUBridgeConfig is the public-safe configuration for the opt-in self-hosted
// GPU Canvas/WebGL render bridge. The bearer token is stored encrypted and
// never serialized in public workspace state.
type GPUBridgeConfig struct {
	URL            string   `json:"url"`
	Mode           string   `json:"mode,omitempty"` // "all" | "allow" | "deny" | "off"
	AllowList      []string `json:"allowList,omitempty"`
	DenyList       []string `json:"denyList,omitempty"`
	Fallback       string   `json:"fallback,omitempty"` // "block" (default) | "local"
	HasToken       bool     `json:"hasToken,omitempty"`
	ClientCertPath string   `json:"clientCertPath,omitempty"`
	ClientKeyPath  string   `json:"clientKeyPath,omitempty"`
	CAPath         string   `json:"caPath,omitempty"`
}

// GPUBridgeInput accepts settings.update payloads including an optional bearer token.
type GPUBridgeInput struct {
	URL            string   `json:"url"`
	Mode           string   `json:"mode,omitempty"`
	AllowList      []string `json:"allowList,omitempty"`
	DenyList       []string `json:"denyList,omitempty"`
	Fallback       string   `json:"fallback,omitempty"`
	Token          *string  `json:"token,omitempty"`
	ClientCertPath string   `json:"clientCertPath,omitempty"`
	ClientKeyPath  string   `json:"clientKeyPath,omitempty"`
	CAPath         string   `json:"caPath,omitempty"`
}

func isPrivateOrLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		return addr.IsLoopback() || addr.IsPrivate()
	}
	if ips, err := net.LookupHost(host); err == nil && len(ips) > 0 {
		for _, ip := range ips {
			if addr, err := netip.ParseAddr(ip); err != nil || (!addr.IsLoopback() && !addr.IsPrivate()) {
				return false
			}
		}
		return true
	}
	return false
}

// NormalizeAndValidateGPUBridge validates the bridge URL, mode, and fallback,
// returning canonical trimmed values with defaults (mode="all", fallback="block").
func NormalizeAndValidateGPUBridge(urlRaw, mode, fallback string) (string, string, string, error) {
	cleanURL := strings.TrimSpace(urlRaw)
	if err := ValidateGPUBridgeURL(cleanURL); err != nil {
		return "", "", "", err
	}
	cleanFallback := strings.TrimSpace(fallback)
	if cleanFallback == "" {
		cleanFallback = "block"
	}
	if cleanFallback != "block" && cleanFallback != "local" {
		return "", "", "", &CodedError{Code: "gpu_bridge_invalid", Message: "GPU bridge fallback must be block or local.", Status: 400}
	}
	cleanMode := strings.TrimSpace(mode)
	if cleanMode == "" {
		cleanMode = "all"
	}
	if cleanMode != "all" && cleanMode != "allow" && cleanMode != "deny" && cleanMode != "off" {
		return "", "", "", &CodedError{Code: "gpu_bridge_invalid", Message: "GPU bridge mode must be all, allow, deny, or off.", Status: 400}
	}
	return cleanURL, cleanMode, cleanFallback, nil
}

// ValidateGPUBridgeURL requires wss:// for non-loopback/non-RFC1918 hosts,
// permits ws:// only for local/private hosts, and rejects embedded credentials.
func ValidateGPUBridgeURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return &CodedError{Code: "gpu_bridge_unconfigured", Message: "Configure a GPU bridge URL before enabling persona.gpu=bridge.", Status: 400}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return &CodedError{Code: "gpu_bridge_invalid", Message: "GPU bridge URL is invalid.", Status: 400}
	}
	if u.User != nil {
		return &CodedError{Code: "gpu_bridge_invalid", Message: "Do not embed credentials in the GPU bridge URL; use the bearer token field.", Status: 400}
	}
	switch strings.ToLower(u.Scheme) {
	case "wss":
		return nil
	case "ws":
		if !isPrivateOrLoopbackHost(u.Hostname()) {
			return &CodedError{Code: "gpu_bridge_insecure", Message: "Remote GPU bridge URLs must use wss://.", Status: 400}
		}
		return nil
	default:
		return &CodedError{Code: "gpu_bridge_invalid", Message: "GPU bridge URL must use wss:// (or ws:// for loopback/private hosts).", Status: 400}
	}
}
