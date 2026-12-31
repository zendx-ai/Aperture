package domain

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// PageLoading is the portable, declarative part of a profile's loading policy.
// A profile never contains local files, response bodies, or executable code.
type PageLoading struct {
	Images         string              `json:"images,omitempty"`
	BlockAnalytics bool                `json:"blockAnalytics,omitempty"`
	BlockMedia     bool                `json:"blockMedia,omitempty"`
	DirectStatic   *DirectStaticPolicy `json:"directStatic,omitempty"`
	Rules          []ResourceRule      `json:"rules,omitempty"`
	Hide           []string            `json:"hide,omitempty"`
	OverrideOrigin string              `json:"overrideOrigin,omitempty"`
}

// DirectStaticPolicy configures opt-in host-direct fetching for static GET
// resources on proxied sessions, bypassing the assigned proxy so slow exits
// do not stall images, fonts, stylesheets or media. Off by default because
// asset servers/CDNs observe the host IP rather than the proxy IP.
type DirectStaticPolicy struct {
	Enabled   bool     `json:"enabled"`
	Resources []string `json:"resources,omitempty"`
	Hosts     []string `json:"hosts,omitempty"`
}

type ResourceRule struct {
	Site     *string `json:"site,omitempty"`
	Action   string  `json:"action"`
	Resource string  `json:"resource"`
	Pattern  string  `json:"pattern"`
}

type LoadingPreview struct {
	PageLoading *PageLoading `json:"pageLoading"`
	Site        string       `json:"site,omitempty"`
	URL         string       `json:"url"`
	Resource    string       `json:"resource"`
}
type LoadingDecision struct {
	Action string `json:"action"`
	Rule   int    `json:"rule,omitempty"`
}

type resourceMatch struct {
	action, resource, origin, suffix, site string
	path                                   *regexp.Regexp
}

// LoadingPolicy is immutable during a session. Nil is ordinary browsing.
type LoadingPolicy struct {
	images            string
	media             bool
	analytics         bool
	directEnabled     bool
	directResources   map[string]bool
	directExactHosts  map[string]bool
	directSuffixHosts []string
	rules             []resourceMatch
	scoped            bool
}

var selectorPart = regexp.MustCompile("^(?:[a-zA-Z][a-zA-Z0-9-]*)?(?:[.#][a-zA-Z_][a-zA-Z0-9_-]*|\\[data-[a-zA-Z][a-zA-Z0-9_-]*\\])+$")
var pathPattern = regexp.MustCompile("^/[a-zA-Z0-9._,~:/%+=*-]*$")

func validResource(kind string) bool {
	switch kind {
	case "image", "media", "script", "stylesheet", "font", "xhr", "fetch", "other":
		return true
	}
	return false
}

func loadingSite(raw string) (string, error) {
	origin, err := CanonicalOrigin(raw)
	if err != nil || len(origin) > 260 || strings.TrimSuffix(raw, "/") != origin {
		return "", fmt.Errorf("use an exact HTTP or HTTPS website origin without a path, query or credentials")
	}
	return origin, nil
}

func (r resourceMatch) matchesType(resource string) bool {
	return validResource(resource) && (r.resource == "any" || r.resource == resourceGroup(resource))
}

// Chrome reports fetch() as XHR at interception time on some releases.
// Treat both as one category in the policy, network path and dry run.
func resourceGroup(kind string) string {
	if kind == "xhr" {
		return "fetch"
	}
	return kind
}

