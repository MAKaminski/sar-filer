// Package cli is the sar command: one grammar, sar <noun> <verb> [args]
// [flags], generated from the registry. Every command calls the same HTTP
// route the UI calls. Data goes to stdout, logs to stderr. Exit codes: 0 ok,
// 1 user error, 2 system or upstream error.
package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/registry"
)

// Client talks to the API.
type Client struct {
	Base  string
	As    string // dev identity (X-User); "agent:<name>" for agents
	Token string // bearer token (agents in production)
	Bank  string
	HTTP  *http.Client
}

func NewClient() *Client {
	c := &Client{Base: strings.TrimRight(envOr("SAR_API", "http://localhost:8080"), "/"), As: os.Getenv("SAR_AS"), Token: os.Getenv("SAR_TOKEN"), Bank: os.Getenv("SAR_BANK"), HTTP: &http.Client{Timeout: 60 * time.Second}}
	return c
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// Do sends one request. body may be nil, a JSON-able value, or *Multipart.
func (c *Client) Do(method, path string, query map[string]string, body any, headers map[string]string) (int, []byte, error) {
	var rd io.Reader
	ctype := "application/json"
	switch b := body.(type) {
	case nil:
	case *Multipart:
		rd, ctype = b.Reader, b.ContentType
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(j)
	}
	u := c.Base + path
	if len(query) > 0 {
		var qs []string
		for k, v := range query {
			qs = append(qs, k+"="+strings.ReplaceAll(v, " ", "+"))
		}
		u += "?" + strings.Join(qs, "&")
	}
	req, err := http.NewRequest(method, u, rd)
	if err != nil {
		return 0, nil, err
	}
	if rd != nil {
		req.Header.Set("Content-Type", ctype)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
		if strings.HasPrefix(c.As, "agent:") {
			req.Header.Set("X-Agent", strings.TrimPrefix(c.As, "agent:"))
		}
	} else if c.As != "" {
		req.Header.Set("X-User", c.As)
	}
	if c.Bank != "" {
		req.Header.Set("X-Bank", c.Bank)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	return resp.StatusCode, out, err
}

type Multipart struct {
	Reader      io.Reader
	ContentType string
}

func fileUpload(path string) (*Multipart, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, _ := w.CreateFormFile("file", filepath.Base(path))
	fw.Write(b)
	w.Close()
	return &Multipart{Reader: &buf, ContentType: w.FormDataContentType()}, nil
}

// ExitError carries the process exit code.
type ExitError struct {
	Code int
	Msg  string
}

func (e *ExitError) Error() string { return e.Msg }

// Run executes argv (without the program name) and writes to stdout/stderr.
func Run(argv []string, stdout, stderr io.Writer) error {
	c := NewClient()
	var pos []string
	flags := map[string][]string{}
	wantJSON := false
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--json":
			wantJSON = true
		case a == "--help" || a == "-h":
			pos = append(pos, "help")
		case strings.HasPrefix(a, "--"):
			name := strings.TrimPrefix(a, "--")
			val := "true"
			if j := strings.Index(name, "="); j > 0 {
				name, val = name[:j], name[j+1:]
			} else if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "--") && !isBool(name) {
				i++
				val = argv[i]
			}
			switch name {
			case "api":
				c.Base = strings.TrimRight(val, "/")
			case "as":
				c.As = val
			case "token":
				c.Token = val
			case "bank":
				c.Bank = val
			default:
				flags[name] = append(flags[name], val)
			}
		default:
			pos = append(pos, a)
		}
	}
	if len(pos) == 0 || pos[0] == "help" {
		fmt.Fprint(stdout, Help())
		return nil
	}
	if len(pos) < 2 {
		return &ExitError{Code: 1, Msg: "usage: sar <noun> <verb> [args] [flags]; try sar --help"}
	}
	cmd, ok := registry.Find(pos[0], pos[1])
	if !ok {
		return &ExitError{Code: 1, Msg: fmt.Sprintf("unknown command %q %q; try sar --help", pos[0], pos[1])}
	}
	args := pos[2:]
	if len(pos) > 2 && pos[2] == "help" {
		fmt.Fprint(stdout, helpFor(cmd))
		return nil
	}
	if cmd.Name == "bank add" && flags["wizard"] != nil {
		return wizard(c, stdout, stderr, wantJSON)
	}
	if cmd.Dangerous && flags["yes"] == nil {
		if flags["dry-run"] != nil {
			fmt.Fprintf(stdout, "dry run: would %s %s\n", cmd.Method, cmd.Path)
			return nil
		}
		return &ExitError{Code: 1, Msg: fmt.Sprintf("%s is irreversible; add --yes (or --dry-run)", cmd.Name)}
	}
	path := cmd.Path
	ai := 0
	for _, arg := range cmd.Args {
		if strings.Contains(path, ":"+arg) {
			if ai >= len(args) {
				return &ExitError{Code: 1, Msg: fmt.Sprintf("missing argument <%s>: %s", arg, helpFor(cmd))}
			}
			path = strings.Replace(path, ":"+arg, args[ai], 1)
			ai++
		}
	}
	query := map[string]string{}
	var body any
	headers := map[string]string{}
	switch cmd.Name {
	case "session login":
		body = map[string]any{"email": first(flags, "email")}
	case "draft list":
		if v := first(flags, "status"); v != "" {
			query["status"] = v
		}
	case "draft create":
		body = map[string]any{"case_id": first(flags, "case"), "type": first(flags, "type"), "prior_bsa_id": first(flags, "prior-bsa-id"), "detected_at": first(flags, "detected")}
	case "draft load", "filing ack":
		if ai >= len(args) {
			return &ExitError{Code: 1, Msg: "missing <file> argument"}
		}
		mp, err := fileUpload(args[ai])
		if err != nil {
			return &ExitError{Code: 1, Msg: err.Error()}
		}
		body = mp
	case "draft fill":
		var fields []map[string]any
		for _, kv := range flags["set"] {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return &ExitError{Code: 1, Msg: "--set wants path=value"}
			}
			f := map[string]any{"path": k, "value": parseScalar(v)}
			if ev := flags["evidence"]; len(ev) > 0 {
				f["evidence"] = ev
			}
			fields = append(fields, f)
		}
		for _, p := range flags["confirm"] {
			fields = append(fields, map[string]any{"path": p, "confirm": true})
		}
		body = map[string]any{"fields": fields}
	case "draft return":
		body = map[string]any{"note": first(flags, "note")}
	case "draft file":
		key := first(flags, "idempotency-key")
		if key == "" {
			key = fmt.Sprintf("cli-%d", time.Now().UnixNano())
		}
		headers["Idempotency-Key"] = key
		body = map[string]any{}
	case "audit list":
		if v := first(flags, "q"); v != "" {
			query["q"] = v
		}
		if v := first(flags, "limit"); v != "" {
			query["limit"] = v
		}
	case "bank add", "bank update":
		if from := first(flags, "from"); from != "" {
			y, err := os.ReadFile(from)
			if err != nil {
				return &ExitError{Code: 1, Msg: err.Error()}
			}
			body = &Multipart{} // placeholder replaced below
			body, err = bankBodyFromYAML(y)
			if err != nil {
				return &ExitError{Code: 1, Msg: err.Error()}
			}
		} else {
			body = map[string]any{}
		}
	case "case list":
		for _, k := range []string{"group", "stage", "q", "limit", "offset", "format"} {
			if v := first(flags, k); v != "" {
				query[k] = v
			}
		}
		if flags["mine"] != nil {
			query["mine"] = "true"
		}
	case "case add":
		if ai >= len(args) {
			return &ExitError{Code: 1, Msg: "missing <file> argument (a .csv with a header row, or .json rows)"}
		}
		return addCases(c, args[ai], flags, wantJSON, stdout, stderr)
	case "case update":
		b := map[string]any{}
		if v := first(flags, "assignee"); v != "" {
			b["assignee"] = v
		}
		if v := first(flags, "priority"); v != "" {
			b["priority"] = v
		}
		if v := first(flags, "detected"); v != "" {
			b["detected_at"] = v
		}
		if flags["confirm-detection"] != nil {
			b["confirm_detection"] = true
		}
		if v := first(flags, "suspect-known"); v != "" {
			b["suspect_known"] = v == "true"
		}
		body = b
	case "case start":
		body = map[string]any{"type": first(flags, "type")}
	case "case close", "case reopen":
		body = map[string]any{"reason": first(flags, "reason")}
	case "case decide":
		if (flags["approve"] == nil) == (flags["reject"] == nil) {
			return &ExitError{Code: 1, Msg: "say --approve or --reject"}
		}
		body = map[string]any{"approve": flags["approve"] != nil, "note": first(flags, "note")}
	case "intake fields":
		if v := first(flags, "source"); v != "" {
			query["source"] = v
		}
		if v := first(flags, "headers"); v != "" {
			query["headers"] = v
		}
	case "connector add":
		body = map[string]any{"name": first(flags, "name")}
	case "bank test":
		n, _ := strconv.Atoi(first(flags, "count"))
		body = map[string]any{"count": n}
	case "bank live", "bank poll":
		body = map[string]any{}
	}
	code, out, err := c.Do(cmd.Method, path, query, body, headers)
	if err != nil {
		return &ExitError{Code: 2, Msg: "api unreachable: " + err.Error()}
	}
	if code >= 500 {
		return &ExitError{Code: 2, Msg: fmt.Sprintf("api error %d: %s", code, strings.TrimSpace(string(out)))}
	}
	if code >= 400 {
		if wantJSON {
			fmt.Fprintln(stdout, string(out))
		}
		var e struct {
			Error string `json:"error"`
		}
		json.Unmarshal(out, &e)
		return &ExitError{Code: 1, Msg: fmt.Sprintf("%d: %s", code, e.Error)}
	}
	if wantJSON || cmd.Name == "bank config" || cmd.Name == "draft xml" || query["format"] == "csv" {
		stdout.Write(out)
		if len(out) > 0 && out[len(out)-1] != '\n' {
			fmt.Fprintln(stdout)
		}
		return nil
	}
	return render(cmd, out, stdout)
}

