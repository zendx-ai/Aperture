package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"aperture/internal/api"
	"aperture/internal/browser"
	"aperture/internal/workspace"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// DataDir preserves Electron's existing macOS appUserData/workspace location.
func DataDir() (string, error) {
	if value := os.Getenv("APERTURE_DATA_DIR"); value != "" {
		return filepath.Abs(value)
	}
	if isPackagedApp() {
		if runtime.GOOS == "darwin" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			return filepath.Join(home, "Library", "Application Support", "aperture-browser", "workspace"), nil
		}
		config, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(config, "aperture-browser", "workspace"), nil
	}
	return filepath.Abs(".data")
}

func isPackagedApp() bool {
	exe, err := os.Executable()
	return err == nil && strings.Contains(exe, ".app"+string(filepath.Separator)+"Contents"+string(filepath.Separator)+"MacOS"+string(filepath.Separator))
}

func FindAssetDir() (string, error) {
	if value := os.Getenv("APERTURE_ASSET_DIR"); value != "" {
		return filepath.Abs(value)
	}
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	for _, dir := range []string{filepath.Join(filepath.Dir(exe), "..", "Resources", "dist"), filepath.Join(filepath.Dir(exe), "dist"), filepath.Join(cwd, "dist")} {
		if _, err := os.Stat(filepath.Join(dir, "index.html")); err == nil {
			return filepath.Abs(dir)
		}
	}
	return "", errors.New("Aperture UI assets are missing; build the interface before launching the desktop host")
}

func FindDockerDir() (string, error) {
	if value := os.Getenv("APERTURE_DOCKER_DIR"); value != "" {
		return filepath.Abs(value)
	}
	exe, _ := os.Executable()
	cwd, _ := os.Getwd()
	for _, dir := range []string{filepath.Join(filepath.Dir(exe), "..", "Resources", "docker"), filepath.Join(filepath.Dir(exe), "docker"), filepath.Join(cwd, "docker")} {
		if _, err := os.Stat(filepath.Join(dir, "Dockerfile")); err == nil {
			return filepath.Abs(dir)
		}
	}
	return "", errors.New("fingerprint worker build files are missing from this installation")
}

type Service struct {
	Server    *api.Server
	Workspace *workspace.Workspace
	URL       string
	cancel    context.CancelFunc
	closeOnce sync.Once
	closeErr  error
}

func StartService(parent context.Context, requireAssets bool) (*Service, error) {
	dataDir, err := DataDir()
	if err != nil {
		return nil, err
	}
	var assets string
	if requireAssets {
		assets, err = FindAssetDir()
		if err != nil {
			return nil, err
		}
	} else {
		assets, _ = FindAssetDir()
	}
	runtime := browser.New(dataDir)
	ws, err := workspace.New(dataDir, runtime)
	if err != nil {
		_ = runtime.Close()
		return nil, err
	}
	exe, _ := os.Executable()
	server, err := api.New(ws, api.Options{DataDir: dataDir, AssetDir: assets, MCPCommand: exe, MCPArgs: []string{"mcp"}})
	if err != nil {
		_ = ws.Close()
		return nil, err
	}
	port := 4318
	if text := os.Getenv("APERTURE_PORT"); text != "" {
		port, err = strconv.Atoi(text)
		if err != nil || port < 0 || port > 65535 {
			_ = server.Close()
			_ = ws.Close()
			return nil, fmt.Errorf("invalid APERTURE_PORT: %q", text)
		}
	}
	ctx, cancel := context.WithCancel(parent)
	endpoint, err := server.Listen(ctx, fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		cancel()
		_ = server.Close()
		_ = ws.Close()
		return nil, err
	}
	return &Service{Server: server, Workspace: ws, URL: endpoint, cancel: cancel}, nil
}

func (service *Service) Close() error {
	service.closeOnce.Do(func() {
		service.cancel()
		serverErr := service.Server.Close()
		workspaceErr := service.Workspace.Close()
		if serverErr != nil {
			service.closeErr = serverErr
		} else {
			service.closeErr = workspaceErr
		}
	})
	return service.closeErr
}

func Serve() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	service, err := StartService(ctx, false)
	if err != nil {
		return err
	}
	defer service.Close()
	fmt.Println(service.URL)
	<-ctx.Done()
	return nil
}

func Run() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	service, err := StartService(ctx, true)
	if err != nil {
		return err
	}
	app := application.New(application.Options{
		Name: "Aperture", Description: "A local browser workspace for people and agents",
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		OnShutdown: func() { _ = service.Close() },
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Aperture", Width: 1440, Height: 940, MinWidth: 860, MinHeight: 620,
		BackgroundColour: application.NewRGB(247, 248, 247), URL: service.URL,
		// The shell hosts the local trusted UI only; browsing sessions use separate Chromium processes.
		// Prevent source links from navigating this privileged window to a target page.
		JS: `document.addEventListener('click',event=>{const link=event.target.closest?.('a[href]');if(!link)return;const target=new URL(link.href,location.href);if(target.origin!==location.origin)event.preventDefault()},true);`,
	})
	if err := app.Run(); err != nil {
		_ = service.Close()
		return err
	}
	return nil
}
