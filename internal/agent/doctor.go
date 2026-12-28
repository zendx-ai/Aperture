package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"aperture/internal/buildinfo"
	"aperture/internal/domain"
	"aperture/internal/privatefs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type DoctorOptions struct {
	DataDir, HomeDir, ProjectDir, Command string
	Client                                string
	Transport                             mcp.Transport
}

var errDoctorNoEntry = errors.New("no aperture entry")
var errDoctorTooLarge = errors.New("too large to inspect")

func RunDoctor(ctx context.Context, dataDir string, args []string, out io.Writer) error {
	return runDoctor(ctx, dataDir, args, out, clientOwner("doctor"))
}

func runDoctor(ctx context.Context, dataDir string, args []string, out io.Writer, owner string) error {
	project, err := os.Getwd()
	if err != nil {
		return err
	}
	if len(args) != 0 {
		if len(args) != 2 || args[0] != "--project" || !filepath.IsAbs(args[1]) {
			return errors.New("usage: aperture doctor [--project ABSOLUTE_FOLDER]")
		}
		project = args[1]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	command, err := os.Executable()
	if err != nil {
		return err
	}
	return Doctor(ctx, DoctorOptions{DataDir: dataDir, HomeDir: home, ProjectDir: project, Command: command, Client: owner}, out)
}

func Doctor(ctx context.Context, options DoctorOptions, out io.Writer) error {
	failed := false
	report := func(status, check, detail, fix string) {
		if status == "FAIL" {
			failed = true
		}
		fmt.Fprintf(out, "%s %s: %s", status, check, detail)
		if fix != "" {
			fmt.Fprintf(out, "; Fix: %s", fix)
		}
		fmt.Fprintln(out)
	}
	dir, err := filepath.Abs(options.DataDir)
	dataOK := err == nil && doctorPrivatePath(dir, true) == nil
	privateDir, privateFiles := "mode 0700", "mode 0600"
	if runtime.GOOS == "windows" {
		privateDir, privateFiles = "a private NTFS ACL", "private NTFS ACLs"
	}
	if dataOK {
		report("PASS", "data", dir, "")
	} else {
		report("FAIL", "data", "private data directory is unavailable or unsafe", "set APERTURE_DATA_DIR to the workspace's real directory with "+privateDir)
	}
	if dataOK {
		err = doctorClientFiles(dir)
		if errors.Is(err, os.ErrNotExist) {
			report("SKIP", "private-files", "no client or grant files", "")
		} else if err != nil {
			report("FAIL", "private-files", "client or grant files are unsafe", "use a real clients directory with "+privateDir+" and regular files with "+privateFiles)
		} else {
			report("PASS", "private-files", "client and grant permissions", "")
		}
	} else {
		report("SKIP", "private-files", "data check failed", "")
	}
	if options.Client == "" {
		options.Client = clientOwner("doctor")
	}
	client, clientErr := NewClient(dir, options.Client, false)
	endpointOK, versionOK := false, false
	if clientErr != nil {
		report("FAIL", "endpoint", "invalid local service address or client label", "use a loopback APERTURE_URL without credentials, query or path, and a simple APERTURE_CLIENT")
	} else {
		var health struct {
			OK      bool   `json:"ok"`
			Version string `json:"version"`
		}
		err = doctorGET(ctx, client.Endpoint+"/api/health", "", "", &health)
		if err != nil || !health.OK {
			report("FAIL", "endpoint", "local service is unreachable or unhealthy", "open Aperture and match APERTURE_URL to the endpoint in Connections")
		} else {
			endpointOK = true
			report("PASS", "endpoint", client.Endpoint, "")
			versionOK = health.Version == buildinfo.Current().Version
			if versionOK {
				report("PASS", "version", health.Version, "")
			} else {
				report("FAIL", "version", "server and binary versions differ", "use the executable shown by this workspace's Connections page")
			}
		}
	}
	if !endpointOK {
		report("SKIP", "version", "endpoint check failed", "")
	}
	token, source, tokenErr := clientToken(dir)
	tokenOK := dataOK && tokenErr == nil
	if !dataOK {
		report("SKIP", "token", "data check failed", "")
	} else if tokenErr != nil {
		report("FAIL", "token", source+" is unavailable or empty", "reconnect in Connections and set APERTURE_TOKEN_FILE to its private token file")
	} else {
		path := os.Getenv("APERTURE_TOKEN_FILE")
		if source == "agent-token" {
			path = filepath.Join(dir, "agent-token")
		}
		if source != "APERTURE_TOKEN" && doctorPrivatePath(path, false) != nil {
			tokenOK = false
			report("FAIL", "token", "token file permissions are unsafe", "use a regular token file with "+privateFiles)
		} else {
			report("PASS", "token", "source "+source, "")
		}
	}
	credentialOK := false
	credentialReason := ""
	if endpointOK && versionOK && tokenOK && source != "APERTURE_TOKEN" {
		path := os.Getenv("APERTURE_TOKEN_FILE")
		if source == "agent-token" {
			path = filepath.Join(dir, "agent-token")
		}
		_, credentialReason = doctorConfigCredential(doctorServerConfig{Env: map[string]string{"APERTURE_URL": client.Endpoint, "APERTURE_TOKEN_FILE": path}}, dir, client.Endpoint)
	}
	if !endpointOK || !versionOK || !tokenOK {
		report("SKIP", "credential", "endpoint, version or token check failed", "")
	} else if credentialReason != "" {
		report("SKIP", "credential", credentialReason, "")
	} else {
		var identity domain.CredentialInfo
		err := doctorGET(ctx, client.Endpoint+"/api/whoami", token, client.Owner, &identity)
		if err != nil || identity.CredentialID == "" || (identity.Scope != "read" && identity.Scope != "run" && identity.Scope != "admin") {
			report("FAIL", "credential", "token is rejected or credential metadata is invalid", "rotate this client's token in Connections and retry")
		} else {
			credentialOK = true
			report("PASS", "credential", fmt.Sprintf("%s scope %s; client is a caller-supplied label", identity.CredentialID, identity.Scope), "")
		}
	}
	if !credentialOK {
		report("SKIP", "mcp", "credential check failed", "")
	} else if count, err := doctorHandshake(ctx, options); err != nil {
		report("FAIL", "mcp", "diagnostic handshake or tool listing failed", "use an installed Aperture executable and reconnect the client")
	} else {
		report("PASS", "mcp", fmt.Sprintf("diagnostic handshake; %d tools", count), "")
	}
	entries := 0
	for _, config := range doctorConfigLocations(options) {
		data, err := doctorReadFile(config.path)
		if errors.Is(err, os.ErrNotExist) {
			report("SKIP", "config "+config.name, "optional configuration not found", "")
			continue
		}
		if errors.Is(err, errDoctorTooLarge) {
			report("SKIP", "config "+config.name, err.Error(), "")
			continue
		}
		entry, parseErr := doctorParseConfig(data, config.format, options.ProjectDir)
		if err == nil && errors.Is(parseErr, errDoctorNoEntry) {
			report("SKIP", "config "+config.name, parseErr.Error(), "")
			continue
		}
		if err != nil || parseErr != nil {
			report("FAIL", "config "+config.name, "configuration is unreadable, malformed or missing aperture", "merge the generated aperture entry into "+config.path)
			continue
		}
		entries++
		if err := doctorValidateConfig(ctx, entry); err != nil {
			report("FAIL", "config "+config.name, err.Error(), "replace the aperture entry with the configuration from Connections")
		} else {
			report("PASS", "config "+config.name, config.path, "")
			configuredToken, reason := "", "endpoint or credential check failed"
			if endpointOK && credentialOK {
				configuredToken, reason = doctorConfigCredential(entry, dir, client.Endpoint)
			}
			if reason != "" {
				report("SKIP", "config "+config.name+" network", reason, "")
			} else {
				var identity domain.CredentialInfo
				configuredClient, _ := doctorConfigClient(entry)
				if err := doctorGET(ctx, client.Endpoint+"/api/whoami", configuredToken, configuredClient, &identity); err != nil || identity.CredentialID == "" {
					report("FAIL", "config "+config.name+" network", "configured credential is rejected", "reconnect this client in Connections")
				} else {
					report("PASS", "config "+config.name+" network", "credential accepted by the verified workspace", "")
				}
			}
		}
	}
	if entries == 0 {
		report("FAIL", "configs", "no aperture entry in inspected locations", "connect a client in Connections and merge its generated configuration")
	}
	if failed {
		return errors.New("doctor found failures; apply the listed fixes and retry")
	}
	return nil
}

func doctorPrivatePath(path string, directory bool) error {
	if directory {
		return privatefs.CheckDir(path, true)
	}
	return privatefs.CheckFile(path, true)
}

func doctorClientFiles(dir string) error {
	path := filepath.Join(dir, "clients")
	budget := 1000
	return doctorGrantDirectory(path, 0, &budget)
}

func doctorGrantDirectory(path string, depth int, budget *int) error {
	if err := doctorPrivatePath(path, true); err != nil {
		return err
	}
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	entries, err := directory.ReadDir(*budget + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) > *budget {
		return errors.New("too many client files")
	}
	*budget -= len(entries)
	for _, entry := range entries {
		child := filepath.Join(path, entry.Name())
		if entry.IsDir() && depth == 0 && credentialName.MatchString(entry.Name()) {
			if err := doctorGrantDirectory(child, depth+1, budget); err != nil {
				return err
			}
			continue
		}
		if err := doctorPrivatePath(child, false); err != nil {
			return err
		}
	}
	return nil
}

func doctorGET(ctx context.Context, address, token, owner string, output any) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Aperture-Client", owner)
	}
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("request rejected")
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(output)
}

