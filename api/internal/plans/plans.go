// Package plans is RAK's plans and credits: what each plan gives, what it
// costs the customer, and how what RAK spends becomes credits
// (docs/plans/plans-and-credits.md).
//
// A credit is ₹10 of RAK's real cost on every plan. The customer sees whole
// credits ("6.4 credits"); RAK counts them in thousandths (milli-credits), so
// a planner's turn of a few paise is counted exactly.
package plans

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// ID names a plan.
type ID string

const (
	// Free is every account's plan until it pays: 8 credits a month, the
	// light agents, an app that sleeps when nobody visits, phone sign-in
	// for the owner's test numbers alone, and the app shown in RAK's gallery.
	Free ID = "free"
	// GoLive is Free's agents with the app always on, real phone codes and
	// 30 credits a month.
	GoLive ID = "go_live"
	// Pro is the best agents, three designs, always on, 100 credits a month
	// and up to three projects.
	Pro ID = "pro"
	// Showcase is RAK's own, for the apps it builds to show what it builds:
	// Pro's planner and designs with Haiku builders (AgentsHaiku), on
	// Free's hosting (asleep when nobody visits, a database of its own on the
	// Postgres every Free app shares, so an app needs no disk of its own), shown in the gallery, and room for many
	// apps. RAK's staff give it from the admin; it is never sold or listed.
	Showcase ID = "showcase"
)

// Agents is which agents a project is planned and built by.
type Agents string

const (
	// AgentsLite is DeepSeek through Prod's OpenRouter model connection,
	// with no effort, for the planner and both builders: its flash model
	// plans and builds.
	AgentsLite Agents = "lite"
	// AgentsFull is the planner and builders RAK had before plans, on Sonnet
	// since 2026-11-27, with the designer, Opus, for the designs
	// (docs/plans/opus-for-designs.md).
	AgentsFull Agents = "full"
	// AgentsHaiku is AgentsFull's planner (Sonnet) and designer (Opus) with both
	// builders on Haiku, about a twentieth of Sonnet's price
	// (docs/plans/haiku-builders.md). Showcase's alone, RAK's own apps, while
	// RAK learns whether Haiku builds them as well.
	AgentsHaiku Agents = "haiku"
)

// Hosting is how a project's app runs.
type Hosting string

const (
	// HostingScaleToZero runs each web service on Knative with at most one
	// copy, and none while nobody visits.
	HostingScaleToZero Hosting = "scale_to_zero"
	// HostingAlwaysOn runs one copy of each web service at all times.
	HostingAlwaysOn Hosting = "always_on"
)

