package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Task configuration is a bounded collection recipe, not executable user code.
type TaskSummary struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	ProfileID     string `json:"profileId"`
	Revision      int    `json:"revision"`
	Archived      bool   `json:"archived"`
	AcceptedRunID string `json:"acceptedRunId,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

type Task struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Revision      int        `json:"revision"`
	Config        TaskConfig `json:"config"`
	Archived      bool       `json:"archived"`
	AcceptedRunID string     `json:"acceptedRunId,omitempty"`
	CreatedAt     string     `json:"createdAt"`
	UpdatedAt     string     `json:"updatedAt"`
}
type RecipeRef struct {
	Kind    string `json:"kind"`
	Version int    `json:"version"`
}
type TaskConfig struct {
	Capture        *CapturePolicy    `json:"capture,omitempty"`
	Recipe         RecipeRef         `json:"recipe"`
	ProfileID      string            `json:"profileId"`
	Parameters     map[string]string `json:"parameters"`
	Source         SourceSpec        `json:"source"`
	Collection     CollectionSpec    `json:"collection"`
	Limits         RunLimits         `json:"limits"`
	AllowedOrigins []string          `json:"allowedOrigins"`
	InputMode      InputMode         `json:"inputMode"`
	Formats        []string          `json:"formats"`
}
type SourceSpec struct {
	ExpectedPathPrefix string            `json:"expectedPathPrefix,omitempty"`
	URL                string            `json:"url"`
	QueryBindings      map[string]string `json:"queryBindings,omitempty"`
	Ready              *PageCondition    `json:"ready,omitempty"`
	AuthAttention      *PageCondition    `json:"authAttention,omitempty"`
	Bindings           []FieldBinding    `json:"bindings,omitempty"`
	ApplyFilter        *FilterAction     `json:"applyFilter,omitempty"`
}
type PageCondition struct {
	Ref          string   `json:"ref,omitempty"`
	Frames       []string `json:"frames,omitempty"`
	Shadow       string   `json:"shadow,omitempty"`
	Selector     string   `json:"selector"`
	State        string   `json:"state"`
	TextIncludes string   `json:"textIncludes,omitempty"`
	TimeoutMS    int      `json:"timeoutMs,omitempty"`
}
type FilterAction struct {
	Frames   []string       `json:"frames,omitempty"`
	Shadow   string         `json:"shadow,omitempty"`
	Selector string         `json:"selector"`
	Ready    *PageCondition `json:"ready,omitempty"`
}

func (f FilterAction) Locator() TaskLocator {
	return TaskLocator{Frames: f.Frames, Shadow: f.Shadow, Selector: f.Selector}
}

type FieldSource struct {
	Frames    []string `json:"frames,omitempty"`
	Shadow    string   `json:"shadow,omitempty"`
	Selector  string   `json:"selector,omitempty"`
	Read      string   `json:"read"`
	Attribute string   `json:"attribute,omitempty"`
}

func (f FieldSource) Locator() TaskLocator {
	return TaskLocator{Frames: f.Frames, Shadow: f.Shadow, Selector: f.Selector}
}

type FieldSpec struct {
	Name      string      `json:"name"`
	Label     string      `json:"label,omitempty"`
	Type      string      `json:"type"`
	Source    FieldSource `json:"source"`
	Required  bool        `json:"required"`
	Normalize string      `json:"normalize"`
}
type PaginationSpec struct {
	Kind     string         `json:"kind"`
	Frames   []string       `json:"frames,omitempty"`
	Shadow   string         `json:"shadow,omitempty"`
	Selector string         `json:"selector,omitempty"`
	Ready    *PageCondition `json:"ready,omitempty"`
}

func (p PaginationSpec) Locator() TaskLocator {
	return TaskLocator{Frames: p.Frames, Shadow: p.Shadow, Selector: p.Selector}
}

type DetailSpec struct {
	Link   FieldSource    `json:"link"`
	Fields []FieldSpec    `json:"fields"`
	Ready  *PageCondition `json:"ready,omitempty"`
}
type CollectionSpec struct {
	Rows       string   `json:"-"`
	RowsFrames []string `json:"-"`
	RowsShadow string   `json:"-"`
	rowsObject bool
	Identity   []string       `json:"identity"`
	Fields     []FieldSpec    `json:"fields"`
	Next       PaginationSpec `json:"next"`
	Detail     *DetailSpec    `json:"detail,omitempty"`
	Empty      *PageCondition `json:"empty,omitempty"`
}

func (c CollectionSpec) RowLocator() TaskLocator {
	return TaskLocator{Frames: c.RowsFrames, Shadow: c.RowsShadow, Selector: c.Rows}
}

func (c *CollectionSpec) NormalizeForSave() {
	c.rowsObject = true
}

func (c *TaskConfig) NormalizeForSave() {
	c.Collection.NormalizeForSave()
}

type collectionSpecWire struct {
	Rows     any            `json:"rows"`
	Identity []string       `json:"identity"`
	Fields   []FieldSpec    `json:"fields"`
	Next     PaginationSpec `json:"next"`
	Detail   *DetailSpec    `json:"detail,omitempty"`
	Empty    *PageCondition `json:"empty,omitempty"`
}

func (c CollectionSpec) MarshalJSON() ([]byte, error) {
	var rows any = c.Rows
	if c.rowsObject || len(c.RowsFrames) > 0 || c.RowsShadow != "" {
		rows = c.RowLocator()
	}
	return json.Marshal(collectionSpecWire{
		Rows:     rows,
		Identity: c.Identity,
		Fields:   c.Fields,
		Next:     c.Next,
		Detail:   c.Detail,
		Empty:    c.Empty,
	})
}

type collectionSpecInput struct {
	Rows     json.RawMessage `json:"rows"`
	Identity []string        `json:"identity"`
	Fields   []FieldSpec     `json:"fields"`
	Next     PaginationSpec  `json:"next"`
	Detail   *DetailSpec     `json:"detail,omitempty"`
	Empty    *PageCondition  `json:"empty,omitempty"`
}

func (c *CollectionSpec) UnmarshalJSON(data []byte) error {
	var raw collectionSpecInput
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(raw.Rows)
	var rowsSelector, rowsShadow string
	var rowsFrames []string
	var rowsObj bool
	if len(trimmed) > 0 {
		if bytes.Equal(trimmed, []byte("null")) {
			return fmt.Errorf("rows cannot be null")
		}
		switch trimmed[0] {
		case '"':
			if err := json.Unmarshal(trimmed, &rowsSelector); err != nil {
				return err
			}
		case '{':
			var loc TaskLocator
			if err := json.Unmarshal(trimmed, &loc); err != nil {
				return err
			}
			rowsSelector, rowsFrames, rowsShadow = loc.Selector, loc.Frames, loc.Shadow
			rowsObj = true
		default:
			return fmt.Errorf("rows must be a CSS selector string or locator object")
		}
	}
	*c = CollectionSpec{
		Rows:       rowsSelector,
		RowsFrames: rowsFrames,
		RowsShadow: rowsShadow,
		rowsObject: rowsObj,
		Identity:   raw.Identity,
		Fields:     raw.Fields,
		Next:       raw.Next,
		Detail:     raw.Detail,
		Empty:      raw.Empty,
	}
	return nil
}

// ValidateStrictCollectionJSON enforces strict unknown-field checks on incoming
// task/preview commands without breaking reads of legacy persisted Task records.
func ValidateStrictCollectionJSON(data []byte) error {
	var raw collectionSpecInput
	if err := DecodeStrict(bytes.NewReader(data), &raw); err != nil {
		return err
	}
	if err := CheckConfigFields(data, raw); err != nil {
		return err
	}
	trimmed := bytes.TrimSpace(raw.Rows)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var loc TaskLocator
		if err := DecodeStrict(bytes.NewReader(trimmed), &loc); err != nil {
			return err
		}
		return CheckConfigFields(trimmed, loc)
	}
	return nil
}

type ValueRef struct {
	Kind      string  `json:"kind"`
	Name      string  `json:"name,omitempty"`
	Text      *string `json:"text,omitempty"`
	RunID     string  `json:"runId,omitempty"`
	RecordID  string  `json:"recordId,omitempty"`
	Field     string  `json:"field,omitempty"`
	Digest    string  `json:"digest,omitempty"`
	FileID    string  `json:"fileId,omitempty"`
	SizeBytes int64   `json:"sizeBytes,omitempty"`
}
type FieldBinding struct {
	Ref      string   `json:"ref,omitempty"`
	Frames   []string `json:"frames,omitempty"`
	Shadow   string   `json:"shadow,omitempty"`
	Selector string   `json:"selector"`
	Value    ValueRef `json:"value"`
}
type RunLimits struct {
	ActiveSeconds        int   `json:"activeSeconds"`
	StepSeconds          int   `json:"stepSeconds"`
	AttentionSeconds     int   `json:"attentionSeconds"`
	AuthorizationSeconds int   `json:"authorizationSeconds"`
	MaxPages             int   `json:"maxPages"`
	MaxRecords           int   `json:"maxRecords"`
	MaxDetails           int   `json:"maxDetails"`
	MaxBytes             int64 `json:"maxBytes"`
}

func DefaultRunLimits() RunLimits { return RunLimits{600, 30, 1800, 86400, 20, 2000, 100, 25 << 20} }
func MaximumRunLimits() RunLimits {
	return RunLimits{7200, 120, 86400, 604800, 100, 10000, 1000, 100 << 20}
}

type TaskDefaults struct {
	Limits         RunLimits `json:"limits"`
	MaximumLimits  RunLimits `json:"maximumLimits"`
	MaxQueued      int       `json:"maxQueued"`
	MaxFields      int       `json:"maxFields"`
	MaxBindings    int       `json:"maxBindings"`
	MaxConfigBytes int       `json:"maxConfigBytes"`
}

func DefaultTaskSettings() TaskDefaults {
	return TaskDefaults{DefaultRunLimits(), MaximumRunLimits(), 100, 50, 20, 128 << 10}
}

type RunProgress struct {
	Stage         string `json:"stage"`
	Pages         int    `json:"pages"`
	Records       int    `json:"records"`
	Duplicates    int    `json:"duplicates"`
	Conflicts     int    `json:"conflicts"`
	Missing       int    `json:"missing"`
	Details       int    `json:"details"`
	FailedDetails int    `json:"failedDetails"`
	Bytes         int64  `json:"bytes"`
}
type RunClocks struct {
	ActiveMS               int64  `json:"activeMs"`
	HumanWaitMS            int64  `json:"humanWaitMs"`
	AuthorizationExpiresAt string `json:"authorizationExpiresAt"`
	ActiveStartedAt        string `json:"activeStartedAt,omitempty"`
}
type RunAttention struct {
	ID         string `json:"id"`
	Code       string `json:"code"`
	Message    string `json:"message"`
	CreatedAt  string `json:"createdAt"`
	Deadline   string `json:"deadline"`
	ResolvedAt string `json:"resolvedAt,omitempty"`
	ResolvedBy string `json:"resolvedBy,omitempty"`
	Note       string `json:"note,omitempty"`
}
type RunCursor struct {
	CollectionStop  string   `json:"collectionStop,omitempty"`
	URL             string   `json:"url"`
	NextURL         string   `json:"nextUrl,omitempty"`
	PageSequence    int      `json:"pageSequence"`
	RestartRequired bool     `json:"restartRequired"`
	Visited         []string `json:"visited"`
	PageDigests     []string `json:"pageDigests"`
}

// A RunArchive records the disposition of an approved response archive.
// Only the artifact contains response data. Counts describe the archive,
// independently of collected rows or result exports.
type RunArchive struct {
	Status      string         `json:"status"`
	Reason      string         `json:"reason,omitempty"`
	ArtifactID  string         `json:"artifactId,omitempty"`
	OperationID string         `json:"operationId,omitempty"`
	Records     int            `json:"records"`
	Complete    int            `json:"complete"`
	StoredBytes int64          `json:"storedBytes"`
	Truncated   bool           `json:"truncated"`
	Reasons     map[string]int `json:"reasons,omitempty"`
}

type RunResult struct {
	Archive      *RunArchive `json:"archive,omitempty"`
	Completeness string      `json:"completeness"`
	StopReason   string      `json:"stopReason"`
	Revision     int         `json:"revision"`
	ArtifactIDs  []string    `json:"artifactIds"`
	AcceptedAt   string      `json:"acceptedAt,omitempty"`
	Issues       []string    `json:"issues"`
}
type RunIdentity struct {
	PageLoadingDigest string     `json:"pageLoadingDigest,omitempty"`
	EngineFamily      string     `json:"engineFamily,omitempty"`
	Qualification     string     `json:"qualification,omitempty"`
	KeychainMode      string     `json:"keychainMode,omitempty"`
	ProfileID         string     `json:"profileId"`
	ProxyID           string     `json:"proxyId,omitempty"`
	ProxyRevision     int        `json:"proxyRevision,omitempty"`
	Engine            EngineKind `json:"engine"`
	EngineVersion     string     `json:"engineVersion"`
	Location          string     `json:"location"`
	Locale            string     `json:"locale"`
	Timezone          string     `json:"timezone"`
	IdentityPinned    bool       `json:"identityPinned,omitempty"`
	Viewport          Viewport   `json:"viewport"`
	Seed              int        `json:"seed"`
}
type RunStatus string

const (
	RunQueued       RunStatus = "queued"
	RunRunning      RunStatus = "running"
	RunPausing      RunStatus = "pausing"
	RunCancelling   RunStatus = "cancelling"
	RunPaused       RunStatus = "paused"
	RunWaitingHuman RunStatus = "waiting-human"
	RunCompleted    RunStatus = "completed"
	RunCancelled    RunStatus = "cancelled"
	RunFailed       RunStatus = "failed"
	RunUncertain    RunStatus = "uncertain"
)

var TerminalRunStatuses = []RunStatus{RunCompleted, RunCancelled, RunFailed, RunUncertain}

func (s RunStatus) Terminal() bool  { return slices.Contains(TerminalRunStatuses, s) }
func (s RunStatus) Suspended() bool { return s == RunPaused || s == RunWaitingHuman }
func (s RunStatus) Stopping() bool  { return s == RunPausing || s == RunCancelling }

type Run struct {
	ProfileDigest  string        `json:"profileDigest,omitempty"`
	DigestVersion  int           `json:"digestVersion,omitempty"`
	SuspendedAt    string        `json:"suspendedAt,omitempty"`
	CredentialID   string        `json:"credentialId,omitempty"`
	ID             string        `json:"id"`
	TaskID         string        `json:"taskId"`
	TaskRevision   int           `json:"taskRevision"`
	Name           string        `json:"name"`
	Config         TaskConfig    `json:"config"`
	ConfigDigest   string        `json:"configDigest"`
	PrincipalID    string        `json:"principalId"`
	Status         RunStatus     `json:"status"`
	Epoch          int           `json:"epoch"`
	SessionID      string        `json:"sessionId,omitempty"`
	SessionHistory []string      `json:"sessionHistory"`
	Identity       RunIdentity   `json:"identity"`
	CreatedAt      string        `json:"createdAt"`
	StartedAt      string        `json:"startedAt,omitempty"`
	FinishedAt     string        `json:"finishedAt,omitempty"`
	Progress       RunProgress   `json:"progress"`
	Clocks         RunClocks     `json:"clocks"`
	Attention      *RunAttention `json:"attention,omitempty"`
	Cursor         *RunCursor    `json:"cursor,omitempty"`
	Result         RunResult     `json:"result"`
	ArchivedSource bool          `json:"archivedSource,omitempty"`
	RepeatOfRunID  string        `json:"repeatOfRunId,omitempty"`
	CleanupPending bool          `json:"cleanupPending"`
	LastError      string        `json:"lastError,omitempty"`
}
type RunSummary struct {
	ID        string        `json:"id"`
	TaskID    string        `json:"taskId"`
	Name      string        `json:"name"`
	Status    RunStatus     `json:"status"`
	Epoch     int           `json:"epoch"`
	SessionID string        `json:"sessionId,omitempty"`
	Progress  RunProgress   `json:"progress"`
	Result    RunResult     `json:"result"`
	CreatedAt string        `json:"createdAt"`
	Attention *RunAttention `json:"attention,omitempty"`
}
type CapturedField struct {
	SourceURL     string      `json:"sourceUrl,omitempty"`
	CapturedAt    string      `json:"capturedAt,omitempty"`
	Value         *string     `json:"value"`
	MissingReason string      `json:"missingReason,omitempty"`
	Truncated     bool        `json:"truncated"`
	Source        FieldSource `json:"source"`
}
type CapturedRecord struct {
	ID            string                   `json:"id"`
	SourceKey     string                   `json:"sourceKey"`
	KeyStatus     string                   `json:"keyStatus"`
	Fields        map[string]CapturedField `json:"fields"`
	SourceURL     string                   `json:"sourceUrl"`
	CapturedAt    string                   `json:"capturedAt"`
	PageID        string                   `json:"pageId"`
	Revision      int                      `json:"revision"`
	PageSequence  int                      `json:"pageSequence"`
	ContentDigest string                   `json:"contentDigest"`
	DetailURL     string                   `json:"detailUrl,omitempty"`
	Conflict      bool                     `json:"conflict"`
}
type PageCaptureInput struct {
	Collection     CollectionSpec `json:"collection"`
	Ready          *PageCondition `json:"ready,omitempty"`
	AuthAttention  *PageCondition `json:"authAttention,omitempty"`
	AllowedOrigins []string       `json:"allowedOrigins"`
	Limit          int            `json:"limit"`
	Detail         bool           `json:"detail"`
}
type PageCapture struct {
	URL           string           `json:"url"`
	PageID        string           `json:"pageId"`
	Revision      int              `json:"revision"`
	CapturedAt    string           `json:"capturedAt"`
	Records       []CapturedRecord `json:"records"`
	NextURL       string           `json:"nextUrl,omitempty"`
	NextAvailable bool             `json:"nextAvailable"`
	EmptyVerified bool             `json:"emptyVerified"`
	SchemaMatched bool             `json:"schemaMatched"`
	Truncated     bool             `json:"truncated"`
	Issues        []string         `json:"issues"`
}
type BindingTarget struct {
	Ref      string   `json:"ref,omitempty"`
	Frames   []string `json:"frames,omitempty"`
	Shadow   string   `json:"shadow,omitempty"`
	Selector string   `json:"selector"`
	PageID   string   `json:"pageId,omitempty"`
	Revision *int     `json:"revision,omitempty"`
}
type BindingFile struct {
	Digest string `json:"digest,omitempty"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
}
type BindingValue struct {
	Value    string        `json:"value"`
	Files    []BindingFile `json:"files,omitempty"`
	PageID   string        `json:"pageId"`
	Revision int           `json:"revision"`
	Kind     string        `json:"kind"`
}

