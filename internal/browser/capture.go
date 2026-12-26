package browser

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

func recordingArgs(destination string) []string {
	return []string{"-hide_banner", "-loglevel", "error", "-y", "-f", "image2pipe", "-vcodec", "mjpeg", "-framerate", "5", "-i", "pipe:0", "-an", "-vf", "scale=min(1280\\,iw):-2", "-c:v", "libvpx", "-deadline", "realtime", "-cpu-used", "8", "-b:v", "900k", "-fs", fmt.Sprint(100 * 1024 * 1024), "-f", "webm", destination}
}

var encoderCheck struct {
	sync.Mutex
	path      string
	file      os.FileInfo
	supported bool
}

// Some FFmpeg builds ship VP9 only. Exercise the actual JPEG-to-WebM pipeline
// with one synthetic frame, without creating files or reading any page data.
func probeRecordingEncoder(path string) bool {
	var input bytes.Buffer
	if err := jpeg.Encode(&input, image.NewRGBA(image.Rect(0, 0, 16, 16)), nil); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, recordingArgs("pipe:1")...)
	cmd.Stdin = &input
	cmd.WaitDelay = 250 * time.Millisecond
	out, err := cmd.Output()
	return err == nil && bytes.HasPrefix(out, []byte{0x1a, 0x45, 0xdf, 0xa3})
}

func ffmpegBinary() string {
	path := os.Getenv("APERTURE_FFMPEG_PATH")
	if path == "" {
		path, _ = exec.LookPath("ffmpeg")
	}
	if path == "" {
		return ""
	}
	file, err := os.Stat(path)
	if err != nil || !runnable(file) {
		return ""
	}
	encoderCheck.Lock()
	defer encoderCheck.Unlock()
	if encoderCheck.path != path || encoderCheck.file == nil || !os.SameFile(file, encoderCheck.file) || encoderCheck.file.Size() != file.Size() || !encoderCheck.file.ModTime().Equal(file.ModTime()) {
		encoderCheck.supported = probeRecordingEncoder(path)
		encoderCheck.path = path
		encoderCheck.file = file
	}
	if !encoderCheck.supported {
		return ""
	}
	return path
}

func recordingAvailable() bool { return ffmpegBinary() != "" }
func (r *Runtime) Screenshot(ctx context.Context, id string) ([]byte, error) {
	return r.screenshot(ctx, id, true, proto.PageCaptureScreenshotFormatPng, nil)
}

func (r *Runtime) Preview(ctx context.Context, id string) ([]byte, error) {
	return r.screenshot(ctx, id, !domain.IsHumanInput(ctx), proto.PageCaptureScreenshotFormatJpeg, new(75))
}

func (r *Runtime) PreviewWithMeta(ctx context.Context, id string, use domain.PreviewUse) (domain.PreviewFrame, error) {
	s, e := r.get(id)
	if e != nil {
		return domain.PreviewFrame{}, e
	}
	if e = s.checkDialog(); e != nil {
		return domain.PreviewFrame{}, e
	}
	if !domain.IsHumanInput(ctx) {
		if e = s.verifyScope(ctx); e != nil {
			return domain.PreviewFrame{}, e
		}
	}
	p, e := s.current("")
	if e != nil {
		return domain.PreviewFrame{}, e
	}
	if use == domain.PreviewForOverview {
		// No point input is possible on a tile. Avoid DOM/geometry reads,
		// picker highlight changes and retaining snapshots across the grid.
		revision := p.rev()
		image, err := p.page.Context(ctx).Timeout(8*time.Second).Screenshot(false, &proto.PageCaptureScreenshot{
			Format: proto.PageCaptureScreenshotFormatJpeg, Quality: new(68), OptimizeForSpeed: true,
		})
		if err != nil {
			return domain.PreviewFrame{}, wrapAction(err, s.input.Proxy)
		}
		current, err := s.current("")
		if err != nil {
			return domain.PreviewFrame{}, err
		}
		if current != p || p.rev() != revision {
			return domain.PreviewFrame{}, failure("STALE_PREVIEW", "The active page changed during the preview.")
		}
		return domain.PreviewFrame{Data: image, MIMEType: "image/jpeg", PageID: p.id, Revision: revision}, nil
	}
	scoped := !domain.IsHumanInput(ctx)
	var image []byte
	var stableMetrics previewPageMetrics
	stable := false
	for attempt := 0; attempt < 2; attempt++ {
		before, bErr := s.capturePreviewMetrics(ctx, p)
		_, shotPage, shot, sErr := r.screenshotPage(ctx, id, scoped, proto.PageCaptureScreenshotFormatJpeg, new(75))
		if sErr != nil {
			return domain.PreviewFrame{}, sErr
		}
		image = shot
		p = shotPage
		after, aErr := s.capturePreviewMetrics(ctx, p)
		if bErr == nil && aErr == nil && previewMetricsEqual(before, after) {
			stableMetrics = after
			stable = true
			break
		}
	}
	if !stable {
		// Still serve the preview bytes even if page geometry shifted during capture;
		// omitting previewFrameId ensures point picking rejects stale clicks safely.
		return domain.PreviewFrame{Data: image, MIMEType: "image/jpeg"}, nil
	}
	frameID := uuid.NewString()
	snap := previewFrameSnapshot{
		id:        frameID,
		pageID:    p.id,
		docKey:    stableMetrics.docKey,
		cssWidth:  stableMetrics.cssWidth,
		cssHeight: stableMetrics.cssHeight,
		scrollX:   stableMetrics.scrollX,
		scrollY:   stableMetrics.scrollY,
	}
	s.recordPreviewSnapshot(snap)
	return domain.PreviewFrame{
		Data:           image,
		MIMEType:       "image/jpeg",
		PageID:         p.id,
		DocKey:         stableMetrics.docKey,
		PreviewFrameID: frameID,
		CSSWidth:       stableMetrics.cssWidth,
		CSSHeight:      stableMetrics.cssHeight,
	}, nil
}

