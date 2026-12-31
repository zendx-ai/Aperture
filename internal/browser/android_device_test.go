package browser

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"aperture/internal/domain"
)

func TestAndroidDeviceParseAndSafeForwarding(t *testing.T) {
	orig := adbRunner
	defer func() { adbRunner = orig }()

	sample := strings.Join([]string{
		"List of devices attached",
		"R5CT123456A\tdevice usb:1-1 product:oriole model:Pixel_6 device:oriole transport_id:4",
		"192.168.1.44:5555\tunauthorized transport_id:5",
		"EMUL999\toffline transport_id:6",
	}, "\n")
	devs := domain.ParseADBDevices([]byte(sample))
	if len(devs) != 3 {
		t.Fatalf("expected 3 devices, got %d: %+v", len(devs), devs)
	}
	if devs[0].Serial != "R5CT123456A" || devs[0].Status != "device" || devs[0].Model != "Pixel_6" {
		t.Fatalf("unexpected device[0]: %+v", devs[0])
	}
	if devs[1].Status != "unauthorized" || devs[2].Status != "offline" {
		t.Fatalf("unexpected device states: %+v", devs)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"Browser":              "Chrome/150.0.7871.186",
			"webSocketDebuggerUrl": "ws://127.0.0.1:9222/devtools/browser/test",
		})
	}))
	defer srv.Close()
	parsedSrv, _ := url.Parse(srv.URL)

	var recorded [][]string
	adbRunner = func(_ context.Context, args ...string) ([]byte, error) {
		recorded = append(recorded, args)
		if len(args) >= 4 && args[2] == "forward" && args[3] == "tcp:0" {
			return []byte(parsedSrv.Port() + "\n"), nil
		}
		return []byte(""), nil
	}

	in := domain.RuntimeLaunch{
		DeviceSerial:        "R5CT123456A",
		VerifiedProxyExitIP: "198.51.100.10",
		Profile: domain.Profile{
			Engine:      domain.EngineAndroidDevice,
			StrictProxy: true,
		},
	}
	wsURL, version, handle, err := prepareAndroidDeviceConnection(context.Background(), in, "http://127.0.0.1:18080")
	if err != nil {
		t.Fatalf("prepareAndroidDeviceConnection failed: %v", err)
	}
	if !strings.HasPrefix(wsURL, "ws://") || version != "Chrome/150.0.7871.186" {
		t.Fatalf("unexpected CDP metadata: ws=%q version=%q", wsURL, version)
	}
	handle.close(context.Background())

	// Guarantee pm clear was NEVER invoked.
	for _, cmd := range recorded {
		joined := strings.Join(cmd, " ")
		if strings.Contains(joined, "pm clear") {
			t.Fatalf("android-device must NEVER run pm clear, saw: %s", joined)
		}
	}

	// Strict proxy without verified exit IP must fail closed.
	inUnverified := in
	inUnverified.VerifiedProxyExitIP = ""
	if _, _, _, err := prepareAndroidDeviceConnection(context.Background(), inUnverified, "http://127.0.0.1:18080"); err == nil {
		t.Fatal("strict proxy without verified exit IP must fail closed")
	}

	// Kernel touch validation.
	if err := AndroidKernelTouch(context.Background(), "R5CT123456A", "tap", 120.4, 240.6, 0, 0, 0); err != nil {
		t.Fatalf("tap failed: %v", err)
	}
	if err := AndroidKernelTouch(context.Background(), "R5CT123456A", "tap", -5, 10, 0, 0, 0); err == nil {
		t.Fatal("negative tap coordinates must be rejected")
	}
}
