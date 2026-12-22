package rules

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// IntakeTarget is one field a bank's case export can map onto. Path is the SAR
// field it prefills (unconfirmed) when a SAR is started; Case fields drive the
// tracker and the deadline. Synonyms suggest a mapping from column headers:
// deterministic, no model.
type IntakeTarget struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Path     string   `json:"path,omitempty"`
	Kind     string   `json:"kind"` // text | date | amount | bool | name | scenario | priority
	Synonyms []string `json:"synonyms"`
	Help     string   `json:"help,omitempty"`
}

// IntakeTargets is the import vocabulary, in the order the mapping screen shows it.
var IntakeTargets = []IntakeTarget{
	{Key: "case_id", Label: "Case or alert ID", Kind: "text", Synonyms: []string{"case id", "case", "case number", "case no", "alert id", "alert", "alert number", "investigation id", "id", "reference"}, Help: "Required. Re-importing the same ID updates an open case."},
	{Key: "subject_name", Label: "Subject full name", Kind: "name", Synonyms: []string{"customer name", "name", "subject", "subject name", "account holder", "party name", "client name", "full name"}, Help: "Split into first and last name; businesses go to the entity name."},
	{Key: "subject_first_name", Label: "Subject first name", Path: "subjects[0].first_name", Kind: "text", Synonyms: []string{"first name", "given name", "first"}},
	{Key: "subject_last_name", Label: "Subject last name or entity", Path: "subjects[0].last_name", Kind: "text", Synonyms: []string{"last name", "surname", "family name", "entity name", "business name"}},
	{Key: "subject_type", Label: "Individual or business", Path: "subjects[0].is_entity", Kind: "bool", Synonyms: []string{"customer type", "party type", "subject type", "entity type", "type"}},
	{Key: "tin", Label: "SSN / EIN / TIN", Path: "subjects[0].tin", Kind: "text", Synonyms: []string{"ssn", "ein", "tin", "ssn/ein", "tax id", "taxpayer id", "ssn/tin"}},
	{Key: "dob", Label: "Date of birth", Path: "subjects[0].dob", Kind: "date", Synonyms: []string{"date of birth", "dob", "birth date", "birthdate"}},
	{Key: "street", Label: "Street address", Path: "subjects[0].address.street", Kind: "text", Synonyms: []string{"address", "street", "address line 1", "address 1", "street address"}},
	{Key: "city", Label: "City", Path: "subjects[0].address.city", Kind: "text", Synonyms: []string{"city", "town"}},
	{Key: "state", Label: "State", Path: "subjects[0].address.state", Kind: "text", Synonyms: []string{"state", "st", "province"}},
	{Key: "zip", Label: "ZIP", Path: "subjects[0].address.zip", Kind: "text", Synonyms: []string{"zip", "zip code", "postal code", "postcode"}},
	{Key: "country", Label: "Country", Path: "subjects[0].address.country", Kind: "text", Synonyms: []string{"country", "country code"}},
	{Key: "phone", Label: "Phone", Path: "subjects[0].phone", Kind: "text", Synonyms: []string{"phone", "phone number", "telephone"}},
	{Key: "relationship", Label: "Relationship to bank", Path: "subjects[0].relationship", Kind: "text", Synonyms: []string{"relationship", "relationship to bank"}},
	{Key: "account", Label: "Account number", Kind: "text", Synonyms: []string{"account", "account number", "account no", "acct", "acct no"}},
	{Key: "amount", Label: "Total amount", Path: "activity.amount", Kind: "amount", Synonyms: []string{"total amount", "amount", "total", "sum", "suspicious amount", "dollar amount"}},
	{Key: "date_from", Label: "Activity start", Path: "activity.date_from", Kind: "date", Synonyms: []string{"activity start", "start date", "from", "from date", "first transaction", "period start"}},
	{Key: "date_to", Label: "Activity end", Path: "activity.date_to", Kind: "date", Synonyms: []string{"activity end", "end date", "to", "to date", "last transaction", "period end"}},
	{Key: "txn_count", Label: "Transaction count", Path: "activity.transaction_count", Kind: "amount", Synonyms: []string{"txn count", "transaction count", "transactions", "count", "# transactions"}},
	{Key: "scenario", Label: "Scenario / activity type", Kind: "scenario", Synonyms: []string{"scenario", "rule", "typology", "activity type", "alert type", "suspicious activity", "category"}, Help: "Matched to a FinCEN activity type and subtype by keywords; you confirm it on the draft."},
	{Key: "branch", Label: "Branch", Path: "where.branch", Kind: "text", Synonyms: []string{"branch", "office", "location", "branch name"}},
	{Key: "branch_address", Label: "Branch address", Path: "where.branch_address", Kind: "text", Synonyms: []string{"branch address", "office address"}},
	{Key: "alert_date", Label: "Alert date", Kind: "date", Synonyms: []string{"alert date", "created", "created date", "generated", "date generated", "alert created"}},
	{Key: "detected_at", Label: "Date detected", Kind: "date", Synonyms: []string{"date detected", "detected", "detection date", "determination date"}, Help: "Starts the 30-day clock. If you only have the alert date it is used, marked unconfirmed until a person confirms it."},
	{Key: "assignee", Label: "Assigned analyst", Kind: "text", Synonyms: []string{"assignee", "assigned to", "analyst", "owner", "investigator"}},
	{Key: "priority", Label: "Priority", Kind: "priority", Synonyms: []string{"priority", "risk", "risk level", "severity"}},
	{Key: "notes", Label: "Notes", Kind: "text", Synonyms: []string{"notes", "analyst notes", "comments", "description", "summary", "alert description"}},
}

