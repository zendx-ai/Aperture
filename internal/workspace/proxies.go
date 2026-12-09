package workspace

import (
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"

	"aperture/internal/domain"
	"aperture/internal/store"
)

func asCodedWorkspaceError(err error, fallbackCode string, fallbackStatus int) error {
	if err == nil {
		return nil
	}
	var coded interface {
		CodeValue() string
		MessageValue() string
		StatusValue() int
	}
	if errors.As(err, &coded) {
		return fail(coded.CodeValue(), coded.MessageValue(), coded.StatusValue())
	}
	return fail(fallbackCode, err.Error(), fallbackStatus)
}

func validateProxyMetadata(name string, tags []string) (string, []string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || textLength(trimmed) > 100 {
		return "", nil, fail("validation_error", "Proxy name must be 1 to 100 characters.", 400)
	}
	cleanTags := dedup(tags)
	if len(cleanTags) > 30 {
		return "", nil, fail("validation_error", "Too many proxy tags (maximum 30).", 400)
	}
	for _, tag := range cleanTags {
		if strings.TrimSpace(tag) == "" || textLength(tag) > 50 {
			return "", nil, fail("validation_error", "Proxy tags must be 1 to 50 characters.", 400)
		}
	}
	return trimmed, cleanTags, nil
}

func validateChangeIPURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len(trimmed) > 4000 {
		return "", fail("invalid_url", "Change-IP URL exceeds maximum length.", 400)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			return "", fail("invalid_url", "Change-IP URL cannot contain spaces or control characters.", 400)
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fail("invalid_url", "Use an HTTP(S) Change-IP URL without embedded credentials.", 400)
	}
	return u.String(), nil
}

func validateProxyCredentialPair(scheme, user, pass string) error {
	maxUser, maxPass := 500, 2000
	if strings.EqualFold(scheme, "socks5") {
		maxUser, maxPass = 255, 255
	}
	if len(user) > maxUser || len(pass) > maxPass {
		return fail("invalid_proxy", "Proxy credentials exceed the supported limits for this scheme.", 400)
	}
	for _, s := range []string{user, pass} {
		for i := 0; i < len(s); i++ {
			if s[i] < 0x20 || s[i] == 0x7f {
				return fail("invalid_proxy", "Proxy credentials cannot contain control characters.", 400)
			}
		}
	}
	return nil
}

type resolvedProxyInput struct {
	Endpoint          domain.ProxyEndpoint
	Username          string
	Password          string
	ChangeIPURL       string
	ConnectionChanged bool
	ConfigChanged     bool
	MetadataOnly      bool
}

