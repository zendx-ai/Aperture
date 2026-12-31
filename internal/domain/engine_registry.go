package domain

import "slices"

const (
	EngineChromeRegular   EngineKind = "chromium"
	EngineLinuxWorker     EngineKind = "fingerprint"
	EngineChromiumPersona EngineKind = "persona-chromium"
	EngineAndroidDevice   EngineKind = "android-device"
)

type EngineProtocol string

const (
	ProtocolCDP EngineProtocol = "cdp"
)

type IdentityField string

const (
	FieldUA                  IdentityField = "ua"
	FieldClientHints         IdentityField = "client_hints"
	FieldPlatform            IdentityField = "platform"
	FieldTimezone            IdentityField = "timezone"
	FieldLocale              IdentityField = "locale"
	FieldGeolocation         IdentityField = "geolocation"
	FieldHardwareConcurrency IdentityField = "hardware_concurrency"
	FieldScreenMetrics       IdentityField = "screen_metrics"
	FieldWebRTC              IdentityField = "webrtc"
)

var allIdentityFields = []IdentityField{
	FieldUA,
	FieldClientHints,
	FieldPlatform,
	FieldTimezone,
	FieldLocale,
	FieldGeolocation,
	FieldHardwareConcurrency,
	FieldScreenMetrics,
	FieldWebRTC,
}

func AllIdentityFields() []IdentityField {
	return slices.Clone(allIdentityFields)
}

type FieldOwnerKind string

const (
	OwnerController FieldOwnerKind = "controller"
	OwnerEngine     FieldOwnerKind = "engine"
)

type CapabilityState string

const (
	CapabilitySupported   CapabilityState = "supported"
	CapabilityLimited     CapabilityState = "limited"
	CapabilityUnsupported CapabilityState = "unsupported"
	CapabilityUnverified  CapabilityState = "unverified"
	CapabilityUnavailable CapabilityState = "unavailable"
)

type CapabilityEntry struct {
	ID        string          `json:"id"`
	Declared  CapabilityState `json:"declared"`
	Available CapabilityState `json:"available"`
	Qualified CapabilityState `json:"qualified"`
	Effective CapabilityState `json:"effective"`
	Reason    string          `json:"reason,omitempty"`
}

type PersonaClass string

const (
	PersonaHostNative     PersonaClass = "host-native"
	PersonaHostSameClass  PersonaClass = "host-same-class"
	PersonaCrossOS        PersonaClass = "cross-os"
	PersonaMobileEmulated PersonaClass = "mobile-emulated"
	PersonaMobileDevice   PersonaClass = "mobile-device"
)

func (c PersonaClass) Valid() bool {
	switch c {
	case PersonaHostNative, PersonaHostSameClass, PersonaCrossOS, PersonaMobileEmulated, PersonaMobileDevice:
		return true
	default:
		return false
	}
}

type NoiseScope string

const (
	NoiseOff     NoiseScope = "off"
	NoiseProfile NoiseScope = "profile"
	NoiseSite    NoiseScope = "site"
)

func (s NoiseScope) Valid() bool {
	return s == NoiseOff || s == NoiseProfile || s == NoiseSite
}

type GPUPolicy string

const (
	GPUHost          GPUPolicy = "host"
	GPUPersonaString GPUPolicy = "persona-string"
	GPUBridge        GPUPolicy = "bridge"
)

func (g GPUPolicy) Valid() bool {
	return g == GPUHost || g == GPUPersonaString || g == GPUBridge
}

type PersonaRef struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Digest   string `json:"digest"`
}

type PersonaPolicy struct {
	Class         PersonaClass `json:"class"`
	Noise         NoiseScope   `json:"noise"`
	NoiseSurfaces []string     `json:"noiseSurfaces,omitempty"`
	GPU           GPUPolicy    `json:"gpu"`
	Ref           *PersonaRef  `json:"ref,omitempty"`
	BridgeURL     string       `json:"bridgeUrl,omitempty"`
}

func (p *PersonaPolicy) Equal(other *PersonaPolicy) bool {
	if p == nil && other == nil {
		return true
	}
	if p == nil || other == nil {
		return false
	}
	if p.Class != other.Class || p.Noise != other.Noise || p.GPU != other.GPU || p.BridgeURL != other.BridgeURL {
		return false
	}
	if !slices.Equal(p.NoiseSurfaces, other.NoiseSurfaces) {
		return false
	}
	if (p.Ref == nil) != (other.Ref == nil) {
		return false
	}
	if p.Ref != nil && *p.Ref != *other.Ref {
		return false
	}
	return true
}