// IntakeTarget looks a target up by key.
func IntakeTargetFor(key string) (IntakeTarget, bool) {
	for _, t := range IntakeTargets {
		if t.Key == key {
			return t, true
		}
	}
	return IntakeTarget{}, false
}

var nonWord = regexp.MustCompile(`[^a-z0-9#/]+`)

func normHeader(h string) string {
	return strings.TrimSpace(nonWord.ReplaceAllString(strings.ToLower(h), " "))
}

// SuggestMapping maps column headers to targets: exact synonym first, then a
// header that contains a synonym of two or more words. Each target is used once.
func SuggestMapping(headers []string) map[string]string {
	out := map[string]string{}
	used := map[string]bool{}
	pass := func(match func(h, syn string) bool) {
		for _, h := range headers {
			if _, done := out[h]; done {
				continue
			}
			nh := normHeader(h)
			for _, t := range IntakeTargets {
				if used[t.Key] {
					continue
				}
				for _, syn := range t.Synonyms {
					if match(nh, syn) {
						out[h], used[t.Key] = t.Key, true
						break
					}
				}
				if _, done := out[h]; done {
					break
				}
			}
		}
	}
	pass(func(h, syn string) bool { return h == syn })
	pass(func(h, syn string) bool { return strings.Contains(syn, " ") && strings.Contains(h, syn) })
	return out
}

// ParseDate accepts the date shapes bank exports use.
func ParseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02", "1/2/2006", "01/02/2006", "2006/01/02", "01-02-2006", "Jan 2, 2006", "2 Jan 2006", "2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("not a date: %q", s)
}

var entityWords = regexp.MustCompile(`(?i)\b(llc|l\.l\.c\.|inc|inc\.|corp|corporation|co|company|ltd|lp|llp|fund|bank|trust|foundation|group|holdings|partners|church|association)\b`)

// SplitName returns first, last and whether the name is an entity.
func SplitName(full string, entityHint *bool) (first, last string, entity bool) {
	full = strings.Join(strings.Fields(full), " ")
	entity = entityWords.MatchString(full)
	if entityHint != nil {
		entity = *entityHint
	}
	if entity {
		return "", full, true
	}
	if i := strings.Index(full, ","); i > 0 { // "Pike, Jordan"
		return strings.TrimSpace(full[i+1:]), strings.TrimSpace(full[:i]), false
	}
	parts := strings.Fields(full)
	if len(parts) == 1 {
		return "", parts[0], false
	}
	return strings.Join(parts[:len(parts)-1], " "), parts[len(parts)-1], false
}

// scenarioRules map keywords in a scenario name to a FinCEN category and
// subtype. First match wins; order matters.
var scenarioRules = []struct {
	re            *regexp.Regexp
	category, sub string
}{
	{regexp.MustCompile(`(?i)structur|below ctr|ctr avoid|under \$?10,?000`), "structuring", "cash"},
	{regexp.MustCompile(`(?i)elder|senior exploit`), "other", "elder"},
	{regexp.MustCompile(`(?i)identity theft|synthetic id`), "other", "identity_theft"},
	{regexp.MustCompile(`(?i)account takeover|ato\b`), "other", "account_takeover"},
	{regexp.MustCompile(`(?i)counterfeit|check fraud|check kit`), "fraud", "check"},
	{regexp.MustCompile(`(?i)wire fraud|bec|business email`), "fraud", "wire"},
	{regexp.MustCompile(`(?i)ach fraud|\bach\b`), "fraud", "ach"},
	{regexp.MustCompile(`(?i)card fraud|debit card|credit card`), "fraud", "card"},
	{regexp.MustCompile(`(?i)loan fraud`), "fraud", "consumer_loan"},
	{regexp.MustCompile(`(?i)embezzl|insider theft`), "other", "embezzlement"},
	{regexp.MustCompile(`(?i)funnel`), "money_laundering", "funnel"},
	{regexp.MustCompile(`(?i)trade.based`), "money_laundering", "trade_based"},
	{regexp.MustCompile(`(?i)wire|eft|swift`), "money_laundering", "wire"},
	{regexp.MustCompile(`(?i)rapid movement|pass.through|in.and.out|out of pattern|unusual`), "money_laundering", "out_of_pattern"},
	{regexp.MustCompile(`(?i)multiple accounts`), "money_laundering", "multiple_accounts"},
	{regexp.MustCompile(`(?i)source of funds`), "money_laundering", "source_of_funds"},
	{regexp.MustCompile(`(?i)false (id|document)|fake id|mismatched id`), "identification", "false_id"},
	{regexp.MustCompile(`(?i)cyber|hack|ransomware`), "cyber", "against_fi"},
	{regexp.MustCompile(`(?i)no (apparent )?(economic|business) purpose`), "other", "no_economic_purpose"},
	{regexp.MustCompile(`(?i)fraud`), "fraud", "other"},
	{regexp.MustCompile(`(?i)launder`), "money_laundering", "other"},
}