// Plan is what a plan gives. Its apps' data is not one of them: on every
// plan an app keeps it in a database of its own on the Postgres every app
// shares (RAK_FREE_DB_INSTALL), never in a Postgres of its own
// (orchestrator/server.go, MoveToSharedDatabase).
type Plan struct {
	ID   ID     `json:"id"`
	Name string `json:"name"`
	// MonthlyCredits is the whole credits granted each period. They do not
	// carry over.
	MonthlyCredits int64 `json:"monthly_credits"`
	// MaxApps is the apps an account on the plan may have, across its
	// projects: each project's main app and the apps it adds
	// (docs/plans/apps-table.md); a project only groups its apps. Apps
	// made before a plan was lowered are kept; no more are made.
	MaxApps int     `json:"max_apps"`
	Agents  Agents  `json:"agents"`
	Hosting Hosting `json:"hosting"`
	// Designs is how many designs the planner may make for one palette
	// choice.
	Designs int `json:"designs"`
	// MaxSteps is how many steps a spec may plan the app in: six on every
	// plan, each built in turn as far as the account's credits pay
	// (docs/plans/change-plans.md). No plan limits how many are built.
	MaxSteps int `json:"max_steps"`
	// PhoneCodes is whether RAK Kit sends real sign-in codes by SMS for the
	// plan's apps. Without it, phone sign-in works for the owner's test
	// numbers alone, with their fixed codes, and no SMS is sent.
	PhoneCodes bool `json:"phone_codes"`
	// TestNumbers is how many test phone numbers each app may have.
	TestNumbers int `json:"test_numbers"`
	// Gallery says the plan's live apps are shown in RAK's gallery of what
	// it has built, "Built with RAK" (docs/plans/live-build/R5.md), and
	// their owners cannot keep them out but by going to a plan without it.
	Gallery bool `json:"gallery"`
	// Internal is a plan RAK's staff give from the admin alone: never
	// listed on the pricing page or sold, never upgraded to, and not bound by
	// RAK's own bound on projects (RAK_MAX_PROJECTS).
	Internal bool `json:"internal,omitempty"`
	// Android is whether a live app of the plan can be downloaded as an
	// Android app, to try and to publish on Google Play
	// (docs/plans/android-app.md).
	Android bool `json:"android"`
	// CustomDomains is whether the plan's apps can be served at their
	// owner's own domains (internal/domains), beside their automatic
	// addresses. A domain added on a plan with it is kept when the plan is
	// lowered; no more are added.
	CustomDomains bool `json:"custom_domains"`
	// Payments is whether a live app of the plan takes payment online
	// through its owner's own Razorpay account, which they connect on the
	// project page (web/app_payments.go, the engine's payments).
	Payments bool `json:"payments"`
	// Checker is whether each step's release, once live, is checked by RAK's
	// checker (Sonnet), whose issues go back to the
	// builder as a fix, two rounds at most (docs/plans/haiku-checker.md). On
	// for the Haiku builders (Showcase) and the full ones (Pro), whose steps
	// are worth a second look before the owner finds what broke; off for the
	// lite builders (Free, Go Live). Its runs are charged as the builders'
	// are. A bug report's investigation, the same agent's other mode, runs on
	// every plan.
	Checker bool `json:"checker"`
}

var plans = map[ID]Plan{
	Free: {
		ID: Free, Name: "Free", MonthlyCredits: 8, MaxApps: 1,
		Agents: AgentsLite, Hosting: HostingScaleToZero,
		Designs: 1, MaxSteps: 6, PhoneCodes: false, TestNumbers: 10, Gallery: true,
	},
	GoLive: {
		ID: GoLive, Name: "Go Live", MonthlyCredits: 30, MaxApps: 1,
		Agents: AgentsLite, Hosting: HostingAlwaysOn,
		Designs: 1, MaxSteps: 6, PhoneCodes: true, TestNumbers: 10, Android: true, Payments: true, CustomDomains: true,
	},
	Pro: {
		ID: Pro, Name: "Pro", MonthlyCredits: 100, MaxApps: 3,
		Agents: AgentsFull, Hosting: HostingAlwaysOn,
		Designs: 3, MaxSteps: 6, PhoneCodes: true, TestNumbers: 10, Android: true, Payments: true, CustomDomains: true,
		Checker: true,
	},
	Showcase: {
		ID: Showcase, Name: "Showcase", MonthlyCredits: 100, MaxApps: 30,
		Agents: AgentsHaiku, Hosting: HostingScaleToZero,
		Designs: 3, MaxSteps: 6, PhoneCodes: false, TestNumbers: 10, Gallery: true,
		Internal: true, Android: true, Payments: true, Checker: true, CustomDomains: true,
	},
}

// Of is the plan id names; an id RAK does not know is Free.
func Of(id ID) Plan {
	if p, ok := plans[id]; ok {
		return p
	}
	return plans[Free]
}

// Known says whether id names a plan.
func Known(id ID) bool {
	_, ok := plans[id]
	return ok
}

// All is every plan, cheapest first.
func All() []Plan {
	return []Plan{plans[Free], plans[GoLive], plans[Pro]}
}

// Given is every plan RAK's staff may give from the admin: All, then the
// internal ones.
func Given() []Plan {
	return append(All(), plans[Showcase])
}

// CheapestWith is the cheapest plan of which has says true; ok false where
// none is.
func CheapestWith(has func(Plan) bool) (Plan, bool) {
	for _, p := range All() {
		if has(p) {
			return p, true
		}
	}
	return Plan{}, false
}

// Shape is what a project's repository is rendered with: which agents build
// it and how its app runs. It is what the orchestrator writes into the
// project's inframan.yaml, and what it compares to know a project's
// repository needs rewriting after its owner's plan changed.
type Shape struct {
	Agents  Agents  `json:"agents"`
	Hosting Hosting `json:"hosting"`
}

