package browser

import (
	"context"
	"fmt"

	"aperture/internal/domain"
)

// The page computes this digest itself. Editable values and file content never
// cross the browser protocol into the trusted application.
const draftDigestScript = `async (binding) => {` + jsQuery + `
 async function hash(bytes) {
  if (globalThis.crypto?.subtle) {const result=await crypto.subtle.digest('SHA-256',bytes);return Array.from(new Uint8Array(result),v=>v.toString(16).padStart(2,'0')).join('')}
  const k=[0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2];
  const state=[0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19];const padded=new Uint8Array(Math.ceil((bytes.length+9)/64)*64);padded.set(bytes);padded[bytes.length]=0x80;const data=new DataView(padded.buffer);data.setUint32(padded.length-8,Math.floor(bytes.length/0x20000000));data.setUint32(padded.length-4,(bytes.length*8)>>>0);const words=new Uint32Array(64);const rot=(v,n)=>(v>>>n)|(v<<(32-n));
  for(let block=0;block<padded.length;block+=64){for(let i=0;i<16;i++)words[i]=data.getUint32(block+i*4);for(let i=16;i<64;i++){const a=words[i-15],b=words[i-2];words[i]=(words[i-16]+(rot(a,7)^rot(a,18)^(a>>>3))+words[i-7]+(rot(b,17)^rot(b,19)^(b>>>10)))>>>0}let[a,b,c,d,e,f,g,h]=state;for(let i=0;i<64;i++){const first=(h+(rot(e,6)^rot(e,11)^rot(e,25))+((e&f)^(~e&g))+k[i]+words[i])>>>0;const second=((rot(a,2)^rot(a,13)^rot(a,22))+((a&b)^(a&c)^(b&c)))>>>0;h=g;g=f;f=e;e=(d+first)>>>0;d=c;c=b;b=a;a=(first+second)>>>0}const next=[a,b,c,d,e,f,g,h];for(let i=0;i<8;i++)state[i]=(state[i]+next[i])>>>0}return state.map(v=>v.toString(16).padStart(8,'0')).join('');
 }
 const controls=query(document,'input,textarea,select,[contenteditable]:not([contenteditable="false"])',true).map((e,index)=>({index,tag:e.tagName,id:e.id,name:e.getAttribute('name'),type:e.getAttribute('type'),disabled:Boolean(e.disabled),readOnly:Boolean(e.readOnly),value:'value' in e?String(e.value):null,checked:'checked' in e?e.checked:null,selected:e.tagName==='SELECT'?Array.from(e.options,o=>({value:o.value,text:o.text,selected:o.selected})):null,html:e.isContentEditable?e.innerHTML:null,files:e.tagName==='INPUT'&&e.type==='file'?Array.from(e.files||[]):[]}));
 const complete=await Promise.all(controls.map(async c=>({...c,files:await Promise.all(c.files.map(async file=>({name:file.name,type:file.type,size:file.size,lastModified:file.lastModified,digest:await hash(new Uint8Array(await file.arrayBuffer()))})))})));
 return hash(new TextEncoder().encode(JSON.stringify({...binding,url:location.href,controls:complete})));
}`

func (r *Runtime) DraftDigest(ctx context.Context, id string, locators ...domain.Locator) (string, error) {
	s, err := r.get(id)
	if err != nil {
		return "", err
	}
	if err = s.verifyScope(ctx); err != nil {
		return "", err
	}
	p, err := s.current("")
	if err != nil {
		return "", err
	}
	p.attachLocator(s)
	revision := p.rev()
	top, err := p.topDocument(ctx)
	if err != nil {
		return "", err
	}
	documents := []frameDocument{top}
	var target *locatedNode
	if len(locators) > 1 {
		return "", failure("invalid_target", "Choose one draft target.")
	}
	if len(locators) == 1 {
		node, err := p.resolve(ctx, locators[0])
		if err != nil {
			return "", err
		}
		defer node.element.Release()
		target = &node
		if node.document.frame != top.frame {
			documents = append(documents, node.document)
		}
	}
	var digests []string
	for _, doc := range documents {
		var digest string
		if err := frameJSON(ctx, p, doc, draftDigestScript, []any{map[string]any{"pageId": p.id, "revision": revision, "frameId": doc.frame, "epoch": doc.epoch, "document": doc.backend, "origin": doc.origin}}, &digest); err != nil {
			return "", wrapAction(err, s.input.Proxy)
		}
		digests = append(digests, digest)
	}
	for _, doc := range documents {
		if _, err = p.currentDocument(ctx, doc); err != nil {
			return "", err
		}
	}
	if revision != p.rev() {
		return "", failure("stale_observation", "The page changed while checking the draft. Review it again.")
	}
	if target != nil {
		if err = p.recheck(ctx, *target); err != nil {
			return "", err
		}
	}
	if err = s.verifyScope(ctx); err != nil {
		return "", err
	}
	return sha256Hex([]byte(fmt.Sprint(digests))), nil
}
