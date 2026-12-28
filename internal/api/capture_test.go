package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"aperture/internal/agent"
	"aperture/internal/domain"
)

func TestPublicCaptureFromBrowserThroughOfflineCLI(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	ws, dir := chromiumCLIWorkspace(t, ctx, "admin")
	var direct atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { direct.Add(1); w.WriteHeader(500) }))
	defer site.Close()
	const article = `<!doctype html><title>Archive fixture</title><img src="/image"><script>
	Promise.all(["/br","/chunks","/private","/not-modified"].map(url=>fetch(url).then(r=>r.text()))).then(()=>fetch("/done"))
	</script>`
	const brBody = `{"kind":"brotli","n":12}`
	const chunks = `{"delivery":"chunked"}`
	const privateMarker = "private-fixture-must-not-be-copied"
	// Brotli-compressed brBody, produced once by node:zlib.brotliCompressSync.
	br, _ := base64.StdEncoding.DecodeString("iwuAeyJraW5kIjoiYnJvdGxpIiwibiI6MTJ9Aw==")
	var mu sync.Mutex
	hits := map[string]int{}
	done := make(chan struct{}, 1)
	// Only the disposable proxy serves this synthetic origin. No requests,
	// including Chrome's unrelated background activity, are forwarded.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Scheme+"://"+r.URL.Host != site.URL {
			w.WriteHeader(403)
			return
		}
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=60")
		switch r.URL.Path {
		case "/article":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			archive := gzip.NewWriter(w)
			_, _ = io.WriteString(archive, article)
			_ = archive.Close()
		case "/br":
			w.Header().Set("Content-Encoding", "br")
			_, _ = w.Write(br)
		case "/chunks":
			io.WriteString(w, chunks[:4])
			w.(http.Flusher).Flush()
			io.WriteString(w, chunks[4:])
		case "/private":
			w.Header().Set("Cache-Control", "private, no-store")
			io.WriteString(w, privateMarker)
		case "/not-modified":
			w.WriteHeader(http.StatusNotModified)
		case "/done":
			w.WriteHeader(http.StatusNoContent)
			select {
			case done <- struct{}{}:
			default:
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer proxy.Close()
	payload, _ := json.Marshal(map[string]any{"name": "Public capture", "engine": "chromium", "proxyLine": proxy.URL, "startUrl": site.URL + "/article", "pageLoading": map[string]any{"images": "placeholder"}})
	profile, err := ws.Execute(ctx, domain.Command{Type: "profile.create", Input: payload}, domain.Principal{Kind: "human", ID: "local-user"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(args ...string) domain.CommandData {
		t.Helper()
		var buf bytes.Buffer
		if err := agent.RunCLI(ctx, dir, args, &buf); err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
		var result domain.CommandData
		if err := json.Unmarshal(buf.Bytes(), &result); err != nil || result.Lease != nil {
			t.Fatalf("invalid public result from %s", args[0])
		}
		return result
	}
	started := call("start", profile.Data.Profile.ID, "--display", "headless", "--allowed-origin", site.URL, "--capture", "all")
	if started.Session == nil || started.Session.ProxyID == "" {
		t.Fatal("missing proxied session")
	}
	sid := started.Session.ID
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("page did not complete fixture requests")
	}
	files := call("files", sid, "--wait-ms", "3000").Files
	if files == nil || files.Wait == nil || !files.Wait.Settled || files.Totals.PlaceholderCount != 1 {
		t.Fatalf("file measurements or image rule unavailable: %+v", files)
	}
	export := call("capture-export", sid, "--request-id", "evidence-fixture")
	if export.Artifact == nil || export.CaptureSummary == nil || export.CaptureSummary.Complete != 3 {
		t.Fatalf("unexpected export summary: %+v", export.CaptureSummary)
	}
	again := call("capture-export", sid, "--request-id", "evidence-fixture")
	if again.Artifact.ID != export.Artifact.ID || again.OperationID != export.OperationID {
		t.Fatal("replayed export changed its receipt")
	}
	call("stop", sid)
	index := call("capture-replay", export.Artifact.ID).CaptureReplay
	if index == nil || !index.CacheOnly || len(index.Entries) != 3 || index.Document != nil {
		t.Fatal("unexpected archive index")
	}
	lookup := func(path, kind string) string {
		q, _ := json.Marshal(domain.CaptureLookup{Method: "GET", URL: site.URL + path, Resource: kind})
		encoded, _ := json.Marshal(domain.Command{Type: "capture.lookup", ArtifactID: export.Artifact.ID, Input: q})
		return string(encoded)
	}
	for path, expect := range map[string]string{"/article": article, "/br": brBody, "/chunks": chunks} {
		kind := "fetch"
		if path == "/article" {
			kind = "document"
		}
		hit := call("command", lookup(path, kind)).CapturedResponse
		hash := sha256.Sum256([]byte(expect))
		if hit == nil || hit.BodyBase64 != base64.StdEncoding.EncodeToString([]byte(expect)) || hit.Record.SHA256 != hex.EncodeToString(hash[:]) {
			t.Errorf("incorrect decoded response for %s", path)
		}
	}
	for _, path := range []string{"/br", "/chunks"} {
		view := call("command", strings.Replace(lookup(path, "fetch"), "capture.lookup", "capture.replay", 1)).CaptureReplay
		if view == nil || !view.CacheOnly || view.Document == nil || len(view.Document.Blocks) != 1 || view.Document.Blocks[0].Kind != "pre" {
			t.Fatalf("no offline content for %s", path)
		}
	}
	for _, path := range []string{"/missing", "/private", "/not-modified"} {
		err := agent.RunCLI(ctx, dir, []string{"command", lookup(path, "fetch")}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "cache_miss") {
			t.Errorf("expected offline miss for %s: %v", path, err)
		}
	}
	// The retained archive must also be discoverable from Trash before a
	// destructive operation. A rejected purge should name the same artifact.
	profileID := profile.Data.Profile.ID
	profileCommand := func(kind string) string {
		cmd := domain.Command{Type: "profile." + kind, ProfileID: profileID}
		if kind == "purge" {
			cmd.RequestID = "blocked-purge"
		}
		payload, _ := json.Marshal(cmd)
		return string(payload)
	}
	call("command", profileCommand("trash"))
	plan := call("cleanup-plan", profileID).CleanupPlan
	if plan == nil || plan.Restore.Status != "available" || plan.Purge.Status != "blocked" || len(plan.Purge.Blockers) != 1 || plan.Purge.Blockers[0].ID != export.Artifact.ID {
		t.Fatalf("unexpected dependency review: %+v", plan)
	}
	purgeErr := agent.RunCLI(ctx, dir, []string{"command", profileCommand("purge")}, io.Discard)
	if purgeErr == nil || !strings.Contains(purgeErr.Error(), "purge_blocked") || !strings.Contains(purgeErr.Error(), export.Artifact.ID) || !strings.Contains(purgeErr.Error(), "response-evidence") {
		t.Fatalf("lost archive dependency on CLI: %v", purgeErr)
	}
	restored := call("command", profileCommand("restore")).Profile
	if restored == nil || restored.ID != profileID || restored.TrashedAt != nil || restored.AllowUnattendedWrites {
		t.Fatal("restore changed profile or retained unattended write permission")
	}

	if direct.Load() != 0 {
		t.Error("browser contacted the origin directly")
	}
	mu.Lock()
	defer mu.Unlock()
	delete(hits, "/favicon.ico")
	if !reflect.DeepEqual(hits, map[string]int{"/article": 1, "/br": 1, "/chunks": 1, "/private": 1, "/not-modified": 1, "/done": 1}) {
		t.Fatalf("unexpected network activity: %v", hits)
	}
}
