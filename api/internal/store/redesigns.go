package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// A redesign is a live app's new look (docs/plans/design-flow.md, Redesign):
// the planner starts one when the customer asks for it, the customer chooses
// a palette and one of the designs made in it, as they did for the first
// build, and the change the planner proposes then builds it, its design
// committed with it as the first build commits its own.

// RedesignStatus is where a redesign is.
type RedesignStatus string

const (
	// RedesignOpen is one started: its palette and designs being chosen.
	RedesignOpen RedesignStatus = "open"
	// RedesignPicked is one whose design the customer chose, waiting for the
	// change that builds it (or whose change a newer proposal replaced).
	RedesignPicked RedesignStatus = "picked"
	// RedesignProposed is one whose change is proposed, not yet accepted.
	RedesignProposed RedesignStatus = "proposed"
	// RedesignBuilding is one whose change the customer accepted.
	RedesignBuilding RedesignStatus = "building"
	// RedesignDone is one whose change is built and live.
	RedesignDone RedesignStatus = "done"
	// RedesignFailed is one whose change failed past its fix.
	RedesignFailed RedesignStatus = "failed"
	// RedesignDropped is one a newer redesign took the place of before it
	// was built.
	RedesignDropped RedesignStatus = "dropped"
)

// Redesign is one of a project's redesigns.
type Redesign struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"project_id"`
	Status    RedesignStatus `json:"status"`
	// Palette is the palette the customer chose; nil until they choose one.
	Palette *Palette `json:"palette,omitempty"`
	// Design is the design the customer chose, its HTML left out but in
	// RedesignOfChange; nil until they choose one.
	Design *ChosenDesign `json:"design,omitempty"`
	// ChangeID is the change that builds it; "" until the planner proposed
	// one.
	ChangeID  string    `json:"change_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Building says the redesign's change is accepted or past it: the redesign
// is no longer the one the customer is choosing in.
func (r Redesign) Building() bool {
	switch r.Status {
	case RedesignBuilding, RedesignDone, RedesignFailed, RedesignDropped:
		return true
	}
	return false
}

// MaxRedesigns is how many of a project's redesigns Redesigns reads.
const MaxRedesigns = 50

// LookOf is the look a built app has now: the palette and design of its
// newest redesign that is done (redesigns newest first, as RedesignsOf
// reads them), or else those its spec was built with. Either is nil where
// there is none (an app built before designs, or with no design chosen).
func LookOf(spec *Spec, redesigns []Redesign) (*Palette, *ChosenDesign) {
	for _, r := range redesigns {
		if r.Status != RedesignDone || r.Design == nil {
			continue
		}
		pal := r.Design.Palette
		return &pal, r.Design
	}
	if spec == nil {
		return nil, nil
	}
	if spec.Design != nil {
		pal := spec.Design.Palette
		return &pal, spec.Design
	}
	return spec.Palette, nil
}

// Redesigns is the store's redesigns. Postgres has them; a store without
// them has no redesign, and its callers say so.
type Redesigns interface {
	// StartRedesign starts a new redesign of the project, dropping the one
	// open before it (open, picked or proposed: never one being built).
	StartRedesign(ctx context.Context, projectID string) (Redesign, error)
	// OpenRedesign is the project's redesign being chosen in (open, picked
	// or proposed); ErrNotFound for none.
	OpenRedesign(ctx context.Context, projectID string) (Redesign, error)
	// ChooseRedesignPalette sets the open redesign's palette, in place of
	// one chosen before, and lets go of the design chosen in it; ErrConflict
	// where id is not the project's open redesign.
	ChooseRedesignPalette(ctx context.Context, id string, pal Palette) (Redesign, error)
	// PickRedesignDesign sets the open redesign's design to the project's
	// design card messageID (ErrNotFound for none, or one a retry replaced),
	// in place of one chosen before; ErrConflict where id is not the
	// project's open redesign.
	PickRedesignDesign(ctx context.Context, id string, messageID int64) (Redesign, error)
	// LinkRedesignChange names changeID, a proposed change of the same
	// project, as the change that builds the redesign; ErrConflict where the
	// redesign has no design yet or is no longer open, ErrNotFound for a
	// change of another project.
	LinkRedesignChange(ctx context.Context, id, changeID string) (Redesign, error)
	// RedesignsOf is the project's redesigns, newest first, at most
	// MaxRedesigns, their designs' HTML left out.
	RedesignsOf(ctx context.Context, projectID string) ([]Redesign, error)
	// RedesignOfChange is the redesign changeID builds, its design's HTML
	// included: what the orchestrator commits; ErrNotFound for none.
	RedesignOfChange(ctx context.Context, changeID string) (Redesign, error)
}

