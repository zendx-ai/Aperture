package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"aperture/internal/domain"
	"aperture/internal/proxyrelay"
	"aperture/internal/store"
)

func (w *Workspace) acquireProxyBusy(ctx context.Context, proxyID string) (func(), error) {
	for {
		w.mu.Lock()
		ch := w.proxyBusy[proxyID]
		if ch == nil {
			owned := make(chan struct{})
			w.proxyBusy[proxyID] = owned
			w.mu.Unlock()
			return func() {
				w.mu.Lock()
				if w.proxyBusy[proxyID] == owned {
					delete(w.proxyBusy, proxyID)
					close(owned)
				}
				w.mu.Unlock()
			}, nil
		}
		w.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, asError(ctx.Err())
		}
	}
}

func redactedPasteKey(i int, raw string, ep *domain.ProxyEndpoint) string {
	if ep != nil {
		return ep.Canonical()
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fmt.Sprintf("line-%d", i+1)
	}
	return fmt.Sprintf("line-%d", i+1)
}

func (w *Workspace) pasteProxies(c domain.Command, principal domain.Principal) (domain.CommandData, error) {
	var payload struct {
		Lines      []string `json:"lines"`
		Duplicates string   `json:"duplicates,omitempty"`
	}
	if err := strict(c.Input, &payload); err != nil {
		return domain.CommandData{}, err
	}
	mode := payload.Duplicates
	if mode == "" {
		mode = "skip"
	}

	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		return domain.CommandData{}, e
	} else if retry != nil {
		return w.taskRequestResult(*retry)
	}

	var existing []domain.Proxy
	if err := w.store.List("proxy", &existing); err != nil {
		return domain.CommandData{}, err
	}
	dupMap := make(map[string]string, len(existing))
	for _, p := range existing {
		sec, err := w.store.Secret("proxy", p.ID)
		if err != nil || sec == "" {
			continue
		}
		var ps domain.ProxySecret
		if w.unsealProxySecret(p.ID, sec, &ps) != nil {
			continue
		}
		dk := ps.DupKey
		if dk == "" {
			dk = w.dupKeyFor(p.ProxyEndpoint, ps.Username)
		}
		if _, exists := dupMap[dk]; !exists {
			dupMap[dk] = p.ID
		}
	}

	type pendingProxy struct {
		proxy  domain.Proxy
		sealed string
	}
	var toCreate []pendingProxy
	outcomes := make([]domain.ItemOutcome, 0, len(payload.Lines))
	ts := now()

	for i, line := range payload.Lines {
		ep, user, pass, parseErr := domain.ParseProxyLine(line)
		if parseErr != nil {
			ce := asCodedWorkspaceError(parseErr, "invalid_proxy", 400).(*Error)
			outcomes = append(outcomes, domain.ItemOutcome{
				Index:   i,
				Key:     redactedPasteKey(i, line, nil),
				Status:  "invalid",
				Code:    ce.Code,
				Message: ce.Message,
			})
			continue
		}
		dk := w.dupKeyFor(ep, user)
		if dupID, exists := dupMap[dk]; exists && mode == "skip" {
			outcomes = append(outcomes, domain.ItemOutcome{
				Index:       i,
				Key:         ep.Canonical(),
				Status:      "duplicate",
				DuplicateOf: dupID,
			})
			continue
		}
		id := newID()
		pr := domain.Proxy{
			ID:            id,
			ProxyEndpoint: ep,
			Name:          suffixedName(ep.Host, " proxy"),
			HasUsername:   user != "",
			HasPassword:   pass != "",
			Tags:          []string{},
			Revision:      1,
			CreatedAt:     ts,
			UpdatedAt:     ts,
		}
		ps := domain.ProxySecret{
			V:        2,
			Username: user,
			Password: pass,
			DupKey:   dk,
		}
		sealed, err := w.sealWithAD(ps, "proxy:"+id)
		if err != nil {
			return domain.CommandData{}, err
		}
		toCreate = append(toCreate, pendingProxy{proxy: pr, sealed: sealed})
		if _, exists := dupMap[dk]; !exists {
			dupMap[dk] = id
		}
		outcomes = append(outcomes, domain.ItemOutcome{
			Index:  i,
			Key:    ep.Canonical(),
			Status: "created",
			ID:     id,
		})
	}

	err := w.store.Transaction(func(tx *store.Tx) error {
		for _, item := range toCreate {
			sec := item.sealed
			if e := tx.Set("proxy", item.proxy.ID, item.proxy, &sec); e != nil {
				return e
			}
		}
		return w.saveTaskRequestLocked(tx, c, principal, taskRequest{PasteOutcomes: outcomes})
	})
	if err != nil {
		return domain.CommandData{}, err
	}
	return domain.CommandData{PasteOutcomes: outcomes}, nil
}

