package browser

import "context"

func (r *Runtime) CDPEndpoint(ctx context.Context, id string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	s, err := r.get(id)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.cdpEndpoint == "" {
		return "", failure("session_closed", "The browser endpoint is unavailable.")
	}
	return s.cdpEndpoint, nil
}

func (r *Runtime) ExternalCDPPolicy(id string) (string, bool, error) {
	s, err := r.get(id)
	if err != nil {
		return "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	proxy := s.input.Proxy
	return string(s.browserContextID), proxy != nil && (proxy.Username != "" || proxy.Password != ""), nil
}

func (r *Runtime) InvalidateExternalReferences(id string) {
	s, err := r.get(id)
	if err != nil {
		return
	}
	s.mu.Lock()
	pages := make([]*pageState, 0, len(s.pages))
	for _, p := range s.pages {
		pages = append(pages, p)
	}
	s.mu.Unlock()
	for _, p := range pages {
		p.navigated()
		p.mu.Lock()
		clear(p.nodes)
		clear(p.baselines)
		p.mu.Unlock()
	}
}
