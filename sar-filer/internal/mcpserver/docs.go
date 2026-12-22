package mcpserver

import (
	"fmt"
	"html"
	"net/http"
	"strings"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/registry"
)

func kind(t registry.Tool) string {
	switch {
	case t.ReadOnly:
		return "read"
	case t.Destructive:
		return "write, can overwrite"
	}
	return "write, adds only"
}

// ToolTable is the Markdown table in docs/MCP.md.
func ToolTable() string {
	var b strings.Builder
	b.WriteString("| Tool | Kind | Does | Same as |\n|---|---|---|---|\n")
	for _, t := range registry.Tools {
		fmt.Fprintf(&b, "| `%s` | %s | %s | `sar %s` |\n", t.Name, kind(t), t.Description, t.Command)
	}
	return b.String()
}

// DocsPage is the human page for the MCP server, at /docs/mcp.
func DocsPage(demo bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme := "https"
		if r.TLS == nil && (strings.HasPrefix(r.Host, "localhost") || strings.HasPrefix(r.Host, "127.0.0.1")) {
			scheme = "http"
		}
		u := html.EscapeString(scheme + "://" + r.Host + "/mcp")
		hdr, jsonHdr := "", ""
		note := `<p class="note"><b>Public demo.</b> No sign-in. All data is invented, every visitor shares it, and it resets daily at 08:00 UTC. Never enter real customer or SAR information. Case text may come from other visitors. <a href="/privacy">Privacy</a></p>`
		if !demo {
			note = `<p class="note">This server needs a bearer token: the agent token (<code>SAR_AGENT_TOKEN</code>), or a connector token an admin issues, which can only load cases.</p>`
			hdr = " \\\n  --header \"Authorization: Bearer $SAR_AGENT_TOKEN\""
			jsonHdr = `, "headers": { "Authorization": "Bearer YOUR_TOKEN" }`
		}
		var rows strings.Builder
		for _, t := range registry.Tools {
			fmt.Fprintf(&rows, `<tr><td><b>%s</b><br><code>%s</code></td><td>%s</td><td>%s</td></tr>`, html.EscapeString(t.Title), t.Name, kind(t), html.EscapeString(t.Description))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="/favicon.svg" type="image/svg+xml"><title>SAR Filer MCP server</title><style>%s</style></head><body><main>
<nav><a href="/">SAR Filer</a> · <a href="/docs/api">API reference</a> · <a href="https://github.com/MAKaminski/sar-filer">GitHub</a></nav>
<h1>Connect an AI agent to SAR Filer</h1>
<p>SAR Filer has an MCP server, so Claude and other agents can load cases, start SAR drafts and suggest values with evidence.</p>
<pre>%s</pre>%s
<h2>Connect</h2>
<h3>Claude on the web, desktop or phone</h3><p>Settings → Connectors → Add custom connector, then paste the URL above.</p>
<h3>Claude Code</h3><pre>claude mcp add --transport http sar-filer %s%s</pre>
<h3>Cursor and other clients that take JSON</h3><pre>{ "mcpServers": { "sar-filer": { "url": "%s"%s } } }</pre>
<h3>Local, over stdio</h3><pre>SAR_API=http://localhost:8080 SAR_TOKEN=... sar mcp</pre>
<h2>Try asking</h2><ul>
<li>“Add three invented structuring alerts to the backlog, then show me the backlog.”</li>
<li>“Start a SAR for the largest one and tell me what is still missing.”</li>
<li>“Draft the narrative from the case values and add it with evidence.”</li>
<li>“Has anyone tampered with the audit trail?”</li></ul>
<h2>Tools</h2><div class="scroll"><table><thead><tr><th>Tool</th><th>Kind</th><th>What it does</th></tr></thead><tbody>%s</tbody></table></div>
<h2>What an agent cannot do</h2><p>No tool confirms a value, submits a draft or files a report. A person confirms each value, and a BSA officer who did not prepare the report files it. Every agent action is in the audit trail under the agent's name.</p>
</main></body></html>`, PageCSS, u, note, u, hdr, u, jsonHdr, rows.String())
	})
}

// PageCSS styles the plain pages (/docs/mcp and /privacy).
const PageCSS = `:root{color-scheme:light dark;--ink:#1b1f24;--mute:#5b6470;--line:#dfe3e8;--bg:#fff;--soft:#f4f6f8;--teal:#0d7680}
@media(prefers-color-scheme:dark){:root{--ink:#e8ebee;--mute:#a3acb6;--line:#323a43;--bg:#14181c;--soft:#1e242a;--teal:#4fc0ca}}
body{margin:0;background:var(--bg);color:var(--ink);font:16px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif}
main{max-width:860px;margin:0 auto;padding:32px 20px 64px}nav{color:var(--mute);margin-bottom:28px}a{color:var(--teal)}
h1{font-size:32px;line-height:1.2;margin:0 0 12px}h2{font-size:22px;margin:36px 0 8px}h3{font-size:16px;margin:20px 0 4px}p{margin:8px 0}
code,pre{font:14px/1.5 ui-monospace,Menlo,Consolas,monospace}pre{background:var(--soft);border:1px solid var(--line);border-radius:8px;padding:12px 14px;overflow-x:auto}
.note{background:var(--soft);border:1px solid var(--line);border-radius:8px;padding:10px 14px}.scroll{overflow-x:auto}
table{border-collapse:collapse;width:100%}th,td{text-align:left;vertical-align:top;padding:10px 12px 10px 0;border-bottom:1px solid var(--line)}th{color:var(--mute);font-weight:600}td:nth-child(2){min-width:90px}`