func sanitizeProxyNetError(err error, fallback string) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Request timed out."
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "Request timed out."
	}
	var authUnsupported *proxyrelay.AuthUnsupportedError
	if errors.As(err, &authUnsupported) {
		return authUnsupported.MessageValue()
	}
	var authFailed *proxyrelay.AuthFailedError
	if errors.As(err, &authFailed) {
		return authFailed.MessageValue()
	}
	var connErr *proxyrelay.ProxyConnectError
	if errors.As(err, &connErr) {
		return connErr.MessageValue()
	}
	return fallback
}

func parseEchoResponse(body []byte, contentType, ipField, countryField, timezoneField string) (exitIP, country, timezone string, err error) {
	if ipField == "" {
		ipField = "ip"
	}
	if countryField == "" {
		countryField = "loc"
	}
	trimmed := strings.TrimSpace(string(body))
	var rawIP, rawCountry, rawTimezone string
	if strings.Contains(strings.ToLower(contentType), "json") || strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if json.Unmarshal(body, &obj) != nil || obj == nil || domain.CheckConfigFields(body, map[string]json.RawMessage{}) != nil {
			return "", "", "", errors.New("Echo response returned malformed JSON.")
		}
		if v, ok := obj[ipField].(string); ok {
			rawIP = strings.TrimSpace(v)
		}
		if v, ok := obj[countryField].(string); ok {
			rawCountry = strings.TrimSpace(v)
		}
		if timezoneField != "" {
			if rawVal, exists := obj[timezoneField]; exists && rawVal != nil {
				s, ok := rawVal.(string)
				if !ok {
					return "", "", "", errors.New("Echo response timezone field must be a string.")
				}
				rawTimezone = strings.TrimSpace(s)
			}
		}
	} else {
		seen := make(map[string]bool, 3)
		for _, line := range strings.Split(trimmed, "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
			if !ok || k == "" || (k != ipField && k != countryField && k != timezoneField) {
				continue
			}
			if seen[k] {
				return "", "", "", errors.New("Echo response repeated a route field.")
			}
			seen[k] = true
			switch k {
			case ipField:
				rawIP = strings.TrimSpace(v)
			case countryField:
				rawCountry = strings.TrimSpace(v)
			case timezoneField:
				if timezoneField != "" {
					rawTimezone = strings.TrimSpace(v)
				}
			}
		}
	}
	addr, addrErr := netip.ParseAddr(rawIP)
	if addrErr != nil || addr.Zone() != "" {
		return "", "", "", errors.New("Echo response did not include a valid IP address.")
	}
	exitIP = addr.Unmap().String()
	upper := strings.ToUpper(rawCountry)
	if isValidISO2Country(upper) {
		country = upper
	}
	if rawTimezone != "" {
		canon, tzErr := domain.CanonicalTimezone(rawTimezone)
		if tzErr != nil {
			return "", "", "", errors.New("Echo response included an invalid timezone.")
		}
		timezone = canon
	}
	return exitIP, country, timezone, nil
}

