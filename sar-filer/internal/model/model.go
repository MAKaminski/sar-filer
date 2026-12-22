// Package model holds the three records the blueprint names (bank, filing,
// filing_event) and the staged field with provenance.
package model

import "time"

// Field is one staged value with provenance, as in the blueprint's
// "What every field stores" block.
type Field struct {
	Path     string    `json:"path"`
	Value    any       `json:"value"`
	Source   string    `json:"source"`   // agent:<name> | user:<id> | config | load:<file>
	Evidence []string  `json:"evidence"` // e.g. load:kyc_2026-12-19.csv#row=812
	Status   string    `json:"status"`   // unconfirmed | confirmed | missing
	SetAt    time.Time `json:"set_at"`
}

// Fields is keyed by path.
type Fields map[string]Field

const (
	FieldUnconfirmed = "unconfirmed"
	FieldConfirmed   = "confirmed"
	FieldMissing     = "missing"
)

// Filing statuses.
const (
	StatusDraft       = "draft"
	StatusReady       = "ready"
	StatusApproved    = "approved"
	StatusTransmitted = "transmitted"
	StatusAccepted    = "accepted"
	StatusRejected    = "rejected"
)

// Bank setup statuses and environments.
const (
	SetupDraft      = "draft"
	SetupTestPassed = "test_passed"
	SetupLive       = "live"
	EnvSandbox      = "sandbox"
	EnvProduction   = "production"
)

// Transmitter control codes by environment (FinCEN XML Batch Testing Procedures).
const (
	TCCSandbox    = "TBSATEST"
	TCCProduction = "PBSA8180"
	// TestReportsRequired is how many fake reports FinCEN wants accepted in its
	// test system before a filer goes to production.
	TestReportsRequired = 25
)

// BankConfig is what the Add bank wizard writes. It round-trips to YAML.
type BankConfig struct {
	Version           int           `json:"version" yaml:"version"`
	Environment       string        `json:"environment" yaml:"environment"`
	FilingInstitution Institution   `json:"filing_institution" yaml:"filing_institution"`
	ContactOffice     ContactOffice `json:"contact_office" yaml:"contact_office"`
	Transmitter       string        `json:"transmitter" yaml:"transmitter"` // bank | vendor
	Vendor            *Institution  `json:"vendor,omitempty" yaml:"vendor,omitempty"`
	Transport         Transport     `json:"transport" yaml:"transport"`
	Approval          Approval      `json:"approval" yaml:"approval"`
	Roles             Roles         `json:"roles" yaml:"roles"`
	Webhook           Webhook       `json:"webhook" yaml:"webhook"`
	TestFiling        TestFiling    `json:"test_filing" yaml:"test_filing"`
}

type Institution struct {
	LegalName string `json:"legal_name" yaml:"legal_name"`
	TIN       string `json:"tin" yaml:"tin"`
	Regulator string `json:"regulator,omitempty" yaml:"regulator,omitempty"` // FRB | FDIC | OCC | NCUA
	RSSDID    string `json:"rssd_id,omitempty" yaml:"rssd_id,omitempty"`
	Street    string `json:"street" yaml:"street"`
	City      string `json:"city" yaml:"city"`
	State     string `json:"state" yaml:"state"`
	ZIP       string `json:"zip" yaml:"zip"`
	Country   string `json:"country" yaml:"country"`
	Phone     string `json:"phone,omitempty" yaml:"phone,omitempty"`
}

type ContactOffice struct {
	Name  string `json:"name" yaml:"name"`
	Phone string `json:"phone" yaml:"phone"`
}

// Transport is how the file reaches FinCEN.
//
//	sftp          FinCEN SDTM, SFTP on port 10122, SSH key from the secret store
//	manual_upload the officer downloads the file and uploads it on BSA E-Filing
//	sandbox_local a local simulator of SDTM for development and tests (never production)
type Transport struct {
	Mode     string  `json:"mode" yaml:"mode"`
	Host     string  `json:"host,omitempty" yaml:"host,omitempty"`
	Port     int     `json:"port,omitempty" yaml:"port,omitempty"`
	User     string  `json:"user" yaml:"user"`
	SSHKey   string  `json:"ssh_key,omitempty" yaml:"ssh_key,omitempty"`   // secret://<bank>/<name>, the private key
	HostKey  string  `json:"host_key,omitempty" yaml:"host_key,omitempty"` // FinCEN SDTM host public key, pinned
	Folders  Folders `json:"folders" yaml:"folders"`
	LocalDir string  `json:"local_dir,omitempty" yaml:"local_dir,omitempty"` // sandbox_local only
}

type Folders struct {
	Inbox string `json:"inbox" yaml:"inbox"` // where we put SARXST files
	Acks  string `json:"acks" yaml:"acks"`   // where FinCEN puts acknowledgements
}

type Approval struct {
	Approvers []string `json:"approvers" yaml:"approvers"`
	FourEyes  bool     `json:"four_eyes" yaml:"four_eyes"`
}

type Roles struct {
	Officers []string `json:"officers" yaml:"officers"`
	Analysts []string `json:"analysts" yaml:"analysts"`
	Admins   []string `json:"admins" yaml:"admins"`
}

type Webhook struct {
	URL    string `json:"url,omitempty" yaml:"url,omitempty"`
	Secret string `json:"secret,omitempty" yaml:"secret,omitempty"` // secret://...
}

type TestFiling struct {
	Required int `json:"required" yaml:"required"`
	Sent     int `json:"sent" yaml:"sent"`
	Accepted int `json:"accepted" yaml:"accepted"`
	Rejected int `json:"rejected" yaml:"rejected"`
}

