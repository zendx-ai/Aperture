package release

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"aperture/internal/buildinfo"
)

// Series tags can trigger a build, but the artifacts always carry the
// full, checked-in product version, including any prerelease suffix.
func matchesVersionTag(tag, version string) bool {
	if strings.TrimPrefix(tag, "v") == version {
		return true
	}
	parts := strings.SplitN(version, ".", 3)
	return len(parts) == 3 && (tag == "v"+parts[0] || tag == "v"+parts[0]+"."+parts[1])
}

func SourceIdentity() (buildinfo.Info, error) {
	info := buildinfo.Current()
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`).MatchString(info.Version) {
		return info, errors.New("invalid product version")
	}
	revision, err := exec.Command("git", "rev-parse", "HEAD").Output()
	if err != nil {
		return info, err
	}
	info.Revision = strings.TrimSpace(string(revision))
	if !regexp.MustCompile(`^[a-f0-9]{40,64}$`).MatchString(info.Revision) {
		return info, errors.New("invalid source revision")
	}
	status, err := exec.Command("git", "status", "--porcelain", "--untracked-files=normal").Output()
	if err != nil {
		return info, err
	}
	info.Dirty = len(status) > 0
	tag, _ := exec.Command("git", "describe", "--tags", "--exact-match", "HEAD").Output()
	if len(tag) > 0 && !matchesVersionTag(strings.TrimSpace(string(tag)), info.Version) {
		return info, errors.New("git tag disagrees with product VERSION")
	}
	info.BuiltAt = time.Now().UTC().Format(time.RFC3339)
	if epoch := os.Getenv("SOURCE_DATE_EPOCH"); epoch != "" {
		seconds, parseErr := strconv.ParseInt(epoch, 10, 64)
		if parseErr != nil || seconds < 0 {
			return info, errors.New("invalid SOURCE_DATE_EPOCH")
		}

		info.BuiltAt = time.Unix(seconds, 0).UTC().Format(time.RFC3339)
	}
	return info, nil
}
func Build(output string, desktop bool, info buildinfo.Info) error {
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	ldflags := fmt.Sprintf("-s -w -X aperture/internal/buildinfo.Version=%s -X aperture/internal/buildinfo.Revision=%s -X aperture/internal/buildinfo.BuiltAt=%s -X aperture/internal/buildinfo.Dirty=%t", info.Version, info.Revision, info.BuiltAt, info.Dirty)
	target := "./cmd/aperture"
	args := []string{"build", "-trimpath", "-buildvcs=false"}
	if desktop {
		target = "./cmd/aperture-desktop"
		args = append(args, "-tags", "production")
		if strings.HasPrefix(info.Platform, "darwin/") {
			ldflags += " -extldflags=-mmacosx-version-min=15.0"
		}
	}
	args = append(args, "-ldflags", ldflags, "-o", output, target)
	cmd := exec.Command("go", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(), "MACOSX_DEPLOYMENT_TARGET=15.0")
	return cmd.Run()
}
