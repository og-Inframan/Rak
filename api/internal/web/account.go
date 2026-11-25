package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/og-inframan/rak/api/internal/auth"
	"github.com/og-inframan/rak/api/internal/kit"
	"github.com/og-inframan/rak/api/internal/plans"
	"github.com/og-inframan/rak/api/internal/store"
)

// The plans, a customer's account, their apps' test phone numbers and RAK's
// admins' view of every account (docs/plans/plans-and-credits.md, Web API,
// track A).

// accountRoutes is the account, plans, admin and test-number API.
func (s *Server) accountRoutes(m *http.ServeMux) {
	user := s.auth.RequireUser
	m.HandleFunc("GET /api/plans", s.handlePlans)
	m.Handle("GET /api/account", user(http.HandlerFunc(s.handleAccount)))
	m.Handle("GET /api/projects/{id}/test-numbers", user(s.ownProject(s.handleTestNumbers)))
	m.Handle("POST /api/projects/{id}/test-numbers", user(s.ownProject(s.handleAddTestNumber)))
	m.Handle("DELETE /api/projects/{id}/test-numbers/{phone}", user(s.ownProject(s.handleDeleteTestNumber)))
	m.Handle("GET /api/admin/accounts", s.admin(s.handleAdminAccounts))
	m.Handle("POST /api/admin/accounts/{userId}/plan", s.admin(s.handleAdminPlan))
	m.Handle("POST /api/admin/accounts/{userId}/credits", s.admin(s.handleAdminCredits))
}

// ---- Plans ----

type productView struct {
	ID         plans.ProductID `json:"id"`
	Name       string          `json:"name"`
	Plan       plans.ID        `json:"plan"`
	Months     int             `json:"months"`
	OneTime    bool            `json:"one_time"`
	PricePaise int64           `json:"price_paise"`
	GSTPaise   int64           `json:"gst_paise"`
	TotalPaise int64           `json:"total_paise"`
	// PriceWords is the price before GST as the pricing page writes it.
	PriceWords string `json:"price_words"`
}

