package release

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Govulncheck JSON output uses zero exit status even when it reports findings.
// Keep the vulnerability gate independent of the process's transport status.
func CheckGoAdvisories(output []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(output))
	seen := map[string]bool{}
	configured := false
	checked := false
	for {
		var event struct {
			Config   json.RawMessage `json:"config"`
			Progress *struct {
				Message string `json:"message"`
			} `json:"progress"`
			Finding *struct {
				OSV string `json:"osv"`
			} `json:"finding"`
		}
		err := decoder.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("vulnerability scan did not produce valid JSON evidence")
		}
		if len(event.Config) > 0 {
			configured = true
		}
		if event.Progress != nil && (strings.Contains(event.Progress.Message, "Checking the code") || strings.Contains(event.Progress.Message, "Scanning your binary")) {
			checked = true
		}
		if event.Finding != nil {
			if event.Finding.OSV == "" {
				return fmt.Errorf("vulnerability finding lacks an advisory identity")
			}
			seen[event.Finding.OSV] = true
		}
	}
	if !configured || !checked {
		return fmt.Errorf("vulnerability scan did not provide complete analysis evidence")
	}
	if len(seen) > 0 {
		ids := make([]string, 0, len(seen))
		for id := range seen {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return fmt.Errorf("known vulnerable dependency/toolchain versions require remediation before release: %s", strings.Join(ids, ", "))
	}
	return nil
}

func checkNPMAdvisories(output []byte) error {
	var report struct {
		Metadata struct {
			Vulnerabilities struct{ Total *int }
		}
		Error json.RawMessage
	}
	if err := json.Unmarshal(output, &report); err != nil || report.Metadata.Vulnerabilities.Total == nil || len(report.Error) != 0 {
		return fmt.Errorf("npm audit did not provide a complete report")
	}
	if *report.Metadata.Vulnerabilities.Total != 0 {
		return fmt.Errorf("npm audit reported known dependency advisories")
	}
	return nil
}
