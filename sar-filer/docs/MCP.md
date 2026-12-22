# MCP server

SAR Filer has an [MCP](https://modelcontextprotocol.io) server, so Claude and other AI agents can load
cases, start SAR drafts and suggest values with evidence. Every tool calls the same API the web app
uses, with the same roles, checks and audit trail.

**Public demo server, no sign-in:** `https://sar-filer-demo.vercel.app/mcp`

The demo is shared. All data is invented, every visitor sees what you add, and it resets daily at
08:00 UTC. Never send it real customer or SAR information. ([Privacy](https://sar-filer-demo.vercel.app/privacy))

## Connect

| Client | How |
|---|---|
| Claude on the web, desktop or phone | Settings → Connectors → Add custom connector, and paste the URL |
| Claude Code | `claude mcp add --transport http sar-filer https://sar-filer-demo.vercel.app/mcp` |
| Cursor and others that take JSON | `{ "mcpServers": { "sar-filer": { "url": "https://sar-filer-demo.vercel.app/mcp" } } }` |
| MCP Inspector | `npx @modelcontextprotocol/inspector`, transport Streamable HTTP, the same URL |

Then try: "Add three invented structuring alerts to the backlog, start a SAR for the largest one, and
tell me what is still missing."

## Tools

| Tool | Kind | Does | Same as |
|---|---|---|---|
| `sar_case_list` | read | List cases on the bank's SAR tracker with stage, subject, amount and FinCEN deadline. Filter by group (backlog, processing, done, attention) or search by case ID or subject. Returns the case's id, which the other tools take. | `sar case list` |
| `sar_case_get` | read | Get one case: its imported values, the source record, and the SAR drafts and filings on it with their IDs and status. | `sar case get` |
| `sar_field_list` | read | List the field keys sar_case_add accepts and the field paths and category codes sar_draft_fill accepts. | `sar intake fields` |
| `sar_draft_get` | read | Get a SAR draft: every field with its value, source and whether a person has confirmed it. | `sar draft get` |
| `sar_draft_check` | read | Run the completeness rules on a SAR draft. Returns what is missing and what still needs a person to confirm. | `sar draft check` |
| `sar_audit_verify` | read | Recompute the hash chain over the bank's audit trail and report whether any event was changed. | `sar audit verify` |
| `sar_case_add` | write, can overwrite | Add up to 500 cases to the bank's SAR backlog. An open case with the same case_id is updated; decided cases are left alone. Values that cannot be read come back as warnings, and rows without a case_id are skipped. Set dry_run to validate without writing. | `sar case add` |
| `sar_case_start` | write, adds only | Start a SAR draft from a case, prefilled from the case's imported values. Every prefilled value is unconfirmed. Returns the draft ID. This does not file anything. | `sar case start` |
| `sar_draft_fill` | write, can overwrite | Set fields on a SAR draft, replacing any current value. Each value needs evidence saying where it came from, and stays unconfirmed until a person confirms it in the web app. Unknown field paths are rejected. | `sar draft fill` |

`sar docs mcp` prints this table from `internal/registry/mcp.go`; a test fails if they differ.

## What an agent cannot do

No tool confirms a value, submits a draft or files a report, and the API refuses those calls from an
agent. A person confirms each value, and a BSA officer who did not prepare the report files it. Agent
actions are in the audit trail as `agent:<name>`.

## Your own copy

`sar serve` has the MCP server at `/mcp`. Outside the demo it always needs a bearer token:

| Token | Can do |
|---|---|
| Agent token (`SAR_AGENT_TOKEN` on the server) | Every tool above, at every bank on this server. Send `X-Bank: <bank id>` to pick one |
| Connector token (`sar connector add --name <system>`) | `sar_case_add` and `sar_field_list` only, at the bank that issued it |

```bash
claude mcp add --transport http sar-filer https://your-host/mcp --header "Authorization: Bearer $SAR_AGENT_TOKEN"
```

Add an `X-Agent: <name>` header to choose the name in the audit trail (default `mcp`). On
claude.ai, add your URL as a custom connector and enter the header `Authorization: Bearer <token>`; your
server must be reachable from the internet over HTTPS. There is no OAuth sign-in yet.

The agent token can read cases and drafts, so give it only to agents allowed to see SAR information.

Over stdio, on the same machine: `SAR_API=http://localhost:8080 SAR_TOKEN=... sar mcp`.
