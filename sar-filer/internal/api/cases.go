package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
)

// MaxCasesPerCall caps one POST /v1/cases. The UI and CLI send big files in
// chunks of this size, one transaction each, so the bank's audit-chain lock is
// never held for a whole file.
const MaxCasesPerCall = 500

// CaseIn is one case to add or update: values keyed by intake key (see
// rules.IntakeTargets), plus the source row it came from.
type CaseIn struct {
	Values map[string]any `json:"values"`
	Raw    map[string]any `json:"raw,omitempty"`
	Row    int            `json:"row,omitempty"`
}

// AddCasesIn is the body of POST /v1/cases.
type AddCasesIn struct {
	Source     string            `json:"source"`      // e.g. "tm-alerts"; "manual" for one typed case
	FileName   string            `json:"file_name"`   // the uploaded file, for the audit trail
	FileSHA256 string            `json:"file_sha256"` // hash of the whole file
	Mapping    map[string]string `json:"mapping,omitempty"`
	SaveMap    bool              `json:"save_mapping,omitempty"`
	DryRun     bool              `json:"dry_run,omitempty"`
	Cases      []CaseIn          `json:"cases"`
}

type RowIssue struct {
	Row     int    `json:"row"`
	CaseID  string `json:"case_id,omitempty"`
	Message string `json:"message"`
}

type AddCasesOut struct {
	DryRun   bool       `json:"dry_run"`
	Created  int        `json:"created"`
	Updated  int        `json:"updated"`
	Skipped  []RowIssue `json:"skipped"`  // row not imported
	Warnings []RowIssue `json:"warnings"` // row imported, a cell dropped or guessed
	CaseRefs []string   `json:"case_refs,omitempty"`
}

var sourceName = func(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, s)
	return strings.Trim(s, "-")
}

