# sar-filer — architecture

One-click "File with FinCEN" for suspicious activity reports (SARs). Built from a
product blueprint (not included in this repository) on 2026-12-20. Every name here is the
name in the code: tables, routes, screens, registry commands.

All bank, case, person and amount data in this repository is invented.

## 1. Back-end ERD

Six tables and one view. `0001_init.sql` is the blueprint's three; `0002_case.sql`
(2026-12-21) adds the backlog: cases, how they get in, and the tracker view.

```mermaid
erDiagram
    bank ||--o{ filing : "bank_id"
    bank ||--o{ filing_event : "bank_id"
    filing ||--o{ filing_event : "filing_id (null for bank setup events)"
    bank ||--o{ sar_case : "bank_id"
    sar_case ||--o{ filing : "case_ref (initial, continuing, correction)"
    bank ||--o{ intake_mapping : "bank_id"
    bank ||--o{ connector : "bank_id"

    bank {
        uuid id PK
        text legal_name
        text tin
        text regulator
        text rssd_id
        text environment "sandbox | production"
        text setup_status "draft | test_passed | live"
        jsonb config "what the wizard wrote"
        timestamptz created_at
    }
    filing {
        uuid id PK
        uuid bank_id FK
        text case_id
        text type "initial | correct | continuing"
        char14 prior_bsa_id
        text status "draft | ready | approved | transmitted | accepted | rejected"
        jsonb fields "staged values + provenance"
        bytea xml
        char64 xml_sha256
        text file_name "SARXST.<ts>.<user>.xml"
        char14 bsa_id
        timestamptz due_at
        uuid case_ref FK
        timestamptz created_at
    }
    sar_case {
        uuid id PK
        uuid bank_id FK
        text case_id "unique per bank"
        text source "manual | import:x | connector:x"
        text status "open | no_sar_review | no_sar | sar"
        text assignee
        text priority "high | normal | low"
        date alert_at
        date detected_at "starts the clock"
        bool detection_confirmed
        bool suspect_known "30 or 60 days"
        timestamptz due_at
        timestamptz review_due_at "accepted + 90 days"
        text subject
        numeric amount
        text category
        jsonb data "values, raw row, file, row"
        text decision_reason "required for no-SAR"
        text proposed_by
        text decided_by
    }
    intake_mapping {
        uuid bank_id PK
        text source PK
        jsonb mapping "column -> intake field"
        text updated_by
    }
    connector {
        uuid id PK
        uuid bank_id FK
        text name
        char64 token_sha256 "token shown once"
        text token_hint
        timestamptz last_used_at
        timestamptz revoked_at
    }
    filing_event {
        bigserial id PK
        uuid bank_id FK
        uuid filing_id FK
        timestamptz at "UTC"
        text actor "user:x | agent:y | system"
        text action "draft.created ... ack.received"
        jsonb detail
        char64 prev_hash
        char64 hash "sha256(prev_hash || row)"
    }
```

Rules the schema enforces:

- `filing_event` is append-only: trigger `filing_event_no_update_delete` raises on
  UPDATE or DELETE, and the `sar_app` role holds SELECT and INSERT only.
- Each bank has its own hash chain; genesis `prev_hash` is 64 zeros;
  `hash = sha256(prev_hash || canonical JSON of the row)`. `GET /v1/audit/verify`
  recomputes it.
- `filing_file_name_uidx` keeps `(bank_id, file_name)` unique, so two drafts
  frozen in the same second never share a FinCEN file name.
- `case_tracker` (view) derives each case's **stage** in one `CASE`: new,
  investigating, no_sar_review, closed_no_sar (from `sar_case.status`), then
  drafting, approval, filing, filed, rejected (from the newest filing). Counts,
  filters and paging all run on it in SQL. `overdue` and `review_due` are
  columns of the view.
- `sar_case_no_sar_reason` refuses a no-SAR status without a reason of 10+
  characters. Case events go in `filing_event` with `detail.case_ref`, so the
  same hash chain covers them.
