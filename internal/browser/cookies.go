package browser

import (
	"context"
	"fmt"
	"strings"
	"time"

	"aperture/internal/domain"

	"github.com/go-rod/rod/lib/proto"
)

// Cookies reads all browser cookies in the session's browser context.
func (r *Runtime) Cookies(ctx context.Context, sessionID string) ([]domain.Cookie, error) {
	s, err := r.get(sessionID)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := (proto.StorageGetCookies{BrowserContextID: s.browserContextID}).Call(s.browser.Context(callCtx))
	if err != nil {
		return nil, failure("browser_timeout", "Cookies could not be read from the browser session.")
	}
	out := make([]domain.Cookie, 0, len(res.Cookies))
	for _, c := range res.Cookies {
		if c == nil {
			continue
		}
		item := domain.Cookie{
			Name:         c.Name,
			Value:        c.Value,
			Domain:       c.Domain,
			Path:         c.Path,
			HTTPOnly:     c.HTTPOnly,
			Secure:       c.Secure,
			SameSite:     string(c.SameSite),
			Priority:     string(c.Priority),
			SourceScheme: string(c.SourceScheme),
			SourcePort:   c.SourcePort,
		}
		if !c.Session && float64(c.Expires) > 0 {
			exp := float64(c.Expires)
			item.Expires = &exp
		}
		if c.PartitionKeyOpaque {
			item.PartitionKey = &domain.PartitionKey{Opaque: true}
		} else if c.PartitionKey != nil && c.PartitionKey.TopLevelSite != "" {
			item.PartitionKey = &domain.PartitionKey{
				TopLevelSite:         c.PartitionKey.TopLevelSite,
				HasCrossSiteAncestor: c.PartitionKey.HasCrossSiteAncestor,
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// ClearCookies deletes all browser cookies in the session's browser context.
func (r *Runtime) ClearCookies(ctx context.Context, sessionID string) error {
	s, err := r.get(sessionID)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := (proto.StorageClearCookies{BrowserContextID: s.browserContextID}).Call(s.browser.Context(callCtx)); err != nil {
		return failure("browser_timeout", "Cookies could not be cleared from the browser session.")
	}
	return nil
}

// SetCookies applies cookies individually so every unsupported or rejected entry
// produces an explicit ItemOutcome rather than failing silently.
func (r *Runtime) SetCookies(ctx context.Context, sessionID string, cookies []domain.Cookie) ([]domain.ItemOutcome, error) {
	s, err := r.get(sessionID)
	if err != nil {
		return nil, err
	}
	outcomes := make([]domain.ItemOutcome, len(cookies))
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := s.browser.Context(callCtx)

	for i, c := range cookies {
		key := cookieOutcomeKey(c, i)
		if c.PartitionKey != nil && c.PartitionKey.Opaque {
			outcomes[i] = domain.ItemOutcome{
				Index:   i,
				Key:     key,
				Status:  "failed",
				Code:    "partition_opaque",
				Message: "Cookie carries an opaque partition key and cannot be imported without widening its scope.",
			}
			continue
		}
		if c.Name == "" || c.Domain == "" {
			outcomes[i] = domain.ItemOutcome{
				Index:   i,
				Key:     key,
				Status:  "failed",
				Code:    "invalid_cookie",
				Message: "Cookie requires both name and domain.",
			}
			continue
		}
		param := toCookieParam(c)
		if err := (proto.StorageSetCookies{
			BrowserContextID: s.browserContextID,
			Cookies:          []*proto.NetworkCookieParam{param},
		}).Call(client); err != nil {
			outcomes[i] = domain.ItemOutcome{
				Index:   i,
				Key:     key,
				Status:  "failed",
				Code:    "cookie_rejected",
				Message: sanitizeErrorText(err.Error()),
			}
			continue
		}
		outcomes[i] = domain.ItemOutcome{
			Index:  i,
			Key:    key,
			Status: "applied",
		}
	}
	return outcomes, nil
}

func cookieOutcomeKey(c domain.Cookie, index int) string {
	path := c.Path
	if path == "" {
		path = "/"
	}
	if c.Name == "" && c.Domain == "" {
		return fmt.Sprintf("cookie#%d", index)
	}
	return fmt.Sprintf("%s@%s%s", c.Name, c.Domain, path)
}

func toCookieParam(c domain.Cookie) *proto.NetworkCookieParam {
	path := c.Path
	if path == "" {
		path = "/"
	}
	param := &proto.NetworkCookieParam{
		Name:         c.Name,
		Value:        c.Value,
		Domain:       c.Domain,
		Path:         path,
		HTTPOnly:     c.HTTPOnly,
		Secure:       c.Secure,
		SameSite:     proto.NetworkCookieSameSite(c.SameSite),
		Priority:     proto.NetworkCookiePriority(c.Priority),
		SourceScheme: proto.NetworkCookieSourceScheme(c.SourceScheme),
	}
	// Preserve host-only cookies via URL with empty Domain so Chrome does not widen them to domain cookies.
	if strings.HasPrefix(c.Name, "__Host-") || !strings.HasPrefix(c.Domain, ".") {
		scheme := "http://"
		if c.Secure || strings.HasPrefix(c.Name, "__Host-") || strings.EqualFold(c.SourceScheme, "Secure") {
			scheme = "https://"
		}
		host := strings.TrimPrefix(c.Domain, ".")
		if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			host = "[" + host + "]"
		}
		param.URL = scheme + host + path
		param.Domain = ""
	}
	if c.Expires != nil && *c.Expires > 0 {
		param.Expires = proto.TimeSinceEpoch(*c.Expires)
	}
	if c.SourcePort > 0 || c.SourcePort == -1 {
		port := c.SourcePort
		param.SourcePort = &port
	}
	if c.PartitionKey != nil && c.PartitionKey.TopLevelSite != "" {
		param.PartitionKey = &proto.NetworkCookiePartitionKey{
			TopLevelSite:         c.PartitionKey.TopLevelSite,
			HasCrossSiteAncestor: c.PartitionKey.HasCrossSiteAncestor,
		}
	}
	return param
}

func sanitizeErrorText(msg string) string {
	msg = strings.Split(msg, "\n")[0]
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return msg
}
