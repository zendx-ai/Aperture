package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"aperture/internal/domain"
)

type clientBinding struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	ProjectDir string `json:"projectDir,omitempty"`
}

type connectedClient struct {
	clientBinding
	CredentialID string `json:"credentialId"`
	Scope        string `json:"scope"`
	TokenFile    string `json:"tokenFile"`
}

type clientConfiguration struct {
	Path    string `json:"path"`
	Format  string `json:"format"`
	Content string `json:"content"`
	Command string `json:"command,omitempty"`
}

func clientTokenPath(dir, id string) string {
	return filepath.Join(dir, "clients", hex.EncodeToString([]byte(id))+".token")
}

func configuredClient(kind, project string) (clientBinding, error) {
	switch kind {
	case "claude-code", "claude-desktop", "cursor", "codex", "vscode":
	default:
		return clientBinding{}, tokenProblem{"invalid_client", "Choose Claude Code, Claude Desktop, Cursor, Codex or VS Code.", 400}
	}
	if kind == "claude-desktop" && project != "" {
		return clientBinding{}, tokenProblem{"invalid_client", "Claude Desktop uses a user configuration; clear the project folder.", 400}
	}
	if (kind == "claude-code" || kind == "vscode") && project == "" {
		return clientBinding{}, tokenProblem{"invalid_client", "Choose an absolute project folder for this client.", 400}
	}
	id := kind
	if project != "" {
		if !filepath.IsAbs(project) {
			return clientBinding{}, tokenProblem{"invalid_client", "Use an absolute project folder.", 400}
		}
		resolved, err := filepath.EvalSymlinks(project)
		if err != nil {
			return clientBinding{}, tokenProblem{"invalid_client", "Choose an existing project folder.", 400}
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			return clientBinding{}, tokenProblem{"invalid_client", "Choose an existing project folder.", 400}
		}
		project = filepath.Clean(resolved)
		digest := sha256.Sum256([]byte(project))
		id += "-" + hex.EncodeToString(digest[:6])
	}
	return clientBinding{ID: id, Kind: kind, ProjectDir: project}, nil
}

func (m *tokenManager) connectClient(binding clientBinding, scope string) (connectedClient, error) {
	m.mutationMu.Lock()
	defer m.mutationMu.Unlock()
	m.mu.Lock()
	dir := filepath.Dir(m.path)
	path := clientTokenPath(dir, binding.ID)
	if err := privateDirectory(filepath.Dir(path)); err != nil {
		m.mu.Unlock()
		return connectedClient{}, err
	}
	revoked := -1
	for i, record := range m.registry.Tokens {
		if record.Client == nil || record.Client.ID != binding.ID {
			continue
		}
		if record.RevokedAt != "" {
			revoked = i
			break
		}
		if record.Scope != scope {
			m.mu.Unlock()
			return connectedClient{}, tokenProblem{"client_scope_conflict", "Reconnect with the existing scope; this instance already has a token.", 409}
		}
		secret, err := privateRead(path)
		if err != nil || !same(tokenHash(strings.TrimSpace(string(secret))), record.Hash) {
			m.mu.Unlock()
			return connectedClient{}, tokenProblem{"client_token_invalid", "Rotate this client's token in Agent access to repair its token file.", 409}
		}
		m.mu.Unlock()
		return connectedClient{binding, record.ID, record.Scope, path}, nil
	}
	if revoked < 0 && len(m.registry.Tokens) >= 100 {
		m.mu.Unlock()
		return connectedClient{}, tokenProblem{"token_limit", "The local token registry is full.", 409}
	}
	m.mu.Unlock()
	secret := randomHex(32)
	if err := privateWrite(path, []byte(secret)); err != nil {
		return connectedClient{}, err
	}
	record := tokenRecord{TokenMetadata: TokenMetadata{ID: randomHex(12), Name: binding.ID, Scope: scope, CreatedAt: timestamp(), ClientID: binding.ID}, Hash: tokenHash(secret), Client: &binding}
	var previous tokenRecord
	m.mu.Lock()
	if revoked >= 0 && revoked < len(m.registry.Tokens) {
		previous = m.registry.Tokens[revoked]
		m.registry.Tokens[revoked] = record
	} else {
		revoked = -1
		m.registry.Tokens = append(m.registry.Tokens, record)
	}
	m.mu.Unlock()
	if err := m.saveSnapshot(); err != nil {
		m.mu.Lock()
		if revoked >= 0 && revoked < len(m.registry.Tokens) {
			m.registry.Tokens[revoked] = previous
		} else if len(m.registry.Tokens) > 0 && m.registry.Tokens[len(m.registry.Tokens)-1].ID == record.ID {
			m.registry.Tokens = m.registry.Tokens[:len(m.registry.Tokens)-1]
		}
		m.mu.Unlock()
		_ = os.Remove(path)
		return connectedClient{}, err
	}
	return connectedClient{binding, record.ID, record.Scope, path}, nil
}