- Retention: nothing is deleted by the app. Five years is a policy on the
  database, not a feature of the code.

## 2. Systems architecture

```mermaid
flowchart LR
    subgraph FE["Front-end"]
        UI["Web UI · internal/web/static<br/>17 KB JS gzip · 3 KB CSS gzip"]
        CLI["sar CLI · same binary"]
    end
    subgraph MW["Middleware · sar container [0.25 vCPU / 128Mi · measured RSS 47 MB]"]
        API["chi HTTP API /v1 · registry-driven routes"]
        RULES["rules: readiness (Tier 0)"]
        XML["sarxml: build + FinCEN XSD validate (moov-io/fincen)"]
        TR["transport: sftp | manual_upload | sandbox_local"]
        POLL["ack poller · every 15 min"]
        REG["registry: one list → routes, CLI, ⌘K, MCP, docs"]
        INTAKE["intake: column synonyms + scenario → FinCEN type (Tier 0)"]
    end
    subgraph AI["Middleware · AI (outside this repo)"]
        AG["Discovery agents · bank's own · call sar_draft_fill"]
        MCP["MCP server · /mcp (HTTP) and sar mcp (stdio) · 9 tools"]
    end
    subgraph BE["Back-end"]
        PG[("Postgres 18 [1 vCPU / 512Mi]<br/>bank · sar_case · filing · filing_event<br/>intake_mapping · connector · case_tracker view")]
    end
    subgraph INFRA["Infrastructure"]
        SEC["Secret store · SAR_SECRET_* env or SAR_SECRETS_DIR"]
        SDTM["FinCEN SDTM · SFTP :10122"]
        LOCAL["Local FinCEN simulator · ./local-fincen"]
        HOOK["Bank case system · status webhook"]
        TM["Bank monitoring / case system · pushes cases with a connector token"]
    end
    UI -->|"fetch /v1"| API
    CLI -->|"HTTP /v1"| API
    AG -->|"MCP tool call"| MCP -->|"same /v1 routes"| API
    TM -->|"POST /v1/cases · Bearer sarc_…"| API
    API --> INTAKE
    API --> RULES --> XML
    API --> REG
    API -->|"pgx pool"| PG
    API --> TR
    TR -->|"ssh key by reference"| SEC
    TR -->|"put SARXST.*.xml"| SDTM
    TR -->|"dev/test only"| LOCAL
    POLL -->|"list + get acks"| TR
    POLL --> PG
    API -->|"HMAC-signed POST"| HOOK
```

Products and features, with what each uses:

| Feature | Front-end | Middleware | Tables owned | Models / agents called |
|---|---|---|---|---|
| Case tracker | `/cases` | `case list` (SQL view `case_tracker`) | `sar_case` (read) | None |
| Case intake | `/cases/import` | `case add`, `intake fields`, `connector add/list/revoke`, `intake` synonyms | `sar_case`, `intake_mapping`, `connector` | None: header matching and scenario mapping are lookup tables (Tier 0) |
| Case decisions | `/cases/:id` | `case get/update/start/close/decide/reopen` | `sar_case`, `filing` (creates the draft) | None |
| Staging review (draft) | `/drafts/:id` | `draft get/fill/load/check/submit`, `rules`, `sarxml` | `filing` (status draft→ready), `filing_event` | None in the filing path. Agents write *into* the draft via `sar_draft_fill`; the app never calls a model. |
| Approve and file | `/drafts/:id/approve` | `draft file/return`, `transport` | `filing` (ready→approved→transmitted) | None |
| Receipt | `/filings/:id` | `filing get/audit/ack`, `ack` poller | `filing` (transmitted→accepted/rejected) | None |
| Audit | `/audit` | `audit list/verify` | `filing_event` (read) | None |
| Bank setup wizard | `/settings/banks/new` | `bank add/update/test/poll/live/config` | `bank`, `filing_event` | None |
| ⌘K palette, CLI, MCP tools | all screens | `commands list` (the registry) | — | — |