// String is the shape as it is kept on a project ("lite/scale_to_zero"); ""
// for the zero Shape.
func (s Shape) String() string {
	if s.Agents == "" && s.Hosting == "" {
		return ""
	}
	return string(s.Agents) + "/" + string(s.Hosting)
}

// ParseShape reads Shape.String; ok false for anything else, "" included.
func ParseShape(v string) (Shape, bool) {
	a, h, found := strings.Cut(v, "/")
	s := Shape{Agents: Agents(a), Hosting: Hosting(h)}
	if !found || (s.Agents != AgentsLite && s.Agents != AgentsFull && s.Agents != AgentsHaiku) ||
		(s.Hosting != HostingScaleToZero && s.Hosting != HostingAlwaysOn) {
		return Shape{}, false
	}
	return s, true
}

// Shape is the plan's.
func (p Plan) Shape() Shape { return Shape{Agents: p.Agents, Hosting: p.Hosting} }

// ShapeOn is the plan's shape on an infrastructure that may not run Knative
// yet: scale-to-zero hosting needs it, so without it the app is always on.
func (p Plan) ShapeOn(knative bool) Shape {
	s := p.Shape()
	if s.Hosting == HostingScaleToZero && !knative {
		s.Hosting = HostingAlwaysOn
	}
	return s
}

// ProductID names something a customer can buy.
type ProductID string

const (
	GoLiveMonth ProductID = "go_live_month"
	GoLiveYear  ProductID = "go_live_year"
	ProMonth    ProductID = "pro_month"
	// DoneForYou is RAK's team building the app with the customer on a
	// call: a month of Pro, and a note for the team to reach them.
	DoneForYou ProductID = "done_for_you"
)

// Product is something a customer can buy.
type Product struct {
	ID   ProductID `json:"id"`
	Name string    `json:"name"`
	// Plan is the plan it gives, for Months months (30 days each).
	Plan   ID  `json:"plan"`
	Months int `json:"months"`
	// PricePaise is its price before GST.
	PricePaise int64 `json:"price_paise"`
	// OneTime is a purchase that is not a plan's renewal (Done for you).
	OneTime bool `json:"one_time"`
}

var products = map[ProductID]Product{
	GoLiveMonth: {ID: GoLiveMonth, Name: "Go Live, one month", Plan: GoLive, Months: 1, PricePaise: 499_00},
	GoLiveYear:  {ID: GoLiveYear, Name: "Go Live, one year", Plan: GoLive, Months: 12, PricePaise: 4999_00},
	ProMonth:    {ID: ProMonth, Name: "Pro, one month", Plan: Pro, Months: 1, PricePaise: 1760_00},
	DoneForYou:  {ID: DoneForYou, Name: "Done for you", Plan: Pro, Months: 1, PricePaise: 4999_00, OneTime: true},
}

// ProductOf is the product id names.
func ProductOf(id ProductID) (Product, bool) {
	p, ok := products[id]
	return p, ok
}

// Products is everything for sale, in the order the pricing page shows it.
func Products() []Product {
	out := make([]Product, 0, len(products))
	for _, p := range products {
		out = append(out, p)
	}
	order := map[ProductID]int{GoLiveMonth: 0, GoLiveYear: 1, ProMonth: 2, DoneForYou: 3}
	sort.Slice(out, func(i, j int) bool { return order[out[i].ID] < order[out[j].ID] })
	return out
}

// GSTPercent is the GST added to every price.
const GSTPercent = 18

// GSTOf is the GST on a price in paise, rounded to the nearest paisa.
func GSTOf(paise int64) int64 {
	return (paise*GSTPercent + 50) / 100
}

// WithGST is a price in paise with its GST.
func WithGST(paise int64) int64 { return paise + GSTOf(paise) }

// MilliPerCredit is how many milli-credits a credit is.
const MilliPerCredit = 1000

