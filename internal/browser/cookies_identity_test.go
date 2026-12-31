package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
)

func TestMaintenanceSessionCookiesRoundTripAndReplaceRollback(t *testing.T) {
	requireNativeChrome(t)

	root1 := t.TempDir()
	prepareTestDirectories(t, root1)
	r := testRuntime(t, root1)
	defer r.Close()

	// Step 1: Launch maintenance session on stopped profile A (headless, no start URL) and seed cookies.
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	maintA := "maint-seed-a"
	inA := sessionLaunch(root1, maintA, domain.Profile{
		ID:       "prof-a",
		Engine:   "chromium",
		StartURL: "http://127.0.0.1:1/should-not-open",
		Viewport: domain.Viewport{Width: 1280, Height: 720},
		Timezone: "UTC",
		Locale:   "en-US",
	})
	inA.Purpose = domain.LaunchMaintenance
	infoA, err := r.Launch(ctx, inA)
	if err != nil {
		t.Fatal(err)
	}
	// Maintenance session must not navigate to StartURL!
	for _, p := range infoA.Pages {
		if strings.Contains(p.URL, "should-not-open") {
			t.Fatalf("maintenance session navigated to StartURL: %+v", infoA.Pages)
		}
	}

	exp := float64(time.Now().Add(24 * time.Hour).Unix())
	wantCookies := []domain.Cookie{
		{
			Name:     "session_tok",
			Value:    "abc123",
			Domain:   "example.test",
			Path:     "/",
			Expires:  &exp,
			HTTPOnly: true,
			Secure:   true,
			SameSite: "Lax",
		},
		{
			Name:    "prefs",
			Value:   "dark",
			Domain:  "example.test",
			Path:    "/settings",
			Expires: &exp,
		},
	}
	outcomes, err := r.SetCookies(ctx, maintA, wantCookies)
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 2 || outcomes[0].Status != "applied" || outcomes[1].Status != "applied" {
		t.Fatalf("expected both cookies applied, got %+v", outcomes)
	}
	if _, err := r.Stop(ctx, maintA); err != nil {
		t.Fatal(err)
	}

	// Step 2: Re-open profile A in maintenance session and verify cookies persisted on disk!
	maintRead := "maint-read-a"
	inRead := sessionLaunch(root1, maintRead, domain.Profile{
		ID:       "prof-a",
		Engine:   "chromium",
		Viewport: domain.Viewport{Width: 1280, Height: 720},
		Timezone: "UTC",
		Locale:   "en-US",
	})
	inRead.DataDir = inA.DataDir
	inRead.Purpose = domain.LaunchMaintenance
	if _, err := r.Launch(ctx, inRead); err != nil {
		t.Fatal(err)
	}
	exported, err := r.Cookies(ctx, maintRead)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Stop(ctx, maintRead); err != nil {
		t.Fatal(err)
	}
	if len(exported) != 2 {
		t.Fatalf("expected 2 persisted cookies on maintenance reload, got %+v", exported)
	}

	// Step 3: Import exported cookies into a second stopped profile B.
	root2 := t.TempDir()
	prepareTestDirectories(t, root2)
	maintB := "maint-import-b"
	inB := sessionLaunch(root2, maintB, domain.Profile{
		ID:       "prof-b",
		Engine:   "chromium",
		Viewport: domain.Viewport{Width: 1280, Height: 720},
		Timezone: "UTC",
		Locale:   "en-US",
	})
	inB.Purpose = domain.LaunchMaintenance
	if _, err := r.Launch(ctx, inB); err != nil {
		t.Fatal(err)
	}
	bOut, err := r.SetCookies(ctx, maintB, exported)
	if err != nil || len(bOut) != 2 || bOut[0].Status != "applied" || bOut[1].Status != "applied" {
		t.Fatalf("import to profile B failed: out=%+v err=%v", bOut, err)
	}
	gotB, err := r.Cookies(ctx, maintB)
	if err != nil || len(gotB) != 2 {
		t.Fatalf("profile B cookies mismatch: %+v, %v", gotB, err)
	}

	// Verify SetCookies rejects invalid cookie explicitly without panic!
	badOutcomes, err := r.SetCookies(ctx, maintB, []domain.Cookie{{Name: "", Domain: "example.test"}})
	if err != nil || len(badOutcomes) != 1 || badOutcomes[0].Status != "failed" {
		t.Fatalf("expected explicit failed outcome for invalid cookie, got %+v err=%v", badOutcomes, err)
	}
	if _, err := r.Stop(ctx, maintB); err != nil {
		t.Fatal(err)
	}
}

func TestLiveHeadlessIdentityReport(t *testing.T) {
	requireNativeChrome(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><title>Identity Live</title><h1>Ready</h1>`)
	}))
	defer srv.Close()

	root := t.TempDir()
	prepareTestDirectories(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	const id = "identity-live"
	r, _, err := startSession(t, root, ctx, id, domain.Profile{
		ID:       "prof-id",
		Engine:   "chromium",
		Locale:   "de-DE",
		Timezone: "Asia/Tokyo",
		Viewport: domain.Viewport{Width: 1280, Height: 720},
		StartURL: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}

	rep, err := r.Identity(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rep.UserAgent.Value, "Headless") {
		t.Fatalf("expected normalized non-Headless UA, got %q", rep.UserAgent.Value)
	}
	if rep.ClientHints != nil {
		for _, b := range rep.ClientHints.Value.Brands {
			if strings.Contains(b, "Headless") {
				t.Fatalf("expected normalized client hint brand, got %q", b)
			}
		}
	}
	if rep.Timezone.Value != "Asia/Tokyo" || rep.Timezone.Source != "observed" {
		t.Fatalf("expected observed timezone Asia/Tokyo, got %+v", rep.Timezone)
	}
	if !strings.HasPrefix(rep.Language.Value, "de-DE") || rep.Language.Source != "observed" {
		t.Fatalf("expected observed language de-DE, got %+v", rep.Language)
	}
	if rep.Screen == nil || strings.HasPrefix(rep.Screen.Value, "800x600") {
		t.Fatalf("expected non-800x600 screen, got %+v", rep.Screen)
	}
	if rep.WebGLRenderer.Value == "" {
		t.Fatalf("expected observed WebGL renderer, got %+v", rep.WebGLRenderer)
	}
	if rep.StealthAudit == nil || len(rep.StealthAudit.Checks) == 0 || rep.StealthAudit.Summary == "" {
		t.Fatalf("expected live stealth audit with checks and summary, got %+v", rep.StealthAudit)
	}
	t.Logf("stealth audit: %s", rep.StealthAudit.Summary)
	for _, check := range rep.StealthAudit.Checks {
		if check.Status != domain.StealthPass {
			t.Logf("stealth %s: %s — %s", check.Status, check.ID, check.Observed)
		}
	}
	if strings.Contains(rep.StealthAudit.Summary, "failed") {
		t.Fatalf("headless live identity reported stealth failures: %q checks=%+v", rep.StealthAudit.Summary, rep.StealthAudit.Checks)
	}
	stealth := map[string]domain.StealthCheck{}
	for _, check := range rep.StealthAudit.Checks {
		stealth[check.ID] = check
	}
	for _, id := range []string{"webdriver", "ua_headless", "canvas_repeatability", "language", "timezone"} {
		if check, ok := stealth[id]; !ok || check.Status != domain.StealthPass {
			t.Errorf("expected live stealth check %s to pass, got %+v", id, check)
		}
	}
	if _, e := os.Stat(filepath.Join(root, "profiles", "prof-id")); e != nil && !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
