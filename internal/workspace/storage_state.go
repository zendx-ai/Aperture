package workspace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"aperture/internal/domain"
)

func originsFromCookies(cookies []domain.Cookie) []string {
	set := map[string]bool{}
	for _, c := range cookies {
		host := strings.TrimPrefix(strings.TrimSpace(c.Domain), ".")
		if host == "" {
			continue
		}
		scheme := "https://"
		if !c.Secure && strings.EqualFold(c.SourceScheme, "NonSecure") {
			scheme = "http://"
		}
		if o, err := domain.CanonicalOrigin(scheme + host); err == nil {
			set[o] = true
		}
	}
	out := make([]string, 0, len(set))
	for o := range set {
		out = append(out, o)
	}
	sort.Strings(out)
	return out
}

func parseStorageStatePayload(raw []byte) (domain.StorageStateDocument, []domain.ItemOutcome, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return domain.StorageStateDocument{}, nil, fail("invalid_file", "storageState file must be a JSON object with cookies and origins.", 400)
	}
	var top struct {
		Cookies []json.RawMessage `json:"cookies"`
		Origins []json.RawMessage `json:"origins"`
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&top); err != nil {
		return domain.StorageStateDocument{}, nil, fail("invalid_file", "storageState JSON could not be decoded: "+err.Error(), 400)
	}
	var trailing any
	if dec.Decode(&trailing) != io.EOF {
		return domain.StorageStateDocument{}, nil, fail("invalid_file", "storageState JSON contains trailing data.", 400)
	}

	cookies := make([]domain.Cookie, 0, len(top.Cookies))
	var bad []domain.ItemOutcome
	for i, itemRaw := range top.Cookies {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(itemRaw, &obj); err != nil || obj == nil {
			bad = append(bad, domain.ItemOutcome{
				Index:   i,
				Key:     fmt.Sprintf("cookie#%d", i),
				Status:  "failed",
				Code:    "invalid_cookie",
				Message: "Cookie entry must be a JSON object.",
			})
			continue
		}
		var unsupported []string
		for k := range obj {
			if !allowedCookieJSONKeys[k] {
				unsupported = append(unsupported, k)
			}
		}
		if len(unsupported) > 0 {
			bad = append(bad, domain.ItemOutcome{
				Index:   i,
				Key:     fmt.Sprintf("cookie#%d", i),
				Status:  "failed",
				Code:    "unsupported_cookie_attribute",
				Message: "Cookie contains unsupported attributes: " + strings.Join(unsupported, ", "),
			})
			continue
		}
		var item domain.Cookie
		if err := json.Unmarshal(itemRaw, &item); err != nil {
			bad = append(bad, domain.ItemOutcome{
				Index:   i,
				Key:     fmt.Sprintf("cookie#%d", i),
				Status:  "failed",
				Code:    "invalid_cookie",
				Message: "Cookie entry is invalid.",
			})
			continue
		}
		// Playwright represents session cookies with expires <= 0 (often -1).
		if item.Expires != nil && *item.Expires <= 0 {
			item.Expires = nil
		}
		cookies = append(cookies, item)
	}

	origins := make([]domain.StorageStateOrigin, 0, len(top.Origins))
	for i, rawOrigin := range top.Origins {
		var o domain.StorageStateOrigin
		oDec := json.NewDecoder(bytes.NewReader(rawOrigin))
		oDec.DisallowUnknownFields()
		if err := oDec.Decode(&o); err != nil || strings.TrimSpace(o.Origin) == "" {
			bad = append(bad, domain.ItemOutcome{
				Index:   i,
				Key:     fmt.Sprintf("origin#%d", i),
				Status:  "failed",
				Code:    "invalid_origin",
				Message: "storageState origin entry is invalid.",
			})
			continue
		}
		canon, err := domain.CanonicalOrigin(o.Origin)
		if err != nil {
			bad = append(bad, domain.ItemOutcome{
				Index:   i,
				Key:     o.Origin,
				Status:  "failed",
				Code:    "invalid_origin",
				Message: "storageState origin must be HTTP(S).",
			})
			continue
		}
		o.Origin = canon
		origins = append(origins, o)
	}
	return domain.StorageStateDocument{Cookies: cookies, Origins: origins}, bad, nil
}
