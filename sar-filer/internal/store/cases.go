package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
)

// Stages in tracker order, and the group each belongs to. The case_tracker
// view decides the stage; this list only orders and groups them.
var Stages = []struct{ Key, Label, Group string }{
	{"new", "New", "backlog"},
	{"investigating", "Investigating", "backlog"},
	{"drafting", "Drafting", "processing"},
	{"no_sar_review", "No-SAR review", "processing"},
	{"approval", "Approval", "processing"},
	{"filing", "Filing", "processing"},
	{"filed", "Filed", "done"},
	{"closed_no_sar", "Closed, no SAR", "done"},
	{"rejected", "Rejected", "attention"},
}

func stagesOf(group string) []string {
	var out []string
	for _, s := range Stages {
		if s.Group == group {
			out = append(out, s.Key)
		}
	}
	return out
}

const caseCols = `id, bank_id, case_id, source, status, coalesce(assignee,''), priority, alert_at, detected_at, detection_confirmed, suspect_known,
	due_at, review_due_at, subject, amount::float8, category, data, coalesce(decision_reason,''), coalesce(proposed_by,''), coalesce(decided_by,''), decided_at, created_at, updated_at`
const trackerCols = caseCols + `, coalesce(filing_id::text,''), coalesce(filing_status,''), coalesce(filing_type,''), coalesce(bsa_id,''), stage, overdue, review_due,
	coalesce(f_subject,''), f_amount::float8, coalesce(f_category,''), coalesce(f_subtype,'')`

