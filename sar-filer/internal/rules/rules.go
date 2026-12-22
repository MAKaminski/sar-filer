// Package rules is Tier 0: deterministic checks that decide whether a draft is
// ready. No model is called here. The filing path never calls a model.
package rules

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
)

// Spec describes one known field path: what it is, whether it is required,
// and how to validate a value. The blueprint's "Minimum dataset" is the set
// of Required specs (17 of them for a one-subject SAR).
type Spec struct {
	Path     string   `json:"path"`
	Group    string   `json:"group"` // Report | Activity | Subjects | Where | Narrative
	Label    string   `json:"label"`
	Required bool     `json:"required"`
	Kind     string   `json:"kind"` // text | date | amount | enum | bool
	Enum     []string `json:"enum,omitempty"`
	// UnknownFlag is a sibling bool path that satisfies the requirement when
	// the value is genuinely unknown (FinCEN's "unknown" indicators).
	UnknownFlag string `json:"unknown_flag,omitempty"`
	FilledBy    string `json:"filled_by"`
}

var subjectIdx = regexp.MustCompile(`^subjects\[(\d+)\]\.(.+)$`)

// Specs is the field schema. Subject paths are templates on subjects[0]; the
// same rules apply to subjects[n].
var Specs = []Spec{
	{Path: "report.type", Group: "Report", Label: "Report type", Required: true, Kind: "enum", Enum: []string{"initial", "correct", "continuing"}, FilledBy: "System"},
	{Path: "report.prior_bsa_id", Group: "Report", Label: "Prior BSA ID", Kind: "text", FilledBy: "System"},
	{Path: "report.detected_at", Group: "Report", Label: "Date detected", Kind: "date", FilledBy: "System"},

	{Path: "activity.date_from", Group: "Activity", Label: "Activity from", Required: true, Kind: "date", FilledBy: "Transaction agent"},
	{Path: "activity.date_to", Group: "Activity", Label: "Activity to", Required: true, Kind: "date", FilledBy: "Transaction agent"},
	{Path: "activity.amount", Group: "Activity", Label: "Total amount", Required: true, Kind: "amount", FilledBy: "Transaction agent"},
	{Path: "activity.category", Group: "Activity", Label: "Activity type", Required: true, Kind: "enum", Enum: categoryKeys(), FilledBy: "Transaction agent"},
	{Path: "activity.subtype", Group: "Activity", Label: "Activity subtype", Required: true, Kind: "enum", Enum: subtypeKeys(), FilledBy: "Transaction agent"},
	{Path: "activity.transaction_count", Group: "Activity", Label: "Linked transactions", Kind: "amount", FilledBy: "Transaction agent"},

	{Path: "subjects[0].last_name", Group: "Subjects", Label: "Subject last name / entity", Required: true, Kind: "text", FilledBy: "KYC agent"},
	{Path: "subjects[0].first_name", Group: "Subjects", Label: "Subject first name", Required: true, Kind: "text", UnknownFlag: "subjects[0].is_entity", FilledBy: "KYC agent"},
	{Path: "subjects[0].is_entity", Group: "Subjects", Label: "Subject is an entity", Kind: "bool", FilledBy: "KYC agent"},
	{Path: "subjects[0].tin", Group: "Subjects", Label: "Subject TIN", Required: true, Kind: "text", UnknownFlag: "subjects[0].tin_unknown", FilledBy: "KYC agent"},
	{Path: "subjects[0].tin_unknown", Group: "Subjects", Label: "TIN unknown", Kind: "bool", FilledBy: "KYC agent"},
	{Path: "subjects[0].dob", Group: "Subjects", Label: "Subject date of birth", Required: true, Kind: "date", UnknownFlag: "subjects[0].dob_unknown", FilledBy: "KYC agent"},
	{Path: "subjects[0].dob_unknown", Group: "Subjects", Label: "DOB unknown", Kind: "bool", FilledBy: "KYC agent"},
	{Path: "subjects[0].address.street", Group: "Subjects", Label: "Subject street", Required: true, Kind: "text", UnknownFlag: "subjects[0].address.unknown", FilledBy: "KYC agent"},
	{Path: "subjects[0].address.city", Group: "Subjects", Label: "Subject city", Required: true, Kind: "text", UnknownFlag: "subjects[0].address.unknown", FilledBy: "KYC agent"},
	{Path: "subjects[0].address.state", Group: "Subjects", Label: "Subject state", Required: true, Kind: "text", UnknownFlag: "subjects[0].address.unknown", FilledBy: "KYC agent"},
	{Path: "subjects[0].address.zip", Group: "Subjects", Label: "Subject ZIP", Required: true, Kind: "text", UnknownFlag: "subjects[0].address.unknown", FilledBy: "KYC agent"},
	{Path: "subjects[0].address.country", Group: "Subjects", Label: "Subject country", Required: true, Kind: "text", UnknownFlag: "subjects[0].address.unknown", FilledBy: "KYC agent"},
	{Path: "subjects[0].address.unknown", Group: "Subjects", Label: "Address unknown", Kind: "bool", FilledBy: "KYC agent"},
	{Path: "subjects[0].phone", Group: "Subjects", Label: "Subject phone", Kind: "text", FilledBy: "KYC agent"},
	{Path: "subjects[0].relationship", Group: "Subjects", Label: "Relationship to bank", Kind: "enum", Enum: []string{"customer", "employee", "none", "other"}, FilledBy: "KYC agent"},

	{Path: "where.branch", Group: "Where", Label: "Branch or office", Required: true, Kind: "text", FilledBy: "Agent"},
	{Path: "where.branch_address", Group: "Where", Label: "Branch address", Kind: "text", FilledBy: "Agent"},

	{Path: "narrative.text", Group: "Narrative", Label: "Narrative", Required: true, Kind: "text", FilledBy: "Agent draft, analyst"},
}