func (r *Runtime) screenshot(ctx context.Context, id string, scoped bool, format proto.PageCaptureScreenshotFormat, quality *int) ([]byte, error) {
	_, _, image, e := r.screenshotPage(ctx, id, scoped, format, quality)
	return image, e
}

func (r *Runtime) screenshotPage(ctx context.Context, id string, scoped bool, format proto.PageCaptureScreenshotFormat, quality *int) (*running, *pageState, []byte, error) {
	s, e := r.get(id)
	if e != nil {
		return nil, nil, nil, e
	}
	if e = s.checkDialog(); e != nil {
		return nil, nil, nil, e
	}
	if scoped {
		if e = s.verifyScope(ctx); e != nil {
			return nil, nil, nil, e
		}
	}
	p, e := s.current("")
	if e != nil {
		return nil, nil, nil, e
	}
	clearPickHighlight(ctx, s, p)
	image, e := p.page.Context(ctx).Timeout(10*time.Second).Screenshot(false, &proto.PageCaptureScreenshot{Format: format, Quality: quality})
	if e != nil {
		return nil, nil, nil, wrapAction(e, s.input.Proxy)
	}
	return s, p, image, nil
}

type recorder struct {
	active        atomic.Bool
	writing       atomic.Bool
	frames        atomic.Int64
	stopOnce      sync.Once
	forceOnce     sync.Once
	stopCh        chan struct{}
	done          chan struct{}
	result        *domain.RuntimeArtifact
	err           error
	path          string
	getPage       func() (*rod.Page, error)
	pipe          io.WriteCloser
	process       *os.Process
	skippedFrames int
}

