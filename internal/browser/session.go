package browser

import (
	"aperture/internal/domain"
	"aperture/internal/proxyrelay"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

type running struct {
	virtual                *virtualDisplay
	publicProof            atomic.Pointer[publicReadProof]
	loading                *loadingController
	trimMu                 sync.Mutex
	trimScratch            []refAge // cleared before releasing trimMu
	executionMu            sync.Mutex
	executionContexts      map[executionKey]*proto.RuntimeExecutionContextDescription
	executionChanged       chan struct{}
	runtimeEnableMu        sync.Mutex
	runtimeEnabled         bool
	runtimeEnabledReason   domain.RuntimeEnabledReason
	diagnosticConsoleDrops atomic.Int64
	transportConsoleDrops  *atomic.Int64
	diagnosticNetworkDrops atomic.Int64
	diagnosticChunkDrops   atomic.Uint64
	diagnosticMu           sync.Mutex
	diagnostics            *sessionDiagnostics
	runtime                *Runtime
	dialogMu               sync.Mutex
	dialogPolicy           domain.DialogPolicy
	dialogs                map[string]*pendingDialog
	dialogOrder            []string
	dialogSignal           chan struct{}
	dialogHistory          []domain.DialogEvent
	windowMu               sync.Mutex
	launched               bool
	humanWindow            bool
	input                  domain.RuntimeLaunch
	behavior               naturalRhythm
	loadingMu              sync.RWMutex
	browser                *rod.Browser
	cdpEndpoint            string
	launcher               *launcher.Launcher
	version                string
	pages                  map[string]*pageState
	nextTab                uint64
	active                 string
	metrics                domain.SessionMetrics
	lastMemory             time.Time
	recorder               *recorder
	recorded               []domain.RuntimeArtifact
	ownerSaved             bool
	proxyRelay             *proxyrelay.Relay
	androidForward         *androidForwardHandle
	identity               *nativeIdentity
	browserContextID       proto.BrowserBrowserContextID
	stopping               bool
	targets                map[proto.TargetTargetID]*coordinatedTarget
	targetSessions         map[proto.TargetSessionID]*coordinatedTarget
	classifications        map[proto.TargetTargetID]bool
	identityReady          chan struct{}
	bootstrapReady         chan struct{}
	bootstrapTarget        proto.TargetTargetID
	coordinatorCancel      context.CancelFunc
	sendCDP                func(session, method string, params any) func(context.Context) ([]byte, error)
	coverage               domain.IdentityCoverage
	display                domain.DisplayConfiguration
	geometries             map[proto.TargetTargetID]domain.SessionGeometry
	terminateOnce          sync.Once
	runOrigins             map[string]bool
	enginePolicy           nativeProfilePolicy
	solver                 *challengeSolver
	mu                     sync.Mutex
	previewMu              sync.Mutex
	previewFrames          []previewFrameSnapshot
	screencast             *screencastState
	screencastEpoch        atomic.Uint64
	inputBatchUnsupported  atomic.Bool
}

type previewFrameSnapshot struct {
	id        string
	pageID    string
	docKey    string
	cssWidth  int
	cssHeight int
	scrollX   float64
	scrollY   float64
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

func (s *running) addPage(p *rod.Page) *pageState {
	s.mu.Lock()
	for _, v := range s.pages {
		if v.page.TargetID == p.TargetID {
			s.mu.Unlock()
			return v
		}
	}
	s.nextTab++
	state := &pageState{
		opened:           s.nextTab,
		id:               uuid.NewString(),
		page:             p,
		owner:            s,
		revision:         1,
		documentRevision: 1,
		documents:        map[proto.PageFrameID]frameDocument{},
		pageEnabled:      map[proto.TargetSessionID]bool{},
		nodes:            map[string]nodeReference{},
		nodeRefs:         map[nodeKey]string{},
		baselines:        map[string]observationBaseline{},
	}

	s.pages[state.id] = state
	if s.active == "" {
		s.active = state.id
	}
	s.mu.Unlock()
	return state
}

func (s *running) syncPages(ctx context.Context) error {
	_, err := s.syncPagesAndTargets(ctx, false)
	return err
}

func (s *running) syncPagesAndTargets(ctx context.Context, waitScope bool) ([]*proto.TargetTargetInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s.mu.Lock()
	scoped := len(s.runOrigins) > 0 && !domain.IsHumanInput(ctx)
	s.mu.Unlock()
	var targets []*proto.TargetTargetInfo
	for {
		var e error
		targets, e = s.pageTargets(ctx)
		if e != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("target listing: %w", ctx.Err())
			}
			return nil, e
		}
		uncommitted := false
		for _, target := range targets {
			// An empty URL is a navigation that has not committed. Track the page;
			// scoped Runs wait for its commit when waitScope is set. People are not scope-checked.
			if target.URL == "" {
				uncommitted = true
				continue
			}
			if !domain.IsHumanInput(ctx) {
				if err := s.allowsURL(target.URL); err != nil {
					return nil, err
				}
			}
		}
		if !waitScope || !scoped || !uncommitted {
			break
		}
		select {
		case <-ctx.Done():
			return nil, inspectionError(ctx, ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	seen := make(map[proto.TargetTargetID]bool, len(targets))
	for _, target := range targets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		seen[target.TargetID] = true
		p, e := s.pageFromTarget(ctx, target.TargetID)
		if e != nil {
			return nil, fmt.Errorf("page attach: %w", e)
		}
		s.addPage(p)
	}
	s.mu.Lock()
	for id, p := range s.pages {
		if !seen[p.page.TargetID] {
			s.dropPageLocked(id)
		}
	}
	s.mu.Unlock()
	return targets, nil
}

func (s *running) pageFromTarget(ctx context.Context, id proto.TargetTargetID) (*rod.Page, error) {
	target, err := s.waitTarget(ctx, id)
	if err != nil {
		return nil, err
	}
	if !target.included {
		return nil, failure("PAGE_CLOSED", "This target is outside the profile's browsing context.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.pages {
		if p.page.TargetID == id {
			return p.page, nil
		}
	}
	return nil, failure("PAGE_CLOSED", "The selected page is no longer open.")
}

func (r *Runtime) Info(ctx context.Context, id string) (domain.RuntimeSessionInfo, error) {
	s, e := r.get(id)
	if e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	// The listing already carries each tab's URL and title. Only re-read
	// tabs added or navigated while we synchronized the session.
	s.mu.Lock()
	revisions := make(map[*pageState]int, len(s.pages))
	for _, p := range s.pages {
		revisions[p] = p.rev()
	}
	s.mu.Unlock()
	targets, e := s.syncPagesAndTargets(ctx, false)
	if e != nil {
		return domain.RuntimeSessionInfo{}, inspectionError(ctx, e)
	}
	listed := make(map[proto.TargetTargetID]*proto.TargetTargetInfo, len(targets))
	for _, target := range targets {
		listed[target.TargetID] = target
	}
	s.mu.Lock()
	s.launched = true
	activePage := s.pages[s.active]
	dialogOpen := len(s.dialogs) > 0
	s.mu.Unlock()
	// Geometry and memory are optional measurements. Keep a share of a
	// short caller deadline for current tab metadata and the response.
	measure := ctx
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 8*time.Second {
		var cancel context.CancelFunc
		measure, cancel = context.WithTimeout(ctx, time.Until(deadline)*3/4)
		defer cancel()
	}
	if activePage != nil && !dialogOpen {
		s.correctGeometry(measure, activePage.page)
	}
	s.mu.Lock()
	list := make([]*pageState, 0, len(s.pages))
	for _, p := range s.pages {
		list = append(list, p)
	}
	active := s.active
	metrics := s.metrics
	recording := s.recorder != nil && s.recorder.active.Load()
	coverage := s.coverage
	runtimeEnabled, runtimeReason := s.runtimeEnabled, s.runtimeEnabledReason
	coverage.Gaps = append([]domain.IdentityGap{}, s.coverage.Gaps...)
	var geometry *domain.SessionGeometry
	if p := s.pages[active]; p != nil {
		if g, ok := s.geometries[p.page.TargetID]; ok {
			geometry = &g
		}
	}
	sample := time.Since(s.lastMemory) > 5*time.Second
	if sample {
		s.lastMemory = time.Now()
	}
	s.mu.Unlock()
	if loading := s.currentLoading(); loading != nil && loading.overrides != nil {
		metrics.ActiveOverrides = loading.overrides.enabledCount()
	}
	// Map iteration order changes between reads. Window commands and the
	// tab strip must agree on which surviving tab is next.
	slices.SortFunc(list, func(a, b *pageState) int { return cmp.Compare(a.opened, b.opened) })
	pages := make([]domain.PageInfo, 0, len(list))
	for _, p := range list {
		// A concurrent navigation may invalidate this read. Never stamp an
		// old address with the revision of a newer route.
		revision, documentRevision := p.revisions()
		info := listed[p.page.TargetID]
		if previous, ok := revisions[p]; !ok || previous != revision || info == nil {
			var err error
			info, err = p.page.Context(ctx).Info()
			if err != nil || info == nil {
				continue
			}
		}
		pages = append(pages, domain.PageInfo{ID: p.id, Revision: revision, DocumentRevision: documentRevision, URL: domain.PublicURL(info.URL), Title: info.Title})
	}
	if sample {
		if s.worker() {
			metrics.MemoryMB = workerMemory(measure, id)
			metrics.MemorySource = "Docker container memory; includes browser and display helpers"
			if metrics.MemoryMB == nil {
				metrics.MemorySource = "Docker memory unavailable"
			}
		} else {
			metrics.MemoryMB, metrics.PhysicalFootprintMB = nativeMemory(measure, s.browser)
			metrics.MemorySource = "Browser process RSS sum; shared pages may be counted more than once"
			if metrics.MemoryMB == nil {
				metrics.MemorySource = "Native browser memory unavailable"
			}
		}
		s.mu.Lock()
		s.metrics.MemoryMB = metrics.MemoryMB
		s.metrics.MemorySource = metrics.MemorySource
		s.metrics.PhysicalFootprintMB = metrics.PhysicalFootprintMB
		s.mu.Unlock()
	}
	var pageID *string
	if active != "" {
		pageID = &active
	}
	if e = checkContext(ctx); e != nil {
		return domain.RuntimeSessionInfo{}, e
	}
	return domain.RuntimeSessionInfo{RuntimeEnabled: runtimeEnabled, RuntimeEnabledReason: runtimeReason, Challenge: s.challengeSnapshot(), Identity: coverage, Geometry: geometry, Version: s.version, EngineFamily: s.enginePolicy.Family, Qualification: s.enginePolicy.qualification(), KeychainMode: s.enginePolicy.KeychainMode, Pages: pages, ActivePageID: pageID, Metrics: metrics, Recording: recording}, nil
}

func nativeMemory(ctx context.Context, b *rod.Browser) (*float64, *float64) {
	if b == nil || runtime.GOOS == "windows" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	info, e := (proto.SystemInfoGetProcessInfo{}).Call(b.Context(ctx))
	if e != nil {
		return nil, nil
	}
	pids := []int{}
	for _, process := range info.ProcessInfo {
		if process.ID > 1 {
			pids = append(pids, process.ID)
		}
	}
	if len(pids) == 0 {
		return nil, nil
	}
	n, ok := processResidentKB(ctx, pids)
	if !ok || n <= 0 {
		return nil, nil
	}
	v := math.Round(n/1024*100) / 100
	return &v, processFootprintMB(ctx, pids)
}

func (s *running) worker() bool { return s.input.Profile.Engine == "fingerprint" }

func (s *running) shouldActivateTab() bool {
	return s.worker() || s.virtual != nil || s.input.Display == domain.DisplayHeadless
}

func (s *running) browserURL(u string) string {
	if s.worker() {
		return workerURL(u)
	}
	return u
}

func (s *running) macShortcuts() bool {
	return s.input.Profile.Engine.IsNative() && runtime.GOOS == "darwin"
}

func (s *running) openPage(ctx context.Context) (_ *pageState, err error) {
	created, err := (s.newTarget()).Call(s.browser.Context(ctx))
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			_, _ = (proto.TargetCloseTarget{TargetID: created.TargetID}).Call(s.browser.Context(cleanup))
		}
	}()
	page, err := s.pageFromTarget(ctx, created.TargetID)
	if err != nil {
		return nil, err
	}
	if s.shouldActivateTab() {
		if err := (proto.TargetActivateTarget{TargetID: page.TargetID}).Call(s.browser.Context(ctx)); err != nil {
			return nil, err
		}
	}
	state := s.addPage(page)
	s.mu.Lock()
	launching := !s.launched
	s.mu.Unlock()
	if launching || s.input.Display == domain.DisplayBackground {
		s.measureGeometry(ctx, page, true)
	}
	return state, nil
}

func (s *running) pageTargets(ctx context.Context) ([]*proto.TargetTargetInfo, error) {
	list, err := (proto.TargetGetTargets{}).Call(s.browser.Context(ctx))
	if err != nil {
		return nil, err
	}
	targets := make([]*proto.TargetTargetInfo, 0, len(list.TargetInfos))
	for _, target := range list.TargetInfos {
		if target.Type == proto.TargetTargetInfoTypePage && s.includedTarget(target, "") && (s.identity == nil || target.TargetID != s.identity.probeTargetID) {
			targets = append(targets, target)
		}
	}
	return targets, nil
}

func (s *running) dropPageLocked(id string) {
	if p := s.pages[id]; p != nil {
		delete(s.geometries, p.page.TargetID)
		p.clearRefs()
	}
	delete(s.pages, id)
	if s.active == id {
		s.active = ""
	}
	if s.active == "" {
		for id := range s.pages {
			if s.active == "" || id < s.active {
				s.active = id
			}
		}
	}
}

// Rod's vendored protocol predates focus. Keep the field on the wire so a
// background window cannot activate when Target.createTarget supports it.
type targetCreateRequest struct {
	proto.TargetCreateTarget
	Focus *bool `json:"focus,omitempty"`
}

func (request targetCreateRequest) Call(client proto.Client) (*proto.TargetCreateTargetResult, error) {
	ctx := context.Background()
	if contextual, ok := client.(proto.Contextable); ok {
		ctx = contextual.GetContext()
	}
	raw, err := client.Call(ctx, "", "Target.createTarget", request)
	if err != nil {
		return nil, err
	}
	var result proto.TargetCreateTargetResult
	err = json.Unmarshal(raw, &result)
	return &result, err
}

func (s *running) newTarget() targetCreateRequest {
	background := s.input.Display == domain.DisplayBackground
	request := targetCreateRequest{TargetCreateTarget: proto.TargetCreateTarget{URL: "about:blank", NewWindow: background, Background: background}}
	if background {
		request.Focus = new(false)
	}
	return request
}
