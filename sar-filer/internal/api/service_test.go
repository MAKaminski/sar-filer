package api

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/db"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/sample"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/secrets"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
)

// These tests need Postgres: set TEST_DATABASE_URL (a scratch database; the
// public schema is dropped and recreated at the start of each test).
func testService(t *testing.T) (*Service, context.Context) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `drop schema public cascade; create schema public`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	svc := NewService(store.New(pool), secrets.Default())
	svc.AllowLocalInProduction = true
	return svc, ctx
}

var (
	admin   = Actor{ID: "user:j.ortiz", Roles: []string{"admin"}}
	analyst = Actor{ID: "user:a.rivera", Roles: []string{"analyst"}}
	officer = Actor{ID: "user:m.chen", Roles: []string{"officer"}}
	agent   = Actor{ID: "agent:kyc-discovery", Roles: []string{"agent"}}
)

func liveBank(t *testing.T, svc *Service, ctx context.Context) *model.Bank {
	t.Helper()
	b := sample.ExampleCommunityBank(t.TempDir())
	if _, err := svc.CreateBank(ctx, admin, b); err != nil {
		t.Fatal(err)
	}
	cfg := sample.ExampleCommunityBank("").Config
	if _, err := svc.UpdateBank(ctx, admin, b.ID, model.Bank{Config: model.BankConfig{Roles: cfg.Roles, Approval: cfg.Approval}}, 3); err != nil {
		t.Fatal(err)
	}
	if err := svc.ForceLive(ctx, admin, b.ID); err != nil {
		t.Fatal(err)
	}
	b, _ = svc.Store.GetBank(ctx, b.ID)
	return b
}

func TestAppendOnlyEvents(t *testing.T) {
	svc, ctx := testService(t)
	b := liveBank(t, svc, ctx)
	err := svc.Store.Tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `delete from filing_event where bank_id=$1`, b.ID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("delete must fail with the append-only error, got %v", err)
	}
	err = svc.Store.Tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `update filing_event set actor='x' where bank_id=$1`, b.ID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Fatalf("update must fail with the append-only error, got %v", err)
	}
	rep, err := svc.Store.VerifyChain(ctx, b.ID)
	if err != nil || !rep.Valid || rep.Events < 2 {
		t.Fatalf("chain should verify: %+v %v", rep, err)
	}
}

