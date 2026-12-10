package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
)

type TokenMetadata struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Scope      string `json:"scope"`
	CreatedAt  string `json:"createdAt"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
	RevokedAt  string `json:"revokedAt,omitempty"`
	Default    bool   `json:"default"`
	ClientID   string `json:"clientId,omitempty"`
}
type tokenRecord struct {
	TokenMetadata
	Hash   string         `json:"hash"`
	Client *clientBinding `json:"client,omitempty"`
}
type tokenRegistry struct {
	Version int           `json:"version"`
	Tokens  []tokenRecord `json:"tokens"`
}
type tokenAccess struct{ id, scope string }
type tokenManager struct {
	mu                                  sync.Mutex
	mutationMu                          sync.Mutex
	saveMu                              sync.Mutex
	path, credentialPath, defaultSecret string
	registry                            tokenRegistry
	active                              map[string]map[uint64]context.CancelFunc
	serial                              uint64
}

func privateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0700 {
		return errors.New("private data directory must be a real directory with mode 0700")
	}
	return nil
}
func privateRead(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return nil, errors.New("private token file must be a regular file with mode 0600")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("private token file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil, err
	}
	if len(data) >= 1<<20 {
		return nil, errors.New("private token file exceeds limit")
	}
	return data, nil
}
func privateWrite(path string, data []byte) error {
	if _, err := os.Lstat(path); err == nil {
		if _, err = privateRead(path); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return domain.WritePrivateFile(path, data)
}
func tokenHash(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
func timestamp() string { return time.Now().UTC().Format(time.RFC3339) }
func openTokens(dir string) (*tokenManager, error) {
	m := &tokenManager{path: filepath.Join(dir, "agent-tokens.json"), credentialPath: filepath.Join(dir, "agent-token"), active: map[string]map[uint64]context.CancelFunc{}}
	data, err := privateRead(m.path)
	if err == nil {
		if err = json.Unmarshal(data, &m.registry); err != nil {
			return nil, errors.New("token registry is invalid; restore the private registry")
		}
		if m.registry.Version != 1 {
			return nil, errors.New("unsupported token registry version")
		}
		for _, record := range m.registry.Tokens {
			if err := validClientRecord(record); err != nil {
				return nil, err
			}
			if record.ID == "" || !validScope(record.Scope) || len(record.Hash) != 64 {
				return nil, errors.New("invalid token metadata")
			}
		}
		for _, record := range m.registry.Tokens {
			if record.Default && record.RevokedAt == "" {
				secret, e := privateRead(m.credentialPath)
				if e != nil {
					return nil, e
				}
				m.defaultSecret = strings.TrimSpace(string(secret))
				if !same(tokenHash(m.defaultSecret), record.Hash) {
					return nil, errors.New("default token and registry disagree; restore the token or rotate from a working app")
				}
			}
		}
		return m, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var secret string
	data, err = privateRead(m.credentialPath)
	if errors.Is(err, os.ErrNotExist) {
		secret = randomHex(32)
		err = privateWrite(m.credentialPath, []byte(secret))
	} else {
		secret = strings.TrimSpace(string(data))
	}
	if err != nil {
		return nil, err
	}
	if len(secret) < 20 {
		return nil, errors.New("the local agent token is invalid")
	}
	m.defaultSecret = secret
	m.registry = tokenRegistry{Version: 1, Tokens: []tokenRecord{{TokenMetadata: TokenMetadata{ID: "default", Name: "Local agent", Scope: "admin", CreatedAt: timestamp(), Default: true}, Hash: tokenHash(secret)}}}
	if err = m.saveSnapshot(); err != nil {
		return nil, err
	}
	return m, nil
}
func (m *tokenManager) marshalRegistryLocked() ([]byte, error) {
	return marshalRegistry(m.registry)
}
func marshalRegistry(registry tokenRegistry) ([]byte, error) {
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
func (m *tokenManager) saveSnapshot() error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	data, err := marshalRegistry(m.registry)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return privateWrite(m.path, data)
}
func (m *tokenManager) touchLastUsed(id, hash string) error {
	m.saveMu.Lock()
	defer m.saveMu.Unlock()
	m.mu.Lock()
	next := timestamp()
	snapshot := tokenRegistry{Version: m.registry.Version, Tokens: slices.Clone(m.registry.Tokens)}
	idx := -1
	for i := range snapshot.Tokens {
		record := &snapshot.Tokens[i]
		if record.ID == id && record.RevokedAt == "" && same(hash, record.Hash) {
			last, _ := time.Parse(time.RFC3339, record.LastUsedAt)
			if time.Since(last) < time.Minute {
				m.mu.Unlock()
				return nil
			}
			idx = i
			record.LastUsedAt = next
			break
		}
	}
	m.mu.Unlock()
	if idx < 0 {
		return rejectedCredential
	}
	data, err := marshalRegistry(snapshot)
	if err == nil {
		err = privateWrite(m.path, data)
	}
	if err != nil {
		return tokenProblem{"unavailable", "Credential usage could not be saved. Retry when workspace storage is available.", 503}
	}
	m.mu.Lock()
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.ID == id && record.RevokedAt == "" && same(hash, record.Hash) {
			record.LastUsedAt = next
			break
		}
	}
	m.mu.Unlock()
	return nil
}
func validScope(scope string) bool {
	return scope == "read" || scope == "run" || scope == "admin"
}
func (m *tokenManager) Authenticate(ctx context.Context, header string) (context.Context, tokenAccess, func(), error) {
	value := strings.TrimPrefix(header, "Bearer ")
	if value == header || len(value) > 256 {
		return ctx, tokenAccess{}, func() {}, rejectedCredential
	}
	hash := tokenHash(value)
	m.mu.Lock()
	var matchedID, matchedScope, lastUsedAt string
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.RevokedAt == "" && same(hash, record.Hash) {
			matchedID, matchedScope, lastUsedAt = record.ID, record.Scope, record.LastUsedAt
			break
		}
	}
	m.mu.Unlock()
	if matchedID == "" {
		return ctx, tokenAccess{}, func() {}, rejectedCredential
	}
	// Persist usage before admitting work. Failure is fail-closed.
	if last, _ := time.Parse(time.RFC3339, lastUsedAt); time.Since(last) >= time.Minute {
		if err := m.touchLastUsed(matchedID, hash); err != nil {
			return ctx, tokenAccess{}, func() {}, err
		}
	}
	m.mu.Lock()
	stillValid := false
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.ID == matchedID && record.RevokedAt == "" && same(hash, record.Hash) {
			stillValid = true
			matchedScope = record.Scope
			break
		}
	}
	if !stillValid {
		m.mu.Unlock()
		return ctx, tokenAccess{}, func() {}, rejectedCredential
	}
	ctx, cancel := context.WithCancel(ctx)
	m.serial++
	serial := m.serial
	if m.active[matchedID] == nil {
		m.active[matchedID] = map[uint64]context.CancelFunc{}
	}
	m.active[matchedID][serial] = cancel
	m.mu.Unlock()
	access := tokenAccess{id: matchedID, scope: matchedScope}
	return ctx, access, func() { cancel(); m.mu.Lock(); delete(m.active[matchedID], serial); m.mu.Unlock() }, nil
}

type tokenProblem struct {
	code, message string
	status        int
}

func (e tokenProblem) Error() string     { return e.message }
func (e tokenProblem) CodeValue() string { return e.code }
func (e tokenProblem) StatusValue() int  { return e.status }

var invalidToken = tokenProblem{"INVALID_TOKEN", "Choose a name and read, run or admin scope.", 400}
var missingToken = tokenProblem{"NOT_FOUND", "No such token.", 404}
var rejectedCredential = tokenProblem{"AUTH_REQUIRED", "Open Aperture locally or supply your agent token.", 401}

func validToken(name, scope string) bool {
	return len(strings.TrimSpace(name)) > 0 && len(name) <= 100 && validScope(scope)
}

func (m *tokenManager) List() []TokenMetadata {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]TokenMetadata, 0, len(m.registry.Tokens))
	for _, record := range m.registry.Tokens {
		list = append(list, record.TokenMetadata)
	}
	return list
}

func (m *tokenManager) Create(name, scope string) (string, TokenMetadata, error) {
	if !validToken(name, scope) {
		return "", TokenMetadata{}, invalidToken
	}
	m.mutationMu.Lock()
	defer m.mutationMu.Unlock()
	m.mu.Lock()
	if len(m.registry.Tokens) >= 100 {
		m.mu.Unlock()
		return "", TokenMetadata{}, tokenProblem{"TOKEN_LIMIT", "The local token registry is full.", 409}
	}
	secret := randomHex(32)
	record := tokenRecord{TokenMetadata: TokenMetadata{ID: randomHex(12), Name: strings.TrimSpace(name), Scope: scope, CreatedAt: timestamp()}, Hash: tokenHash(secret)}
	m.registry.Tokens = append(m.registry.Tokens, record)
	m.mu.Unlock()
	if err := m.saveSnapshot(); err != nil {
		m.mu.Lock()
		if len(m.registry.Tokens) > 0 && m.registry.Tokens[len(m.registry.Tokens)-1].ID == record.ID {
			m.registry.Tokens = m.registry.Tokens[:len(m.registry.Tokens)-1]
		}
		m.mu.Unlock()
		return "", TokenMetadata{}, err
	}
	return secret, record.TokenMetadata, nil
}

func (m *tokenManager) Revoke(id string) (TokenMetadata, error) {
	m.mutationMu.Lock()
	defer m.mutationMu.Unlock()
	return m.revokeLocked(id, true)
}

func (m *tokenManager) revokeLocked(id string, removeFiles bool) (TokenMetadata, error) {
	m.mu.Lock()
	idx := -1
	var recordCopy tokenRecord
	var cancels []context.CancelFunc
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.ID != id {
			continue
		}
		idx = i
		// Persist revocation before cancellation. Failed writes still deny the credential in memory.
		record.RevokedAt = timestamp()
		recordCopy = *record
		for _, cancel := range m.active[id] {
			cancels = append(cancels, cancel)
		}
		break
	}
	m.mu.Unlock()
	if idx < 0 {
		return TokenMetadata{}, missingToken
	}
	if err := m.saveSnapshot(); err != nil {
		return TokenMetadata{}, err
	}
	for _, cancel := range cancels {
		cancel()
	}
	if removeFiles && m.clientFile(recordCopy) != "" {
		if err := os.Remove(m.clientFile(recordCopy)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return TokenMetadata{}, err
		}
	}
	if removeFiles {
		if err := os.RemoveAll(filepath.Join(filepath.Dir(m.path), "clients", recordCopy.ID)); err != nil {
			return TokenMetadata{}, err
		}
	}
	if recordCopy.Default {
		m.mu.Lock()
		m.defaultSecret = ""
		m.mu.Unlock()
		if removeFiles {
			if err := os.Remove(m.credentialPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return TokenMetadata{}, err
			}
		}
	}
	return recordCopy.TokenMetadata, nil
}

func (m *tokenManager) Reissue(id string) (string, TokenMetadata, error) {
	m.mutationMu.Lock()
	defer m.mutationMu.Unlock()
	return m.reissueLocked(id)
}

func (m *tokenManager) reissueLocked(id string) (string, TokenMetadata, error) {
	m.mu.Lock()
	idx := -1
	var clientPath string
	var isDefault bool
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.ID != id {
			continue
		}
		if record.RevokedAt == "" {
			m.mu.Unlock()
			return "", TokenMetadata{}, errors.New("revoke the token before reissuing it")
		}
		idx = i
		clientPath = m.clientFile(*record)
		isDefault = record.Default
		break
	}
	m.mu.Unlock()
	if idx < 0 {
		return "", TokenMetadata{}, missingToken
	}
	secret := randomHex(32)
	if clientPath != "" {
		if err := privateDirectory(filepath.Dir(clientPath)); err != nil {
			return "", TokenMetadata{}, err
		}
		info, err := os.Lstat(clientPath)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", TokenMetadata{}, err
		}
		if err == nil && (!info.Mode().IsRegular() || info.Mode().Perm() != 0600) {
			if err := os.Remove(clientPath); err != nil {
				return "", TokenMetadata{}, err
			}
		}
		if err := privateWrite(clientPath, []byte(secret)); err != nil {
			return "", TokenMetadata{}, err
		}
	}
	if isDefault {
		if err := privateWrite(m.credentialPath, []byte(secret)); err != nil {
			return "", TokenMetadata{}, err
		}
	}
	m.mu.Lock()
	if idx >= len(m.registry.Tokens) || m.registry.Tokens[idx].ID != id {
		m.mu.Unlock()
		return "", TokenMetadata{}, missingToken
	}
	record := &m.registry.Tokens[idx]
	record.Hash, record.RevokedAt, record.LastUsedAt, record.CreatedAt = tokenHash(secret), "", "", timestamp()
	meta := record.TokenMetadata
	m.mu.Unlock()
	if err := m.saveSnapshot(); err != nil {
		m.mu.Lock()
		if idx < len(m.registry.Tokens) && m.registry.Tokens[idx].ID == id {
			m.registry.Tokens[idx].RevokedAt = timestamp()
		}
		m.mu.Unlock()
		return "", TokenMetadata{}, err
	}
	if isDefault {
		m.mu.Lock()
		m.defaultSecret = secret
		m.mu.Unlock()
	}
	return secret, meta, nil
}

func (m *tokenManager) changeCredential(id string, reissue bool, drain func() error) (string, TokenMetadata, error) {
	// Serialize the whole rotation while authentication uses only the short registry lock.
	m.mutationMu.Lock()
	defer m.mutationMu.Unlock()
	if reissue {
		m.mu.Lock()
		var path string
		for _, record := range m.registry.Tokens {
			if record.ID == id {
				path = m.clientFile(record)
				break
			}
		}
		m.mu.Unlock()
		if path != "" {
			if err := privateDirectory(filepath.Dir(path)); err != nil {
				return "", TokenMetadata{}, err
			}
			if _, err := os.Lstat(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", TokenMetadata{}, err
			}
		}
	}
	metadata, err := m.revokeLocked(id, !reissue)
	if err != nil {
		return "", TokenMetadata{}, err
	}
	if err := drain(); err != nil {
		return "", TokenMetadata{}, err
	}
	if reissue {
		return m.reissueLocked(id)
	}
	return "", metadata, nil
}

func (m *tokenManager) DefaultSecret() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.defaultSecret, m.defaultSecret != ""
}

func (m *tokenManager) IsActive(id string) bool {
	if id == "" {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, record := range m.registry.Tokens {
		if record.ID == id {
			return record.RevokedAt == ""
		}
	}
	return false
}