func RunDiagnosticMCP(ctx context.Context, dataDir string) error {
	client, err := NewClient(dataDir, clientOwner("doctor"), false)
	if err != nil {
		return err
	}
	client.diagnostic = true
	return NewMCPServer(client).Run(ctx, &mcp.StdioTransport{})
}

func doctorHandshake(ctx context.Context, options DoctorOptions) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	transport := options.Transport
	if transport == nil {
		command := exec.CommandContext(ctx, options.Command, "mcp", "--diagnostic")
		command.Env = append(os.Environ(), "APERTURE_DATA_DIR="+options.DataDir)
		transport = &mcp.CommandTransport{Command: command, TerminateDuration: time.Second}
	}
	peer := mcp.NewClient(&mcp.Implementation{Name: "aperture-doctor", Version: buildinfo.Current().Version}, nil)
	session, err := peer.Connect(ctx, transport, nil)
	if err != nil {
		return 0, err
	}
	defer session.Close()
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		return 0, err
	}
	if len(listed.Tools) == 0 {
		return 0, errors.New("no MCP tools")
	}
	return len(listed.Tools), nil
}

type doctorConfigLocation struct{ name, path, format string }

func doctorConfigLocations(options DoctorOptions) []doctorConfigLocation {
	home, project := options.HomeDir, options.ProjectDir
	desktop := filepath.Join(home, "Library/Application Support/Claude/claude_desktop_config.json")
	vscode := filepath.Join(home, "Library/Application Support/Code/User/mcp.json")
	if runtime.GOOS == "windows" {
		desktop = filepath.Join(os.Getenv("APPDATA"), "Claude/claude_desktop_config.json")
		vscode = filepath.Join(os.Getenv("APPDATA"), "Code/User/mcp.json")
	} else if runtime.GOOS == "linux" {
		vscode = filepath.Join(home, ".config/Code/User/mcp.json")
		desktop = filepath.Join(home, ".config/Claude/claude_desktop_config.json")
	}
	return []doctorConfigLocation{
		{"Claude Code project", filepath.Join(project, ".mcp.json"), "json"},
		{"Claude Code user", filepath.Join(home, ".claude.json"), "claude-user"},
		{"Claude Desktop", desktop, "json"},
		{"Cursor project", filepath.Join(project, ".cursor/mcp.json"), "json"},
		{"Cursor user", filepath.Join(home, ".cursor/mcp.json"), "json"},
		{"Codex project", filepath.Join(project, ".codex/config.toml"), "toml"},
		{"Codex user", filepath.Join(home, ".codex/config.toml"), "toml"},
		{"VS Code project", filepath.Join(project, ".vscode/mcp.json"), "vscode"},
		{"VS Code user", vscode, "vscode"},
	}
}