func sameEchoSettings(a, b domain.WorkspaceSettings) bool {
	return a.EchoURL == b.EchoURL && a.EchoIPField == b.EchoIPField &&
		a.EchoCountryField == b.EchoCountryField && a.EchoTimezoneField == b.EchoTimezoneField
}

// A controller check is only fresh for the endpoint and echo configuration
// it used. Call with lifecycleMu and the proxy lock held after the request.
func (w *Workspace) commitProxyCheckLocked(id string, settings domain.WorkspaceSettings, check domain.ProxyCheck) (domain.Proxy, domain.WorkspaceSettings, error) {
	current, err := w.settings()
	if err != nil {
		return domain.Proxy{}, current, err
	}
	if sameEchoSettings(settings, current) {
		saved, applied, err := w.saveProxyCheckAndRoutesLocked(id, check.Revision, check)
		if applied || err != nil {
			return saved, current, err
		}
	}
	return domain.Proxy{}, current, fail("proxy_check_changed", "Proxy or echo settings changed during verification. Check the current connection again.", 409)
}

// A launch releases its locks for the network call. A successful observation
// only applies to the profile, proxy revision and policy that requested it.
func sameProxyPolicy(before, after domain.Profile, proxy domain.Proxy, revision int, country string) bool {
	if after.Purging || after.TrashedAt != nil || before.ProxyID == nil || after.ProxyID == nil ||
		*after.ProxyID != *before.ProxyID || proxy.ID != *before.ProxyID || proxy.Revision != revision ||
		after.ExpectedProxyIP != before.ExpectedProxyIP || after.StrictProxy != before.StrictProxy ||
		after.MatchProxyTimezone != before.MatchProxyTimezone || after.MatchProxyLocale != before.MatchProxyLocale {
		return false
	}
	acc := proxy.AcceptedProxyCountry
	return !after.StrictProxy || (acc != nil && acc.Revision == revision && acc.Country == country)
}

func transientProxyCheckError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{"timeout", "timed out", "connection reset", "connection refused", "temporarily unavailable", "eof", "no such host"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// performProxyCheck retries only transient transport failures. A successful
// echo is still validated strictly; redirects, parse errors and malformed
// responses are not retried. The bounded backoff absorbs relay/DNS warmup
// races without turning an invalid credential or policy into a long wait.
func (w *Workspace) performProxyCheck(ctx context.Context, rev int, ep domain.ProxyEndpoint, ps domain.ProxySecret, settings domain.WorkspaceSettings) domain.ProxyCheck {
	started := time.Now()
	const attempts = 3
	var last domain.ProxyCheck
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			delay := time.Duration(attempt*180) * time.Millisecond
			select {
			case <-ctx.Done():
				return last
			case <-time.After(delay):
			}
		}
		check, retry := w.performProxyCheckAttempt(ctx, rev, ep, ps, settings, started)
		last = check
		if check.Error == "" || !retry || ctx.Err() != nil {
			return check
		}
	}
	return last
}

