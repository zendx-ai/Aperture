package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
)

const actionableSelector = `a[href],button,input:not([type="hidden"]),textarea,select,[role="button"],[role="link"],[contenteditable="true"],[tabindex]`
const elementMetadata = `function(){` + jsPublish + `return visible(this)?metadata(this):null}`

type observationBaseline struct {
	snapshot  domain.Observation
	documents map[string]string
	bytes     int
	used      time.Time
}

func (r *Runtime) readPageInfo(ctx context.Context, id, pageID string) (domain.PageInfo, error) {
	s, err := r.get(id)
	if err != nil {
		return domain.PageInfo{}, err
	}
	if err = s.verifyScope(ctx); err != nil {
		return domain.PageInfo{}, err
	}
	p, err := s.current(pageID)
	if err != nil {
		return domain.PageInfo{}, err
	}
	revision := p.rev()
	info, err := p.page.Context(ctx).Info()
	if err != nil {
		return domain.PageInfo{}, inspectionError(ctx, err)
	}
	if revision != p.rev() {
		return domain.PageInfo{}, failure("stale_observation", "The page navigated. Inspect again.")
	}
	return domain.PageInfo{ID: p.id, Revision: revision, URL: domain.PublicURL(info.URL), Title: domain.TruncateText(info.Title, observationTitleLimit)}, nil
}

func (r *Runtime) Observe(ctx context.Context, id, pageID string, options ...domain.ObserveOptions) (domain.Observation, error) {
	s, err := r.get(id)
	if err != nil {
		return domain.Observation{}, err
	}
	// A dialog that opens mid-observation blocks the page until answered.
	observing, stop := s.interruptOnDialog(ctx, pageID)
	defer stop()
	observation, err := r.observe(observing, id, pageID, options...)
	if err != nil && ctx.Err() == nil && observing.Err() != nil {
		// The retry returns the cached dialog without touching the page.
		return r.observe(ctx, id, pageID, options...)
	}
	return observation, err
}