type doctorServerConfig struct {
	Type    string            `json:"type"`
	URL     string            `json:"url"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

func doctorReadFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > 1<<20 {
		return nil, errDoctorTooLarge
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("configuration must be a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if len(data) > 1<<20 {
		return nil, errDoctorTooLarge
	}
	return data, err
}

func doctorParseConfig(data []byte, format, project string) (doctorServerConfig, error) {
	if format == "toml" {
		return doctorTOML(data)
	}
	if format == "vscode" {
		var err error
		data, err = doctorJSONC(data)
		if err != nil {
			return doctorServerConfig{}, err
		}
	}
	var config struct {
		MCPServers map[string]doctorServerConfig `json:"mcpServers"`
		Servers    map[string]doctorServerConfig `json:"servers"`
		Projects   map[string]struct {
			MCPServers map[string]doctorServerConfig `json:"mcpServers"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return doctorServerConfig{}, err
	}
	servers := config.MCPServers
	if format == "vscode" {
		servers = config.Servers
	}
	entry, ok := servers["aperture"]
	if format == "claude-user" {
		paths := []string{project}
		if canonical, err := filepath.EvalSymlinks(project); err == nil {
			paths = append(paths, canonical)
		}
		for _, path := range paths {
			if local, exists := config.Projects[path].MCPServers["aperture"]; exists {
				entry, ok = local, true
				break
			}
		}
	}
	if !ok {
		return entry, errDoctorNoEntry
	}
	return entry, nil
}

