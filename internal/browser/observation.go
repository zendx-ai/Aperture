package browser

import (
	"context"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
)

const actionableSelector = `a[href],button,input:not([type="hidden"]),textarea,select,[role="button"],[role="link"],[contenteditable="true"],[tabindex]`
const elementMetadata = `function() {
 const e=this, r=e.getBoundingClientRect(), s=getComputedStyle(e);
 if (!(r.width>0 && r.height>0) || s.visibility==='hidden' || s.display==='none' || s.opacity==='0') return null;
 const tag=e.tagName.toLowerCase(),type=tag==='input'?e.type:'';
 const labels=e.labels?Array.from(e.labels).map(x=>x.innerText).join(' '):'';
 const labelled=(e.getAttribute('aria-labelledby')||'').split(/\s+/).map(id=>document.getElementById(id)?.textContent||'').join(' ');
 const name=e.getAttribute('aria-label')||labelled.trim()||labels||e.innerText||e.getAttribute('placeholder')||e.getAttribute('title')||e.getAttribute('name')||tag;
 const role=e.getAttribute('role')||(tag==='button'?'button':tag==='a'?'link':tag==='select'?'combobox':type==='checkbox'?'checkbox':type==='radio'?'radio':['input','textarea'].includes(tag)||e.getAttribute('contenteditable')==='true'?'textbox':tag);
 const sensitive=type==='password'||/password|one-time-code|cc-/.test(e.getAttribute('autocomplete')||'');
 const result={role,name:String(name).trim().replace(/\s+/g,' ').slice(0,180),tag};
 if(type)result.type=type;
 if(!sensitive&&['input','textarea','select'].includes(tag))result.value=String(e.value||'').slice(0,1000);
 return result;
}`

func (r *Runtime) Observe(ctx context.Context, id, pageID string) (domain.Observation, error) {
	s, e := r.get(id)
	if e != nil {
		return domain.Observation{}, e
	}
	if e = s.syncPages(); e != nil {
		return domain.Observation{}, failure("SESSION_CLOSED", "The browser is unavailable.")
	}
	p, e := s.current(pageID)
	if e != nil {
		return domain.Observation{}, e
	}
	p.mu.Lock()
	revision := p.revision
	p.mu.Unlock()
	page := p.page.Context(ctx)
	items, e := page.Timeout(3 * time.Second).Elements(actionableSelector)
	if e != nil {
		return domain.Observation{}, wrapAction(e, s.input.Proxy)
	}
	result := domain.Observation{SessionID: id, PageID: p.id, Revision: revision, CapturedAt: now(), Elements: []domain.ElementReference{}}
	if len(items) > 150 {
		items = items[:150]
	}
	for _, el := range items {
		if ctx.Err() != nil {
			return domain.Observation{}, checkContext(ctx)
		}
		v, err := el.Context(ctx).Evaluate(rod.Eval(elementMetadata))
		if err != nil {
			_ = el.Release()
			continue
		}
		if v.Value.Raw() == nil {
			_ = el.Release()
			continue
		}
		var meta domain.ElementReference
		if e = v.Value.Unmarshal(&meta); e != nil {
			_ = el.Release()
			continue
		}
		ref := p.id + ":" + itoa(revision) + ":" + randomID()[:8]
		meta.Ref = ref
		p.mu.Lock()
		p.refs[ref] = el
		p.mu.Unlock()
		result.Elements = append(result.Elements, meta)
	}
	var summary struct{ URL, Title, Text string }
	e = evalJSON(ctx, page, `() => ({url:location.href,title:document.title,text:(document.body?.innerText||'').slice(0,20000)})`, nil, &summary)
	if e != nil {
		return domain.Observation{}, wrapAction(e, s.input.Proxy)
	}
	p.mu.Lock()
	changed := p.revision != revision
	p.mu.Unlock()
	if changed {
		return domain.Observation{}, failure("STALE_OBSERVATION", "The page navigated while being observed. Read it again.")
	}
	result.URL = publicURL(summary.URL)
	result.Title = summary.Title
	result.Text = summary.Text
	p.mu.Lock()
	for len(p.refs) > 600 {
		for key, el := range p.refs {
			_ = el.Release()
			delete(p.refs, key)
			break
		}
	}
	p.mu.Unlock()
	return result, nil
}
func itoa(v int) string { return strconv.Itoa(v) }

