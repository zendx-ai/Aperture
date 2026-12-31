package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
)

const fingerprintVersion = "150.0.7871.186"
const fingerprintImage = "aperture/fingerprint:" + fingerprintVersion
const fingerprintDigest = "48eff860053efd9ad498d51370f0a1f59f983df39c02a72ad2a8682cdead4055"
const fingerprintInputOrigin = "x11-corner-v2-relay2"

// Fingerprint launches contend for Docker/CDP readiness resources across
// independent workspace processes on the same host. Serialize the launch and
// CDP-attach stage with both an in-process channel and an OS file lock;
// running workers proceed in parallel once CDP is attached.
var fingerprintLaunchQueue = make(chan struct{}, 1)

func acquireFingerprintLaunch(ctx context.Context) (func(), error) {
	select {
	case fingerprintLaunchQueue <- struct{}{}:
	case <-ctx.Done():
		return nil, failureStage("ENGINE_LAUNCH_FAILED", "Timed out waiting in the fingerprint launch queue.", "queue")
	}
	releaseFile, err := acquireCrossProcessLaunchLock(ctx, fingerprintLaunchLockPath())
	if err != nil {
		<-fingerprintLaunchQueue
		return nil, err
	}
	return func() {
		releaseFile()
		<-fingerprintLaunchQueue
	}, nil
}

type availability struct {
	available bool
	reason    string
}