Pattern table (minimal and repetitive):

| Pattern | Used by | Rule |
|---|---|---|
| Registry entry → route + CLI + palette + MCP + docs row | every action | Add one entry to `internal/registry/registry.go`; `Handler()` panics on an entry without a handler. |
| Append event inside the same transaction as the row change | every write | `store.AppendEvent` locks the bank row, reads the last hash, inserts the next. |
| `UserError{Code}` → HTTP 400/403/409/422 and CLI exit 1 | every rule | One error type; no per-feature error families. |
| View = Filing + readiness + actors (+ events) | queue, draft, approve, receipt, case | `draftView` is the only filing JSON shape. |
| Stage is derived, never stored | tracker, case screen, CLI | One SQL `CASE` in `case_tracker`; nothing writes a stage. |
| Imported values land unconfirmed with evidence | case → draft | Same rule as agent writes: source `import:<system>`, evidence `case:<id>#<source> row n`, amber until a person confirms. |
| Transport interface `Send`, `ListAcks` | sftp, manual_upload, sandbox_local | New channel = one more implementation, no change elsewhere. |

### Public demo deployment (2026-12-22)

`https://sar-filer-demo.vercel.app` is the same binary, built from `cmd/server` by Vercel's Go preset
(`vercel.json`), running as a Vercel function in iad1 against a Neon Postgres 18 database in
us-east-1. `SAR_DEMO=1` (`internal/app/demo.go`) changes four things and nothing else:

| Change | Why |
|---|---|
| `transport.Options.DemoRoot`: every bank uses the local FinCEN simulator, forced under one temp folder | A public server must never connect out (SFTP) or write to a path a visitor chose |
| The file and test-batch handlers fetch the simulator's acknowledgment in the same request | Function instances do not share a disk, so the receipt must be read where the file was written |
| Webhooks off; one-click demo sign-in; a banner on every screen | No outbound calls; visitors are told the data is invented and resets |
| Vercel Cron calls `GET /api/cron/reset` at 08:00 UTC with `CRON_SECRET` | Drops the schema, migrates and reseeds, so nothing a visitor typed survives a day |

Evidence uploads land in the function's temp folder and may vanish between requests on the demo.
A bank's deployment is the Docker image with `SAR_DEMO` unset.

## 3. Sequence diagrams

Main flow, with the p95 budget per hop on the user-facing path. Measured
values on 2026-12-20 (local, seeded database) are in §4.

```mermaid
sequenceDiagram
    autonumber
    actor Analyst
    actor Officer
    participant Agents as Discovery agents (bank's, any tier)
    participant API as sar API (rules = Tier 0)
    participant PG as Postgres (filing, filing_event)
    participant FinCEN as FinCEN SDTM / simulator

    Analyst->>API: POST /v1/drafts {case_id} (p95 300 ms)
    API->>PG: insert filing status=draft · event draft.created
    Agents->>API: PATCH /v1/drafts/{id}/fields [path, value, evidence] (p95 300 ms)
    API->>PG: update fields (unconfirmed) · event field.set actor=agent
    Analyst->>API: PATCH /v1/drafts/{id}/fields confirm (p95 300 ms)
    API->>PG: event field.confirmed
    Analyst->>API: POST /v1/drafts/{id}/submit (p95 800 ms)
    API->>API: readiness rules → build XML → FinCEN XSD check
    API->>PG: status=ready · xml, sha256, file_name · event draft.ready
    Officer->>API: POST /v1/drafts/{id}/file + idempotency key (p95 800 ms + transport)
    API->>PG: four-eyes check · status=approved · event filing.approved
    API->>FinCEN: put SARXST.<ts>.<user>.xml (SFTP, 30 s timeout)
    API->>PG: status=transmitted · event file.transmitted
    loop every 15 min (background, no TTFT target)
        API->>FinCEN: list + get ack files
        API->>PG: status=accepted · bsa_id · event ack.received (or ack.rejected)
        API-->>Analyst: webhook {filing_id, status, bsa_id} (HMAC, 10 s, 3 retries)
    end
```

