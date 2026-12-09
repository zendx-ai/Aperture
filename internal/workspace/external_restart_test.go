package workspace_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"aperture/internal/domain"
	"aperture/internal/store"
	"aperture/internal/workspace"
)

func TestExternalCrashProcess(t *testing.T) {
	dir := os.Getenv("APERTURE_EXTERNAL_RESTART_DIR")
	if dir == "" {
		return
	}
	w, err := workspace.New(dir, externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	p := domain.Principal{Kind: "agent", ID: "external", CredentialID: "credential"}
	profile := run(t, w, domain.Command{Type: "profile.create", Input: raw(map[string]any{"name": "Restart identity"})}, human).Data.Profile
	s := run(t, w, domain.Command{Type: "session.start", ProfileID: profile.ID}, p).Data.Session
	a := run(t, w, domain.Command{Type: "session.attach", SessionID: s.ID, RequestID: "attach"}, p).Data.Attachment
	if os.Getenv("APERTURE_EXTERNAL_RESTART_ADMIT") == "1" {
		if _, err := w.ExternalTicket(context.Background(), a.Ticket, true, time.Now(), func(string) bool { return true }); err != nil {
			t.Fatal(err)
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(s.ID); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
func crashWhileExternal(t *testing.T, admit bool) (string, string) {
	dir := t.TempDir()
	// The child runs only the fake-runtime helper above and exits without Close.
	cmd := exec.Command(os.Args[0], "-test.run=^TestExternalCrashProcess$")
	cmd.Env = append(os.Environ(), "APERTURE_EXTERNAL_RESTART_DIR="+dir)
	if admit {
		cmd.Env = append(cmd.Env, "APERTURE_EXTERNAL_RESTART_ADMIT=1")
	}
	output, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := json.Unmarshal(output, &id); err != nil {
		t.Fatal(err)
	}
	return dir, id
}

func TestExternalRestartFinishesAdmittedPeriodAndDropsUnusedReservation(t *testing.T) {
	dir, _ := crashWhileExternal(t, true)
	w, err := workspace.New(dir, externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	result := run(t, w, domain.Command{Type: "operation.list"}, human)
	found := false
	for _, op := range result.Data.Operations.Items {
		if op.ExternalControl != nil {
			found = true
			if op.Status != "uncertain" || op.ExternalControl.Until == "" || op.ExternalControl.EndReason != "workspace_stopped" {
				t.Fatalf("restart did not finish the external period: %+v %+v", op, op.ExternalControl)
			}
		}
	}
	if !found {
		t.Fatal("external control operation missing")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	dir, _ = crashWhileExternal(t, false)
	w, err = workspace.New(dir, externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "workspace.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, kind := range []string{"external-reservation", "external-control"} {
		var left []json.RawMessage
		if err := st.List(kind, &left); err != nil {
			t.Fatal(err)
		}
		if len(left) != 0 {
			t.Fatalf("restart kept %s: %s", kind, left)
		}
	}
}

func TestExternalRestartRemovesDisconnectedControlMarker(t *testing.T) {
	dir := t.TempDir()
	// The child runs only the fake-runtime helper above and exits without Close.
	cmd := exec.Command(os.Args[0], "-test.run=^TestExternalCrashProcess$")
	cmd.Env = append(os.Environ(), "APERTURE_EXTERNAL_RESTART_DIR="+dir)
	output, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := json.Unmarshal(output, &id); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.New(dir, externalBrowser{newFake()})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	state, err := w.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range state.Sessions {
		if session.ID == id {
			if session.External != nil || session.Control != "attention" {
				t.Fatalf("restart retained disconnected external control: %+v", session)
			}
			return
		}
	}
	t.Fatal("recovered session missing")
}
