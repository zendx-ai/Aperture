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
	"sync"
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
	kinds := domain.AllEngineKinds()
	status := make([]domain.EngineStatus, 0, len(kinds))
	paths := r.nativeCandidates("new")
	refVersion := r.chromeVersionFor(paths)
	for _, kind := range kinds {
		desc, _ := domain.LookupEngine(kind)
		card := domain.EngineStatus{
			DisplayModes:  desc.DisplayModes,
			Protocol:      desc.Protocol,
			ID:            kind,
			Name:          desc.Name,
			Description:   desc.Description,
			EngineFamily:  desc.Family,
			Qualification: desc.DefaultQualification,
			KeychainMode:  desc.DefaultKeychainMode,
			Capabilities:  append(append([]string{}, desc.Capabilities...), capture...),
		}
		switch kind {
		case domain.EngineChromeRegular:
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
		case domain.EngineLinuxWorker:
			worker := r.workerAvailability(ctx)
			card.Available, card.Reason = worker.available, worker.reason
			if card.Available {
				version := fingerprintVersion
				card.Version = &version
				if warn := domain.EngineStalenessWarning(version, refVersion); warn != "" {
					card.Description += " " + warn
				}
			}
		case domain.EngineChromiumPersona:
			_, version, _, err := inspectPersonaChromiumPath(ctx, r.dataDir)
			card.Available = err == nil
			if err == nil {
				card.Version = &version
				if warn := domain.EngineStalenessWarning(version, refVersion); warn != "" {
					card.Description += " " + warn
				}
			} else {
				card.Reason = err.Error()
			}
		case domain.EngineAndroidDevice:
			android := r.androidAvailability(ctx)
			card.Available, card.Reason = android.available, android.reason
			if android.version != "" {
				version := android.version
				card.Version = &version
			}
		}
		card.CapabilityMatrix = buildEngineCapabilityMatrix(desc, card.Available, card.Qualification, card.Reason)
		status = append(status, card)
	}
	return status, nil
}

func buildEngineCapabilityMatrix(desc domain.EngineDescriptor, available bool, qualification, reason string) []domain.CapabilityEntry {
	availState := domain.CapabilityUnavailable
	if available {
		availState = domain.CapabilitySupported
	}
	qualState := domain.CapabilityUnverified
	switch qualification {
	case "maintained":
		qualState = domain.CapabilitySupported
	case "experimental", "experimental-no-sandbox", "testing-only", "legacy":
		qualState = domain.CapabilityLimited
	}
	entries := make([]domain.CapabilityEntry, 0, len(desc.Capabilities))
	for _, id := range desc.Capabilities {
		effective := domain.CapabilityUnavailable
		entryReason := reason
		if available {
			if qualState == domain.CapabilitySupported {
				effective = domain.CapabilitySupported
			} else {
				effective = domain.CapabilityLimited
			}
			entryReason = ""
		}
		entries = append(entries, domain.CapabilityEntry{
			ID:        id,
			Declared:  domain.CapabilitySupported,
			Available: availState,
			Qualified: qualState,
			Effective: effective,
			Reason:    entryReason,
		})
	}
	return entries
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

// ProbeEngines waits for the initial worker and Android availability probes to
// settle before returning engine status, so one-shot commands such as
// `worker init` observe actual readiness instead of the async placeholder.
func (r *Runtime) ProbeEngines(ctx context.Context) ([]domain.EngineStatus, error) {
	r.availabilityMu.Lock()
	if !r.availabilityKnown && r.availabilityProbe == nil && r.runtimeCtx.Err() == nil {
		done := make(chan struct{})
		r.availabilityProbe = done
		go r.probeWorker(done)
	}
	probe := r.availabilityProbe
	r.availabilityMu.Unlock()
	if probe != nil {
		select {
		case <-probe:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := r.androidProbe.wait(r.runtimeCtx, ctx, 6*time.Second, probeAndroidAvailability); err != nil {
		return nil, err
	}
	return r.Engines(ctx)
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

type cachedAvailability struct {
	available bool
	version   string
	reason    string
}

type cachedAvailabilityProbe struct {
	mu    sync.Mutex
	at    time.Time
	value cachedAvailability
	known bool
	done  chan struct{}
}

func (p *cachedAvailabilityProbe) startLocked(runtimeCtx context.Context, timeout time.Duration, fn func(context.Context) cachedAvailability) chan struct{} {
	if p.done != nil || runtimeCtx.Err() != nil {
		return p.done
	}
	done := make(chan struct{})
	p.done = done
	go func() {
		ctx, cancel := context.WithTimeout(runtimeCtx, timeout)
		res := fn(ctx)
		cancel()
		p.mu.Lock()
		if runtimeCtx.Err() == nil {
			p.value = res
			p.at = time.Now()
			p.known = true
		}
		p.done = nil
		close(done)
		p.mu.Unlock()
	}()
	return done
}

func (p *cachedAvailabilityProbe) get(runtimeCtx context.Context, timeout time.Duration, pendingReason string, fn func(context.Context) cachedAvailability) cachedAvailability {
	p.mu.Lock()
	known, cached := p.known, p.value
	if (!known || time.Since(p.at) > 10*time.Second) && p.done == nil {
		p.startLocked(runtimeCtx, timeout, fn)
	}
	p.mu.Unlock()
	if known {
		return cached
	}
	return cachedAvailability{reason: pendingReason}
}

func (p *cachedAvailabilityProbe) wait(runtimeCtx, callerCtx context.Context, timeout time.Duration, fn func(context.Context) cachedAvailability) error {
	p.mu.Lock()
	var done chan struct{}
	if !p.known {
		done = p.startLocked(runtimeCtx, timeout, fn)
	} else {
		done = p.done
	}
	p.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-callerCtx.Done():
		return callerCtx.Err()
	}
}

func probeAndroidAvailability(ctx context.Context) cachedAvailability {
	ok, version, reason := inspectAndroidDeviceEngine(ctx)
	return cachedAvailability{available: ok, version: version, reason: reason}
}

func (r *Runtime) androidAvailability(_ context.Context) cachedAvailability {
	return r.androidProbe.get(r.runtimeCtx, 6*time.Second, "Checking attached Android devices; refresh shortly.", probeAndroidAvailability)
}
