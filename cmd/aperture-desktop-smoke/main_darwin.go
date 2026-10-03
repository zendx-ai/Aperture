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
	dataDir, err := os.MkdirTemp("", "aperture-desktop-smoke-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dataDir)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	env := append(cleanEnv(), "APERTURE_DATA_DIR="+dataDir, fmt.Sprintf("APERTURE_PORT=%d", port))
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
	var health *http.Response
	for time.Now().Before(deadline) {
		health, err = http.Get(endpoint + "/api/health")
		if err == nil && health.StatusCode == 200 {
			_ = health.Body.Close()
			break
		}
		if health != nil {
			_ = health.Body.Close()
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil || health == nil || health.StatusCode != 200 {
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
	for time.Now().Before(deadline) && C.windowsForPID(C.int(process.Process.Pid)) == 0 {
		time.Sleep(250 * time.Millisecond)
	}
	if C.windowsForPID(C.int(process.Process.Pid)) == 0 {
		return errors.New("Wails did not create a desktop window")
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
		MCP struct {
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
	if len(tools.Tools) != 12 {
		return fmt.Errorf("packaged MCP exposes %d tools, expected 12", len(tools.Tools))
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
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("desktop did not close cleanly: %w", err)
		}
	case <-time.After(15 * time.Second):
		_ = process.Process.Kill()
		<-done
		return errors.New("desktop did not close within 15 seconds")
	}
	if _, err := http.Get(endpoint + "/api/health"); err == nil {
		return errors.New("desktop service remains reachable after shutdown")
	}
	fmt.Println("Desktop smoke passed: Wails window, local API/UI, 12 packaged MCP tools, CLI and clean shutdown.")
	return nil
}

func cleanEnv() []string {
	out := []string{}
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "APERTURE_") {
			continue
		}
		out = append(out, entry)
	}
	return out
}
