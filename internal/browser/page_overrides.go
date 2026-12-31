package browser

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"aperture/internal/domain"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

const overrideLimit = 16

// The catalog belongs to one session and control generation. The only
// contents admitted here are explicitly offered test resources.
type pageOverrides struct {
	mu         sync.Mutex
	origin     string
	generation int
	epoch      uint64
	full       bool
	sources    map[string]*overrideSource
	pending    map[offeredRequest]time.Time
	preview    *domain.OverridePreview
	expires    time.Time
}

type overrideSource struct {
	resource    domain.OverrideResource
	original    string
	replacement string
	activation  string
}

type offeredRequest struct {
	target  proto.TargetSessionID
	network proto.NetworkRequestID
	url     string
	kind    string
}

func newPageOverrides(origin string) *pageOverrides {
	return &pageOverrides{origin: origin, sources: make(map[string]*overrideSource), pending: make(map[offeredRequest]time.Time)}
}

func (p *pageOverrides) handoff(generation int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation >= generation {
		return
	}
	if p.generation != 0 {
		p.epoch++
		clear(p.sources)
		clear(p.pending)
		p.preview = nil
		p.full = false
	}
	p.generation = generation
}

// Only ask for a response pause after admitting the corresponding request.
// A handoff clears the admission even if no headers have arrived yet.
func (p *pageOverrides) admit(key offeredRequest) bool {
	if !offeredURL(p.origin, key.url) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if key.network == "" {
		p.removeLocked(key.kind + " " + key.url)
		return false
	}
	now := time.Now()
	if len(p.pending) >= 512 {
		// A canceled load may have no matching response pause.
		for k, deadline := range p.pending {
			if !deadline.After(now) {
				p.removeLocked(k.kind + " " + k.url)
				delete(p.pending, k)
			}
		}
		if len(p.pending) >= 512 {
			p.removeLocked(key.kind + " " + key.url)
			return false
		}
	}
	p.pending[key] = now.Add(2 * time.Minute)
	return true
}

func (p *pageOverrides) consume(key offeredRequest) (uint64, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	deadline, ok := p.pending[key]
	delete(p.pending, key)
	// An expired request belongs to this controller. An unknown request
	// can predate a handoff and must leave the new controller's catalog alone.
	if ok && !deadline.After(time.Now()) {
		p.removeLocked(key.kind + " " + key.url)
		return p.epoch, false
	}
	return p.epoch, ok
}

func (p *pageOverrides) enabledCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, item := range p.sources {
		if item.resource.Enabled {
			n++
		}
	}
	return n
}

func (p *pageOverrides) removeLocked(key string) {
	if source := p.sources[key]; source != nil {
		if p.preview != nil && p.preview.SourceID == source.resource.ID {
			p.preview = nil
		}
		delete(p.sources, key)
		p.full = false
	}
}

// A missing, unapproved or changed response can never inherit an edit.
func (p *pageOverrides) observe(epoch uint64, kind, url string, body *string) *overrideSource {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.epoch != epoch {
		return nil
	}
	key := kind + " " + url
	old := p.sources[key]
	if body == nil {
		p.removeLocked(key)
		return nil
	}
	if old != nil && old.original == *body {
		if old.resource.Enabled {
			copy := *old
			return &copy
		}
		return nil
	}
	status := "ready"
	if old != nil {
		p.removeLocked(key)
		status = "changed"
	}
	if len(p.sources) >= overrideLimit {
		p.full = true
		return nil
	}
	p.sources[key] = &overrideSource{
		resource: domain.OverrideResource{ID: uuid.NewString(), URL: url, Resource: kind, Bytes: len(*body), State: status},
		original: *body,
	}
	return nil
}

// Order the actual socket write against handoff, replacement and disable.
// Never hold the catalog while waiting for Chrome to answer.
func (p *pageOverrides) dispatch(client targetSession, req proto.FetchFulfillRequest, used *overrideSource) func(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry := p.byID(used.resource.ID)
	if client.ctx.Err() != nil || client.browser.sendCDP == nil || entry == nil || !entry.resource.Enabled || entry.activation != used.activation {
		return nil
	}
	return client.send(req)
}

func (p *pageOverrides) applied(used *overrideSource) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r := used.resource
	entry := p.sources[r.Resource+" "+r.URL]
	if entry != nil && entry.resource.ID == r.ID && entry.resource.Enabled && entry.activation == used.activation {
		entry.resource.Applied++
	}
}

func (p *pageOverrides) byID(id string) *overrideSource {
	for _, v := range p.sources {
		if v.resource.ID == id {
			return v
		}
	}
	return nil
}