func isBool(name string) bool {
	switch name {
	case "yes", "wizard", "dry-run", "json", "mine", "save-mapping", "confirm-detection", "approve", "reject":
		return true
	}
	return false
}

func first(m map[string][]string, k string) string {
	if v := m[k]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func parseScalar(v string) any {
	switch strings.ToLower(v) {
	case "true":
		return true
	case "false":
		return false
	}
	if f, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", ""), 64); err == nil && strings.ContainsAny(v, "0123456789") && !strings.HasPrefix(v, "0") && !strings.Contains(v, "-") {
		return f
	}
	return v
}

// Help is generated from the registry, never hand-written.
func Help() string {
	var b strings.Builder
	b.WriteString("sar — file SARs with FinCEN. Usage: sar <noun> <verb> [args] [flags]\n\n")
	b.WriteString("Global flags: --api <url> (SAR_API) · --as <user|agent:name> (dev identity) · --token <t> · --bank <id> · --json\n\n")
	noun := ""
	for _, c := range registry.Commands {
		n := strings.SplitN(c.Name, " ", 2)[0]
		if n != noun {
			noun = n
			fmt.Fprintf(&b, "%s\n", noun)
		}
		fmt.Fprintf(&b, "  sar %-16s %s\n", c.Name, c.Summary)
	}
	b.WriteString("\nExit codes: 0 ok · 1 user error · 2 system/upstream error\n")
	return b.String()
}