func (w *Workspace) performProxyCheckAttempt(ctx context.Context, rev int, ep domain.ProxyEndpoint, ps domain.ProxySecret, settings domain.WorkspaceSettings, started time.Time) (domain.ProxyCheck, bool) {
	check := domain.ProxyCheck{Revision: rev, CheckedAt: now()}
	tr := proxyrelay.NewTransport(proxyrelay.Upstream{Endpoint: ep, Username: ps.Username, Password: ps.Password})
	defer tr.Close()
	client := tr.NewHTTPClient()
	defer client.CloseIdleConnections()
	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, settings.EchoURL, nil)
	if err != nil {
		check.Error = "Configured echo URL is invalid."
		check.LatencyMS = int(time.Since(started).Milliseconds())
		return check, false
	}
	req.Header.Set("Accept", "text/plain, application/json;q=0.9")
	resp, err := client.Do(req)
	check.LatencyMS = int(time.Since(started).Milliseconds())
	if err != nil {
		check.Error = sanitizeProxyNetError(err, "Proxy echo check could not reach the endpoint.")
		return check, transientProxyCheckError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		check.Error = "Echo endpoint attempted a redirect, which is rejected."
		return check, false
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		check.Error = fmt.Sprintf("Echo endpoint returned HTTP %d.", resp.StatusCode)
		return check, resp.StatusCode >= 500 && resp.StatusCode < 600
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256*1024+1))
	if readErr != nil {
		check.Error = "Echo response could not be read."
		return check, transientProxyCheckError(readErr)
	}
	if len(body) > 256*1024 {
		check.Error = "Echo response exceeded size limit."
		return check, false
	}
	exitIP, country, timezone, parseErr := parseEchoResponse(body, resp.Header.Get("Content-Type"), settings.EchoIPField, settings.EchoCountryField, settings.EchoTimezoneField)
	if parseErr != nil {
		check.Error = parseErr.Error()
		return check, false
	}
	check.ExitIP, check.Country, check.Timezone = exitIP, country, timezone
	check.CheckedAt = now()
	check.LatencyMS = int(time.Since(started).Milliseconds())
	return check, false
}

func (w *Workspace) saveProxyCheckAndRoutesLocked(proxyID string, rev int, check domain.ProxyCheck) (domain.Proxy, bool, error) {
	cur, err := get[domain.Proxy](w.store, "proxy", proxyID, "Proxy not found.")
	if err != nil {
		return domain.Proxy{}, false, err
	}
	if cur.Revision != rev {
		return cur, false, nil
	}
	cur.LastCheck = &check
	cur.UpdatedAt = now()

	// Lock controlMu while reading and updating session rows so concurrent takeover,
	// revocation, or lease transitions cannot be clobbered by a stale session copy.
	w.controlMu.Lock()
	defer w.controlMu.Unlock()

	var updatedSessions []domain.Session
	var hashes []string
	if check.Error == "" {
		sessions, sErr := w.sessions()
		if sErr == nil {
			for _, listed := range sessions {
				if listed.Status == "running" && listed.ProxyID == proxyID && listed.ProxyRevision == rev {
					var live domain.Session
					ok, h, getErr := w.store.Session(listed.ID, &live)
					if ok && getErr == nil && live.Status == "running" && live.ProxyID == proxyID && live.ProxyRevision == rev {
						live.Route = &domain.Route{
							ProxyID:   proxyID,
							Revision:  rev,
							ExitIP:    check.ExitIP,
							Country:   check.Country,
							Timezone:  check.Timezone,
							CheckedAt: check.CheckedAt,
							Stale:     false,
						}
						updatedSessions = append(updatedSessions, live)
						hashes = append(hashes, h)
					}
				}
			}
		}
	}
	err = w.store.Transaction(func(tx *store.Tx) error {
		if e := tx.Set("proxy", proxyID, cur, nil); e != nil {
			return e
		}
		for i, s := range updatedSessions {
			h := hashes[i]
			if e := tx.SaveSession(s.ID, s.ProfileID, s.Status, s, &h); e != nil {
				return e
			}
		}
		return nil
	})
	if err == nil {
		for _, s := range updatedSessions {
			w.publishSession(s)
		}
	}
	return cur, true, err
}

