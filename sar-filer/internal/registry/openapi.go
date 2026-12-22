package registry

import (
	"sort"
	"strings"
)

// OpenAPI builds an OpenAPI 3.1 document from Commands, so the spec, the CLI,
// the UI palette and the MCP tools never disagree. Request bodies come from
// Bodies below; a command with no entry takes no body.
func OpenAPI(serverURL string) map[string]any {
	paths := map[string]map[string]any{}
	tags := map[string]bool{}
	for _, c := range Commands {
		noun := strings.SplitN(c.Name, " ", 2)[0]
		tags[noun] = true
		p := OpenAPIPath(c.Path)
		if paths[p] == nil {
			paths[p] = map[string]any{}
		}
		var params []map[string]any
		for _, seg := range strings.Split(c.Path, "/") {
			if strings.HasPrefix(seg, ":") {
				params = append(params, map[string]any{"name": seg[1:], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
			}
		}
		params = append(params, map[string]any{"$ref": "#/components/parameters/XBank"})
		for _, q := range Queries[c.Name] {
			params = append(params, map[string]any{"name": q.Name, "in": "query", "description": q.Doc, "schema": q.Schema()})
		}
		desc := c.Summary + "\n\nCLI: `sar " + c.Name + "`. Roles: " + strings.Join(c.Roles, ", ") + ". Audit event: " + c.Event + "."
		if c.MCPTool != "" {
			desc += " MCP tool: `" + c.MCPTool + "`."
		}
		if c.Dangerous {
			desc += " Irreversible: the CLI needs `--yes`, the UI asks to confirm."
		}
		op := map[string]any{
			"operationId": strings.ReplaceAll(c.Name, " ", "_"),
			"summary":     c.Summary,
			"description": desc,
			"tags":        []string{noun},
			"parameters":  params,
			"x-cli":       "sar " + c.Name,
			"x-roles":     c.Roles,
			"responses": map[string]any{
				"200": map[string]any{"description": "OK", "content": responseContent(c)},
				"400": map[string]any{"$ref": "#/components/responses/Error"},
				"401": map[string]any{"$ref": "#/components/responses/Error"},
				"403": map[string]any{"$ref": "#/components/responses/Error"},
				"404": map[string]any{"$ref": "#/components/responses/Error"},
				"409": map[string]any{"$ref": "#/components/responses/Error"},
			},
		}
		if b, ok := Bodies[c.Name]; ok {
			op["requestBody"] = map[string]any{"required": true, "content": map[string]any{b.ContentType(): map[string]any{"schema": b.Schema}}}
		}
		if c.Name == "draft file" {
			op["parameters"] = append(params, map[string]any{"name": "Idempotency-Key", "in": "header", "required": true, "description": "Any unique string; a retry with the same key never files twice.", "schema": map[string]any{"type": "string"}})
		}
		paths[p][strings.ToLower(c.Method)] = op
	}
	var tagList []map[string]any
	var names []string
	for t := range tags {
		names = append(names, t)
	}
	sort.Strings(names)
	for _, t := range names {
		tagList = append(tagList, map[string]any{"name": t, "description": TagDocs[t]})
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "SAR Filer API",
			"version":     "1",
			"summary":     "Load cases, prepare Suspicious Activity Reports and file them with FinCEN.",
			"description": "Every operation here is also a CLI command (`sar <noun> <verb>`), a command-palette entry in the web app and, where marked, an MCP tool. They are generated from one registry, so they always match.\n\nAuthenticate with a session cookie (`POST /v1/session`), a per-bank connector token (`Authorization: Bearer sarc_...`, case import only), or the agent token plus `X-Agent`. In development and on the public demo, `X-User: a.rivera` signs you in as that user.\n\n**Using an AI agent?** Connect it to the MCP server at `/mcp`; see the [MCP guide](/docs/mcp).",
			"license":     map[string]any{"name": "Apache-2.0", "identifier": "Apache-2.0"},
		},
		"servers":  []map[string]any{{"url": serverURL}},
		"tags":     tagList,
		"paths":    paths,
		"security": []map[string]any{{"cookie": []string{}}, {"bearer": []string{}}, {"devUser": []string{}}},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"cookie":  map[string]any{"type": "apiKey", "in": "cookie", "name": "sar_session", "description": "Set by POST /v1/session."},
				"bearer":  map[string]any{"type": "http", "scheme": "bearer", "description": "A connector token (sarc_..., case add and intake fields only) or the agent token with an X-Agent header."},
				"devUser": map[string]any{"type": "apiKey", "in": "header", "name": "X-User", "description": "Development and public demo only: act as this user, e.g. a.rivera."},
			},
			"parameters": map[string]any{
				"XBank": map[string]any{"name": "X-Bank", "in": "header", "required": false, "description": "Bank (tenant) ID. Defaults to the session's bank. Ignored for connector tokens, which belong to one bank.", "schema": map[string]any{"type": "string", "format": "uuid"}},
			},
			"responses": map[string]any{
				"Error": map[string]any{"description": "Error", "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}},
			},
			"schemas": Schemas,
		},
	}
}

