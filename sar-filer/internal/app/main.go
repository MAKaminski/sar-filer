// Package app is the sar binary: the API + UI server, the CLI, the MCP tool server and
// the ops commands (migrate, seed). One grammar: sar <noun> <verb>.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/ack"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/api"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/cli"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/db"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/mcpserver"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/registry"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/secrets"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/seed"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/web"
)

// Main runs the sar command line; cmd/sar and cmd/server (Vercel) both call it.
func Main() {
	if len(os.Args) < 2 && os.Getenv("VERCEL") != "" {
		os.Args = append(os.Args, "serve") // Vercel runs the binary with no arguments
	}
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stdout, opsHelp()+cli.Help())
		return
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "migrate":
		err = migrate(os.Args[2:])
	case "seed":
		err = runSeed(os.Args[2:])
	case "mcp":
		err = mcpserver.Run(context.Background(), cli.NewClient())
	case "docs":
		err = docs(os.Args[2:])
	default:
		err = cli.Run(os.Args[1:], os.Stdout, os.Stderr)
	}
	if err != nil {
		var ee *cli.ExitError
		if errors.As(err, &ee) {
			fmt.Fprintln(os.Stderr, ee.Msg)
			os.Exit(ee.Code)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func opsHelp() string {
	return `sar serve     Run the API and UI (flags: --addr, --dev, --poll-interval, --evidence-dir, --seed)
sar migrate   Apply database migrations (DATABASE_URL)
sar seed      Load the example banks and cases (DATABASE_URL)
sar mcp       Serve the MCP tools over stdio for agents (sar serve also has them at /mcp over HTTP)
sar docs      Print the registry as Markdown tables (for ARCHITECTURE.md); sar docs openapi [server] prints the OpenAPI spec, sar docs mcp the MCP tool table

`
}

func logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

func openDB(ctx context.Context) (*store.Store, error) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		return nil, err
	}
	if _, err := db.Migrate(ctx, pool); err != nil {
		return nil, err
	}
	return store.New(pool), nil
}

func migrate(args []string) error {
	ctx := context.Background()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is not set")
	}
	pool, err := db.Open(ctx, url)
	if err != nil {
		return err
	}
	applied, err := db.Migrate(ctx, pool)
	if err != nil {
		return err
	}
	fmt.Printf("applied %d migration(s) %v\n", len(applied), applied)
	return nil
}

func runSeed(args []string) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	localDir := fs.String("local-fincen-dir", envOr("SAR_LOCAL_FINCEN_DIR", "./local-fincen"), "directory for the local FinCEN simulator")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	st, err := openDB(ctx)
	if err != nil {
		return err
	}
	abs, _ := filepath.Abs(*localDir)
	svc := api.NewService(st, secrets.Default())
	svc.AllowLocalInProduction = true
	out, err := seed.Load(ctx, svc, abs)
	if err != nil {
		return err
	}
	for k, v := range out {
		fmt.Printf("%s\t%s\n", k, v)
	}
	return nil
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	defAddr := envOr("SAR_ADDR", ":8080")
	if p := os.Getenv("PORT"); p != "" {
		defAddr = ":" + p
	}
	addr := fs.String("addr", defAddr, "listen address")
	dev := fs.Bool("dev", os.Getenv("SAR_DEV") == "1", "development mode: X-User header auth, local simulator allowed for the demo tenant")
	pollEvery := fs.Duration("poll-interval", 15*time.Minute, "how often to fetch FinCEN acknowledgments")
	evidenceDir := fs.String("evidence-dir", envOr("SAR_EVIDENCE_DIR", "./evidence"), "where uploaded case files are kept")
	seedFlag := fs.Bool("seed", false, "load the example data on start (dev)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	log := logger()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := openDB(ctx)
	if err != nil {
		return err
	}
	svc := api.NewService(st, secrets.Default())
	svc.AllowLocalInProduction = *dev
	svc.Webhook = api.WebhookSender(st, secrets.Default(), log)
	if demoMode() {
		if os.Getenv("SAR_SESSION_KEY") == "" {
			return errors.New("SAR_DEMO=1 needs SAR_SESSION_KEY so sign-ins work across instances")
		}
		*dev = true
		svc.AllowLocalInProduction = true
		svc.DemoRoot = demoRoot()
		svc.Webhook = nil
		*evidenceDir = filepath.Join(demoRoot(), "evidence")
		if err := demoSeed(ctx, svc); err != nil {
			return fmt.Errorf("demo seed: %w", err)
		}
	}
	if *seedFlag {
		abs, _ := filepath.Abs(envOr("SAR_LOCAL_FINCEN_DIR", "./local-fincen"))
		if _, err := seed.Load(ctx, svc, abs); err != nil {
			return fmt.Errorf("seed: %w", err)
		}
	}
	srv := &api.Server{Svc: svc, Auth: api.NewAuth(*dev), Web: web.FS(), EvidenceDir: *evidenceDir, Log: log}
	poller := &ack.Poller{Svc: svc, Interval: *pollEvery, Log: log}
	go poller.Run(ctx)

	apiHandler := srv.Handler()
	mux := http.NewServeMux()
	mux.Handle("/", apiHandler)
	mux.Handle("/mcp", mcpserver.Handler(apiHandler, demoMode()))
	mux.Handle("/docs/mcp", mcpserver.DocsPage(demoMode()))
	if demoMode() {
		mux.Handle("/api/cron/reset", demoReset(svc, log))
		mux.Handle("/privacy", http.HandlerFunc(demoPrivacy))
	}
	hs := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		hs.Shutdown(shutdown)
	}()
	log.Info("sar-filer listening", "addr", *addr, "dev", *dev, "poll_interval", pollEvery.String())
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func docs(args []string) error {
	if len(args) > 0 && args[0] == "openapi" {
		server := "http://localhost:8080"
		if len(args) > 1 {
			server = args[1]
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(registry.OpenAPI(server))
	}
	if len(args) > 0 && args[0] == "mcp" {
		fmt.Print(mcpserver.ToolTable())
		return nil
	}
	var b strings.Builder
	b.WriteString("| Command | Args / flags | Does | Route | Roles | Audit event |\n|---|---|---|---|---|---|\n")
	for _, c := range registry.Commands {
		af := strings.Join(append(append([]string{}, wrap(c.Args, "<", ">")...), c.Flags...), " ")
		fmt.Fprintf(&b, "| `sar %s` | %s | %s | `%s %s` | %s | %s |\n", c.Name, code(af), c.Summary, c.Method, c.Path, strings.Join(c.Roles, ", "), c.Event)
	}
	b.WriteString("\n| Route | Screen | Shortcut | Calls |\n|---|---|---|---|\n")
	for _, c := range registry.Commands {
		if c.Shortcut == "" {
			continue
		}
		fmt.Fprintf(&b, "| %s | %s | %s | `%s %s` |\n", c.Screen, c.Summary, c.Shortcut, c.Method, c.Path)
	}
	fmt.Print(b.String())
	return nil
}

func wrap(ss []string, l, r string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = l + s + r
	}
	return out
}

func code(s string) string {
	if s == "" {
		return ""
	}
	return "`" + strings.ReplaceAll(s, "|", "\\|") + "`"
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