func scanCase(row pgx.Row, tracker bool) (*model.Case, error) {
	var c model.Case
	var data []byte
	dest := []any{&c.ID, &c.BankID, &c.CaseID, &c.Source, &c.Status, &c.Assignee, &c.Priority, &c.AlertAt, &c.DetectedAt, &c.DetectionConfirmed, &c.SuspectKnown,
		&c.DueAt, &c.ReviewDueAt, &c.Subject, &c.Amount, &c.Category, &data, &c.DecisionReason, &c.ProposedBy, &c.DecidedBy, &c.DecidedAt, &c.CreatedAt, &c.UpdatedAt}
	var fSubject, fCat, fSub string
	var fAmount *float64
	if tracker {
		dest = append(dest, &c.FilingID, &c.FilingStatus, &c.FilingType, &c.BSAID, &c.Stage, &c.Overdue, &c.ReviewDue, &fSubject, &fAmount, &fCat, &fSub)
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	// A case started from a draft shows what the draft says until the case has its own values.
	if c.Subject == "" {
		c.Subject = fSubject
	}
	if c.Amount == nil {
		c.Amount = fAmount
	}
	if c.Category == "" && fCat != "" {
		c.Category = rules.CategoryLabel(fCat, fSub)
	}
	c.Data = map[string]any{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &c.Data); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

func dateOrNil(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format("2006-01-02")
}

// InsertCase writes a new case and fills c.ID, CreatedAt, UpdatedAt.
func (s *Store) InsertCase(ctx context.Context, tx pgx.Tx, c *model.Case) error {
	data, _ := json.Marshal(c.Data)
	return tx.QueryRow(ctx, `insert into sar_case(bank_id, case_id, source, status, assignee, priority, alert_at, detected_at, detection_confirmed, suspect_known, due_at, subject, amount, category, data)
		values($1,$2,$3,$4,nullif($5,''),$6,$7::date,$8::date,$9,$10,$11,$12,$13,$14,$15) returning id, created_at, updated_at`,
		c.BankID, c.CaseID, c.Source, c.Status, c.Assignee, c.Priority, dateOrNil(c.AlertAt), dateOrNil(c.DetectedAt), c.DetectionConfirmed, c.SuspectKnown,
		c.DueAt, c.Subject, c.Amount, c.Category, data).Scan(&c.ID, &c.CreatedAt, &c.UpdatedAt)
}

// UpdateCase writes every mutable column.
func (s *Store) UpdateCase(ctx context.Context, tx pgx.Tx, c *model.Case) error {
	data, _ := json.Marshal(c.Data)
	return tx.QueryRow(ctx, `update sar_case set source=$2, status=$3, assignee=nullif($4,''), priority=$5, alert_at=$6::date, detected_at=$7::date, detection_confirmed=$8,
		suspect_known=$9, due_at=$10, review_due_at=$11, subject=$12, amount=$13, category=$14, data=$15, decision_reason=nullif($16,''), proposed_by=nullif($17,''),
		decided_by=nullif($18,''), decided_at=$19, updated_at=now() where id=$1 returning updated_at`,
		c.ID, c.Source, c.Status, c.Assignee, c.Priority, dateOrNil(c.AlertAt), dateOrNil(c.DetectedAt), c.DetectionConfirmed, c.SuspectKnown,
		c.DueAt, c.ReviewDueAt, c.Subject, c.Amount, c.Category, data, c.DecisionReason, c.ProposedBy, c.DecidedBy, c.DecidedAt).Scan(&c.UpdatedAt)
}

// GetCaseTx locks a case by its uuid.
func (s *Store) GetCaseTx(ctx context.Context, tx pgx.Tx, id string) (*model.Case, error) {
	return scanCase(tx.QueryRow(ctx, `select `+caseCols+` from sar_case where id=$1 for update`, id), false)
}

// GetCaseByCaseIDTx locks a case by the bank's own case id.
func (s *Store) GetCaseByCaseIDTx(ctx context.Context, tx pgx.Tx, bankID, caseID string) (*model.Case, error) {
	return scanCase(tx.QueryRow(ctx, `select `+caseCols+` from sar_case where bank_id=$1 and case_id=$2 for update`, bankID, caseID), false)
}

// GetTrackedCase returns a case with its stage.
func (s *Store) GetTrackedCase(ctx context.Context, id string) (*model.Case, error) {
	return scanCase(s.pool.QueryRow(ctx, `select `+trackerCols+` from case_tracker where id=$1`, id), true)
}

// CaseFilter selects tracker rows. Group or Stage narrows; Attention is
// overdue, review due, or rejected.
type CaseFilter struct {
	BankID   string
	Group    string // backlog | processing | done | attention | all
	Stage    string
	Query    string
	Assignee string
	Limit    int
	Offset   int
}

func (f CaseFilter) where() (string, []any) {
	conds := []string{"bank_id = $1"}
	args := []any{f.BankID}
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	switch {
	case f.Stage != "":
		add("stage = ?", f.Stage)
	case f.Group == "attention":
		conds = append(conds, "(overdue or review_due or stage = 'rejected')")
	case f.Group != "" && f.Group != "all":
		add("stage = any(?)", stagesOf(f.Group))
	}
	if f.Query != "" {
		add("(case_id ilike '%'||?||'%' or subject ilike '%'||?||'%' or category ilike '%'||?||'%' or source ilike '%'||?||'%' or coalesce(assignee,'') ilike '%'||?||'%')", f.Query)
	}
	if f.Assignee != "" {
		add("assignee = ?", f.Assignee)
	}
	return strings.Join(conds, " and "), args
}

// ListCases returns one page of tracker rows, most urgent first, and the total.
func (s *Store) ListCases(ctx context.Context, f CaseFilter) ([]*model.Case, int, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	where, args := f.where()
	var total int
	if err := s.pool.QueryRow(ctx, `select count(*) from case_tracker where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, f.Limit, f.Offset)
	rows, err := s.pool.Query(ctx, `select `+trackerCols+` from case_tracker where `+where+`
		order by overdue desc, (stage in ('filed','closed_no_sar')), case priority when 'high' then 0 when 'normal' then 1 else 2 end, due_at nulls last, case_id
		limit $`+fmt.Sprint(len(args)-1)+` offset $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []*model.Case
	for rows.Next() {
		c, err := scanCase(rows, true)
		if err != nil {
			return nil, 0, err
		}
		delete(c.Data, "raw") // the list never carries source rows
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// CaseCounts returns the number of cases per stage plus overdue and review_due,
// optionally for one assignee.
func (s *Store) CaseCounts(ctx context.Context, bankID, assignee string) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `select stage, count(*), count(*) filter (where overdue), count(*) filter (where review_due)
		from case_tracker where bank_id=$1 and ($2 = '' or assignee = $2) group by stage`, bankID, assignee)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{"overdue": 0, "review_due": 0}
	for _, st := range Stages {
		out[st.Key] = 0
	}
	for rows.Next() {
		var stage string
		var n, od, rd int
		if err := rows.Scan(&stage, &n, &od, &rd); err != nil {
			return nil, err
		}
		out[stage] = n
		out["overdue"] += od
		out["review_due"] += rd
	}
	return out, rows.Err()
}

// FilingsOfCase returns every filing of a case, newest first.
func (s *Store) FilingsOfCase(ctx context.Context, caseRef string) ([]*model.Filing, error) {
	rows, err := s.pool.Query(ctx, `select `+filingCols+` from filing where case_ref=$1 order by created_at desc`, caseRef)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Filing
	for rows.Next() {
		f, err := scanFiling(rows)
		if err != nil {
			return nil, err
		}
		f.XML = nil
		out = append(out, f)
	}
	return out, rows.Err()
}

// SetReviewDue starts the continuing-activity clock of a filing's case.
func (s *Store) SetReviewDue(ctx context.Context, tx pgx.Tx, caseRef string, at time.Time) error {
	_, err := tx.Exec(ctx, `update sar_case set review_due_at=$2, updated_at=now() where id=$1`, caseRef, at)
	return err
}

// ---------- intake mappings ----------

func (s *Store) Mappings(ctx context.Context, bankID string) (map[string]map[string]string, error) {
	rows, err := s.pool.Query(ctx, `select source, mapping from intake_mapping where bank_id=$1 order by source`, bankID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]string{}
	for rows.Next() {
		var src string
		var raw []byte
		if err := rows.Scan(&src, &raw); err != nil {
			return nil, err
		}
		m := map[string]string{}
		json.Unmarshal(raw, &m)
		out[src] = m
	}
	return out, rows.Err()
}

func (s *Store) SaveMapping(ctx context.Context, tx pgx.Tx, bankID, source, by string, m map[string]string) error {
	raw, _ := json.Marshal(m)
	_, err := tx.Exec(ctx, `insert into intake_mapping(bank_id, source, mapping, updated_by) values($1,$2,$3,$4)
		on conflict (bank_id, source) do update set mapping=excluded.mapping, updated_by=excluded.updated_by, updated_at=now()`, bankID, source, raw, by)
	return err
}

// ---------- connectors ----------

const connectorCols = `id, bank_id, name, token_hint, created_by, created_at, last_used_at, revoked_at`

func scanConnector(row pgx.Row) (*model.Connector, error) {
	var c model.Connector
	if err := row.Scan(&c.ID, &c.BankID, &c.Name, &c.TokenHint, &c.CreatedBy, &c.CreatedAt, &c.LastUsedAt, &c.RevokedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

func (s *Store) InsertConnector(ctx context.Context, tx pgx.Tx, c *model.Connector, tokenSHA string) error {
	return tx.QueryRow(ctx, `insert into connector(bank_id, name, token_sha256, token_hint, created_by) values($1,$2,$3,$4,$5) returning id, created_at`,
		c.BankID, c.Name, tokenSHA, c.TokenHint, c.CreatedBy).Scan(&c.ID, &c.CreatedAt)
}

func (s *Store) ListConnectors(ctx context.Context, bankID string) ([]*model.Connector, error) {
	rows, err := s.pool.Query(ctx, `select `+connectorCols+` from connector where bank_id=$1 order by revoked_at nulls first, created_at desc`, bankID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Connector
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) RevokeConnector(ctx context.Context, tx pgx.Tx, bankID, id string) (*model.Connector, error) {
	return scanConnector(tx.QueryRow(ctx, `update connector set revoked_at=now() where id=$1 and bank_id=$2 and revoked_at is null returning `+connectorCols, id, bankID))
}

// ConnectorByToken finds a live connector by the token's sha256 and stamps its use.
func (s *Store) ConnectorByToken(ctx context.Context, tokenSHA string) (*model.Connector, error) {
	return scanConnector(s.pool.QueryRow(ctx, `update connector set last_used_at=now() where token_sha256=$1 and revoked_at is null returning `+connectorCols, tokenSHA))
}
