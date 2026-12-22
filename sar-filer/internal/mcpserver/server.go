// Package mcpserver gives AI agents the registry's MCP tools, over HTTP at
// /mcp (streamable HTTP, stateless) and over stdio (sar mcp). It is a thin
// client of the same API the web app uses, so roles, validation, evidence and
// the audit trail apply to an agent exactly as they do to a person. No model
// runs here, and no tool can confirm a field or file a report.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/cli"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/registry"
)

const version = "0.2.0"

type caseListIn struct {
	Group string `json:"group,omitempty" jsonschema:"backlog, processing, done, attention or all (default all)"`
	Query string `json:"q,omitempty" jsonschema:"search case ID, subject and assignee"`
	Limit int    `json:"limit,omitempty" jsonschema:"page size, 1 to 100 (default 25)"`
	Skip  int    `json:"offset,omitempty" jsonschema:"how many cases to skip"`
}

type caseIDIn struct {
	ID string `json:"id" jsonschema:"the case's id from sar_case_list (a UUID, not the bank's case number)"`
}

type draftIDIn struct {
	DraftID string `json:"draft_id" jsonschema:"the draft's id, from sar_case_get or sar_case_start"`
}

type noneIn struct{}

type caseRow struct {
	Values map[string]any `json:"values" jsonschema:"intake fields by key, e.g. case_id, subject_name, amount, scenario, alert_date; sar_field_list lists them. case_id is required"`
	Raw    map[string]any `json:"raw,omitempty" jsonschema:"the source record as-is, kept on the case for the analyst"`
}

type caseAddIn struct {
	Source string    `json:"source,omitempty" jsonschema:"the system the cases come from, e.g. tm-alerts"`
	Cases  []caseRow `json:"cases" jsonschema:"1 to 500 cases"`
	DryRun bool      `json:"dry_run,omitempty" jsonschema:"validate and count without writing"`
}

type caseStartIn struct {
	ID   string `json:"id" jsonschema:"the case's id from sar_case_list"`
	Type string `json:"type,omitempty" jsonschema:"initial (default), continuing or correct"`
}

type fillField struct {
	Path     string   `json:"path" jsonschema:"field path, e.g. subjects[0].dob or activity.amount; sar_field_list lists them"`
	Value    any      `json:"value" jsonschema:"the value; dates YYYY-MM-DD, amounts as numbers"`
	Evidence []string `json:"evidence" jsonschema:"where the value came from, e.g. load:kyc_2026-12-19.csv#row=812; at least one"`
}

type fillIn struct {
	DraftID string      `json:"draft_id" jsonschema:"the draft to fill"`
	Agent   string      `json:"agent,omitempty" jsonschema:"agent name recorded in the audit trail, e.g. kyc-discovery"`
	Fields  []fillField `json:"fields" jsonschema:"fields to set"`
}

type out = map[string]any

// New builds the server. Every tool calls the API through client.
func New(client *cli.Client, demo bool) *mcp.Server {
	instructions := "SAR Filer tracks a bank's suspicious-activity cases and prepares FinCEN SAR drafts. Agents can load cases, start drafts and suggest values with evidence. A person confirms every value and files the report in the web app."
	if demo {
		instructions += " This is the shared public demo: all data is invented, reports go to a simulator and never to FinCEN, everything is visible to every visitor, and it resets daily at 08:00 UTC. It must not receive real customer or SAR information."
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "sar-filer", Title: "SAR Filer", Version: version}, &mcp.ServerOptions{Instructions: instructions})

	add(s, demo, "sar_case_list", func(in caseListIn) (out, error) {
		if in.Limit == 0 {
			in.Limit = 25
		}
		if in.Limit < 1 || in.Limit > 100 {
			return nil, errors.New("limit must be 1 to 100")
		}
		switch in.Group {
		case "":
			in.Group = "all"
		case "backlog", "processing", "done", "attention", "all":
		default:
			return nil, fmt.Errorf("group %q is not one of backlog, processing, done, attention, all", in.Group)
		}
		res, err := call(client, "GET", "/v1/cases", map[string]string{"group": in.Group, "q": url.QueryEscape(in.Query), "limit": strconv.Itoa(in.Limit), "offset": strconv.Itoa(max(in.Skip, 0))}, nil)
		if err != nil {
			return nil, err
		}
		rows, _ := res["cases"].([]any)
		for _, r := range rows { // the imported record is in sar_case_get
			if m, ok := r.(map[string]any); ok {
				delete(m, "data")
				delete(m, "bank_id")
			}
		}
		return res, nil
	})
	add(s, demo, "sar_case_get", func(in caseIDIn) (out, error) {
		res, err := callID(client, "GET", "/v1/cases/", in.ID, "", nil)
		if err != nil {
			return nil, err
		}
		delete(res, "targets")
		if ev, ok := res["events"].([]any); ok && len(ev) > 20 {
			res["events"], res["events_omitted"] = ev[:20], len(ev)-20
		}
		if fs, ok := res["filings"].([]any); ok { // full fields are in sar_draft_get
			for _, f := range fs {
				if m, ok := f.(map[string]any); ok {
					delete(m, "fields")
				}
			}
		}
		return res, nil
	})
	add(s, demo, "sar_field_list", func(noneIn) (out, error) {
		intake, err := call(client, "GET", "/v1/intake", nil, nil)
		if err != nil {
			return nil, err
		}
		fields, err := call(client, "GET", "/v1/fields", nil, nil)
		if err != nil {
			return nil, err
		}
		keys := []out{}
		targets, _ := intake["targets"].([]any)
		for _, t := range targets {
			if m, ok := t.(map[string]any); ok {
				k := out{"key": m["key"], "label": m["label"], "kind": m["kind"]}
				if h := m["help"]; h != nil {
					k["help"] = h
				}
				keys = append(keys, k)
			}
		}
		return out{"case_fields": keys, "draft_fields": fields["specs"], "categories": fields["categories"]}, nil
	})
	add(s, demo, "sar_draft_get", func(in draftIDIn) (out, error) {
		res, err := callID(client, "GET", "/v1/drafts/", in.DraftID, "", nil)
		delete(res, "events")
		return res, err
	})
	add(s, demo, "sar_draft_check", func(in draftIDIn) (out, error) {
		return callID(client, "GET", "/v1/drafts/", in.DraftID, "/readiness", nil)
	})
	add(s, demo, "sar_audit_verify", func(noneIn) (out, error) {
		return call(client, "GET", "/v1/audit/verify", nil, nil)
	})
	add(s, demo, "sar_case_add", func(in caseAddIn) (out, error) {
		return call(client, "POST", "/v1/cases", nil, out{"source": in.Source, "cases": in.Cases, "dry_run": in.DryRun})
	})
	add(s, demo, "sar_case_start", func(in caseStartIn) (out, error) {
		res, err := callID(client, "POST", "/v1/cases/", in.ID, "/sar", out{"type": in.Type})
		if err != nil {
			return nil, err
		}
		return out{"draft_id": res["id"], "case_id": res["case_id"], "status": res["status"], "readiness": res["readiness"]}, nil
	})
	add(s, demo, "sar_draft_fill", func(in fillIn) (out, error) {
		c := *client
		if in.Agent != "" {
			c.As = "agent:" + in.Agent
		}
		res, err := callID(&c, "PATCH", "/v1/drafts/", in.DraftID, "/fields", out{"fields": in.Fields})
		if err != nil {
			return nil, err
		}
		return out{"draft_id": res["id"], "status": res["status"], "readiness": res["readiness"]}, nil
	})
	return s
}

