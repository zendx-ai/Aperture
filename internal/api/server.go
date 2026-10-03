package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aperture/internal/domain"
)

const Version = "0.1.0"

type Workspace interface {
	State(context.Context) (domain.WorkspaceState, error)
	Execute(context.Context, domain.Command, domain.Principal) (domain.CommandResult, error)
	Preview(context.Context, string) ([]byte, error)
	ArtifactFile(string) (path, name, mime string, err error)
	Close() error
}

type Options struct {
	DataDir    string
	AssetDir   string
	DevOrigin  string
	Token      string
	MCPCommand string
	MCPArgs    []string
	CLIExample string
}

type Server struct {
	workspace Workspace
	options   Options
	token     string
	uiToken   string
	lab       *practiceLab
	http      *http.Server
}

func New(workspace Workspace, options Options) (*Server, error) {
	if workspace == nil {
		return nil, errors.New("workspace is required")
	}
	if options.DataDir == "" {
		options.DataDir = os.Getenv("APERTURE_DATA_DIR")
	}
	if options.DataDir == "" {
		options.DataDir = ".data"
	}
	dataDir, err := filepath.Abs(options.DataDir)
	if err != nil {
		return nil, err
	}
	options.DataDir = dataDir
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dataDir, 0700); err != nil {
		return nil, err
	}
	token, err := loadToken(dataDir, options.Token)
	if err != nil {
		return nil, err
	}
	uiToken, err := randomHex(32)
	if err != nil {
		return nil, err
	}
	lab, err := openPracticeLab(dataDir)
	if err != nil {
		return nil, err
	}
	return &Server{workspace: workspace, options: options, token: token, uiToken: uiToken, lab: lab}, nil
}

func loadToken(dataDir, supplied string) (string, error) {
	if supplied != "" {
		if len(supplied) < 20 {
			return "", errors.New("the local agent token is invalid")
		}
		return supplied, nil
	}
	path := filepath.Join(dataDir, "agent-token")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		value, e := randomHex(32)
		if e != nil {
			return "", e
		}
		file, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(e, os.ErrExist) {
			data, err = os.ReadFile(path)
		} else if e != nil {
			return "", e
		} else {
			_, err = file.WriteString(value)
			closeErr := file.Close()
			if err == nil {
				err = closeErr
			}
			data = []byte(value)
		}
	}
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if len(token) < 20 {
		return "", errors.New("the local agent token is invalid; restore or replace the private token file")
	}
	return token, nil
}

func randomHex(n int) (string, error) {
	data := make([]byte, n)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return hex.EncodeToString(data), nil
}

func randomUUID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	data[6] = (data[6] & 15) | 64
	data[8] = (data[8] & 63) | 128
	h := hex.EncodeToString(data)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serveHTTP) }

func (s *Server) Listen(ctx context.Context, address string) (string, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return "", err
	}
	s.http = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.http.Shutdown(shutdownCtx)
	}()
	go func() { _ = s.http.Serve(listener) }()
	return "http://" + listener.Addr().String(), nil
}

func (s *Server) Close() error {
	if s.http != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = s.http.Shutdown(ctx)
	}
	return s.lab.Close()
}

func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	isLab := r.URL.Path == "/lab" || strings.HasPrefix(r.URL.Path, "/lab/")
	if !allowedHost(r.Host, isLab) {
		writeError(w, 403, "HOST_FORBIDDEN", "Use the local Aperture address.", "")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'self'")
	if isLab {
		s.lab.Handle(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
		hostOrigin := "http://" + r.Host
		if r.TLS != nil {
			hostOrigin = "https://" + r.Host
		}
		if origin := r.Header.Get("Origin"); (origin != "" && origin != hostOrigin && origin != s.options.DevOrigin) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			writeError(w, 403, "ORIGIN_FORBIDDEN", "This website cannot control your local workspace.", "")
			return
		}
		if r.URL.Path == "/api/health" && r.Method == http.MethodGet {
			writeJSON(w, 200, map[string]any{"ok": true, "version": Version})
			return
		}
		if r.URL.Path == "/api/bootstrap" && r.Method == http.MethodGet {
			http.SetCookie(w, &http.Cookie{Name: "aperture_ui", Value: s.uiToken, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 43200, Secure: r.TLS != nil})
			writeJSON(w, 200, map[string]any{"ok": true, "version": Version})
			return
		}
		principal, ok := s.principal(r)
		if !ok {
			writeError(w, 401, "AUTH_REQUIRED", "Open Aperture locally or supply your agent token.", "")
			return
		}
		s.api(w, r, principal)
		return
	}
	s.static(w, r)
}