// redesignCols reads a redesign joined to its design card (d) and change
// (c); %s is the design card's data as it is read.
const redesignColsF = `r.id::text, r.project_id::text,
	CASE
		WHEN r.dropped_at IS NOT NULL THEN 'dropped'
		WHEN c.status = 'proposed' THEN 'proposed'
		WHEN c.status = 'accepted' THEN 'building'
		WHEN c.status = 'done' THEN 'done'
		WHEN c.status = 'failed' THEN 'failed'
		WHEN d.id IS NOT NULL THEN 'picked'
		ELSE 'open' END,
	r.palette, COALESCE(d.id, 0), %s, COALESCE(r.change_id::text, ''), r.created_at, r.updated_at`

const redesignFrom = ` FROM redesigns r
	LEFT JOIN messages d ON d.id = r.design_message_id AND d.project_id = r.project_id AND d.kind = 'design' AND d.replaced_at IS NULL
	LEFT JOIN changes c ON c.id = r.change_id`

var (
	redesignCols = fmt.Sprintf(redesignColsF,
		"(d.data - 'html') || jsonb_build_object('has_html', COALESCE(d.data->>'html', '') <> '')")
	redesignColsWithHTML = fmt.Sprintf(redesignColsF,
		"d.data || jsonb_build_object('has_html', COALESCE(d.data->>'html', '') <> '')")
)

// openRedesignWhere is the condition of a redesign still being chosen in.
const openRedesignWhere = `r.dropped_at IS NULL AND (c.id IS NULL OR c.status IN ('proposed', 'superseded'))`

func scanRedesign(row pgx.Row) (Redesign, error) {
	var r Redesign
	var status string
	var palette, design []byte
	var messageID int64
	if err := row.Scan(&r.ID, &r.ProjectID, &status, &palette, &messageID, &design, &r.ChangeID, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return Redesign{}, mapErr(err)
	}
	r.Status = RedesignStatus(status)
	if len(palette) > 0 {
		r.Palette = &Palette{}
		if err := json.Unmarshal(palette, r.Palette); err != nil {
			return Redesign{}, fmt.Errorf("store: a redesign's palette could not be read: %w", err)
		}
	}
	if messageID != 0 && len(design) > 0 {
		d := ChosenDesign{MessageID: messageID}
		if err := json.Unmarshal(design, &d.DesignCard); err != nil {
			return Redesign{}, fmt.Errorf("store: a redesign's design could not be read: %w", err)
		}
		r.Design = &d
	}
	return r, nil
}

