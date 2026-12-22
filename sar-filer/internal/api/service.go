// Package api holds the filing service (the rules of the product) and the
// HTTP server that exposes it. UI, CLI and the MCP tool all call the HTTP
// routes; nothing bypasses the service.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/sarxml"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/secrets"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/transport"
)

// Service is the one place the product's rules live.
type Service struct {
	Store   *store.Store
	Secrets secrets.Store
	Now     func() time.Time
	// Transport lets tests swap the transport; the default is transport.For(config).
	Transport func(cfg model.BankConfig) (transport.Transport, error)
	// AllowLocalInProduction is set by `sar serve --dev` only.
	AllowLocalInProduction bool
	// DemoRoot turns on the public demo (see transport.Options.DemoRoot).
	DemoRoot string
	Webhook  func(ctx context.Context, bank *model.Bank, f *model.Filing, event string)
}

func NewService(st *store.Store, sec secrets.Store) *Service {
	s := &Service{Store: st, Secrets: sec, Now: func() time.Time { return time.Now().UTC() }}
	s.Transport = func(cfg model.BankConfig) (transport.Transport, error) {
		return transport.For(cfg, sec, transport.Options{AllowLocalInProduction: s.AllowLocalInProduction, DemoRoot: s.DemoRoot})
	}
	return s
}

// Actor is who is acting: "user:a.rivera", "agent:kyc-discovery" or "system".
type Actor struct {
	ID    string   // user:a.rivera
	Roles []string // analyst | officer | admin | agent
}

func (a Actor) Has(role string) bool {
	for _, r := range a.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// UserError is a 4xx: the caller did something wrong.
type UserError struct {
	Code int
	Msg  string
}

func (e *UserError) Error() string { return e.Msg }
func bad(msg string, args ...any) error {
	return &UserError{Code: 400, Msg: fmt.Sprintf(msg, args...)}
}
func forbidden(msg string, args ...any) error {
	return &UserError{Code: 403, Msg: fmt.Sprintf(msg, args...)}
}
func conflict(msg string, args ...any) error {
	return &UserError{Code: 409, Msg: fmt.Sprintf(msg, args...)}
}

func detail(kv ...any) map[string]any {
	m := map[string]any{}
	for i := 0; i+1 < len(kv); i += 2 {
		m[fmt.Sprint(kv[i])] = kv[i+1]
	}
	return m
}

// ---------- drafts ----------

type CreateDraft struct {
	CaseID     string `json:"case_id"`
	Type       string `json:"type"`
	PriorBSAID string `json:"prior_bsa_id"`
	DetectedAt string `json:"detected_at"` // YYYY-MM-DD; default today
	// SuspectKnown decides the 30 or 60 day deadline (31 CFR 1020.320(b)(3)).
	SuspectKnown *bool `json:"suspect_known"`
}

func (s *Service) CreateDraft(ctx context.Context, bank *model.Bank, who Actor, in CreateDraft) (*model.Filing, error) {
	if strings.TrimSpace(in.CaseID) == "" {
		return nil, bad("case_id is required")
	}
	var f *model.Filing
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		c, err := s.Store.GetCaseByCaseIDTx(ctx, tx, bank.ID, in.CaseID)
		if errors.Is(err, store.ErrNotFound) {
			c = &model.Case{BankID: bank.ID, CaseID: in.CaseID, Source: "manual", Status: model.CaseOpen, Priority: "normal", SuspectKnown: true, Data: map[string]any{}}
			if err := s.Store.InsertCase(ctx, tx, c); err != nil {
				return err
			}
			if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseCreated, Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "source", c.Source)}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		f, err = s.createDraftTx(ctx, tx, bank, who, c, in, nil)
		return err
	})
	return f, err
}

