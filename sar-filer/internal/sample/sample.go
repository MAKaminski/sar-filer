// Package sample holds invented example data: two banks and the cases the
// blueprint's prototype shows. Nothing here is real SAR data.
package sample

import (
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
)

// ExampleCommunityBank is the live tenant of the prototype.
func ExampleCommunityBank(localDir string) *model.Bank {
	return &model.Bank{
		LegalName: "Example Community Bank", TIN: "58-1234567", Regulator: "FRB", RSSDID: "1234567",
		Environment: model.EnvProduction, SetupStatus: model.SetupLive,
		Config: model.BankConfig{
			Version: 1, Environment: model.EnvProduction,
			FilingInstitution: model.Institution{LegalName: "Example Community Bank", TIN: "58-1234567", Regulator: "FRB", RSSDID: "1234567",
				Street: "100 Example Ave", City: "Atlanta", State: "GA", ZIP: "30303", Country: "US", Phone: "404-555-0100"},
			ContactOffice: model.ContactOffice{Name: "BSA Department", Phone: "4045550100"},
			Transmitter:   "bank",
			Transport:     model.Transport{Mode: "sandbox_local", User: "ECB01", LocalDir: localDir, Folders: model.Folders{Inbox: "inbox", Acks: "acks"}},
			Approval:      model.Approval{Approvers: []string{"m.chen"}, FourEyes: true},
			Roles:         model.Roles{Officers: []string{"m.chen"}, Analysts: []string{"a.rivera"}, Admins: []string{"j.ortiz"}},
			TestFiling:    model.TestFiling{Required: model.TestReportsRequired, Sent: 25, Accepted: 25},
		},
	}
}

// PeachtreeSavings is the bank the wizard adds, still in sandbox.
func PeachtreeSavings(localDir string) *model.Bank {
	return &model.Bank{
		LegalName: "Peachtree Savings", TIN: "58-0000000", Regulator: "FDIC", RSSDID: "7654321",
		Environment: model.EnvSandbox, SetupStatus: model.SetupDraft,
		Config: model.BankConfig{
			Version: 1, Environment: model.EnvSandbox,
			FilingInstitution: model.Institution{LegalName: "Peachtree Savings", TIN: "58-0000000", Regulator: "FDIC", RSSDID: "7654321",
				Street: "200 Peachtree St", City: "Atlanta", State: "GA", ZIP: "30303", Country: "US", Phone: "404-555-0142"},
			ContactOffice: model.ContactOffice{Name: "BSA Department", Phone: "4045550142"},
			Transmitter:   "bank",
			Transport:     model.Transport{Mode: "sandbox_local", User: "PSAV01", LocalDir: localDir, Folders: model.Folders{Inbox: "inbox", Acks: "acks"}, SSHKey: "secret://peachtree/sdtm_key"},
			Approval:      model.Approval{Approvers: []string{"k.walsh", "d.mills"}, FourEyes: true},
			Roles:         model.Roles{Officers: []string{"k.walsh", "d.mills"}, Analysts: []string{"a.rivera"}, Admins: []string{"j.ortiz"}},
			Webhook:       model.Webhook{URL: "https://cases.peachtree.example/hooks/sar", Secret: "secret://peachtree/webhook"},
			TestFiling:    model.TestFiling{Required: model.TestReportsRequired, Sent: 18, Accepted: 18},
		},
	}
}

func fld(path string, v any, source, status string, ev ...string) model.Field {
	return model.Field{Path: path, Value: v, Source: source, Evidence: ev, Status: status, SetAt: time.Date(2026, 12, 19, 15, 2, 40, 0, time.UTC)}
}

// CaseC1042 is the structuring case: 15 of 17 required confirmed, DOB missing,
// amount set by an agent but not confirmed.
func CaseC1042() model.Fields {
	c := model.FieldConfirmed
	u := model.FieldUnconfirmed
	f := model.Fields{}
	for _, x := range []model.Field{
		fld("report.type", "initial", "config", c),
		fld("report.detected_at", "2026-12-15", "user:a.rivera", c),
		fld("activity.date_from", "2026-11-03", "agent:txn-discovery", c, "load:txns_C-1042.json#rows=1-14"),
		fld("activity.date_to", "2026-12-01", "agent:txn-discovery", c, "load:txns_C-1042.json#rows=1-14"),
		fld("activity.amount", 48600.0, "agent:txn-discovery", u, "load:txns_C-1042.json#rows=1-14"),
		fld("activity.transaction_count", 14.0, "agent:txn-discovery", c, "load:txns_C-1042.json#rows=1-14"),
		fld("activity.category", "structuring", "agent:txn-discovery", c, "load:txns_C-1042.json#pattern=sub-ctr-cash"),
		fld("activity.subtype", "cash", "agent:txn-discovery", c, "load:txns_C-1042.json#pattern=sub-ctr-cash"),
		fld("subjects[0].last_name", "Pike", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].first_name", "Jordan", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].tin", "000-00-4410", "load:kyc_2026-12-19.csv", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].address.street", "41 Example Rd", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].address.city", "Decatur", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].address.state", "GA", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].address.zip", "30030", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].address.country", "US", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("subjects[0].relationship", "customer", "agent:kyc-discovery", c, "load:kyc_2026-12-19.csv#row=812"),
		fld("where.branch", "Midtown + 2 more", "agent:txn-discovery", c, "load:txns_C-1042.json#branches"),
		fld("narrative.text", "Between 2026-11-03 and 2026-12-01, the subject made 14 cash deposits of $3,100 to $3,900 at three branches, totaling $48,600. Each deposit was below the $10,000 currency transaction reporting threshold. The deposits occurred on consecutive business days and the subject declined to answer a teller's question about the source of funds on 2026-11-20.", "agent:narrative", c, "load:txns_C-1042.json#rows=1-14"),
	} {
		f[x.Path] = x
	}
	return f
}

