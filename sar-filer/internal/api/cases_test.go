package api

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
)

// fixtureCases reads the invented alert export and maps it the way the
// import screen would: suggested mapping from the headers, raw row kept.
func fixtureCases(t *testing.T) (AddCasesIn, map[string]string) {
	t.Helper()
	f, err := os.Open("../../fixtures/intake/alerts_2026-12.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	recs, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	mapping := SuggestFor(recs[0], nil)
	in := AddCasesIn{Source: "tm-alerts", FileName: "alerts_2026-12.csv", Mapping: mapping, SaveMap: true}
	for i, rec := range recs[1:] {
		ci := CaseIn{Values: map[string]any{}, Raw: map[string]any{}, Row: i + 2}
		for j, h := range recs[0] {
			ci.Raw[h] = rec[j]
			if k, ok := mapping[h]; ok {
				ci.Values[k] = rec[j]
			}
		}
		in.Cases = append(in.Cases, ci)
	}
	return in, mapping
}

func TestSuggestMappingOnFixtureHeaders(t *testing.T) {
	in, m := fixtureCases(t)
	want := map[string]string{
		"Alert ID": "case_id", "Customer Name": "subject_name", "Customer Type": "subject_type", "SSN/EIN": "tin",
		"Date of Birth": "dob", "Address": "street", "City": "city", "State": "state", "ZIP": "zip",
		"Alert Date": "alert_date", "Activity Start": "date_from", "Activity End": "date_to", "Total Amount": "amount",
		"Txn Count": "txn_count", "Scenario": "scenario", "Branch": "branch", "Priority": "priority", "Analyst Notes": "notes",
	}
	for h, k := range want {
		if m[h] != k {
			t.Errorf("%q → %q, want %q", h, m[h], k)
		}
	}
	if len(in.Cases) != 12 {
		t.Fatalf("fixture rows = %d, want 12", len(in.Cases))
	}
}

func TestMatchScenario(t *testing.T) {
	for s, want := range map[string]string{
		"Structuring - cash below CTR":             "structuring/cash",
		"Wire activity inconsistent with business": "money_laundering/wire",
		"Rapid movement of funds":                  "money_laundering/out_of_pattern",
		"Check fraud - counterfeit":                "fraud/check",
		"Elder financial exploitation":             "other/elder",
		"Identity theft":                           "other/identity_theft",
		"Funnel account":                           "money_laundering/funnel",
		"Money services business unregistered":     "other/other",
	} {
		c, sub, _ := MatchScenarioForTest(s)
		if c+"/"+sub != want {
			t.Errorf("%q → %s/%s, want %s", s, c, sub, want)
		}
	}
}

func MatchScenarioForTest(s string) (string, string, bool) { return rules.MatchScenario(s) }

func TestImportTrackStartAndClose(t *testing.T) {
	svc, ctx := testService(t)
	b := liveBank(t, svc, ctx)
	in, _ := fixtureCases(t)
	// A row with no ID and a duplicate in the same file.
	in.Cases = append(in.Cases, CaseIn{Values: map[string]any{"subject_name": "No Id"}, Row: 14},
		CaseIn{Values: map[string]any{"case_id": "AL-20461", "amount": "1"}, Row: 15})

	// Dry run writes nothing.
	in.DryRun = true
	dry, err := svc.AddCases(ctx, b, analyst, in)
	if err != nil {
		t.Fatal(err)
	}
	if dry.Created != 12 || len(dry.Skipped) != 2 {
		t.Fatalf("dry run: %+v", dry)
	}
	if _, n, _ := svc.Store.ListCases(ctx, store.CaseFilter{BankID: b.ID}); n != 0 {
		t.Fatalf("dry run wrote %d cases", n)
	}

	in.DryRun = false
	res, err := svc.AddCases(ctx, b, analyst, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 12 || res.Updated != 0 || len(res.Skipped) != 2 {
		t.Fatalf("import: %+v", res)
	}
	var msbWarned bool
	for _, w := range res.Warnings {
		msbWarned = msbWarned || (w.CaseID == "AL-20503" && strings.Contains(w.Message, "not recognized"))
	}
	if !msbWarned {
		t.Errorf("unrecognized scenario should warn: %+v", res.Warnings)
	}
	maps, _ := svc.Store.Mappings(ctx, b.ID)
	if maps["tm-alerts"]["Alert ID"] != "case_id" {
		t.Errorf("mapping not saved: %+v", maps)
	}

	// Everything lands in New; the clock runs from the alert date, unconfirmed.
	counts, _ := svc.Store.CaseCounts(ctx, b.ID, "")
	if counts["new"] != 12 {
		t.Fatalf("counts: %+v", counts)
	}
	rows, _, _ := svc.Store.ListCases(ctx, store.CaseFilter{BankID: b.ID, Query: "AL-20461"})
	c := rows[0]
	if c.Subject != "Dana Whitfield" || c.DueAt == nil || c.DetectionConfirmed || fmtDay(c.DueAt) != "2027-01-01" {
		t.Fatalf("case: subject=%q due=%s confirmed=%v", c.Subject, fmtDay(c.DueAt), c.DetectionConfirmed)
	}
	if !strings.HasPrefix(c.Category, "Structuring") {
		t.Errorf("category %q", c.Category)
	}

	// Re-import updates an open case.
	again := AddCasesIn{Source: "tm-alerts", Cases: []CaseIn{{Values: map[string]any{"case_id": "AL-20461", "amount": "40,100.00"}}}}
	res, err = svc.AddCases(ctx, b, analyst, again)
	if err != nil || res.Updated != 1 {
		t.Fatalf("re-import: %+v %v", res, err)
	}

	// Assign → Investigating; confirm the detection date (sets the clock).
	me := "a.rivera"
	d := "2026-12-03"
	if err := svc.UpdateCase(ctx, b, analyst, c.ID, CaseUpdate{Assignee: &me, DetectedAt: &d}); err != nil {
		t.Fatal(err)
	}
	c, _ = svc.Store.GetTrackedCase(ctx, c.ID)
	if c.Stage != "investigating" || !c.DetectionConfirmed || fmtDay(c.DueAt) != "2027-01-02" {
		t.Fatalf("after assign: stage=%s confirmed=%v due=%s", c.Stage, c.DetectionConfirmed, fmtDay(c.DueAt))
	}
	nobody := "nobody"
	if err := svc.UpdateCase(ctx, b, analyst, c.ID, CaseUpdate{Assignee: &nobody}); err == nil {
		t.Error("assigning someone with no role must fail")
	}

	// Start SAR: draft is prefilled, every value unconfirmed and sourced to the import.
	f, err := svc.StartSAR(ctx, b, analyst, c.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if f.CaseRef != c.ID {
		t.Fatalf("filing not linked to case")
	}
	for _, p := range []string{"subjects[0].last_name", "subjects[0].first_name", "subjects[0].tin", "activity.amount", "activity.category", "activity.subtype", "where.branch"} {
		fl, ok := f.Fields[p]
		if !ok {
			t.Errorf("%s not prefilled", p)
			continue
		}
		if fl.Status != model.FieldUnconfirmed || fl.Source != "import:tm-alerts" || len(fl.Evidence) == 0 {
			t.Errorf("%s: status=%s source=%s evidence=%v", p, fl.Status, fl.Source, fl.Evidence)
		}
	}
	if f.Fields["activity.amount"].Value != 40100.0 {
		t.Errorf("amount %v, want the re-imported 40100", f.Fields["activity.amount"].Value)
	}
	if f.Fields["report.detected_at"].Status != model.FieldConfirmed {
		t.Errorf("a person confirmed detection; the draft should carry it as confirmed")
	}
	c, _ = svc.Store.GetTrackedCase(ctx, c.ID)
	if c.Stage != "drafting" {
		t.Fatalf("stage %s, want drafting", c.Stage)
	}
	if _, err := svc.StartSAR(ctx, b, analyst, c.ID, ""); err == nil {
		t.Error("a second initial SAR on the same case must be refused")
	}
	// A decided case is not overwritten by a later push.
	res, _ = svc.AddCases(ctx, b, analyst, again)
	if res.Updated != 0 || len(res.Skipped) != 1 {
		t.Errorf("re-push onto a case in a SAR: %+v", res)
	}

	// No-SAR: propose (reason required), four-eyes, officer approves, reopen.
	rows, _, _ = svc.Store.ListCases(ctx, store.CaseFilter{BankID: b.ID, Query: "AL-20472"})
	n := rows[0]
	if err := svc.ProposeNoSAR(ctx, b, analyst, n.ID, "short"); err == nil {
		t.Error("a short reason must be refused")
	}
	if err := svc.ProposeNoSAR(ctx, b, analyst, n.ID, "P2P inflows are payroll from a documented employer; no suspicion."); err != nil {
		t.Fatal(err)
	}
	n, _ = svc.Store.GetTrackedCase(ctx, n.ID)
	if n.Stage != "no_sar_review" {
		t.Fatalf("stage %s", n.Stage)
	}
	if _, err := svc.StartSAR(ctx, b, analyst, n.ID, ""); err == nil {
		t.Error("cannot start a SAR while a no-SAR decision is pending")
	}
	selfDecide := Actor{ID: analyst.ID, Roles: []string{"analyst", "officer"}}
	if err := svc.DecideNoSAR(ctx, b, selfDecide, n.ID, true, ""); err == nil {
		t.Error("four-eyes: the proposer must not approve their own no-SAR")
	}
	if err := svc.DecideNoSAR(ctx, b, officer, n.ID, true, "Agree."); err != nil {
		t.Fatal(err)
	}
	n, _ = svc.Store.GetTrackedCase(ctx, n.ID)
	if n.Stage != "closed_no_sar" || n.DecidedBy != officer.ID {
		t.Fatalf("after approve: %s by %s", n.Stage, n.DecidedBy)
	}
	if err := svc.Reopen(ctx, b, officer, n.ID, "New alert AL-20999 on the same customer"); err != nil {
		t.Fatal(err)
	}
	n, _ = svc.Store.GetTrackedCase(ctx, n.ID)
	if n.Stage != "new" && n.Stage != "investigating" {
		t.Fatalf("after reopen: %s", n.Stage)
	}

	// Group filters and the audit chain.
	_, backlog, _ := svc.Store.ListCases(ctx, store.CaseFilter{BankID: b.ID, Group: "backlog"})
	_, processing, _ := svc.Store.ListCases(ctx, store.CaseFilter{BankID: b.ID, Group: "processing"})
	if backlog != 11 || processing != 1 {
		t.Errorf("backlog=%d processing=%d, want 11 and 1", backlog, processing)
	}
	rep, err := svc.Store.VerifyChain(ctx, b.ID)
	if err != nil || !rep.Valid {
		t.Fatalf("chain: %+v %v", rep, err)
	}
	evs, _ := svc.Store.ListEvents(ctx, store.EventFilter{BankID: b.ID, CaseRef: c.ID, Limit: 50})
	if len(evs) < 3 {
		t.Errorf("case timeline has %d events", len(evs))
	}
}

func TestConnectorTokenIsBankScoped(t *testing.T) {
	svc, ctx := testService(t)
	b := liveBank(t, svc, ctx)
	c, token, err := svc.AddConnector(ctx, b, admin, "TM Alerts")
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "tm-alerts" || !strings.HasPrefix(token, "sarc_") || c.TokenHint != token[len(token)-4:] {
		t.Fatalf("connector %+v token %q", c, token)
	}
	sum := sha256.Sum256([]byte(token))
	got, err := svc.Store.ConnectorByToken(ctx, hex.EncodeToString(sum[:]))
	if err != nil || got.BankID != b.ID || got.LastUsedAt == nil {
		t.Fatalf("lookup: %+v %v", got, err)
	}
	if _, _, err := svc.AddConnector(ctx, b, admin, "tm-alerts"); err == nil {
		t.Error("a second live connector with the same name must be refused")
	}
	// Connectors never set the assignee.
	conn := Actor{ID: "agent:tm-alerts", Roles: []string{"connector"}}
	res, err := svc.AddCases(ctx, b, conn, AddCasesIn{Cases: []CaseIn{{Values: map[string]any{"case_id": "AL-1", "assignee": "a.rivera", "alert_date": "12/18/2026"}}}})
	if err != nil || res.Created != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	rows, _, _ := svc.Store.ListCases(ctx, store.CaseFilter{BankID: b.ID})
	if rows[0].Assignee != "" || rows[0].Source != "connector:tm-alerts" || fmtDay(rows[0].AlertAt) != "2026-12-18" {
		t.Errorf("connector case: assignee=%q source=%q alert=%s", rows[0].Assignee, rows[0].Source, fmtDay(rows[0].AlertAt))
	}
	if _, err := svc.RevokeConnector(ctx, b, admin, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store.ConnectorByToken(ctx, hex.EncodeToString(sum[:])); err == nil {
		t.Error("a revoked token must not resolve")
	}
}