func doctorConfigClient(entry doctorServerConfig) (string, error) {
	if len(entry.Args) > 0 && entry.Args[0] == "mcp" {
		name, rest, err := clientArguments(entry.Args[1:], entry.Env["APERTURE_CLIENT"])
		if err != nil {
			return "", err
		}
		if len(rest) == 0 {
			return name, nil
		}
	}
	return "", errors.New("arguments must be mcp with an optional --client NAME")
}

func doctorValidateConfig(ctx context.Context, entry doctorServerConfig) error {
	if (entry.Type != "" && entry.Type != "stdio") || entry.URL != "" {
		return errors.New("transport must be stdio")
	}
	info, err := os.Stat(entry.Command)
	if !filepath.IsAbs(entry.Command) || err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0) {
		return errors.New("command must be an absolute executable path")
	}
	if _, err := doctorConfigClient(entry); err != nil {
		return err
	}
	u := entry.Env["APERTURE_URL"]
	dataDir := entry.Env["APERTURE_DATA_DIR"]
	if !validDoctorEndpoint(u) || !filepath.IsAbs(dataDir) || doctorPrivatePath(dataDir, true) != nil {
		return errors.New("endpoint, absolute data directory or client label is invalid")
	}
	token := entry.Env["APERTURE_TOKEN"]
	if token == "" {
		path := entry.Env["APERTURE_TOKEN_FILE"]
		resolved, err := filepath.EvalSymlinks(path)
		if !filepath.IsAbs(path) || err != nil || doctorPrivatePath(resolved, false) != nil {
			return errors.New("credential source must be an absolute private token file")
		}
		data, err := readClientToken(resolved)
		if err != nil || strings.TrimSpace(string(data)) == "" {
			return errors.New("credential source is missing or empty")
		}
		token = strings.TrimSpace(string(data))
	}
	if strings.TrimSpace(token) == "" || strings.ContainsAny(strings.TrimSpace(token), "\r\n") {
		return errors.New("credential source must contain one nonempty line")
	}
	return nil
}

func doctorConfigCredential(entry doctorServerConfig, dataDir, endpoint string) (string, string) {
	if entry.Env["APERTURE_TOKEN"] != "" {
		return "", "inline credential is validated locally only"
	}
	if strings.TrimRight(entry.Env["APERTURE_URL"], "/") != endpoint {
		return "", "configured endpoint differs from the verified workspace"
	}
	path, err := filepath.EvalSymlinks(entry.Env["APERTURE_TOKEN_FILE"])
	if err != nil {
		return "", "credential is not a workspace token file"
	}
	dir, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return "", "workspace data directory is unavailable"
	}
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	rel, err := filepath.Rel(filepath.Join(dir, "clients"), path)
	underClients := err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
	if path != filepath.Join(dir, "agent-token") && !underClients {
		return "", "credential file is outside this workspace's agent-token and clients directory"
	}
	data, err := readClientToken(path)
	if err != nil {
		return "", "credential file changed after local validation"
	}
	return strings.TrimSpace(string(data)), ""
}

func validDoctorEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1") && u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == ""
}

