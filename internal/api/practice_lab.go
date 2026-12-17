package api

import (
	"database/sql"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"aperture/internal/domain"
	"aperture/internal/theme"

	_ "modernc.org/sqlite"
)

type practicePost struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	CreatedAt string `json:"createdAt"`
}
type practiceLab struct {
	mu sync.Mutex
	db *sql.DB
}

func openPracticeLab(dataDir string) (*practiceLab, error) {
	path := filepath.Join(dataDir, "practice.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS posts (id TEXT PRIMARY KEY, title TEXT NOT NULL, body TEXT NOT NULL, created_at TEXT NOT NULL)"); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &practiceLab{db: db}, nil
}
func (lab *practiceLab) Close() error { return lab.db.Close() }

var practiceRecords = []struct{ ID, Title, Text, Category string }{
	{"continuity", "A session worth coming back to", "A named profile preserves the context of a recurring research task. This is a synthetic practice record.", "Workflow"},
	{"sources", "Keep the source beside the finding", "Research records should carry their original URL and capture time. This practice page contains five records.", "Research"},
	{"unicode", "让浏览器理解你的工作", "中文输入、表情符号 🌱 和段落应该完整保留。这里的数据仅用于本地测试。", "中文"},
	{"outcomes", "A click is only the beginning", "A request can be dispatched without an observable result. Verify the outcome before reporting success.", "Operations"},
	{"resources", "Small fleets, clear limits", "Stopping unused sessions releases browser resources while retaining a saved profile.", "Resources"},
}

func (lab *practiceLab) Handle(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/lab/tasks" && r.Method == http.MethodGet:
		serveTaskPractice(w, r)
	case r.URL.Path == "/lab/posts" && r.Method == http.MethodGet:
		lab.list(w)
	case r.URL.Path == "/lab/posts" && r.Method == http.MethodPost:
		lab.publish(w, r)
	case r.URL.Path == "/lab/client.js" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = io.WriteString(w, practiceJS)
	case (r.URL.Path == "/lab" || strings.HasPrefix(r.URL.Path, "/lab/article/")) && r.Method == http.MethodGet:
		id := strings.TrimPrefix(r.URL.Path, "/lab/article/")
		items := practiceRecords
		if id != "/lab" && id != "" {
			items = nil
			for _, item := range practiceRecords {
				if item.ID == id {
					items = append(items, item)
				}
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = practiceHTML.Execute(w, struct {
			Items []struct{ ID, Title, Text, Category string }
		}{items})
	default:
		http.NotFound(w, r)
	}
}

func (lab *practiceLab) list(w http.ResponseWriter) {
	lab.mu.Lock()
	defer lab.mu.Unlock()
	rows, err := lab.db.Query("SELECT id,title,body,created_at FROM posts ORDER BY created_at DESC LIMIT 100")
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	defer rows.Close()
	posts := []practicePost{}
	for rows.Next() {
		var post practicePost
		if err := rows.Scan(&post.ID, &post.Title, &post.Body, &post.CreatedAt); err != nil {
			writeWorkspaceError(w, err)
			return
		}
		posts = append(posts, post)
	}
	if err := rows.Err(); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"posts": posts})
}

var practiceUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (lab *practiceLab) publish(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 25<<10)
	var input struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Body  string `json:"body"`
		Mode  string `json:"mode"`
	}
	if err := domain.DecodeStrict(r.Body, &input); err != nil {
		writeError(w, 400, "INVALID_POST", "Provide a valid practice note.", "")
		return
	}
	input.Title = strings.TrimSpace(input.Title)
	input.Body = strings.TrimSpace(input.Body)
	if !practiceUUID.MatchString(input.ID) || input.Title == "" || len([]rune(input.Title)) > 200 || input.Body == "" || len([]rune(input.Body)) > 20000 || (input.Mode != "" && input.Mode != "normal" && input.Mode != "blocked" && input.Mode != "uncertain") {
		writeError(w, 400, "INVALID_POST", "Provide an ID, title and content within the practice limits.", "")
		return
	}
	if input.Mode == "blocked" {
		writeJSON(w, 422, map[string]string{"error": "Practice prerequisite missing: this account has not linked a phone."})
		return
	}
	lab.mu.Lock()
	_, err := lab.db.Exec("INSERT OR IGNORE INTO posts(id,title,body,created_at) VALUES(?,?,?,?)", input.ID, input.Title, input.Body, time.Now().UTC().Format(time.RFC3339Nano))
	lab.mu.Unlock()
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	if input.Mode == "uncertain" {
		// The fixture commits, then loses its response to exercise reconciliation.
		if hijacker, ok := w.(http.Hijacker); ok {
			conn, _, err := hijacker.Hijack()
			if err == nil {
				_ = conn.Close()
				return
			}
		}
		return
	}
	writeJSON(w, 200, map[string]string{"id": input.ID, "status": "published"})
}

