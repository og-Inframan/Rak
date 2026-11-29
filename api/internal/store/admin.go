package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// RAK's admin console: reads across every customer, each list paged in SQL,
// and the audit log of what RAK's admins did and read. It is apart from
// Store, as Gallery is: the Postgres store has it, and the web API asks for it.

// Page is a page of a list: Page from 1, at most Limit rows.
type Page struct {
	Page  int
	Limit int
}

// MaxAdminLimit is the most rows an admin's list answers at once.
const MaxAdminLimit = 100

// DefaultAdminLimit is a list's page where none is asked for.
const DefaultAdminLimit = 50

// norm is the page's limit and offset, held to MaxAdminLimit.
func (p Page) norm() (limit, offset int) {
	limit = p.Limit
	if limit <= 0 {
		limit = DefaultAdminLimit
	}
	limit = min(limit, MaxAdminLimit)
	page := max(p.Page, 1)
	return limit, (page - 1) * limit
}

// OverviewQuery is what the overview counts: Since is the period's start (a
// zero time is all time), Day the start of today (India's), Week and Month a
// week and thirty days ago, and Now now.
type OverviewQuery struct {
	Since, Day, Week, Month, Now time.Time
}

// Overview is RAK's business in numbers. Every count but the period's is of
// now.
type Overview struct {
	// Signups are accounts made today, in the last week and month, and in
	// the period.
	SignupsDay, SignupsWeek, SignupsMonth, SignupsPeriod int
	// People is every account, and ByPlan how many are on each plan now.
	People int
	ByPlan map[plans.ID]int
	// Paying is the accounts that paid in the period; RevenuePaise what
	// they paid, GST included, GSTPaise its GST, Payments how many
	// payments.
	Paying       int
	RevenuePaise int64
	GSTPaise     int64
	Payments     int
	// Credits in the period, in milli-credits: GrantedMilli the plans'
	// grants of the periods that began in it, GivenMilli and TakenMilli
	// admins' gifts and takes, SpentMilli what work was charged (less
	// refunds), and that by what it was for.
	GrantedMilli, GivenMilli, TakenMilli, SpentMilli   int64
	SpentPlannerMilli, SpentBuildsMilli, SpentSMSMilli int64
	// What RAK's models cost in the period, where it is recorded, in dollar
	// micros: the builds' runs and the Pro previews' conversations. A
	// planner's turn is kept as its credits alone (SpentPlannerMilli).
	BuildCostMicros, PreviewCostMicros int64
	// Projects by their status now, and how many serve an app.
	ProjectsByStatus map[ProjectStatus]int
	AppsLive         int
	// Builds now: running, queued, and Background those begun ahead of the
	// customer's Build it, which wait for it (queued or running).
	BuildsRunning, BuildsQueued, BuildsBackground int
	// FailedDay is how many builds failed in the last 24 hours; Failures
	// the newest of them, OverviewFailures at most.
	FailedDay int
	Failures  []AdminBuild
}

// OverviewFailures is how many of the last day's failures the overview
// reads.
const OverviewFailures = 10

// AccountQuery is the accounts an admin lists: Search a part of a name or
// an email, Plan the plan they are on now ("" any), Since made since (a
// zero time any), and Sort "" for newest first or "spent" for the most
// spent since SpentSince.
type AccountQuery struct {
	Search     string
	Plan       plans.ID
	Since      time.Time
	Sort       string
	SpentSince time.Time
	Page
}

// AdminAccount is an account as an admin reads it.
type AdminAccount struct {
	User    User
	Account Account
	// Period is the account's newest credit period; PeriodOpen says now
	// falls in it. Where it does not, the next is made at the account's
	// next work, with its plan's credits.
	Period     CreditPeriod
	PeriodOpen bool
	Projects   int
	// Apps are its apps across its projects, each project's main app among
	// them: what its plan's limit counts (apps-table.md).
	Apps int
	// LastSeenAt is the last time RAK saw the account: a sign-in, a message
	// to the planner, a project's page in front of them. Nil for never.
	LastSeenAt *time.Time
	// SpentMilli is what its work was charged since the query's
	// SpentSince, for a list sorted by it.
	SpentMilli int64
	// PeriodAdminMilli is what admins gave (below zero) and took in Period,
	// read by AdminAccount alone: Period's SpentMilli counts them with its
	// work.
	PeriodAdminMilli int64
}

// SignIns is how the account signs in, from what the store keeps of it:
// "google", or "dev" for development's sign-in. RAK keeps no phone of its
// customers yet.
func (a AdminAccount) SignIns() []string {
	if strings.HasPrefix(a.User.GoogleSub, "dev:") {
		return []string{"dev"}
	}
	if a.User.GoogleSub != "" {
		return []string{"google"}
	}
	return []string{}
}

// AdminLedgerEntry is a credit entry as an admin reads it: its project's
// name, and for an admin's gift or take the reason they gave and who they
// were.
type AdminLedgerEntry struct {
	CreditEntry
	ProjectName string
	Reason      string
	AdminEmail  string
}

