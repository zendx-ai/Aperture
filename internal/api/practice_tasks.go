package api

import (
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"aperture/internal/theme"
)

// The practice source is intentionally ordinary HTML served outside the trusted
// workspace UI. All collection uses the same browser path as a user source.
var taskPracticeItems = []struct{ ID, Name, Price string }{
	{"001", "Desk lamp · 台灯", "19.90"},
	{"002", "Notebook 🌱", "0.10"},
	{"003", "Café cup", "1200.00"},
	{"004", "Travel pouch", "8.05"},
	{"005", "Precision ruler", "0007.50"},
}

func serveTaskPractice(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	items := taskPracticeItems[:0:0]
	for _, item := range taskPracticeItems {
		if strings.Contains(strings.ToLower(item.Name), strings.ToLower(query)) {
			items = append(items, item)
		}
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	const pageSize = 2
	start := min((page-1)*pageSize, len(items))
	if start < 0 {
		start = len(items)
	}
	end := min(start+pageSize, len(items))
	next := ""
	if end < len(items) {
		next = "/lab/tasks?page=" + strconv.Itoa(page+1) + "&q=" + url.QueryEscape(query)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = taskPracticeHTML.Execute(w, struct {
		Items       []struct{ ID, Name, Price string }
		Query, Next string
		Page        int
		Empty       bool
	}{items[start:end], query, next, page, len(items) == 0})
}

var taskPracticeHTML = template.Must(template.New("task-practice").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Collection practice · Aperture</title>
<style>` + theme.CSS() + `
body{font:16px/1.6 system-ui,sans-serif;margin:48px auto;padding:0 24px;max-width:720px;color:var(--ink);background:var(--canvas)}header,small{color:var(--muted)}article{border-top:1px solid var(--line);padding:18px 0}h2{font-size:19px;margin:0}input,button{font:inherit;padding:8px}a{color:var(--accent)}.price{font-variant-numeric:tabular-nums;white-space:pre-wrap}</style></head>
<body><header><a href="/lab">Aperture practice</a> · Synthetic local data</header><main><h1>A repeatable collection</h1><p>Five sample products across three pages. IDs and prices are text values, including leading and trailing zeroes.</p>
<form action="/lab/tasks" method="get"><label>Search products <input name="q" value="{{.Query}}"></label><button type="submit">Search</button></form>
<p>Page {{.Page}}</p><div id="records">{{range .Items}}<article data-id="{{.ID}}"><h2>{{.Name}}</h2><span class="price">{{.Price}}</span></article>{{end}}</div>{{if .Empty}}<p id="empty">No matching products.</p>{{end}}
{{if .Next}}<a rel="next" href="{{.Next}}">Next page</a>{{end}}</main></body></html>`))
