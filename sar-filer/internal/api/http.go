package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/registry"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/transport"
)

// Server is the HTTP surface. Every route here is a registry entry.
type Server struct {
	Svc         *Service
	Auth        *Auth
	Web         fs.FS // the built front-end; index.html served for app routes
	EvidenceDir string
	Log         *slog.Logger
}

type ctxKey int

const (
	ctxActor ctxKey = iota
	ctxBank
)

func actorFrom(r *http.Request) Actor { a, _ := r.Context().Value(ctxActor).(Actor); return a }
func bankFrom(r *http.Request) *model.Bank {
	b, _ := r.Context().Value(ctxBank).(*model.Bank)
	return b
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	var ue *UserError
	switch {
	case errors.As(err, &ue):
		writeJSON(w, ue.Code, map[string]any{"error": ue.Msg})
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, 404, map[string]any{"error": "not found"})
	case errors.Is(err, errUnauthenticated):
		writeJSON(w, 401, map[string]any{"error": "sign in first"})
	default:
		s.Log.Error("request failed", "err", err)
		writeJSON(w, 500, map[string]any{"error": err.Error()})
	}
}

func decode(r *http.Request, v any) error {
	defer r.Body.Close()
	d := json.NewDecoder(io.LimitReader(r.Body, 8<<20))
	if err := d.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return bad("bad JSON body: %v", err)
	}
	return nil
}

// resolveBank picks the tenant: X-Bank header, then the session's bank, then
// the first bank the user has a role at.
func (s *Server) resolveBank(ctx context.Context, id Identity, hdr string) (*model.Bank, error) {
	want := hdr
	if want == "" {
		want = id.BankID
	}
	if want != "" {
		b, err := s.Svc.Store.GetBank(ctx, want)
		// A session can outlive its bank (the public demo resets daily); with
		// no explicit X-Bank, fall back to the user's first bank.
		if !(errors.Is(err, store.ErrNotFound) && hdr == "") {
			return b, err
		}
	}
	banks, err := s.Svc.Store.ListBanks(ctx)
	if err != nil {
		return nil, err
	}
	for _, b := range banks {
		if id.Agent || len(RolesOf(b, id.User)) > 0 {
			return b, nil
		}
	}
	if len(banks) > 0 && s.Auth.Dev {
		return banks[0], nil
	}
	return nil, forbidden("%s has no role at any bank", id.User)
}

// authenticate loads actor and bank into the context.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, isConn := s.connectorIdentity(r); isConn {
			if c == nil {
				s.fail(w, errUnauthenticated)
				return
			}
			bank, err := s.Svc.Store.GetBank(r.Context(), c.BankID)
			if err != nil {
				s.fail(w, err)
				return
			}
			ctx := context.WithValue(r.Context(), ctxActor, Actor{ID: "agent:" + c.Name, Roles: []string{"connector"}})
			ctx = context.WithValue(ctx, ctxBank, bank)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		id, err := s.Auth.Identify(r)
		if err != nil {
			s.fail(w, errUnauthenticated)
			return
		}
		bank, err := s.resolveBank(r.Context(), id, r.Header.Get("X-Bank"))
		if err != nil {
			s.fail(w, err)
			return
		}
		var actor Actor
		if id.Agent {
			actor = Actor{ID: "agent:" + id.User, Roles: []string{"agent"}}
		} else {
			actor = Actor{ID: "user:" + id.User, Roles: RolesOf(bank, id.User)}
			if len(actor.Roles) == 0 && !s.Auth.Dev {
				s.fail(w, forbidden("%s has no role at %s", id.User, bank.LegalName))
				return
			}
		}
		ctx := context.WithValue(r.Context(), ctxActor, actor)
		ctx = context.WithValue(ctx, ctxBank, bank)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requireRole guards a route by the registry's roles.
