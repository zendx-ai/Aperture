package domain

import (
	"context"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

var diagnosticURL = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*:)?//[^\s<>"']+`)
var diagnosticHeader = regexp.MustCompile(`(?im)\b(authorization|proxy-authorization|cookie|set-cookie)["']?\s*[:=]\s*([^\r\n]+)`)
var diagnosticAssignment = regexp.MustCompile(`(?i)\b([a-z0-9_-]*(?:password|passwd|pwd|token|secret|api[_-]?key|access[_-]?key|session[_-]?key))["']?\s*[:=]\s*((?:Bearer\s+|Basic\s+)?(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s,;&]+))`)

type DiagnosticRedactor struct {
	mu       sync.RWMutex
	secrets  map[string]bool
	bytes    int
	degraded atomic.Bool
	order    []string
}

func NewDiagnosticRedactor(values ...string) *DiagnosticRedactor {
	r := &DiagnosticRedactor{secrets: map[string]bool{}}
	r.Add(values...)
	return r
}
func (r *DiagnosticRedactor) Add(values ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range values {
		if v == "" || r.secrets[v] {
			continue
		}
		if len(v) > 4096 {
			r.degraded.Store(true)
			continue
		}
		for r.bytes+len(v) > 1<<20 || len(r.order) >= 4096 {
			oldest := r.order[0]
			r.order = r.order[1:]
			r.bytes -= len(oldest)
			delete(r.secrets, oldest)
			r.degraded.Store(true)
		}
		r.bytes += len(v)
		r.secrets[v] = true
		r.order = append(r.order, v)
	}
}
func (r *DiagnosticRedactor) URL(raw string) string {
	return diagnosticSafeURL(r.known(raw))
}
func diagnosticSafeURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[redacted URL]"
	}
	if u.Opaque != "" && raw != "about:blank" {
		return u.Scheme + ":[redacted]"
	}
	// Check the complete decoded path, including protocol-relative links.
	// The free-text URL matcher treats an apostrophe as a quote, but it can
	// legally be part of a username. Reject the entire nested authority.
	if strings.Contains(u.Path, "@") {
		for _, part := range strings.Split(u.Path, "//")[1:] {
			authority, _, _ := strings.Cut(strings.TrimLeft(part, "/"), "/")
			if strings.Contains(authority, "@") {
				return "[redacted URL]"
			}
		}
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	u.RawFragment = ""
	return u.String()
}

func (r *DiagnosticRedactor) known(text string) string { return r.redact(text, false) }
func (r *DiagnosticRedactor) redact(text string, recognized bool) string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	type span struct {
		start, end  int
		replacement string
	}
	matches := []span{}
	for value := range r.secrets {
		for offset := 0; offset < len(text); {
			found := strings.Index(text[offset:], value)
			if found < 0 {
				break
			}
			start := offset + found
			matches = append(matches, span{start, start + len(value), "[redacted]"})
			if len(matches) > 4096 {
				r.degraded.Store(true)
				return "[redacted]"
			}
			offset = start + 1
		}
	}
	if recognized {
		for _, pattern := range []*regexp.Regexp{diagnosticHeader, diagnosticAssignment} {
			for _, match := range pattern.FindAllStringSubmatchIndex(text, 4097) {
				matches = append(matches, span{match[4], match[5], "[redacted]"})
				if len(matches) > 4096 {
					r.degraded.Store(true)
					return "[redacted]"
				}
			}
		}
	}
	if recognized {
		for _, match := range diagnosticURL.FindAllStringIndex(text, 4097) {
			matches = append(matches, span{match[0], match[1], diagnosticSafeURL(text[match[0]:match[1]])})
			if len(matches) > 4096 {
				r.degraded.Store(true)
				return "[redacted]"
			}
		}
	}

	if len(matches) == 0 {
		return text
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].start < matches[j].start })
	merged := []span{matches[0]}
	for _, next := range matches[1:] {
		last := &merged[len(merged)-1]
		if next.start <= last.end {
			last.replacement = "[redacted]"
			if next.end > last.end {
				last.end = next.end
			}
		} else {
			merged = append(merged, next)
		}
	}
	var output strings.Builder
	offset := 0
	for _, match := range merged {
		output.WriteString(text[offset:match.start])
		output.WriteString(match.replacement)
		offset = match.end
	}
	output.WriteString(text[offset:])
	text = output.String()
	return text
}
func (r *DiagnosticRedactor) Text(text string) string {
	return r.redact(text, true)
}

// CaptureAddress uses the same address checks on read, capture and archive
// verification. Decoded paths may contain ordinary Unicode. Check them for
// credentials without treating percent encoding itself as redaction.
func (r *DiagnosticRedactor) CaptureAddress(raw string) (address, decoded string, ok bool) {
	address, err := CaptureURL(raw)
	if err != nil || r.Degraded() || r.URL(raw) != raw || r.Text(raw) != raw {
		return "", "", false
	}
	decoded, err = url.PathUnescape(raw)
	if err != nil || !utf8.ValidString(decoded) || strings.ContainsFunc(decoded, unicode.IsControl) ||
		strings.Contains(strings.ToLower(decoded), "[redacted") || strings.ContainsAny(decoded, "?#\\") ||
		diagnosticHeader.MatchString(decoded) || diagnosticAssignment.MatchString(decoded) ||
		RedactText(decoded) != decoded || r.known(decoded) != decoded || r.Degraded() {
		return "", "", false
	}
	return address, decoded, true
}

// AllowsEvidence checks whether an entire public body can be kept unchanged.
// It never allocates a list of URL replacements or consumes the diagnostic
// preview budget. Large documents cannot disable redaction for other events.
func (r *DiagnosticRedactor) AllowsEvidence(ctx context.Context, text string) bool {
	if ctx.Err() != nil || r.Degraded() || !utf8.ValidString(text) {
		return false
	}
	r.mu.RLock()
	secrets := slices.Clone(r.order)
	r.mu.RUnlock()
	for _, secret := range secrets {
		if ctx.Err() != nil || strings.Contains(text, secret) {
			return false
		}
	}
	// RedactText checks URL userinfo, including an apostrophe that the
	// diagnostic preview treats as a closing quote.
	if diagnosticHeader.MatchString(text) || diagnosticAssignment.MatchString(text) || RedactText(text) != text {
		return false
	}
	for ctx.Err() == nil && !r.Degraded() {
		match := diagnosticURL.FindStringIndex(text)
		if match == nil {
			return true
		}
		address := text[match[0]:match[1]]
		if diagnosticSafeURL(address) != address || PublicURL(address) != address {
			return false
		}
		text = text[match[1]:]
	}
	return false
}

// DiagnosticTextLimit preserves UTF-8 while bounding protocol previews and text.
func DiagnosticTextLimit(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = text[:limit]
	for len(text) > 0 && !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text
}

func (r *DiagnosticRedactor) Degraded() bool { return r.degraded.Load() }
func (r *DiagnosticRedactor) PreviewLimit() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	longest := 0
	for value := range r.secrets {
		longest = max(longest, len(value))
	}
	return 2048 + longest
}
