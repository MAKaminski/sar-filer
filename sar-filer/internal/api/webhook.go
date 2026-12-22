package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/secrets"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
)

// WebhookSender posts filing.status_changed to the bank's case system.
// Timeout 10 s, 3 attempts with backoff, body signed with HMAC-SHA256 using the
// secret the config references. Failures are recorded as webhook.failed.
func WebhookSender(st *store.Store, sec secrets.Store, log *slog.Logger) func(ctx context.Context, bank *model.Bank, f *model.Filing, event string) {
	client := &http.Client{Timeout: 10 * time.Second}
	return func(ctx context.Context, bank *model.Bank, f *model.Filing, event string) {
		if bank.Config.Webhook.URL == "" {
			return
		}
		payload, _ := json.Marshal(map[string]any{
			"event": "filing.status_changed", "cause": event, "filing_id": f.ID, "case_id": f.CaseID,
			"status": f.Status, "bsa_id": f.BSAID, "file_name": f.FileName, "xml_sha256": f.XMLSHA256, "at": time.Now().UTC(),
		})
		go func() {
			var key []byte
			if bank.Config.Webhook.Secret != "" {
				k, err := sec.Get(bank.Config.Webhook.Secret)
				if err != nil {
					log.Warn("webhook secret", "bank", bank.ID, "err", err)
				}
				key = k
			}
			var lastErr error
			for attempt := 0; attempt < 3; attempt++ {
				req, _ := http.NewRequest("POST", bank.Config.Webhook.URL, bytes.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				if key != nil {
					m := hmac.New(sha256.New, key)
					m.Write(payload)
					req.Header.Set("X-SAR-Signature", "sha256="+hex.EncodeToString(m.Sum(nil)))
				}
				resp, err := client.Do(req)
				if err == nil && resp.StatusCode < 300 {
					resp.Body.Close()
					return
				}
				if err == nil {
					lastErr = &UserError{Code: resp.StatusCode, Msg: "webhook returned " + resp.Status}
					resp.Body.Close()
				} else {
					lastErr = err
				}
				time.Sleep(time.Duration(1<<attempt) * time.Second)
			}
			fid := f.ID
			_ = st.Tx(context.Background(), func(tx pgx.Tx) error {
				return st.AppendEvent(context.Background(), tx, &model.Event{BankID: bank.ID, FilingID: &fid, Actor: "system", Action: "webhook.failed", Detail: map[string]any{"url": bank.Config.Webhook.URL, "error": lastErr.Error(), "cause": event}})
			})
		}()
	}
}