func helpFor(c registry.Command) string {
	var b strings.Builder
	fmt.Fprintf(&b, "sar %s", c.Name)
	for _, a := range c.Args {
		fmt.Fprintf(&b, " <%s>", a)
	}
	for _, f := range c.Flags {
		fmt.Fprintf(&b, " [%s]", f)
	}
	fmt.Fprintf(&b, "\n  %s\n  %s %s · roles: %s · audit: %s\n", c.Summary, c.Method, c.Path, strings.Join(c.Roles, ", "), c.Event)
	return b.String()
}

// render prints human output for the common commands.
func render(cmd registry.Command, out []byte, w io.Writer) error {
	switch cmd.Name {
	case "draft list", "filing list":
		var rows []map[string]any
		if err := json.Unmarshal(out, &rows); err != nil {
			return err
		}
		fmt.Fprintf(w, "%-38s %-10s %-12s %-24s %-10s %s\n", "ID", "CASE", "STATUS", "SUBJECT", "AMOUNT", "READY")
		for _, r := range rows {
			rd, _ := r["readiness"].(map[string]any)
			fmt.Fprintf(w, "%-38v %-10v %-12v %-24v %-10v %v of %v\n", r["id"], r["case_id"], r["status"], r["subject"], r["amount"], rd["confirmed"], rd["required"])
		}
		return nil
	case "draft check":
		var rd struct {
			Required, Confirmed int
			Ready               bool
			Issues              []struct{ Path, Level, Message, Source string }
		}
		if err := json.Unmarshal(out, &rd); err != nil {
			return err
		}
		for _, i := range rd.Issues {
			src := ""
			if i.Source != "" {
				src = " (" + i.Source + ")"
			}
			fmt.Fprintf(w, "%-8s %s%s\n", i.Level, i.Path, src)
		}
		fmt.Fprintf(w, "%d of %d required confirmed\n", rd.Confirmed, rd.Required)
		if !rd.Ready {
			return &ExitError{Code: 1, Msg: "not ready"}
		}
		return nil
	case "audit list":
		var evs []map[string]any
		if err := json.Unmarshal(out, &evs); err != nil {
			return err
		}
		fmt.Fprintf(w, "%-25s %-22s %-18s %s\n", "AT (UTC)", "ACTOR", "ACTION", "HASH")
		for _, e := range evs {
			h, _ := e["hash"].(string)
			if len(h) > 12 {
				h = h[:12] + "…"
			}
			at, _ := e["at"].(string)
			if t, err := time.Parse(time.RFC3339Nano, at); err == nil {
				at = t.UTC().Format("2006-01-02 15:04:05.000Z")
			}
			fmt.Fprintf(w, "%-25v %-22v %-18v %s\n", at, e["actor"], e["action"], h)
		}
		return nil
	case "case list":
		var v struct {
			Cases []map[string]any `json:"cases"`
			Total int              `json:"total"`
		}
		if err := json.Unmarshal(out, &v); err != nil {
			return err
		}
		fmt.Fprintf(w, "%-12s %-14s %-24s %-34s %12s %-11s %s\n", "CASE", "STAGE", "SUBJECT", "TYPE", "AMOUNT", "DUE", "ASSIGNEE")
		for _, c := range v.Cases {
			due, _ := c["due_at"].(string)
			if len(due) >= 10 {
				due = due[:10]
			}
			if c["overdue"] == true {
				due += "!"
			}
			amt := ""
			if a, ok := c["amount"].(float64); ok {
				amt = fmt.Sprintf("%.2f", a)
			}
			asg, _ := c["assignee"].(string)
			fmt.Fprintf(w, "%-12v %-14v %-24.24v %-34.34v %12s %-11s %s\n", c["case_id"], c["stage"], c["subject"], c["category"], amt, due, asg)
		}
		fmt.Fprintf(w, "%d of %d\n", len(v.Cases), v.Total)
		return nil
	case "bank list":
		var banks []map[string]any
		if err := json.Unmarshal(out, &banks); err != nil {
			return err
		}
		fmt.Fprintf(w, "%-38s %-26s %-6s %-11s %s\n", "ID", "BANK", "REG", "ENV", "STATUS")
		for _, b := range banks {
			fmt.Fprintf(w, "%-38v %-26v %-6v %-11v %v\n", b["id"], b["legal_name"], b["regulator"], b["environment"], b["setup_status"])
		}
		return nil
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, out, "", "  "); err != nil {
		w.Write(out)
		return nil
	}
	pretty.WriteTo(w)
	fmt.Fprintln(w)
	return nil
}

var errAbort = errors.New("aborted")
