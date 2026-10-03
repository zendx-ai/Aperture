package domain

import (
	"context"
	"encoding/json"
)

type EngineKind string
type InteractionMode string

type ProxyConfig struct {
	Server   string `json:"server"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}
type PublicProxy struct {
	Server      string `json:"server"`
	Username    string `json:"username,omitempty"`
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
	Mode                  string          `json:"mode"`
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
	Mode                  *string          `json:"mode,omitempty"`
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
	ID              string         `json:"id"`
	ProfileID       string         `json:"profileId"`
	Engine          EngineKind     `json:"engine"`
	EngineVersion   string         `json:"engineVersion"`
	Status          string         `json:"status"`
	Control         string         `json:"control"`
	Owner           *string        `json:"owner"`
	Generation      int            `json:"generation"`
	ActivePageID    *string        `json:"activePageId"`
	Pages           []PageInfo     `json:"pages"`
	StartedAt       string         `json:"startedAt"`
	StoppedAt       *string        `json:"stoppedAt"`
	CleanupPending  bool           `json:"cleanupPending,omitempty"`
	AttentionReason *string        `json:"attentionReason"`
	Metrics         SessionMetrics `json:"metrics"`
	Recording       bool           `json:"recording"`
}
type Lease struct {
	SessionID  string `json:"sessionId"`
	Owner      string `json:"owner"`
	Generation int    `json:"generation"`
	Token      string `json:"token"`
}
type Principal struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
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
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Kind      string  `json:"kind"`
	ProfileID *string `json:"profileId"`
	MIMEType  string  `json:"mimeType"`
	Bytes     int64   `json:"bytes"`
	CreatedAt string  `json:"createdAt"`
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
	ID           EngineKind `json:"id"`
	Name         string     `json:"name"`
	Available    bool       `json:"available"`
	Version      *string    `json:"version"`
	Description  string     `json:"description"`
	Reason       string     `json:"reason,omitempty"`
	Capabilities []string   `json:"capabilities"`
}
type WorkspaceSettings struct {
	MaxSessions        int             `json:"maxSessions"`
	DefaultEngine      EngineKind      `json:"defaultEngine"`
	DefaultInteraction InteractionMode `json:"defaultInteraction"`
	IdleTimeoutMinutes int             `json:"idleTimeoutMinutes"`
}
type WorkspaceState struct {
	Profiles    []Profile         `json:"profiles"`
	Sessions    []Session         `json:"sessions"`
	Collections []Collection      `json:"collections"`
	Proposals   []Proposal        `json:"proposals"`
	Operations  []Operation       `json:"operations"`
	Artifacts   []Artifact        `json:"artifacts"`
	Checkpoints []Checkpoint      `json:"checkpoints"`
	Engines     []EngineStatus    `json:"engines"`
	Settings    WorkspaceSettings `json:"settings"`
	Version     string            `json:"version"`
}
type CommandData struct {
	Profile     *Profile     `json:"profile,omitempty"`
	Session     *Session     `json:"session,omitempty"`
	Lease       *Lease       `json:"lease,omitempty"`
	Observation *Observation `json:"observation,omitempty"`
	Collection  *Collection  `json:"collection,omitempty"`
	Proposal    *Proposal    `json:"proposal,omitempty"`
	Artifact    *Artifact    `json:"artifact,omitempty"`
	Checkpoint  *Checkpoint  `json:"checkpoint,omitempty"`
}
type CommandResult struct {
	Data  CommandData    `json:"data"`
	State WorkspaceState `json:"state"`
}
type Command struct {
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
}
type RuntimeLaunch struct {
	SessionID   string       `json:"sessionId"`
	Profile     Profile      `json:"profile"`
	Proxy       *ProxyConfig `json:"proxy"`
	DataDir     string       `json:"dataDir"`
	Headless    bool         `json:"headless"`
	ArtifactDir string       `json:"artifactDir"`
	UploadDir   string       `json:"uploadDir"`
}
type RuntimeSessionInfo struct {
	Version      string         `json:"version"`
	Pages        []PageInfo     `json:"pages"`
	ActivePageID *string        `json:"activePageId"`
	Metrics      SessionMetrics `json:"metrics"`
	Recording    bool           `json:"recording"`
}
type RuntimeArtifact struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	MIMEType string `json:"mimeType"`
	Bytes    int64  `json:"bytes"`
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
	Act(context.Context, string, BrowserAction) error
	Extract(context.Context, string, ExtractInput) ([]ResearchRecord, error)
	Verify(context.Context, string, Verification) (VerificationResult, error)
	Screenshot(context.Context, string) ([]byte, error)
	Record(context.Context, string, bool) (*RuntimeArtifact, error)
	Close() error
}