func (p *pageOverrides) makePreview(in domain.PageOverrideInput) (*domain.OverridePreview, error) {
	source := p.byID(in.SourceID)
	if source == nil {
		return nil, failure("source_changed", "Select a current test resource and preview it again.")
	}
	if in.Content == nil || len(*in.Content) > domain.MaxOverrideBytes || !utf8.ValidString(*in.Content) || strings.ContainsRune(*in.Content, 0) {
		return nil, failure("validation_error", "Supply UTF-8 text up to 128 KiB.")
	}
	before, after := source.original, *in.Content
	matches := 1
	switch in.Mode {
	case "replace":
		if len(in.Find) == 0 || len(in.Find) > domain.MaxOverrideBytes {
			return nil, failure("validation_error", "Enter the exact text to find.")
		}
		matches = strings.Count(before, in.Find)
		if matches == 0 {
			return nil, failure("no_match", "The original resource does not contain that text.")
		}
		// Check the final size before allocating the expanded string, including on 32-bit hosts.
		if int64(len(before))+int64(matches)*int64(len(after)-len(in.Find)) > domain.MaxOverrideBytes {
			return nil, failure("validation_error", "The result exceeds 128 KiB.")
		}
		after = strings.ReplaceAll(before, in.Find, after)
	case "map":
		if in.Find != "" {
			return nil, failure("validation_error", "Map accepts a complete file without a search string.")
		}
	default:
		return nil, failure("validation_error", "Choose map or replace.")
	}
	if before == after {
		return nil, failure("no_change", "The preview matches the original resource.")
	}
	p.expires = time.Now().Add(10 * time.Minute)
	return &domain.OverridePreview{ID: uuid.NewString(), SourceID: in.SourceID, Mode: in.Mode, Matches: matches, Before: before, After: after, ExpiresAt: p.expires.UTC().Format(time.RFC3339Nano)}, nil
}

func (r *Runtime) PageOverrides(id string, generation int, in domain.PageOverrideInput) (*domain.PageOverrideResult, error) {
	s, err := r.get(id)
	if err != nil {
		return nil, err
	}
	loading := s.currentLoading()
	if loading == nil || loading.overrides == nil {
		return nil, failure("overrides_off", "Choose a test origin in Page loading before starting the session.")
	}
	if err = s.allowsURL(loading.overrides.origin); err != nil {
		return nil, err
	}
	return loading.overrides.command(generation, in)
}

func (p *pageOverrides) command(generation int, in domain.PageOverrideInput) (*domain.PageOverrideResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if generation != p.generation {
		return nil, failure("stale_lease", "Control changed. Refresh the test resources.")
	}
	wantsSource := in.Operation == "preview" || in.Operation == "disable" || in.Operation == "source"
	if wantsSource != (in.SourceID != "") || (in.Operation == "enable") != (in.PreviewID != "") ||
		(in.Operation != "preview" && (in.Content != nil || in.Mode != "" || in.Find != "")) {
		return nil, failure("validation_error", "Check the fields for this override operation.")
	}
	result := &domain.PageOverrideResult{Origin: p.origin, Full: p.full, Resources: make([]domain.OverrideResource, 0, len(p.sources))}
	if !time.Now().Before(p.expires) {
		p.preview = nil
	}
	switch in.Operation {
	case "list":
	case "source", "disable":
		source := p.byID(in.SourceID)
		if source == nil {
			return nil, failure("source_changed", "Reload the test resource and select it again.")
		}
		if in.Operation == "source" {
			result.Original = new(source.original)
			if source.resource.Enabled {
				result.Active = new(source.replacement)
			}
		} else {
			if p.preview != nil && p.preview.SourceID == in.SourceID {
				p.preview = nil
			}
			source.resource.State = "ready"
			source.resource.Enabled = false
			source.replacement = ""
		}
	case "preview":
		p.preview = nil
		v, err := p.makePreview(in)
		if err != nil {
			return nil, err
		}
		p.preview = v
		result.Preview = new(*v)
	case "enable":
		if p.preview == nil || p.preview.ID != in.PreviewID {
			return nil, failure("preview_expired", "The preview changed or expired. Review the source again.")
		}
		v := p.preview
		p.preview = nil
		source := p.byID(v.SourceID)
		if source == nil || source.original != v.Before {
			return nil, failure("source_changed", "The resource changed. Create a fresh preview.")
		}
		source.resource.Enabled = true
		source.resource.State = "enabled"
		source.resource.Applied = 0
		source.replacement = v.After
		source.activation = v.ID
	case "discard":
		p.preview = nil
	case "clear":
		p.preview = nil
		for _, entry := range p.sources {
			entry.replacement = ""
			if entry.resource.Enabled {
				entry.resource.State = "ready"
				entry.resource.Enabled = false
			}
		}
	default:
		return nil, failure("validation_error", "Choose list, source, preview, enable, disable, discard or clear.")
	}
	for _, item := range p.sources {
		result.Resources = append(result.Resources, item.resource)
	}
	sort.Slice(result.Resources, func(i, j int) bool {
		a, b := result.Resources[i], result.Resources[j]
		if a.URL == b.URL {
			return a.Resource < b.Resource
		}
		return a.URL < b.URL
	})
	return result, nil
}
