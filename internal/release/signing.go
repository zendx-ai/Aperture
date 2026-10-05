package release

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func developerIDSigned(output []byte) bool {
	text := string(output)
	return strings.Contains(text, "Authority=Developer ID Application:") && strings.Contains(text, "runtime") && strings.Contains(text, "Timestamp=")
}

// Audit observers retain the evidence for each independent signing gate.
func VerifyDeveloperID(ctx context.Context, root string, observe ...func(Gate, []byte)) error {
	record := func(id string, output []byte, err error) {
		gate := Gate{ID: id, Status: "PASS", Detail: "Command completed successfully."}
		if err != nil {
			gate.Status, gate.Detail = "FAIL", err.Error()
		}
		for _, observer := range observe {
			observer(gate, output)
		}
	}
	run := func(command []string) ([]byte, error) {
		deadline, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		return exec.CommandContext(deadline, command[0], command[1:]...).CombinedOutput()
	}
	signature, err := run([]string{"codesign", "-d", "--verbose=4", root})
	if err != nil || !developerIDSigned(signature) {
		err = fmt.Errorf("Developer ID signature is required")
		record("developer_id", signature, err)
		return err
	}
	var failures []error
	for _, check := range []struct {
		id  string
		cmd []string
	}{
		{"developer_id", []string{"codesign", "--verify", "--deep", "--strict", "--verbose=2", root}},
		{"notarization", []string{"xcrun", "stapler", "validate", root}},
		{"gatekeeper", []string{"spctl", "--assess", "--type", "execute", "--verbose=4", root}},
	} {
		output, err := run(check.cmd)
		if check.id == "developer_id" {
			output = append(append(signature, '\n'), output...)
		}
		record(check.id, output, err)
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}
