package launch

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"aperture/internal/api"
	"aperture/internal/browser"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

type workerMetadata struct {
	PID       int    `json:"pid"`
	URL       string `json:"url"`
	DataDir   string `json:"dataDir"`
	TokenFile string `json:"tokenFile"`
	StartedAt string `json:"startedAt"`
}

func workerMetaPath(dataDir string) string {
	return filepath.Join(dataDir, "worker.json")
}

// Worker manages first-class isolated automation workspaces without touching
// the user's interactive workspace. Subcommands: init, up, status, down and pool status.
func Worker(args []string, defaultDataDir, defaultAssetDir, defaultDockerDir string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		fmt.Println(`Aperture isolated automation workspace

  aperture worker init   --data-dir DIR [--check-fingerprint]
  aperture worker up     --data-dir DIR [--port 0] [--asset-dir DIR]
  aperture worker status --data-dir DIR
  aperture worker down   --data-dir DIR
  aperture worker pool status --data-dir DIR [--data-dir DIR ...]`)
		return nil
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "pool":
		return workerPoolStatus(rest, os.Stdout)
	case "init":
		return workerInit(rest, defaultDataDir, defaultDockerDir)
	case "up":
		return workerUp(rest, defaultDataDir, defaultAssetDir, defaultDockerDir)
	case "status":
		return workerStatus(rest, defaultDataDir)
	case "down":
		return workerDown(rest, defaultDataDir)
	default:
		return fmt.Errorf("unknown worker subcommand %q. Use init, up, status, down or pool status", sub)
	}
}

func resolveWorkerDataDir(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("--data-dir is required for an isolated worker workspace")
	}
	return filepath.Abs(dir)
}

