package browser

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

type trackedDownload struct {
	domain.Download
	session    *running
	reserved   int64
	publishing bool
	workMu     sync.Mutex
}

func downloadDirectory(in domain.RuntimeLaunch) string {
	return filepath.Join(filepath.Dir(in.ArtifactDir), "sessions", in.SessionID, "downloads")
}

func (s *running) enableDownloads(ctx context.Context) error {
	dir := downloadDirectory(s.input)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	path := dir
	if s.worker() {
		path = "/downloads"
	}
	return (proto.BrowserSetDownloadBehavior{Behavior: proto.BrowserSetDownloadBehaviorBehaviorAllowAndName, DownloadPath: path, EventsEnabled: true}).Call(s.browser.Context(ctx))
}

func downloadName(raw string) string {
	name := filepath.Base(strings.ReplaceAll(raw, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '/' || r == '\\' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		name = "download"
	}
	return domain.TruncateText(name, 200)
}

func (r *Runtime) downloadBegin(ctx context.Context, s *running, e *proto.BrowserDownloadWillBegin) {
	if ctx.Err() != nil || !uuidPattern.MatchString(e.GUID) {
		return
	}
	pageID := ""
	s.mu.Lock()
	stopping := s.stopping
	for _, p := range s.pages {
		if p.page.FrameID == e.FrameID {
			pageID = p.id
			break
		}
		p.mu.Lock()
		_, found := p.documents[e.FrameID]
		p.mu.Unlock()
		if found {
			pageID = p.id
			break
		}
	}
	if pageID == "" {
		pageID = s.active
	}
	s.mu.Unlock()
	d := &trackedDownload{Download: domain.Download{ID: e.GUID, PageID: pageID, SuggestedName: downloadName(e.SuggestedFilename), Status: "in_progress", UpdatedAt: now()}, session: s}
	r.downloadsMu.Lock()
	if r.downloads == nil {
		r.downloads = map[string]*trackedDownload{}
	}
	if r.downloads[e.GUID] != nil {
		r.downloadsMu.Unlock()
		return
	}
	active, sessionActive := 0, 0
	for _, other := range r.downloads {
		if other.Status == "in_progress" {
			active++
			if other.session == s {
				sessionActive++
			}
		}
	}
	r.downloads[e.GUID] = d
	reason := ""
	if stopping {
		reason = "session_stopped"
	} else if sessionActive >= domain.DownloadsPerSession || active >= domain.DownloadsPerWorkspace {
		reason = "download_limit"
	}
	if reason != "" {
		markDownloadInterrupted(d, reason)
	}
	r.downloadsMu.Unlock()
	if reason != "" {
		go r.finishInterruptedDownload(ctx, d)
		return
	}
	go func() {
		d.workMu.Lock()
		defer d.workMu.Unlock()
		r.downloadsMu.Lock()
		snapshot := d.Download
		r.downloadsMu.Unlock()
		if snapshot.Status != "in_progress" || s.input.RegisterDownload == nil {
			return
		}
		if err := s.input.RegisterDownload(snapshot, domain.RuntimeArtifact{}); err != nil {
			r.downloadsMu.Lock()
			if d.Status == "in_progress" {
				markDownloadInterrupted(d, "artifact_failed")
			}
			r.downloadsMu.Unlock()
			go r.finishInterruptedDownload(ctx, d)
		}
	}()
}

func markDownloadInterrupted(d *trackedDownload, reason string) {
	d.Status = "interrupted"
	d.Reason = reason
	d.ArtifactID = ""
	d.SHA256 = ""
	d.UpdatedAt = now()
}

func (r *Runtime) downloadProgress(ctx context.Context, s *running, e *proto.BrowserDownloadProgress) {
	r.downloadsMu.Lock()
	d := r.downloads[e.GUID]
	if d == nil || d.session != s {
		r.downloadsMu.Unlock()
		return
	}
	if d.Status != "in_progress" {
		interrupted := d.Status == "interrupted"
		r.downloadsMu.Unlock()
		if interrupted {
			go r.finishInterruptedDownload(ctx, d)
		}
		return
	}
	if d.publishing {
		r.downloadsMu.Unlock()
		return
	}
	limit := s.input.DownloadMaxBytes
	if limit <= 0 {
		limit = domain.DownloadMaxBytes
	}
	reason := ""
	if math.IsNaN(e.ReceivedBytes) || math.IsInf(e.ReceivedBytes, 0) || math.IsNaN(e.TotalBytes) || math.IsInf(e.TotalBytes, 0) || e.ReceivedBytes < 0 || e.TotalBytes < 0 || e.ReceivedBytes > float64(domain.DownloadInflightMaxBytes) || e.TotalBytes > float64(domain.DownloadInflightMaxBytes) {
		reason = "download_limit"
	} else {
		d.Bytes = int64(e.ReceivedBytes)
		d.reserved = max(d.Bytes, int64(e.TotalBytes))
		d.UpdatedAt = now()
		aggregate := int64(0)
		for _, other := range r.downloads {
			if other.Status == "in_progress" {
				aggregate += other.reserved
			}
		}
		if d.reserved > limit || aggregate > domain.DownloadInflightMaxBytes {
			reason = "download_limit"
		}
	}
	if e.State == proto.BrowserDownloadProgressStateCanceled && reason == "" {
		reason = "download_cancelled"
	}
	if reason != "" {
		markDownloadInterrupted(d, reason)
		r.downloadsMu.Unlock()
		go r.finishInterruptedDownload(ctx, d)
		return
	}
	completed := e.State == proto.BrowserDownloadProgressStateCompleted
	if completed {
		d.publishing = true
	}
	r.downloadsMu.Unlock()
	if completed {
		go r.completeDownload(ctx, d, limit)
	}
}

func (r *Runtime) completeDownload(ctx context.Context, d *trackedDownload, limit int64) {
	d.workMu.Lock()
	r.downloadsMu.Lock()
	snapshot := &trackedDownload{Download: d.Download, session: d.session}
	live := d.Status == "in_progress"
	r.downloadsMu.Unlock()
	if !live {
		d.workMu.Unlock()
		return
	}
	err := publishDownload(snapshot, limit)
	snapshot.UpdatedAt = now()
	if err == nil && d.session.input.RegisterDownload != nil {
		err = d.session.input.RegisterDownload(snapshot.Download, domain.RuntimeArtifact{Path: filepath.Join(d.session.input.ArtifactDir, d.ID), Name: snapshot.SuggestedName, MIMEType: "application/octet-stream", Bytes: snapshot.Bytes})
	}
	r.downloadsMu.Lock()
	if err == nil {
		d.Download = snapshot.Download
	} else {
		markDownloadInterrupted(d, "download_verification_failed")
	}
	r.downloadsMu.Unlock()
	if err != nil {
		_ = os.Remove(filepath.Join(d.session.input.ArtifactDir, d.ID))
	}
	d.workMu.Unlock()
	if err != nil {
		r.finishInterruptedDownload(ctx, d)
	}
}

func publishDownload(d *trackedDownload, limit int64) error {
	path := filepath.Join(downloadDirectory(d.session.input), d.ID)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return fmt.Errorf("download is not a regular file within the limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() > limit {
		return fmt.Errorf("download changed before verification")
	}
	if err = f.Chmod(0600); err != nil {
		return err
	}
	digest := sha256.New()
	n, err := io.Copy(digest, io.LimitReader(f, limit+1))
	if err != nil || n > limit || n != opened.Size() {
		return fmt.Errorf("download exceeds its verified size")
	}
	after, err := f.Stat()
	current, e := os.Lstat(path)
	if err != nil || e != nil || !os.SameFile(opened, current) || after.Size() != n || !after.ModTime().Equal(opened.ModTime()) {
		return fmt.Errorf("download changed during verification")
	}
	artifactPath := filepath.Join(d.session.input.ArtifactDir, d.ID)
	if err = os.Rename(path, artifactPath); err != nil {
		return err
	}
	d.Status = "completed"
	d.Bytes = n
	d.SHA256 = hex.EncodeToString(digest.Sum(nil))
	d.ArtifactID = d.ID
	return nil
}

func removeDownloadFiles(d *trackedDownload) {
	for _, suffix := range []string{"", ".crdownload"} {
		_ = os.Remove(filepath.Join(downloadDirectory(d.session.input), d.ID+suffix))
	}
}

func (r *Runtime) finishInterruptedDownload(ctx context.Context, d *trackedDownload) {
	d.workMu.Lock()
	defer d.workMu.Unlock()
	r.downloadsMu.Lock()
	snapshot := d.Download
	r.downloadsMu.Unlock()
	if snapshot.Status != "interrupted" {
		return
	}
	cancelling, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = (proto.BrowserCancelDownload{GUID: d.ID}).Call(d.session.browser.Context(cancelling))
	removeDownloadFiles(d)
	if d.session.input.RegisterDownload != nil {
		_ = d.session.input.RegisterDownload(snapshot, domain.RuntimeArtifact{})
	}
}

func (r *Runtime) stopDownloads(ctx context.Context, s *running) {
	r.downloadsMu.Lock()
	items := []*trackedDownload{}
	for _, d := range r.downloads {
		if d.session == s {
			items = append(items, d)
		}
	}
	r.downloadsMu.Unlock()
	for _, d := range items {
		d.workMu.Lock()
		r.downloadsMu.Lock()
		if d.Status == "in_progress" {
			markDownloadInterrupted(d, "session_stopped")
		}
		r.downloadsMu.Unlock()
		d.workMu.Unlock()
		r.finishInterruptedDownload(ctx, d)
	}
	r.downloadsMu.Lock()
	for _, d := range items {
		delete(r.downloads, d.ID)
	}
	r.downloadsMu.Unlock()
}

func (r *Runtime) Downloads(_ context.Context, id string) ([]domain.Download, error) {
	r.downloadsMu.Lock()
	defer r.downloadsMu.Unlock()
	items := []domain.Download{}
	for _, d := range r.downloads {
		if d.session.input.SessionID == id {
			items = append(items, d.Download)
		}
	}
	slices.SortFunc(items, func(a, b domain.Download) int { return strings.Compare(a.ID, b.ID) })
	return items, nil
}