func dockerBinary() string {
	if path, e := exec.LookPath("docker"); e == nil {
		return path
	}
	for _, path := range []string{"/usr/local/bin/docker", "/opt/homebrew/bin/docker", "/Applications/Docker.app/Contents/Resources/bin/docker"} {
		if st, e := os.Stat(path); e == nil && !st.IsDir() {
			return path
		}
	}
	return ""
}
func docker(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	path := dockerBinary()
	if path == "" {
		return "", errors.New("Docker CLI is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	out, e := cmd.CombinedOutput()
	if len(out) > 2<<20 {
		out = out[:2<<20]
	}
	return strings.TrimSpace(string(out)), e
}
func fingerprintAvailability(ctx context.Context) availability {
	var out string
	var e error
	for attempt := 0; attempt < 2; attempt++ {
		out, e = docker(ctx, 6*time.Second, "image", "inspect", fingerprintImage, "--format", `{{index .Config.Labels "io.aperture.engine.sha256"}}:{{index .Config.Labels "io.aperture.input.origin"}}`)
		if e == nil || ctx.Err() != nil || strings.Contains(strings.ToLower(out), "no such image") {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if e != nil {
		return availability{reason: "Start Docker Desktop, then run aperture setup-fingerprint."}
	}
	if out != fingerprintDigest+":"+fingerprintInputOrigin {
		return availability{reason: "The worker image needs the current engine and pointer initialization. Run aperture setup-fingerprint."}
	}
	return availability{available: true}
}
func containerName(id string) string { return "aperture-session-" + sha256Hex([]byte(id))[:24] }

func workerDockerArgs(in domain.RuntimeLaunch) []string {
	name := containerName(in.SessionID)
	uploads := sessionUploadDirectory(in.UploadDir, in.SessionID)
	downloads := downloadDirectory(in)
	args := []string{"run", "--detach", "--rm", "--init", "--user", strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()), "--name", name, "--label", "io.aperture.session=" + in.SessionID, "--label", "io.aperture.managed=true", "--platform", "linux/amd64", "--memory", "1536m", "--cpus", "2", "--shm-size", "512m", "--pids-limit", "256", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--read-only", "--tmpfs", "/tmp:rw,size=512m,mode=1777", "--publish", "127.0.0.1::9222", "--mount", "type=bind,source=" + in.DataDir + ",target=/profile", "--mount", "type=bind,source=" + uploads + ",target=/uploads,readonly", "--env", "APERTURE_SEED=" + strconv.Itoa(in.Profile.Seed), "--env", "APERTURE_LOCALE=" + in.Profile.Locale, "--env", "APERTURE_TIMEZONE=" + in.Profile.Timezone, "--env", "APERTURE_WIDTH=" + strconv.Itoa(in.Profile.Viewport.Width), "--env", "APERTURE_HEIGHT=" + strconv.Itoa(in.Profile.Viewport.Height)}
	args = append(args, "--mount", "type=bind,source="+downloads+",target=/downloads")
	if in.Proxy != nil {
		args = append(args,
			"--env", "APERTURE_PROXY_REQUIRED=1",
			"--mount", "type=bind,source="+sessionProxyDirectory(in.UploadDir, in.SessionID)+",target=/run/aperture-proxy",
		)
	}
	if runtime.GOOS == "linux" {
		args = append(args, "--add-host", "host.docker.internal:host-gateway")
	}
	return append(args, fingerprintImage)
}

// launchWorker calls spawning immediately before `docker run`; earlier
// rejections (no Docker, missing image, bad paths) create nothing to clean up.
func launchWorker(ctx context.Context, in domain.RuntimeLaunch, spawning func()) (*rod.Browser, *coordinatorTransport, error) {
	releaseQueue, queueErr := acquireFingerprintLaunch(ctx)
	if queueErr != nil {
		return nil, nil, queueErr
	}
	defer releaseQueue()
	if a := fingerprintAvailability(ctx); !a.available {
		return nil, nil, failureStage("ENGINE_UNAVAILABLE", a.reason, "availability")
	}
	for _, path := range []string{in.DataDir, in.UploadDir, in.ArtifactDir} {
		if strings.Contains(path, ",") {
			return nil, nil, failureStage("ENGINE_LAUNCH_FAILED", "Docker profile and upload paths cannot contain commas.", "prepare")
		}
	}
	name := containerName(in.SessionID)
	if e := os.MkdirAll(downloadDirectory(in), 0700); e != nil {
		return nil, nil, failureStage("engine_launch_failed", "The private download directory could not be prepared.", "prepare")
	}
	if e := os.MkdirAll(sessionUploadDirectory(in.UploadDir, in.SessionID), 0700); e != nil {
		return nil, nil, failureStage("ENGINE_LAUNCH_FAILED", "The session upload staging directory could not be prepared.", "prepare")
	}
	if in.Proxy != nil {
		if err := prepareWorkerProxyConfig(in); err != nil {
			return nil, nil, err
		}
		defer func() {
			_ = os.RemoveAll(sessionProxyDirectory(in.UploadDir, in.SessionID))
		}()
	}
	args := workerDockerArgs(in)
	spawning()
	var lastErr error
	const maxLaunchAttempts = 2
	for attempt := 0; attempt < maxLaunchAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(400 * time.Millisecond):
			}
		}
		b, transport, err := startWorkerAttempt(ctx, in.SessionID, name, args)
		if err == nil {
			return b, transport, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, nil, err
		}
		_ = cleanupWorker(context.Background(), in.SessionID)
	}
	return nil, nil, lastErr
}

func startWorkerAttempt(ctx context.Context, sessionID, name string, args []string) (*rod.Browser, *coordinatorTransport, error) {
	if _, e := docker(ctx, 30*time.Second, args...); e != nil {
		return nil, nil, failureStage("ENGINE_LAUNCH_FAILED", "The fingerprint worker could not start. Check Docker resources and image setup.", "container_start")
	}
	port, e := docker(ctx, 15*time.Second, "inspect", name, "--format", `{{(index (index .NetworkSettings.Ports "9222/tcp") 0).HostPort}}`)
	if e != nil {
		_ = cleanupWorker(context.Background(), sessionID)
		return nil, nil, failureStage("ENGINE_LAUNCH_FAILED", "The fingerprint worker has no CDP port.", "cdp_port")
	}
	endpoint := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: 700 * time.Millisecond}
	var b *rod.Browser
	var transport *coordinatorTransport
	for attempt := 0; attempt < 120; attempt++ {
		select {
		case <-ctx.Done():
			_ = cleanupWorker(context.Background(), sessionID)
			return nil, nil, ctx.Err()
		default:
		}
		res, err := client.Get(endpoint + "/json/version")
		if err == nil {
			var v struct {
				WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
			}
			_ = json.NewDecoder(res.Body).Decode(&v)
			_ = res.Body.Close()
			if res.StatusCode == 200 && v.WebSocketDebuggerURL != "" {
				u, e := url.Parse(v.WebSocketDebuggerURL)
				if e == nil {
					u.Host = "127.0.0.1:" + port
					b, transport, e = connectCoordinatedBrowser(u.String())
					if e == nil {
						return b, transport, nil
					}
				}
			}
		}
		if attempt%10 == 0 {
			out, _ := docker(ctx, 2*time.Second, "inspect", name, "--format", "{{.State.Running}}")
			if out != "true" {
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	_ = cleanupWorker(context.Background(), sessionID)
	return nil, nil, failureStage("ENGINE_LAUNCH_FAILED", "The fingerprint worker did not become ready. Check Docker resources and rebuild with aperture setup-fingerprint.", "cdp_attach")
}

func prepareWorkerProxyConfig(in domain.RuntimeLaunch) error {
	if in.Proxy == nil {
		return nil
	}
	if err := validateProxy(in.Profile.Engine, in.Proxy); err != nil {
		return err
	}
	dir := sessionProxyDirectory(in.UploadDir, in.SessionID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return failure("PROXY_ERROR", "Worker proxy configuration directory could not be prepared.")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return failure("PROXY_ERROR", "Worker proxy configuration permissions could not be secured.")
	}
	payload := struct {
		Server   string `json:"server"`
		Username string `json:"username"`
		Password string `json:"password"`
	}{
		Server:   strings.TrimSuffix(workerURL(in.Proxy.Server), "/"),
		Username: in.Proxy.Username,
		Password: in.Proxy.Password,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return failure("PROXY_ERROR", "Worker proxy configuration could not be encoded.")
	}
	defer clear(raw)
	if err := domain.WritePrivateFile(filepath.Join(dir, "proxy.json"), raw); err != nil {
		return failure("PROXY_ERROR", "Worker proxy configuration could not be staged.")
	}
	return nil
}
func workerInspect(ctx context.Context, name string) (id, session string, running bool, exists bool, err error) {
	out, e := docker(ctx, 4*time.Second, "inspect", name, "--format", `{"id":{{json .Id}},"session":{{json (index .Config.Labels "io.aperture.session")}},"running":{{json .State.Running}}}`)
	if e != nil {
		if strings.Contains(strings.ToLower(out), "no such object") || strings.Contains(strings.ToLower(out), "no such container") {
			return "", "", false, false, nil
		}
		return "", "", false, false, failure("CLEANUP_UNCONFIRMED", "Docker did not confirm the worker state. Retry stop when Docker is available.")
	}
	var v struct {
		ID      string `json:"id"`
		Session string `json:"session"`
		Running bool   `json:"running"`
	}
	if e = json.Unmarshal([]byte(out), &v); e != nil || v.ID == "" {
		return "", "", false, false, failure("CLEANUP_UNCONFIRMED", "Docker worker state was invalid.")
	}
	return v.ID, v.Session, v.Running, true, nil
}
func waitWorkerExit(ctx context.Context, sessionID string, maxWait time.Duration) {
	deadline := time.Now().Add(maxWait)
	for {
		_, _, running, exists, err := workerInspect(ctx, containerName(sessionID))
		if err != nil || !exists || !running || time.Now().After(deadline) || ctx.Err() != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func cleanupWorker(ctx context.Context, sessionID string) error {
	id, owner, running, exists, e := workerInspect(ctx, containerName(sessionID))
	if e != nil || !exists {
		return e
	}
	if owner != sessionID {
		return failure("WORKER_OWNERSHIP_ERROR", "The container name belongs to a different owner; it was not changed.")
	}
	if running {
		_, _ = docker(ctx, 8*time.Second, "stop", "-t", "5", id)
	}
	// Docker can report a stopped --rm worker while its mounts are still
	// being removed. Pin every check to the original container, and issue
	// at most one removal request even when Docker reports a conflict.
	check := func(ctx context.Context) (bool, error) {
		current, label, _, present, err := workerInspect(ctx, id)
		if err != nil || !present {
			return false, err
		}
		if current != id || label != sessionID {
			return false, failure("WORKER_OWNERSHIP_ERROR", "Worker ownership changed during cleanup. The profile is retained.")
		}
		return true, nil
	}
	if present, err := check(ctx); err != nil || !present {
		return err
	}
	_, _ = docker(ctx, 8*time.Second, "rm", "--force", id)
	confirm, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		if present, err := check(confirm); err != nil || !present {
			return err
		}
		select {
		case <-confirm.Done():
			return failure("CLEANUP_UNCONFIRMED", "The worker still exists after cleanup. Retry stop.")
		case <-time.After(100 * time.Millisecond):
		}
	}
}
func workerMemory(ctx context.Context, id string) *float64 {
	out, e := docker(ctx, 5*time.Second, "stats", "--no-stream", "--format", "{{.MemUsage}}", containerName(id))
	if e != nil {
		return nil
	}
	var n float64
	var unit string
	if _, e = fmt.Sscanf(out, "%f%s", &n, &unit); e != nil {
		return nil
	}
	mult := map[string]float64{"B": 1.0 / 1048576, "KiB": 1.0 / 1024, "MiB": 1, "GiB": 1024}[unit]
	if mult == 0 {
		return nil
	}
	v := n * mult
	return &v
}
