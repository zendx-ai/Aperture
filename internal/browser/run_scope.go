package browser

import (
	"context"
	"errors"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

type scopeDiagnosticError struct {
	cause      *Error
	diagnostic domain.ScopeDiagnostic
}

func (e *scopeDiagnosticError) Error() string                                { return e.cause.Message }
func (e *scopeDiagnosticError) Unwrap() error                                { return e.cause }
func (e *scopeDiagnosticError) ScopeDiagnosticValue() domain.ScopeDiagnostic { return e.diagnostic }

func scopeFailure(code string, diagnostic domain.ScopeDiagnostic) error {
	return &scopeDiagnosticError{&Error{Code: code, Message: diagnostic.MessageFor(strings.ToLower(code)), Stage: ""}, diagnostic}
}

func canonicalOrigin(raw string) (string, error) {
	value, err := domain.CanonicalOrigin(raw)
	if err != nil {
		return "", failure("SCOPE_VIOLATION", "The page is outside this run's allowed HTTP origins.")
	}
	return value, nil
}

func (r *Runtime) SetRunScope(ctx context.Context, id string, origins []string) error {
	s, err := r.get(id)
	if err != nil {
		return err
	}
	return s.setScope(ctx, origins)
}
func (s *running) setScope(ctx context.Context, origins []string) error {
	if len(origins) == 0 || len(origins) > 32 {
		return failure("SCOPE_VIOLATION", "A run requires between one and 32 allowed origins.")
	}
	set := map[string]bool{}
	for _, raw := range origins {
		origin, err := canonicalOrigin(raw)
		if err != nil {
			return err
		}
		set[origin] = true
	}
	s.mu.Lock()
	s.runOrigins = set
	s.mu.Unlock()
	return s.verifyScope(ctx)
}

type scopeURLUse int

const (
	scopeURLUnreported scopeURLUse = iota
	scopeURLRequested
	scopeURLReached
)

func (s *running) allowsURL(raw string) error {
	return s.checkScopeURL(raw, scopeURLUnreported)
}

func (s *running) checkScopeURL(raw string, use scopeURLUse) error {
	s.mu.Lock()
	if len(s.runOrigins) == 0 || raw == "about:blank" {
		s.mu.Unlock()
		return nil
	}
	origin, err := canonicalOrigin(raw)
	allowed := err == nil && s.runOrigins[origin]
	s.mu.Unlock()
	if allowed {
		return nil
	}
	if use != scopeURLUnreported {
		return scopeFailure("SCOPE_VIOLATION", domain.ScopeDestinationDiagnostic(raw, use == scopeURLReached, s.diagnosticRedactor()))
	}
	return failure("SCOPE_VIOLATION", "The page left this run's allowed origins. Inspect the session before resuming.")
}
func (s *running) verifyScope(ctx context.Context) error {
	_, err := s.verifyScopeAndTarget(ctx, nil)
	return err
}

// A scoped page read can use the title and URL from the same target list
// that passed the origin checks. With no selected page, only check scope.
func (s *running) verifyScopeAndTarget(ctx context.Context, page *pageState) (*proto.TargetTargetInfo, error) {
	s.mu.Lock()
	scoped := len(s.runOrigins) > 0
	s.mu.Unlock()
	if !scoped {
		if page == nil {
			return nil, nil
		}
		info, err := page.page.Context(ctx).Info()
		if err != nil {
			return nil, inspectionError(ctx, err)
		}
		if info == nil {
			return nil, failure("page_closed", "The selected page is no longer open. Select another page.")
		}
		return info, nil
	}
	checking, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		targets, err := s.pageTargets(checking)
		if err != nil {
			return nil, inspectionError(ctx, err)
		}
		var selected *proto.TargetTargetInfo
		uncommitted := false
		for _, target := range targets {
			// An empty CDP target URL is a navigation in progress, not an origin
			// and not evidence that its live browser has disappeared.
			if target.URL == "" {
				uncommitted = true
				continue
			}
			if err = s.checkScopeURL(target.URL, scopeURLReached); err != nil {
				return nil, err
			}
			if page != nil && target.TargetID == page.page.TargetID {
				selected = target
			}
		}
		if !uncommitted {
			if page != nil && selected == nil {
				return nil, failure("page_closed", "The selected page is no longer open. Select another page.")
			}
			return selected, nil
		}
		select {
		case <-checking.Done():
			return nil, inspectionError(ctx, checking.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (s *running) retireRestoredTargets(ctx context.Context, keep proto.TargetTargetID, startupOnly bool) error {
	closing, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	targets, err := s.pageTargets(closing)
	if err != nil {
		return err
	}
	retired := map[proto.TargetTargetID]bool{}
	for _, target := range targets {
		if target.TargetID == keep || startupOnly && target.URL != "about:blank" {
			continue
		}
		retired[target.TargetID] = true
		// A target can finish closing after this snapshot. The fresh list below
		// establishes absence even when a duplicate close reports target loss.
		_, err := (proto.TargetCloseTarget{TargetID: target.TargetID}).Call(s.browser.Context(closing))
		var coded *Error
		if errors.As(err, &coded) {
			return err
		}
	}
	for len(retired) > 0 {
		current, err := (proto.TargetGetTargets{}).Call(s.browser.Context(closing))
		if err != nil {
			return err
		}
		remaining := map[proto.TargetTargetID]bool{}
		for _, target := range current.TargetInfos {
			if retired[target.TargetID] {
				remaining[target.TargetID] = true
			}
		}
		retired = remaining
		if len(retired) == 0 {
			return nil
		}
		select {
		case <-closing.Done():
			return closing.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
}
