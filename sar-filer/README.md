# sar-filer

One-click **File with FinCEN** for suspicious activity reports: a staging box
that discovery agents fill, people confirm, a BSA officer approves, and the app
files as a FinCEN SAR XML batch with a hash-chained audit trail.

Design: `ARCHITECTURE.md`. Walkthrough video: `docs/demo/`.
All data in this repository is invented.

## Launch

```bash
docker compose up --build
```

Then open <http://localhost:8080>. The compose file starts Postgres, applies the
migration, seeds two example banks and four cases, and runs the app in dev
mode. Sign in with a work email whose local part is in a bank's directory:

| Email | Role |
|---|---|
| `a.rivera@examplecb.com` | analyst |
| `m.chen@examplecb.com` | BSA officer (approver) |
| `j.ortiz@examplecb.com` | admin |

Without Docker:

```bash
export DATABASE_URL='postgres://sar:sar@127.0.0.1:5432/sar?sslmode=disable'
go run ./cmd/sar migrate
go run ./cmd/sar seed
go run ./cmd/sar serve --dev
```

## Getting cases in

Open **Cases** (the first screen after sign-in). The left rail is the workflow:
Backlog (New, Investigating), Processing (Drafting, No-SAR review, Approval,
Filing), Done (Filed, Closed with no SAR) and Needs attention (Overdue,
Rejected by FinCEN, Continuing review due). Press **I** to import.

Try it with the invented export in `fixtures/intake/alerts_2026-12.csv`: every
column is matched automatically, one row warns that its scenario has no FinCEN
mapping, and 12 cases land in Backlog with due dates counted from the alert date
(marked `~` until someone confirms the detection date).

Connect a system instead of uploading files:

```bash
SAR_AS=j.ortiz sar connector add --name tm-alerts --json   # token shown once
curl -X POST http://localhost:8080/v1/cases \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"source":"tm-alerts","cases":[{"values":{"case_id":"AL-20511","subject_name":"Jane Doe","amount":"12500","scenario":"Structuring - cash below CTR","alert_date":"2026-12-18"}}]}'
```

The token is tied to one bank (the `X-Bank` header is ignored) and can only add
cases. `sar intake fields` lists the field keys.

## The same thing from the CLI

```bash
export SAR_API=http://localhost:8080 SAR_AS=a.rivera
sar case add fixtures/intake/alerts_2026-12.csv --source tm-alerts --save-mapping --dry-run
sar case list --group backlog
sar case update <id> --assignee a.rivera --detected 2026-12-03
sar case start <id>                      # draft prefilled from the case, unconfirmed
sar case close <id> --reason "..."       # no SAR; an officer approves with: sar case decide <id> --approve --yes
sar draft list
sar draft create --case C-1043 --json
sar draft check <id>                     # exit 1 while fields are missing
sar draft submit <id>                    # rules → XML → FinCEN schema → frozen
SAR_AS=m.chen sar draft file <id> --yes  # officer; idempotent
sar filing audit <id> > pack.json
sar bank add --wizard                    # the five setup steps
sar --help                               # generated from the registry
```

Every command takes `--json`; data goes to stdout, logs to stderr; exit 0 ok,
1 user error, 2 upstream error.

## Agents

`sar mcp` is a stdio MCP server with three tools: `sar_case_add` (needs a
connector token in `SAR_TOKEN`), `sar_draft_fill` and `sar_draft_check`. Agents authenticate with `SAR_AGENT_TOKEN` and must attach
evidence to every value; their values stay amber (unconfirmed) until a person
confirms them. No model is ever called in the filing path.

## Layout

```
cmd/sar            one binary: serve · migrate · seed · mcp · docs · CLI
internal/registry  the one command list every surface is generated from
internal/api       HTTP routes, service rules, auth, webhook
internal/rules     readiness rules (Tier 0)
internal/sarxml    FinCEN SAR XML build + XSD validation (moov-io/fincen)
internal/transport sftp · manual_upload · sandbox_local; ack parsing
internal/ack       15-minute receipt poller
internal/store     Postgres access, append-only hash-chained events
internal/db        migrations
internal/web       the front-end (plain HTML/CSS/JS, embedded)
internal/mcpserver sar_draft_fill / sar_draft_check
internal/secrets   secret:// references → env or files
fixtures/          invented case data for `sar draft load`
```

## Host it on Vercel

The public demo runs this way: the same binary as a Vercel Go function, Postgres on Neon.
`SAR_DEMO=1` is the demo profile: reports only reach the built-in FinCEN simulator (kept in the
function's temp folder and acknowledged in the same request), outbound webhooks are off, the demo
users sign in with one click, and a daily cron wipes and reseeds the database.

1. Create a Postgres database (for example on [Neon](https://neon.tech)) and copy its direct
   connection string.
2. Import this repository in Vercel and set **Root Directory** to `sar-filer`. `vercel.json` sets the
   Go build and the 08:00 UTC reset cron.
3. Add environment variables: `DATABASE_URL`, `SAR_DEMO=1`, `SAR_SESSION_KEY` (any random 32+
   characters) and `CRON_SECRET` (random; Vercel sends it to the reset cron).
4. Deploy. The first request migrates the database and loads the example banks.

Only run `SAR_DEMO=1` with invented data. A bank's own deployment leaves it unset and adds SSO,
its secret store and FinCEN credentials (see Status in the top-level README).

## API

Everything the web app does is in the API: [`docs/API.md`](docs/API.md) is the guide,
[`docs/openapi.json`](docs/openapi.json) the OpenAPI 3.1 spec (also served at `/openapi.json`, with an
interactive reference at `/docs/api`). `sar docs openapi` regenerates it from the command registry.

## Tests

```bash
go test ./internal/sarxml ./internal/transport                 # no database
TEST_DATABASE_URL='postgres://sar:sar@127.0.0.1:5432/sar_test?sslmode=disable' go test ./internal/api
```

The API tests drop and recreate the public schema of `TEST_DATABASE_URL`.

## Environment

| Variable | Meaning |
|---|---|
| `DATABASE_URL` | Postgres connection string |
| `SAR_DEV=1` | dev mode: email sign-in, `X-User` header, local FinCEN simulator allowed |
| `SAR_SESSION_KEY` | HMAC key for the session cookie (random per start if unset) |
| `SAR_AGENT_TOKEN` | bearer token for agents and the MCP server |
| `SAR_SECRET_<BANK>_<NAME>` or `SAR_SECRETS_DIR` | where `secret://bank/name` references resolve (SSH keys, webhook secrets) |
| `SAR_EVIDENCE_DIR` | where uploaded case files are kept |
| `SAR_DEMO=1` | public demo profile: simulator only, no webhooks, one-click demo sign-in, daily reset (needs `SAR_SESSION_KEY`) |
| `CRON_SECRET` | demo only: authorizes `GET /api/cron/reset` |
| `PORT` | listen port when set (Vercel) |

Never commit `.env`, key material or real SAR data.