func doctorTOML(data []byte) (doctorServerConfig, error) {
	entry := doctorServerConfig{Env: map[string]string{}}
	root := newTOMLTable(tomlExplicit)
	current := root
	var section []string
	found := false
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			line = tomlHeaderComment(line)
			array := strings.HasPrefix(line, "[[")
			brackets := 1
			if array {
				brackets = 2
			}
			if !strings.HasSuffix(line, strings.Repeat("]", brackets)) {
				return entry, errors.New("malformed TOML table")
			}
			var err error
			section, err = tomlKey(strings.TrimSpace(line[brackets : len(line)-brackets]))
			if err != nil {
				return entry, err
			}
			if array && len(section) == 1 && section[0] == "mcp_servers" {
				return entry, errors.New("mcp_servers must be a table")
			}
			current, err = declareTOMLTable(root, section, array)
			if err != nil {
				return entry, err
			}
			if len(section) >= 2 && section[0] == "mcp_servers" && section[1] == "aperture" {
				if array {
					return entry, errors.New("aperture must be a table")
				}
				found = true
			}
			continue
		}
		key, value, err := tomlAssignment(line)
		if err != nil {
			return entry, err
		}
		keys, err := tomlKey(key)
		if err != nil {
			return entry, err
		}
		if err := declareTOMLValue(current, keys); err != nil {
			return entry, err
		}
		var parsed any
		for lines := 1; ; lines++ {
			parsed, err = parseTOMLLiteral(value)
			if !errors.Is(err, io.ErrUnexpectedEOF) || !scanner.Scan() {
				break
			}
			if lines >= 256 || len(value) > 64<<10 {
				return entry, errors.New("TOML value exceeds the diagnostic budget")
			}
			value += "\n" + scanner.Text()
		}
		if err != nil {
			return entry, err
		}
		fields := append(append([]string{}, section...), keys...)
		if len(fields) >= 2 && fields[0] == "mcp_servers" && fields[1] == "aperture" {
			found = true
			if err := setDoctorTOML(&entry, fields[2:], parsed); err != nil {
				return entry, err
			}
		} else if len(fields) == 1 && fields[0] == "mcp_servers" {
			if object, ok := parsed.(map[string]any); ok {
				if aperture, ok := object["aperture"]; ok {
					found = true
					if err := setDoctorTOML(&entry, nil, aperture); err != nil {
						return entry, err
					}
				}
			}
		}
	}
	if scanner.Err() != nil {
		return entry, scanner.Err()
	}
	if !found {
		return entry, errDoctorNoEntry
	}
	return entry, nil
}

type tomlTableKind uint8

const (
	tomlImplicit tomlTableKind = iota
	tomlDotted
	tomlExplicit
)

type tomlDefinition interface{ tomlDefinition() }
type tomlTable struct {
	kind   tomlTableKind
	fields map[string]tomlDefinition
}
type tomlTableArray struct{ items []*tomlTable }
type tomlValueDefinition struct{}

func (*tomlTable) tomlDefinition()          {}
func (*tomlTableArray) tomlDefinition()     {}
func (tomlValueDefinition) tomlDefinition() {}
func newTOMLTable(kind tomlTableKind) *tomlTable {
	return &tomlTable{kind: kind, fields: map[string]tomlDefinition{}}
}

func declareTOMLTable(root *tomlTable, keys []string, array bool) (*tomlTable, error) {
	current := root
	for _, key := range keys[:len(keys)-1] {
		switch child := current.fields[key].(type) {
		case nil:
			table := newTOMLTable(tomlImplicit)
			current.fields[key] = table
			current = table
		case *tomlTable:
			current = child
		case *tomlTableArray:
			current = child.items[len(child.items)-1]
		default:
			return nil, errors.New("TOML table redefines a value")
		}
	}
	key := keys[len(keys)-1]
	if array {
		var tables *tomlTableArray
		switch child := current.fields[key].(type) {
		case nil:
			tables = &tomlTableArray{}
			current.fields[key] = tables
		case *tomlTableArray:
			tables = child
		default:
			return nil, errors.New("TOML array table redefines a value or table")
		}
		table := newTOMLTable(tomlExplicit)
		tables.items = append(tables.items, table)
		return table, nil
	}
	switch child := current.fields[key].(type) {
	case nil:
		table := newTOMLTable(tomlExplicit)
		current.fields[key] = table
		return table, nil
	case *tomlTable:
		if child.kind == tomlImplicit {
			child.kind = tomlExplicit
			return child, nil
		}
	}
	return nil, errors.New("TOML table is already defined")
}