// MatchScenario returns the category and subtype for a scenario name, ok=false
// when only the catch-all applies.
func MatchScenario(s string) (category, subtype string, ok bool) {
	for _, r := range scenarioRules {
		if r.re.MatchString(s) {
			return r.category, r.sub, true
		}
	}
	return "other", "other", false
}

// NormalizeIntake turns one mapped row into clean values keyed by intake key.
// Bad cells become warnings, never a failed row; only a missing case ID skips it.
func NormalizeIntake(in map[string]any) (map[string]any, []string) {
	out := map[string]any{}
	var warns []string
	str := func(v any) string {
		switch t := v.(type) {
		case nil:
			return ""
		case string:
			return strings.TrimSpace(t)
		case float64:
			return strconv.FormatFloat(t, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(t)
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
	var entityHint *bool
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t, ok := IntakeTargetFor(k)
		if !ok {
			warns = append(warns, fmt.Sprintf("unknown field %q ignored", k))
			continue
		}
		s := str(in[k])
		if s == "" || strings.EqualFold(s, "unknown") || strings.EqualFold(s, "n/a") {
			continue
		}
		switch t.Kind {
		case "date":
			d, err := ParseDate(s)
			if err != nil {
				warns = append(warns, fmt.Sprintf("%s: %v", t.Label, err))
				continue
			}
			out[k] = d.Format("2006-01-02")
		case "amount":
			f, err := strconv.ParseFloat(strings.NewReplacer("$", "", ",", "", " ", "").Replace(s), 64)
			if err != nil || f < 0 {
				warns = append(warns, fmt.Sprintf("%s: not an amount: %q", t.Label, s))
				continue
			}
			out[k] = f
		case "bool": // subject_type
			l := strings.ToLower(s)
			switch {
			case strings.Contains(l, "business") || strings.Contains(l, "entity") || strings.Contains(l, "org") || strings.Contains(l, "corp") || l == "true" || l == "yes":
				b := true
				entityHint, out[k] = &b, true
			case strings.Contains(l, "individual") || strings.Contains(l, "person") || strings.Contains(l, "consumer") || l == "false" || l == "no":
				b := false
				entityHint, out[k] = &b, false
			default:
				warns = append(warns, fmt.Sprintf("%s: not individual or business: %q", t.Label, s))
			}
		case "priority":
			l := strings.ToLower(s)
			switch {
			case strings.HasPrefix(l, "h") || l == "1" || strings.Contains(l, "critical"):
				out[k] = "high"
			case strings.HasPrefix(l, "l") || l == "3":
				out[k] = "low"
			default:
				out[k] = "normal"
			}
		default:
			out[k] = s
		}
	}
	if full, ok := out["subject_name"].(string); ok {
		first, last, entity := SplitName(full, entityHint)
		if _, set := out["subject_first_name"]; !set && first != "" {
			out["subject_first_name"] = first
		}
		if _, set := out["subject_last_name"]; !set {
			out["subject_last_name"] = last
		}
		if _, set := out["subject_type"]; !set {
			out["subject_type"] = entity
		}
	}
	if sc, ok := out["scenario"].(string); ok {
		cat, sub, matched := MatchScenario(sc)
		out["category"], out["subtype"] = cat, sub
		if !matched {
			warns = append(warns, fmt.Sprintf("scenario %q not recognized; set to Other, confirm on the draft", sc))
		}
	}
	if rel, ok := out["relationship"].(string); ok {
		l := strings.ToLower(rel)
		switch {
		case strings.Contains(l, "employ"):
			out["relationship"] = "employee"
		case strings.Contains(l, "customer") || strings.Contains(l, "member") || strings.Contains(l, "client"):
			out["relationship"] = "customer"
		case l == "none":
			out["relationship"] = "none"
		default:
			out["relationship"] = "other"
		}
	}
	return out, warns
}

// IntakeToFields lists the SAR field values an intake row prefills.
func IntakeToFields(v map[string]any) map[string]any {
	out := map[string]any{}
	for _, t := range IntakeTargets {
		if t.Path == "" {
			continue
		}
		if x, ok := v[t.Key]; ok {
			out[t.Path] = x
		}
	}
	if c, ok := v["category"]; ok {
		out["activity.category"] = c
		out["activity.subtype"] = v["subtype"]
	}
	return out
}

// CategoryLabel is "Structuring · Transaction(s) below CTR threshold".
func CategoryLabel(cat, sub string) string {
	c, ok := Categories[cat]
	if !ok {
		return cat
	}
	if st, ok := c.Subtypes[sub]; ok {
		return c.Label + " · " + st.Label
	}
	return c.Label
}