func (r *Runtime) Extract(ctx context.Context, id string, in domain.ExtractInput) ([]domain.ResearchRecord, error) {
	s, e := r.get(id)
	if e != nil {
		return nil, e
	}
	p, e := s.current("")
	if e != nil {
		return nil, e
	}
	p.mu.Lock()
	revision := p.revision
	p.mu.Unlock()
	selector := in.Selector
	if selector == "" {
		selector = "article,[data-record],main li,main p,[role=\"listitem\"]"
	}
	limit := 100
	if in.Limit != nil {
		limit = *in.Limit
	}
	limit = bounded(limit, 1, 1000)
	var snapshot struct {
		Records []struct {
			Text string  `json:"text"`
			Href *string `json:"href"`
		} `json:"records"`
		SourceURL  string `json:"sourceUrl"`
		CapturedAt string `json:"capturedAt"`
	}
	e = evalJSON(ctx, p.page, `(selector,limit) => {
 const sourceUrl=location.href,capturedAt=new Date().toISOString();
 const records=Array.from(document.querySelectorAll(selector)).filter(e=>{const r=e.getBoundingClientRect(),s=getComputedStyle(e);return r.width>0&&r.height>0&&s.visibility!=='hidden'&&s.display!=='none'&&s.opacity!=='0'}).slice(0,limit).map(e=>{const link=e.matches('a[href]')?e:e.querySelector('a[href]');return {text:(e.innerText||e.textContent||'').trim().slice(0,8000),href:link&&/^https?:/.test(link.href)?link.href:null}});
 return {records,sourceUrl,capturedAt};
}`, []any{selector, limit}, &snapshot)
	if e != nil {
		return nil, failure("EXTRACTION_FAILED", scrub(e, s.input.Proxy))
	}
	p.mu.Lock()
	changed := revision != p.revision
	p.mu.Unlock()
	if changed {
		return nil, failure("STALE_OBSERVATION", "The document changed during collection. Read the current page again.")
	}
	records := make([]domain.ResearchRecord, 0, len(snapshot.Records))
	for _, item := range snapshot.Records {
		if strings.TrimSpace(item.Text) == "" {
			continue
		}
		if item.Href != nil {
			u := publicURL(*item.Href)
			item.Href = &u
		}
		records = append(records, domain.ResearchRecord{ID: randomID(), Text: item.Text, Href: item.Href, SourceURL: publicURL(snapshot.SourceURL), CapturedAt: snapshot.CapturedAt})
	}
	return records, nil
}
func (r *Runtime) Verify(ctx context.Context, id string, v domain.Verification) (domain.VerificationResult, error) {
	if v.Selector == "" && v.Text == "" && v.URLIncludes == "" {
		return domain.VerificationResult{Evidence: "No observable verification condition was provided."}, nil
	}
	limit := 2500
	if v.TimeoutMS != nil {
		limit = *v.TimeoutMS
	}
	limit = bounded(limit, 0, 10000)
	deadline := time.Now().Add(time.Duration(limit) * time.Millisecond)
	for {
		s, e := r.get(id)
		if e != nil {
			return domain.VerificationResult{}, e
		}
		p, e := s.current("")
		if e != nil {
			return domain.VerificationResult{}, e
		}
		var found bool
		e = evalJSON(ctx, p.page, `(selector,text,urlPart) => {const e=selector?document.querySelector(selector):document.body;if(!e)return false;const r=e.getBoundingClientRect(),s=getComputedStyle(e);const visible=!selector||(r.width>0&&r.height>0&&s.visibility!=='hidden'&&s.display!=='none');return visible&&(!text||(e.innerText||'').includes(text))&&(!urlPart||location.href.includes(urlPart))}`, []any{v.Selector, v.Text, v.URLIncludes}, &found)
		if e == nil && found {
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
