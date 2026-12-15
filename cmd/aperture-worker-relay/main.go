// Command aperture-worker-relay runs inside the Linux worker container on
// loopback so Chromium authenticates HTTP, HTTPS, and SOCKS5 proxies without CDP
// Fetch interception or exposing proxy credentials in environment variables.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"aperture/internal/domain"
	"aperture/internal/proxyrelay"
)

type workerProxyConfig struct {
	Server   string `json:"server"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("aperture-worker-relay", flag.ContinueOnError)
	configPath := fs.String("config", "/run/aperture-proxy/proxy.json", "single-use proxy configuration JSON file")
	readyPath := fs.String("ready", "/tmp/proxy-ready.url", "path written once the loopback listener is active")
	if err := fs.Parse(args); err != nil {
		return err
	}

	raw, err := os.ReadFile(*configPath)
	if err != nil {
		return fmt.Errorf("read worker proxy config: %w", err)
	}
	defer clear(raw)
	// Fail closed if the single-use credential file cannot be deleted before dialing.
	if err := os.Remove(*configPath); err != nil {
		return fmt.Errorf("remove worker proxy config: %w", err)
	}

	var cfg workerProxyConfig
	err = json.Unmarshal(raw, &cfg)
	clear(raw)
	if err != nil {
		return fmt.Errorf("parse worker proxy config: %w", err)
	}
	ep, err := domain.ParseProxyServer(cfg.Server)
	if err != nil {
		return fmt.Errorf("invalid worker proxy endpoint: %w", err)
	}
	relay, err := proxyrelay.Start(proxyrelay.Upstream{
		Endpoint: ep,
		Username: cfg.Username,
		Password: cfg.Password,
	})
	if err != nil {
		return fmt.Errorf("start worker proxy relay: %w", err)
	}
	defer func() { _ = relay.Close() }()

	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigs)

	if err := writeReadyFile(*readyPath, relay.Addr()); err != nil {
		return fmt.Errorf("publish relay readiness: %w", err)
	}

	<-sigs
	_ = os.Remove(*readyPath)
	return nil
}

func writeReadyFile(path, addr string) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".proxy-ready-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.WriteString(addr + "\n"); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