func (r *Runtime) observe(ctx context.Context, id, pageID string, options ...domain.ObserveOptions) (domain.Observation, error) {
	var opts domain.ObserveOptions
	if len(options) > 1 {
		return domain.Observation{}, failure("validation_error", "Provide one observation options object.")
	}
	if len(options) == 1 {
		opts = options[0]
	}
	limit := 150
	if opts.MaxElements != nil {
		limit = *opts.MaxElements
	}
	if limit < 1 || limit > 500 {
		return domain.Observation{}, failure("validation_error", "maxElements must be 1 to 500.")
	}
	if len(opts.Find) > 4000 {
		return domain.Observation{}, failure("validation_error", "find must be at most 4000 bytes.")
	}
	interactive := opts.InteractiveOnly != nil && *opts.InteractiveOnly
	s, err := r.get(id)
	if err != nil {
		return domain.Observation{}, err
	}
	if observation, ok := s.dialogObservation(pageID); ok {
		if err := s.verifyScope(ctx); err != nil {
			return domain.Observation{}, err
		}
		s.addEventSummary(ctx, &observation)
		return observation, nil
	}
	if _, err := s.syncPagesAndTargets(ctx, true); err != nil {
		return domain.Observation{}, inspectionError(ctx, err)
	}
	p, err := s.current(pageID)
	if err != nil {
		return domain.Observation{}, err
	}
	p.attachLocator(s)
	p.observationMu.Lock()
	defer p.observationMu.Unlock()
	revision := p.rev()
	top, err := p.topDocument(ctx)
	if err != nil {
		return domain.Observation{}, err
	}
	var scope *locatedNode
	scopeKey := ""
	if opts.Scope != nil {
		node, e := p.resolve(ctx, domain.Locator{Ref: opts.Scope.Ref, Selector: opts.Scope.Selector})
		if e != nil {
			return domain.Observation{}, e
		}
		defer node.element.Release()
		scope = &node
		top = node.document
		scopeKey, err = p.keepNode(node.document, node.backend)
		if err != nil {
			return domain.Observation{}, err
		}
	}
	info, err := p.page.Context(ctx).Info()
	if err != nil {
		return domain.Observation{}, err
	}
	pageURL, pageTitle := info.URL, info.Title
	result := domain.Observation{SessionID: id, PageID: p.id, Revision: revision, URL: domain.PublicURL(pageURL), Title: domain.TruncateText(pageTitle, observationTitleLimit), CapturedAt: now(), SnapshotID: uuid.NewString(), Elements: []domain.ElementReference{}, Coverage: &domain.ObservationCoverage{ExcludedOrigins: []string{}, LimitedBy: []string{}, UnavailableFrames: []domain.UnavailableFrame{}}}
	capElements := limit
	if opts.Find != "" {
		capElements = min(limit, 50)
	}
	documents := map[string]string{}
	var participating []frameDocument
	frameTexts := map[string]string{}
	elementFrames := map[string]string{}
	scannedFrames := 1
	note := func(reason string) {
		if !slices.Contains(result.Coverage.LimitedBy, reason) {
			result.Coverage.LimitedBy = append(result.Coverage.LimitedBy, reason)
		}
		result.Truncated = true
	}
	rebuildText := func() {
		result.Text = ""
		for _, doc := range participating {
			text := frameTexts[string(doc.frame)]
			remaining := max(0, domain.ObservationMaxText-utf8.RuneCountInString(result.Text))
			if text == "" || remaining == 0 {
				continue
			}
			if result.Text != "" {
				result.Text += "\n"
				remaining--
			}
			runes := []rune(text)
			result.Text += string(runes[:min(len(runes), remaining)])
		}
	}
	discardFrame := func(doc frameDocument) {
		if doc.frame == "" {
			return
		}
		removed := map[string]bool{string(doc.frame): true}
		for _, candidate := range participating {
			if removed[string(candidate.parent)] {
				removed[string(candidate.frame)] = true
			}
		}
		for frame := range removed {
			if _, exists := documents[frame]; exists {
				result.Coverage.Frames--
			}
			delete(documents, frame)
			delete(frameTexts, frame)
		}
		result.Elements = slices.DeleteFunc(result.Elements, func(el domain.ElementReference) bool { return removed[elementFrames[el.Ref]] })
		rebuildText()
	}
	unavailable := func(doc frameDocument, path []string, err error) {
		reason := "frame_unavailable"
		var coded interface{ CodeValue() string }
		if errors.As(err, &coded) {
			reason = strings.ToLower(coded.CodeValue())
		}
		result.Coverage.UnavailableFrames = append(result.Coverage.UnavailableFrames, domain.UnavailableFrame{Path: append([]string{}, path...), Origin: doc.origin, Reason: reason})
		discardFrame(doc)
		note("frame_unavailable")
	}
	var visit func(frameDocument, *nodeHandle, int) error
	visit = func(doc frameDocument, scoped *nodeHandle, depth int) error {
		if !p.permitsFrame(doc) {
			if !slices.Contains(result.Coverage.ExcludedOrigins, doc.origin) {
				result.Coverage.ExcludedOrigins = append(result.Coverage.ExcludedOrigins, doc.origin)
			}
			return nil
		}
		if depth > domain.ObservationMaxFrameDepth {
			note("frame_depth")
			return nil
		}
		if result.Coverage.Frames >= domain.ObservationMaxFrames {
			note("frames")
			return nil
		}
		result.Coverage.Frames++
		documents[string(doc.frame)] = fmt.Sprintf("%s:%d:%d", doc.session, doc.epoch, doc.backend)
		participating = append(participating, doc)
		slots := max(0, capElements-len(result.Elements))
		var array *proto.RuntimeRemoteObject
		var client targetSession
		var e error
		if scoped != nil {
			client = scoped.client
			array, e = scoped.Context(ctx).Evaluate(&rod.EvalOptions{
				JS:           `function(interactive,find,slots){` + jsInspect + `return inspectFrame(this,` + strconv.Quote(actionableSelector) + `,interactive,find,slots)}`,
				JSArgs:       []any{interactive, strings.ToLower(opts.Find), slots},
				ByValue:      false,
				AwaitPromise: false,
			})
		} else {
			array, client, e = p.evalOnDocument(ctx, doc, `function(interactive,find,slots){`+jsInspect+`return inspectFrame(document,`+strconv.Quote(actionableSelector)+`,interactive,find,slots)}`, []any{interactive, strings.ToLower(opts.Find), slots}, false)
		}
		if e != nil {
			return e
		}
		if array.Subtype != proto.RuntimeRemoteObjectSubtypeArray {
			p.releaseObject(ctx, client, array.ObjectID)
			return failure("browser_action_failed", "The page returned invalid elements.")
		}
		props, e := (proto.RuntimeGetProperties{ObjectID: array.ObjectID, OwnProperties: true}).Call(client)
		p.releaseObject(ctx, client, array.ObjectID)
		if e != nil {
			return e
		}
		var summaryJSON string
		indexed := map[int]*proto.RuntimeRemoteObject{}
		maxIdx := -1
		releaseRaw := func() {
			handles := make([]*nodeHandle, 0, len(indexed))
			for _, obj := range indexed {
				handles = append(handles, &nodeHandle{Object: obj, client: client, page: p.page})
			}
			p.releaseNodes(ctx, handles...)
		}
		for _, prop := range props.Result {
			idx, convErr := strconv.Atoi(prop.Name)
			if convErr != nil || idx < 0 {
				continue
			}
			if idx == 0 {
				if prop.Value == nil || prop.Value.Type != proto.RuntimeRemoteObjectTypeString {
					releaseRaw()
					return failure("browser_action_failed", "The page returned invalid summary.")
				}
				summaryJSON = prop.Value.Value.Str()
				continue
			}
			if prop.Value == nil || prop.Value.Subtype != proto.RuntimeRemoteObjectSubtypeNode {
				releaseRaw()
				return failure("browser_action_failed", "The page returned an invalid element.")
			}
			indexed[idx] = prop.Value
			if idx > maxIdx {
				maxIdx = idx
			}
		}
		var summary struct {
			Text       string
			Limited    bool
			Candidates bool
			Metas      []domain.ElementReference
			Overflow   bool
		}
		if e := json.Unmarshal([]byte(summaryJSON), &summary); e != nil {
			releaseRaw()
			return failure("browser_action_failed", "The page returned invalid summary.")
		}
		nElems := len(summary.Metas)
		elements := make([]*nodeHandle, 0, nElems)
		var frames []*nodeHandle
		for i := 1; i <= maxIdx; i++ {
			obj, ok := indexed[i]
			if !ok {
				continue
			}
			h := &nodeHandle{Object: obj, client: client, page: p.page}
			if i <= nElems {
				elements = append(elements, h)
			} else {
				frames = append(frames, h)
			}
		}
		if len(elements) != nElems {
			p.releaseNodes(ctx, elements...)
			p.releaseNodes(ctx, frames...)
			return failure("browser_action_failed", "The page returned mismatched elements.")
		}
		defer func() { p.releaseNodes(ctx, frames...) }()

		remaining := max(0, domain.ObservationMaxText-utf8.RuneCountInString(result.Text))
		if result.Text != "" && summary.Text != "" && remaining > 0 {
			result.Text += "\n"
			remaining--
		}
		if summary.Limited || utf8.RuneCountInString(summary.Text) > remaining {
			note("text")
		}
		if summary.Candidates {
			note("candidates")
		}
		text := []rune(summary.Text)
		publishedText := string(text[:min(len(text), remaining)])
		result.Text += publishedText
		frameTexts[string(doc.frame)] = publishedText
		if summary.Overflow {
			note("elements")
		}
		if len(elements) > 0 {
			backends, e := p.describeNodes(ctx, client, elements)
			p.releaseNodes(ctx, elements...)
			if e != nil {
				return e
			}
			refs, e := p.keepNodes(doc, backends)
			if e != nil {
				return e
			}
			for i, meta := range summary.Metas {
				meta.Ref = refs[i]
				meta.Frame = domain.ElementFrame{Path: append([]string{}, doc.path...), Origin: doc.origin}
				result.Elements = append(result.Elements, meta)
				elementFrames[refs[i]] = string(doc.frame)
			}
		}
		for index, frame := range frames {
			if depth >= domain.ObservationMaxFrameDepth {
				note("frame_depth")
				break
			}
			if scannedFrames >= domain.ObservationMaxFrames {
				note("frames")
				break
			}
			scannedFrames++
			path := append(slices.Clone(doc.path), strconv.Itoa(index))
			child, e := p.enterFrame(ctx, doc, frame, path)
			if e == nil {
				e = visit(child, nil, depth+1)
			}
			if e != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				current := child
				if child.frame != "" {
					if latest, checkErr := p.document(ctx, child.frame, child.parent, child.path, child.session); checkErr == nil {
						current = latest
					}
					if ctx.Err() != nil {
						return ctx.Err()
					}
				}
				if current.origin != "" && !p.permitsFrame(current) {
					if !slices.Contains(result.Coverage.ExcludedOrigins, current.origin) {
						result.Coverage.ExcludedOrigins = append(result.Coverage.ExcludedOrigins, current.origin)
					}
					discardFrame(child)
				} else {
					unavailable(current, path, e)
				}
			}
		}

		return nil
	}
	var root *nodeHandle
	if scope != nil {
		root = scope.element
	}
	if err = visit(top, root, len(top.path)); err != nil {
		return domain.Observation{}, wrapAction(err, s.input.Proxy)
	}
	for _, doc := range participating {
		if _, included := documents[string(doc.frame)]; !included {
			continue
		}
		current, e := p.currentDocument(ctx, doc)
		if e == nil {
			continue
		}
		if doc.frame == top.frame || ctx.Err() != nil {
			return domain.Observation{}, e
		}
		if !p.permitsFrame(current) && current.origin != "" {
			if !slices.Contains(result.Coverage.ExcludedOrigins, current.origin) {
				result.Coverage.ExcludedOrigins = append(result.Coverage.ExcludedOrigins, current.origin)
			}
			discardFrame(doc)
		} else {
			unavailable(doc, doc.path, e)
		}
	}
	if revision != p.rev() {
		return domain.Observation{}, failure("stale_observation", "The page navigated during observation. Observe again.")
	}
	if err = s.verifyScope(ctx); err != nil {
		return domain.Observation{}, err
	}
	s.addEventSummary(ctx, &result)
	keyBytes, _ := json.Marshal(struct {
		Find, Scope string
		Interactive bool
		Limit       int
	}{strings.ToLower(opts.Find), scopeKey, interactive, limit})
	key := string(keyBytes)
	p.mu.Lock()
	baseline, exists := p.baselines[key]
	p.mu.Unlock()
	result.CacheStatus = "full"
	if opts.Diff != nil && *opts.Diff {
		result.Baseline = "missing"
		if exists {
			result.BaseID = baseline.snapshot.SnapshotID
			result.Baseline = "incompatible"
			if maps.Equal(baseline.documents, documents) {
				result.Baseline = "compatible"
			}
		}
	}
	full := result
	if opts.Diff != nil && *opts.Diff && exists && maps.Equal(baseline.documents, documents) {
		result.BaseID = baseline.snapshot.SnapshotID
		result.Diff = observationChanges(baseline.snapshot, result)
		result.Elements = []domain.ElementReference{}
		if baseline.snapshot.Text == result.Text {
			result.Text = ""
		}
		result.CacheStatus = "cached"
	}
	encoded, _ := json.Marshal(full)
	oversized := len(encoded) > domain.ObservationCacheBytes
	if oversized {
		full.CacheStatus = "full_uncached"
		result.CacheStatus = "full_uncached"
		if result.Diff != nil {
			result.CacheStatus = "diff_uncached"
		}
	}
	// Export always contains the full bounded snapshot, including for a diff reply.
	if opts.ToFile != nil && *opts.ToFile {
		data, e := json.Marshal(full)
		if e != nil {
			return domain.Observation{}, e
		}
		artifactID := uuid.NewString()
		path := filepath.Join(s.input.ArtifactDir, artifactID)
		if e = os.WriteFile(path, data, 0600); e != nil {
			_ = os.Remove(path)
			return domain.Observation{}, e
		}
		result.Artifact = &domain.Artifact{ID: artifactID, Name: "observation.json", Kind: "observation", MIMEType: "application/json", Bytes: int64(len(data)), CreatedAt: now(), ProfileID: new(s.input.Profile.ID)}
		if opts.RegisterArtifact != nil {
			if e := opts.RegisterArtifact(result.Artifact); e != nil {
				_ = os.Remove(path)
				return domain.Observation{}, e
			}
		}
	}
	if oversized {
		p.mu.Lock()
		delete(p.baselines, key)
		p.mu.Unlock()
	} else {
		p.mu.Lock()
		p.baselines[key] = observationBaseline{snapshot: full, documents: documents, bytes: len(encoded), used: time.Now()}
		for len(p.baselines) > domain.ObservationBaselinesPerPage {
			oldest := ""
			var used time.Time
			for k, b := range p.baselines {
				if oldest == "" || b.used.Before(used) {
					oldest = k
					used = b.used
				}
			}
			delete(p.baselines, oldest)
		}
		p.mu.Unlock()
	}
	s.trimObservationState()
	return result, nil
}