type RunEvent struct {
	Sequence    int64  `json:"sequence"`
	RunID       string `json:"runId"`
	At          string `json:"at"`
	Kind        string `json:"kind"`
	Message     string `json:"message"`
	OperationID string `json:"operationId,omitempty"`
}
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor,omitempty"`
	Total      int    `json:"total"`
}
type TaskPage = Page[TaskSummary]
type RunPage = Page[RunSummary]
type RecordPage struct {
	Items      []CapturedRecord `json:"items"`
	NextCursor string           `json:"nextCursor,omitempty"`
	Total      int              `json:"total"`
	Snapshot   int64            `json:"snapshot"`
}
type EventPage = Page[RunEvent]
type RunChange struct {
	Key    string          `json:"key"`
	Kind   string          `json:"kind"`
	Before *CapturedRecord `json:"before,omitempty"`
	After  *CapturedRecord `json:"after,omitempty"`
}
type RunComparison struct {
	RunID         string         `json:"runId"`
	BaselineRunID string         `json:"baselineRunId"`
	Compatible    bool           `json:"compatible"`
	Reason        string         `json:"reason,omitempty"`
	Counts        map[string]int `json:"counts"`
	Changes       []RunChange    `json:"changes"`
	NextCursor    string         `json:"nextCursor,omitempty"`
}
type BindingReceipt struct {
	OperationID string `json:"operationId"`
	Verified    bool   `json:"verified"`
	Coverage    string `json:"coverage"`
}
type WorkspaceDiagnostics struct {
	Version     string       `json:"version"`
	Profiles    int          `json:"profiles"`
	Sessions    int          `json:"sessions"`
	Tasks       int          `json:"tasks"`
	Runs        int          `json:"runs"`
	ActiveRuns  int          `json:"activeRuns"`
	EngineKinds []EngineKind `json:"engineKinds"`
}

