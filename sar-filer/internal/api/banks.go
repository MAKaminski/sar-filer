package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/sample"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/sarxml"
)

// CreateBank is wizard step 1. A new bank starts in sandbox with status draft.
func (s *Service) CreateBank(ctx context.Context, who Actor, b *model.Bank) (*model.Bank, error) {
	if !who.Has("admin") {
		return nil, forbidden("only an admin can add a bank")
	}
	if strings.TrimSpace(b.LegalName) == "" || strings.TrimSpace(b.TIN) == "" {
		return nil, bad("legal_name and tin are required")
	}
	b.Environment, b.SetupStatus = model.EnvSandbox, model.SetupDraft
	b.Config.Version = 1
	b.Config.Environment = model.EnvSandbox
	if b.Config.FilingInstitution.LegalName == "" {
		b.Config.FilingInstitution = model.Institution{LegalName: b.LegalName, TIN: b.TIN, Regulator: b.Regulator, RSSDID: b.RSSDID, Country: "US"}
	}
	if b.Config.TestFiling.Required == 0 {
		b.Config.TestFiling.Required = model.TestReportsRequired
	}
	if b.Config.Transport.Port == 0 && b.Config.Transport.Mode == "sftp" {
		b.Config.Transport.Port = 10122
	}
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		if err := s.Store.CreateBank(ctx, tx, b); err != nil {
			return err
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: b.ID, Actor: who.ID, Action: model.EvBankCreated, Detail: detail("legal_name", b.LegalName, "regulator", b.Regulator, "step", 1)})
	})
	return b, err
}

// UpdateBank saves a wizard step (2 FinCEN access, 3 people). Environment and
// setup_status cannot be changed here; GoLive and the test batch own them.
func (s *Service) UpdateBank(ctx context.Context, who Actor, id string, patch model.Bank, step int) (*model.Bank, error) {
	if !who.Has("admin") {
		return nil, forbidden("only an admin can change a bank")
	}
	var out *model.Bank
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		b, err := s.Store.GetBankTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if patch.LegalName != "" {
			b.LegalName = patch.LegalName
		}
		if patch.TIN != "" {
			b.TIN = patch.TIN
		}
		if patch.Regulator != "" {
			b.Regulator = patch.Regulator
		}
		if patch.RSSDID != "" {
			b.RSSDID = patch.RSSDID
		}
		c := &b.Config
		p := patch.Config
		if p.FilingInstitution.LegalName != "" {
			c.FilingInstitution = p.FilingInstitution
		}
		if p.ContactOffice.Name != "" || p.ContactOffice.Phone != "" {
			c.ContactOffice = p.ContactOffice
		}
		if p.Transmitter != "" {
			c.Transmitter = p.Transmitter
		}
		if p.Vendor != nil {
			c.Vendor = p.Vendor
		}
		if p.Transport.Mode != "" {
			if p.Transport.Mode == "sandbox_local" && b.Environment == model.EnvProduction {
				return bad("sandbox_local transport is for sandbox banks only")
			}
			if p.Transport.Mode == "sftp" && p.Transport.Port == 0 {
				p.Transport.Port = 10122
			}
			c.Transport = p.Transport
		}
		if p.Approval.Approvers != nil {
			c.Approval = p.Approval
		}
		if p.Roles.Officers != nil || p.Roles.Analysts != nil || p.Roles.Admins != nil {
			c.Roles = p.Roles
		}
		if p.Webhook.URL != "" || p.Webhook.Secret != "" {
			c.Webhook = p.Webhook
		}
		c.Environment = b.Environment
		if err := s.Store.UpdateBank(ctx, tx, b); err != nil {
			return err
		}
		out = b
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: b.ID, Actor: who.ID, Action: model.EvBankUpdated, Detail: detail("step", step, "transport", c.Transport.Mode, "transmitter", c.Transmitter, "officers", len(c.Roles.Officers), "analysts", len(c.Roles.Analysts))})
	})
	return out, err
}

