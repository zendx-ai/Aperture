package browser

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type nativeCanvasEntry struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	Mode   uint32 `json:"mode"`
	SHA256 string `json:"sha256"`
	Target string `json:"target"`
}

func readNativeCanvasMetadata(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("native engine metadata must be a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("native engine metadata changed while opening it")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("native engine metadata exceeded its size bound")
	}
	return data, nil
}

func verifyNativeCanvasBuild(ctx context.Context, root, expected string) (nativeCanvasReceipt, error) {
	receipt, err := verifyNativeCanvas(ctx, root)
	if err == nil && receipt.buildID() != expected {
		err = errors.New("native engine receipt does not match the selected immutable build")
	}
	return receipt, err
}

func verifyNativeCanvas(ctx context.Context, root string) (nativeCanvasReceipt, error) {
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nativeCanvasReceipt{}, err
	}
	root, err = filepath.Abs(canonical)
	if err != nil {
		return nativeCanvasReceipt{}, err
	}
	receipt, manifest, err := readNativeCanvasReceipt(root)
	if err != nil {
		return receipt, err
	}
	var entries []nativeCanvasEntry
	if json.Unmarshal(manifest, &entries) != nil || len(entries) == 0 || len(entries) > 100000 {
		return receipt, errors.New("native engine bundle manifest is invalid")
	}
	bundle := filepath.Join(root, receipt.Bundle)
	if info, err := os.Lstat(bundle); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return receipt, errors.New("native engine app must be a directory inside its export")
	}
	seenTypes := make(map[string]string, len(entries))
	seenFolded := map[string]bool{}
	type verifyFileJob struct {
		index int
		entry nativeCanvasEntry
		path  string
	}
	fileJobs := make([]verifyFileJob, 0, len(entries))
	for i, entry := range entries {
		if err = ctx.Err(); err != nil {
			return receipt, err
		}
		if _, seen := seenTypes[entry.Path]; !safeBundlePath(entry.Path) || seen {
			return receipt, errors.New("native engine bundle contains an invalid or duplicate path")
		}
		if receipt.Platform == "windows-amd64" {
			folded := strings.ToLower(entry.Path)
			if seenFolded[folded] || invalidWindowsBundlePath(entry.Path) {
				return receipt, errors.New("native engine bundle contains a Windows path collision or invalid name")
			}
			seenFolded[folded] = true
		}
		seenTypes[entry.Path] = entry.Type
		path := filepath.Join(bundle, filepath.FromSlash(entry.Path))
		switch entry.Type {
		case "file":
			fileJobs = append(fileJobs, verifyFileJob{index: i, entry: entry, path: path})
		case "symlink":
			info, err := os.Lstat(path)
			if err != nil {
				return receipt, fmt.Errorf("native engine bundle file is missing: %s", entry.Path)
			}
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil || !withinBundle(bundle, resolved) {
				return receipt, errors.New("native engine file escapes the bundle")
			}
			actual, err := os.Readlink(path)
			if err != nil || info.Mode()&os.ModeSymlink == 0 || actual != entry.Target || filepath.IsAbs(actual) {
				return receipt, errors.New("native engine bundle has an invalid symlink")
			}
		default:
			return receipt, errors.New("native engine bundle has an unsupported file type")
		}
	}
	// Schedule largest files first so the 625 MiB framework overlaps small files.
	sort.Slice(fileJobs, func(i, j int) bool {
		if fileJobs[i].entry.Size != fileJobs[j].entry.Size {
			return fileJobs[i].entry.Size > fileJobs[j].entry.Size
		}
		return fileJobs[i].index < fileJobs[j].index
	})
	entryErrs := make([]error, len(entries))
	var nextIdx sync.Mutex
	jobCursor := 0
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()
	workers := min(runtime.GOMAXPROCS(0), 8, max(1, len(fileJobs)))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 256<<10)
			for {
				if workerCtx.Err() != nil {
					return
				}
				nextIdx.Lock()
				if jobCursor >= len(fileJobs) {
					nextIdx.Unlock()
					return
				}
				job := fileJobs[jobCursor]
				jobCursor++
				nextIdx.Unlock()
				if err := verifyNativeCanvasFile(workerCtx, ctx, bundle, job.path, job.entry, buf); err != nil {
					entryErrs[job.index] = err
				}
			}
		}()
	}
	walkErr := filepath.WalkDir(bundle, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(bundle, path)
		if _, seen := seenTypes[filepath.ToSlash(relative)]; err != nil || !seen {
			return errors.New("native engine bundle contains an unrecorded file")
		}
		return workerCtx.Err()
	})
	if walkErr != nil {
		cancelWorkers()
	}
	wg.Wait()
	if err = ctx.Err(); err != nil {
		return receipt, err
	}
	if walkErr != nil {
		return receipt, walkErr
	}
	for _, err := range entryErrs {
		if err != nil {
			return receipt, err
		}
	}
	executableRelative := strings.TrimPrefix(receipt.Executable, receipt.Bundle+"/")
	if _, seen := seenTypes[executableRelative]; !seen {
		return receipt, errors.New("native engine executable is missing from the manifest")
	}
	if receipt.hasLayout() {
		if err := verifyNativeCanvasLayout(bundle, receipt, seenTypes); err != nil {
			return receipt, err
		}
	}
	return receipt, nil
}

