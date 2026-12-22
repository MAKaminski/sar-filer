package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/api"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/cli"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/db"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/registry"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/secrets"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/seed"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
)

func connect(t *testing.T, u string) *mcp.ClientSession {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: u, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

// Directory rules: a title and the right hint on every tool, names of 64
// characters or fewer, and nothing that confirms or files.
func TestToolsMatchRegistry(t *testing.T) {
	srv := httptest.NewServer(Handler(http.NotFoundHandler(), true))
	defer srv.Close()
	res, err := connect(t, srv.URL).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != len(registry.Tools) {
		t.Fatalf("server has %d tools, registry %d", len(res.Tools), len(registry.Tools))
	}
	got := map[string]*mcp.Tool{}
	for _, x := range res.Tools {
		got[x.Name] = x
	}
	doc, err := os.ReadFile("../../docs/MCP.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), ToolTable()) {
		t.Error("docs/MCP.md is out of date; paste the output of: sar docs mcp")
	}
	for _, want := range registry.Tools {
		x := got[want.Name]
		if x == nil {
			t.Errorf("%s is not served", want.Name)
			continue
		}
		if x.Title == "" || len(x.Name) > 64 || x.Annotations == nil || x.Annotations.ReadOnlyHint != want.ReadOnly || *x.Annotations.DestructiveHint != want.Destructive {
			t.Errorf("%s: bad title, name or annotations", want.Name)
		}
		noun, verb, _ := strings.Cut(want.Command, " ")
		c, ok := registry.Find(noun, verb)
		if !ok || c.Dangerous || verb == "submit" || verb == "file" || verb == "decide" {
			t.Errorf("%s calls %q, which an agent must not do", want.Name, want.Command)
		}
		if want.ReadOnly != (c.Method == "GET") {
			t.Errorf("%s: read-only is %v but it calls %s", want.Name, want.ReadOnly, c.Method)
		}
	}
}

func TestNeedsTokenOutsideDemo(t *testing.T) {
	w := httptest.NewRecorder()
	Handler(http.NotFoundHandler(), false).ServeHTTP(w, httptest.NewRequest("POST", "/mcp", strings.NewReader("{}")))
	if w.Code != 401 {
		t.Fatalf("no token: %d, want 401", w.Code)
	}
}

// Every tool, through a real MCP client, against the seeded demo data.
func TestToolsEndToEnd(t *testing.T) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	adminPool, err := db.Open(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	// Its own database: other packages' tests drop the shared one's schema.
	for _, q := range []string{`drop database if exists sar_mcp_test with (force)`, `create database sar_mcp_test`} {
		if _, err := adminPool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	u, _ := url.Parse(base)
	u.Path = "/sar_mcp_test"
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	svc := api.NewService(store.New(pool), secrets.Default())
	svc.AllowLocalInProduction = true
	if _, err := seed.Load(ctx, svc, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAR_SESSION_KEY", strings.Repeat("k", 32))
	h := (&api.Server{Svc: svc, Auth: api.NewAuth(true), EvidenceDir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).Handler()
	srv := httptest.NewServer(Handler(h, true))
	defer srv.Close()
	cs := connect(t, srv.URL)

	try := func(name string, args map[string]any) (map[string]any, string) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			return nil, text
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return m, ""
	}
	must := func(name string, args map[string]any) map[string]any {
		t.Helper()
		m, e := try(name, args)
		if e != "" {
			t.Fatalf("%s: %s", name, e)
		}
		return m
	}

	add := must("sar_case_add", map[string]any{"source": "tm", "cases": []any{map[string]any{"values": map[string]any{"case_id": "MCP-1", "subject_name": "Dana Whitfield", "amount": 38400, "scenario": "Structuring - cash below CTR", "alert_date": "2026-12-18"}}}})
	if add["created"] != 1.0 {
		t.Fatalf("add: %v", add)
	}
	list := must("sar_case_list", map[string]any{"q": "MCP-1"})
	rows := list["cases"].([]any)
	if len(rows) != 1 {
		t.Fatalf("list: %v", list)
	}
	id := rows[0].(map[string]any)["id"].(string)
	if _, leaked := rows[0].(map[string]any)["data"]; leaked {
		t.Error("list should leave out the raw record")
	}
	must("sar_case_get", map[string]any{"id": id})
	if f := must("sar_field_list", nil); len(f["case_fields"].([]any)) == 0 || f["draft_fields"] == nil {
		t.Error("field list is empty")
	}
	draft := must("sar_case_start", map[string]any{"id": id})["draft_id"].(string)
	must("sar_draft_fill", map[string]any{"draft_id": draft, "agent": "narrator", "fields": []any{map[string]any{"path": "narrative.text", "value": "Eleven cash deposits below the reporting threshold.", "evidence": []any{"case:MCP-1"}}}})
	got := must("sar_draft_get", map[string]any{"draft_id": draft})
	if fl := got["fields"].(map[string]any)["narrative.text"].(map[string]any); fl["status"] == "confirmed" || fl["source"] != "agent:narrator" {
		t.Errorf("an agent's value must be unconfirmed and carry its name: %v", fl)
	}
	if rd := must("sar_draft_check", map[string]any{"draft_id": draft}); rd["ready"] != false {
		t.Errorf("a draft no person confirmed is ready: %v", rd)
	}
	if v := must("sar_audit_verify", nil); v["valid"] != true {
		t.Errorf("audit: %v", v)
	}
	for name, args := range map[string]map[string]any{
		"sar_case_get":   {"id": "AL-1"},
		"sar_draft_get":  {"draft_id": "00000000-0000-0000-0000-000000000000"},
		"sar_case_list":  {"group": "nope"},
		"sar_case_start": {"id": id}, // already has a SAR
		"sar_draft_fill": {"draft_id": draft, "fields": []any{map[string]any{"path": "nope", "value": "x", "evidence": []any{"e"}}}},
	} {
		if _, e := try(name, args); e == "" || strings.Contains(e, "server answered") {
			t.Errorf("%s with bad input: %q, want a useful error", name, e)
		}
	}

	// A connector token can push cases and read field names, nothing else.
	c0 := &cli.Client{Base: "http://x", As: "j.ortiz", HTTP: &http.Client{Transport: inProcess{h}}}
	_, raw, _ := c0.Do("POST", "/v1/connectors", nil, map[string]any{"name": "tm"}, nil)
	var issued struct{ Token string }
	json.Unmarshal(raw, &issued)
	c0.Token = issued.Token
	for path, want := range map[string]int{"/v1/intake": 200, "/v1/fields": 200, "/v1/filings": 403, "/v1/audit": 403, "/v1/cases": 403, "/v1/drafts/" + draft: 403} {
		if code, _, _ := c0.Do("GET", path, nil, nil, nil); code != want {
			t.Errorf("connector GET %s: %d, want %d", path, code, want)
		}
	}

	// The API itself refuses what the tools leave out.
	c := &cli.Client{Base: "http://x", As: "agent:mcp", HTTP: &http.Client{Transport: inProcess{h}}}
	for _, r := range [][2]string{{"POST", "/submit"}, {"POST", "/file"}} {
		if code, _, _ := c.Do(r[0], "/v1/drafts/"+draft+r[1], nil, map[string]any{}, nil); code != 403 {
			t.Errorf("agent %s: %d, want 403", r[1], code)
		}
	}
	if code, _, _ := c.Do("PATCH", "/v1/drafts/"+draft+"/fields", nil, map[string]any{"fields": []any{map[string]any{"path": "narrative.text", "confirm": true}}}, nil); code != 403 {
		t.Errorf("agent confirm: %d, want 403", code)
	}
}
