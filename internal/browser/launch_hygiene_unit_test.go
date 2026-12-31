package browser

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestNativePerformanceOptionsMatchEngineAndDisplay(t *testing.T) {
	for _, tc := range []struct {
		engine                  domain.EngineKind
		family                  string
		headless, macBackground bool
	}{
		{"chromium", "regular", true, true},
		{"chromium", "testing", true, false},
		{"chromium", "custom", true, false},
		{"persona-chromium", "persona-chromium", false, false},
	} {
		for _, display := range []domain.DisplayMode{domain.DisplayHeadless, domain.DisplayWindow, domain.DisplayBackground} {
			t.Run(tc.family+"/"+string(display), func(t *testing.T) {
				in := domain.RuntimeLaunch{Display: display, DataDir: t.TempDir(), Profile: domain.Profile{Engine: tc.engine}}
				policy := nativeProfilePolicy{Schema: 1, Family: tc.family, Executable: "/unused/browser", KeychainMode: "system"}
				if err := domain.ValidateProfileEngine(tc.engine, domain.StoredProfileEngine(policy)); err != nil {
					t.Fatal(err)
				}
				cfg, err := nativeLauncher(t.Context(), policy, in, defaultDisplay(), "")
				if err != nil {
					t.Fatal(err)
				}
				want := ""
				if display == domain.DisplayHeadless && tc.headless ||
					display == domain.DisplayBackground && runtime.GOOS == "darwin" && tc.macBackground {
					want = "--disable-features=ContextualCueing,GlicZeroStateSuggestions,NavigationPredictor"
				}
				args := cfg.FormatArgs()
				var got string
				for _, arg := range args {
					if strings.HasPrefix(arg, "--disable-features=") {
						got += arg
					}
				}
				if got != want {
					t.Fatalf("feature overrides = %q, want %q", got, want)
				}
				keepRendering := slices.Contains(args, "--disable-backgrounding-occluded-windows")
				if keepRendering != (runtime.GOOS == "darwin" && display == domain.DisplayBackground) {
					t.Fatalf("unexpected rendering policy for covered windows: %v", args)
				}
			})
		}
	}
}

func TestNativeLauncherOmitsWebRTCFlag(t *testing.T) {
	for _, family := range []string{"chromium", "persona-chromium"} {
		for _, proxied := range []bool{false, true} {
			name := family + "/direct"
			in := domain.RuntimeLaunch{Display: domain.DisplayWindow, DataDir: t.TempDir(), Profile: domain.Profile{Engine: domain.EngineKind(family)}}
			if proxied {
				name = family + "/proxy"
				in.Proxy = &domain.RuntimeProxy{Server: "http://127.0.0.1:8888"}
			}
			t.Run(name, func(t *testing.T) {
				relay := ""
				if proxied {
					relay = "127.0.0.1:8888"
				}
				args, err := nativeLauncher(context.Background(), nativeProfilePolicy{Family: family, Executable: "/unused/browser"}, in, defaultDisplay(), relay)
				if err != nil {
					t.Fatal(err)
				}
				for _, arg := range args.FormatArgs() {
					if strings.HasPrefix(arg, "--force-webrtc-ip-handling-policy") {
						t.Fatalf("ineffective WebRTC flag remains: %q", arg)
					}
				}
			})
		}
	}
}

func TestQualificationDisplayForcesHeadlessNativeAndPreservesWorker(t *testing.T) {
	t.Setenv("APERTURE_TEST_DISPLAY", "headless")
	for _, engine := range []domain.EngineKind{"chromium", "persona-chromium", "fingerprint"} {
		for _, display := range []domain.DisplayMode{"", domain.DisplayWindow, domain.DisplayBackground, domain.DisplayHeadless} {
			t.Run(string(engine)+"/"+string(display), func(t *testing.T) {
				root := t.TempDir()
				r := New(root)
				defer r.runtimeCancel()
				in, err := r.admitLaunch(domain.RuntimeLaunch{SessionID: "fixture", Profile: domain.Profile{Engine: engine}, Display: display, DataDir: root, ArtifactDir: root, UploadDir: root})
				if engine == "fingerprint" && (display == domain.DisplayBackground || display == domain.DisplayHeadless) {
					if err == nil || in.Display != display {
						t.Fatalf("qualification changed an unsupported worker display: %s, %v", in.Display, err)
					}
					return
				}
				want := domain.DisplayHeadless
				if engine == "fingerprint" {
					want = domain.DisplayWindow
				}
				if err != nil || in.Display != want {
					t.Fatalf("qualification display=%s, want %s: %v", in.Display, want, err)
				}
			})
		}
	}
}

func TestNativeLauncherUsesProvidedHostScreen(t *testing.T) {
	host := domain.DisplayConfiguration{Physical: domain.Viewport{Width: 2560, Height: 1600}, ScaleFactor: 2, WorkArea: domain.Viewport{Width: 1280, Height: 760}, Top: 20, Source: "host"}
	for _, engine := range []domain.EngineKind{"chromium", "persona-chromium"} {
		for _, display := range []domain.DisplayMode{domain.DisplayWindow, domain.DisplayBackground, domain.DisplayHeadless} {
			t.Run(string(engine)+"/"+string(display), func(t *testing.T) {
				in := domain.RuntimeLaunch{Display: display, DataDir: t.TempDir(), Profile: domain.Profile{Engine: engine, Viewport: domain.Viewport{Width: 1280, Height: 720}}}
				launcherCfg, err := nativeLauncher(context.Background(), nativeProfilePolicy{Family: string(engine), Executable: "/unused/browser"}, in, host, "")
				if err != nil {
					t.Fatal(err)
				}
				args := launcherCfg.FormatArgs()
				headless, screen, viewport := false, "", false
				for _, arg := range args {
					if strings.HasPrefix(arg, "--headless") {
						headless = true
					}
					if strings.HasPrefix(arg, "--screen-info=") {
						screen = arg
					}
					viewport = viewport || arg == "--window-size=1280,720"
				}
				if headless != (display == domain.DisplayHeadless) || !viewport {
					t.Fatalf("launcher changed admitted display or viewport: %v", args)
				}
				want := ""
				// persona-chromium reports its own screen inside the engine.
				if display == domain.DisplayHeadless && engine == domain.EngineChromeRegular {
					// Chromium divides the size and insets by the DPR: a 1280x800 screen with a 1280x760 work area.
					want = "--screen-info={0,0 2560x1600 devicePixelRatio=2 workAreaLeft=0 workAreaTop=40 workAreaRight=0 workAreaBottom=40}"
				}
				if screen != want {
					t.Fatalf("screen switch=%q, want %q", screen, want)
				}
			})
		}
	}
}
