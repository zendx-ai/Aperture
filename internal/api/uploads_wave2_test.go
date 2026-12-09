package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"aperture/internal/api/apitest"
)

func TestUploadRejectsIncompleteAndOversizedBodiesWithoutStaging(t *testing.T) {
	for _, oversized := range []bool{false, true} {
		t.Run(map[bool]string{false: "incomplete", true: "oversized"}[oversized], func(t *testing.T) {
			dir := privateTempDir(t)
			service, err := New(&fakeWorkspace{}, Options{DataDir: dir})
			if err != nil {
				t.Fatal(err)
			}
			defer service.Close()
			var body bytes.Buffer
			writer := multipart.NewWriter(&body)
			part, err := writer.CreateFormFile("file", "note.txt")
			if err != nil {
				t.Fatal(err)
			}
			if oversized {
				_, err = part.Write(bytes.Repeat([]byte("x"), 21<<20))
				if err != nil {
					t.Fatal(err)
				}
				if err = writer.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				_, _ = part.Write([]byte("unfinished"))
			}
			request := httptest.NewRequest(http.MethodPost, "/api/uploads", &body)
			request.Host = "127.0.0.1:4318"
			request.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, dir))
			request.Header.Set("Content-Type", writer.FormDataContentType())
			response := httptest.NewRecorder()
			service.Handler().ServeHTTP(response, request)
			if response.Code != 400 {
				t.Fatalf("accepted upload: %d %s", response.Code, response.Body.String())
			}
			entries, err := os.ReadDir(filepath.Join(dir, "uploads"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Fatalf("incomplete staging retained: %#v", entries)
			}
		})
	}
}

func TestHTTPBadWaitStateIncludesFieldPath(t *testing.T) {
	dir := privateTempDir(t)
	service, err := New(&fakeWorkspace{}, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/command", bytes.NewBufferString(`{"type":"session.act","sessionId":"session","action":{"type":"wait","condition":{"selector":"#ready","state":"bogus"},"timeoutMs":100}}`))
	request.Host = "127.0.0.1:4318"
	request.Header.Set("Authorization", "Bearer "+apitest.GeneratedToken(t, dir))
	response := httptest.NewRecorder()
	service.Handler().ServeHTTP(response, request)
	var problem struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Field string `json:"field"`
			} `json:"details"`
		} `json:"error"`
	}
	if err = json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if response.Code != 400 || problem.Error.Code != "validation_error" || problem.Error.Details.Field != "action.condition.state" {
		t.Fatalf("bad wait response: %d %s", response.Code, response.Body.String())
	}
}