func (w *Workspace) checkProxy(ctx context.Context, proxyID string) (domain.CommandData, error) {
	doneBusy, err := w.acquireProxyBusy(ctx, proxyID)
	if err != nil {
		return domain.CommandData{}, err
	}
	defer doneBusy()

	w.lifecycleMu.Lock()
	proxyMu := w.proxyLock(proxyID)
	proxyMu.Lock()
	pr, ps, err := w.readProxySecret(proxyID)
	settings, settingsErr := w.settings()
	proxyMu.Unlock()
	w.lifecycleMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}
	if settingsErr != nil {
		return domain.CommandData{}, settingsErr
	}

	check := w.performProxyCheck(ctx, pr.Revision, pr.ProxyEndpoint, ps, settings)

	w.lifecycleMu.Lock()
	proxyMu.Lock()
	if err := ctx.Err(); err != nil {
		proxyMu.Unlock()
		w.lifecycleMu.Unlock()
		return domain.CommandData{}, asError(err)
	}
	saved, _, err := w.commitProxyCheckLocked(proxyID, settings, check)
	proxyMu.Unlock()
	w.lifecycleMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}
	var sug *domain.IdentitySuggestions
	if check.Error == "" {
		sug = suggestIdentityForCheck(check.Country, check.Timezone)
	}
	return domain.CommandData{
		Proxy:       new(publicProxy(saved)),
		Suggestions: sug,
	}, nil
}

func isPublicRoutableIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	if addr.Is4() {
		b := addr.As4()
		// Block CGNAT 100.64.0.0/10 and 0.0.0.0/8.
		if b[0] == 100 && b[1] >= 64 && b[1] <= 127 {
			return false
		}
		if b[0] == 0 {
			return false
		}
	}
	return true
}

func safePublicDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" || port == "" {
		return nil, errors.New("invalid target address")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("target address could not be resolved")
	}
	for _, ip := range ips {
		if !isPublicRoutableIP(ip) {
			return nil, errors.New("rotation URL targets a non-public network address")
		}
	}
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, e := netip.ParseAddrPort(address)
			if e != nil || !isPublicRoutableIP(ap.Addr()) {
				return errors.New("rotation URL resolved to non-public address")
			}
			return nil
		},
	}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
}

const rotationUncertain = "rotation_uncertain"

func uncertainRotationError() error {
	return fail(rotationUncertain, "The provider may have received this request. Check the proxy before deciding whether to request another change. This request ID will not run again.", 409)
}

// Reserve the request and invalidate the old route evidence before the
// provider can receive anything. A crash from here on leaves an explicit
// unknown outcome. Never turn a missing completion into permission to resend.
func (w *Workspace) reserveRotation(c domain.Command, principal domain.Principal, revision int, target string) (int, error) {
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	mu := w.proxyLock(c.ProxyID)
	mu.Lock()
	defer mu.Unlock()
	cur, secret, err := w.readProxySecret(c.ProxyID)
	if err != nil {
		return 0, err
	}
	if cur.Revision != revision || secret.ChangeIPURL != target {
		return 0, fail("proxy_changed", "The proxy changed before dispatch. Review the current settings.", 409)
	}
	w.controlMu.Lock()
	defer w.controlMu.Unlock()
	count := 0
	err = w.store.Transaction(func(tx *store.Tx) error {
		var sessions []domain.Session
		if e := tx.Sessions(&sessions); e != nil {
			return e
		}
		var blockers []domain.Blocker
		for _, session := range sessions {
			if reserved(session) && session.ProxyID == c.ProxyID {
				blockers = append(blockers, domain.Blocker{Kind: "session", ID: session.ID, Label: session.ProfileID, Reason: session.Status})
			}
		}
		if len(blockers) > 0 {
			return &Error{Code: "proxy_in_use", Message: "Stop active sessions using this proxy before rotating its IP.", StatusCode: 409, Details: &domain.ValidationDetails{Blockers: blockers}}
		}
		if e := w.saveTaskRequestLocked(tx, c, principal, taskRequest{ProxyID: c.ProxyID, OutcomeCode: rotationUncertain}); e != nil {
			return e
		}
		if cur.LastCheck != nil {
			cur.LastCheck = nil
			cur.UpdatedAt = now()
			if e := tx.Set("proxy", cur.ID, cur, nil); e != nil {
				return e
			}
		}
		for _, session := range sessions {
			if session.Route == nil || session.Route.ProxyID != c.ProxyID || session.Route.Stale {
				continue
			}
			session.Route.Stale = true
			if e := tx.SaveSession(session.ID, session.ProfileID, session.Status, session, nil); e != nil {
				return e
			}
			count++
		}
		return nil
	})
	return count, err
}

