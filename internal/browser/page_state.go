package browser

import (
	"context"
	"github.com/go-rod/rod"
	"github.com/google/uuid"
	"strconv"
	"sync"
	"time"
)

type pageState struct {
	id       string
	page     *rod.Page
	revision int
	refs     map[string]*rod.Element
	refOrder []string
	mu       sync.Mutex
	cursor   point
}

func (p *pageState) rev() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.revision
}

func (p *pageState) clearRefs() {
	p.mu.Lock()
	p.refs = map[string]*rod.Element{}
	p.refOrder = nil
	p.mu.Unlock()
}
func (p *pageState) trimRefs(limit int) {
	p.mu.Lock()
	discard := []*rod.Element{}
	for len(p.refs) > limit && len(p.refOrder) > 0 {
		oldest := p.refOrder[0]
		p.refOrder = p.refOrder[1:]
		if element := p.refs[oldest]; element != nil {
			discard = append(discard, element)
			delete(p.refs, oldest)
		}
	}
	p.mu.Unlock()
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, element := range discard {
		if cleanup.Err() != nil {
			break
		}
		_ = element.Context(cleanup).Release()
	}
}

func (p *pageState) navigated() {
	p.mu.Lock()
	p.revision++
	p.refs = map[string]*rod.Element{}
	p.refOrder = nil
	p.mu.Unlock()
}
func (p *pageState) keep(revision int, el *rod.Element) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.revision != revision {
		return "", false
	}
	ref := p.id + ":" + strconv.Itoa(revision) + ":" + uuid.NewString()[:8]
	p.refs[ref] = el
	p.refOrder = append(p.refOrder, ref)
	return ref, true
}
func (p *pageState) lookup(ref string) (*rod.Element, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refs[ref], p.revision
}
func (p *pageState) pointer() point {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cursor
}
func (p *pageState) setPointer(value point) {
	p.mu.Lock()
	p.cursor = value
	p.mu.Unlock()
}
