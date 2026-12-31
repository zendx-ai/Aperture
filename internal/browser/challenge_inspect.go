package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"

	"github.com/go-rod/rod/lib/proto"
)

type challengeFrameCandidate struct {
	targetID     proto.TargetTargetID
	sessionID    proto.TargetSessionID
	parentTarget proto.TargetTargetID
	parent       proto.TargetSessionID
	page         *pageState
	url          string
	profile      challengeProfile
	visibility   int
	inline       bool
}

type challengeClick struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Label string  `json:"label"`
}

type challengeRect struct {
	Left   float64 `json:"left"`
	Top    float64 `json:"top"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type challengeDragObservation struct {
	Handle challengeRect   `json:"handle"`
	Track  challengeRect   `json:"track"`
	Target *challengeClick `json:"target"`
	Panel  *challengeRect  `json:"panel"`
	Label  string          `json:"label"`
}

type challengeObservation struct {
	Title   string                    `json:"title"`
	Ready   string                    `json:"ready"`
	Text    string                    `json:"text"`
	Width   float64                   `json:"width"`
	Height  float64                   `json:"height"`
	Success bool                      `json:"success"`
	Failure bool                      `json:"failure"`
	Blocked bool                      `json:"blocked"`
	Click   *challengeClick           `json:"click"`
	Hold    *challengeClick           `json:"hold"`
	Drag    *challengeDragObservation `json:"drag"`
}

type challengeViewport struct {
	left, top, right, bottom float64
}

func (viewport challengeViewport) contains(value point) bool {
	return value.x >= viewport.left && value.x < viewport.right && value.y >= viewport.top && value.y < viewport.bottom
}

type challengeDragPlan struct {
	Start, End point
	Detail     string
}

type topDocumentIframeRectOptions struct {
	minWidth       float64
	minHeight      float64
	requireVisible bool
	scrollIntoView bool
}

func (solver *challengeSolver) findAllFrames(ctx context.Context, p *pageState) ([]challengeFrameCandidate, error) {
	s := solver.s
	list, err := (proto.TargetGetTargets{}).Call(s.browser.Context(ctx))
	if err != nil {
		return nil, err
	}
	var candidates []challengeFrameCandidate
	seen := map[string]bool{}
	s.mu.Lock()
	for _, info := range list.TargetInfos {
		if info.Type != "iframe" {
			continue
		}
		profile, ok := solver.profileForFrameURL(info.URL)
		if !ok {
			continue
		}
		tracked := s.targets[info.TargetID]
		if tracked == nil || !tracked.included || tracked.session == "" {
			continue
		}
		parent := s.targetSessions[tracked.parent]
		if parent == nil || parent.info == nil || parent.info.Type != proto.TargetTargetInfoTypePage || parent.info.TargetID != p.page.TargetID {
			continue
		}
		seen[string(info.TargetID)] = true
		candidates = append(candidates, challengeFrameCandidate{targetID: info.TargetID, sessionID: tracked.session, parentTarget: parent.info.TargetID, parent: tracked.parent, page: p, url: info.URL, profile: profile})
	}
	s.mu.Unlock()
	// Same-process child frames have no separate iframe target. Page.getFrameTree
	// exposes their frame IDs in the owning page session so the same capability
	// probe and point conversion still apply.
	tree, err := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
	if err == nil && tree != nil && tree.FrameTree != nil && tree.FrameTree.Frame != nil {
		var visit func(children []*proto.PageFrameTree)
		visit = func(children []*proto.PageFrameTree) {
			for _, child := range children {
				if child == nil || child.Frame == nil || seen[string(child.Frame.ID)] {
					continue
				}
				if profile, ok := solver.profileForFrameURL(child.Frame.URL); ok {
					candidates = append(candidates, challengeFrameCandidate{
						targetID: proto.TargetTargetID(child.Frame.ID), sessionID: p.page.SessionID,
						parentTarget: p.page.TargetID, parent: p.page.SessionID, page: p, url: child.Frame.URL, profile: profile,
					})
				}
				visit(child.ChildFrames)
			}
		}
		visit(tree.FrameTree.ChildFrames)
	}
	return solver.rankFrameCandidates(ctx, p, candidates), nil
}

func visibleInlineExpression(selectors []string) string {
	encoded, _ := json.Marshal(selectors)
	return `function(){const sels=` + string(encoded) + `;for(const s of sels){for(const el of document.querySelectorAll(s)){const r=el.getBoundingClientRect();const st=getComputedStyle(el);if(r.width>=80&&r.height>=40&&st.display!=="none"&&st.visibility!=="hidden"&&parseFloat(st.opacity||"1")>0&&r.bottom>0&&r.top<innerHeight&&r.right>0&&r.left<innerWidth)return true;}}return false;}`
}

func (solver *challengeSolver) findInlineCandidate(ctx context.Context, p *pageState) (challengeFrameCandidate, bool) {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return challengeFrameCandidate{}, false
	}
	info, err := p.page.Context(ctx).Info()
	if err != nil || info == nil {
		return challengeFrameCandidate{}, false
	}
	for _, profile := range builtinChallengeProfiles {
		if len(profile.InlineSelectors) == 0 {
			continue
		}
		value, _, evalErr := p.evalOnDocument(ctx, doc, visibleInlineExpression(profile.InlineSelectors), nil, true)
		if evalErr != nil || value == nil || !value.Value.Bool() {
			continue
		}
		tree, treeErr := (proto.PageGetFrameTree{}).Call(p.page.Context(ctx))
		if treeErr != nil || tree == nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
			continue
		}
		return challengeFrameCandidate{
			targetID: proto.TargetTargetID(tree.FrameTree.Frame.ID), sessionID: p.page.SessionID,
			parentTarget: p.page.TargetID, parent: p.page.SessionID, page: p, url: info.URL, profile: profile, visibility: 3, inline: true,
		}, true
	}
	return challengeFrameCandidate{}, false
}

func (solver *challengeSolver) inlineRect(ctx context.Context, p *pageState, profile challengeProfile) (challengeLLMViewport, bool) {
	if len(profile.InlineSelectors) == 0 {
		return challengeLLMViewport{}, false
	}
	doc, err := p.topDocument(ctx)
	if err != nil {
		return challengeLLMViewport{}, false
	}
	encoded, _ := json.Marshal(profile.InlineSelectors)
	expression := `function(){const sels=` + string(encoded) + `;let best=null,area=0;for(const s of sels){for(const el of document.querySelectorAll(s)){const r=el.getBoundingClientRect();const st=getComputedStyle(el);if(r.width<80||r.height<40||st.display==="none"||st.visibility==="hidden"||parseFloat(st.opacity||"1")<=0||r.bottom<=0||r.top>=innerHeight||r.right<=0||r.left>=innerWidth)continue;const a=r.width*r.height;if(a>area){area=a;best=[r.left,r.top,r.width,r.height];}}}return best?JSON.stringify(best):"";}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	if err != nil || value == nil {
		return challengeLLMViewport{}, false
	}
	var rect []float64
	if err := json.Unmarshal([]byte(value.Value.Str()), &rect); err != nil || len(rect) != 4 || rect[2] <= 0 || rect[3] <= 0 {
		return challengeLLMViewport{}, false
	}
	full, err := fullLLMViewport(ctx, p)
	if err != nil {
		return challengeLLMViewport{}, false
	}
	left := math.Max(0, rect[0]-8)
	top := math.Max(0, rect[1]-8)
	right := math.Min(full.width, rect[0]+rect[2]+8)
	bottom := math.Min(full.height, rect[1]+rect[3]+8)
	if right-left < 48 || bottom-top < 32 {
		return challengeLLMViewport{}, false
	}
	return challengeLLMViewport{left: left, top: top, width: right - left, height: bottom - top}, true
}