// AddCases creates or updates cases. Only open cases are updated; a case
// already decided (SAR started or closed) is skipped and reported. Connectors
// (agents) may add cases but never set assignee or confirm detection.
func (s *Service) AddCases(ctx context.Context, bank *model.Bank, who Actor, in AddCasesIn) (*AddCasesOut, error) {
	if len(in.Cases) == 0 {
		return nil, bad("no cases")
	}
	if len(in.Cases) > MaxCasesPerCall {
		return nil, bad("at most %d cases per call; send the rest in another call", MaxCasesPerCall)
	}
	isAgent := strings.HasPrefix(who.ID, "agent:")
	src := sourceName(in.Source)
	switch {
	case isAgent:
		src = "connector:" + strings.TrimPrefix(who.ID, "agent:")
	case src == "" || src == "manual":
		src = "manual"
	default:
		src = "import:" + src
	}
	out := &AddCasesOut{DryRun: in.DryRun, Skipped: []RowIssue{}, Warnings: []RowIssue{}}
	seen := map[string]int{}
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		for i, ci := range in.Cases {
			row := ci.Row
			if row == 0 {
				row = i + 1
			}
			vals, warns := rules.NormalizeIntake(ci.Values)
			caseID, _ := vals["case_id"].(string)
			if caseID == "" {
				out.Skipped = append(out.Skipped, RowIssue{Row: row, Message: "no case or alert ID"})
				continue
			}
			if prev, dup := seen[caseID]; dup {
				out.Skipped = append(out.Skipped, RowIssue{Row: row, CaseID: caseID, Message: fmt.Sprintf("duplicate of row %d in this file", prev)})
				continue
			}
			seen[caseID] = row
			for _, w := range warns {
				out.Warnings = append(out.Warnings, RowIssue{Row: row, CaseID: caseID, Message: w})
			}
			if isAgent {
				delete(vals, "assignee")
			}
			existing, err := s.Store.GetCaseByCaseIDTx(ctx, tx, bank.ID, caseID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			if existing != nil && existing.Status != model.CaseOpen {
				out.Skipped = append(out.Skipped, RowIssue{Row: row, CaseID: caseID, Message: "already " + stageWord(existing.Status) + "; not changed"})
				continue
			}
			c := existing
			if c == nil {
				c = &model.Case{BankID: bank.ID, CaseID: caseID, Status: model.CaseOpen, Priority: "normal", SuspectKnown: true}
			}
			changed := applyIntake(c, vals, src, ci, in.FileName, row, s.Now())
			if in.DryRun {
				if existing == nil {
					out.Created++
				} else if len(changed) > 0 {
					out.Updated++
				}
				continue
			}
			if existing == nil {
				if err := s.Store.InsertCase(ctx, tx, c); err != nil {
					return err
				}
				out.Created++
				out.CaseRefs = append(out.CaseRefs, c.ID)
				if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseCreated,
					Detail: detail("case_id", caseID, "case_ref", c.ID, "source", src, "file", in.FileName, "row", row, "due_at", fmtTime(c.DueAt))}); err != nil {
					return err
				}
			} else if len(changed) > 0 {
				if err := s.Store.UpdateCase(ctx, tx, c); err != nil {
					return err
				}
				out.Updated++
				out.CaseRefs = append(out.CaseRefs, c.ID)
				if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseUpdated,
					Detail: detail("case_id", caseID, "case_ref", c.ID, "source", src, "file", in.FileName, "row", row, "changed", changed)}); err != nil {
					return err
				}
			}
		}
		if in.DryRun {
			return nil
		}
		if in.SaveMap && len(in.Mapping) > 0 && src != "manual" && !isAgent {
			if err := s.Store.SaveMapping(ctx, tx, bank.ID, strings.TrimPrefix(src, "import:"), who.ID, in.Mapping); err != nil {
				return err
			}
			if err := s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvMappingSaved, Detail: detail("source", strings.TrimPrefix(src, "import:"), "mapping", in.Mapping)}); err != nil {
				return err
			}
		}
		if out.Created+out.Updated+len(out.Skipped) > 1 || in.FileName != "" {
			return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseImport,
				Detail: detail("source", src, "file", in.FileName, "file_sha256", in.FileSHA256, "rows", len(in.Cases), "created", out.Created, "updated", out.Updated, "skipped", len(out.Skipped), "warnings", len(out.Warnings))})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func stageWord(status string) string {
	switch status {
	case model.CaseSAR:
		return "in a SAR"
	case model.CaseNoSAR:
		return "closed with no SAR"
	case model.CaseNoSARReview:
		return "proposed for no SAR"
	}
	return status
}

// applyIntake writes normalized intake values onto a case and returns the
// intake keys whose value changed.
func applyIntake(c *model.Case, vals map[string]any, src string, ci CaseIn, file string, row int, now time.Time) []string {
	if c.Data == nil {
		c.Data = map[string]any{}
	}
	old, _ := c.Data["values"].(map[string]any)
	if old == nil {
		old = map[string]any{}
	}
	merged := map[string]any{}
	for k, v := range old {
		merged[k] = v
	}
	var changed []string
	for k, v := range vals {
		if fmt.Sprint(old[k]) != fmt.Sprint(v) {
			changed = append(changed, k)
		}
		merged[k] = v
	}
	sort.Strings(changed)
	c.Data["values"] = merged
	if ci.Raw != nil {
		c.Data["raw"] = ci.Raw
	}
	if file != "" {
		c.Data["file"] = file
	}
	c.Data["row"] = row
	c.Source = src
	date := func(k string) *time.Time {
		if s, ok := merged[k].(string); ok {
			if t, err := time.Parse("2006-01-02", s); err == nil {
				return &t
			}
		}
		return nil
	}
	c.AlertAt = date("alert_date")
	// The clock: a stated detection date wins; else the alert date, unconfirmed.
	if !c.DetectionConfirmed {
		if d := date("detected_at"); d != nil {
			c.DetectedAt = d
		} else if c.AlertAt != nil {
			c.DetectedAt = c.AlertAt
		}
	}
	if c.DetectedAt != nil {
		due := rules.DueDate(*c.DetectedAt, c.SuspectKnown)
		c.DueAt = &due
	}
	first, _ := merged["subject_first_name"].(string)
	last, _ := merged["subject_last_name"].(string)
	c.Subject = strings.TrimSpace(first + " " + last)
	if a, ok := merged["amount"].(float64); ok {
		c.Amount = &a
	}
	if cat, ok := merged["category"].(string); ok {
		sub, _ := merged["subtype"].(string)
		c.Category = rules.CategoryLabel(cat, sub)
	}
	if p, ok := merged["priority"].(string); ok {
		c.Priority = p
	}
	if a, ok := merged["assignee"].(string); ok && c.Assignee == "" {
		c.Assignee = strings.TrimPrefix(strings.ToLower(a), "user:")
	}
	return changed
}

