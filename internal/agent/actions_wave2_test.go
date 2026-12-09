package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCLIUploadStreamsOpenedRegularFile(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("Unicode upload 中文")
	file := filepath.Join(dir, "document.txt")
	if err := os.WriteFile(file, payload, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked.txt")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	requests := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/api/uploads" || r.Header.Get("Authorization") != "Bearer upload-token" {
			t.Errorf("upload route or credential: %s", r.URL.Path)
			w.WriteHeader(400)
			return
		}
		reader, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		part, err := reader.NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		data, err := io.ReadAll(part)
		if err != nil || !bytes.Equal(data, payload) {
			t.Errorf("upload bytes: %q %v", data, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"fileId": "staged-file"})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "upload-token")
	for _, path := range []string{file, link} {
		var out bytes.Buffer
		if err := RunCLI(context.Background(), dir, []string{"upload", path}, &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "staged-file") {
			t.Fatal(out.String())
		}
	}
	if requests != 2 {
		t.Fatalf("upload requests: %d", requests)
	}
	fifo := filepath.Join(dir, "fifo")
	hasFIFO := createUploadFIFO(t, fifo)
	large := filepath.Join(dir, "large")
	f, err := os.Create(large)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(21 << 20)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	invalid := []string{dir, large}
	if hasFIFO {
		invalid = append(invalid, fifo)
	}
	for _, path := range invalid {
		if err := RunCLI(context.Background(), dir, []string{"upload", path}, io.Discard); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	if requests != 2 {
		t.Fatalf("invalid files reached server: %d", requests)
	}
}

func TestMCPActionEnumsAndUploadTool(t *testing.T) {
	server := NewMCPServer(&Client{})
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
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
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range listed.Tools {
		if tool.Name == "aperture_upload" {
			found = true
		}
		if tool.Name != "aperture_start" && tool.Name != "aperture_act" && tool.Name != "aperture_export" && tool.Name != "aperture_set_input_mode" {
			continue
		}
		b, _ := json.Marshal(tool.InputSchema)
		var schema map[string]any
		if err = json.Unmarshal(b, &schema); err != nil {
			t.Fatal(err)
		}
		if _, ok := schema["oneOf"]; ok {
			t.Fatalf("top-level oneOf on %s", tool.Name)
		}
		for _, enum := range map[string][]string{"aperture_start": {"\"auto\"", "\"attention\"", "\"natural\""}, "aperture_act": {"\"wait\"", "\"hover\"", "\"select\"", "\"detached\""}, "aperture_export": {"\"csv\"", "\"markdown\""}, "aperture_set_input_mode": {"\"rules\"", "\"instant\""}}[tool.Name] {
			if !strings.Contains(string(b), enum) {
				t.Errorf("%s missing enum %s", tool.Name, enum)
			}
		}
	}
	if !found {
		t.Fatal("upload tool is missing")
	}
}

func TestMCPUploadAbsolutePathStreamsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "document.txt")
	if err := os.WriteFile(path, []byte("MCP upload"), 0600); err != nil {
		t.Fatal(err)
	}
	requests := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/api/uploads" {
			t.Errorf("wrong route %s", r.URL.Path)
		}
		reader, err := r.MultipartReader()
		if err != nil {
			t.Error(err)
			return
		}
		part, err := reader.NextPart()
		if err != nil {
			t.Error(err)
			return
		}
		data, err := io.ReadAll(part)
		if err != nil || string(data) != "MCP upload" {
			t.Errorf("stream: %q %v", data, err)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"fileId": "mcp-file"})
	}))
	defer api.Close()
	t.Setenv("APERTURE_URL", api.URL)
	t.Setenv("APERTURE_TOKEN", "upload-token")
	client, err := NewClient(dir, "mcp-upload", false)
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
	result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_upload", Arguments: map[string]any{"path": path}})
	if err != nil || result.IsError || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, "mcp-file") {
		t.Fatalf("upload tool: %v %#v", err, result)
	}
	result, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "aperture_upload", Arguments: map[string]any{"path": "relative.txt"}})
	if err != nil || !result.IsError || requests != 1 {
		t.Fatalf("relative path reached server: %v %#v %d", err, result, requests)
	}
}
