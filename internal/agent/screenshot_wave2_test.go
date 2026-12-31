package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type image11Runtime struct {
	nilBaseRuntime
	domain.UnimplementedWave3Runtime
	png      []byte
	captures int
}

func (b *image11Runtime) Engines(context.Context) ([]domain.EngineStatus, error) {
	return []domain.EngineStatus{}, nil
}
func (b *image11Runtime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	return b.Info(ctx, in.SessionID)
}
func (b *image11Runtime) Info(context.Context, string) (domain.RuntimeSessionInfo, error) {
	return domain.RuntimeSessionInfo{Version: "fake", Pages: []domain.PageInfo{}}, nil
}
func (b *image11Runtime) Stop(context.Context, string) ([]domain.RuntimeArtifact, error) {
	return nil, nil
}
func (b *image11Runtime) Close() error { return nil }
func (b *image11Runtime) ProfileEngines(context.Context, map[string]domain.ProfileEngineRef) (map[string]domain.EngineAvailability, error) {
	return map[string]domain.EngineAvailability{}, nil
}
func (b *image11Runtime) Screenshot(context.Context, string) ([]byte, error) {
	b.captures++
	return b.png, nil
}

func TestMCPScreenshotImageFromOnePNGCapture(t *testing.T) {
	for _, size := range []image.Point{{X: 2000, Y: 1000}, {X: 120, Y: 240}} {
		t.Run(size.String(), func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, size.X, size.Y))
			for y := 0; y < size.Y; y++ {
				for x := 0; x < size.X; x++ {
					img.SetRGBA(x, y, color.RGBA{R: 200, G: 80, B: 30, A: 255})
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
			started, err := w.Execute(context.Background(), domain.Command{Type: "session.quick"}, domain.Principal{Kind: "human", ID: "local-user"})
			if err != nil {
				t.Fatal(err)
			}
			server, err := api.New(w, api.Options{DataDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			httpServer := httptest.NewServer(server.Handler())
			defer httpServer.Close()
			t.Setenv("APERTURE_URL", httpServer.URL)
			t.Setenv("APERTURE_TOKEN_FILE", "")
			t.Setenv("APERTURE_TOKEN", "")
			// The real API created its private default credential in this temporary directory.
			t.Setenv("APERTURE_TOKEN_FILE", dir+"/agent-token")
			client, err := NewClient(dir, "image-test", false)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx := context.Background()
			st, ct := mcp.NewInMemoryTransports()
			ss, err := NewMCPServer(client).Connect(ctx, st, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer ss.Close()
			peer := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
			cs, err := peer.Connect(ctx, ct, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_screenshot", Arguments: map[string]any{"sessionId": started.Data.Session.ID, "image": true}})
			if err != nil || result.IsError {
				t.Fatalf("screenshot: %v %#v", err, result)
			}
			var jpegContent *mcp.ImageContent
			for _, content := range result.Content {
				if v, ok := content.(*mcp.ImageContent); ok {
					jpegContent = v
				}
			}
			if jpegContent == nil || jpegContent.MIMEType != "image/jpeg" {
				t.Fatalf("no JPEG content: %#v", result.Content)
			}
			decoded, err := jpeg.Decode(bytes.NewReader(jpegContent.Data))
			if err != nil {
				t.Fatal(err)
			}
			want := size
			if size.X > 1568 {
				want = image.Pt(1568, 784)
			}
			if decoded.Bounds().Size() != want || b.captures != 1 {
				t.Fatalf("dimensions or capture count: %v %d", decoded.Bounds(), b.captures)
			}
			state, err := w.State(ctx)
			if err != nil || len(state.Artifacts) != 1 {
				t.Fatalf("artifact: %v %#v", err, state.Artifacts)
			}
			path, _, mime, err := w.ArtifactFile(state.Artifacts[0].ID)
			if err != nil || mime != "image/png" {
				t.Fatalf("PNG artifact: %v %s", err, mime)
			}
			stored, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(stored, encoded.Bytes()) {
				t.Fatal("PNG artifact did not retain the same capture")
			}
		})
	}
}

type upload11Runtime struct {
	*image11Runtime
	dir      string
	attached []byte
}

func (b *upload11Runtime) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.dir = in.UploadDir
	return b.image11Runtime.Launch(ctx, in)
}
func (b *upload11Runtime) Act(_ context.Context, _ string, a domain.BrowserAction, _ ...domain.InputPolicy) error {
	var err error
	b.attached, err = os.ReadFile(filepath.Join(b.dir, a.FileID))
	return err
}

func TestCLIUploadAndActThroughRealWorkspace(t *testing.T) {
	dir := t.TempDir()
	b := &upload11Runtime{image11Runtime: &image11Runtime{}}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	server, err := api.New(w, api.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	t.Setenv("APERTURE_URL", httpServer.URL)
	t.Setenv("APERTURE_TOKEN", "")
	t.Setenv("APERTURE_TOKEN_FILE", filepath.Join(dir, "agent-token"))
	t.Setenv("APERTURE_CLIENT", "upload-cli")
	var out bytes.Buffer
	if err = RunCLI(context.Background(), dir, []string{"quick"}, &out); err != nil {
		t.Fatal(err)
	}
	var started struct {
		Session domain.Session `json:"session"`
	}
	if err = json.Unmarshal(out.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "attachment.txt")
	payload := []byte("CLI attachment 中文")
	if err = os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err = RunCLI(context.Background(), dir, []string{"upload", path}, &out); err != nil {
		t.Fatal(err)
	}
	var uploaded uploadResult
	if err = json.Unmarshal(out.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	action, err := json.Marshal(domain.BrowserAction{Type: "upload", Selector: "input[type=file]", FileID: uploaded.FileID})
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err = RunCLI(context.Background(), dir, []string{"act", started.Session.ID, string(action)}, &out); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b.attached, payload) {
		t.Fatalf("browser boundary did not receive uploaded bytes: %q", b.attached)
	}
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Operations) != 1 || state.Operations[0].Status != "succeeded" {
		t.Fatalf("upload operation: %#v", state.Operations)
	}
}
