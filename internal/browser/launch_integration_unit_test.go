package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func TestSpawnQueriesHostDisplayOnlyForHeadlessNative(t *testing.T) {
	for _, engine := range []domain.EngineKind{"chromium", "native-fingerprint"} {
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
	for _, stage := range []string{"first_page", "sync_pages", "fallback_page"} {
		t.Run(stage, func(t *testing.T) {
			cause := &Error{Code: "PROXY_ERROR", Message: "Proxy authentication could not be installed."}
			var s *running
			created := 0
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
				case "Target.getTargets":
					if stage == "sync_pages" {
						return nil, fmt.Errorf("restored page setup: %w", cause)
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