Case intake and the tracker (2026-12-21):

```mermaid
sequenceDiagram
    autonumber
    actor Analyst
    actor Officer
    participant TM as Bank monitoring system
    participant UI as Web UI /cases/import
    participant API as sar API (intake = Tier 0)
    participant PG as Postgres (sar_case, case_tracker)

    Analyst->>UI: drop alerts.csv (parsed in the browser)
    UI->>API: GET /v1/intake?source&headers (p95 50 ms)
    API-->>UI: suggested mapping (saved mapping, then synonyms)
    UI->>API: POST /v1/cases dry_run, ≤ 500 rows per call (p95 300 ms)
    API-->>UI: created / updated / skipped / warnings per row
    UI->>API: POST /v1/cases, ≤ 500 rows per call (p95 800 ms)
    API->>PG: upsert open cases · events case.created / case.updated / case.import
    TM->>API: POST /v1/cases Bearer sarc_… (bank from the token) (p95 800 ms)
    API->>PG: same upsert, assignee ignored
    Analyst->>API: GET /v1/cases?group=backlog (p95 300 ms)
    API->>PG: case_tracker: page + stage counts
    Analyst->>API: PATCH /v1/cases/{id} assign, confirm detection date
    alt reportable
        Analyst->>API: POST /v1/cases/{id}/sar (p95 300 ms)
        API->>PG: draft prefilled from the case, every value unconfirmed
        Note over API,PG: continues as the main flow above
    else not reportable
        Analyst->>API: POST /v1/cases/{id}/no-sar {reason}
        Officer->>API: POST /v1/cases/{id}/no-sar/decision {approve} (four-eyes)
        API->>PG: status=no_sar · event case.closed_no_sar
    end
```

Bank setup wizard:

```mermaid
sequenceDiagram
    autonumber
    actor Admin
    participant API as sar API
    participant PG as Postgres
    participant FinCEN as FinCEN test system (TBSATEST)

    Admin->>API: POST /v1/banks (step 1 bank details)
    API->>PG: insert bank environment=sandbox setup_status=draft · event bank.created
    Admin->>API: PATCH /v1/banks/{id} step 2 transport (ssh key by secret:// reference)
    Admin->>API: PATCH /v1/banks/{id} step 3 roles, approvers, four-eyes, webhook
    Admin->>API: POST /v1/banks/{id}/test-batch (step 4)
    API->>FinCEN: put 25 fake SARXST ...TESTnn.xml
    API->>PG: event bank.test_sent
    API->>FinCEN: poll acks
    API->>PG: test_filing.accepted=25 · setup_status=test_passed · event bank.test_passed
    Admin->>API: POST /v1/banks/{id}/live (step 5)
    API->>PG: environment=production · TCC PBSA8180 · setup_status=live · event bank.live
```

## 4. Operating envelope

Targets are the defaults from the working agreement unless stated. Actuals were
measured on 2026-12-20 on a MacBook, local Postgres 18 in Docker, seeded data,
with `curl` (5 runs, worst shown) and `ps`.

