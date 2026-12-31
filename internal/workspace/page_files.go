package workspace

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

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
	if c.TimeoutMS != nil && (*c.TimeoutMS < 1 || *c.TimeoutMS > 30000) {
		return nil, fail("validation_error", "File wait must be between 1 and 30000 milliseconds.", 400)
	}
	if _, err := w.running(c.SessionID); err != nil {
		return nil, err
	}
	var snapshot *fileSnapshot
	var err error
	if c.TimeoutMS == nil {
		snapshot, err = w.readFileSnapshot(ctx, c, nil)
	} else {
		snapshot, err = w.waitForFileSnapshot(ctx, c)
	}
	if err != nil {
		return nil, asError(err)
	}
	return summarizeFiles(snapshot.files, c), nil
}

type fileSnapshot struct {
	files      *domain.PageFiles
	generation int
}

func (w *Workspace) waitForFileSnapshot(ctx context.Context, c domain.Command) (*fileSnapshot, error) {
	wait, cancel := context.WithTimeout(ctx, time.Duration(*c.TimeoutMS)*time.Millisecond)
	defer cancel()
	var previous *fileSnapshot
	delay := 50 * time.Millisecond
	for wait.Err() == nil {
		snapshot, err := w.readFileSnapshot(wait, c, previous)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && wait.Err() != nil {
				break
			}
			return nil, err
		}
		if previous != nil && !slices.ContainsFunc(snapshot.files.Items, domain.PageFile.Pending) && reflect.DeepEqual(previous.files, snapshot.files) && wait.Err() == nil {
			snapshot.files.Wait = &domain.PageFilesWait{Settled: true}
			return snapshot, nil
		}
		previous = snapshot
		waitFilePoll(wait, delay)
		delay = min(delay*2, 200*time.Millisecond)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Take one bounded, freshly checked snapshot at timeout. A prior poll
	// may predate a navigation or a change of control.
	check, done := context.WithTimeout(ctx, 200*time.Millisecond)
	defer done()
	snapshot, err := w.readFileSnapshot(check, c, previous)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return nil, fail("wait_timeout", "The wait ended before the file list could be verified.", 408)
		}
		return nil, err
	}
	snapshot.files.Wait = &domain.PageFilesWait{TimedOut: true}
	return snapshot, nil
}

func waitFilePoll(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

func (w *Workspace) readFileSnapshot(ctx context.Context, c domain.Command, previous *fileSnapshot) (*fileSnapshot, error) {
	// A read needs no control grant, but inspection talks to the live browser.
	// Join the same queue external attachment drains before issuing a ticket.
	queue := w.lock(c.SessionID)
	if c.TimeoutMS == nil {
		queue.Lock()
	} else {
		for !queue.TryLock() {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			waitFilePoll(ctx, 10*time.Millisecond)
		}
	}
	defer queue.Unlock()
	before, err := w.inspectableSession(c.SessionID)
	if err != nil {
		return nil, err
	}
	if previous != nil && before.Generation != previous.generation {
		return nil, fail("stale_observation", "The browser changed during inspection. Refresh the file list.", 409)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	result, err := w.runtime.PageFiles(ctx, c.SessionID, c.PageID)
	if err != nil {
		if hasErrorCode(asError(err), "action_cancelled") && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	after, err := w.inspectableSession(c.SessionID)
	if err != nil {
		return nil, err
	}
	if before.Generation != after.Generation {
		return nil, fail("stale_observation", "The browser changed during inspection. Refresh the file list.", 409)
	}
	if previous != nil {
		page := previous.files
		if result.PageID != page.PageID || result.Revision != page.Revision || result.DocumentLoader != page.DocumentLoader || result.URL != page.URL {
			return nil, fail("stale_observation", "The page changed during inspection. Refresh the file list.", 409)
		}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return &fileSnapshot{files: result, generation: after.Generation}, nil
}

func addFileGroup(groups map[string]domain.TransferTotals, key string, file domain.PageFile) {
	if key == "" {
		key = "unknown"
	}
	group := groups[key]
	group.Add(file)
	groups[key] = group
}

func summarizeFiles(result *domain.PageFiles, c domain.Command) *domain.PageFiles {
	find := strings.ToLower(strings.TrimSpace(c.Find))
	result.Total = len(result.Items)
	result.ByContentKind = make(map[string]domain.TransferTotals)
	result.ByHTTPStatus = make(map[string]domain.TransferTotals)
	result.ByResource = make(map[string]domain.TransferTotals)
	result.ByContentEncoding = make(map[string]domain.TransferTotals)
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
		result.Totals.Add(file)
		addFileGroup(result.ByResource, file.Resource, file)
		addFileGroup(result.ByContentKind, file.ContentKind, file)
		addFileGroup(result.ByContentEncoding, file.ContentEncoding, file)
		status := ""
		if file.Status >= 100 && file.Status <= 599 {
			status = strconv.Itoa(file.Status)
		}
		addFileGroup(result.ByHTTPStatus, status, file)
		filtered = append(filtered, file)
	}
	dropped := max(result.DroppedBefore, result.DroppedEvents)
	result.Totals.Complete(dropped)
	result.TotalEncodedBytes = domain.TotalEncodedBytes{
		Known: result.Totals.Encoded.KnownBytes, LowerBound: result.Totals.Encoded.KnownBytes,
		Pending: result.Totals.Encoded.PendingCount, Unknown: result.Totals.Encoded.UnknownFinishedCount,
		Complete: result.Totals.Encoded.Complete,
	}
	for _, groups := range []map[string]domain.TransferTotals{result.ByResource, result.ByContentKind, result.ByContentEncoding, result.ByHTTPStatus} {
		for key, group := range groups {
			group.Complete(dropped)
			groups[key] = group
		}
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
	result.Truncated = result.Matched > limit
	result.Items = filtered[:min(len(filtered), limit)]
	return result
}
