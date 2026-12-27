package workspace

import (
	"context"
	"sort"
	"strings"

	"aperture/internal/domain"
)

func (w *Workspace) inspectableSession(id string) (domain.Session, error) {
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	current, err := w.running(id)
	if err != nil {
		return current, err
	}
	return current, w.rejectExternalSessionLocked(current)
}

func (w *Workspace) pageFiles(ctx context.Context, c domain.Command) (*domain.PageFiles, error) {
	if len(c.Find) > 512 {
		return nil, fail("validation_error", "File search must be at most 512 bytes.", 400)
	}
	if _, err := w.running(c.SessionID); err != nil {
		return nil, err
	}
	// A read needs no control grant, but inspection talks to the live browser.
	// Join the same queue external attachment drains before issuing a ticket.
	queue := w.lock(c.SessionID)
	queue.Lock()
	defer queue.Unlock()
	before, err := w.inspectableSession(c.SessionID)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, asError(err)
	}
	result, err := w.runtime.PageFiles(ctx, c.SessionID, c.PageID)
	if err != nil {
		return nil, asError(err)
	}
	after, err := w.inspectableSession(c.SessionID)
	if err != nil {
		return nil, err
	}
	if before.Generation != after.Generation {
		return nil, fail("stale_observation", "The browser changed during inspection. Refresh the file list.", 409)
	}
	if err = ctx.Err(); err != nil {
		return nil, asError(err)
	}
	find := strings.ToLower(strings.TrimSpace(c.Find))
	result.Total = len(result.Items)
	filtered := result.Items[:0]
	for _, file := range result.Items {
		if find != "" && !strings.Contains(strings.ToLower(file.URL), find) {
			continue
		}
		if file.TransferBytes != nil {
			result.KnownTransferBytes += *file.TransferBytes
		} else {
			result.UnknownTransfers++
		}
		filtered = append(filtered, file)
	}
	// Return one bounded snapshot. Sorting pages of a moving network stream
	// independently could omit a file or return a finished request twice.
	sort.SliceStable(filtered, func(i, j int) bool {
		left, right := filtered[i].TransferBytes, filtered[j].TransferBytes
		return left != nil && (right == nil || *left > *right)
	})
	result.Matched = len(filtered)
	limit := 100
	if c.Limit != nil {
		limit = *c.Limit
	}
	result.Items = filtered[:min(len(filtered), limit)]
	return result, nil
}