// CaseUpdate is the body of PATCH /v1/cases/:id. Nil means unchanged.
type CaseUpdate struct {
	Assignee         *string `json:"assignee"`
	Priority         *string `json:"priority"`
	DetectedAt       *string `json:"detected_at"`       // YYYY-MM-DD, confirms detection
	ConfirmDetection bool    `json:"confirm_detection"` // confirm the imported date as is
	SuspectKnown     *bool   `json:"suspect_known"`
}

func (s *Service) UpdateCase(ctx context.Context, bank *model.Bank, who Actor, id string, in CaseUpdate) error {
	return s.Store.Tx(ctx, func(tx pgx.Tx) error {
		c, err := s.caseTx(ctx, tx, bank, id)
		if err != nil {
			return err
		}
		changes := map[string]any{}
		if in.Assignee != nil {
			a := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(*in.Assignee)), "user:")
			if a != "" && len(RolesOf(bank, a)) == 0 {
				return bad("%s has no role at %s", a, bank.LegalName)
			}
			changes["assignee"] = map[string]any{"from": c.Assignee, "to": a}
			c.Assignee = a
		}
		if in.Priority != nil {
			p := *in.Priority
			if p != "high" && p != "normal" && p != "low" {
				return bad("priority must be high, normal or low")
			}
			changes["priority"] = map[string]any{"from": c.Priority, "to": p}
			c.Priority = p
		}
		clock := false
		if in.DetectedAt != nil {
			d, err := time.Parse("2006-01-02", *in.DetectedAt)
			if err != nil {
				return bad("detected_at must be YYYY-MM-DD")
			}
			changes["detected_at"] = map[string]any{"from": fmtDay(c.DetectedAt), "to": *in.DetectedAt}
			c.DetectedAt, c.DetectionConfirmed, clock = &d, true, true
		}
		if in.ConfirmDetection {
			if c.DetectedAt == nil {
				return bad("no detection date to confirm; set detected_at")
			}
			changes["detection_confirmed"] = fmtDay(c.DetectedAt)
			c.DetectionConfirmed, clock = true, true
		}
		if in.SuspectKnown != nil {
			changes["suspect_known"] = map[string]any{"from": c.SuspectKnown, "to": *in.SuspectKnown}
			c.SuspectKnown, clock = *in.SuspectKnown, true
		}
		if len(changes) == 0 {
			return bad("nothing to change")
		}
		if clock && c.DetectedAt != nil && c.Status == model.CaseOpen {
			due := rules.DueDate(*c.DetectedAt, c.SuspectKnown)
			c.DueAt = &due
			changes["due_at"] = fmtTime(&due)
		}
		if err := s.Store.UpdateCase(ctx, tx, c); err != nil {
			return err
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseUpdated, Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "changed", changes)})
	})
}

func fmtDay(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format("2006-01-02")
}

