package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
	"unicode"
	"unicode/utf8"
)

type EngineKind string
type InteractionMode string
type HardwareMode string
type BehaviorMode string

const (
	HardwareNative    HardwareMode = "native"
	HardwareSameClass HardwareMode = "same-class"

	BehaviorStandard BehaviorMode = "standard"
	BehaviorHuman    BehaviorMode = "human"
)

func (m HardwareMode) Valid() bool {
	return m == HardwareNative || m == HardwareSameClass
}

func (m BehaviorMode) Valid() bool {
	return m == BehaviorStandard || m == BehaviorHuman
}

type DisplayMode string

const (
	DisplayWindow     DisplayMode = "window"
	DisplayBackground DisplayMode = "background"
	DisplayHeadless   DisplayMode = "headless"
)

func (d DisplayMode) Valid() bool {
	return d == DisplayWindow || d == DisplayBackground || d == DisplayHeadless
}
func (e EngineKind) DisplayModes() []DisplayMode {
	desc, ok := LookupEngine(e)
	if !ok || len(desc.DisplayModes) == 0 {
		return []DisplayMode{DisplayWindow, DisplayBackground, DisplayHeadless}
	}
	out := make([]DisplayMode, len(desc.DisplayModes))
	copy(out, desc.DisplayModes)
	return out
}
func (e EngineKind) SupportsDisplay(d DisplayMode) bool {
	for _, mode := range e.DisplayModes() {
		if mode == d {
			return true
		}
	}
	return false
}

var timezoneAliases = map[string]string{
	"Asia/Calcutta": "Asia/Kolkata", "US/Pacific": "America/Los_Angeles",
	"US/Eastern": "America/New_York", "US/Central": "America/Chicago", "US/Mountain": "America/Denver",
	"US/Arizona": "America/Phoenix", "US/Alaska": "America/Anchorage", "US/Hawaii": "Pacific/Honolulu",
	"Asia/Katmandu": "Asia/Kathmandu", "Asia/Rangoon": "Asia/Yangon", "Asia/Saigon": "Asia/Ho_Chi_Minh",
	"Europe/Kiev": "Europe/Kyiv", "Canada/Eastern": "America/Toronto", "Canada/Pacific": "America/Vancouver",
	"GMT": "UTC", "Etc/GMT": "UTC", "Etc/UTC": "UTC", "Etc/Universal": "UTC", "UTC": "UTC",
	"Etc/UCT": "UTC", "UCT": "UTC", "Universal": "UTC", "Zulu": "UTC",
	"GMT0": "UTC", "GMT+0": "UTC", "GMT-0": "UTC", "Greenwich": "UTC",
	"Etc/GMT0": "UTC", "Etc/GMT+0": "UTC", "Etc/GMT-0": "UTC", "Etc/Greenwich": "UTC", "Etc/Zulu": "UTC",
	"America/Buenos_Aires": "America/Argentina/Buenos_Aires", "America/Godthab": "America/Nuuk", "Atlantic/Faeroe": "Atlantic/Faroe",
}

func CanonicalTimezone(zone string) (string, error) {
	if zone == "" || zone == "Local" {
		return "", fmt.Errorf("timezone must be an explicit IANA zone, such as UTC or Pacific/Honolulu")
	}
	if canonical, ok := timezoneAliases[zone]; ok {
		zone = canonical
	}
	if _, err := time.LoadLocation(zone); err != nil {
		return "", fmt.Errorf("timezone must be a valid IANA zone")
	}
	return zone, nil
}

type SessionWindowRuntime interface {
	Show(context.Context, string) (RuntimeSessionInfo, error)
}

type IdentityGap struct {
	Context string `json:"context"`
	Field   string `json:"field"`
	Reason  string `json:"reason"`
	At      string `json:"at"`
}
type IdentityCoverage struct {
	Coverage string        `json:"coverage"`
	Gaps     []IdentityGap `json:"gaps"`
}
type ObservedGeometry struct {
	InnerWidth       int     `json:"innerWidth"`
	InnerHeight      int     `json:"innerHeight"`
	OuterWidth       int     `json:"outerWidth"`
	OuterHeight      int     `json:"outerHeight"`
	ScreenWidth      int     `json:"screenWidth"`
	ScreenHeight     int     `json:"screenHeight"`
	DevicePixelRatio float64 `json:"devicePixelRatio"`
	AvailWidth       int     `json:"availWidth"`
	AvailHeight      int     `json:"availHeight"`
}
type DisplayConfiguration struct {
	Physical    Viewport `json:"physical"`
	ScaleFactor float64  `json:"scaleFactor"`
	WorkArea    Viewport `json:"workArea"`
	Left        int      `json:"left"`
	Top         int      `json:"top"`
	Source      string   `json:"source"`
}
type SessionGeometry struct {
	Requested      Viewport              `json:"requested"`
	Observed       ObservedGeometry      `json:"observed"`
	Verified       bool                  `json:"verified"`
	Reason         string                `json:"reason,omitempty"`
	VirtualDisplay *DisplayConfiguration `json:"virtualDisplay"`
}

// StoredProfileEngine is the saved launch policy, shared by profile editing
// and browser launch so both reject the same incompatible browser state.
// Schema 2 adds optional BuildID, Platform, Protocol, and PersonaDigest fields
// while keeping schema 1 records readable without rewriting them.
type StoredProfileEngine struct {
	Schema        int            `json:"schema"`
	Executable    string         `json:"executable"`
	Family        string         `json:"family"`
	KeychainMode  string         `json:"keychainMode"`
	LastVersion   string         `json:"lastVersion,omitempty"`
	BuildID       string         `json:"buildId,omitempty"`
	Platform      string         `json:"platform,omitempty"`
	Protocol      EngineProtocol `json:"protocol,omitempty"`
	PersonaDigest string         `json:"personaDigest,omitempty"`
}

type ProfileEngineRef struct {
	Engine EngineKind
	Dir    string
}

