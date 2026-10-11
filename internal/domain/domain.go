package domain

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode"
	"unicode/utf8"
)

type EngineKind string
type InteractionMode string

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
	if e == "fingerprint" {
		return []DisplayMode{DisplayWindow}
	}
	return []DisplayMode{DisplayWindow, DisplayBackground, DisplayHeadless}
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
type StoredProfileEngine struct {
	Schema       int    `json:"schema"`
	Executable   string `json:"executable"`
	Family       string `json:"family"`
	KeychainMode string `json:"keychainMode"`
	LastVersion  string `json:"lastVersion,omitempty"`
}

func ValidateProfileEngine(engine EngineKind, p StoredProfileEngine) error {
	valid := p.Schema == 1
	switch engine {
	case "chromium":
		valid = valid && p.Executable != "" && (p.Family == "regular" || p.Family == "testing" || p.Family == "custom") && (p.KeychainMode == "system" || p.KeychainMode == "legacy-mock")
	case "native-fingerprint":
		valid = valid && p.Family == "native-fingerprint" && p.KeychainMode == "system"
	case "fingerprint":
		valid = valid && p.Family == "fingerprint-worker" && p.KeychainMode == "container"
	default:
		valid = false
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
	ID                    string          `json:"id"`
	Name                  string          `json:"name"`
	Notes                 string          `json:"notes"`
	Tags                  []string        `json:"tags"`
	Color                 string          `json:"color"`
	Engine                EngineKind      `json:"engine"`
	Disposable            bool            `json:"disposable,omitempty"`
	Locale                string          `json:"locale"`
	Timezone              string          `json:"timezone"`
	Viewport              Viewport        `json:"viewport"`
	Seed                  int             `json:"seed"`
	Interaction           InteractionMode `json:"interaction"`
	Proxy                 *PublicProxy    `json:"proxy"`
	StartURL              string          `json:"startUrl"`
	AllowUnattendedWrites bool            `json:"allowUnattendedWrites"`
	CreatedAt             string          `json:"createdAt"`
	UpdatedAt             string          `json:"updatedAt"`
	LastUsedAt            *string         `json:"lastUsedAt"`
}
type ProfileInput struct {
	Name                  *string          `json:"name,omitempty"`
	Notes                 *string          `json:"notes,omitempty"`
	Tags                  []string         `json:"tags,omitempty"`
	Color                 *string          `json:"color,omitempty"`
	Engine                *EngineKind      `json:"engine,omitempty"`
	Locale                *string          `json:"locale,omitempty"`
	Timezone              *string          `json:"timezone,omitempty"`
	Viewport              *Viewport        `json:"viewport,omitempty"`
	Seed                  *int             `json:"seed,omitempty"`
	Interaction           *InteractionMode `json:"interaction,omitempty"`
	Proxy                 *ProxyConfig     `json:"proxy,omitempty"`
	StartURL              *string          `json:"startUrl,omitempty"`
	AllowUnattendedWrites *bool            `json:"allowUnattendedWrites,omitempty"`
}
type PageInfo struct {
	ID    string `json:"id"`
	URL   string `json:"url"`
	Title string `json:"title"`
}
type SessionMetrics struct {
	MemoryMB       *float64 `json:"memoryMb"`
	MemorySource   string   `json:"memorySource"`
	ResponseBytes  int64    `json:"responseBytes"`
	Requests       int64    `json:"requests"`
	FailedRequests int64    `json:"failedRequests"`
	Actions        int64    `json:"actions"`
}
type Session struct {
	Display         DisplayMode      `json:"display"`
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
type ElementReference struct {
	Ref   string `json:"ref"`
	Role  string `json:"role"`
	Name  string `json:"name"`
	Tag   string `json:"tag"`
	Type  string `json:"type,omitempty"`
	Value string `json:"value,omitempty"`
}
type Observation struct {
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
	ID                string             `json:"id"`
	Name              string             `json:"name"`
	ProfileID         string             `json:"profileId"`
	Query             string             `json:"query"`
	Records           []CollectionRecord `json:"records"`
	Completeness      string             `json:"completeness"`
	TerminationReason string             `json:"terminationReason"`
	ExpectedCount     *int               `json:"expectedCount"`
	CreatedAt         string             `json:"createdAt"`
	UpdatedAt         string             `json:"updatedAt"`
}
type CollectionSummary struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	ProfileID         string `json:"profileId"`
	Query             string `json:"query"`
	RecordCount       int    `json:"recordCount"`
	Completeness      string `json:"completeness"`
	TerminationReason string `json:"terminationReason"`
	ExpectedCount     *int   `json:"expectedCount"`
	CreatedAt         string `json:"createdAt"`
	UpdatedAt         string `json:"updatedAt"`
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
	Type     string   `json:"type"`
	URL      string   `json:"url,omitempty"`
	Ref      string   `json:"ref,omitempty"`
	Selector string   `json:"selector,omitempty"`
	Revision *int     `json:"revision,omitempty"`
	Text     string   `json:"text,omitempty"`
	Key      string   `json:"key,omitempty"`
	X        *float64 `json:"x,omitempty"`
	Y        *float64 `json:"y,omitempty"`
	PageID   string   `json:"pageId,omitempty"`
	Button   string   `json:"button,omitempty"`
	FileID   string   `json:"fileId,omitempty"`
}
type Verification struct {
	Selector    string `json:"selector,omitempty"`
	Text        string `json:"text,omitempty"`
	URLIncludes string `json:"urlIncludes,omitempty"`
	TimeoutMS   *int   `json:"timeoutMs,omitempty"`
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
	ID          string  `json:"id"`
	SessionID   *string `json:"sessionId"`
	ProfileID   *string `json:"profileId"`
	Actor       string  `json:"actor"`
	Type        string  `json:"type"`
	Summary     string  `json:"summary"`
	Status      string  `json:"status"`
	Detail      *string `json:"detail"`
	CreatedAt   string  `json:"createdAt"`
	CompletedAt *string `json:"completedAt"`
}
type Artifact struct {
	SkippedFrames int     `json:"skippedFrames,omitempty"`
	SHA256        string  `json:"sha256,omitempty"`
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Kind          string  `json:"kind"`
	ProfileID     *string `json:"profileId"`
	MIMEType      string  `json:"mimeType"`
	Bytes         int64   `json:"bytes"`
	CreatedAt     string  `json:"createdAt"`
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
	DisplayModes  []DisplayMode `json:"displayModes"`
	EngineFamily  string        `json:"engineFamily,omitempty"`
	Qualification string        `json:"qualification,omitempty"`
	KeychainMode  string        `json:"keychainMode,omitempty"`
	ID            EngineKind    `json:"id"`
	Name          string        `json:"name"`
	Available     bool          `json:"available"`
	Version       *string       `json:"version"`
	Description   string        `json:"description"`
	Reason        string        `json:"reason,omitempty"`
	Capabilities  []string      `json:"capabilities"`
}
type WorkspaceSettings struct {
	MaxSessions        int             `json:"maxSessions"`
	DefaultEngine      EngineKind      `json:"defaultEngine"`
	DefaultInteraction InteractionMode `json:"defaultInteraction"`
	IdleTimeoutMinutes int             `json:"idleTimeoutMinutes"`
	InputRules         []InputRule     `json:"inputRules"`
}
type WorkspaceState struct {
	OperationCount     int                           `json:"operationCount"`
	OperationsOmitted  int                           `json:"operationsOmitted"`
	TaskCount          int                           `json:"taskCount"`
	RunCount           int                           `json:"runCount"`
	TasksOmitted       int                           `json:"tasksOmitted"`
	RunsOmitted        int                           `json:"runsOmitted"`
	UnresolvedRunCount int                           `json:"unresolvedRunCount"`
	ProfileEngines     map[string]EngineAvailability `json:"profileEngines,omitempty"`
	Tasks              []TaskSummary                 `json:"tasks"`
	Runs               []RunSummary                  `json:"runs"`
	Profiles           []Profile                     `json:"profiles"`
	Sessions           []Session                     `json:"sessions"`
	Collections        []CollectionSummary           `json:"collections"`
	Proposals          []Proposal                    `json:"proposals"`
	Operations         []Operation                   `json:"operations"`
	Artifacts          []Artifact                    `json:"artifacts"`
	Checkpoints        []Checkpoint                  `json:"checkpoints"`
	Engines            []EngineStatus                `json:"engines"`
	Settings           WorkspaceSettings             `json:"settings"`
	Version            string                        `json:"version"`
}
type CommandData struct {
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
	Session           *Session              `json:"session,omitempty"`
	Lease             *Lease                `json:"lease,omitempty"`
	Observation       *Observation          `json:"observation,omitempty"`
	Collection        *CollectionSummary    `json:"collection,omitempty"`
	Proposal          *Proposal             `json:"proposal,omitempty"`
	Artifact          *Artifact             `json:"artifact,omitempty"`
	Checkpoint        *Checkpoint           `json:"checkpoint,omitempty"`
}
type CommandResult struct {
	Data  CommandData    `json:"data"`
	State WorkspaceState `json:"state"`
}
type Command struct {
	Display      DisplayMode     `json:"display,omitempty"`
	TaskID       string          `json:"taskId,omitempty"`
	RunID        string          `json:"runId,omitempty"`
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
	NameProvided bool            `json:"-"`
	InputMode    InputMode       `json:"inputMode,omitempty"`
}
type RuntimeLaunch struct {
	Display        DisplayMode  `json:"display"`
	AllowedOrigins []string     `json:"allowedOrigins,omitempty"`
	SessionID      string       `json:"sessionId"`
	Profile        Profile      `json:"profile"`
	Proxy          *ProxyConfig `json:"proxy"`
	DataDir        string       `json:"dataDir"`
	ArtifactDir    string       `json:"artifactDir"`
	UploadDir      string       `json:"uploadDir"`
}
type RuntimeSessionInfo struct {
	Identity      IdentityCoverage `json:"identity"`
	Geometry      *SessionGeometry `json:"geometry,omitempty"`
	EngineFamily  string           `json:"engineFamily,omitempty"`
	Qualification string           `json:"qualification,omitempty"`
	KeychainMode  string           `json:"keychainMode,omitempty"`
	Version       string           `json:"version"`
	Pages         []PageInfo       `json:"pages"`
	ActivePageID  *string          `json:"activePageId"`
	Metrics       SessionMetrics   `json:"metrics"`
	Recording     bool             `json:"recording"`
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
	Observe(context.Context, string, string) (Observation, error)
	DraftDigest(context.Context, string) (string, error)
	Act(context.Context, string, BrowserAction, ...InputPolicy) error
	Extract(context.Context, string, ExtractInput) ([]ResearchRecord, error)
	Verify(context.Context, string, Verification) (VerificationResult, error)
	Screenshot(context.Context, string) ([]byte, error)
	Record(context.Context, string, bool) (*RuntimeArtifact, error)
	CapturePage(context.Context, string, PageCaptureInput) (PageCapture, error)
	ReadBindingTarget(context.Context, string, BindingTarget) (BindingValue, error)
	SetRunScope(context.Context, string, []string) error
	// ProfileEngines receives native Canvas profile IDs mapped to their private directories.
	ProfileEngines(context.Context, map[string]string) (map[string]EngineAvailability, error)
	ConfigureProfileEngine(context.Context, string, ProfileEnginePolicy) error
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
