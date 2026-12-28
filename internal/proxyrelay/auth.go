package proxyrelay

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"strings"
	"sync"

	"aperture/internal/domain"
)

type Upstream struct {
	Endpoint  domain.ProxyEndpoint
	Username  string
	Password  string
	TLSConfig *tls.Config
}

func (u Upstream) HasCredentials() bool {
	return u.Username != "" || u.Password != ""
}

type AuthUnsupportedError struct {
	Scheme string
}

func (e *AuthUnsupportedError) Error() string {
	// Keep useful standard labels for local diagnostics. A peer can put
	// arbitrary text, including credentials, in a scheme or algorithm name.
	switch e.Scheme {
	case "NTLM", "Negotiate", "SOCKS5":
		return fmt.Sprintf("Upstream proxy requested unsupported authentication scheme %q.", e.Scheme)
	}
	return e.MessageValue()
}

func (e *AuthUnsupportedError) CodeValue() string { return "proxy_auth_unsupported" }
func (e *AuthUnsupportedError) MessageValue() string {
	return "Upstream proxy requested an unsupported authentication scheme."
}
func (e *AuthUnsupportedError) StatusValue() int { return 400 }

type AuthFailedError struct {
	Message string
}

func (e *AuthFailedError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "Upstream proxy rejected credentials."
}
func (e *AuthFailedError) CodeValue() string    { return "proxy_auth_failed" }
func (e *AuthFailedError) MessageValue() string { return e.Error() }
func (e *AuthFailedError) StatusValue() int     { return 502 }

type ProxyConnectError struct {
	Category string
	Status   int
	Message  string
}

func (e *ProxyConnectError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "Upstream proxy connection failed (" + e.Category + ")."
}
func (e *ProxyConnectError) CodeValue() string    { return "proxy_check_failed" }
func (e *ProxyConnectError) MessageValue() string { return e.Error() }
func (e *ProxyConnectError) StatusValue() int {
	if e.Status >= 400 {
		return e.Status
	}
	return 502
}

type authChallenge struct {
	Scheme string
	Params map[string]string
}

// parseProxyAuthenticate splits comma-separated HTTP auth challenges across one or
// more Proxy-Authenticate headers without splitting on commas inside quoted values.
func parseProxyAuthenticate(headers []string) []authChallenge {
	var out []authChallenge
	for _, h := range headers {
		parts := splitChallenges(h)
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			space := strings.IndexAny(part, " \t")
			if space < 0 {
				out = append(out, authChallenge{Scheme: part})
				continue
			}
			scheme := part[:space]
			rest := strings.TrimSpace(part[space+1:])
			out = append(out, authChallenge{
				Scheme: scheme,
				Params: parseAuthParams(rest),
			})
		}
	}
	return out
}

func splitChallenges(header string) []string {
	var parts []string
	inQuotes := false
	escaped := false
	start := 0
	for i := 0; i < len(header); i++ {
		c := header[i]
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' && inQuotes {
			escaped = true
			continue
		}
		if c == '"' {
			inQuotes = !inQuotes
			continue
		}
		if c == ',' && !inQuotes {
			// A comma separates a new challenge rather than a parameter when the
			// next token before '=' or ',' starts with a scheme name (space before params).
			tail := strings.TrimSpace(header[i+1:])
			if looksLikeNewChallenge(tail) {
				parts = append(parts, header[start:i])
				start = i + 1
			}
		}
	}
	if start < len(header) {
		parts = append(parts, header[start:])
	}
	return parts
}

func looksLikeNewChallenge(s string) bool {
	if s == "" {
		return false
	}
	inQuotes := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuotes = !inQuotes
		case '=':
			if !inQuotes {
				// Token immediately followed by '=' is a parameter key, not a scheme.
				token := strings.TrimSpace(s[:i])
				return strings.ContainsAny(token, " \t")
			}
		case ',':
			if !inQuotes {
				return true
			}
		}
	}
	return true
}