// TCC returns the transmitter control code for the bank's environment.
func (c BankConfig) TCC() string {
	if c.Environment == EnvProduction {
		return TCCProduction
	}
	return TCCSandbox
}

type Bank struct {
	ID          string     `json:"id"`
	LegalName   string     `json:"legal_name"`
	TIN         string     `json:"tin"`
	Regulator   string     `json:"regulator"`
	RSSDID      string     `json:"rssd_id"`
	Environment string     `json:"environment"`
	SetupStatus string     `json:"setup_status"`
	Config      BankConfig `json:"config"`
	CreatedAt   time.Time  `json:"created_at"`
}

type Filing struct {
	ID         string     `json:"id"`
	BankID     string     `json:"bank_id"`
	CaseID     string     `json:"case_id"`
	Type       string     `json:"type"`
	PriorBSAID string     `json:"prior_bsa_id,omitempty"`
	Status     string     `json:"status"`
	Fields     Fields     `json:"fields"`
	XML        []byte     `json:"-"`
	XMLSHA256  string     `json:"xml_sha256,omitempty"`
	FileName   string     `json:"file_name,omitempty"`
	BSAID      string     `json:"bsa_id,omitempty"`
	DueAt      *time.Time `json:"due_at,omitempty"`
	CaseRef    string     `json:"case_ref,omitempty"` // sar_case.id
	CreatedAt  time.Time  `json:"created_at"`
}

type Event struct {
	ID       int64          `json:"id"`
	BankID   string         `json:"bank_id"`
	FilingID *string        `json:"filing_id,omitempty"`
	At       time.Time      `json:"at"`
	Actor    string         `json:"actor"`
	Action   string         `json:"action"`
	Detail   map[string]any `json:"detail"`
	PrevHash string         `json:"prev_hash"`
	Hash     string         `json:"hash"`
}

// Event actions, as the blueprint lists them.
const (
	EvBankCreated    = "bank.created"
	EvBankUpdated    = "bank.updated"
	EvBankTestSent   = "bank.test_sent"
	EvBankTestPassed = "bank.test_passed"
	EvBankLive       = "bank.live"
	EvDraftCreated   = "draft.created"
	EvLoadAdded      = "load.added"
	EvFieldSet       = "field.set"
	EvFieldConfirmed = "field.confirmed"
	EvDraftReady     = "draft.ready"
	EvDraftReturned  = "draft.returned"
	EvFilingApproved = "filing.approved"
	EvFileSent       = "file.transmitted"
	EvAckReceived    = "ack.received"
	EvAckRejected    = "ack.rejected"
)

// Case statuses (sar_case.status).
const (
	CaseOpen        = "open"
	CaseNoSARReview = "no_sar_review" // proposed no-SAR, waiting for an officer
	CaseNoSAR       = "no_sar"
	CaseSAR         = "sar"
)

// Case is one row of the tracker: a sar_case plus its newest filing and the
// stage the case_tracker view derives.
type Case struct {
	ID                 string         `json:"id"`
	BankID             string         `json:"bank_id"`
	CaseID             string         `json:"case_id"`
	Source             string         `json:"source"`
	Status             string         `json:"status"`
	Assignee           string         `json:"assignee,omitempty"`
	Priority           string         `json:"priority"`
	AlertAt            *time.Time     `json:"alert_at,omitempty"`
	DetectedAt         *time.Time     `json:"detected_at,omitempty"`
	DetectionConfirmed bool           `json:"detection_confirmed"`
	SuspectKnown       bool           `json:"suspect_known"`
	DueAt              *time.Time     `json:"due_at,omitempty"`
	ReviewDueAt        *time.Time     `json:"review_due_at,omitempty"`
	Subject            string         `json:"subject"`
	Amount             *float64       `json:"amount,omitempty"`
	Category           string         `json:"category"`
	Data               map[string]any `json:"data,omitempty"`
	DecisionReason     string         `json:"decision_reason,omitempty"`
	ProposedBy         string         `json:"proposed_by,omitempty"`
	DecidedBy          string         `json:"decided_by,omitempty"`
	DecidedAt          *time.Time     `json:"decided_at,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	// From the view.
	FilingID     string `json:"filing_id,omitempty"`
	FilingStatus string `json:"filing_status,omitempty"`
	FilingType   string `json:"filing_type,omitempty"`
	BSAID        string `json:"bsa_id,omitempty"`
	Stage        string `json:"stage"`
	Overdue      bool   `json:"overdue"`
	ReviewDue    bool   `json:"review_due"`
}

// Connector is a per-bank token for a system that pushes cases.
type Connector struct {
	ID         string     `json:"id"`
	BankID     string     `json:"bank_id"`
	Name       string     `json:"name"`
	TokenHint  string     `json:"token_hint"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

// Case and intake events.
const (
	EvCaseCreated      = "case.created"
	EvCaseUpdated      = "case.updated"
	EvCaseImport       = "case.import"
	EvCaseSARStarted   = "case.sar_started"
	EvCaseNoSARPropose = "case.no_sar_proposed"
	EvCaseNoSAR        = "case.closed_no_sar"
	EvCaseNoSARReject  = "case.no_sar_rejected"
	EvCaseReopened     = "case.reopened"
	EvCaseExported     = "case.exported"
	EvMappingSaved     = "mapping.saved"
	EvConnectorAdded   = "connector.created"
	EvConnectorRevoked = "connector.revoked"
)