func ValidateProfileEngine(engine EngineKind, p StoredProfileEngine) error {
	desc, ok := LookupEngine(engine)
	valid := ok && (p.Schema == 1 || p.Schema == 2) && slices.Contains(desc.KeychainModes, p.KeychainMode)
	if valid {
		if engine == EngineChromeRegular {
			valid = p.Executable != "" && (p.Family == desc.Family || p.Family == "testing" || p.Family == "custom")
		} else {
			valid = p.Family == desc.Family
		}
	}
	if !valid {
		return fmt.Errorf("restore this profile's engine policy or create a separate profile for the selected engine")
	}
	return nil
}

type ProxyConfig struct {
	Server   string `json:"server"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}
type PublicProxy struct {
	Server      string `json:"server"`
	HasUsername bool   `json:"hasUsername"`
	HasPassword bool   `json:"hasPassword"`
}
type Viewport struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}
type Profile struct {
	PageLoading           *PageLoading        `json:"pageLoading,omitempty"`
	ID                    string              `json:"id"`
	Name                  string              `json:"name"`
	Notes                 string              `json:"notes"`
	Tags                  []string            `json:"tags"`
	Color                 string              `json:"color"`
	Engine                EngineKind          `json:"engine"`
	Disposable            bool                `json:"disposable,omitempty"`
	Locale                string              `json:"locale"`
	Timezone              string              `json:"timezone"`
	Viewport              Viewport            `json:"viewport"`
	Seed                  int                 `json:"seed"`
	Interaction           InteractionMode     `json:"interaction"`
	HardwareMode          HardwareMode        `json:"hardwareMode,omitempty"`
	BehaviorMode          BehaviorMode        `json:"behaviorMode,omitempty"`
	Persona               *PersonaPolicy      `json:"persona,omitempty"`
	DeviceID              string              `json:"deviceId,omitempty"`
	ExtensionPins         []ExtensionPin      `json:"extensionPins,omitempty"`
	ProxyID               *string             `json:"proxyId"`
	GroupID               *string             `json:"groupId"`
	TrashedAt             *string             `json:"trashedAt"`
	Purging               bool                `json:"purging"`
	StrictProxy           bool                `json:"strictProxy"`
	ProxyPolicy           string              `json:"proxyPolicy,omitempty"`
	ExpectedProxyIP       string              `json:"expectedProxyIp,omitempty"`
	MatchProxyTimezone    bool                `json:"matchProxyTimezone,omitempty"`
	MatchProxyLocale      bool                `json:"matchProxyLocale,omitempty"`
	Geolocation           *GeolocationPolicy  `json:"geolocation,omitempty"`
	IdentitySources       *IdentityProvenance `json:"identitySources,omitempty"`
	StartURL              string              `json:"startUrl"`
	AllowUnattendedWrites bool                `json:"allowUnattendedWrites"`
	CreatedAt             string              `json:"createdAt"`
	UpdatedAt             string              `json:"updatedAt"`
	LastUsedAt            *string             `json:"lastUsedAt"`
}

func (p Profile) EffectiveHardwareMode() HardwareMode {
	if p.HardwareMode == HardwareSameClass {
		return HardwareSameClass
	}
	return HardwareNative
}

func (p Profile) EffectiveBehaviorMode() BehaviorMode {
	if p.BehaviorMode == BehaviorHuman {
		return BehaviorHuman
	}
	return BehaviorStandard
}

type ProfileInput struct {
	PageLoading           *PageLoading        `json:"pageLoading,omitempty"`
	Name                  *string             `json:"name,omitempty"`
	Notes                 *string             `json:"notes,omitempty"`
	Tags                  []string            `json:"tags,omitempty"`
	Color                 *string             `json:"color,omitempty"`
	Engine                *EngineKind         `json:"engine,omitempty"`
	Locale                *string             `json:"locale,omitempty"`
	Timezone              *string             `json:"timezone,omitempty"`
	Viewport              *Viewport           `json:"viewport,omitempty"`
	Seed                  *int                `json:"seed,omitempty"`
	Interaction           *InteractionMode    `json:"interaction,omitempty"`
	HardwareMode          *HardwareMode       `json:"hardwareMode,omitempty"`
	BehaviorMode          *BehaviorMode       `json:"behaviorMode,omitempty"`
	Persona               *PersonaPolicy      `json:"persona,omitempty"`
	DeviceID              *string             `json:"deviceId,omitempty"`
	ConfirmIdentityChange *bool               `json:"confirmIdentityChange,omitempty"`
	ProxyID               *string             `json:"proxyId,omitempty"`
	ProxyLine             *string             `json:"proxyLine,omitempty"`
	GroupID               *string             `json:"groupId,omitempty"`
	StrictProxy           *bool               `json:"strictProxy,omitempty"`
	ProxyPolicy           *string             `json:"proxyPolicy,omitempty"`
	ExpectedProxyIP       *string             `json:"expectedProxyIp,omitempty"`
	ProxyGuard            *ProxyEditGuard     `json:"proxyGuard,omitempty"`
	MatchProxyTimezone    *bool               `json:"matchProxyTimezone,omitempty"`
	MatchProxyLocale      *bool               `json:"matchProxyLocale,omitempty"`
	Geolocation           *GeolocationPolicy  `json:"geolocation,omitempty"`
	IdentitySources       *IdentityProvenance `json:"identitySources,omitempty"`
	StartURL              *string             `json:"startUrl,omitempty"`
	AllowUnattendedWrites *bool               `json:"allowUnattendedWrites,omitempty"`
}
type PageInfo struct {
	// A history entry changes Revision without replacing the current document.
	DocumentRevision int    `json:"documentRevision,omitempty"`
	Revision         int    `json:"revision,omitempty"`
	ID               string `json:"id"`
	URL              string `json:"url"`
	Title            string `json:"title"`
}
type SessionMetrics struct {
	PhysicalFootprintMB *float64 `json:"physicalFootprintMb,omitempty"`
	ActiveOverrides     int      `json:"activeOverrides,omitempty"`
	BlockedRequests      int64    `json:"blockedRequests,omitempty"`
	PlaceholderImages    int64    `json:"placeholderImages,omitempty"`
	DirectStaticRequests int64    `json:"directStaticRequests,omitempty"`
	DirectStaticBytes    int64    `json:"directStaticBytes,omitempty"`
	DirectStaticErrors   int64    `json:"directStaticErrors,omitempty"`
	LoadingErrors        int64    `json:"loadingErrors,omitempty"`
	MemoryMB            *float64 `json:"memoryMb"`
	MemorySource        string   `json:"memorySource"`
	ResponseBytes       int64    `json:"responseBytes"`
	Requests            int64    `json:"requests"`
	FailedRequests      int64    `json:"failedRequests"`
	Actions             int64    `json:"actions"`
}
type Session struct {
	Capture              *CapturePolicy       `json:"capture,omitempty"`
	RuntimeEnabled       bool                 `json:"runtimeEnabled"`
	RuntimeEnabledReason RuntimeEnabledReason `json:"runtimeEnabledReason,omitempty"`
	ConsoleCapture       bool                 `json:"consoleCapture"`
	EffectiveLocale      string               `json:"effectiveLocale,omitempty"`
	EffectiveTimezone    string               `json:"effectiveTimezone,omitempty"`
	AttentionStartedAt   string               `json:"attentionStartedAt,omitempty"`
	Challenge            *ChallengeState      `json:"challenge,omitempty"`
	Dialog               *Dialog              `json:"dialog,omitempty"`
	Dialogs              DialogPolicy         `json:"dialogs,omitempty"`
	AllowedOrigins       []string             `json:"allowedOrigins,omitempty"`
	ResumeNotes          []ResumeNote         `json:"resumeNotes,omitempty"`
	AgentResumeAvailable bool                 `json:"agentResumeAvailable,omitempty"`
	External             *ExternalControl     `json:"external,omitempty"`

	Display         DisplayMode      `json:"display"`
	Purpose         LaunchPurpose    `json:"purpose,omitempty"`
	ProxyID         string           `json:"proxyId,omitempty"`
	ProxyRevision   int              `json:"proxyRevision,omitempty"`
	ProxyPolicy     string           `json:"proxyPolicy,omitempty"`
	ProxyEnforced   bool             `json:"proxyEnforced,omitempty"`
	Route           *Route           `json:"route,omitempty"`
	LaunchExit      *LaunchExit      `json:"launchExit,omitempty"`
	Identity        IdentityCoverage `json:"identity"`
	Geometry        *SessionGeometry `json:"geometry,omitempty"`
	EngineFamily    string           `json:"engineFamily,omitempty"`
	Qualification   string           `json:"qualification,omitempty"`
	KeychainMode    string           `json:"keychainMode,omitempty"`
	CredentialID    string           `json:"credentialId,omitempty"`
	ID              string           `json:"id"`
	ProfileID       string           `json:"profileId"`
	Engine          EngineKind       `json:"engine"`
	EngineVersion   string           `json:"engineVersion"`
	Status          string           `json:"status"`
	Control         string           `json:"control"`
	Owner           *string          `json:"owner"`
	Generation      int              `json:"generation"`
	ActivePageID    *string          `json:"activePageId"`
	Pages           []PageInfo       `json:"pages"`
	StartedAt       string           `json:"startedAt"`
	StoppedAt       *string          `json:"stoppedAt"`
	CleanupPending  bool             `json:"cleanupPending,omitempty"`
	LaunchFailed    bool             `json:"launchFailed,omitempty"`
	FailureReason   *string          `json:"failureReason,omitempty"`
	AttentionReason *string          `json:"attentionReason"`
	Metrics         SessionMetrics   `json:"metrics"`
	Recording       bool             `json:"recording"`
	InputMode       InputMode        `json:"inputMode"`
	Pacing          InputPacing      `json:"pacing"`
}
type Lease struct {
	SessionID  string `json:"sessionId"`
	Owner      string `json:"owner"`
	Generation int    `json:"generation"`
	Token      string `json:"token"`
}
type Principal struct {
	CredentialID string `json:"-"`
	Kind         string `json:"kind"`
	ID           string `json:"id"`
}
type ElementFrame struct {
	Path   []string `json:"path"`
	Origin string   `json:"origin"`
}
type ElementReference struct {
	Frame     ElementFrame `json:"frame"`
	Sensitive bool         `json:"sensitive,omitempty"`
	Ref       string       `json:"ref"`
	Role      string       `json:"role"`
	Name      string       `json:"name"`
	Tag       string       `json:"tag"`
	Type      string       `json:"type,omitempty"`
	Value     string       `json:"value,omitempty"`
}
type Observation struct {
	Baseline           string               `json:"baseline,omitempty"`
	SnapshotID         string               `json:"snapshotId,omitempty"`
	BaseID             string               `json:"baseId,omitempty"`
	Truncated          bool                 `json:"truncated,omitempty"`
	Coverage           *ObservationCoverage `json:"coverage,omitempty"`
	Diff               *ObservationDiff     `json:"diff,omitempty"`
	Dialog             *Dialog              `json:"dialog,omitempty"`
	DialogHistory      []DialogEvent        `json:"dialogHistory,omitempty"`
	DialogHistoryTotal int                  `json:"dialogHistoryTotal,omitempty"`
	DownloadsTotal     int                  `json:"downloadsTotal,omitempty"`
	Downloads          []Download           `json:"downloads,omitempty"`
	Artifact           *Artifact            `json:"artifact,omitempty"`
	CacheStatus        string               `json:"cacheStatus,omitempty"`

	SessionID  string             `json:"sessionId"`
	PageID     string             `json:"pageId"`
	Revision   int                `json:"revision"`
	URL        string             `json:"url"`
	Title      string             `json:"title"`
	CapturedAt string             `json:"capturedAt"`
	Text       string             `json:"text"`
	Elements   []ElementReference `json:"elements"`
}
type ResearchRecord struct {
	Truncated  bool    `json:"truncated,omitempty"`
	ID         string  `json:"id"`
	Text       string  `json:"text"`
	Href       *string `json:"href"`
	SourceURL  string  `json:"sourceUrl"`
	CapturedAt string  `json:"capturedAt"`
	ParentID   *string `json:"parentId,omitempty"`
}
type CollectionRecord struct {
	ResearchRecord
	Query *string `json:"query"`
}
type Collection struct {
	TextClipped        bool               `json:"textClipped,omitempty"`
	OmittedByReadLimit bool               `json:"omittedByReadLimit,omitempty"`
	ID                 string             `json:"id"`
	Name               string             `json:"name"`
	ProfileID          string             `json:"profileId"`
	Query              string             `json:"query"`
	Records            []CollectionRecord `json:"records"`
	Completeness       string             `json:"completeness"`
	TerminationReason  string             `json:"terminationReason"`
	ExpectedCount      *int               `json:"expectedCount"`
	CreatedAt          string             `json:"createdAt"`
	UpdatedAt          string             `json:"updatedAt"`
}
type CollectionSummary struct {
	TextClipped        bool   `json:"textClipped,omitempty"`
	OmittedByReadLimit bool   `json:"omittedByReadLimit,omitempty"`
	ID                 string `json:"id"`
	Name               string `json:"name"`
	ProfileID          string `json:"profileId"`
	Query              string `json:"query"`
	RecordCount        int    `json:"recordCount"`
	Completeness       string `json:"completeness"`
	TerminationReason  string `json:"terminationReason"`
	ExpectedCount      *int   `json:"expectedCount"`
	CreatedAt          string `json:"createdAt"`
	UpdatedAt          string `json:"updatedAt"`
}
type CollectionRecordPage struct {
	Items      []CollectionRecord `json:"items"`
	NextCursor string             `json:"nextCursor"`
	Total      int                `json:"total"`
}
type OperationPage struct {
	Items      []Operation `json:"items"`
	NextCursor string      `json:"nextCursor"`
}
type BrowserAction struct {
	Frames    []string       `json:"frames,omitempty"`
	Shadow    string         `json:"shadow,omitempty"`
	Condition *WaitCondition `json:"condition,omitempty"`
	TimeoutMS *int           `json:"timeoutMs,omitempty"`
	Values    *[]string      `json:"values,omitempty"`
	Labels    *[]string      `json:"labels,omitempty"`
	Policy    DialogPolicy   `json:"policy,omitempty"`
	Type      string         `json:"type"`
	URL       string         `json:"url,omitempty"`
	WaitUntil string         `json:"waitUntil,omitempty"`
	Ref       string         `json:"ref,omitempty"`
	Selector  string         `json:"selector,omitempty"`
	Revision  *int           `json:"revision,omitempty"`
	Text      string         `json:"text,omitempty"`
	Key       string         `json:"key,omitempty"`
	X         *float64       `json:"x,omitempty"`
	Y         *float64       `json:"y,omitempty"`
	PageID    string         `json:"pageId,omitempty"`
	Button    string         `json:"button,omitempty"`
	FileID    string         `json:"fileId,omitempty"`
}
type Verification struct {
	Ref         string   `json:"ref,omitempty"`
	Frames      []string `json:"frames,omitempty"`
	Shadow      string   `json:"shadow,omitempty"`
	Selector    string   `json:"selector,omitempty"`
	Text        string   `json:"text,omitempty"`
	URLIncludes string   `json:"urlIncludes,omitempty"`
	TimeoutMS   *int     `json:"timeoutMs,omitempty"`
}
type BatchObserveOptions struct {
	PageID          string            `json:"pageId,omitempty"`
	Find            string            `json:"find,omitempty"`
	Scope           *ObservationScope `json:"scope,omitempty"`
	InteractiveOnly *bool             `json:"interactiveOnly,omitempty"`
	MaxElements     *int              `json:"maxElements,omitempty"`
	Diff            *bool             `json:"diff,omitempty"`
	ToFile          *bool             `json:"toFile,omitempty"`
}

func (o BatchObserveOptions) ToObserveOptions(registerArtifact func(*Artifact) error) (ObserveOptions, error) {
	if o.MaxElements != nil && (*o.MaxElements < 1 || *o.MaxElements > 500) {
		return ObserveOptions{}, fmt.Errorf("maxElements must be 1 to 500")
	}
	if len(o.Find) > 4000 {
		return ObserveOptions{}, fmt.Errorf("find must be at most 4000 bytes")
	}
	if o.Scope != nil {
		if err := (Locator{Ref: o.Scope.Ref, Selector: o.Scope.Selector}).Validate(); err != nil {
			return ObserveOptions{}, fmt.Errorf("scope: %s", err.Error())
		}
	}
	opts := ObserveOptions{
		Find:            o.Find,
		Scope:           o.Scope,
		InteractiveOnly: o.InteractiveOnly,
		MaxElements:     o.MaxElements,
		Diff:            o.Diff,
		ToFile:          o.ToFile,
	}
	if opts.InteractiveOnly == nil {
		opts.InteractiveOnly = new(true)
	}
	if opts.ToFile != nil && *opts.ToFile && registerArtifact != nil {
		opts.RegisterArtifact = registerArtifact
	}
	return opts, nil
}

type BatchInput struct {
	Actions []BrowserAction      `json:"actions"`
	Observe *BatchObserveOptions `json:"observe,omitempty"`
}
type BatchResult struct {
	Completed int `json:"completed"`
	Total     int `json:"total"`
}
type ExtractInput struct {
	Selector      string `json:"selector,omitempty"`
	Limit         *int   `json:"limit,omitempty"`
	Name          string `json:"name,omitempty"`
	Query         string `json:"query,omitempty"`
	CollectionID  string `json:"collectionId,omitempty"`
	ExpectedCount *int   `json:"expectedCount,omitempty"`
}
type Proposal struct {
	ID           string        `json:"id"`
	SessionID    string        `json:"sessionId"`
	ProfileID    string        `json:"profileId"`
	Title        string        `json:"title"`
	Destination  string        `json:"destination"`
	Action       BrowserAction `json:"action"`
	Verification Verification  `json:"verification"`
	Status       string        `json:"status"`
	Evidence     *string       `json:"evidence"`
	Error        *string       `json:"error"`
	CreatedAt    string        `json:"createdAt"`
	UpdatedAt    string        `json:"updatedAt"`
}
type Operation struct {
	ExternalControl *ExternalControlPeriod `json:"externalControl,omitempty"`
	Dialog          *Dialog                `json:"dialog,omitempty"`
	DialogEvents    *[]DialogEvent         `json:"dialogEvents,omitempty"`
	ID              string                 `json:"id"`
	SessionID       *string                `json:"sessionId"`
	ProfileID       *string                `json:"profileId"`
	Actor           string                 `json:"actor"`
	Type            string                 `json:"type"`
	Summary         string                 `json:"summary"`
	Status          string                 `json:"status"`
	Detail          *string                `json:"detail"`
	CreatedAt       string                 `json:"createdAt"`
	CompletedAt     *string                `json:"completedAt"`
}
type ArtifactOwner struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
type Artifact struct {
	CaptureSessionID  string         `json:"captureSessionId,omitempty"`
	CapturedBodyBytes int64          `json:"capturedBodyBytes,omitempty"`
	SkippedFrames     int            `json:"skippedFrames,omitempty"`
	SHA256            string         `json:"sha256,omitempty"`
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	Kind              string         `json:"kind"`
	ProfileID         *string        `json:"profileId"`
	Owner             *ArtifactOwner `json:"owner,omitempty"`
	MIMEType          string         `json:"mimeType"`
	Bytes             int64          `json:"bytes"`
	CreatedAt         string         `json:"createdAt"`
}
type Checkpoint struct {
	ID          string     `json:"id"`
	ProfileID   string     `json:"profileId"`
	ProfileName string     `json:"profileName"`
	Engine      EngineKind `json:"engine"`
	CreatedAt   string     `json:"createdAt"`
	Bytes       int64      `json:"bytes"`
	Integrity   string     `json:"integrity"`
	Coverage    []string   `json:"coverage"`
	Exclusions  []string   `json:"exclusions"`
}
type EngineStatus struct {
	DisplayModes     []DisplayMode     `json:"displayModes"`
	Protocol         EngineProtocol    `json:"protocol,omitempty"`
	EngineFamily     string            `json:"engineFamily,omitempty"`
	Qualification    string            `json:"qualification,omitempty"`
	KeychainMode     string            `json:"keychainMode,omitempty"`
	ID               EngineKind        `json:"id"`
	Name             string            `json:"name"`
	Available        bool              `json:"available"`
	Version          *string           `json:"version"`
	Description      string            `json:"description"`
	Reason           string            `json:"reason,omitempty"`
	Capabilities     []string          `json:"capabilities"`
	CapabilityMatrix []CapabilityEntry `json:"capabilityMatrix,omitempty"`
}
type WorkspaceSettings struct {
	DownloadMaxBytes          int64             `json:"downloadMaxBytes"`
	MaxSessions               int               `json:"maxSessions"`
	SessionLimitVersion       int               `json:"sessionLimitVersion,omitempty"`
	DefaultEngine             EngineKind        `json:"defaultEngine"`
	DefaultInteraction        InteractionMode   `json:"defaultInteraction"`
	DefaultHardwareMode       HardwareMode      `json:"defaultHardwareMode,omitempty"`
	DefaultBehaviorMode       BehaviorMode      `json:"defaultBehaviorMode,omitempty"`
	DefaultMatchProxyTimezone bool              `json:"defaultMatchProxyTimezone,omitempty"`
	DefaultMatchProxyLocale   bool              `json:"defaultMatchProxyLocale,omitempty"`
	IdleTimeoutMinutes        int               `json:"idleTimeoutMinutes"`
	InputRules                []InputRule       `json:"inputRules"`
	EchoURL                   string            `json:"echoUrl,omitempty"`
	EchoIPField               string            `json:"echoIpField,omitempty"`
	EchoCountryField          string            `json:"echoCountryField,omitempty"`
	EchoTimezoneField         string            `json:"echoTimezoneField,omitempty"`
	Retention                 RetentionSettings `json:"retention"`
	GPUBridge                 *GPUBridgeConfig  `json:"gpuBridge,omitempty"`
}
type WorkspaceState struct {
	Capacity            WorkspaceCapacity             `json:"capacity"`
	WorkspaceID         string                        `json:"workspaceId,omitempty"`
	ReconciliationCount int                           `json:"reconciliationCount"`
	Reconciliations     []Reconciliation              `json:"reconciliations"`
	Attention           *AttentionSummary             `json:"attention,omitempty"`
	OperationCount      int                           `json:"operationCount"`
	OperationsOmitted   int                           `json:"operationsOmitted"`
	TaskCount           int                           `json:"taskCount"`
	RunCount            int                           `json:"runCount"`
	ProxyCount          int                           `json:"proxyCount"`
	ProxiesTruncated    bool                          `json:"proxiesTruncated,omitempty"`
	TasksOmitted        int                           `json:"tasksOmitted"`
	RunsOmitted         int                           `json:"runsOmitted"`
	UnresolvedRunCount  int                           `json:"unresolvedRunCount"`
	ProfileEngines      map[string]EngineAvailability `json:"profileEngines,omitempty"`
	Tasks               []TaskSummary                 `json:"tasks"`
	Runs                []RunSummary                  `json:"runs"`
	Proxies             []Proxy                       `json:"proxies"`
	Groups              []Group                       `json:"groups"`
	Templates           []Template                    `json:"templates"`
	BulkOperations      []BulkOperation               `json:"bulkOperations"`
	Profiles            []Profile                     `json:"profiles"`
	Sessions            []Session                     `json:"sessions"`
	Collections         []CollectionSummary           `json:"collections"`
	Proposals           []Proposal                    `json:"proposals"`
	Operations          []Operation                   `json:"operations"`
	Artifacts           []Artifact                    `json:"artifacts"`
	Checkpoints         []Checkpoint                  `json:"checkpoints"`
	Engines             []EngineStatus                `json:"engines"`
	Settings            WorkspaceSettings             `json:"settings"`
	Version             string                        `json:"version"`
}
type CommandData struct {
	CaptureReplay    *CaptureReplay      `json:"captureReplay,omitempty"`
	CaptureStats     *CaptureStats       `json:"captureStats,omitempty"`
	CaptureSummary   *CaptureSummary     `json:"captureSummary,omitempty"`
	CapturedResponse *CapturedResponse   `json:"capturedResponse,omitempty"`
	CleanupPlan      *ProfileCleanupPlan `json:"cleanupPlan,omitempty"`
	Overrides        *PageOverrideResult `json:"overrides,omitempty"`
	Decision         *LoadingDecision    `json:"decision,omitempty"`
	Image            *ScreenshotImage    `json:"image,omitempty"`
	Evaluation       *EvaluationResult   `json:"evaluation,omitempty"`
	Console          *DiagnosticPage     `json:"console,omitempty"`
	Network          *DiagnosticPage     `json:"network,omitempty"`
	Files            *PageFiles          `json:"files,omitempty"`
	Downloads        []Download          `json:"downloads,omitempty"`
	DialogHistory    []DialogEvent       `json:"dialogHistory,omitempty"`
	Attention        *AttentionPage      `json:"attention,omitempty"`
	Reconciliation   *Reconciliation     `json:"reconciliation,omitempty"`
	Attachment       *ExternalAttachment `json:"attachment,omitempty"`
	ResumeNotes      []ResumeNote        `json:"resumeNotes,omitempty"`
	RecoveryNotices  []string            `json:"recoveryNotices,omitempty"`
	Health           *SessionHealth      `json:"health,omitempty"`
	Challenge        *ChallengeState     `json:"challenge,omitempty"`
	CacheStats       *PublicCacheStats   `json:"cacheStats,omitempty"`
	Fetch            *FetchResult        `json:"fetch,omitempty"`
	PageLoading      *PageLoading        `json:"pageLoading,omitempty"`
	StopIdle         *StopIdleResult     `json:"stopIdle,omitempty"`

	Rows              *RowPage              `json:"rows,omitempty"`
	CollectionRecords *CollectionRecordPage `json:"collectionRecords,omitempty"`
	Operations        *OperationPage        `json:"operations,omitempty"`
	Added             *int                  `json:"added,omitempty"`
	Duplicates        *int                  `json:"duplicates,omitempty"`
	OperationID       string                `json:"operationId,omitempty"`
	Task              *Task                 `json:"task,omitempty"`
	Run               *Run                  `json:"run,omitempty"`
	Tasks             *TaskPage             `json:"tasks,omitempty"`
	Runs              *RunPage              `json:"runs,omitempty"`
	Records           *RecordPage           `json:"records,omitempty"`
	Events            *EventPage            `json:"events,omitempty"`
	Comparison        *RunComparison        `json:"comparison,omitempty"`
	Preview           *PageCapture          `json:"preview,omitempty"`
	Binding           *BindingReceipt       `json:"binding,omitempty"`
	TaskDefaults      *TaskDefaults         `json:"taskDefaults,omitempty"`
	Profile           *Profile              `json:"profile,omitempty"`
	Profiles          []Profile             `json:"profiles,omitempty"`
	Proxy             *Proxy                `json:"proxy,omitempty"`
	Proxies           *ProxyPage            `json:"proxies,omitempty"`
	PasteOutcomes     []ItemOutcome         `json:"pasteOutcomes,omitempty"`
	ImportOutcomes    []ItemOutcome         `json:"importOutcomes,omitempty"`
	Rotation          *RotationOutcome      `json:"rotation,omitempty"`
	Suggestions       *IdentitySuggestions  `json:"suggestions,omitempty"`
	Group             *Group                `json:"group,omitempty"`
	Groups            []Group               `json:"groups,omitempty"`
	Template          *Template             `json:"template,omitempty"`
	Templates         []Template            `json:"templates,omitempty"`
	Bulk              *BulkOperation        `json:"bulk,omitempty"`
	CookieExport      *CookieExportResult   `json:"cookieExport,omitempty"`
	CookieImport      *CookieImportResult   `json:"cookieImport,omitempty"`
	Identity          *IdentityReport       `json:"identity,omitempty"`
	Accounts          *ProfileAccounts      `json:"accounts,omitempty"`
	AccountMatches    *AccountMatches       `json:"accountMatches,omitempty"`
	Session           *Session              `json:"session,omitempty"`
	Lease             *Lease                `json:"lease,omitempty"`
	Observation       *Observation          `json:"observation,omitempty"`
	Batch             *BatchResult          `json:"batch,omitempty"`
	Collection        *CollectionSummary    `json:"collection,omitempty"`
	Proposal          *Proposal             `json:"proposal,omitempty"`
	Artifact          *Artifact             `json:"artifact,omitempty"`
	PersonaSummaries  []PersonaSummary     `json:"personas,omitempty"`
	Persona           json.RawMessage      `json:"persona,omitempty"`
	PersonaSummary    *PersonaSummary      `json:"personaSummary,omitempty"`
	PersonaPresets    []PersonaSummary     `json:"personaPresets,omitempty"`
	LintFindings      []PersonaLintFinding `json:"lintFindings,omitempty"`
	ManagedExtensions []ManagedExtension   `json:"managedExtensions,omitempty"`
	ManagedExtension  *ManagedExtension    `json:"managedExtension,omitempty"`
	SyncGroup         *SyncGroup           `json:"syncGroup,omitempty"`
	SyncGroups        []SyncGroup          `json:"syncGroups,omitempty"`
	SyncDispatch      *SyncDispatchResult  `json:"syncDispatch,omitempty"`
	WarmupRecipe      *WarmupRecipeResult  `json:"warmupRecipe,omitempty"`
	Schedule          *Schedule            `json:"schedule,omitempty"`
	Schedules         []Schedule           `json:"schedules,omitempty"`
	Device            *Device              `json:"device,omitempty"`
	Devices           []Device             `json:"devices,omitempty"`
	Checkpoint        *Checkpoint          `json:"checkpoint,omitempty"`
	Pick              *PickResult           `json:"pick,omitempty"`
	Retention         *RetentionSettings    `json:"retention,omitempty"`
	RetentionPreview  *RetentionPreview     `json:"retentionPreview,omitempty"`
	RetentionPrune    *RetentionPrune       `json:"retentionPrune,omitempty"`
}
type CommandResult struct {
	Data  CommandData     `json:"data"`
	State *WorkspaceState `json:"state,omitempty"`
}

// ExpectedProfile binds a delayed command to the saved profile and its
// connection at review time. The connection can change independently.
type ExpectedProfile struct {
	ID            string `json:"id"`
	UpdatedAt     string `json:"updatedAt"`
	ProxyID       string `json:"proxyId,omitempty"`
	ProxyRevision int    `json:"proxyRevision,omitempty"`
}

type Command struct {
	CaptureRevision  *int                  `json:"captureRevision,omitempty"`
	Capture          *CapturePolicy        `json:"capture,omitempty"`
	PageLoading      *PageLoading          `json:"pageLoading,omitempty"`
	ExpectedProfile  *ExpectedProfile      `json:"expectedProfile,omitempty"`
	ExpectedTarget   *ExpectedTarget       `json:"expectedTarget,omitempty"`
	Members          []EvaluationMember    `json:"members,omitempty"`
	ConsoleCapture   bool                  `json:"consoleCapture,omitempty"`
	Dialogs          DialogPolicy          `json:"dialogs,omitempty"`
	Image            *bool                 `json:"image,omitempty"`
	To               string                `json:"to,omitempty"`
	Note             string                `json:"note,omitempty"`
	Find             string                `json:"find,omitempty"`
	Scope            *ObservationScope     `json:"scope,omitempty"`
	InteractiveOnly  *bool                 `json:"interactiveOnly,omitempty"`
	MaxElements      *int                  `json:"maxElements,omitempty"`
	Diff             *bool                 `json:"diff,omitempty"`
	ToFile           *bool                 `json:"toFile,omitempty"`
	AllowedOrigins   *[]string             `json:"allowedOrigins,omitempty"`
	Point            *PickPoint            `json:"point,omitempty"`
	Ref              string                `json:"ref,omitempty"`
	Within           *TaskLocator          `json:"within,omitempty"`
	Revision         *int                  `json:"revision,omitempty"`
	DialogID         string                `json:"dialogId,omitempty"`
	Accept           *bool                 `json:"accept,omitempty"`
	PromptText       *string               `json:"promptText,omitempty"`
	Frame            []string              `json:"frame,omitempty"`
	Expression       string                `json:"expression,omitempty"`
	World            EvaluationWorld       `json:"world,omitempty"`
	TimeoutMS        *int                  `json:"timeoutMs,omitempty"`
	WaitMS           int                   `json:"waitMs,omitempty"`
	Preset           string                `json:"preset,omitempty"`
	Cursor           string                `json:"cursor,omitempty"`
	Limit            *int                  `json:"limit,omitempty"`
	Kind             string                `json:"kind,omitempty"`
	ID               string                `json:"id,omitempty"`
	Outcome          ReconciliationOutcome `json:"outcome,omitempty"`
	ExpectedRevision *int                  `json:"expectedRevision,omitempty"`

	Display      DisplayMode     `json:"display,omitempty"`
	TaskID       string          `json:"taskId,omitempty"`
	RunID        string          `json:"runId,omitempty"`
	ProxyID      string          `json:"proxyId,omitempty"`
	GroupID      string          `json:"groupId,omitempty"`
	TemplateID   string          `json:"templateId,omitempty"`
	OperationID  string          `json:"operationId,omitempty"`
	ArtifactID   string          `json:"artifactId,omitempty"`
	Type         string          `json:"type"`
	Input        json.RawMessage `json:"input,omitempty"`
	ProfileID    string          `json:"profileId,omitempty"`
	SessionID    string          `json:"sessionId,omitempty"`
	ProposalID   string          `json:"proposalId,omitempty"`
	CollectionID string          `json:"collectionId,omitempty"`
	CheckpointID string          `json:"checkpointId,omitempty"`
	Headless     *bool           `json:"headless,omitempty"`
	URL          string          `json:"url,omitempty"`
	Engine       EngineKind      `json:"engine,omitempty"`
	Owner        string          `json:"owner,omitempty"`
	Reason       string          `json:"reason,omitempty"`
	PageID       string          `json:"pageId,omitempty"`
	Action       *BrowserAction  `json:"action,omitempty"`
	Verification *Verification   `json:"verification,omitempty"`
	Lease        *Lease          `json:"lease,omitempty"`
	RequestID    string          `json:"requestId,omitempty"`
	Title        string          `json:"title,omitempty"`
	Enabled      *bool           `json:"enabled,omitempty"`
	Format       string          `json:"format,omitempty"`
	Name         string          `json:"name,omitempty"`
	FindProvided bool            `json:"-"`
	NameProvided bool            `json:"-"`
	InputMode    InputMode       `json:"inputMode,omitempty"`
	PreviewID    string          `json:"previewId,omitempty"`
	OmitState    bool            `json:"omitState,omitempty"`
}
type RuntimeLaunch struct {
	Capture           *CapturePolicy                        `json:"capture,omitempty"`
	ConsoleCapture    bool                                  `json:"consoleCapture,omitempty"`
	Controller        string                                `json:"-"`
	Run               bool                                  `json:"-"`
	DiagnosticSecrets []string                              `json:"-"`
	Dialogs           DialogPolicy                          `json:"dialogs,omitempty"`
	DownloadMaxBytes  int64                                 `json:"downloadMaxBytes,omitempty"`
	OnDialog          func(Dialog) error                    `json:"-"`
	OnDialogError     func() error                          `json:"-"`
	OnScopeViolation  func(ScopeDiagnostic) error           `json:"-"`
	OnDialogClosed    func(string, *Dialog) error           `json:"-"`
	OnDialogEvent     func(DialogEvent) error               `json:"-"`
	RegisterDownload  func(Download, RuntimeArtifact) error `json:"-"`
	Display           DisplayMode                           `json:"display"`
	Purpose           LaunchPurpose                         `json:"purpose,omitempty"`
	Geolocation       *GeolocationPolicy                    `json:"geolocation,omitempty"`
	AllowedOrigins    []string                              `json:"allowedOrigins,omitempty"`
	SessionID         string                                `json:"sessionId"`
	Profile           Profile                               `json:"profile"`
	Proxy             *RuntimeProxy                         `json:"-"`
	VerifiedProxyExitIP  string                              `json:"-"`
	ExtensionDirs        []string                            `json:"-"`
	ExtensionWARWarnings []string                            `json:"-"`
	DeviceSerial         string                              `json:"-"`
	GPUBridgeURL         string                              `json:"-"`
	GPUBridgeMode        string                              `json:"-"`
	GPUBridgeFallback    string                              `json:"-"`
	GPUBridgeAllow       []string                            `json:"-"`
	GPUBridgeDeny        []string                            `json:"-"`
	GPUBridgeToken       string                              `json:"-"`
	DataDir              string                              `json:"dataDir"`
	ArtifactDir       string                                `json:"artifactDir"`
	UploadDir         string                                `json:"uploadDir"`
}
type RuntimeSessionInfo struct {
	RuntimeEnabled       bool                 `json:"runtimeEnabled"`
	RuntimeEnabledReason RuntimeEnabledReason `json:"runtimeEnabledReason,omitempty"`
	Challenge            *ChallengeState      `json:"challenge,omitempty"`
	Identity             IdentityCoverage     `json:"identity"`
	Geometry             *SessionGeometry     `json:"geometry,omitempty"`
	EngineFamily         string               `json:"engineFamily,omitempty"`
	Qualification        string               `json:"qualification,omitempty"`
	KeychainMode         string               `json:"keychainMode,omitempty"`
	Version              string               `json:"version"`
	Pages                []PageInfo           `json:"pages"`
	ActivePageID         *string              `json:"activePageId"`
	Metrics              SessionMetrics       `json:"metrics"`
	Recording            bool                 `json:"recording"`
}
type RuntimeArtifact struct {
	SkippedFrames int    `json:"skippedFrames,omitempty"`
	Path          string `json:"path"`
	Name          string `json:"name"`
	MIMEType      string `json:"mimeType"`
	Bytes         int64  `json:"bytes"`
}
type VerificationResult struct {
	Confirmed bool   `json:"confirmed"`
	Evidence  string `json:"evidence"`
}
type BrowserRuntime interface {
	Engines(context.Context) ([]EngineStatus, error)
	Launch(context.Context, RuntimeLaunch) (RuntimeSessionInfo, error)
	Stop(context.Context, string) ([]RuntimeArtifact, error)
	Info(context.Context, string) (RuntimeSessionInfo, error)
	Observe(context.Context, string, string, ...ObserveOptions) (Observation, error)
	PageInfo(context.Context, string, string) (PageInfo, error)
	Evaluate(context.Context, string, EvaluateInput) (EvaluationResult, error)
	Console(context.Context, string, DiagnosticQuery) (DiagnosticPage, error)
	Network(context.Context, string, DiagnosticQuery) (DiagnosticPage, error)
	PageFiles(context.Context, string, string) (*PageFiles, error)
	Downloads(context.Context, string) ([]Download, error)
	RespondDialog(context.Context, string, DialogResponse) error
	CDPEndpoint(context.Context, string) (string, error)
	DraftDigest(context.Context, string, ...Locator) (string, error)
	Act(context.Context, string, BrowserAction, ...InputPolicy) error
	Rows(context.Context, string, RowQuery) (RowPage, error)
	Extract(context.Context, string, ExtractInput) (Extraction, error)
	Verify(context.Context, string, Verification) (VerificationResult, error)
	Screenshot(context.Context, string) ([]byte, error)
	Record(context.Context, string, bool) (*RuntimeArtifact, error)
	CapturePage(context.Context, string, PageCaptureInput) (PageCapture, error)
	ReadBindingTarget(context.Context, string, BindingTarget) (BindingValue, error)
	SetRunScope(context.Context, string, []string) error
	// ProfileEngines receives pinned profile IDs mapped to their declared engine and private directory.
	ProfileEngines(context.Context, map[string]ProfileEngineRef) (map[string]EngineAvailability, error)
	ConfigureProfileEngine(context.Context, string, ProfileEnginePolicy) error
	MaintenanceRuntime
	ProfileInspectionRuntime
	SessionWindowRuntime
	PickerRuntime
	ScreencastRuntime
	PreviewMetadataRuntime
	CaptureRuntime
	RunCaptureRuntime
	PortableProfileEngineRuntime
	PublicCacheStats() PublicCacheStats
	DiscoverAndroidDevices(context.Context) ([]Device, error)
	ExportOriginStorage(context.Context, string, []string) ([]StorageStateOrigin, error)
	ImportOriginStorage(context.Context, string, []StorageStateOrigin) ([]ItemOutcome, error)
	Fetch(context.Context, string, FetchInput) (FetchResult, error)
	Health(context.Context, string) (SessionHealth, error)
	SetPageLoading(context.Context, string, *PageLoading) (*PageLoading, error)
	Preview(context.Context, string) ([]byte, error)
	ActBatch(context.Context, string, []BrowserAction, ...InputPolicy) (int, error)
	DialogHistory(context.Context, string) ([]DialogEvent, error)
	ReserveLaunch(string) error
	ControlChanged(string, string, int)
	PageOverrides(string, int, PageOverrideInput) (*PageOverrideResult, error)
	WindowTakenOver(string)
	DialogAttentionResolved(string)
	RememberDiagnosticSecrets(string, ...string)
	ExternalCDPPolicy(string) (string, bool, error)
	InvalidateExternalReferences(string)
	Close() error
}

// TruncateText keeps a UTF-8 byte budget without cutting a rune or retaining
// a partial combining sequence at the cut.
func TruncateText(text string, budget int) string {
	if budget <= 0 {
		return ""
	}
	if len(text) <= budget {
		return text
	}
	end := budget
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	next, _ := utf8.DecodeRuneInString(text[end:])
	text = text[:end]
	if !unicode.IsMark(next) {
		return text
	}
	for len(text) > 0 {
		r, size := utf8.DecodeLastRuneInString(text)
		if !unicode.IsMark(r) {
			break
		}
		text = text[:len(text)-size]
	}
	return text
}
