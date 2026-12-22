package api

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/MAKaminski/sar-filer/sar-filer/internal/model"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/rules"
	"github.com/MAKaminski/sar-filer/sar-filer/internal/store"
)

// connectorIdentity resolves a per-bank connector token (sarc_…). The bank
// comes from the token, never from a header, so a connector can only ever
// write into the bank that issued it.
func (s *Server) connectorIdentity(r *http.Request) (*model.Connector, bool) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer sarc_") {
		return nil, false
	}
	sum := sha256.Sum256([]byte(strings.TrimPrefix(h, "Bearer ")))
	c, err := s.Svc.Store.ConnectorByToken(r.Context(), hex.EncodeToString(sum[:]))
	if err != nil {
		return nil, true // looked like a connector token but is unknown or revoked
	}
	return c, true
}

func (s *Server) caseHandlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"case list":        s.listCases,
		"case add":         s.addCases,
		"case get":         s.getCase,
		"case update":      s.updateCase,
		"case start":       s.startSAR,
		"case close":       s.proposeNoSAR,
		"case decide":      s.decideNoSAR,
		"case reopen":      s.reopenCase,
		"intake fields":    s.intakeFields,
		"connector list":   s.listConnectors,
		"connector add":    s.addConnector,
		"connector revoke": s.revokeConnector,
	}
}

type stageInfo struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Group string `json:"group"`
	Count int    `json:"count"`
}