func compileResource(rule ResourceRule) (resourceMatch, error) {
	m := resourceMatch{resource: resourceGroup(rule.Resource), action: rule.Action}
	if (!validResource(rule.Resource) && rule.Resource != "any") || (rule.Action != "block" && rule.Action != "allow") {
		return m, fmt.Errorf("choose a supported resource and either allow or block")
	}
	if rule.Site != nil {
		origin, err := loadingSite(*rule.Site)
		if err != nil {
			return m, err
		}
		m.site = origin
	}
	if rule.Pattern == "*" {
		return m, nil
	}
	bad := func() (resourceMatch, error) {
		return resourceMatch{}, fmt.Errorf("use an HTTP(S) host and path, without credentials, query or fragment")
	}
	if len(rule.Pattern) > 320 || strings.ContainsAny(rule.Pattern, "?#@\\ \t\r\n") || PublicURL(rule.Pattern) != rule.Pattern {
		return bad()
	}
	scheme, rest, ok := strings.Cut(rule.Pattern, "://")
	if !ok || (scheme != "http" && scheme != "https") {
		return bad()
	}
	host, path, ok := strings.Cut(rest, "/")
	if !ok || host == "" || strings.HasSuffix(host, ":") {
		return bad()
	}
	path = "/" + path
	if !pathPattern.MatchString(path) || strings.Count(path, "*") > 8 {
		return bad()
	}
	if _, err := url.PathUnescape(path); err != nil {
		return bad()
	}
	if host == "*" {
		m.origin = scheme + "://"
	} else {
		suffix := strings.HasPrefix(host, "*.")
		host = strings.TrimPrefix(host, "*.")
		if strings.ContainsAny(host, "*%") {
			return bad()
		}
		origin, err := CanonicalOrigin(scheme + "://" + host)
		if err != nil {
			return bad()
		}
		if suffix {
			u, _ := url.Parse(origin)
			if isIPAddress(u.Hostname()) || !strings.Contains(u.Hostname(), ".") {
				return bad()
			}
			m.origin = scheme + "://"
			m.suffix = "." + u.Host
		} else {
			m.origin = origin
		}
	}
	parts := strings.Split(path, "*")
	for i, s := range parts {
		parts[i] = regexp.QuoteMeta(s)
	}
	m.path = regexp.MustCompile("^" + strings.Join(parts, ".*") + "$")
	return m, nil
}

// MinimalSSRPageLoading is a warm-session rendering policy for server-rendered
// pages: keep document/XHR/fetch data, block scripts, stylesheets, fonts,
// images and media. Apply it after warming any challenge, because challenge
// scripts and images are intentionally excluded from this preset.
func MinimalSSRPageLoading() *PageLoading {
	return &PageLoading{
		Images: "placeholder", BlockMedia: true, BlockAnalytics: true,
		Rules: []ResourceRule{
			{Action: "block", Resource: "script", Pattern: "*"},
			{Action: "block", Resource: "stylesheet", Pattern: "*"},
			{Action: "block", Resource: "font", Pattern: "*"},
		},
	}
}

// DefaultDirectStaticResources returns the default resource types eligible
// for opt-in direct-static proxy bypass.
func DefaultDirectStaticResources() []string {
	return []string{"image", "media", "font", "stylesheet"}
}

func validDirectStaticResource(kind string) bool {
	switch kind {
	case "image", "media", "font", "stylesheet", "script":
		return true
	}
	return false
}

// DirectStaticPageLoading enables opt-in direct-static proxy bypass for
// images, media, fonts and stylesheets while keeping documents, XHR/fetch,
// WebSockets and cookies on the assigned proxy.
func DirectStaticPageLoading() *PageLoading {
	return &PageLoading{
		DirectStatic: &DirectStaticPolicy{
			Enabled:   true,
			Resources: DefaultDirectStaticResources(),
		},
	}
}

// PageLoadingPreset resolves a named PageLoading preset.
func PageLoadingPreset(name string) (*PageLoading, bool) {
	switch name {
	case "minimal-ssr":
		return MinimalSSRPageLoading(), true
	case "direct-static":
		return DirectStaticPageLoading(), true
	default:
		return nil, false
	}
}

// HasDirectStatic reports whether opt-in direct-static proxy bypass is enabled.
func (p *PageLoading) HasDirectStatic() bool {
	return p != nil && p.DirectStatic != nil && p.DirectStatic.Enabled
}