// Category maps a human activity category to FinCEN's SuspiciousActivityTypeID
// and lists its subtypes. Codes follow the FinCEN SAR XML User Guide (Report
// 111); verify against the current guide before production.
type Category struct {
	TypeID   int                `json:"type_id"`
	Label    string             `json:"label"`
	Subtypes map[string]Subtype `json:"subtypes"`
}
type Subtype struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

var Categories = map[string]Category{
	"structuring": {TypeID: 1, Label: "Structuring", Subtypes: map[string]Subtype{
		"cash":              {114, "Transaction(s) below CTR threshold"},
		"recordkeeping":     {113, "Transaction(s) below BSA recordkeeping threshold"},
		"alters_ctr":        {111, "Alters or cancels transaction to avoid CTR requirement"},
		"alters_recordkeep": {106, "Alters or cancels transaction to avoid BSA recordkeeping requirement"},
		"inquiry":           {112, "Suspicious inquiry about BSA reporting or recordkeeping"},
		"other":             {1999, "Other"},
	}},
	"fraud": {TypeID: 3, Label: "Fraud", Subtypes: map[string]Subtype{
		"ach": {301, "ACH"}, "business_loan": {304, "Business loan"}, "check": {305, "Check"},
		"consumer_loan": {308, "Consumer loan"}, "card": {309, "Credit/Debit card"}, "healthcare": {310, "Healthcare"},
		"mail": {312, "Mail"}, "mass_marketing": {320, "Mass-marketing"}, "pyramid": {321, "Pyramid scheme"},
		"wire": {322, "Wire"}, "ponzi": {323, "Ponzi scheme"}, "securities": {324, "Securities fraud"},
		"advance_fee": {325, "Advance fee"}, "other": {3999, "Other"},
	}},
	"identification": {TypeID: 4, Label: "Identification / documentation", Subtypes: map[string]Subtype{
		"name_change": {401, "Changes spelling or arrangement of name"}, "shared_identity": {402, "Multiple individuals with same or similar identities"},
		"false_docs": {403, "Provided questionable or false documentation"}, "refused_docs": {404, "Refused or avoided request for documentation"},
		"multiple_identities": {405, "Single individual with multiple identities"}, "false_id": {409, "Provided questionable or false identification"}, "other": {4999, "Other"},
	}},
	"other": {TypeID: 8, Label: "Other suspicious activity", Subtypes: map[string]Subtype{
		"account_takeover": {801, "Account takeover"}, "bribery": {804, "Bribery or gratuity"}, "counterfeit": {805, "Counterfeit instruments"},
		"elder": {806, "Elder financial exploitation"}, "embezzlement": {807, "Embezzlement/theft/disappearance of funds"}, "forgery": {808, "Forgeries"},
		"human_smuggling": {809, "Human smuggling"}, "identity_theft": {812, "Identity theft"}, "misuse_position": {821, "Misuse of position or self-dealing"},
		"ivts": {822, "Suspicious use of informal value transfer system"}, "multiple_locations": {823, "Suspicious use of multiple transaction locations"},
		"no_economic_purpose": {824, "Transaction with no apparent economic, business, or lawful purpose"}, "other": {8999, "Other"},
	}},
	"money_laundering": {TypeID: 9, Label: "Money laundering", Subtypes: map[string]Subtype{
		"bill_exchange": {901, "Exchanges small bills for large bills or vice versa"}, "funnel": {903, "Funnel account"},
		"source_of_funds": {905, "Suspicion concerning the source of funds"}, "wire": {908, "Suspicious EFT/wire transfers"},
		"currency_exchange": {909, "Suspicious exchange of currencies"}, "multiple_accounts": {911, "Suspicious use of multiple accounts"},
		"out_of_pattern": {913, "Transaction out of pattern for customer(s)"}, "trade_based": {920, "Trade-based money laundering"}, "other": {9999, "Other"},
	}},
	"cyber": {TypeID: 12, Label: "Cyber event", Subtypes: map[string]Subtype{
		"against_fi": {1201, "Against financial institution(s)"}, "against_customer": {1202, "Against financial institution customer(s)"}, "other": {12999, "Other"},
	}},
}

