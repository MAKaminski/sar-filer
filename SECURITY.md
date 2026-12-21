# Security policy

SAR Filer handles some of the most sensitive data a bank holds. Please report vulnerabilities privately.

## Reporting a vulnerability

Use GitHub's **Report a vulnerability** button on this repository's Security tab (private
vulnerability reporting). Do not open a public issue.

Please include the affected version or commit, steps to reproduce, and the impact you expect.
Never include real SAR or customer data in a report. Reproduce with the invented test data instead.

We aim to acknowledge reports within 3 business days and to agree on a fix and disclosure date with you.

## Scope

In scope: authentication and roles, four-eyes approval, the audit hash chain and append-only
guarantees, SAR XML generation, transports and secret handling, and the MCP agent interface.

## Deployment notes

- Keep `--dev` off in production. It enables development sign-in and the local FinCEN simulator.
- Store SDTM SSH keys and tokens in your secret store and reference them as `secret://<bank>/<name>`.
- Pin FinCEN's SDTM host key, and run the app with the `sar_app` database role, which cannot
  update or delete audit events.