func resolveProxyMutationInput(input domain.ProxyInput, fields map[string]json.RawMessage, existing *domain.Proxy, existingSec *domain.ProxySecret) (resolvedProxyInput, error) {
	var out resolvedProxyInput
	has := func(k string) bool { _, ok := fields[k]; return ok }
	nonNilStr := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.TrimSpace(*p)
	}

	lineVal := nonNilStr(input.Line)
	serverVal := nonNilStr(input.Server)
	hasStruct := has("scheme") || has("host") || has("port")
	if (lineVal != "" && (serverVal != "" || hasStruct)) || (serverVal != "" && hasStruct) {
		return out, fail("validation_error", "Provide line, server, or scheme/host/port — not a mixture.", 400)
	}
	if has("line") && lineVal == "" && existing == nil {
		return out, fail("validation_error", "Proxy line cannot be empty.", 400)
	}
	if has("server") && serverVal == "" && existing == nil {
		return out, fail("validation_error", "Proxy server cannot be empty.", 400)
	}

	var ep domain.ProxyEndpoint
	var lineUser, linePass string
	var endpointSpecified, lineCredsSpecified bool
	switch {
	case lineVal != "":
		parsedEP, u, p, err := domain.ParseProxyLine(lineVal)
		if err != nil {
			return out, asCodedWorkspaceError(err, "invalid_proxy", 400)
		}
		ep = parsedEP
		lineUser, linePass = u, p
		endpointSpecified = true
		lineCredsSpecified = u != "" || p != ""
	case serverVal != "":
		parsedEP, err := domain.ParseProxyServer(serverVal)
		if err != nil {
			return out, asCodedWorkspaceError(err, "invalid_proxy", 400)
		}
		ep = parsedEP
		endpointSpecified = true
	case hasStruct:
		scheme := ""
		host := ""
		if existing != nil {
			scheme = existing.Scheme
			host = existing.Host
		}
		if input.Scheme != nil {
			scheme = strings.TrimSpace(*input.Scheme)
		}
		if input.Host != nil {
			host = strings.TrimSpace(*input.Host)
		}
		if scheme == "" {
			scheme = "http"
		}
		if host == "" {
			return out, fail("invalid_proxy", "Proxy host cannot be empty.", 400)
		}
		port := 0
		if input.Port != nil {
			if *input.Port < 1 || *input.Port > 65535 {
				return out, fail("invalid_proxy", "Proxy port must be between 1 and 65535.", 400)
			}
			port = *input.Port
		} else if existing != nil {
			port = existing.Port
		} else {
			port = domain.DefaultProxyPort(scheme)
		}
		if port < 1 || port > 65535 {
			return out, fail("invalid_proxy", "Proxy port must be between 1 and 65535.", 400)
		}
		formattedHost := host
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			formattedHost = "[" + host + "]"
		}
		parsedEP, err := domain.ParseProxyServer(strings.ToLower(scheme) + "://" + formattedHost + ":" + itoa(port))
		if err != nil {
			return out, asCodedWorkspaceError(err, "invalid_proxy", 400)
		}
		ep = parsedEP
		endpointSpecified = true
	default:
		if existing == nil {
			return out, fail("validation_error", "Provide proxy line, server, or scheme/host/port.", 400)
		}
		ep = existing.ProxyEndpoint
	}

	clearCreds := input.ClearCredentials != nil && *input.ClearCredentials
	userSpecified := has("username")
	passSpecified := has("password")
	if clearCreds && (nonNilStr(input.Username) != "" || (input.Password != nil && *input.Password != "")) {
		return out, fail("validation_error", "Cannot supply credentials with clearCredentials=true.", 400)
	}
	if lineCredsSpecified && (userSpecified && nonNilStr(input.Username) != lineUser || passSpecified && input.Password != nil && *input.Password != linePass) {
		if (input.Username != nil && *input.Username != "") || (input.Password != nil && *input.Password != "") {
			return out, fail("invalid_proxy", "Proxy credentials conflict with embedded line credentials.", 400)
		}
	}

	endpointChanged := existing != nil && ep.Canonical() != existing.ProxyEndpoint.Canonical()
	explicitCredsSpecified := userSpecified || passSpecified

	var user, pass string
	if !endpointChanged && existingSec != nil {
		// Unchanged endpoint retains saved credentials unless replaced or cleared;
		// any scheme/host/port change starts empty to prevent credential redirection.
		user = existingSec.Username
		pass = existingSec.Password
	}

	if clearCreds {
		user, pass = "", ""
	} else if endpointChanged {
		if lineCredsSpecified {
			user, pass = lineUser, linePass
		} else if existingSec != nil && (existingSec.Username != "" || existingSec.Password != "") {
			if !userSpecified || !passSpecified {
				return out, fail("proxy_credentials_required", "Enter complete replacement proxy credentials or clearCredentials when changing the proxy endpoint.", 400)
			}
			user = nonNilStr(input.Username)
			if input.Password != nil {
				pass = *input.Password
			}
		} else if explicitCredsSpecified {
			if userSpecified {
				user = nonNilStr(input.Username)
			}
			if passSpecified && input.Password != nil {
				pass = *input.Password
			}
		}
	} else if lineVal != "" {
		if lineCredsSpecified {
			user, pass = lineUser, linePass
		} else if explicitCredsSpecified {
			if userSpecified {
				user = nonNilStr(input.Username)
			}
			if passSpecified {
				if input.Password == nil {
					pass = ""
				} else {
					pass = *input.Password
				}
			}
		} else if existing == nil {
			user, pass = "", ""
		}
	} else if explicitCredsSpecified {
		if userSpecified {
			user = nonNilStr(input.Username)
		}
		if passSpecified {
			if input.Password == nil {
				pass = ""
			} else {
				pass = *input.Password
			}
		}
	}

	if err := validateProxyCredentialPair(ep.Scheme, user, pass); err != nil {
		return out, err
	}

	changeURL := ""
	if existingSec != nil {
		changeURL = existingSec.ChangeIPURL
	}
	if has("changeIpUrl") {
		if input.ChangeIPURL == nil {
			changeURL = ""
		} else {
			var err error
			changeURL, err = validateChangeIPURL(*input.ChangeIPURL)
			if err != nil {
				return out, err
			}
		}
	}

	out.Endpoint = ep
	out.Username = user
	out.Password = pass
	out.ChangeIPURL = changeURL
	if existing != nil && existingSec != nil {
		credsChanged := user != existingSec.Username || pass != existingSec.Password
		changeURLChanged := changeURL != existingSec.ChangeIPURL
		out.ConnectionChanged = endpointChanged || credsChanged
		out.ConfigChanged = out.ConnectionChanged || changeURLChanged
		out.MetadataOnly = !out.ConfigChanged && !endpointSpecified && !explicitCredsSpecified && !clearCreds && !has("changeIpUrl")
	}
	return out, nil
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func (w *Workspace) listProxies(c domain.Command) (*domain.ProxyPage, error) {
	limit := 100
	if c.Limit != nil {
		limit = *c.Limit
	}
	cursor, err := decodeResourceCursor(c.Cursor, "proxy", "")
	if err != nil {
		return nil, err
	}
	var all []domain.Proxy
	if err := w.store.List("proxy", &all); err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].CreatedAt != all[j].CreatedAt {
			return all[i].CreatedAt > all[j].CreatedAt
		}
		return all[i].ID > all[j].ID
	})
	filtered := make([]domain.Proxy, 0, len(all))
	for _, p := range all {
		if cursor.CreatedAt != "" && (p.CreatedAt > cursor.CreatedAt || (p.CreatedAt == cursor.CreatedAt && p.ID >= cursor.ID)) {
			continue
		}
		filtered = append(filtered, publicProxy(p))
	}
	end := min(limit, len(filtered))
	page := &domain.ProxyPage{
		Items: filtered[:end],
		Total: len(all),
	}
	if page.Items == nil {
		page.Items = []domain.Proxy{}
	}
	if end < len(filtered) {
		last := filtered[end-1]
		page.NextCursor = encodeResourceCursor(resourceCursor{
			Kind:      "proxy",
			CreatedAt: last.CreatedAt,
			ID:        last.ID,
		})
	}
	return page, nil
}