func parseAuthParams(raw string) map[string]string {
	params := map[string]string{}
	i := 0
	for i < len(raw) {
		for i < len(raw) && (raw[i] == ',' || raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= len(raw) {
			break
		}
		eq := strings.IndexByte(raw[i:], '=')
		if eq < 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(raw[i : i+eq]))
		i += eq + 1
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= len(raw) {
			break
		}
		var val string
		if raw[i] == '"' {
			i++
			var b strings.Builder
			for i < len(raw) {
				if raw[i] == '\\' && i+1 < len(raw) {
					b.WriteByte(raw[i+1])
					i += 2
					continue
				}
				if raw[i] == '"' {
					i++
					break
				}
				b.WriteByte(raw[i])
				i++
			}
			val = b.String()
		} else {
			start := i
			for i < len(raw) && raw[i] != ',' {
				i++
			}
			val = strings.TrimSpace(raw[start:i])
		}
		if key != "" {
			params[key] = val
		}
	}
	return params
}

type authCache struct {
	mu              sync.Mutex
	basicReady      bool
	digest          *authChallenge
	digestCounts    map[string]uint32
	digestGenerated bool
}

func (c *authCache) preemptiveHeader(u Upstream, method, digestURI string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !u.HasCredentials() {
		return "", false
	}
	if c.digest != nil {
		hdr, err := c.buildDigestHeaderLocked(u, *c.digest, method, digestURI)
		if err == nil {
			return hdr, true
		}
	}
	if c.basicReady {
		hdr, err := buildBasicHeader(u)
		if err == nil {
			return hdr, true
		}
	}
	return "", false
}

func (c *authCache) markSuccess(scheme string, ch *authChallenge) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if strings.EqualFold(scheme, "basic") {
		c.basicReady = true
	} else if strings.EqualFold(scheme, "digest") && ch != nil {
		copied := authChallenge{Scheme: ch.Scheme, Params: make(map[string]string, len(ch.Params))}
		for k, v := range ch.Params {
			copied.Params[k] = v
		}
		c.digest = &copied
	}
}

func (c *authCache) clearDigest() {
	c.mu.Lock()
	c.digest = nil
	c.mu.Unlock()
}

func (c *authCache) respondChallenge(u Upstream, headers []string, method, digestURI string) (header string, chosenScheme string, chosenChallenge *authChallenge, err error) {
	challenges := parseProxyAuthenticate(headers)
	if len(challenges) == 0 {
		return "", "", nil, &AuthFailedError{Message: "Upstream proxy required authentication without offering a scheme."}
	}
	if !u.HasCredentials() {
		return "", "", nil, &AuthFailedError{Message: "Upstream proxy requires credentials."}
	}

	var sha256Idx, md5Idx, basicIdx = -1, -1, -1
	var firstUnsupported string
	for i, ch := range challenges {
		switch strings.ToLower(ch.Scheme) {
		case "digest":
			alg := strings.ToUpper(ch.Params["algorithm"])
			if strings.EqualFold(ch.Params["userhash"], "true") {
				if firstUnsupported == "" {
					firstUnsupported = "Digest(userhash)"
				}
				continue
			}
			if qop := ch.Params["qop"]; qop != "" && !qopHasAuth(qop) {
				if firstUnsupported == "" {
					firstUnsupported = "Digest(qop=" + qop + ")"
				}
				continue
			}
			switch alg {
			case "SHA-256", "SHA-256-SESS":
				if sha256Idx < 0 {
					sha256Idx = i
				}
			case "", "MD5", "MD5-SESS":
				if md5Idx < 0 {
					md5Idx = i
				}
			default:
				if firstUnsupported == "" {
					firstUnsupported = "Digest(" + ch.Params["algorithm"] + ")"
				}
			}
		case "basic":
			if basicIdx < 0 {
				basicIdx = i
			}
		default:
			if firstUnsupported == "" {
				firstUnsupported = ch.Scheme
			}
		}
	}

	pick := -1
	switch {
	case sha256Idx >= 0:
		pick = sha256Idx
	case md5Idx >= 0:
		pick = md5Idx
	case basicIdx >= 0:
		pick = basicIdx
	}
	if pick < 0 {
		return "", "", nil, &AuthUnsupportedError{Scheme: firstUnsupported}
	}

	ch := challenges[pick]
	if strings.EqualFold(ch.Scheme, "basic") {
		hdr, err := buildBasicHeader(u)
		return hdr, "basic", &ch, err
	}
	c.mu.Lock()
	hdr, err := c.buildDigestHeaderLocked(u, ch, method, digestURI)
	c.mu.Unlock()
	return hdr, "digest", &ch, err
}

