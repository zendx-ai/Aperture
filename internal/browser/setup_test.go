package browser

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOfficialChromeForTestingSetup(t *testing.T) {
	if os.Getenv("APERTURE_TEST_BROWSER_SETUP") != "1" {
		t.Skip("set APERTURE_TEST_BROWSER_SETUP=1 for an isolated official Chrome download")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	root := t.TempDir()
	path, err := SetupBrowser(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(path, filepath.Join(root, "engines", "chrome")+string(filepath.Separator)) {
		t.Fatalf("browser was installed outside private data: %s", path)
	}
	if found := nativeBrowserPath(root); found != path {
		t.Fatalf("installed browser failed digest verification: %s", found)
	}
	out, err := browserVersionOutput(ctx, path, 0)
	if err != nil || !browserVersionPattern.MatchString(out) || runtime.GOOS != "windows" && !strings.Contains(out, "Google Chrome for Testing") {
		t.Fatalf("installed browser version unavailable: %q %v", out, err)
	}
	status, err := New(root).Engines(ctx)
	if err != nil || !status[0].Available {
		t.Fatalf("installed engine not discoverable: %+v %v", status, err)
	}
}

func TestInstalledBrowserDiscoveryCachesMetadataButLaunchChecksDigest(t *testing.T) {
	root := t.TempDir()
	installed := filepath.Join(root, "engines", "chrome", "v1")
	if e := os.MkdirAll(installed, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(installed, "chrome")
	if e := os.WriteFile(path, []byte("first browser"), 0700); e != nil {
		t.Fatal(e)
	}
	sum, e := fileSHA256(path)
	if e != nil {
		t.Fatal(e)
	}
	manifest := map[string]string{"Version": "v1", "Executable": filepath.Join("v1", "chrome"), "SHA256": hex.EncodeToString(sum[:]), "Source": "fixture"}
	b, _ := json.Marshal(manifest)
	if e = os.WriteFile(filepath.Join(root, "engines", "chrome", "manifest.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	r := New(root)
	if got := r.installedNativePath(false); got != path {
		t.Fatalf("installed browser not discovered: %q", got)
	}
	stat, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("other browser"), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(path, stat.ModTime(), stat.ModTime()); e != nil {
		t.Fatal(e)
	}
	if got := r.installedNativePath(false); got != path {
		t.Fatalf("metadata-only discovery unexpectedly changed: %q", got)
	}
	if got := r.installedNativePath(true); got != "" {
		t.Fatalf("launch accepted a modified browser executable: %q", got)
	}
}

func TestBrowserSetupReplacesCorruptInstallWithoutOverwritingActiveFiles(t *testing.T) {
	data := t.TempDir()
	root := filepath.Join(data, "engines", "chrome")
	if e := os.MkdirAll(root, 0700); e != nil {
		t.Fatal(e)
	}
	rel := filepath.Join("chrome-fixture", "chrome")
	stage := func() string {
		t.Helper()
		dir, e := os.MkdirTemp(root, ".stage-")
		if e != nil {
			t.Fatal(e)
		}
		path := filepath.Join(dir, rel)
		if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, []byte("valid-browser"), 0700); e != nil {
			t.Fatal(e)
		}
		return dir
	}
	firstStage := stage()
	sum, e := fileSHA256(filepath.Join(firstStage, rel))
	if e != nil {
		t.Fatal(e)
	}
	first, e := publishBrowserInstall(root, "154.0.8037.92", rel, sum, "fixture", firstStage)
	if e != nil || nativeBrowserPath(data) != first {
		t.Fatalf("first install: %s %v", first, e)
	}
	if e = os.WriteFile(first, []byte("broken-browsr"), 0700); e != nil {
		t.Fatal(e)
	}
	secondStage := stage()
	second, e := publishBrowserInstall(root, "154.0.8037.92", rel, sum, "fixture", secondStage)
	if e != nil || second == first || nativeBrowserPath(data) != second {
		t.Fatalf("corrupt install was not repaired: old=%s new=%s err=%v", first, second, e)
	}
	if _, e = os.Stat(first); e != nil {
		t.Fatalf("previous active browser files were removed: %v", e)
	}
	thirdStage := stage()
	reused, e := publishBrowserInstall(root, "154.0.8037.92", rel, sum, "fixture", thirdStage)
	if e != nil || reused != second {
		t.Fatalf("verified generation was not reused: %s %v", reused, e)
	}
}