// OpenAPIPath turns /v1/cases/:id into /v1/cases/{id}.
func OpenAPIPath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		if strings.HasPrefix(s, ":") {
			parts[i] = "{" + s[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}

func responseContent(c Command) map[string]any {
	switch c.Name {
	case "draft xml":
		return map[string]any{"application/xml": map[string]any{"schema": map[string]any{"type": "string", "description": "The exact FinCEN SAR XML batch file."}}}
	case "bank config":
		return map[string]any{"application/yaml": map[string]any{"schema": map[string]any{"type": "string"}}}
	case "case list":
		return map[string]any{
			"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/CaseList"}},
			"text/csv":         map[string]any{"schema": map[string]any{"type": "string", "description": "With format=csv; the export is written to the audit trail."}},
		}
	}
	ref := map[string]string{
		"case get": "CaseDetail", "case add": "AddCasesResult", "audit verify": "AuditVerify",
	}[c.Name]
	if ref != "" {
		return map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/" + ref}}}
	}
	return map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object"}}}
}

// Param is a query parameter.
type Param struct {
	Name, Type, Doc string
	Enum            []string
}

func (p Param) Schema() map[string]any {
	s := map[string]any{"type": p.Type}
	if len(p.Enum) > 0 {
		s["enum"] = p.Enum
	}
	return s
}

// Body is a request body.
type Body struct {
	Multipart bool
	Schema    map[string]any
}

func (b Body) ContentType() string {
	if b.Multipart {
		return "multipart/form-data"
	}
	return "application/json"
}

func obj(required []string, props map[string]any) map[string]any {
	o := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		o["required"] = required
	}
	return o
}
func str(doc string) map[string]any { return map[string]any{"type": "string", "description": doc} }
func enum(doc string, v ...string) map[string]any {
	return map[string]any{"type": "string", "enum": v, "description": doc}
}
func boolean(doc string) map[string]any { return map[string]any{"type": "boolean", "description": doc} }

// Queries are the query parameters of GET commands, matching the CLI flags.
var Queries = map[string][]Param{
	"case list": {
		{Name: "group", Type: "string", Doc: "Tracker group", Enum: []string{"backlog", "processing", "done", "attention", "all"}},
		{Name: "stage", Type: "string", Doc: "One stage: new, investigating, no_sar_review, closed_no_sar, drafting, approval, filing, filed, rejected, overdue, review_due"},
		{Name: "q", Type: "string", Doc: "Search case ID, subject and assignee"},
		{Name: "mine", Type: "boolean", Doc: "Only cases assigned to me"},
		{Name: "limit", Type: "integer", Doc: "Page size (max 500)"},
		{Name: "offset", Type: "integer", Doc: "Page offset"},
		{Name: "format", Type: "string", Doc: "csv for a CSV export", Enum: []string{"csv"}},
	},
	"intake fields": {
		{Name: "source", Type: "string", Doc: "Source system whose saved mapping to return"},
		{Name: "headers", Type: "string", Doc: "Comma-separated column headers to get mapping suggestions for"},
	},
	"draft list":  {{Name: "status", Type: "string", Doc: "Filter by status, e.g. draft, approval, transmitted, accepted, rejected"}},
	"filing list": {{Name: "status", Type: "string", Doc: "Filter by status"}},
	"audit list": {
		{Name: "q", Type: "string", Doc: "Search actor, action and details"},
		{Name: "limit", Type: "integer", Doc: "How many events"},
	},
}

