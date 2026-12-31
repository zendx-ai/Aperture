package browser_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// The external engine boundary is an executable that immediately exits. This
// test can never launch Chrome and is runnable as this file alone.
func TestFreshProfileChoosesEngineBeforeCreatingPreferences(t *testing.T) {
	root := t.TempDir()
	engine := filepath.Join(root, "engine-exits")
	if err := os.WriteFile(engine, []byte("#!/bin/sh\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_CHROMIUM_PATH", engine)
	r := browser.New(root)
	defer r.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := r.Launch(ctx, domain.RuntimeLaunch{SessionID: "fresh", Profile: domain.Profile{Engine: "chromium", Timezone: "UTC", Locale: "en-US", Viewport: domain.Viewport{Width: 1280, Height: 720}}, Display: domain.DisplayHeadless, DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads")})
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "ENGINE_LAUNCH_FAILED" {
		t.Fatalf("fresh profile was rejected as legacy browser state before reaching its selected engine: %v", err)
	}
}

type freshPolicyBaseRuntime struct{ domain.BrowserRuntime }

type launchBoundaryRuntime struct {
	freshPolicyBaseRuntime
	domain.UnimplementedWave3Runtime
	real *browser.Runtime
}

func (r launchBoundaryRuntime) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{{ID: "chromium", Available: true}}, nil
}
func (r launchBoundaryRuntime) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return nil, nil
}
func (r launchBoundaryRuntime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return r.real.Launch(ctx, in)
}
func (r launchBoundaryRuntime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (r launchBoundaryRuntime) Close() error { return r.real.Close() }

func launchWorkspace(t *testing.T) (*workspace.Workspace, *browser.Runtime, string, domain.Profile) {
	t.Helper()
	root := t.TempDir()
	engine := filepath.Join(root, "engines", "chrome", "engine-exits")
	if err := os.MkdirAll(filepath.Dir(engine), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine, []byte("#!/bin/sh\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_CHROMIUM_PATH", engine)
	r := browser.New(root)
	w, err := workspace.New(root, launchBoundaryRuntime{real: r})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	result, err := w.Execute(context.Background(), domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Fresh native"}`)}, domain.Principal{Kind: "human", ID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return w, r, root, *result.Data.Profile
}

func TestFreshNativeProfileAdmitsLaunchThroughWorkspace(t *testing.T) {
	w, _, _, p := launchWorkspace(t)
	_, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: p.ID, Display: domain.DisplayHeadless}, domain.Principal{Kind: "human", ID: "test"})
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "engine_launch_failed" {
		t.Fatalf("new profile failed before the synthetic engine boundary: %v", err)
	}
}

func TestInvalidPreferencesRepairGuidanceThroughWorkspace(t *testing.T) {
	w, r, root, p := launchWorkspace(t)
	profileDir := filepath.Join(root, "profiles", p.ID)
	if err := r.ConfigureProfileEngine(context.Background(), profileDir, domain.ProfileEnginePolicy{Family: "testing", Keychain: "system", Acknowledged: true}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(profileDir, "Default", "Preferences")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const original = `{"browser":`
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)
	_, err := w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: p.ID, Display: domain.DisplayHeadless}, domain.Principal{Kind: "human", ID: "test"})
	if err == nil || !strings.Contains(err.Error(), "Repair the profile's Default/Preferences") {
		t.Errorf("repair guidance was lost: %v", err)
	}
	state, e := w.State(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(state.Sessions) != 1 || state.Sessions[0].FailureReason == nil || !strings.Contains(*state.Sessions[0].FailureReason, "Default/Preferences") {
		t.Errorf("saved failure lost repair guidance: %+v", state.Sessions)
	}
	if !strings.Contains(logs.String(), "unexpected end of JSON input") || strings.Contains(logs.String(), root) {
		t.Errorf("underlying error missing or workspace path exposed: %q", logs.String())
	}
	data, e := os.ReadFile(path)
	if e != nil || string(data) != original {
		t.Fatalf("invalid preferences changed: %s %v", data, e)
	}
}
