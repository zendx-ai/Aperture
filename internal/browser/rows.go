package browser

import (
	"context"
	"errors"
	"strings"

	"aperture/internal/domain"
	"github.com/google/uuid"
)

func (r *Runtime) Extract(ctx context.Context, id string, in domain.ExtractInput) (domain.Extraction, error) {
	limit := 100
	if in.Limit != nil {
		limit = *in.Limit
	}
	page, err := r.readRows(ctx, id, domain.RowQuery{Selector: in.Selector}, min(max(limit, 1), 1000), false)
	if err != nil {
		return domain.Extraction{}, err
	}
	records := make([]domain.ResearchRecord, 0, len(page.Items))
	for _, item := range page.Items {
		if strings.TrimSpace(item.Text) == "" && item.Href == nil {
			continue
		}
		records = append(records, domain.ResearchRecord{ID: uuid.NewString(), Text: item.Text, Truncated: item.Truncated, Href: item.Href, SourceURL: page.SourceURL, CapturedAt: page.CapturedAt})
	}
	return domain.Extraction{Records: records, OmittedByReadLimit: page.OmittedByReadLimit}, nil
}

func (r *Runtime) Rows(ctx context.Context, id string, query domain.RowQuery) (domain.RowPage, error) {
	limit, err := query.Bounds()
	if err != nil {
		return domain.RowPage{}, failure("validation_error", err.Error())
	}
	return r.readRows(ctx, id, query, limit, true)
}

func (r *Runtime) readRows(ctx context.Context, id string, query domain.RowQuery, limit int, paged bool) (domain.RowPage, error) {
	s, e := r.get(id)
	if e != nil {
		return domain.RowPage{}, e
	}
	if e = s.checkDialog(); e != nil {
		return domain.RowPage{}, e
	}
	if e = s.checkExpectedTarget(ctx); e != nil {
		return domain.RowPage{}, e
	}
	p, e := s.current(expectedPageID(ctx))
	if e != nil {
		return domain.RowPage{}, e
	}
	p.attachLocator(s)
	observing, stop := s.interruptOnDialog(ctx, p.id)
	defer stop()
	revision := p.rev()
	doc, expectedOrigin, e := p.rowDocument(observing, paged)
	if e != nil {
		if dErr := s.checkDialog(); dErr != nil {
			return domain.RowPage{}, dErr
		}
		return domain.RowPage{}, e
	}
	if !domain.IsHumanInput(ctx) && !s.evaluationOrigin(doc) {
		return domain.RowPage{}, failure("scope_violation", "The active page is outside allowedOrigins.")
	}
	if e = s.checkExpectedTarget(ctx); e != nil {
		return domain.RowPage{}, e
	}

	selector := query.Selector
	if selector == "" {
		selector = `article,[data-record],main li,main p,[role="listitem"]`
	}
	var snapshot domain.RowPage
	e = frameJSON(observing, p, doc, readRowsScript, []any{selector, limit, query.Selector == "", query.Offset, paged, expectedOrigin}, &snapshot)
	if e != nil {
		if dErr := s.checkDialog(); dErr != nil {
			return domain.RowPage{}, dErr
		}
		var coded *Error
		if errors.As(e, &coded) {
			return domain.RowPage{}, e
		}
		return domain.RowPage{}, failure("EXTRACTION_FAILED", scrub(e, s.input.Proxy))
	}
	if err := s.verifyRowRead(observing, p, doc); err != nil {
		if dErr := s.checkDialog(); dErr != nil {
			return domain.RowPage{}, dErr
		}
		return domain.RowPage{}, err
	}
	if e = s.checkExpectedTarget(ctx); e != nil {
		return domain.RowPage{}, e
	}
	if snapshot.Items == nil || revision != p.rev() {
		return domain.RowPage{}, failure("stale_observation", "The document changed during collection. Read the current page again.")
	}
	snapshot.PageID = p.id
	snapshot.Revision = revision
	snapshot.SourceURL = domain.PublicURL(snapshot.SourceURL)
	snapshot.CapturedAt = now()
	for i := range snapshot.Items {
		item := &snapshot.Items[i]
		if item.Href != nil {
			item.Href = new(domain.PublicURL(*item.Href))
		}
	}
	return snapshot, nil
}

