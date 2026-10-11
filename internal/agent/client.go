package agent

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"

	"github.com/google/uuid"
)

type Client struct {
	Endpoint      string
	Owner         string
	DataDir       string
	PersistLeases bool
	mu            sync.Mutex
	leases        map[string]domain.Lease
	http          *http.Client
}

var ownerName = regexp.MustCompile(`^[\w .:@-]{1,100}$`)

func NewClient(dataDir, owner string, persistLeases bool) (*Client, error) {
	endpoint := os.Getenv("APERTURE_URL")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:4318"
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("Aperture currently connects only to your local workspace")
	}
	if owner == "" {
		owner = "cli"
	}
	if !ownerName.MatchString(owner) {
		return nil, errors.New("use a simple client name of up to 100 characters")
	}
	dataDir, err = filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	client := &Client{Endpoint: strings.TrimRight(endpoint, "/"), Owner: owner, DataDir: dataDir, PersistLeases: persistLeases, leases: map[string]domain.Lease{}, http: &http.Client{Timeout: 120 * time.Second}}
	if persistLeases {
		data, err := os.ReadFile(client.leaseFile())
		if err == nil {
			var pairs [][2]json.RawMessage
			if err = json.Unmarshal(data, &pairs); err != nil {
				return nil, err
			}
			for _, pair := range pairs {
				var id string
				var lease domain.Lease
				if err = json.Unmarshal(pair[0], &id); err != nil {
					return nil, err
				}
				if err = json.Unmarshal(pair[1], &lease); err != nil {
					return nil, err
				}
				client.leases[id] = lease
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return client, nil
}

func clientOwner(fallback string) string {
	if owner := os.Getenv("APERTURE_CLIENT"); owner != "" {
		return owner
	}
	return fallback
}

func (c *Client) leaseFile() string {
	return filepath.Join(c.DataDir, "clients", hex.EncodeToString([]byte(c.Owner))+".json")
}

// saveLeasesLocked must be called with c.mu held. It atomically replaces the
// private file so concurrent MCP calls cannot leave a partial or stale snapshot.
func (c *Client) saveLeasesLocked() error {
	if !c.PersistLeases {
		return nil
	}
	pairs := make([][2]any, 0, len(c.leases))
	for id, lease := range c.leases {
		pairs = append(pairs, [2]any{id, lease})
	}
	data, err := json.Marshal(pairs)
	if err != nil {
		return err
	}
	return domain.WritePrivateFile(c.leaseFile(), data)
}

func (c *Client) request(ctx context.Context, path string, method string, body any, out any) error {
	token := os.Getenv("APERTURE_TOKEN")
	if token == "" {
		data, err := os.ReadFile(filepath.Join(c.DataDir, "agent-token"))
		if err != nil {
			return errors.New("open Aperture first, or set APERTURE_DATA_DIR to its private workspace directory")
		}
		token = strings.TrimSpace(string(data))
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Endpoint+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Aperture-Client", c.Owner)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(req)
	if err != nil {
		return errors.New("the local workspace did not return a response; inspect the operation before retrying a write")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var problem struct {
			Error struct {
				Code        string `json:"code"`
				Message     string `json:"message"`
				OperationID string `json:"operationId"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		if problem.Error.Code == "" {
			problem.Error.Code = fmt.Sprint(response.StatusCode)
		}
		if problem.Error.Message == "" {
			problem.Error.Message = "request failed"
		}
		if problem.Error.OperationID != "" {
			return fmt.Errorf("%s: %s Operation ID: %s.", problem.Error.Code, problem.Error.Message, problem.Error.OperationID)
		}
		return fmt.Errorf("%s: %s", problem.Error.Code, problem.Error.Message)
	}
	return json.NewDecoder(response.Body).Decode(out)
}

func (c *Client) State(ctx context.Context) (domain.WorkspaceState, error) {
	var state domain.WorkspaceState
	err := c.request(ctx, "/api/state", http.MethodGet, nil, &state)
	return state, err
}

func (c *Client) Send(ctx context.Context, command domain.Command) (domain.CommandResult, error) {
	if command.Type == "session.acquire" {
		command.Owner = c.Owner
	}
	if command.Lease == nil && domain.CommandAccepts(command.Type, "lease") {
		c.mu.Lock()
		if lease, ok := c.leases[command.SessionID]; ok {
			command.Lease = &lease
		}
		c.mu.Unlock()
	}
	if command.RequestID == "" && domain.CommandAccepts(command.Type, "requestId") {
		command.RequestID = uuid.NewString()
	}
	var result domain.CommandResult
	err := c.request(ctx, "/api/command", http.MethodPost, command, &result)
	if err != nil {
		if command.RequestID != "" {
			return result, fmt.Errorf("%w Request ID: %s. This ID returns the first outcome for the identical command; inspect it before preparing a new action.", err, command.RequestID)
		}
		return result, err
	}
	if result.Data.Lease != nil {
		c.mu.Lock()
		c.leases[result.Data.Lease.SessionID] = *result.Data.Lease
		err := c.saveLeasesLocked()
		c.mu.Unlock()
		if err != nil {
			return result, err
		}
	}
	if command.Type == "session.release" || command.Type == "session.stop" {
		c.mu.Lock()
		delete(c.leases, command.SessionID)
		err := c.saveLeasesLocked()
		c.mu.Unlock()
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func CompactState(state domain.WorkspaceState) any {
	collections := make([]map[string]any, 0, len(state.Collections))
	for _, collection := range state.Collections {
		collections = append(collections, map[string]any{
			"id": collection.ID, "name": collection.Name, "profileId": collection.ProfileID, "query": collection.Query,
			"completeness": collection.Completeness, "terminationReason": collection.TerminationReason, "expectedCount": collection.ExpectedCount,
			"createdAt": collection.CreatedAt, "updatedAt": collection.UpdatedAt, "recordCount": collection.RecordCount,
		})
	}
	proposals := make([]domain.Proposal, 0, 20)
	unresolved := make([]domain.Proposal, 0)
	completed := make([]domain.Proposal, 0)
	for _, item := range state.Proposals {
		if item.Status == "pending" || item.Status == "executing" || item.Status == "uncertain" {
			unresolved = append(unresolved, item)
		} else {
			completed = append(completed, item)
		}
	}
	if len(completed) > 20 {
		completed = completed[:20]
	}
	proposals = append(proposals, unresolved...)
	proposals = append(proposals, completed...)
	operations := make([]domain.Operation, 0)
	uncertain := make([]domain.Operation, 0)
	other := make([]domain.Operation, 0)
	uncertainTotal := 0
	for _, item := range state.Operations {
		switch item.Status {
		case "running", "waiting":
			operations = append(operations, item)
		case "uncertain":
			uncertainTotal++
			uncertain = append(uncertain, item)
		default:
			other = append(other, item)
		}
	}
	if len(uncertain) > 15 {
		uncertain = uncertain[:15]
	}
	if len(other) > 15 {
		other = other[:15]
	}
	operations = append(operations, uncertain...)
	operations = append(operations, other...)
	uncertainSummary := map[string]any{"total": uncertainTotal, "shown": len(uncertain)}
	if uncertainTotal > len(uncertain) {
		uncertainSummary["note"] = "Additional uncertain operations are available through operation.list."
	}
	return map[string]any{"version": state.Version, "profiles": state.Profiles, "sessions": state.Sessions, "engines": state.Engines, "profileEngines": state.ProfileEngines, "settings": state.Settings, "collections": collections, "proposals": proposals, "operations": operations, "operationCount": state.OperationCount, "operationsOmitted": state.OperationCount - len(operations), "uncertainOperations": uncertainSummary, "artifacts": state.Artifacts, "checkpoints": state.Checkpoints, "taskCount": state.TaskCount, "runCount": state.RunCount, "tasksOmitted": state.TasksOmitted, "runsOmitted": state.RunsOmitted, "unresolvedRunCount": state.UnresolvedRunCount}
}

func PublicResult(result domain.CommandResult) any {
	data := map[string]any{}
	raw, _ := json.Marshal(result.Data)
	_ = json.Unmarshal(raw, &data)
	delete(data, "lease")
	if lease := result.Data.Lease; lease != nil {
		data["control"] = map[string]any{"sessionId": lease.SessionID, "owner": lease.Owner, "generation": lease.Generation}
	}
	return data
}
