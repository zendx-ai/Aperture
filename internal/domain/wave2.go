package domain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

type humanInputKey struct{}

func HumanInputContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, humanInputKey{}, true)
}
func IsHumanInput(ctx context.Context) bool {
	human, _ := ctx.Value(humanInputKey{}).(bool)
	return human
}

// ClickCheck is an in-process precondition. It cannot be supplied over
// the command wire or serialized with a task, operation or proposal.
type ClickCheck func(context.Context, string) error
type clickCheckKey struct{}

func WithClickCheck(ctx context.Context, check ClickCheck) context.Context {
	return context.WithValue(ctx, clickCheckKey{}, check)
}
func ClickCheckFromContext(ctx context.Context) ClickCheck {
	check, _ := ctx.Value(clickCheckKey{}).(ClickCheck)
	return check
}

const (
	ObservationMaxFrames        = 20
	ObservationMaxFrameDepth    = 5
	ObservationMaxCandidates    = 5000
	ObservationMaxText          = 20000
	ReferencesPerPage           = 600
	ReferencesPerSession        = 2000
	ObservationBaselinesPerPage = 8
	ObservationCacheBytes       = 4 << 20
	DiagnosticsEntriesPerPage   = 500
	DiagnosticsBytesPerPage     = 1 << 20
	DiagnosticsBytesPerSession  = 4 << 20
	DownloadsPerSession         = 3
	DownloadsPerWorkspace       = 10
	DownloadMaxBytes            = 200 << 20
	DownloadInflightMaxBytes    = 1 << 30
)

type Locator struct {
	Ref      string   `json:"ref,omitempty"`
	Selector string   `json:"selector,omitempty"`
	Frames   []string `json:"frames,omitempty"`
	Shadow   string   `json:"shadow,omitempty"`
}

func (l Locator) Validate() error {
	if (l.Ref == "") == (l.Selector == "") {
		return fmt.Errorf("provide exactly one ref or selector")
	}
	if len(l.Ref) > 500 || len(l.Selector) > 4000 {
		return fmt.Errorf("ref or selector exceeds its limit")
	}
	if l.Ref != "" && (l.Frames != nil || l.Shadow != "") {
		return fmt.Errorf("frames and shadow require selector")
	}
	if len(l.Frames) > ObservationMaxFrameDepth {
		return fmt.Errorf("frames exceeds depth 5")
	}
	for i, frame := range l.Frames {
		if frame == "" || len(frame) > 4000 {
			return fmt.Errorf("frames[%d] requires a CSS selector of at most 4000 characters", i)
		}
	}
	if l.Shadow != "" && l.Shadow != "open" {
		return fmt.Errorf("shadow must be open")
	}
	return nil
}
func (l *Locator) UnmarshalJSON(data []byte) error {
	type wire Locator
	var v wire
	if err := DecodeStrict(bytes.NewReader(data), &v); err != nil {
		return err
	}
	if err := CheckConfigFields(data, v); err != nil {
		return err
	}
	if err := Locator(v).Validate(); err != nil {
		return err
	}
	*l = Locator(v)
	return nil
}

type ObservationScope struct {
	Ref      string `json:"ref,omitempty"`
	Selector string `json:"selector,omitempty"`
}

func (s *ObservationScope) UnmarshalJSON(data []byte) error {
	type wire ObservationScope
	var v wire
	if err := DecodeStrict(bytes.NewReader(data), &v); err != nil {
		return err
	}
	if err := CheckConfigFields(data, v); err != nil {
		return err
	}
	if err := (Locator{Ref: v.Ref, Selector: v.Selector}).Validate(); err != nil {
		return fmt.Errorf("scope: %w", err)
	}
	*s = ObservationScope(v)
	return nil
}

type ObserveOptions struct {
	// Registration must succeed before the runtime advances the diff baseline.
	RegisterArtifact func(*Artifact) error `json:"-"`
	Find             string                `json:"find,omitempty"`
	Scope            *ObservationScope     `json:"scope,omitempty"`
	InteractiveOnly  *bool                 `json:"interactiveOnly,omitempty"`
	MaxElements      *int                  `json:"maxElements,omitempty"`
	Diff             *bool                 `json:"diff,omitempty"`
	ToFile           *bool                 `json:"toFile,omitempty"`
}
type WaitCondition struct {
	URLIncludes string   `json:"urlIncludes,omitempty"`
	Text        string   `json:"text,omitempty"`
	Ref         string   `json:"ref,omitempty"`
	Selector    string   `json:"selector,omitempty"`
	Frames      []string `json:"frames,omitempty"`
	Shadow      string   `json:"shadow,omitempty"`
	State       string   `json:"state,omitempty"`
}

