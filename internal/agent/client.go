package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"aperture/internal/privatefs"

	"github.com/google/uuid"
)

type Client struct {
	Endpoint         string
	Owner            string
	DataDir          string
	PersistLeases    bool
	diagnostic       bool
	mu               sync.Mutex
	leases           map[string]domain.Lease
	profileSessions  map[string]string
	grantMu          sync.Mutex
	grants           *grantStore
	ownerLock        *os.File
	mcpOwner         bool
	ownershipErr     error
	startupRecovered bool
	recoveryNotices  []string
	closed           bool
	authRejected     bool
	generations      map[string]int
	resumeNotes      map[string][]domain.ResumeNote
	http             *http.Client
}

var ownerName = regexp.MustCompile(`^[\w .:@-]{1,100}$`)
var blockerField = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)
var errDiagnosticTools = errors.New("the diagnostic server does not run tools; connect a normal Aperture MCP server")

type requestError struct {
	status          int
	code            string
	stage           string
	message         string
	operationID     string
	fingerprint     string
	batch           *domain.BatchResult
	blockers        []domain.Blocker
	proxyIPMismatch *domain.ProxyIPMismatch
	health          *domain.SessionHealth
}

type transportError struct{}

func (*transportError) Error() string {
	return "the local workspace did not return a response; inspect the operation before retrying a write"
}

type workspaceResponseError struct{ error }

type resumeNotesError struct {
	cause error
	notes []domain.ResumeNote
}

func (e *resumeNotesError) Error() string {
	notes, _ := json.Marshal(e.notes)
	return e.cause.Error() + " Resume notes: " + string(notes)
}
func (e *resumeNotesError) Unwrap() error { return e.cause }

func (e *requestError) Error() string {
	message := e.code + ": " + e.message
	if e.stage != "" {
		message += " [stage=" + e.stage + "]"
	}
	if d := e.proxyIPMismatch; d != nil {
		message += fmt.Sprintf(" Expected %s, observed %s at %s.", d.Expected, d.Observed, d.CheckedAt)
	}
	if e.status == 401 {
		message += " The credential was rejected; reconnect or rotate this client's token in Connections."
	}
	if e.operationID != "" {
		message += " Operation ID: " + e.operationID + "."
	}
	if e.batch != nil {
		message += fmt.Sprintf(" Completed %d of %d actions.", e.batch.Completed, e.batch.Total)
	}
	if len(e.blockers) > 0 {
		message += fmt.Sprintf(" (%d blockers)", len(e.blockers))
		if e.code == "purge_blocked" {
			for _, b := range e.blockers[:min(5, len(e.blockers))] {
				if blockerField.MatchString(b.Kind) && blockerField.MatchString(b.ID) && blockerField.MatchString(b.Reason) {
					message += fmt.Sprintf(" %s %s (%s).", b.Kind, b.ID, b.Reason)
				}
			}
			message += " Run cleanup-plan <profile-id> for all blockers and next steps."
		}
	}
	return message
}

// workerEndpoint returns the address that aperture worker up recorded for this
// workspace, while something still answers there.
func workerEndpoint(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, "worker.json"))
	if err != nil {
		return ""
	}
	var worker struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(raw, &worker) != nil {
		return ""
	}
	u, err := url.Parse(worker.URL)
	if err != nil || u.Hostname() != "127.0.0.1" {
		return ""
	}
	conn, err := net.DialTimeout("tcp", u.Host, time.Second)
	if err != nil {
		return ""
	}
	_ = conn.Close()
	return worker.URL
}

func NewClient(dataDir, owner string, persistLeases bool) (*Client, error) {
	endpoint := os.Getenv("APERTURE_URL")
	if endpoint == "" {
		endpoint = workerEndpoint(dataDir)
	}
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
	if !validClientName(owner) {
		return nil, errors.New("use a simple client name of up to 100 characters")
	}
	dataDir, err = filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	client := &Client{Endpoint: strings.TrimRight(endpoint, "/"), Owner: owner, DataDir: dataDir, PersistLeases: persistLeases, leases: map[string]domain.Lease{}, http: &http.Client{Timeout: 120 * time.Second}}
	return client, nil
}

func clientOwner(fallback string) string {
	if owner := os.Getenv("APERTURE_CLIENT"); owner != "" {
		return owner
	}
	return fallback
}