func allowedHost(raw string, lab bool) bool {
	if raw == "" {
		return false
	}
	u, err := url.Parse("http://" + raw)
	if err != nil || u.User != nil || u.Path != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return true
	}
	return lab && host == "host.docker.internal"
}

var clientName = regexp.MustCompile(`^[\w .:@-]{1,100}$`)

func same(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) principal(r *http.Request) (domain.Principal, bool) {
	if cookie, err := r.Cookie("aperture_ui"); err == nil && same(cookie.Value, s.uiToken) {
		return domain.Principal{Kind: "human", ID: "local-user"}, true
	}
	if authorization := r.Header.Get("Authorization"); strings.HasPrefix(authorization, "Bearer ") && same(strings.TrimPrefix(authorization, "Bearer "), s.token) {
		id := r.Header.Get("X-Aperture-Client")
		if !clientName.MatchString(id) {
			id = "api-client"
		}
		return domain.Principal{Kind: "agent", ID: id}, true
	}
	return domain.Principal{}, false
}

func (s *Server) api(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	path := r.URL.Path
	switch {
	case path == "/api/state" && r.Method == http.MethodGet:
		state, err := s.workspace.State(r.Context())
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		writeJSON(w, 200, state)
	case path == "/api/command" && r.Method == http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		var command domain.Command
		if err := decoder.Decode(&command); err != nil {
			writeError(w, 400, "INVALID_COMMAND", redact(err.Error()), "command")
			return
		}
		if command.Type == "" {
			writeError(w, 400, "INVALID_COMMAND", "Command type is required.", "type")
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			writeError(w, 400, "INVALID_COMMAND", "Supply one JSON command.", "command")
			return
		}
		result, err := s.workspace.Execute(r.Context(), command, principal)
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		writeJSON(w, 200, result)
	case strings.HasPrefix(path, "/api/sessions/") && strings.HasSuffix(path, "/preview.jpg") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/sessions/"), "/preview.jpg")
		if !validPathID(id) {
			writeError(w, 404, "NOT_FOUND", "No such session.", "")
			return
		}
		image, err := s.workspace.Preview(r.Context(), id)
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(image)
	case strings.HasPrefix(path, "/api/artifacts/") && strings.HasSuffix(path, "/file") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/artifacts/"), "/file")
		if !validPathID(id) {
			writeError(w, 404, "NOT_FOUND", "No such artifact.", "")
			return
		}
		filePath, name, mime, err := s.workspace.ArtifactFile(id)
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		file, err := os.Open(filePath)
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Disposition", "inline; filename*=UTF-8''"+url.PathEscape(name))
		w.Header().Set("Content-Type", mime)
		_, _ = io.Copy(w, file)
	case path == "/api/uploads" && r.Method == http.MethodPost:
		s.upload(w, r)
	case path == "/api/connection" && r.Method == http.MethodGet:
		if principal.Kind != "human" {
			writeError(w, 403, "HUMAN_REQUIRED", "Connection setup is available in the local application.", "")
			return
		}
		endpoint := "http://" + r.Host
		mcpCommand := s.options.MCPCommand
		if mcpCommand == "" {
			mcpCommand, _ = os.Executable()
		}
		mcpArgs := s.options.MCPArgs
		if mcpArgs == nil {
			mcpArgs = []string{"mcp"}
		}
		cli := s.options.CLIExample
		if cli == "" {
			cli = mcpCommand + " cli state"
		}
		writeJSON(w, 200, map[string]any{"endpoint": endpoint, "version": Version, "tokenConfigured": true, "mcp": map[string]any{"command": mcpCommand, "args": mcpArgs, "env": map[string]string{"APERTURE_URL": endpoint, "APERTURE_DATA_DIR": s.options.DataDir}}, "examples": map[string]string{"curl": "curl -H \"Authorization: Bearer $APERTURE_TOKEN\" " + endpoint + "/api/state", "cli": cli}})
	case path == "/api/connection/reveal-token" && r.Method == http.MethodPost:
		if principal.Kind != "human" {
			writeError(w, 403, "HUMAN_REQUIRED", "Copy the token from the local application.", "")
			return
		}
		writeJSON(w, 200, map[string]string{"token": s.token})
	default:
		writeError(w, 404, "NOT_FOUND", "No such API route.", "")
	}
}

