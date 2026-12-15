package browser

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/google/uuid"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// SetupBrowser installs the current official Chrome for Testing Stable release
// into the private data directory and records the exact binary digest/version.
func SetupBrowser(ctx context.Context, dataDir string) (string, error) {
	platform := map[string]string{"darwin/amd64": "mac-x64", "darwin/arm64": "mac-arm64", "linux/amd64": "linux64", "linux/arm64": "linux-arm64", "windows/amd64": "win64"}[runtime.GOOS+"/"+runtime.GOARCH]
	if platform == "" {
		return "", fmt.Errorf("no Chrome for Testing build for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	root := filepath.Join(dataDir, "engines", "chrome")
	if e := os.MkdirAll(root, 0700); e != nil {
		return "", e
	}
	client := &http.Client{Timeout: 30 * time.Second}
	req, e := http.NewRequestWithContext(ctx, "GET", "https://googlechromelabs.github.io/chrome-for-testing/last-known-good-versions-with-downloads.json", nil)
	if e != nil {
		return "", e
	}
	res, e := client.Do(req)
	if e != nil {
		return "", e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("Chrome release catalog returned %d", res.StatusCode)
	}
	var catalog struct {
		Channels map[string]struct {
			Version   string `json:"version"`
			Downloads map[string][]struct {
				Platform string `json:"platform"`
				URL      string `json:"url"`
			} `json:"downloads"`
		} `json:"channels"`
	}
	if e = json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&catalog); e != nil {
		return "", e
	}
	stable := catalog.Channels["Stable"]
	if stable.Version == "" {
		return "", fmt.Errorf("stable Chrome release is unavailable")
	}
	var source string
	for _, entry := range stable.Downloads["chrome"] {
		if entry.Platform == platform {
			source = entry.URL
			break
		}
	}
	u, e := url.Parse(source)
	if e != nil || u.Scheme != "https" || u.Host != "storage.googleapis.com" || !strings.HasPrefix(u.Path, "/chrome-for-testing-public/"+stable.Version+"/") {
		return "", fmt.Errorf("stable Chrome download source is not the expected Google endpoint")
	}
	tmp, e := os.MkdirTemp(root, ".download-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(tmp)
	archive := filepath.Join(tmp, "chrome.zip")
	req, e = http.NewRequestWithContext(ctx, "GET", source, nil)
	if e != nil {
		return "", e
	}
	res, e = (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if e != nil {
		return "", e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("Chrome download returned %d", res.StatusCode)
	}
	f, e := os.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	md5sum := md5.New()
	n, e := io.Copy(io.MultiWriter(f, md5sum), io.LimitReader(res.Body, 1<<30))
	closeErr := f.Close()
	if e != nil {
		return "", e
	}
	if closeErr != nil {
		return "", closeErr
	}
	if n >= 1<<30 {
		return "", fmt.Errorf("Chrome archive exceeded 1 GiB")
	}
	for _, part := range strings.Split(res.Header.Get("X-Goog-Hash"), ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "md5=") {
			expected, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(part, "md5="))
			if err != nil || !bytes.Equal(expected, md5sum.Sum(nil)) {
				return "", fmt.Errorf("Chrome archive transfer checksum did not match")
			}
		}
	}
	reader, e := zip.OpenReader(archive)
	if e != nil {
		return "", e
	}
	defer reader.Close()
	stage := filepath.Join(tmp, "unpacked")
	if e = os.MkdirAll(stage, 0700); e != nil {
		return "", e
	}
	type pendingLink struct{ path, target string }
	links := []pendingLink{}
	var expanded int64
	for _, item := range reader.File {
		name := filepath.Clean(item.Name)
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("Chrome archive contains an unsafe path")
		}
		target := filepath.Join(stage, name)
		if !strings.HasPrefix(target, stage+string(filepath.Separator)) {
			return "", fmt.Errorf("Chrome archive escapes its destination")
		}
		if item.FileInfo().IsDir() {
			if e = os.MkdirAll(target, 0700); e != nil {
				return "", e
			}
			continue
		}
		if item.Mode()&os.ModeSymlink != 0 {
			if item.UncompressedSize64 > 4096 {
				return "", fmt.Errorf("Chrome archive symlink target is too long")
			}
			src, err := item.Open()
			if err != nil {
				return "", err
			}
			content, err := io.ReadAll(io.LimitReader(src, 4097))
			_ = src.Close()
			if err != nil {
				return "", err
			}
			link := string(content)
			if link == "" || filepath.IsAbs(link) {
				return "", fmt.Errorf("Chrome archive has an unsafe symlink")
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), link))
			if !strings.HasPrefix(resolved, stage+string(filepath.Separator)) {
				return "", fmt.Errorf("Chrome archive symlink escapes its destination")
			}
			links = append(links, pendingLink{target, link})
			continue
		}
		if expanded+int64(item.UncompressedSize64) > 2<<30 {
			return "", fmt.Errorf("Chrome archive expands beyond 2 GiB")
		}
		expanded += int64(item.UncompressedSize64)
		if e = os.MkdirAll(filepath.Dir(target), 0700); e != nil {
			return "", e
		}
		src, e := item.Open()
		if e != nil {
			return "", e
		}
		dst, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			src.Close()
			return "", e
		}
		_, e = io.Copy(dst, src)
		_ = src.Close()
		ce := dst.Close()
		if e != nil {
			return "", e
		}
		if ce != nil {
			return "", ce
		}
		if item.Mode()&0111 != 0 {
			_ = os.Chmod(target, 0700)
		}
	}
	realStage, err := filepath.EvalSymlinks(stage)
	if err != nil {
		return "", err
	}
	for _, link := range links {
		parent, err := filepath.EvalSymlinks(filepath.Dir(link.path))
		if err != nil {
			return "", err
		}
		if parent != realStage && !strings.HasPrefix(parent, realStage+string(filepath.Separator)) {
			return "", fmt.Errorf("Chrome archive symlink parent escapes its destination")
		}
		if err = os.Symlink(link.target, link.path); err != nil {
			return "", err
		}
	}
	for _, link := range links {
		resolved, err := filepath.EvalSymlinks(link.path)
		if err != nil {
			return "", err
		}
		if !strings.HasPrefix(resolved, realStage+string(filepath.Separator)) {
			return "", fmt.Errorf("Chrome archive symlink resolves outside its destination")
		}
	}
	rel := map[string]string{"mac-x64": "chrome-mac-x64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing", "mac-arm64": "chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing", "linux64": "chrome-linux64/chrome", "linux-arm64": "chrome-linux-arm64/chrome", "win64": "chrome-win64/chrome.exe"}[platform]
	bin := filepath.Join(stage, rel)
	if st, e := os.Stat(bin); e != nil || st.IsDir() {
		return "", fmt.Errorf("Chrome archive lacks its executable")
	}
	_ = os.Chmod(bin, 0700)
	versionOutput, e := exec.CommandContext(ctx, bin, "--version").Output()
	if e != nil || !strings.Contains(string(versionOutput), stable.Version) {
		return "", fmt.Errorf("downloaded Chrome version did not match %s", stable.Version)
	}
	sum, e := fileSHA256(bin)
	if e != nil {
		return "", e
	}
	return publishBrowserInstall(root, stable.Version, rel, sum, source, stage)
}
func publishBrowserInstall(root, version, rel string, sum [32]byte, source, stage string) (string, error) {
	current := nativeBrowserPath(filepath.Dir(filepath.Dir(root)))
	if current != "" {
		if b, e := os.ReadFile(filepath.Join(root, "manifest.json")); e == nil {
			var previous struct{ Version, SHA256 string }
			if json.Unmarshal(b, &previous) == nil && previous.Version == version && previous.SHA256 == hex.EncodeToString(sum[:]) {
				return current, nil
			}
		}
	}
	generation := version + "-" + hex.EncodeToString(sum[:6]) + "-" + uuid.NewString()[:8]
	installed := filepath.Join(root, generation)
	if e := os.Rename(stage, installed); e != nil {
		return "", e
	}
	manifest := struct{ Version, Executable, SHA256, Source string }{version, filepath.Join(generation, rel), hex.EncodeToString(sum[:]), source}
	b, e := json.Marshal(manifest)
	if e != nil {
		return "", e
	}
	tempManifest := filepath.Join(root, "manifest."+uuid.NewString()+".tmp")
	if e = os.WriteFile(tempManifest, b, 0600); e != nil {
		return "", e
	}
	defer os.Remove(tempManifest)
	if e = os.Rename(tempManifest, filepath.Join(root, "manifest.json")); e != nil {
		return "", e
	}
	return filepath.Join(root, manifest.Executable), nil
}
func nativeBrowserPath(dataDir string) string {
	root := filepath.Join(dataDir, "engines", "chrome")
	b, e := os.ReadFile(filepath.Join(root, "manifest.json"))
	if e != nil {
		return ""
	}
	var v struct{ Version, Executable, SHA256 string }
	if json.Unmarshal(b, &v) != nil || v.Version == "" || v.Executable == "" || v.SHA256 == "" {
		return ""
	}
	path := filepath.Join(root, filepath.Clean(v.Executable))
	if !strings.HasPrefix(path, root+string(filepath.Separator)) {
		return ""
	}
	sum, e := fileSHA256(path)
	if e != nil {
		return ""
	}
	if hex.EncodeToString(sum[:]) != v.SHA256 {
		return ""
	}
	return path
}
func fileSHA256(path string) ([32]byte, error) {
	var result [32]byte
	f, e := os.Open(path)
	if e != nil {
		return result, e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return result, e
	}
	copy(result[:], h.Sum(nil))
	return result, nil
}

