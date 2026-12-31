package workspace

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"aperture/internal/domain"
)

func healthPage(raw, id string) domain.HealthPage {
	page := domain.HealthPage{PageID: id, Title: ""}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return page
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	page.URL = u.String()
	return page
}

func goodPage(pages []domain.PageInfo, active *string) *domain.HealthPage {
	choose := func(p domain.PageInfo) bool {
		u, err := url.Parse(strings.TrimSpace(p.URL))
		return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Path != ""
	}
	if active != nil {
		for _, p := range pages {
			if p.ID == *active && choose(p) {
				h := healthPage(p.URL, p.ID)
				h.Title = p.Title
				return &h
			}
		}
	}
	for i := len(pages) - 1; i >= 0; i-- {
		if choose(pages[i]) {
			h := healthPage(pages[i].URL, pages[i].ID)
			h.Title = pages[i].Title
			return &h
		}
	}
	return nil
}

func originForHealth(raw string) string {
	if origin, err := domain.CanonicalOrigin(raw); err == nil {
		return origin
	}
	return ""
}

// SessionHealth probes the live runtime without mutating the session or
// workspace database. A read-only probe never alters session status or leases;
// mutating paths invoke lostSession cleanup when a live session is confirmed dead.
func (w *Workspace) SessionHealth(ctx context.Context, id string) (*domain.SessionHealth, error) {
	s, err := w.session(id)
	if err != nil {
		return nil, err
	}
	health := &domain.SessionHealth{SessionID: s.ID, ProfileID: s.ProfileID, Status: s.Status, CheckedAt: now()}
	health.LastGoodPage = goodPage(s.Pages, s.ActivePageID)
	if health.LastGoodPage != nil {
		health.TargetOrigin = originForHealth(health.LastGoodPage.URL)
	}
	if health.TargetOrigin == "" {
		if p, pErr := w.profile(s.ProfileID); pErr == nil {
			health.TargetOrigin = originForHealth(p.StartURL)
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	reachable := false
	unresponsive := false
	probeErr := ""
	probed, pErr := w.runtime.Health(probeCtx, id)
	if errors.Is(pErr, domain.ErrNotImplemented) {
		if s.Status == "running" && !s.CleanupPending {
			// Runtimes without a dedicated health probe are trusted only for their
			// recorded state; this keeps lightweight test doubles compatible.
			reachable = true
			health.RuntimeReachable = true
		}
	} else if pErr == nil {
		health.RuntimeReachable = probed.RuntimeReachable
		health.Reason = probed.Reason
		reachable = probed.RuntimeReachable
		unresponsive = !reachable && probed.Status == "unresponsive"
		if probed.LastGoodPage != nil {
			sanitized := healthPage(probed.LastGoodPage.URL, probed.LastGoodPage.PageID)
			sanitized.Title = probed.LastGoodPage.Title
			if sanitized.URL != "" {
				health.LastGoodPage = &sanitized
				if o := originForHealth(sanitized.URL); o != "" {
					health.TargetOrigin = o
				}
			}
		}
	} else {
		probeErr = asError(pErr).Message
		unresponsive = true
	}
	if probeErr != "" && health.Reason == "" {
		health.Reason = probeErr
	}
	health.Healthy = s.Status == "running" && !s.CleanupPending && reachable
	if s.Status == "running" && !reachable && !s.CleanupPending {
		if unresponsive {
			health.Status = "unresponsive"
			if health.Reason == "" {
				health.Reason = "session_unresponsive: the browser did not reply within the health probe deadline"
			}
		} else {
			health.Status = "crashed"
			if health.Reason == "" {
				health.Reason = "session_not_running: the browser process or debug connection is closed"
			}
		}
	}
	switch {
	case health.Healthy:
		health.Recommendation = "continue"
		health.Recoverable = false
	case health.Status == "starting" || health.Status == "unresponsive":
		health.Recommendation = "wait"
		health.Recoverable = false
	case health.Status == "crashed" && s.CleanupPending:
		health.Recommendation = "stop"
		health.Recoverable = false
	case health.Status == "crashed" && !s.CleanupPending:
		health.Recommendation = "restart_profile"
		health.Recoverable = true
	default:
		health.Recommendation = "start_profile"
		health.Recoverable = true
	}
	if health.Reason == "" && !health.Healthy {
		health.Reason = "session_not_running"
	}
	return health, nil
}

// ensureRuntimeHealth fails fast with structured origin/last-page context when
// a recorded running session has lost its browser connection. Callers must NOT
// hold w.lock(s.ID) because confirmed crashes invoke lostSession cleanup.
func (w *Workspace) ensureRuntimeHealth(ctx context.Context, s domain.Session, targetURL ...string) error {
	health, err := w.SessionHealth(ctx, s.ID)
	if err != nil {
		return err
	}
	if len(targetURL) > 0 && targetURL[0] != "" {
		if o := originForHealth(targetURL[0]); o != "" {
			health.TargetOrigin = o
		}
	}
	if health != nil && health.Healthy {
		return nil
	}
	origin, last := health.TargetOrigin, "none"
	if origin == "" {
		origin = "unknown"
	}
	if health.LastGoodPage != nil && health.LastGoodPage.URL != "" {
		last = health.LastGoodPage.URL
		if health.LastGoodPage.Title != "" {
			last += " (" + health.LastGoodPage.Title + ")"
		}
	}
	if health.Status == "unresponsive" {
		problem := fail("browser_timeout", "The browser session did not respond to the health probe; navigation was not dispatched. Target origin: "+origin+". Last good page: "+last+". Recommendation: "+health.Recommendation+".", 504)
		problem.Details = &domain.ValidationDetails{Health: health}
		return problem
	}
	if s.Status == "running" && !s.CleanupPending && s.Purpose != domain.LaunchMaintenance && health.Status == "crashed" {
		_ = w.lostSession(ctx, s.ID)
	}
	problem := fail("session_not_running", "The browser session is not running; navigation was not dispatched. Target origin: "+origin+". Last good page: "+last+". Recommendation: "+health.Recommendation+".", 409)
	problem.Details = &domain.ValidationDetails{Health: health}
	return problem
}