func (s *running) addEventSummary(ctx context.Context, result *domain.Observation) {
	s.mu.Lock()
	history := s.dialogHistory
	result.DialogHistory = append([]domain.DialogEvent{}, history[max(0, len(history)-5):]...)
	result.DialogHistoryTotal = len(history)
	s.mu.Unlock()
	if s.runtime == nil {
		return
	}
	s.runtime.mu.Lock()
	result.DialogHistoryTotal = max(result.DialogHistoryTotal, s.runtime.dialogTotals[s.input.SessionID])
	s.runtime.mu.Unlock()
	downloads, err := s.runtime.Downloads(ctx, s.input.SessionID)
	if err != nil {
		return
	}
	result.DownloadsTotal = len(downloads)
	finished := []domain.Download{}
	for _, d := range downloads {
		if d.Status == "in_progress" {
			result.Downloads = append(result.Downloads, d)
		} else {
			finished = append(finished, d)
		}
	}
	slices.SortFunc(finished, func(a, b domain.Download) int {
		if cmp := strings.Compare(b.UpdatedAt, a.UpdatedAt); cmp != 0 {
			return cmp
		}
		return strings.Compare(b.ID, a.ID)
	})
	result.Downloads = append(result.Downloads, finished[:min(10, len(finished))]...)
}

