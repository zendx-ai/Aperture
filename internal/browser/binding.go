package browser

import (
	"aperture/internal/domain"
	"context"
	"encoding/base64"
)

// ReadBindingTarget reads one exact editable destination. No generic script or
// selector-first fallback is exposed; ambiguity and secret controls fail closed.
func (r *Runtime) ReadBindingTarget(ctx context.Context, id string, in domain.BindingTarget) (domain.BindingValue, error) {
	var out domain.BindingValue
	s, err := r.get(id)
	if err != nil {
		return out, err
	}
	if !domain.IsHumanInput(ctx) {
		if err = s.verifyScope(ctx); err != nil {
			return out, err
		}
	}
	p, err := s.current(in.PageID)
	if err != nil {
		return out, err
	}
	revision := p.rev()
	if in.Revision != nil && *in.Revision != revision {
		return out, failure("STALE_OBSERVATION", "The binding document changed; observe it again.")
	}
	p.attachLocator(s)
	node, err := p.resolve(ctx, domain.Locator{Ref: in.Ref, Selector: in.Selector, Frames: in.Frames, Shadow: in.Shadow})
	if err != nil {
		return out, err
	}
	defer node.element.Release()
	var result struct {
		Value string `json:"value"`
		Files []struct {
			Name  string `json:"name"`
			Size  int64  `json:"size"`
			Bytes string `json:"bytes"`
		} `json:"files"`
		Kind  string `json:"kind"`
		Error string `json:"error"`
	}
	err = nodeJSON(ctx, node.element, `async function(){`+jsVisible+`const e=this,type=(e.type||'').toLowerCase(),a=(e.autocomplete||'').toLowerCase();if(type==='password'||/password|one-time-code|cc-/.test(a))return {error:'SECRET_BINDING_FORBIDDEN'};if(!e.isConnected||!visible(e)||e.disabled||e.readOnly)return {error:'BINDING_TARGET_UNAVAILABLE'};if(type==='file'){const selected=Array.from(e.files||[]);if(selected.length>1||selected.some(f=>f.size>20*1024*1024))return {error:'BINDING_VALUE_TOO_LARGE'};const files=[];for(const f of selected){const data=new Uint8Array(await f.arrayBuffer());if(data.length!==f.size)return {error:'BINDING_FILE_CHANGED'};let bytes='';for(let i=0;i<data.length;i+=32768)bytes+=String.fromCharCode(...data.subarray(i,i+32768));files.push({name:f.name,size:f.size,bytes:btoa(bytes)})}if(!e.isConnected||selected.length!==(e.files||[]).length||selected.some((f,i)=>f!==e.files[i]))return {error:'BINDING_FILE_CHANGED'};return {kind:'file',files,value:''}};if(!['INPUT','TEXTAREA','SELECT'].includes(e.tagName)&&!e.isContentEditable)return {error:'BINDING_TARGET_INVALID'};const value=['checkbox','radio'].includes(type)?String(e.checked):e.isContentEditable?e.textContent:e.value;if(value.length>1048576)return {error:'BINDING_VALUE_TOO_LARGE'};return {value,kind:e.isContentEditable?'contenteditable':type||e.tagName.toLowerCase()}}`, nil, &result)
	if err != nil {
		return out, wrapAction(err, s.input.Proxy)
	}
	if result.Error != "" {
		return out, failure(result.Error, "The exact binding target cannot be read safely; inspect its selector and control type.")
	}
	if err = p.recheck(ctx, node); err != nil {
		return out, err
	}
	changed := p.rev() != revision
	if changed {
		return out, failure("STALE_OBSERVATION", "The binding document changed during read-back.")
	}
	if !domain.IsHumanInput(ctx) {
		if err = s.verifyScope(ctx); err != nil {
			return out, err
		}
	}
	files := make([]domain.BindingFile, 0, len(result.Files))
	if len(result.Files) > 1 {
		return out, failure("BINDING_VALUE_TOO_LARGE", "Exact file bindings support one selected file up to 20 MiB.")
	}
	for _, file := range result.Files {
		if file.Size < 0 || file.Size > 20<<20 || len(file.Bytes) > base64.StdEncoding.EncodedLen(20<<20) {
			return out, failure("BINDING_VALUE_TOO_LARGE", "Selected file read-back exceeded its bound.")
		}
		data, e := base64.StdEncoding.DecodeString(file.Bytes)
		if e != nil || int64(len(data)) != file.Size {
			return out, failure("BINDING_FILE_CHANGED", "The selected file could not be read completely.")
		}
		files = append(files, domain.BindingFile{Name: file.Name, Size: file.Size, Digest: sha256Hex(data)})
	}
	return domain.BindingValue{Value: result.Value, Files: files, Kind: result.Kind, PageID: p.id, Revision: revision}, nil
}
