package browser

import (
	"aperture/internal/domain"
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	captureFieldByteLimit  = 64 << 10
	captureRecordByteLimit = 4 << 20
	captureResultByteLimit = 4 << 20
)

func captureCondition(ctx context.Context, p *pageState, c *domain.PageCondition, origins []string) (bool, error) {
	if c == nil {
		return true, nil
	}
	doc, _, err := p.resolveDocument(ctx, c.Frames, c.Shadow, origins)
	if err != nil {
		return false, err
	}
	node, err := uniqueElement(p.query(ctx, doc, c.Selector, c.Shadow))
	if err != nil {
		var coded interface{ CodeValue() string }
		if errors.As(err, &coded) && strings.EqualFold(coded.CodeValue(), "target_not_found") {
			return c.State == "absent" || c.State == "hidden", nil
		}
		return false, err
	}
	defer node.Release()
	var result bool
	err = nodeJSON(ctx, node, `function(state,text){`+jsPublish+`return state==='absent'?false:state==='hidden'?!visible(this):(state==='present'||visible(this))&&(!text||safeText(this).text.includes(text))}`, []any{c.State, c.TextIncludes}, &result)
	if err == nil {
		_, err = p.currentDocument(ctx, doc)
	}
	return result, err
}
func waitCaptureReady(ctx context.Context, s *running, p *pageState, in domain.PageCaptureInput) error {
	ms := 20000
	if in.Ready != nil && in.Ready.TimeoutMS > 0 {
		ms = in.Ready.TimeoutMS
	}
	if ms > 120000 {
		ms = 120000
	}
	wait, cancel := context.WithTimeout(ctx, time.Duration(ms)*time.Millisecond)
	defer cancel()
	for {
		if info, e := p.page.Context(wait).Info(); e != nil {
			return inspectionError(wait, e)
		} else if e = checkCaptureOrigin(info.URL, in.AllowedOrigins); e != nil {
			return e
		}
		if err := s.verifyScope(wait); err != nil {
			return err
		}
		if in.AuthAttention != nil {
			yes, e := captureCondition(wait, p, in.AuthAttention, in.AllowedOrigins)
			if e != nil {
				return e
			}
			if yes {
				return failure("AUTH_ATTENTION", "The source needs a person to sign in or resolve its attention condition.")
			}
		}
		yes, e := captureCondition(wait, p, in.Ready, in.AllowedOrigins)
		if e != nil {
			return e
		}
		if yes {
			return nil
		}
		select {
		case <-ctx.Done():
			return checkContext(ctx)
		case <-wait.Done():
			return failure("PAGE_NOT_READY", "The configured ready condition was not observed before the deadline.")
		case <-time.After(75 * time.Millisecond):
		}
	}
}

