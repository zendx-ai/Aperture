package browser

import (
	"aperture/internal/domain"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func requireNativeChrome(t *testing.T) {
	t.Helper()
	r := New(t.TempDir())
	defer r.runtimeCancel()
	if len(r.nativeCandidates("new")) == 0 {
		t.Skip("native Chrome unavailable")
	}
}
func testRuntime(t *testing.T, root string) *Runtime {
	t.Helper()
	r := New(root)
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("runtime cleanup: %v", err)
		}
	})
	return r
}
func prepareTestDirectories(t *testing.T, root string) {
	t.Helper()
	for _, name := range []string{"profile", "artifacts", "uploads"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
}
func sessionLaunch(root, id string, profile domain.Profile, opts ...func(*domain.RuntimeLaunch)) domain.RuntimeLaunch {
	in := domain.RuntimeLaunch{SessionID: id, Profile: profile, DataDir: filepath.Join(root, "profile"), ArtifactDir: filepath.Join(root, "artifacts"), UploadDir: filepath.Join(root, "uploads"), Display: domain.DisplayHeadless}
	if profile.Engine == "fingerprint" {
		in.Display = domain.DisplayWindow
	}
	for _, option := range opts {
		option(&in)
	}
	return in
}
func startSession(t *testing.T, root string, ctx context.Context, id string, profile domain.Profile, opts ...func(*domain.RuntimeLaunch)) (*Runtime, domain.RuntimeSessionInfo, error) {
	t.Helper()
	r := testRuntime(t, root)
	in := sessionLaunch(root, id, profile, opts...)
	info, err := r.Launch(ctx, in)
	if err != nil {
		return r, info, err
	}
	t.Cleanup(func() {
		if _, err := r.Stop(context.Background(), in.SessionID); err != nil {
			t.Errorf("session cleanup: %v", err)
		}
	})
	return r, info, nil
}
