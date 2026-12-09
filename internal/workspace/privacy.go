package workspace

import (
	"aperture/internal/domain"
	"slices"
	"time"
)

// Copy nested values before redaction so private state retains its original data.
func publicProfile(p domain.Profile) domain.Profile {
	p.StartURL = domain.PublicURL(p.StartURL)
	if p.Proxy != nil {
		proxy := *p.Proxy
		proxy.Server = domain.PublicURL(proxy.Server)
		p.Proxy = &proxy
	}
	return p
}
func publicSession(s domain.Session) domain.Session {
	s.CredentialID = ""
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
