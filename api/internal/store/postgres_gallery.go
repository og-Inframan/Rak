package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/og-inframan/rak/api/internal/plans"
)

// The gallery's reads and its staff's hide and feature (gallery.go).

var _ Gallery = (*Postgres)(nil)

// galleryCols reads a project with what the gallery shows of it: when it
// first went live (its first build that succeeded, else when it was made),
// its newest accepted spec's summary and design, and its owner's plan. A
// design's page is not read: only whether it has one.
const galleryCols = `p.id::text, p.slug, p.name, p.status, p.live_url, p.gallery_hidden_at, p.gallery_featured_at,
	COALESCE((SELECT min(b.finished_at) FROM builds b WHERE b.project_id = p.id AND b.status = 'succeeded'), p.created_at),
	COALESCE(s.id::text, ''), COALESCE(s.summary, ''),
	COALESCE((s.design->>'message_id')::bigint, 0), COALESCE(length(s.design->>'html'), 0) > 0,
	u.id::text, u.email, u.name, u.plan, u.plan_until`

const galleryFrom = ` FROM projects p
	JOIN users u ON u.id = p.user_id
	LEFT JOIN LATERAL (SELECT id, summary, design FROM specs
		WHERE project_id = p.id AND status = 'accepted' ORDER BY version DESC LIMIT 1) s ON true`

func scanGalleryProject(row pgx.Row) (GalleryProject, error) {
	var g GalleryProject
	var status, plan string
	err := row.Scan(&g.ProjectID, &g.Slug, &g.Name, &status, &g.LiveURL, &g.HiddenAt, &g.FeaturedAt, &g.LiveAt,
		&g.SpecID, &g.Summary, &g.DesignMessageID, &g.HasDesign,
		&g.OwnerID, &g.OwnerEmail, &g.OwnerName, &plan, &g.OwnerPlanUntil)
	g.Status, g.OwnerPlan = ProjectStatus(status), plans.ID(plan)
	return g, mapErr(err)
}

// GalleryProjects is every project serving its app, featured first, then
// newest live first (the slug apart a tie), in one statement.
func (p *Postgres) GalleryProjects(ctx context.Context) ([]GalleryProject, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+galleryCols+galleryFrom+`
		WHERE p.live_url <> '' AND p.status IN ('live', 'changing')
		ORDER BY p.gallery_featured_at IS NULL, 8 DESC, p.slug`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GalleryProject{}
	for rows.Next() {
		g, err := scanGalleryProject(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (p *Postgres) GalleryProject(ctx context.Context, projectID string) (GalleryProject, error) {
	if !isID(projectID) {
		return GalleryProject{}, ErrNotFound
	}
	return scanGalleryProject(p.pool.QueryRow(ctx, "SELECT "+galleryCols+galleryFrom+" WHERE p.id = $1", projectID))
}

// SetGalleryHidden writes the hide and reads the project back as the gallery
// reads it. A project hidden again keeps when it was first hidden.
func (p *Postgres) SetGalleryHidden(ctx context.Context, projectID string, hidden bool, now time.Time) (GalleryProject, error) {
	if !isID(projectID) {
		return GalleryProject{}, ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, `UPDATE projects SET gallery_hidden_at =
		CASE WHEN $2 THEN COALESCE(gallery_hidden_at, $3) ELSE NULL END WHERE id = $1`,
		projectID, hidden, dbTime(now))
	if err != nil {
		return GalleryProject{}, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return GalleryProject{}, ErrNotFound
	}
	return p.GalleryProject(ctx, projectID)
}

// SetGalleryFeatured writes the feature and reads the project back as the
// gallery reads it. A project featured again keeps when it was first
// featured.
func (p *Postgres) SetGalleryFeatured(ctx context.Context, projectID string, featured bool, now time.Time) (GalleryProject, error) {
	if !isID(projectID) {
		return GalleryProject{}, ErrNotFound
	}
	tag, err := p.pool.Exec(ctx, `UPDATE projects SET gallery_featured_at =
		CASE WHEN $2 THEN COALESCE(gallery_featured_at, $3) ELSE NULL END WHERE id = $1`,
		projectID, featured, dbTime(now))
	if err != nil {
		return GalleryProject{}, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return GalleryProject{}, ErrNotFound
	}
	return p.GalleryProject(ctx, projectID)
}