func workerInit(args []string, defaultDataDir, defaultDockerDir string) error {
	flags := flag.NewFlagSet("worker init", flag.ContinueOnError)
	dataDir := defaultDataDir
	checkFingerprint := false
	flags.StringVar(&dataDir, "data-dir", dataDir, "private isolated worker data directory")
	flags.BoolVar(&checkFingerprint, "check-fingerprint", false, "fail if the fingerprint engine image is unavailable")
	if err := flags.Parse(args); err != nil {
		return err
	}
	absDir, err := resolveWorkerDataDir(dataDir)
	if err != nil {
		return err
	}
	rt := browser.New(absDir)
	ws, err := workspace.New(absDir, rt)
	if err != nil {
		_ = rt.Close()
		return err
	}
	svc, err := api.New(ws, api.Options{DataDir: absDir, DockerDir: defaultDockerDir})
	if err != nil {
		_ = ws.Close()
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	engines, engineErr := rt.ProbeEngines(ctx)
	cancel()
	closeErr := errors.Join(ws.Close(), svc.Close())
	if engineErr != nil {
		return errors.Join(engineErr, closeErr)
	}
	if closeErr != nil {
		return closeErr
	}
	fingerprintReady := false
	for _, e := range engines {
		if e.ID == "fingerprint" && e.Available {
			fingerprintReady = true
		}
	}
	out := map[string]any{
		"dataDir":          absDir,
		"tokenFile":        filepath.Join(absDir, "agent-token"),
		"engines":          engines,
		"fingerprintReady": fingerprintReady,
		"ready":            !checkFingerprint || fingerprintReady,
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	if checkFingerprint && !fingerprintReady {
		return errors.New("fingerprint engine is unavailable; start Docker Desktop and run aperture setup-fingerprint")
	}
	return nil
}

func workerUp(args []string, defaultDataDir, defaultAssetDir, defaultDockerDir string) error {
	flags := flag.NewFlagSet("worker up", flag.ContinueOnError)
	dataDir := defaultDataDir
	assetDir := defaultAssetDir
	port := 0
	flags.StringVar(&dataDir, "data-dir", dataDir, "private isolated worker data directory")
	flags.IntVar(&port, "port", 0, "localhost port (0 chooses an ephemeral loopback port)")
	flags.StringVar(&assetDir, "asset-dir", assetDir, "optional built UI directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if port < 0 || port > 65535 {
		return fmt.Errorf("invalid port: %d", port)
	}
	absDir, err := resolveWorkerDataDir(dataDir)
	if err != nil {
		return err
	}
	service, err := Start(api.Options{DataDir: absDir, AssetDir: assetDir, DockerDir: defaultDockerDir}, port)
	if err != nil {
		return err
	}
	meta := workerMetadata{
		PID:       os.Getpid(),
		URL:       service.URL,
		DataDir:   absDir,
		TokenFile: filepath.Join(absDir, "agent-token"),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	raw, _ := json.MarshalIndent(meta, "", "  ")
	_ = domain.WritePrivateFile(workerMetaPath(absDir), raw)
	defer os.Remove(workerMetaPath(absDir))

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(meta); err != nil {
		return errors.Join(err, service.Close())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return service.Close()
}

func readWorkerMeta(dataDir string) (workerMetadata, error) {
	raw, err := os.ReadFile(workerMetaPath(dataDir))
	if err != nil {
		return workerMetadata{}, err
	}
	var meta workerMetadata
	if err := json.Unmarshal(raw, &meta); err != nil {
		return workerMetadata{}, err
	}
	return meta, nil
}

func workerStatus(args []string, defaultDataDir string) error {
	flags := flag.NewFlagSet("worker status", flag.ContinueOnError)
	dataDir := defaultDataDir
	flags.StringVar(&dataDir, "data-dir", dataDir, "private isolated worker data directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	absDir, err := resolveWorkerDataDir(dataDir)
	if err != nil {
		return err
	}
	status := map[string]any{"dataDir": absDir, "running": false}
	meta, err := readWorkerMeta(absDir)
	if err == nil {
		status["pid"] = meta.PID
		status["url"] = meta.URL
		status["tokenFile"] = meta.TokenFile
		status["startedAt"] = meta.StartedAt
		client := &http.Client{Timeout: 2 * time.Second}
		if resp, reqErr := client.Get(meta.URL + "/api/health"); reqErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				status["running"] = true
			}
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(status)
}

func workerDown(args []string, defaultDataDir string) error {
	flags := flag.NewFlagSet("worker down", flag.ContinueOnError)
	dataDir := defaultDataDir
	flags.StringVar(&dataDir, "data-dir", dataDir, "private isolated worker data directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	absDir, err := resolveWorkerDataDir(dataDir)
	if err != nil {
		return err
	}
	meta, err := readWorkerMeta(absDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Println(`{"stopped":false,"reason":"not_running"}`)
			return nil
		}
		return err
	}
	if meta.PID <= 1 {
		_ = os.Remove(workerMetaPath(absDir))
		return errors.New("invalid worker PID in worker.json")
	}
	// Verify this isolated worker's health endpoint is actually answering before
	// sending SIGTERM so a stale metadata file can never signal a recycled PID.
	client := &http.Client{Timeout: 1 * time.Second}
	if resp, reqErr := client.Get(meta.URL + "/api/health"); reqErr != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			_ = resp.Body.Close()
		}
		_ = os.Remove(workerMetaPath(absDir))
		fmt.Println(`{"stopped":false,"reason":"not_running"}`)
		return nil
	} else {
		_ = resp.Body.Close()
	}
	proc, err := os.FindProcess(meta.PID)
	if err != nil {
		return err
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("could not signal worker PID %d: %w", meta.PID, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	stopped := false
	for time.Now().Before(deadline) {
		resp, reqErr := client.Get(meta.URL + "/api/health")
		if reqErr != nil {
			stopped = true
			break
		}
		_ = resp.Body.Close()
		time.Sleep(150 * time.Millisecond)
	}
	if !stopped {
		return fmt.Errorf("worker PID %d (%s) did not stop within 10s", meta.PID, meta.URL)
	}
	_ = os.Remove(workerMetaPath(absDir))
	fmt.Printf("{\"stopped\":true,\"pid\":%d,\"dataDir\":%q}\n", meta.PID, absDir)
	return nil
}