func observationChanges(before, after domain.Observation) *domain.ObservationDiff {
	diff := &domain.ObservationDiff{Added: []domain.ElementReference{}, Changed: []domain.ElementReference{}, Removed: []string{}}
	old := map[string]domain.ElementReference{}
	for _, element := range before.Elements {
		old[element.Ref] = element
	}
	for _, element := range after.Elements {
		prior, ok := old[element.Ref]
		if !ok {
			diff.Added = append(diff.Added, element)
		} else if !reflect.DeepEqual(prior, element) {
			diff.Changed = append(diff.Changed, element)
		}
		delete(old, element.Ref)
	}
	for _, element := range before.Elements {
		if _, ok := old[element.Ref]; ok {
			diff.Removed = append(diff.Removed, element.Ref)
		}
	}
	return diff
}

func (r *Runtime) Extract(ctx context.Context, id string, in domain.ExtractInput) (domain.Extraction, error) {
	s, e := r.get(id)
	if e != nil {
		return domain.Extraction{}, e
	}
	if e = s.checkDialog(); e != nil {
		return domain.Extraction{}, e
	}
	if e = s.checkExpectedTarget(ctx); e != nil {
		return domain.Extraction{}, e
	}
	p, e := s.current(expectedPageID(ctx))
	if e != nil {
		return domain.Extraction{}, e
	}
	p.attachLocator(s)
	observing, stop := s.interruptOnDialog(ctx, p.id)
	defer stop()
	revision := p.rev()
	doc, e := p.topDocument(observing)
	if e != nil {
		if dErr := s.checkDialog(); dErr != nil {
			return domain.Extraction{}, dErr
		}
		return domain.Extraction{}, e
	}
	if !domain.IsHumanInput(ctx) && !s.evaluationOrigin(doc) {
		return domain.Extraction{}, failure("scope_violation", "The active page is outside allowedOrigins.")
	}
	if e = s.checkExpectedTarget(ctx); e != nil {
		return domain.Extraction{}, e
	}
	selector := in.Selector
	if selector == "" {
		selector = "article,[data-record],main li,main p,[role=\"listitem\"]"
	}
	limit := 100
	if in.Limit != nil {
		limit = *in.Limit
	}
	limit = min(max(limit, 1), 1000)
	var snapshot struct {
		OmittedByReadLimit bool `json:"omittedByReadLimit"`
		Records            []struct {
			Truncated bool    `json:"truncated"`
			Text      string  `json:"text"`
			Href      *string `json:"href"`
		} `json:"records"`
		SourceURL string `json:"sourceUrl"`
	}
	e = frameJSON(observing, p, doc, `function(selector,limit,defaultSelector) {
`+jsPublish+`
 const sourceUrl=location.href;
 const records=[];
 const rendered=e=>visible(e)&&(!e.checkVisibility||e.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}));
 const webLink=e=>{
   const candidates=e.matches('a[href]')?[e]:e.querySelectorAll('a[href]');
   for(const a of candidates)if(/^https?:/.test(a.href)&&rendered(a))return a.href;
   return null;
 };
 // Keep the browser's line breaks on ordinary pages. innerText can include
 // transparent descendants and initial values of sensitive form controls.
 const recordText=e=>{
   const children=e.querySelectorAll('*');
   if(e.shadowRoot||children.length>=5000)return safeText(e,false);
   for (const child of children) {
     if(child.shadowRoot||sensitive(child)||getComputedStyle(child).opacity==='0')return safeText(e,false);
   }
   return {text:(e.innerText??'').trim(),limited:false};
 };
 let parent=null,omittedByReadLimit=false;
 for(const e of document.querySelectorAll(selector)) {
   if(defaultSelector&&parent&&parent.contains(e))continue;
   if(!rendered(e)||sensitive(e))continue;
   const href=webLink(e);
   let {text,limited}=recordText(e);
   if(!text&&!href){
     if(limited)omittedByReadLimit=true;
     continue;
   }
   const truncated=limited||text.length>8000;
   text=text.slice(0,8000);
   const end=text.charCodeAt(text.length-1);
   if(end>=0xD800&&end<=0xDBFF)text=text.slice(0,-1);
   records.push({text,href,truncated});
   parent=e;
   if(records.length>=limit)break;
 }
 return {records,sourceUrl,omittedByReadLimit};
}`, []any{selector, limit, in.Selector == ""}, &snapshot)
	if e != nil {
		if dErr := s.checkDialog(); dErr != nil {
			return domain.Extraction{}, dErr
		}
		var coded *Error
		if errors.As(e, &coded) {
			return domain.Extraction{}, e
		}
		return domain.Extraction{}, failure("EXTRACTION_FAILED", scrub(e, s.input.Proxy))
	}
	if _, e = p.currentDocument(observing, doc); e != nil {
		if dErr := s.checkDialog(); dErr != nil {
			return domain.Extraction{}, dErr
		}
		return domain.Extraction{}, e
	}
	if e = s.checkExpectedTarget(ctx); e != nil {
		return domain.Extraction{}, e
	}
	changed := revision != p.rev()
	if changed {
		return domain.Extraction{}, failure("STALE_OBSERVATION", "The document changed during collection. Read the current page again.")
	}
	if !domain.IsHumanInput(ctx) {
		if e = s.verifyScope(ctx); e != nil {
			return domain.Extraction{}, e
		}
	}
	capturedAt := now()
	records := make([]domain.ResearchRecord, 0, len(snapshot.Records))
	for _, item := range snapshot.Records {
		if strings.TrimSpace(item.Text) == "" && item.Href == nil {
			continue
		}
		if item.Href != nil {
			u := domain.PublicURL(*item.Href)
			item.Href = &u
		}
		records = append(records, domain.ResearchRecord{ID: uuid.NewString(), Text: item.Text, Truncated: item.Truncated, Href: item.Href, SourceURL: domain.PublicURL(snapshot.SourceURL), CapturedAt: capturedAt})
	}
	return domain.Extraction{Records: records, OmittedByReadLimit: snapshot.OmittedByReadLimit}, nil
}
func (r *Runtime) Verify(ctx context.Context, id string, v domain.Verification) (domain.VerificationResult, error) {
	if v.Ref == "" && v.Selector == "" && v.Text == "" && v.URLIncludes == "" {
		return domain.VerificationResult{Evidence: "No observable verification condition was provided."}, nil
	}
	limit := 2500
	if v.TimeoutMS != nil {
		limit = *v.TimeoutMS
	}
	limit = min(max(limit, 0), 30000)
	deadline := time.Now().Add(time.Duration(limit) * time.Millisecond)
	first := true
	for first || time.Now().Before(deadline) {
		first = false
		if err := checkContext(ctx); err != nil {
			return domain.VerificationResult{}, err
		}
		s, err := r.get(id)
		if err != nil {
			return domain.VerificationResult{}, err
		}
		if err = s.checkDialog(); err != nil {
			return domain.VerificationResult{}, err
		}
		if err = s.verifyScope(ctx); err != nil {
			return domain.VerificationResult{}, err
		}
		p, err := s.current("")
		if err != nil {
			return domain.VerificationResult{}, err
		}
		p.attachLocator(s)
		budget := min(time.Until(deadline), 2*time.Second)
		if limit == 0 {
			budget = 500 * time.Millisecond
		}
		if budget <= 0 {
			break
		}
		attempt, cancel := context.WithTimeout(ctx, budget)
		info, e := p.page.Context(attempt).Info()
		matched := false
		if e == nil && (v.Ref != "" || v.Selector != "") {
			node, findErr := p.resolve(attempt, domain.Locator{Ref: v.Ref, Selector: v.Selector, Frames: v.Frames, Shadow: v.Shadow})
			if findErr == nil {
				e = nodeJSON(attempt, node.element, `function(text){`+jsPublish+`return visible(this)&&(!text||safeText(this).text.includes(text))}`, []any{v.Text}, &matched)
				if e == nil {
					e = p.recheck(attempt, node)
				}
				_ = node.element.Release()
				if e != nil {
					var coded interface{ CodeValue() string }
					if errors.As(e, &coded) && (strings.EqualFold(coded.CodeValue(), "stale_observation") || strings.EqualFold(coded.CodeValue(), "scope_violation")) {
						cancel()
						return domain.VerificationResult{}, e
					}
				}
			} else {
				var coded interface{ CodeValue() string }
				if errors.As(findErr, &coded) && strings.EqualFold(coded.CodeValue(), "target_not_found") {
					matched = false
				} else {
					cancel()
					return domain.VerificationResult{}, findErr
				}
			}
		} else if e == nil {
			doc, err := p.topDocument(attempt)
			e = err
			if e == nil {
				// Selector-free verification keeps the uncapped body text, opacity included (decision 02-D6).
				e = frameJSON(attempt, p, doc, `function(text){return String(document.body?.innerText||'').includes(text)}`, []any{v.Text}, &matched)
			}
		}
		cancel()
		if err := checkContext(ctx); err != nil {
			return domain.VerificationResult{}, err
		}
		urlMatches := v.URLIncludes == "" || info != nil && (strings.Contains(info.URL, v.URLIncludes) || strings.Contains(domain.PublicURL(info.URL), v.URLIncludes))
		if e == nil && matched && urlMatches {
			return domain.VerificationResult{Confirmed: true, Evidence: "Observed the requested page condition at " + now() + ". This verifies the stated page condition."}, nil
		}
		if !time.Now().Before(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return domain.VerificationResult{}, checkContext(ctx)
		case <-time.After(100 * time.Millisecond):
		}
	}
	return domain.VerificationResult{Evidence: "The requested page condition was not observed before the deadline. The external outcome remains unconfirmed."}, nil
}
