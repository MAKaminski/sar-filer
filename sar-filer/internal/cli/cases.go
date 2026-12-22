package cli

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// addCases reads a CSV (header row) or JSON array of objects, maps columns
// to intake fields (saved mapping, then synonyms, then --map overrides) and
// sends rows in chunks the API accepts, one transaction per chunk.
func addCases(c *Client, file string, flags map[string][]string, wantJSON bool, stdout, stderr io.Writer) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return &ExitError{Code: 1, Msg: err.Error()}
	}
	sum := sha256.Sum256(raw)
	var headers []string
	var rows []map[string]string
	if strings.HasSuffix(strings.ToLower(file), ".json") {
		var objs []map[string]any
		if err := json.Unmarshal(raw, &objs); err != nil {
			return &ExitError{Code: 1, Msg: "JSON must be an array of objects: " + err.Error()}
		}
		seen := map[string]bool{}
		for _, o := range objs {
			r := map[string]string{}
			for k, v := range o {
				if !seen[k] {
					seen[k] = true
					headers = append(headers, k)
				}
				if v != nil {
					r[k] = fmt.Sprint(v)
				}
			}
			rows = append(rows, r)
		}
	} else {
		cr := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(raw), "\ufeff")))
		cr.FieldsPerRecord = -1
		recs, err := cr.ReadAll()
		if err != nil {
			return &ExitError{Code: 1, Msg: "bad CSV: " + err.Error()}
		}
		if len(recs) < 2 {
			return &ExitError{Code: 1, Msg: "CSV needs a header row and at least one data row"}
		}
		headers = recs[0]
		for _, rec := range recs[1:] {
			r := map[string]string{}
			for i, h := range headers {
				if i < len(rec) {
					r[h] = rec[i]
				}
			}
			rows = append(rows, r)
		}
	}
	source := first(flags, "source")
	if source == "" {
		source = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	}
	q := map[string]string{"source": source, "headers": strings.Join(headers, ",")}
	code, out, err := c.Do("GET", "/v1/intake", q, nil, nil)
	if err != nil {
		return &ExitError{Code: 2, Msg: "api unreachable: " + err.Error()}
	}
	if code >= 300 {
		return &ExitError{Code: 1, Msg: fmt.Sprintf("%d: %s", code, out)}
	}
	var intake struct {
		Suggested map[string]string `json:"suggested"`
		Max       int               `json:"max_per_call"`
	}
	json.Unmarshal(out, &intake)
	mapping := intake.Suggested
	if mapping == nil {
		mapping = map[string]string{}
	}
	for _, m := range flags["map"] {
		col, key, ok := strings.Cut(m, "=")
		if !ok {
			return &ExitError{Code: 1, Msg: "--map wants <column>=<field>"}
		}
		if key == "" || key == "-" {
			delete(mapping, col)
		} else {
			mapping[col] = key
		}
	}
	hasID := false
	for _, k := range mapping {
		hasID = hasID || k == "case_id"
	}
	if !hasID {
		return &ExitError{Code: 1, Msg: "no column maps to case_id; add --map '<column>=case_id'"}
	}
	for _, h := range headers {
		if k, ok := mapping[h]; ok {
			fmt.Fprintf(stderr, "  %-22s → %s\n", h, k)
		} else {
			fmt.Fprintf(stderr, "  %-22s   (kept on the case, not mapped)\n", h)
		}
	}
	type caseIn struct {
		Values map[string]any `json:"values"`
		Raw    map[string]any `json:"raw"`
		Row    int            `json:"row"`
	}
	all := make([]caseIn, 0, len(rows))
	for i, r := range rows {
		ci := caseIn{Values: map[string]any{}, Raw: map[string]any{}, Row: i + 2}
		for h, v := range r {
			ci.Raw[h] = v
			if k, ok := mapping[h]; ok {
				ci.Values[k] = v
			}
		}
		all = append(all, ci)
	}
	max := intake.Max
	if max <= 0 {
		max = 500
	}
	total := map[string]any{"created": 0, "updated": 0}
	var skipped, warnings []any
	for start := 0; start < len(all); start += max {
		end := min(start+max, len(all))
		body := map[string]any{"source": source, "file_name": filepath.Base(file), "file_sha256": hex.EncodeToString(sum[:]),
			"mapping": mapping, "save_mapping": flags["save-mapping"] != nil, "dry_run": flags["dry-run"] != nil, "cases": all[start:end]}
		code, out, err := c.Do("POST", "/v1/cases", nil, body, nil)
		if err != nil {
			return &ExitError{Code: 2, Msg: "api unreachable: " + err.Error()}
		}
		if code >= 300 {
			return &ExitError{Code: map[bool]int{true: 2, false: 1}[code >= 500], Msg: fmt.Sprintf("rows %d-%d: %d: %s", start+2, end+1, code, out)}
		}
		var res struct {
			Created, Updated  int
			Skipped, Warnings []any
		}
		json.Unmarshal(out, &res)
		total["created"] = total["created"].(int) + res.Created
		total["updated"] = total["updated"].(int) + res.Updated
		skipped = append(skipped, res.Skipped...)
		warnings = append(warnings, res.Warnings...)
	}
	total["skipped"], total["warnings"], total["dry_run"] = skipped, warnings, flags["dry-run"] != nil
	if wantJSON {
		return json.NewEncoder(stdout).Encode(total)
	}
	verb := "imported"
	if flags["dry-run"] != nil {
		verb = "would import (dry run)"
	}
	fmt.Fprintf(stdout, "%s %d rows: %v created, %v updated, %d skipped, %d warnings\n", verb, len(all), total["created"], total["updated"], len(skipped), len(warnings))
	for _, s := range skipped {
		m, _ := s.(map[string]any)
		fmt.Fprintf(stdout, "  skipped row %v %v: %v\n", m["row"], m["case_id"], m["message"])
	}
	for _, s := range warnings {
		m, _ := s.(map[string]any)
		fmt.Fprintf(stdout, "  warning row %v %v: %v\n", m["row"], m["case_id"], m["message"])
	}
	return nil
}
