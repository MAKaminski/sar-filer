# Contributing to SAR Filer

Thanks for helping. Bank compliance teams, engineers and examiners are all welcome.

## Ground rules

- **Never include real SAR data**, customer data or anything from a real investigation, anywhere:
  code, fixtures, issues, logs or screenshots. Invent it.
- **No AI model calls in the filing path.** Agents can suggest values with evidence through
  `sar_draft_fill`; people confirm and file.
- **One registry.** CLI commands, UI actions, the ⌘K palette and MCP tools come from
  `sar-filer/internal/registry`. Add a registry entry rather than a one-off route or command.
- **The audit trail is append-only.** Don't add code that updates or deletes `filing_event` rows.

## Development

```bash
cd sar-filer
docker compose up --build                      # app on http://localhost:8080
go test ./internal/sarxml ./internal/transport # no database needed
TEST_DATABASE_URL='postgres://sar:sar@127.0.0.1:5432/sar_test?sslmode=disable' go test ./internal/api
go vet ./... && gofmt -l .
```

Run the narrowest test that covers your change first. CI runs vet, gofmt and all tests on every pull request.

## Pull requests

- Keep each PR to one change, with a test.
- Update `sar-filer/ARCHITECTURE.md` when you change the schema, a route, a command or a diagram.
- Describe how you verified it.

By contributing you agree that your contributions are licensed under the Apache License 2.0.

## Code of conduct

This project follows the [Contributor Covenant 2.1](https://www.contributor-covenant.org/version/2/1/code_of_conduct/).
Report unacceptable behavior as described in [SECURITY.md](SECURITY.md), using the private channel.