func compileDirectStatic(ds *DirectStaticPolicy, out *LoadingPolicy) error {
	if ds == nil {
		return nil
	}
	if len(ds.Resources) > 5 {
		return fmt.Errorf("directStatic.resources supports at most 5 entries")
	}
	resources := make(map[string]bool, max(len(ds.Resources), 4))
	for i, kind := range ds.Resources {
		if !validDirectStaticResource(kind) {
			return fmt.Errorf("directStatic.resources[%d] must be one of image, media, font, stylesheet or script", i)
		}
		if resources[kind] {
			return fmt.Errorf("directStatic.resources contains duplicate entry %q", kind)
		}
		resources[kind] = true
	}
	if len(ds.Hosts) > 32 {
		return fmt.Errorf("directStatic.hosts supports at most 32 entries")
	}
	exactHosts := map[string]bool{}
	seenSuffix := map[string]bool{}
	var suffixHosts []string
	for i, raw := range ds.Hosts {
		if raw == "" || len(raw) > 255 || strings.ContainsAny(raw, " \t\r\n/?#@\\:") {
			return fmt.Errorf("directStatic.hosts[%d] must be a bare hostname or *.domain suffix without scheme, port, path or credentials", i)
		}
		host := strings.ToLower(strings.TrimSuffix(raw, "."))
		if host == "" {
			return fmt.Errorf("directStatic.hosts[%d] must not be empty", i)
		}
		if strings.HasPrefix(host, "*.") {
			suffix := strings.TrimPrefix(host, "*.")
			if suffix == "" || strings.Contains(suffix, "*") || isIPAddress(suffix) || !strings.Contains(suffix, ".") {
				return fmt.Errorf("directStatic.hosts[%d] wildcard suffix must be like *.example.org", i)
			}
			origin, err := CanonicalOrigin("https://" + suffix)
			if err != nil {
				return fmt.Errorf("directStatic.hosts[%d] is not a valid hostname suffix", i)
			}
			u, _ := url.Parse(origin)
			if u.Port() != "" || u.Hostname() != suffix {
				return fmt.Errorf("directStatic.hosts[%d] must not include a port or invalid characters", i)
			}
			key := "." + u.Hostname()
			if !seenSuffix[key] {
				seenSuffix[key] = true
				suffixHosts = append(suffixHosts, key)
			}
			continue
		}
		if strings.Contains(host, "*") {
			return fmt.Errorf("directStatic.hosts[%d] must be an exact hostname or *.domain suffix", i)
		}
		origin, err := CanonicalOrigin("https://" + host)
		if err != nil {
			return fmt.Errorf("directStatic.hosts[%d] is not a valid hostname", i)
		}
		u, _ := url.Parse(origin)
		if u.Port() != "" {
			return fmt.Errorf("directStatic.hosts[%d] must not include a port", i)
		}
		exactHosts[u.Hostname()] = true
	}
	if ds.Enabled {
		if len(resources) == 0 {
			for _, kind := range DefaultDirectStaticResources() {
				resources[kind] = true
			}
		}
		out.directEnabled = true
		out.directResources = resources
		out.directExactHosts = exactHosts
		out.directSuffixHosts = suffixHosts
	}
	return nil
}

func (p *PageLoading) Compile() (*LoadingPolicy, error) {
	if p == nil {
		return nil, nil
	}
	switch p.Images {
	case "", "load", "placeholder", "block":
	default:
		return nil, fmt.Errorf("choose load, placeholder or block for images")
	}
	if len(p.Rules) > 24 || len(p.Hide) > 16 {
		return nil, fmt.Errorf("use at most 24 request rules and 16 hidden selectors")
	}
	if p.OverrideOrigin != "" {
		origin, err := CanonicalOrigin(p.OverrideOrigin)
		if err != nil || origin != p.OverrideOrigin || len(origin) > 260 {
			return nil, fmt.Errorf("use one exact test origin, without a path, query or credentials")
		}
		u, _ := url.Parse(origin)
		if u.Scheme != "https" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1" {
			return nil, fmt.Errorf("use HTTPS or a loopback address for local testing")
		}
	}
	for i, selector := range p.Hide {
		if len(selector) > 140 || !selectorPart.MatchString(selector) {
			return nil, fmt.Errorf("hidden selector %d must be a simple class, ID or data attribute, optionally with a tag", i+1)
		}
	}
	out := &LoadingPolicy{images: p.Images, media: p.BlockMedia, analytics: p.BlockAnalytics}
	if err := compileDirectStatic(p.DirectStatic, out); err != nil {
		return nil, err
	}
	for i, rule := range p.Rules {
		compiled, err := compileResource(rule)
		if err != nil {
			return nil, fmt.Errorf("request rule %d: %w", i+1, err)
		}
		out.rules = append(out.rules, compiled)
		out.scoped = out.scoped || compiled.site != ""
	}
	if p.Normal() {
		return nil, nil
	}
	return out, nil
}

func (p *PageLoading) Normal() bool {
	if p == nil {
		return true
	}
	directNormal := p.DirectStatic == nil || (!p.DirectStatic.Enabled && len(p.DirectStatic.Resources) == 0 && len(p.DirectStatic.Hosts) == 0)
	return (p.Images == "" || p.Images == "load") && !p.BlockMedia && !p.BlockAnalytics && directNormal && len(p.Rules) == 0 && len(p.Hide) == 0 && p.OverrideOrigin == ""
}

