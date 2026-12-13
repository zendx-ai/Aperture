package browser

import (
	"aperture/internal/domain"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const nativeCanvasVersion = "150.0.7871.186"

const nativeCanvasSource = "4ff4b64971c8097631a4f17d2f7fb050e8ede62b1b3c0f1ef0a1fffcac11bbb7"

const nativeCanvasPatch = "33f01a111bb7178dd4cd3f9271227e46b5649f94486b6652cc386c6cdbb7a306"

func canvasEngineRoot(dataDir string) string {
	return filepath.Join(dataDir, "engines", "native-canvas")
}

// SetupNativeCanvas installs a locally built export without replacing any
// existing engine build or browser profile. The build's whole app is checked,
// including the framework that contains the engine code on macOS.
func SetupNativeCanvas(ctx context.Context, dataDir, exportDir string) (string, error) {
	canonical, err := filepath.EvalSymlinks(exportDir)
	if err != nil {
		return "", err
	}
	exportDir, err = filepath.Abs(canonical)
	if err != nil {
		return "", err
	}
	receipt, _, err := readNativeCanvasReceipt(exportDir)
	if err != nil {
		return "", err
	}
	if err = nativeCanvasHostMatch(receipt); err != nil {
		return "", err
	}
	root := canvasEngineRoot(dataDir)
	if err = os.MkdirAll(filepath.Join(root, "builds"), 0700); err != nil {
		return "", err
	}
	buildID := receipt.buildID()
	destination := filepath.Join(root, "builds", buildID)
	if _, statErr := os.Lstat(destination); statErr == nil {
		if _, err = verifyNativeCanvas(ctx, exportDir); err != nil {
			return "", err
		}
		if _, err = verifyNativeCanvasBuild(ctx, destination, buildID); err != nil {
			return "", errors.New("an existing native engine build failed verification; preserve it and install a fresh verified build")
		}
	} else if !os.IsNotExist(statErr) {
		return "", statErr
	} else {
		stage, err := os.MkdirTemp(filepath.Join(root, "builds"), ".install-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(stage)
		if err = copyNativeCanvas(ctx, exportDir, stage, receipt); err != nil {
			return "", err
		}
		if _, err = verifyNativeCanvasBuild(ctx, stage, buildID); err != nil {
			return "", err
		}
		if err = os.Rename(stage, destination); err != nil {
			// A simultaneous installer may have installed this same immutable build.
			if _, verifyErr := verifyNativeCanvasBuild(ctx, destination, buildID); verifyErr != nil {
				return "", err
			}
		}
	}
	if err = domain.WritePrivateFile(filepath.Join(root, receipt.pointerName()), []byte(buildID+"\n")); err != nil {
		return "", err
	}
	return filepath.Join(destination, filepath.FromSlash(receipt.Executable)), nil
}

// inspectNativeCanvasPath is read-only and deliberately avoids a whole-bundle
// hash on every workspace state poll. Launch preparation performs that hash.
func inspectNativeCanvasPath(ctx context.Context, dataDir string) (string, error) {
	buildID, _, err := nativeCanvasSelection(dataDir, "")
	if err != nil {
		return "", err
	}
	return nativeCanvasBuildPath(ctx, dataDir, buildID, false)
}

// prepareNativeCanvasProfileLaunch verifies every bundle byte before binding
// an unpinned profile to that exact immutable build.
func prepareNativeCanvasProfileLaunch(ctx context.Context, dataDir, profileDir string) (string, error) {
	buildID, newPin, err := nativeCanvasSelection(dataDir, profileDir)
	if err != nil {
		return "", err
	}
	path, err := nativeCanvasBuildPath(ctx, dataDir, buildID, true)
	if err != nil {
		return "", err
	}
	if newPin && profileDir != "" {
		if err = pinNativeCanvas(profileDir, buildID); err != nil {
			return "", err
		}
	}
	return path, nil
}

func nativeCanvasSelection(dataDir, profileDir string) (string, bool, error) {
	platform, err := nativeCanvasHostPlatform()
	if err != nil {
		return "", false, err
	}
	if _, ok := nativeCanvasPlatforms[platform]; !ok {
		return "", false, fmt.Errorf("the native Canvas engine has no build for %s", platform)
	}
	if profileDir != "" {
		pin, readErr := readNativeCanvasMetadata(filepath.Join(profileDir, ".aperture-native-build"), 128)
		if readErr == nil {
			if !isDigest(strings.TrimSpace(string(pin))) {
				return "", false, errors.New("the saved profile engine pin is invalid; restore a verified checkpoint or create a new profile")
			}
			return strings.TrimSpace(string(pin)), false, nil
		}
		if !os.IsNotExist(readErr) {
			return "", false, errors.New("the saved profile engine pin could not be read; restore a verified checkpoint or create a new profile")
		}
	}
	if _, reviewed := nativeCanvasReviewedRecipes[platform]; !reviewed {
		return "", true, fmt.Errorf("a reviewed native Canvas build for %s is not available yet", platform)
	}
	current, err := readNativeCanvasMetadata(filepath.Join(canvasEngineRoot(dataDir), "current."+platform), 128)
	if os.IsNotExist(err) && platform == "darwin-amd64" {
		current, err = readNativeCanvasMetadata(filepath.Join(canvasEngineRoot(dataDir), "current"), 128)
	}
	if err != nil || !isDigest(strings.TrimSpace(string(current))) {
		return "", false, errors.New("install the native Canvas engine with setup-native-fingerprint")
	}
	return strings.TrimSpace(string(current)), true, nil
}

func nativeCanvasBuildPath(ctx context.Context, dataDir, buildID string, verify bool) (string, error) {
	build := filepath.Join(canvasEngineRoot(dataDir), "builds", buildID)
	receipt, _, err := readNativeCanvasReceipt(build)
	if err == nil && receipt.buildID() != buildID {
		err = errors.New("native engine receipt does not match its selected build")
	}
	if err == nil {
		if hostErr := nativeCanvasHostMatch(receipt); hostErr != nil {
			return "", hostErr
		}
	}
	if err == nil && verify {
		receipt, err = verifyNativeCanvasBuild(ctx, build, buildID)
	}
	if err != nil {
		return "", errors.New("the native Canvas engine failed verification; run setup-native-fingerprint with a verified build")
	}
	path := filepath.Join(build, filepath.FromSlash(receipt.Executable))
	if info, err := os.Stat(path); err != nil || !runnable(info) {
		return "", errors.New("the native Canvas engine executable is unavailable")
	}
	return path, nil
}

func pinNativeCanvas(profileDir, buildID string) error {
	file, err := os.CreateTemp(profileDir, ".native-pin-")
	if err != nil {
		return errors.New("the profile engine pin could not be created")
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(buildID + "\n")
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return errors.New("the profile engine pin could not be saved")
	}
	pinPath := filepath.Join(profileDir, ".aperture-native-build")
	if err = os.Link(file.Name(), pinPath); err != nil {
		existing, readErr := readNativeCanvasMetadata(pinPath, 128)
		if readErr != nil || strings.TrimSpace(string(existing)) != buildID {
			return errors.New("the profile engine pin changed during launch; retry the operation")
		}
	}
	return nil
}

// ProfileEngines reports the build a saved native Canvas profile would use.
// Receipt checks are shared by build within this snapshot; full bundle hashing
// happens at launch, without turning every workspace poll into a browser hash.
func (r *Runtime) ProfileEngines(ctx context.Context, profiles map[string]string) (map[string]domain.EngineAvailability, error) {
	statuses := map[string]domain.EngineAvailability{}
	builds := map[string]domain.EngineAvailability{}
	for id, dir := range profiles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		buildID, _, err := nativeCanvasSelection(r.dataDir, dir)
		if err != nil {
			statuses[id] = domain.EngineAvailability{Reason: err.Error()}
			continue
		}
		status, checked := builds[buildID]
		if !checked {
			_, err = nativeCanvasBuildPath(ctx, r.dataDir, buildID, false)
			status.Available = err == nil
			if err != nil {
				status.Reason = err.Error()
			} else {
				version := nativeCanvasVersion
				status.Version = &version
			}
			builds[buildID] = status
		}
		statuses[id] = status
	}
	return statuses, nil
}

func nativeCanvasHostMatch(receipt nativeCanvasReceipt) error {
	host, err := nativeCanvasHostPlatform()
	if err != nil {
		return err
	}
	if receipt.Platform != host {
		return fmt.Errorf("native engine build targets %s, but this host is %s; use a matching verified build", receipt.Platform, host)
	}
	return nil
}
