package browser

import (
	"fmt"
	"testing"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
)

func referenceFixture(tb testing.TB, count, nodes int) (*running, []*pageState) {
	tb.Helper()
	s := &running{pages: map[string]*pageState{}}
	pages := make([]*pageState, count)
	for i := range pages {
		doc := frameDocument{frame: "top", epoch: 1, backend: 1}
		p := &pageState{id: fmt.Sprintf("tab%d", i), owner: s, nodes: map[string]nodeReference{}, documents: map[proto.PageFrameID]frameDocument{"top": doc}, baselines: map[string]observationBaseline{}}
		s.pages[p.id] = p
		pages[i] = p
		for j := range nodes {
			if _, err := p.keepNodeLocked(doc, proto.DOMBackendNodeID(j+1), time.Unix(int64(i), int64(j))); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return s, pages
}

func TestObservationReferenceEvictionPreservesRecentlyUsedHandles(t *testing.T) {
	s, pages := referenceFixture(t, 4, 700)
	// All pages initially exceed the 600-handle page cap. Reuse an old node
	// on the oldest page before enforcing the 2,000-handle session cap.
	oldest := pages[0]
	key := nodeKey{"top", 1, 1}
	ref := oldest.nodeRefs[key]
	if got, err := oldest.keepNodeLocked(oldest.documents["top"], 1, time.Unix(10, 0)); err != nil || got != ref {
		t.Fatal("reuse", err)
	}
	for i, p := range pages {
		p.baselines["full"] = observationBaseline{used: time.Unix(int64(i), 0), bytes: domain.ObservationCacheBytes/3 + 1}
	}
	s.trimObservationState()
	for i, p := range pages {
		if len(p.nodes) != len(p.nodeRefs) || len(p.nodes) > domain.ReferencesPerPage {
			t.Fatalf("bad maps on %s: %d and %d", p.id, len(p.nodes), len(p.nodeRefs))
		}
		for key, ref := range p.nodeRefs {
			if got, ok := p.nodes[ref]; !ok || got.backend != key.backend {
				t.Fatalf("bad reverse reference on %s", p.id)
			}
		}
		want := domain.ReferencesPerPage
		if i == 0 {
			want = domain.ReferencesPerSession - 3*domain.ReferencesPerPage
		}
		if len(p.nodes) != want {
			t.Fatalf("on %s got %d nodes, want %d", p.id, len(p.nodes), want)
		}
		if _, exists := p.baselines["full"]; exists != (i >= 2) {
			t.Fatalf("baseline eviction order on %s", p.id)
		}
	}
	if oldest.nodeRefs[key] != ref || oldest.nodeRefs[nodeKey{"top", 1, 501}] != "" || oldest.nodeRefs[nodeKey{"top", 1, 502}] == "" {
		t.Fatal("did not retain exactly the most recently used references")
	}
}

func BenchmarkObservationRefChurn(b *testing.B) {
	s, pages := referenceFixture(b, 4, 500)
	p := pages[0]
	doc := p.documents["top"]
	older := make([]proto.DOMBackendNodeID, 500)
	newer := make([]proto.DOMBackendNodeID, 500)
	for i := range older {
		older[i] = proto.DOMBackendNodeID(i + 1)
		newer[i] = proto.DOMBackendNodeID(i + 501)
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, other := range pages[1:] {
			if _, err := other.keepNodes(doc, older); err != nil {
				b.Fatal(err)
			}
		}
		ids, err := p.keepNodes(doc, newer)
		if err != nil || len(ids) != len(newer) {
			b.Fatal("missing nodes", err)
		}
		s.trimObservationState()
		if len(p.nodes) != len(newer) || p.nodes[ids[0]].backend != newer[0] {
			b.Fatal("wrong live references")
		}
		older, newer = newer, older
	}
}