func (s *Service) caseTx(ctx context.Context, tx pgx.Tx, bank *model.Bank, id string) (*model.Case, error) {
	c, err := s.Store.GetCaseTx(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if c.BankID != bank.ID {
		return nil, store.ErrNotFound
	}
	return c, nil
}

// StartSAR creates a draft from a case, prefilled (unconfirmed) from its intake.
// type continuing takes the prior BSA ID from the case's last accepted filing.
func (s *Service) StartSAR(ctx context.Context, bank *model.Bank, who Actor, id, typ string) (*model.Filing, error) {
	var f *model.Filing
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		c, err := s.caseTx(ctx, tx, bank, id)
		if err != nil {
			return err
		}
		in := CreateDraft{Type: typ}
		prefill := map[string]any{}
		if vals, ok := c.Data["values"].(map[string]any); ok {
			prefill = rules.IntakeToFields(vals)
		}
		if typ == "" || typ == "initial" {
			in.Type = "initial"
			if c.Status == model.CaseSAR {
				return conflict("case %s already has a SAR; start a continuing or correction report instead", c.CaseID)
			}
		} else {
			if c.Status != model.CaseSAR {
				return conflict("a %s report needs a filed SAR on this case first", typ)
			}
			fs, err := s.Store.FilingsOfCase(ctx, c.ID)
			if err != nil {
				return err
			}
			for _, x := range fs {
				if x.Status == model.StatusDraft || x.Status == model.StatusReady {
					return conflict("case %s already has a report in progress", c.CaseID)
				}
			}
			for _, x := range fs {
				if x.Status == model.StatusAccepted && x.BSAID != "" {
					in.PriorBSAID = x.BSAID
					// Carry the subject forward; activity dates and amount are new.
					for p, fl := range x.Fields {
						if strings.HasPrefix(p, "subjects[0].") || strings.HasPrefix(p, "where.") {
							prefill[p] = fl.Value
						}
					}
					break
				}
			}
			if in.PriorBSAID == "" {
				return conflict("no accepted SAR with a BSA ID on case %s", c.CaseID)
			}
			if typ == "continuing" {
				for _, p := range []string{"activity.date_from", "activity.date_to", "activity.amount", "activity.transaction_count"} {
					delete(prefill, p)
				}
			}
		}
		f, err = s.createDraftTx(ctx, tx, bank, who, c, in, prefill)
		return err
	})
	return f, err
}

// ProposeNoSAR records a decision not to file, with the reason, for an
// officer to approve. Required by most BSA programs; examiners read it.
func (s *Service) ProposeNoSAR(ctx context.Context, bank *model.Bank, who Actor, id, reason string) error {
	reason = strings.TrimSpace(reason)
	if len(reason) < 10 {
		return bad("explain the decision (at least 10 characters); examiners read this")
	}
	return s.Store.Tx(ctx, func(tx pgx.Tx) error {
		c, err := s.caseTx(ctx, tx, bank, id)
		if err != nil {
			return err
		}
		if c.Status != model.CaseOpen {
			return conflict("case %s is %s", c.CaseID, stageWord(c.Status))
		}
		c.Status, c.DecisionReason, c.ProposedBy, c.DecidedBy, c.DecidedAt = model.CaseNoSARReview, reason, who.ID, "", nil
		if err := s.Store.UpdateCase(ctx, tx, c); err != nil {
			return err
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseNoSARPropose, Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "reason", reason)})
	})
}