// createDraftTx creates a filing for a case inside tx. prefill holds SAR field
// values from the case's intake; they land unconfirmed, sourced to the import.
func (s *Service) createDraftTx(ctx context.Context, tx pgx.Tx, bank *model.Bank, who Actor, c *model.Case, in CreateDraft, prefill map[string]any) (*model.Filing, error) {
	if in.Type == "" {
		in.Type = "initial"
	}
	if in.Type != "initial" && in.Type != "correct" && in.Type != "continuing" {
		return nil, bad("type must be initial, correct or continuing")
	}
	if in.Type != "initial" && len(strings.ReplaceAll(in.PriorBSAID, " ", "")) != 14 {
		return nil, bad("prior_bsa_id (14 digits) is required for a %s report", in.Type)
	}
	if c.Status == model.CaseNoSAR || c.Status == model.CaseNoSARReview {
		return nil, conflict("case %s is %s; reopen it before starting a SAR", c.CaseID, strings.ReplaceAll(c.Status, "_", " "))
	}
	detected := s.Now()
	detectedBy := who.ID
	detectedStatus := model.FieldConfirmed
	switch {
	case in.DetectedAt != "":
		d, err := time.Parse("2006-01-02", in.DetectedAt)
		if err != nil {
			return nil, bad("detected_at must be YYYY-MM-DD")
		}
		detected = d
	case c.DetectedAt != nil:
		detected = *c.DetectedAt
		if !c.DetectionConfirmed {
			detectedBy, detectedStatus = "import:"+strings.TrimPrefix(c.Source, "import:"), model.FieldUnconfirmed
		}
	}
	suspect := c.SuspectKnown
	if in.SuspectKnown != nil {
		suspect = *in.SuspectKnown
	}
	due := rules.DueDate(detected, suspect)
	if in.Type == "continuing" {
		// Continuing activity: file within 120 days of the prior SAR (30-day review window after 90 days).
		due = s.Now().AddDate(0, 0, 30)
		if c.ReviewDueAt != nil {
			due = c.ReviewDueAt.AddDate(0, 0, 30)
		}
	}
	now := s.Now()
	f := &model.Filing{BankID: bank.ID, CaseID: c.CaseID, CaseRef: c.ID, Type: in.Type, PriorBSAID: in.PriorBSAID, Status: model.StatusDraft, DueAt: &due,
		Fields: model.Fields{
			"report.type":        {Path: "report.type", Value: in.Type, Source: "config", Status: model.FieldConfirmed, SetAt: now},
			"report.detected_at": {Path: "report.detected_at", Value: detected.Format("2006-01-02"), Source: detectedBy, Status: detectedStatus, SetAt: now, Evidence: []string{}},
		}}
	if in.PriorBSAID != "" {
		f.Fields["report.prior_bsa_id"] = model.Field{Path: "report.prior_bsa_id", Value: in.PriorBSAID, Source: who.ID, Status: model.FieldConfirmed, SetAt: now}
	}
	var prefilled []string
	src := "import:" + strings.TrimPrefix(c.Source, "import:")
	if c.Source == "manual" {
		src = "case:" + c.CaseID
	}
	evidence := []string{fmt.Sprintf("case:%s#%s", c.CaseID, c.Source)}
	if row, ok := c.Data["row"]; ok {
		evidence = []string{fmt.Sprintf("case:%s#%s row %v", c.CaseID, c.Source, row)}
	}
	for path, v := range prefill {
		spec, ok := rules.Lookup(path)
		if !ok {
			continue
		}
		clean, err := rules.ValidateValue(spec, v)
		if err != nil {
			continue
		}
		f.Fields[path] = model.Field{Path: path, Value: clean, Source: src, Evidence: evidence, Status: model.FieldUnconfirmed, SetAt: now}
		prefilled = append(prefilled, path)
	}
	sort.Strings(prefilled)
	if err := s.Store.CreateFiling(ctx, tx, f); err != nil {
		return nil, err
	}
	if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvDraftCreated,
		Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "type", in.Type, "due_at", due.Format(time.RFC3339))}); err != nil {
		return nil, err
	}
	if len(prefilled) > 0 {
		vals := map[string]any{}
		for _, p := range prefilled {
			vals[p] = f.Fields[p].Value
		}
		if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: src, Action: model.EvFieldSet,
			Detail: detail("paths", prefilled, "values", vals, "evidence", evidence, "from_case", c.CaseID)}); err != nil {
			return nil, err
		}
	}
	c.Status, c.DueAt = model.CaseSAR, &due
	if err := s.Store.UpdateCase(ctx, tx, c); err != nil {
		return nil, err
	}
	return f, s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvCaseSARStarted,
		Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "type", in.Type, "prefilled", len(prefilled))})
}