func qopHasAuth(qop string) bool {
	for _, item := range strings.Split(qop, ",") {
		if strings.EqualFold(strings.TrimSpace(item), "auth") {
			return true
		}
	}
	return false
}

func buildBasicHeader(u Upstream) (string, error) {
	if strings.Contains(u.Username, ":") {
		return "", &AuthFailedError{Message: "Basic proxy authentication does not support colons in usernames."}
	}
	token := base64.StdEncoding.EncodeToString([]byte(u.Username + ":" + u.Password))
	return "Basic " + token, nil
}

func (c *authCache) buildDigestHeaderLocked(u Upstream, ch authChallenge, method, digestURI string) (string, error) {
	realm := ch.Params["realm"]
	nonce := ch.Params["nonce"]
	if nonce == "" {
		return "", &AuthFailedError{Message: "Upstream Digest challenge omitted nonce."}
	}
	algRaw := ch.Params["algorithm"]
	algUpper := strings.ToUpper(algRaw)
	if algUpper == "" {
		algUpper = "MD5"
	}
	var newHash func() hash.Hash
	var isSess bool
	switch algUpper {
	case "SHA-256":
		newHash = sha256.New
	case "SHA-256-SESS":
		newHash = sha256.New
		isSess = true
	case "MD5":
		newHash = md5.New
	case "MD5-SESS":
		newHash = md5.New
		isSess = true
	default:
		return "", &AuthUnsupportedError{Scheme: "Digest(" + algRaw + ")"}
	}
	digestHex := func(data string) string {
		h := newHash()
		_, _ = h.Write([]byte(data))
		return hex.EncodeToString(h.Sum(nil))
	}

	var rnd [16]byte
	_, _ = rand.Read(rnd[:])
	cnonce := hex.EncodeToString(rnd[:])

	ha1 := digestHex(u.Username + ":" + realm + ":" + u.Password)
	if isSess {
		ha1 = digestHex(ha1 + ":" + nonce + ":" + cnonce)
	}
	ha2 := digestHex(method + ":" + digestURI)

	useQopAuth := qopHasAuth(ch.Params["qop"])
	var ncHex, response string
	if useQopAuth {
		if c.digestCounts == nil {
			c.digestCounts = map[string]uint32{}
		}
		if len(c.digestCounts) >= 1024 {
			clear(c.digestCounts)
		}
		c.digestCounts[nonce]++
		ncHex = fmt.Sprintf("%08x", c.digestCounts[nonce])
		response = digestHex(ha1 + ":" + nonce + ":" + ncHex + ":" + cnonce + ":auth:" + ha2)
	} else {
		response = digestHex(ha1 + ":" + nonce + ":" + ha2)
	}

	var b strings.Builder
	b.WriteString("Digest ")
	writeQuotedParam(&b, "username", u.Username)
	b.WriteString(", ")
	writeQuotedParam(&b, "realm", realm)
	b.WriteString(", ")
	writeQuotedParam(&b, "nonce", nonce)
	b.WriteString(", ")
	writeQuotedParam(&b, "uri", digestURI)
	b.WriteString(", ")
	b.WriteString("algorithm=")
	b.WriteString(algUpper)
	b.WriteString(", ")
	if useQopAuth {
		b.WriteString("qop=auth, ")
		b.WriteString("nc=")
		b.WriteString(ncHex)
		b.WriteString(", ")
		writeQuotedParam(&b, "cnonce", cnonce)
		b.WriteString(", ")
	} else if isSess {
		writeQuotedParam(&b, "cnonce", cnonce)
		b.WriteString(", ")
	}
	if op := ch.Params["opaque"]; op != "" {
		writeQuotedParam(&b, "opaque", op)
		b.WriteString(", ")
	}
	writeQuotedParam(&b, "response", response)
	c.digestGenerated = true
	return b.String(), nil
}

func writeQuotedParam(b *strings.Builder, key, val string) {
	b.WriteString(key)
	b.WriteString(`="`)
	for i := 0; i < len(val); i++ {
		if val[i] == '"' || val[i] == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(val[i])
	}
	b.WriteByte('"')
}