func (c WaitCondition) Validate() error {
	count := 0
	for _, v := range []string{c.URLIncludes, c.Text, c.Ref, c.Selector} {
		if v != "" {
			count++
		}
	}
	if count != 1 {
		return invalidField("action.condition", "Provide exactly one urlIncludes, text, ref, or selector.")
	}
	if c.URLIncludes != "" {
		if c.State != "" || c.Frames != nil || c.Shadow != "" {
			return invalidField("action.condition.urlIncludes", "urlIncludes accepts no state, frames, or shadow.")
		}
		return nil
	}
	if c.Text != "" {
		if c.State != "visible" && c.State != "hidden" {
			return invalidField("action.condition.state", "Choose visible or hidden for text.")
		}
		if c.Frames != nil || c.Shadow != "" {
			return fmt.Errorf("condition.text accepts no frames or shadow")
		}
		return nil
	}
	if err := (Locator{Ref: c.Ref, Selector: c.Selector, Frames: c.Frames, Shadow: c.Shadow}).Validate(); err != nil {
		return fmt.Errorf("condition: %w", err)
	}
	switch c.State {
	case "visible", "hidden", "attached", "detached", "enabled":
		return nil
	}
	return invalidField("action.condition.state", "Choose visible, hidden, attached, detached, or enabled.")
}
func (c *WaitCondition) UnmarshalJSON(data []byte) error {
	type wire WaitCondition
	var v wire
	if err := DecodeStrict(bytes.NewReader(data), &v); err != nil {
		return err
	}
	if err := CheckConfigFields(data, v); err != nil {
		return err
	}
	if err := WaitCondition(v).Validate(); err != nil {
		return err
	}
	*c = WaitCondition(v)
	return nil
}

type DialogPolicy string

const (
	DialogAuto      DialogPolicy = "auto"
	DialogAttention DialogPolicy = "attention"
)

type EvaluationWorld string

type RuntimeEnabledReason string

const (
	RuntimeConsoleCapture RuntimeEnabledReason = "console_capture"
	RuntimePageEvaluation RuntimeEnabledReason = "page_evaluation"
)

const (
	WorldIsolated EvaluationWorld = "isolated"
	WorldPage     EvaluationWorld = "page"
)

type EvaluateInput struct {
	Frame          []string        `json:"frame,omitempty"`
	BeforeDispatch func() error    `json:"-"`
	PageID         string          `json:"pageId,omitempty"`
	Expression     string          `json:"expression"`
	World          EvaluationWorld `json:"world"`
	TimeoutMS      int             `json:"timeoutMs"`
}
type EvaluationResult struct {
	ScopeVerification string          `json:"scopeVerification,omitempty"`
	Type              string          `json:"type"`
	Value             json.RawMessage `json:"value,omitempty"`
	Preview           string          `json:"preview,omitempty"`
	Truncated         bool            `json:"truncated"`
	Bytes             int             `json:"bytes"`
}
type DiagnosticEntry struct {
	// AccountedBytes is the exact charge of this retained row. The private
	// file evidence can change without changing its public JSON or budget.
	AccountedBytes int          `json:"-"`
	File           FileEvidence `json:"-"`
	ID             int64        `json:"id"`
	RequestID      string       `json:"requestId,omitempty"`
	PageID         string       `json:"pageId"`
	Frame          string       `json:"frame,omitempty"`
	DocKey         string       `json:"docKey,omitempty"`
	At             string       `json:"at,omitempty"`
	Level          string       `json:"level,omitempty"`
	Text           string       `json:"text,omitempty"`
	URL            string       `json:"url,omitempty"`
	Line           int          `json:"line,omitempty"`
	Method         string       `json:"method,omitempty"`
	Type           string       `json:"type,omitempty"`
	Status         int          `json:"status,omitempty"`
	Failed         bool         `json:"failed,omitempty"`
	ErrorText      string       `json:"errorText,omitempty"`
	Bytes          int64        `json:"bytes,omitempty"`
	StartedAt      string       `json:"startedAt,omitempty"`
	FinishedAt     string       `json:"finishedAt,omitempty"`

	// ExcludedDocument marks a top-level request outside the session's scope.
	ExcludedDocument bool `json:"-"`
}
type DiagnosticQuery struct {
	PageID string `json:"pageId,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}
type DiagnosticPage struct {
	Enabled       bool              `json:"enabled"`
	Redaction     string            `json:"redaction,omitempty"`
	Items         []DiagnosticEntry `json:"items"`
	NextCursor    string            `json:"nextCursor"`
	DroppedBefore int64             `json:"droppedBefore"`
}
type Download struct {
	UpdatedAt     string `json:"updatedAt,omitempty"`
	ID            string `json:"id"`
	PageID        string `json:"pageId"`
	SuggestedName string `json:"suggestedName"`
	Status        string `json:"status"`
	Bytes         int64  `json:"bytes"`
	SHA256        string `json:"sha256,omitempty"`
	ArtifactID    string `json:"artifactId,omitempty"`
	Reason        string `json:"reason,omitempty"`
}
type Dialog struct {
	ID            string `json:"dialogId"`
	PageID        string `json:"pageId"`
	DocumentID    string `json:"docKey"`
	Type          string `json:"type"`
	Message       string `json:"message"`
	DefaultPrompt string `json:"defaultPrompt,omitempty"`
}
type DialogEvent struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Origin  string `json:"origin"`
	Action  string `json:"action"`
	At      string `json:"at"`
}
type ScreenshotImage struct {
	Data     []byte `json:"data"`
	MIMEType string `json:"mimeType"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
}
type DialogResponse struct {
	DialogID   string  `json:"dialogId"`
	Accept     bool    `json:"accept"`
	PromptText *string `json:"promptText,omitempty"`
}
type ReconciliationOutcome string

