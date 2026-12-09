package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestObservationCommandElementBounds(t *testing.T) {
	for _, limit := range []int{1, 500, 501, 600} {
		var command Command
		err := json.Unmarshal([]byte(fmt.Sprintf(`{"type":"session.observe","sessionId":"s","maxElements":%d}`, limit)), &command)
		if limit <= 500 && err != nil {
			t.Fatalf("valid cap %d: %v", limit, err)
		}
		if limit > 500 && (err == nil || !strings.Contains(err.Error(), "maxElements must be 1 to 500")) {
			t.Fatalf("cap %d must be rejected with the observation bound: %v", limit, err)
		}
	}
}

func TestObservationWireKeepsBaselineAndFrameOrigin(t *testing.T) {
	var observation Observation
	if err := json.Unmarshal([]byte(`{"baseline":"incompatible","elements":[{"ref":"p:doc:1","frame":{"path":["0"],"origin":"http://localhost:8000"}}]}`), &observation); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"baseline":"incompatible"`, `"frame":{"path":["0"],"origin":"http://localhost:8000"}`} {
		if !strings.Contains(string(encoded), field) {
			t.Fatalf("observation discarded %s: %s", field, encoded)
		}
	}
}