func (p *Postgres) StartRedesign(ctx context.Context, projectID string) (Redesign, error) {
	if !isID(projectID) {
		return Redesign{}, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Redesign{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Redesign{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE redesigns SET dropped_at = clock_timestamp(), updated_at = clock_timestamp()
		WHERE project_id = $1 AND dropped_at IS NULL
		AND (change_id IS NULL OR change_id IN (SELECT id FROM changes WHERE status IN ('proposed', 'superseded')))`,
		projectID); err != nil {
		return Redesign{}, err
	}
	id := newID()
	if _, err := tx.Exec(ctx, "INSERT INTO redesigns (id, project_id) VALUES ($1, $2)", id, projectID); err != nil {
		return Redesign{}, err
	}
	r, err := scanRedesign(tx.QueryRow(ctx, "SELECT "+redesignCols+redesignFrom+" WHERE r.id = $1", id))
	if err != nil {
		return Redesign{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Redesign{}, mapErr(err)
	}
	return r, nil
}

func (p *Postgres) OpenRedesign(ctx context.Context, projectID string) (Redesign, error) {
	if !isID(projectID) {
		return Redesign{}, ErrNotFound
	}
	return scanRedesign(p.pool.QueryRow(ctx, "SELECT "+redesignCols+redesignFrom+
		" WHERE r.project_id = $1 AND "+openRedesignWhere+" ORDER BY r.created_at DESC LIMIT 1", projectID))
}

// openRedesignTx locks the project of redesign id and returns the
// redesign; ErrConflict where it is not the project's open one.
func openRedesignTx(ctx context.Context, tx pgx.Tx, id string) (Redesign, error) {
	if !isID(id) {
		return Redesign{}, ErrNotFound
	}
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id::text FROM redesigns WHERE id = $1", id).Scan(&projectID); err != nil {
		return Redesign{}, mapErr(err)
	}
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Redesign{}, err
	}
	open, err := scanRedesign(tx.QueryRow(ctx, "SELECT "+redesignCols+redesignFrom+
		" WHERE r.project_id = $1 AND "+openRedesignWhere+" ORDER BY r.created_at DESC LIMIT 1", projectID))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Redesign{}, fmt.Errorf("%w: the project has no open redesign", ErrConflict)
		}
		return Redesign{}, err
	}
	if open.ID != id {
		return Redesign{}, fmt.Errorf("%w: redesign %s is not the project's open one", ErrConflict, id)
	}
	return open, nil
}

// updateRedesign runs set on redesign id in a transaction that holds it to
// the project's open redesign, and returns it as it is then.
func (p *Postgres) updateRedesign(ctx context.Context, id string, set func(tx pgx.Tx, r Redesign) error) (Redesign, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Redesign{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	r, err := openRedesignTx(ctx, tx, id)
	if err != nil {
		return Redesign{}, err
	}
	if err := set(tx, r); err != nil {
		return Redesign{}, err
	}
	r, err = scanRedesign(tx.QueryRow(ctx, "SELECT "+redesignCols+redesignFrom+" WHERE r.id = $1", id))
	if err != nil {
		return Redesign{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Redesign{}, mapErr(err)
	}
	return r, nil
}

func (p *Postgres) ChooseRedesignPalette(ctx context.Context, id string, pal Palette) (Redesign, error) {
	raw, err := json.Marshal(pal)
	if err != nil {
		return Redesign{}, err
	}
	return p.updateRedesign(ctx, id, func(tx pgx.Tx, r Redesign) error {
		_, err := tx.Exec(ctx, `UPDATE redesigns SET palette = $2::jsonb, design_message_id = NULL, updated_at = clock_timestamp()
			WHERE id = $1`, id, string(raw))
		return err
	})
}

func (p *Postgres) PickRedesignDesign(ctx context.Context, id string, messageID int64) (Redesign, error) {
	if messageID <= 0 {
		return Redesign{}, ErrNotFound
	}
	return p.updateRedesign(ctx, id, func(tx pgx.Tx, r Redesign) error {
		var one int
		err := tx.QueryRow(ctx, `SELECT 1 FROM messages WHERE project_id = $1 AND id = $2 AND kind = 'design' AND `+inTranscript,
			r.ProjectID, messageID).Scan(&one)
		if err != nil {
			return mapErr(err)
		}
		_, err = tx.Exec(ctx, "UPDATE redesigns SET design_message_id = $2, updated_at = clock_timestamp() WHERE id = $1", id, messageID)
		return err
	})
}

func (p *Postgres) LinkRedesignChange(ctx context.Context, id, changeID string) (Redesign, error) {
	if !isID(changeID) {
		return Redesign{}, ErrNotFound
	}
	return p.updateRedesign(ctx, id, func(tx pgx.Tx, r Redesign) error {
		if r.Design == nil {
			return fmt.Errorf("%w: the redesign has no design chosen yet", ErrConflict)
		}
		var of, status string
		if err := tx.QueryRow(ctx, "SELECT project_id::text, status FROM changes WHERE id = $1", changeID).Scan(&of, &status); err != nil {
			return mapErr(err)
		}
		if of != r.ProjectID {
			return ErrNotFound
		}
		if status != string(ChangeProposed) {
			return fmt.Errorf("%w: the change is %s, not proposed", ErrConflict, status)
		}
		_, err := tx.Exec(ctx, "UPDATE redesigns SET change_id = $2, updated_at = clock_timestamp() WHERE id = $1", id, changeID)
		return mapErr(err)
	})
}

func (p *Postgres) RedesignsOf(ctx context.Context, projectID string) ([]Redesign, error) {
	if !isID(projectID) {
		return []Redesign{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+redesignCols+redesignFrom+
		" WHERE r.project_id = $1 ORDER BY r.created_at DESC LIMIT $2", projectID, MaxRedesigns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Redesign{}
	for rows.Next() {
		r, err := scanRedesign(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (p *Postgres) RedesignOfChange(ctx context.Context, changeID string) (Redesign, error) {
	if !isID(changeID) {
		return Redesign{}, ErrNotFound
	}
	return scanRedesign(p.pool.QueryRow(ctx, "SELECT "+redesignColsWithHTML+redesignFrom+" WHERE r.change_id = $1", changeID))
}

var _ Redesigns = (*Postgres)(nil)
