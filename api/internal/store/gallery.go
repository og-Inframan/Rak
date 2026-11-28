package store

import (
	"context"
	"time"

	"github.com/og-inframan/rak/api/internal/plans"
)

// Built with RAK (docs/plans/live-build/R5.md): RAK's gallery of the apps it
// has built. Every live app of an owner on a plan with plans.Plan.Gallery
// (Free) is shown, newest first, unless RAK's staff hid it; and any live app
// RAK's staff featured, whatever its owner's plan, before the rest. A hide
// wins over a feature.

// GalleryProject is a live project as the gallery and its admins read it:
// what is shown of it, where its design is, whether staff hid or featured
// it, and whose it is. The owner's fields are for deciding whether it is shown (Account)
// and for RAK's admins; the public gallery never says them, so the web API
// builds its answers from the fields it names, never this struct whole.
type GalleryProject struct {
	ProjectID string
	Slug      string
	Name      string
	Status    ProjectStatus
	LiveURL   string
	// LiveAt is when the project first went live: its first build that
	// succeeded, or when it was made where it has none.
	LiveAt time.Time
	// SpecID is the project's newest accepted spec, "" for none; Summary its
	// summary.
	SpecID  string
	Summary string
	// DesignMessageID is the design card the spec was built with (0 where it
	// names none), and HasDesign whether the spec's design has a page.
	DesignMessageID int64
	HasDesign       bool
	// HiddenAt is when RAK's staff hid it from the gallery; nil is shown.
	HiddenAt *time.Time
	// FeaturedAt is when RAK's staff featured it: shown whatever its owner's
	// plan, before the apps not featured, unless hidden. Nil is not featured.
	FeaturedAt *time.Time

	OwnerID    string
	OwnerEmail string
	OwnerName  string
	// OwnerPlan and OwnerPlanUntil are the owner's plan as it is stored;
	// Account reads them as Billing.Account does.
	OwnerPlan      plans.ID
	OwnerPlanUntil *time.Time
}

// Account is the owner's plan at now, as Billing.Account reads it: a paid
// plan that has ended is Free.
func (g GalleryProject) Account(now time.Time) Account {
	return accountAt(g.OwnerID, string(g.OwnerPlan), g.OwnerPlanUntil, now)
}

// Live says the project serves its app: live, or live while a change is
// built, at an address.
func (g GalleryProject) Live() bool {
	return g.LiveURL != "" && (g.Status == ProjectLive || g.Status == ProjectChanging)
}

// Shown says the project is in the gallery at now: live, not hidden, and
// featured or its owner on a plan whose apps are shown.
func (g GalleryProject) Shown(now time.Time) bool {
	return g.Live() && g.HiddenAt == nil && (g.Featured() || plans.Of(g.Account(now).Plan).Gallery)
}

// Featured says RAK's staff featured the project; a hidden one is not shown
// however it is featured.
func (g GalleryProject) Featured() bool {
	return g.FeaturedAt != nil
}

// Gallery is the part of a store that keeps the gallery; the Postgres store
// has it. It is apart from Store, which the web API asks for it
// (docs/plans/live-build/R5.md).
type Gallery interface {
	// GalleryProjects is every live project (Live), hidden or not and on
	// any plan, featured first and then newest live first: the one read the
	// gallery makes a minute.
	GalleryProjects(ctx context.Context) ([]GalleryProject, error)
	// GalleryProject is one project, live or not; ErrNotFound for none.
	GalleryProject(ctx context.Context, projectID string) (GalleryProject, error)
	// SetGalleryHidden hides the project from the gallery (keeping when it
	// was first hidden), or shows it again; ErrNotFound for no project.
	SetGalleryHidden(ctx context.Context, projectID string, hidden bool, now time.Time) (GalleryProject, error)
	// SetGalleryFeatured features the project in the gallery (keeping when
	// it was first featured), or stops featuring it; ErrNotFound for no
	// project.
	SetGalleryFeatured(ctx context.Context, projectID string, featured bool, now time.Time) (GalleryProject, error)
}
