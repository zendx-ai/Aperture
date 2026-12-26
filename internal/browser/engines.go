package browser

import (
	"aperture/internal/domain"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type bundleVersionCache struct {
	path    string
	size    int64
	modTime time.Time
	version string
}

var plistShortVersionPattern = regexp.MustCompile(`<key>CFBundleShortVersionString</key>\s*<string>([0-9]+(?:\.[0-9]+){1,3})</string>`)

func (r *Runtime) readBundleVersionCached(executable string) string {
	if executable == "" {
		return ""
	}
	// On macOS, <App>.app/Contents/MacOS/<bin> sits next to Contents/Info.plist.
	plistPath := filepath.Join(filepath.Dir(filepath.Dir(executable)), "Info.plist")
	stat, err := os.Stat(plistPath)
	if err != nil || stat.IsDir() || stat.Size() > 1<<20 {
		return ""
	}
	r.nativeDiscoveryMu.Lock()
	cached := r.bundleVersion
	r.nativeDiscoveryMu.Unlock()
	if cached.path == plistPath && cached.size == stat.Size() && cached.modTime.Equal(stat.ModTime()) {
		return cached.version
	}
	data, err := os.ReadFile(plistPath)
	if err != nil {
		return ""
	}
	m := plistShortVersionPattern.FindSubmatch(data)
	version := ""
	if len(m) >= 2 {
		version = strings.TrimSpace(string(m[1]))
	}
	r.nativeDiscoveryMu.Lock()
	r.bundleVersion = bundleVersionCache{path: plistPath, size: stat.Size(), modTime: stat.ModTime(), version: version}
	r.nativeDiscoveryMu.Unlock()
	return version
}

func (r *Runtime) referenceChromeVersion() string {
	return r.chromeVersionFor(r.nativeCandidates("new"))
}

func (r *Runtime) chromeVersionFor(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	installed := r.readBundleVersionCached(paths[0])
	r.mu.Lock()
	product, launchedPath := r.nativeVersion, r.nativeVersionPath
	r.mu.Unlock()
	// Preserve the product reported by the live browser only while it
	// matches the selected executable and its current bundle version.
	_, version, _ := strings.Cut(product, "/")
	if launchedPath == paths[0] && (installed == "" || installed == version) {
		return product
	}
	return installed
}

type nativeDiscovery struct {
	manifestHash [32]byte
	binarySize   int64
	binaryMod    time.Time
	path         string
	checked      bool
}

func (r *Runtime) installedNativePath(force bool) string {
	manifest, err := os.ReadFile(filepath.Join(r.dataDir, "engines", "chrome", "manifest.json"))
	if err != nil {
		return ""
	}
	var v struct {
		Executable string `json:"Executable"`
	}
	if json.Unmarshal(manifest, &v) != nil || v.Executable == "" {
		return ""
	}
	path := filepath.Join(r.dataDir, "engines", "chrome", filepath.Clean(v.Executable))
	stat, err := os.Stat(path)
	if err != nil || stat.IsDir() {
		return ""
	}
	digest := sha256.Sum256(manifest)
	r.nativeDiscoveryMu.Lock()
	cached := r.nativeDiscovery
	if !force && cached.checked && cached.manifestHash == digest && cached.binarySize == stat.Size() && cached.binaryMod.Equal(stat.ModTime()) {
		r.nativeDiscoveryMu.Unlock()
		return cached.path
	}
	r.nativeDiscoveryMu.Unlock()
	verified := nativeBrowserPath(r.dataDir)
	r.nativeDiscoveryMu.Lock()
	r.nativeDiscovery = nativeDiscovery{manifestHash: digest, binarySize: stat.Size(), binaryMod: stat.ModTime(), path: verified, checked: true}
	r.nativeDiscoveryMu.Unlock()
	return verified
}

func (r *Runtime) Engines(ctx context.Context) ([]domain.EngineStatus, error) {
	capture := []string{"screenshots"}
	if recordingAvailable() {
		capture = append(capture, "recording")
	}
	status := make([]domain.EngineStatus, 0, len(engineSpecs))
	paths := r.nativeCandidates("new")
	refVersion := r.chromeVersionFor(paths)
	for _, kind := range []domain.EngineKind{"chromium", "fingerprint", "native-fingerprint"} {
		spec := engineSpecs[kind]
		card := domain.EngineStatus{DisplayModes: kind.DisplayModes(), ID: kind, Name: spec.name, Description: spec.description, EngineFamily: spec.family, Qualification: spec.qualification, KeychainMode: spec.keychain, Capabilities: append(append([]string{}, spec.capabilities...), capture...)}
		switch kind {
		case "chromium":
			card.Available = len(paths) > 0
			if card.Available {
				policy := nativeProfilePolicy{Family: engineFamily(paths[0]), KeychainMode: "system"}
				card.EngineFamily, card.Qualification, card.KeychainMode = policy.Family, policy.qualification(), policy.KeychainMode
			} else {
				card.Reason = "Install regular Google Chrome for new profiles, or set APERTURE_CHROMIUM_PATH. Chrome for Testing requires explicit testing recovery."
			}
			version := refVersion
			if version != "" {
				card.Version = &version
			}
		case "fingerprint":
			worker := r.workerAvailability(ctx)
			card.Available, card.Reason = worker.available, worker.reason
			if card.Available {
				version := fingerprintVersion
				card.Version = &version
				if warn := domain.EngineStalenessWarning(version, refVersion); warn != "" {
					card.Description += " " + warn
				}
			}
		case "native-fingerprint":
			_, err := inspectNativeCanvasPath(ctx, r.dataDir)
			card.Available = err == nil
			if err == nil {
				version := nativeCanvasVersion
				card.Version = &version
				if warn := domain.EngineStalenessWarning(version, refVersion); warn != "" {
					card.Description += " " + warn
				}
			} else {
				card.Reason = err.Error()
			}
		}
		status = append(status, card)
	}
	return status, nil
}

func (r *Runtime) workerAvailability(_ context.Context) availability {
	r.availabilityMu.Lock()
	known := r.availabilityKnown
	cached := r.availability
	stale := !known || time.Since(r.availabilityAt) > 10*time.Second
	if stale && r.availabilityProbe == nil && r.runtimeCtx.Err() == nil {
		done := make(chan struct{})
		r.availabilityProbe = done
		go r.probeWorker(done)
	}
	r.availabilityMu.Unlock()
	if known {
		return cached
	}
	return availability{reason: "Checking the Docker fingerprint worker; refresh shortly."}
}

func (r *Runtime) probeWorker(done chan struct{}) {
	ctx, cancel := context.WithTimeout(r.runtimeCtx, 13*time.Second)
	result := fingerprintAvailability(ctx)
	cancel()
	r.availabilityMu.Lock()
	if r.runtimeCtx.Err() == nil {
		r.availability = result
		r.availabilityAt = time.Now()
		r.availabilityKnown = true
	}
	r.availabilityProbe = nil
	close(done)
	r.availabilityMu.Unlock()
}

type engineSpec struct {
	name, description               string
	capabilities                    []string
	family, qualification, keychain string
}

var engineSpecs = map[domain.EngineKind]engineSpec{
	"chromium":           {name: "Native Chromium", description: "A native browser with persistent state and the host rendering identity. No seed-based fingerprint spoofing.", capabilities: []string{"persistent-profile", "native-host-identity", "proxy", "locale", "timezone"}},
	"fingerprint":        {name: "Fingerprint Chromium · Linux worker", description: "Experimental seed-based Linux browser. Canvas spoofing is disabled; WebGL uses fixed software rendering.", capabilities: []string{"persistent-profile", "seeded-identity", "linux-worker", "software-webgl", "canvas-spoofing-disabled", "proxy", "locale", "timezone"}, family: "fingerprint-worker", qualification: "experimental-no-sandbox", keychain: "container"},
	"native-fingerprint": {name: "Native Chromium · Canvas privacy", description: "Source-built Chromium with seeded Canvas text variation. Text measurements and readbacks stay native; actual WebGL hardware or software rendering depends on this host and session.", capabilities: []string{"persistent-profile", "native-host-identity", "canvas-text-variation", "native-webgl", "proxy", "locale", "timezone"}, family: "native-fingerprint", qualification: "experimental", keychain: "system"},
}