| # | Layer | Component | Metric | Target | Est. | Actual (2026-12-20) | Δ | Measured with |
|---|---|---|---|---|---|---|---|---|
| 1 | Front-end | app.js + app.css | Bundle, gzip | ≤ 60 KB | 20 KB | 17 KB + 3 KB | ok | `gzip -c \| wc -c` |
| 2 | Front-end | any screen | Feedback after action | ≤ 100 ms | — | busy state set synchronously | ok | code review |
| 3 | Front-end | LCP / INP / CLS | p75 | ≤ 2.5 s / ≤ 200 ms / ≤ 0.1 | — | TBD — measure with Lighthouse | — | Lighthouse |
| 4 | Front-end | CLI | startup to first output | ≤ 300 ms | 50 ms | TBD — measure with `hyperfine 'sar commands list --json'` | — | hyperfine |
| 5 | Back-end | `filing_event` insert + chain | hot-query p95 | ≤ 50 ms | 5 ms | TBD — measure with `EXPLAIN ANALYZE` | — | EXPLAIN ANALYZE |
| 6 | Back-end | storage growth | per 1,000 SARs | — | ~60 MB (xml ≈ 10 KB, ~30 events × 1 KB) | TBD | — | `pg_total_relation_size` |
| 7 | Middleware | `GET /v1/drafts` | p95 read | ≤ 300 ms | 20 ms | 5 ms (local) | ok | curl |
| 8 | Middleware | `GET /v1/audit/verify` (71 events) | p95 read | ≤ 300 ms | 20 ms | 3 ms (local) | ok | curl |
| 9 | Middleware | `POST /v1/drafts/:id/submit` | p95 write incl. XSD | ≤ 800 ms | 200 ms | TBD — measure with k6 | — | k6 |
| 10 | Middleware | `POST /v1/drafts/:id/file` | p95 write excl. transport | ≤ 800 ms | 100 ms | TBD | — | k6 |
| 11 | Middleware | SFTP put | timeout / retry | 30 s / none (idempotent key, user retries) | — | by code | ok | `transport.go` |
| 12 | Middleware | webhook | timeout / retry | 10 s / 3, then `webhook.failed` event | — | by code | ok | `webhook.go` |
| 13 | Middleware — AI | filing path | model calls | 0 | 0 | 0 | ok | code: no SDK imported |
| 14 | Middleware — AI | `sar_draft_fill` (agent side) | TTFT / tok/s | n/a here; agents are the bank's | — | — | — | — |
| 15 | Infrastructure | sar container | memory request / limit | 64Mi / 128Mi | 60 MB | 8.7 MiB in the container at idle (`docker stats`); 47 MB RSS as a macOS process after 3 min | ok, 93 % headroom | `docker stats`, `ps -o rss` |
| 16 | Infrastructure | sar container | CPU | 0.25 vCPU request, no limit | — | TBD | — | `docker stats` |
| 17 | Infrastructure | sar container | cold start | ≤ 1 s | 50 ms | 70 ms (container StartedAt → "listening" log) | ok | docker inspect + logs |
| 18 | Infrastructure | image | size | ≤ 60 MB | 35 MB | 41.7 MB (static binary, stripped, on alpine 3.21) | ok | `docker images` |
| 19 | Infrastructure | region | data residency | US; the bank's own Postgres | — | by design | ok | compose |
| 20 | Infrastructure | availability | monthly | 99.5 % | — | TBD | — | uptime probe on `/healthz` |
| 21 | Back-end | `case_tracker` at 10,000 cases | page of 100 / count / stage counts | ≤ 50 ms each | 20 ms | 17.7 / 9.7 / 10.3 ms (2026-12-21) | ok | `EXPLAIN ANALYZE`, synthetic rows |
| 22 | Middleware | `GET /v1/cases?group=backlog` | p95 read | ≤ 300 ms | 30 ms | 7.5 ms worst of 5, ~520 cases (2026-12-21) | ok | curl |
| 23 | Middleware | `POST /v1/cases` 500 new rows | p95 write | ≤ 800 ms | 400 ms | 301 ms (2026-12-21); bank-row lock held for that one transaction | ok | curl |
| 24 | Middleware | import of 10,000 rows | end to end | — | — | ≈ 20 calls × 0.3 s ≈ 6 s; the lock is released between calls | est. | from row 23 |
| 25 | Infrastructure | sar container after the 500-row pushes | memory | ≤ 128Mi | — | 14.6 MiB (2026-12-21) | ok, 89 % headroom | `docker stats` |
| 26 | Middleware | public demo `GET /v1/cases?group=backlog` (Vercel iad1 → Neon us-east-1) | p95 read | ≤ 300 ms | 200 ms | 176 ms worst of 7 warm; 917 ms once after idle (2026-12-22) | ok warm; cold path over | curl from US East |
| 27 | Middleware | public demo: load case → file SAR → receipt | end to end, 8 calls | — | 3 s | 2.46 s (`docs/api-quickstart.sh`, 2026-12-22) | ok | `time` |
| 28 | Infrastructure | public demo cold start | first request after idle | ≤ 1 s | 1 s | ~0.9 s incl. Neon compute wake (2026-12-22) | at budget | curl |
| 29 | Infrastructure | public demo daily reset | drop, migrate, reseed | — | 3 s | 1.8 s (2026-12-22) | ok | curl on `/api/cron/reset` |
| 30 | Infrastructure | public demo cost | monthly | $0 | $0 | Vercel Hobby + Neon free (0.25 CU, 1 GB) | ok | billing pages |
| 31 | Middleware — AI | `/mcp` tool call (`sar_case_list`) | end to end, warm | ≤ 300 ms | 200 ms | 148–157 ms, 5 calls (2026-12-22) | ok | curl |

