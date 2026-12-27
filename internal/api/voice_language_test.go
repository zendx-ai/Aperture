package api

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVoiceLanguagesAndTranslation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("local fixture uses a POSIX script")
	}
	s := voiceServer(t, "cat >/dev/null; printf '%s %s' \"$6\" \"${10:-original}\"")
	for _, item := range []struct {
		tag, want string
		translate bool
	}{
		{"en-US", "en", false}, {"ES", "es", false}, {"fr", "fr", true}, {"de-DE", "de", true}, {"pt_BR", "pt", true},
		{"ar", "ar", true}, {"hi", "hi", true}, {"zh-Hant-TW", "zh", false}, {"ja", "ja", false}, {"ko", "ko", false},
		{"ru", "ru", true}, {"it", "it", false}, {"nl", "nl", false}, {"pl", "pl", true}, {"tr", "tr", true}, {"uk", "uk", true},
		{"auto", "auto", true}, {"detect", "auto", false}, {"haw", "haw", false}, {"vi-VN", "vi", true},
	} {
		q := url.Values{"language": {item.tag}}
		suffix := " original"
		if item.translate {
			q.Set("translate", "true")
			suffix = " -tr"
		}
		response := voiceRequest(s, "POST", "/api/voice/transcribe?"+q.Encode(), "audio/wav", voiceWAV())
		var result struct{ Text string }
		if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &result) != nil || result.Text != item.want+suffix {
			t.Fatalf("language %s status %d, unexpected normalized options %q", item.tag, response.Code, result.Text)
		}
	}
	for _, query := range []string{"language=fr&translate=1", "language=fr&translate=true&translate=true", "translate=true", "language=-m", "language=x", "language=../../secret", "language=fr----", "language=zz", "language=ja%0aen", "language=en&extra=1"} {
		response := voiceRequest(s, "POST", "/api/voice/transcribe?"+query, "audio/wav", voiceWAV())
		if response.Code != 400 || strings.Contains(response.Body.String(), "secret") {
			t.Fatalf("unsafe arguments accepted: %d", response.Code)
		}
	}
}

func TestVoiceAdditionalLanguageModel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := privateTempDir(t)
	model := filepath.Join(dir, "larger.bin")
	if err := os.WriteFile(model, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_VOICE_LARGE_MODEL", model)
	s := voiceServer(t, `cat >/dev/null; printf '%s' "${2##*/}"`)
	info := voiceRequest(s, "GET", "/api/voice", "", nil)
	if !strings.Contains(info.Body.String(), `"largeModel":true`) || strings.Contains(info.Body.String(), dir) {
		t.Fatal("missing large recognizer configuration or disclosed local path")
	}
	for q, want := range map[string]string{"en-US": "model.bin", "zh-Hant": "model.bin", "fr-FR": "larger.bin", "auto": "larger.bin", "fr&translate=true": "model.bin"} {
		w := voiceRequest(s, "POST", "/api/voice/transcribe?language="+q, "audio/wav", voiceWAV())
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("unexpected model for %s: %s", q, w.Body.String())
		}
	}
	t.Setenv("APERTURE_VOICE_LARGE_MODEL", filepath.Join(dir, "missing"))
	bad := voiceServer(t, "exit 42")
	w := voiceRequest(bad, "POST", "/api/voice/transcribe?language=de", "audio/wav", voiceWAV())
	if w.Code != 503 || strings.Contains(w.Body.String(), dir) {
		t.Fatal("missing additional model must fail explicitly")
	}
}

func TestLargeSpeechWorkersRespectAvailableCapacity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	model := filepath.Join(privateTempDir(t), "larger.bin")
	if err := os.WriteFile(model, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APERTURE_VOICE_LARGE_MODEL", model)
	s := voiceServer(t, `cat >/dev/null; printf '%s' "${10:-default}${11:-}"`)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(8))
	for _, tc := range []struct {
		capacity   int
		lang, want string
	}{
		{8, "de", "-t8"},
		{12, "auto", "-t8"},
		{8, "de&translate=true", "-tr"},
		{8, "zh", "default"},
		{4, "ja", "default"},
	} {
		runtime.GOMAXPROCS(tc.capacity)
		w := voiceRequest(s, "POST", "/api/voice/transcribe?language="+tc.lang, "audio/wav", voiceWAV())
		if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("capacity %d, language %s: got %s", tc.capacity, tc.lang, w.Body.String())
		}
	}
}
