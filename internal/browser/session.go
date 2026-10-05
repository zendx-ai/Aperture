package browser

import (
	"aperture/internal/domain"
	"context"
	"fmt"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type running struct {
	input        domain.RuntimeLaunch
	browser      *rod.Browser
	launcher     *launcher.Launcher
	version      string
	pages        map[string]*pageState
	active       string
	metrics      domain.SessionMetrics
	lastMemory   time.Time
	recorder     *recorder
	recorded     []domain.RuntimeArtifact
	ownerSaved   bool
	identity     *nativeIdentity
	stopping     bool
	attaching    map[proto.TargetTargetID]*attachFlight
	runOrigins   map[string]bool
	enginePolicy nativeProfilePolicy
	mu           sync.Mutex
}

type attachResult struct {
	page *rod.Page
	err  error
}

type attachFlight struct {
	done   chan struct{}
	result attachResult
}

func (s *running) current(id string) (*pageState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		id = s.active
	}
	p := s.pages[id]
	if p == nil {
		return nil, failure("PAGE_CLOSED", "The selected page is no longer open. Select another page.")
	}
	return p, nil
}

func (s *running) addPage(ctx context.Context, p *rod.Page) (*pageState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.pages {
		if v.page.TargetID == p.TargetID {
			return v, nil
		}
	}
	state := &pageState{id: uuid.NewString(), page: p, revision: 1, refs: map[string]*rod.Element{}}
	if err := configurePage(ctx, p, s.input, s.identity); err != nil {
		return nil, err
	}
	s.pages[state.id] = state
	if s.active == "" {
		s.active = state.id
	}
	waitPage := p.EachEvent(func(e *proto.PageFrameNavigated) {
		if e.Frame.ParentID == "" {
			state.navigated()
		}
	}, func(e *proto.NetworkRequestWillBeSent) { s.mu.Lock(); s.metrics.Requests++; s.mu.Unlock() }, func(e *proto.NetworkLoadingFailed) { s.mu.Lock(); s.metrics.FailedRequests++; s.mu.Unlock() }, func(e *proto.NetworkLoadingFinished) {
		s.mu.Lock()
		s.metrics.ResponseBytes += int64(e.EncodedDataLength)
		s.mu.Unlock()
	})
	go waitPage()
	if proxy := s.input.Proxy; proxy != nil && (proxy.Username != "" || proxy.Password != "") {
		attempts := map[proto.FetchRequestID]bool{}
		waitAuth := p.EachEvent(func(e *proto.FetchRequestPaused) { _ = (proto.FetchContinueRequest{RequestID: e.RequestID}).Call(p) }, func(e *proto.FetchAuthRequired) {
			response := proto.FetchAuthChallengeResponseResponseDefault
			if e.AuthChallenge != nil && e.AuthChallenge.Source == proto.FetchAuthChallengeSourceProxy {
				if attempts[e.RequestID] {
					response = proto.FetchAuthChallengeResponseResponseCancelAuth
				} else {
					response = proto.FetchAuthChallengeResponseResponseProvideCredentials
					attempts[e.RequestID] = true
				}
			}
			_ = (proto.FetchContinueWithAuth{RequestID: e.RequestID, AuthChallengeResponse: &proto.FetchAuthChallengeResponse{Response: response, Username: proxy.Username, Password: proxy.Password}}).Call(p)
		})
		go waitAuth()
	}
	return state, nil
}

func (s *running) syncPages(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	targets, e := s.pageTargets(ctx)
	if e != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("target listing: %w", ctx.Err())
		}
		return e
	}
	seen := map[proto.TargetTargetID]bool{}
	for _, target := range targets {
		if target.URL == "" {
			return failure("BROWSER_INSPECTION_FAILED", "The browser is navigating; inspect again after its document commits.")
		}
		if err := s.allowsURL(target.URL); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		seen[target.TargetID] = true
		p, e := s.pageFromTarget(ctx, target.TargetID)
		if e != nil {
			return fmt.Errorf("page attach: %w", e)
		}
		if _, err := s.addPage(ctx, p); err != nil {
			return fmt.Errorf("page setup: %w", err)
		}
	}
	s.mu.Lock()
	for id, p := range s.pages {
		if !seen[p.page.TargetID] {
			s.dropPageLocked(id)
		}
	}
	s.mu.Unlock()
	return nil
}

