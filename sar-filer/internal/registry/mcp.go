package registry

// Tool is one MCP tool: a registry command an agent may call. The server
// (internal/mcpserver), the /docs/mcp page and docs/MCP.md all come from Tools.
type Tool struct {
	Name        string // MCP tool name
	Title       string // shown to people
	Command     string // the registry command it calls
	Description string // what it does and when to use it
	ReadOnly    bool
	Destructive bool // overwrites existing values
}

// Tools is every MCP tool. Confirming a field, submitting and filing are
// missing on purpose: a person does those.
var Tools = []Tool{
	{Name: "sar_case_list", Title: "List cases", Command: "case list", ReadOnly: true,
		Description: "List cases on the bank's SAR tracker with stage, subject, amount and FinCEN deadline. Filter by group (backlog, processing, done, attention) or search by case ID or subject. Returns the case's id, which the other tools take."},
	{Name: "sar_case_get", Title: "Get a case", Command: "case get", ReadOnly: true,
		Description: "Get one case: its imported values, the source record, and the SAR drafts and filings on it with their IDs and status."},
	{Name: "sar_field_list", Title: "List field names", Command: "intake fields", ReadOnly: true,
		Description: "List the field keys sar_case_add accepts and the field paths and category codes sar_draft_fill accepts."},
	{Name: "sar_draft_get", Title: "Get a SAR draft", Command: "draft get", ReadOnly: true,
		Description: "Get a SAR draft: every field with its value, source and whether a person has confirmed it."},
	{Name: "sar_draft_check", Title: "Check a SAR draft", Command: "draft check", ReadOnly: true,
		Description: "Run the completeness rules on a SAR draft. Returns what is missing and what still needs a person to confirm."},
	{Name: "sar_audit_verify", Title: "Verify the audit trail", Command: "audit verify", ReadOnly: true,
		Description: "Recompute the hash chain over the bank's audit trail and report whether any event was changed."},
	{Name: "sar_case_add", Title: "Add or update cases", Command: "case add", Destructive: true,
		Description: "Add up to 500 cases to the bank's SAR backlog. An open case with the same case_id is updated; decided cases are left alone. Values that cannot be read come back as warnings, and rows without a case_id are skipped. Set dry_run to validate without writing."},
	{Name: "sar_case_start", Title: "Start a SAR draft", Command: "case start",
		Description: "Start a SAR draft from a case, prefilled from the case's imported values. Every prefilled value is unconfirmed. Returns the draft ID. This does not file anything."},
	{Name: "sar_draft_fill", Title: "Suggest draft values", Command: "draft fill", Destructive: true,
		Description: "Set fields on a SAR draft, replacing any current value. Each value needs evidence saying where it came from, and stays unconfirmed until a person confirms it in the web app. Unknown field paths are rejected."},
}