func (solver *challengeSolver) inlineSuccess(ctx context.Context, p *pageState, profile challengeProfile) bool {
	if len(profile.InlineSuccessSelectors) == 0 && len(profile.InlineSuccessTextParts) == 0 {
		return false
	}
	doc, err := p.topDocument(ctx)
	if err != nil {
		return false
	}
	selectors, _ := json.Marshal(profile.InlineSuccessSelectors)
	parts, _ := json.Marshal(profile.InlineSuccessTextParts)
	roots, _ := json.Marshal(profile.InlineSelectors)
	expression := `function(){const sels=` + string(selectors) + `;const parts=` + string(parts) + `;const roots=` + string(roots) + `;const visible=el=>{const r=el.getBoundingClientRect();const st=getComputedStyle(el);return r.width>1&&r.height>1&&st.display!=="none"&&st.visibility!=="hidden"&&parseFloat(st.opacity||"1")>0;};for(const s of sels){for(const el of document.querySelectorAll(s)){if(visible(el))return true;}}for(const s of roots){for(const root of document.querySelectorAll(s)){if(!visible(root))continue;const text=(root.innerText||"").toLowerCase();if(parts.some(p=>text.includes(p.toLowerCase())))return true;}}return false;}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	return err == nil && value != nil && value.Value.Bool()
}

func topDocumentIframeRect(ctx context.Context, p *pageState, profile challengeProfile) (float64, float64, float64, float64, bool) {
	return topDocumentIframeRectWithOptions(ctx, p, profile, topDocumentIframeRectOptions{
		minWidth:       1,
		minHeight:      1,
		requireVisible: true,
	})
}

func topDocumentIframeRectWithOptions(ctx context.Context, p *pageState, profile challengeProfile, opts topDocumentIframeRectOptions) (float64, float64, float64, float64, bool) {
	doc, err := p.topDocument(ctx)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	hosts, _ := json.Marshal(profile.FrameHostSuffixes)
	paths, _ := json.Marshal(profile.FramePathFragments)
	minW, minH := opts.minWidth, opts.minHeight
	if minW <= 0 {
		minW = 1
	}
	if minH <= 0 {
		minH = 1
	}
	visCheck := ""
	if opts.requireVisible {
		visCheck = `const st=getComputedStyle(f);if(st.display==="none"||st.visibility==="hidden"||parseFloat(st.opacity||"1")<=0)continue;`
	}
	scrollSnippet := ""
	if opts.scrollIntoView {
		scrollSnippet = `if(r.top<0||r.bottom>innerHeight||r.left<0||r.right>innerWidth){chosen.scrollIntoView({block:"center",inline:"center"});r=chosen.getBoundingClientRect()}`
	}
	expression := fmt.Sprintf(
		`function(){const hosts=%s,paths=%s;let chosen=null,area=0;for(const f of document.querySelectorAll("iframe")){let u;try{u=new URL(f.src)}catch(e){continue}const host=u.hostname.toLowerCase(),path=u.pathname.toLowerCase();if(!hosts.some(h=>host===h||host.endsWith("."+h)))continue;if(paths.length&&!paths.some(x=>path.includes(x)))continue;const r=f.getBoundingClientRect();%sif(r.width<%v||r.height<%v)continue;const a=r.width*r.height;if(a>area){area=a;chosen=f}}if(!chosen)return "";let r=chosen.getBoundingClientRect();%sreturn JSON.stringify([r.left,r.top,r.width,r.height])}`,
		string(hosts), string(paths), visCheck, minW, minH, scrollSnippet,
	)
	value, _, err := p.evalOnDocument(ctx, doc, expression, nil, true)
	if err != nil || value == nil {
		return 0, 0, 0, 0, false
	}
	var rect []float64
	if json.Unmarshal([]byte(value.Value.Str()), &rect) != nil || len(rect) != 4 || rect[2] <= 0 || rect[3] <= 0 {
		return 0, 0, 0, 0, false
	}
	return rect[0], rect[1], rect[2], rect[3], true
}

const frameOwnerBoxScript = `function(){
 let el=this,visible=true;
 while(el&&el.nodeType===1){
  const s=getComputedStyle(el);
  if(s.display==="none"||s.visibility==="hidden"||s.visibility==="collapse"||parseFloat(s.opacity||"1")<=0.05){visible=false;break;}
  el=el.parentElement;
 }
 const r=this.getBoundingClientRect();
 return JSON.stringify([r.left,r.top,r.width,r.height,visible&&r.width>0&&r.height>0?1:0]);
}`

// frameOwnerBox reports the iframe element's viewport rectangle in its parent
// document and whether the element and all of its ancestors are actually
// visible. A profile can match several frames at once, so this per-candidate
// owner lookup is authoritative; applying one frame's rectangle to every
// candidate would let a hidden 0x0 or preloaded frame outrank the visible one.
func frameOwnerBox(ctx context.Context, parent targetSession, frameID proto.PageFrameID) (left, top, width, height float64, visible, ok bool) {
	owner, err := (proto.DOMGetFrameOwner{FrameID: frameID}).Call(parent)
	if err != nil || owner == nil || owner.BackendNodeID == 0 {
		return 0, 0, 0, 0, false, false
	}
	resolved, err := (proto.DOMResolveNode{BackendNodeID: owner.BackendNodeID}).Call(parent)
	if err != nil || resolved == nil || resolved.Object == nil || resolved.Object.ObjectID == "" {
		return 0, 0, 0, 0, false, false
	}
	value, err := (proto.RuntimeCallFunctionOn{
		ObjectID:            resolved.Object.ObjectID,
		FunctionDeclaration: frameOwnerBoxScript,
		ReturnByValue:       true,
	}).Call(parent)
	if err != nil || value == nil || value.Result == nil {
		return 0, 0, 0, 0, false, false
	}
	var box []float64
	if json.Unmarshal([]byte(value.Result.Value.Str()), &box) != nil || len(box) != 5 {
		return 0, 0, 0, 0, false, false
	}
	return box[0], box[1], box[2], box[3], box[4] > 0, true
}

func rankFrameBox(left, top, w, h, viewportWidth, viewportHeight float64) (int, float64) {
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	if !(left > -5000 && top > -5000 && left < 5000 && top < 5000) {
		return 1, w * h
	}
	if left+w <= 0 || top+h <= 0 || left >= viewportWidth || top >= viewportHeight {
		return 2, w * h
	}
	right := math.Min(left+w, viewportWidth)
	bottom := math.Min(top+h, viewportHeight)
	visibleWidth := math.Max(0, right-math.Max(left, 0))
	visibleHeight := math.Max(0, bottom-math.Max(top, 0))
	return 3, visibleWidth * visibleHeight
}

func (solver *challengeSolver) rankFrameCandidates(ctx context.Context, p *pageState, candidates []challengeFrameCandidate) []challengeFrameCandidate {
	if len(candidates) == 0 {
		return candidates
	}
	width, height := 1440.0, 900.0
	if metrics, err := (proto.PageGetLayoutMetrics{}).Call(p.page.Context(ctx)); err == nil && metrics != nil && metrics.CSSLayoutViewport != nil {
		width, height = float64(metrics.CSSLayoutViewport.ClientWidth), float64(metrics.CSSLayoutViewport.ClientHeight)
	}
	type ranked struct {
		candidate challengeFrameCandidate
		score     int
		area      float64
		order     int
	}
	items := make([]ranked, len(candidates))
	resolvedAny := false
	for i, candidate := range candidates {
		score := 0
		area := 0.0
		parent := targetSession{solver.s, candidate.parent, ctx}
		if left, top, w, h, visible, ok := frameOwnerBox(ctx, parent, proto.PageFrameID(candidate.targetID)); ok {
			resolvedAny = true
			if visible {
				score, area = rankFrameBox(left, top, w, h, width, height)
			}
		}
		candidate.visibility = score
		candidates[i] = candidate
		items[i] = ranked{candidate: candidate, score: score, area: area, order: i}
	}
	if !resolvedAny {
		// Same-process frames normally resolve their owner element as well. Keep
		// the top-document fallback for engine configurations that cannot resolve
		// a frame owner; it only applies when no candidate resolved at all, so one
		// visible iframe cannot promote unrelated hidden frames of the same family.
		for i := range items {
			if left, top, w, h, ok := topDocumentIframeRect(ctx, p, candidates[i].profile); ok {
				score, area := rankFrameBox(left, top, w, h, width, height)
				if score > items[i].score || (score == items[i].score && area > items[i].area) {
					items[i].score = score
					items[i].area = area
					items[i].candidate.visibility = score
					candidates[i] = items[i].candidate
				}
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		if items[i].area != items[j].area {
			return items[i].area > items[j].area
		}
		return items[i].order < items[j].order
	})
	rankedCandidates := make([]challengeFrameCandidate, len(items))
	for i, item := range items {
		rankedCandidates[i] = item.candidate
	}
	return rankedCandidates
}

func (solver *challengeSolver) createFrameIsolatedWorld(client targetSession, frameID proto.PageFrameID, worldName string) (proto.PageFrameID, *proto.PageCreateIsolatedWorldResult, error) {
	world, err := (proto.PageCreateIsolatedWorld{FrameID: frameID, WorldName: worldName}).Call(client)
	if err == nil {
		return frameID, world, nil
	}
	tree, treeErr := (proto.PageGetFrameTree{}).Call(client)
	if treeErr != nil || tree.FrameTree == nil || tree.FrameTree.Frame == nil {
		return frameID, nil, err
	}
	frameID = tree.FrameTree.Frame.ID
	world, err = (proto.PageCreateIsolatedWorld{FrameID: frameID, WorldName: worldName}).Call(client)
	return frameID, world, err
}

func (solver *challengeSolver) inspectFrame(ctx context.Context, candidate challengeFrameCandidate) (challengeObservation, proto.PageFrameID, error) {
	var observation challengeObservation
	callCtx, cancel := context.WithTimeout(ctx, challengeInspectionTimeout)
	defer cancel()
	client := targetSession{solver.s, candidate.sessionID, callCtx}
	frameID, world, err := solver.createFrameIsolatedWorld(client, proto.PageFrameID(candidate.targetID), "aperture-challenge")
	if err != nil {
		return observation, frameID, err
	}
	result, err := (proto.RuntimeEvaluate{Expression: challengeInspectionScript, ContextID: world.ExecutionContextID, ReturnByValue: true}).Call(client)
	if err != nil {
		return observation, frameID, err
	}
	if result.ExceptionDetails != nil || result.Result == nil {
		return observation, frameID, errors.New("challenge frame inspection failed")
	}
	if err := json.Unmarshal([]byte(result.Result.Value.Str()), &observation); err != nil {
		return observation, frameID, err
	}
	return observation, frameID, nil
}

func (solver *challengeSolver) activatePreClickElement(ctx context.Context, candidate challengeFrameCandidate) bool {
	if len(candidate.profile.PreClickSelectors) == 0 {
		return false
	}
	key := candidateKey(candidate)
	solver.mu.Lock()
	if solver.preClickActivated == nil {
		solver.preClickActivated = map[string]bool{}
	}
	if solver.preClickActivated[key] {
		solver.mu.Unlock()
		return false
	}
	solver.preClickActivated[key] = true
	solver.mu.Unlock()
	client := targetSession{solver.s, candidate.sessionID, ctx}
	_, world, err := solver.createFrameIsolatedWorld(client, proto.PageFrameID(candidate.targetID), "aperture-challenge-activate")
	if err != nil {
		return false
	}
	selJSON, _ := json.Marshal(strings.Join(candidate.profile.PreClickSelectors, ","))
	expr := `(function(){const b=document.querySelector(` + string(selJSON) + `);if(!b)return false;b.click();return true})()`
	result, err := (proto.RuntimeEvaluate{Expression: expr, ContextID: world.ExecutionContextID, ReturnByValue: true}).Call(client)
	return err == nil && result != nil && result.Result != nil && result.Result.Value.Bool()
}

// challengeInspectionScript is intentionally capability-based. It reports
// visible verification state, a labelled click control, or a draggable handle
// with its track/target/visual panel. It contains no site or vendor selectors.
const challengeInspectionScript = `(function(){
 const width=Math.max(0,innerWidth||0),height=Math.max(0,innerHeight||0);
 const clean=value=>String(value||"").replace(/\s+/g," ").trim();
 const out={title:clean(document.title),ready:document.readyState,text:"",width:width,height:height,success:false,failure:false,blocked:false,click:null,hold:null,drag:null};
 const body=document.body;
 if(!body)return JSON.stringify(out);
 out.text=clean(body.innerText).slice(0,600);
 if(/\b(success|solved|verified|passed)\b|验证成功|已验证|通过验证/i.test(out.text)){out.success=true;}
 if(/\b(failed|failure|incorrect|not correct|error|blocked|denied)\b|验证失败|不正确|拒绝访问/i.test(out.text)){out.failure=true;}
 if(/request has been blocked|you have been blocked|request blocked|blocked as it may cause|access denied|访问被拒绝|请求被拦截|请求已被阻止/i.test(out.text)){out.blocked=true;}
 const rectOf=el=>{
  if(!el||!el.isConnected)return null;
  const r=el.getBoundingClientRect(),s=getComputedStyle(el);
  if(r.width<1||r.height<1||s.display==="none"||s.visibility==="hidden"||parseFloat(s.opacity||"1")<=0.05)return null;
  return {left:r.left,top:r.top,width:r.width,height:r.height,right:r.right,bottom:r.bottom,cx:r.left+r.width/2,cy:r.top+r.height/2};
 };
 for(const el of document.querySelectorAll('[class*="success" i],[class*="solved" i],[class*="passed" i],[data-result="success" i],[data-state="success" i],[data-status="success" i]')){if(rectOf(el)){out.success=true;break;}}
 for(const el of document.querySelectorAll('input[type="checkbox"]:checked,[role="checkbox"][aria-checked="true"],[role="switch"][aria-checked="true"]')){if(rectOf(el)){out.success=true;break;}}
 let handle=null;
 for(const el of document.querySelectorAll('*')){
  const tag=el.tagName;if(tag==='SCRIPT'||tag==='STYLE'||tag==='NOSCRIPT'||tag==='META'||tag==='LINK'||tag==='HEAD')continue;
  const r=rectOf(el);if(!r)continue;
  const role=(el.getAttribute('role')||'').toLowerCase();
  const isRange=el.matches('input[type="range"]');
  const css=getComputedStyle(el);
  let score=0;
  if(role==='slider'||isRange)score+=12;
  const nativeDraggable=tag==='IMG'||tag==='A';
  if(el.getAttribute('draggable')==='true'||(el.draggable===true&&!nativeDraggable))score+=5;
  const cursor=css.cursor||"";
  if(/(^|[-_ ])(grab|grabbing)([-_ ]|$)/i.test(cursor))score+=8;
  const tokens=clean([el.id,typeof el.className==='string'?el.className:'',el.getAttribute('aria-label'),el.getAttribute('title'),el.getAttribute('data-testid')].filter(Boolean).join(' '));
  if(/(^|[^a-z])(slider|handle|knob|thumb|drag)([^a-z]|$)/i.test(tokens))score+=3;
  if(/(container|target|mask|text|icon|track|rail|background|puzzle|wrapper|label|logo|brand|avatar|banner)/i.test(tokens)&&role!=='slider'&&!isRange&&!/grab|grabbing/i.test(cursor))score-=6;
  let hr=r;
  const rangeLike=isRange||(role==='slider'&&r.width>r.height*2.5&&r.width<=900);
  if(rangeLike){
   const min=Number(el.min||0),max=Number(el.max||100),val=Number(el.value||0);
   const ratio=max>min?Math.min(1,Math.max(0,(val-min)/(max-min))):0;
   const thumbW=Math.min(28,Math.max(14,r.height));
   const left=r.left+(r.width-thumbW)*ratio;
   hr={left:left,top:r.top,width:thumbW,height:r.height,right:left+thumbW,bottom:r.bottom,cx:left+thumbW/2,cy:r.cy};
  }
  if(hr.width<14||hr.height<12||hr.width>220||hr.height>180)continue;
  if(!handle||score>handle.score||(score===handle.score&&hr.width*hr.height<handle.rect.width*handle.rect.height)){handle={el:el,rect:hr,score:score,range:rangeLike};}
 }
 if(handle&&handle.score>0){
  let trackEl=handle.el,trackRect=null;
  if(handle.range){trackRect=rectOf(handle.el);}
  else{
   for(let depth=0,a=handle.el.parentElement;a&&depth<5;a=a.parentElement,depth++){
    const ar=rectOf(a);if(!ar)continue;
    if(ar.width>=handle.rect.width*1.8&&ar.width<=1200&&ar.height>=handle.rect.height*0.65&&ar.height<=Math.max(handle.rect.height*3.6,96)){trackEl=a;trackRect=ar;break;}
   }
  }
  if(trackRect){
   let target=null;
   if(!handle.range&&trackEl){
    for(const el of trackEl.querySelectorAll('*')){
     if(el===handle.el||handle.el.contains(el)||el.contains(handle.el))continue;
     const er=rectOf(el);if(!er||er.width<8||er.height<8)continue;
     const txt=clean([el.id,typeof el.className==='string'?el.className:'',el.getAttribute('aria-label'),el.getAttribute('title')].filter(Boolean).join(' '));
     if(!/(target|slot|goal|dest|end)([^a-z]|$)/i.test(txt))continue;
     if(er.cx<=handle.rect.cx+4)continue;
     if(!target||er.cx<target.x)target={x:er.cx,y:er.cy};
    }
   }
   let panel=null;
   if(!target){
    let scope=trackEl;for(let k=0;k<5&&scope.parentElement;k++)scope=scope.parentElement;
    const nodes=scope?scope.querySelectorAll('canvas,img,[style*="background-image"],[class*="puzzle" i],[class*="image" i],[class*="background" i]'):[];
    for(const el of nodes){
     const er=rectOf(el);if(!er||er.width<trackRect.width*0.8||er.width>trackRect.width*1.8||er.height<30||er.height>trackRect.width*1.2)continue;
     if(er.bottom>trackRect.top+2)continue;
     if(!panel||er.width*er.height>panel.width*panel.height)panel={left:er.left,top:er.top,width:er.width,height:er.height};
    }
   }
   out.drag={handle:{left:handle.rect.left,top:handle.rect.top,width:handle.rect.width,height:handle.rect.height},track:{left:trackRect.left,top:trackRect.top,width:trackRect.width,height:trackRect.height},target:target,panel:panel,label:clean(handle.el.getAttribute('aria-label')||handle.el.getAttribute('title')||"slider")};
  }
 }
 if(!out.drag){
  const holdPattern=/(press\s*&\s*hold|press\s+and\s+hold|hold\s+to\s+(confirm|verify|continue|prove)|按住|长按)/i;
  const holdNegative=/(cancel|close|feedback|support|privacy|terms|reload|refresh|try again|dismiss|关闭|取消|重试|刷新)/i;
  let holdBest=null;
  for(const el of document.querySelectorAll('button,[role="button"],input[type="button"],input[type="submit"],canvas,[id*="captcha" i],[class*="captcha" i]')){
   const r=rectOf(el);if(!r||r.width<8||r.height<8||el.disabled||el.getAttribute('aria-disabled')==='true')continue;
   const label=clean([el.getAttribute('aria-label'),el.getAttribute('title'),el.innerText,el.value].filter(Boolean).join(' ')).slice(0,160);
   if(!holdPattern.test(label)||holdNegative.test(label))continue;
   const score=(el.matches('button,[role="button"],input')?3:0)+(r.width*r.height<200000?2:0);
   if(!holdBest||score>holdBest.score)holdBest={score:score,x:r.cx,y:r.cy,label:label};
  }
  if(holdBest)out.hold={x:holdBest.x,y:holdBest.y,label:holdBest.label};
 }
 if(true){
  const positive=/(verify|verification|human|robot|security|confirm|continue|proceed|check|start|slide|drag|hold|press|验证|确认|继续|真人|人类|安全)/i;
  const negative=/(cancel|close|feedback|contact|support|privacy|term|policy|reload|refresh|retry|try again|audio|listen|language|help|more info|dismiss|decline|拒绝|关闭|重试|刷新|联系|隐私|音频|帮助)/i;
  let best=null;
  for(const el of document.querySelectorAll('button,input[type="checkbox"],input[type="button"],input[type="submit"],[role="checkbox"],[role="button"],[role="switch"]')){
   const r=rectOf(el);if(!r||r.width<8||r.height<8)continue;
   if(el.disabled||el.getAttribute('aria-disabled')==='true')continue;
   const label=clean([el.getAttribute('aria-label'),el.getAttribute('title'),el.innerText,el.value].filter(Boolean).join(' ')).slice(0,140);
   if(negative.test(label))continue;
   let score=0;
   if(el.matches('input[type="checkbox"],[role="checkbox"],[role="switch"]'))score+=5;
   if(positive.test(label))score+=4;
   if(el.matches('button,input[type="submit"],input[type="button"],[role="button"]'))score+=1;
   if(score<4)continue;
   if(!best||score>best.score)best={score:score,x:r.cx,y:r.cy,label:label};
  }
  if(best)out.click={x:best.x,y:best.y,label:best.label};
  if(!out.click&&!out.success&&!out.drag&&!out.hold&&width>=120&&width<=700&&height>=24&&height<=180){out.click={x:Math.min(32,width/2),y:height/2,label:"compact verification area"};}
 }
 return JSON.stringify(out);
})()`

func (solver *challengeSolver) frameOffset(ctx context.Context, p *pageState, candidate challengeFrameCandidate, frameID proto.PageFrameID, innerWidth, innerHeight float64) (point, challengeViewport, error) {
	parent := targetSession{solver.s, candidate.parent, ctx}
	owner, err := (proto.DOMGetFrameOwner{FrameID: frameID}).Call(parent)
	if err != nil && owner == nil {
		return point{}, challengeViewport{}, err
	}
	if owner == nil || owner.BackendNodeID == 0 {
		return point{}, challengeViewport{}, errors.New("frame owner unavailable")
	}
	box, err := (proto.DOMGetBoxModel{BackendNodeID: owner.BackendNodeID}).Call(parent)
	if err != nil || box.Model == nil || len(box.Model.Content) != 8 {
		return point{}, challengeViewport{}, errors.New("frame layout unavailable")
	}
	q := box.Model.Content
	if innerWidth <= 0 || innerHeight <= 0 ||
		math.Abs(q[2]-q[0]-innerWidth) > 1.5 || math.Abs(q[7]-q[1]-innerHeight) > 1.5 ||
		math.Abs(q[3]-q[1]) > 1.5 || math.Abs(q[6]-q[0]) > 1.5 ||
		math.Abs(q[4]-q[2]) > 1.5 || math.Abs(q[5]-q[7]) > 1.5 {
		return point{}, challengeViewport{}, errors.New("frame is scaled or transformed")
	}
	metrics, err := (proto.PageGetLayoutMetrics{}).Call(p.page.Context(ctx))
	if err != nil || metrics == nil || metrics.CSSLayoutViewport == nil {
		return point{}, challengeViewport{}, errors.New("page viewport unavailable")
	}
	viewport := metrics.CSSLayoutViewport
	// DOM.getBoxModel reports viewport-relative quads; keep the visible bounds in
	// the same coordinate space so scrolling an offscreen frame does not move
	// the target outside an imaginary page-offset viewport.
	return point{q[0], q[1]}, challengeViewport{
		left: 0, top: 0,
		right: float64(viewport.ClientWidth), bottom: float64(viewport.ClientHeight),
	}, nil
}

func (solver *challengeSolver) tryScrollFrameIntoView(ctx context.Context, key string, candidate challengeFrameCandidate, frameID proto.PageFrameID) bool {
	solver.mu.Lock()
	attempts := solver.scrolls[key]
	if attempts >= 2 {
		solver.mu.Unlock()
		return false
	}
	solver.scrolls[key] = attempts + 1
	solver.mu.Unlock()
	parent := targetSession{solver.s, candidate.parent, ctx}
	owner, err := (proto.DOMGetFrameOwner{FrameID: frameID}).Call(parent)
	if err != nil || owner == nil || owner.BackendNodeID == 0 {
		return false
	}
	if err := (proto.DOMScrollIntoViewIfNeeded{BackendNodeID: owner.BackendNodeID}).Call(parent); err != nil {
		return false
	}
	return true
}

func (solver *challengeSolver) buildDragPlan(ctx context.Context, p *pageState, offset point, viewport challengeViewport, candidate challengeFrameCandidate, observation challengeObservation) (challengeDragPlan, bool, string) {
	drag := observation.Drag
	if drag == nil {
		return challengeDragPlan{}, false, "No slider target was identified."
	}
	handle, track := drag.Handle, drag.Track
	if handle.Width < 8 || handle.Height < 8 || track.Width < handle.Width*1.2 || track.Height < 8 {
		return challengeDragPlan{}, false, "The slider geometry is not usable yet."
	}
	start := point{offset.x + handle.Left + handle.Width/2, offset.y + handle.Top + handle.Height/2}
	minCenter := offset.x + track.Left + handle.Width/2
	maxCenter := offset.x + track.Left + track.Width - handle.Width/2
	end := point{maxCenter, start.y}
	detail := "Dragged the " + candidate.profile.Label + " slider handle toward the end of its track with trusted pointer input."
	if drag.Target != nil {
		end = point{offset.x + drag.Target.X, offset.y + drag.Target.Y}
		detail = "Dragged the " + candidate.profile.Label + " slider handle to the visible target with trusted pointer input."
	} else if drag.Panel != nil {
		panel := *drag.Panel
		if panel.Width < 16 || panel.Height < 8 {
			return challengeDragPlan{}, false, "The visual verification panel is too small to inspect."
		}
		scrollX, scrollY := pageScrollOffset(ctx, p)
		clip := &proto.PageViewport{X: offset.x + panel.Left + scrollX, Y: offset.y + panel.Top + scrollY, Width: panel.Width, Height: panel.Height, Scale: 1}
		shot, err := p.page.Context(ctx).Timeout(challengeScreenshotTimeout).Screenshot(false, &proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatPng, Clip: clip, FromSurface: true})
		if err != nil || len(shot) == 0 || len(shot) > challengeMaxScreenshotBytes {
			return challengeDragPlan{}, false, "Waiting for the visual verification image to become available."
		}
		leftFraction := math.Min(0.35, math.Max(0.06, handle.Width/math.Max(1, panel.Width)))
		fraction, confidence, found := sliderGapOffset(shot, leftFraction)
		if !found {
			return challengeDragPlan{}, false, "No confident visual target was found in the verification image."
		}
		end.x = offset.x + panel.Left + fraction*panel.Width
		end.y = start.y
		detail = fmt.Sprintf("Dragged the %s slider to the visual gap at %.0f%% width (confidence %.2f).", candidate.profile.Label, fraction*100, confidence)
	}
	if drag.Target == nil {
		end.x = math.Min(maxCenter, math.Max(minCenter, end.x))
	}
	if end.x <= start.x+2 {
		return challengeDragPlan{}, false, "The slider target is at or left of its resting handle."
	}
	if !viewport.contains(start) || !viewport.contains(end) {
		return challengeDragPlan{}, false, "The slider gesture is outside the visible viewport."
	}
	return challengeDragPlan{Start: start, End: end, Detail: detail}, true, ""
}

func (solver *challengeSolver) hasResponseToken(ctx context.Context, p *pageState, profile challengeProfile) bool {
	if len(profile.ResponseTokenNames) == 0 {
		return false
	}
	doc, err := p.topDocument(ctx)
	if err != nil {
		return false
	}
	var selector strings.Builder
	for i, name := range profile.ResponseTokenNames {
		if i > 0 {
			selector.WriteByte(',')
		}
		selector.WriteString(`input[name="`)
		selector.WriteString(strings.ReplaceAll(name, `"`, ``))
		selector.WriteString(`"],textarea[name="`)
		selector.WriteString(strings.ReplaceAll(name, `"`, ``))
		selector.WriteString(`"]`)
	}
	const expression = `function(selector){return [...document.querySelectorAll(selector)].some(node=>typeof node.value==="string"&&node.value.length>0)}`
	value, _, err := p.evalOnDocument(ctx, doc, expression, []any{selector.String()}, true)
	if err == nil && value != nil && value.Value.Bool() {
		return true
	}
	if len(profile.ResponseCookieNames) > 0 {
		cookies, cookieErr := (proto.NetworkGetCookies{}).Call(p.page.Context(ctx))
		if cookieErr == nil && cookies != nil {
			for _, cookie := range cookies.Cookies {
				if cookie == nil || strings.TrimSpace(cookie.Value) == "" {
					continue
				}
				for _, name := range profile.ResponseCookieNames {
					if strings.EqualFold(cookie.Name, name) {
						return true
					}
				}
			}
		}
	}
	return false
}

func (solver *challengeSolver) looksLikeChallengeShell(ctx context.Context, p *pageState, info *proto.TargetTargetInfo) bool {
	if info == nil {
		return false
	}
	title := strings.TrimSpace(strings.ToLower(info.Title))
	u, err := url.Parse(info.URL)
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	short := strings.TrimPrefix(host, "www.")
	shellTitle := title == "" || title == host || title == short || title == strings.ToLower(info.URL)
	if !shellTitle {
		return false
	}
	doc, docErr := p.topDocument(ctx)
	if docErr != nil {
		return true
	}
	value, _, evalErr := p.evalOnDocument(ctx, doc, `function(){return (document.body&&document.body.innerText||"").trim().length}`, nil, true)
	if evalErr != nil || value == nil {
		return true
	}
	return value.Value.Int() < 40
}
