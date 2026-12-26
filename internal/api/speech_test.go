package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func voiceWAV() []byte {
	b := make([]byte, 364)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 16000)
	binary.LittleEndian.PutUint32(b[28:], 32000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], 320)
	return b
}

func voiceServer(t *testing.T, script string) *Server {
	t.Helper()
	dir := privateTempDir(t)
	model := filepath.Join(dir, "model.bin")
	if err := os.WriteFile(model, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, "whisper-cli")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_VOICE_MODEL", model)
	t.Setenv("APERTURE_WHISPER_CLI", cli)
	s, err := New(&fakeWorkspace{}, Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func voiceRequest(s *Server, method, path, contentType string, b []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1"+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: "aperture_ui", Value: s.uiToken})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	return w
}
func TestVoiceLocalTranscription(t *testing.T) {
	t.Setenv("APERTURE_UI_SECRET", strings.Repeat("1", 64))
	t.Setenv("APERTURE_TOKEN", "synthetic-test-only")
	s := voiceServer(t, `[ "$1" = '-m' ] && [ "$3" = '-f' ] && [ "$5" = '-l' ] && [ "$6" = 'zh' ] && [ "$7" = '-nt' ] && [ "$8" = '-np' ] || exit 1
[ "$4" = "-" ] && [ "$9" = "-otxt" ] || exit 2
[ -z "$APERTURE_UI_SECRET" ] && [ -z "$APERTURE_TOKEN" ] || exit 3
[ "$(wc -c | tr -d ' ')" = 364 ] || exit 4
printf ' 切换窗口二\n'
`)
	w := voiceRequest(s, "GET", "/api/voice", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"available":true`) {
		t.Fatalf("availability: %d %s", w.Code, w.Body)
	}
	w = voiceRequest(s, "POST", "/api/voice/transcribe?language=zh", "audio/wav", voiceWAV())
	if w.Code != 200 {
		t.Fatalf("transcribe: %d %s", w.Code, w.Body)
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Text != "切换窗口二" {
		t.Fatalf("output %q %v", out.Text, err)
	}
	matches, _ := filepath.Glob(filepath.Join(s.options.DataDir, "voice-*"))
	if len(matches) != 0 {
		t.Fatalf("audio retained: %v", matches)
	}
}
func TestVoiceRejectsInvalidInputsAndPrivateErrors(t *testing.T) {
	s := voiceServer(t, "echo SECRET-PROVIDER-ERROR >&2\nexit 1\n")
	for _, tc := range []struct {
		name, path, mime string
		body             []byte
		status           int
	}{
		{"format", "/api/voice/transcribe", "audio/webm", voiceWAV(), 415},
		{"wav", "/api/voice/transcribe", "audio/wav", []byte("bad"), 400},
		{"unsupported query", "/api/voice/transcribe?lang=zh", "audio/wav", voiceWAV(), 400},
		{"blank language", "/api/voice/transcribe?language=", "audio/wav", voiceWAV(), 400},
		{"ambiguous language", "/api/voice/transcribe?language=en&language=zh", "audio/wav", voiceWAV(), 400},
		{"malformed query", "/api/voice/transcribe?language=zh%ZZ", "audio/wav", voiceWAV(), 400},
		{"language", "/api/voice/transcribe?language=../../secret", "audio/wav", voiceWAV(), 400},
		{"size", "/api/voice/transcribe", "audio/wav", make([]byte, 640045), 413},
		{"provider", "/api/voice/transcribe", "audio/wav", voiceWAV(), 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := voiceRequest(s, "POST", tc.path, tc.mime, tc.body)
			if w.Code != tc.status || strings.Contains(w.Body.String(), "SECRET") || strings.Contains(w.Body.String(), s.options.DataDir) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
}

func TestVoiceDeadlineCancellationBusyAndOutputBounds(t *testing.T) {
	t.Run("deadline", func(t *testing.T) {
		s := voiceServer(t, "exec sleep 10\n")
		s.speech.timeout = 30 * time.Millisecond
		started := time.Now()
		w := voiceRequest(s, "POST", "/api/voice/transcribe", "audio/wav", voiceWAV())
		if w.Code != 504 || time.Since(started) > 2*time.Second {
			t.Fatalf("deadline: %d %s", w.Code, w.Body)
		}
		matches, _ := filepath.Glob(filepath.Join(s.options.DataDir, "voice-*"))
		if len(matches) != 0 {
			t.Fatal("audio retained")
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		s := voiceServer(t, "exec sleep 10\n")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest("POST", "http://127.0.0.1/api/voice/transcribe", bytes.NewReader(voiceWAV())).WithContext(ctx)
		req.Header.Set("Content-Type", "audio/wav")
		req.AddCookie(&http.Cookie{Name: "aperture_ui", Value: s.uiToken})
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != 504 {
			t.Fatalf("cancel: %d %s", w.Code, w.Body)
		}
	})
	t.Run("busy", func(t *testing.T) {
		s := voiceServer(t, "exit 1\n")
		s.speech.mu.Lock()
		defer s.speech.mu.Unlock()
		w := voiceRequest(s, "POST", "/api/voice/transcribe", "audio/wav", voiceWAV())
		if w.Code != 409 {
			t.Fatalf("busy: %d %s", w.Code, w.Body)
		}
	})
	t.Run("oversized output", func(t *testing.T) {
		s := voiceServer(t, "while :; do printf 'AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA'; done\n")
		start := time.Now()
		w := voiceRequest(s, "POST", "/api/voice/transcribe", "audio/wav", voiceWAV())
		if w.Code != 504 || w.Body.Len() > 1024 || time.Since(start) > 2*time.Second {
			t.Fatalf("output: %d %s", w.Code, w.Body)
		}
	})
}

func TestVoiceUnavailableAndHTTPBoundary(t *testing.T) {
	t.Setenv("APERTURE_VOICE_MODEL", "")
	t.Setenv("APERTURE_WHISPER_CLI", "/not-installed/whisper-cli")
	s, err := New(&fakeWorkspace{}, Options{DataDir: privateTempDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := voiceRequest(s, "GET", "/api/voice", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"available":false`) {
		t.Fatalf("availability: %d %s", w.Code, w.Body)
	}
	w = voiceRequest(s, "POST", "/api/voice/transcribe", "audio/wav", voiceWAV())
	if w.Code != 503 {
		t.Fatalf("unavailable: %d %s", w.Code, w.Body)
	}
	for _, path := range []string{"/api/voice", "/api/voice/transcribe"} {
		method := "GET"
		if strings.HasSuffix(path, "transcribe") {
			method = "POST"
		}
		for _, auth := range []bool{false, true} {
			req := httptest.NewRequest(method, "http://127.0.0.1"+path, nil)
			want := 401
			if auth {
				req.AddCookie(&http.Cookie{Name: "aperture_ui", Value: s.uiToken})
				req.Header.Set("Origin", "https://untrusted.example")
				want = 403
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, req)
			if w.Code != want {
				t.Fatalf("boundary %s human=%v: %d %s", path, auth, w.Code, w.Body)
			}
		}
	}
}
