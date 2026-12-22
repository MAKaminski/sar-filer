# SAR Filer

**Open source, one-click Suspicious Activity Report filing for community banks and credit unions.**

Every U.S. bank and credit union must file a Suspicious Activity Report (SAR) with FinCEN within
30 days of detecting suspicious activity. The investigation is the hard part, but the last mile
is still manual: analysts retype case data into FinCEN's form, a BSA officer downloads a file,
signs in to BSA E-Filing, uploads it, and checks back days later for a receipt. Each handoff is a
chance for a typo, a missed deadline or a gap in the audit trail.

SAR Filer replaces that last mile:

1. **Draft.** Case files and the bank's own discovery agents fill a draft laid out like FinCEN's form.
2. **Confirm.** An analyst confirms every field. Fixed rules, not an AI model, decide when it is complete.
3. **File.** A BSA officer, never the preparer, reviews the exact FinCEN XML and files it with one click.
4. **Receipt.** FinCEN's acknowledgment and BSA ID come back automatically.
5. **Audit.** Every action by every person and agent lands in an append-only, hash-chained audit trail.

## Watch the walkthrough

[▶ 5-minute narrated demo](sar-filer/docs/demo/sar-filer-demo.mp4) shows the problem, who uses the tool, and
the full flow from draft to FinCEN receipt. Captions are included. It uses invented data and a
local FinCEN simulator.

## Try it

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
The design, data model, diagrams and performance budgets are in
[`sar-filer/ARCHITECTURE.md`](sar-filer/ARCHITECTURE.md).

## Who it is for

| Role | What they do here |
|---|---|
| BSA/AML analyst | Confirms the fields agents and case files filled in, writes the narrative |
| BSA officer | Reviews the exact file and files it with FinCEN, with four-eyes enforced |
| Admin | Connects a bank in a five-step wizard; 25 sandbox test reports must pass before going live |
| Examiner or auditor | Reads or exports a tamper-evident audit trail per filing |
| Engineers and agents | Same verbs as a CLI (`sar <noun> <verb> --json`) and as MCP tools |

## Design choices

- **No AI in the filing path.** Agents may suggest values with evidence; only people confirm and file.
- **Your data stays yours.** A single Go binary and your own Postgres. No hosted service.
- **FinCEN's formats.** SAR XML built and validated against FinCEN's schema with
  [moov-io/fincen](https://github.com/moov-io/fincen); transport by SFTP to FinCEN's SDTM, or manual upload.
- **Append-only audit.** Events are SHA-256 hash-chained and the database role cannot update or delete them.

## Status

This is an early release. The end-to-end flow is tested against a local FinCEN simulator.
The SFTP transport is implemented but has **not yet been exercised against FinCEN's live SDTM
sandbox**, which requires a bank's BSA E-Filing enrollment. Use it to evaluate and build on, and
talk to your compliance team before filing real reports.

SAR Filer is not affiliated with or endorsed by FinCEN. It is not legal advice.

## Never put real SAR data here

SARs and the fact that one was filed are confidential under 31 U.S.C. 5318(g)(2). Do not put real
SAR data in issues, pull requests, fixtures, logs or screenshots. All data in this repository is invented.

## Contributing and security

See [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE).
