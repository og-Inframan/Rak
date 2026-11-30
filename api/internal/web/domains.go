package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/domains"
	"github.com/og-inframan/rak/api/internal/inframan"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// A customer's own domains (internal/domains): each of a project's apps
// served at a domain its owner has, beside its automatic address. The card on
// the project's page adds one, says the DNS record to set, follows it until
// it is live, and removes it; the plans with CustomDomains have it.

// DomainKeeper keeps the projects' own domains (domains.Keeper).
type DomainKeeper interface {
	Target(ctx context.Context) (inframan.DomainTarget, error)
	Shown(ctx context.Context, projectID string) ([]store.AppDomain, error)
	Add(ctx context.Context, pr store.Project, app, typed string) (store.AppDomain, error)
	Check(ctx context.Context, pr store.Project, id string) (store.AppDomain, error)
	Retry(ctx context.Context, pr store.Project, id string) (store.AppDomain, error)
	Remove(ctx context.Context, pr store.Project, id string) error
	Forget(ctx context.Context, id string) error
	MaxPerApp() int
}

// Why a project's own domain cannot be added now: GET answers it as the
// card's reason, and an add is refused with it.
const (
	domainsNotLive  = "not_live"
	domainsNotSetUp = "not_set_up"
	domainsPlan     = "plan"
)

func (s *Server) domainRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.Handle("GET /api/projects/{id}/domains", user(s.ownProject(s.handleGetDomains)))
	m.Handle("POST /api/projects/{id}/domains", user(s.ownProject(s.handleAddDomain)))
	m.Handle("POST /api/projects/{id}/domains/{domainId}/check", user(s.ownProject(s.handleCheckDomain)))
	m.Handle("POST /api/projects/{id}/domains/{domainId}/retry", user(s.ownProject(s.handleRetryDomain)))
	m.Handle("DELETE /api/projects/{id}/domains/{domainId}", user(s.ownProject(s.handleRemoveDomain)))
	// The admin console sees each project's domains, those taken off its app
	// and left on Inframan too, and forgets one once Inframan has it no more.
	m.Handle("GET /api/admin/projects/{projectId}/domains", s.admin(s.adminProject(s.handleAdminDomains)))
	m.Handle("GET /api/admin/domains", s.admin(s.handleAdminAllDomains))
	m.Handle("POST /api/admin/domains/{domainId}/forget", s.admin(s.handleAdminForgetDomain))
}

// domainApp is one of the project's apps a domain can be of: Name "" is the
// main app, its title the project's name.
type domainApp struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// domainRecord is the DNS record each domain's owner sets: an A record at
// each address of Prod's ingress, or a CNAME at its host name.
type domainRecord struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

// domainView is one of the project's domains, as the card shows it.
type domainView struct {
	ID     string `json:"id"`
	App    string `json:"app"`
	Domain string `json:"domain"`
	// State is dns, issuing, connecting, live, failed or removing (and, for
	// an admin, detached).
	State     string     `json:"state"`
	Error     string     `json:"error,omitempty"`
	URL       string     `json:"url"`
	LiveAt    *time.Time `json:"live_at,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	// ProjectID, ProjectName and ProjectSlug are an admin's list's.
	ProjectID   string `json:"project_id,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	ProjectSlug string `json:"project_slug,omitempty"`
}

func domainViewOf(d store.AppDomain) domainView {
	return domainView{ID: d.ID, App: d.App, Domain: d.Domain, State: string(d.State), Error: d.Error,
		URL: "https://" + d.Domain, LiveAt: d.LiveAt, CheckedAt: d.CheckedAt, CreatedAt: d.CreatedAt}
}

// domainsView is the card: GET's answer, and every change's.
type domainsView struct {
	Available bool `json:"available"`
	// Reason is why a domain cannot be added: domainsNotLive,
	// domainsNotSetUp or domainsPlan; "" where it can. Plan and PlanName
	// are, for domainsPlan, the cheapest plan that has own domains.
	Reason   string   `json:"reason"`
	Plan     plans.ID `json:"plan,omitempty"`
	PlanName string   `json:"plan_name,omitempty"`
	// MaxPerApp is how many domains an app may have.
	MaxPerApp int `json:"max_per_app"`
	// Record is the DNS record to set; nil where Inframan could not say,
	// and RecordError why.
	Record      *domainRecord `json:"record"`
	RecordError string        `json:"record_error,omitempty"`
	// Apps are the project's apps a domain can be of: its main app first.
	Apps    []domainApp  `json:"apps"`
	Domains []domainView `json:"domains"`
}

// domainsPlanOf is the cheapest plan with own domains.
func domainsPlanOf() plans.Plan {
	p, _ := plans.CheapestWith(func(p plans.Plan) bool { return p.CustomDomains })
	return p
}

