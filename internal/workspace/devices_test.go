package workspace

import (
	"context"
	"encoding/json"
	"testing"

	"aperture/internal/domain"
)

type deviceStubRuntime struct {
	wave3StubRuntime
	devices []domain.Device
	serials []string
}

func (d *deviceStubRuntime) ReserveLaunch(string) error { return nil }
func (d *deviceStubRuntime) Health(context.Context, string) (domain.SessionHealth, error) {
	return domain.SessionHealth{}, domain.ErrNotImplemented
}
func (d *deviceStubRuntime) ConfirmProfileProcessesAbsent(context.Context, string) error {
	return nil
}
func (d *deviceStubRuntime) ControlChanged(string, string, int)          {}
func (d *deviceStubRuntime) RememberDiagnosticSecrets(string, ...string) {}

func (d *deviceStubRuntime) DiscoverAndroidDevices(context.Context) ([]domain.Device, error) {
	return d.devices, nil
}

func (d *deviceStubRuntime) Launch(_ context.Context, in domain.RuntimeLaunch) (domain.RuntimeSessionInfo, error) {
	d.serials = append(d.serials, in.DeviceSerial)
	return domain.RuntimeSessionInfo{Version: "test"}, nil
}

func TestDeviceBindingExclusivityAndSessionGuard(t *testing.T) {
	ctx := context.Background()
	humanPrincipal := domain.Principal{Kind: "human", ID: "local-user"}

	rt := &deviceStubRuntime{
		devices: []domain.Device{
			{ID: "adb-SER-001", Serial: "SER-001", Status: "device", Model: "Pixel_8", Transport: "id:1"},
			{ID: "adb-SER-002", Serial: "SER-002", Status: "device", Model: "Pixel_9", Transport: "id:2"},
		},
	}
	w, err := New(t.TempDir(), rt)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	discRes, err := w.Execute(ctx, domain.Command{Type: "device.discover"}, humanPrincipal)
	if err != nil || len(discRes.Data.Devices) != 2 || discRes.Data.Devices[0].Serial != "SER-001" {
		t.Fatalf("device.discover failed: %+v err=%v", discRes.Data.Devices, err)
	}
	dev1 := discRes.Data.Devices[0].ID
	dev2 := discRes.Data.Devices[1].ID

	p1Res, err := w.Execute(ctx, domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Mobile 1","engine":"android-device"}`)}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	p2Res, err := w.Execute(ctx, domain.Command{Type: "profile.create", Input: json.RawMessage(`{"name":"Mobile 2","engine":"android-device"}`)}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}

	// Bind device 1 to profile 1.
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "device.bind",
		RequestID: "db-1",
		Input:     mustJSON(map[string]string{"deviceId": dev1, "profileId": p1Res.Data.Profile.ID}),
	}, humanPrincipal); err != nil {
		t.Fatalf("device.bind p1 failed: %v", err)
	}

	// Direct profile.update cannot bypass device.bind/device.unbind.
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "profile.update",
		ProfileID: p1Res.Data.Profile.ID,
		Input:     mustJSON(map[string]string{"deviceId": dev2}),
	}, humanPrincipal); !hasErrorCode(err, "validation_error") {
		t.Fatalf("expected validation_error on direct deviceId mutation, got %v", err)
	}

	// Exclusive 1:1 rule: binding same device to profile 2 must fail.
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "device.bind",
		RequestID: "db-2",
		Input:     mustJSON(map[string]string{"deviceId": dev1, "profileId": p2Res.Data.Profile.ID}),
	}, humanPrincipal); !hasErrorCode(err, "device_already_bound") {
		t.Fatalf("expected device_already_bound, got %v", err)
	}

	// Launching profile 1 resolves bound serial directly; unbinding while running fails with device_busy.
	started, err := w.Execute(ctx, domain.Command{Type: "session.start", ProfileID: p1Res.Data.Profile.ID, Display: domain.DisplayWindow}, humanPrincipal)
	if err != nil {
		t.Fatalf("session.start android-device failed: %v", err)
	}
	if len(rt.serials) != 1 || rt.serials[0] != "SER-001" {
		t.Fatalf("expected bound serial SER-001, got %v", rt.serials)
	}
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "device.unbind",
		RequestID: "du-busy",
		Input:     mustJSON(map[string]string{"deviceId": dev1}),
	}, humanPrincipal); !hasErrorCode(err, "device_busy") {
		t.Fatalf("unbind while active session exists must fail with device_busy, got %v", err)
	}
	if _, err := w.Execute(ctx, domain.Command{Type: "session.stop", SessionID: started.Data.Session.ID}, humanPrincipal); err != nil {
		t.Fatalf("session.stop failed: %v", err)
	}

	// Rebinding inactive profile 1 to device 2 atomically clears device 1's BoundProfileID.
	if _, err := w.Execute(ctx, domain.Command{
		Type:      "device.bind",
		RequestID: "db-rebind",
		Input:     mustJSON(map[string]string{"deviceId": dev2, "profileId": p1Res.Data.Profile.ID}),
	}, humanPrincipal); err != nil {
		t.Fatalf("rebind to dev2 failed: %v", err)
	}
	listRes, err := w.Execute(ctx, domain.Command{Type: "device.list"}, humanPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	if listRes.Data.Devices[0].BoundProfileID != "" || listRes.Data.Devices[1].BoundProfileID != p1Res.Data.Profile.ID {
		t.Fatalf("expected dev1 cleared and dev2 bound to p1, got %+v", listRes.Data.Devices)
	}

	if _, err := w.Execute(ctx, domain.Command{
		Type:      "device.unbind",
		RequestID: "du-ok",
		Input:     mustJSON(map[string]string{"deviceId": dev2}),
	}, humanPrincipal); err != nil {
		t.Fatalf("unbind after session stop failed: %v", err)
	}
}
