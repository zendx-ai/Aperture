package browser

const jsVisible = `const visible=e=>{const r=e.getBoundingClientRect(),s=getComputedStyle(e);return r.width>0&&r.height>0&&s.display!=='none'&&s.visibility!=='hidden'&&s.opacity!=='0'};`
const jsCondition = `const condition=(c,missing=false)=>{if(!c)return missing;const nodes=Array.from(document.querySelectorAll(c.selector)),state=c.state||'visible';if(state==='absent')return nodes.length===0;if(state==='hidden')return nodes.length===0||nodes.every(e=>!visible(e));return nodes.some(e=>(state==='present'||visible(e))&&(!c.textIncludes||(e.innerText||e.textContent||'').includes(c.textIncludes)))};`