// Bodies are the request bodies, matching what the CLI sends for each command.
var Bodies = map[string]Body{
	"session login": {Schema: obj([]string{"email"}, map[string]any{"email": str("Work email. Development and demo: a.rivera@examplecb.com, m.chen@examplecb.com, j.ortiz@examplecb.com"), "bank_id": str("Switch to this bank")})},
	"case add":      {Schema: map[string]any{"$ref": "#/components/schemas/AddCases"}},
	"case update": {Schema: obj(nil, map[string]any{
		"assignee": str("User who owns the case"), "priority": enum("", "high", "normal", "low"),
		"detected_at": str("Date suspicious activity was detected, YYYY-MM-DD; starts the 30-day clock"), "confirm_detection": boolean("Confirm the imported detection date"),
		"suspect_known": boolean("False allows 30 more days (60 in all) to identify a suspect"),
	})},
	"case start":    {Schema: obj(nil, map[string]any{"type": enum("Report type; continuing and correct take the prior BSA ID from the case's last accepted SAR", "initial", "continuing", "correct")})},
	"case close":    {Schema: obj([]string{"reason"}, map[string]any{"reason": str("Why no SAR is needed (at least 10 characters); an officer must approve")})},
	"case reopen":   {Schema: obj([]string{"reason"}, map[string]any{"reason": str("What changed")})},
	"case decide":   {Schema: obj([]string{"approve"}, map[string]any{"approve": boolean("true closes the case with no SAR, false sends it back"), "note": str("Officer's note")})},
	"connector add": {Schema: obj([]string{"name"}, map[string]any{"name": str("The system that will push cases, e.g. tm-alerts. The token is returned once.")})},
	"draft create": {Schema: obj([]string{"case_id"}, map[string]any{
		"case_id": str("Your case or alert ID"), "type": enum("", "initial", "continuing", "correct"),
		"prior_bsa_id": str("BSA ID of the earlier report (continuing or correct)"), "detected_at": str("YYYY-MM-DD"),
	})},
	"draft load": {Multipart: true, Schema: obj([]string{"file"}, map[string]any{"file": map[string]any{"type": "string", "format": "binary", "description": "A case file: KYC CSV, transactions JSON, or the bank's case export"}})},
	"filing ack": {Multipart: true, Schema: obj([]string{"file"}, map[string]any{"file": map[string]any{"type": "string", "format": "binary", "description": "A FinCEN acknowledgment XML downloaded by hand"}})},
	"draft fill": {Schema: obj([]string{"fields"}, map[string]any{"fields": map[string]any{"type": "array", "items": obj([]string{"path"}, map[string]any{
		"path":     str("Field path, e.g. subject.last_name; GET /v1/fields lists them"),
		"value":    map[string]any{"description": "New value (string, number or boolean)"},
		"confirm":  boolean("Confirm the field as checked by a person (users only, not agents)"),
		"evidence": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Where the value came from"},
	})}})},
	"draft return": {Schema: obj(nil, map[string]any{"note": str("What the analyst should fix")})},
	"draft file":   {Schema: obj(nil, map[string]any{"idempotency_key": str("Same as the Idempotency-Key header")})},
	"bank test":    {Schema: obj(nil, map[string]any{"count": map[string]any{"type": "integer", "description": "How many test reports to send (default: the rest of the 25)"}})},
	"bank add":     {Schema: map[string]any{"type": "object", "description": "A bank config: the same fields as `sar bank config` exports as YAML."}},
	"bank update":  {Schema: map[string]any{"type": "object", "description": "Fields of the bank config to change."}},
}

