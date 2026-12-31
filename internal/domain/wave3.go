package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type Blocker struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Label  string `json:"label"`
	Reason string `json:"reason"`
}

type CodedError struct {
	Code     string
	Message  string
	Status   int
	Field    string
	Blockers []Blocker
}

func (e *CodedError) Error() string          { return e.Message }
func (e *CodedError) CodeValue() string      { return e.Code }
func (e *CodedError) MessageValue() string   { return e.Message }
func (e *CodedError) StatusValue() int       { return e.Status }
func (e *CodedError) FieldPathValue() string { return e.Field }
func (e *CodedError) BlockersValue() []Blocker {
	return e.Blockers
}

var ErrNotImplemented = &CodedError{
	Code:    "not_implemented",
	Message: "This operation is not implemented yet.",
	Status:  501,
}

type ProxyEndpoint struct {
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
}

func (e ProxyEndpoint) String() string {
	return strings.ToLower(e.Scheme) + "://" + net.JoinHostPort(e.Host, strconv.Itoa(e.Port))
}

func (e ProxyEndpoint) Canonical() string {
	return strings.ToLower(e.Scheme) + "://" + net.JoinHostPort(canonicalProxyHost(e.Host), strconv.Itoa(e.Port))
}

func canonicalProxyHost(host string) string {
	addrPart, zone, hasZone := strings.Cut(host, "%")
	if addr, err := netip.ParseAddr(addrPart); err == nil && addr.Is6() {
		canon := strings.ToLower(addr.String())
		if hasZone && zone != "" {
			return canon + "%" + zone
		}
		return canon
	}
	return strings.ToLower(host)
}

func DefaultProxyPort(scheme string) int {
	switch strings.ToLower(scheme) {
	case "http":
		return 80
	case "https":
		return 443
	case "socks5":
		return 1080
	default:
		return 0
	}
}

type ProxyCheck struct {
	Revision  int    `json:"revision"`
	ExitIP    string `json:"exitIp"`
	Country   string `json:"country"`
	Timezone  string `json:"timezone,omitempty"`
	CheckedAt string `json:"checkedAt"`
	LatencyMS int    `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

// ProxyEditGuard is a precondition for one save, never stored on a profile.
// AssignedID and ExpectedProxyIP describe the profile before editing. The
// selected connection may be a different one or the basis for an inline copy.
type ProxyEditGuard struct {
	AssignedID      string      `json:"assignedId,omitempty"`
	ExpectedProxyIP string      `json:"expectedProxyIp,omitempty"`
	SelectedID      string      `json:"selectedId,omitempty"`
	Revision        int         `json:"revision,omitempty"`
	Check           *ProxyCheck `json:"check,omitempty"`
}

type ProxyCountryAcceptance struct {
	Country    string `json:"country"`
	Revision   int    `json:"revision"`
	AcceptedAt string `json:"acceptedAt"`
	AcceptedBy string `json:"acceptedBy"`
}

type RotationOutcome struct {
	HistoricalCheckUnavailable bool   `json:"historicalCheckUnavailable,omitempty"`
	Method                     string `json:"method"`
	Dispatched                 bool   `json:"dispatched"`
	StatusCode                 int    `json:"statusCode,omitempty"`
	RoutesMarkedStale          int    `json:"routesMarkedStale"`
	Error                      string `json:"error,omitempty"`
}

type IdentitySuggestions struct {
	Country   string   `json:"country"`
	Timezones []string `json:"timezones"`
	Locale    string   `json:"locale,omitempty"`
}

type Proxy struct {
	ID string `json:"id"`
	ProxyEndpoint
	Name                 string                  `json:"name"`
	HasUsername          bool                    `json:"hasUsername"`
	HasPassword          bool                    `json:"hasPassword"`
	ChangeIPURLSet       bool                    `json:"changeIpUrlSet"`
	Tags                 []string                `json:"tags"`
	Revision             int                     `json:"revision"`
	Legacy               bool                    `json:"legacy,omitempty"`
	LastCheck            *ProxyCheck             `json:"lastCheck"`
	AcceptedProxyCountry *ProxyCountryAcceptance `json:"acceptedProxyCountry"`
	CreatedAt            string                  `json:"createdAt"`
	UpdatedAt            string                  `json:"updatedAt"`
}

type ProxySecret struct {
	V           int    `json:"v,omitempty"`
	Server      string `json:"server,omitempty"`
	Username    string `json:"username,omitempty"`
	Password    string `json:"password,omitempty"`
	ChangeIPURL string `json:"changeIpUrl,omitempty"`
	DupKey      string `json:"dupKey,omitempty"`
}

type RuntimeProxy struct {
	ID       string `json:"-"`
	Revision int    `json:"-"`
	Scheme   string `json:"-"`
	Host     string `json:"-"`
	Port     int    `json:"-"`
	Server   string `json:"-"`
	Username string `json:"-"`
	Password string `json:"-"`
}

type Route struct {
	ProxyID   string `json:"proxyId"`
	Revision  int    `json:"revision"`
	ExitIP    string `json:"exitIp"`
	Country   string `json:"country"`
	Timezone  string `json:"timezone,omitempty"`
	CheckedAt string `json:"checkedAt"`
	Stale     bool   `json:"stale"`
}

type ProxyInput struct {
	ExpectedRevision *int     `json:"expectedRevision,omitempty"`
	Name             *string  `json:"name,omitempty"`
	Line             *string  `json:"line,omitempty"`
	Server           *string  `json:"server,omitempty"`
	Scheme           *string  `json:"scheme,omitempty"`
	Host             *string  `json:"host,omitempty"`
	Port             *int     `json:"port,omitempty"`
	Username         *string  `json:"username,omitempty"`
	Password         *string  `json:"password,omitempty"`
	ChangeIPURL      *string  `json:"changeIpUrl,omitempty"`
	ClearCredentials *bool    `json:"clearCredentials,omitempty"`
	Tags             []string `json:"tags,omitempty"`
}

type ProxyPage struct {
	Items      []Proxy `json:"items"`
	NextCursor string  `json:"nextCursor"`
	Total      int     `json:"total"`
}

type Group struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Order int    `json:"order"`
}

type GroupInput struct {
	Name  *string `json:"name,omitempty"`
	Color *string `json:"color,omitempty"`
	Order *int    `json:"order,omitempty"`
}

type GeolocationPolicy struct {
	Mode      string   `json:"mode"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
	Accuracy  *float64 `json:"accuracy,omitempty"`
}

