package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"aperture/internal/api"
	"aperture/internal/launch"
	"aperture/internal/theme"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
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

func startService(requireAssets bool, openExternal func(string) error) (*launch.Service, error) {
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
	dockerDir, _ := FindDockerDir()
	port, err := launch.Port()
	if err != nil {
		return nil, err
	}
	return launch.Start(api.Options{DataDir: dataDir, AssetDir: assets, DockerDir: dockerDir, OpenExternal: openExternal}, port)
}

func Serve() error {
	service, err := startService(false, nil)
	if err != nil {
		return err
	}
	return launch.ServeUntilSignal(service)
}

func Run() error {
	dataDir, err := DataDir()
	if err != nil {
		return err
	}
	var service *launch.Service
	var window *application.WebviewWindow
	notificationContext, cancelNotifications := context.WithCancel(context.Background())
	defer cancelNotifications()
	app := application.New(application.Options{
		Name: "Aperture", Description: "A local browser workspace for people and agents",
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{UniqueID: instanceID(dataDir), OnSecondInstanceLaunch: func(application.SecondInstanceData) {
			if window != nil {
				window.Restore()
				window.Focus()
			}
		}, ExitCode: 0},
		OnShutdown: func() {
			cancelNotifications()
			if service != nil {
				_ = service.Close()
			}
		},
	})
	var notificationBridge *NotificationBridge
	registerNotifications(notificationBundleIdentifier(), func(native *notifications.NotificationService) {
		notificationBridge = &NotificationBridge{native: native}
		app.RegisterService(application.NewService(notificationBridge))
		native.OnNotificationResponse(func(result notifications.NotificationResult) {
			if result.Error != nil {
				log.Print("desktop notification response failed")
				return
			}
			id, ok := result.Response.UserInfo["attentionId"].(string)
			if !ok || window == nil {
				return
			}
			window.Restore()
			window.Focus()
			encoded, _ := json.Marshal(id)
			window.ExecJS("sessionStorage.setItem('aperture.attention'," + string(encoded) + ");window.dispatchEvent(new CustomEvent('aperture:attention',{detail:" + string(encoded) + "}));")
		})
	})
	service, err = startService(true, openExternal(app.Browser.OpenURL))
	if err != nil {
		return showStartupError(app, err)
	}
	if err = installNavigationBoundary(service.URL); err != nil {
		return showStartupError(app, errors.Join(err, service.Close()))
	}
	shellJS := desktopLinkInterceptor
	if notificationBridge != nil {
		shellJS += desktopNotificationBridge
	}
	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "Aperture", Width: 1440, Height: 940, MinWidth: 860, MinHeight: 620,
		BackgroundColour: application.NewRGB(theme.CanvasRGB()), URL: service.Server.LaunchURL(service.URL),
		AllowSimpleEventEmit: notificationBridge != nil,
		// The shell hosts the local trusted UI only; browsing sessions use separate Chromium processes.
		// Profile controls handle their own links; other external links use the OS browser.
		JS: shellJS,
	})
	if notificationBridge != nil {
		installNotificationPermissionHandlers(app, window, notificationBridge)
		focusChanges := make(chan struct{}, 1)
		for _, event := range []events.WindowEventType{events.Common.WindowFocus, events.Common.WindowLostFocus} {
			window.OnWindowEvent(event, func(*application.WindowEvent) {
				select {
				case focusChanges <- struct{}{}:
				default:
				}
			})
		}
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			eventWake, stopWake := service.Workspace.SubscribeAttentionWake()
			go func() {
				defer stopWake()
				pollAttention(notificationContext, service.Workspace.AttentionIDs, window.IsFocused, notificationBridge, focusChanges, eventWake)
			}()
		})
	}
	if err := app.Run(); err != nil {
		return errors.Join(err, service.Close())
	}
	return service.Close()
}

// openExternal reports a failed handoff to the OS browser. Wails' macOS
// opener starts `open` without waiting for its exit status.
func openExternal(fallback func(string) error) func(string) error {
	if runtime.GOOS != "darwin" {
		return fallback
	}
	return func(target string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "open", target).Run()
	}
}

func instanceID(dataDir string) string {
	canonical := filepath.Clean(dataDir)
	ancestor := canonical
	suffix := []string{}
	for {
		if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
			canonical = resolved
			for i := len(suffix) - 1; i >= 0; i-- {
				canonical = filepath.Join(canonical, suffix[i])
			}
			break
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			break
		}
		suffix = append(suffix, filepath.Base(ancestor))
		ancestor = parent
	}
	sum := sha256.Sum256([]byte(canonical))
	return "app.aperture.browser." + hex.EncodeToString(sum[:16])
}

func showStartupError(app *application.App, startErr error) error {
	message := startErr.Error()
	page := `<!doctype html><html><head><meta charset="utf-8"><title>Aperture could not start</title><style>` + theme.CSS() + `
body{font:15px/1.6 -apple-system,BlinkMacSystemFont,sans-serif;background:var(--canvas);color:var(--ink);padding:36px}h1{font-size:23px;margin:0 0 14px}p{max-width:580px;white-space:pre-wrap}</style></head><body><h1>Aperture could not start</h1><p>` + html.EscapeString(message) + `</p></body></html>`
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{Title: "Aperture could not start", Width: 680, Height: 280, MinWidth: 480, MinHeight: 220, BackgroundColour: application.NewRGB(theme.CanvasRGB()), HTML: page})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		dialog := app.Dialog.Error().SetTitle("Aperture could not start").SetMessage(message).AttachToWindow(window)
		dialog.AddButton("Close").OnClick(func() { app.Quit() })
		dialog.Show()
	})
	if err := app.Run(); err != nil {
		return errors.Join(startErr, err)
	}
	return startErr
}

const desktopLinkInterceptor = `document.addEventListener('click',event=>{const link=event.target instanceof Element?event.target.closest('a[href]'):null;if(!link||link.closest('[data-open-in-profile]'))return;let target;try{target=new URL(link.href,location.href)}catch{return}if(target.origin===location.origin)return;event.preventDefault();if(target.protocol!=='http:'&&target.protocol!=='https:')return;void fetch('/api/open-external',{method:'POST',credentials:'include',headers:{'Content-Type':'application/json'},body:JSON.stringify({url:target.href})}).then(response=>{if(!response.ok)throw new Error('open failed')}).catch(()=>window.dispatchEvent(new CustomEvent('aperture:notice',{detail:'The link could not be opened in your browser.'})))},true);`