func (w *Workspace) createProxy(c domain.Command, principal domain.Principal) (domain.CommandData, error) {
	var input domain.ProxyInput
	if err := strict(c.Input, &input); err != nil {
		return domain.CommandData{}, err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(c.Input, &fields)

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		return domain.CommandData{}, e
	} else if retry != nil {
		return w.taskRequestResult(*retry)
	}

	resolved, err := resolveProxyMutationInput(input, fields, nil, nil)
	if err != nil {
		return domain.CommandData{}, err
	}
	defaultName := suffixedName(resolved.Endpoint.Host, " proxy")
	if input.Name != nil && strings.TrimSpace(*input.Name) != "" {
		defaultName = *input.Name
	} else if input.Name != nil && strings.TrimSpace(*input.Name) == "" {
		return domain.CommandData{}, fail("validation_error", "Proxy name cannot be empty.", 400)
	}
	name, tags, err := validateProxyMetadata(defaultName, input.Tags)
	if err != nil {
		return domain.CommandData{}, err
	}

	id := newID()
	ts := now()
	pr := domain.Proxy{
		ID:             id,
		ProxyEndpoint:  resolved.Endpoint,
		Name:           name,
		HasUsername:    resolved.Username != "",
		HasPassword:    resolved.Password != "",
		ChangeIPURLSet: resolved.ChangeIPURL != "",
		Tags:           tags,
		Revision:       1,
		CreatedAt:      ts,
		UpdatedAt:      ts,
	}
	ps := domain.ProxySecret{
		V:           2,
		Username:    resolved.Username,
		Password:    resolved.Password,
		ChangeIPURL: resolved.ChangeIPURL,
		DupKey:      w.dupKeyFor(resolved.Endpoint, resolved.Username),
	}
	sealed, err := w.sealWithAD(ps, "proxy:"+id)
	if err != nil {
		return domain.CommandData{}, err
	}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("proxy", id, pr, &sealed); e != nil {
			return e
		}
		return w.saveTaskRequestLocked(tx, c, principal, taskRequest{ProxyID: id})
	})
	if err != nil {
		return domain.CommandData{}, err
	}
	return domain.CommandData{Proxy: new(publicProxy(pr))}, nil
}