func clientConfig(client connectedClient, command, endpoint, dataDir string) clientConfiguration {
	env := map[string]string{"APERTURE_URL": endpoint, "APERTURE_DATA_DIR": dataDir, "APERTURE_TOKEN_FILE": client.TokenFile, "APERTURE_CLIENT": client.ID}
	entry := map[string]any{"command": command, "args": []string{"mcp"}, "env": env}
	config := clientConfiguration{Format: "json"}
	switch client.Kind {
	case "claude-code":
		config.Path = filepath.Join(client.ProjectDir, ".mcp.json")
		entry["type"], entry["timeout"] = "stdio", 120000
		keys := []string{"APERTURE_URL", "APERTURE_DATA_DIR", "APERTURE_TOKEN_FILE", "APERTURE_CLIENT"}
		config.Command = "export MCP_TOOL_TIMEOUT=120000\ncd " + shellQuote(client.ProjectDir) + "\nclaude mcp add --scope project"
		for _, key := range keys {
			config.Command += " --env " + shellQuote(key+"="+env[key])
		}
		config.Command += " --transport stdio aperture -- " + shellQuote(command) + " mcp"
	case "claude-desktop":
		config.Path = "~/Library/Application Support/Claude/claude_desktop_config.json"
		if runtime.GOOS == "windows" {
			config.Path = "%APPDATA%/Claude/claude_desktop_config.json"
		} else if runtime.GOOS == "linux" {
			config.Path = "~/.config/Claude/claude_desktop_config.json"
		}
	case "cursor":
		config.Path = "~/.cursor/mcp.json"
		if client.ProjectDir != "" {
			config.Path = filepath.Join(client.ProjectDir, ".cursor/mcp.json")
		}
		entry["type"] = "stdio"
	case "vscode":
		config.Path = filepath.Join(client.ProjectDir, ".vscode/mcp.json")
		entry["type"] = "stdio"
		data, _ := json.MarshalIndent(map[string]any{"servers": map[string]any{"aperture": entry}}, "", "  ")
		config.Content = string(data)
		return config
	case "codex":
		config.Path, config.Format = "~/.codex/config.toml", "toml"
		if client.ProjectDir != "" {
			config.Path = filepath.Join(client.ProjectDir, ".codex/config.toml")
		}
		quote := func(value string) string { data, _ := json.Marshal(value); return string(data) }
		config.Content = "[mcp_servers.aperture]\ncommand = " + quote(command) + "\nargs = [\"mcp\"]\ntool_timeout_sec = 120\n\n[mcp_servers.aperture.env]\n"
		keys := make([]string, 0, len(env))
		for key := range env {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			config.Content += key + " = " + quote(env[key]) + "\n"
		}
		return config
	}
	data, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"aperture": entry}}, "", "  ")
	config.Content = string(data)
	return config
}

func (s *Server) clientRoutes(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.tokens.mu.Lock()
		clients := []connectedClient{}
		for _, record := range s.tokens.registry.Tokens {
			if record.Client != nil && record.RevokedAt == "" {
				clients = append(clients, connectedClient{*record.Client, record.ID, record.Scope, clientTokenPath(s.options.DataDir, record.Client.ID)})
			}
		}
		s.tokens.mu.Unlock()
		writeJSON(w, 200, map[string]any{"clients": clients})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, 405, "method_not_allowed", "Use GET or POST for client connections.", "")
		return
	}
	var input struct {
		Client     string `json:"client"`
		Scope      string `json:"scope"`
		ProjectDir string `json:"projectDir"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err := domain.DecodeStrict(r.Body, &input); err != nil {
		writeError(w, 400, "invalid_client", "Supply one client, scope and project folder configuration.", "")
		return
	}
	if input.Scope == "" {
		input.Scope = "run"
	}
	if !validScope(input.Scope) {
		writeError(w, 400, "invalid_client", "Choose read, run or admin scope.", "scope")
		return
	}
	binding, err := configuredClient(input.Client, input.ProjectDir)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	command, err := filepath.Abs(s.options.MCPCommand)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	client, err := s.tokens.connectClient(binding, input.Scope)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	result := map[string]any{"client": client, "config": clientConfig(client, command, scheme+"://"+r.Host, s.options.DataDir)}
	if strings.Contains(command, "go-build") {
		result["warning"] = "This go run executable is temporary. Build or install Aperture and reconnect with that executable."
	}
	writeJSON(w, 200, result)
}

func (m *tokenManager) clientFile(record tokenRecord) string {
	if record.Client == nil {
		return ""
	}
	return clientTokenPath(filepath.Dir(m.path), record.Client.ID)
}

func validClientRecord(record tokenRecord) error {
	if record.Client == nil {
		return nil
	}
	if !clientName.MatchString(record.Client.ID) || record.Client.ID != record.ClientID || record.Default {
		return errors.New("invalid client token registry; restore the private registry")
	}
	return nil
}
