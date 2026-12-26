package domain

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PortableProfileEngine records compatibility, never a launch command or an
// operator override. Only regular Chrome with the system keychain is admitted.
type PortableProfileEngine struct {
	Schema       int    `json:"schema"`
	Family       string `json:"family"`
	KeychainMode string `json:"keychainMode"`
	Version      string `json:"version"`
}

var portableVersionPattern = regexp.MustCompile(`^[0-9]{1,10}\.[0-9]{1,10}\.[0-9]{1,10}\.[0-9]{1,10}$`)

func ValidPortableBrowserVersion(version string) bool {
	if !portableVersionPattern.MatchString(version) {
		return false
	}
	for _, component := range strings.Split(version, ".") {
		if _, err := strconv.ParseUint(component, 10, 32); err != nil {
			return false
		}
	}
	return true
}

func (p PortableProfileEngine) Validate() error {
	if p.Schema != 1 || p.Family != "regular" || p.KeychainMode != "system" || !ValidPortableBrowserVersion(p.Version) {
		return fmt.Errorf("portable engine metadata requires schema 1, regular Chrome, system keychain and a recorded browser version")
	}
	return nil
}

func (p *PortableProfileEngine) UnmarshalJSON(data []byte) error {
	type wire PortableProfileEngine
	var decoded wire
	if err := CheckConfigFields(data, &decoded); err != nil {
		return err
	}
	if err := DecodeStrict(bytes.NewReader(data), &decoded); err != nil {
		return err
	}
	*p = PortableProfileEngine(decoded)
	return p.Validate()
}

// PortableProfileEngineRuntime describes a stopped profile and admits an
// unpublished directory. Neither action overrides an existing engine policy.
type PortableProfileEngineRuntime interface {
	DescribePortableProfileEngine(string) (*PortableProfileEngine, error)
	PreparePortableProfileEngine(context.Context, string, *PortableProfileEngine) error
}
