package workspace

import (
	"aperture/internal/domain"
	"slices"
	"time"
)

// Copy nested values before redaction so private state retains its original data.
func publicProfile(p domain.Profile) domain.Profile {
	p.StartURL = domain.PublicURL(p.StartURL)
	return p
}
func publicProxy(p domain.Proxy) domain.Proxy {
	p.Tags = slices.Clone(p.Tags)
	if p.Tags == nil {
		p.Tags = []string{}
	}
	return p
}
func publicBulkOperation(b domain.BulkOperation) domain.BulkOperation {
	b.PrincipalID = ""
	b.ProfileIDs = slices.Clone(b.ProfileIDs)
	b.Items = slices.Clone(b.Items)
	return b
}

// A scoped tab listing is valid only if every tab is within scope. Startup
// inspects tabs for human review, and older stored listings can include them.
func hideExcludedPageSnapshot(s *domain.Session) {
	if len(s.AllowedOrigins) == 0 {
		return
	}
	for _, page := range s.Pages {
		if page.URL == "about:blank" {
			continue
		}
		origin, err := domain.CanonicalOrigin(page.URL)
		if err == nil && slices.ContainsFunc(s.AllowedOrigins, func(raw string) bool {
			allowed, err := domain.CanonicalOrigin(raw)
			return err == nil && origin == allowed
		}) {
			continue
		}
		s.Pages = []domain.PageInfo{}
		s.ActivePageID = nil
		return
	}
}

func publicSession(s domain.Session) domain.Session {
	s.CredentialID = ""
	s.Challenge = domain.CloneChallengeState(s.Challenge)
	if !captureActive(s) {
		s.Capture = nil
	}
	s.LaunchExit = nil
	s.ResumeNotes = liveResumeNotes(s.ResumeNotes, time.Now())
	s.Pages = slices.Clone(s.Pages)
	for i := range s.Pages {
		s.Pages[i].URL = domain.PublicURL(s.Pages[i].URL)
	}
	s.AttentionReason = publicDiagnostic(s.AttentionReason)
	return s
}
func publicDiagnostic(value *string) *string {
	if value == nil {
		return nil
	}
	return new(domain.RedactText(*value))
}
func publicProposal(p domain.Proposal) domain.Proposal {
	p.Destination = domain.PublicURL(p.Destination)
	p.Action = publicAction(p.Action)
	p.Action.URL = domain.PublicURL(p.Action.URL)
	p.Verification.URLIncludes = domain.RedactText(p.Verification.URLIncludes)
	p.Error = publicDiagnostic(p.Error)
	p.Evidence = publicDiagnostic(p.Evidence)
	return p
}
func publicOperation(op domain.Operation) domain.Operation {
	op.Summary = domain.RedactText(op.Summary)
	op.Detail = publicDiagnostic(op.Detail)
	return op
}
func publicState(s domain.WorkspaceState) domain.WorkspaceState {
	for i := range s.Profiles {
		s.Profiles[i] = publicProfile(s.Profiles[i])
	}
	for i := range s.Proxies {
		s.Proxies[i] = publicProxy(s.Proxies[i])
	}
	for i := range s.BulkOperations {
		s.BulkOperations[i] = publicBulkOperation(s.BulkOperations[i])
	}
	for i := range s.Sessions {
		s.Sessions[i] = publicSession(s.Sessions[i])
	}
	for i := range s.Proposals {
		s.Proposals[i] = publicProposal(s.Proposals[i])
	}
	for i := range s.Operations {
		s.Operations[i] = publicOperation(s.Operations[i])
	}
	return s
}
func (w *Workspace) publicData(d domain.CommandData) domain.CommandData {
	if d.Run != nil {
		w.runMu.Lock()
		r := w.projectRunLocked(*d.Run)
		w.runMu.Unlock()
		d.Run = &r
	}
	if d.Profile != nil {
		v := publicProfile(*d.Profile)
		d.Profile = &v
	}
	if len(d.Profiles) > 0 {
		out := make([]domain.Profile, len(d.Profiles))
		for i, p := range d.Profiles {
			out[i] = publicProfile(p)
		}
		d.Profiles = out
	}
	if d.Proxy != nil {
		v := publicProxy(*d.Proxy)
		d.Proxy = &v
	}
	if d.Proxies != nil {
		v := *d.Proxies
		items := make([]domain.Proxy, len(v.Items))
		for i, item := range v.Items {
			items[i] = publicProxy(item)
		}
		v.Items = items
		d.Proxies = &v
	}
	if d.Bulk != nil {
		v := publicBulkOperation(*d.Bulk)
		d.Bulk = &v
	}
	if d.Session != nil {
		v := publicSession(*d.Session)
		d.Session = &v
	}
	if d.Proposal != nil {
		v := publicProposal(*d.Proposal)
		d.Proposal = &v
	}
	if d.Observation != nil {
		v := *d.Observation
		v.URL = domain.PublicURL(v.URL)
		d.Observation = &v
	}
	return d
}