func TestChainDetectsTampering(t *testing.T) {
	svc, ctx := testService(t)
	b := liveBank(t, svc, ctx)
	// Bypass the trigger as a superuser would have to: disable it, change a row, re-enable.
	err := svc.Store.Tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `alter table filing_event disable trigger filing_event_no_update_delete`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update filing_event set detail = detail || '{"tampered":true}' where id = (select min(id) from filing_event where bank_id=$1)`, b.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `alter table filing_event enable trigger filing_event_no_update_delete`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := svc.Store.VerifyChain(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Valid || rep.BrokeAt == 0 {
		t.Fatalf("tampering must break the chain: %+v", rep)
	}
}

func TestReadinessOnSampleCase(t *testing.T) {
	rd := rules.Check(sample.CaseC1042())
	if rd.Required != 17 || rd.Confirmed != 15 || rd.Ready {
		t.Fatalf("want 15 of 17 not ready, got %+v", rd)
	}
	if len(rd.Issues) != 2 {
		t.Fatalf("want the 2 issues of the blueprint (DOB missing, amount to confirm), got %+v", rd.Issues)
	}
}

func TestAgentWritesNeedEvidenceAndCannotConfirm(t *testing.T) {
	svc, ctx := testService(t)
	b := liveBank(t, svc, ctx)
	f, err := svc.CreateDraft(ctx, b, analyst, CreateDraft{CaseID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.FillFields(ctx, b, agent, f.ID, []FieldWrite{{Path: "subjects[0].dob", Value: "1984-06-02"}}); err == nil {
		t.Fatal("agent write without evidence must fail")
	}
	if _, err := svc.FillFields(ctx, b, agent, f.ID, []FieldWrite{{Path: "nope.path", Value: "x", Evidence: []string{"e"}}}); err == nil {
		t.Fatal("unknown path must fail")
	}
	out, err := svc.FillFields(ctx, b, agent, f.ID, []FieldWrite{{Path: "subjects[0].dob", Value: "1984-06-02", Evidence: []string{"load:kyc.csv#row=1"}}})
	if err != nil {
		t.Fatal(err)
	}
	if out.Fields["subjects[0].dob"].Status != model.FieldUnconfirmed {
		t.Fatal("agent values start unconfirmed")
	}
	if _, err := svc.FillFields(ctx, b, agent, f.ID, []FieldWrite{{Path: "subjects[0].dob", Confirm: true}}); err == nil {
		t.Fatal("agents cannot confirm")
	}
	out, err = svc.FillFields(ctx, b, analyst, f.ID, []FieldWrite{{Path: "subjects[0].dob", Confirm: true}})
	if err != nil || out.Fields["subjects[0].dob"].Status != model.FieldConfirmed {
		t.Fatalf("analyst confirm: %v", err)
	}
}

func fullDraft(t *testing.T, svc *Service, ctx context.Context, b *model.Bank, who Actor) *model.Filing {
	t.Helper()
	f, err := svc.CreateDraft(ctx, b, who, CreateDraft{CaseID: "C-1042", DetectedAt: "2026-12-15"})
	if err != nil {
		t.Fatal(err)
	}
	var writes []FieldWrite
	for _, fl := range sample.Complete(sample.CaseC1042()) {
		if fl.Path == "report.type" || fl.Path == "report.detected_at" {
			continue
		}
		writes = append(writes, FieldWrite{Path: fl.Path, Value: fl.Value, Confirm: true})
	}
	if _, err := svc.FillFields(ctx, b, who, f.ID, writes); err != nil {
		t.Fatal(err)
	}
	f, rd, err := svc.Submit(ctx, b, who, f.ID)
	if err != nil {
		t.Fatalf("submit: %v %+v", err, rd.Issues)
	}
	if f.Status != model.StatusReady || len(f.XML) == 0 || len(f.XMLSHA256) != 64 || !strings.HasPrefix(f.FileName, "SARXST.") {
		t.Fatalf("not frozen: %+v", f)
	}
	return f
}

func TestFourEyesAndIdempotentFiling(t *testing.T) {
	svc, ctx := testService(t)
	b := liveBank(t, svc, ctx)
	// m.chen prepares and tries to approve: refused by the four-eyes rule.
	f := fullDraft(t, svc, ctx, b, Actor{ID: "user:m.chen", Roles: []string{"analyst", "officer"}})
	if _, err := svc.File(ctx, b, officer, f.ID, "k1"); err == nil || !strings.Contains(err.Error(), "four-eyes") {
		t.Fatalf("preparer must not approve: %v", err)
	}
	// a.rivera prepares, m.chen approves: sent once, second click returns the same filing.
	f = fullDraft(t, svc, ctx, b, analyst)
	if _, err := svc.File(ctx, b, analyst, f.ID, "k2"); err == nil {
		t.Fatal("analyst cannot file")
	}
	res, err := svc.File(ctx, b, officer, f.ID, "k2")
	if err != nil {
		t.Fatal(err)
	}
	if res.Filing.Status != model.StatusTransmitted || res.Already {
		t.Fatalf("first click: %+v", res)
	}
	res2, err := svc.File(ctx, b, officer, f.ID, "k2")
	if err != nil || !res2.Already || res2.Filing.ID != f.ID {
		t.Fatalf("second click must be a no-op returning the same filing: %+v %v", res2, err)
	}
	evs, _ := svc.Store.ListEvents(ctx, store.EventFilter{BankID: b.ID, FilingID: f.ID})
	sent := 0
	for _, e := range evs {
		if e.Action == model.EvFileSent {
			sent++
		}
	}
	if sent != 1 {
		t.Fatalf("file.transmitted must be recorded once, got %d", sent)
	}
	// Receipt arrives: BSA ID posted, status accepted.
	acks, err := svc.PollAcks(ctx, b.ID)
	if err != nil || len(acks) != 1 || !acks[0].Accepted {
		t.Fatalf("poll: %v %+v", err, acks)
	}
	got, _ := svc.Store.GetFiling(ctx, f.ID)
	if got.Status != model.StatusAccepted || len(got.BSAID) != 14 {
		t.Fatalf("want accepted with BSA ID, got %s %q", got.Status, got.BSAID)
	}
	rep, _ := svc.Store.VerifyChain(ctx, b.ID)
	if !rep.Valid {
		t.Fatalf("chain: %+v", rep)
	}
}

func TestWizardReachesTestPassedAndRefusesEarlyGoLive(t *testing.T) {
	svc, ctx := testService(t)
	pt := sample.PeachtreeSavings(t.TempDir())
	pt.Config.TestFiling = model.TestFiling{Required: model.TestReportsRequired}
	cfg := sample.PeachtreeSavings("").Config
	if _, err := svc.CreateBank(ctx, admin, pt); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateBank(ctx, admin, pt.ID, model.Bank{Config: model.BankConfig{Roles: cfg.Roles, Approval: cfg.Approval}}, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GoLive(ctx, admin, pt.ID); err == nil {
		t.Fatal("go-live before 25 accepted test reports must be refused")
	}
	if _, err := svc.TestBatch(ctx, admin, pt.ID, 18); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PollAcks(ctx, pt.ID); err != nil {
		t.Fatal(err)
	}
	b, _ := svc.Store.GetBank(ctx, pt.ID)
	if b.Config.TestFiling.Accepted != 18 || b.SetupStatus != model.SetupDraft {
		t.Fatalf("after 18: %+v %s", b.Config.TestFiling, b.SetupStatus)
	}
	if _, err := svc.TestBatch(ctx, admin, pt.ID, 0); err != nil { // the remaining 7
		t.Fatal(err)
	}
	if _, err := svc.PollAcks(ctx, pt.ID); err != nil {
		t.Fatal(err)
	}
	b, _ = svc.Store.GetBank(ctx, pt.ID)
	if b.Config.TestFiling.Accepted != 25 || b.SetupStatus != model.SetupTestPassed {
		t.Fatalf("after 25: %+v %s", b.Config.TestFiling, b.SetupStatus)
	}
	// Still refused: the local simulator is not a production transport.
	if _, err := svc.GoLive(ctx, admin, pt.ID); err == nil || !strings.Contains(err.Error(), "transport") {
		t.Fatalf("go-live on sandbox_local must be refused: %v", err)
	}
	tr := cfg.Transport
	tr.Mode, tr.Host, tr.HostKey = "sftp", "sdtm.example.test", "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGq8z1xJ5G3b5Q6l3lQ1y3Qn7r0o2kqk7VvI6XxYbQ1v test"
	if _, err := svc.UpdateBank(ctx, admin, pt.ID, model.Bank{Config: model.BankConfig{Transport: tr}}, 2); err != nil {
		t.Fatal(err)
	}
	live, err := svc.GoLive(ctx, admin, pt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if live.Environment != model.EnvProduction || live.SetupStatus != model.SetupLive || live.Config.TCC() != model.TCCProduction {
		t.Fatalf("live: %+v", live)
	}
	y, _ := ConfigYAML(live)
	if !strings.Contains(string(y), "environment: production") || !strings.Contains(string(y), "ssh_key: secret://peachtree/sdtm_key") {
		t.Fatalf("yaml:\n%s", y)
	}
	_ = time.Now
}
