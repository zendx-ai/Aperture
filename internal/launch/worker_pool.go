package launch

import (
	"aperture/internal/privatefs"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const workerPoolLimit = 32
const workerPoolProbeTimeout = 500 * time.Millisecond

type workerPoolEntry struct {
	Index           int     `json:"index"`
	RecordedPID     int     `json:"recordedPid,omitempty"`
	Health          string  `json:"health"`
	ProbeDurationMS float64 `json:"probeDurationMs"`
}

type workerPoolReport struct {
	Total       int               `json:"total"`
	Reachable   int               `json:"reachable"`
	Missing     int               `json:"missing"`
	Unreachable int               `json:"unreachable"`
	Invalid     int               `json:"invalid"`
	Workers     []workerPoolEntry `json:"workers"`
}

// Parse explicitly rather than using flag diagnostics, which can echo private inputs.
func workerPoolStatus(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] != "status" {
		return errors.New("use worker pool status --data-dir DIR [--data-dir DIR ...]")
	}
	var dirs []string
	for i := 1; i < len(args); i++ {
		var dir string
		if args[i] == "--data-dir" && i+1 < len(args) {
			i++
			dir = args[i]
		} else if strings.HasPrefix(args[i], "--data-dir=") {
			dir = strings.TrimPrefix(args[i], "--data-dir=")
		} else {
			return errors.New("pool status accepts only explicit --data-dir DIR arguments")
		}
		if strings.TrimSpace(dir) == "" || strings.HasPrefix(dir, "--") {
			return errors.New("pool status requires nonempty explicit data directories")
		}
		dirs = append(dirs, dir)
		if len(dirs) > workerPoolLimit {
			return errors.New("pool status accepts at most 32 workers")
		}
	}
	if len(dirs) == 0 {
		return errors.New("pool status requires at least one explicit --data-dir DIR")
	}
	report := workerPoolReport{Total: len(dirs), Workers: make([]workerPoolEntry, len(dirs))}
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	for i, dir := range dirs {
		slots <- struct{}{}
		wg.Add(1)
		go func(i int, dir string) {
			defer wg.Done()
			defer func() { <-slots }()
			report.Workers[i] = inspectPoolWorker(i+1, dir)
		}(i, dir)
	}
	wg.Wait()
	for _, entry := range report.Workers {
		switch entry.Health {
		case "reachable":
			report.Reachable++
		case "missing":
			report.Missing++
		case "unreachable":
			report.Unreachable++
		default:
			report.Invalid++
		}
	}
	return json.NewEncoder(out).Encode(report)
}

func poolHealthURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return "", false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	port, portErr := strconv.Atoi(u.Port())
	if err != nil || !ip.IsLoopback() || ip.Zone() != "" || portErr != nil || port < 1 || port > 65535 {
		return "", false
	}
	return "http://" + net.JoinHostPort(ip.String(), strconv.Itoa(port)) + "/api/health", true
}

func inspectPoolWorker(index int, dir string) workerPoolEntry {
	entry := workerPoolEntry{Index: index, Health: "invalid"}
	// Use the same bounded, private file reader as the rest of the workspace,
	// including the native ACL checks on Windows.
	raw, err := privatefs.ReadFile(workerMetaPath(dir), 16<<10, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			entry.Health = "missing"
		}
		return entry
	}
	var meta struct {
		PID int    `json:"pid"`
		URL string `json:"url"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return entry
	}
	endpoint, ok := poolHealthURL(meta.URL)
	if !ok {
		return entry
	}
	if meta.PID > 0 {
		entry.RecordedPID = meta.PID
	}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: workerPoolProbeTimeout}).DialContext, DisableKeepAlives: true, MaxResponseHeaderBytes: 8192}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: workerPoolProbeTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	entry.Health = "unreachable"
	start := time.Now()
	resp, err := client.Get(endpoint)
	if err == nil {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4097))
		resp.Body.Close()
		var health struct {
			OK      bool   `json:"ok"`
			Version string `json:"version"`
		}
		if resp.StatusCode == http.StatusOK && readErr == nil && len(body) <= 4096 &&
			json.Unmarshal(body, &health) == nil && health.OK && health.Version != "" {
			entry.Health = "reachable"
		}
	}
	entry.ProbeDurationMS = float64(time.Since(start).Microseconds()) / 1000
	return entry
}
