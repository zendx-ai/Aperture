package browser

import (
	"context"
	"strconv"
	"strings"
	"time"

	"aperture/internal/domain"
	"github.com/go-rod/rod"
	"github.com/google/uuid"
)

const actionableSelector = `a[href],button,input:not([type="hidden"]),textarea,select,[role="button"],[role="link"],[contenteditable="true"],[tabindex]`
const elementMetadata = `function() {
` + jsVisible + `
 const e=this;
 if (!visible(e)) return null;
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
	if e = s.syncPages(ctx); e != nil {
		return domain.Observation{}, inspectionError(ctx, e)
	}
	p, e := s.current(pageID)
	if e != nil {
		return domain.Observation{}, e
	}
	revision := p.rev()
	page := p.page.Context(ctx)
	items, e := page.Timeout(3 * time.Second).ElementsByJS(rod.Eval(`() => {` + jsVisible + `return Array.from(document.querySelectorAll(` + strconv.Quote(actionableSelector) + `)).filter(visible).slice(0,150)}`))
	if e != nil {
		return domain.Observation{}, wrapAction(e, s.input.Proxy)
	}
	result := domain.Observation{SessionID: id, PageID: p.id, Revision: revision, CapturedAt: now(), Elements: []domain.ElementReference{}}
	for index, el := range items {
		if ctx.Err() != nil {
			for _, unused := range items[index:] {
				_ = unused.Release()
			}
			return domain.Observation{}, checkContext(ctx)
		}
		v, err := el.Context(ctx).Evaluate(rod.Eval(elementMetadata))
		if err != nil || v.Value.Raw() == nil {
			_ = el.Release()
			continue
		}
		var meta domain.ElementReference
		if e = v.Value.Unmarshal(&meta); e != nil {
			_ = el.Release()
			continue
		}
		ref, kept := p.keep(revision, el)
		if !kept {
			_ = el.Release()
			continue
		}
		meta.Ref = ref
		result.Elements = append(result.Elements, meta)
	}
	p.trimRefs(600)
	var summary struct{ URL, Title, Text string }
	e = evalJSON(ctx, page, `() => ({url:location.href,title:document.title,text:(document.body?.innerText||'').slice(0,20000)})`, nil, &summary)
	if e != nil {
		return domain.Observation{}, wrapAction(e, s.input.Proxy)
	}
	changed := p.rev() != revision
	if changed {
		return domain.Observation{}, failure("STALE_OBSERVATION", "The page navigated while being observed. Read it again.")
	}
	result.URL = domain.PublicURL(summary.URL)
	result.Title = summary.Title
	result.Text = summary.Text
	return result, nil
}

func (r *Runtime) Extract(ctx context.Context, id string, in domain.ExtractInput) ([]domain.ResearchRecord, error) {
	s, e := r.get(id)
	if e != nil {
		return nil, e
	}
	p, e := s.current("")
	if e != nil {
		return nil, e
	}
	revision := p.rev()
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
		Records []struct {
			Text string  `json:"text"`
			Href *string `json:"href"`
		} `json:"records"`
		SourceURL  string `json:"sourceUrl"`
		CapturedAt string `json:"capturedAt"`
	}
	e = evalJSON(ctx, p.page, `(selector,limit) => {
`+jsVisible+`
 const sourceUrl=location.href,capturedAt=new Date().toISOString();
 const records=Array.from(document.querySelectorAll(selector)).filter(visible).slice(0,limit).map(e=>{const link=e.matches('a[href]')?e:e.querySelector('a[href]');return {text:(e.innerText||e.textContent||'').trim().slice(0,8000),href:link&&/^https?:/.test(link.href)?link.href:null}});
 return {records,sourceUrl,capturedAt};
}`, []any{selector, limit}, &snapshot)
	if e != nil {
		return nil, failure("EXTRACTION_FAILED", scrub(e, s.input.Proxy))
	}
	changed := revision != p.rev()
	if changed {
		return nil, failure("STALE_OBSERVATION", "The document changed during collection. Read the current page again.")
	}
	records := make([]domain.ResearchRecord, 0, len(snapshot.Records))
	for _, item := range snapshot.Records {
		if strings.TrimSpace(item.Text) == "" {
			continue
		}
		if item.Href != nil {
			u := domain.PublicURL(*item.Href)
			item.Href = &u
		}
		records = append(records, domain.ResearchRecord{ID: uuid.NewString(), Text: item.Text, Href: item.Href, SourceURL: domain.PublicURL(snapshot.SourceURL), CapturedAt: snapshot.CapturedAt})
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
	limit = min(max(limit, 0), 30000)
	deadline := time.Now().Add(time.Duration(limit) * time.Millisecond)
	first := true
	for {
		if !first && !time.Now().Before(deadline) {
			break
		}
		if e := checkContext(ctx); e != nil {
			return domain.VerificationResult{}, e
		}
		s, e := r.get(id)
		if e != nil {
			return domain.VerificationResult{}, e
		}
		p, e := s.current("")
		if e != nil {
			return domain.VerificationResult{}, e
		}
		var snapshot struct {
			Matched bool   `json:"matched"`
			URL     string `json:"url"`
		}
		budget := time.Until(deadline)
		if first && limit == 0 {
			budget = 500 * time.Millisecond
		}
		if budget > 2*time.Second {
			budget = 2 * time.Second
		}
		if budget <= 0 {
			break
		}
		attemptCtx, cancel := context.WithTimeout(ctx, budget)
		e = evalJSON(attemptCtx, p.page, `(selector,text) => {`+jsVisible+`const e=selector?document.querySelector(selector):document.body;if(!e)return {matched:false,url:location.href};const shown=!selector||visible(e);return {matched:shown&&(!text||(e.innerText||'').includes(text)),url:location.href}}`, []any{v.Selector, v.Text}, &snapshot)
		cancel()
		first = false
		if cancelled := checkContext(ctx); cancelled != nil {
			return domain.VerificationResult{}, cancelled
		}
		urlMatches := v.URLIncludes == "" || strings.Contains(snapshot.URL, v.URLIncludes) || strings.Contains(domain.PublicURL(snapshot.URL), v.URLIncludes)
		if e == nil && snapshot.Matched && urlMatches {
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