// DecideNoSAR is the officer's sign-off. Approving closes the case; rejecting
// sends it back to investigating with a note. The proposer cannot decide.
func (s *Service) DecideNoSAR(ctx context.Context, bank *model.Bank, who Actor, id string, approve bool, note string) error {
	return s.Store.Tx(ctx, func(tx pgx.Tx) error {
		c, err := s.caseTx(ctx, tx, bank, id)
		if err != nil {
			return err
		}
		if c.Status != model.CaseNoSARReview {
			return conflict("case %s has no no-SAR decision waiting (it is %s)", c.CaseID, stageWord(c.Status))
		}
		if bank.Config.Approval.FourEyes && c.ProposedBy == who.ID {
			return forbidden("four-eyes: %s proposed this; another officer must decide", strings.TrimPrefix(who.ID, "user:"))
		}
		now := s.Now()
		if approve {
			c.Status, c.DecidedBy, c.DecidedAt = model.CaseNoSAR, who.ID, &now
			if err := s.Store.UpdateCase(ctx, tx, c); err != nil {
				return err
			}
			return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseNoSAR, Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "reason", c.DecisionReason, "proposed_by", c.ProposedBy, "note", note)})
		}
		if strings.TrimSpace(note) == "" {
			return bad("say why the no-SAR decision is sent back")
		}
		c.Status, c.DecisionReason, c.ProposedBy = model.CaseOpen, "", ""
		if err := s.Store.UpdateCase(ctx, tx, c); err != nil {
			return err
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseNoSARReject, Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "note", note)})
	})
}

// Reopen returns a closed no-SAR case to investigating, e.g. on new activity.
func (s *Service) Reopen(ctx context.Context, bank *model.Bank, who Actor, id, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return bad("say why the case is reopened")
	}
	return s.Store.Tx(ctx, func(tx pgx.Tx) error {
		c, err := s.caseTx(ctx, tx, bank, id)
		if err != nil {
			return err
		}
		if c.Status != model.CaseNoSAR {
			return conflict("only a case closed with no SAR can be reopened (it is %s)", stageWord(c.Status))
		}
		prev := c.DecisionReason
		c.Status, c.DecisionReason, c.ProposedBy, c.DecidedBy, c.DecidedAt = model.CaseOpen, "", "", "", nil
		if err := s.Store.UpdateCase(ctx, tx, c); err != nil {
			return err
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseReopened, Detail: detail("case_id", c.CaseID, "case_ref", c.ID, "reason", reason, "previous_decision", prev)})
	})
}

// RecordExport writes the audit event for a CSV export of the tracker.
func (s *Service) RecordExport(ctx context.Context, bank *model.Bank, who Actor, filter string, rows int) error {
	return s.Store.Tx(ctx, func(tx pgx.Tx) error {
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvCaseExported, Detail: detail("filter", filter, "rows", rows)})
	})
}

// ---------- connectors ----------

// AddConnector issues a token for a system that pushes cases into one bank.
// The token is returned once; only its sha256 is kept.
func (s *Service) AddConnector(ctx context.Context, bank *model.Bank, who Actor, name string) (*model.Connector, string, error) {
	name = sourceName(name)
	if name == "" {
		return nil, "", bad("name the system, e.g. tm-alerts")
	}
	raw := make([]byte, 24)
	rand.Read(raw)
	token := "sarc_" + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	c := &model.Connector{BankID: bank.ID, Name: name, TokenHint: token[len(token)-4:], CreatedBy: who.ID}
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		if err := s.Store.InsertConnector(ctx, tx, c, hex.EncodeToString(sum[:])); err != nil {
			if strings.Contains(err.Error(), "connector_bank_name_uidx") {
				return conflict("a live connector named %s exists; revoke it first", name)
			}
			return err
		}
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvConnectorAdded, Detail: detail("connector", name, "connector_id", c.ID, "token_hint", c.TokenHint)})
	})
	if err != nil {
		return nil, "", err
	}
	return c, token, nil
}

func (s *Service) RevokeConnector(ctx context.Context, bank *model.Bank, who Actor, id string) (*model.Connector, error) {
	var out *model.Connector
	err := s.Store.Tx(ctx, func(tx pgx.Tx) error {
		c, err := s.Store.RevokeConnector(ctx, tx, bank.ID, id)
		if err != nil {
			return err
		}
		out = c
		return s.Store.AppendEvent(ctx, tx, &model.Event{BankID: bank.ID, Actor: who.ID, Action: model.EvConnectorRevoked, Detail: detail("connector", c.Name, "connector_id", c.ID)})
	})
	return out, err
}