// handlePlans is every plan and product, for the pricing page; it needs no
// sign-in.
func (s *Server) handlePlans(w http.ResponseWriter, r *http.Request) {
	products := []productView{}
	for _, p := range plans.Products() {
		products = append(products, productView{
			ID: p.ID, Name: p.Name, Plan: p.Plan, Months: p.Months, OneTime: p.OneTime,
			PricePaise: p.PricePaise, GSTPaise: plans.GSTOf(p.PricePaise), TotalPaise: plans.WithGST(p.PricePaise),
			PriceWords: plans.Rupees(p.PricePaise),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"plans": plans.All(), "products": products,
		"gst_percent": plans.GSTPercent, "payments_ready": s.cfg.Payments != nil,
	})
}

// ---- The account ----

type periodView struct {
	StartsAt     time.Time `json:"starts_at"`
	EndsAt       time.Time `json:"ends_at"`
	Granted      float64   `json:"granted"`
	Spent        float64   `json:"spent"`
	Balance      float64   `json:"balance"`
	BalanceWords string    `json:"balance_words"`
}

func periodOf(p store.CreditPeriod) periodView {
	return periodView{
		StartsAt: p.StartsAt, EndsAt: p.EndsAt,
		Granted: plans.CreditsFloat(p.GrantedMilli), Spent: plans.CreditsFloat(p.SpentMilli),
		Balance: plans.CreditsFloat(p.BalanceMilli()), BalanceWords: plans.Credits(p.BalanceMilli()),
	}
}

// entryView is one entry as the customer reads it: Credits is what it
// spent, below zero for credits given.
type entryView struct {
	At        time.Time `json:"at"`
	Credits   float64   `json:"credits"`
	Note      string    `json:"note"`
	ProjectID *string   `json:"project_id"`
}

type paymentView struct {
	Product     plans.ProductID     `json:"product"`
	AmountPaise int64               `json:"amount_paise"`
	Status      store.PaymentStatus `json:"status"`
	CreatedAt   time.Time           `json:"created_at"`
}

type projectCount struct {
	Count int `json:"count"`
	Max   int `json:"max"`
}

// accountView is GET /api/account's answer, which the billing routes answer
// with too once a payment is verified (viewAccount).
type accountView struct {
	Plan      plans.Plan `json:"plan"`
	PlanUntil *time.Time `json:"plan_until"`
	// Shape is the agents and hosting the plan's apps have now.
	Shape         string        `json:"shape"`
	Period        periodView    `json:"period"`
	Recent        []entryView   `json:"recent"`
	Projects      projectCount  `json:"projects"`
	Payments      []paymentView `json:"payments"`
	PaymentsReady bool          `json:"payments_ready"`
	Admin         bool          `json:"admin"`
}

// recentEntries is how many of the newest entries the account shows.
const recentEntries = 20

// maxProjectsOf is the projects the plan may have, under RAK's own bound over
// every plan.
func (s *Server) maxProjectsOf(p plans.Plan) int {
	if s.cfg.MaxProjects > 0 && s.cfg.MaxProjects < p.MaxProjects {
		return s.cfg.MaxProjects
	}
	return p.MaxProjects
}

// viewAccount is the customer's account as GET /api/account answers it.
func (s *Server) viewAccount(ctx context.Context, u store.User) (accountView, error) {
	a, err := s.accountOf(ctx, u.ID)
	if err != nil {
		return accountView{}, err
	}
	entries, err := s.store.CreditEntries(ctx, u.ID, recentEntries)
	if err != nil {
		return accountView{}, err
	}
	projects, err := s.store.ProjectsOf(ctx, u.ID)
	if err != nil {
		return accountView{}, err
	}
	pays, err := s.store.PaymentsOf(ctx, u.ID)
	if err != nil {
		return accountView{}, err
	}
	v := accountView{
		Plan: a.Plan, PlanUntil: a.Account.PlanUntil, Shape: s.shape(a.Plan).String(),
		Period:        periodOf(a.Period),
		Recent:        []entryView{},
		Projects:      projectCount{Count: len(projects), Max: s.maxProjectsOf(a.Plan)},
		Payments:      []paymentView{},
		PaymentsReady: s.cfg.Payments != nil,
		Admin:         s.isAdmin(u.Email),
	}
	for _, e := range entries {
		ev := entryView{At: e.CreatedAt, Credits: plans.CreditsFloat(e.Milli), Note: e.Note}
		if e.ProjectID != "" {
			id := e.ProjectID
			ev.ProjectID = &id
		}
		v.Recent = append(v.Recent, ev)
	}
	for _, p := range pays {
		v.Payments = append(v.Payments, paymentView{Product: p.Product, AmountPaise: p.AmountPaise, Status: p.Status, CreatedAt: p.CreatedAt})
	}
	return v, nil
}

func (s *Server) handleAccount(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	v, err := s.viewAccount(r.Context(), u)
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ---- Test numbers ----

type testNumberView struct {
	Phone     string    `json:"phone"`
	CreatedAt time.Time `json:"created_at"`
}

// testNumbersWithin is the store's count-and-add in one, which the Postgres
// store has, so two adds at once cannot pass the limit.
type testNumbersWithin interface {
	AddTestNumberWithin(ctx context.Context, n store.TestNumber, max int) (store.TestNumber, error)
}

// ownerPlan is the plan of the project's owner: the signed-in customer, as
// ownProject has checked.
func (s *Server) ownerPlan(ctx context.Context, pr store.Project) (plans.Plan, error) {
	a, err := s.store.Account(ctx, pr.UserID, s.cfg.Now())
	if err != nil {
		return plans.Plan{}, err
	}
	return plans.Of(a.Plan), nil
}

func (s *Server) handleTestNumbers(w http.ResponseWriter, r *http.Request) {
	pr := projectOf(r)
	plan, err := s.ownerPlan(r.Context(), pr)
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	ns, err := s.store.TestNumbers(r.Context(), pr.ID)
	if err != nil {
		s.failed(w, "test numbers could not be read", err)
		return
	}
	out := []testNumberView{}
	for _, n := range ns {
		out = append(out, testNumberView{Phone: n.Phone, CreatedAt: n.CreatedAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"numbers": out, "max": plan.TestNumbers, "phone_codes": plan.PhoneCodes})
}

// handleAddTestNumber keeps a test number with its fixed code, hashed as the
// kit compares a try with it. The code is answered this once.
func (s *Server) handleAddTestNumber(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pr := projectOf(r)
	var body struct {
		Phone string `json:"phone"`
		Code  string `json:"code"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	phone, ok := kit.NormalizePhone(body.Phone)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_phone", "Write a 10-digit Indian mobile number, with or without +91.")
		return
	}
	code := strings.TrimSpace(body.Code)
	switch {
	case code == "":
		var err error
		if code, err = newTestCode(); err != nil {
			s.failed(w, "a test code could not be made", err)
			return
		}
	case !sixDigits(code):
		writeError(w, http.StatusBadRequest, "invalid_code", "A test number's code is six digits.")
		return
	case weakCode(code):
		writeError(w, http.StatusBadRequest, "weak_code",
			"That code is easy to guess: pick six digits that are not all one digit, a run like 123456, or a date. Or leave it out and RAK picks one.")
		return
	}
	if len(s.cfg.KitKeySecret) == 0 {
		s.log.Error("a test number was refused: RAK has no kit key secret")
		writeError(w, http.StatusServiceUnavailable, "unavailable", "Test numbers cannot be added right now. Try again later.")
		return
	}
	plan, err := s.ownerPlan(ctx, pr)
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	n := store.TestNumber{ProjectID: pr.ID, Phone: phone, CodeHash: kit.TestCodeHash(s.cfg.KitKeySecret, pr.Slug, phone, code)}
	var kept store.TestNumber
	if within, ok := s.store.(testNumbersWithin); ok {
		kept, err = within.AddTestNumberWithin(ctx, n, plan.TestNumbers)
	} else {
		var have []store.TestNumber
		if have, err = s.store.TestNumbers(ctx, pr.ID); err == nil {
			known := false
			for _, h := range have {
				known = known || h.Phone == phone
			}
			if !known && len(have) >= plan.TestNumbers {
				err = store.ErrLimit
			} else {
				kept, err = s.store.AddTestNumber(ctx, n)
			}
		}
	}
	if errors.Is(err, store.ErrLimit) {
		writeError(w, http.StatusForbidden, "plan_limit",
			fmt.Sprintf("An app can have %d test numbers. Remove one to add another.", plan.TestNumbers))
		return
	}
	if err != nil {
		s.failed(w, "a test number could not be kept", err)
		return
	}
	s.log.Info("test number kept", "project", pr.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"phone": kept.Phone, "code": code, "created_at": kept.CreatedAt})
}

func (s *Server) handleDeleteTestNumber(w http.ResponseWriter, r *http.Request) {
	pr := projectOf(r)
	phone, ok := kit.NormalizePhone(r.PathValue("phone"))
	var err error
	if ok {
		err = s.store.DeleteTestNumber(r.Context(), pr.ID, phone)
	}
	if !ok || errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such test number.")
		return
	}
	if err != nil {
		s.failed(w, "a test number could not be removed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func sixDigits(code string) bool {
	if len(code) != 6 {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

// weakCode says whether a six-digit code is one a guess would try first: all
// one digit, a run up or down (123456, 654321, 890123), or a date written
// DDMMYY, YYMMDD or MMDDYY.
func weakCode(code string) bool {
	d := make([]int, len(code))
	for i := range code {
		d[i] = int(code[i] - '0')
	}
	same, up, down := true, true, true
	for i := 1; i < len(d); i++ {
		same = same && d[i] == d[0]
		up = up && d[i] == (d[i-1]+1)%10
		down = down && d[i] == (d[i-1]+9)%10
	}
	if same || up || down {
		return true
	}
	a, b, c := d[0]*10+d[1], d[2]*10+d[3], d[4]*10+d[5]
	return isDate(a, b) || isDate(c, b) || isDate(b, a)
}

// isDate says whether day and month make a day of a year: any year, so 29
// February counts.
func isDate(day, month int) bool {
	if month < 1 || month > 12 || day < 1 {
		return false
	}
	return day <= [...]int{31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month-1]
}

// newTestCode is six random digits that are not a weak code.
func newTestCode() (string, error) {
	for {
		n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
		if err != nil {
			return "", err
		}
		if code := fmt.Sprintf("%06d", n.Int64()); !weakCode(code) {
			return code, nil
		}
	}
}

// ---- Admin ----

// admin is next for a signed-in customer whose email is one of
// Config.AdminEmails; to anyone else the route is not there.
func (s *Server) admin(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok, err := s.auth.User(r)
		if err != nil {
			s.failed(w, "a session could not be read", err)
			return
		}
		if !ok || !s.isAdmin(u.Email) {
			writeError(w, http.StatusNotFound, "not_found", "There is no such API route.")
			return
		}
		next(w, r.WithContext(auth.WithUser(r.Context(), u)))
	})
}

type adminUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// adminAccount is one customer as an admin sees them: their plan's ID, and
// their credits this month.
type adminAccount struct {
	User      adminUser  `json:"user"`
	Plan      plans.ID   `json:"plan"`
	PlanUntil *time.Time `json:"plan_until"`
	Balance   float64    `json:"balance"`
	Granted   float64    `json:"granted"`
	Projects  int        `json:"projects"`
}

func adminAccountOf(sum store.AccountSummary) adminAccount {
	return adminAccount{
		User: adminUser{ID: sum.User.ID, Email: sum.User.Email, Name: sum.User.Name},
		Plan: sum.Account.Plan, PlanUntil: sum.Account.PlanUntil,
		Balance: plans.CreditsFloat(sum.Period.BalanceMilli()), Granted: plans.CreditsFloat(sum.Period.GrantedMilli),
		Projects: sum.Projects,
	}
}

func (s *Server) handleAdminAccounts(w http.ResponseWriter, r *http.Request) {
	sums, err := s.store.AccountSummaries(r.Context(), s.cfg.Now())
	if err != nil {
		s.failed(w, "accounts could not be read", err)
		return
	}
	out := []adminAccount{}
	for _, sum := range sums {
		out = append(out, adminAccountOf(sum))
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

// adminAccountAnswer answers an admin's change with the customer's account
// as it is now.
func (s *Server) adminAccountAnswer(ctx context.Context, w http.ResponseWriter, userID string) {
	u, err := s.store.User(ctx, userID)
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	a, err := s.accountOf(ctx, userID)
	if err != nil {
		s.failed(w, "an account could not be read", err)
		return
	}
	projects, err := s.store.ProjectsOf(ctx, userID)
	if err != nil {
		s.failed(w, "projects could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account": adminAccountOf(store.AccountSummary{
		User: u, Account: a.Account, Period: a.Period, Projects: len(projects),
	})})
}

// maxAdminDays is the longest plan an admin gives at once: ten years.
const maxAdminDays = 3660

// handleAdminPlan gives a customer a plan for days days, Free for none.
func (s *Server) handleAdminPlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := r.PathValue("userId")
	var body struct {
		Plan plans.ID `json:"plan"`
		Days int      `json:"days"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if !plans.Known(body.Plan) {
		writeError(w, http.StatusBadRequest, "invalid_plan", fmt.Sprintf("There is no plan %q.", body.Plan))
		return
	}
	now := s.cfg.Now()
	var until *time.Time
	if body.Plan != plans.Free {
		if body.Days < 1 || body.Days > maxAdminDays {
			writeError(w, http.StatusBadRequest, "invalid_days", fmt.Sprintf("A paid plan is given for 1 to %d days.", maxAdminDays))
			return
		}
		end := now.Add(time.Duration(body.Days) * 24 * time.Hour)
		until = &end
	}
	if _, _, err := s.store.SetPlan(ctx, userID, body.Plan, until, now); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "There is no such account.")
			return
		}
		s.failed(w, "a plan could not be given", err)
		return
	}
	admin, _ := auth.UserFrom(ctx)
	s.log.Info("an admin gave a plan", "admin", admin.ID, "user", userID, "plan", body.Plan, "days", body.Days)
	s.adminAccountAnswer(ctx, w, userID)
}

// maxAdminCredits is the most credits an admin gives or takes at once.
const maxAdminCredits = 100_000

// handleAdminCredits gives a customer credits (above zero) or takes them
// (below): an entry spending minus the credits.
func (s *Server) handleAdminCredits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID := r.PathValue("userId")
	var body struct {
		Credits float64 `json:"credits"`
		Note    string  `json:"note"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	milli := int64(0)
	if math.Abs(body.Credits) <= maxAdminCredits {
		milli = int64(math.Round(body.Credits * plans.MilliPerCredit))
	}
	if milli == 0 {
		writeError(w, http.StatusBadRequest, "invalid_credits",
			fmt.Sprintf("Give or take between 0.001 and %d credits.", maxAdminCredits))
		return
	}
	note := strings.Join(strings.Fields(body.Note), " ")
	if utf8.RuneCountInString(note) > 200 {
		writeError(w, http.StatusBadRequest, "invalid_note", "A note is 200 characters at most.")
		return
	}
	if note == "" {
		note = "Credits from RAK"
		if milli < 0 {
			note = "Credits taken back by RAK"
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		s.failed(w, "an adjustment could not be named", err)
		return
	}
	_, _, err := s.store.Charge(ctx, store.CreditEntry{
		UserID: userID, Milli: -milli, Ref: store.RefAdmin, RefID: hex.EncodeToString(raw[:]), Note: note,
	}, s.cfg.Now())
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "There is no such account.")
		return
	}
	if err != nil {
		s.failed(w, "credits could not be given", err)
		return
	}
	admin, _ := auth.UserFrom(ctx)
	s.log.Info("an admin gave credits", "admin", admin.ID, "user", userID, "milli", milli)
	s.adminAccountAnswer(ctx, w, userID)
}