func (w *Workspace) updateProxy(id string, raw json.RawMessage) (*domain.Proxy, error) {
	var input domain.ProxyInput
	if err := strict(raw, &input); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	proxyMu := w.proxyLock(id)
	proxyMu.Lock()
	defer proxyMu.Unlock()

	pr, ps, err := w.readProxySecretForUpdate(id, fields)
	if err != nil {
		return nil, err
	}
	resolved, err := resolveProxyMutationInput(input, fields, &pr, &ps)
	if err != nil {
		return nil, err
	}

	name := pr.Name
	if input.Name != nil {
		name = *input.Name
	}
	tags := pr.Tags
	if _, hasTags := fields["tags"]; hasTags {
		tags = input.Tags
	}
	cleanName, cleanTags, err := validateProxyMetadata(name, tags)
	if err != nil {
		return nil, err
	}

	// Refuse connection, credential, or rotation-URL changes while sessions use the proxy.
	if resolved.ConfigChanged {
		sessions, sErr := w.sessions()
		if sErr != nil {
			return nil, sErr
		}
		var blockers []domain.Blocker
		for _, s := range sessions {
			if reserved(s) && s.ProxyID == id {
				blockers = append(blockers, domain.Blocker{
					Kind:   "session",
					ID:     s.ID,
					Label:  s.ProfileID,
					Reason: s.Status,
				})
			}
		}
		if len(blockers) > 0 {
			return nil, &Error{
				Code:       "proxy_in_use",
				Message:    "Stop active sessions using this proxy before editing its connection.",
				StatusCode: 409,
				Details:    &domain.ValidationDetails{Blockers: blockers},
			}
		}
	}

	// Reject changes that violate any assigned profile's engine policy (e.g. worker + authenticated SOCKS5).
	var profiles []domain.Profile
	if err := w.store.List("profile", &profiles); err != nil {
		return nil, err
	}
	var unsupported []domain.Blocker
	hasCreds := resolved.Username != "" || resolved.Password != ""
	for _, p := range profiles {
		if p.ProxyID != nil && *p.ProxyID == id {
			if p.Engine.AcceptsProxy(resolved.Endpoint.Scheme, hasCreds) != nil {
				reason := "proxy_unsupported"
				if p.TrashedAt != nil {
					reason = "trashed_proxy_unsupported"
				}
				unsupported = append(unsupported, domain.Blocker{
					Kind:   "profile",
					ID:     p.ID,
					Label:  p.Name,
					Reason: reason,
				})
			}
		}
	}
	if len(unsupported) > 0 {
		return nil, &Error{
			Code:       "proxy_unsupported",
			Message:    "The fingerprint worker does not support authenticated SOCKS5 proxies assigned to existing profiles.",
			StatusCode: 400,
			Details:    &domain.ValidationDetails{Blockers: unsupported},
		}
	}

	pr.ProxyEndpoint = resolved.Endpoint
	pr.Name = cleanName
	pr.HasUsername = resolved.Username != ""
	pr.HasPassword = resolved.Password != ""
	pr.ChangeIPURLSet = resolved.ChangeIPURL != ""
	pr.Tags = cleanTags
	pr.UpdatedAt = now()
	if resolved.ConnectionChanged {
		pr.Revision++
		pr.LastCheck = nil
		pr.AcceptedProxyCountry = nil
		pr.Legacy = false
	}

	newPS := domain.ProxySecret{
		V:           2,
		Username:    resolved.Username,
		Password:    resolved.Password,
		ChangeIPURL: resolved.ChangeIPURL,
		DupKey:      w.dupKeyFor(resolved.Endpoint, resolved.Username),
	}
	if !resolved.ConnectionChanged && pr.Legacy && ps.Server != "" {
		// Preserve v1 legacy server spelling when only metadata (name/tags/changeIpUrl) changes.
		newPS.V = 1
		newPS.Server = ps.Server
	}
	sealed, err := w.sealWithAD(newPS, "proxy:"+id)
	if err != nil {
		return nil, err
	}
	if err := w.store.Set("proxy", id, pr, &sealed); err != nil {
		return nil, err
	}
	w.mu.Lock()
	delete(w.legacyProxyMismatch, id)
	w.mu.Unlock()
	return new(publicProxy(pr)), nil
}

