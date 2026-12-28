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
	if response.Capacity == nil {
		return domain.WorkspaceCapacity{}, errors.New("the workspace did not report session capacity")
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
		if capacity.Available > 0 {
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