func validPathID(id string) bool {
	return id != "" && len(id) <= 200 && !strings.ContainsAny(id, "/\\.")
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, (20<<20)+4096)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, 400, "INVALID_UPLOAD", "Choose a file to upload.", "")
		return
	}
	var filePart *multipart.Part
	for {
		part, e := reader.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			writeError(w, 400, "INVALID_UPLOAD", "Could not read the upload.", "")
			return
		}
		if part.FormName() == "file" {
			filePart = part
			break
		}
		_ = part.Close()
	}
	if filePart == nil || filePart.FileName() == "" {
		writeError(w, 400, "INVALID_UPLOAD", "Choose a file to upload.", "")
		return
	}
	id, err := randomUUID()
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	// The browser runtime resolves upload IDs inside this private directory.
	uploadDir := filepath.Join(s.options.DataDir, "uploads")
	if err := os.MkdirAll(uploadDir, 0700); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	target := filepath.Join(uploadDir, id)
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	n, copyErr := io.Copy(file, io.LimitReader(filePart, (20<<20)+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || n > 20<<20 {
		_ = os.Remove(target)
		writeError(w, 400, "INVALID_UPLOAD", "Files must be smaller than 20 MB.", "")
		return
	}
	name := filepath.Base(filePart.FileName())
	if name == "." {
		name = "upload"
	}
	metadata, _ := json.Marshal(map[string]string{"name": name, "mimeType": filePart.Header.Get("Content-Type")})
	if err := os.WriteFile(target+".json", metadata, 0600); err != nil {
		_ = os.Remove(target)
		writeWorkspaceError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"fileId": id, "name": name, "bytes": n})
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	if s.options.AssetDir == "" {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><title>Aperture</title><h1>Aperture is running</h1><p>Build the UI to serve the workspace here.</p>")
		return
	}
	root := filepath.Clean(s.options.AssetDir)
	index := filepath.Join(root, "index.html")
	if _, err := os.Stat(index); err != nil {
		http.NotFound(w, r)
		return
	}
	requested := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
	if rel, err := filepath.Rel(root, requested); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		if info, err := os.Stat(requested); err == nil && !info.IsDir() {
			http.ServeFile(w, r, requested)
			return
		}
	}
	// A missing script, stylesheet or image must report a missing asset. Sending
	// index.html there hides broken packages behind an opaque browser parse error.
	if r.URL.Path != "/" && (strings.HasPrefix(r.URL.Path, "/assets/") || filepath.Ext(r.URL.Path) != "" || !strings.Contains(r.Header.Get("Accept"), "text/html")) {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, index)
}

type codedError interface {
	Error() string
	CodeValue() string
}

func writeWorkspaceError(w http.ResponseWriter, err error) {
	code := "OPERATION_FAILED"
	status := 400
	details := ""
	var withCode interface{ CodeValue() string }
	if errors.As(err, &withCode) {
		code = withCode.CodeValue()
	}
	var withStatus interface{ StatusValue() int }
	if errors.As(err, &withStatus) {
		status = withStatus.StatusValue()
	}
	var withDetails interface{ DetailsValue() string }
	if errors.As(err, &withDetails) {
		details = withDetails.DetailsValue()
	}
	if status < 400 || status > 599 {
		status = 400
	}
	if strings.Contains(code, "NOT_FOUND") || strings.Contains(code, "not_found") {
		status = 404
	}
	writeError(w, status, code, redact(err.Error()), redact(details))
}

var credentialURL = regexp.MustCompile(`(?i)(https?://)[^/@\s]+@`)

func redact(message string) string {
	message = credentialURL.ReplaceAllString(message, "${1}[redacted]@")
	if len(message) > 1600 {
		message = message[:1600]
	}
	return message
}
func writeError(w http.ResponseWriter, status int, code, message, details string) {
	inner := map[string]string{"code": code, "message": message}
	if details != "" {
		inner["details"] = details
	}
	writeJSON(w, status, map[string]any{"error": inner})
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
