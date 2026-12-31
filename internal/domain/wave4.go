package domain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf16"
)

// TaskLocator stores the persistent CSS locator contract for saved Tasks.
// Unlike runtime Locator values, observation refs are never permitted.
type TaskLocator struct {
	Frames   []string `json:"frames,omitempty"`
	Shadow   string   `json:"shadow,omitempty"`
	Selector string   `json:"selector"`
}

func (l TaskLocator) ToLocator() Locator {
	return Locator{
		Frames:   l.Frames,
		Shadow:   l.Shadow,
		Selector: l.Selector,
	}
}

// UTF16Len returns the length of s in UTF-16 code units.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

func (l TaskLocator) Validate(requireSelector bool) error {
	if requireSelector && l.Selector == "" {
		return errors.New("selector is required")
	}
	if !requireSelector && l.Selector == "" {
		if len(l.Frames) > 0 || l.Shadow != "" {
			return errors.New("selector is required when frames or shadow are set")
		}
		return nil
	}
	if UTF16Len(l.Selector) > 4000 {
		return errors.New("selector exceeds 4000 UTF-16 code units")
	}
	if len(l.Frames) > ObservationMaxFrameDepth {
		return fmt.Errorf("frames exceeds depth %d", ObservationMaxFrameDepth)
	}
	for i, frame := range l.Frames {
		if frame == "" || UTF16Len(frame) > 4000 {
			return fmt.Errorf("frames[%d] requires a CSS selector of at most 4000 UTF-16 code units", i)
		}
	}
	if l.Shadow != "" && l.Shadow != "open" {
		return errors.New("shadow must be open")
	}
	return nil
}

type PickPoint struct {
	X              float64 `json:"x"`
	Y              float64 `json:"y"`
	PageID         string  `json:"pageId"`
	DocKey         string  `json:"docKey"`
	PreviewFrameID string  `json:"previewFrameId"`
}

func (p PickPoint) Validate(topPageID string) (PickPoint, error) {
	if math.IsNaN(p.X) || math.IsInf(p.X, 0) || p.X < 0 ||
		math.IsNaN(p.Y) || math.IsInf(p.Y, 0) || p.Y < 0 {
		return p, errors.New("point coordinates must be finite non-negative numbers")
	}
	if topPageID != "" {
		if p.PageID == "" {
			p.PageID = topPageID
		} else if p.PageID != topPageID {
			return p, errors.New("point.pageId conflicts with pageId")
		}
	}
	if strings.TrimSpace(p.PageID) == "" || len(p.PageID) > 120 {
		return p, errors.New("point.pageId is required")
	}
	if strings.TrimSpace(p.DocKey) == "" || len(p.DocKey) > 200 {
		return p, errors.New("point.docKey is required")
	}
	if strings.TrimSpace(p.PreviewFrameID) == "" || len(p.PreviewFrameID) > 120 {
		return p, errors.New("point.previewFrameId is required")
	}
	return p, nil
}

type PickInput struct {
	SessionID      string       `json:"sessionId,omitempty"`
	PageID         string       `json:"pageId,omitempty"`
	Point          *PickPoint   `json:"point,omitempty"`
	Ref            string       `json:"ref,omitempty"`
	Within         *TaskLocator `json:"within,omitempty"`
	Revision       *int         `json:"revision,omitempty"`
	AllowedOrigins []string     `json:"allowedOrigins,omitempty"`
}

type PickCandidate struct {
	Locator         TaskLocator `json:"locator"`
	Kind            string      `json:"kind"`
	Label           string      `json:"label"`
	Description     string      `json:"description,omitempty"`
	MatchCount      int         `json:"matchCount"`
	FrameStepsCount []int       `json:"frameStepsCount,omitempty"`
	FramesUnique    bool        `json:"framesUnique"`
	Sensitive       bool        `json:"sensitive,omitempty"`
}

