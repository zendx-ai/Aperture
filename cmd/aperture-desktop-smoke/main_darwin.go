//go:build darwin

// aperture-desktop-smoke checks the installed Wails window, local API, packaged
// CLI/MCP connection and graceful exit. Run after aperture-package.
package main

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation
#include <CoreGraphics/CoreGraphics.h>
#include <CoreFoundation/CoreFoundation.h>
static int windowsForPID(int pid) {
    int count = 0;
    CFArrayRef windows = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
    if (!windows) return 0;
    for (CFIndex i = 0; i < CFArrayGetCount(windows); i++) {
        CFDictionaryRef info = (CFDictionaryRef)CFArrayGetValueAtIndex(windows, i);
        CFNumberRef owner = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowOwnerPID);
        CFNumberRef layerValue = (CFNumberRef)CFDictionaryGetValue(info, kCGWindowLayer);
        int ownerPID = -1, layer = -1;
        if (owner && layerValue && CFNumberGetValue(owner, kCFNumberIntType, &ownerPID) && CFNumberGetValue(layerValue, kCFNumberIntType, &layer) && ownerPID == pid && layer == 0) count++;
    }
    CFRelease(windows);
    return count;
}
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	appPath := flag.String("app", filepath.Join("release", "Aperture.app"), "packaged Wails app")
	flag.Parse()
	absolute, err := filepath.Abs(*appPath)
	if err != nil {
		return err
	}
	bin := filepath.Join(absolute, "Contents", "MacOS", "Aperture")
	if _, err := os.Stat(bin); err != nil {
		return err
	}
	navigation := exec.Command(bin, "verify-navigation-boundary")
	navigationOutput, navigationErr := navigation.CombinedOutput()
	if navigationErr != nil {
		return fmt.Errorf("native navigation boundary: %v: %s", navigationErr, navigationOutput)
	}
	fmt.Print(string(navigationOutput))
	dataDir, err := os.MkdirTemp("", "aperture-desktop-smoke-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dataDir)
	helperDir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(helperDir, 0700); err != nil {
		return err
	}
	openLog := filepath.Join(dataDir, "external-open.txt")
	openScript := "#!/bin/sh\nprintf '%s' \"$1\" > \"$APERTURE_SMOKE_OPEN_LOG\"\n"
	if err := os.WriteFile(filepath.Join(helperDir, "open"), []byte(openScript), 0700); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	env := append(cleanEnv(), "APERTURE_DATA_DIR="+dataDir, fmt.Sprintf("APERTURE_PORT=%d", port), "APERTURE_SMOKE_OPEN_LOG="+openLog, "PATH="+helperDir+":"+os.Getenv("PATH"))
	process := exec.Command(bin)
	process.Env = env
	var output bytes.Buffer
	process.Stdout = &output
	process.Stderr = &output
	if err := process.Start(); err != nil {
		return err
	}
	defer func() {
		if process.ProcessState == nil {
			_ = process.Process.Kill()
			_, _ = process.Process.Wait()
		}
	}()
	deadline := time.Now().Add(45 * time.Second)
	if !poll(deadline, 250*time.Millisecond, func() bool {
		health, err := http.Get(endpoint + "/api/health")
		if health != nil {
			_ = health.Body.Close()
		}
		return err == nil && health.StatusCode == 200
	}) {
		return fmt.Errorf("packaged service did not start: %s", output.String())
	}
	response, err := http.Get(endpoint + "/")
	if err != nil {
		return err
	}
	html, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	_ = response.Body.Close()
	if err != nil {
		return err
	}
	if response.StatusCode != 200 || !bytes.Contains(html, []byte("Aperture")) {
		return fmt.Errorf("packaged React interface is unavailable")
	}
	poll(deadline, 250*time.Millisecond, func() bool {
		return C.windowsForPID(C.int(process.Process.Pid)) != 0
	})
	if C.windowsForPID(C.int(process.Process.Pid)) == 0 {
		return errors.New("Wails did not create a desktop window")
	}
	second := exec.Command(bin)
	second.Env = env
	if err := second.Start(); err != nil {
		return err
	}
	if err := waitExit(second, 8*time.Second, "second launch did not hand off to first window", "second launch started another desktop instance"); err != nil {
		return err
	}
	if C.windowsForPID(C.int(process.Process.Pid)) == 0 {
		return errors.New("first window disappeared after second launch")
	}
	response, err = http.Get(endpoint + "/api/bootstrap")
	if err != nil {
		return err
	}
	cookies := response.Cookies()
	_ = response.Body.Close()
	if response.StatusCode != 200 || len(cookies) != 1 {
		return errors.New("desktop UI bootstrap failed")
	}
	request, err := http.NewRequest(http.MethodGet, endpoint+"/api/connection", nil)
	if err != nil {
		return err
	}
	request.AddCookie(cookies[0])
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var connection struct {
		Setup map[string]string `json:"setup"`
		MCP   struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcp"`
	}
	if err := json.NewDecoder(response.Body).Decode(&connection); err != nil {
		return err
	}
	if response.StatusCode != 200 || connection.MCP.Command != bin || len(connection.MCP.Args) != 1 || connection.MCP.Args[0] != "mcp" {
		return fmt.Errorf("packaged MCP connection points outside the app: %#v", connection.MCP)
	}
	if !strings.Contains(connection.Setup["chromium"], dataDir) || !strings.Contains(connection.Setup["chromium"], bin) || !strings.Contains(connection.Setup["fingerprint"], filepath.Join(absolute, "Contents", "Resources", "docker")) {
		return errors.New("packaged setup commands do not reference their private data and worker assets")
	}
	unauthorized, err := http.NewRequest(http.MethodPost, endpoint+"/api/open-external", strings.NewReader(`{"url":"https://example.org"}`))
	if err != nil {
		return err
	}
	unauthorized.Header.Set("Content-Type", "application/json")
	denied, err := http.DefaultClient.Do(unauthorized)
	if err != nil {
		return err
	}
	_ = denied.Body.Close()
	if denied.StatusCode != 401 {
		return fmt.Errorf("external opener accepted an unauthenticated request: %d", denied.StatusCode)
	}
	const sourceURL = "https://example.org/research?q=1"
	openRequest, err := http.NewRequest(http.MethodPost, endpoint+"/api/open-external", strings.NewReader(`{"url":"`+sourceURL+`"}`))
	if err != nil {
		return err
	}
	openRequest.Header.Set("Content-Type", "application/json")
	openRequest.AddCookie(cookies[0])
	opened, err := http.DefaultClient.Do(openRequest)
	if err != nil {
		return err
	}
	_ = opened.Body.Close()
	if opened.StatusCode != 200 {
		return fmt.Errorf("desktop external link returned %d", opened.StatusCode)
	}
	poll(time.Now().Add(5*time.Second), 50*time.Millisecond, func() bool {
		data, err := os.ReadFile(openLog)
		return err == nil && string(data) == sourceURL
	})

	data, err := os.ReadFile(openLog)
	if err != nil || string(data) != sourceURL {
		return fmt.Errorf("external link did not reach native browser opener: %s", data)
	}
	if C.windowsForPID(C.int(process.Process.Pid)) == 0 {
		return errors.New("trusted Wails window closed while opening an external link")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mcpProcess := exec.Command(connection.MCP.Command, connection.MCP.Args...)
	mcpProcess.Env = append(cleanEnv(), "APERTURE_DATA_DIR="+dataDir, "APERTURE_URL="+endpoint)
	client := mcp.NewClient(&mcp.Implementation{Name: "desktop-smoke", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpProcess}, nil)
	if err != nil {
		return err
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	expectedTools := map[string]struct{}{
		"aperture_workspace":      {},
		"aperture_create_profile": {},
		"aperture_start":          {},
		"aperture_control":        {},
		"aperture_set_input_mode": {},
		"aperture_observe":        {},
		"aperture_act":            {},
		"aperture_collect":        {},
		"aperture_propose_write":  {},
		"aperture_verify_write":   {},
		"aperture_export":         {},
		"aperture_screenshot":     {},
		"aperture_checkpoint":     {},
		"aperture_tasks":          {},
		"aperture_save_task":      {},
		"aperture_run":            {},
		"aperture_run_output":     {},
		"aperture_bind":           {},
	}
	if len(tools.Tools) != len(expectedTools) {
		return fmt.Errorf("packaged MCP exposes %d tools, expected %d", len(tools.Tools), len(expectedTools))
	}
	for _, tool := range tools.Tools {
		if _, expected := expectedTools[tool.Name]; !expected {
			return fmt.Errorf("packaged MCP exposes unexpected or duplicate tool %q", tool.Name)
		}
		delete(expectedTools, tool.Name)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_workspace", Arguments: map[string]any{}})
	if err != nil {
		return err
	}
	if result.IsError {
		return errors.New("packaged MCP workspace call failed")
	}
	cli := exec.Command(bin, "cli", "state")
	cli.Env = append(cleanEnv(), "APERTURE_DATA_DIR="+dataDir, "APERTURE_URL="+endpoint)
	cliOutput, err := cli.Output()
	if err != nil {
		return err
	}
	if !strings.Contains(string(cliOutput), "uncertainOperations") {
		return errors.New("packaged CLI state is unavailable")
	}
	if err := process.Process.Signal(os.Interrupt); err != nil {
		return err
	}
	if err := waitExit(process, 15*time.Second, "desktop did not close cleanly", "desktop did not close within 15 seconds"); err != nil {
		return err
	}
	if _, err := http.Get(endpoint + "/api/health"); err == nil {
		return errors.New("desktop service remains reachable after shutdown")
	}
	if err := startupErrorWindow(bin, dataDir, port); err != nil {
		return err
	}
	fmt.Printf("Desktop smoke passed: Wails window, single-instance focus, visible startup failure, local API/UI, native external link opener, %d packaged MCP tools, CLI and clean shutdown.\n", len(tools.Tools))
	return nil
}

func startupErrorWindow(bin, dataDir string, port int) error {
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	holder := exec.Command(bin, "serve")
	holder.Env = append(cleanEnv(), "APERTURE_DATA_DIR="+dataDir, fmt.Sprintf("APERTURE_PORT=%d", port))
	var holderOutput bytes.Buffer
	holder.Stdout = &holderOutput
	holder.Stderr = &holderOutput
	if err := holder.Start(); err != nil {
		return err
	}
	defer func() {
		if holder.ProcessState == nil {
			_ = holder.Process.Kill()
			_, _ = holder.Process.Wait()
		}
	}()
	if !poll(time.Now().Add(8*time.Second), 100*time.Millisecond, func() bool {
		response, err := http.Get(endpoint + "/api/health")
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		return response.StatusCode == 200
	}) {
		return fmt.Errorf("workspace holder did not start: %s", holderOutput.String())
	}
	failure := exec.Command(bin)
	failure.Env = append(cleanEnv(), "APERTURE_DATA_DIR="+dataDir, "APERTURE_PORT=0")
	var failureOutput bytes.Buffer
	failure.Stdout = &failureOutput
	failure.Stderr = &failureOutput
	if err := failure.Start(); err != nil {
		return err
	}
	defer func() {
		if failure.ProcessState == nil {
			_ = failure.Process.Kill()
			_ = failure.Wait()
		}
	}()
	if !poll(time.Now().Add(8*time.Second), 100*time.Millisecond, func() bool {
		return C.windowsForPID(C.int(failure.Process.Pid)) > 0
	}) {
		return fmt.Errorf("workspace-in-use startup failure was invisible: %s", failureOutput.String())
	}
	_ = failure.Process.Kill()
	_ = failure.Wait()
	_ = holder.Process.Signal(os.Interrupt)
	return waitExit(holder, 10*time.Second, "workspace holder did not close cleanly", "workspace holder shutdown timed out")
}

func waitExit(process *exec.Cmd, timeout time.Duration, failureMessage, timeoutMessage string) error {
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("%s: %w", failureMessage, err)
		}
	case <-time.After(timeout):
		_ = process.Process.Kill()
		<-done
		return errors.New(timeoutMessage)
	}
	return nil
}

func poll(deadline time.Time, interval time.Duration, ready func() bool) bool {
	for time.Now().Before(deadline) {
		if ready() {
			return true
		}
		time.Sleep(interval)
	}
	return false
}

func cleanEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "APERTURE_")
	})
}
