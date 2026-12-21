# sar-filer

One-click **File with FinCEN** for suspicious activity reports: a staging box
that discovery agents fill, people confirm, a BSA officer approves, and the app
files as a FinCEN SAR XML batch with a hash-chained audit trail.

Spec: `docs/sar-file-blueprint.html`. Design: `ARCHITECTURE.md`.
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

## The same thing from the CLI

```bash
export SAR_API=http://localhost:8080 SAR_AS=a.rivera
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

`sar mcp` is a stdio MCP server with two tools, `sar_draft_fill` and
`sar_draft_check`. Agents authenticate with `SAR_AGENT_TOKEN` and must attach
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

Never commit `.env`, key material or real SAR data.