type PickFieldSuggestion struct {
	Name       string      `json:"name"`
	Locator    TaskLocator `json:"locator"`
	Read       string      `json:"read"`
	Attribute  string      `json:"attribute,omitempty"`
	MatchCount int         `json:"matchCount"`
	Sample     string      `json:"sample,omitempty"`
}

type PickRowSuggestion struct {
	Locator     TaskLocator           `json:"locator"`
	Count       int                   `json:"count"`
	Previews    []string              `json:"previews"`
	Fields      []PickFieldSuggestion `json:"fields"`
	FrameUnique bool                  `json:"frameUnique"`
}

type PickResult struct {
	SessionID      string              `json:"sessionId"`
	PageID         string              `json:"pageId"`
	DocKey         string              `json:"docKey"`
	PreviewFrameID string              `json:"previewFrameId,omitempty"`
	Origin         string              `json:"origin"`
	Tag            string              `json:"tag"`
	Role           string              `json:"role,omitempty"`
	AccessibleName string              `json:"accessibleName,omitempty"`
	InShadow       bool                `json:"inShadow,omitempty"`
	Frames         []string            `json:"frames,omitempty"`
	Sensitive      bool                `json:"sensitive,omitempty"`
	Candidates     []PickCandidate     `json:"candidates"`
	RowSuggestions []PickRowSuggestion `json:"rowSuggestions"`
}

type PreviewFrame struct {
	Revision       int
	Data           []byte
	MIMEType       string
	PageID         string
	DocKey         string
	PreviewFrameID string
	CSSWidth       int
	CSSHeight      int
}

type PickerRuntime interface {
	Pick(ctx context.Context, sessionID string, input PickInput) (PickResult, error)
}

type ScreencastFrame struct {
	Type              string  `json:"type"`
	PageID            string  `json:"pageId"`
	DocKey            string  `json:"docKey"`
	FrameID           string  `json:"frameId"`
	Origin            string  `json:"origin"`
	Width             int     `json:"width"`
	Height            int     `json:"height"`
	DeviceScaleFactor float64 `json:"deviceScaleFactor"`
	PageScaleFactor   float64 `json:"pageScaleFactor"`
	OffsetTop         float64 `json:"offsetTop"`
	ScrollX           float64 `json:"scrollX"`
	ScrollY           float64 `json:"scrollY"`
	MIMEType          string  `json:"mimeType"`
	Data              string  `json:"data"`
}

