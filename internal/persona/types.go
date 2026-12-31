package persona

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const DocumentSchemaVersion = 1
const MaxDocumentBytes = 2 << 20 // 2 MiB

type UADataBrand struct {
	Brand   string `json:"brand"`
	Version string `json:"version"`
}

type UADataConfig struct {
	Brands          []UADataBrand `json:"brands"`
	FullVersionList []UADataBrand `json:"fullVersionList"`
	Platform        string        `json:"platform"`
	PlatformVersion string        `json:"platformVersion"`
	Architecture    string        `json:"architecture"`
	Bitness         string        `json:"bitness"`
	Model           string        `json:"model"`
	Mobile          bool          `json:"mobile"`
	Wow64           bool          `json:"wow64"`
}

type BrowserConfig struct {
	Brand         string       `json:"brand"`
	Major         int          `json:"major"`
	FullVersion   string       `json:"fullVersion"`
	UserAgent     string       `json:"userAgent"`
	PlatformToken string       `json:"platformToken"`
	UAData        UADataConfig `json:"uaData"`
}

type ScreenConfig struct {
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	AvailWidth     int     `json:"availWidth"`
	AvailHeight    int     `json:"availHeight"`
	DPR            float64 `json:"dpr"`
	ColorDepth     int     `json:"colorDepth"`
	PointerPrimary string  `json:"pointerPrimary"` // "fine" | "coarse"
	HoverPrimary   string  `json:"hoverPrimary"`   // "hover" | "none"
	MaxTouchPoints int     `json:"maxTouchPoints"`
}

type HardwareConfig struct {
	Concurrency    int `json:"concurrency"`
	DeviceMemoryGB int `json:"deviceMemoryGb"`
	JSHeapLimitMB  int `json:"jsHeapLimitMb"`
	StorageQuotaMB int `json:"storageQuotaMb"`
}

type WebGLConfig struct {
	Vendor                 string         `json:"vendor"`
	Renderer               string         `json:"renderer"`
	Version                string         `json:"version"`
	ShadingLanguageVersion string         `json:"shadingLanguageVersion"`
	WebGL1Extensions       []string       `json:"webgl1Extensions"`
	WebGL2Extensions       []string       `json:"webgl2Extensions"`
	Limits                 map[string]any `json:"limits,omitempty"`
}

type WebGPUConfig struct {
	Vendor       string         `json:"vendor"`
	Architecture string         `json:"architecture"`
	Device       string         `json:"device"`
	Description  string         `json:"description"`
	Limits       map[string]any `json:"limits,omitempty"`
}

type AudioConfig struct {
	SampleRate    int     `json:"sampleRate"`
	BaseLatency   float64 `json:"baseLatency"`
	OutputLatency float64 `json:"outputLatency"`
}

type FontsConfig struct {
	Cohort   string   `json:"cohort"` // "stock" | "office" | "creative" | "oem" | "captured"
	Families []string `json:"families"`
}

type MediaDevicesConfig struct {
	AudioInputs  int `json:"audioInputs"`
	AudioOutputs int `json:"audioOutputs"`
	VideoInputs  int `json:"videoInputs"`
}

type CodecSupport struct {
	Codec          string `json:"codec"` // "h264" | "vp8" | "vp9" | "av1" | "hevc"
	Supported      bool   `json:"supported"`
	Smooth         bool   `json:"smooth"`
	PowerEfficient bool   `json:"powerEfficient"`
}

type MediaCapabilitiesConfig struct {
	Codecs []CodecSupport `json:"codecs"`
}

type SpeechVoice struct {
	Name         string `json:"name"`
	Lang         string `json:"lang"`
	Default      bool   `json:"default"`
	LocalService bool   `json:"localService"`
}

type SensorsConfig struct {
	BatteryCharging         bool    `json:"batteryCharging"`
	BatteryLevel            float64 `json:"batteryLevel"`
	ConnectionEffectiveType string  `json:"connectionEffectiveType"`
	KeyboardLayout          string  `json:"keyboardLayout"`
	PrefersColorScheme      string  `json:"prefersColorScheme"` // "light" | "dark"
	PrefersReducedMotion    bool    `json:"prefersReducedMotion"`
}