// ProjectQuery is the projects an admin lists: Search a part of the
// project's name, its slug or its owner's email or name; State planning,
// building, live or failed ("" any); Plan its owner's plan now; and Sort ""
// for the newest activity first, or "cost" for what its builds cost since
// CostSince, most first.
type ProjectQuery struct {
	Search    string
	State     string
	Plan      plans.ID
	Sort      string
	CostSince time.Time
	Page
}

// ProjectStates are the states a project is listed by, each the statuses it
// is.
var ProjectStates = map[string][]ProjectStatus{
	"planning": {ProjectChatting, ProjectSpecProposed},
	"building": {ProjectBuilding},
	"live":     {ProjectLive, ProjectChanging},
	"failed":   {ProjectFailed},
}

// StateOf is the state a project's status is listed under.
func StateOf(s ProjectStatus) string {
	for state, statuses := range ProjectStates {
		for _, st := range statuses {
			if st == s {
				return state
			}
		}
	}
	return ""
}

// AdminProject is a project as an admin lists it: its owner, their plan
// now, and when it was last active (written, messaged, built).
type AdminProject struct {
	Project      Project
	Owner        User
	OwnerAccount Account
	ActiveAt     time.Time
	// CostMicros is what its builds cost since the query's CostSince, for a
	// list sorted by it.
	CostMicros int64
}

// ProjectFacts is what an admin reads of a project's conversation without
// reading it: how many messages, the customer's among them, and
// conversations, and how many test numbers its app has.
type ProjectFacts struct {
	Messages      int
	UserMessages  int
	Conversations int
	TestNumbers   int
	ActiveAt      time.Time
}

// AdminBuild is a build as an admin reads it: its project, its owner, and
// the credits its runs were charged.
type AdminBuild struct {
	Build Build
	// The project's name, slug and builder agents (an Inframan run's
	// address names the agent), and its owner.
	ProjectName      string
	ProjectSlug      string
	BuilderServiceID string
	StepsServiceID   string
	OwnerID          string
	OwnerEmail       string
	OwnerName        string
	CreditsMilli     int64
}

// BuildQuery is the builds an admin lists: Active those queued or running
// (oldest first), else those that failed since Since (newest first).
type BuildQuery struct {
	Active bool
	Since  time.Time
	Page
}

// PaymentQuery is the payments an admin lists: Status one of PaymentStatus
// ("" any), Since made or paid since (a zero time any), and Search a part of
// the payer's email or name, or the gateway's order.
type PaymentQuery struct {
	Status PaymentStatus
	Since  time.Time
	Search string
	Page
}

// AdminPayment is a payment with whose it is.
type AdminPayment struct {
	Payment
	UserEmail string
	UserName  string
}

// AuditEntry is one row of the audit log: an admin action, or an admin's
// reading of a customer's conversation.
type AuditEntry struct {
	ID         int64
	At         time.Time
	AdminID    string
	AdminEmail string
	// Action is what was done: "plan.give", "credits.give",
	// "conversation.view", "gallery.hide"…
	Action    string
	UserID    string
	ProjectID string
	Reason    string
	Details   json.RawMessage
	// Read with the row: the account's email and name, the project's name.
	UserEmail   string
	UserName    string
	ProjectName string
}

// AuditQuery is the audit log an admin lists, newest first: Action a whole
// action or its first word ("plan" for "plan.give"), UserID and ProjectID
// what it was about.
type AuditQuery struct {
	Action    string
	UserID    string
	ProjectID string
	Page
}

// MaxAuditReason is the longest reason an audit row keeps.
const MaxAuditReason = 500

// Admin is the part of a store that RAK's admin console reads and its audit
// log; the Postgres store has it.
type Admin interface {
	AdminOverview(ctx context.Context, q OverviewQuery) (Overview, error)
	// AdminAccounts is a page of accounts, and how many match.
	AdminAccounts(ctx context.Context, q AccountQuery, now time.Time) (rows []AdminAccount, total int, err error)
	// AdminAccount is one account; ErrNotFound for none.
	AdminAccount(ctx context.Context, userID string, now time.Time) (AdminAccount, error)
	// AdminLedger is a page of an account's credit entries, newest first,
	// and whether there are more.
	AdminLedger(ctx context.Context, userID string, page Page) (rows []AdminLedgerEntry, more bool, err error)
	AdminProjects(ctx context.Context, q ProjectQuery, now time.Time) (rows []AdminProject, total int, err error)
	// AdminProject is one project with its owner; ErrNotFound for none.
	AdminProject(ctx context.Context, projectID string, now time.Time) (AdminProject, ProjectFacts, error)
	// AdminProjectBuilds is a page of a project's builds, newest first.
	AdminProjectBuilds(ctx context.Context, projectID string, page Page) (rows []AdminBuild, more bool, err error)
	AdminBuilds(ctx context.Context, q BuildQuery) (rows []AdminBuild, more bool, err error)
	AdminPayments(ctx context.Context, q PaymentQuery) (rows []AdminPayment, total int, err error)
	// AddAudit keeps a row of the audit log, at the store's time.
	AddAudit(ctx context.Context, e AuditEntry) (AuditEntry, error)
	AuditLog(ctx context.Context, q AuditQuery) (rows []AuditEntry, more bool, err error)
}