type ScreencastInput struct {
	Type           string  `json:"type"`
	PageID         string  `json:"pageId"`
	DocKey         string  `json:"docKey"`
	FrameID        string  `json:"frameId"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	X              float64 `json:"x,omitempty"`
	Y              float64 `json:"y,omitempty"`
	Button         string  `json:"button,omitempty"`
	Buttons        int     `json:"buttons,omitempty"`
	ClickCount     int     `json:"clickCount,omitempty"`
	DeltaX         float64 `json:"deltaX,omitempty"`
	DeltaY         float64 `json:"deltaY,omitempty"`
	Key            string  `json:"key,omitempty"`
	Code           string  `json:"code,omitempty"`
	Text           string  `json:"text,omitempty"`
	Modifiers      int     `json:"modifiers,omitempty"`
	KeyCode        int     `json:"keyCode,omitempty"`
	SelectionStart int     `json:"selectionStart,omitempty"`
	SelectionEnd   int     `json:"selectionEnd,omitempty"`
}

type ScreencastRuntime interface {
	StartScreencast(ctx context.Context, sessionID string, allowedOrigins []string) (<-chan ScreencastFrame, func(), error)
	ScreencastInput(ctx context.Context, sessionID string, allowedOrigins []string, in ScreencastInput) error
	ReleaseScreencastInputs(sessionID string)
}

// Overview frames identify a tab but cannot be used as point-picking receipts.
type PreviewUse uint8

const (
	PreviewForPicker PreviewUse = iota
	PreviewForOverview
)

type PreviewMetadataRuntime interface {
	PreviewWithMeta(ctx context.Context, sessionID string, use PreviewUse) (PreviewFrame, error)
}

func validateWave4Command(c *Command, _ map[string]json.RawMessage) error {
	switch c.Type {
	case "session.pick":
		hasPoint := c.Point != nil
		hasRef := c.Ref != ""
		if hasPoint == hasRef {
			return errors.New("session.pick requires either point or ref")
		}
		if hasRef {
			if len(c.Ref) > 64 {
				return errors.New("ref exceeds 64 characters")
			}
			if c.Revision != nil && *c.Revision < 1 {
				return errors.New("revision must be at least 1")
			}
		} else {
			if c.Revision != nil {
				return errors.New("revision is only valid with ref")
			}
			pt, err := c.Point.Validate(c.PageID)
			if err != nil {
				return err
			}
			c.Point = &pt
		}
		if c.Within != nil {
			if err := c.Within.Validate(false); err != nil {
				return fmt.Errorf("within is invalid: %w", err)
			}
		}
		if c.AllowedOrigins != nil {
			if len(*c.AllowedOrigins) > 32 {
				return errors.New("allowedOrigins exceeds 32 entries")
			}
			normalized := make([]string, len(*c.AllowedOrigins))
			for i, raw := range *c.AllowedOrigins {
				o, err := CanonicalOrigin(raw)
				if err != nil {
					return fmt.Errorf("allowedOrigins[%d] must be an HTTP(S) origin", i)
				}
				normalized[i] = o
			}
			*c.AllowedOrigins = normalized
		}
	case "retention.update":
		var r RetentionSettings
		if err := DecodeStrict(strings.NewReader(string(c.Input)), &r); err != nil {
			return errors.New("retention settings must be a valid JSON object")
		}
		if r.OperationsDays < 1 || r.OperationsDays > 3650 || r.RunsDays < 1 || r.RunsDays > 3650 || r.ArtifactsDays < 1 || r.ArtifactsDays > 3650 {
			return errors.New("retention days must be between 1 and 3650")
		}
	case "retention.prune":
		if strings.TrimSpace(c.PreviewID) == "" || len(c.PreviewID) > 120 {
			return errors.New("previewId is required")
		}
	}
	return nil
}

func EqualFrameChains(a, b []string) bool {
	return slices.Equal(a, b)
}

type RetentionKindPreview struct {
	EligibleCount int    `json:"eligibleCount"`
	OldestAt      string `json:"oldestAt,omitempty"`
	NewestAt      string `json:"newestAt,omitempty"`
	CutoffAt      string `json:"cutoffAt"`
}

type RetentionProtectedBucket struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type RetentionPreview struct {
	PreviewID      string                     `json:"previewId"`
	CutoffAt       string                     `json:"cutoffAt"`
	PolicyRevision int64                      `json:"policyRevision"`
	Policy         RetentionSettings          `json:"policy"`
	Operations     RetentionKindPreview       `json:"operations"`
	Runs           RetentionKindPreview       `json:"runs"`
	Artifacts      RetentionKindPreview       `json:"artifacts"`
	Protected      []RetentionProtectedBucket `json:"protected"`
}

type RetentionCounts struct {
	Operations int `json:"operations"`
	Runs       int `json:"runs"`
	Artifacts  int `json:"artifacts"`
}

type RetentionSkippedItem struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type RetentionPrune struct {
	PreviewID      string                 `json:"previewId,omitempty"`
	OperationID    string                 `json:"operationId"`
	CutoffAt       string                 `json:"cutoffAt"`
	PolicyRevision int64                  `json:"policyRevision"`
	Deleted        RetentionCounts        `json:"deleted"`
	Skipped        []RetentionSkippedItem `json:"skipped,omitempty"`
	TombstonesKept int                    `json:"tombstonesKept"`
}
