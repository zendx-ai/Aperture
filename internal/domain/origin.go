package domain

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// CanonicalOrigin is the shared HTTP origin contract for saved Task scope,
// runtime navigation and captured source checks. Paths and queries are excluded.
func CanonicalOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" {
		return "", fmt.Errorf("provide an HTTP origin without embedded credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("only HTTP origins are supported")
	}
	rawHost := u.Hostname()
	host := canonicalHostname(rawHost)
	if host == "" {
		return "", fmt.Errorf("the origin hostname is invalid")
	}
	// A DNS trailing dot is retained: browser origins distinguish it even
	// though hostname-based website input rules intentionally normalize it away.
	if strings.HasSuffix(rawHost, ".") && !isIPAddress(host) {
		host += "."
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port != "" {
		number, e := strconv.Atoi(port)
		if e != nil || number < 0 || number > 65535 {
			return "", fmt.Errorf("the origin port is invalid")
		}
		port = strconv.Itoa(number)
		if scheme == "http" && number == 80 || scheme == "https" && number == 443 {
			port = ""
		}
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

var authorityCredentials = regexp.MustCompile(`(?i)^(\s*(?:[a-z][a-z\d+.-]*:)?//)[^/?#\\]*@`)

// PublicURL removes authority credentials, including from addresses that
// net/url cannot parse, before a URL reaches public state or diagnostics.
var controlTicketPath = regexp.MustCompile(`/cdp/[A-Za-z0-9_-]{43}(?:/|$)`)

func PublicURL(v string) string {
	// URL userinfo requires a literal @. Most row links have neither
	// userinfo nor the local control ticket path.
	if !strings.Contains(v, "@") && !strings.Contains(v, "/cdp/") {
		return v
	}
	v = controlTicketPath.ReplaceAllString(v, "/cdp/[redacted]/")
	if authorityCredentials.MatchString(v) {
		return authorityCredentials.ReplaceAllString(v, "${1}")
	}
	u, err := url.Parse(v)
	if err != nil || u.User == nil {
		return v
	}
	u.User = nil
	return u.String()
}

var diagnosticURLs = regexp.MustCompile(`(?i)\b[a-z][a-z\d+.-]*://[^\s<>" ]+`)

// RedactText removes URL credentials from public messages and logs.
func RedactText(text string) string {
	return controlTicketPath.ReplaceAllString(diagnosticURLs.ReplaceAllStringFunc(text, PublicURL), "/cdp/[redacted]/")
}