func (s *Server) requireRole(cmd registry.Command, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := actorFrom(r)
		ok := false
		for _, role := range cmd.Roles {
			// "any" means any person or agent. A connector token may only do what
			// names it: it pushes cases, it does not read filings or the audit trail.
			if a.Has(role) || (role == "any" && !a.Has("connector")) {
				ok = true
			}
		}
		if !ok {
			s.fail(w, forbidden("%s needs one of: %s", cmd.Name, strings.Join(cmd.Roles, ", ")))
			return
		}
		h(w, r)
	}
}

func chiPath(p string) string {
	parts := strings.Split(p, "/")
	for i, x := range parts {
		if strings.HasPrefix(x, ":") {
			parts[i] = "{" + x[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}

// Handler mounts every registry command on its route.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer, middleware.Timeout(60*time.Second))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			t := time.Now()
			ww := middleware.NewWrapResponseWriter(w, req.ProtoMajor)
			next.ServeHTTP(ww, req)
			if strings.HasPrefix(req.URL.Path, "/v1/") {
				s.Log.Info("http", "method", req.Method, "path", req.URL.Path, "status", ww.Status(), "ms", time.Since(t).Milliseconds())
			}
		})
	})

	handlers := map[string]http.HandlerFunc{
		"session login":  s.login,
		"session logout": s.logout,
		"session whoami": s.whoami,
		"draft list":     s.listDrafts,
		"draft create":   s.createDraft,
		"draft get":      s.getDraft,
		"draft check":    s.readiness,
		"draft load":     s.addLoad,
		"draft fill":     s.fillFields,
		"draft submit":   s.submit,
		"draft return":   s.returnDraft,
		"draft file":     s.file,
		"draft xml":      s.xml,
		"filing list":    s.listFilings,
		"filing get":     s.getDraft,
		"filing audit":   s.auditPack,
		"filing ack":     s.recordAck,
		"audit list":     s.listAudit,
		"audit verify":   s.verifyAudit,
		"bank list":      s.listBanks,
		"bank add":       s.addBank,
		"bank get":       s.getBank,
		"bank update":    s.updateBank,
		"bank test":      s.testBatch,
		"bank poll":      s.pollAcks,
		"bank live":      s.goLive,
		"bank config":    s.bankConfig,
		"commands list":  func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, registry.Commands) },
		"fields list": func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, 200, map[string]any{"specs": rules.Specs, "categories": rules.Categories})
		},
	}

	for k, v := range s.caseHandlers() {
		handlers[k] = v
	}

	// Session login does not need an existing session.
	r.Post("/v1/session", s.login)
	r.Group(func(g chi.Router) {
		g.Use(s.authenticate)
		for _, cmd := range registry.Commands {
			h, ok := handlers[cmd.Name]
			if !ok {
				panic("registry command without handler: " + cmd.Name)
			}
			if cmd.Name == "session login" {
				continue
			}
			g.Method(cmd.Method, chiPath(cmd.Path), s.requireRole(cmd, h))
		}
	})
	// The API spec and its reference page, generated from the registry.
	r.Get("/openapi.json", func(w http.ResponseWriter, req *http.Request) {
		scheme := "https"
		if req.TLS == nil && (strings.HasPrefix(req.Host, "localhost") || strings.HasPrefix(req.Host, "127.0.0.1")) {
			scheme = "http"
		}
		w.Header().Set("Access-Control-Allow-Origin", "*")
		writeJSON(w, 200, registry.OpenAPI(scheme+"://"+req.Host))
	})
	r.Get("/docs/api", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, apiDocsPage)
	})
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": "true", "demo": s.Svc.DemoRoot != ""})
	})

	// Front-end: static assets, index.html for every app route.
	if s.Web != nil {
		files := http.FileServer(http.FS(s.Web))
		r.NotFound(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/v1/") {
				writeJSON(w, 404, map[string]string{"error": "no such route"})
				return
			}
			p := strings.TrimPrefix(req.URL.Path, "/")
			if p != "" {
				if f, err := s.Web.Open(p); err == nil {
					f.Close()
					files.ServeHTTP(w, req)
					return
				}
			}
			idx, err := fs.ReadFile(s.Web, "index.html")
			if err != nil {
				http.Error(w, "no front-end", 500)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Write(idx)
		})
	}
	return r
}

