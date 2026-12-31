package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestSpawnQueriesHostDisplayOnlyForHeadlessNative(t *testing.T) {
	for _, engine := range []domain.EngineKind{"chromium", "persona-chromium"} {
		for _, display := range []domain.DisplayMode{domain.DisplayWindow, domain.DisplayBackground, domain.DisplayHeadless} {
			t.Run(string(engine)+"/"+string(display), func(t *testing.T) {
				root := t.TempDir()
				executable := filepath.Join(root, "synthetic-engine-exits")
				if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 7\n"), 0700); err != nil {
					t.Fatal(err)
				}
				r := New(root)
				defer r.runtimeCancel()
				queries := 0
				r.hostDisplay = func(context.Context) domain.DisplayConfiguration {
					queries++
					return defaultDisplay()
				}
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_, err := r.spawn(ctx, domain.RuntimeLaunch{SessionID: "fixture", DataDir: filepath.Join(root, "profile"), Display: display, Profile: domain.Profile{Engine: engine}}, nativeProfilePolicy{Family: string(engine), Executable: executable}, launchIntent{}, "")
				var coded *Error
				if !errors.As(err, &coded) || coded.Code != "ENGINE_LAUNCH_FAILED" {
					t.Fatalf("synthetic executable did not reach its immediate-exit boundary: %v", err)
				}
				want := 0
				if display == domain.DisplayHeadless {
					want = 1
				}
				if queries != want {
					t.Fatalf("host display queries=%d, want %d for %s", queries, want, display)
				}
			})
		}
	}
}

func TestPreparePreservesCodedPageSetupErrors(t *testing.T) {
	for _, stage := range []string{"first_page", "activate_page", "worker_list", "worker_close", "worker_poll", "sync_pages", "fallback_page"} {
		t.Run(stage, func(t *testing.T) {
			cause := &Error{Code: "PROXY_ERROR", Message: "Proxy authentication could not be installed.", Stage: "proxy_prepare"}
			var s *running
			created := 0
			listings := 0
			peer := &coordinatorPeer{call: func(ctx context.Context, _, method string, params any) ([]byte, error) {
				switch method {
				case "Target.createTarget":
					created++
					if stage == "first_page" && created == 2 || stage == "fallback_page" && created == 3 {
						return nil, fmt.Errorf("page setup: %w", cause)
					}
					id := proto.TargetTargetID("bootstrap")
					if created > 1 {
						id = "page"
					}
					target := &coordinatedTarget{info: &proto.TargetTargetInfo{TargetID: id, Type: "page", URL: "about:blank"}, session: proto.TargetSessionID(id + "-session"), included: created > 1, done: make(chan struct{})}
					close(target.done)
					s.targets[id], s.targetSessions[target.session] = target, target
					if created > 1 {
						page, err := s.browser.PageFromTarget(id)
						if err != nil {
							return nil, err
						}
						s.pages["page"] = &pageState{id: "page", page: page}
					}
					return []byte(fmt.Sprintf(`{"targetId":%q}`, id)), nil
				case "Target.attachToTarget":
					id := params.(proto.TargetAttachToTarget).TargetID
					return []byte(fmt.Sprintf(`{"sessionId":%q}`, string(id)+"-session")), nil
				case "Target.getTargetInfo":
					return []byte(`{"targetInfo":{"targetId":"bootstrap","type":"page","url":"chrome://version"}}`), nil
				case "Target.activateTarget":
					if stage == "activate_page" {
						return nil, fmt.Errorf("activation: %w", cause)
					}
				case "Target.closeTarget":
					if stage == "worker_close" && params.(proto.TargetCloseTarget).TargetID == "startup" {
						return nil, fmt.Errorf("startup close: %w", cause)
					}
				case "Target.getTargets":
					listings++
					if stage == "sync_pages" || stage == "worker_list" || stage == "worker_poll" && listings == 2 {
						return nil, fmt.Errorf("restored page setup: %w", cause)
					}
					if listings == 1 && (stage == "worker_close" || stage == "worker_poll") {
						return []byte(`{"targetInfos":[{"targetId":"startup","type":"page","url":"about:blank"}]}`), nil
					}
					return []byte(`{"targetInfos":[]}`), nil
				case "Runtime.evaluate":
					return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
				case "Runtime.callFunctionOn":
					return []byte(`{"result":{"type":"object","value":{"ua":"Chrome/154","metadata":null}}}`), nil
				}
				return []byte(`{}`), nil
			}}
			s, _ = coordinatorFixture(t, peer, "worker", "https://example.test")
			s.input.Display = domain.DisplayHeadless
			if stage == "worker_list" || stage == "worker_close" || stage == "worker_poll" {
				s.input.Profile.Engine = "fingerprint"
			}
			s.bootstrapReady, s.identityReady = make(chan struct{}), make(chan struct{})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := s.prepare(ctx)
			if s.coordinatorCancel != nil {
				s.coordinatorCancel()
			}
			var coded *Error
			if !errors.As(err, &coded) || coded.Code != "PROXY_ERROR" || coded.Message != cause.Message {
				t.Fatalf("%s discarded the actionable browser error: %v", stage, err)
			}
		})
	}
}