const (
	OutcomeApplied    ReconciliationOutcome = "applied"
	OutcomeNotApplied ReconciliationOutcome = "not_applied"
	OutcomePartial    ReconciliationOutcome = "partial"
	OutcomeUnresolved ReconciliationOutcome = "unresolved"
)

type Reconciliation struct {
	Records  []Reconciliation      `json:"records,omitempty"`
	TargetID string                `json:"targetId"`
	ItemID   string                `json:"itemId"`
	ID       string                `json:"id"`
	Kind     string                `json:"kind"`
	Outcome  ReconciliationOutcome `json:"outcome"`
	Reason   string                `json:"reason"`
	Revision int                   `json:"revision"`
	Actor    string                `json:"actor"`
	At       string                `json:"at"`
}
type ResumeNote struct {
	ID         string `json:"id"`
	Note       string `json:"note"`
	Generation int    `json:"generation"`
	At         string `json:"at"`
	ExpiresAt  string `json:"expiresAt"`
}
type EvaluationMember struct {
	ID               string `json:"id"`
	ExpectedRevision int    `json:"expectedRevision"`
}
type AttentionItem struct {
	Count       int                `json:"count,omitempty"`
	Members     []EvaluationMember `json:"members,omitempty"`
	RunEpoch    int                `json:"runEpoch,omitempty"`
	AttentionID string             `json:"attentionId,omitempty"`
	Title       string             `json:"title"`
	CreatedAt   string             `json:"createdAt"`
	Actions     []string           `json:"actions"`
	ID          string             `json:"id"`
	Kind        string             `json:"kind"`
	SessionID   string             `json:"sessionId,omitempty"`
	RunID       string             `json:"runId,omitempty"`
	OperationID string             `json:"operationId,omitempty"`
	ProposalID  string             `json:"proposalId,omitempty"`
	Reason      string             `json:"reason"`
	Revision    int                `json:"revision"`
}
type AttentionPage struct {
	Items      []AttentionItem `json:"items"`
	NextCursor string          `json:"nextCursor"`
	Total      int             `json:"total"`
}
type CredentialInfo struct {
	CredentialID string `json:"credentialId"`
	Name         string `json:"name"`
	Scope        Scope  `json:"scope"`
	Client       string `json:"client"`
	ClientNote   string `json:"clientNote"`
}
type ExternalAttachment struct {
	SessionID  string `json:"sessionId"`
	Generation int    `json:"generation"`
	Ticket     string `json:"ticket"`
	WSURL      string `json:"wsUrl"`
	HTTPURL    string `json:"httpUrl"`
	ExpiresAt  string `json:"expiresAt"`
}