// TagDocs describe each noun.
var TagDocs = map[string]string{
	"session":   "Sign in and out.",
	"case":      "The case tracker: load cases, assign, decide SAR or no SAR.",
	"intake":    "Fields cases can map to, and column-matching suggestions.",
	"connector": "Tokens that let another system push cases into one bank.",
	"draft":     "SAR drafts: fill, confirm, submit, approve and file.",
	"filing":    "Filed reports, FinCEN acknowledgments and audit packs.",
	"audit":     "The append-only, hash-chained audit trail.",
	"bank":      "Connecting a bank to FinCEN (admin).",
	"commands":  "This registry, as JSON.",
	"fields":    "The SAR fields and FinCEN activity categories.",
}

// Schemas are the shared request and response shapes.
var Schemas = map[string]any{
	"Error": obj([]string{"error"}, map[string]any{"error": str("What went wrong, in plain words")}),
	"AddCases": obj([]string{"source", "cases"}, map[string]any{
		"source":       str("Source system, e.g. tm-alerts; manual for one typed case"),
		"file_name":    str("The uploaded file, for the audit trail"),
		"file_sha256":  str("SHA-256 of the whole file"),
		"mapping":      map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Column name → intake field (GET /v1/intake lists the fields)"},
		"save_mapping": boolean("Remember the mapping for this source"),
		"dry_run":      boolean("Check every row without saving"),
		"cases": map[string]any{"type": "array", "maxItems": 500, "items": obj([]string{"values"}, map[string]any{
			"values": map[string]any{"type": "object", "description": "Intake field → value, e.g. {\"case_id\":\"AL-1\",\"subject_name\":\"Dana Whitfield\",\"amount\":\"38400\",\"scenario\":\"Structuring\"}"},
			"raw":    map[string]any{"type": "object", "description": "The original row, kept on the case"},
			"row":    map[string]any{"type": "integer"},
		})},
	}),
	"AddCasesResult": obj(nil, map[string]any{
		"dry_run": boolean(""), "created": map[string]any{"type": "integer"}, "updated": map[string]any{"type": "integer"},
		"skipped":   map[string]any{"type": "array", "description": "Rows not imported", "items": map[string]any{"$ref": "#/components/schemas/RowIssue"}},
		"warnings":  map[string]any{"type": "array", "description": "Rows imported with a cell dropped or guessed", "items": map[string]any{"$ref": "#/components/schemas/RowIssue"}},
		"case_refs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	}),
	"RowIssue": obj(nil, map[string]any{"row": map[string]any{"type": "integer"}, "case_id": str(""), "message": str("")}),
	"Case": obj(nil, map[string]any{
		"id": str("Internal ID"), "case_id": str("Your case or alert ID"), "source": str(""),
		"status":   enum("", "open", "no_sar_review", "no_sar", "sar"),
		"stage":    enum("Derived tracker stage", "new", "investigating", "no_sar_review", "closed_no_sar", "drafting", "approval", "filing", "filed", "rejected"),
		"assignee": str(""), "priority": str(""), "subject": str(""), "amount": map[string]any{"type": "number"}, "category": str(""),
		"due_at": str("FinCEN deadline"), "overdue": boolean(""), "filing_id": str("Latest SAR draft or filing"), "bsa_id": str("FinCEN BSA ID once accepted"),
	}),
	"CaseList": obj(nil, map[string]any{
		"cases":      map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Case"}},
		"stages":     map[string]any{"type": "array", "items": obj(nil, map[string]any{"key": str(""), "label": str(""), "group": str(""), "count": map[string]any{"type": "integer"}})},
		"total":      map[string]any{"type": "integer"},
		"overdue":    map[string]any{"type": "integer"},
		"review_due": map[string]any{"type": "integer"},
	}),
	"CaseDetail": obj(nil, map[string]any{
		"case":    map[string]any{"$ref": "#/components/schemas/Case"},
		"filings": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
		"events":  map[string]any{"type": "array", "description": "The case's audit events, newest first", "items": map[string]any{"type": "object"}},
		"targets": map[string]any{"type": "array", "description": "Intake fields", "items": map[string]any{"type": "object"}},
	}),
	"AuditVerify": obj(nil, map[string]any{"bank_id": str(""), "valid": boolean("The hash chain is intact"), "events": map[string]any{"type": "integer"}, "broke_at": map[string]any{"type": "integer"}, "reason": str("")}),
}