// Rates turn what RAK spends into credits.
type Rates struct {
	// PaisePerDollar is the rupee's rate, in paise to the dollar: model
	// calls are priced in dollars.
	PaisePerDollar int64
	// PaisePerCredit is a credit's real cost to RAK: ₹10 on every plan.
	PaisePerCredit int64
	// SMSPaise is what one SMS of a sign-in code costs RAK.
	SMSPaise int64
}

// DefaultRates is ₹88 to the dollar, ₹10 a credit and 25 paise an SMS.
var DefaultRates = Rates{PaisePerDollar: 88_00, PaisePerCredit: 10_00, SMSPaise: 25}

// MilliOfMicros is the milli-credits that usdMicros (millionths of a dollar)
// cost, rounded up: a charge never rounds to nothing.
func (r Rates) MilliOfMicros(usdMicros int64) int64 {
	if usdMicros <= 0 {
		return 0
	}
	num := usdMicros * r.PaisePerDollar * MilliPerCredit
	den := int64(1_000_000) * r.PaisePerCredit
	return (num + den - 1) / den
}

// MilliOfPaise is the milli-credits that paise cost, rounded up.
func (r Rates) MilliOfPaise(paise int64) int64 {
	if paise <= 0 {
		return 0
	}
	return (paise*MilliPerCredit + r.PaisePerCredit - 1) / r.PaisePerCredit
}

// PaiseOfMilli is the real cost of milli-credits, in paise.
func (r Rates) PaiseOfMilli(milli int64) int64 {
	return milli * r.PaisePerCredit / MilliPerCredit
}

// Credits is milli-credits as the customer reads them: one decimal, rounded
// down, so "0.0" is never shown for a balance above zero that cannot buy
// anything, and a balance below zero reads below zero.
func Credits(milli int64) string {
	whole := math.Floor(float64(milli)/100) / 10
	if whole == 0 && milli < 0 {
		return "-0.1"
	}
	return strconv.FormatFloat(whole, 'f', 1, 64)
}

// CreditsFloat is milli-credits as a number of credits, for JSON.
func CreditsFloat(milli int64) float64 {
	return float64(milli) / MilliPerCredit
}

// Gates say how many milli-credits a step of work needs before it starts.
// The work is charged what it really cost once it ends, which may take the
// balance below zero by at most one run's budget.
const (
	// MinToChat is what a message to the planner needs.
	MinToChat int64 = 1
	// MinToBuildLite is what a build run by the light builders needs: about
	// half of what one usually costs.
	MinToBuildLite int64 = 2 * MilliPerCredit
	// MinToBuildFull is what a build run by the full builders needs.
	MinToBuildFull int64 = 10 * MilliPerCredit
)

// MinToBuild is what a build needs on the plan. A Haiku build needs a light one's: its runs
// cost less than a light run's budget.
func (p Plan) MinToBuild() int64 {
	if p.Agents == AgentsFull {
		return MinToBuildFull
	}
	return MinToBuildLite
}

// StepCredits is about what one step's build costs on agents, in whole
// credits, low to high: one run of the builder, and now and then its fix.
// A light run usually costs about twice MinToBuildLite, and a full one about
// two and a half times MinToBuildFull; a Haiku run, a few cents, under a
// credit. It is an estimate the customer reads as "about": what is charged
// is what each run really cost.
func StepCredits(a Agents) (low, high int64) {
	if a == AgentsFull {
		return 10, 30
	}
	if a == AgentsHaiku {
		return 1, 3
	}
	return 2, 6
}

// Rupees is paise as the pricing page writes them: "₹499", "₹1,760".
func Rupees(paise int64) string {
	r := paise / 100
	s := strconv.FormatInt(r, 10)
	// Indian grouping: the last three digits, then twos.
	if len(s) > 3 {
		head, tail := s[:len(s)-3], s[len(s)-3:]
		var parts []string
		for len(head) > 2 {
			parts = append([]string{head[len(head)-2:]}, parts...)
			head = head[:len(head)-2]
		}
		if head != "" {
			parts = append([]string{head}, parts...)
		}
		s = strings.Join(parts, ",") + "," + tail
	}
	if p := paise % 100; p != 0 {
		return fmt.Sprintf("₹%s.%02d", s, p)
	}
	return "₹" + s
}
