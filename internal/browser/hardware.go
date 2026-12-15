package browser

import (
	"fmt"
	"runtime"
	"strings"

	"aperture/internal/domain"
)

func splitMix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// sameClassHardwareConcurrency chooses a common host-bounded logical core bucket
// seeded by profile with OS/arch minimums so Apple Silicon Macs never claim
// sub-native 2-core counts alongside desktop Apple GPUs.
func sameClassHardwareConcurrency(seed int) int {
	host := max(1, runtime.NumCPU())
	minCores := 2
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" {
		minCores = 8
	} else if host >= 4 {
		minCores = 4
	}
	if minCores > host {
		minCores = host
	}
	buckets := []int{2, 4, 6, 8, 12, 16}
	candidates := make([]int, 0, len(buckets))
	for _, b := range buckets {
		if b >= minCores && b <= host {
			candidates = append(candidates, b)
		}
	}
	if len(candidates) == 0 {
		return host
	}
	idx := int(splitMix64(uint64(max(1, seed))) % uint64(len(candidates)))
	return candidates[idx]
}

// sameClassDisplay selects a common OS-matched headless desktop geometry large
// enough for the requested viewport, eliminating single-monitor host leakage.
func sameClassDisplay(seed int, viewport domain.Viewport) domain.DisplayConfiguration {
	reqW := max(320, viewport.Width)
	reqH := max(240, viewport.Height)
	var candidates []domain.DisplayConfiguration
	switch runtime.GOOS {
	case "darwin":
		candidates = []domain.DisplayConfiguration{
			{Physical: domain.Viewport{Width: 2560, Height: 1600}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 1280, Height: 775}, Top: 25, Source: "same-class"},
			{Physical: domain.Viewport{Width: 2880, Height: 1800}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 1440, Height: 875}, Top: 25, Source: "same-class"},
			{Physical: domain.Viewport{Width: 3024, Height: 1964}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 1512, Height: 957}, Top: 25, Source: "same-class"},
			{Physical: domain.Viewport{Width: 3456, Height: 2234}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 1728, Height: 1092}, Top: 25, Source: "same-class"},
			{Physical: domain.Viewport{Width: 3840, Height: 2160}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 1920, Height: 1055}, Top: 25, Source: "same-class"},
			{Physical: domain.Viewport{Width: 5120, Height: 2880}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 2560, Height: 1415}, Top: 25, Source: "same-class"},
			{Physical: domain.Viewport{Width: 1920, Height: 1080}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 1920, Height: 1055}, Top: 25, Source: "same-class"},
			{Physical: domain.Viewport{Width: 2560, Height: 1440}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 2560, Height: 1415}, Top: 25, Source: "same-class"},
		}
	case "windows":
		candidates = []domain.DisplayConfiguration{
			{Physical: domain.Viewport{Width: 1920, Height: 1080}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 1920, Height: 1032}, Top: 0, Source: "same-class"},
			{Physical: domain.Viewport{Width: 2560, Height: 1440}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 2560, Height: 1392}, Top: 0, Source: "same-class"},
			{Physical: domain.Viewport{Width: 3840, Height: 2160}, ScaleFactor: 1.5, WorkArea: domain.Viewport{Width: 2560, Height: 1392}, Top: 0, Source: "same-class"},
		}
	default:
		candidates = []domain.DisplayConfiguration{
			{Physical: domain.Viewport{Width: 1920, Height: 1080}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 1920, Height: 1080}, Top: 0, Source: "same-class"},
			{Physical: domain.Viewport{Width: 2560, Height: 1440}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 2560, Height: 1440}, Top: 0, Source: "same-class"},
			{Physical: domain.Viewport{Width: 3840, Height: 2160}, ScaleFactor: 1, WorkArea: domain.Viewport{Width: 3840, Height: 2160}, Top: 0, Source: "same-class"},
		}
	}
	matching := make([]domain.DisplayConfiguration, 0, len(candidates))
	for _, c := range candidates {
		if c.WorkArea.Width >= reqW && c.WorkArea.Height >= reqH {
			matching = append(matching, c)
		}
	}
	if len(matching) == 0 {
		topBar := 0
		if runtime.GOOS == "darwin" {
			topBar = 25
		}
		w := max(reqW, 1280)
		h := reqH + topBar
		return domain.DisplayConfiguration{
			Physical:    domain.Viewport{Width: w, Height: h},
			ScaleFactor: 1,
			WorkArea:    domain.Viewport{Width: w, Height: reqH},
			Top:         topBar,
			Source:      "same-class",
		}
	}
	idx := int(splitMix64(uint64(max(1, seed))^0x55aaff1122334455) % uint64(len(matching)))
	return matching[idx]
}