func (w *Workspace) readProxySecretForUpdate(id string, fields map[string]json.RawMessage) (domain.Proxy, domain.ProxySecret, error) {
	pr, ps, err := w.readProxySecret(id)
	if err == nil {
		return pr, ps, nil
	}
	var wsErr *Error
	if !errors.As(err, &wsErr) || wsErr.Code != "invalid_proxy" {
		return domain.Proxy{}, domain.ProxySecret{}, err
	}
	_, hasLine := fields["line"]
	_, hasServer := fields["server"]
	_, hasHost := fields["host"]
	if !hasLine && !hasServer && !hasHost {
		return domain.Proxy{}, domain.ProxySecret{}, err
	}
	p, getErr := get[domain.Proxy](w.store, "proxy", id, "Proxy not found.")
	if getErr != nil {
		return domain.Proxy{}, domain.ProxySecret{}, getErr
	}
	return p, domain.ProxySecret{}, nil
}

func (w *Workspace) deleteProxy(id string) error {
	w.runMu.Lock()
	w.lifecycleMu.Lock()
	proxyMu := w.proxyLock(id)
	proxyMu.Lock()
	defer proxyMu.Unlock()
	defer w.lifecycleMu.Unlock()

	if _, err := get[domain.Proxy](w.store, "proxy", id, "Proxy not found."); err != nil {
		w.runMu.Unlock()
		return err
	}
	activeRuns, err := w.store.ActiveRuns()
	w.runMu.Unlock()
	if err != nil {
		return err
	}

	var blockers []domain.Blocker
	sessions, err := w.sessions()
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if reserved(s) && s.ProxyID == id {
			blockers = append(blockers, domain.Blocker{
				Kind:   "session",
				ID:     s.ID,
				Label:  s.ProfileID,
				Reason: s.Status,
			})
		}
	}

	refProfiles := map[string]bool{}
	var profiles []domain.Profile
	if err := w.store.List("profile", &profiles); err != nil {
		return err
	}
	for _, p := range profiles {
		if p.ProxyID != nil && *p.ProxyID == id {
			refProfiles[p.ID] = true
			reason := "assigned"
			if p.TrashedAt != nil {
				reason = "trashed"
			}
			blockers = append(blockers, domain.Blocker{
				Kind:   "profile",
				ID:     p.ID,
				Label:  p.Name,
				Reason: reason,
			})
		}
	}

	for _, r := range activeRuns {
		if r.Status.Terminal() {
			continue
		}
		if r.Identity.ProxyID == id || refProfiles[r.Config.ProfileID] {
			blockers = append(blockers, domain.Blocker{
				Kind:   "run",
				ID:     r.ID,
				Label:  r.Name,
				Reason: string(r.Status),
			})
		}
	}

	if len(blockers) > 0 {
		return &Error{
			Code:       "proxy_in_use",
			Message:    "Proxy is referenced by profiles, sessions, templates, or active runs.",
			StatusCode: 409,
			Details:    &domain.ValidationDetails{Blockers: blockers},
		}
	}

	if err := w.store.Remove("proxy", id); err != nil {
		return err
	}
	w.mu.Lock()
	delete(w.legacyProxyMismatch, id)
	w.mu.Unlock()
	return nil
}