func categoryKeys() []string {
	ks := make([]string, 0, len(Categories))
	for k := range Categories {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
func subtypeKeys() []string {
	set := map[string]bool{}
	for _, c := range Categories {
		for k := range c.Subtypes {
			set[k] = true
		}
	}
	ks := make([]string, 0, len(set))
	for k := range set {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// Lookup returns the spec for a path, normalising subjects[n] to subjects[0].
func Lookup(path string) (Spec, bool) {
	norm := path
	if m := subjectIdx.FindStringSubmatch(path); m != nil {
		norm = "subjects[0]." + m[2]
	}
	for _, s := range Specs {
		if s.Path == norm {
			s.Path = path
			if s.UnknownFlag != "" && norm != path {
				s.UnknownFlag = strings.Replace(s.UnknownFlag, "subjects[0]", path[:strings.Index(path, "]")+1], 1)
			}
			return s, true
		}
	}
	return Spec{}, false
}

// ValidateValue checks a value against its spec. Returns a cleaned value.
func ValidateValue(s Spec, v any) (any, error) {
	switch s.Kind {
	case "bool":
		switch t := v.(type) {
		case bool:
			return t, nil
		case string:
			b, err := strconv.ParseBool(t)
			if err != nil {
				return nil, fmt.Errorf("%s: want true or false", s.Path)
			}
			return b, nil
		}
		return nil, fmt.Errorf("%s: want a boolean", s.Path)
	case "date":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s: want YYYY-MM-DD", s.Path)
		}
		if _, err := time.Parse("2006-01-02", str); err != nil {
			return nil, fmt.Errorf("%s: want YYYY-MM-DD, got %q", s.Path, str)
		}
		return str, nil
	case "amount":
		switch t := v.(type) {
		case float64:
			if t < 0 {
				return nil, fmt.Errorf("%s: must be >= 0", s.Path)
			}
			return t, nil
		case int:
			return float64(t), nil
		case string:
			clean := strings.NewReplacer("$", "", ",", "", " ", "").Replace(t)
			f, err := strconv.ParseFloat(clean, 64)
			if err != nil || f < 0 {
				return nil, fmt.Errorf("%s: want a non-negative number, got %q", s.Path, t)
			}
			return f, nil
		}
		return nil, fmt.Errorf("%s: want a number", s.Path)
	case "enum":
		str, _ := v.(string)
		for _, e := range s.Enum {
			if e == str {
				return str, nil
			}
		}
		return nil, fmt.Errorf("%s: want one of %s, got %q", s.Path, strings.Join(s.Enum, ", "), str)
	default:
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s: want text", s.Path)
		}
		return strings.TrimSpace(str), nil
	}
}

// Issue is one line of the readiness panel.
type Issue struct {
	Path    string `json:"path"`
	Level   string `json:"level"` // missing | confirm | invalid
	Message string `json:"message"`
	Source  string `json:"source,omitempty"`
}

// Readiness is the summary the Draft screen shows: "15 of 17 required".
type Readiness struct {
	Required  int     `json:"required"`
	Confirmed int     `json:"confirmed"`
	Ready     bool    `json:"ready"`
	Issues    []Issue `json:"issues"`
}

func truthy(f model.Fields, path string) bool {
	fl, ok := f[path]
	if !ok {
		return false
	}
	b, _ := fl.Value.(bool)
	return b && fl.Status != model.FieldMissing
}

// Check runs the readiness rules over a draft's fields.
func Check(fields model.Fields) Readiness {
	r := Readiness{Issues: []Issue{}} // [] not null: clients iterate it
	for _, s := range Specs {
		if !s.Required {
			continue
		}
		r.Required++
		fl, ok := fields[s.Path]
		if s.UnknownFlag != "" && truthy(fields, s.UnknownFlag) {
			if uf := fields[s.UnknownFlag]; uf.Status == model.FieldConfirmed {
				r.Confirmed++
			} else {
				r.Issues = append(r.Issues, Issue{Path: s.UnknownFlag, Level: "confirm", Message: s.Label + " marked unknown by " + uf.Source + "; confirm", Source: uf.Source})
			}
			continue
		}
		if !ok || fl.Status == model.FieldMissing || fl.Value == nil || fl.Value == "" {
			msg := s.Label + " missing"
			if s.UnknownFlag != "" {
				msg += " (or tick unknown)"
			}
			r.Issues = append(r.Issues, Issue{Path: s.Path, Level: "missing", Message: msg})
			continue
		}
		if _, err := ValidateValue(s, fl.Value); err != nil {
			r.Issues = append(r.Issues, Issue{Path: s.Path, Level: "invalid", Message: err.Error(), Source: fl.Source})
			continue
		}
		if fl.Status != model.FieldConfirmed {
			r.Issues = append(r.Issues, Issue{Path: s.Path, Level: "confirm", Message: s.Label + " set by " + fl.Source + "; confirm", Source: fl.Source})
			continue
		}
		r.Confirmed++
	}
	// Cross-field rules.
	if from, ok := fields["activity.date_from"]; ok {
		if to, ok2 := fields["activity.date_to"]; ok2 {
			f, _ := from.Value.(string)
			t, _ := to.Value.(string)
			if f != "" && t != "" && t < f {
				r.Issues = append(r.Issues, Issue{Path: "activity.date_to", Level: "invalid", Message: "Activity to is before activity from"})
			}
		}
	}
	if cat, ok := fields["activity.category"]; ok {
		if sub, ok2 := fields["activity.subtype"]; ok2 {
			c, _ := cat.Value.(string)
			s, _ := sub.Value.(string)
			if cc, found := Categories[c]; found && s != "" {
				if _, ok := cc.Subtypes[s]; !ok {
					r.Issues = append(r.Issues, Issue{Path: "activity.subtype", Level: "invalid", Message: fmt.Sprintf("%q is not a subtype of %s", s, cc.Label)})
				}
			}
		}
	}
	if rt, ok := fields["report.type"]; ok {
		if t, _ := rt.Value.(string); t != "initial" {
			if p, ok := fields["report.prior_bsa_id"]; !ok || p.Value == nil || p.Value == "" {
				r.Issues = append(r.Issues, Issue{Path: "report.prior_bsa_id", Level: "missing", Message: "Prior BSA ID is required for a " + t + " report"})
			}
		}
	}
	r.Ready = len(r.Issues) == 0
	return r
}

// DueDate applies 31 CFR 1020.320(b)(3): 30 days from initial detection, or
// 60 when no suspect is identified at detection.
func DueDate(detected time.Time, suspectKnown bool) time.Time {
	if suspectKnown {
		return detected.AddDate(0, 0, 30)
	}
	return detected.AddDate(0, 0, 60)
}

// ContinuingReview is FinCEN's suggested cadence for continuing activity (about every 90 days).
const ContinuingReview = 90 * 24 * time.Hour

// Retention is how long the SAR and supporting evidence are kept, 31 CFR 1020.320(d).
const Retention = 5 * 365 * 24 * time.Hour