// Configuration is passed as data into this fixed script. It reads a rendered
// snapshot in one JS turn; it never evaluates caller-supplied code.
const capturePageScript = `function(spec,limit,detail,emptyCondition,checkNext){
` + jsVisible + `
` + jsQuery + `
 const issues=[];let budget=4*1024*1024,truncated=false,schemaMatched=true;
 const field=(row,f)=>{const source=f.source,nodes=source.selector?query(row,source.selector,source.shadow==='open'):[row];const result={value:null,truncated:false,source};if(nodes.length!==1){result.missingReason=nodes.length?'ambiguous':'not_found';return result}const e=nodes[0];if(!visible(e)){result.missingReason='not_visible';return result}if(e.type==='password'||/password|one-time-code|cc-/.test(e.autocomplete||'')){result.missingReason='sensitive';return result}let value;if(source.read==='value'){if(!('value'in e)){result.missingReason='not_a_value_control';return result}value=e.value}else if(source.read==='attribute'){value=e.getAttribute(source.attribute);if(value===null){result.missingReason='attribute_missing';return result}}else if(source.read==='text'){value=e.innerText??e.textContent??''}else {result.missingReason='unsupported_read';return result}value=String(value);if(f.normalize==='trim')value=value.trim();if(f.required&&value===''){result.missingReason='empty';return result}if(f.type==='url'&&value){try{const u=new URL(value,location.href);if(!['http:','https:'].includes(u.protocol)||u.username||u.password)throw 0;value=u.href}catch{result.missingReason='invalid_url';return result}}if(f.type==='decimal'&&!/^[+-]?(?:\d+(?:\.\d+)?|\.\d+)$/.test(value)){result.missingReason='invalid_decimal';return result}if(f.type==='boolean'&&!['true','false'].includes(value)){result.missingReason='invalid_boolean';return result}const cap=Math.min(65536,Math.max(0,budget));if(value.length>cap){value=value.slice(0,cap);result.truncated=true;truncated=true}budget-=value.length;result.value=value;return result};
 try{
 const rows=(detail?[document.body].filter(Boolean):query(document,spec.rows,spec.rowsShadow==='open')).filter(visible);if(rows.length>limit){truncated=true;issues.push('record_limit')}
 const records=[];
 for(const row of rows.slice(0,limit)){const fields=Object.create(null);for(const f of spec.fields){fields[f.name]=field(row,f);if(f.required&&fields[f.name].value===null){schemaMatched=false;issues.push('required_field_missing:'+f.name)}if(fields[f.name].truncated)issues.push('field_truncated:'+f.name)}let detailUrl='';if(spec.detail){const link=field(row,{source:spec.detail.link,type:'url',normalize:'none'});if(link.value!==null)detailUrl=link.value;else issues.push('detail_link_missing')};records.push({fields,detailUrl});if(budget<=0){truncated=true;issues.push('capture_size_limit');break}}
 let nextAvailable=false,nextUrl='';if(checkNext&&spec.next&&spec.next.kind!=='none'&&spec.next.selector){const nodes=query(document,spec.next.selector,spec.next.shadow==='open').filter(visible);if(nodes.length>1){schemaMatched=false;issues.push('pagination_ambiguous')}else if(nodes.length===1){const e=nodes[0];nextAvailable=!e.disabled&&e.getAttribute('aria-disabled')!=='true';if(nextAvailable&&spec.next.kind==='next-link'){try{const u=new URL(e.getAttribute('href'),location.href);if(!e.getAttribute('href')||!['http:','https:'].includes(u.protocol)||u.username||u.password)throw 0;nextUrl=u.href}catch{schemaMatched=false;issues.push('pagination_link_invalid');nextAvailable=false}}}}
 const emptyVerified=rows.length===0&&emptyCondition;if(rows.length===0&&!emptyVerified)issues.push('unverified_empty');return {url:location.href,capturedAt:new Date().toISOString(),records,nextAvailable,nextUrl,emptyVerified,schemaMatched,truncated,issues:Array.from(new Set(issues))};
 }catch{return {error:'SCHEMA_MISMATCH'}}
}`

const capturePaginationScript = `function(next){
` + jsVisible + `
` + jsQuery + `
 const issues=[];let schemaMatched=true,nextAvailable=false,nextUrl='';
 try{
 if(next&&next.kind!=='none'&&next.selector){const nodes=query(document,next.selector,next.shadow==='open').filter(visible);if(nodes.length>1){schemaMatched=false;issues.push('pagination_ambiguous')}else if(nodes.length===1){const e=nodes[0];nextAvailable=!e.disabled&&e.getAttribute('aria-disabled')!=='true';if(nextAvailable&&next.kind==='next-link'){try{const u=new URL(e.getAttribute('href'),location.href);if(!e.getAttribute('href')||!['http:','https:'].includes(u.protocol)||u.username||u.password)throw 0;nextUrl=u.href}catch{schemaMatched=false;issues.push('pagination_link_invalid');nextAvailable=false}}}}
 return {nextAvailable,nextUrl,schemaMatched,issues};
 }catch{return {error:'SCHEMA_MISMATCH'}}
}`

func truncateCaptureValue(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	if limit < 0 {
		limit = 0
	}
	for limit > 0 && !utf8.ValidString(value[:limit]) {
		limit--
	}
	return value[:limit]
}

func captureIssueAllowed(issue string, fields map[string]domain.FieldSpec) bool {
	switch issue {
	case "record_limit", "capture_size_limit", "unverified_empty", "pagination_ambiguous", "pagination_link_invalid", "detail_link_missing":
		return true
	}
	for _, prefix := range []string{"required_field_missing:", "field_truncated:"} {
		if name, ok := strings.CutPrefix(issue, prefix); ok {
			_, configured := fields[name]
			return configured
		}
	}
	return false
}

func appendCaptureIssue(issues []string, issue string) []string {
	if slices.Contains(issues, issue) {
		return issues
	}
	return append(issues, issue)
}

