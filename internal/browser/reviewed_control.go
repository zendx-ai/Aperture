package browser

import (
	"context"

	"aperture/internal/domain"
)

// A ref identifies a DOM node. The same node can become a different
// control in a focus or pointer handler. Keep the reviewed description
// from the bounded observation cache, without retaining a field value.
type controlReview struct {
	guard                      *targetGuard
	name, role, tag, inputType string
	fill                       bool
}

func changedControl() error {
	return failure("stale_target", "The reviewed control changed or expired. Check the page and review again.")
}

func (g *targetGuard) review(snapshotID string, action domain.BrowserAction) (*controlReview, error) {
	if g == nil || g.node.document.parent != "" || (action.Type != "click" && action.Type != "fill") {
		return nil, changedControl()
	}
	g.page.mu.Lock()
	defer g.page.mu.Unlock()
	for _, baseline := range g.page.baselines {
		snapshot := &baseline.snapshot
		if snapshot.SnapshotID != snapshotID || snapshot.Revision != g.revision || snapshot.PageID != g.page.id {
			continue
		}
		if snapshot.Truncated || snapshot.Coverage == nil || len(snapshot.Coverage.ExcludedOrigins) > 0 || len(snapshot.Coverage.UnavailableFrames) > 0 {
			return nil, changedControl()
		}
		for _, el := range snapshot.Elements {
			if el.Ref != action.Ref {
				continue
			}
			if el.Sensitive || len(el.Frame.Path) > 0 || el.Frame.Origin != g.node.document.origin || el.Name == "" {
				return nil, changedControl()
			}
			if action.Type == "fill" && el.Tag != "textarea" && !(el.Tag == "input" && (el.Type == "text" || el.Type == "search")) {
				return nil, changedControl()
			}
			return &controlReview{
				guard: g, name: el.Name, role: el.Role, tag: el.Tag,
				inputType: el.Type, fill: action.Type == "fill",
			}, nil
		}
	}
	return nil, changedControl()
}

// Run immediately before input, including after focus, pointer entry and
// between successive insertions. Ordinary actions carry no review.
func (r *controlReview) check(ctx context.Context, dispatching bool) error {
	if err := r.guard.verifyCachedState(ctx); err != nil {
		return err
	}
	var current domain.ElementReference
	err := nodeJSON(ctx, r.guard.node.element, `function(requireFocus){`+jsPublish+`
		if(!this.isConnected||this.ownerDocument!==document||!visible(this)||sensitive(this)||
			this.matches(':disabled')||this.getAttribute('aria-disabled')==='true')return {};
		if(requireFocus&&(this.readOnly||this.getRootNode().activeElement!==this))return {};
		return metadata(this,false);
	}`, []any{dispatching && r.fill}, &current)
	if err != nil || current.Name != r.name || current.Tag != r.tag || current.Role != r.role || current.Type != r.inputType || current.Sensitive {
		return changedControl()
	}
	return r.guard.verifyCachedState(ctx)
}