func declareTOMLValue(current *tomlTable, keys []string) error {
	for _, key := range keys[:len(keys)-1] {
		switch child := current.fields[key].(type) {
		case nil:
			table := newTOMLTable(tomlDotted)
			current.fields[key] = table
			current = table
		case *tomlTable:
			if child.kind == tomlExplicit {
				return errors.New("dotted key redefines a table")
			}
			child.kind = tomlDotted
			current = child
		default:
			return errors.New("dotted key redefines a value")
		}
	}
	key := keys[len(keys)-1]
	if _, exists := current.fields[key]; exists {
		return errors.New("TOML value is already defined")
	}
	current.fields[key] = tomlValueDefinition{}
	return nil
}

func setDoctorTOML(entry *doctorServerConfig, keys []string, value any) error {
	if len(keys) == 0 {
		object, ok := value.(map[string]any)
		if !ok {
			return errors.New("aperture must be a table")
		}
		for key, value := range object {
			if err := setDoctorTOML(entry, []string{key}, value); err != nil {
				return err
			}
		}
		return nil
	}
	switch keys[0] {
	case "type", "url":
		text, ok := value.(string)
		if len(keys) != 1 || !ok {
			return errors.New("transport fields must be strings")
		}
		if keys[0] == "type" {
			entry.Type = text
		} else {
			entry.URL = text
		}
	case "command":
		text, ok := value.(string)
		if len(keys) != 1 || !ok {
			return errors.New("command must be a string")
		}
		entry.Command = text
	case "args":
		values, ok := value.([]any)
		if len(keys) != 1 || !ok {
			return errors.New("args must be an array")
		}
		entry.Args = nil
		for _, value := range values {
			text, ok := value.(string)
			if !ok {
				return errors.New("args must contain strings")
			}
			entry.Args = append(entry.Args, text)
		}
	case "env":
		if len(keys) == 1 {
			object, ok := value.(map[string]any)
			if !ok {
				return errors.New("env must be a table")
			}
			for key, value := range object {
				if err := setDoctorTOML(entry, []string{"env", key}, value); err != nil {
					return err
				}
			}
		} else {
			text, ok := value.(string)
			if len(keys) != 2 || !ok {
				return errors.New("env must contain literal strings")
			}
			entry.Env[keys[1]] = text
		}
	}
	return nil
}

func tomlHeaderComment(line string) string {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		if quote != 0 {
			if line[i] == '\\' && quote == '"' {
				i++
			} else if line[i] == quote {
				quote = 0
			}
			continue
		}
		if line[i] == '"' || line[i] == '\'' {
			quote = line[i]
		} else if line[i] == '#' {
			return strings.TrimSpace(line[:i])
		}
	}
	return line
}

func tomlAssignment(line string) (string, string, error) {
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		if quote != 0 {
			if line[i] == '\\' && quote == '"' {
				i++
			} else if line[i] == quote {
				quote = 0
			}
			continue
		}
		if line[i] == '"' || line[i] == '\'' {
			quote = line[i]
		} else if line[i] == '=' {
			return strings.TrimSpace(line[:i]), strings.TrimSpace(line[i+1:]), nil
		}
	}
	return "", "", errors.New("malformed TOML assignment")
}

func tomlKey(raw string) ([]string, error) {
	var keys []string
	p := tomlLiteral{raw: raw}
	for {
		p.space()
		if p.pos == len(raw) {
			return nil, errors.New("empty TOML key")
		}
		var key string
		if raw[p.pos] == '"' || raw[p.pos] == '\'' {
			text, err := p.text()
			if err != nil {
				return nil, err
			}
			key = text
		} else {
			start := p.pos
			for p.pos < len(raw) && (raw[p.pos] >= 'a' && raw[p.pos] <= 'z' || raw[p.pos] >= 'A' && raw[p.pos] <= 'Z' || raw[p.pos] >= '0' && raw[p.pos] <= '9' || raw[p.pos] == '_' || raw[p.pos] == '-') {
				p.pos++
			}
			if start == p.pos {
				return nil, errors.New("malformed TOML key")
			}
			key = raw[start:p.pos]
		}
		keys = append(keys, key)
		p.space()
		if p.pos == len(raw) {
			return keys, nil
		}
		if raw[p.pos] != '.' {
			return nil, errors.New("malformed TOML key")
		}
		p.pos++
	}
}

type tomlLiteral struct {
	raw   string
	pos   int
	depth int
}