// add registers a tool under its registry entry; a name with no entry panics
// at startup, like a registry command with no handler.
func add[In any](s *mcp.Server, demo bool, name string, fn func(In) (out, error)) {
	for _, t := range registry.Tools {
		if t.Name != name {
			continue
		}
		desc, closed := t.Description, false
		if demo && !t.ReadOnly {
			desc += " Public demo: use invented data only; every visitor can see it until the daily reset."
		}
		destructive := t.Destructive
		mcp.AddTool(s, &mcp.Tool{Name: t.Name, Title: t.Title, Description: desc,
			Annotations: &mcp.ToolAnnotations{Title: t.Title, ReadOnlyHint: t.ReadOnly, DestructiveHint: &destructive, OpenWorldHint: &closed}},
			func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, out, error) {
				res, err := fn(in)
				return nil, res, err
			})
		return
	}
	panic("MCP tool not in registry.Tools: " + name)
}

func callID(c *cli.Client, method, prefix, id, suffix string, body any) (out, error) {
	id = strings.TrimSpace(id)
	if !isUUID(id) {
		return nil, fmt.Errorf("%q is not an id; use the id (a UUID) that sar_case_list, sar_case_get or sar_case_start returns", id)
	}
	return call(c, method, prefix+id+suffix, nil, body)
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, r := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
		} else if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

func call(c *cli.Client, method, path string, query map[string]string, body any) (out, error) {
	code, raw, err := c.Do(method, path, query, body, nil)
	if err != nil {
		return nil, err
	}
	var res out
	jerr := json.Unmarshal(raw, &res)
	switch {
	case code == 401:
		return nil, errors.New("not signed in: send the agent token (SAR_AGENT_TOKEN on the server) or a connector token as a bearer token")
	case code == 404:
		return nil, errors.New("not found at this bank")
	case code >= 300:
		if msg, ok := res["error"].(string); ok {
			return nil, errors.New(msg)
		}
		return nil, fmt.Errorf("the server answered %d", code)
	case jerr != nil:
		return nil, fmt.Errorf("unreadable answer from the server: %w", jerr)
	}
	return res, nil
}

// Run serves over stdio until the client disconnects.
func Run(ctx context.Context, client *cli.Client) error {
	if client.As == "" {
		client.As = "agent:mcp"
	}
	return New(client, false).Run(ctx, &mcp.StdioTransport{})
}

// inProcess sends the tools' API calls straight to the API handler.
type inProcess struct{ api http.Handler }

func (t inProcess) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.api.ServeHTTP(w, r)
	return w.Result(), nil
}

// Handler serves MCP at /mcp. On the public demo it needs no sign-in and acts
// as an agent; anywhere else the caller's bearer token is passed to the API,
// which decides what it may do.
func Handler(api http.Handler, demo bool) http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		c := &cli.Client{Base: "http://api.internal", Bank: r.Header.Get("X-Bank"), HTTP: &http.Client{Transport: inProcess{api}}}
		if tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			c.Token = tok
		}
		name := r.Header.Get("X-Agent")
		if name == "" {
			name = "mcp"
		}
		c.As = "agent:" + name
		return New(c, demo)
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
		// Needed behind a proxy on the same host. Rebinding gains nothing: calls need
		// a bearer token, except on the demo, which is public.
		DisableLocalhostProtection: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, "/docs/mcp", http.StatusFound) // someone opened the URL in a browser
			return
		}
		if !demo && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "send a bearer token: the agent token (SAR_AGENT_TOKEN) or a connector token", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}
