package browser

import (
	"context"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"sync"
)

type pageState struct {
	opened           uint64
	id               string
	page             *rod.Page
	revision         int
	documentRevision int
	owner            *running
	documents        map[proto.PageFrameID]frameDocument
	pageEnabled      map[proto.TargetSessionID]bool
	topFrame         proto.PageFrameID
	topNavSeq        uint64
	anyNavSeq        uint64
	nodes            map[string]nodeReference
	nodeRefs         map[nodeKey]string
	baselines        map[string]observationBaseline
	documentCounter  uint64
	nodeCounter      uint64
	observationMu    sync.Mutex
	mu               sync.Mutex
	locatorAttached  bool
	eventsCancel     context.CancelFunc
	lastTopLoader    proto.NetworkLoaderID
	cursor           point
	cursorSet        bool
}

type nodeKey struct {
	frame   proto.PageFrameID
	epoch   uint64
	backend proto.DOMBackendNodeID
}

func (p *pageState) rev() int {
	revision, _ := p.revisions()
	return revision
}

func (p *pageState) revisions() (revision, document int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revision, p.documentRevision
}

func (p *pageState) routeChanged(frame proto.PageFrameID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if frame != "" && (frame == p.topFrame || frame == proto.PageFrameID(p.page.TargetID)) {
		p.revision++
	}
}

func (p *pageState) clearRefs() {
	p.mu.Lock()
	clear(p.nodes)
	clear(p.nodeRefs)
	clear(p.baselines)
	p.locatorAttached = false
	if p.eventsCancel != nil {
		p.eventsCancel()
		p.eventsCancel = nil
	}
	p.mu.Unlock()
}
func (p *pageState) navigated() {
	p.mu.Lock()
	p.revision++
	p.documentRevision = p.revision
	for id, doc := range p.documents {
		if doc.parent == "" {
			p.invalidateFrameLocked(id)
		}
	}
	p.mu.Unlock()
}
func (p *pageState) pointer() point {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cursor
}
func (p *pageState) setPointer(value point) {
	p.mu.Lock()
	p.cursor = value
	p.cursorSet = true
	p.mu.Unlock()
}

func (p *pageState) pointerState() (point, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cursor, p.cursorSet
}

func (p *pageState) topNavCounter() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.topNavSeq
}

func (p *pageState) navCounters() (topSeq, anySeq uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.topNavSeq, p.anyNavSeq
}