// PersonaDocument is an engine-neutral description of a coherent browser
// persona stored privately under <dataDir>/personas/<id>/<rev>.json.
type PersonaDocument struct {
	SchemaVersion     int                     `json:"schemaVersion"`
	ID                string                  `json:"id"`
	Revision          int                     `json:"revision"`
	Name              string                  `json:"name"`
	Provenance        string                  `json:"provenance"` // "capture" | "preset:<id>@<rev>" | "seed"
	CapturedAt        string                  `json:"capturedAt"`
	Digest            string                  `json:"digest"`
	Platform          string                  `json:"platform"` // "darwin" | "windows" | "linux" | "android"
	Arch              string                  `json:"arch"`     // "amd64" | "arm64"
	OSVersion         string                  `json:"osVersion"`
	Browser           BrowserConfig           `json:"browser"`
	Screen            ScreenConfig            `json:"screen"`
	Hardware          HardwareConfig          `json:"hardware"`
	WebGL             WebGLConfig             `json:"webgl"`
	WebGPU            WebGPUConfig            `json:"webgpu"`
	Audio             AudioConfig             `json:"audio"`
	Fonts             FontsConfig             `json:"fonts"`
	MediaDevices      MediaDevicesConfig      `json:"mediaDevices"`
	MediaCapabilities MediaCapabilitiesConfig `json:"mediaCapabilities"`
	SpeechVoices      []SpeechVoice           `json:"speechVoices"`
	Sensors           SensorsConfig           `json:"sensors"`
	Widevine          bool                    `json:"widevine"`
}

// CanonicalDigest hashes the canonical JSON representation excluding Digest.
func (d PersonaDocument) CanonicalDigest() (string, error) {
	clone := d
	clone.Digest = ""
	raw, err := json.Marshal(clone)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (d *PersonaDocument) ValidateBasic() error {
	if d == nil {
		return fmt.Errorf("persona document is required")
	}
	if d.SchemaVersion != DocumentSchemaVersion {
		return fmt.Errorf("unsupported persona schemaVersion %d (expected %d)", d.SchemaVersion, DocumentSchemaVersion)
	}
	if !validID(d.ID) {
		return fmt.Errorf("persona id must contain only ASCII letters, digits, hyphens, or underscores (1-80 chars)")
	}
	if d.Revision < 1 {
		return fmt.Errorf("persona revision must be >= 1")
	}
	if strings.TrimSpace(d.Name) == "" {
		return fmt.Errorf("persona name is required")
	}
	switch d.Platform {
	case "darwin", "windows", "linux", "android":
	default:
		return fmt.Errorf("unsupported persona platform %q", d.Platform)
	}
	switch d.Arch {
	case "amd64", "arm64":
	default:
		return fmt.Errorf("unsupported persona arch %q", d.Arch)
	}
	if d.Browser.Major < 0 || strings.TrimSpace(d.Browser.UserAgent) == "" {
		return fmt.Errorf("persona browser userAgent is required and major must be non-negative")
	}
	if d.Screen.Width <= 0 || d.Screen.Height <= 0 || d.Screen.DPR <= 0 {
		return fmt.Errorf("persona screen dimensions and DPR must be positive")
	}
	if d.Screen.PointerPrimary != "" && d.Screen.PointerPrimary != "fine" && d.Screen.PointerPrimary != "coarse" {
		return fmt.Errorf("persona screen.pointerPrimary must be fine or coarse")
	}
	if d.Screen.HoverPrimary != "" && d.Screen.HoverPrimary != "hover" && d.Screen.HoverPrimary != "none" {
		return fmt.Errorf("persona screen.hoverPrimary must be hover or none")
	}
	if d.Hardware.Concurrency <= 0 || d.Hardware.DeviceMemoryGB <= 0 {
		return fmt.Errorf("persona hardware concurrency and deviceMemoryGb must be positive")
	}
	if d.Sensors.BatteryLevel < 0 || d.Sensors.BatteryLevel > 1 {
		return fmt.Errorf("persona sensors.batteryLevel must be within [0, 1]")
	}
	return nil
}

func validID(id string) bool {
	if len(id) == 0 || len(id) > 80 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