func parseTOMLLiteral(raw string) (any, error) {
	p := tomlLiteral{raw: raw}
	value, err := p.value()
	if err != nil {
		return nil, err
	}
	p.space()
	if p.pos != len(raw) {
		return nil, errors.New("invalid TOML value")
	}
	return value, nil
}

func (p *tomlLiteral) space() {
	for p.pos < len(p.raw) {
		if strings.ContainsRune(" \t\r\n", rune(p.raw[p.pos])) {
			p.pos++
			continue
		}
		if p.raw[p.pos] == '#' {
			for p.pos < len(p.raw) && p.raw[p.pos] != '\n' {
				p.pos++
			}
			continue
		}
		break
	}
}

func (p *tomlLiteral) text() (string, error) {
	quote := p.raw[p.pos]
	p.pos++
	triple := strings.HasPrefix(p.raw[p.pos:], strings.Repeat(string(quote), 2))
	if triple {
		p.pos += 2
		if p.pos < len(p.raw) && p.raw[p.pos] == '\n' {
			p.pos++
		}
	}
	var text strings.Builder
	for p.pos < len(p.raw) {
		if p.raw[p.pos] == quote {
			if !triple {
				p.pos++
				return text.String(), nil
			}
			if strings.HasPrefix(p.raw[p.pos:], strings.Repeat(string(quote), 3)) {
				p.pos += 3
				return text.String(), nil
			}
		}
		if !triple && (p.raw[p.pos] == '\n' || p.raw[p.pos] == '\r') {
			return "", errors.New("newline in TOML string")
		}
		if quote == '"' && p.raw[p.pos] == '\\' {
			if triple && p.pos+1 < len(p.raw) && strings.ContainsRune(" \t\r\n", rune(p.raw[p.pos+1])) {
				p.pos++
				for p.pos < len(p.raw) && strings.ContainsRune(" \t\r\n", rune(p.raw[p.pos])) {
					p.pos++
				}
				continue
			}
			if p.pos+1 >= len(p.raw) || !strings.ContainsRune("btnfr\"\\uU", rune(p.raw[p.pos+1])) {
				return "", errors.New("invalid TOML escape")
			}
			decoded, _, rest, err := strconv.UnquoteChar(p.raw[p.pos:], '"')
			if err != nil {
				return "", errors.New("invalid TOML escape")
			}
			p.pos = len(p.raw) - len(rest)
			text.WriteRune(decoded)
		} else {
			text.WriteByte(p.raw[p.pos])
			p.pos++
		}
	}
	if triple {
		return "", io.ErrUnexpectedEOF
	}
	return "", errors.New("unterminated TOML string")
}