Capacity: a community bank files tens of SARs a month. Peak RPS is well under
1; one replica of each container is the sizing. Little's law at 1 RPS × 0.3 s =
0.3 concurrent requests. The pgx pool default (4 × CPUs) is never the limit.

Degraded modes: SFTP down → `file.send_failed` event, filing stays `approved`,
officer retries with the same idempotency key. Poller down → receipts arrive
late; `bank poll` fetches them on demand. Webhook down → `webhook.failed` event,
status stays visible in the UI.

Observability: every `/v1` request logs `method, path, status, ms` (slog JSON).
Audit events carry `xml_sha256`, `ack_sha256`, `mode`, `tcc`. Still to add:
`rss_mb` gauge and a p95 histogram per route.

## 5. Interface contract

### Launch and access

| Item | Value |
|---|---|
| Run locally | `docker compose up --build` (verified 2026-12-20: db healthy, migrate, seed, app listening in 70 ms; sign-in and seeded queue answered) |
| Local URL | `http://localhost:8080` |
| Deployed URL | not deployed |
| Auth | dev: any email whose local part is in a bank's directory groups (`a.rivera` analyst, `m.chen` officer, `j.ortiz` admin at Example Community Bank). Prod: SSO in front of the container; the app reads the identity cookie. |
| First screen | `/login` → `/cases` (analyst lands on Backlog, officer on Processing) |

### Route map

| Route | Screen | Reached from | Auth | Data (endpoint) |
|---|---|---|---|---|
| `/login` | Sign in | start | none | `POST /v1/session` |
| `/cases` | Case tracker: left rail Backlog (New, Investigating) · Processing (Drafting, No-SAR review, Approval, Filing) · Done (Filed, Closed no SAR) · Needs attention (Overdue, Rejected, Continuing review due) | login, top bar | analyst, officer, admin | `GET /v1/cases?group&stage&q&mine&offset` |
| `/cases/:id` | Case: intake values, source row, deadline, decision, SARs, timeline | tracker row | analyst, officer, admin | `GET /v1/cases/:id` |
| `/cases/import` | Import: choose file → match columns → check → import; Connect a system | tracker Import (I) | analyst, admin | `GET /v1/intake`, `POST /v1/cases`, `GET/POST/DELETE /v1/connectors` |
| `/queue` | Drafts | top bar | analyst, officer, admin | `GET /v1/drafts` |
| `/drafts/:id` | Staging review | queue row | analyst (edit), others read | `GET /v1/drafts/:id`, `GET /v1/fields` |
| `/drafts/:id/approve` | Approve and file | queue row (officer, status ready) | officer | `GET /v1/drafts/:id` |
| `/filings/:id` | Receipt | queue or filings row, after File | any | `GET /v1/filings/:id` |
| `/filings` | Filings | top bar | any | `GET /v1/filings` |
| `/audit` | Audit | top bar, receipt | any | `GET /v1/audit`, `GET /v1/audit/verify` |
| `/settings/banks` | Banks | top bar | admin | `GET /v1/banks` |
| `/settings/banks/new?step=n&bank=id` | Add bank wizard, 5 steps | Add bank, Continue setup | admin | `POST/PATCH /v1/banks`, `test-batch`, `poll-acks`, `live` |

