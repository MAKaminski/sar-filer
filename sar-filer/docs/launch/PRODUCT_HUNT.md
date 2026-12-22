# Product Hunt launch kit

Everything here uses invented data from the public demo.

## Listing

| Field | Text |
|---|---|
| Name | SAR Filer |
| Tagline (60 max) | Open-source SAR filing for community banks |
| Website | https://sar-filer-demo.vercel.app |
| Source | https://github.com/MAKaminski/sar-filer |
| Topics | Fintech, Open Source, Developer Tools, Legal, Compliance |
| Pricing | Free (Apache-2.0) |

**Description (260 max)**

> Banks must report suspicious activity to FinCEN within 30 days. SAR Filer takes it from alert to
> receipt: load cases, track them to filed, confirm every value, and let a BSA officer file in one
> click. Open source, with an API, CLI and tamper-evident audit.

## Media

| File | Use | Size |
|---|---|---|
| `icon-240.png` | Thumbnail | 240 × 240 |
| `icon-512.png`, `icon.svg` | Larger icon | 512 × 512, vector |
| `01-hero.png` | Gallery 1: the case tracker | 2540 × 1520 (1270 × 760 @2x) |
| `02-load.png` | Gallery 2: import and column matching | same |
| `03-track.png` | Gallery 3: backlog with deadlines | same |
| `04-confirm.png` | Gallery 4: people confirm every value | same |
| `05-file.png` | Gallery 5: filed, with the FinCEN receipt | same |
| `06-audit.png` | Gallery 6: hash-chained audit trail | same |
| `07-api.png` | Gallery 7: OpenAPI reference | same |
| `flow.gif` | Gallery GIF: import → tracker → case → start SAR (25 s) | 960 wide |
| `social-card.png` | GitHub social preview and link cards | 1280 × 640 |
| Video | Product Hunt takes a YouTube or Loom link. Upload `../demo/sar-filer-demo.mp4` (5 min, captions in `../demo/demo.srt`) and paste the link. | 1080p |

## Maker's first comment

> Hi Product Hunt! I built SAR Filer after seeing how much of a community bank's suspicious-activity
> work is retyping and chasing deadlines.
>
> Every U.S. bank and credit union has to file a Suspicious Activity Report within 30 days of spotting
> suspicious activity. The investigation is the hard part, but the last mile is still manual:
> spreadsheets of alerts, a form retyped by hand, a file uploaded to FinCEN's website, and someone
> checking back for a receipt.
>
> SAR Filer covers that last mile:
> - Load cases from a CSV or JSON export, or let your alert system push them through the API
> - Track every case from backlog to filed, with its FinCEN deadline
> - Imported values arrive unconfirmed; a person confirms each one, and fixed rules (no AI) decide when a SAR is complete
> - A BSA officer, never the preparer, files with one click, and FinCEN's receipt comes back on its own
> - Every action lands in a hash-chained audit trail examiners can verify
>
> Try the live demo with no sign-up (invented data, a FinCEN simulator, resets daily). It is Apache-2.0
> and runs as one Go binary with Postgres. It is not production-ready for a bank yet: SSO and a live
> FinCEN test run are next, and the README lists what else.
>
> I'd love feedback from BSA/AML teams on what would make this usable at your institution.

## Before launching

- Set the GitHub social preview to `social-card.png` (Settings → General → Social preview).
- Upload the walkthrough to YouTube or Loom for the Product Hunt video slot.
- Check the demo is fresh the morning of launch: it resets daily at 08:00 UTC.