// ---------- session ----------

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
		Bank  string `json:"bank_id"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	user := strings.ToLower(strings.TrimSpace(in.Email))
	if i := strings.Index(user, "@"); i > 0 {
		user = user[:i]
	}
	if user == "" {
		s.fail(w, bad("email is required"))
		return
	}
	banks, err := s.Svc.Store.ListBanks(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	var bank *model.Bank
	for _, b := range banks {
		if in.Bank != "" && b.ID != in.Bank {
			continue
		}
		if len(RolesOf(b, user)) > 0 {
			bank = b
			break
		}
	}
	if bank == nil {
		s.fail(w, forbidden("%s is not in any bank's directory groups (wizard step 3)", user))
		return
	}
	s.Auth.SetSession(w, user, bank.ID, r.TLS != nil)
	writeJSON(w, 200, map[string]any{"user": "user:" + user, "roles": RolesOf(bank, user), "bank": bank.ID, "bank_name": bank.LegalName})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.Auth.ClearSession(w)
	writeJSON(w, 200, map[string]string{"ok": "true"})
}

func (s *Server) whoami(w http.ResponseWriter, r *http.Request) {
	a, b := actorFrom(r), bankFrom(r)
	banks, _ := s.Svc.Store.ListBanks(r.Context())
	var mine []map[string]any
	for _, x := range banks {
		roles := RolesOf(x, strings.TrimPrefix(a.ID, "user:"))
		if len(roles) > 0 || s.Auth.Dev {
			mine = append(mine, map[string]any{"id": x.ID, "legal_name": x.LegalName, "roles": roles, "environment": x.Environment, "setup_status": x.SetupStatus})
		}
	}
	writeJSON(w, 200, map[string]any{"user": a.ID, "roles": a.Roles, "bank": b.ID, "bank_name": b.LegalName, "environment": b.Environment, "setup_status": b.SetupStatus, "transport": b.Config.Transport.Mode, "banks": mine, "dev": s.Auth.Dev, "demo": s.Svc.DemoRoot != ""})
}

// ---------- drafts ----------

type draftView struct {
	*model.Filing
	Readiness rules.Readiness   `json:"readiness"`
	Actors    map[string]string `json:"actors"`
	Events    []*model.Event    `json:"events,omitempty"`
	Subject   string            `json:"subject"`
	Amount    any               `json:"amount"`
	Category  string            `json:"category"`
}

func (s *Server) view(ctx context.Context, f *model.Filing, withEvents bool) (*draftView, error) {
	v := &draftView{Filing: f, Readiness: rules.Check(f.Fields)}
	actors, err := s.Svc.Store.Actors(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	v.Actors = actors
	last, _ := f.Fields["subjects[0].last_name"].Value.(string)
	first, _ := f.Fields["subjects[0].first_name"].Value.(string)
	v.Subject = strings.TrimSpace(first + " " + last)
	if v.Subject == "" {
		v.Subject = "Unknown"
	}
	v.Amount = f.Fields["activity.amount"].Value
	cat, _ := f.Fields["activity.category"].Value.(string)
	if c, ok := rules.Categories[cat]; ok {
		v.Category = c.Label
		if sub, ok := f.Fields["activity.subtype"].Value.(string); ok {
			if st, ok := c.Subtypes[sub]; ok {
				v.Category += " · " + st.Label
			}
		}
	}
	if withEvents {
		evs, err := s.Svc.Store.ListEvents(ctx, store.EventFilter{BankID: f.BankID, FilingID: f.ID, CaseRef: f.CaseRef})
		if err != nil {
			return nil, err
		}
		for _, e := range evs { // the raw ack XML is in the audit pack, not the timeline
			delete(e.Detail, "ack_xml")
		}
		v.Events = evs
	}
	return v, nil
}

func (s *Server) listDrafts(w http.ResponseWriter, r *http.Request) {
	var statuses []string
	if q := r.URL.Query().Get("status"); q != "" {
		if q == "open" {
			statuses = []string{model.StatusDraft, model.StatusReady, model.StatusApproved}
		} else {
			statuses = strings.Split(q, ",")
		}
	}
	list, err := s.Svc.Store.ListFilings(r.Context(), bankFrom(r).ID, statuses)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]*draftView, 0, len(list))
	for _, f := range list {
		v, err := s.view(r.Context(), f, false)
		if err != nil {
			s.fail(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, 200, out)
}

func (s *Server) listFilings(w http.ResponseWriter, r *http.Request) {
	list, err := s.Svc.Store.ListFilings(r.Context(), bankFrom(r).ID, []string{model.StatusTransmitted, model.StatusAccepted, model.StatusRejected, model.StatusApproved})
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]*draftView, 0, len(list))
	for _, f := range list {
		v, err := s.view(r.Context(), f, false)
		if err != nil {
			s.fail(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, 200, out)
}

func (s *Server) createDraft(w http.ResponseWriter, r *http.Request) {
	var in CreateDraft
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	f, err := s.Svc.CreateDraft(r.Context(), bankFrom(r), actorFrom(r), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	v, _ := s.view(r.Context(), f, false)
	writeJSON(w, 201, v)
}

func (s *Server) loadFiling(w http.ResponseWriter, r *http.Request) (*model.Filing, bool) {
	f, err := s.Svc.Store.GetFiling(r.Context(), chi.URLParam(r, "id"))
	if err != nil || f.BankID != bankFrom(r).ID {
		s.fail(w, store.ErrNotFound)
		return nil, false
	}
	return f, true
}

func (s *Server) getDraft(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFiling(w, r)
	if !ok {
		return
	}
	v, err := s.view(r.Context(), f, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) readiness(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFiling(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, rules.Check(f.Fields))
}

func (s *Server) addLoad(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFiling(w, r)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		s.fail(w, bad("multipart form with a 'file' part is required"))
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		s.fail(w, bad("file part missing"))
		return
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, 32<<20))
	if err != nil {
		s.fail(w, err)
		return
	}
	name := filepath.Base(hdr.Filename)
	if !strings.HasSuffix(strings.ToLower(name), ".csv") && !strings.HasSuffix(strings.ToLower(name), ".json") {
		s.fail(w, bad("only .csv or .json files"))
		return
	}
	if s.EvidenceDir != "" {
		dir := filepath.Join(s.EvidenceDir, bankFrom(r).ID, f.ID)
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, name), body, 0o644)
	}
	ref, err := s.Svc.AddLoad(r.Context(), bankFrom(r), actorFrom(r), f.ID, name, body)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"ref": ref, "bytes": len(body)})
}

func (s *Server) fillFields(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Fields []FieldWrite `json:"fields"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	f, err := s.Svc.FillFields(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), in.Fields)
	if err != nil {
		s.fail(w, err)
		return
	}
	v, _ := s.view(r.Context(), f, false)
	writeJSON(w, 200, v)
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	f, rd, err := s.Svc.Submit(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"))
	if err != nil {
		var ue *UserError
		if errors.As(err, &ue) && ue.Code == 422 {
			writeJSON(w, 422, map[string]any{"error": ue.Msg, "readiness": rd})
			return
		}
		s.fail(w, err)
		return
	}
	v, _ := s.view(r.Context(), f, false)
	writeJSON(w, 200, v)
}