func safeBundlePath(path string) bool {
	return path != "" && path != "." && !strings.Contains(path, "\\") && !filepath.IsAbs(path) && filepath.ToSlash(filepath.Clean(path)) == path && path != ".." && !strings.HasPrefix(path, "../")
}

func withinBundle(bundle, path string) bool {
	relative, err := filepath.Rel(bundle, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

func verifyNativeCanvasFile(workerCtx, parentCtx context.Context, bundle, path string, entry nativeCanvasEntry, buf []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("native engine bundle file is missing: %s", entry.Path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !withinBundle(bundle, resolved) {
		return errors.New("native engine file escapes the bundle")
	}
	if !info.Mode().IsRegular() || info.Size() != entry.Size || uint32(info.Mode().Perm()) != entry.Mode || !isDigest(entry.SHA256) {
		return fmt.Errorf("native engine bundle metadata changed: %s", entry.Path)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	opened, statErr := f.Stat()
	if statErr != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() != entry.Size {
		_ = f.Close()
		return fmt.Errorf("native engine bundle metadata changed: %s", entry.Path)
	}
	h := sha256.New()
	for chunk := 0; ; chunk++ {
		if chunk&7 == 0 {
			if err := parentCtx.Err(); err != nil {
				_ = f.Close()
				return err
			}
			if workerCtx.Err() != nil {
				_ = f.Close()
				return nil
			}
		}
		n, readErr := f.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = f.Close()
			return fmt.Errorf("native engine bundle checksum changed: %s", entry.Path)
		}
	}
	if closeErr := f.Close(); closeErr != nil || hex.EncodeToString(h.Sum(nil)) != entry.SHA256 {
		return fmt.Errorf("native engine bundle checksum changed: %s", entry.Path)
	}
	return nil
}

func copyRegularFile(source, target string, mode fs.FileMode) error {
	lstat, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !lstat.Mode().IsRegular() {
		return errors.New("unsupported engine artifact file")
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	stat, statErr := input.Stat()
	if statErr != nil || !os.SameFile(lstat, stat) || !stat.Mode().IsRegular() {
		_ = input.Close()
		if statErr != nil {
			return statErr
		}
		return errors.New("unsupported engine artifact file")
	}
	output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
	if err != nil {
		_ = input.Close()
		return err
	}
	_, err = io.Copy(output, input)
	inputCloseErr := input.Close()
	if err == nil {
		err = output.Chmod(mode.Perm())
	}
	closeErr := output.Close()
	if err != nil {
		return err
	}
	if inputCloseErr != nil {
		return inputCloseErr
	}
	return closeErr
}

func copyNativeCanvas(ctx context.Context, source, destination string, receipt nativeCanvasReceipt) error {
	names := receipt.metadataFiles()
	for _, name := range names {
		err := filepath.WalkDir(filepath.Join(source, name), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			relative, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			target := filepath.Join(destination, relative)
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return os.MkdirAll(target, info.Mode().Perm())
			}
			if info.Mode()&os.ModeSymlink != 0 {
				link, err := os.Readlink(path)
				if err != nil {
					return err
				}
				return os.Symlink(link, target)
			}
			if !info.Mode().IsRegular() {
				return errors.New("unsupported engine artifact file")
			}
			return cloneOrCopyFile(path, target, info.Mode().Perm())
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func verifyNativeCanvasLayout(bundle string, receipt nativeCanvasReceipt, seenTypes map[string]string) error {
	layout := nativeCanvasPlatforms[receipt.Platform]
	for _, required := range layout.required {
		if seenTypes[required] != "file" {
			return fmt.Errorf("native engine bundle is missing required %s file", required)
		}
	}
	for _, required := range layout.links {
		if seenTypes[required] != "symlink" {
			return fmt.Errorf("native engine bundle is missing required %s link", required)
		}
	}
	executable := strings.TrimPrefix(receipt.Executable, receipt.Bundle+"/")
	seen := map[string]bool{}
	for _, binaryPath := range append([]string{executable}, layout.binaries...) {
		if seen[binaryPath] {
			continue
		}
		seen[binaryPath] = true
		path := filepath.Join(bundle, filepath.FromSlash(binaryPath))
		if err := checkNativeCanvasBinary(path, receipt.Platform); err != nil {
			return err
		}
		if receipt.Platform != "windows-amd64" {
			info, err := os.Stat(path)
			if err != nil || !runnable(info) {
				if binaryPath == executable {
					return errors.New("native engine executable is not runnable")
				}
				return fmt.Errorf("native engine required executable is not runnable: %s", binaryPath)
			}
		}
	}
	return nil
}

// These are artifact layouts, not assertions that the corresponding desktop
// release or rendering stack has passed qualification on that operating system.
type nativeCanvasLayout struct {
	bundle     string
	executable string
	required   []string
	binaries   []string
	links      []string
}

func nativeCanvasMacLayout() nativeCanvasLayout {
	framework := "Contents/Frameworks/Chromium Framework.framework/Versions/" + nativeCanvasVersion
	binaries := []string{
		framework + "/Chromium Framework",
		framework + "/Helpers/Chromium Helper.app/Contents/MacOS/Chromium Helper",
		framework + "/Helpers/Chromium Helper (Renderer).app/Contents/MacOS/Chromium Helper (Renderer)",
		framework + "/Helpers/Chromium Helper (GPU).app/Contents/MacOS/Chromium Helper (GPU)",
		framework + "/Helpers/Chromium Helper (Alerts).app/Contents/MacOS/Chromium Helper (Alerts)",
		framework + "/Helpers/chrome_crashpad_handler",
		framework + "/Libraries/libEGL.dylib",
		framework + "/Libraries/libGLESv2.dylib",
	}
	required := []string{
		"Contents/Info.plist", "Contents/Resources/ApertureThirdPartyNotices.txt",
		framework + "/Resources/Info.plist",
		framework + "/Helpers/Chromium Helper.app/Contents/Info.plist",
		framework + "/Helpers/Chromium Helper (Renderer).app/Contents/Info.plist",
		framework + "/Helpers/Chromium Helper (GPU).app/Contents/Info.plist",
		framework + "/Helpers/Chromium Helper (Alerts).app/Contents/Info.plist",
		framework + "/Resources/icudtl.dat", framework + "/Resources/resources.pak",
		framework + "/Resources/chrome_100_percent.pak", framework + "/Resources/en.lproj/locale.pak",
	}
	required = append(required, binaries...)
	return nativeCanvasLayout{
		bundle: "Chromium.app", executable: "Chromium.app/Contents/MacOS/Chromium",
		required: required, binaries: binaries,
		links: []string{"Contents/Frameworks/Chromium Framework.framework/Chromium Framework"},
	}
}

var nativeCanvasPlatforms = map[string]nativeCanvasLayout{
	"darwin-amd64": nativeCanvasMacLayout(),
	"darwin-arm64": nativeCanvasMacLayout(),
	"linux-amd64": {bundle: "chromium", executable: "chromium/chrome", required: []string{
		"chrome_crashpad_handler", "icudtl.dat", "resources.pak", "ApertureThirdPartyNotices.txt",
	}, binaries: []string{"chrome_crashpad_handler"}},
	"windows-amd64": {bundle: "Chromium", executable: "Chromium/chrome.exe", required: []string{
		"chrome.dll", "icudtl.dat", "resources.pak", "ApertureThirdPartyNotices.txt",
	}, binaries: []string{"chrome.dll"}},
}

func invalidWindowsBundlePath(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if strings.ContainsAny(segment, ":") || strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
			return true
		}
		stem := strings.ToUpper(strings.SplitN(segment, ".", 2)[0])
		switch stem {
		case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
			return true
		}
	}
	return false
}

// Check the architecture header as well as the manifest hash. The header is
// not a substitute for executing and qualifying the browser on target hardware.
func checkNativeCanvasBinary(path, platform string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	header := make([]byte, 64)
	if _, err := io.ReadFull(f, header); err != nil {
		return errors.New("native engine executable has no complete binary header")
	}
	switch platform {
	case "darwin-amd64", "darwin-arm64":
		if binary.LittleEndian.Uint32(header[:4]) != 0xfeedfacf {
			return errors.New("native engine executable is not a thin 64-bit Mach-O")
		}
		cpu := binary.LittleEndian.Uint32(header[4:8])
		if (platform == "darwin-amd64" && cpu == 0x01000007) || (platform == "darwin-arm64" && cpu == 0x0100000c) {
			return nil
		}
	case "linux-amd64":
		if string(header[:4]) == "\x7fELF" && header[4] == 2 && header[5] == 1 && binary.LittleEndian.Uint16(header[18:20]) == 62 {
			return nil
		}
	case "windows-amd64":
		if string(header[:2]) != "MZ" {
			break
		}
		offset := int64(binary.LittleEndian.Uint32(header[0x3c:0x40]))
		if offset < 64 || offset > 1<<20 {
			break
		}
		pe := make([]byte, 6)
		if _, err := f.ReadAt(pe, offset); err == nil && string(pe[:4]) == "PE\x00\x00" && binary.LittleEndian.Uint16(pe[4:6]) == 0x8664 {
			return nil
		}
	}
	return fmt.Errorf("native engine executable architecture does not match %s", platform)
}
