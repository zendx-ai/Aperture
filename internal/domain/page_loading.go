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
	Images         string         `json:"images,omitempty"`
	BlockMedia     bool           `json:"blockMedia,omitempty"`
	Rules          []ResourceRule `json:"rules,omitempty"`
	Hide           []string       `json:"hide,omitempty"`
	OverrideOrigin string         `json:"overrideOrigin,omitempty"`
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
	images string
	media  bool
	rules  []resourceMatch
	scoped bool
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
	out := &LoadingPolicy{images: p.Images, media: p.BlockMedia}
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
	return p == nil || ((p.Images == "" || p.Images == "load") && !p.BlockMedia && len(p.Rules) == 0 && len(p.Hide) == 0 && p.OverrideOrigin == "")
}

func (p *LoadingPolicy) Filters(resource string) bool {
	if p == nil {
		return false
	}
	if resource == "image" && (p.images == "placeholder" || p.images == "block") || resource == "media" && p.media {
		return true
	}
	for _, r := range p.rules {
		if r.matchesType(resource) && r.action == "block" {
			return true
		}
	}
	return false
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
	if resource == "image" && (p.images == "placeholder" || p.images == "block") {
		return LoadingDecision{Action: p.images}
	}
	if resource == "media" && p.media {
		return LoadingDecision{Action: "block"}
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