func (s *Server) returnDraft(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	f, err := s.Svc.Return(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), in.Note)
	if err != nil {
		s.fail(w, err)
		return
	}
	v, _ := s.view(r.Context(), f, false)
	writeJSON(w, 200, v)
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if key == "" {
		var in struct {
			Key string `json:"idempotency_key"`
		}
		decode(r, &in)
		key = in.Key
	}
	res, err := s.Svc.File(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), key)
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.Svc.DemoRoot != "" && res.Filing != nil {
		// Serverless instances do not share a disk: fetch the simulator's
		// acknowledgment in the same request that sent the file.
		if _, err := s.Svc.PollAcks(r.Context(), bankFrom(r).ID); err == nil {
			if f, err := s.Svc.Store.GetFiling(r.Context(), res.Filing.ID); err == nil {
				res.Filing = f
			}
		}
	}
	v, _ := s.view(r.Context(), res.Filing, false)
	writeJSON(w, 200, map[string]any{"filing": v, "sent": res.Sent, "already": res.Already, "download": res.Download, "approved_by": res.ApprovedBy})
}

func (s *Server) xml(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFiling(w, r)
	if !ok {
		return
	}
	if len(f.XML) == 0 {
		s.fail(w, conflict("no file yet; submit the draft first"))
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("X-SHA256", f.XMLSHA256)
	if r.URL.Query().Get("download") != "" {
		w.Header().Set("Content-Disposition", "attachment; filename=\""+f.FileName+"\"")
	}
	w.Write(f.XML)
}

// auditPack: JSON by default; ?format=zip gives the examiner a zip with the
// file sent, its hash, the acknowledgment and every event.
func (s *Server) auditPack(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFiling(w, r)
	if !ok {
		return
	}
	evs, err := s.Svc.Store.ListEvents(r.Context(), store.EventFilter{BankID: f.BankID, FilingID: f.ID, CaseRef: f.CaseRef})
	if err != nil {
		s.fail(w, err)
		return
	}
	chain, err := s.Svc.Store.VerifyChain(r.Context(), f.BankID)
	if err != nil {
		s.fail(w, err)
		return
	}
	var ackXML string
	for _, e := range evs {
		if x, ok := e.Detail["ack_xml"].(string); ok && ackXML == "" {
			ackXML = x
		}
		delete(e.Detail, "ack_xml")
	}
	// Events come newest first; the pack reads oldest first.
	for i, j := 0, len(evs)-1; i < j; i, j = i+1, j-1 {
		evs[i], evs[j] = evs[j], evs[i]
	}
	pack := map[string]any{"filing": f, "file_name": f.FileName, "xml_sha256": f.XMLSHA256, "bsa_id": f.BSAID, "events": evs, "chain": chain, "retention": "5 years (31 CFR 1020.320(d))", "generated_at": s.Svc.Now()}
	if r.URL.Query().Get("format") != "zip" {
		pack["xml"] = string(f.XML)
		pack["ack_xml"] = ackXML
		writeJSON(w, 200, pack)
		return
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name string, b []byte) {
		fw, _ := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: s.Svc.Now()})
		fw.Write(b)
	}
	if len(f.XML) > 0 {
		add(f.FileName, f.XML)
		add(f.FileName+".sha256", []byte(f.XMLSHA256+"  "+f.FileName+"\n"))
	}
	if ackXML != "" {
		add(transport.AckName(f.FileName), []byte(ackXML))
	}
	evJSON, _ := json.MarshalIndent(evs, "", "  ")
	add("events.json", evJSON)
	packJSON, _ := json.MarshalIndent(pack, "", "  ")
	add("pack.json", packJSON)
	z.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"audit-%s.zip\"", f.CaseID))
	w.Write(buf.Bytes())
}