// TestBatch is wizard step 4: send fake reports to FinCEN's test system
// (transmitter code TBSATEST). Acknowledgments arrive through PollAcks.
func (s *Service) TestBatch(ctx context.Context, who Actor, id string, count int) (*model.Bank, error) {
	if !who.Has("admin") {
		return nil, forbidden("only an admin can send a test batch")
	}
	bank, err := s.Store.GetBank(ctx, id)
	if err != nil {
		return nil, err
	}
	if bank.Environment != model.EnvSandbox {
		return nil, conflict("test batches only run against the sandbox")
	}
	if bank.Config.Transport.Mode == "manual_upload" {
		return nil, conflict("test filing needs SFTP (or the local simulator); with manual upload the bank tests on BSA E-Filing directly")
	}
	tr, err := s.Transport(bank.Config)
	if err != nil {
		return nil, err
	}
	if count <= 0 {
		count = bank.Config.TestFiling.Required - bank.Config.TestFiling.Sent
	}
	if count <= 0 {
		return bank, nil
	}
	cases := []model.Fields{sample.Complete(sample.CaseC1042()), sample.Complete(sample.CaseC0951()), sample.Complete(sample.CaseC0988())}
	base := s.Now()
	sent := 0
	for i := 0; i < count; i++ {
		f := &model.Filing{CaseID: fmt.Sprintf("TEST-%02d", bank.Config.TestFiling.Sent+i+1), Type: "initial", Fields: cases[i%len(cases)]}
		ts := base.Add(time.Duration(i) * time.Second)
		built, err := sarxml.Build(bank, f, ts)
		if err != nil {
			return nil, fmt.Errorf("build test report %d: %w", i+1, err)
		}
		name := strings.Replace(built.FileName, ".xml", fmt.Sprintf(".TEST%02d.xml", bank.Config.TestFiling.Sent+i+1), 1)
		if _, err := tr.Send(ctx, name, built.XML); err != nil {
			return nil, fmt.Errorf("send test report %d: %w", i+1, err)
		}
		sent++
	}
	var out *model.Bank
	err = s.Store.Tx(ctx, func(tx pgx.Tx) error {
		b, err := s.Store.GetBankTx(ctx, tx, id)
		if err != nil {
			return err
		}
		b.Config.TestFiling.Sent += sent
		if err := s.Store.UpdateBank(ctx, tx, b); err != nil {
			return err
		}
		out = b
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: b.ID, Actor: who.ID, Action: model.EvBankTestSent, Detail: detail("count", sent, "total_sent", b.Config.TestFiling.Sent, "tcc", model.TCCSandbox)})
	})
	return out, err
}

func (s *Service) countTestResults(ctx context.Context, bankID string, accepted, rejected int) error {
	return s.Store.Tx(ctx, func(tx pgx.Tx) error {
		b, err := s.Store.GetBankTx(ctx, tx, bankID)
		if err != nil {
			return err
		}
		b.Config.TestFiling.Accepted += accepted
		b.Config.TestFiling.Rejected += rejected
		passedNow := b.SetupStatus == model.SetupDraft && b.Config.TestFiling.Accepted >= b.Config.TestFiling.Required
		if passedNow {
			b.SetupStatus = model.SetupTestPassed
		}
		if err := s.Store.UpdateBank(ctx, tx, b); err != nil {
			return err
		}
		if passedNow {
			return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: b.ID, Actor: "system", Action: model.EvBankTestPassed, Detail: detail("accepted", b.Config.TestFiling.Accepted, "required", b.Config.TestFiling.Required)})
		}
		return nil
	})
}

// GoLive is wizard step 5: production transmitter code, recorded as bank.live.
func (s *Service) GoLive(ctx context.Context, who Actor, id string) (*model.Bank, error) {
	if !who.Has("admin") {
		return nil, forbidden("only an admin can take a bank live")
	}
	var out *model.Bank
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		b, err := s.Store.GetBankTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if b.SetupStatus == model.SetupLive {
			out = b
			return nil
		}
		if b.SetupStatus != model.SetupTestPassed {
			return conflict("%d of %d test reports accepted; %d or more must pass before go-live", b.Config.TestFiling.Accepted, b.Config.TestFiling.Required, b.Config.TestFiling.Required)
		}
		if b.Config.Transport.Mode == "sandbox_local" {
			return conflict("switch transport to sftp or manual_upload before going live")
		}
		if len(b.Config.Roles.Officers) == 0 {
			return conflict("add at least one BSA officer before going live")
		}
		b.Environment, b.Config.Environment, b.SetupStatus = model.EnvProduction, model.EnvProduction, model.SetupLive
		if err := s.Store.UpdateBank(ctx, tx, b); err != nil {
			return err
		}
		out = b
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: b.ID, Actor: who.ID, Action: model.EvBankLive, Detail: detail("tcc", model.TCCProduction, "transport", b.Config.Transport.Mode)})
	})
	return out, err
}

// ConfigYAML exports what the wizard wrote, for review or version control.
func ConfigYAML(b *model.Bank) ([]byte, error) {
	head := fmt.Sprintf("# exported from bank %q (written by the Add bank wizard)\n# transmitter code by environment: %s (sandbox), %s (production)\n", b.LegalName, model.TCCSandbox, model.TCCProduction)
	body, err := yaml.Marshal(b.Config)
	if err != nil {
		return nil, err
	}
	return append([]byte(head), body...), nil
}

// ConfigFromYAML parses a config file for `sar bank add --from`.
func ConfigFromYAML(b []byte) (model.BankConfig, error) {
	var c model.BankConfig
	err := yaml.Unmarshal(b, &c)
	return c, err
}

// ForceLive marks a bank live without the transport check. Only the seed uses
// it, so the demo tenant can be "production" while talking to the local
// simulator; `sar serve --dev` is what allows that combination at run time.
func (s *Service) ForceLive(ctx context.Context, who Actor, id string) error {
	return s.Store.Tx(ctx, func(tx pgx.Tx) error {
		b, err := s.Store.GetBankTx(ctx, tx, id)
		if err != nil {
			return err
		}
		b.Environment, b.Config.Environment, b.SetupStatus = model.EnvProduction, model.EnvProduction, model.SetupLive
		if err := s.Store.UpdateBank(ctx, tx, b); err != nil {
			return err
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: b.ID, Actor: who.ID, Action: model.EvBankLive, Detail: detail("tcc", model.TCCProduction, "transport", b.Config.Transport.Mode, "seed", true)})
	})
}