func (w *Workspace) rotateProxy(ctx context.Context, c domain.Command, principal domain.Principal) (domain.CommandData, error) {
	method := http.MethodGet
	if len(c.Input) > 0 && string(c.Input) != "null" {
		var payload struct {
			Method string `json:"method,omitempty"`
		}
		if err := strict(c.Input, &payload); err != nil {
			return domain.CommandData{}, err
		}
		if payload.Method == http.MethodPost {
			method = http.MethodPost
		}
	}

	doneBusy, err := w.acquireProxyBusy(ctx, c.ProxyID)
	if err != nil {
		return domain.CommandData{}, err
	}
	defer doneBusy()

	w.lifecycleMu.Lock()
	if retry, e := w.taskRetry(c, principal); e != nil {
		w.lifecycleMu.Unlock()
		return domain.CommandData{}, e
	} else if retry != nil {
		w.lifecycleMu.Unlock()
		if retry.OutcomeCode == rotationUncertain {
			return domain.CommandData{}, uncertainRotationError()
		}
		return w.taskRequestResult(*retry)
	}
	proxyMu := w.proxyLock(c.ProxyID)
	proxyMu.Lock()
	pr, ps, err := w.readProxySecret(c.ProxyID)
	if err == nil && ps.ChangeIPURL == "" {
		err = fail("missing_rotation_url", "Configure a Change-IP URL on this proxy before rotating.", 400)
	}
	proxyMu.Unlock()
	w.lifecycleMu.Unlock()
	if err != nil {
		return domain.CommandData{}, err
	}

	settings, err := w.settings()
	if err != nil {
		return domain.CommandData{}, err
	}
	u, err := url.Parse(ps.ChangeIPURL)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return domain.CommandData{}, fail("invalid_url", "Stored Change-IP URL is invalid.", 400)
	}

	dialFn := w.rotationDial
	if dialFn == nil {
		host := u.Hostname()
		ips, resErr := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if resErr != nil || len(ips) == 0 {
			return domain.CommandData{}, fail("invalid_url", "Change-IP hostname could not be resolved.", 400)
		}
		for _, ip := range ips {
			if !isPublicRoutableIP(ip) {
				return domain.CommandData{}, fail("invalid_url", "Change-IP URL cannot target loopback or private networks.", 400)
			}
		}
		dialFn = func(dialCtx context.Context, network, address string) (net.Conn, error) {
			return safePublicDialContext(dialCtx, network, address)
		}
	}
	tr := &http.Transport{
		Proxy:               nil,
		DialContext:         dialFn,
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	rotCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(rotCtx, method, ps.ChangeIPURL, nil)
	if err != nil {
		return domain.CommandData{}, fail("invalid_url", "Stored Change-IP URL is invalid.", 400)
	}
	if err := rotCtx.Err(); err != nil {
		return domain.CommandData{}, asError(err)
	}
	count, err := w.reserveRotation(c, principal, pr.Revision, ps.ChangeIPURL)
	if err != nil {
		return domain.CommandData{}, err
	}
	w.events.Publish("state", map[string]any{"command": c.Type})
	rotOutcome := domain.RotationOutcome{Method: method, Dispatched: true, RoutesMarkedStale: count}
	resp, reqErr := client.Do(req)
	if reqErr != nil {
		rotOutcome.Error = sanitizeProxyNetError(reqErr, "Rotation request failed.")
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		rotOutcome.StatusCode = resp.StatusCode
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			rotOutcome.Error = "Rotation endpoint attempted a redirect, which is rejected."
		} else if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			rotOutcome.Error = fmt.Sprintf("Rotation endpoint returned HTTP %d.", resp.StatusCode)
		}
	}
	client.CloseIdleConnections()

	check := w.performProxyCheck(ctx, pr.Revision, pr.ProxyEndpoint, ps, settings)
	suggestions := suggestIdentityForCheck(check.Country, check.Timezone)

	w.lifecycleMu.Lock()
	proxyMu.Lock()
	if ctx.Err() != nil {
		// The provider request was already reserved. Keep its durable
		// uncertain result, without publishing a cancelled route check.
		proxyMu.Unlock()
		w.lifecycleMu.Unlock()
		return domain.CommandData{}, uncertainRotationError()
	}
	// A concurrent edit or deletion may have replaced the checked revision.
	// Preserve the original evidence without overwriting the current proxy.
	snapshot := publicProxy(pr)
	snapshot.LastCheck = &check
	snapshot.UpdatedAt = now()
	currentSettings, settingsErr := w.settings()
	echoCurrent := settingsErr == nil && sameEchoSettings(settings, currentSettings)
	err = w.store.Transaction(func(tx *store.Tx) error {
		var current domain.Proxy
		exists, e := tx.Get("proxy", c.ProxyID, &current)
		if e != nil {
			return e
		}
		if exists && current.Revision == pr.Revision && echoCurrent {
			current.LastCheck = &check
			current.UpdatedAt = snapshot.UpdatedAt
			if e = tx.Set("proxy", c.ProxyID, current, nil); e != nil {
				return e
			}
		} else {
			suggestions = nil
		}
		if check.Error != "" {
			suggestions = nil
		}
		return tx.CompleteRequest(requestKey(c, principal), w.requestFingerprint(c),
			taskRequest{ProxyID: c.ProxyID, OutcomeCode: rotationUncertain},
			taskRequest{ProxyID: c.ProxyID, RotationProxy: &snapshot, Rotation: &rotOutcome, Suggestions: suggestions})
	})
	proxyMu.Unlock()
	w.lifecycleMu.Unlock()
	if err != nil {
		return domain.CommandData{}, uncertainRotationError()
	}
	return domain.CommandData{
		Proxy:       &snapshot,
		Rotation:    &rotOutcome,
		Suggestions: suggestions,
	}, nil
}

