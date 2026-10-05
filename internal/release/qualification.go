package release

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"aperture/internal/domain"
)

// Qualification is a human-produced record from a separate clean test machine.
// The gate binds its attestation to the exact signed executable, never to a tag.
type Qualification struct {
	SchemaVersion        int    `json:"schemaVersion"`
	CandidateSHA256      string `json:"candidateSHA256"`
	Platform             string `json:"platform"`
	VerifiedAt           string `json:"verifiedAt"`
	VerifiedBy           string `json:"verifiedBy"`
	OSVersion            string `json:"osVersion"`
	QuarantinedInstall   bool   `json:"quarantinedInstall"`
	FreshUserStartup     bool   `json:"freshUserStartup"`
	UpgradePreservesData bool   `json:"upgradePreservesData"`
	RecoveryVerified     bool   `json:"recoveryVerified"`
}

func ValidateQualification(path, candidate, platform string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var value Qualification
	if err = domain.DecodeStrict(io.LimitReader(f, 32<<10), &value); err != nil {
		if errors.Is(err, domain.ErrTrailingJSON) {
			return fmt.Errorf("qualification must contain one record")
		}
		return err
	}
	if value.SchemaVersion != 1 || value.CandidateSHA256 != candidate || value.Platform != platform {
		return fmt.Errorf("qualification does not identify this exact candidate and platform")
	}
	date, err := time.Parse(time.RFC3339, value.VerifiedAt)
	if err != nil || date.After(time.Now().Add(time.Minute)) || value.VerifiedBy == "" || value.OSVersion == "" {
		return fmt.Errorf("qualification must identify its verifier, OS version and actual verification date")
	}
	if !value.QuarantinedInstall || !value.FreshUserStartup || !value.UpgradePreservesData || !value.RecoveryVerified {
		return fmt.Errorf("clean installation, startup, upgrade and recovery have not all passed")
	}
	return nil
}
