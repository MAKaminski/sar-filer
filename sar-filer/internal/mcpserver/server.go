// Package mcpserver exposes the draft-filling tool to discovery agents over
// MCP (stdio). It is a thin client of the same HTTP API the UI uses, so
// every agent write is validated, evidenced and audited exactly like a
// human's. No model runs here.
package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/cli"
)

type FillField struct {
	Path     string   `json:"path" jsonschema:"field path, e.g. subjects[0].dob or activity.amount; GET /v1/fields lists them"`
	Value    any      `json:"value" jsonschema:"the value; dates YYYY-MM-DD, amounts as numbers"`
	Evidence []string `json:"evidence" jsonschema:"where the value came from, e.g. load:kyc_2026-12-19.csv#row=812; at least one is required"`
}

type FillInput struct {
	DraftID string      `json:"draft_id" jsonschema:"the draft to fill"`
	Agent   string      `json:"agent" jsonschema:"agent name recorded as the actor, e.g. kyc-discovery"`
	Fields  []FillField `json:"fields" jsonschema:"fields to set; each shows amber until an analyst confirms it"`
}

type FillOutput struct {
	DraftID   string          `json:"draft_id"`
	Status    string          `json:"status"`
	Readiness json.RawMessage `json:"readiness"`
}

type CheckInput struct {
	DraftID string `json:"draft_id" jsonschema:"the draft to check"`
}

type CheckOutput struct {
	Readiness json.RawMessage `json:"readiness"`
}

type CaseRow struct {
	Values map[string]any `json:"values" jsonschema:"intake fields by key, e.g. case_id, subject_name, amount, scenario, alert_date; GET /v1/intake lists them. case_id is required"`
	Raw    map[string]any `json:"raw,omitempty" jsonschema:"the source record as-is, kept on the case for the analyst"`
}

type CaseAddInput struct {
	Source string    `json:"source" jsonschema:"the system the cases come from, e.g. tm-alerts"`
	Cases  []CaseRow `json:"cases" jsonschema:"up to 500 cases; an existing open case with the same case_id is updated, decided cases are left alone"`
	DryRun bool      `json:"dry_run,omitempty" jsonschema:"validate and count without writing"`
}

// Run serves over stdio until the client disconnects.
func Run(ctx context.Context, client *cli.Client) error {
	server := mcp.NewServer(&mcp.Implementation{Name: "sar-filer", Version: "0.1.0"}, nil)

	mcp.AddTool(server, &mcp.Tool{Name: "sar_draft_fill", Description: "Set fields on a SAR draft from case data. Every value needs an evidence link; it shows amber until a person confirms it. Unknown paths are rejected."},
		func(ctx context.Context, req *mcp.CallToolRequest, in FillInput) (*mcp.CallToolResult, FillOutput, error) {
			if in.Agent == "" {
				in.Agent = "discovery"
			}
			c := *client
			c.As = "agent:" + in.Agent
			body := map[string]any{"fields": in.Fields}
			code, out, err := c.Do("PATCH", "/v1/drafts/"+in.DraftID+"/fields", nil, body, nil)
			if err != nil {
				return nil, FillOutput{}, err
			}
			if code >= 300 {
				return nil, FillOutput{}, fmt.Errorf("api %d: %s", code, out)
			}
			var v struct {
				ID        string          `json:"id"`
				Status    string          `json:"status"`
				Readiness json.RawMessage `json:"readiness"`
			}
			json.Unmarshal(out, &v)
			return nil, FillOutput{DraftID: v.ID, Status: v.Status, Readiness: v.Readiness}, nil
		})

	mcp.AddTool(server, &mcp.Tool{Name: "sar_draft_check", Description: "Run the readiness rules on a draft: what is missing, what needs confirming."},
		func(ctx context.Context, req *mcp.CallToolRequest, in CheckInput) (*mcp.CallToolResult, CheckOutput, error) {
			c := *client
			if c.As == "" {
				c.As = "agent:discovery"
			}
			code, out, err := c.Do("GET", "/v1/drafts/"+in.DraftID+"/readiness", nil, nil, nil)
			if err != nil {
				return nil, CheckOutput{}, err
			}
			if code >= 300 {
				return nil, CheckOutput{}, fmt.Errorf("api %d: %s", code, out)
			}
			return nil, CheckOutput{Readiness: out}, nil
		})

	mcp.AddTool(server, &mcp.Tool{Name: "sar_case_add", Description: "Add or update cases in the bank's SAR backlog. Values are normalized and validated; bad cells come back as warnings, rows without a case_id are skipped. Nothing is filed: a person starts each SAR."},
		func(ctx context.Context, req *mcp.CallToolRequest, in CaseAddInput) (*mcp.CallToolResult, map[string]any, error) {
			c := *client
			if c.Token == "" && c.As == "" {
				return nil, nil, fmt.Errorf("set SAR_TOKEN to a connector token for this bank (an admin issues one with: sar connector add --name <system>)")
			}
			code, out, err := c.Do("POST", "/v1/cases", nil, map[string]any{"source": in.Source, "cases": in.Cases, "dry_run": in.DryRun}, nil)
			if err != nil {
				return nil, nil, err
			}
			if code >= 300 {
				return nil, nil, fmt.Errorf("api %d: %s", code, out)
			}
			var res map[string]any
			json.Unmarshal(out, &res)
			return nil, res, nil
		})

	return server.Run(ctx, &mcp.StdioTransport{})
}
