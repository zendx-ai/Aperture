package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/agent"
	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestScopedLaunchRedirectPrivacyThroughCLI(t *testing.T) {
	const privateTitle = "fixture-excluded-title"
	excluded := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/fixture-subresource" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		fmt.Fprintf(w, `<!doctype html><title>%s</title><p>Human review fixture.</p><img src="/fixture-subresource">
			<script>console.info(document.title,location.href);throw new Error("fixture-excluded-exception")</script>`, privateTitle)
	}))
	defer excluded.Close()
	destination := excluded.URL + "/fixture-excluded-path?token=fixture-excluded-query#fixture-excluded-fragment"
	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, destination, http.StatusFound)
	}))
	defer allowed.Close()

	for _, form := range []string{"quick", "start"} {
		t.Run(form, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
			defer cancel()
			ws, dir := chromiumCLIWorkspace(t, ctx, "run")
			human := domain.Principal{Kind: "human", ID: "scope-reviewer"}
			assertPrivate := func(surface string, payload []byte) {
				t.Helper()
				if bytes.Contains(payload, []byte("fixture-excluded-")) {
					t.Errorf("%s exposed metadata from the excluded document", surface)
				}
			}
			cli := func(args ...string) []byte {
				t.Helper()
				var out bytes.Buffer
				if err := agent.RunCLI(ctx, dir, args, &out); err != nil {
					t.Fatalf("%s: %v", args[0], err)
				}
				return out.Bytes()
			}
			startArg := allowed.URL + "/redirect"
			if form == "start" {
				input, err := json.Marshal(domain.ProfileInput{
					Name: new("Scoped startup fixture"), Engine: new(domain.EngineKind("chromium")), StartURL: &startArg,
				})
				if err != nil {
					t.Fatal(err)
				}
				profile, err := ws.Execute(ctx, domain.Command{Type: "profile.create", Input: input}, human)
				if err != nil {
					t.Fatal(err)
				}
				startArg = profile.Data.Profile.ID
			}
			result := cli(form, startArg, "--display", "headless", "--allowed-origin", allowed.URL, "--console-capture")
			assertPrivate("launch reply", result)
			var started domain.CommandData
			if err := json.Unmarshal(result, &started); err != nil || started.Session == nil {
				t.Fatalf("invalid launch reply: %v", err)
			}
			session := started.Session
			if started.Lease != nil || session.Owner != nil || session.Generation != 2 || session.Status != "running" || session.Control != "attention" {
				t.Fatal("redirect did not revoke the launch grant into running attention")
			}
			if len(session.Pages) != 0 || session.ActivePageID != nil {
				t.Error("launch reply retained the excluded tab")
			}
			wantReason := "The browser reached a destination outside the allowed origins (" + excluded.URL + "). Inspect the session before resuming."
			if session.AttentionReason == nil || *session.AttentionReason != wantReason {
				t.Error("launch reply lost the origin-only attention reason")
			}

			stateJSON := cli("state")
			assertPrivate("CLI state", stateJSON)
			if !bytes.Contains(stateJSON, []byte(wantReason)) {
				t.Error("CLI state lost the origin-only attention reason")
			}
			network := cli("network", session.ID)
			assertPrivate("CLI network history", network)
			for {
				console := cli("console", session.ID)
				assertPrivate("CLI console and exception history", console)
				if bytes.Contains(console, []byte("[redacted console message]")) && bytes.Contains(console, []byte("[redacted exception]")) {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("missing redacted console or exception diagnostic")
				case <-time.After(50 * time.Millisecond):
				}
			}
			if !bytes.Contains(network, []byte("[redacted URL]")) {
				t.Error("network history lost the redacted document entry")
			}
			if !bytes.Contains(network, []byte(allowed.URL+"/redirect")) ||
				!bytes.Contains(network, []byte(excluded.URL+"/fixture-subresource")) {
				t.Error("network history lost approved or subresource entries")
			}
			var observed bytes.Buffer
			err := agent.RunCLI(ctx, dir, []string{"observe", session.ID}, &observed)
			if err == nil || !strings.HasPrefix(err.Error(), "scope_violation:") {
				t.Fatal("observe did not enforce the session scope")
			}
			assertPrivate("observe error", []byte(err.Error()))

			humanState, err := ws.StateFor(ctx, human)
			if err != nil {
				t.Fatal(err)
			}
			humanCanReview := false
			for _, item := range humanState.Sessions {
				if item.ID == session.ID && item.ActivePageID != nil && len(item.Pages) == 1 &&
					item.Pages[0].URL == destination && item.Pages[0].Title == privateTitle {
					humanCanReview = true
				}
			}
			if !humanCanReview {
				t.Fatal("human state could not review the live excluded document")
			}
			if preview, err := ws.Preview(ctx, session.ID, human); err != nil || len(preview) == 0 {
				t.Fatalf("human preview failed: %v", err)
			}

			db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var stored []byte
			if err := db.QueryRowContext(ctx, "SELECT data FROM sessions WHERE id = ?", session.ID).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			assertPrivate("stored session snapshot", stored)

			if err := ws.Close(); err != nil {
				t.Fatal(err)
			}
			reloaded, err := workspace.New(dir, browser.New(dir))
			if err != nil {
				t.Fatal(err)
			}
			defer reloaded.Close()
			state, err := reloaded.State(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range state.Sessions {
				if item.ID == session.ID {
					data, err := json.Marshal(item)
					if err != nil {
						t.Fatal(err)
					}
					assertPrivate("reloaded workspace state", data)
					return
				}
			}
			t.Fatal("reloaded workspace did not retain the stopped session")
		})
	}
}
