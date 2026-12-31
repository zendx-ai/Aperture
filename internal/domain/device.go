package domain

import "strings"

// Device represents an authorized or discovered physical Android device
// usable by the android-device ADB+CDP engine.
type Device struct {
	ID             string `json:"id"`
	Serial         string `json:"serial"`
	Model          string `json:"model,omitempty"`
	AndroidVersion string `json:"androidVersion,omitempty"`
	ChromeVersion  string `json:"chromeVersion,omitempty"`
	Transport      string `json:"transport,omitempty"`
	Status         string `json:"status"` // "device" | "offline" | "unauthorized" | "disconnected"
	ProxyMode      string `json:"proxyMode,omitempty"`
	VerifiedExitIP string `json:"verifiedExitIp,omitempty"`
	BoundProfileID string `json:"boundProfileId,omitempty"`
	LastSeenAt     string `json:"lastSeenAt"`
	CreatedAt      string `json:"createdAt"`
	UpdatedAt      string `json:"updatedAt"`
}

// ParseADBDevices parses `adb devices -l` output into Device records without
// mutating device state.
func ParseADBDevices(output []byte) []Device {
	var devices []Device
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "List of devices attached") || strings.HasPrefix(line, "*") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		serial := fields[0]
		state := fields[1]
		if state != "device" && state != "offline" && state != "unauthorized" {
			continue
		}
		dev := Device{
			ID:        "adb-" + serial,
			Serial:    serial,
			Status:    state,
			Transport: "usb",
		}
		if strings.Contains(serial, ":") {
			dev.Transport = "tcp"
		}
		for _, tok := range fields[2:] {
			if strings.HasPrefix(tok, "model:") {
				dev.Model = strings.TrimPrefix(tok, "model:")
			} else if strings.HasPrefix(tok, "transport_id:") {
				dev.Transport = "id:" + strings.TrimPrefix(tok, "transport_id:")
			}
		}
		devices = append(devices, dev)
	}
	return devices
}
