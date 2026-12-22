// Package store is the only code that talks to Postgres. Every write that
// matters goes through AppendEvent so the audit chain never has a gap.
package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
)

var ErrNotFound = errors.New("not found")

// GenesisHash is prev_hash of the first event of a bank.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

type Store struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Tx runs fn inside one transaction.
func (s *Store) Tx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback(ctx)
		return err
	}
	return tx.Commit(ctx)
}

type q interface {
	Exec(ctx context.Context, sql string, args ...any) (interface{ RowsAffected() int64 }, error)
}

// ---------- banks ----------

const bankCols = `id, legal_name, tin, regulator, coalesce(rssd_id,''), environment, setup_status, config, created_at`

func scanBank(row pgx.Row) (*model.Bank, error) {
	var b model.Bank
	var cfg []byte
	if err := row.Scan(&b.ID, &b.LegalName, &b.TIN, &b.Regulator, &b.RSSDID, &b.Environment, &b.SetupStatus, &cfg, &b.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if err := json.Unmarshal(cfg, &b.Config); err != nil {
		return nil, fmt.Errorf("bank %s config: %w", b.ID, err)
	}
	return &b, nil
}

func (s *Store) CreateBank(ctx context.Context, tx pgx.Tx, b *model.Bank) error {
	cfg, _ := json.Marshal(b.Config)
	return tx.QueryRow(ctx, `insert into bank(legal_name, tin, regulator, rssd_id, environment, setup_status, config)
		values($1,$2,$3,nullif($4,''),$5,$6,$7) returning id, created_at`,
		b.LegalName, b.TIN, b.Regulator, b.RSSDID, b.Environment, b.SetupStatus, cfg).Scan(&b.ID, &b.CreatedAt)
}

func (s *Store) UpdateBank(ctx context.Context, tx pgx.Tx, b *model.Bank) error {
	cfg, _ := json.Marshal(b.Config)
	_, err := tx.Exec(ctx, `update bank set legal_name=$2, tin=$3, regulator=$4, rssd_id=nullif($5,''), environment=$6, setup_status=$7, config=$8 where id=$1`,
		b.ID, b.LegalName, b.TIN, b.Regulator, b.RSSDID, b.Environment, b.SetupStatus, cfg)
	return err
}

func (s *Store) GetBank(ctx context.Context, id string) (*model.Bank, error) {
	return scanBank(s.pool.QueryRow(ctx, `select `+bankCols+` from bank where id=$1`, id))
}

func (s *Store) GetBankTx(ctx context.Context, tx pgx.Tx, id string) (*model.Bank, error) {
	return scanBank(tx.QueryRow(ctx, `select `+bankCols+` from bank where id=$1 for update`, id))
}

func (s *Store) ListBanks(ctx context.Context) ([]*model.Bank, error) {
	rows, err := s.pool.Query(ctx, `select `+bankCols+` from bank order by created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Bank
	for rows.Next() {
		b, err := scanBank(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ---------- filings ----------

const filingCols = `id, bank_id, case_id, type, coalesce(prior_bsa_id,''), status, fields, coalesce(xml,''::bytea), coalesce(xml_sha256,''), coalesce(file_name,''), coalesce(bsa_id,''), due_at, coalesce(case_ref::text,''), created_at`

func scanFiling(row pgx.Row) (*model.Filing, error) {
	var f model.Filing
	var fields []byte
	if err := row.Scan(&f.ID, &f.BankID, &f.CaseID, &f.Type, &f.PriorBSAID, &f.Status, &fields, &f.XML, &f.XMLSHA256, &f.FileName, &f.BSAID, &f.DueAt, &f.CaseRef, &f.CreatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	f.Fields = model.Fields{}
	if len(fields) > 0 {
		if err := json.Unmarshal(fields, &f.Fields); err != nil {
			return nil, err
		}
	}
	return &f, nil
}

func (s *Store) CreateFiling(ctx context.Context, tx pgx.Tx, f *model.Filing) error {
	fields, _ := json.Marshal(f.Fields)
	return tx.QueryRow(ctx, `insert into filing(bank_id, case_id, type, prior_bsa_id, status, fields, due_at, case_ref)
		values($1,$2,$3,nullif($4,''),$5,$6,$7,nullif($8,'')::uuid) returning id, created_at`,
		f.BankID, f.CaseID, f.Type, f.PriorBSAID, f.Status, fields, f.DueAt, f.CaseRef).Scan(&f.ID, &f.CreatedAt)
}

func (s *Store) UpdateFiling(ctx context.Context, tx pgx.Tx, f *model.Filing) error {
	fields, _ := json.Marshal(f.Fields)
	_, err := tx.Exec(ctx, `update filing set type=$2, prior_bsa_id=nullif($3,''), status=$4, fields=$5, xml=$6, xml_sha256=nullif($7,''), file_name=nullif($8,''), bsa_id=nullif($9,''), due_at=$10 where id=$1`,
		f.ID, f.Type, f.PriorBSAID, f.Status, fields, f.XML, f.XMLSHA256, f.FileName, f.BSAID, f.DueAt)
	return err
}

func (s *Store) GetFiling(ctx context.Context, id string) (*model.Filing, error) {
	return scanFiling(s.pool.QueryRow(ctx, `select `+filingCols+` from filing where id=$1`, id))
}

// GetFilingTx locks the row for the rest of the transaction (idempotent filing).
func (s *Store) GetFilingTx(ctx context.Context, tx pgx.Tx, id string) (*model.Filing, error) {
	return scanFiling(tx.QueryRow(ctx, `select `+filingCols+` from filing where id=$1 for update`, id))
}

func (s *Store) FindFilingByFileName(ctx context.Context, tx pgx.Tx, bankID, fileName string) (*model.Filing, error) {
	return scanFiling(tx.QueryRow(ctx, `select `+filingCols+` from filing where bank_id=$1 and file_name=$2 for update`, bankID, fileName))
}

// FileNameTaken reports whether a bank already has a filing with this file name.
func (s *Store) FileNameTaken(ctx context.Context, tx pgx.Tx, bankID, fileName string) (bool, error) {
	var n int
	err := tx.QueryRow(ctx, `select count(*) from filing where bank_id=$1 and file_name=$2`, bankID, fileName).Scan(&n)
	return n > 0, err
}

// ListFilings returns filings of a bank; statuses empty means all.
func (s *Store) ListFilings(ctx context.Context, bankID string, statuses []string) ([]*model.Filing, error) {
	rows, err := s.pool.Query(ctx, `select `+filingCols+` from filing where bank_id=$1 and ($2::text[] is null or status = any($2)) order by created_at desc`, bankID, nullable(statuses))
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

func nullable(ss []string) any {
	if len(ss) == 0 {
		return nil
	}
	return ss
}

// ---------- events: the hash chain ----------

// hashRow is the canonical form that is hashed. Field order is fixed by the
// struct, so the same row always hashes the same way.
type hashRow struct {
	BankID   string          `json:"bank_id"`
	FilingID *string         `json:"filing_id"`
	At       string          `json:"at"`
	Actor    string          `json:"actor"`
	Action   string          `json:"action"`
	Detail   json.RawMessage `json:"detail"`
}

// canonicalDetail renders detail the way it will read back from jsonb: every
// struct becomes a map (keys sorted by encoding/json), every number a float64.
// Hashing this form means a row read back hashes the same as the row written.
func canonicalDetail(d map[string]any) json.RawMessage {
	if d == nil {
		d = map[string]any{}
	}
	first, _ := json.Marshal(d)
	var generic any
	_ = json.Unmarshal(first, &generic)
	b, _ := json.Marshal(generic)
	return b
}

// EventHash is sha256(prev_hash || canonical row), hex.
func EventHash(prev string, e model.Event) string {
	row := hashRow{BankID: e.BankID, FilingID: e.FilingID, At: e.At.UTC().Format(time.RFC3339Nano), Actor: e.Actor, Action: e.Action, Detail: canonicalDetail(e.Detail)}
	b, _ := json.Marshal(row)
	sum := sha256.Sum256(append([]byte(prev), b...))
	return hex.EncodeToString(sum[:])
}

// AppendEvent writes one audit row linked to the bank's previous row. It must
// run inside the same transaction as the state change it records. The bank
// row is locked so two writers cannot fork the chain.
func (s *Store) AppendEvent(ctx context.Context, tx pgx.Tx, e *model.Event) error {
	if _, err := tx.Exec(ctx, `select 1 from bank where id=$1 for update`, e.BankID); err != nil {
		return err
	}
	var prev string
	err := tx.QueryRow(ctx, `select hash from filing_event where bank_id=$1 order by id desc limit 1`, e.BankID).Scan(&prev)
	if errors.Is(err, pgx.ErrNoRows) {
		prev = GenesisHash
	} else if err != nil {
		return err
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	e.At = e.At.UTC().Truncate(time.Microsecond) // Postgres keeps microseconds
	if e.Detail == nil {
		e.Detail = map[string]any{}
	}
	e.PrevHash = prev
	e.Hash = EventHash(prev, *e)
	return tx.QueryRow(ctx, `insert into filing_event(bank_id, filing_id, at, actor, action, detail, prev_hash, hash)
		values($1,$2,$3,$4,$5,$6,$7,$8) returning id`,
		e.BankID, e.FilingID, e.At, e.Actor, e.Action, canonicalDetail(e.Detail), e.PrevHash, e.Hash).Scan(&e.ID)
}

const eventCols = `id, bank_id, filing_id, at, actor, action, detail, prev_hash, hash`

func scanEvent(rows pgx.Rows) (*model.Event, error) {
	var e model.Event
	var detail []byte
	if err := rows.Scan(&e.ID, &e.BankID, &e.FilingID, &e.At, &e.Actor, &e.Action, &detail, &e.PrevHash, &e.Hash); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(detail, &e.Detail); err != nil {
		return nil, err
	}
	return &e, nil
}

type EventFilter struct {
	BankID   string
	FilingID string
	CaseRef  string // with FilingID: also the case's own events (detail.case_ref)
	Query    string // substring of case id, actor, action, or detail
	Limit    int
}

// ListEvents returns newest first.
func (s *Store) ListEvents(ctx context.Context, f EventFilter) ([]*model.Event, error) {
	if f.Limit <= 0 {
		f.Limit = 500
	}
	rows, err := s.pool.Query(ctx, `
		select `+eventCols+` from filing_event e
		where e.bank_id=$1
		  and (($2 = '' and $5 = '') or e.filing_id::text = $2 or ($5 <> '' and e.detail->>'case_ref' = $5))
		  and ($3 = '' or e.actor ilike '%'||$3||'%' or e.action ilike '%'||$3||'%' or e.detail::text ilike '%'||$3||'%'
		       or exists(select 1 from filing f where f.id=e.filing_id and f.case_id ilike '%'||$3||'%'))
		order by e.id desc limit $4`, f.BankID, f.FilingID, f.Query, f.Limit, f.CaseRef)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ChainReport is what GET /v1/audit/verify returns.
type ChainReport struct {
	BankID  string `json:"bank_id"`
	Events  int    `json:"events"`
	Valid   bool   `json:"valid"`
	BrokeAt int64  `json:"broke_at,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// VerifyChain recomputes every hash of a bank in order.
func (s *Store) VerifyChain(ctx context.Context, bankID string) (*ChainReport, error) {
	rows, err := s.pool.Query(ctx, `select `+eventCols+` from filing_event where bank_id=$1 order by id`, bankID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rep := &ChainReport{BankID: bankID, Valid: true}
	prev := GenesisHash
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		rep.Events++
		if e.PrevHash != prev {
			rep.Valid, rep.BrokeAt, rep.Reason = false, e.ID, "prev_hash does not match the previous row"
			return rep, nil
		}
		if EventHash(prev, *e) != e.Hash {
			rep.Valid, rep.BrokeAt, rep.Reason = false, e.ID, "row content does not match its hash"
			return rep, nil
		}
		prev = e.Hash
	}
	return rep, rows.Err()
}

// FirstActor returns the actor of the newest event with the given action for a filing ("" if none).
func (s *Store) LastActor(ctx context.Context, filingID, action string) (string, error) {
	var actor string
	err := s.pool.QueryRow(ctx, `select actor from filing_event where filing_id=$1 and action=$2 order by id desc limit 1`, filingID, action).Scan(&actor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return actor, err
}

// Actors returns the newest actor per action for a filing.
func (s *Store) Actors(ctx context.Context, filingID string) (map[string]string, error) {
	rows, err := s.pool.Query(ctx, `select distinct on (action) action, actor from filing_event where filing_id=$1 order by action, id desc`, filingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var action, actor string
		if err := rows.Scan(&action, &actor); err != nil {
			return nil, err
		}
		out[action] = actor
	}
	return out, rows.Err()
}

// Pool exposes the connection pool for ops tasks (the public demo's reset).
func (s *Store) Pool() *pgxpool.Pool { return s.pool }
