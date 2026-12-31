package workspace

import (
	"aperture/internal/domain"
	"testing"
)

func TestPublicReadPartitionRequiresSameControllerAndRoute(t *testing.T) {
	first := domain.Session{ID: "first", Engine: "chromium", EngineVersion: "fixture", EffectiveLocale: "en", ProxyID: "proxy", ProxyRevision: 4}
	principal := domain.Principal{Kind: "agent", ID: "client", CredentialID: "credential"}
	second := first
	second.ID = "second"
	if publicReadPartition(first, principal) == publicReadPartition(second, principal) {
		t.Fatal("shared an unverified proxy route")
	}
	first.Route = &domain.Route{ProxyID: "proxy", Revision: 4, Country: "US", ExitIP: "192.0.2.15"}
	second.Route = first.Route
	key := publicReadPartition(first, principal)
	if key != publicReadPartition(second, principal) {
		t.Fatal("verified matching route and principal did not share")
	}
	for _, change := range []func(*domain.Session, *domain.Principal){
		func(_ *domain.Session, p *domain.Principal) { p.ID = "another" },
		func(_ *domain.Session, p *domain.Principal) { p.CredentialID = "another" },
		func(s *domain.Session, _ *domain.Principal) { s.ProxyRevision++ },
		func(s *domain.Session, _ *domain.Principal) { s.EffectiveLocale = "de" },
		func(s *domain.Session, _ *domain.Principal) {
			s.Route = &domain.Route{ProxyID: "proxy", Revision: 4, Country: "DE", ExitIP: "192.0.2.15"}
		},
		func(s *domain.Session, _ *domain.Principal) {
			s.Route = &domain.Route{ProxyID: "proxy", Revision: 4, Country: "US", ExitIP: "192.0.2.22"}
		},
	} {
		s, p := second, principal
		change(&s, &p)
		if key == publicReadPartition(s, p) {
			t.Fatal("shared across different controller or route")
		}
	}
}
