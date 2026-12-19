package browser

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"aperture/internal/domain"
)

// Same machine, same origin. Duplicating settings must not transfer website
// state, and writing in the duplicate must not change the original profile.
func TestDuplicateProfileSeparatesOriginStorage(t *testing.T) {
	execute, start, visit := originStorageFixture(t)
	profile := execute(domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Original","engine":"chromium","interaction":"instant"}`)}).Profile
	first := start(profile.ID)
	visit(first, "/first", "empty-first-first")
	visit(first, "/", "first-first-first")
	execute(domain.Command{Type: "session.stop", SessionID: first})
	copy := execute(domain.Command{Type: "profile.duplicate", ProfileID: profile.ID}).Profile
	second := start(copy.ID)
	visit(second, "/", "empty-empty-empty")
	visit(second, "/second", "empty-second-second")
	visit(second, "/", "second-second-second")
	execute(domain.Command{Type: "session.stop", SessionID: second})
	first = start(profile.ID)
	visit(first, "/", "first-first-first")
	execute(domain.Command{Type: "session.stop", SessionID: first})
}

func originStorageFixture(t *testing.T) (func(domain.Command) domain.CommandData, func(string) string, func(string, string, string)) {
	t.Helper()
	requireNativeChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		marker := "empty"
		if c, err := r.Cookie("fixture"); err == nil && (c.Value == "first" || c.Value == "second") {
			marker = c.Value
		}
		if r.URL.Path == "/first" || r.URL.Path == "/second" {
			http.SetCookie(w, &http.Cookie{Name: "fixture", Value: r.URL.Path[1:], HttpOnly: true, MaxAge: 600, Path: "/"})
		}
		fmt.Fprintf(w, `<!doctype html><main id="result">loading</main><script>
const label=location.pathname.slice(1)
const write=label==='first'||label==='second'
if(write) localStorage.setItem('fixture',label)
const db=indexedDB.open('fixture',1)
db.onupgradeneeded=()=>db.result.createObjectStore('labels')
db.onsuccess=()=>{
  const tx=db.result.transaction('labels',write?'readwrite':'readonly')
  const labels=tx.objectStore('labels')
  if(write) labels.put(label,'fixture')
  const row=labels.get('fixture')
  tx.oncomplete=()=>{
    document.getElementById('result').textContent='ready-%s-'+(localStorage.getItem('fixture')||'empty')+'-'+(row.result||'empty')
    db.result.close()
  }
}
</script>`, marker)
	}))
	t.Cleanup(server.Close)
	_, execute := testCommands(t, newHeadlessTestWorkspace(t))
	start := func(id string) string {
		t.Helper()
		return execute(domain.Command{Type: "session.start", ProfileID: id, Display: domain.DisplayHeadless}).Session.ID
	}
	visit := func(sid, path, want string) {
		t.Helper()
		execute(domain.Command{Type: "session.act", SessionID: sid, Action: &domain.BrowserAction{Type: "navigate", URL: server.URL + path}})
		deadline := time.Now().Add(5 * time.Second)
		for {
			text := execute(domain.Command{Type: "session.observe", SessionID: sid}).Observation.Text
			if strings.Contains(text, "ready-"+want) {
				return
			}
			if strings.Contains(text, "ready-") || time.Now().After(deadline) {
				t.Fatalf("unexpected cookie/localStorage/IndexedDB at %s: %s", path, text)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	return execute, start, visit
}

// Both browsers remain live while the same origin is read and overwritten.
// Stopping and restoring one profile must leave the other browser untouched.
func TestConcurrentProfilesSeparateOriginStorageAcrossRestartAndRestore(t *testing.T) {
	execute, start, visit := originStorageFixture(t)
	firstProfile := execute(domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"First","engine":"chromium","interaction":"instant"}`)}).Profile
	secondProfile := execute(domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Second","engine":"chromium","interaction":"instant"}`)}).Profile
	first := start(firstProfile.ID)
	second := start(secondProfile.ID)
	visit(first, "/first", "empty-first-first")
	visit(second, "/", "empty-empty-empty")
	visit(second, "/second", "empty-second-second")
	visit(first, "/", "first-first-first")
	visit(second, "/", "second-second-second")
	execute(domain.Command{Type: "session.stop", SessionID: first})
	execute(domain.Command{Type: "profile.trash", ProfileID: firstProfile.ID})
	visit(second, "/first", "second-first-first")
	execute(domain.Command{Type: "profile.restore", ProfileID: firstProfile.ID})
	first = start(firstProfile.ID)
	visit(first, "/", "first-first-first")
	visit(first, "/second", "first-second-second")
	visit(second, "/", "first-first-first")
	execute(domain.Command{Type: "session.stop", SessionID: second})
	second = start(secondProfile.ID)
	visit(second, "/", "first-first-first")
	visit(first, "/", "second-second-second")
	execute(domain.Command{Type: "session.stop", SessionID: first})
	execute(domain.Command{Type: "session.stop", SessionID: second})
}

func TestQuickSessionsSeparateOriginStorageAndDiscardOnStop(t *testing.T) {
	execute, start, visit := originStorageFixture(t)
	profile := execute(domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Persistent","engine":"chromium","interaction":"instant"}`)}).Profile
	persistent := start(profile.ID)
	visit(persistent, "/first", "empty-first-first")
	quick := execute(domain.Command{Type: "session.quick", Engine: "chromium", Display: domain.DisplayHeadless}).Session.ID
	visit(quick, "/", "empty-empty-empty")
	visit(quick, "/second", "empty-second-second")
	visit(persistent, "/", "first-first-first")
	execute(domain.Command{Type: "session.stop", SessionID: quick})
	quick = execute(domain.Command{Type: "session.quick", Engine: "chromium", Display: domain.DisplayHeadless}).Session.ID
	visit(quick, "/", "empty-empty-empty")
	visit(persistent, "/", "first-first-first")
	execute(domain.Command{Type: "session.stop", SessionID: quick})
	execute(domain.Command{Type: "session.stop", SessionID: persistent})
	persistent = start(profile.ID)
	visit(persistent, "/", "first-first-first")
	execute(domain.Command{Type: "session.stop", SessionID: persistent})
}