// Complete returns a copy of fields with every required value confirmed so a
// file can be built (used by tests and the wizard's fake test reports).
func Complete(f model.Fields) model.Fields {
	out := model.Fields{}
	for k, v := range f {
		v.Status = model.FieldConfirmed
		out[k] = v
	}
	if _, ok := out["subjects[0].dob"]; !ok {
		out["subjects[0].dob"] = fld("subjects[0].dob", "1984-06-02", "user:a.rivera", model.FieldConfirmed)
	}
	return out
}

// CaseC0988 is the elder fraud case with no identified subject.
func CaseC0988() model.Fields {
	c := model.FieldConfirmed
	u := model.FieldUnconfirmed
	f := model.Fields{}
	for _, x := range []model.Field{
		fld("report.type", "initial", "config", c),
		fld("report.detected_at", "2026-11-30", "user:a.rivera", c),
		fld("activity.date_from", "2026-10-12", "agent:txn-discovery", u, "load:txns_C-0988.json"),
		fld("activity.date_to", "2026-11-28", "agent:txn-discovery", u, "load:txns_C-0988.json"),
		fld("activity.amount", 12250.0, "agent:txn-discovery", u, "load:txns_C-0988.json"),
		fld("activity.category", "other", "agent:txn-discovery", c, "load:txns_C-0988.json"),
		fld("activity.subtype", "elder", "agent:txn-discovery", c, "load:txns_C-0988.json"),
		fld("subjects[0].last_name", "Unknown", "agent:kyc-discovery", u),
		fld("subjects[0].first_name", "", "agent:kyc-discovery", model.FieldMissing),
		fld("subjects[0].tin_unknown", true, "agent:kyc-discovery", u),
		fld("subjects[0].dob_unknown", true, "agent:kyc-discovery", u),
		fld("subjects[0].address.unknown", true, "agent:kyc-discovery", u),
		fld("where.branch", "Decatur", "agent:txn-discovery", c, "load:txns_C-0988.json"),
		fld("narrative.text", "An 81-year-old customer made six wire transfers to a newly added payee after phone contact from a person claiming to be a relative.", "agent:narrative", u),
	} {
		f[x.Path] = x
	}
	return f
}

// CaseC0951 is the check fraud case that was accepted.
func CaseC0951() model.Fields {
	c := model.FieldConfirmed
	f := model.Fields{}
	for _, x := range []model.Field{
		fld("report.type", "initial", "config", c),
		fld("report.detected_at", "2026-11-20", "user:a.rivera", c),
		fld("activity.date_from", "2026-11-04", "agent:txn-discovery", c, "load:txns_C-0951.json"),
		fld("activity.date_to", "2026-11-18", "agent:txn-discovery", c, "load:txns_C-0951.json"),
		fld("activity.amount", 7900.0, "agent:txn-discovery", c, "load:txns_C-0951.json"),
		fld("activity.category", "fraud", "agent:txn-discovery", c),
		fld("activity.subtype", "check", "agent:txn-discovery", c),
		fld("subjects[0].last_name", "Lake", "agent:kyc-discovery", c, "load:kyc_2026-11-20.csv#row=77"),
		fld("subjects[0].first_name", "R.", "agent:kyc-discovery", c, "load:kyc_2026-11-20.csv#row=77"),
		fld("subjects[0].tin", "000-00-7788", "load:kyc_2026-11-20.csv", c),
		fld("subjects[0].dob", "1990-02-11", "load:kyc_2026-11-20.csv", c),
		fld("subjects[0].address.street", "9 Sample St", "agent:kyc-discovery", c),
		fld("subjects[0].address.city", "Atlanta", "agent:kyc-discovery", c),
		fld("subjects[0].address.state", "GA", "agent:kyc-discovery", c),
		fld("subjects[0].address.zip", "30308", "agent:kyc-discovery", c),
		fld("subjects[0].address.country", "US", "agent:kyc-discovery", c),
		fld("where.branch", "Midtown", "agent:txn-discovery", c),
		fld("narrative.text", "Three altered checks totaling $7,900 were deposited by mobile capture and the funds withdrawn in cash the following day.", "user:a.rivera", c),
	} {
		f[x.Path] = x
	}
	return f
}