func startRecording(directory string, getPage func() (*rod.Page, error)) (*recorder, error) {
	bin := ffmpegBinary()
	if bin == "" {
		return nil, failure("RECORDING_ERROR", "Recording requires FFmpeg with JPEG input, libvpx VP8 and WebM support. Check APERTURE_FFMPEG_PATH.")
	}
	if e := os.MkdirAll(directory, 0700); e != nil {
		return nil, e
	}
	name := "browser-" + time.Now().UTC().Format("2006-01-02T15-04-05") + "-" + uuid.NewString()[:8] + ".webm"
	path := filepath.Join(directory, name)
	rec := &recorder{stopCh: make(chan struct{}), done: make(chan struct{}), path: path, getPage: getPage}
	rec.active.Store(true)
	cmd := exec.Command(bin, recordingArgs(path)...)
	pipe, e := cmd.StdinPipe()
	if e != nil {
		return nil, failure("RECORDING_ERROR", "The video encoder pipe could not open.")
	}
	if e = cmd.Start(); e != nil {
		return nil, failure("RECORDING_ERROR", "The video encoder could not start.")
	}
	rec.pipe = pipe
	rec.process = cmd.Process
	go rec.captureLoop(cmd, pipe, name)
	return rec, nil
}
func (rec *recorder) captureLoop(cmd *exec.Cmd, pipe io.WriteCloser, name string) {
	defer close(rec.done)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	started := time.Now()
	capture := func() error {
		page, e := rec.getPage()
		if e != nil {
			if rec.frames.Load() == 0 {
				return e
			}
			rec.skippedFrames++
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		quality := 65
		frame, e := page.Context(ctx).Screenshot(false, &proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatJpeg, Quality: &quality})
		if e != nil {
			if rec.frames.Load() == 0 {
				return e
			}
			rec.skippedFrames++
			return nil
		}
		select {
		case <-rec.stopCh:
			return errRecordingStopped
		default:
		}
		rec.writing.Store(true)
		defer rec.writing.Store(false)
		if _, e = pipe.Write(frame); e == nil {
			rec.frames.Add(1)
		}
		return e
	}
	if e := capture(); e != nil && e != errRecordingStopped {
		rec.err = failure("RECORDING_ERROR", "The first recording frame could not be captured.")
	}
	for rec.err == nil {
		select {
		case <-rec.stopCh:
			goto finish
		case <-ticker.C:
			if time.Since(started) >= 10*time.Minute {
				goto finish
			}
			if e := capture(); e != nil {
				if e == errRecordingStopped {
					goto finish
				}
				rec.err = failure("RECORDING_ERROR", "The video encoder could not accept a recording frame.")
				goto finish
			}
			if st, e := os.Stat(rec.path); e == nil && st.Size() >= 100*1024*1024 {
				goto finish
			}
		}
	}
finish:
	rec.active.Store(false)
	_ = pipe.Close()
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	select {
	case e := <-wait:
		if rec.frames.Load() == 0 && rec.err == nil {
			rec.err = failure("RECORDING_ERROR", "The recording contains no frames.")
		} else if e != nil && rec.err == nil {
			rec.err = failure("RECORDING_ERROR", "The video encoder could not finalize the recording.")
		}
	case <-time.After(12 * time.Second):
		_ = cmd.Process.Kill()
		<-wait
		rec.err = failure("RECORDING_ERROR", "The video encoder did not finish in time.")
	}
	if rec.err != nil {
		_ = os.Remove(rec.path)
		return
	}
	st, e := os.Stat(rec.path)
	if e != nil || st.Size() == 0 {
		rec.err = failure("RECORDING_ERROR", "The recording file is empty.")
		_ = os.Remove(rec.path)
		return
	}
	rec.result = &domain.RuntimeArtifact{Path: rec.path, Name: name, MIMEType: "video/webm", Bytes: st.Size(), SkippedFrames: rec.skippedFrames}
}
func (rec *recorder) stop() (*domain.RuntimeArtifact, error) {
	rec.stopOnce.Do(func() { close(rec.stopCh) })
	select {
	case <-rec.done:
		return rec.result, rec.err
	case <-time.After(2 * time.Second):
	}
	if rec.writing.Load() {
		rec.forceOnce.Do(func() { _ = rec.pipe.Close(); _ = rec.process.Kill() })
	}
	select {
	case <-rec.done:
	case <-time.After(16 * time.Second):
		rec.forceOnce.Do(func() { _ = rec.pipe.Close(); _ = rec.process.Kill() })
		return nil, failure("RECORDING_ERROR", "Recording stop timed out; the encoder was terminated.")
	}
	return rec.result, rec.err
}

var errRecordingStopped = fmt.Errorf("recording stopped")

func (r *Runtime) Record(ctx context.Context, id string, enabled bool) (*domain.RuntimeArtifact, error) {
	s, e := r.get(id)
	if e != nil {
		return nil, e
	}
	s.mu.Lock()
	rec := s.recorder
	s.mu.Unlock()
	if enabled {
		if rec != nil && rec.active.Load() {
			return nil, nil
		}
		if rec != nil {
			if old, err := rec.stop(); err == nil && old != nil {
				s.mu.Lock()
				s.recorded = append(s.recorded, *old)
				s.mu.Unlock()
			}
		}
		rec, e = startRecording(s.input.ArtifactDir, func() (*rod.Page, error) {
			s.mu.Lock()
			previous := s.active
			s.mu.Unlock()
			checking, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := s.syncPages(checking); err != nil {
				return nil, err
			}
			s.mu.Lock()
			closed := previous != "" && s.pages[previous] == nil
			s.mu.Unlock()
			if closed {
				return nil, failure("PAGE_CLOSED", "The recorded tab closed; capture will continue on the active page.")
			}
			p, err := s.current("")
			if err != nil {
				return nil, err
			}
			return p.page, nil
		})
		if e != nil {
			return nil, e
		}
		s.mu.Lock()
		s.recorder = rec
		s.mu.Unlock()
		return nil, nil
	}
	if rec == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.recorded) == 0 {
			return nil, nil
		}
		artifact := s.recorded[0]
		s.recorded = s.recorded[1:]
		return &artifact, nil
	}
	artifact, e := rec.stop()
	s.mu.Lock()
	s.recorder = nil
	s.mu.Unlock()
	if e != nil {
		return nil, e
	}
	return artifact, nil
}
