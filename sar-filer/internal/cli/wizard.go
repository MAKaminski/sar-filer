package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
)

func bankBodyFromYAML(y []byte) (map[string]any, error) {
	var cfg model.BankConfig
	if err := yaml.Unmarshal(y, &cfg); err != nil {
		return nil, fmt.Errorf("config yaml: %w", err)
	}
	return map[string]any{"legal_name": cfg.FilingInstitution.LegalName, "tin": cfg.FilingInstitution.TIN, "regulator": cfg.FilingInstitution.Regulator, "rssd_id": cfg.FilingInstitution.RSSDID, "config": cfg}, nil
}

// wizard is `sar bank add --wizard`: the same five steps as the UI, calling
// the same routes (POST /v1/banks, PATCH, test-batch, live).
func wizard(c *Client, stdout, stderr io.Writer, wantJSON bool) error {
	in := bufio.NewReader(os.Stdin)
	ask := func(label, def string) string {
		if def != "" {
			fmt.Fprintf(stderr, "%s [%s]: ", label, def)
		} else {
			fmt.Fprintf(stderr, "%s: ", label)
		}
		s, _ := in.ReadString('\n')
		s = strings.TrimSpace(s)
		if s == "" {
			return def
		}
		return s
	}
	split := func(s string) []string {
		var out []string
		for _, p := range strings.Split(s, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}

	fmt.Fprintln(stderr, "1 · Bank details  (printed on every SAR as filer of record and contact office)")
	b := model.Bank{}
	b.LegalName = ask("Legal name", "")
	b.TIN = ask("EIN", "")
	b.Regulator = ask("Primary regulator (FRB, FDIC, OCC, NCUA)", "FDIC")
	b.RSSDID = ask("RSSD ID", "")
	inst := model.Institution{LegalName: b.LegalName, TIN: b.TIN, Regulator: b.Regulator, RSSDID: b.RSSDID, Country: "US"}
	inst.Street = ask("Street", "")
	inst.City = ask("City", "")
	inst.State = ask("State", "")
	inst.ZIP = ask("ZIP", "")
	inst.Phone = ask("Contact office phone", "")
	b.Config.FilingInstitution = inst
	b.Config.ContactOffice = model.ContactOffice{Name: ask("Contact office name", "BSA Department"), Phone: inst.Phone}
	code, out, err := c.Do("POST", "/v1/banks", nil, b, nil)
	if err != nil || code >= 300 {
		return &ExitError{Code: 2, Msg: fmt.Sprintf("create bank: %d %s %v", code, out, err)}
	}
	var created model.Bank
	json.Unmarshal(out, &created)
	fmt.Fprintf(stderr, "created bank %s\n\n", created.ID)

	fmt.Fprintln(stderr, "2 · FinCEN access  (SDTM is SFTP on port 10122; no SDTM yet? choose manual_upload)")
	tr := model.Transport{}
	tr.Mode = ask("Transport (sftp, manual_upload, sandbox_local)", "sftp")
	if tr.Mode == "sftp" {
		tr.Host = ask("SDTM host", "sdtm.fincen.treas.gov")
		tr.Port = 10122
		tr.User = ask("SDTM user ID", "")
		tr.SSHKey = ask("SSH key secret reference", "secret://"+slug(b.LegalName)+"/sdtm_key")
		tr.HostKey = ask("SDTM host public key (authorized_keys format)", "")
		tr.Folders = model.Folders{Inbox: ask("Inbox folder (from FinCEN setup)", "inbox"), Acks: ask("Acknowledgment folder", "acks")}
	} else if tr.Mode == "sandbox_local" {
		tr.User = ask("Transmitter user ID", "LOCAL1")
		tr.LocalDir = ask("Local simulator directory", "./local-fincen/"+slug(b.LegalName))
		tr.Folders = model.Folders{Inbox: "inbox", Acks: "acks"}
	} else {
		tr.User = ask("BSA E-Filing user ID", "")
	}
	transmitter := ask("Who transmits? (bank, vendor)", "bank")
	patch := map[string]any{"step": 2, "config": map[string]any{"transport": tr, "transmitter": transmitter}}
	if code, out, err = c.Do("PATCH", "/v1/banks/"+created.ID, nil, patch, nil); err != nil || code >= 300 {
		return &ExitError{Code: 2, Msg: fmt.Sprintf("step 2: %d %s %v", code, out, err)}
	}

	fmt.Fprintln(stderr, "\n3 · People  (roles come from the bank's directory groups)")
	officers := split(ask("BSA officers (can file), comma separated", ""))
	analysts := split(ask("Analysts (prepare drafts), comma separated", ""))
	admins := split(ask("Admins, comma separated", strings.TrimPrefix(c.As, "user:")))
	webhook := ask("Status webhook URL (optional)", "")
	patch = map[string]any{"step": 3, "config": map[string]any{
		"roles":    model.Roles{Officers: officers, Analysts: analysts, Admins: admins},
		"approval": model.Approval{Approvers: officers, FourEyes: true},
		"webhook":  model.Webhook{URL: webhook},
	}}
	if code, out, err = c.Do("PATCH", "/v1/banks/"+created.ID, nil, patch, nil); err != nil || code >= 300 {
		return &ExitError{Code: 2, Msg: fmt.Sprintf("step 3: %d %s %v", code, out, err)}
	}

	fmt.Fprintln(stderr, "\n4 · Test filing  (FinCEN wants 25+ fake reports accepted in its test system, code TBSATEST)")
	if ask("Send 25 fake reports now? (yes/no)", "yes") == "yes" {
		if code, out, err = c.Do("POST", "/v1/banks/"+created.ID+"/test-batch", nil, map[string]any{"count": 25}, nil); err != nil || code >= 300 {
			return &ExitError{Code: 2, Msg: fmt.Sprintf("test batch: %d %s %v", code, out, err)}
		}
		fmt.Fprintln(stderr, "sent. Receipts are fetched every 15 minutes; run `sar bank poll "+created.ID+"` to fetch now.")
	}

	fmt.Fprintln(stderr, "\n5 · Go live  (switches the transmitter code to PBSA8180; recorded as bank.live)")
	fmt.Fprintf(stderr, "When %d test reports are accepted: sar bank live %s --yes\n", model.TestReportsRequired, created.ID)
	code, out, err = c.Do("GET", "/v1/banks/"+created.ID+"/config.yaml", nil, nil, nil)
	if err == nil && code < 300 {
		if wantJSON {
			fmt.Fprintf(stdout, `{"bank_id":%q}`+"\n", created.ID)
		} else {
			stdout.Write(out)
		}
	}
	return nil
}

func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}
