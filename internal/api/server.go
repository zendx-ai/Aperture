package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"aperture/internal/buildinfo"
	"aperture/internal/domain"
	"aperture/internal/persona"
	"aperture/internal/uploads"
	"aperture/internal/workspace"

	"github.com/google/uuid"
)

type Workspace interface {
	StateFor(context.Context, domain.Principal) (domain.WorkspaceState, error)
	CapacityFor(context.Context, domain.Principal) (domain.WorkspaceCapacity, error)
	Diagnostics(context.Context) (domain.WorkspaceDiagnostics, error)
	RevokeCredential(context.Context, string) error
	Execute(context.Context, domain.Command, domain.Principal) (domain.CommandResult, error)
	Preview(context.Context, string, domain.Principal) ([]byte, error)
	PreviewWithMeta(context.Context, string, domain.Principal, domain.PreviewUse) (domain.PreviewFrame, error)
	ArtifactFile(string) (path, name, mime string, err error)
	ArtifactAuthority(string) (domain.Authority, error)
	SubscribeEvents(lastEventID string, p domain.Principal, authorize func(workspace.WorkspaceEvent, domain.Principal) (workspace.WorkspaceEvent, bool)) *workspace.EventSubscription
	ExternalTicket(context.Context, string, bool, time.Time, func(string) bool) (workspace.ExternalCDPAccess, error)
	EndExternal(context.Context, string, int, string) error
	EndExternalAttachments(context.Context) error
	PrepareArchiveWriter(context.Context, string, string, bool, domain.Principal) (func(io.Writer) error, error)
	ImportArchiveFile(context.Context, string, string, domain.Principal) (*domain.Profile, *domain.Proxy, error)
	OpenScreencast(ctx context.Context, sessionID string, p domain.Principal) (*workspace.ScreencastSession, error)
	Close() error
}

type Options struct {
	DataDir      string
	AssetDir     string
	DockerDir    string
	UISecret     string
	MCPCommand   string
	OpenExternal func(string) error
}

type Server struct {
	speech         *speechService
	cdpMu          sync.Mutex
	cdpCommands    sync.WaitGroup
	cdpConnections map[*cdpConnection]bool
	cdpClosing     bool
	cdpNow         func() time.Time
	sseMu          sync.Mutex
	sseStreams     map[string]int
	sseDone        chan struct{}
	sseCloseOnce   sync.Once
	sseHeartbeat   time.Duration
	workspace      Workspace
	options        Options
	tokens         *tokenManager
	uiToken        string
	uiSecret       string
	lab            *practiceLab
	http           *http.Server
	listener       net.Listener
}

func New(workspace Workspace, options Options) (*Server, error) {
	if workspace == nil {
		return nil, errors.New("workspace is required")
	}
	dataDir, err := filepath.Abs(options.DataDir)
	if err != nil {
		return nil, err
	}
	options.DataDir = dataDir
	if options.MCPCommand == "" {
		options.MCPCommand, _ = os.Executable()
	}
	if err := privateDirectory(dataDir); err != nil {
		return nil, err
	}
	tokens, err := openTokens(dataDir)
	if err != nil {
		return nil, err
	}
	uiToken := randomHex(32)
	// Managed browsers can load this origin, so the human cookie needs a secret
	// only the operator's launch URL carries. Test harnesses may supply one.
	uiSecret := options.UISecret
	if uiSecret == "" {
		uiSecret = randomHex(32)
	} else if !launchSecret.MatchString(uiSecret) {
		return nil, errors.New("APERTURE_UI_SECRET must contain at least 32 letters, digits, '-' or '_'")
	}
	lab, err := openPracticeLab(dataDir)
	if err != nil {
		return nil, err
	}
	return &Server{speech: newSpeechService(), workspace: workspace, options: options, tokens: tokens, uiToken: uiToken, uiSecret: uiSecret, lab: lab, sseStreams: map[string]int{}, sseDone: make(chan struct{})}, nil
}

