package browser

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

type nodeReference struct {
	document frameDocument
	backend  proto.DOMBackendNodeID
	used     time.Time
}

type locatedNode struct {
	element  *nodeHandle
	document frameDocument
	backend  proto.DOMBackendNodeID
}

func (p *pageState) keepNodeLocked(doc frameDocument, backend proto.DOMBackendNodeID, now time.Time) (string, error) {
	current := p.documents[doc.frame]
	if current.epoch != doc.epoch || current.backend != doc.backend {
		return "", failure("stale_observation", "The frame changed during observation. Observe again.")
	}
	if p.nodeRefs == nil {
		p.nodeRefs = map[nodeKey]string{}
	}
	key := nodeKey{frame: doc.frame, epoch: doc.epoch, backend: backend}
	if ref, exists := p.nodeRefs[key]; exists {
		if node, ok := p.nodes[ref]; ok {
			node.used = now
			p.nodes[ref] = node
			return ref, nil
		}
	}
	p.nodeCounter++
	ref := fmt.Sprintf("%s:%s-%d:%d", p.id, doc.frame, doc.epoch, p.nodeCounter)
	p.nodes[ref] = nodeReference{document: doc, backend: backend, used: now}
	p.nodeRefs[key] = ref
	return ref, nil
}

func (p *pageState) keepNode(doc frameDocument, backend proto.DOMBackendNodeID) (string, error) {
	p.mu.Lock()
	ref, err := p.keepNodeLocked(doc, backend, time.Now())
	needTrim := len(p.nodes) > domain.ReferencesPerPage
	p.mu.Unlock()
	if err == nil && needTrim && p.owner != nil {
		p.owner.trimObservationState()
	}
	return ref, err
}

func (p *pageState) keepNodes(doc frameDocument, backends []proto.DOMBackendNodeID) ([]string, error) {
	p.mu.Lock()
	base := time.Now()
	refs := make([]string, len(backends))
	for i, backend := range backends {
		ref, err := p.keepNodeLocked(doc, backend, base.Add(time.Duration(i)))
		if err != nil {
			p.mu.Unlock()
			return nil, err
		}
		refs[i] = ref
	}
	needTrim := len(p.nodes) > domain.ReferencesPerPage
	p.mu.Unlock()
	if needTrim && p.owner != nil {
		p.owner.trimObservationState()
	}
	return refs, nil
}

func nodeRefSequence(ref string) int64 {
	idx := strings.LastIndexByte(ref, ':')
	if idx < 0 {
		return 0
	}
	n, _ := strconv.ParseInt(ref[idx+1:], 10, 64)
	return n
}

// A large refresh can retire hundreds of handles at once. Order their ages
// once per overflowing budget. The ordinary case only needs a count.
type refAge struct {
	page *pageState
	ref  string
	used time.Time
}

func (p *pageState) appendAgesLocked(dst []refAge) []refAge {
	for ref, node := range p.nodes {
		dst = append(dst, refAge{p, ref, node.used})
	}
	return dst
}

func expiredRefs(refs []refAge, limit int) []refAge {
	if len(refs) <= limit {
		return nil
	}
	slices.SortFunc(refs, func(a, b refAge) int {
		if order := a.used.Compare(b.used); order != 0 {
			return order
		}
		if order := cmp.Compare(nodeRefSequence(a.ref), nodeRefSequence(b.ref)); order != 0 {
			return order
		}
		return cmp.Compare(a.ref, b.ref)
	})
	return refs[:len(refs)-limit]
}

func (p *pageState) expireLocked(ref refAge) {
	// A locator may have refreshed a reference during the session-wide sort.
	if node, ok := p.nodes[ref.ref]; ok && node.used.Equal(ref.used) {
		delete(p.nodeRefs, nodeKey{node.document.frame, node.document.epoch, node.backend})
		delete(p.nodes, ref.ref)
	}
}

func (s *running) trimObservationState() {
	s.trimMu.Lock()
	defer s.trimMu.Unlock()
	s.mu.Lock()
	pages := make([]*pageState, 0, len(s.pages))
	for _, p := range s.pages {
		pages = append(pages, p)
	}
	s.mu.Unlock()

	// Hold just one page lock at a time. Recheck both budgets after eviction
	// because another page can publish a new snapshot while the sort runs.
	refs := s.trimScratch
	s.trimScratch = nil
	// Reuse the temporary sort buffer for another refresh in this session.
	// Clear page pointers even if the final sort used a shorter slice.
	defer func() {
		if cap(refs) > 0 && cap(refs) <= 2*domain.ReferencesPerSession {
			clear(refs[:cap(refs)])
			s.trimScratch = refs[:0]
		}
	}()
	for {
		count, size := 0, 0
		var oldest refAge
		for _, p := range pages {
			p.mu.Lock()
			if len(p.nodes) > domain.ReferencesPerPage {
				if cap(refs) < len(p.nodes) {
					refs = make([]refAge, 0, len(p.nodes))
				}
				refs = p.appendAgesLocked(refs[:0])
				for _, candidate := range expiredRefs(refs, domain.ReferencesPerPage) {
					p.expireLocked(candidate)
				}
			}
			count += len(p.nodes)
			for key, base := range p.baselines {
				size += base.bytes
				if oldest.page == nil || base.used.Before(oldest.used) {
					oldest = refAge{p, key, base.used}
				}
			}
			p.mu.Unlock()
		}
		if count <= domain.ReferencesPerSession && size <= domain.ObservationCacheBytes {
			return
		}
		if count > domain.ReferencesPerSession {
			if cap(refs) < count {
				refs = make([]refAge, 0, count)
			}
			refs = refs[:0]
			for _, p := range pages {
				p.mu.Lock()
				refs = p.appendAgesLocked(refs)
				p.mu.Unlock()
			}
			for _, candidate := range expiredRefs(refs, domain.ReferencesPerSession) {
				candidate.page.mu.Lock()
				candidate.page.expireLocked(candidate)
				candidate.page.mu.Unlock()
			}
		}
		if size > domain.ObservationCacheBytes && oldest.page != nil {
			p := oldest.page
			p.mu.Lock()
			if base, ok := p.baselines[oldest.ref]; ok && base.used.Equal(oldest.used) {
				delete(p.baselines, oldest.ref)
			}
			p.mu.Unlock()
		}
	}
}