// FieldWrite is one PATCH item from an agent or a person.
type FieldWrite struct {
	Path     string   `json:"path"`
	Value    any      `json:"value,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	Confirm  bool     `json:"confirm,omitempty"` // confirm the existing value (value may be omitted)
}

// FillFields sets or confirms fields. Agents may only set (unconfirmed, with
// evidence); people may set and confirm. Unknown paths are rejected.
func (s *Service) FillFields(ctx context.Context, bank *model.Bank, who Actor, filingID string, writes []FieldWrite) (*model.Filing, error) {
	if len(writes) == 0 {
		return nil, bad("no fields")
	}
	isAgent := strings.HasPrefix(who.ID, "agent:")
	var out *model.Filing
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		f, err := s.Store.GetFilingTx(ctx, tx, filingID)
		if err != nil {
			return err
		}
		if f.BankID != bank.ID {
			return store.ErrNotFound
		}
		if f.Status != model.StatusDraft {
			return conflict("draft is %s; fields are frozen", f.Status)
		}
		now := s.Now()
		var set, confirmed []string
		for _, w := range writes {
			spec, ok := rules.Lookup(w.Path)
			if !ok {
				return bad("unknown field path %q", w.Path)
			}
			cur, exists := f.Fields[w.Path]
			if w.Confirm && w.Value == nil {
				if isAgent {
					return forbidden("agents cannot confirm fields; a person must")
				}
				if !exists || cur.Status == model.FieldMissing {
					return bad("%s has no value to confirm", w.Path)
				}
				cur.Status = model.FieldConfirmed
				cur.SetAt = now
				f.Fields[w.Path] = cur
				confirmed = append(confirmed, w.Path)
				continue
			}
			if w.Value == nil {
				return bad("%s: value is required", w.Path)
			}
			v, err := rules.ValidateValue(spec, w.Value)
			if err != nil {
				return bad("%s", err.Error())
			}
			if isAgent && len(w.Evidence) == 0 {
				return bad("%s: every agent write needs evidence", w.Path)
			}
			status := model.FieldUnconfirmed
			if !isAgent && w.Confirm {
				status = model.FieldConfirmed
			}
			if !isAgent && !w.Confirm {
				// A person's own entry counts as confirmed: they typed it.
				status = model.FieldConfirmed
			}
			ev := w.Evidence
			if ev == nil {
				ev = []string{}
			}
			f.Fields[w.Path] = model.Field{Path: w.Path, Value: v, Source: who.ID, Evidence: ev, Status: status, SetAt: now}
			set = append(set, w.Path)
			if status == model.FieldConfirmed {
				confirmed = append(confirmed, w.Path)
			}
		}
		if err := s.Store.UpdateFiling(ctx, tx, f); err != nil {
			return err
		}
		if len(set) > 0 {
			d := detail("paths", set)
			vals := map[string]any{}
			evs := map[string]any{}
			for _, p := range set {
				vals[p] = f.Fields[p].Value
				evs[p] = f.Fields[p].Evidence
			}
			d["values"] = vals
			d["evidence"] = evs
			if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvFieldSet, Detail: d}); err != nil {
				return err
			}
		}
		if len(confirmed) > 0 && !isAgent {
			if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvFieldConfirmed, Detail: detail("paths", confirmed)}); err != nil {
				return err
			}
		}
		out = f
		return nil
	})
	return out, err
}

// AddLoad records an uploaded CSV/JSON as evidence (kept by hash; the bytes
// are stored under the bank's evidence directory by the HTTP layer).
func (s *Service) AddLoad(ctx context.Context, bank *model.Bank, who Actor, filingID, fileName string, body []byte) (string, error) {
	sum := sha256.Sum256(body)
	ref := fmt.Sprintf("load:%s", fileName)
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		f, err := s.Store.GetFilingTx(ctx, tx, filingID)
		if err != nil {
			return err
		}
		if f.BankID != bank.ID {
			return store.ErrNotFound
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvLoadAdded,
			Detail: detail("file", fileName, "bytes", len(body), "sha256", hex.EncodeToString(sum[:]), "ref", ref)})
	})
	return ref, err
}

// Submit runs the readiness rules, builds the XML, validates it against
// FinCEN's schema and freezes the draft with its hash. Status draft -> ready.
func (s *Service) Submit(ctx context.Context, bank *model.Bank, who Actor, filingID string) (*model.Filing, *rules.Readiness, error) {
	var out *model.Filing
	var rd rules.Readiness
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		f, err := s.Store.GetFilingTx(ctx, tx, filingID)
		if err != nil {
			return err
		}
		if f.BankID != bank.ID {
			return store.ErrNotFound
		}
		if f.Status != model.StatusDraft {
			return conflict("draft is already %s", f.Status)
		}
		rd = rules.Check(f.Fields)
		if !rd.Ready {
			return &UserError{Code: 422, Msg: fmt.Sprintf("not ready: %d issue(s)", len(rd.Issues))}
		}
		// The file name carries a one-second timestamp; two submits in the
		// same second would collide, so step forward until the name is free.
		now := s.Now()
		var built *sarxml.Built
		for i := 0; i < 60; i++ {
			built, err = sarxml.Build(bank, f, now.Add(time.Duration(i)*time.Second))
			if err != nil {
				return &UserError{Code: 422, Msg: "FinCEN schema check failed: " + err.Error()}
			}
			taken, err := s.Store.FileNameTaken(ctx, tx, bank.ID, built.FileName)
			if err != nil {
				return err
			}
			if !taken {
				break
			}
		}
		f.XML, f.XMLSHA256, f.FileName, f.Status = built.XML, built.SHA256, built.FileName, model.StatusReady
		if err := s.Store.UpdateFiling(ctx, tx, f); err != nil {
			return err
		}
		out = f
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvDraftReady,
			Detail: detail("xml_sha256", built.SHA256, "file_name", built.FileName, "schema", "ok", "required", rd.Required, "confirmed", rd.Confirmed)})
	})
	return out, &rd, err
}

// Return sends a ready draft back to the analyst. The frozen file is dropped.
func (s *Service) Return(ctx context.Context, bank *model.Bank, who Actor, filingID, note string) (*model.Filing, error) {
	var out *model.Filing
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		f, err := s.Store.GetFilingTx(ctx, tx, filingID)
		if err != nil {
			return err
		}
		if f.BankID != bank.ID {
			return store.ErrNotFound
		}
		if f.Status != model.StatusReady {
			return conflict("only a ready draft can be returned (status %s)", f.Status)
		}
		f.Status, f.XML, f.XMLSHA256, f.FileName = model.StatusDraft, nil, "", ""
		if err := s.Store.UpdateFiling(ctx, tx, f); err != nil {
			return err
		}
		out = f
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvDraftReturned, Detail: detail("note", note)})
	})
	return out, err
}

// FileResult is what the File button returns.
type FileResult struct {
	Filing     *model.Filing   `json:"filing"`
	Sent       *transport.Sent `json:"sent"`
	Already    bool            `json:"already"` // idempotent repeat
	Download   bool            `json:"download"`
	ApprovedBy string          `json:"approved_by"`
}

// File approves and transmits. Rules: officer role; approver must differ from
// the preparer (four eyes); idempotent, so a second click returns the same
// filing. The approval is recorded before the send so a failed send still
// shows who approved it.
func (s *Service) File(ctx context.Context, bank *model.Bank, who Actor, filingID, idemKey string) (*FileResult, error) {
	if !who.Has("officer") {
		return nil, forbidden("only a BSA officer can file")
	}
	res := &FileResult{}
	var tr transport.Transport
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		f, err := s.Store.GetFilingTx(ctx, tx, filingID)
		if err != nil {
			return err
		}
		if f.BankID != bank.ID {
			return store.ErrNotFound
		}
		switch f.Status {
		case model.StatusApproved, model.StatusTransmitted, model.StatusAccepted, model.StatusRejected:
			res.Filing, res.Already = f, true
			res.Download = bank.Config.Transport.Mode == "manual_upload"
			return nil
		case model.StatusReady:
		default:
			return conflict("draft is %s; submit it for approval first", f.Status)
		}
		if bank.SetupStatus != model.SetupLive && bank.Environment == model.EnvProduction {
			return conflict("bank is not live")
		}
		actors, err := s.Store.Actors(ctx, f.ID)
		if err != nil {
			return err
		}
		preparer := actors[model.EvDraftReady]
		if preparer == "" {
			preparer = actors[model.EvDraftCreated]
		}
		if bank.Config.Approval.FourEyes && preparer == who.ID {
			return forbidden("four-eyes rule: %s prepared this report and cannot approve it", who.ID)
		}
		if len(bank.Config.Approval.Approvers) > 0 {
			ok := false
			for _, a := range bank.Config.Approval.Approvers {
				if "user:"+a == who.ID || a == who.ID {
					ok = true
				}
			}
			if !ok {
				return forbidden("%s is not an approver for %s", who.ID, bank.LegalName)
			}
		}
		if len(f.XML) == 0 {
			return conflict("no frozen file; submit again")
		}
		f.Status = model.StatusApproved
		if err := s.Store.UpdateFiling(ctx, tx, f); err != nil {
			return err
		}
		if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: who.ID, Action: model.EvFilingApproved,
			Detail: detail("preparer", preparer, "four_eyes", bank.Config.Approval.FourEyes, "idempotency_key", idemKey, "xml_sha256", f.XMLSHA256)}); err != nil {
			return err
		}
		tr, err = s.Transport(bank.Config)
		if err != nil {
			return err
		}
		res.Filing, res.ApprovedBy = f, who.ID
		return nil
	})
	if err != nil || res.Already {
		return res, err
	}
	// Transmit outside the lock: the network call must not hold the bank row.
	f := res.Filing
	sent, err := tr.Send(ctx, f.FileName, f.XML)
	if err != nil {
		// Approval stands; the officer sees "send failed" and can retry File (idempotent on approved).
		_ = s.Store.Tx(ctx, func(tx pgx.Tx) error {
			return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: "system", Action: "file.send_failed", Detail: detail("error", err.Error(), "mode", bank.Config.Transport.Mode)})
		})
		return nil, fmt.Errorf("approved but not sent: %w", err)
	}
	err = s.Store.Tx(ctx, func(tx pgx.Tx) error {
		cur, err := s.Store.GetFilingTx(ctx, tx, f.ID)
		if err != nil {
			return err
		}
		cur.Status = model.StatusTransmitted
		if err := s.Store.UpdateFiling(ctx, tx, cur); err != nil {
			return err
		}
		res.Filing = cur
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: "system", Action: model.EvFileSent,
			Detail: detail("file_name", cur.FileName, "xml_sha256", cur.XMLSHA256, "mode", sent.Mode, "ref", sent.Ref, "tcc", bank.Config.TCC())})
	})
	res.Sent = sent
	res.Download = sent.Mode == "manual_upload"
	if err == nil && s.Webhook != nil {
		s.Webhook(ctx, bank, res.Filing, model.EvFileSent)
	}
	return res, err
}

// RetryApproved re-sends a filing that was approved but whose send failed.
func (s *Service) retryable(f *model.Filing) bool { return f.Status == model.StatusApproved }

// ---------- acknowledgments ----------

// RecordAck applies one parsed acknowledgment to the filing that sent the file.
func (s *Service) RecordAck(ctx context.Context, bank *model.Bank, ack *transport.Ack, ackFileName string, raw []byte) (*model.Filing, error) {
	var out *model.Filing
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		f, err := s.Store.FindFilingByFileName(ctx, tx, bank.ID, ack.FileName)
		if err != nil {
			return err
		}
		if f.Status == model.StatusAccepted || f.Status == model.StatusRejected {
			out = f
			return nil // already applied
		}
		action := model.EvAckReceived
		if ack.Accepted {
			f.Status, f.BSAID = model.StatusAccepted, ack.BSAID
			if f.CaseRef != "" { // continuing-activity review: 90 days after the SAR is accepted
				if err := s.Store.SetReviewDue(ctx, tx, f.CaseRef, s.Now().AddDate(0, 0, 90)); err != nil {
					return err
				}
			}
		} else {
			f.Status, action = model.StatusRejected, model.EvAckRejected
		}
		if err := s.Store.UpdateFiling(ctx, tx, f); err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		out = f
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, FilingID: &f.ID, Actor: "system", Action: action,
			Detail: detail("bsa_id", ack.BSAID, "ack_file", ackFileName, "ack_sha256", hex.EncodeToString(sum[:]), "errors", ack.Errors, "ack_xml", string(raw))})
	})
	if err == nil && s.Webhook != nil && out != nil {
		ev := model.EvAckReceived
		if !ack.Accepted {
			ev = model.EvAckRejected
		}
		s.Webhook(ctx, bank, out, ev)
	}
	return out, err
}

// PollAcks fetches new acknowledgments for a bank and applies them. It also
// counts test-batch results for a bank in setup. Returns applied acks.
func (s *Service) PollAcks(ctx context.Context, bankID string) ([]*transport.Ack, error) {
	bank, err := s.Store.GetBank(ctx, bankID)
	if err != nil {
		return nil, err
	}
	tr, err := s.Transport(bank.Config)
	if err != nil {
		return nil, err
	}
	seenEvents, err := s.Store.ListEvents(ctx, store.EventFilter{BankID: bank.ID, Limit: 5000})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, e := range seenEvents {
		if a, ok := e.Detail["ack_file"].(string); ok {
			seen[a] = true
		}
	}
	acks, err := tr.ListAcks(ctx, func(n string) bool { return seen[n] })
	if err != nil {
		return nil, err
	}
	var applied []*transport.Ack
	testAccepted, testRejected := 0, 0
	for _, a := range acks {
		parsed, err := transport.ParseAck(a.Name, a.Body)
		if err != nil {
			continue
		}
		if strings.Contains(parsed.FileName, ".TEST") {
			// Fake test reports are not filings; count them on the bank.
			if parsed.Accepted {
				testAccepted++
			} else {
				testRejected++
			}
			sum := sha256.Sum256(a.Body)
			_ = s.Store.Tx(ctx, func(tx pgx.Tx) error {
				return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: "system", Action: "bank.test_ack", Detail: detail("ack_file", a.Name, "accepted", parsed.Accepted, "bsa_id", parsed.BSAID, "ack_sha256", hex.EncodeToString(sum[:]))})
			})
			applied = append(applied, parsed)
			continue
		}
		if _, err := s.RecordAck(ctx, bank, parsed, a.Name, a.Body); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			return applied, err
		}
		applied = append(applied, parsed)
	}
	if testAccepted+testRejected > 0 {
		if err := s.countTestResults(ctx, bank.ID, testAccepted, testRejected); err != nil {
			return applied, err
		}
	}
	return applied, nil
}