// LaunchURL opens the trusted UI at endpoint. The fragment carrying the
// bootstrap secret is never sent to servers or in referrers; advertise the
// bare endpoint to API, CLI and MCP clients instead.
func (s *Server) LaunchURL(endpoint string) string {
	return endpoint + "/#bootstrap=" + s.uiSecret
}

func randomHex(n int) string {
	data := make([]byte, n)
	rand.Read(data)
	return hex.EncodeToString(data)
}

func (s *Server) Handler() http.Handler { return http.HandlerFunc(s.serveHTTP) }

func (s *Server) Listen(address string) (string, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return "", err
	}
	s.http = &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second}
	s.listener = listener
	go func() { _ = s.http.Serve(listener) }()
	return "http://" + listener.Addr().String(), nil
}

// StopAccepting closes the listening socket while active requests finish or
// are cancelled by the workspace. Close still drains those requests afterward.
func (s *Server) StopAccepting() error {
	if s.listener == nil {
		return nil
	}
	err := s.listener.Close()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

func (s *Server) Close() error {
	if s.speech != nil && s.speech.planner != nil {
		s.speech.planner.cancel()
	}
	acceptErr := s.StopAccepting()
	s.closeSSEConnections()
	s.closeCDPConnections()
	var shutdownErr error
	if s.http != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		shutdownErr = s.http.Shutdown(ctx)
	}
	return errors.Join(acceptErr, shutdownErr, s.lab.Close())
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
	if r.URL.Path == "/capture-kit" && r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; connect-src 'none'; frame-ancestors 'none'")
		_, _ = w.Write([]byte(persona.CaptureKitHTML()))
		return
	}
	if strings.HasPrefix(r.URL.Path, "/cdp/") {
		s.cdpRoute(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
		hostOrigin := "http://" + r.Host
		if r.TLS != nil {
			hostOrigin = "https://" + r.Host
		}
		if origin := r.Header.Get("Origin"); (origin != "" && origin != hostOrigin) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			writeError(w, 403, "ORIGIN_FORBIDDEN", "This website cannot control your local workspace.", "")
			return
		}
		if r.URL.Path == "/api/health" && r.Method == http.MethodGet {
			writeJSON(w, 200, map[string]any{"ok": true, "version": buildinfo.Current().Version, "build": buildinfo.Current()})
			return
		}
		if r.URL.Path == "/api/bootstrap" && r.Method == http.MethodGet {
			if !same(r.Header.Get("X-Aperture-Bootstrap"), s.uiSecret) {
				writeError(w, 401, "BOOTSTRAP_REQUIRED", "Open Aperture from the desktop app or the address printed by aperture serve.", "")
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "aperture_ui", Value: s.uiToken, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 43200, Secure: r.TLS != nil})
			writeJSON(w, 200, map[string]any{"ok": true, "version": buildinfo.Current().Version, "build": buildinfo.Current()})
			return
		}
		principal, request, done, err := s.principal(r)
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		defer done()
		s.api(w, request, principal)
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

// launchSecret stays literal inside a URL fragment, so no encoding is needed.
var launchSecret = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)

var clientName = regexp.MustCompile(`^[\w .:@-]{1,100}$`)

func same(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) principal(r *http.Request) (domain.Principal, *http.Request, func(), error) {
	if cookie, err := r.Cookie("aperture_ui"); err == nil && same(cookie.Value, s.uiToken) {
		return domain.Principal{Kind: "human", ID: "local-user"}, r, func() {}, nil
	}
	ctx, access, done, err := s.tokens.Authenticate(r.Context(), r.Header.Get("Authorization"))
	if err == nil {
		id := r.Header.Get("X-Aperture-Client")
		if !clientName.MatchString(id) {
			id = "api-client"
		}
		request := r.WithContext(context.WithValue(ctx, tokenContextKey{}, access))
		return domain.Principal{Kind: "agent", ID: id, CredentialID: access.id}, request, done, nil
	}
	return domain.Principal{}, r, func() {}, err
}