func TestWorkerStartupRetiresInitialTargets(t *testing.T) {
	for _, scoped := range []bool{false, true} {
		t.Run(fmt.Sprintf("scoped=%t", scoped), func(t *testing.T) {
			initial := []*proto.TargetTargetInfo{
				{TargetID: "restored", Type: "page", URL: "https://example.test/restored"},
				{TargetID: "startup", Type: "page", URL: "about:blank"},
				{TargetID: "other-blank", Type: "page", URL: "about:blank"},
			}
			targets := slices.Clone(initial)
			var s *running
			peer := &coordinatorPeer{call: func(_ context.Context, session, method string, params any) ([]byte, error) {
				switch method {
				case "Target.createTarget":
					id := proto.TargetTargetID("bootstrap")
					if params.(targetCreateRequest).URL == "about:blank" {
						id = "retained"
						for _, target := range initial {
							if err := registerSetupPage(s, target, true); err != nil {
								return nil, err
							}
						}
					}
					if err := registerSetupPage(s, &proto.TargetTargetInfo{TargetID: id, Type: "page", URL: params.(targetCreateRequest).URL}, id != "bootstrap"); err != nil {
						return nil, err
					}
					targets = append(targets, s.targets[id].info)
					return json.Marshal(proto.TargetCreateTargetResult{TargetID: id})
				case "Target.attachToTarget":
					id := params.(proto.TargetAttachToTarget).TargetID
					return json.Marshal(proto.TargetAttachToTargetResult{SessionID: proto.TargetSessionID(id + "-session")})
				case "Target.getTargetInfo":
					return []byte(`{"targetInfo":{"targetId":"bootstrap","type":"page","url":"chrome://version"}}`), nil
				case "Target.getTargets":
					return json.Marshal(proto.TargetGetTargetsResult{TargetInfos: targets})
				case "Target.closeTarget":
					id := params.(proto.TargetCloseTarget).TargetID
					targets = slices.DeleteFunc(targets, func(target *proto.TargetTargetInfo) bool { return target.TargetID == id })
				case "Runtime.evaluate":
					return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
				case "Runtime.callFunctionOn":
					if session == "bootstrap-session" {
						return []byte(`{"result":{"type":"object","value":{"ua":"Chrome/154","metadata":null}}}`), nil
					}
					return []byte(`{"result":{"type":"object","value":{"innerWidth":800,"innerHeight":600}}}`), nil
				}
				return []byte(`{}`), nil
			}}
			s, _ = coordinatorFixture(t, peer, "worker", "https://example.test")
			s.input.Profile.Engine, s.input.Display = "fingerprint", domain.DisplayWindow
			s.input.Run = scoped
			if scoped {
				s.input.AllowedOrigins = []string{"https://example.test"}
			}
			s.bootstrapReady, s.identityReady = make(chan struct{}), make(chan struct{})
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := s.prepare(ctx)
			defer s.coordinatorCancel()
			if err != nil {
				t.Fatal(err)
			}
			want := []proto.TargetTargetID{"retained"}
			if !scoped {
				want = []proto.TargetTargetID{"restored", "retained"}
			}
			active, err := s.current("")
			if err != nil || active.page.TargetID != "retained" {
				t.Fatalf("active page=%v, error=%v, want retained", active, err)
			}
			var live, tracked []proto.TargetTargetID
			for _, target := range targets {
				live = append(live, target.TargetID)
			}
			for _, page := range s.pages {
				tracked = append(tracked, page.page.TargetID)
			}
			slices.Sort(live)
			slices.Sort(tracked)
			if !slices.Equal(live, want) || !slices.Equal(tracked, want) {
				t.Fatalf("live targets=%v, tracked pages=%v, want both %v", live, tracked, want)
			}
		})
	}
}

