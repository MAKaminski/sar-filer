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