func (g GeolocationPolicy) Validate() error {
	switch g.Mode {
	case "deny", "auto":
		if g.Latitude != nil || g.Longitude != nil || g.Accuracy != nil {
			return fmt.Errorf("coordinates are valid only with manual geolocation")
		}
		return nil
	case "manual":
		if g.Latitude == nil || g.Longitude == nil {
			return fmt.Errorf("manual geolocation requires latitude and longitude")
		}
		if *g.Latitude < -90 || *g.Latitude > 90 || *g.Longitude < -180 || *g.Longitude > 180 {
			return fmt.Errorf("geolocation coordinates are out of range")
		}
		if g.Accuracy != nil && (*g.Accuracy <= 0 || *g.Accuracy > 100000) {
			return fmt.Errorf("geolocation accuracy must be between 0 and 100000 meters")
		}
		return nil
	default:
		return fmt.Errorf("geolocation mode must be auto, deny, or manual")
	}
}

type IdentityProvenance struct {
	Locale   string `json:"locale"`
	Timezone string `json:"timezone"`
	ProxyID  string `json:"proxyId,omitempty"`
	Revision int    `json:"revision,omitempty"`
}

type ProfileExecutionIdentity struct {
	PageLoading        *PageLoading       `json:"pageLoading,omitempty"`
	Engine             EngineKind         `json:"engine"`
	Locale             string             `json:"locale"`
	Timezone           string             `json:"timezone"`
	Viewport           Viewport           `json:"viewport"`
	Seed               int                `json:"seed"`
	ProxyID            string             `json:"proxyId,omitempty"`
	ProxyRevision      int                `json:"proxyRevision,omitempty"`
	Geolocation        *GeolocationPolicy `json:"geolocation,omitempty"`
	StrictProxy        bool               `json:"strictProxy"`
	ExpectedProxyIP    string             `json:"expectedProxyIp,omitempty"`
	MatchProxyTimezone bool               `json:"matchProxyTimezone,omitempty"`
	MatchProxyLocale   bool               `json:"matchProxyLocale,omitempty"`
	HardwareMode       HardwareMode       `json:"hardwareMode,omitempty"`
	BehaviorMode       BehaviorMode       `json:"behaviorMode,omitempty"`
	Persona            *PersonaPolicy     `json:"persona,omitempty"`
	DeviceID           string             `json:"deviceId,omitempty"`
	ExtensionPins      []ExtensionPin     `json:"extensionPins,omitempty"`
}

type TemplateSettings struct {
	PageLoading  *PageLoading       `json:"pageLoading,omitempty"`
	Engine       *EngineKind        `json:"engine,omitempty"`
	Viewport     *Viewport          `json:"viewport,omitempty"`
	Locale       *string            `json:"locale,omitempty"`
	Timezone     *string            `json:"timezone,omitempty"`
	Interaction  *InteractionMode   `json:"interaction,omitempty"`
	HardwareMode *HardwareMode      `json:"hardwareMode,omitempty"`
	BehaviorMode *BehaviorMode      `json:"behaviorMode,omitempty"`
	Persona      *PersonaPolicy     `json:"persona,omitempty"`
	StartURL     *string            `json:"startUrl,omitempty"`
	GroupID      *string            `json:"groupId,omitempty"`
	Tags         []string           `json:"tags,omitempty"`
	Geolocation  *GeolocationPolicy `json:"geolocation,omitempty"`
	StrictProxy  *bool              `json:"strictProxy,omitempty"`
}