// SetupFingerprint builds the pinned worker recipe; the Dockerfile checks the
// downloaded Chromium archive hash and the resulting labels are verified here.
func SetupFingerprint(ctx context.Context, dockerDir string) error {
	assets := []string{"Dockerfile", "entrypoint.sh", "ENGINE-NOTICE.md", "FINGERPRINT-LICENSE.txt"}
	for _, name := range assets {
		if _, e := os.Stat(filepath.Join(dockerDir, name)); e != nil {
			return fmt.Errorf("worker asset %s is unavailable: %w", name, e)
		}
	}
	buildDir := dockerDir
	repoRoot := filepath.Dir(dockerDir)
	_, modErr := os.Stat(filepath.Join(repoRoot, "go.mod"))
	prebuilt := filepath.Join(dockerDir, "aperture-worker-relay")
	prebuiltInfo, preErr := os.Stat(prebuilt)
	// Always compile a fresh relay binary inside a source checkout so edits are never masked by a stale binary.
	if modErr == nil || preErr != nil || !prebuiltInfo.Mode().IsRegular() || prebuiltInfo.Size() == 0 {
		if modErr != nil {
			return fmt.Errorf("worker asset aperture-worker-relay is unavailable outside source tree")
		}
		stage, err := os.MkdirTemp("", "aperture-worker-build-*")
		if err != nil {
			return fmt.Errorf("stage worker build context: %w", err)
		}
		defer os.RemoveAll(stage)
		for _, name := range assets {
			data, err := os.ReadFile(filepath.Join(dockerDir, name))
			if err != nil {
				return fmt.Errorf("copy worker asset %s: %w", name, err)
			}
			mode := os.FileMode(0644)
			if name == "entrypoint.sh" {
				mode = 0755
			}
			if err := os.WriteFile(filepath.Join(stage, name), data, mode); err != nil {
				return fmt.Errorf("stage worker asset %s: %w", name, err)
			}
		}
		goBin := "go"
		if resolved, err := exec.LookPath("go"); err == nil {
			goBin = resolved
		} else if goroot := runtime.GOROOT(); goroot != "" {
			candidate := filepath.Join(goroot, "bin", "go")
			if _, stErr := os.Stat(candidate); stErr == nil {
				goBin = candidate
			}
		}
		relayCmd := exec.CommandContext(ctx, goBin, "build", "-trimpath", "-ldflags=-s -w", "-o", filepath.Join(stage, "aperture-worker-relay"), "./cmd/aperture-worker-relay")
		relayCmd.Dir = repoRoot
		relayCmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
		if out, err := relayCmd.CombinedOutput(); err != nil {
			return fmt.Errorf("build worker proxy relay: %w: %s", err, strings.TrimSpace(string(out)))
		}
		buildDir = stage
	}
	out, e := docker(ctx, 15*time.Second, "info", "--format", "{{.OSType}}")
	if e != nil || out != "linux" {
		return fmt.Errorf("start Docker Desktop with Linux containers")
	}
	path := dockerBinary()
	build := exec.CommandContext(ctx, path, "build", "--platform", "linux/amd64", "--tag", fingerprintImage, buildDir)
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if e = build.Run(); e != nil {
		return fmt.Errorf("fingerprint image build failed: %w", e)
	}
	if a := fingerprintAvailability(ctx); !a.available {
		return fmt.Errorf("built worker did not match pinned engine and pointer metadata: %s", a.reason)
	}
	return nil
}
