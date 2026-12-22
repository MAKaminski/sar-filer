# SAR Filer API guide

You can do everything in SAR Filer without the web app: load cases, prepare a SAR, file it with
FinCEN and read the receipt. The API is plain JSON over HTTPS, described by an
[OpenAPI 3.1 spec](openapi.json).

| | |
|---|---|
| Interactive reference | <https://sar-filer-demo.vercel.app/docs/api> (try calls in the browser) |
| OpenAPI spec | [`docs/openapi.json`](openapi.json), or `GET /openapi.json` on any running copy |
| Public demo base URL | `https://sar-filer-demo.vercel.app` (invented data, FinCEN simulator, resets daily) |
| Your own copy | `http://localhost:8080` after `docker compose up` |
| Runnable example | [`docs/api-quickstart.sh`](api-quickstart.sh): load a case, file the SAR, get the BSA ID |

The web app, the `sar` CLI, the ⌘K command palette and the MCP tools for agents are all generated
from one command list (`internal/registry`). Every API operation has a CLI twin with the same name:
`POST /v1/cases/{id}/sar` is `sar case start <id>`. The spec marks each one with `x-cli`.

## Generate a client

The spec works with standard OpenAPI tools. For example:

```bash
npx @openapitools/openapi-generator-cli generate -i https://sar-filer-demo.vercel.app/openapi.json -g python -o sar-client
```

Use `-g typescript-fetch`, `-g go`, `-g java` and so on for other languages.

## Sign in

| Who | How | Can do |
|---|---|---|
| A person | `POST /v1/session` with `{"email": ...}` sets the `sar_session` cookie. In production the bank's single sign-on supplies the email. | Whatever their role at the bank allows |
| Another system (alert or case-management system) | `Authorization: Bearer sarc_...`: a connector token an admin issues with `POST /v1/connectors`. It is shown once and stored only as a hash. | Load cases into its own bank, and read the intake fields. Nothing else. |
| A discovery agent | `Authorization: Bearer <SAR_AGENT_TOKEN>` plus `X-Agent: <name>` | Suggest field values with evidence. Agents never confirm or file. |
| Development and the public demo only | `X-User: a.rivera` (analyst), `m.chen` (BSA officer) or `j.ortiz` (admin) | Acts as that user |

A user at more than one bank picks the bank with the `X-Bank: <bank id>` header. A connector
token always acts for the bank that issued it.

## Roles

| Role | Typical calls |
|---|---|
| Analyst | Load and update cases, start SARs, fill and confirm fields, submit, propose closing with no SAR |
| BSA officer | Approve and file (never their own report), approve or reject no-SAR decisions, return a draft |
| Admin | Connect the bank to FinCEN, run the test batch, issue connector tokens |

Each operation in the spec lists its roles under `x-roles`.

## Conventions

- **Errors** are `{"error": "plain-language reason"}` with 400 (bad input), 401 (not signed in),
  403 (role not allowed), 404, or 409 (wrong state, such as filing a draft that is not approved).
- **Filing is idempotent.** `POST /v1/drafts/{id}/file` needs an `Idempotency-Key` header. A retry with
  the same key never sends a second report.
- **Case import is an upsert by your case ID**, at most 500 cases per call, all-or-nothing per call.
  Re-sending a case updates it only while it is still open. Decided cases are skipped, not changed.
  Use `"dry_run": true` to check a file first.
- **Imported values are never trusted on their own.** They land on the draft unconfirmed, with their
  source as evidence, and a person must confirm each one before the draft is ready.
- **Everything is audited.** Every write adds an event to an append-only, hash-chained audit trail.
  `GET /v1/audit/verify` checks the chain.
- **Dates** are `YYYY-MM-DD`. Times are RFC 3339.

## The main flow

```text
POST /v1/cases                      load cases (file rows or system push)
GET  /v1/cases?group=backlog        the tracker: backlog, processing, done, attention
PATCH /v1/cases/{id}                assign, prioritise, confirm the detection date (starts the 30-day clock)
POST /v1/cases/{id}/sar             start a SAR, prefilled from the case
     or POST /v1/cases/{id}/no-sar  propose closing with no SAR (an officer decides)
GET  /v1/drafts/{id}/readiness      what is missing or unconfirmed
PATCH /v1/drafts/{id}/fields        set values, write the narrative, confirm fields
POST /v1/drafts/{id}/submit         analyst submits for approval
POST /v1/drafts/{id}/file           BSA officer approves and files (Idempotency-Key)
GET  /v1/filings/{id}               status, FinCEN BSA ID, the exact XML sent
GET  /v1/filings/{id}/audit?format=zip   audit pack for an examiner
```

Run it end to end against the public demo:

```bash
curl -fsSLO https://raw.githubusercontent.com/MAKaminski/sar-filer/main/sar-filer/docs/api-quickstart.sh
bash api-quickstart.sh
```

It finishes with the filing accepted by the simulator and a BSA ID, in about two seconds.

## Push cases from another system

An admin issues a token once:

```bash
curl -X POST "$API/v1/connectors" -H "Content-Type: application/json" -d '{"name":"tm-alerts"}'
# → {"token": "sarc_...", "note": "Shown once. ..."}
```

The alert system then sends new or changed alerts:

```bash
curl -X POST "$API/v1/cases" \
  -H "Authorization: Bearer $SARC_TOKEN" -H "Content-Type: application/json" \
  -d '{"source":"tm-alerts","cases":[{"values":{"case_id":"AL-20511","subject_name":"Dana Whitfield",
       "amount":"38400","scenario":"Structuring - cash below CTR","alert_date":"2026-12-03"}}]}'
```

`GET /v1/intake` lists the 27 fields a case can carry (`case_id`, `subject_name`, `tin`, `dob`,
`street`, `amount`, `date_from`, `scenario`, ...). Given `?headers=Alert ID,Customer Name`, it suggests
which field each of your columns maps to.

## The same thing from the CLI

```bash
export SAR_API=https://sar-filer-demo.vercel.app SAR_AS=a.rivera
sar case add alerts.csv --source tm-alerts --dry-run
sar case list --group backlog --json
sar case start <id>
sar draft check <draft id>
```

`--json` prints exactly what the API returns. Exit codes: 0 ok, 1 your input, 2 the server.

## Agents (MCP)

The MCP server is at `/mcp` on every copy. The public demo's needs no sign-in:

```bash
claude mcp add --transport http sar-filer https://sar-filer-demo.vercel.app/mcp
```

Its nine tools load cases, start drafts and suggest values with evidence. Agents can never confirm a
field or file a report. See the [MCP guide](MCP.md) for every tool, other clients and tokens.
