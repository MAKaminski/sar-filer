// Package registry is the one list every surface is generated from: CLI
// commands (sar <noun> <verb>), API routes, the command palette, MCP tools and
// the route table in ARCHITECTURE.md. Add one entry here and every surface
// gets it.
package registry

// Command is one registry entry.
type Command struct {
	Name      string   `json:"name"`      // "draft create"
	Summary   string   `json:"summary"`   // one line
	Method    string   `json:"method"`    // HTTP verb
	Path      string   `json:"path"`      // route with :params
	Args      []string `json:"args"`      // positional CLI args, in order (map to :params or body)
	Flags     []string `json:"flags"`     // "--case <id>" style, body fields
	Roles     []string `json:"roles"`     // who may call it: analyst | officer | admin | agent | any
	Screen    string   `json:"screen"`    // UI screen that offers it
	Shortcut  string   `json:"shortcut"`  // keyboard shortcut in the UI
	Event     string   `json:"event"`     // audit event(s) it writes
	Dangerous bool     `json:"dangerous"` // needs --yes on the CLI and a confirm in the UI
	MCPTool   string   `json:"mcp_tool,omitempty"`
}

// Commands is the registry. Order is the order of the docs tables.
var Commands = []Command{
	{Name: "session login", Summary: "Sign in (dev: by work email; prod: SSO)", Method: "POST", Path: "/v1/session", Flags: []string{"--email <addr>"}, Roles: []string{"any"}, Screen: "/login", Shortcut: "Enter", Event: "—"},
	{Name: "session logout", Summary: "Sign out", Method: "DELETE", Path: "/v1/session", Roles: []string{"any"}, Screen: "top bar", Event: "—"},
	{Name: "session whoami", Summary: "Who am I and what can I do", Method: "GET", Path: "/v1/session", Roles: []string{"any"}, Screen: "top bar", Event: "—"},

	{Name: "draft list", Summary: "List drafts and filings", Method: "GET", Path: "/v1/drafts", Flags: []string{"--status <s,s>"}, Roles: []string{"analyst", "officer", "admin"}, Screen: "/queue", Event: "—"},
	{Name: "draft create", Summary: "Create a draft from a case", Method: "POST", Path: "/v1/drafts", Flags: []string{"--case <id>", "--type initial|correct|continuing", "--prior-bsa-id <14 digits>", "--detected <YYYY-MM-DD>"}, Roles: []string{"analyst", "agent"}, Screen: "/queue", Shortcut: "N", Event: "draft.created"},
	{Name: "draft get", Summary: "Show a draft with readiness", Method: "GET", Path: "/v1/drafts/:id", Args: []string{"id"}, Roles: []string{"analyst", "officer", "admin"}, Screen: "/drafts/:id", Event: "—"},
	{Name: "draft check", Summary: "Run the readiness rules (exit 1 if not ready)", Method: "GET", Path: "/v1/drafts/:id/readiness", Args: []string{"id"}, Roles: []string{"analyst", "officer", "agent"}, Screen: "/drafts/:id", Event: "—"},
	{Name: "draft load", Summary: "Attach a CSV or JSON as evidence", Method: "POST", Path: "/v1/drafts/:id/loads", Args: []string{"id", "file"}, Roles: []string{"analyst", "agent"}, Screen: "/drafts/:id", Shortcut: "U", Event: "load.added"},
	{Name: "draft fill", Summary: "Set or confirm fields with evidence", Method: "PATCH", Path: "/v1/drafts/:id/fields", Args: []string{"id"}, Flags: []string{"--set <path>=<value>", "--evidence <ref>", "--confirm <path>"}, Roles: []string{"analyst", "agent"}, Screen: "/drafts/:id", Event: "field.set · field.confirmed", MCPTool: "sar_draft_fill"},
	{Name: "draft submit", Summary: "Rules, build XML, FinCEN schema check, freeze with hash", Method: "POST", Path: "/v1/drafts/:id/submit", Args: []string{"id"}, Roles: []string{"analyst"}, Screen: "/drafts/:id", Shortcut: "⌘ Enter", Event: "draft.ready"},
	{Name: "draft return", Summary: "Return a ready draft to the analyst with a note", Method: "POST", Path: "/v1/drafts/:id/return", Args: []string{"id"}, Flags: []string{"--note <text>"}, Roles: []string{"officer"}, Screen: "/drafts/:id/approve", Shortcut: "R", Event: "draft.returned"},
	{Name: "draft file", Summary: "Approve and send to FinCEN; idempotent; approver ≠ preparer", Method: "POST", Path: "/v1/drafts/:id/file", Args: []string{"id"}, Flags: []string{"--yes", "--idempotency-key <k>"}, Roles: []string{"officer"}, Screen: "/drafts/:id/approve", Shortcut: "none (click only)", Event: "filing.approved · file.transmitted", Dangerous: true},
	{Name: "draft xml", Summary: "The exact file that was or will be sent", Method: "GET", Path: "/v1/drafts/:id/xml", Args: []string{"id"}, Roles: []string{"analyst", "officer", "admin"}, Screen: "/drafts/:id/approve", Event: "—"},

	{Name: "filing list", Summary: "List sent filings", Method: "GET", Path: "/v1/filings", Roles: []string{"any"}, Screen: "/filings", Event: "—"},
	{Name: "filing get", Summary: "Receipt: status, BSA ID, timeline", Method: "GET", Path: "/v1/filings/:id", Args: []string{"id"}, Roles: []string{"any"}, Screen: "/filings/:id", Event: "—"},
	{Name: "filing audit", Summary: "Audit pack: file, hash, acknowledgment, every event", Method: "GET", Path: "/v1/filings/:id/audit", Args: []string{"id"}, Roles: []string{"any"}, Screen: "/filings/:id", Shortcut: "D", Event: "—"},
	{Name: "filing ack", Summary: "Record an acknowledgment file FinCEN returned (manual upload mode)", Method: "POST", Path: "/v1/filings/:id/ack", Args: []string{"id", "file"}, Roles: []string{"officer", "admin"}, Screen: "/filings/:id", Event: "ack.received · ack.rejected"},

	{Name: "audit list", Summary: "Every event, newest first", Method: "GET", Path: "/v1/audit", Flags: []string{"--q <text>", "--limit <n>"}, Roles: []string{"any"}, Screen: "/audit", Event: "—"},
	{Name: "audit verify", Summary: "Recompute the hash chain", Method: "GET", Path: "/v1/audit/verify", Roles: []string{"any"}, Screen: "/audit", Event: "—"},

	{Name: "bank list", Summary: "List banks (tenants)", Method: "GET", Path: "/v1/banks", Roles: []string{"admin"}, Screen: "/settings/banks", Event: "—"},
	{Name: "bank add", Summary: "Create a bank (wizard step 1)", Method: "POST", Path: "/v1/banks", Flags: []string{"--wizard", "--from <config.yaml>"}, Roles: []string{"admin"}, Screen: "/settings/banks/new", Event: "bank.created"},
	{Name: "bank get", Summary: "Show a bank and its config", Method: "GET", Path: "/v1/banks/:id", Args: []string{"id"}, Roles: []string{"admin"}, Screen: "/settings/banks", Event: "—"},
	{Name: "bank update", Summary: "Save a wizard step", Method: "PATCH", Path: "/v1/banks/:id", Args: []string{"id"}, Flags: []string{"--from <config.yaml>"}, Roles: []string{"admin"}, Screen: "/settings/banks/new", Event: "bank.updated"},
	{Name: "bank test", Summary: "Send fake reports to FinCEN's test system (step 4)", Method: "POST", Path: "/v1/banks/:id/test-batch", Args: []string{"id"}, Flags: []string{"--count <n>"}, Roles: []string{"admin"}, Screen: "/settings/banks/new", Event: "bank.test_sent · bank.test_passed"},
	{Name: "bank poll", Summary: "Fetch acknowledgments now (the poller does this every 15 min)", Method: "POST", Path: "/v1/banks/:id/poll-acks", Args: []string{"id"}, Roles: []string{"admin", "officer"}, Screen: "/settings/banks", Event: "ack.*"},
	{Name: "bank live", Summary: "Go live: production transmitter code (step 5)", Method: "POST", Path: "/v1/banks/:id/live", Args: []string{"id"}, Flags: []string{"--yes"}, Roles: []string{"admin"}, Screen: "/settings/banks/new", Event: "bank.live", Dangerous: true},
	{Name: "bank config", Summary: "Export the bank config as YAML", Method: "GET", Path: "/v1/banks/:id/config.yaml", Args: []string{"id"}, Roles: []string{"admin"}, Screen: "/settings/banks", Event: "—"},

	{Name: "commands list", Summary: "This registry (feeds the ⌘K palette)", Method: "GET", Path: "/v1/commands", Roles: []string{"any"}, Screen: "⌘K", Event: "—"},
	{Name: "fields list", Summary: "The field schema and category codes", Method: "GET", Path: "/v1/fields", Roles: []string{"any"}, Screen: "/drafts/:id", Event: "—"},
}

// Find returns the command for "noun verb".
func Find(noun, verb string) (Command, bool) {
	for _, c := range Commands {
		if c.Name == noun+" "+verb {
			return c, true
		}
	}
	return Command{}, false
}
