package release_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"aperture/internal/buildinfo"
	"aperture/internal/release"
)

func TestCandidateInventoryDetectsTamperingAndUnexpectedFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Aperture.app")
	if err := os.MkdirAll(filepath.Join(root, "Contents", "MacOS"), 0755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "Contents", "MacOS", "Aperture")
	os.WriteFile(binary, []byte("known candidate"), 0755)
	manifest, err := release.Inventory(root, buildinfo.Info{Version: "1.2.3", Revision: "0123456789012345678901234567890123456789", Platform: "darwin/amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if err = release.Verify(root, manifest); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(binary, []byte("changed after smoke"), 0755)
	if err = release.Verify(root, manifest); err == nil {
		t.Fatal("changed candidate accepted")
	}
	os.WriteFile(binary, []byte("known candidate"), 0755)
	os.WriteFile(filepath.Join(root, "agent-token"), []byte("private secret"), 0600)
	if err = release.Verify(root, manifest); err == nil {
		t.Fatal("unexpected private file accepted")
	}
}

func TestDependencyNoticesIncludeFrontendAndGoLicenseTexts(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	destination := t.TempDir()
	if err := release.Notices(destination); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(destination, "dependencies.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{`"name": "react"`, `"name": "github.com/wailsapp/wails/v3"`, `"name": "modernc.org/sqlite"`} {
		if !strings.Contains(string(data), name) {
			t.Fatalf("missing dependency %s", name)
		}
	}
	entries, _ := os.ReadDir(destination)
	if len(entries) < 20 {
		t.Fatalf("license texts missing: %d files", len(entries))
	}
}

func TestUnsignedCandidateCannotPassReleaseAudit(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	root := filepath.Join(t.TempDir(), "Aperture.app")
	os.MkdirAll(filepath.Join(root, "Contents", "MacOS"), 0755)
	os.WriteFile(filepath.Join(root, "Contents", "MacOS", "Aperture"), []byte("fixture executable"), 0755)
	manifest, err := release.Inventory(root, buildinfo.Info{Version: "1.2.3", Revision: "0123456789012345678901234567890123456789", Platform: "darwin/amd64", Dirty: true})
	if err != nil {
		t.Fatal(err)
	}
	manifest.SourceSHA256, err = release.SourceHash()
	if err != nil {
		t.Fatal(err)
	}
	if err = release.WriteJSON(release.ManifestPath(root), manifest); err != nil {
		t.Fatal(err)
	}
	logDir := t.TempDir()
	if err := os.Chmod(logDir, 0700); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(logDir, "developer_id.log")
	if err := os.WriteFile(logPath, []byte("old evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(logPath, 0644); err != nil {
		t.Fatal(err)
	}
	report := release.Audit(context.Background(), root, release.AuditOptions{OutputDir: logDir})
	if info, err := os.Lstat(logPath); err != nil || info.Mode().Perm() != 0600 {
		t.Error("rewritten private evidence inherited unsafe access")
	}
	t.Run("reject shared evidence directory", func(t *testing.T) {
		shared := t.TempDir()
		if err := os.Chmod(shared, 0755); err != nil {
			t.Fatal(err)
		}
		rejected := release.Audit(context.Background(), root, release.AuditOptions{OutputDir: shared})
		for _, gate := range rejected.Gates {
			if gate.ID == "evidence_directory" && gate.Status == "FAIL" {
				return
			}
		}
		t.Fatal("accepted unsafe evidence directory")
	})
	if report.ProductionReady {
		t.Fatal("unsigned candidate passed release audit")
	}
	gates := map[string]string{}
	for _, gate := range report.Gates {
		gates[gate.ID] = gate.Status
	}
	for _, id := range []string{"developer_id", "notarization", "gatekeeper", "clean_install"} {
		if gates[id] != "BLOCKED(external)" {
			t.Errorf("%s falsely qualified: %s", id, gates[id])
		}
	}
	for _, id := range []string{"required_checks", "exact_candidate_smoke", "source_snapshot"} {
		if gates[id] != "FAIL" {
			t.Errorf("%s omitted required evidence: %s", id, gates[id])
		}
	}
}

func TestRequiredNativeEvidenceRejectsSkippedAndUnexecutedTests(t *testing.T) {
	for _, output := range []string{`{"Action":"pass","Package":"aperture/internal/browser"}`, `{"Action":"skip","Test":"RealBrowser"}`, `{"Action":"pass","Test":"AnotherTest"}`} {
		if err := release.RequiredTestsPassed([]byte(output), []string{"RealBrowser"}); err == nil {
			t.Fatalf("unverified native test accepted: %s", output)
		}
	}
	if err := release.RequiredTestsPassed([]byte(`{"Action":"pass","Test":"RealBrowser"}`), []string{"RealBrowser"}); err != nil {
		t.Fatal(err)
	}
}

func TestJSONVulnerabilityFindingCannotPassWithExitZero(t *testing.T) {
	output := []byte("{\"config\":{}}\n{\"progress\":{\"message\":\"Checking the code against the vulnerabilities...\"}}\n{\"finding\":{\"osv\":\"GO-2026-6091\"}}")
	if err := release.CheckGoAdvisories(output); err == nil {
		t.Fatal("known vulnerable toolchain passed JSON gate")
	}
	if err := release.CheckGoAdvisories([]byte(`{"config":{}}`)); err == nil {
		t.Fatal("incomplete scan passed")
	}
	clean := []byte("{\"config\":{}}\n{\"progress\":{\"message\":\"Checking the code against the vulnerabilities...\"}}")
	if err := release.CheckGoAdvisories(clean); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateSourceSnapshotPreservesDirtyInputsAndExcludesPrivateWork(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if output, err := exec.Command("git", "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	for path, value := range map[string]string{"cmd/app/main.go": "package main\nfunc main(){}\n", "engine/tools/test_fixture.py": "import unittest\n", "engine/args.gn": "is_debug = false\n", "engine/tools/testdata/receipt.golden": "retained golden bytes\n", "go.mod": "module fixture\ngo 1.26.0\n", "PRODUCT.md": "# Maintained product contract\n", "DESIGN.md": "# Maintained interface contract\n", ".data/agent-token": "private-token", ".references/vendor/private.go": "private-reference", ".scratch/research/raw.json": "private-research", "node_modules/dependency/index.js": "generated dependency"} {
		os.MkdirAll(filepath.Dir(path), 0700)
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hash, err := release.SourceHash()
	if err != nil {
		t.Fatal(err)
	}
	build := buildinfo.Info{Version: "1.2.3", Revision: "0123456789012345678901234567890123456789", Dirty: true, Platform: "darwin/amd64"}
	snapshot := filepath.Join(t.TempDir(), "Candidate.source")
	if err = release.CaptureSource(snapshot, build, hash); err != nil {
		t.Fatal(err)
	}
	if err = release.VerifySourceSnapshot(snapshot, hash, build); err != nil {
		t.Fatal(err)
	}
	metadata, err := release.ReadSourceSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if !metadata.Build.Dirty || len(metadata.Files) != 7 {
		t.Fatalf("unexpected source inventory: %+v", metadata)
	}
	for _, private := range []string{".data", ".references", ".scratch", "node_modules"} {
		if _, err = os.Stat(filepath.Join(snapshot, private)); !os.IsNotExist(err) {
			t.Fatalf("private/generated tree copied: %s", private)
		}
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err = release.RestoreSource(snapshot, restored, hash, build); err != nil {
		t.Fatal(err)
	}
	for path, expected := range map[string]string{"PRODUCT.md": "# Maintained product contract\n", "DESIGN.md": "# Maintained interface contract\n", "engine/tools/test_fixture.py": "import unittest\n", "engine/args.gn": "is_debug = false\n", "engine/tools/testdata/receipt.golden": "retained golden bytes\n"} {
		data, err := os.ReadFile(filepath.Join(restored, path))
		if err != nil || string(data) != expected {
			t.Fatalf("maintained documentation was not restored: %s: %v", path, err)
		}
	}
	t.Chdir(restored)
	if output, err := exec.Command("git", "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("restore git init: %v %s", err, output)
	}
	restoredHash, err := release.SourceHash()
	if err != nil {
		t.Fatal(err)
	}
	if restoredHash != hash {
		t.Fatal("restored source does not reproduce the original input hash")
	}
	os.WriteFile(filepath.Join(snapshot, "cmd/app/main.go"), []byte("altered input"), 0600)
	if err = release.VerifySourceSnapshot(snapshot, hash, build); err == nil {
		t.Fatal("tampered retained source accepted")
	}
}

func TestSourceSnapshotRetainsOnlyShippedSkillFilesAndLicense(t *testing.T) {
	t.Chdir(t.TempDir())
	if output, err := exec.Command("git", "init", "--quiet").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	expected := []string{
		"LICENSE",
		".agents/skills/aperture-browser/SKILL.md",
		".agents/skills/aperture-browser/references/full-feature-recipes.md",
		".agents/skills/aperture-browser/references/mcp-tools.md",
		".agents/skills/aperture-browser/references/page-loading.md",
		".agents/skills/aperture-tasks/SKILL.md",
	}
	excluded := []string{
		".agents/skills/unrelated/SKILL.md",
		".agents/skills/aperture-browser/references/private-notes.md",
		".agents/skills/aperture-tasks/recording.wav",
		"docs/.impeccable/review.md",
		"scripts/recorded-command.wav",
	}
	for _, path := range append(expected, excluded...) {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(path), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hash, err := release.SourceHash()
	if err != nil {
		t.Fatal(err)
	}
	build := buildinfo.Info{Version: "1.2.3", Revision: "0123456789012345678901234567890123456789", Platform: "darwin/amd64"}
	snapshot := filepath.Join(t.TempDir(), "Test.source")
	if err := release.CaptureSource(snapshot, build, hash); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := release.RestoreSource(snapshot, restored, hash, build); err != nil {
		t.Fatal(err)
	}
	for _, path := range expected {
		data, err := os.ReadFile(filepath.Join(restored, path))
		if err != nil || string(data) != path {
			t.Errorf("shipped input missing: %s", path)
		}
	}
	for _, path := range excluded {
		if _, err := os.Stat(filepath.Join(restored, path)); !os.IsNotExist(err) {
			t.Errorf("private input included: %s", path)
		}
	}
}
