package domain

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"
)

// RowQuery addresses CSS matches in the active document. The offset counts
// matches, including hidden and empty ones. The limit counts useful rows.
type RowQuery struct {
	Selector string `json:"selector"`
	Limit    *int   `json:"limit,omitempty"`
	Offset   int    `json:"offset,omitempty"`
}

func (q RowQuery) Bounds() (int, error) {
	limit := 100
	if q.Limit != nil {
		limit = *q.Limit
	}
	if strings.TrimSpace(q.Selector) == "" || utf8.RuneCountInString(q.Selector) > 4000 {
		return 0, fmt.Errorf("provide a CSS selector with 1 to 4000 characters")
	}
	if limit < 1 || limit > ExtractionMaxRecords || q.Offset < 0 || q.Offset > RowOffsetMax {
		return 0, fmt.Errorf("use limit 1 to %d and offset 0 to %d", ExtractionMaxRecords, RowOffsetMax)
	}
	return limit, nil
}

const RowOffsetMax = 1<<31 - 1

type Row struct {
	Text      string  `json:"text"`
	Href      *string `json:"href"`
	Truncated bool    `json:"truncated,omitempty"`
}

// RowPage is one live read. It carries common provenance once and creates
// neither durable records nor a continuation snapshot.
type RowPage struct {
	Generation         int    `json:"generation"`
	PageID             string `json:"pageId"`
	Revision           int    `json:"revision"`
	SourceURL          string `json:"sourceUrl"`
	CapturedAt         string `json:"capturedAt"`
	Matched            int    `json:"matched"`
	Scanned            int    `json:"scanned"`
	NextOffset         *int   `json:"nextOffset,omitempty"`
	OmittedByReadLimit bool   `json:"omittedByReadLimit"`
	Items              []Row  `json:"items"`
}

func (UnimplementedWave3Runtime) Rows(context.Context, string, RowQuery) (RowPage, error) {
	return RowPage{}, ErrNotImplemented
}
