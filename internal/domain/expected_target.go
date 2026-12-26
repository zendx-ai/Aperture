package domain

import (
	"bytes"
	"context"
	"fmt"
	"strings"
)

type ExpectedTarget struct {
	Generation         int    `json:"generation"`
	PageID             string `json:"pageId"`
	Revision           int    `json:"revision"`
	ReviewedSnapshotID string `json:"reviewedSnapshotId,omitempty"`
}

func (target *ExpectedTarget) UnmarshalJSON(data []byte) error {
	fields, err := objectFields(data)
	if err != nil {
		return err
	}
	_, reviewed := fields["reviewedSnapshotId"]
	if len(fields) != 3 && !(len(fields) == 4 && reviewed) {
		return fmt.Errorf("expectedTarget requires generation, pageId and revision")
	}
	for _, key := range []string{"generation", "pageId", "revision"} {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("expectedTarget.%s is required", key)
		}
	}
	type wire ExpectedTarget
	var value wire
	if err := DecodeStrict(bytes.NewReader(data), &value); err != nil {
		return err
	}
	if value.Generation < 1 || value.Revision < 0 || strings.TrimSpace(value.PageID) == "" || len(value.PageID) > 120 {
		return fmt.Errorf("expectedTarget requires positive generation, nonempty pageId and nonnegative revision")
	}
	if reviewed && (strings.TrimSpace(value.ReviewedSnapshotID) == "" || len(value.ReviewedSnapshotID) > 120) {
		return fmt.Errorf("expectedTarget.reviewedSnapshotId requires a current snapshot ID")
	}
	*target = ExpectedTarget(value)
	return nil
}

type expectedTargetKey struct{}

func WithExpectedTarget(ctx context.Context, target ExpectedTarget) context.Context {
	return context.WithValue(ctx, expectedTargetKey{}, target)
}

func ExpectedTargetFromContext(ctx context.Context) (ExpectedTarget, bool) {
	target, ok := ctx.Value(expectedTargetKey{}).(ExpectedTarget)
	return target, ok
}
