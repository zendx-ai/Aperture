package browser

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type bundleEntry struct {
	Path   string `json:"path"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
	Mode   uint32 `json:"mode"`
	SHA256 string `json:"sha256"`
	Target string `json:"target"`
}

func readBundleMetadata(path string, limit int64) ([]byte, error) {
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

func isDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

func sha256Hex(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func safeBundlePath(path string) bool {
	return path != "" && path != "." && !strings.Contains(path, "\\") && !filepath.IsAbs(path) && filepath.ToSlash(filepath.Clean(path)) == path && path != ".." && !strings.HasPrefix(path, "../")
}

func withinBundle(bundle, path string) bool {
	relative, err := filepath.Rel(bundle, path)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

func verifyBundleFile(workerCtx, parentCtx context.Context, bundle, path string, entry bundleEntry, buf []byte) error {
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

// These are artifact layouts, not assertions that the corresponding desktop
// release or rendering stack has passed qualification on that operating system.
type bundleLayout struct {
	bundle     string
	executable string
	required   []string
	binaries   []string
	links      []string
}

func macBundleLayout(version string) bundleLayout {
	framework := "Contents/Frameworks/Chromium Framework.framework/Versions/" + version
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
	return bundleLayout{
		bundle: "Chromium.app", executable: "Chromium.app/Contents/MacOS/Chromium",
		required: required, binaries: binaries,
		links: []string{"Contents/Frameworks/Chromium Framework.framework/Chromium Framework"},
	}
}

func bundleLayoutsFor(version string) map[string]bundleLayout {
	mac := macBundleLayout(version)
	return map[string]bundleLayout{
		"darwin-amd64": mac,
		"darwin-arm64": mac,
		"linux-amd64": {bundle: "chromium", executable: "chromium/chrome", required: []string{
			"chrome_crashpad_handler", "icudtl.dat", "resources.pak", "ApertureThirdPartyNotices.txt",
		}, binaries: []string{"chrome_crashpad_handler"}},
		"windows-amd64": {bundle: "Chromium", executable: "Chromium/chrome.exe", required: []string{
			"chrome.dll", "icudtl.dat", "resources.pak", "ApertureThirdPartyNotices.txt",
		}, binaries: []string{"chrome.dll"}},
	}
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
func checkBundleBinary(path, platform string) error {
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