func (c *Client) resolvedToken() (token, source, fingerprint string, err error) {
	token, source, err = clientToken(c.DataDir)
	if err != nil {
		return "", source, "", err
	}
	return token, source, credentialFingerprint(token), nil
}

func (c *Client) request(ctx context.Context, path string, method string, body any, out any) error {
	if c.diagnostic {
		return errDiagnosticTools
	}
	token, _, _, err := c.resolvedToken()
	if err != nil {
		return err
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
		return &transportError{}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var problem struct {
			Data  domain.CommandData `json:"data"`
			Error struct {
				Code        string                   `json:"code"`
				Stage       string                   `json:"stage"`
				Message     string                   `json:"message"`
				OperationID string                   `json:"operationId"`
				Details     domain.ValidationDetails `json:"details"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		if result, ok := out.(*domain.CommandResult); ok {
			result.Data = problem.Data
		}
		if problem.Error.Code == "" {
			problem.Error.Code = fmt.Sprint(response.StatusCode)
		}
		if problem.Error.Message == "" {
			problem.Error.Message = "request failed"
		}
		return &requestError{
			status: response.StatusCode, code: problem.Error.Code, stage: problem.Error.Stage, message: problem.Error.Message,
			operationID: problem.Error.OperationID, fingerprint: credentialFingerprint(token), batch: problem.Data.Batch,
			blockers: problem.Error.Details.Blockers, proxyIPMismatch: problem.Error.Details.ProxyIPMismatch,
			health: problem.Error.Details.Health,
		}
	}
	// Each successful reply is a single JSON value. Read it once to avoid
	// repeatedly moving the accumulated value as short HTTP chunks arrive.
	var data bytes.Buffer
	if _, err := data.ReadFrom(response.Body); err != nil {
		return &transportError{}
	}
	if err := json.NewDecoder(&data).Decode(out); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return &transportError{}
		}
		return &workspaceResponseError{err}
	}
	return nil
}

func clientToken(dataDir string) (string, string, error) {
	if token := os.Getenv("APERTURE_TOKEN"); token != "" {
		return token, "APERTURE_TOKEN", nil
	}
	path, explicit := os.LookupEnv("APERTURE_TOKEN_FILE")
	if explicit {
		data, err := readClientToken(path)
		if err != nil || strings.TrimSpace(string(data)) == "" {
			return "", "APERTURE_TOKEN_FILE", errors.New("APERTURE_TOKEN_FILE must name a readable, nonempty token file; reconnect this client in Connections")
		}
		return strings.TrimSpace(string(data)), "APERTURE_TOKEN_FILE", nil
	}
	data, err := readClientToken(filepath.Join(dataDir, "agent-token"))
	if err != nil || strings.TrimSpace(string(data)) == "" {
		return "", "agent-token", errors.New("open Aperture first, or set APERTURE_DATA_DIR to its private workspace directory")
	}
	return strings.TrimSpace(string(data)), "agent-token", nil
}

func readClientToken(path string) ([]byte, error) {
	return privatefs.ReadFile(path, 4096, true)
}

func (c *Client) State(ctx context.Context) (domain.WorkspaceState, error) {
	var state domain.WorkspaceState
	err := c.request(ctx, "/api/state", http.MethodGet, nil, &state)
	var rejected *requestError
	if errors.As(err, &rejected) && rejected.status == 401 {
		c.grantMu.Lock()
		if c.grants != nil {
			err = errors.Join(err, c.purgeGrants(context.WithoutCancel(ctx), c.grants, false, rejected.fingerprint))
		} else {
			err = errors.Join(err, c.purgeRejectedGrants(context.WithoutCancel(ctx), rejected.fingerprint))
		}
		c.grantMu.Unlock()
	}
	return state, err
}

func (c *Client) Send(ctx context.Context, command domain.Command) (domain.CommandResult, error) {
	if c.diagnostic {
		return domain.CommandResult{}, errDiagnosticTools
	}
	c.grantMu.Lock()
	if !c.PersistLeases || !requiresGrantOwnership(command) {
		c.grantMu.Unlock()
		return c.send(ctx, command, nil, false)
	}
	if c.mcpOwner {
		if err := c.ownGrantsLocked(ctx); err != nil {
			c.grantMu.Unlock()
			return domain.CommandResult{}, err
		}
	}
	s, err := c.grantStore(ctx)
	if err != nil {
		var rejected *requestError
		if errors.As(err, &rejected) && rejected.status == 401 {
			err = errors.Join(err, c.purgeRejectedGrants(context.WithoutCancel(ctx), rejected.fingerprint))
		}
		c.grantMu.Unlock()
		return domain.CommandResult{}, err
	}
	if c.mcpOwner {
		c.grantMu.Unlock()
		return c.send(ctx, command, s, false)
	}
	defer c.grantMu.Unlock()
	owner, err := s.lock(ctx, true, false)
	if err != nil {
		if !requiresGrantOwnership(command) {
			return c.send(ctx, command, nil, false)
		}
		return domain.CommandResult{}, err
	}
	defer releaseGrantOwner(owner)
	lock, err := s.lock(ctx, false, false)
	if err != nil {
		return domain.CommandResult{}, err
	}
	defer lock.Close()
	leases, err := s.load()
	if err != nil {
		return domain.CommandResult{}, err
	}
	c.mu.Lock()
	c.leases = leases
	c.mu.Unlock()
	return c.send(ctx, command, s, true)
}

func (c *Client) send(ctx context.Context, command domain.Command, s *grantStore, locked bool) (domain.CommandResult, error) {
	if command.Type == "session.acquire" {
		command.Owner = c.Owner
	}
	sessionID := command.SessionID
	if command.Type == "profile.open" {
		if command.Lease != nil {
			sessionID = command.Lease.SessionID
		} else {
			c.mu.Lock()
			sessionID = c.profileSessions[command.ProfileID]
			c.mu.Unlock()
			if sessionID == "" {
				var state domain.WorkspaceState
				err := c.request(ctx, "/api/state", http.MethodGet, nil, &state)
				if err != nil {
					var rejected *requestError
					if errors.As(err, &rejected) && rejected.status == 401 {
						if s == nil && c.PersistLeases {
							err = errors.Join(err, c.purgeRejectedGrants(context.WithoutCancel(ctx), rejected.fingerprint))
						} else {
							err = errors.Join(err, c.purgeGrants(context.WithoutCancel(ctx), s, locked, rejected.fingerprint))
						}
					}
					return domain.CommandResult{}, err
				}
				for _, session := range state.Sessions {
					if session.ProfileID == command.ProfileID && session.Status == "running" {
						sessionID = session.ID
						break
					}
				}
			}
		}
	}
	if command.Lease == nil && domain.CommandAccepts(command.Type, "lease") {
		c.mu.Lock()
		if lease, ok := c.leases[sessionID]; ok {
			command.Lease = &lease
		}
		c.mu.Unlock()
	}
	if command.RequestID == "" && domain.CommandAccepts(command.Type, "requestId") {
		command.RequestID = uuid.NewString()
	}
	command.OmitState = true
	var result domain.CommandResult
	err := c.request(ctx, "/api/command", http.MethodPost, command, &result)
	if err != nil {
		if result.Data.Lease != nil {
			if retainErr := c.retainResult(ctx, command, result, s, locked); retainErr != nil {
				return result, errors.Join(err, retainErr)
			}
		}
		var problem *requestError
		if errors.As(err, &problem) {
			if problem.status == 401 {
				if s == nil && c.PersistLeases {
					err = errors.Join(err, c.purgeRejectedGrants(context.WithoutCancel(ctx), problem.fingerprint))
				} else {
					err = errors.Join(err, c.purgeGrants(context.WithoutCancel(ctx), s, locked, problem.fingerprint))
				}
			}
			if problem.code == "stale_lease" && command.Lease != nil && command.Type != "session.recover" && command.Type != "session.release" && command.Type != "session.stop" && command.Type != "session.attention" {
				var recovered domain.CommandResult
				recovery := domain.Command{Type: "session.recover", SessionID: sessionID, RequestID: uuid.NewString()}
				recoveryErr := c.request(ctx, "/api/command", http.MethodPost, recovery, &recovered)
				var transport *transportError
				if errors.As(recoveryErr, &transport) && ctx.Err() == nil {
					recoveryErr = c.request(ctx, "/api/command", http.MethodPost, recovery, &recovered)
				}
				var rejected *requestError
				if errors.As(recoveryErr, &rejected) && rejected.status == 401 {
					recoveryErr = errors.Join(recoveryErr, c.purgeGrants(context.WithoutCancel(ctx), s, locked, rejected.fingerprint))
				}
				if recoveryErr == nil {
					recoveryErr = c.retainResult(ctx, recovery, recovered, s, locked)
				}
				if recoveryErr == nil {
					err = fmt.Errorf("%w Control recovered; the action was not retried. Observe before preparing a new action.", err)
					c.queueResumeNotes(sessionID, recovered.Data.ResumeNotes)
				} else {
					err = fmt.Errorf("%w Control recovery failed: %v. The action was not retried.", err, recoveryErr)
				}
			}
		}
		if notes := c.takeResumeNotes(sessionID); len(notes) != 0 {
			err = &resumeNotesError{cause: err, notes: notes}
		}
		if command.RequestID != "" {
			if notices := c.takeRecoveryNotices(); len(notices) != 0 {
				err = fmt.Errorf("%w Startup recovery: %s", err, strings.Join(notices, "; "))
			}
			return result, fmt.Errorf("%w Request ID: %s. This ID returns the first outcome for the identical command; inspect it before preparing a new action.", err, command.RequestID)
		}
		if notices := c.takeRecoveryNotices(); len(notices) != 0 {
			err = fmt.Errorf("%w Startup recovery: %s", err, strings.Join(notices, "; "))
		}
		return result, err
	}
	if err := c.retainResult(ctx, command, result, s, locked); err != nil {
		return result, err
	}
	if result.Data.Session != nil && result.Data.Session.ProfileID != "" {
		c.mu.Lock()
		if result.Data.Session.Status == "running" {
			if c.profileSessions == nil {
				c.profileSessions = map[string]string{}
			}
			c.profileSessions[result.Data.Session.ProfileID] = result.Data.Session.ID
		} else if c.profileSessions[result.Data.Session.ProfileID] == result.Data.Session.ID {
			delete(c.profileSessions, result.Data.Session.ProfileID)
		}
		c.mu.Unlock()
	}
	result.Data.ResumeNotes = mergeResumeNotes(result.Data.ResumeNotes, c.takeResumeNotes(sessionID))
	result.Data.RecoveryNotices = c.takeRecoveryNotices()
	return result, nil
}

func (c *Client) takeRecoveryNotices() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	notices := c.recoveryNotices
	c.recoveryNotices = nil
	return notices
}

func CompactState(state domain.WorkspaceState) any {
	collections := make([]map[string]any, 0, len(state.Collections))
	for _, collection := range state.Collections {
		collections = append(collections, map[string]any{
			"id": collection.ID, "name": collection.Name, "profileId": collection.ProfileID, "query": collection.Query,
			"completeness": collection.Completeness, "terminationReason": collection.TerminationReason, "expectedCount": collection.ExpectedCount,
			"textClipped": collection.TextClipped, "omittedByReadLimit": collection.OmittedByReadLimit,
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
	var attention *domain.AttentionSummary
	if state.Attention != nil {
		copy := *state.Attention
		copy.Items = copy.Items[:min(len(copy.Items), 10)]
		attention = &copy
	}
	return map[string]any{"capacity": compactCapacity(&state), "attention": attention, "reconciliationCount": state.ReconciliationCount, "version": state.Version, "profiles": state.Profiles, "sessions": state.Sessions, "engines": state.Engines, "profileEngines": state.ProfileEngines, "settings": state.Settings, "collections": collections, "proposals": proposals, "operations": operations, "operationCount": state.OperationCount, "operationsOmitted": state.OperationCount - len(operations), "uncertainOperations": uncertainSummary, "artifacts": state.Artifacts, "checkpoints": state.Checkpoints, "taskCount": state.TaskCount, "runCount": state.RunCount, "tasksOmitted": state.TasksOmitted, "runsOmitted": state.RunsOmitted, "unresolvedRunCount": state.UnresolvedRunCount}
}

type publicControl struct {
	SessionID  string `json:"sessionId"`
	Owner      string `json:"owner"`
	Generation int    `json:"generation"`
}

// PublicResult drops the private grant from a copy before serialization.
// Keeping the other fields typed avoids rebuilding large replies as maps
// and preserves integer IDs that cannot round-trip through float64.
func PublicResult(result domain.CommandResult) any {
	lease := result.Data.Lease
	result.Data.Lease = nil
	if lease == nil {
		return result.Data
	}
	return struct {
		domain.CommandData
		Control publicControl `json:"control"`
	}{
		CommandData: result.Data,
		Control:     publicControl{SessionID: lease.SessionID, Owner: lease.Owner, Generation: lease.Generation},
	}
}
