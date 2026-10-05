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
}
type tokenRecord struct {
	TokenMetadata
	Hash string `json:"hash"`
}
type tokenRegistry struct {
	Version int           `json:"version"`
	Tokens  []tokenRecord `json:"tokens"`
}
type tokenAccess struct{ id, scope string }
type tokenManager struct {
	mu                                  sync.Mutex
	mutationMu                          sync.Mutex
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
	if err = m.save(); err != nil {
		return nil, err
	}
	return m, nil
}
func (m *tokenManager) save() error {
	data, err := json.MarshalIndent(m.registry, "", "  ")
	if err != nil {
		return err
	}
	return privateWrite(m.path, append(data, '\n'))
}
func validScope(scope string) bool {
	return scope == "read" || scope == "run" || scope == "admin"
}
func (m *tokenManager) Authenticate(ctx context.Context, header string) (context.Context, tokenAccess, func(), bool) {
	value := strings.TrimPrefix(header, "Bearer ")
	if value == header || len(value) > 256 {
		return ctx, tokenAccess{}, func() {}, false
	}
	hash := tokenHash(value)
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.RevokedAt != "" || !same(hash, record.Hash) {
			continue
		}
		// Persist usage before admitting work. Failure is fail-closed.
		last, _ := time.Parse(time.RFC3339, record.LastUsedAt)
		if time.Since(last) >= time.Minute {
			previousLastUsedAt := record.LastUsedAt
			record.LastUsedAt = timestamp()
			if m.save() != nil {
				// A failed write must not suppress persistence on the next retry.
				record.LastUsedAt = previousLastUsedAt
				return ctx, tokenAccess{}, func() {}, false
			}
		}
		ctx, cancel := context.WithCancel(ctx)
		m.serial++
		serial := m.serial
		id := record.ID
		if m.active[id] == nil {
			m.active[id] = map[uint64]context.CancelFunc{}
		}
		m.active[id][serial] = cancel
		access := tokenAccess{id: id, scope: record.Scope}
		return ctx, access, func() { cancel(); m.mu.Lock(); delete(m.active[id], serial); m.mu.Unlock() }, true
	}
	return ctx, tokenAccess{}, func() {}, false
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.registry.Tokens) >= 100 {
		return "", TokenMetadata{}, tokenProblem{"TOKEN_LIMIT", "The local token registry is full.", 409}
	}
	secret := randomHex(32)
	record := tokenRecord{TokenMetadata: TokenMetadata{ID: randomHex(12), Name: strings.TrimSpace(name), Scope: scope, CreatedAt: timestamp()}, Hash: tokenHash(secret)}
	m.registry.Tokens = append(m.registry.Tokens, record)
	if err := m.save(); err != nil {
		m.registry.Tokens = m.registry.Tokens[:len(m.registry.Tokens)-1]
		return "", TokenMetadata{}, err
	}
	return secret, record.TokenMetadata, nil
}

func (m *tokenManager) Revoke(id string) (TokenMetadata, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.ID != id {
			continue
		}
		// Persist revocation before cancellation. Failed writes still deny the credential in memory.
		record.RevokedAt = timestamp()
		if err := m.save(); err != nil {
			return TokenMetadata{}, err
		}
		for _, cancel := range m.active[id] {
			cancel()
		}
		if record.Default {
			m.defaultSecret = ""
			if err := os.Remove(m.credentialPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return TokenMetadata{}, err
			}
		}
		return record.TokenMetadata, nil
	}
	return TokenMetadata{}, missingToken
}

func (m *tokenManager) Reissue(id string) (string, TokenMetadata, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.registry.Tokens {
		record := &m.registry.Tokens[i]
		if record.ID != id {
			continue
		}
		if record.RevokedAt == "" {
			return "", TokenMetadata{}, errors.New("revoke the token before reissuing it")
		}
		secret := randomHex(32)
		if record.Default {
			if err := privateWrite(m.credentialPath, []byte(secret)); err != nil {
				return "", TokenMetadata{}, err
			}
		}
		record.Hash, record.RevokedAt, record.LastUsedAt, record.CreatedAt = tokenHash(secret), "", "", timestamp()
		if err := m.save(); err != nil {
			record.RevokedAt = timestamp()
			return "", TokenMetadata{}, err
		}
		if record.Default {
			m.defaultSecret = secret
		}
		return secret, record.TokenMetadata, nil
	}
	return "", TokenMetadata{}, missingToken
}

func (m *tokenManager) changeCredential(id string, reissue bool, drain func() error) (string, TokenMetadata, error) {
	// Serialize the whole rotation while authentication uses only the short registry lock.
	m.mutationMu.Lock()
	defer m.mutationMu.Unlock()
	metadata, err := m.Revoke(id)
	if err != nil {
		return "", TokenMetadata{}, err
	}
	if err := drain(); err != nil {
		return "", TokenMetadata{}, err
	}
	if reissue {
		return m.Reissue(id)
	}
	return "", metadata, nil
}

func (m *tokenManager) DefaultSecret() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.defaultSecret, m.defaultSecret != ""
}