### Actions

Generated from the registry (`sar docs`); every button names its endpoint.

| Action | Screen | Shortcut | Calls | Feedback (≤ 100 ms) | Confirm / undo |
|---|---|---|---|---|---|
| Continue with SSO | `/login` | Enter | `POST /v1/session` | button busy | — |
| Import cases | `/cases` | I | `POST /v1/cases` (dry run, then real, ≤ 500 rows per call) | step indicator, per-row notes | re-import updates open cases |
| Search / Mine / stage | `/cases` | `/`, M | `GET /v1/cases` | re-render | — |
| Export CSV | `/cases` | — | `GET /v1/cases?format=csv` | download; `case.exported` event | — |
| Assign to me | `/cases/:id` | A | `PATCH /v1/cases/:id` | toast | reassign |
| Confirm detection date | `/cases/:id` | — | `PATCH /v1/cases/:id` | dialog; due date recomputed | change again |
| Start SAR | `/cases/:id` | S | `POST /v1/cases/:id/sar` | opens the prefilled draft | — |
| Close, no SAR | `/cases/:id` | — | `POST /v1/cases/:id/no-sar` | dialog with reason | officer sends back |
| Approve no-SAR / Send back | `/cases/:id` (officer) | — | `POST /v1/cases/:id/no-sar/decision` | confirm dialog | Reopen |
| Reopen | `/cases/:id` | — | `POST /v1/cases/:id/reopen` | dialog | — |
| New connector token / Revoke | `/cases/import` (admin) | — | `POST /v1/connectors`, `DELETE /v1/connectors/:id` | token shown once | revoke |
| New draft | `/queue` | N | `POST /v1/drafts` | dialog, toast | — |
| Upload case data | `/queue`, `/drafts/:id` | U | `POST /v1/drafts/:id/loads` | toast | — |
| Confirm / Save | `/drafts/:id` | — | `PATCH /v1/drafts/:id/fields` | row re-render, toast | edit again |
| Send for approval | `/drafts/:id` | ⌘ Enter | `POST /v1/drafts/:id/submit` | toast; 422 lists issues | Return to analyst |
| Return to analyst | `/drafts/:id/approve` | R | `POST /v1/drafts/:id/return` | dialog with note | — |
| File with FinCEN | `/drafts/:id/approve` | none (click only) | `POST /v1/drafts/:id/file` | confirm dialog, busy | idempotent; no undo (it is a filing) |
| Download audit pack | `/filings/:id` | D | `GET /v1/filings/:id/audit?format=zip` | download | — |
| Check now / Poll receipts | `/filings/:id`, `/settings/banks` | — | `POST /v1/banks/:id/poll-acks` | toast | — |
| Record acknowledgment | `/filings/:id` (manual upload) | — | `POST /v1/filings/:id/ack` | toast | — |
| Search / Export JSON | `/audit` | — | `GET /v1/audit?q=` | re-render | — |
| Add bank → Next | wizard steps 1–3 | Enter | `POST /v1/banks`, `PATCH /v1/banks/:id` | busy | Back |
| Send test reports | wizard step 4 | — | `POST /v1/banks/:id/test-batch` then `poll-acks` | meter | — |
| Go live | wizard step 5 | Enter | `POST /v1/banks/:id/live` | confirm dialog | none |
| ⌘K palette | every screen | ⌘K | `GET /v1/commands` | instant | esc |

