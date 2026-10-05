package main

import (
	"context"

	"aperture/internal/release"
)

func refreshSigned(root string) error {
	old, err := release.ReadManifest(root)
	if err != nil {
		return err
	}
	// This path cannot turn arbitrary tampering into release evidence. A valid
	// Developer ID signature and notarization are required before re-inventory.
	if err := release.VerifyDeveloperID(context.Background(), root); err != nil {
		return err
	}
	manifest, err := release.Inventory(root, old.Build)
	if err != nil {
		return err
	}
	manifest.SourceSHA256 = old.SourceSHA256
	manifest.SourceSnapshot = old.SourceSnapshot
	manifest.Qualification = "Developer ID signed, notarized and stapled; remaining release gates required"
	return release.WriteJSON(release.ManifestPath(root), manifest)
}