func validateWave2Command(c Command, fields map[string]json.RawMessage) error {
	if _, ok := fields["dialogs"]; ok && c.Dialogs != DialogAuto && c.Dialogs != DialogAttention {
		return fmt.Errorf("dialogs must be auto or attention")
	}
	if _, ok := fields["to"]; ok && c.To != "human" && c.To != "agent" {
		return fmt.Errorf("to must be human or agent")
	}
	if len(c.Note) > 2000 {
		return fmt.Errorf("note exceeds 2000 characters")
	}
	if c.MaxElements != nil && (*c.MaxElements < 1 || *c.MaxElements > 500) {
		return fmt.Errorf("maxElements must be 1 to 500")
	}
	if c.Limit != nil && (*c.Limit < 1 || *c.Limit > 500) {
		return fmt.Errorf("limit must be 1 to 500")
	}
	if c.Type == "session.console" || c.Type == "session.network" {
		if c.Limit != nil && *c.Limit > 200 {
			return invalidField("limit", "limit must be 1 to 200.")
		}
	}
	if c.Type == "session.evaluate" {
		if len(c.Frame) > 0 {
			if err := (Locator{Selector: "html", Frames: c.Frame}).Validate(); err != nil {
				return invalidField("frame", err.Error())
			}
		}
		if c.World != "" && c.World != WorldIsolated && c.World != WorldPage {
			return fmt.Errorf("world must be isolated or page")
		}
		if c.TimeoutMS != nil && (*c.TimeoutMS <= 0 || *c.TimeoutMS > 30000) {
			return fmt.Errorf("timeoutMs must be 1 to 30000")
		}
	}
	if c.AllowedOrigins != nil {
		minOrigins := 1
		if c.Type == "session.pick" {
			minOrigins = 0
		}
		if len(*c.AllowedOrigins) < minOrigins || len(*c.AllowedOrigins) > 32 {
			return fmt.Errorf("allowedOrigins must contain %d to 32 origins", minOrigins)
		}
		for i, v := range *c.AllowedOrigins {
			u, err := url.Parse(v)
			if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
				return fmt.Errorf("allowedOrigins[%d] must be an HTTP or HTTPS origin", i)
			}
		}
	}
	if c.Type == "outcome.reconcile" {
		if c.Kind != "operation" && c.Kind != "proposal" && c.Kind != "run" && c.Kind != "evaluations" {
			return fmt.Errorf("kind must be operation, proposal, run, or evaluations")
		}
		switch c.Outcome {
		case OutcomeApplied, OutcomeNotApplied, OutcomePartial, OutcomeUnresolved:
		default:
			return fmt.Errorf("outcome must be applied, not_applied, partial, or unresolved")
		}
		if c.Kind == "evaluations" {
			if c.SessionID == "" || len(c.Members) == 0 || c.ID != "" || c.ExpectedRevision != nil {
				return fmt.Errorf("provide sessionId and members for evaluations")
			}
			seen := map[string]bool{}
			for _, member := range c.Members {
				if member.ID == "" || len(member.ID) > 120 || member.ExpectedRevision < 1 || seen[member.ID] {
					return fmt.Errorf("members need unique IDs and positive expectedRevision")
				}
				seen[member.ID] = true
			}
		} else {
			if c.ID == "" || c.ExpectedRevision == nil || *c.ExpectedRevision < 1 || c.SessionID != "" || len(c.Members) != 0 {
				return fmt.Errorf("provide id and positive expectedRevision for an individual outcome")
			}
		}
	}
	return nil
}
func validateWave2Action(a BrowserAction) error {
	if len(a.Frames) != 0 || a.Shadow != "" || a.Type == "hover" || a.Type == "select" {
		if err := (Locator{Ref: a.Ref, Selector: a.Selector, Frames: a.Frames, Shadow: a.Shadow}).Validate(); err != nil {
			return fmt.Errorf("action: %w", err)
		}
	}
	switch a.Type {
	case "wait":
		if a.TimeoutMS == nil || *a.TimeoutMS <= 0 || *a.TimeoutMS > 60000 {
			return invalidField("action.timeoutMs", "timeoutMs must be 1 to 60000.")
		}
		if a.Condition == nil {
			return invalidField("action.condition", "Provide a wait condition.")
		}
		return a.Condition.Validate()
	case "select":
		if (a.Values == nil) == (a.Labels == nil) {
			return fmt.Errorf("action requires exactly one values or labels array")
		}
		values := a.Values
		if values == nil {
			values = a.Labels
		}
		seen := map[string]bool{}
		for _, v := range *values {
			if seen[v] {
				return fmt.Errorf("action options must not contain duplicates")
			}
			seen[v] = true
		}
	case "dialog":
		if a.Policy != DialogAuto && a.Policy != DialogAttention {
			return fmt.Errorf("action.policy must be auto or attention")
		}
	}
	return nil
}

type ObservationCoverage struct {
	Frames            int                `json:"frames"`
	ExcludedOrigins   []string           `json:"excludedOrigins"`
	LimitedBy         []string           `json:"limitedBy"`
	UnavailableFrames []UnavailableFrame `json:"unavailableFrames"`
}
type UnavailableFrame struct {
	Path   []string `json:"path"`
	Origin string   `json:"origin"`
	Reason string   `json:"reason"`
}
type ObservationDiff struct {
	Added   []ElementReference `json:"added"`
	Changed []ElementReference `json:"changed"`
	Removed []string           `json:"removed"`
}

type ExternalControl struct {
	AttentionReason *string `json:"attentionReason,omitempty"`
	Owner           string  `json:"owner"`
	Since           string  `json:"since"`
	Connected       bool    `json:"connected"`
}

type ExternalControlPeriod struct {
	Owner     string `json:"owner"`
	Since     string `json:"since"`
	Until     string `json:"until,omitempty"`
	EndReason string `json:"endReason,omitempty"`
}

type AttentionSummary struct {
	Count int             `json:"count"`
	Items []AttentionItem `json:"items"`
}
