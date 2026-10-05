package workspace_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"aperture/internal/api"
	"aperture/internal/domain"
	"aperture/internal/workspace"
)

// unprovenBrowser mirrors the real runtime: it cannot prove cleanup for a
// session it never launched, and can be told to fail cleanup outright.
type unprovenBrowser struct {
	*fakeBrowser
	mu       sync.Mutex
	launched map[string]bool
	failing  bool
}

func (b *unprovenBrowser) Launch(ctx context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	b.mu.Lock()
	b.launched[in.SessionID] = true
	b.mu.Unlock()
	return b.fakeBrowser.Launch(ctx, in)
}

func (b *unprovenBrowser) Stop(_ context.Context, id string) ([]domain.RuntimeArtifact, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failing || !b.launched[id] {
		return nil, errors.New("cleanup unconfirmed")
	}
	return []domain.RuntimeArtifact{}, nil
}

func TestStartFailureBeforeLaunchLeavesNoCleanupDebt(t *testing.T) {
	dir := t.TempDir()
	b := &unprovenBrowser{fakeBrowser: newFake(), launched: map[string]bool{}}
	w, err := workspace.New(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Stranded", "proxy": map[string]any{"server": "http://proxy.example.test:8080"}})}, human).Data.Profile
	w.Close()
	// Damage the sealed proxy so start fails before Runtime.Launch is called.
	db, err := sql.Open("sqlite", filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE documents SET secret='damaged' WHERE kind='profile' AND id=?", profile.ID); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if w, err = workspace.New(dir, b); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Execute(context.Background(), domain.Command{Type: "session.start", ProfileID: profile.ID}, human); err == nil {
		t.Fatal("start succeeded with an unreadable proxy")
	}
	// The session never launched, so neither restart recovery nor deletion may
	// demand runtime cleanup proof for it.
	w.Close()
	if w, err = workspace.New(dir, b); err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range state.Sessions {
		if s.CleanupPending {
			t.Fatalf("session that never launched retained cleanup debt: %+v", s)
		}
	}
	run(t, w, domain.Command{Type: "profile.delete", ProfileID: profile.ID}, human)
}

// bootstrapHuman opens the trusted interface the way its launch URL does.
func bootstrapHuman(t *testing.T, service *api.Server, base string) *http.Cookie {
	t.Helper()
	launch, err := url.Parse(service.LaunchURL(base))
	if err != nil {
		t.Fatal(err)
	}
	request, _ := http.NewRequest(http.MethodGet, base+"/api/bootstrap", nil)
	request.Header.Set("X-Aperture-Bootstrap", strings.TrimPrefix(launch.Fragment, "bootstrap="))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || len(response.Cookies()) != 1 {
		t.Fatalf("human bootstrap failed: %d", response.StatusCode)
	}
	return response.Cookies()[0]
}