type Template struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Settings  TemplateSettings `json:"settings"`
	CreatedAt string           `json:"createdAt"`
	UpdatedAt string           `json:"updatedAt"`
}

type TemplateInput struct {
	Name          *string           `json:"name,omitempty"`
	FromProfileID *string           `json:"fromProfileId,omitempty"`
	Settings      *TemplateSettings `json:"settings,omitempty"`
}

type ItemOutcome struct {
	Index       int    `json:"index"`
	Key         string `json:"key"`
	Status      string `json:"status"`
	ID          string `json:"id,omitempty"`
	DuplicateOf string `json:"duplicateOf,omitempty"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
}

type BulkCounts struct {
	Total     int `json:"total"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
	Pending   int `json:"pending"`
}

type BulkInput struct {
	Action     string          `json:"action"`
	ProfileIDs []string        `json:"profileIds"`
	Params     json.RawMessage `json:"params,omitempty"`
}

type BulkOperation struct {
	ID          string            `json:"id"`
	Action      string            `json:"action"`
	ProfileIDs  []string          `json:"profileIds"`
	Params      json.RawMessage   `json:"params,omitempty"`
	Assignments map[string]string `json:"assignments,omitempty"`
	Status      string            `json:"status"`
	Counts      BulkCounts        `json:"counts"`
	Items       []ItemOutcome     `json:"items"`
	PrincipalID string            `json:"-"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

type PartitionKey struct {
	TopLevelSite         string `json:"topLevelSite,omitempty"`
	HasCrossSiteAncestor bool   `json:"hasCrossSiteAncestor,omitempty"`
	Opaque               bool   `json:"opaque,omitempty"`
}

type Cookie struct {
	Name         string        `json:"name"`
	Value        string        `json:"value"`
	Domain       string        `json:"domain"`
	Path         string        `json:"path"`
	Expires      *float64      `json:"expires"`
	HTTPOnly     bool          `json:"httpOnly"`
	Secure       bool          `json:"secure"`
	SameSite     string        `json:"sameSite,omitempty"`
	Priority     string        `json:"priority,omitempty"`
	SourceScheme string        `json:"sourceScheme,omitempty"`
	SourcePort   int           `json:"sourcePort,omitempty"`
	PartitionKey *PartitionKey `json:"partitionKey,omitempty"`
}

type CookieLossCounts struct {
	SameSite  int `json:"sameSite"`
	Priority  int `json:"priority"`
	Partition int `json:"partition"`
}

type CookieExportResult struct {
	Format   string            `json:"format"`
	Artifact *Artifact         `json:"artifact,omitempty"`
	Count    int               `json:"count"`
	Loss     *CookieLossCounts `json:"loss,omitempty"`
}

type CookieImportResult struct {
	Format           string        `json:"format"`
	Mode             string        `json:"mode"`
	Applied          int           `json:"applied"`
	Skipped          int           `json:"skipped"`
	Failed           int           `json:"failed"`
	Items            []ItemOutcome `json:"items"`
	BackupArtifactID string        `json:"backupArtifactId,omitempty"`
}

// StorageStateEntry is one localStorage key/value pair under an origin.
type StorageStateEntry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// StorageStateOrigin captures per-origin localStorage for Playwright-compatible
// storageState import/export.
type StorageStateOrigin struct {
	Origin       string              `json:"origin"`
	LocalStorage []StorageStateEntry `json:"localStorage"`
}

// StorageStateDocument extends Playwright storageState with full Chromium
// cookie attributes (sameSite, priority, sourceScheme, sourcePort, partitionKey).
type StorageStateDocument struct {
	Cookies []Cookie             `json:"cookies"`
	Origins []StorageStateOrigin `json:"origins"`
}

// WarmupRecipeResult returns a validated TaskConfig and step outline without
// fabricating account trust scores.
type WarmupRecipeResult struct {
	Config   TaskConfig `json:"config"`
	Steps    []string   `json:"steps"`
	Warnings []string   `json:"warnings,omitempty"`
}

type ObservedValue[T any] struct {
	Value      T      `json:"value"`
	Source     string `json:"source"`
	ObservedAt string `json:"observedAt,omitempty"`
	Context    string `json:"context,omitempty"`
	Coverage   string `json:"coverage,omitempty"`
}

type WebRTCIdentity struct {
	Mode         ObservedValue[string] `json:"mode"`
	LeakObserved *ObservedValue[bool]  `json:"leakObserved,omitempty"`
}

type ExtensionInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Enabled *bool  `json:"enabled"`
	Source  string `json:"source"`
}

type StealthCheckStatus string

const (
	StealthPass StealthCheckStatus = "pass"
	StealthWarn StealthCheckStatus = "warn"
	StealthFail StealthCheckStatus = "fail"
	StealthInfo StealthCheckStatus = "info"
)

// StealthCheck is one local observation of a browser surface that websites can
// query. It is not a detection score or evidence that a third party accepts or
// rejects the session.
type StealthCheck struct {
	ID       string             `json:"id"`
	Label    string             `json:"label"`
	Status   StealthCheckStatus `json:"status"`
	Observed string             `json:"observed"`
	Detail   string             `json:"detail,omitempty"`
}

type StealthAudit struct {
	Summary string         `json:"summary"`
	Checks  []StealthCheck `json:"checks"`
}

type ClientHintsInfo struct {
	Brands          []string `json:"brands"`
	FullVersionList []string `json:"fullVersionList,omitempty"`
	Platform        string   `json:"platform,omitempty"`
	Architecture    string   `json:"architecture,omitempty"`
	Model           string   `json:"model,omitempty"`
	Mobile          bool     `json:"mobile"`
}

type IdentityReport struct {
	ProfileID           string                          `json:"profileId"`
	SessionID           string                          `json:"sessionId,omitempty"`
	ActualEngine        string                          `json:"actualEngine,omitempty"`
	UserAgent           ObservedValue[string]           `json:"userAgent"`
	ClientHints         *ObservedValue[ClientHintsInfo] `json:"clientHints,omitempty"`
	WebGLVendor         *ObservedValue[string]          `json:"webglVendor,omitempty"`
	WebGLRenderer       ObservedValue[string]           `json:"webglRenderer"`
	CanvasMode          ObservedValue[string]           `json:"canvasMode"`
	Language            ObservedValue[string]           `json:"language"`
	Languages           *ObservedValue[[]string]        `json:"languages,omitempty"`
	AcceptLanguage      *ObservedValue[string]          `json:"acceptLanguage,omitempty"`
	Timezone            ObservedValue[string]           `json:"timezone"`
	Geolocation         ObservedValue[string]           `json:"geolocation"`
	Screen              *ObservedValue[string]          `json:"screen,omitempty"`
	Geometry            *SessionGeometry                `json:"geometry,omitempty"`
	Webdriver           *ObservedValue[bool]            `json:"webdriver,omitempty"`
	HardwareMode        *ObservedValue[string]          `json:"hardwareMode,omitempty"`
	HardwareConcurrency *ObservedValue[int]             `json:"hardwareConcurrency,omitempty"`
	DeviceMemory        *ObservedValue[float64]         `json:"deviceMemory,omitempty"`
	HardwareCoherence   *ObservedValue[string]          `json:"hardwareCoherence,omitempty"`
	StealthAudit        *StealthAudit                   `json:"stealthAudit,omitempty"`
	Coverage            *IdentityCoverage               `json:"coverage,omitempty"`
	WebRTC              WebRTCIdentity                  `json:"webrtc"`
	Proxy               *ObservedValue[string]          `json:"proxy,omitempty"`
	Route               *Route                          `json:"route,omitempty"`
	Extensions          []ExtensionInfo                 `json:"extensions"`
	ExtensionsNote      string                          `json:"extensionsNote"`
}

type RetentionSettings struct {
	Enabled        bool `json:"enabled"`
	OperationsDays int  `json:"operationsDays"`
	RunsDays       int  `json:"runsDays"`
	ArtifactsDays  int  `json:"artifactsDays"`
}

func DefaultRetentionSettings() RetentionSettings {
	return RetentionSettings{
		Enabled:        false,
		OperationsDays: 90,
		RunsDays:       180,
		ArtifactsDays:  90,
	}
}

type LaunchPurpose string

const (
	LaunchInteractive LaunchPurpose = "interactive"
	LaunchRun         LaunchPurpose = "run"
	LaunchMaintenance LaunchPurpose = "maintenance"
)

type MaintenanceRuntime interface {
	Cookies(context.Context, string) ([]Cookie, error)
	ClearCookies(context.Context, string) error
	SetCookies(context.Context, string, []Cookie) ([]ItemOutcome, error)
}

type ProfileInspectionRuntime interface {
	Identity(context.Context, string) (IdentityReport, error)
	ConfirmProfileProcessesAbsent(ctx context.Context, dataDir string) error
}

// UnimplementedWave3Runtime gives test doubles default not_implemented or no-op
// implementations for optional BrowserRuntime methods.
type UnimplementedWave3Runtime struct{}

func (UnimplementedWave3Runtime) Cookies(context.Context, string) ([]Cookie, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) ClearCookies(context.Context, string) error {
	return ErrNotImplemented
}
func (UnimplementedWave3Runtime) SetCookies(context.Context, string, []Cookie) ([]ItemOutcome, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) Identity(context.Context, string) (IdentityReport, error) {
	return IdentityReport{}, ErrNotImplemented
}
// ConfirmProfileProcessesAbsent returns nil on the lightweight test double so
// production trash and archive cleanup guards can fail closed on every error.
func (UnimplementedWave3Runtime) ConfirmProfileProcessesAbsent(context.Context, string) error {
	return nil
}
func (UnimplementedWave3Runtime) PublicCacheStats() PublicCacheStats {
	return PublicCacheStats{}
}
func (UnimplementedWave3Runtime) DiscoverAndroidDevices(context.Context) ([]Device, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) ExportOriginStorage(context.Context, string, []string) ([]StorageStateOrigin, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) ImportOriginStorage(context.Context, string, []StorageStateOrigin) ([]ItemOutcome, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) Fetch(context.Context, string, FetchInput) (FetchResult, error) {
	return FetchResult{}, ErrNotImplemented
}
func (UnimplementedWave3Runtime) Health(context.Context, string) (SessionHealth, error) {
	return SessionHealth{}, ErrNotImplemented
}
func (UnimplementedWave3Runtime) SetPageLoading(context.Context, string, *PageLoading) (*PageLoading, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) CaptureEvidence(context.Context, string, bool) (*ResponseEvidence, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) NewRunCapture(string) RunCapture {
	return nil
}
func (UnimplementedWave3Runtime) DescribePortableProfileEngine(string) (*PortableProfileEngine, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) PreparePortableProfileEngine(context.Context, string, *PortableProfileEngine) error {
	return ErrNotImplemented
}
func (UnimplementedWave3Runtime) Show(context.Context, string) (RuntimeSessionInfo, error) {
	return RuntimeSessionInfo{}, ErrNotImplemented
}
func (UnimplementedWave3Runtime) Pick(context.Context, string, PickInput) (PickResult, error) {
	return PickResult{}, ErrNotImplemented
}
func (UnimplementedWave3Runtime) StartScreencast(context.Context, string, []string) (<-chan ScreencastFrame, func(), error) {
	return nil, nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) ScreencastInput(context.Context, string, []string, ScreencastInput) error {
	return ErrNotImplemented
}
func (UnimplementedWave3Runtime) ReleaseScreencastInputs(string) {}
func (UnimplementedWave3Runtime) PreviewWithMeta(context.Context, string, PreviewUse) (PreviewFrame, error) {
	return PreviewFrame{}, ErrNotImplemented
}
func (UnimplementedWave3Runtime) Preview(context.Context, string) ([]byte, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) ActBatch(context.Context, string, []BrowserAction, ...InputPolicy) (int, error) {
	return 0, ErrNotImplemented
}
func (UnimplementedWave3Runtime) DialogHistory(context.Context, string) ([]DialogEvent, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) ReserveLaunch(string) error { return nil }
func (UnimplementedWave3Runtime) PageOverrides(string, int, PageOverrideInput) (*PageOverrideResult, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) PageFiles(context.Context, string, string) (*PageFiles, error) {
	return nil, ErrNotImplemented
}
func (UnimplementedWave3Runtime) ControlChanged(string, string, int)          {}
func (UnimplementedWave3Runtime) WindowTakenOver(string)                      {}
func (UnimplementedWave3Runtime) DialogAttentionResolved(string)              {}
func (UnimplementedWave3Runtime) RememberDiagnosticSecrets(string, ...string) {}
func (UnimplementedWave3Runtime) ExternalCDPPolicy(string) (string, bool, error) {
	return "", false, ErrNotImplemented
}
func (UnimplementedWave3Runtime) InvalidateExternalReferences(string) {}

func (e EngineKind) AcceptsProxy(scheme string, _ bool) error {
	normalized := strings.ToLower(strings.TrimSpace(scheme))
	if normalized == "" {
		return nil
	}
	if desc, ok := LookupEngine(e); ok {
		for _, allowed := range desc.ProxySchemes {
			if normalized == allowed {
				return nil
			}
		}
		return &CodedError{
			Code:    "proxy_unsupported",
			Message: "Unsupported proxy scheme. Choose http, https, or socks5.",
			Status:  400,
		}
	}
	switch normalized {
	case "http", "https", "socks5":
		return nil
	default:
		return &CodedError{
			Code:    "proxy_unsupported",
			Message: "Unsupported proxy scheme. Choose http, https, or socks5.",
			Status:  400,
		}
	}
}

var urlSchemePrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// ParseProxyLine parses full proxy URLs and shorthand lines (user:pass@host:port, host:port:user:pass, host:port)
// using one canonical host, port, and scheme parser.
func ParseProxyLine(raw string) (ProxyEndpoint, string, string, error) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return ProxyEndpoint{}, "", "", &CodedError{Code: "validation_error", Message: "Proxy server or line cannot be empty.", Status: 400}
	}
	if len(line) > 4000 || containsControlOrSpace(line) {
		return ProxyEndpoint{}, "", "", &CodedError{Code: "invalid_proxy", Message: "Proxy line exceeds limits or contains control characters or spaces.", Status: 400}
	}
	var user, pass string
	var ep ProxyEndpoint
	if urlSchemePrefix.MatchString(line) {
		var err error
		ep, user, pass, err = parseProxyURL(line)
		if err != nil {
			return ProxyEndpoint{}, "", "", err
		}
	} else {
		// Disallow unknown schemes written without "://", except host:port lines.
		var userFormEP, hostFormEP ProxyEndpoint
		var ufUser, ufPass, hfUser, hfPass string
		var ufOK, hfOK bool

		if at := strings.LastIndex(line, "@"); at >= 0 {
			if candidate, err := parseAuthority(line[at+1:], "http", true); err == nil {
				if u, p, ok := strings.Cut(line[:at], ":"); ok {
					ufUser, ufPass, userFormEP, ufOK = u, p, candidate, true
				}
			}
		}
		if hostPart, rest, ok := splitLeadingHostPort(line); ok {
			if candidate, err := parseAuthority(hostPart, "http", true); err == nil {
				if u, p, hasPass := strings.Cut(rest, ":"); hasPass {
					hfUser, hfPass, hostFormEP, hfOK = u, p, candidate, true
				}
			}
		}
		switch {
		case ufOK && hfOK:
			return ProxyEndpoint{}, "", "", &CodedError{Code: "validation_error", Message: "Proxy line is ambiguous. Use the URL form scheme://user:pass@host:port.", Status: 400}
		case ufOK:
			ep, user, pass = userFormEP, ufUser, ufPass
		case hfOK:
			ep, user, pass = hostFormEP, hfUser, hfPass
		default:
			candidate, err := parseAuthority(line, "http", true)
			if err != nil {
				return ProxyEndpoint{}, "", "", &CodedError{Code: "validation_error", Message: "Use a proxy URL or a proxy line with a valid host and port.", Status: 400}
			}
			ep = candidate
		}
	}
	if len(user) > 500 || len(pass) > 2000 {
		return ProxyEndpoint{}, "", "", &CodedError{Code: "invalid_proxy", Message: "Proxy credentials exceed the supported limits.", Status: 400}
	}
	return ep, user, pass, nil
}

// ParseProxyServer parses a stored server URL or shorthand host:port without embedded userinfo.
func ParseProxyServer(raw string) (ProxyEndpoint, error) {
	if raw == "" || len(raw) > 2000 || containsControlOrSpace(raw) {
		return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy server is empty, invalid, or exceeds limits.", Status: 400}
	}
	if urlSchemePrefix.MatchString(raw) {
		ep, user, pass, err := parseProxyURL(raw)
		if err != nil {
			return ProxyEndpoint{}, err
		}
		if user != "" || pass != "" || strings.Contains(raw, "@") {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Stored proxy server must not embed credentials.", Status: 400}
		}
		return ep, nil
	}
	return parseAuthority(raw, "http", true)
}

func splitLeadingHostPort(s string) (hostPort string, rest string, ok bool) {
	if strings.HasPrefix(s, "[") {
		rb := strings.IndexByte(s, ']')
		if rb <= 1 || rb+1 >= len(s) || s[rb+1] != ':' {
			return "", "", false
		}
		after := s[rb+2:]
		colon := strings.IndexByte(after, ':')
		if colon <= 0 {
			return "", "", false
		}
		return s[:rb+2+colon], after[colon+1:], true
	}
	c1 := strings.IndexByte(s, ':')
	if c1 <= 0 || c1+1 >= len(s) {
		return "", "", false
	}
	afterC1 := s[c1+1:]
	c2 := strings.IndexByte(afterC1, ':')
	if c2 <= 0 || c2+1 >= len(afterC1) {
		return "", "", false
	}
	return s[:c1+1+c2], afterC1[c2+1:], true
}

func parseProxyURL(raw string) (ProxyEndpoint, string, string, error) {
	idx := strings.Index(raw, "://")
	scheme := strings.ToLower(raw[:idx])
	if scheme != "http" && scheme != "https" && scheme != "socks5" {
		return ProxyEndpoint{}, "", "", &CodedError{Code: "invalid_proxy", Message: "Use an HTTP, HTTPS, or SOCKS5 proxy host and port.", Status: 400}
	}
	// Strip an optional single trailing slash without letting net/url silently eat paths/queries.
	rest := raw[idx+3:]
	if rest == "" || strings.ContainsAny(rest, "?#") {
		return ProxyEndpoint{}, "", "", &CodedError{Code: "invalid_proxy", Message: "Use an HTTP, HTTPS, or SOCKS5 proxy host and port.", Status: 400}
	}
	if strings.HasSuffix(rest, "/") {
		rest = rest[:len(rest)-1]
	}
	if strings.Contains(rest, "/") {
		return ProxyEndpoint{}, "", "", &CodedError{Code: "invalid_proxy", Message: "Use an HTTP, HTTPS, or SOCKS5 proxy host and port.", Status: 400}
	}
	// Extract optional userinfo from right-most "@" so encoded credentials stay exact while URL rules hold.
	authority := rest
	var user, pass string
	if at := strings.LastIndexByte(rest, '@'); at >= 0 {
		authority = rest[at+1:]
		rawInfo := rest[:at]
		uParsed, err := url.Parse(scheme + "://" + rawInfo + "@example.invalid")
		if err != nil || uParsed.User == nil {
			return ProxyEndpoint{}, "", "", &CodedError{Code: "invalid_proxy", Message: "Proxy userinfo is invalid.", Status: 400}
		}
		user = uParsed.User.Username()
		pass, _ = uParsed.User.Password()
	}
	ep, err := parseAuthority(authority, scheme, false)
	if err != nil {
		return ProxyEndpoint{}, "", "", err
	}
	return ep, user, pass, nil
}

func parseAuthority(authority, scheme string, requireExplicitPort bool) (ProxyEndpoint, error) {
	if authority == "" || strings.ContainsAny(authority, "@/?#\\") {
		return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy authority is malformed.", Status: 400}
	}
	var host, portStr string
	isV6 := false
	if strings.HasPrefix(authority, "[") {
		rb := strings.IndexByte(authority, ']')
		if rb <= 1 {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Malformed bracketed IPv6 proxy host.", Status: 400}
		}
		isV6 = true
		host = authority[1:rb]
		tail := authority[rb+1:]
		if tail == "" {
			if requireExplicitPort {
				return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy port is required.", Status: 400}
			}
		} else if !strings.HasPrefix(tail, ":") || len(tail) == 1 {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Malformed proxy port.", Status: 400}
		} else {
			portStr = tail[1:]
		}
	} else {
		if strings.ContainsAny(authority, "[]") {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Malformed brackets in proxy host.", Status: 400}
		}
		colon := strings.IndexByte(authority, ':')
		if colon < 0 {
			if requireExplicitPort {
				return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy port is required.", Status: 400}
			}
			host = authority
		} else {
			if colon == 0 || colon+1 >= len(authority) || strings.Contains(authority[colon+1:], ":") {
				return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Use bracketed [host] for IPv6 addresses and a numeric port.", Status: 400}
			}
			host = authority[:colon]
			portStr = authority[colon+1:]
		}
	}

	port := DefaultProxyPort(scheme)
	if portStr != "" {
		if len(portStr) > 5 {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy port is out of range.", Status: 400}
		}
		for i := 0; i < len(portStr); i++ {
			if portStr[i] < '0' || portStr[i] > '9' {
				return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy port must be numeric.", Status: 400}
			}
		}
		n, err := strconv.Atoi(portStr)
		if err != nil || n < 1 || n > 65535 {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy port must be between 1 and 65535.", Status: 400}
		}
		port = n
	}

	if isV6 {
		addrPart, zone, hasZone := strings.Cut(host, "%")
		if hasZone && (zone == "" || strings.ContainsAny(zone, "%:@/?#\\")) {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy IPv6 zone identifier is invalid.", Status: 400}
		}
		addr, err := netip.ParseAddr(addrPart)
		if err != nil || !addr.Is6() {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy IPv6 address is invalid.", Status: 400}
		}
	} else {
		if host == "" || len(host) > 253 || strings.HasPrefix(host, ".") || strings.Contains(host, "..") || strings.ContainsAny(host, "[]:%\\@/?#") {
			return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy hostname is invalid.", Status: 400}
		}
		if allDigitsOrDots(host) {
			addr, err := netip.ParseAddr(host)
			if err != nil || !addr.Is4() {
				return ProxyEndpoint{}, &CodedError{Code: "invalid_proxy", Message: "Proxy IPv4 address is invalid.", Status: 400}
			}
		}
	}
	return ProxyEndpoint{Scheme: scheme, Host: host, Port: port}, nil
}

func allDigitsOrDots(s string) bool {
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && s[i] != '.' {
			return false
		}
	}
	return s != ""
}

func containsControlOrSpace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func validateWave3Command(c Command, fields map[string]json.RawMessage) error {
	for _, id := range []string{c.ProxyID, c.GroupID, c.TemplateID, c.OperationID, c.ArtifactID} {
		if len(id) > 120 {
			return fmt.Errorf("identifier exceeds 120 characters")
		}
	}
	switch c.Type {
	case "proxy.list":
		if c.Limit != nil && (*c.Limit < 1 || *c.Limit > 500) {
			return fmt.Errorf("limit must be 1 to 500")
		}
	case "proxy.acceptCountry":
		var payload struct {
			Revision int    `json:"revision"`
			Country  string `json:"country"`
		}
		if err := DecodeStrict(bytes.NewReader(c.Input), &payload); err != nil {
			return err
		}
		if payload.Revision < 1 || len(strings.TrimSpace(payload.Country)) != 2 {
			return fmt.Errorf("proxy.acceptCountry requires positive revision and 2-letter country")
		}
	case "profile.bulk":
		var bulk BulkInput
		if err := DecodeStrict(bytes.NewReader(c.Input), &bulk); err != nil {
			return err
		}
		switch bulk.Action {
		case "addTags", "removeTags", "setGroup", "assignProxies", "start", "stop", "trash", "cookieExport", "cookieImport":
		default:
			return fmt.Errorf("unsupported bulk action %q", bulk.Action)
		}
		if len(bulk.ProfileIDs) < 1 || len(bulk.ProfileIDs) > 200 {
			return fmt.Errorf("profileIds must contain 1 to 200 entries")
		}
		seen := make(map[string]bool, len(bulk.ProfileIDs))
		for _, id := range bulk.ProfileIDs {
			if id == "" || len(id) > 120 || seen[id] {
				return fmt.Errorf("profileIds must contain unique non-empty IDs up to 120 characters")
			}
			seen[id] = true
		}
	case "template.instantiate":
		var payload struct {
			Count int `json:"count"`
		}
		if err := DecodeStrict(bytes.NewReader(c.Input), &payload); err != nil {
			return err
		}
		if payload.Count < 1 || payload.Count > 100 {
			return fmt.Errorf("count must be 1 to 100")
		}
	case "cookie.export":
		if c.Format != "json" && c.Format != "netscape" && c.Format != "storageState" {
			return fmt.Errorf("format must be json, netscape, or storageState")
		}
	case "cookie.import":
		var payload struct {
			Format string `json:"format"`
			Mode   string `json:"mode"`
			FileID string `json:"fileId"`
		}
		if err := DecodeStrict(bytes.NewReader(c.Input), &payload); err != nil {
			return err
		}
		if payload.Format != "json" && payload.Format != "netscape" && payload.Format != "storageState" {
			return fmt.Errorf("format must be json, netscape, or storageState")
		}
		if payload.Mode != "merge" && payload.Mode != "replace" {
			return fmt.Errorf("mode must be merge or replace")
		}
		if payload.FileID == "" || len(payload.FileID) > 120 {
			return fmt.Errorf("fileId is required")
		}
	case "profile.importCsv":
		var payload struct {
			FileID     string `json:"fileId"`
			Duplicates string `json:"duplicates,omitempty"`
		}
		if err := DecodeStrict(bytes.NewReader(c.Input), &payload); err != nil {
			return err
		}
		if payload.FileID == "" || len(payload.FileID) > 120 {
			return fmt.Errorf("fileId is required")
		}
		if payload.Duplicates != "" && payload.Duplicates != "error" && payload.Duplicates != "create" && payload.Duplicates != "reuse" {
			return fmt.Errorf("duplicates must be error, create, or reuse")
		}
	case "proxy.paste":
		var payload struct {
			Lines      []string `json:"lines"`
			Duplicates string   `json:"duplicates,omitempty"`
		}
		if err := DecodeStrict(bytes.NewReader(c.Input), &payload); err != nil {
			return err
		}
		if len(payload.Lines) < 1 || len(payload.Lines) > 1000 {
			return fmt.Errorf("lines must contain 1 to 1000 items")
		}
		if payload.Duplicates != "" && payload.Duplicates != "skip" && payload.Duplicates != "create" {
			return fmt.Errorf("duplicates must be skip or create")
		}
	case "proxy.rotate":
		if len(c.Input) > 0 && !bytes.Equal(bytes.TrimSpace(c.Input), []byte("null")) {
			var payload struct {
				Method string `json:"method,omitempty"`
			}
			if err := DecodeStrict(bytes.NewReader(c.Input), &payload); err != nil {
				return err
			}
			if payload.Method != "" && payload.Method != "GET" && payload.Method != "POST" {
				return fmt.Errorf("rotation method must be GET or POST")
			}
		}
	}
	return nil
}
