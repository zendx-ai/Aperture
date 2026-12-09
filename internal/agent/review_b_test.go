package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type earlyUploadTransport struct {
	status int
	before func()
}

func TestReviewBScreenshotDownscaleAveragesStripes(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 3136, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 3136; x++ {
			if x%2 == 1 {
				img.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	b := &image11Runtime{png: encoded.Bytes()}
	dir := t.TempDir()
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	started, err := w.Execute(t.Context(), domain.Command{Type: "session.quick"}, domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()
	t.Setenv("APERTURE_URL", httpSrv.URL)
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
	t.Setenv("APERTURE_TOKEN", "")
	client, err := NewClient(dir, "image", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	r, err := client.Send(t.Context(), domain.Command{Type: "session.screenshot", SessionID: started.Data.Session.ID, Image: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(r.Data.Image.Data))
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []int{0, 32, 1567} {
		gray := color.GrayModel.Convert(decoded.At(x, 0)).(color.Gray).Y
		if gray < 120 || gray > 136 {
			t.Fatalf("downscale aliases stripes at %d: gray=%d", x, gray)
		}
	}
}

func TestReviewBScreenshotRejectsBeyondSupportedViewport(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewGray(image.Rect(0, 0, 7681, 1))); err != nil {
		t.Fatal(err)
	}
	b := &image11Runtime{png: encoded.Bytes()}
	w, err := workspace.New(t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	human := domain.Principal{Kind: "human", ID: "local-user"}
	started, err := w.Execute(t.Context(), domain.Command{Type: "session.quick"}, human)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(t.Context(), domain.Command{Type: "session.screenshot", SessionID: started.Data.Session.ID, Image: new(true)}, human)
	var coded interface{ CodeValue() string }
	if !errors.As(err, &coded) || coded.CodeValue() != "invalid_image" {
		t.Fatalf("oversized screenshot admitted: %v", err)
	}
}

func (tr earlyUploadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if tr.before != nil {
		tr.before()
	}
	return &http.Response{StatusCode: tr.status, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: req}, nil
}

func TestReviewBUploadEarlyRejection(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/whoami" {
					json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
					return
				}
				json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: 1, Token: "grant"}}})
			}))
			defer api.Close()
			t.Setenv("APERTURE_URL", api.URL)
			t.Setenv("APERTURE_TOKEN", "token")
			dir := t.TempDir()
			client, err := NewClient(dir, "client", true)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if _, err = client.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "file.txt")
			if err = os.WriteFile(path, []byte("attachment"), 0600); err != nil {
				t.Fatal(err)
			}
			client.http = &http.Client{Transport: earlyUploadTransport{status: status}}
			_, err = client.Upload(t.Context(), path)
			if err == nil || strings.Contains(err.Error(), "closed pipe") || !strings.Contains(err.Error(), map[int]string{401: "Reconnect", 403: "403"}[status]) {
				t.Fatalf("HTTP rejection lost: %v", err)
			}
			grantPath := filepath.Join(dir, "clients", "credential", "636c69656e74.json")
			data, readErr := os.ReadFile(grantPath)
			if status == 401 && readErr == nil && strings.Contains(string(data), "grant") {
				t.Fatalf("401 kept rejected grant: %s", data)
			}
			if status == 403 && readErr != nil {
				t.Fatalf("403 purged grant: %v", readErr)
			}
		})
	}
}

func TestReviewBUpload401PreservesReissuedFingerprint(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/whoami" {
			json.NewEncoder(w).Encode(domain.CredentialInfo{CredentialID: "credential"})
			return
		}
		generation := 1
		if r.Header.Get("Authorization") == "Bearer replacement-token" {
			generation = 2
		}
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Lease: &domain.Lease{SessionID: "session", Owner: "client", Generation: generation, Token: fmt.Sprintf("grant-%d", generation)}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "rejected-token")
	dir := t.TempDir()
	stale, err := NewClient(dir, "client", true)
	if err != nil {
		t.Fatal(err)
	}
	defer stale.Close()
	if _, err = stale.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "file.txt")
	if err = os.WriteFile(path, []byte("attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	stale.http = &http.Client{Transport: earlyUploadTransport{status: 401, before: func() {
		t.Setenv("APERTURE_TOKEN", "replacement-token")
		current, err := NewClient(dir, "client", true)
		if err != nil {
			t.Fatal(err)
		}
		defer current.Close()
		if _, err = current.Send(t.Context(), domain.Command{Type: "session.acquire", SessionID: "session"}); err != nil {
			t.Fatal(err)
		}
	}}}
	if _, err = stale.Upload(t.Context(), path); err == nil {
		t.Fatal("401 accepted")
	}
	data, err := os.ReadFile(filepath.Join(dir, "clients", "credential", "636c69656e74.json"))
	if err != nil || !strings.Contains(string(data), "grant-2") {
		t.Fatalf("delayed upload 401 purged replacement grant: %s %v", data, err)
	}
}

func TestReviewBImageScreenshotKeepsRecoveryMetadata(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(domain.CommandResult{Data: domain.CommandData{Image: &domain.ScreenshotImage{Data: []byte("jpeg"), MIMEType: "image/jpeg", Width: 1, Height: 1}}})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "token")
	client, err := NewClient(t.TempDir(), "client", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.recoveryNotices = []string{"session: control_busy"}
	client.queueResumeNotes("session", []domain.ResumeNote{{ID: "note", Note: "Signed in", ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)}})
	_, peer := grantMCPPeer(t, client)
	r, err := peer.CallTool(context.Background(), &mcp.CallToolParams{Name: "aperture_screenshot", Arguments: map[string]any{"sessionId": "session", "image": true}})
	if err != nil || r.IsError {
		t.Fatalf("screenshot: %v %+v", err, r)
	}
	text := r.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "recoveryNotices") || !strings.Contains(text, "Signed in") {
		t.Fatalf("recovery metadata lost: %s", text)
	}
}
