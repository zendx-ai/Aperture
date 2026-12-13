package browser

import (
	"fmt"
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

func olderNodeRef(candidateRef string, candidateAt time.Time, bestRef string, bestAt time.Time) bool {
	if bestRef == "" || candidateAt.Before(bestAt) {
		return true
	}
	return candidateAt.Equal(bestAt) && nodeRefSequence(candidateRef) < nodeRefSequence(bestRef)
}

func (p *pageState) trimNodes(limit int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.nodes) > limit {
		var oldest string
		var at time.Time
		for ref, node := range p.nodes {
			if olderNodeRef(ref, node.used, oldest, at) {
				oldest = ref
				at = node.used
			}
		}
		if node, ok := p.nodes[oldest]; ok {
			delete(p.nodeRefs, nodeKey{node.document.frame, node.document.epoch, node.backend})
		}
		delete(p.nodes, oldest)
	}
}

func (s *running) trimObservationState() {
	s.mu.Lock()
	pages := make([]*pageState, 0, len(s.pages))
	for _, p := range s.pages {
		pages = append(pages, p)
	}
	s.mu.Unlock()
	for _, p := range pages {
		p.trimNodes(domain.ReferencesPerPage)
	}
	for {
		count := 0
		bytes := 0
		var refPage, cachePage *pageState
		var oldestRef, oldestCache string
		var refAt, cacheAt time.Time
		for _, p := range pages {
			p.mu.Lock()
			count += len(p.nodes)
			for ref, node := range p.nodes {
				if olderNodeRef(ref, node.used, oldestRef, refAt) {
					refPage = p
					oldestRef = ref
					refAt = node.used
				}
			}
			for key, base := range p.baselines {
				bytes += base.bytes
				if cachePage == nil || base.used.Before(cacheAt) {
					cachePage = p
					oldestCache = key
					cacheAt = base.used
				}
			}
			p.mu.Unlock()
		}
		if count <= domain.ReferencesPerSession && bytes <= domain.ObservationCacheBytes {
			return
		}
		if count > domain.ReferencesPerSession && refPage != nil {
			refPage.mu.Lock()
			if node, ok := refPage.nodes[oldestRef]; ok && node.used.Equal(refAt) {
				delete(refPage.nodeRefs, nodeKey{node.document.frame, node.document.epoch, node.backend})
				delete(refPage.nodes, oldestRef)
			}
			refPage.mu.Unlock()
		}
		if bytes > domain.ObservationCacheBytes && cachePage != nil {
			cachePage.mu.Lock()
			if base, ok := cachePage.baselines[oldestCache]; ok && base.used.Equal(cacheAt) {
				delete(cachePage.baselines, oldestCache)
			}
			cachePage.mu.Unlock()
		}
	}
}
