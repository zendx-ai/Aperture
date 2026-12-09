package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

var errOwnerBusy = errors.New("client_owner_busy: another MCP instance owns this client's grants; stop it or set a distinct APERTURE_CLIENT")
var errCLIOwnerBusy = errors.New("client_owner_busy: a CLI command with the same APERTURE_CLIENT is running; wait for it or set a distinct APERTURE_CLIENT")
var credentialName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

type grantStore struct {
	path             string
	credentialID     string
	client           string
	tokenFingerprint string
	generations      map[string]int
}

type grantFile struct {
	CredentialID     string                  `json:"credentialId"`
	Client           string                  `json:"client"`
	TokenFingerprint string                  `json:"tokenFingerprint"`
	Leases           map[string]domain.Lease `json:"leases"`
	Generations      map[string]int          `json:"generations,omitempty"`
}

func (c *Client) tokenFingerprint() (string, error) {
	_, _, fingerprint, err := c.resolvedToken()
	return fingerprint, err
}

func credentialFingerprint(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func privateGrantDir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("grant directories must be real directories with mode 0700")
	}
	return nil
}

func (c *Client) grantStore(ctx context.Context) (*grantStore, error) {
	fingerprint, err := c.tokenFingerprint()
	if err != nil {
		return nil, err
	}
	if c.grants != nil {
		if fingerprint != c.grants.tokenFingerprint {
			return nil, errors.New("credential_changed: restart this client after changing its credential source")
		}
		return c.grants, nil
	}
	clients := filepath.Join(c.DataDir, "clients")
	ownerFile := hex.EncodeToString([]byte(c.Owner)) + ".json"
	if info, statErr := os.Lstat(clients); statErr == nil {
		if !info.IsDir() || info.Mode().Perm() != 0700 {
			return nil, errors.New("grant directories must be real directories with mode 0700")
		}
		if credentialID := cachedCredentialID(clients, ownerFile, fingerprint); credentialID != "" {
			dir := filepath.Join(clients, credentialID)
			if err := privateGrantDir(dir); err == nil {
				c.grants = &grantStore{path: filepath.Join(dir, ownerFile), credentialID: credentialID, client: c.Owner, tokenFingerprint: fingerprint}
				return c.grants, nil
			}
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	var identity domain.CredentialInfo
	if err := c.request(ctx, "/api/whoami", http.MethodGet, nil, &identity); err != nil {
		return nil, err
	}
	if !credentialName.MatchString(identity.CredentialID) {
		return nil, &workspaceResponseError{errors.New("whoami returned an invalid credential ID; reconnect this client")}
	}
	if err := privateGrantDir(clients); err != nil {
		return nil, err
	}
	dir := filepath.Join(clients, identity.CredentialID)
	if err := privateGrantDir(dir); err != nil {
		return nil, err
	}
	writeCredentialCache(dir, identity.CredentialID, fingerprint)
	c.grants = &grantStore{path: filepath.Join(dir, ownerFile), credentialID: identity.CredentialID, client: c.Owner, tokenFingerprint: fingerprint}
	return c.grants, nil
}

type credentialCacheFile struct {
	CredentialID     string `json:"credentialId"`
	TokenFingerprint string `json:"tokenFingerprint"`
}

func credentialCacheName(fingerprint string) string {
	return ".cred-" + fingerprint[:16]
}

func cachedCredentialID(clients, ownerFile, fingerprint string) string {
	entries, err := os.ReadDir(clients)
	if err != nil {
		return ""
	}
	cacheName := credentialCacheName(fingerprint)
	for _, entry := range entries {
		if !entry.IsDir() || !credentialName.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(clients, entry.Name())
		dirInfo, err := os.Lstat(dir)
		if err != nil || !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0700 {
			continue
		}
		if raw, err := readPrivateBounded(filepath.Join(dir, cacheName), 4096); err == nil {
			var cached credentialCacheFile
			if json.Unmarshal(raw, &cached) == nil && cached.CredentialID == entry.Name() && cached.TokenFingerprint == fingerprint {
				return entry.Name()
			}
		}
		if raw, err := readPrivateBounded(filepath.Join(dir, ownerFile), 4<<20); err == nil {
			var file grantFile
			if json.Unmarshal(raw, &file) == nil && file.CredentialID == entry.Name() && file.TokenFingerprint == fingerprint {
				return entry.Name()
			}
		}
	}
	return ""
}

func readPrivateBounded(path string, maxSize int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > maxSize {
		return nil, os.ErrInvalid
	}
	return os.ReadFile(path)
}

func writeCredentialCache(dir, credentialID, fingerprint string) {
	if len(fingerprint) < 16 {
		return
	}
	data, err := json.Marshal(credentialCacheFile{CredentialID: credentialID, TokenFingerprint: fingerprint})
	if err != nil {
		return
	}
	_ = domain.WritePrivateFile(filepath.Join(dir, credentialCacheName(fingerprint)), data)
}

func (s *grantStore) lock(ctx context.Context, owner, mcp bool) (*os.File, error) {
	ext := ".lock"
	if owner {
		ext = ".owner"
	}
	f, err := openGrantLock(strings.TrimSuffix(s.path, ".json") + ext)
	if err != nil {
		return nil, err
	}
	cliDeadline := time.Now().Add(5 * time.Second)
	unmarkedDeadline := time.Now().Add(200 * time.Millisecond)
	for {
		locked, err := tryGrantLock(f)
		if err != nil {
			f.Close()
			return nil, err
		}
		if locked {
			if owner {
				kind := "cli"
				if mcp {
					kind = "mcp"
				}
				if err := f.Truncate(0); err != nil {
					f.Close()
					return nil, err
				}
				if _, err := f.WriteAt([]byte(kind), 0); err != nil {
					f.Close()
					return nil, err
				}
			}
			return f, nil
		}
		if owner {
			kind := make([]byte, 3)
			n, _ := f.ReadAt(kind, 0)
			label := string(kind[:n])
			if label == "mcp" || (label != "cli" && !time.Now().Before(unmarkedDeadline)) {
				f.Close()
				return nil, errOwnerBusy
			}
			if mcp && label == "cli" && !time.Now().Before(cliDeadline) {
				f.Close()
				return nil, errCLIOwnerBusy
			}
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func releaseGrantOwner(f *os.File) {
	if f == nil {
		return
	}
	_ = f.Truncate(0)
	_ = f.Close()
}

func (s *grantStore) load() (map[string]domain.Lease, error) {
	leases := map[string]domain.Lease{}
	s.generations = map[string]int{}
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return leases, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4<<20 {
		return nil, errors.New("grant file must be a regular 0600 file smaller than 4 MiB")
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	var file grantFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("grant file is invalid; reconnect this client: %w", err)
	}
	if file.CredentialID != s.credentialID || file.Client != s.client {
		return nil, errors.New("grant file belongs to another credential or client; reconnect this client")
	}
	if file.TokenFingerprint != s.tokenFingerprint {
		return leases, nil
	}
	if file.Leases != nil {
		leases = file.Leases
	}
	if file.Generations != nil {
		s.generations = file.Generations
	}
	for id, lease := range leases {
		if id == "" || id != lease.SessionID || lease.Owner != s.client || lease.Generation < 1 || lease.Token == "" {
			return nil, errors.New("grant file contains an invalid lease; reconnect this client")
		}
	}
	return leases, nil
}

func (s *grantStore) save(leases map[string]domain.Lease) error {
	data, err := json.Marshal(grantFile{CredentialID: s.credentialID, Client: s.client, TokenFingerprint: s.tokenFingerprint, Leases: leases, Generations: s.generations})
	if err != nil {
		return err
	}
	return domain.WritePrivateFile(s.path, data)
}

func requiresGrantOwnership(c domain.Command) bool {
	return domain.CommandAccepts(c.Type, "lease") || c.Type == "session.start" || c.Type == "session.quick" || c.Type == "session.acquire" || c.Type == "session.recover" || c.Type == "profile.open"
}

// OwnGrants holds the MCP owner lock until Close and recovers only persisted
// sessions still owned by this client. Failed actions are never replayed here.
func (c *Client) OwnGrants(ctx context.Context) error {
	c.grantMu.Lock()
	defer c.grantMu.Unlock()
	c.PersistLeases, c.mcpOwner = true, true
	err := c.ownGrantsLocked(ctx)
	var remote *requestError
	var transport *transportError
	var response *workspaceResponseError
	if errors.As(err, &remote) || errors.As(err, &transport) || errors.As(err, &response) {
		return nil
	}
	return err
}

func (c *Client) ownGrantsLocked(ctx context.Context) error {
	if c.closed {
		return c.ownershipErr
	}
	s, err := c.grantStore(ctx)
	if err == nil && c.ownerLock == nil {
		c.ownerLock, err = s.lock(ctx, true, true)
		if err == nil {
			var lock *os.File
			lock, err = s.lock(ctx, false, false)
			if err == nil {
				leases, loadErr := s.load()
				c.mu.Lock()
				c.leases = leases
				c.mu.Unlock()
				err = loadErr
				lock.Close()
			}
		}
	}
	if err != nil {
		var rejected *requestError
		if errors.As(err, &rejected) && rejected.status == 401 {
			if purgeErr := c.purgeRejectedGrants(context.WithoutCancel(ctx), rejected.fingerprint); purgeErr != nil {
				return purgeErr
			}
		}
		c.ownershipErr = err
		return err
	}
	c.ownershipErr = nil
	if c.startupRecovered {
		return nil
	}
	var state domain.WorkspaceState
	if err := c.request(ctx, "/api/state", http.MethodGet, nil, &state); err != nil {
		var rejected *requestError
		if errors.As(err, &rejected) && rejected.status == 401 {
			if purgeErr := c.purgeRejectedGrants(context.WithoutCancel(ctx), rejected.fingerprint); purgeErr != nil {
				return purgeErr
			}
		}
		return err
	}
	lock, err := s.lock(ctx, false, false)
	if err != nil {
		return err
	}
	leases, err := s.load()
	if err == nil {
		running := map[string]bool{}
		for _, session := range state.Sessions {
			running[session.ID] = session.Status == "running"
		}
		for id := range leases {
			if !running[id] {
				delete(leases, id)
			}
		}
		for id := range s.generations {
			if !running[id] {
				delete(s.generations, id)
			}
		}
		err = s.save(leases)
	}
	lock.Close()
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.leases = leases
	c.mu.Unlock()
	for _, session := range state.Sessions {
		c.mu.Lock()
		_, saved := c.leases[session.ID]
		c.mu.Unlock()
		if !saved || session.Status != "running" || session.Control != "agent" || session.Owner == nil || *session.Owner != c.Owner || session.CleanupPending || session.External != nil {
			continue
		}
		recovery := domain.Command{Type: "session.recover", SessionID: session.ID, RequestID: uuid.NewString()}
		var recovered domain.CommandResult
		err := c.request(ctx, "/api/command", http.MethodPost, recovery, &recovered)
		if err == nil {
			if err := c.retainResult(ctx, recovery, recovered, s, false); err != nil {
				return err
			}
			c.queueResumeNotes(session.ID, recovered.Data.ResumeNotes)
			continue
		}
		var problem *requestError
		if errors.As(err, &problem) && problem.status == 401 {
			if purgeErr := c.purgeRejectedGrants(context.WithoutCancel(ctx), problem.fingerprint); purgeErr != nil {
				return purgeErr
			}
			return err
		}
		if errors.As(err, &problem) && (problem.code == "control_busy" || problem.code == "session_not_running" || problem.code == "not_found") {
			if err := c.dropSavedGrant(ctx, s, session.ID); err != nil {
				return err
			}
		}
		c.mu.Lock()
		c.recoveryNotices = append(c.recoveryNotices, "Startup recovery for "+session.ID+": "+err.Error())
		c.mu.Unlock()
	}
	c.startupRecovered = true
	return nil
}

func (c *Client) dropSavedGrant(ctx context.Context, s *grantStore, id string) error {
	lock, err := s.lock(ctx, false, false)
	if err != nil {
		return err
	}
	defer lock.Close()
	leases, err := s.load()
	if err != nil {
		return err
	}
	delete(leases, id)
	delete(s.generations, id)
	if err := s.save(leases); err != nil {
		return err
	}
	c.mu.Lock()
	c.leases = leases
	c.mu.Unlock()
	return nil
}

func (c *Client) Close() {
	c.grantMu.Lock()
	defer c.grantMu.Unlock()
	releaseGrantOwner(c.ownerLock)
	c.ownerLock = nil
	c.closed = true
	c.ownershipErr = errors.New("client_closed: reopen the client before sending leased commands")
}

func (c *Client) purgeRejectedGrants(ctx context.Context, fingerprint string) error {
	if err := c.purgeGrants(ctx, nil, false, fingerprint); err != nil {
		return err
	}
	clients := filepath.Join(c.DataDir, "clients")
	entries, err := os.ReadDir(clients)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !credentialName.MatchString(entry.Name()) {
			continue
		}
		if len(fingerprint) >= 16 {
			_ = os.Remove(filepath.Join(clients, entry.Name(), credentialCacheName(fingerprint)))
		}
		s := &grantStore{path: filepath.Join(clients, entry.Name(), hex.EncodeToString([]byte(c.Owner))+".json"), credentialID: entry.Name(), client: c.Owner, tokenFingerprint: fingerprint}
		info, err := os.Lstat(s.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4<<20 {
			return errors.New("grant file permissions are unsafe; reconnect this client")
		}
		lock, err := s.lock(ctx, false, false)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(s.path)
		var file grantFile
		if err == nil {
			err = json.Unmarshal(data, &file)
		}
		if err == nil && file.CredentialID == entry.Name() && file.Client == c.Owner && file.TokenFingerprint == fingerprint {
			err = c.purgeGrants(ctx, s, true, fingerprint)
		}
		lock.Close()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (c *Client) retainResult(ctx context.Context, command domain.Command, result domain.CommandResult, s *grantStore, locked bool) error {
	if result.Data.Lease == nil && command.Type != "session.release" && command.Type != "session.stop" {
		return nil
	}
	if s != nil && !locked {
		lock, err := s.lock(ctx, false, false)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.authRejected {
		return errors.New("auth_required: credential rejected; reconnect this client before using grants")
	}
	leases := c.leases
	if s != nil {
		var err error
		leases, err = s.load()
		if err != nil {
			return err
		}
	}
	if c.generations == nil {
		c.generations = map[string]int{}
	}
	generations := c.generations
	if s != nil {
		generations = s.generations
	}
	if result.Data.Lease != nil {
		lease := *result.Data.Lease
		current, exists := leases[lease.SessionID]
		latest := max(generations[lease.SessionID], current.Generation)
		if lease.Generation > latest || (exists && lease == current) {
			leases[lease.SessionID] = lease
			generations[lease.SessionID] = lease.Generation
		}
	}
	if command.Type == "session.release" || command.Type == "session.stop" {
		generation := 0
		if command.Lease != nil {
			generation = command.Lease.Generation + 1
		} else if result.Data.Session != nil && (command.Type == "session.stop" || result.Data.Session.Owner == nil) {
			generation = result.Data.Session.Generation
		}
		generations[command.SessionID] = max(generations[command.SessionID], generation)
		if leases[command.SessionID].Generation <= generation {
			delete(leases, command.SessionID)
		}
	}
	if s != nil {
		if err := s.save(leases); err != nil {
			return err
		}
	}
	c.leases = leases
	c.generations = generations
	return nil
}

func (c *Client) purgeGrants(ctx context.Context, s *grantStore, locked bool, fingerprint string) error {
	if s != nil && !locked {
		lock, err := s.lock(ctx, false, false)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	c.mu.Lock()
	c.leases = map[string]domain.Lease{}
	c.profileSessions = map[string]string{}
	c.authRejected = true
	c.generations = map[string]int{}
	c.resumeNotes = nil
	c.mu.Unlock()
	if s == nil {
		return nil
	}
	info, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 4<<20 {
		return errors.New("grant file permissions are unsafe; reconnect this client")
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return err
	}
	var file grantFile
	if err := json.Unmarshal(data, &file); err != nil {
		return err
	}
	if file.CredentialID != s.credentialID || file.Client != c.Owner || file.TokenFingerprint != fingerprint {
		return nil
	}
	if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func mergeResumeNotes(first, second []domain.ResumeNote) []domain.ResumeNote {
	seen := map[string]bool{}
	notes := make([]domain.ResumeNote, 0, len(first)+len(second))
	for _, list := range [][]domain.ResumeNote{first, second} {
		for _, note := range list {
			expires, err := time.Parse(time.RFC3339Nano, note.ExpiresAt)
			if !seen[note.ID] && err == nil && time.Now().Before(expires) {
				notes = append(notes, note)
				seen[note.ID] = true
			}
		}
	}
	return notes
}

func (c *Client) queueResumeNotes(sessionID string, notes []domain.ResumeNote) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.resumeNotes == nil {
		c.resumeNotes = map[string][]domain.ResumeNote{}
	}
	c.resumeNotes[sessionID] = mergeResumeNotes(c.resumeNotes[sessionID], notes)
}

func (c *Client) takeResumeNotes(sessionID string) []domain.ResumeNote {
	c.mu.Lock()
	defer c.mu.Unlock()
	notes := mergeResumeNotes(c.resumeNotes[sessionID], nil)
	delete(c.resumeNotes, sessionID)
	return notes
}