func validateCaptureResult(capture *domain.PageCapture, in domain.PageCaptureInput) error {
	if len(capture.Records) > in.Limit {
		return failure("SCHEMA_MISMATCH", "The page returned more records than the requested capture limit.")
	}
	configured := make(map[string]domain.FieldSpec, len(in.Collection.Fields))
	for _, field := range in.Collection.Fields {
		configured[field.Name] = field
	}
	for _, issue := range capture.Issues {
		if !captureIssueAllowed(issue, configured) {
			return failure("SCHEMA_MISMATCH", "The page returned invalid collection evidence.")
		}
	}
	resultBytes := 0
	for recordIndex := range capture.Records {
		record := &capture.Records[recordIndex]
		if len(record.DetailURL) > captureFieldByteLimit {
			return failure("SCHEMA_MISMATCH", "The page returned an oversized detail destination.")
		}
		for name := range record.Fields {
			if _, ok := configured[name]; !ok {
				return failure("SCHEMA_MISMATCH", fmt.Sprintf("The page returned an unconfigured field %q.", name))
			}
		}
		validated := make(map[string]domain.CapturedField, len(configured))
		recordBytes := 0
		for _, spec := range in.Collection.Fields {
			field, ok := record.Fields[spec.Name]
			if !ok {
				return failure("SCHEMA_MISMATCH", fmt.Sprintf("The page omitted configured field %q.", spec.Name))
			}
			if (field.Value != nil) == (field.MissingReason != "") {
				return failure("SCHEMA_MISMATCH", fmt.Sprintf("The page returned conflicting evidence for field %q.", spec.Name))
			}
			// Schema validity is derived here too; the page's claim is not trusted.
			if spec.Required && field.Value == nil {
				capture.SchemaMatched = false
				capture.Issues = appendCaptureIssue(capture.Issues, "required_field_missing:"+spec.Name)
			}
			if field.MissingReason != "" {
				switch field.MissingReason {
				case "ambiguous", "not_found", "not_visible", "sensitive", "not_a_value_control", "attribute_missing", "unsupported_read", "empty", "invalid_url", "invalid_decimal", "invalid_boolean":
				default:
					return failure("SCHEMA_MISMATCH", fmt.Sprintf("The page returned an invalid missing reason for field %q.", spec.Name))
				}
			}
			field.Source = spec.Source
			field.SourceURL = domain.PublicURL(capture.URL)
			field.CapturedAt = capture.CapturedAt
			if field.Value != nil {
				remaining := min(captureFieldByteLimit, captureRecordByteLimit-recordBytes, captureResultByteLimit-resultBytes)
				value := truncateCaptureValue(*field.Value, remaining)
				if len(value) != len(*field.Value) {
					field.Truncated = true
					capture.Truncated = true
					capture.Issues = appendCaptureIssue(capture.Issues, "field_truncated:"+spec.Name)
				}
				field.Value = &value
				recordBytes += len(value)
				resultBytes += len(value)
			}
			validated[spec.Name] = field
		}
		*record = domain.CapturedRecord{Fields: validated, DetailURL: record.DetailURL}
		// UTF-8 can exceed the page's character budget; keep the bounded prefix
		// once no further character could fit.
		if resultBytes > captureResultByteLimit-utf8.UTFMax {
			capture.Truncated = true
			capture.Issues = appendCaptureIssue(capture.Issues, "capture_size_limit")
			capture.Records = capture.Records[:recordIndex+1]
			break
		}
	}
	return nil
}

