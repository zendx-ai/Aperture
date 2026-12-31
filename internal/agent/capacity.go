package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"aperture/internal/domain"
)

func knownSessionStatus(status string) bool {
	switch status {
	case "running", "starting", "stopped", "crashed":
		return true
	default:
		return false
	}
}

// Lowering the limit does not evict existing sessions, so reservations
// can temporarily exceed the limit. Available slots cannot be negative.
func consistentCapacity(c domain.WorkspaceCapacity) bool {
	if c.Unavailable || c.Active < 0 || c.Holders == nil || c.Reserved != len(c.Holders) {
		return false
	}
	if c.Unlimited {
		if c.Max != 0 || c.Available != 0 {
			return false
		}
	} else if c.Max < 1 || c.Available != max(0, c.Max-c.Reserved) {
		return false
	}
	seen := make(map[string]bool, len(c.Holders))
	running := 0
	for _, holder := range c.Holders {
		if holder.SessionID == "" || seen[holder.SessionID] || !knownSessionStatus(holder.Status) {
			return false
		}
		seen[holder.SessionID] = true
		if holder.Status == "running" {
			running++
		}
	}
	// A running holder may be waiting for cleanup and no longer active.
	return c.Active <= running
}

// Older full-state replies include all reservations, even when settled history
// is truncated. Use that one snapshot for display only. Never infer a grant,
// poll live windows or let this estimate satisfy a capacity wait.
func compactCapacity(state *domain.WorkspaceState) any {
	c := state.Capacity
	if consistentCapacity(c) {
		return c
	}
	if c.Unavailable || c.Max != 0 || c.Active != 0 || c.Reserved != 0 || c.Available != 0 || len(c.Holders) != 0 {
		return nil
	}
	if state.Settings.MaxSessions < 0 || state.Sessions == nil {
		return nil
	}
	for _, s := range state.Sessions {
		if !knownSessionStatus(s.Status) {
			return nil
		}
	}
	summary := domain.CapacitySnapshot(state.Settings.MaxSessions, state.Sessions, func(s domain.Session) domain.CapacityHolder {
		return domain.CapacityHolder{SessionID: s.ID, ProfileID: s.ProfileID, Status: s.Status, Control: s.Control, Reason: s.CapacityReason()}
	})
	if !consistentCapacity(summary) {
		return nil
	}
	return struct {
		domain.WorkspaceCapacity
		Source string `json:"source"`
	}{summary, "sessions"}
}

func (c *Client) Capacity(ctx context.Context) (domain.WorkspaceCapacity, error) {
	var response struct {
		Capacity *domain.WorkspaceCapacity `json:"capacity"`
	}
	err := c.request(ctx, "/api/state/capacity", http.MethodGet, nil, &response)
	if ctx.Err() != nil {
		return domain.WorkspaceCapacity{}, ctx.Err()
	}
	if err != nil {
		return domain.WorkspaceCapacity{}, err
	}
	if response.Capacity == nil || !consistentCapacity(*response.Capacity) {
		return domain.WorkspaceCapacity{}, errors.New("the workspace did not report consistent session capacity")
	}
	return *response.Capacity, nil
}

const maxCapacityWaitMS = 60_000

func runCapacity(ctx context.Context, client *Client, args []string, out io.Writer) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	if len(args) == 0 {
		capacity, err := client.Capacity(ctx)
		if err != nil {
			return err
		}
		return encoder.Encode(capacity)
	}
	if len(args) != 2 || args[0] != "--wait-ms" {
		return errors.New("usage: capacity [--wait-ms N]")
	}
	waitMS, err := strconv.Atoi(args[1])
	if err != nil || waitMS < 1 || waitMS > maxCapacityWaitMS {
		return fmt.Errorf("--wait-ms must be an integer from 1 to %d", maxCapacityWaitMS)
	}

	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(waitMS)*time.Millisecond)
	defer cancel()
	var last *domain.WorkspaceCapacity
	for delay := 250 * time.Millisecond; waitCtx.Err() == nil; delay = min(2*delay, 2*time.Second) {
		capacity, err := client.Capacity(waitCtx)
		if waitCtx.Err() != nil {
			break
		}
		if err != nil {
			return err
		}
		if capacity.Unlimited || capacity.Available > 0 {
			return encoder.Encode(capacity)
		}
		last = &capacity
		select {
		case <-waitCtx.Done():
		case <-time.After(delay):
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if last == nil {
		return fmt.Errorf("timed out after %d ms before receiving workspace capacity: %w", waitMS, context.DeadlineExceeded)
	}
	return fmt.Errorf("timed out after %d ms waiting for capacity (last read: %d reserved, limit %d). Use capacity to inspect the holders: %w",
		waitMS, last.Reserved, last.Max, context.DeadlineExceeded)
}
