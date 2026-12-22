#!/usr/bin/env bash
# SAR Filer API quickstart: load a case, prepare a SAR, file it, read the receipt.
# Runs against the public demo by default (invented data, FinCEN simulator).
#   bash docs/api-quickstart.sh                       # public demo
#   SAR_API=http://localhost:8080 bash docs/api-quickstart.sh   # your own copy
# Needs curl and jq. The X-User header signs in as a demo user; it only works in
# development and on the demo. A real deployment uses SSO sessions or tokens.
set -euo pipefail
API=${SAR_API:-https://sar-filer-demo.vercel.app}
ID=${CASE_ID:-API-$RANDOM}
analyst=(-H "X-User: a.rivera" -H "Content-Type: application/json")
officer=(-H "X-User: m.chen" -H "Content-Type: application/json")

echo "1. Load a case (what your alert system or case export would send)"
curl -sf "${analyst[@]}" -X POST "$API/v1/cases" -d @- <<JSON | jq '{created, updated, warnings}'
{"source": "api-quickstart", "cases": [{"values": {
  "case_id": "$ID", "subject_name": "Jordan Example", "tin": "900-00-1234", "dob": "1984-02-11",
  "street": "12 Sample St", "city": "Atlanta", "state": "GA", "zip": "30303", "country": "US",
  "amount": "28500", "date_from": "2026-11-02", "date_to": "2026-11-30", "branch": "Midtown",
  "scenario": "Structuring - cash below CTR", "alert_date": "2026-12-01",
  "notes": "Nine cash deposits of \$3,000 to \$3,400 in 28 days."}}]}
JSON

echo "2. Find it on the tracker"
CASE=$(curl -sf "${analyst[@]}" "$API/v1/cases?q=$ID" | jq -r '.cases[0].id')
curl -sf "${analyst[@]}" "$API/v1/cases/$CASE" | jq '.case | {case_id, stage, subject, amount, due_at}'

echo "3. Start a SAR: the draft is prefilled from the case, every value unconfirmed"
DRAFT=$(curl -sf "${analyst[@]}" -X POST "$API/v1/cases/$CASE/sar" -d '{"type":"initial"}' | jq -r .id)
curl -sf "${analyst[@]}" "$API/v1/drafts/$DRAFT/readiness" | jq '{required, confirmed, ready, todo: [.issues[] | "\(.level) \(.path)"]}'

echo "4. Write the narrative and confirm every field (a person checks each value)"
NARRATIVE='Between 2026-11-02 and 2026-11-30 the subject made nine cash deposits of $3,000 to $3,400 at the Midtown branch, totaling $28,500, each below the $10,000 CTR threshold. The pattern and timing suggest structuring to avoid reporting.'
curl -sf "${analyst[@]}" "$API/v1/drafts/$DRAFT/readiness" |
  jq --arg n "$NARRATIVE" '{fields: ([{path: "narrative.text", value: $n, confirm: true}] + [.issues[] | select(.level=="confirm") | {path, confirm: true}])}' |
  curl -sf "${analyst[@]}" -X PATCH "$API/v1/drafts/$DRAFT/fields" -d @- | jq '.readiness | {required, confirmed, ready}'

echo "5. Analyst submits for approval"
curl -sf "${analyst[@]}" -X POST "$API/v1/drafts/$DRAFT/submit" -d '{}' | jq '{status}'

echo "6. BSA officer (never the preparer) files it; the key makes retries safe"
curl -sf "${officer[@]}" -X POST "$API/v1/drafts/$DRAFT/file" -H "Idempotency-Key: $ID" -d '{}' | jq '{status: .filing.status, bsa_id: .filing.bsa_id, sent: .sent.mode}'

echo "7. Receipt and audit trail"
curl -sf "${officer[@]}" "$API/v1/filings/$DRAFT" | jq '{status, bsa_id, file_name}'
curl -sf "${officer[@]}" "$API/v1/audit/verify" | jq '{valid, events}'