func (s *Server) api(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	path := r.URL.Path
	switch {
	case path == "/api/voice" || path == "/api/voice/transcribe" || path == "/api/voice/plan":
		s.voiceRoute(w, r, principal)
	case strings.HasPrefix(path, "/api/connection/tokens"):
		s.tokenRoutes(w, r, principal)
	case path == "/api/diagnostics/preview" || path == "/api/diagnostics/export":
		s.diagnostics(w, r, principal)
	case path == "/api/whoami" && r.Method == http.MethodGet:
		access, ok := r.Context().Value(tokenContextKey{}).(tokenAccess)
		if !ok {
			writeError(w, 403, "TOKEN_REQUIRED", "Supply an agent token to inspect its credential.", "")
			return
		}
		for _, metadata := range s.tokens.List() {
			if metadata.ID == access.id {
				writeJSON(w, 200, domain.CredentialInfo{CredentialID: access.id, Name: metadata.Name, Scope: domain.Scope(access.scope), Client: principal.ID, ClientNote: "client is a caller-supplied label, not a verified identity"})
				return
			}
		}
		writeError(w, 401, "AUTH_REQUIRED", "Supply a current agent token.", "")
	case path == "/api/state/capacity" && r.Method == http.MethodGet:
		capacity, err := s.workspace.CapacityFor(r.Context(), principal)
		if err != nil {
			if err == r.Context().Err() {
				writeInterruptedRead(w)
				return
			}
			writeWorkspaceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"capacity": capacity})
	case path == "/api/state" && r.Method == http.MethodGet:
		state, err := s.workspace.StateFor(r.Context(), principal)
		if err != nil {
			// A client can leave while a read-only transaction is in flight.
			// database/sql may report a closed row or transaction after rollback.
			if r.Context().Err() != nil {
				writeInterruptedRead(w)
				return
			}
			writeWorkspaceError(w, err)
			return
		}
		writeJSON(w, 200, state)
	case path == "/api/events" && r.Method == http.MethodGet:
		s.eventsRoute(w, r, principal)
	case path == "/api/command" && r.Method == http.MethodPost:
		r.Body = http.MaxBytesReader(w, r.Body, domain.MaxCommandBytes)
		var command domain.Command
		err := domain.DecodeStrict(r.Body, &command)
		if err != nil && !errors.Is(err, domain.ErrTrailingJSON) {
			var field interface{ FieldPathValue() string }
			if errors.As(err, &field) {
				writeWorkspaceError(w, err)
				return
			}
			writeError(w, 400, "INVALID_COMMAND", redact(err.Error()), "command")
			return
		}
		if command.Type == "" {
			writeError(w, 400, "INVALID_COMMAND", "Command type is required.", "type")
			return
		}
		if err != nil {
			writeError(w, 400, "INVALID_COMMAND", "Supply one JSON command.", "command")
			return
		}
		authority := domain.CommandAuthorityFor(command)
		if !requireAuthority(w, r, principal, authority) {
			return
		}
		if command.Type == "session.attach" {
			s.cdpMu.Lock()
			if s.cdpClosing {
				s.cdpMu.Unlock()
				writeError(w, 503, "unavailable", "The external-control service is shutting down.", "")
				return
			}
			s.cdpCommands.Add(1)
			s.cdpMu.Unlock()
			defer s.cdpCommands.Done()
		}
		result, err := s.workspace.Execute(r.Context(), command, principal)
		if err != nil {
			// A refreshed list or closed panel can cancel a read. Account lookups
			// can require elevated access even though they change nothing.
			if err == r.Context().Err() && (authority == domain.AuthorityRead || domain.IsAccountLookup(command.Type) || command.Type == "profile.cleanupPlan" || domain.IsOfflineCapture(command.Type)) {
				writeInterruptedRead(w)
				return
			}
			writeWorkspaceError(w, err)
			return
		}
		if a := result.Data.Attachment; a != nil {
			httpScheme, wsScheme := "http://", "ws://"
			if r.TLS != nil {
				httpScheme, wsScheme = "https://", "wss://"
			}
			a.HTTPURL = httpScheme + r.Host + a.HTTPURL
			a.WSURL = wsScheme + r.Host + a.WSURL
		}
		writeJSON(w, 200, result)
	case strings.HasPrefix(path, "/api/sessions/") && strings.HasSuffix(path, "/screencast") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/sessions/"), "/screencast")
		if !validPathID(id) {
			writeError(w, 404, "NOT_FOUND", "No such session.", "")
			return
		}
		s.screencastRoute(w, r, principal, id)
	case strings.HasPrefix(path, "/api/sessions/") && strings.HasSuffix(path, "/preview.jpg") && r.Method == http.MethodGet:
		if !requireScope(w, r, "read") {
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/sessions/"), "/preview.jpg")
		if !validPathID(id) {
			writeError(w, 404, "NOT_FOUND", "No such session.", "")
			return
		}
		var frame domain.PreviewFrame
		var err error
		query := r.URL.Query()
		if query.Get("overview") == "1" {
			if !requireAuthority(w, r, principal, domain.AuthorityHuman) {
				return
			}
			ctx := r.Context()
			if query.Has("page") || query.Has("rev") || query.Has("generation") {
				revision, revErr := strconv.Atoi(query.Get("rev"))
				generation, genErr := strconv.Atoi(query.Get("generation"))
				page := query.Get("page")
				if revErr != nil || revision < 0 || genErr != nil || generation < 1 || !validPathID(page) {
					writeError(w, 400, "validation_error", "Provide the page, revision and session generation together.", "")
					return
				}
				ctx = domain.WithExpectedTarget(ctx, domain.ExpectedTarget{PageID: page, Revision: revision, Generation: generation})
			}
			frame, err = s.workspace.PreviewWithMeta(ctx, id, principal, domain.PreviewForOverview)
		} else if r.URL.Query().Get("pick") == "1" && principal.Kind == "human" {
			frame, err = s.workspace.PreviewWithMeta(r.Context(), id, principal, domain.PreviewForPicker)
			if errors.Is(err, domain.ErrNotImplemented) {
				err = nil
			}
		}
		if frame.Data == nil && err == nil {
			var imageData []byte
			imageData, err = s.workspace.Preview(r.Context(), id, principal)
			frame = domain.PreviewFrame{Data: imageData, MIMEType: "image/jpeg"}
		}
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		image := frame.Data
		contentType := http.DetectContentType(image)
		if !strings.HasPrefix(contentType, "image/") {
			contentType = "image/jpeg"
		}
		w.Header().Set("Content-Type", contentType)
		if frame.PageID != "" {
			w.Header().Set("X-Aperture-Page-Id", frame.PageID)
			if r.URL.Query().Get("overview") == "1" {
				w.Header().Set("X-Aperture-Page-Revision", strconv.Itoa(frame.Revision))
			}
		}
		if frame.DocKey != "" {
			w.Header().Set("X-Aperture-Doc-Key", frame.DocKey)
		}
		if frame.PreviewFrameID != "" {
			w.Header().Set("X-Aperture-Preview-Frame-Id", frame.PreviewFrameID)
		}
		if frame.CSSWidth > 0 {
			w.Header().Set("X-Aperture-Css-Width", strconv.Itoa(frame.CSSWidth))
		}
		if frame.CSSHeight > 0 {
			w.Header().Set("X-Aperture-Css-Height", strconv.Itoa(frame.CSSHeight))
		}
		_, _ = w.Write(image)
	case strings.HasPrefix(path, "/api/artifacts/") && strings.HasSuffix(path, "/file") && r.Method == http.MethodGet:
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/api/artifacts/"), "/file")
		if !validPathID(id) {
			writeError(w, 404, "NOT_FOUND", "No such artifact.", "")
			return
		}
		authority, err := s.workspace.ArtifactAuthority(id)
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		if !requireAuthority(w, r, principal, authority) {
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
		info, err := file.Stat()
		if err != nil {
			writeWorkspaceError(w, err)
			return
		}
		if !info.Mode().IsRegular() {
			writeError(w, 404, "NOT_FOUND", "No such artifact.", "")
			return
		}
		disposition := "inline"
		if mime == "application/gzip" {
			disposition = "attachment"
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("Content-Disposition", disposition+"; filename*=UTF-8''"+url.PathEscape(name))
		w.Header().Set("Content-Type", mime)
		http.ServeContent(w, r, name, info.ModTime(), file)
	case path == "/api/uploads" && r.Method == http.MethodPost:
		if !requireScope(w, r, "run") {
			return
		}
		s.upload(w, r)
	case path == "/api/open-external" && r.Method == http.MethodPost && s.options.OpenExternal != nil:
		if principal.Kind != "human" {
			writeError(w, 403, "HUMAN_REQUIRED", "Open links from the local application.", "")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		var input struct {
			URL string `json:"url"`
		}
		if err := domain.DecodeStrict(r.Body, &input); err != nil {
			writeError(w, 400, "INVALID_URL", "Choose an HTTP or HTTPS link.", "")
			return
		}
		parsed, err := url.Parse(input.URL)
		if err != nil || len(input.URL) > 4096 || parsed == nil || parsed.User != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			writeError(w, 400, "INVALID_URL", "Choose an HTTP or HTTPS link without embedded credentials.", "")
			return
		}
		if err := s.options.OpenExternal(parsed.String()); err != nil {
			writeError(w, 502, "OPEN_FAILED", "The link could not be opened in your browser.", "")
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	case path == "/api/archives" && r.Method == http.MethodPost:
		if !requireAuthority(w, r, principal, domain.AuthorityAdmin) {
			return
		}
		s.importArchive(w, r, principal)
	case strings.HasPrefix(path, "/api/archives/") && r.Method == http.MethodPost:
		id := strings.TrimPrefix(path, "/api/archives/")
		if !validPathID(id) {
			writeError(w, 404, "NOT_FOUND", "No such profile.", "")
			return
		}
		if !requireAuthority(w, r, principal, domain.AuthorityAdmin) {
			return
		}
		s.exportArchive(w, r, id, principal)
	case path == "/api/connection" && r.Method == http.MethodGet:
		if principal.Kind != "human" {
			writeError(w, 403, "HUMAN_REQUIRED", "Connection setup is available in the local application.", "")
			return
		}
		endpoint := "http://" + r.Host
		mcpCommand := s.options.MCPCommand
		examples := connectionCommands(runtime.GOOS, s.options.DataDir, endpoint, mcpCommand, s.options.DockerDir)
		_, tokenConfigured := s.tokens.DefaultSecret()
		writeJSON(w, 200, map[string]any{"endpoint": endpoint, "version": buildinfo.Current().Version, "tokenConfigured": tokenConfigured, "mcp": map[string]any{"command": mcpCommand, "args": []string{"mcp"}, "env": map[string]string{"APERTURE_URL": endpoint, "APERTURE_DATA_DIR": s.options.DataDir}}, "examples": map[string]string{"curl": examples.curl, "cli": examples.cli}, "setup": examples.setup})
	case path == "/api/connection/reveal-token" && r.Method == http.MethodPost:
		if principal.Kind != "human" {
			writeError(w, 403, "HUMAN_REQUIRED", "Copy the token from the local application.", "")
			return
		}
		secret, configured := s.tokens.DefaultSecret()
		if !configured {
			writeError(w, 410, "TOKEN_REVOKED", "Rotate the local agent token to reconnect.", "")
			return
		}
		writeJSON(w, 200, map[string]string{"token": secret})
	default:
		writeError(w, 404, "NOT_FOUND", "No such API route.", "")
	}
}

func validPathID(id string) bool {
	return id != "" && len(id) <= 200 && !strings.ContainsAny(id, "/\\.")
}

func (s *Server) exportArchive(w http.ResponseWriter, r *http.Request, profileID string, principal domain.Principal) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var input struct {
		Passphrase              string `json:"passphrase"`
		IncludeProxyCredentials bool   `json:"includeProxyCredentials,omitempty"`
	}
	if err := domain.DecodeStrict(r.Body, &input); err != nil {
		writeError(w, 400, "INVALID_REQUEST", "Provide a JSON passphrase request.", "")
		return
	}
	writeArchive, err := s.workspace.PrepareArchiveWriter(r.Context(), profileID, input.Passphrase, input.IncludeProxyCredentials, principal)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape("profile-"+profileID+".aperture.zip"))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if err := writeArchive(w); err != nil {
		log.Printf("archive export stream failed: %s", redact(err.Error()))
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) importArchive(w http.ResponseWriter, r *http.Request, principal domain.Principal) {
	const maxArchiveBytes int64 = 2 << 30
	r.Body = http.MaxBytesReader(w, r.Body, maxArchiveBytes+(64<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, 400, "INVALID_ARCHIVE", "Upload a multipart archive file.", "")
		return
	}
	uploadDir := filepath.Join(s.options.DataDir, "uploads")
	if err := os.MkdirAll(uploadDir, 0700); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	tempPath := filepath.Join(uploadDir, ".archive-import-"+uuid.NewString())
	defer func() { _ = os.Remove(tempPath) }()

	var passphrase string
	var hasFile bool
	for {
		part, e := reader.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			writeError(w, 400, "INVALID_ARCHIVE", "Could not read multipart archive stream.", "")
			return
		}
		switch part.FormName() {
		case "passphrase":
			raw, readErr := io.ReadAll(io.LimitReader(part, 1024+1))
			_ = part.Close()
			if readErr != nil || len(raw) < 8 || len(raw) > 1024 {
				writeError(w, 400, "INVALID_ARCHIVE", "Archive passphrase must be 8 to 1024 bytes.", "")
				return
			}
			passphrase = string(raw)
		case "file", "archive":
			if hasFile {
				_ = part.Close()
				writeError(w, 400, "INVALID_ARCHIVE", "Upload a single archive file.", "")
				return
			}
			out, createErr := os.OpenFile(tempPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if createErr != nil {
				_ = part.Close()
				writeWorkspaceError(w, createErr)
				return
			}
			n, copyErr := io.Copy(out, io.LimitReader(part, maxArchiveBytes+1))
			closeErr := out.Close()
			_ = part.Close()
			if copyErr != nil || closeErr != nil || n > maxArchiveBytes {
				writeError(w, 413, "ARCHIVE_TOO_LARGE", "Archive must be at most 2 GiB.", "")
				return
			}
			hasFile = true
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 64<<10))
			_ = part.Close()
		}
	}
	if !hasFile {
		writeError(w, 400, "INVALID_ARCHIVE", "Choose an archive file to import.", "")
		return
	}
	profile, proxy, err := s.workspace.ImportArchiveFile(r.Context(), tempPath, passphrase, principal)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"profile": profile, "proxy": proxy}})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, uploads.MaxBytes+4096)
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
	id := uuid.NewString()
	// The browser runtime resolves upload IDs inside this private directory.
	uploadDir := filepath.Join(s.options.DataDir, "uploads")
	if err := os.MkdirAll(uploadDir, 0700); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	target := filepath.Join(uploadDir, id)
	complete := false
	defer func() {
		if !complete {
			_ = os.Remove(target)
			_ = os.Remove(target + ".json")
		}
	}()
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	digest := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(filePart, uploads.MaxBytes+1))
	closeErr := file.Close()
	if copyErr != nil || closeErr != nil || n > uploads.MaxBytes {
		writeError(w, 400, "INVALID_UPLOAD", "Upload a complete file of at most 20 MiB.", "")
		return
	}
	if _, e := reader.NextPart(); e != io.EOF {
		writeError(w, 400, "INVALID_UPLOAD", "Upload exactly one file in a complete multipart request.", "")
		return
	}
	name := filepath.Base(strings.ReplaceAll(filePart.FileName(), "\\", "/"))
	if name == "." || name == ".." || name == "" {
		name = "upload"
	}
	metadata, _ := json.Marshal(map[string]string{"name": name, "mimeType": filePart.Header.Get("Content-Type")})
	if err := os.WriteFile(target+".json", metadata, 0600); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	complete = true
	writeJSON(w, 200, map[string]any{"fileId": id, "name": name, "bytes": n, "sha256": hex.EncodeToString(digest.Sum(nil))})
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

