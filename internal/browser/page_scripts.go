package browser

const observationTitleLimit = 500

const jsVisible = `const visible=e=>{const r=Element.prototype.getBoundingClientRect.call(e),s=getComputedStyle(e);return r.width>0&&r.height>0&&s.display!=='none'&&s.visibility!=='hidden'&&s.opacity!=='0'};`

const jsQuery = `const query=(root,selector,pierce)=>{const found=Array.from(root.querySelectorAll(selector));if(pierce){for(const e of root.querySelectorAll('*'))if(e.shadowRoot)found.push(...query(e.shadowRoot,selector,true))}return found};`

// A named form control can shadow DOM properties. Both frame targeting and
// protected text traversal need the actual parent, including slots and hosts.
const jsComposedTree = `
 const nativeGetter=(proto,key)=>{
   const get=Object.getOwnPropertyDescriptor(proto,key).get;
   return node=>get.call(node);
 };
 const nodeKind=nativeGetter(Node.prototype,'nodeType');
 const shadowOf=nativeGetter(Element.prototype,'shadowRoot');
 const parentOf=nativeGetter(Node.prototype,'parentNode');
 const slotOf=nativeGetter(Element.prototype,'assignedSlot');
 const hostOf=nativeGetter(ShadowRoot.prototype,'host');
 const composedParent=e=>{
   const parent=slotOf(e)||parentOf(e);
   return parent instanceof ShadowRoot?hostOf(parent):parent;
 };
`

const jsSafeText = jsVisible + jsComposedTree + `
 const nextNode=nativeGetter(Node.prototype,'nextSibling');
 const firstNode=nativeGetter(Node.prototype,'firstChild');
 const tagOf=nativeGetter(Element.prototype,'tagName');
 const sensitiveSelector='input[type="password" i],[autocomplete*="password" i],[autocomplete*="one-time-code" i],[autocomplete*="cc-" i]';
 const protectedHere=e=>Element.prototype.matches.call(e,sensitiveSelector);
 const sensitive=e=>{
   for(let n=e;n&&nodeKind(n)===1;n=composedParent(n)){
     if(protectedHere(n))return true;
   }
   return false;
 };
 const protectedSlot=e=>{
   const slot=slotOf(e);
   return slot&&sensitive(slot);
 };
 const safeText=(root,includeShadow=true,forLabel=false)=>{
   let text='',visited=0,limited=false;
   const stack=[root];
   while(stack.length){
     if(text.length>=20000||visited>=5000){limited=true;break}
     const n=stack.pop();
     visited++;
     const next=n===root?null:nextNode(n);
     if(next)stack.push(next);
     const kind=nodeKind(n);
     if(kind===3){
       const parent=n.parentElement;
       if(parent&&visible(parent)&&(!n.assignedSlot||!sensitive(n.assignedSlot))){
         const room=20000-text.length;
         const value=n.textContent;
         if(value.length>room)limited=true;
         text+=value.slice(0,room)+' ';
       }
       continue;
     }
     if(kind!==1&&kind!==9&&kind!==11)continue;
     if(kind===1){
       if(n===root?sensitive(n):protectedHere(n)||protectedSlot(n))continue;
       // A control name must never fall back to a typed or editable value,
       // including editable descendants of label and aria-labelledby nodes.
       if(forLabel&&(n.isContentEditable||tagOf(n)==='TEXTAREA'||tagOf(n)==='SELECT'))continue;
       if(['SCRIPT','STYLE','NOSCRIPT'].includes(tagOf(n))||!visible(n))continue;
     }
     const first=firstNode(n);
     if(first)stack.push(first);
     const shadow=includeShadow&&kind===1&&shadowOf(n);
     if(shadow)stack.push(shadow);
   }
   const out=text.replace(/\s+/g,' ').trim();
   return {text:out.slice(0,20000),limited:limited||out.length>20000};
 };
`

const jsPublish = jsSafeText + `
 const labelText=e=>safeText(e,true,true).text;
 const metadata=(e,includeValue=true)=>{
   const tag=tagOf(e).toLowerCase().slice(0,64),type=tag==='input'?e.type:'';
   const attr=name=>Element.prototype.getAttribute.call(e,name);
   const labels=e.labels?Array.from(e.labels,labelText).join(' '):'';
   const labelled=(attr('aria-labelledby')||'').split(/\s+/).map(id=>{
     const n=Document.prototype.getElementById.call(document,id);
     return n?labelText(n):'';
   }).join(' ');
   const name=attr('aria-label')||labelled.trim()||labels||labelText(e)||attr('placeholder')||attr('title')||attr('name')||tag;
   const role=attr('role')||(tag==='button'?'button':tag==='a'?'link':tag==='select'?'combobox':type==='checkbox'?'checkbox':type==='radio'?'radio':['input','textarea','select'].includes(tag)||e.isContentEditable?'textbox':tag);
   const result={role:String(role).slice(0,64),name:String(name).trim().replace(/\s+/g,' ').slice(0,180),tag};
   if(type)result.type=type;
   if(sensitive(e))result.sensitive=true;
   else if(includeValue&&['input','textarea','select'].includes(tag))result.value=String(e.value||'').slice(0,1000);
   return result;
 };
 const walkElements=root=>{
   const firstElement=nativeGetter(Element.prototype,'firstElementChild');
   const nextElement=nativeGetter(Element.prototype,'nextElementSibling');
   const firstInDocument=nativeGetter(Document.prototype,'firstElementChild');
   const firstInFragment=nativeGetter(DocumentFragment.prototype,'firstElementChild');
   const result=[],stack=[root];
   let visited=0;
   while(stack.length){
     const n=stack.pop(),kind=nodeKind(n);
     if(kind===1){
       // Filtering affects results, never the per-frame traversal budget.
       if(visited===5000)return {nodes:result,limited:true};
       visited++;
       const next=n===root?null:nextElement(n);
       if(next)stack.push(next);
       // Keep an explicitly marked field discoverable without walking
       // through its protected children or projected content.
       if(protectedSlot(n)||(n===root&&!protectedHere(n)&&sensitive(n)))continue;
       result.push(n);
       if(protectedHere(n))continue;
     }
     const first=kind===1?firstElement(n):kind===9?firstInDocument(n):firstInFragment(n);
     if(first)stack.push(first);
     const shadow=kind===1&&shadowOf(n);
     if(shadow)stack.push(shadow);
   }
   return {nodes:result,limited:false};
 };
`

const jsInspect = jsPublish + `
 const inspectFrame=(root,selector,interactive,find,slots)=>{
   const t=safeText(root),walk=walkElements(root),metas=[],elements=[],frames=[];
   let overflow=false;
   for(const e of walk.nodes){
     if(!visible(e))continue;
     const tag=tagOf(e);
     if(tag==='IFRAME'||tag==='FRAME'){
       if(frames.length<21)frames.push(e);
       continue;
     }
     if(interactive&&!Element.prototype.matches.call(e,selector))continue;
     if(!find&&elements.length>=slots){overflow=true;continue}
     const m=metadata(e);
     if(find&&![m.name,m.role,m.tag,m.type||'',m.value||''].some(v=>v.toLowerCase().includes(find)))continue;
     if(elements.length<slots){metas.push(m);elements.push(e)}
     else overflow=true;
   }
   return [JSON.stringify({text:t.text,limited:t.limited,candidates:walk.limited,metas,overflow}),...elements,...frames];
 };
`
