package workspace_test

import (
	"context"
	"encoding/json"
	"testing"

	"aperture/internal/domain"
	"aperture/internal/workspace"
)

func TestExternalCommandsResolveMissingSessions(t *testing.T) {
	w, err := workspace.New(t.TempDir(), newFake())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, body := range []string{
		`{"type":"session.attach","sessionId":"missing","requestId":"attach"}`,
		`{"type":"session.detach","sessionId":"missing"}`,
	} {
		t.Run(body, func(t *testing.T) {
			var c domain.Command
			if err := json.Unmarshal([]byte(body), &c); err != nil {
				t.Fatal(err)
			}
			_, err := w.Execute(context.Background(), c, human)
			if code(err) != "session_not_found" {
				t.Fatalf("want session_not_found, got %v", err)
			}
		})
	}
}
