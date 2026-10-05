package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"aperture/internal/release"
)

func main() {
	flags := flag.NewFlagSet("aperture-release", flag.ExitOnError)
	app := flags.String("app", "release/Aperture.app", "exact staged candidate")
	smoke := flags.Bool("smoke", false, "run exact candidate smoke without rebuilding it")
	checks := flags.Bool("checks", false, "run required source/browser/UI/dependency checks")
	qualification := flags.String("qualification", "", "exact signed candidate clean-machine qualification JSON")
	output := flags.String("report", "release/gates.json", "machine-readable gate report")
	restoreSource := flags.String("restore-source", "", "restore the verified source inventory into a new private directory")
	verify := flags.Bool("verify", false, "verify existing candidate inventory only")
	refresh := flags.Bool("refresh-after-signing", false, "refresh inventory after signing; requires verification by the signing script")
	flags.Parse(os.Args[1:])
	root, err := filepath.Abs(*app)
	if err != nil {
		fatal(err)
	}
	if *restoreSource != "" {
		manifest, err := release.ReadManifest(root)
		if err != nil {
			fatal(err)
		}
		if err := release.VerifyCandidateSource(root, manifest); err != nil {
			fatal(err)
		}
		if err := release.RestoreSource(release.SourceSnapshotPath(root), *restoreSource, manifest.SourceSHA256, manifest.Build); err != nil {
			fatal(err)
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"restored": true, "sourceSHA256": manifest.SourceSHA256})
		return
	}
	if *verify {
		manifest, err := release.ReadManifest(root)
		if err != nil {
			fatal(err)
		}
		if err := release.Verify(root, manifest); err != nil {
			fatal(err)
		}
		if err := release.VerifyCandidateSource(root, manifest); err != nil {
			fatal(err)
		}
		fmt.Println(`{"verified":true}`)
		return
	}
	if *refresh {
		if err := refreshSigned(root); err != nil {
			fatal(err)
		}
		return
	}
	if err = os.MkdirAll(filepath.Dir(*output), 0700); err != nil {
		fatal(err)
	}
	report := release.Audit(context.Background(), root, release.AuditOptions{Smoke: *smoke, Checks: *checks, Qualification: *qualification, OutputDir: filepath.Join(filepath.Dir(*output), "gate-logs")})
	if err = release.WriteJSON(*output, report); err != nil {
		fatal(err)
	}
	json.NewEncoder(os.Stdout).Encode(report)
	if !report.ProductionReady {
		os.Exit(1)
	}
}
func fatal(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