var practiceHTML = template.Must(template.New("lab").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Aperture practice workspace</title><style>` + theme.CSS() + `
*{box-sizing:border-box}body{margin:0;background:var(--canvas);color:var(--ink);font:15px/1.6 -apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif}header{padding:24px 40px;border-bottom:1px solid var(--line);background:var(--surface);display:flex;justify-content:space-between;align-items:center}header a{color:var(--accent);text-decoration:none;font-weight:650}main{max-width:1080px;margin:auto;padding:40px;display:grid;grid-template-columns:1fr 340px;gap:48px}h1{font-size:30px;letter-spacing:-.7px;line-height:1.25;margin:0 0 12px}h2{font-size:19px;margin:0 0 14px}h3{font-size:17px;margin:0 0 8px}p{margin:0 0 14px;color:var(--muted)}article{padding:22px 0;border-bottom:1px solid var(--line)}article a{color:var(--ink);text-decoration:none}small{color:var(--muted)}label{display:block;margin:16px 0 5px;font-size:13px;font-weight:600}input,textarea,select{width:100%;padding:10px 12px;border:1px solid var(--line-strong);border-radius:7px;font:inherit;background:var(--surface);color:var(--ink)}textarea{min-height:108px;resize:vertical}button{padding:10px 15px;border:1px solid var(--line-strong);border-radius:7px;cursor:pointer;color:var(--ink);background:var(--surface);font:inherit;font-weight:550}button.primary{background:var(--primary);color:var(--on-primary);border-color:var(--primary)}button:focus-visible,a:focus-visible,input:focus-visible,textarea:focus-visible,select:focus-visible{outline:3px solid var(--focus);outline-offset:3px}.actions{display:flex;gap:8px;margin-top:18px}.notice{font-size:13px;padding:12px 14px;background:var(--surface-soft);border-radius:8px;margin:18px 0}.receipt{font-size:13px;padding:12px 0;min-height:44px;white-space:pre-wrap}.post{padding:10px 0;border-top:1px solid var(--line)}.post strong{display:block}.post span{white-space:pre-wrap}.storage{margin-top:28px;padding-top:22px;border-top:1px solid var(--line)}#search{margin-top:24px}.empty{font-size:13px;color:var(--muted)}@media(max-width:760px){main{grid-template-columns:1fr;padding:24px;gap:30px}header{padding:20px 24px}}
</style><script src="/lab/client.js" defer></script></head><body><header><a href="/lab">Aperture / Practice</a><small>Local fixture · synthetic data</small></header><main><section><h1>Try a complete browser workflow.</h1><p>Collect the reading list, save your place, or publish a practice note. Everything on this page stays in your local workspace.</p><input id="search" aria-label="Search practice records" placeholder="Filter the reading list…"><p><small id="result-count">{{len .Items}} practice records</small></p><div id="records">{{range .Items}}<article data-record data-id="{{.ID}}"><small>{{.Category}}</small><h3><a href="/lab/article/{{.ID}}">{{.Title}}</a></h3><p>{{.Text}}</p></article>{{end}}</div><div class="storage"><h2>Profile continuity</h2><p id="session-state">Checking saved state…</p><button id="save-session">Remember this session</button><p><small>Writes a practice cookie, localStorage and IndexedDB entry.</small></p></div></section><aside><h2>Publish a practice note</h2><p>Use this form to test a reviewable write and its confirmation.</p><form id="compose"><label for="post-title">Title</label><input id="post-title" name="title" required maxlength="200" placeholder="A useful finding"><label for="post-content">Content</label><textarea id="post-content" name="content" required placeholder="Write in English, 中文, or both…"></textarea><label for="fault-mode">Outcome scenario</label><select id="fault-mode"><option value="normal">Normal confirmation</option><option value="blocked">Missing prerequisite</option><option value="uncertain">Commit, then lose the response</option></select><div class="actions"><button class="primary" id="publish" type="submit">Publish note</button><button id="reconcile" type="button">Check status</button></div></form><div id="confirmation" class="receipt" aria-live="polite"></div><div class="notice">A successful click is not proof of publication. Check the saved note when the outcome is uncertain.</div><h2>Published locally</h2><div id="published-posts" aria-live="polite"><p class="empty">Loading practice notes…</p></div></aside></main></body></html>`))

const practiceJS = `const byId=id=>document.getElementById(id);
const receipt=byId('confirmation');
const makeId=()=>{const bytes=new Uint8Array(16);crypto.getRandomValues(bytes);bytes[6]=(bytes[6]&15)|64;bytes[8]=(bytes[8]&63)|128;const h=Array.from(bytes,b=>b.toString(16).padStart(2,'0')).join('');return h.slice(0,8)+'-'+h.slice(8,12)+'-'+h.slice(12,16)+'-'+h.slice(16,20)+'-'+h.slice(20)};
let pendingId=sessionStorage.getItem('practice_pending_id');
const renderStorage=()=>{byId('session-state').textContent=localStorage.getItem('practice_saved')?'Welcome back. This profile remembers your saved session.':'This profile has not saved a practice session yet.'};
renderStorage();
byId('save-session').addEventListener('click',()=>{localStorage.setItem('practice_saved','Remembered 中文 🌱');document.cookie='practice_login=remembered; Path=/; SameSite=Lax; Max-Age=31536000';const req=indexedDB.open('aperture-practice',1);req.onupgradeneeded=()=>req.result.createObjectStore('notes');req.onsuccess=()=>{const tx=req.result.transaction('notes','readwrite');tx.objectStore('notes').put('Saved research 中文','checkpoint');tx.oncomplete=()=>req.result.close()};renderStorage()});
byId('search').addEventListener('input',e=>{let count=0;document.querySelectorAll('[data-record]').forEach(node=>{node.hidden=!node.textContent.toLowerCase().includes(e.target.value.toLowerCase());if(!node.hidden)count++});byId('result-count').textContent=count+' visible practice records'});
async function loadPosts(){const res=await fetch('/lab/posts');const data=await res.json();const holder=byId('published-posts');holder.replaceChildren();if(!data.posts.length){const p=document.createElement('p');p.className='empty';p.textContent='No practice notes yet.';holder.append(p)}for(const post of data.posts){const div=document.createElement('div');div.className='post';div.dataset.postId=post.id;const title=document.createElement('strong');title.textContent=post.title;const body=document.createElement('span');body.textContent=post.body;div.append(title,body);holder.append(div)}return data.posts}
byId('compose').addEventListener('submit',async e=>{e.preventDefault();const mode=byId('fault-mode').value;if(mode==='blocked'){receipt.textContent='Blocked: link a phone in this practice account before publishing.';return}pendingId=makeId();sessionStorage.setItem('practice_pending_id',pendingId);receipt.textContent='Submitting…';try{const res=await fetch('/lab/posts',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:pendingId,title:byId('post-title').value,body:byId('post-content').value,mode})});const data=await res.json();if(!res.ok)throw new Error(data.error||'Submission failed');receipt.textContent='Published · receipt '+data.id;await loadPosts()}catch(error){receipt.textContent='Outcome uncertain. Check status before trying to publish again.';await loadPosts()}});
byId('reconcile').addEventListener('click',async()=>{const posts=await loadPosts();const match=posts.find(p=>p.id===pendingId);receipt.textContent=match?'Published · verified receipt '+match.id:'No matching receipt was found. The outcome is still unconfirmed.'});
loadPosts().catch(()=>{byId('published-posts').textContent='Could not load practice notes. Reload to try again.'});`