func (s *running) pageFromTarget(ctx context.Context, id proto.TargetTargetID) (*rod.Page, error) {
	s.mu.Lock()
	for _, state := range s.pages {
		if state.page.TargetID == id {
			page := state.page
			s.mu.Unlock()
			return page, nil
		}
	}
	flight := s.attaching[id]
	if flight == nil {
		flight = &attachFlight{done: make(chan struct{})}
		s.attaching[id] = flight
		go func() {
			page, err := s.browser.PageFromTarget(id)
			flight.result = attachResult{page, err}
			close(flight.done)
			s.mu.Lock()
			delete(s.attaching, id)
			s.mu.Unlock()
		}()
	}
	s.mu.Unlock()
	select {
	case <-flight.done:
		return flight.result.page, flight.result.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *Runtime) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	s, e := r.get(id)
	if e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	if e = s.syncPages(ctx); e != nil {
		return domain.RuntimeSessionInfo{}, inspectionError(ctx, e)
	}
	s.mu.Lock()
	list := make([]*pageState, 0, len(s.pages))
	for _, p := range s.pages {
		list = append(list, p)
	}
	active := s.active
	metrics := s.metrics
	recording := s.recorder != nil && s.recorder.active.Load()
	sample := time.Since(s.lastMemory) > 5*time.Second
	if sample {
		s.lastMemory = time.Now()
	}
	s.mu.Unlock()
	pages := make([]domain.PageInfo, 0, len(list))
	for _, p := range list {
		info, err := p.page.Context(ctx).Info()
		if err == nil {
			pages = append(pages, domain.PageInfo{ID: p.id, URL: domain.PublicURL(info.URL), Title: info.Title})
		}
	}
	if sample {
		if s.worker() {
			metrics.MemoryMB = workerMemory(ctx, id)
			metrics.MemorySource = "Docker container memory; includes browser and display helpers"
			if metrics.MemoryMB == nil {
				metrics.MemorySource = "Docker memory unavailable"
			}
		} else {
			metrics.MemoryMB = nativeMemory(ctx, s.browser)
			metrics.MemorySource = "Browser process RSS sum; shared pages may be counted more than once"
			if metrics.MemoryMB == nil {
				metrics.MemorySource = "Native browser memory unavailable"
			}
		}
		s.mu.Lock()
		s.metrics.MemoryMB = metrics.MemoryMB
		s.metrics.MemorySource = metrics.MemorySource
		s.mu.Unlock()
	}
	var pageID *string
	if active != "" {
		pageID = &active
	}
	if e = checkContext(ctx); e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	return domain.RuntimeSessionInfo{Version: s.version, EngineFamily: s.enginePolicy.Family, Qualification: s.enginePolicy.qualification(), KeychainMode: s.enginePolicy.KeychainMode, Pages: pages, ActivePageID: pageID, Metrics: metrics, Recording: recording}, nil
}

func nativeMemory(ctx context.Context, b *rod.Browser) *float64 {
	if b == nil || runtime.GOOS == "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	info, e := (proto.SystemInfoGetProcessInfo{}).Call(b.Context(ctx))
	if e != nil {
		return nil
	}
	pids := []string{}
	for _, process := range info.ProcessInfo {
		if process.ID > 1 {
			pids = append(pids, strconv.Itoa(process.ID))
		}
	}
	if len(pids) == 0 {
		return nil
	}
	out, e := exec.CommandContext(ctx, "ps", "-o", "rss=", "-p", strings.Join(pids, ",")).Output()
	if e != nil {
		return nil
	}
	n := 0.0
	for _, value := range strings.Fields(string(out)) {
		parsed, err := strconv.ParseFloat(value, 64)
		if err == nil {
			n += parsed
		}
	}
	if n <= 0 {
		return nil
	}
	v := math.Round(n/1024*100) / 100
	return &v
}

func (s *running) worker() bool { return s.input.Profile.Engine == "fingerprint" }

func (s *running) browserURL(u string) string {
	if s.worker() {
		return workerURL(u)
	}
	return u
}

func (s *running) macShortcuts() bool {
	return s.input.Profile.Engine.IsNative() && runtime.GOOS == "darwin"
}

func (s *running) openPage(ctx context.Context) (*pageState, error) {
	created, err := (proto.TargetCreateTarget{URL: "about:blank"}).Call(s.browser.Context(ctx))
	if err != nil {
		return nil, err
	}
	page, err := s.pageFromTarget(ctx, created.TargetID)
	if err != nil {
		return nil, err
	}
	state, err := s.addPage(ctx, page)
	if err != nil {
		_ = page.Close()
	}
	return state, err
}

func (s *running) pageTargets(ctx context.Context) ([]*proto.TargetTargetInfo, error) {
	list, err := (proto.TargetGetTargets{}).Call(s.browser.Context(ctx))
	if err != nil {
		return nil, err
	}
	targets := make([]*proto.TargetTargetInfo, 0, len(list.TargetInfos))
	for _, target := range list.TargetInfos {
		if target.Type == proto.TargetTargetInfoTypePage && (s.identity == nil || target.TargetID != s.identity.probeTargetID) {
			targets = append(targets, target)
		}
	}
	return targets, nil
}

func (s *running) dropPageLocked(id string) {
	if p := s.pages[id]; p != nil {
		p.clearRefs()
	}
	delete(s.pages, id)
	if s.active == id {
		s.active = ""
	}
	if s.active == "" {
		for id := range s.pages {
			s.active = id
			break
		}
	}
}
