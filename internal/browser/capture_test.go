package browser

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

func TestHungEncoderHelper(t *testing.T) {
	if os.Getenv("APERTURE_HUNG_ENCODER_HELPER") != "1" {
		t.Skip("encoder helper")
	}
	time.Sleep(time.Hour)
}

func TestRecordingCapabilityRequiresExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable mode")
	}
	root := t.TempDir()
	path := filepath.Join(root, "ffmpeg")
	if e := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("APERTURE_FFMPEG_PATH", path)
	t.Setenv("PATH", root)
	if recordingAvailable() {
		t.Fatal("non-executable FFmpeg was advertised")
	}
	if e := os.Chmod(path, 0700); e != nil {
		t.Fatal(e)
	}
	if recordingAvailable() {
		t.Fatal("executable without a working WebM encoder was advertised")
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nprintf '\\032\\105\\337\\243'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if !recordingAvailable() {
		t.Fatal("replaced encoder was not rechecked")
	}
}

func TestRecordingStopInterruptsHungEncoderWrite(t *testing.T) {
	requireNativeChrome(t)
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("APERTURE_ENCODER_TEST_BINARY", bin)
	t.Setenv("APERTURE_HUNG_ENCODER_HELPER", "1")
	shim := filepath.Join(t.TempDir(), "hung-encoder")
	if e = os.WriteFile(shim, []byte("#!/bin/sh\nfor last; do :; done\nif [ \"$last\" = pipe:1 ]; then printf '\\032\\105\\337\\243'; exit 0; fi\nexec \"$APERTURE_ENCODER_TEST_BINARY\" -test.run=TestHungEncoderHelper -test.timeout=2m\n"), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("APERTURE_FFMPEG_PATH", shim)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<title>Large frame</title><canvas width="1280" height="800"></canvas><script>const canvas=document.querySelector('canvas'),ctx=canvas.getContext('2d'),data=ctx.createImageData(1280,800);let seed=1;for(let i=0;i<data.data.length;i+=4){seed=(seed*1664525+1013904223)>>>0;data.data[i]=seed&255;data.data[i+1]=(seed>>>8)&255;data.data[i+2]=(seed>>>16)&255;data.data[i+3]=255}ctx.putImageData(data,0,0)</script>`)
	}))
	defer server.Close()
	root := t.TempDir()
	prepareTestDirectories(t, root)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	id := uuid.NewString()
	r, _, e := startSession(t, root, ctx, id, domain.Profile{Engine: "chromium", Locale: "en-US", Timezone: "UTC", Viewport: domain.Viewport{Width: 1280, Height: 800}, StartURL: server.URL})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = r.Record(ctx, id, true); e != nil {
		t.Fatal(e)
	}
	s, _ := r.get(id)
	deadline := time.Now().Add(8 * time.Second)
	for !s.recorder.writing.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !s.recorder.writing.Load() {
		t.Fatal("large JPEG did not block the non-reading encoder")
	}
	finished := make(chan error, 1)
	go func() { _, err := r.Record(ctx, id, false); finished <- err }()
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("hung encoder unexpectedly produced a recording")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("record stop hung on encoder stdin write")
	}
	if _, e = r.Stop(ctx, id); e != nil {
		t.Fatal(e)
	}
}