func (p *LoadingPolicy) Filters(resource string) bool {
	return p.FiltersForSession(resource, true)
}

func (p *LoadingPolicy) FiltersForSession(resource string, proxied bool) bool {
	if p == nil {
		return false
	}
	if p.analytics && validResource(resource) {
		return true
	}
	if resource == "image" && (p.images == "placeholder" || p.images == "block") || resource == "media" && p.media {
		return true
	}
	if proxied && p.directEnabled && p.directResources[resourceGroup(resource)] {
		return true
	}
	for _, r := range p.rules {
		if r.matchesType(resource) && r.action == "block" {
			return true
		}
	}
	return false
}

// AllowsDirectStaticHost reports whether rawHost is permitted for direct-static
// fetching under the compiled policy. An empty allowlist allows all public hosts.
func (p *LoadingPolicy) AllowsDirectStaticHost(rawHost string) bool {
	if p == nil || !p.directEnabled {
		return false
	}
	if len(p.directExactHosts) == 0 && len(p.directSuffixHosts) == 0 {
		return true
	}
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rawHost), "."))
	if p.directExactHosts[h] {
		return true
	}
	for _, suffix := range p.directSuffixHosts {
		if strings.HasSuffix(h, suffix) && len(h) > len(suffix) {
			return true
		}
	}
	return false
}

func (p *LoadingPolicy) HasDirectStatic() bool {
	return p != nil && p.directEnabled
}

func (p *LoadingPolicy) NeedsSite() bool { return p != nil && p.scoped }

// site is the committed top-level website, not the resource's host or referrer.
func (p *LoadingPolicy) Decide(resource, method, raw, site string) LoadingDecision {
	allow := LoadingDecision{Action: "allow"}
	if p == nil || method != "GET" || !validResource(resource) {
		return allow
	}
	resource = resourceGroup(resource)
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return allow
	}
	if len(p.rules) > 0 {
		u.User = nil
		origin, err := CanonicalOrigin(u.Scheme + "://" + u.Host)
		if err != nil {
			return allow
		}
		path := u.EscapedPath()
		if path == "" {
			path = "/"
		}
		for i, r := range p.rules {
			if !r.matchesType(resource) || r.site != "" && r.site != site {
				continue
			}
			if r.path != nil {
				if strings.HasSuffix(r.origin, "://") {
					if !strings.HasPrefix(origin, r.origin) || !strings.HasSuffix(origin, r.suffix) {
						continue
					}
				} else if origin != r.origin {
					continue
				}
				if !r.path.MatchString(path) {
					continue
				}
			}
			return LoadingDecision{Action: r.action, Rule: i + 1}
		}
	}
	if p.analytics && commonAnalyticsHost(u.Hostname()) {
		return LoadingDecision{Action: "block"}
	}
	if resource == "image" && (p.images == "placeholder" || p.images == "block") {
		return LoadingDecision{Action: p.images}
	}
	if resource == "media" && p.media {
		return LoadingDecision{Action: "block"}
	}
	if p.directEnabled && p.directResources[resource] && p.AllowsDirectStaticHost(u.Hostname()) {
		return LoadingDecision{Action: "direct"}
	}
	return allow
}

func (s LoadingPreview) Preview() (*LoadingDecision, error) {
	policy, err := s.PageLoading.Compile()
	if err != nil {
		return nil, err
	}
	if _, err := CanonicalOrigin(s.URL); err != nil || len(s.URL) > 8192 || (!validResource(s.Resource) && s.Resource != "document") {
		return nil, fmt.Errorf("choose a valid HTTP(S) URL and resource type")
	}
	var site string
	if s.Site != "" || policy.NeedsSite() {
		site, err = loadingSite(s.Site)
		if err != nil {
			return nil, err
		}
	}
	decision := policy.Decide(s.Resource, "GET", s.URL, site)
	return &decision, nil
}

// A deliberately small set of dedicated collection domains. Explicit user
// rules take precedence. Never match arbitrary paths or ordinary page hosts.
func commonAnalyticsHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, domain := range []string{"google-analytics.com", "googletagmanager.com", "analytics.google.com", "stats.g.doubleclick.net", "stats.wp.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}