// domainsReason is why a domain of the project cannot be added now, "" where
// it can.
func (s *Server) domainsReason(ctx context.Context, pr store.Project) (string, error) {
	if s.cfg.Domains == nil {
		return domainsNotSetUp, nil
	}
	if !domains.Live(pr) {
		return domainsNotLive, nil
	}
	if adminActing(ctx) {
		return "", nil
	}
	a, err := s.store.Account(ctx, pr.UserID, s.cfg.Now())
	if err != nil {
		return "", err
	}
	if !plans.Of(a.Plan).CustomDomains {
		return domainsPlan, nil
	}
	return "", nil
}

// domainsCard is the project's card: its domains, the record to set, and
// whether another can be added.
func (s *Server) domainsCard(ctx context.Context, pr store.Project) (domainsView, error) {
	v := domainsView{Apps: []domainApp{{Title: pr.Name, URL: pr.LiveURL}}, Domains: []domainView{}}
	for _, a := range pr.Apps {
		v.Apps = append(v.Apps, domainApp{Name: a.Name, Title: a.Title, URL: a.URL})
	}
	reason, err := s.domainsReason(ctx, pr)
	if err != nil {
		return v, err
	}
	v.Reason, v.Available = reason, reason == ""
	if reason == domainsPlan {
		p := domainsPlanOf()
		v.Plan, v.PlanName = p.ID, p.Name
	}
	k := s.cfg.Domains
	if k == nil {
		return v, nil
	}
	v.MaxPerApp = k.MaxPerApp()
	list, err := k.Shown(ctx, pr.ID)
	if err != nil {
		return v, err
	}
	for _, d := range domains.Sorted(list, pr.Apps) {
		v.Domains = append(v.Domains, domainViewOf(d))
	}
	if v.Available || len(v.Domains) > 0 {
		t, err := k.Target(ctx)
		switch {
		case err != nil:
			s.log.Warn("the address own domains point at could not be read", "error", err.Error())
			v.RecordError = "RAK could not read the address your domain points at just now. Try again in a minute."
		case len(t.Addresses) > 0:
			v.Record = &domainRecord{Type: "A", Values: t.Addresses}
		default:
			v.Record = &domainRecord{Type: "CNAME", Values: []string{t.Host}}
		}
	}
	return v, nil
}

func (s *Server) writeDomainsCard(ctx context.Context, w http.ResponseWriter, pr store.Project, status int, extra map[string]any) {
	v, err := s.domainsCard(ctx, pr)
	if err != nil {
		s.failed(w, "a project's own domains could not be read", err)
		return
	}
	if extra == nil {
		writeJSON(w, status, map[string]any{"domains": v})
		return
	}
	extra["domains"] = v
	writeJSON(w, status, extra)
}

func (s *Server) handleGetDomains(w http.ResponseWriter, r *http.Request) {
	s.writeDomainsCard(r.Context(), w, projectOf(r), http.StatusOK, nil)
}

// refuseDomains answers why the project cannot add a domain now, and says
// whether it did.
func (s *Server) refuseDomains(ctx context.Context, w http.ResponseWriter, pr store.Project) bool {
	reason, err := s.domainsReason(ctx, pr)
	if err != nil {
		s.failed(w, "the customer's plan could not be read", err)
		return true
	}
	switch reason {
	case "":
		return false
	case domainsNotLive:
		writeError(w, http.StatusConflict, domainsNotLive, "Your app goes live first: its own domain can be added once it is.")
	case domainsNotSetUp:
		writeError(w, http.StatusServiceUnavailable, domainsNotSetUp, "Own domains are not set up here yet.")
	case domainsPlan:
		p := domainsPlanOf()
		writeJSON(w, http.StatusPaymentRequired, map[string]any{
			"error": fmt.Sprintf("Your own domain comes with %s: upgrade to serve your app at it.", p.Name),
			"code":  domainsPlan, "plan": p.ID, "upgrade": true,
		})
	}
	return true
}

// domainRefused answers the keeper's refusal and says whether err was one.
func domainRefused(w http.ResponseWriter, err error) bool {
	var r *domains.Refusal
	if !errors.As(err, &r) {
		return false
	}
	status := http.StatusConflict
	switch r.Code {
	case "bad_domain":
		status = http.StatusBadRequest
	case "no_such_app", "not_found":
		status = http.StatusNotFound
	case "unavailable":
		status = http.StatusServiceUnavailable
	}
	writeError(w, status, r.Code, r.Message)
	return true
}