func TestOpenPageActivationAndGeometryByDisplay(t *testing.T) {
	for _, tt := range []struct {
		engine   domain.EngineKind
		display  domain.DisplayMode
		activate bool
	}{
		{"fingerprint", domain.DisplayWindow, true},
		{"chromium", domain.DisplayHeadless, true},
		{"chromium", domain.DisplayWindow, false},
		{"chromium", domain.DisplayBackground, false},
	} {
		t.Run(string(tt.engine)+"/"+string(tt.display), func(t *testing.T) {
			var geometryCalls []string
			peer := &coordinatorPeer{call: func(_ context.Context, _, method string, params any) ([]byte, error) {
				switch method {
				case "Target.createTarget":
					return []byte(`{"targetId":"page"}`), nil
				case "Target.attachToTarget":
					return []byte(`{"sessionId":"page-session"}`), nil
				case "Target.activateTarget":
					geometryCalls = append(geometryCalls, string(params.(proto.TargetActivateTarget).TargetID))
				case "Page.getFrameTree":
					return []byte(`{"frameTree":{"frame":{"id":"page-frame"}}}`), nil
				case "Page.createIsolatedWorld":
					return []byte(`{"executionContextId":42}`), nil
				case "Runtime.evaluate":
					return []byte(`{"result":{"type":"object","objectId":"window"}}`), nil
				case "Runtime.callFunctionOn":
					geometryCalls = append(geometryCalls, "measure")
					return []byte(`{"result":{"type":"object","value":{"innerWidth":800,"innerHeight":600}}}`), nil
				}
				return []byte(`{}`), nil
			}}
			s, _ := coordinatorFixture(t, peer, "worker", "https://example.test")
			s.input.Profile.Engine, s.input.Display = tt.engine, tt.display
			if err := registerSetupPage(s, &proto.TargetTargetInfo{TargetID: "page", Type: "page", URL: "about:blank"}, true); err != nil {
				t.Fatal(err)
			}
			geometryCalls = nil
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if _, err := s.openPage(ctx); err != nil {
				t.Fatal(err)
			}
			want := []string{"measure"}
			if tt.activate {
				want = []string{"page", "measure"}
			}
			if !slices.Equal(geometryCalls, want) {
				t.Fatalf("activation and geometry calls = %v, want %v", geometryCalls, want)
			}
		})
	}
}

func TestOpenPageClosesCreatedTargetOnSetupFailure(t *testing.T) {
	for _, stage := range []string{"attach", "activate"} {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cause := errors.New("page setup failed")
			var closed []proto.TargetTargetID
			peer := &coordinatorPeer{call: func(callCtx context.Context, _, method string, params any) ([]byte, error) {
				switch method {
				case "Target.createTarget":
					if stage == "attach" {
						cancel()
					}
					return []byte(`{"targetId":"created"}`), nil
				case "Target.attachToTarget":
					return []byte(`{"sessionId":"created-session"}`), nil
				case "Target.activateTarget":
					cancel()
					return nil, cause
				case "Target.closeTarget":
					closed = append(closed, params.(proto.TargetCloseTarget).TargetID)
					if deadline, ok := callCtx.Deadline(); callCtx.Err() != nil || !ok || time.Until(deadline) > 2*time.Second {
						t.Errorf("cleanup context error=%v, deadline=%v", callCtx.Err(), deadline)
					}
					return nil, errors.New("cleanup failed")
				}
				return []byte(`{}`), nil
			}}
			s, _ := coordinatorFixture(t, peer, "worker", "https://example.test")
			s.input.Display = domain.DisplayHeadless
			want := cause
			if stage == "attach" {
				want = context.Canceled
			} else if err := registerSetupPage(s, &proto.TargetTargetInfo{TargetID: "created", Type: "page", URL: "about:blank"}, true); err != nil {
				t.Fatal(err)
			}
			if _, err := s.openPage(ctx); !errors.Is(err, want) {
				t.Fatalf("openPage error=%v, want %v", err, want)
			}
			if !slices.Equal(closed, []proto.TargetTargetID{"created"}) {
				t.Fatalf("closed targets=%v, want [created]", closed)
			}
		})
	}
}

func registerSetupPage(s *running, info *proto.TargetTargetInfo, included bool) error {
	target := &coordinatedTarget{info: info, session: proto.TargetSessionID(info.TargetID + "-session"), included: included, done: make(chan struct{})}
	close(target.done)
	s.targets[info.TargetID], s.targetSessions[target.session] = target, target
	if included {
		page, err := s.browser.PageFromTarget(info.TargetID)
		if err != nil {
			return err
		}
		s.addPage(page)
	}
	return nil
}