func (w *Workspace) acceptProxyCountry(proxyID string, raw json.RawMessage, principal domain.Principal) (*domain.Proxy, error) {
	var payload struct {
		Revision int    `json:"revision"`
		Country  string `json:"country"`
	}
	if err := strict(raw, &payload); err != nil {
		return nil, err
	}
	cc := strings.ToUpper(strings.TrimSpace(payload.Country))
	if !isValidISO2Country(cc) {
		return nil, fail("validation_error", "Country must be a valid 2-letter ISO code.", 400)
	}
	w.lifecycleMu.Lock()
	defer w.lifecycleMu.Unlock()
	proxyMu := w.proxyLock(proxyID)
	proxyMu.Lock()
	defer proxyMu.Unlock()

	pr, err := get[domain.Proxy](w.store, "proxy", proxyID, "Proxy not found.")
	if err != nil {
		return nil, err
	}
	if pr.Revision != payload.Revision {
		return nil, fail("revision_mismatch", "Proxy configuration changed; run a new check before accepting this country.", 409)
	}
	if pr.LastCheck == nil || pr.LastCheck.Revision != pr.Revision || pr.LastCheck.Error != "" || !strings.EqualFold(pr.LastCheck.Country, cc) {
		return nil, fail("country_not_observed", "Run a proxy check that successfully observes this exit country on the current revision before accepting it.", 409)
	}
	ts := now()
	pr.AcceptedProxyCountry = &domain.ProxyCountryAcceptance{
		Country:    cc,
		Revision:   pr.Revision,
		AcceptedAt: ts,
		AcceptedBy: principal.ID,
	}
	pr.UpdatedAt = ts
	if err := w.store.Set("proxy", proxyID, pr, nil); err != nil {
		return nil, err
	}
	return new(publicProxy(pr)), nil
}
