package seed

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/api"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/sample"
)

// The sample cases are written as of this day. Load moves every date in them
// by the days since then, so deadlines look the same whenever it runs.
var sampleDay = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

var isoDate = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b|_\d{4}-\d{2}-\d{2}\b`)

// shiftDates moves each YYYY-MM-DD in s, file names included, by days.
func shiftDates(s string, days int) string {
	return isoDate.ReplaceAllStringFunc(s, func(m string) string {
		pre, d := "", m
		if m[0] == '_' {
			pre, d = "_", m[1:]
		}
		t, err := time.Parse("2006-01-02", d)
		if err != nil {
			return m
		}
		return pre + t.AddDate(0, 0, days).Format("2006-01-02")
	})
}

// shiftFields is shiftDates over a sample case. A date of birth stays put.
func shiftFields(in model.Fields, days int) model.Fields {
	out := model.Fields{}
	for k, f := range in {
		if v, ok := f.Value.(string); ok && !strings.HasSuffix(f.Path, ".dob") {
			f.Value = shiftDates(v, days)
		}
		f.Source = shiftDates(f.Source, days)
		ev := make([]string, len(f.Evidence))
		for i, e := range f.Evidence {
			ev[i] = shiftDates(e, days)
		}
		f.Evidence = ev
		out[k] = f
	}
	return out
}

// Load writes the example tenants and cases through the service, so every
// row has a valid audit chain. It is idempotent: a second run is a no-op
// when Example Community Bank already exists.
func Load(ctx context.Context, svc *api.Service, localDir string) (map[string]string, error) {
	out := map[string]string{}
	banks, err := svc.Store.ListBanks(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range banks {
		if b.LegalName == "Example Community Bank" {
			out["bank"] = b.ID
			out["note"] = "already seeded"
			return out, nil
		}
	}
	admin := api.Actor{ID: "user:j.ortiz", Roles: []string{"admin"}}
	analyst := api.Actor{ID: "user:a.rivera", Roles: []string{"analyst"}}
	officer := api.Actor{ID: "user:m.chen", Roles: []string{"officer"}}

	today := svc.Now().UTC()
	days := int(today.Sub(sampleDay).Hours() / 24)
	on := func(d string) string { return shiftDates(d, days) }

	// Example Community Bank: created, test batch passed, live. We go through
	// the same steps the wizard takes so the audit trail tells the real story.
	ecb := sample.ExampleCommunityBank(localDir + "/ecb")
	liveCfg := ecb.Config
	ecb.Config.TestFiling = model.TestFiling{Required: model.TestReportsRequired}
	ecb.Environment, ecb.SetupStatus = model.EnvSandbox, model.SetupDraft
	ecb.Config.Environment = model.EnvSandbox
	if _, err := svc.CreateBank(ctx, admin, ecb); err != nil {
		return nil, err
	}
	out["bank"] = ecb.ID
	if _, err := svc.UpdateBank(ctx, admin, ecb.ID, model.Bank{Config: model.BankConfig{Transport: liveCfg.Transport, Transmitter: liveCfg.Transmitter, ContactOffice: liveCfg.ContactOffice}}, 2); err != nil {
		return nil, err
	}
	if _, err := svc.UpdateBank(ctx, admin, ecb.ID, model.Bank{Config: model.BankConfig{Roles: liveCfg.Roles, Approval: liveCfg.Approval}}, 3); err != nil {
		return nil, err
	}
	if _, err := svc.TestBatch(ctx, admin, ecb.ID, 25); err != nil {
		return nil, fmt.Errorf("ecb test batch: %w", err)
	}
	if _, err := svc.PollAcks(ctx, ecb.ID); err != nil {
		return nil, fmt.Errorf("ecb poll: %w", err)
	}
	// Going live with the local simulator is refused by the rules (right), so
	// the seed sets it directly: this is the one place a production bank
	// talks to the simulator, and only `sar serve --dev` allows it.
	b, _ := svc.Store.GetBank(ctx, ecb.ID)
	if b.SetupStatus != model.SetupTestPassed {
		return nil, fmt.Errorf("ecb: expected test_passed, got %s (%d accepted)", b.SetupStatus, b.Config.TestFiling.Accepted)
	}
	if err := svc.ForceLive(ctx, admin, ecb.ID); err != nil {
		return nil, err
	}

	// C-0951: check fraud, filed and accepted.
	f951, err := svc.CreateDraft(ctx, ecb, analyst, api.CreateDraft{CaseID: "C-0951", DetectedAt: on("2026-11-20")})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, svc, ecb, f951.ID, shiftFields(sample.CaseC0951(), days)); err != nil {
		return nil, err
	}
	if _, _, err := svc.Submit(ctx, ecb, analyst, f951.ID); err != nil {
		return nil, fmt.Errorf("C-0951 submit: %w", err)
	}
	if _, err := svc.File(ctx, ecb, officer, f951.ID, "seed-0951"); err != nil {
		return nil, fmt.Errorf("C-0951 file: %w", err)
	}

	// C-0930: a filing FinCEN rejected (simulated: the narrative carries the simulator's marker).
	f930, err := svc.CreateDraft(ctx, ecb, analyst, api.CreateDraft{CaseID: "C-0930", DetectedAt: on("2026-11-25")})
	if err != nil {
		return nil, err
	}
	c930 := shiftFields(sample.CaseC0951(), days)
	n := c930["narrative.text"]
	n.Value = "Example rejected report (SIMULATE-REJECT). Two counterfeit cashier's checks were presented at the Midtown branch."
	c930["narrative.text"] = n
	if err := fill(ctx, svc, ecb, f930.ID, c930); err != nil {
		return nil, err
	}
	if _, _, err := svc.Submit(ctx, ecb, analyst, f930.ID); err != nil {
		return nil, fmt.Errorf("C-0930 submit: %w", err)
	}
	if _, err := svc.File(ctx, ecb, officer, f930.ID, "seed-0930"); err != nil {
		return nil, fmt.Errorf("C-0930 file: %w", err)
	}
	if _, err := svc.PollAcks(ctx, ecb.ID); err != nil {
		return nil, err
	}

	// C-1042: the structuring draft the walkthrough opens (15 of 17).
	f1042, err := svc.CreateDraft(ctx, ecb, analyst, api.CreateDraft{CaseID: "C-1042", DetectedAt: on("2026-12-15")})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, svc, ecb, f1042.ID, shiftFields(sample.CaseC1042(), days)); err != nil {
		return nil, err
	}
	out["draft"] = f1042.ID

	// C-0988: elder fraud, mostly unconfirmed.
	f988, err := svc.CreateDraft(ctx, ecb, analyst, api.CreateDraft{CaseID: "C-0988", DetectedAt: on("2026-11-30"), SuspectKnown: ptr(false)})
	if err != nil {
		return nil, err
	}
	if err := fill(ctx, svc, ecb, f988.ID, shiftFields(sample.CaseC0988(), days)); err != nil {
		return nil, err
	}

	// Three open cases, so an analyst's first screen (the backlog) has work in
	// it. Dates count back from today: the deadlines stay ahead on every reset.
	day := func(ago int) string { return today.AddDate(0, 0, -ago).Format("2006-01-02") }
	open, err := svc.AddCases(ctx, ecb, analyst, api.AddCasesIn{Source: "tm-alerts", FileName: "tm-alerts.csv", Cases: []api.CaseIn{
		{Values: map[string]any{"case_id": "C-1051", "subject_name": "Avery Stone", "amount": 27450.0, "scenario": "Structuring - cash below CTR", "alert_date": day(21), "date_from": day(40), "date_to": day(22), "txn_count": 8.0, "branch": "Midtown", "priority": "high"}},
		{Values: map[string]any{"case_id": "C-1056", "subject_name": "Morgan Vale", "amount": 18200.0, "scenario": "Check fraud", "alert_date": day(9), "date_from": day(16), "date_to": day(10), "txn_count": 3.0, "branch": "Decatur", "assignee": "a.rivera"}},
		{Values: map[string]any{"case_id": "C-1060", "subject_name": "Riley Marsh", "amount": 9600.0, "scenario": "Structuring - cash below CTR", "alert_date": day(2), "date_from": day(12), "date_to": day(3), "txn_count": 3.0, "branch": "Midtown"}},
	}})
	if err != nil {
		return nil, fmt.Errorf("backlog cases: %w", err)
	}
	if open.Created != 3 {
		return nil, fmt.Errorf("backlog cases: created %d of 3: %v", open.Created, open.Skipped)
	}

	// Peachtree Savings: mid-wizard, 18 of 25 test reports accepted.
	pt := sample.PeachtreeSavings(localDir + "/peachtree")
	cfg := pt.Config
	pt.Config.TestFiling = model.TestFiling{Required: model.TestReportsRequired}
	if _, err := svc.CreateBank(ctx, admin, pt); err != nil {
		return nil, err
	}
	out["bank2"] = pt.ID
	if _, err := svc.UpdateBank(ctx, admin, pt.ID, model.Bank{Config: model.BankConfig{Transport: cfg.Transport, Transmitter: cfg.Transmitter, ContactOffice: cfg.ContactOffice}}, 2); err != nil {
		return nil, err
	}
	if _, err := svc.UpdateBank(ctx, admin, pt.ID, model.Bank{Config: model.BankConfig{Roles: cfg.Roles, Approval: cfg.Approval, Webhook: cfg.Webhook}}, 3); err != nil {
		return nil, err
	}
	if _, err := svc.TestBatch(ctx, admin, pt.ID, 18); err != nil {
		return nil, fmt.Errorf("peachtree test batch: %w", err)
	}
	if _, err := svc.PollAcks(ctx, pt.ID); err != nil {
		return nil, err
	}
	return out, nil
}

func ptr[T any](v T) *T { return &v }

// fill replays sample fields through the service: agent and load values as
// unconfirmed agent writes, then the analyst confirms what the sample marks
// confirmed and types what the sample attributes to a user.
func fill(ctx context.Context, svc *api.Service, bank *model.Bank, id string, fields model.Fields) error {
	byAgent := map[string][]api.FieldWrite{}
	var byUser []api.FieldWrite
	var confirm []api.FieldWrite
	for _, f := range fields {
		if f.Path == "report.type" || f.Path == "report.detected_at" || f.Status == model.FieldMissing {
			continue
		}
		switch {
		case strings.HasPrefix(f.Source, "agent:"):
			ev := f.Evidence
			if len(ev) == 0 {
				ev = []string{"load:case-file#auto"}
			}
			byAgent[f.Source] = append(byAgent[f.Source], api.FieldWrite{Path: f.Path, Value: f.Value, Evidence: ev})
			if f.Status == model.FieldConfirmed {
				confirm = append(confirm, api.FieldWrite{Path: f.Path, Confirm: true})
			}
		case strings.HasPrefix(f.Source, "load:"):
			byAgent["agent:loader"] = append(byAgent["agent:loader"], api.FieldWrite{Path: f.Path, Value: f.Value, Evidence: []string{f.Source}})
			if f.Status == model.FieldConfirmed {
				confirm = append(confirm, api.FieldWrite{Path: f.Path, Confirm: true})
			}
		default:
			byUser = append(byUser, api.FieldWrite{Path: f.Path, Value: f.Value, Evidence: f.Evidence})
		}
	}
	for agent, w := range byAgent {
		if _, err := svc.FillFields(ctx, bank, api.Actor{ID: agent, Roles: []string{"agent"}}, id, w); err != nil {
			return fmt.Errorf("%s: %w", agent, err)
		}
	}
	analyst := api.Actor{ID: "user:a.rivera", Roles: []string{"analyst"}}
	if len(byUser) > 0 {
		if _, err := svc.FillFields(ctx, bank, analyst, id, byUser); err != nil {
			return err
		}
	}
	if len(confirm) > 0 {
		if _, err := svc.FillFields(ctx, bank, analyst, id, confirm); err != nil {
			return err
		}
	}
	_ = time.Now
	return nil
}
