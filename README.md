# SAR Filer

**Open source, one-click Suspicious Activity Report filing for community banks and credit unions.**

Every U.S. bank and credit union must file a Suspicious Activity Report (SAR) with FinCEN within
30 days of detecting suspicious activity. The investigation is the hard part, but the last mile
is still manual: analysts retype case data into FinCEN's form, a BSA officer downloads a file,
signs in to BSA E-Filing, uploads it, and checks back days later for a receipt. Each handoff is a
chance for a typo, a missed deadline or a gap in the audit trail.

SAR Filer replaces that last mile:

0. **Load and track.** Import your alert or case export (CSV or JSON) or connect your monitoring
   system. Every case sits on a tracker: **Backlog** (new, investigating), **Processing** (drafting,
   no-SAR review, approval, filing) and **Done** (filed, closed with no SAR), with due dates and overdue flags.
1. **Draft.** Case files and the bank's own discovery agents fill a draft laid out like FinCEN's form.
2. **Confirm.** An analyst confirms every field. Fixed rules, not an AI model, decide when it is complete.
3. **File.** A BSA officer, never the preparer, reviews the exact FinCEN XML and files it with one click.
4. **Receipt.** FinCEN's acknowledgment and BSA ID come back automatically.
5. **Audit.** Every action by every person and agent lands in an append-only, hash-chained audit trail.

## Try it now

**Live demo: <https://sar-filer-demo.vercel.app>**. No sign-up: pick Analyst, BSA officer or Admin on
the sign-in page. It runs on invented data, sends reports to a built-in FinCEN simulator (never to
FinCEN) and resets every day at 08:00 UTC. Never enter real customer or SAR information there.

![Importing alerts, opening a case and starting a SAR in the live demo](sar-filer/docs/launch/flow.gif)

## Watch the walkthrough

[![Watch the 5-minute narrated walkthrough](sar-filer/docs/launch/video-poster.png)](https://cdn.jsdelivr.net/gh/MAKaminski/sar-filer@main/sar-filer/docs/demo/sar-filer-demo.mp4)

A 5-minute narrated demo: the problem, who uses the tool, and the full flow from draft to FinCEN
receipt. [Play it in your browser](https://cdn.jsdelivr.net/gh/MAKaminski/sar-filer@main/sar-filer/docs/demo/sar-filer-demo.mp4) or [get the file with captions](sar-filer/docs/demo/).

## Use it

SAR Filer is free and open source under the [Apache 2.0 license](LICENSE). Anyone, including a bank,
credit union or vendor, may use, change and run it, commercially or not, with no fee and no sign-up.
There are four ways in:

| Way | For | Start |
|---|---|---|
| **Live demo** | Seeing it work in two minutes | <https://sar-filer-demo.vercel.app> |
| **Your own copy** | Evaluating with your team, building on it | `docker compose up --build` (below), or [host it on Vercel with Neon Postgres](sar-filer/README.md#host-it-on-vercel) |
| **An AI agent** | Working your backlog from Claude, Cursor or your own agent | MCP server at `https://sar-filer-demo.vercel.app/mcp`, no sign-in · [MCP guide](sar-filer/docs/MCP.md) |
| **The API** | Connecting your alert or case system, scripting, agents | [API guide](sar-filer/docs/API.md) · [OpenAPI spec](sar-filer/docs/openapi.json) · [interactive reference](https://sar-filer-demo.vercel.app/docs/api) |

Before filing real reports, read [Status](#status): it is not yet production-ready for a bank.

## Run your own copy

```bash
git clone https://github.com/MAKaminski/sar-filer && cd sar-filer/sar-filer
docker compose up --build
```

Open <http://localhost:8080> and sign in with one of the test users:

| Email | Role |
|---|---|
| `a.rivera@examplecb.com` | Analyst: prepares reports |
| `m.chen@examplecb.com` | BSA officer: approves and files |
| `j.ortiz@examplecb.com` | Admin: connects banks to FinCEN |

The full guide, CLI and agent interface are in [`sar-filer/README.md`](sar-filer/README.md).
The API guide is [`sar-filer/docs/API.md`](sar-filer/docs/API.md).
The design, data model, diagrams and performance budgets are in
[`sar-filer/ARCHITECTURE.md`](sar-filer/ARCHITECTURE.md).

## Who it is for

| Role | What they do here |
|---|---|
| BSA/AML analyst | Confirms the fields agents and case files filled in, writes the narrative |
| BSA officer | Reviews the exact file and files it with FinCEN, with four-eyes enforced |
| Admin | Connects a bank in a five-step wizard; 25 sandbox test reports must pass before going live |
| Examiner or auditor | Reads or exports a tamper-evident audit trail per filing |
| Engineers and agents | Same verbs as a CLI (`sar <noun> <verb> --json`) and as [MCP tools](sar-filer/docs/MCP.md) |

## Design choices

- **No AI in the filing path.** Agents may suggest values with evidence; only people confirm and file.
- **Your data stays yours.** A single Go binary and your own Postgres. The public demo is the only
  hosted copy, and it holds invented data only.
- **FinCEN's formats.** SAR XML built and validated against FinCEN's schema with
  [moov-io/fincen](https://github.com/moov-io/fincen); transport by SFTP to FinCEN's SDTM, or manual upload.
- **Append-only audit.** Events are SHA-256 hash-chained and the database role cannot update or delete them.

## Getting your cases in

| Way in | Who | How |
|---|---|---|
| File import | Analyst | `/cases/import`: drop a CSV or JSON export. Columns are matched to SAR fields automatically, you check the match, a dry run reports every row, then import. The mapping is remembered per source system. |
| Connected system | Admin, once | Issue a connector token on the same screen. Your monitoring or case system posts to `POST /v1/cases`. The token works for one bank and can only add cases. |
| Script | Engineer | `sar case add alerts.csv --source tm-alerts --save-mapping` |
| Agent | Your agents | MCP tool `sar_case_add`, at `/mcp` |

Re-sending a case updates it while it is still open; once a SAR is started or the case is closed,
later pushes leave it alone and say so. Starting a SAR prefills the draft from the case, with every
value marked unconfirmed until an analyst confirms it. Closing without a SAR needs a written reason
and an officer's approval.

## Status

This is an early release. **It is not yet production-ready for a bank.** What is missing:

- Real single sign-on (OIDC or SAML). Today there is a development sign-in only.
- A run against FinCEN's live SDTM test system (needs a bank's BSA E-Filing enrollment).
- More than one subject per SAR, and joint filings.
- What a bank's vendor review will ask for: encryption at rest, backups, five-year retention
  controls, a penetration test, and a hosted deployment guide.

What works today: the live demo, the API, case import and tracking, drafting, four-eyes approval and filing, tested end
to end against a local FinCEN simulator. The SFTP transport is implemented but not yet exercised
against FinCEN. Use it to evaluate and build on, and talk to your compliance team before filing
real reports.

SAR Filer is not affiliated with or endorsed by FinCEN. It is not legal advice.

## Never put real SAR data here

SARs and the fact that one was filed are confidential under 31 U.S.C. 5318(g)(2). Do not put real
SAR data in issues, pull requests, fixtures, logs or screenshots. All data in this repository is invented.

## Contributing and security

See [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE).
