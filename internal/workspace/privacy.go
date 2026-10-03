package workspace

import (
	"aperture/internal/domain"
	"encoding/json"
	"net/url"
	"regexp"
)

var authorityCredentials = regexp.MustCompile(`(?i)^(\s*(?:[a-z][a-z\d+.-]*:)?//)[^/?#\\]*@`)
var diagnosticURLs = regexp.MustCompile(`(?i)\b[a-z][a-z\d+.-]*://[^\s<>" ]+`)

func publicURL(v string) string {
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

func redactText(s string) string {
	return diagnosticURLs.ReplaceAllStringFunc(s, publicURL)
}
func project(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var x any
	if json.Unmarshal(b, &x) != nil {
		return v
	}
	return projectValue(x, "")
}
func projectValue(v any, field string) any {
	switch t := v.(type) {
	case string:
		switch field {
		case "url", "href", "sourceUrl", "destination", "startUrl", "server":
			return publicURL(t)
		case "urlIncludes", "error", "evidence", "detail", "details", "summary", "attentionReason":
			return redactText(t)
		}
		return t
	case []any:
		for i := range t {
			t[i] = projectValue(t[i], field)
		}
		return t
	case map[string]any:
		for k, c := range t {
			t[k] = projectValue(c, k)
		}
		return t
	}
	return v
}
func publicState(s domain.WorkspaceState) domain.WorkspaceState {
	b, _ := json.Marshal(project(s))
	json.Unmarshal(b, &s)
	for i := range s.Profiles {
		if s.Profiles[i].Proxy != nil {
			s.Profiles[i].Proxy.Username = ""
		}
	}
	return s
}
func publicData(d domain.CommandData) domain.CommandData {
	b, _ := json.Marshal(project(d))
	json.Unmarshal(b, &d)
	if d.Profile != nil && d.Profile.Proxy != nil {
		d.Profile.Proxy.Username = ""
	}
	return d
}
