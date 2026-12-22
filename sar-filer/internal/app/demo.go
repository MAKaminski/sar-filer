package app

// The public demo (SAR_DEMO=1), as deployed on Vercel. It is the dev profile
// with three locks: reports only reach the built-in FinCEN simulator, kept
// under one temp folder; outbound webhooks are off; and a daily reset drops
// everything visitors entered and reloads the invented example data.

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/api"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/db"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/mcpserver"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/seed"
)

func demoMode() bool { return os.Getenv("SAR_DEMO") == "1" }

func demoRoot() string { return envOr("SAR_DEMO_ROOT", filepath.Join(os.TempDir(), "sar-demo")) }

// demoSeed loads the example data once, even when several instances start
// together: a Postgres advisory lock serialises them and Load is idempotent.
func demoSeed(ctx context.Context, svc *api.Service) error {
	conn, err := svc.Store.Pool().Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `select pg_advisory_lock(424242)`); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), `select pg_advisory_unlock(424242)`)
	_, err = seed.Load(ctx, svc, filepath.Join(demoRoot(), "seed"))
	return err
}

// demoReset wipes the demo database and reloads the example data. Vercel Cron
// calls it daily with "Authorization: Bearer $CRON_SECRET".
func demoReset(svc *api.Service, log *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secret := os.Getenv("CRON_SECRET")
		if secret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+secret)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := r.Context()
		pool := svc.Store.Pool()
		if _, err := pool.Exec(ctx, `drop schema public cascade; create schema public`); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if _, err := db.Migrate(ctx, pool); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		os.RemoveAll(demoRoot())
		if err := demoSeed(ctx, svc); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		log.Info("demo reset")
		fmt.Fprintln(w, "reset")
	}
}

// demoPrivacy is the public demo's privacy notice. A self-hosted copy has no
// such route: its operator holds the data and writes their own.
func demoPrivacy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="/favicon.svg" type="image/svg+xml"><title>SAR Filer demo privacy notice</title><style>%s</style></head><body><main>
<nav><a href="/">SAR Filer</a> · <a href="/docs/mcp">MCP</a> · <a href="/docs/api">API reference</a></nav>
<h1>Privacy notice for the SAR Filer public demo</h1>
<p>Last updated 2026-12-22. This covers the demo at sar-filer-demo.vercel.app: its website, API and MCP server. If you run your own copy, the data stays with you and this notice does not apply.</p>
<p class="note"><b>Do not enter real information.</b> The demo is for invented data. Never enter real customer, account or Suspicious Activity Report information.</p>
<h2>What it collects</h2><ul>
<li>What you or your AI agent enter: case values, draft fields, uploaded files and the names of agents.</li>
<li>Request logs: the path, time, status and, at the hosting provider, IP address and browser type.</li>
<li>One sign-in cookie that remembers which demo user you picked. There are no advertising or analytics trackers.</li></ul>
<p>The MCP server receives only the arguments your agent sends to a tool. It does not ask for your conversation.</p>
<h2>How it is used and who can see it</h2>
<p>Entries are used only to run the demo. The demo is shared, so every visitor can see what you enter until it is deleted. Nothing is sold, used to train models, or sent to FinCEN.</p>
<h2>Where it is kept and for how long</h2>
<p>The demo runs on Vercel, with a Neon Postgres database, in the United States. Everything entered is deleted each day at 08:00 UTC. Neon may keep short-lived recovery history, and both providers keep logs under their own policies. The API reference page loads its viewer from the jsDelivr CDN.</p>
<h2>Contact</h2><p>Open an issue at <a href="https://github.com/MAKaminski/sar-filer/issues">github.com/MAKaminski/sar-filer/issues</a>. Issues are public, so leave out anything private.</p>
</main></body></html>`, mcpserver.PageCSS)
}