func (s *Server) handleAddDomain(w http.ResponseWriter, r *http.Request) {
	ctx, pr := r.Context(), projectOf(r)
	var body struct {
		App    string `json:"app"`
		Domain string `json:"domain"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if s.refuseDomains(ctx, w, pr) {
		return
	}
	d, err := s.cfg.Domains.Add(ctx, pr, body.App, body.Domain)
	if domainRefused(w, err) {
		return
	}
	if err != nil {
		s.failed(w, "a project's own domain could not be added", err)
		return
	}
	s.writeDomainsCard(ctx, w, pr, http.StatusCreated, map[string]any{"domain": domainViewOf(d)})
}

// domainChange is a change of one of the project's own domains its owner
// asks for: a look now, a certificate issued again, or a removal. It needs
// no plan: a domain added on one is the project's after its plan is lowered.
func (s *Server) domainChange(w http.ResponseWriter, r *http.Request, change func(ctx context.Context, k DomainKeeper, pr store.Project, id string) error) {
	ctx, pr := r.Context(), projectOf(r)
	k := s.cfg.Domains
	if k == nil {
		writeError(w, http.StatusServiceUnavailable, domainsNotSetUp, "Own domains are not set up here yet.")
		return
	}
	err := change(ctx, k, pr, r.PathValue("domainId"))
	if domainRefused(w, err) {
		return
	}
	if err != nil {
		s.failed(w, "a project's own domain could not be changed", err)
		return
	}
	s.writeDomainsCard(ctx, w, pr, http.StatusOK, nil)
}

func (s *Server) handleCheckDomain(w http.ResponseWriter, r *http.Request) {
	s.domainChange(w, r, func(ctx context.Context, k DomainKeeper, pr store.Project, id string) error {
		_, err := k.Check(ctx, pr, id)
		return err
	})
}

func (s *Server) handleRetryDomain(w http.ResponseWriter, r *http.Request) {
	s.domainChange(w, r, func(ctx context.Context, k DomainKeeper, pr store.Project, id string) error {
		_, err := k.Retry(ctx, pr, id)
		return err
	})
}

func (s *Server) handleRemoveDomain(w http.ResponseWriter, r *http.Request) {
	s.domainChange(w, r, func(ctx context.Context, k DomainKeeper, pr store.Project, id string) error {
		return k.Remove(ctx, pr, id)
	})
}

// handleAdminDomains is a project's card as its owner sees it, and every
// domain of the project, those taken off its app and left on Inframan too.
func (s *Server) handleAdminDomains(w http.ResponseWriter, r *http.Request) {
	ctx, pr := r.Context(), projectOf(r)
	v, err := s.domainsCard(ctx, pr)
	if err != nil {
		s.failed(w, "a project's own domains could not be read", err)
		return
	}
	all := []domainView{}
	if ds, ok := s.store.(store.AppDomains); ok {
		list, err := ds.AppDomainsOf(ctx, pr.ID)
		if err != nil {
			s.failed(w, "a project's own domains could not be read", err)
			return
		}
		for _, d := range domains.Sorted(list, pr.Apps) {
			all = append(all, domainViewOf(d))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": v, "all": all})
}

// handleAdminAllDomains is every project's domains in ?state= (comma
// separated; every state where none), oldest first, each with its project:
// ?state=detached are those RAK's staff take off Inframan.
func (s *Server) handleAdminAllDomains(w http.ResponseWriter, r *http.Request) {
	ds, ok := s.store.(store.AppDomains)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"domains": []domainView{}})
		return
	}
	states := []store.DomainState{store.DomainDNS, store.DomainIssuing, store.DomainConnecting, store.DomainLive,
		store.DomainFailed, store.DomainRemoving, store.DomainDetached}
	if q := r.URL.Query().Get("state"); q != "" {
		states = nil
		for _, st := range strings.Split(q, ",") {
			if st = strings.TrimSpace(st); st != "" {
				states = append(states, store.DomainState(st))
			}
		}
	}
	ctx := r.Context()
	list, err := ds.AppDomainsIn(ctx, states, 500)
	if err != nil {
		s.failed(w, "the own domains could not be read", err)
		return
	}
	out := make([]domainView, 0, len(list))
	projects := map[string]store.Project{}
	for _, d := range list {
		v := domainViewOf(d)
		pr, ok := projects[d.ProjectID]
		if !ok {
			if p, err := s.store.Project(ctx, d.ProjectID); err == nil {
				pr = p
			}
			projects[d.ProjectID] = pr
		}
		v.ProjectID, v.ProjectName, v.ProjectSlug = d.ProjectID, pr.Name, pr.Slug
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": out})
}

func (s *Server) handleAdminForgetDomain(w http.ResponseWriter, r *http.Request) {
	k := s.cfg.Domains
	if k == nil {
		writeError(w, http.StatusServiceUnavailable, domainsNotSetUp, "Own domains are not set up here yet.")
		return
	}
	err := k.Forget(r.Context(), r.PathValue("domainId"))
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "There is no such domain.")
	case domainRefused(w, err):
	case err != nil:
		s.failed(w, "a domain could not be forgotten", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"forgotten": true})
	}
}