type PersonaSummary struct {
	ID             string `json:"id"`
	Revision       int    `json:"revision"`
	Name           string `json:"name"`
	Digest         string `json:"digest"`
	Provenance     string `json:"provenance"`
	Platform       string `json:"platform"`
	Arch           string `json:"arch"`
	BrowserMajor   int    `json:"browserMajor"`
	WebGLRenderer  string `json:"webglRenderer"`
	FontCount      int    `json:"fontCount"`
	UpdatedAt      string `json:"updatedAt"`
	UsedByProfiles int    `json:"usedByProfiles"`
}

type PersonaLintFinding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // "error" | "warn" | "info"
	Field    string `json:"field,omitempty"`
	Message  string `json:"message"`
}

type EngineDescriptor struct {
	Kind                       EngineKind
	Name                       string
	Description                string
	Protocol                   EngineProtocol
	Family                     string
	DefaultQualification       string
	KeychainModes              []string
	DefaultKeychainMode        string
	DisplayModes               []DisplayMode
	ProxySchemes               []string
	IsNative                   bool
	UsesNativeProcessOwnership bool
	SupportsExternalCDP        bool
	HasBuildPins               bool
	CheckpointLayout           string
	PersonaClasses             []PersonaClass
	NoiseScopes                []NoiseScope
	GPUPolicies                []GPUPolicy
	Capabilities               []string
	FieldOwner                 map[IdentityField]FieldOwnerKind
}

func controllerOwnedFields() map[IdentityField]FieldOwnerKind {
	m := make(map[IdentityField]FieldOwnerKind, len(allIdentityFields))
	for _, f := range allIdentityFields {
		m[f] = OwnerController
	}
	return m
}

// personaOwnedFields leaves only the locale to the controller. Chromium ignores
// --lang on macOS, so the engine would keep the host's Intl locale there.
func personaOwnedFields() map[IdentityField]FieldOwnerKind {
	m := make(map[IdentityField]FieldOwnerKind, len(allIdentityFields))
	for _, f := range allIdentityFields {
		m[f] = OwnerEngine
	}
	m[FieldLocale] = OwnerController
	return m
}

func androidDeviceOwnedFields() map[IdentityField]FieldOwnerKind {
	return map[IdentityField]FieldOwnerKind{
		FieldUA:                  OwnerEngine,
		FieldClientHints:         OwnerEngine,
		FieldPlatform:            OwnerEngine,
		FieldTimezone:            OwnerController,
		FieldLocale:              OwnerController,
		FieldGeolocation:         OwnerController,
		FieldHardwareConcurrency: OwnerEngine,
		FieldScreenMetrics:       OwnerEngine,
		FieldWebRTC:              OwnerEngine,
	}
}

var engineRegistryOrder = []EngineKind{
	EngineChromeRegular,
	EngineLinuxWorker,
	EngineChromiumPersona,
	EngineAndroidDevice,
}

