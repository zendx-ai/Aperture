import type { FastifyInstance } from 'fastify';
import { DatabaseSync } from 'node:sqlite';
import { join } from 'node:path';
import { z } from 'zod';

const records = [
  { id: 'continuity', title: 'A session worth coming back to', text: 'A named profile preserves the context of a recurring research task. This is a synthetic practice record.', category: 'Workflow' },
  { id: 'sources', title: 'Keep the source beside the finding', text: 'Research records should carry their original URL and capture time. This practice page contains five records.', category: 'Research' },
  { id: 'unicode', title: '让浏览器理解你的工作', text: '中文输入、表情符号 🌱 和段落应该完整保留。这里的数据仅用于本地测试。', category: '中文' },
  { id: 'outcomes', title: 'A click is only the beginning', text: 'A request can be dispatched without an observable result. Verify the outcome before reporting success.', category: 'Operations' },
  { id: 'resources', title: 'Small fleets, clear limits', text: 'Stopping unused sessions releases browser resources while retaining a saved profile.', category: 'Resources' },
];
const escape = (value: string) => value.replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]!));

export async function registerLab(app: FastifyInstance, dataDir: string) {
  const db = new DatabaseSync(join(dataDir, 'practice.sqlite'));
  db.exec('CREATE TABLE IF NOT EXISTS posts (id TEXT PRIMARY KEY, title TEXT NOT NULL, body TEXT NOT NULL, created_at TEXT NOT NULL)');
  const list = () => db.prepare('SELECT id, title, body, created_at AS createdAt FROM posts ORDER BY created_at DESC LIMIT 100').all();
  app.get('/lab/posts', async () => ({ posts: list() }));
  app.post('/lab/posts', async (request, reply) => {
    const input = z.object({ id: z.uuid(), title: z.string().trim().min(1).max(200), body: z.string().trim().min(1).max(20000), mode: z.enum(['normal', 'blocked', 'uncertain']).default('normal') }).parse(request.body);
    if (input.mode === 'blocked') return reply.code(422).send({ error: 'Practice prerequisite missing: this account has not linked a phone.' });
    db.prepare('INSERT OR IGNORE INTO posts(id,title,body,created_at) VALUES(?,?,?,?)').run(input.id, input.title, input.body, new Date().toISOString());
    if (input.mode === 'uncertain') { reply.hijack(); reply.raw.destroy(); return; }
    return { id: input.id, status: 'published' };
  });
  const page = (selected?: string) => {
    const items = selected ? records.filter(r => r.id === selected) : records;
    return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Aperture practice workspace</title><style>
    *{box-sizing:border-box}body{margin:0;background:#f6f7f6;color:#202b2a;font:15px/1.6 -apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif}header{padding:24px 40px;border-bottom:1px solid #dfe4e1;background:white;display:flex;justify-content:space-between;align-items:center}header a{color:#246a5b;text-decoration:none;font-weight:650}main{max-width:1080px;margin:auto;padding:40px;display:grid;grid-template-columns:1fr 340px;gap:48px}h1{font-size:30px;letter-spacing:-.7px;line-height:1.25;margin:0 0 12px}h2{font-size:19px;margin:0 0 14px}h3{font-size:17px;margin:0 0 8px}p{margin:0 0 14px;color:#4a605a}article{padding:22px 0;border-bottom:1px solid #d9e1dd}article a{color:#263c36;text-decoration:none}small{color:#657971}label{display:block;margin:16px 0 5px;font-size:13px;font-weight:600}input,textarea,select{width:100%;padding:10px 12px;border:1px solid #c8d4ce;border-radius:7px;font:inherit;background:#fff;color:#223831}textarea{min-height:108px;resize:vertical}button{padding:10px 15px;border:1px solid #bad0c6;border-radius:7px;cursor:pointer;color:#223b31;background:#fff;font:inherit;font-weight:550}button.primary{background:#225e4e;color:white;border-color:#225e4e}button:focus-visible,a:focus-visible,input:focus-visible,textarea:focus-visible,select:focus-visible{outline:3px solid #308976;outline-offset:3px}.actions{display:flex;gap:8px;margin-top:18px}.notice{font-size:13px;padding:12px 14px;background:#e9efeb;border-radius:8px;margin:18px 0}.receipt{font-size:13px;padding:12px 0;min-height:44px;white-space:pre-wrap}.post{padding:10px 0;border-top:1px solid #dbe3de}.post strong{display:block}.post span{white-space:pre-wrap}.storage{margin-top:28px;padding-top:22px;border-top:1px solid #d9e1dd}#search{margin-top:24px}.empty{font-size:13px;color:#5e7169}@media(max-width:760px){main{grid-template-columns:1fr;padding:24px;gap:30px}header{padding:20px 24px}}
    </style><script src="/lab/client.js" defer></script></head><body><header><a href="/lab">Aperture / Practice</a><small>Local fixture · synthetic data</small></header><main><section><h1>Try a complete browser workflow.</h1><p>Collect the reading list, save your place, or publish a practice note. Everything on this page stays in your local workspace.</p><input id="search" aria-label="Search practice records" placeholder="Filter the reading list…"><p><small id="result-count">${items.length} practice records</small></p><div id="records">${items.map(r => `<article data-record data-id="${r.id}"><small>${r.category}</small><h3><a href="/lab/article/${r.id}">${escape(r.title)}</a></h3><p>${escape(r.text)}</p></article>`).join('')}</div><div class="storage"><h2>Profile continuity</h2><p id="session-state">Checking saved state…</p><button id="save-session">Remember this session</button><p><small>Writes a practice cookie, localStorage and IndexedDB entry.</small></p></div></section><aside><h2>Publish a practice note</h2><p>Use this form to test a reviewable write and its confirmation.</p><form id="compose"><label for="post-title">Title</label><input id="post-title" name="title" required maxlength="200" placeholder="A useful finding"><label for="post-content">Content</label><textarea id="post-content" name="content" required placeholder="Write in English, 中文, or both…"></textarea><label for="fault-mode">Outcome scenario</label><select id="fault-mode"><option value="normal">Normal confirmation</option><option value="blocked">Missing prerequisite</option><option value="uncertain">Commit, then lose the response</option></select><div class="actions"><button class="primary" id="publish" type="submit">Publish note</button><button id="reconcile" type="button">Check status</button></div></form><div id="confirmation" class="receipt" aria-live="polite"></div><div class="notice">A successful click is not proof of publication. Check the saved note when the outcome is uncertain.</div><h2>Published locally</h2><div id="published-posts" aria-live="polite"><p class="empty">Loading practice notes…</p></div></aside></main></body></html>`;
  };
  app.get('/lab', async (_request, reply) => reply.type('text/html').send(page()));
  app.get<{ Params: { id: string } }>('/lab/article/:id', async (request, reply) => reply.type('text/html').send(page(request.params.id)));
  app.get('/lab/client.js', async (_request, reply) => reply.type('text/javascript').send(`
    const byId=id=>document.getElementById(id);
    const receipt=byId('confirmation');
    // Docker's host alias is not a secure context; getRandomValues works there too.
    const makeId=()=>{const bytes=new Uint8Array(16);crypto.getRandomValues(bytes);bytes[6]=(bytes[6]&15)|64;bytes[8]=(bytes[8]&63)|128;const h=Array.from(bytes,b=>b.toString(16).padStart(2,'0')).join('');return h.slice(0,8)+'-'+h.slice(8,12)+'-'+h.slice(12,16)+'-'+h.slice(16,20)+'-'+h.slice(20)};
    let pendingId=sessionStorage.getItem('practice_pending_id');
    const renderStorage=()=>{byId('session-state').textContent=localStorage.getItem('practice_saved')?'Welcome back. This profile remembers your saved session.':'This profile has not saved a practice session yet.'};
    renderStorage();
    byId('save-session').addEventListener('click',()=>{
      localStorage.setItem('practice_saved','Remembered 中文 🌱');document.cookie='practice_login=remembered; Path=/; SameSite=Lax; Max-Age=31536000';
      const req=indexedDB.open('aperture-practice',1);req.onupgradeneeded=()=>req.result.createObjectStore('notes');req.onsuccess=()=>{const tx=req.result.transaction('notes','readwrite');tx.objectStore('notes').put('Saved research 中文','checkpoint');tx.oncomplete=()=>req.result.close()};renderStorage();
    });
    byId('search').addEventListener('input',e=>{let count=0;document.querySelectorAll('[data-record]').forEach(node=>{node.hidden=!node.textContent.toLowerCase().includes(e.target.value.toLowerCase());if(!node.hidden)count++});byId('result-count').textContent=count+' visible practice records'});
    async function loadPosts(){const res=await fetch('/lab/posts');const data=await res.json();const holder=byId('published-posts');holder.replaceChildren();if(!data.posts.length){const p=document.createElement('p');p.className='empty';p.textContent='No practice notes yet.';holder.append(p)}for(const post of data.posts){const div=document.createElement('div');div.className='post';div.dataset.postId=post.id;const title=document.createElement('strong');title.textContent=post.title;const body=document.createElement('span');body.textContent=post.body;div.append(title,body);holder.append(div)}return data.posts}
    byId('compose').addEventListener('submit',async e=>{e.preventDefault();const mode=byId('fault-mode').value;if(mode==='blocked'){receipt.textContent='Blocked: link a phone in this practice account before publishing.';return}pendingId=makeId();sessionStorage.setItem('practice_pending_id',pendingId);receipt.textContent='Submitting…';try{const res=await fetch('/lab/posts',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:pendingId,title:byId('post-title').value,body:byId('post-content').value,mode})});const data=await res.json();if(!res.ok)throw new Error(data.error||'Submission failed');receipt.textContent='Published · receipt '+data.id;await loadPosts()}catch(error){receipt.textContent='Outcome uncertain. Check status before trying to publish again.';await loadPosts()}});
    byId('reconcile').addEventListener('click',async()=>{const posts=await loadPosts();const match=posts.find(p=>p.id===pendingId);receipt.textContent=match?'Published · verified receipt '+match.id:'No matching receipt was found. The outcome is still unconfirmed.'});
    loadPosts().catch(()=>{byId('published-posts').textContent='Could not load practice notes. Reload to try again.'});
  `));
  app.addHook('onClose', async () => { db.close(); });
}
