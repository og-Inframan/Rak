package inframan

import (
	"context"
	"errors"
	"time"
)

// Revision is one of an application's releases as its traffic sees it:
// Inframan's revision id (what update_revision_setting takes), its number,
// the commit it released, its status in Inframan's own words (active,
// retired, failed, pending, superseded, unchanged, …) and the share of
// visitors it serves now.
type Revision struct {
	ID            string    `json:"id"`
	Number        int       `json:"revision_number"`
	Commit        string    `json:"commit,omitempty"`
	Status        string    `json:"status"`
	TrafficWeight int       `json:"traffic_weight"`
	CreatedAt     time.Time `json:"created_at"`
}

// Routable says the revision can be given the traffic: it deployed (active,
// or retired and brought back). One that failed, was superseded, was the
// same as what served or is still being released cannot.
func (r Revision) Routable() bool {
	return r.Status == "active" || r.Status == "retired"
}

// Traffic is a Platform that chooses which of an application's releases its
// visitors reach (Inframan's update_revision_setting): a release from before
// served again at once, and the newest again after. NewSDK's is one.
type Traffic interface {
	// Revisions is the application's releases, newest first, the newest
	// hundred at most.
	Revisions(ctx context.Context, appID string) ([]Revision, error)
	// ServeRevision gives revision revisionID all of the application's
	// visitors, and keeps them there as newer releases come (mode fixed),
	// until ServeLatest.
	ServeRevision(ctx context.Context, appID, revisionID string) error
	// ServeLatest gives the newest release that deployed all the visitors,
	// and every release after it as it comes (mode latest).
	ServeLatest(ctx context.Context, appID string) error
}

var _ Traffic = (*sdkPlatform)(nil)

func (p *sdkPlatform) Revisions(ctx context.Context, appID string) ([]Revision, error) {
	revs, err := p.revisions(ctx, appID, 100)
	if err != nil {
		return nil, err
	}
	out := make([]Revision, 0, len(revs))
	for _, r := range revs {
		out = append(out, Revision{ID: r.ID, Number: r.RevisionNumber, Commit: commitOf(r.TriggerReason), Status: r.Status,
			TrafficWeight: r.TrafficWeight, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

func (p *sdkPlatform) ServeRevision(ctx context.Context, appID, revisionID string) error {
	if revisionID == "" {
		return errors.New("inframan: a revision to serve is named")
	}
	return p.c.Call(ctx, "update_revision_setting", map[string]any{"application_id": appID, "mode": "fixed", "revision_id": revisionID}, nil)
}

func (p *sdkPlatform) ServeLatest(ctx context.Context, appID string) error {
	return p.c.Call(ctx, "update_revision_setting", map[string]any{"application_id": appID, "mode": "latest"}, nil)
}
