package docs

import (
	"html/template"
	"net/http"
)

// Handler serves the embedded pages: the index on its mount path, and one page
// at `?p=<slug>`. The query-string form keeps the handler indifferent to where
// it is mounted.
func Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if slug := r.URL.Query().Get("p"); slug != "" {
			p, ok := Find(slug)
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_ = tmpl.ExecuteTemplate(w, "missing", slug)
				return
			}
			_ = tmpl.ExecuteTemplate(w, "page", map[string]any{
				"Title": p.Title,
				"Body":  p.HTML(),
			})
			return
		}
		_ = tmpl.ExecuteTemplate(w, "index", Pages())
	})
}

var tmpl = template.Must(template.New("docs").Parse(pageHTML))

// Palette tokens are inline because the dashboard's CSS is served by a different
// process on a different port. Navigation stays inside the doc set for the same
// reason: a link to `/` would land on the API root and 404.
const pageHTML = `
{{define "head"}}<!doctype html>
<html lang="en"><head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.}} -- bitwing docs</title>
<meta name="color-scheme" content="dark light">
<link rel="icon" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%236366f1'/%3E%3Cpath fill='%23e8ecf8' d='M9 8h7.5a5.5 5.5 0 0 1 3.4 9.8A5.8 5.8 0 0 1 17.2 24H9Zm4 3.2v4h3.2a2 2 0 0 0 0-4Zm0 6.9v3.7h3.9a1.85 1.85 0 0 0 0-3.7Z'/%3E%3C/svg%3E">
<style>
:root{
--bg:#070a14;--panel:#101527;--border:#283150;
--text:#e8ecf8;--muted:#8b96b8;--faint:#5b6587;
--accent:#818cf8;--glow:rgba(99,102,241,.35);
--radius:16px;--radius-sm:11px;
--shadow:0 1px 0 rgba(255,255,255,.03),0 10px 30px -12px rgba(0,0,0,.6);
--font:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif;
--mono:ui-monospace,SFMono-Regular,"SF Mono",Menlo,Consolas,monospace;
}
@media (prefers-color-scheme:light){:root{
--bg:#f5f6fb;--panel:#fff;--border:rgba(20,25,50,.14);
--text:#151a2c;--muted:#5a6280;--faint:#8890ab;
--accent:#4f46e5;--glow:rgba(99,102,241,.18);
--shadow:0 1px 0 rgba(255,255,255,.6),0 12px 28px -16px rgba(30,35,70,.35);
}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--text);font:16px/1.65 var(--font);
background-image:radial-gradient(60vw 40vh at 0% 0%,var(--glow),transparent 60%);
background-attachment:fixed}
header,main{max-width:820px;margin:0 auto;padding:0 20px}
header{display:flex;align-items:center;gap:10px;height:64px}
.brand{display:flex;align-items:center;gap:8px;font-weight:800;font-size:20px;
letter-spacing:.2px;color:var(--text);text-decoration:none}
.brand b{color:var(--accent)}
.brand svg{width:22px;height:22px;filter:drop-shadow(0 3px 8px var(--glow))}
.tagline{margin-left:auto;font-size:12px;color:var(--faint)}
main{padding-bottom:80px}
h1{font-size:28px;line-height:1.25;margin:24px 0 8px}
h2{font-size:20px;margin:32px 0 8px}
h3{font-size:16px;margin:24px 0 6px;color:var(--muted)}
h4{font-size:15px;margin:20px 0 6px;color:var(--muted)}
p,li,td,th{color:var(--text)}
code{font:13px/1.5 var(--mono);background:var(--panel);
border:1px solid var(--border);border-radius:6px;padding:1px 5px}
pre{background:var(--panel);border:1px solid var(--border);
border-radius:var(--radius-sm);padding:14px 16px;overflow-x:auto}
pre code{background:none;border:0;padding:0;font-size:13px}
a{color:var(--accent)}
table{display:block;overflow-x:auto;max-width:100%;border-collapse:collapse;
margin:16px 0;font-size:14px}
th,td{border:1px solid var(--border);padding:7px 10px;text-align:left;
vertical-align:top}
th{background:var(--panel);font-weight:700}
.card{display:block;background:var(--panel);border:1px solid var(--border);
border-radius:var(--radius);box-shadow:var(--shadow);padding:16px 18px;
margin:12px 0;text-decoration:none}
.card:hover{border-color:var(--accent)}
.card .t{font-weight:700;color:var(--text)}
.card .b{color:var(--muted);font-size:14px;margin-top:4px}
.back{display:inline-block;margin:20px 14px 0 0;color:var(--muted);
text-decoration:none;font-size:14px}
</style></head><body>
<header><a class="brand" href="?">
<svg viewBox="0 0 32 32" aria-hidden="true">
<rect width="32" height="32" rx="8" fill="currentColor" opacity=".18"/>
<path fill="currentColor" d="M9 8h7.5a5.5 5.5 0 0 1 3.4 9.8A5.8 5.8 0 0 1 17.2 24H9Zm4 3.2v4h3.2a2 2 0 0 0 0-4Zm0 6.9v3.7h3.9a1.85 1.85 0 0 0 0-3.7Z"/>
</svg>bit<b>wing</b></a>
<span class="tagline">the work tracker · docs</span></header>
<main>{{end}}
{{define "foot"}}</main></body></html>{{end}}

{{define "index"}}{{template "head" "docs"}}
<h1>bitwing docs</h1>
{{range .}}<a class="card" href="?p={{.Slug}}">
<div class="t">{{.Title}}</div><div class="b">{{.Blurb}}</div></a>{{end}}
{{template "foot"}}{{end}}

{{define "page"}}{{template "head" .Title}}
{{.Body}}
<a class="back" href="?">← all docs</a>
{{template "foot"}}{{end}}

{{define "missing"}}{{template "head" "not found"}}
<h1>No such page</h1>
<p>bitwing has no doc page called <code>{{.}}</code>.</p>
<a class="back" href="?">← all docs</a>
{{template "foot"}}{{end}}
`
