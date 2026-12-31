package domain

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	extensionIDPattern      = regexp.MustCompile(`^[a-z0-9._-]{2,64}$`)
	extensionVersionPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	sha256HexPattern        = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ExtensionPin binds a profile to an immutable, SHA-256-verified managed extension.
type ExtensionPin struct {
	ID         string `json:"id"`
	Version    string `json:"version"`
	SHA256     string `json:"sha256"`
	Name       string `json:"name,omitempty"`
	Enabled    bool   `json:"enabled"`
	WARWarning bool   `json:"warWarning,omitempty"`
}

// ManagedExtension describes an extension stored privately under <dataDir>/extensions/.
type ManagedExtension struct {
	ID              string   `json:"id"`
	Version         string   `json:"version"`
	Name            string   `json:"name"`
	SHA256          string   `json:"sha256"`
	Source          string   `json:"source"`
	WARResources    []string `json:"warResources,omitempty"`
	WARWarning      bool     `json:"warWarning,omitempty"`
	ManifestVersion int      `json:"manifestVersion"`
	CreatedAt       string   `json:"createdAt"`
	ProfileCount    int      `json:"profileCount"`
}

func ValidateExtensionID(id string) error {
	if !extensionIDPattern.MatchString(id) || strings.Contains(id, "..") {
		return fmt.Errorf("extension id must match %s without '..'", extensionIDPattern.String())
	}
	return nil
}

func ValidateExtensionVersion(version string) error {
	if !extensionVersionPattern.MatchString(version) || strings.Contains(version, "..") {
		return fmt.Errorf("extension version must match %s without '..'", extensionVersionPattern.String())
	}
	return nil
}

func ValidateSHA256Hex(digest string) error {
	if !sha256HexPattern.MatchString(digest) {
		return fmt.Errorf("sha256 must be a lowercase 64-hex digest")
	}
	return nil
}

func ValidateExtensionPin(pin ExtensionPin) error {
	if err := ValidateExtensionID(pin.ID); err != nil {
		return err
	}
	if err := ValidateExtensionVersion(pin.Version); err != nil {
		return err
	}
	if err := ValidateSHA256Hex(pin.SHA256); err != nil {
		return err
	}
	return nil
}