### Screen flow

```mermaid
flowchart LR
    login["/login"] -->|"Continue with SSO"| cases["/cases"]
    cases -->|"Import I"| imp["/cases/import"]
    imp -->|"Open the backlog"| cases
    cases -->|"click case row"| case["/cases/:id"]
    case -->|"Start SAR S"| draft
    case -->|"Open the draft"| draft
    draft -->|"← Case"| case
    cases -->|"top nav Drafts"| queue["/queue"]
    queue -->|"click draft row"| draft["/drafts/:id"]
    draft -->|"Send for approval ⌘↵"| queue
    queue -->|"officer: Awaiting approval row"| approve["/drafts/:id/approve"]
    approve -->|"Return to analyst R"| draft
    approve -->|"File with FinCEN"| receipt["/filings/:id"]
    queue -->|"click filed row"| receipt
    queue -->|"top nav Filings"| filings["/filings"]
    filings -->|"click row"| receipt
    receipt -->|"Audit trail"| audit["/audit"]
    queue -->|"top nav Audit"| audit
    queue -->|"top nav Settings"| banks["/settings/banks"]
    banks -->|"+ Add bank"| w1["wizard step 1 Bank details"]
    w1 -->|"Next"| w2["2 FinCEN access"]
    w2 -->|"Next"| w3["3 People"]
    w3 -->|"Next"| w4["4 Test filing"]
    w4 -->|"25 of 25 passed · Next"| w5["5 Go live"]
    w5 -->|"Go live"| banks
```

CLI command tree: `sar <noun> <verb>` with nouns `session case intake connector draft filing audit
bank commands fields`; `sar --help` is generated from the registry, every
command takes `--json`, exit codes are 0 ok · 1 user error · 2 upstream.

### One registry, every surface

`internal/registry/registry.go` is the single list. From it:

- `internal/api/http.go` mounts every route and enforces its roles;
- `internal/cli/client.go` dispatches `sar <noun> <verb>` and prints `--help`;
- `GET /v1/commands` feeds the web ⌘K palette;
- `internal/mcpserver` serves `registry.Tools` (each names one command) at `/mcp` and over stdio;
- `sar docs` prints the tables above.

A registry entry without a handler makes the server panic at start, so the
tables cannot drift from the code.

## 6. Build order (as the blueprint's table)

| # | Layer | Task | Done when | Status 2026-12-20 |
|---|---|---|---|---|
| 1 | Back-end | bank, filing, filing_event; append-only; hash chain | migration applies; UPDATE/DELETE refused; chain verifies | done, tested |
| 2 | Front-end | all screens and wizard | click-through matches the prototype | done, walked in the browser |
| 3 | Middleware | routes, rules, four-eyes, idempotent file | tests pass | done, tested |
| 4 | Middleware | XML build + FinCEN schema | sample case validates; 25 fake reports pass | done, tested |
| 5 | Middleware — AI | `sar_draft_fill` MCP tool | agent values land unconfirmed with evidence | done |
| 6 | Infrastructure | SFTP, poller, manual upload, container | compose brings up app + Postgres | done (SFTP not exercised against FinCEN) |
| 7 | Back-end | `sar_case`, `intake_mapping`, `connector`, `case_tracker` | migration applies with backfill | done 2026-12-21, tested |
| 8 | Middleware | case add/list/get/update/start/close/decide/reopen, connectors | import → track → SAR or no-SAR, chain verifies | done 2026-12-21, tested |
| 9 | Front-end | `/cases`, `/cases/:id`, `/cases/import` | fixture CSV imported and a SAR started in the browser | done 2026-12-21 |

Not reached: FinCEN's real SDTM test system. It needs the bank's BSA E-Filing
enrolment and SSH key exchange. The local simulator (`sandbox_local`) stands in
for it everywhere above; the SFTP transport is code-complete and pinned to a
host key, but has only been dialled in unit form.
