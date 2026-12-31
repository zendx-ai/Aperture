package persona

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"aperture/internal/domain"
)

// ChromiumLaunchSpec holds deterministic command-line switches and the digest
// passed to persona-chromium. It contains no proxy credentials.
type ChromiumLaunchSpec struct {
	Args          []string `json:"args"`
	LaunchDigest  string   `json:"launchDigest"`
	WebRTCMode    string   `json:"webrtcMode"` // "verified-exit" | "disable-non-proxied-udp"
	PersonaDigest string   `json:"personaDigest,omitempty"`
}

// CompileChromium converts an approved PersonaDocument and PersonaPolicy into
// Clearcote-compatible --fingerprint* switches plus Aperture's noise-scope flag.
// verifiedExitIP must be non-empty only when the proxy exit IP is verified and static.
func CompileChromium(doc *PersonaDocument, policy domain.PersonaPolicy, profile domain.Profile, verifiedExitIP string) (ChromiumLaunchSpec, error) {
	if !policy.Noise.Valid() {
		return ChromiumLaunchSpec{}, fmt.Errorf("invalid noise scope %q", policy.Noise)
	}
	if !policy.GPU.Valid() {
		return ChromiumLaunchSpec{}, fmt.Errorf("invalid GPU policy %q", policy.GPU)
	}
	args := []string{
		fmt.Sprintf("--fingerprint=%d", profile.Seed),
		"--fingerprint-noise-scope=" + string(policy.Noise),
	}
	if doc != nil {
		args = append(args, "--fingerprint-platform="+doc.Platform)
		if doc.Screen.MaxTouchPoints > 0 {
			args = append(args, fmt.Sprintf("--fingerprint-max-touch-points=%d", doc.Screen.MaxTouchPoints))
		}
		if doc.Hardware.Concurrency > 0 {
			args = append(args, fmt.Sprintf("--fingerprint-hardware-concurrency=%d", doc.Hardware.Concurrency))
		}
	}
	if policy.Noise == domain.NoiseOff {
		args = append(args, "--disable-fingerprint-noise")
	} else if len(policy.NoiseSurfaces) > 0 && !slices.Contains(policy.NoiseSurfaces, "canvas2d") {
		args = append(args, "--disable-canvas-noise")
	}
	if policy.GPU == domain.GPUHost {
		args = append(args, "--disable-gpu-fingerprint")
	}
	webrtcMode := "disable-non-proxied-udp"
	if ip := strings.TrimSpace(verifiedExitIP); ip != "" {
		args = append(args, "--webrtc-ip="+ip)
		webrtcMode = "verified-exit"
	} else {
		args = append(args, "--force-webrtc-ip-handling-policy=disable_non_proxied_udp")
	}
	if profile.Timezone != "" {
		args = append(args, "--timezone="+profile.Timezone)
	}
	if profile.Geolocation != nil && profile.Geolocation.Mode == "manual" && profile.Geolocation.Latitude != nil && profile.Geolocation.Longitude != nil {
		acc := 100.0
		if profile.Geolocation.Accuracy != nil && *profile.Geolocation.Accuracy > 0 {
			acc = *profile.Geolocation.Accuracy
		}
		args = append(args, fmt.Sprintf("--fingerprint-location=%.6f,%.6f,%.1f", *profile.Geolocation.Latitude, *profile.Geolocation.Longitude, acc))
	}
	personaDigest := ""
	if doc != nil {
		encoded, err := encodeProfilePayload(*doc)
		if err != nil {
			return ChromiumLaunchSpec{}, err
		}
		args = append(args, "--fingerprint-profile="+encoded)
		personaDigest = doc.Digest
		if personaDigest == "" {
			if d, err := doc.CanonicalDigest(); err == nil {
				personaDigest = d
			}
		}
	}
	raw, err := json.Marshal(struct {
		Args          []string `json:"args"`
		WebRTCMode    string   `json:"webrtcMode"`
		PersonaDigest string   `json:"personaDigest"`
	}{Args: args, WebRTCMode: webrtcMode, PersonaDigest: personaDigest})
	if err != nil {
		return ChromiumLaunchSpec{}, err
	}
	sum := sha256.Sum256(raw)
	return ChromiumLaunchSpec{
		Args:          args,
		LaunchDigest:  hex.EncodeToString(sum[:]),
		WebRTCMode:    webrtcMode,
		PersonaDigest: personaDigest,
	}, nil
}

func encodeProfilePayload(doc PersonaDocument) (string, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return "", err
	}
	if _, err := gz.Write(raw); err != nil {
		_ = gz.Close()
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