func (r *Runtime) CapturePage(ctx context.Context, id string, in domain.PageCaptureInput) (domain.PageCapture, error) {
	var out domain.PageCapture
	s, err := r.get(id)
	if err != nil {
		return out, err
	}
	if err = s.syncPages(ctx); err != nil {
		return out, err
	}
	p, err := s.current("")
	if err != nil {
		return out, err
	}
	p.attachLocator(s)
	if err = waitCaptureReady(ctx, s, p, in); err != nil {
		return out, err
	}
	revision := p.rev()
	if in.Limit <= 0 || in.Limit > 10000 || len(in.Collection.Fields) == 0 || len(in.Collection.Fields) > 64 {
		return out, failure("SCHEMA_MISMATCH", "Capture requires bounded fields and a record limit.")
	}
	var snapshot struct {
		domain.PageCapture
		Error string `json:"error"`
	}
	emptyCondition := false
	if in.Collection.Empty != nil {
		emptyCondition, err = captureCondition(ctx, p, in.Collection.Empty, in.AllowedOrigins)
		if err != nil {
			return out, err
		}
	}
	var targetFrames []string
	var targetShadow string
	if !in.Detail {
		targetFrames = in.Collection.RowsFrames
		targetShadow = in.Collection.RowsShadow
	}
	rowsDoc, _, err := p.resolveDocument(ctx, targetFrames, targetShadow, in.AllowedOrigins)
	if err != nil {
		return out, err
	}
	topDoc, err := p.topDocument(ctx)
	if err != nil {
		return out, err
	}
	if !p.permitsDocOrigins(topDoc, in.AllowedOrigins) {
		return out, failure("scope_violation", "The active page is outside allowedOrigins.")
	}
	if err = s.allowsURL(rowsDoc.url); err != nil {
		return out, err
	}
	nextSameFrame := domain.EqualFrameChains(targetFrames, in.Collection.Next.Frames)
	capturePayload := struct {
		Rows       string                `json:"rows"`
		RowsShadow string                `json:"rowsShadow,omitempty"`
		Fields     []domain.FieldSpec    `json:"fields"`
		Next       domain.PaginationSpec `json:"next"`
		Detail     *domain.DetailSpec    `json:"detail,omitempty"`
	}{
		Rows:       in.Collection.Rows,
		RowsShadow: targetShadow,
		Fields:     in.Collection.Fields,
		Next:       in.Collection.Next,
		Detail:     in.Collection.Detail,
	}
	err = frameJSON(ctx, p, rowsDoc, capturePageScript, []any{capturePayload, in.Limit, in.Detail, emptyCondition, nextSameFrame}, &snapshot)
	if err != nil {
		return out, wrapAction(err, s.input.Proxy)
	}
	if snapshot.Error != "" {
		return out, failure(snapshot.Error, "The configured collection selectors could not be evaluated.")
	}
	if !nextSameFrame && in.Collection.Next.Kind != "none" && in.Collection.Next.Selector != "" {
		nextDoc, _, nextErr := p.resolveDocument(ctx, in.Collection.Next.Frames, in.Collection.Next.Shadow, in.AllowedOrigins)
		if nextErr != nil {
			return out, nextErr
		}
		var nextSnap struct {
			NextAvailable bool     `json:"nextAvailable"`
			NextURL       string   `json:"nextUrl"`
			SchemaMatched bool     `json:"schemaMatched"`
			Issues        []string `json:"issues"`
			Error         string   `json:"error"`
		}
		nextErr = frameJSON(ctx, p, nextDoc, capturePaginationScript, []any{in.Collection.Next}, &nextSnap)
		if nextErr != nil {
			return out, wrapAction(nextErr, s.input.Proxy)
		}
		if nextSnap.Error != "" {
			return out, failure(nextSnap.Error, "The configured pagination selector could not be evaluated.")
		}
		if curNext, nextErr := p.currentDocument(ctx, nextDoc); nextErr != nil {
			return out, nextErr
		} else if !p.permitsDocOrigins(curNext, in.AllowedOrigins) {
			return out, failure("frame_out_of_scope", "The pagination frame is outside allowedOrigins.")
		}
		snapshot.NextAvailable = nextSnap.NextAvailable
		snapshot.NextURL = nextSnap.NextURL
		if !nextSnap.SchemaMatched {
			snapshot.SchemaMatched = false
		}
		for _, issue := range nextSnap.Issues {
			snapshot.Issues = appendCaptureIssue(snapshot.Issues, issue)
		}
	}
	if curRows, err := p.currentDocument(ctx, rowsDoc); err != nil {
		return out, err
	} else if !p.permitsDocOrigins(curRows, in.AllowedOrigins) {
		return out, failure("frame_out_of_scope", "The collection frame is outside allowedOrigins.")
	}
	snapshot.URL = topDoc.url
	if err = validateCaptureResult(&snapshot.PageCapture, in); err != nil {
		return out, err
	}
	changed := p.rev() != revision
	if changed {
		return out, failure("STALE_OBSERVATION", "The document changed during collection; retry the page without committing this capture.")
	}
	if err = s.allowsURL(snapshot.URL); err != nil {
		return out, err
	}
	if err = checkCaptureOrigin(snapshot.URL, in.AllowedOrigins); err != nil {
		return out, err
	}
	if err = s.verifyScope(ctx); err != nil {
		return out, err
	}
	out = snapshot.PageCapture
	out.PageID = p.id
	out.Revision = revision
	out.URL = domain.PublicURL(out.URL)
	if out.Records == nil {
		out.Records = []domain.CapturedRecord{}
	}
	for i := range out.Records {
		record := &out.Records[i]
		record.ID = uuid.NewString()
		record.SourceURL = out.URL
		record.CapturedAt = out.CapturedAt
		record.PageID = p.id
		record.Revision = revision
	}
	if out.NextURL != "" {
		if err = s.allowsURL(out.NextURL); err != nil {
			return out, err
		}
	}
	return out, nil
}

// Preview supplies source restrictions without changing a person's Session.
// A Run's persistent mediation scope is installed separately at launch/attach.
func checkCaptureOrigin(raw string, origins []string) error {
	if len(origins) == 0 {
		return nil
	}
	actual, err := canonicalOrigin(raw)
	if err != nil {
		return failure("SOURCE_MISMATCH", "The current page is not an allowed collection source.")
	}
	for _, allowed := range origins {
		origin, err := canonicalOrigin(allowed)
		if err == nil && origin == actual {
			return nil
		}
	}
	return failure("SOURCE_MISMATCH", "The current page is not an allowed collection source.")
}