var engineRegistry = map[EngineKind]EngineDescriptor{
	EngineChromeRegular: {
		Kind:                       EngineChromeRegular,
		Name:                       "Native Chromium",
		Description:                "A native browser with persistent state and the host rendering identity. No seed-based fingerprint spoofing.",
		Protocol:                   ProtocolCDP,
		Family:                     "regular",
		DefaultQualification:       "maintained",
		KeychainModes:              []string{"system", "legacy-mock"},
		DefaultKeychainMode:        "system",
		DisplayModes:               []DisplayMode{DisplayWindow, DisplayBackground, DisplayHeadless},
		ProxySchemes:               []string{"http", "https", "socks5"},
		IsNative:                   true,
		UsesNativeProcessOwnership: true,
		SupportsExternalCDP:        true,
		HasBuildPins:               false,
		CheckpointLayout:           "chromium-userdata",
		PersonaClasses:             []PersonaClass{PersonaHostNative, PersonaHostSameClass},
		NoiseScopes:                []NoiseScope{NoiseOff},
		GPUPolicies:                []GPUPolicy{GPUHost},
		Capabilities:               []string{"persistent-profile", "native-host-identity", "proxy", "locale", "timezone"},
		FieldOwner:                 controllerOwnedFields(),
	},
	EngineLinuxWorker: {
		Kind:                       EngineLinuxWorker,
		Name:                       "Fingerprint Chromium · Linux worker",
		Description:                "Experimental seed-based Linux browser. Canvas spoofing is disabled; WebGL uses fixed software rendering.",
		Protocol:                   ProtocolCDP,
		Family:                     "fingerprint-worker",
		DefaultQualification:       "experimental-no-sandbox",
		KeychainModes:              []string{"container"},
		DefaultKeychainMode:        "container",
		DisplayModes:               []DisplayMode{DisplayWindow},
		ProxySchemes:               []string{"http", "https", "socks5"},
		IsNative:                   false,
		UsesNativeProcessOwnership: false,
		SupportsExternalCDP:        true,
		HasBuildPins:               false,
		CheckpointLayout:           "chromium-userdata",
		PersonaClasses:             []PersonaClass{PersonaCrossOS},
		NoiseScopes:                []NoiseScope{NoiseOff},
		GPUPolicies:                []GPUPolicy{GPUHost},
		Capabilities:               []string{"persistent-profile", "seeded-identity", "linux-worker", "software-webgl", "canvas-spoofing-disabled", "proxy", "locale", "timezone"},
		FieldOwner:                 controllerOwnedFields(),
	},
	EngineChromiumPersona: {
		Kind:                       EngineChromiumPersona,
		Name:                       "Persona Chromium · Stealth C++",
		Description:                "Owned source-built Chromium with engine-level persona coherence, draw-time Canvas invariants, optional per-profile or per-site noise, and input coalescing. Requires an installed persona-chromium build.",
		Protocol:                   ProtocolCDP,
		Family:                     "persona-chromium",
		DefaultQualification:       "experimental",
		KeychainModes:              []string{"system"},
		DefaultKeychainMode:        "system",
		DisplayModes:               []DisplayMode{DisplayWindow, DisplayBackground, DisplayHeadless},
		ProxySchemes:               []string{"http", "https", "socks5"},
		IsNative:                   true,
		UsesNativeProcessOwnership: true,
		SupportsExternalCDP:        true,
		HasBuildPins:               true,
		CheckpointLayout:           "chromium-userdata",
		PersonaClasses:             []PersonaClass{PersonaHostNative, PersonaHostSameClass, PersonaCrossOS, PersonaMobileEmulated},
		NoiseScopes:                []NoiseScope{NoiseOff, NoiseProfile, NoiseSite},
		GPUPolicies:                []GPUPolicy{GPUHost, GPUPersonaString, GPUBridge},
		Capabilities:               []string{"persistent-profile", "engine-native-persona", "draw-time-canvas-invariant", "input-coalescing", "proxy", "locale", "timezone"},
		FieldOwner:                 personaOwnedFields(),
	},
	EngineAndroidDevice: {
		Kind:                       EngineAndroidDevice,
		Name:                       "Android Chrome · Real Device",
		Description:                "Physical Android Chrome operated over ADB and CDP with real mobile hardware, GPU, fonts, sensors, and touch input. One dedicated device maps to one profile.",
		Protocol:                   ProtocolCDP,
		Family:                     "android-device",
		DefaultQualification:       "experimental",
		KeychainModes:              []string{"device"},
		DefaultKeychainMode:        "device",
		DisplayModes:               []DisplayMode{DisplayWindow},
		ProxySchemes:               []string{"http", "https", "socks5"},
		IsNative:                   false,
		UsesNativeProcessOwnership: false,
		SupportsExternalCDP:        true,
		HasBuildPins:               false,
		CheckpointLayout:           "device",
		PersonaClasses:             []PersonaClass{PersonaMobileDevice},
		NoiseScopes:                []NoiseScope{NoiseOff},
		GPUPolicies:                []GPUPolicy{GPUHost},
		Capabilities:               []string{"persistent-profile", "real-mobile-device", "adb-cdp", "native-touch", "native-webgl", "proxy"},
		FieldOwner:                 androidDeviceOwnedFields(),
	},
}

func AllEngineKinds() []EngineKind {
	return slices.Clone(engineRegistryOrder)
}

func LookupEngine(kind EngineKind) (EngineDescriptor, bool) {
	desc, ok := engineRegistry[kind]
	return desc, ok
}

func LookupEngineByFamily(family string) (EngineDescriptor, bool) {
	for _, kind := range engineRegistryOrder {
		desc := engineRegistry[kind]
		if desc.Family == family {
			return desc, true
		}
	}
	return EngineDescriptor{}, false
}

func EngineOwnsField(kind EngineKind, field IdentityField) bool {
	desc, ok := engineRegistry[kind]
	if !ok {
		return false
	}
	return desc.FieldOwner[field] == OwnerEngine
}

func (engine EngineKind) UsesNativeProcessOwnership() bool {
	desc, ok := engineRegistry[engine]
	return ok && desc.UsesNativeProcessOwnership
}

func (engine EngineKind) Protocol() EngineProtocol {
	desc, ok := engineRegistry[engine]
	if !ok {
		return ProtocolCDP
	}
	return desc.Protocol
}

func (engine EngineKind) HasBuildPins() bool {
	desc, ok := engineRegistry[engine]
	return ok && desc.HasBuildPins
}

func (engine EngineKind) CheckpointLayout() string {
	desc, ok := engineRegistry[engine]
	if !ok {
		return "chromium-userdata"
	}
	return desc.CheckpointLayout
}