func writeInterruptedRead(w http.ResponseWriter) {
	writeError(w, http.StatusRequestTimeout, "STATE_INTERRUPTED", "The workspace read was interrupted. Reconnect to refresh.", "")
}

func writeWorkspaceError(w http.ResponseWriter, err error) {
	code := "internal_error"
	status := 500
	message := "An internal error occurred. Inspect the server log."
	var withCode interface{ CodeValue() string }
	if errors.As(err, &withCode) {
		code = withCode.CodeValue()
		status = 400
		message = redact(err.Error())
	} else {
		log.Printf("workspace error: %s", redact(err.Error()))
	}
	var withStatus interface{ StatusValue() int }
	if errors.As(err, &withCode) && errors.As(err, &withStatus) {
		status = withStatus.StatusValue()
	}
	if status < 400 || status > 599 {
		status = 500
	}
	inner := map[string]any{"code": code, "message": message}
	var withStage interface{ StageValue() string }
	if errors.As(err, &withStage) && withStage.StageValue() != "" {
		inner["stage"] = withStage.StageValue()
	}
	details := map[string]any{}
	var field interface{ FieldPathValue() string }
	if errors.As(err, &field) && field.FieldPathValue() != "" {
		details["field"] = field.FieldPathValue()
	}
	var withBlockers interface{ BlockersValue() []domain.Blocker }
	if errors.As(err, &withBlockers) && len(withBlockers.BlockersValue()) > 0 {
		details["blockers"] = withBlockers.BlockersValue()
	}
	var mismatch interface {
		ProxyIPMismatchValue() *domain.ProxyIPMismatch
	}
	if errors.As(err, &mismatch) && mismatch.ProxyIPMismatchValue() != nil {
		details["proxyIpMismatch"] = mismatch.ProxyIPMismatchValue()
	}
	var withHealth interface{ HealthValue() *domain.SessionHealth }
	if errors.As(err, &withHealth) && withHealth.HealthValue() != nil {
		details["health"] = withHealth.HealthValue()
	}
	if len(details) > 0 {
		inner["details"] = details
	}
	var withOperation interface{ OperationIDValue() string }
	if errors.As(err, &withOperation) && withOperation.OperationIDValue() != "" {
		inner["operationId"] = withOperation.OperationIDValue()
	}
	var open interface {
		CopyURLValue() string
		CanStartValue() bool
	}
	if errors.As(err, &open) && open.CopyURLValue() != "" {
		inner["url"] = redact(open.CopyURLValue())
		inner["canStart"] = open.CanStartValue()
	}
	body := map[string]any{"error": inner}
	var errData domain.CommandData
	var hasData bool
	var grant interface{ LeaseValue() *domain.Lease }
	if errors.As(err, &grant) && grant.LeaseValue() != nil {
		errData.Lease = grant.LeaseValue()
		hasData = true
	}
	var batch interface{ BatchValue() *domain.BatchResult }
	if errors.As(err, &batch) && batch.BatchValue() != nil {
		errData.Batch = batch.BatchValue()
		hasData = true
	}
	if hasData {
		body["data"] = errData
	}
	writeJSON(w, status, body)
}

func redact(message string) string {
	return domain.TruncateText(domain.RedactText(message), 1600)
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