func (s *Server) listCases(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	bank, who := bankFrom(r), actorFrom(r)
	f := store.CaseFilter{BankID: bank.ID, Group: q.Get("group"), Stage: q.Get("stage"), Query: q.Get("q")}
	if q.Get("mine") == "true" {
		f.Assignee = strings.TrimPrefix(who.ID, "user:")
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	if q.Get("format") == "csv" {
		f.Limit, f.Offset = 500, 0
		var all []*model.Case
		for {
			page, total, err := s.Svc.Store.ListCases(r.Context(), f)
			if err != nil {
				s.fail(w, err)
				return
			}
			all = append(all, page...)
			f.Offset += len(page)
			if len(page) == 0 || f.Offset >= total {
				break
			}
		}
		// Exports carry SAR-related data: record who took what.
		if err := s.Svc.RecordExport(r.Context(), bank, who, r.URL.RawQuery, len(all)); err != nil {
			s.fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"cases-%s.csv\"", s.Svc.Now().Format("2006-01-02")))
		cw := csv.NewWriter(w)
		cw.Write([]string{"case_id", "stage", "subject", "category", "amount", "detected_at", "detection_confirmed", "due_at", "overdue", "assignee", "priority", "source", "bsa_id"})
		for _, c := range all {
			amt := ""
			if c.Amount != nil {
				amt = strconv.FormatFloat(*c.Amount, 'f', 2, 64)
			}
			cw.Write([]string{c.CaseID, c.Stage, c.Subject, c.Category, amt, fmtDay(c.DetectedAt), strconv.FormatBool(c.DetectionConfirmed), fmtDay(c.DueAt), strconv.FormatBool(c.Overdue), c.Assignee, c.Priority, c.Source, c.BSAID})
		}
		cw.Flush()
		return
	}
	rows, total, err := s.Svc.Store.ListCases(r.Context(), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	counts, err := s.Svc.Store.CaseCounts(r.Context(), bank.ID, f.Assignee)
	if err != nil {
		s.fail(w, err)
		return
	}
	stages := make([]stageInfo, 0, len(store.Stages))
	for _, st := range store.Stages {
		stages = append(stages, stageInfo{st.Key, st.Label, st.Group, counts[st.Key]})
	}
	if rows == nil {
		rows = []*model.Case{}
	}
	writeJSON(w, 200, map[string]any{"cases": rows, "total": total, "stages": stages, "overdue": counts["overdue"], "review_due": counts["review_due"]})
}

func (s *Server) addCases(w http.ResponseWriter, r *http.Request) {
	var in AddCasesIn
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	out, err := s.Svc.AddCases(r.Context(), bankFrom(r), actorFrom(r), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	code := 200
	if !out.DryRun && out.Created > 0 {
		code = 201
	}
	writeJSON(w, code, out)
}

func (s *Server) loadCase(w http.ResponseWriter, r *http.Request) (*model.Case, bool) {
	c, err := s.Svc.Store.GetTrackedCase(r.Context(), chi.URLParam(r, "id"))
	if err != nil || c.BankID != bankFrom(r).ID {
		s.fail(w, store.ErrNotFound)
		return nil, false
	}
	return c, true
}

func (s *Server) getCase(w http.ResponseWriter, r *http.Request) {
	c, ok := s.loadCase(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	filings, err := s.Svc.Store.FilingsOfCase(ctx, c.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	evs, err := s.Svc.Store.ListEvents(ctx, store.EventFilter{BankID: c.BankID, CaseRef: c.ID, Limit: 500})
	if err != nil {
		s.fail(w, err)
		return
	}
	seen := map[int64]bool{}
	for _, e := range evs {
		seen[e.ID] = true
	}
	for _, f := range filings {
		fe, err := s.Svc.Store.ListEvents(ctx, store.EventFilter{BankID: c.BankID, FilingID: f.ID, Limit: 500})
		if err != nil {
			s.fail(w, err)
			return
		}
		for _, e := range fe {
			if !seen[e.ID] {
				evs, seen[e.ID] = append(evs, e), true
			}
		}
	}
	sort.Slice(evs, func(i, j int) bool { return evs[i].ID > evs[j].ID })
	for _, e := range evs {
		delete(e.Detail, "ack_xml")
	}
	views := make([]any, 0, len(filings))
	for _, f := range filings {
		v, err := s.view(ctx, f, false)
		if err != nil {
			s.fail(w, err)
			return
		}
		views = append(views, v)
	}
	if evs == nil {
		evs = []*model.Event{}
	}
	writeJSON(w, 200, map[string]any{"case": c, "filings": views, "events": evs, "targets": rules.IntakeTargets})
}

func (s *Server) updateCase(w http.ResponseWriter, r *http.Request) {
	var in CaseUpdate
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Svc.UpdateCase(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), in); err != nil {
		s.fail(w, err)
		return
	}
	s.getCase(w, r)
}

func (s *Server) startSAR(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Type string `json:"type"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	f, err := s.Svc.StartSAR(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), in.Type)
	if err != nil {
		s.fail(w, err)
		return
	}
	v, _ := s.view(r.Context(), f, false)
	writeJSON(w, 201, v)
}

func (s *Server) proposeNoSAR(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Svc.ProposeNoSAR(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), in.Reason); err != nil {
		s.fail(w, err)
		return
	}
	s.getCase(w, r)
}

func (s *Server) decideNoSAR(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Svc.DecideNoSAR(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), in.Approve, in.Note); err != nil {
		s.fail(w, err)
		return
	}
	s.getCase(w, r)
}

func (s *Server) reopenCase(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	if err := s.Svc.Reopen(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"), in.Reason); err != nil {
		s.fail(w, err)
		return
	}
	s.getCase(w, r)
}

// intakeFields: the import vocabulary, the bank's saved mappings, and a
// suggested mapping for ?headers= (the saved one for ?source= wins).
func (s *Server) intakeFields(w http.ResponseWriter, r *http.Request) {
	bank := bankFrom(r)
	saved, err := s.Svc.Store.Mappings(r.Context(), bank.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := map[string]any{"targets": rules.IntakeTargets, "mappings": saved, "max_per_call": MaxCasesPerCall}
	if hs := r.URL.Query().Get("headers"); hs != "" {
		headers := strings.Split(hs, ",")
		out["suggested"] = SuggestFor(headers, saved[sourceName(r.URL.Query().Get("source"))])
	}
	writeJSON(w, 200, out)
}

// SuggestFor maps headers using a saved mapping first, then the synonym table.
func SuggestFor(headers []string, saved map[string]string) map[string]string {
	out := map[string]string{}
	var rest []string
	used := map[string]bool{}
	for _, h := range headers {
		if k, ok := saved[h]; ok && k != "" {
			out[h], used[k] = k, true
		} else {
			rest = append(rest, h)
		}
	}
	for h, k := range rules.SuggestMapping(rest) {
		if !used[k] {
			out[h], used[k] = k, true
		}
	}
	return out
}

func (s *Server) listConnectors(w http.ResponseWriter, r *http.Request) {
	cs, err := s.Svc.Store.ListConnectors(r.Context(), bankFrom(r).ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if cs == nil {
		cs = []*model.Connector{}
	}
	writeJSON(w, 200, cs)
}

func (s *Server) addConnector(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, err)
		return
	}
	c, token, err := s.Svc.AddConnector(r.Context(), bankFrom(r), actorFrom(r), in.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"connector": c, "token": token, "note": "Shown once. Store it in the sending system's secret store."})
}

func (s *Server) revokeConnector(w http.ResponseWriter, r *http.Request) {
	c, err := s.Svc.RevokeConnector(r.Context(), bankFrom(r), actorFrom(r), chi.URLParam(r, "id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, 200, c)
}
