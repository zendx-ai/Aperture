package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"aperture/internal/domain"
)

const voiceMaxAudio = 20 * 16000 * 2
const voiceMaxOutput = 16 << 10

// Configuration comes only from the trusted launch environment, never a command
// or target page. Transcription returns text; it cannot dispatch workspace work.
type speechService struct {
	cli, model string
	mu         sync.Mutex
	timeout    time.Duration
}

func newSpeechService() *speechService {
	s := &speechService{timeout: 45 * time.Second}
	model := os.Getenv("APERTURE_VOICE_MODEL")
	cli := os.Getenv("APERTURE_WHISPER_CLI")
	if cli == "" {
		cli, _ = exec.LookPath("whisper-cli")
	}
	if !filepath.IsAbs(model) || !filepath.IsAbs(cli) {
		return s
	}
	modelInfo, err := os.Stat(model)
	if err != nil || !modelInfo.Mode().IsRegular() || modelInfo.Size() == 0 {
		return s
	}
	cliInfo, err := os.Stat(cli)
	if err != nil || !cliInfo.Mode().IsRegular() {
		return s
	}
	if runtime.GOOS == "windows" {
		if !strings.EqualFold(filepath.Ext(cli), ".exe") {
			return s
		}
	} else if cliInfo.Mode().Perm()&0111 == 0 {
		return s
	}
	s.cli, s.model = cli, model
	return s
}

func (s *Server) voiceRoute(w http.ResponseWriter, r *http.Request, p domain.Principal) {
	if !requireAuthority(w, r, p, domain.AuthorityHuman) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	v := s.speech
	if r.URL.Path == "/api/voice" && r.Method == http.MethodGet {
		if v.cli == "" {
			writeJSON(w, 200, map[string]any{"available": false, "reason": "Local speech recognition is not configured. Set APERTURE_VOICE_MODEL and install whisper-cli, then restart Aperture."})
			return
		}
		writeJSON(w, 200, map[string]bool{"available": true})
		return
	}
	if r.URL.Path != "/api/voice/transcribe" || r.Method != http.MethodPost {
		writeError(w, 405, "METHOD_NOT_ALLOWED", "Use the supported speech request method.", "")
		return
	}
	language := "en"
	if r.URL.RawQuery != "" {
		query, err := url.ParseQuery(r.URL.RawQuery)
		language = query.Get("language")
		if err != nil || len(query) != 1 || len(query["language"]) != 1 || (language != "en" && language != "zh") {
			writeError(w, 400, "VOICE_LANGUAGE", "Choose English or Mandarin once using language=en or language=zh.", "")
			return
		}
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "audio/wav" {
		writeError(w, 415, "VOICE_FORMAT", "Supply mono 16 kHz PCM16 WAV audio.", "")
		return
	}
	if !v.mu.TryLock() {
		writeError(w, 409, "VOICE_BUSY", "Speech recognition is already running. Try again when it finishes.", "")
		return
	}
	defer v.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), v.timeout)
	defer cancel()
	// A context alone cannot interrupt a slow HTTP upload. Unsupported by the
	// in-memory recorder, but available on real HTTP connections.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Second))
	defer http.NewResponseController(w).SetReadDeadline(time.Time{})
	audio, err := io.ReadAll(http.MaxBytesReader(w, r.Body, voiceMaxAudio+44))
	if err != nil {
		if _, ok := err.(*http.MaxBytesError); ok {
			writeError(w, 413, "VOICE_TOO_LONG", "Record no more than 20 seconds.", "")
		} else {
			writeError(w, 400, "VOICE_AUDIO", "The recording could not be read. Try recording again.", "")
		}
		return
	}
	if !validVoiceWAV(audio) {
		writeError(w, 400, "VOICE_AUDIO", "Supply up to 20 seconds of mono 16 kHz PCM16 WAV audio.", "")
		return
	}
	if v.cli == "" {
		writeError(w, 503, "VOICE_UNAVAILABLE", "Configure local speech recognition and restart Aperture.", "")
		return
	}
	dir, err := os.MkdirTemp(s.options.DataDir, "voice-")
	if err != nil {
		writeError(w, 503, "VOICE_UNAVAILABLE", "Local speech recognition is unavailable.", "")
		return
	}
	defer os.RemoveAll(dir)
	// Keep the audio on a pipe. Bound the recognizer to its own private
	// working directory and leave service credentials out of its environment.
	cmd := exec.CommandContext(ctx, v.cli, "-m", v.model, "-f", "-", "-l", language, "-nt", "-np", "-otxt")
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(audio)
	cmd.Env = []string{"TMPDIR=" + dir, "TEMP=" + dir, "TMP=" + dir}
	for _, name := range []string{"PATH", "HOME", "SystemRoot", "USERPROFILE", "LANG", "LC_ALL"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.WaitDelay = time.Second
	output := &speechOutput{cancel: cancel}
	diagnostics := &speechOutput{cancel: cancel, discard: true}
	cmd.Stdout, cmd.Stderr = output, diagnostics
	err = cmd.Run()
	if ctx.Err() != nil {
		writeError(w, 504, "VOICE_INTERRUPTED", "Speech recognition was cancelled or timed out. Try again.", "")
		return
	}
	if err != nil || output.exceeded || diagnostics.exceeded || !utf8.Valid(output.buffer.Bytes()) {
		writeError(w, 502, "VOICE_FAILED", "Speech recognition failed. Try recording again.", "")
		return
	}
	writeJSON(w, 200, map[string]string{"text": strings.TrimSpace(output.buffer.String())})
}

// Only the canonical WAV emitted by Aperture's recorder is accepted. Strict
// lengths avoid alternate chunks or metadata becoming provider arguments/data.
func validVoiceWAV(b []byte) bool {
	if len(b) <= 44 || len(b) > voiceMaxAudio+44 || len(b)%2 != 0 {
		return false
	}
	u16 := func(i int) uint16 { return binary.LittleEndian.Uint16(b[i:]) }
	u32 := func(i int) uint32 { return binary.LittleEndian.Uint32(b[i:]) }
	return string(b[:4]) == "RIFF" && u32(4) == uint32(len(b)-8) && string(b[8:16]) == "WAVEfmt " && u32(16) == 16 && u16(20) == 1 && u16(22) == 1 && u32(24) == 16000 && u32(28) == 32000 && u16(32) == 2 && u16(34) == 16 && string(b[36:40]) == "data" && u32(40) == uint32(len(b)-44)
}

type speechOutput struct {
	buffer            bytes.Buffer
	cancel            context.CancelFunc
	size              int
	exceeded, discard bool
}

func (b *speechOutput) Write(p []byte) (int, error) {
	b.size += len(p)
	if b.size > voiceMaxOutput {
		b.exceeded = true
		b.cancel()
		return len(p), nil
	}
	if !b.discard {
		_, _ = b.buffer.Write(p)
	}
	return len(p), nil
}