func (s *Server) recordAck(w http.ResponseWriter, r *http.Request) {
	f, ok := s.loadFiling(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		s.fail(w, err)
		return
	}
	if r.Header.Get("Content-Type") != "" && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		r.Body = io.NopCloser(bytes.NewReader(body))
		if err := r.ParseMultipartForm(8 << 20); err == nil {
			if file, _, err := r.FormFile("file"); err == nil {
				body, _ = io.ReadAll(file)
				file.Close()
			}
		}
	}
	ack, err := transport.ParseAck(transport.AckName(f.FileName), body)
	if err != nil {
		s.fail(w, bad("%s", err.Error()))
		return
	}
	ack.FileName = f.FileName
	out, err := s.Svc.RecordAck(r.Context(), bankFrom(r), ack, transport.AckName(f.FileName), body)
	if err != nil {
		s.fail(w, err)
		return
	}
	v, _ := s.view(r.Context(), out, false)
	writeJSON(w, 200, map[string]any{"filing": v, "ack": ack})
}

// ---------- audit ----------

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	evs, err := s.Svc.Store.ListEvents(r.Context(), store.EventFilter{BankID: bankFrom(r).ID, Query: r.URL.Query().Get("q"), FilingID: r.URL.Query().Get("filing_id"), Limit: limit})
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, e := range evs {
		delete(e.Detail, "ack_xml")
	}
	if evs == nil {
		evs = []*model.Event{}
	}
	writeJSON(w, 200, evs)
}

