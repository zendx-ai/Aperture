package workspace

import (
	"context"
	"net/url"
	"strings"
	"time"

	"aperture/internal/domain"
)

func challengeShellTitle(title, pageURL string) bool {
	title = strings.TrimSpace(strings.ToLower(title))
	if title == "" {
		return true
	}
	u, err := url.Parse(pageURL)
	if err != nil || u.Hostname() == "" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	short := strings.TrimPrefix(host, "www.")
	return title == host || title == short || title == strings.ToLower(pageURL)
}

func challengeManualAttentionView(s domain.Session, current *domain.ChallengeState, detail string) (*domain.ChallengeState, *domain.Session) {
	ch := domain.CloneChallengeState(current)
	if ch == nil {
		ch = &domain.ChallengeState{}
	}
	ch.Phase = "manual_attention"
	ch.ManualAttention = true
	ch.UpdatedAt = now()
	ch.Detail = detail
	sessionCopy := s
	sessionCopy.Challenge = domain.CloneChallengeState(ch)
	return ch, &sessionCopy
}

// WaitForChallenge waits until the live challenge watcher reaches a terminal
// state. It is strictly read-only (AuthorityRead) and never mutates workspace
// storage. Live runtime snapshots are polled on every tick so solver
// transitions are observed even when no separate state refresh occurs.
func (w *Workspace) WaitForChallenge(ctx context.Context, id string, timeoutMS *int) (*domain.ChallengeState, *domain.Session, error) {
	timeout := 15000
	if timeoutMS != nil {
		if *timeoutMS < 100 || *timeoutMS > 120000 {
			return nil, nil, fail("validation_error", "timeoutMs must be an integer from 100 to 120000.", 400)
		}
		timeout = *timeoutMS
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
	defer cancel()
	for {
		s, err := w.session(id)
		if err != nil {
			return nil, nil, err
		}
		if s.Status != "running" {
			detail := "Session is not running; check session.health and restart the saved profile."
			if s.Challenge != nil && s.Challenge.Phase != "solved" {
				detail = "Session stopped while waiting for the challenge."
			}
			return domain.CloneChallengeState(s.Challenge), &s, fail("session_not_running", detail, 409)
		}
		infoCtx, infoCancel := context.WithTimeout(waitCtx, 2*time.Second)
		info, infoErr := w.runtime.Info(infoCtx, id)
		infoCancel()
		current := domain.CloneChallengeState(s.Challenge)
		if infoErr == nil && info.Challenge != nil {
			if current == nil || current.Phase != "manual_attention" {
				current = domain.CloneChallengeState(info.Challenge)
			}
		}
		if current != nil {
			switch current.Phase {
			case "manual_attention":
				current.ManualAttention = true
				sessionCopy := s
				sessionCopy.Challenge = domain.CloneChallengeState(current)
				return current, &sessionCopy, nil
			case "unresolved":
				current.ManualAttention = true
				sessionCopy := s
				sessionCopy.Challenge = domain.CloneChallengeState(current)
				return current, &sessionCopy, nil
			case "solved":
				if infoErr != nil {
					if waitCtx.Err() != nil {
						return current, &s, fail("wait_timeout", "Solver reported solved, but live page inspection failed before destination content could be verified.", 408)
					}
					break
				}
				var active *domain.PageInfo
				for i := range info.Pages {
					if info.ActivePageID != nil && info.Pages[i].ID == *info.ActivePageID {
						active = &info.Pages[i]
						break
					}
				}
				if active == nil {
					ch, sc := challengeManualAttentionView(s, current, "Solver reported phase=solved, but no active page could be verified. Inspect session health and reload the target.")
					return ch, sc, nil
				}
				shellDetected := challengeShellTitle(active.Title, active.URL)
				shellDetail := "title=" + active.Title
				if !shellDetected {
					obsCtx, obsCancel := context.WithTimeout(waitCtx, 2*time.Second)
					obs, obsErr := w.runtime.Observe(obsCtx, id, active.ID, domain.ObserveOptions{InteractiveOnly: new(false), MaxElements: new(1)})
					obsCancel()
					if obsErr == nil && obs.URL != "" && strings.TrimSpace(obs.Text) == "" && len(obs.Elements) == 0 && challengeShellTitle(obs.Title, obs.URL) {
						shellDetected = true
						shellDetail = "empty body and shell title=" + obs.Title
					}
				}
				if shellDetected {
					ch, sc := challengeManualAttentionView(s, current, "Solver reported phase=solved, but the top-level page still appears to be the challenge shell ("+shellDetail+"). Reload the intended target or inspect manually; do not treat the token as verified destination content.")
					return ch, sc, nil
				}
				sessionCopy := s
				sessionCopy.Challenge = domain.CloneChallengeState(current)
				return current, &sessionCopy, nil
			}
		}
		select {
		case <-waitCtx.Done():
			return current, &s, fail("wait_timeout", "Timed out waiting for the challenge to reach a verified destination or manual attention state. Inspect challenge and session health before retrying navigation.", 408)
		case <-time.After(150 * time.Millisecond):
		}
	}
}
