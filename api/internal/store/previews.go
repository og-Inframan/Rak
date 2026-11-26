package store

import (
	"context"
	"time"
)

// Pro previews (docs/plans/design-flow.md, Pro previews): when the customer
// of a Free project whose first version is live asks for it, RAK asks the
// Pro planner, in a conversation of RAK's own, for two designs of the app's home screen in the
// palette and spec it was built with, and shows them to the customer locked
// in "What Go Pro builds next": never chosen, never built with. They are not
// the customer's conversation's, so they are kept here, apart from the
// transcript: the customer's planner never counts them, never reads them,
// and its seed never names them. A project gets them once, and at most
// RAK_PRO_PREVIEW_PROJECTS projects get them, every customer's together.

// PreviewPro is a preview design's DesignCard.Preview: a design by the Pro
// planner, shown locked.
const PreviewPro = "pro"

// PreviewDesigns is how many designs a project's preview asks for.
const PreviewDesigns = 2

// MaxPreviewDesignHTML is the most HTML a preview's design may be, in
// characters: half what a customer's design may be (the MCP server's
// MaxDesignHTML, 30,000), as a preview is shown, never built from. The MCP
// server holds a preview's designs to it, and RAK's request says it.
const MaxPreviewDesignHTML = 15000

// PreviewStale is how long a preview making goes with nothing written to it
// before its conversation is taken for lost (the process that ran it
// stopped): longer than a conversation may take. It is then shown with what
// it has, and asked again while it has an attempt left.
const PreviewStale = 20 * time.Minute

// PreviewStatus is where a preview is.
type PreviewStatus string

const (
	// PreviewMaking is a preview whose conversation runs, or is starting.
	PreviewMaking PreviewStatus = "making"
	// PreviewReady has designs to show: all it asked for, or as many as its
	// conversations made before they ended.
	PreviewReady PreviewStatus = "ready"
	// PreviewFailed ended with none.
	PreviewFailed PreviewStatus = "failed"
)

// PreviewAttempts is how many conversations a preview is given at most: one
// that ends short (its process stopped mid-way, the planner could not be
// reached) is asked once more for the designs it lacks.
const PreviewAttempts = 2

// ProPreview is the Pro planner's designs of a project's home screen, in the
// palette its first version was built with.
type ProPreview struct {
	ID        int64  `json:"id"`
	ProjectID string `json:"project_id"`
	// SpecID is the spec the designs are made for: the one the project was
	// built from.
	SpecID  string  `json:"spec_id"`
	Palette Palette `json:"palette"`
	// ConversationID is the Pro planner's conversation that makes them now,
	// "" until one is started.
	ConversationID string        `json:"-"`
	Status         PreviewStatus `json:"status"`
	// Wanted is how many designs it asks for.
	Wanted int `json:"wanted"`
	// Designs are its designs in the order they were kept, each with Preview
	// PreviewPro; their HTML is left out of every read but
	// ProPreviewDesignHTML (HasHTML says there is one).
	Designs  []DesignCard `json:"designs"`
	Attempts int          `json:"attempts"`
	// CostMicros is what its conversations cost RAK, in dollar micros, as
	// the planner's done said: RAK's own spend, never the customer's.
	CostMicros int64      `json:"-"`
	Error      string     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// Short says the preview has fewer designs than it asks for.
func (p ProPreview) Short() bool { return len(p.Designs) < p.Wanted }

// Shown is the status a preview is shown with: one still making after stale
// (the process that ran its conversation stopped) as ready where it has
// designs, as failed where it has none, until it is asked again.
func (p ProPreview) Shown(now time.Time, stale time.Duration) PreviewStatus {
	if p.Status != PreviewMaking || stale <= 0 || now.Sub(p.UpdatedAt) < stale {
		return p.Status
	}
	if len(p.Designs) > 0 {
		return PreviewReady
	}
	return PreviewFailed
}

// PreviewClaim is what ClaimProPreview found or did.
type PreviewClaim string

const (
	// PreviewMade is a preview made now: its conversation is the caller's to
	// start.
	PreviewMade PreviewClaim = "made"
	// PreviewKept is the project's preview from before, kept as it is: a
	// project gets one.
	PreviewKept PreviewClaim = "kept"
	// PreviewCapped is a project with none while every place is taken (or
	// there are none: a cap of 0): none is made.
	PreviewCapped PreviewClaim = "capped"
)

// ProPreviews is the previews' part of the store.
type ProPreviews interface {
	// ClaimProPreview is a project's preview, in one transaction that holds
	// every claim's lock: the project's preview where it has one (kept),
	// else, while fewer than limit projects have one, a new one of p's
	// project, spec, palette and Wanted, making (made), else none (capped).
	// Two projects claiming the last place at once: one has it.
	ClaimProPreview(ctx context.Context, p ProPreview, limit int) (ProPreview, PreviewClaim, error)
	// SetProPreviewConversation records the conversation that makes a
	// preview, before it is sent anything: the MCP server knows its calls by
	// it.
	SetProPreviewConversation(ctx context.Context, previewID int64, conversationID string) error
	// ProPreviewOfConversation is the preview a conversation makes, and its
	// project: how the MCP server knows a call is a preview's. ErrNotFound
	// for any other conversation, one a preview made before it was asked
	// again among them.
	ProPreviewOfConversation(ctx context.Context, conversationID string) (ProPreview, Project, error)
	// AddProPreviewDesign keeps a design of the preview, its Preview set to
	// PreviewPro, while it has fewer than it wants; the one that makes it
	// whole makes it ready. It answers how many it has; ErrConflict where it
	// has all it wants already.
	AddProPreviewDesign(ctx context.Context, previewID int64, d DesignCard) (int, error)
	// EndProPreview adds what a conversation of the preview cost, and, where
	// conversationID is still the preview's and it is making, ends it: ready
	// with the designs it has, failed (why, a sentence for the log) with
	// none. A conversationID of "" ends one whose conversation never began.
	EndProPreview(ctx context.Context, previewID int64, conversationID string, costMicros int64, why string) (ProPreview, error)
	// RetryProPreview takes a preview that ended short, or is still making
	// with nothing written to it for stale, and was given fewer than
	// PreviewAttempts conversations, to be asked again: making, its
	// conversation cleared, one attempt more. ok is false where another
	// took it first, or it is not one to ask again.
	RetryProPreview(ctx context.Context, previewID int64, stale time.Duration) (ProPreview, bool, error)
	// ProPreviewsToRetry is up to limit previews RetryProPreview would take
	// now, oldest first.
	ProPreviewsToRetry(ctx context.Context, stale time.Duration, limit int) ([]ProPreview, error)
	// ProPreviewOf is the project's preview, its designs' HTML left out;
	// ErrNotFound where it has none.
	ProPreviewOf(ctx context.Context, projectID string) (ProPreview, error)
	// ProPreviewDesignHTML is a design of the project's preview, by its
	// place (from 0); ErrNotFound for none.
	ProPreviewDesignHTML(ctx context.Context, projectID string, index int) (string, error)
	// ProPreviewCount is how many projects have a preview, every customer's
	// together: the count ClaimProPreview holds to its limit, read with no
	// lock, so a customer is offered a preview only while there is room
	// (the claim is what decides).
	ProPreviewCount(ctx context.Context) (int, error)
}