func (s *Server) verifyAudit(w http.ResponseWriter, r *http.Request) {
	rep, err := s.Svc.Store.VerifyChain(r.Context(), bankFrom(r).ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, rep)
}

// ---------- banks ----------

func (s *Server) listBanks(w http.ResponseWriter, r *http.Request) {
	banks, err := s.Svc.Store.ListBanks(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	if banks == nil {
		banks = []*model.Bank{}
	}
	writeJSON(w, 200, banks)
}

func (s *Server) getBank(w http.ResponseWriter, r *http.Request) {
	b, err := s.Svc.Store.GetBank(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, b)
}

func (s *Server) addBank(w http.ResponseWriter, r *http.Request) {
	var in model.Bank
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	b, err := s.Svc.CreateBank(r.Context(), actorFrom(r), &in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, b)
}

func (s *Server) updateBank(w http.ResponseWriter, r *http.Request) {
	var in struct {
		model.Bank
		Step int `json:"step"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	b, err := s.Svc.UpdateBank(r.Context(), actorFrom(r), chi.URLParam(r, "id"), in.Bank, in.Step)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, b)
}

func (s *Server) testBatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Count int `json:"count"`
	}
	decode(r, &in)
	b, err := s.Svc.TestBatch(r.Context(), actorFrom(r), chi.URLParam(r, "id"), in.Count)
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.Svc.DemoRoot != "" { // same-instance acknowledgments, as in file
		if _, err := s.Svc.PollAcks(r.Context(), b.ID); err == nil {
			if nb, err := s.Svc.Store.GetBank(r.Context(), b.ID); err == nil {
				b = nb
			}
		}
	}
	writeJSON(w, 200, b)
}

func (s *Server) pollAcks(w http.ResponseWriter, r *http.Request) {
	acks, err := s.Svc.PollAcks(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if acks == nil {
		acks = []*transport.Ack{}
	}
	b, _ := s.Svc.Store.GetBank(r.Context(), chi.URLParam(r, "id"))
	writeJSON(w, 200, map[string]any{"acks": acks, "bank": b})
}

func (s *Server) goLive(w http.ResponseWriter, r *http.Request) {
	b, err := s.Svc.GoLive(r.Context(), actorFrom(r), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, b)
}

func (s *Server) bankConfig(w http.ResponseWriter, r *http.Request) {
	b, err := s.Svc.Store.GetBank(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	y, err := ConfigYAML(b)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml")
	w.Write(y)
}

// apiDocsPage renders /openapi.json with Scalar, an open-source API reference.
const apiDocsPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>SAR Filer API</title></head><body>
<script id="api-reference" data-url="/openapi.json" data-configuration='{"showDeveloperTools":"never","telemetry":false}'></script>
<script src="https://cdn.jsdelivr.net/npm/@scalar/api-reference@1.89.0"></script>
</body></html>`
