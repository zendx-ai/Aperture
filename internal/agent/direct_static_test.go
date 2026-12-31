package agent

import "testing"

func TestDirectStaticCLISupport(t *testing.T) {
	in, err := cliStartInput([]string{"https://example.org", "--preset", "direct-static"}, false)
	if err != nil {
		t.Fatalf("cliStartInput rejected direct-static: %v", err)
	}
	cmd, err := startCommand(in)
	if err != nil || cmd.Type != "session.quick" || cmd.Preset != "direct-static" {
		t.Fatalf("unexpected startCommand result: %+v err=%v", cmd, err)
	}
	if _, err := cliStartInput([]string{"https://example.org", "--preset", "bogus"}, false); err == nil {
		t.Fatal("accepted bogus preset")
	}
	both, err := cliStartInput([]string{"https://example.org", "--preset", "direct-static", "--save-bandwidth"}, false)
	if err != nil {
		t.Fatalf("unexpected cliStartInput error: %v", err)
	}
	if _, err := startCommand(both); err == nil {
		t.Fatal("startCommand accepted both preset and --save-bandwidth")
	}

	// Saved-profile session.start supports --preset and --page-loading (run scope).
	savedPreset, err := cliStartInput([]string{"prof-1", "--preset", "direct-static"}, true)
	if err != nil {
		t.Fatalf("saved start rejected --preset direct-static: %v", err)
	}
	cmd, err = startCommand(savedPreset)
	if err != nil || cmd.Type != "session.start" || cmd.ProfileID != "prof-1" || cmd.Preset != "direct-static" {
		t.Fatalf("unexpected saved preset startCommand: %+v err=%v", cmd, err)
	}
	savedCustom, err := cliStartInput([]string{"prof-1", "--page-loading", `{"directStatic":{"enabled":true,"resources":["image"]}}`}, true)
	if err != nil {
		t.Fatalf("saved start rejected --page-loading: %v", err)
	}
	cmd, err = startCommand(savedCustom)
	if err != nil || cmd.Type != "session.start" || cmd.PageLoading == nil || !cmd.PageLoading.HasDirectStatic() {
		t.Fatalf("unexpected saved custom startCommand: %+v err=%v", cmd, err)
	}
	quickCustom, err := cliStartInput([]string{"https://example.org", "--page-loading", `{"directStatic":{"enabled":true,"hosts":["*.cdn.example.org"]}}`}, false)
	if err != nil {
		t.Fatalf("quick rejected --page-loading: %v", err)
	}
	cmd, err = startCommand(quickCustom)
	if err != nil || cmd.Type != "session.quick" || cmd.PageLoading == nil || !cmd.PageLoading.HasDirectStatic() {
		t.Fatalf("unexpected quick custom startCommand: %+v err=%v", cmd, err)
	}
	if _, err := cliStartInput([]string{"prof-1", "--page-loading", `{"directStatic":{"enabled":true,"resources":["document"]}}`}, true); err == nil {
		t.Fatal("accepted invalid --page-loading resource")
	}
}