func (p *tomlLiteral) value() (any, error) {
	if p.depth >= 64 {
		return nil, errors.New("TOML nesting exceeds the diagnostic budget")
	}
	p.depth++
	defer func() { p.depth-- }()
	p.space()
	if p.pos == len(p.raw) {
		return nil, io.ErrUnexpectedEOF
	}
	switch p.raw[p.pos] {
	case '"', '\'':
		return p.text()
	case '[':
		p.pos++
		values := []any{}
		for {
			p.space()
			if p.pos == len(p.raw) {
				return nil, io.ErrUnexpectedEOF
			}
			if p.raw[p.pos] == ']' {
				p.pos++
				return values, nil
			}
			value, err := p.value()
			if err != nil {
				return nil, err
			}
			values = append(values, value)
			p.space()
			if p.pos == len(p.raw) {
				return nil, io.ErrUnexpectedEOF
			}
			if p.raw[p.pos] == ']' {
				p.pos++
				return values, nil
			}
			if p.raw[p.pos] != ',' {
				return nil, errors.New("invalid TOML array")
			}
			p.pos++
		}
	case '{':
		p.pos++
		values := map[string]any{}
		for {
			p.space()
			if p.pos == len(p.raw) {
				return nil, io.ErrUnexpectedEOF
			}
			if p.raw[p.pos] == '}' {
				p.pos++
				return values, nil
			}
			key, _, err := tomlAssignment(p.raw[p.pos:])
			if err != nil {
				return nil, err
			}
			keys, err := tomlKey(key)
			if err != nil || len(keys) != 1 {
				return nil, errors.New("use simple inline TOML keys")
			}
			if _, exists := values[keys[0]]; exists {
				return nil, errors.New("duplicate TOML field")
			}
			p.pos += len(key)
			for p.pos < len(p.raw) && p.raw[p.pos] != '=' {
				p.pos++
			}
			p.pos++
			value, err := p.value()
			if err != nil {
				return nil, err
			}
			values[keys[0]] = value
			p.space()
			if p.pos == len(p.raw) {
				return nil, io.ErrUnexpectedEOF
			}
			if p.raw[p.pos] == '}' {
				p.pos++
				return values, nil
			}
			if p.raw[p.pos] != ',' {
				return nil, errors.New("invalid inline TOML table")
			}
			p.pos++
		}
	}
	start := p.pos
	for p.pos < len(p.raw) && !strings.ContainsRune(",]}#\r\n", rune(p.raw[p.pos])) {
		p.pos++
	}
	raw := strings.TrimSpace(p.raw[start:p.pos])
	if raw == "true" {
		return true, nil
	}
	if raw == "false" {
		return false, nil
	}
	if tomlNumeric.MatchString(raw) {
		number := strings.ReplaceAll(raw, "_", "")
		special := strings.TrimLeft(number, "+-")
		if special != "inf" && special != "nan" {
			integer := strings.HasPrefix(number, "0x") || strings.HasPrefix(number, "0o") || strings.HasPrefix(number, "0b") || !strings.ContainsAny(number, ".eE")
			if integer {
				base := 10
				if strings.HasPrefix(number, "0x") || strings.HasPrefix(number, "0o") || strings.HasPrefix(number, "0b") {
					base = 0
				}
				if _, err := strconv.ParseInt(number, base, 64); err != nil {
					return nil, errors.New("TOML integer exceeds its range")
				}
			} else if _, err := strconv.ParseFloat(number, 64); err != nil {
				return nil, errors.New("TOML float exceeds its range")
			}
		}
		return json.Number(number), nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02", "15:04:05.999999999", "2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999"} {
		if _, err := time.Parse(layout, raw); err == nil {
			return struct{ Date string }{raw}, nil
		}
	}
	return nil, errors.New("invalid TOML literal")
}

var tomlNumeric = regexp.MustCompile(`^(?:[+-]?(?:0|[1-9](?:_?[0-9])*)|0x[0-9A-Fa-f](?:_?[0-9A-Fa-f])*|0o[0-7](?:_?[0-7])*|0b[01](?:_?[01])*|[+-]?(?:0|[1-9](?:_?[0-9])*)(?:\.[0-9](?:_?[0-9])*(?:[eE][+-]?[0-9](?:_?[0-9])*)?|[eE][+-]?[0-9](?:_?[0-9])*)|[+-]?(?:inf|nan))$`)

func doctorJSONC(data []byte) ([]byte, error) {
	cleaned := append([]byte{}, data...)
	quoted := false
	for i := 0; i < len(cleaned); i++ {
		if quoted {
			if cleaned[i] == '\\' {
				i++
			} else if cleaned[i] == '"' {
				quoted = false
			}
			continue
		}
		if cleaned[i] == '"' {
			quoted = true
			continue
		}
		if cleaned[i] != '/' || i+1 == len(cleaned) {
			continue
		}
		if cleaned[i+1] == '/' {
			cleaned[i], cleaned[i+1] = ' ', ' '
			i += 2
			for i < len(cleaned) && cleaned[i] != '\n' {
				cleaned[i] = ' '
				i++
			}
		} else if cleaned[i+1] == '*' {
			cleaned[i], cleaned[i+1] = ' ', ' '
			i += 2
			for i+1 < len(cleaned) && !(cleaned[i] == '*' && cleaned[i+1] == '/') {
				cleaned[i] = ' '
				i++
			}
			if i+1 >= len(cleaned) {
				return nil, errors.New("unterminated JSON comment")
			}
			cleaned[i], cleaned[i+1] = ' ', ' '
			i++
		}
	}
	quoted = false
	for i := 0; i < len(cleaned); i++ {
		if quoted {
			if cleaned[i] == '\\' {
				i++
			} else if cleaned[i] == '"' {
				quoted = false
			}
			continue
		}
		if cleaned[i] == '"' {
			quoted = true
			continue
		}
		if cleaned[i] == ',' {
			j := i + 1
			for j < len(cleaned) && strings.ContainsRune(" \t\r\n", rune(cleaned[j])) {
				j++
			}
			if j < len(cleaned) && (cleaned[j] == ']' || cleaned[j] == '}') {
				cleaned[i] = ' '
			}
		}
	}
	return cleaned, nil
}