// On a repeated live read, check the bound document, root and effective
// HTTP origin in the same isolated-world turn as the read. No row content
// is cached. A new document or a save still takes the full binding path.
func (p *pageState) rowDocument(ctx context.Context, live bool) (frameDocument, string, error) {
	if live {
		p.mu.Lock()
		doc, ok := p.documents[p.topFrame]
		p.mu.Unlock()
		if ok && doc.parent == "" && doc.session == p.page.SessionID && doc.world != 0 && doc.backend != 0 && doc.loaderID != "" &&
			(strings.HasPrefix(doc.origin, "https://") || strings.HasPrefix(doc.origin, "http://")) {
			return doc, doc.origin, nil
		}
	}
	doc, err := p.topDocument(ctx)
	return doc, "", err
}

// Post-read checks cover both the selected document and every page in
// the session. Neither depends on the other, and both must finish before
// the workspace can publish the result.
func (s *running) verifyRowRead(ctx context.Context, p *pageState, doc frameDocument) error {
	if domain.IsHumanInput(ctx) {
		_, err := p.currentDocument(ctx, doc)
		return err
	}
	scope := make(chan error, 1)
	go func() {
		_, err := s.verifyScopeAndTarget(ctx, p)
		scope <- err
	}()
	_, err := p.currentDocument(ctx, doc)
	if check := <-scope; check != nil {
		return check
	}
	return err
}

// Read a single synchronous view. Advance the cursor over DOM matches, even
// for skipped content. Saved collections keep their existing traversal limits.
const readRowsScript = `function(selector,limit,defaultSelector,offset,paged,expectedOrigin) {
 if(expectedOrigin && (globalThis.origin!==expectedOrigin || !(` + jsDocIdentityCheck + `)))return null;
` + jsSafeText + `
 const sourceUrl=location.href;
 const items=[];
 const visibility={checkOpacity:true,checkVisibilityCSS:true};
 const textOf=nativeGetter(HTMLElement.prototype,'innerText');
 const rendered=e=>{
   if(!Element.prototype.checkVisibility)return visible(e);
   if(!Element.prototype.checkVisibility.call(e,visibility))return false;
   const box=Element.prototype.getBoundingClientRect.call(e);
   return box.width>0&&box.height>0;
 };
 const webLink=e=>{
   if(e.localName!=='a'||!e.hasAttribute('href'))return null;
   const href=e.href;
   return typeof href==='string'&&/^https?:/.test(href)?href:null;
 };
 // A single walk finds the first rendered link and checks whether innerText
 // could include a transparent subtree, a sensitive control or shadow text.
 const content=e=>{
   let href=webLink(e);
   const children=Element.prototype.querySelectorAll.call(e,'*');
   let safe=!shadowOf(e)&&children.length<5000;
   for(let i=0;i<children.length&&(safe||!href);i++){
     const child=children[i];
     const link=href?null:webLink(child);
     const useLink=link&&rendered(child)&&!sensitive(child);
     if(useLink)href=link;
     if(safe&&(shadowOf(child)||(!useLink&&(protectedHere(child)||getComputedStyle(child).opacity==='0'))))safe=false;
   }
   const value=safe?{text:e instanceof HTMLElement?textOf(e).trim():'',limited:false}:safeText(e,false);
   return {href,text:value.text,limited:value.limited};
 };
 const cls=/^\.([a-zA-Z_][a-zA-Z0-9_-]*)$/.exec(selector);
 const nodes=cls&&document.compatMode==='CSS1Compat'?
   document.getElementsByClassName(cls[1]):document.querySelectorAll(selector);
 const matched=nodes.length;
 const end=paged?Math.min(matched,offset+5000):matched;
 let parent=null,omittedByReadLimit=false,index=offset,budget=512*1024;
 while(index<end && items.length<limit) {
   const e=nodes[index++];
   if(defaultSelector&&parent&&Node.prototype.contains.call(parent,e))continue;
   if(!rendered(e)||sensitive(e))continue;
   let {text,limited,href}=content(e);
   if(paged&&href&&href.length>8192){href=null;limited=true}
   if(!text&&!href){
     if(limited)omittedByReadLimit=true;
     continue;
   }
   const truncated=limited||text.length>8000;
   text=text.slice(0,8000);
   const last=text.charCodeAt(text.length-1);
   if(last>=0xD800&&last<=0xDBFF)text=text.slice(0,-1);
   if(paged) {
     budget-=text.length+(href?.length||0);
     if(budget<0){index--;break}
   }
   items.push(truncated?{text,href,truncated:true}:{text,href});
   parent=e;
 }
 return {items,sourceUrl,omittedByReadLimit,matched,scanned:index-offset,
         nextOffset:index<matched?index:undefined};
}`