type ProfileEnginePolicy struct {
	Family       string `json:"family"`
	Keychain     string `json:"keychain"`
	Acknowledged bool   `json:"acknowledged"`
}

func (v *ValueRef) UnmarshalJSON(data []byte) error {
	type plain ValueRef
	var value plain
	if e := DecodeStrict(bytes.NewReader(data), &value); e != nil {
		return e
	}
	allowed := map[string]string{"parameter": "kind name", "text": "kind text", "record": "kind runId recordId field digest", "file": "kind fileId digest sizeBytes"}
	names, ok := allowed[value.Kind]
	if !ok {
		return fmt.Errorf("unsupported binding kind")
	}
	fields, err := objectFields(data)
	if err != nil {
		return err
	}
	for name, raw := range fields {
		if !strings.Contains(" "+names+" ", " "+name+" ") || string(raw) == "null" {
			return fmt.Errorf("invalid field %q for binding kind", name)
		}
	}
	for _, name := range strings.Fields(names) {
		if _, ok := fields[name]; !ok {
			return fmt.Errorf("binding field %q is required", name)
		}
	}
	*v = ValueRef(value)
	return nil
}

func (v ValueRef) MarshalJSON() ([]byte, error) {
	switch v.Kind {
	case "parameter":
		return json.Marshal(map[string]any{"kind": v.Kind, "name": v.Name})
	case "text":
		return json.Marshal(map[string]any{"kind": v.Kind, "text": v.Text})
	case "record":
		return json.Marshal(map[string]any{"kind": v.Kind, "runId": v.RunID, "recordId": v.RecordID, "field": v.Field, "digest": v.Digest})
	case "file":
		return json.Marshal(map[string]any{"kind": v.Kind, "fileId": v.FileID, "digest": v.Digest, "sizeBytes": v.SizeBytes})
	}
	type plain ValueRef
	return json.Marshal(plain(v))
}