func hardwareModeDescription(profile domain.Profile) string {
	if profile.Engine == "fingerprint" {
		return fmt.Sprintf("Linux worker (--fingerprint=%d)", profile.Seed)
	}
	if profile.EffectiveHardwareMode() == domain.HardwareSameClass {
		return fmt.Sprintf("Same-class %s coherence (seed %d, <= %d host threads)", runtime.GOOS, profile.Seed, max(1, runtime.NumCPU()))
	}
	return "Native host hardware"
}

func evaluateLiveHardwareCoherence(in domain.RuntimeLaunch, platform, renderer string, wd bool, sw, sh, aw, ah, iw, ih, hc, expectedHC int, gaps []domain.IdentityGap) string {
	var issues []string
	var unavailable []string
	if wd {
		issues = append(issues, "navigator.webdriver=true")
	}
	if in.Profile.Engine.IsNative() && runtime.GOOS == "darwin" && platform != "" && !strings.Contains(platform, "Mac") {
		issues = append(issues, "platform mismatch")
	}
	if !in.Profile.Engine.IsNative() && platform != "" && !strings.Contains(platform, "Linux") {
		issues = append(issues, "worker platform mismatch")
	}
	if expectedHC > 0 {
		if hc <= 0 {
			unavailable = append(unavailable, "hardwareConcurrency unavailable")
		} else if hc != expectedHC {
			issues = append(issues, fmt.Sprintf("hardwareConcurrency %d != expected %d", hc, expectedHC))
		}
	}
	for _, g := range gaps {
		if g.Field == "hardware_concurrency" {
			if g.Reason == "verification_failed" {
				issues = append(issues, fmt.Sprintf("%s hardwareConcurrency mismatch", g.Context))
			} else {
				unavailable = append(unavailable, fmt.Sprintf("%s hardwareConcurrency (%s)", g.Context, g.Reason))
			}
		}
	}
	if sw > 0 && sh > 0 && aw > 0 && ah > 0 {
		if aw < iw || ah < ih {
			issues = append(issues, "viewport exceeds screen.avail")
		}
		if sw < aw || sh < ah {
			issues = append(issues, "screen size < avail")
		}
	}
	prefix := "Aligned"
	if len(issues) > 0 {
		prefix = "Contradictions: " + strings.Join(issues, "; ")
	} else if len(unavailable) > 0 {
		prefix = "Unavailable: " + strings.Join(unavailable, "; ")
	}
	if in.Profile.Engine == "fingerprint" {
		return fmt.Sprintf("%s · Linux Xvfb/SwiftShader rendering (%q) and physical container limits remain observable.", prefix, renderer)
	}
	if in.Profile.EffectiveHardwareMode() == domain.HardwareSameClass {
		return fmt.Sprintf("%s (%d logical threads) · GPU shader math/timing (%q), audio, and system fonts remain host-authentic.", prefix, hc, renderer)
	}
	return fmt.Sprintf("%s (%d logical threads) · Host hardware exposed directly; shared GPU/display/fonts remain linkable across profiles.", prefix, hc)
}
