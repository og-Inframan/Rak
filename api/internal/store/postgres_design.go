package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// The design flow's reads and writes (docs/plans/design-flow.md): a message
// by its ID, a design's HTML, the palette a customer chose, Build with this
// design, the background build a palette choice starts, and the change that
// waits for a build.

// MessageByID is one of the project's messages, a design's HTML left out;
// ErrNotFound for another project's, or none, or one a retry replaced.
func (p *Postgres) MessageByID(ctx context.Context, projectID string, id int64) (Message, error) {
	if !isID(projectID) || id <= 0 {
		return Message{}, ErrNotFound
	}
	return scanMessage(p.pool.QueryRow(ctx, "SELECT "+messageCols+" FROM messages WHERE project_id = $1 AND id = $2 AND "+inTranscript,
		projectID, id))
}

// DesignHTML is a design card's HTML; ErrNotFound for another project's
// message, or one that is no design.
func (p *Postgres) DesignHTML(ctx context.Context, projectID string, messageID int64) (string, error) {
	if !isID(projectID) || messageID <= 0 {
		return "", ErrNotFound
	}
	var html string
	err := p.pool.QueryRow(ctx, `SELECT COALESCE(data->>'html', '') FROM messages
		WHERE project_id = $1 AND id = $2 AND kind = 'design'`, projectID, messageID).Scan(&html)
	return html, mapErr(err)
}

// ChooseSpecPalette sets the palette of the project's newest proposed spec,
// in place of one chosen before; ErrConflict where specID is not that spec.
func (p *Postgres) ChooseSpecPalette(ctx context.Context, specID string, pal Palette) (Spec, error) {
	raw, err := json.Marshal(pal)
	if err != nil {
		return Spec{}, err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Spec{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := newestProposedSpec(ctx, tx, specID); err != nil {
		return Spec{}, err
	}
	s, err := scanSpec(tx.QueryRow(ctx, "UPDATE specs SET palette = $2::jsonb WHERE id = $1 RETURNING "+specCols,
		specID, string(raw)))
	if err != nil {
		return Spec{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Spec{}, mapErr(err)
	}
	return s, nil
}

// QueueDesignBuild is Build with this design, in one transaction: the spec
// accepted with the design (ErrConflict unless it is its project's newest
// proposed), the project building, and the project's background build (an
// initial build with no spec, queued or running) given the spec and let go of
// any wait, or, with none, a new initial build of step 1 queued. Another
// build active is ErrConflict (builds_one_active), and nothing is written.
//
// A design that names its card's message (MessageID) must be the project's
// design card (ErrNotFound otherwise), and what d leaves out (its HTML, which
// MessageByID leaves out too) is taken from the card. The spec returned has
// its design's HTML left out, as LatestSpec reads it.
func (p *Postgres) QueueDesignBuild(ctx context.Context, specID string, d ChosenDesign) (Spec, Build, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Spec{}, Build{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	s, err := newestProposedSpec(ctx, tx, specID)
	if err != nil {
		return Spec{}, Build{}, err
	}
	if d.MessageID != 0 {
		var data []byte
		// A design of an answer a retry replaced is no design to build with.
		err := tx.QueryRow(ctx, `SELECT data FROM messages WHERE project_id = $1 AND id = $2 AND kind = 'design'
			AND `+inTranscript,
			s.ProjectID, d.MessageID).Scan(&data)
		if err != nil {
			return Spec{}, Build{}, mapErr(err)
		}
		var card DesignCard
		if err := json.Unmarshal(data, &card); err != nil {
			return Spec{}, Build{}, fmt.Errorf("store: a design card could not be read: %w", err)
		}
		if d.Name == "" {
			d.Name = card.Name
		}
		if d.Idea == "" {
			d.Idea = card.Idea
		}
		if d.Palette == (Palette{}) {
			d.Palette = card.Palette
		}
		if d.HTML == "" {
			d.HTML = card.HTML
		}
	}
	d.HasHTML = d.HTML != ""
	design, err := json.Marshal(d)
	if err != nil {
		return Spec{}, Build{}, err
	}

	var b Build
	active, err := scanBuild(tx.QueryRow(ctx, "SELECT "+buildCols+` FROM builds
		WHERE project_id = $1 AND status IN ('queued', 'running') LIMIT 1 FOR UPDATE`, s.ProjectID))
	switch {
	case err == nil:
		if active.Kind != BuildInitial || active.SpecID != "" {
			return Spec{}, Build{}, fmt.Errorf("%w: builds_one_active: a %s build of the project is %s", ErrConflict, active.Kind, active.Status)
		}
		b, err = scanBuild(tx.QueryRow(ctx, `UPDATE builds SET spec_id = $2, not_before = NULL,
			updated_at = clock_timestamp() WHERE id = $1 RETURNING `+buildCols, active.ID, s.ID))
		if err != nil {
			return Spec{}, Build{}, err
		}
	case errors.Is(err, ErrNotFound):
		b, err = insertBuild(ctx, tx, Build{ProjectID: s.ProjectID, Kind: BuildInitial, SpecID: s.ID, Step: 1})
		if err != nil {
			return Spec{}, Build{}, err
		}
	default:
		return Spec{}, Build{}, err
	}

	s, err = scanSpec(tx.QueryRow(ctx, `UPDATE specs SET status = 'accepted', design = $2::jsonb WHERE id = $1
		RETURNING `+specCols, s.ID, string(design)))
	if err != nil {
		return Spec{}, Build{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET status = 'building', error = '', updated_at = clock_timestamp()
		WHERE id = $1`, s.ProjectID); err != nil {
		return Spec{}, Build{}, err
	}
	if err := mergeProjectApps(ctx, tx, s.ProjectID, s.Apps); err != nil {
		return Spec{}, Build{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Spec{}, Build{}, mapErr(err)
	}
	return s, b, nil
}

// PrewarmBuild queues the project's background build (initial, step 1, no
// spec) where it has no build active and no build has made its repository
// yet. It returns the active build, made now or before, and whether it made
// it; a project with a repository gets none (Build{}, false).
func (p *Postgres) PrewarmBuild(ctx context.Context, projectID string) (Build, bool, error) {
	if !isID(projectID) {
		return Build{}, false, ErrNotFound
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Build{}, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := lockProject(ctx, tx, projectID); err != nil {
		return Build{}, false, err
	}
	active, err := scanBuild(tx.QueryRow(ctx, "SELECT "+buildCols+` FROM builds
		WHERE project_id = $1 AND status IN ('queued', 'running') LIMIT 1`, projectID))
	switch {
	case err == nil:
		return active, false, nil
	case !errors.Is(err, ErrNotFound):
		return Build{}, false, err
	}
	var repo string
	if err := tx.QueryRow(ctx, "SELECT repo_full_name FROM projects WHERE id = $1", projectID).Scan(&repo); err != nil {
		return Build{}, false, mapErr(err)
	}
	if repo != "" {
		return Build{}, false, nil
	}
	b, err := insertBuild(ctx, tx, Build{ProjectID: projectID, Kind: BuildInitial, Step: 1})
	if err != nil {
		return Build{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Build{}, false, mapErr(err)
	}
	return b, true, nil
}

// NextAcceptedChange is the project's oldest change accepted and not done
// that no build has been made for, and no steps build holds as its task (one
// running, or one that failed at it as a change build fails); ErrNotFound
// when none waits.
func (p *Postgres) NextAcceptedChange(ctx context.Context, projectID string) (ChangeRequest, error) {
	if !isID(projectID) {
		return ChangeRequest{}, ErrNotFound
	}
	return nextAcceptedChange(ctx, p.pool, projectID)
}

// nextAcceptedChange is the project's oldest change accepted that has not
// been built (changeBuilt), while no other plan of it is: one plan at a time.
func nextAcceptedChange(ctx context.Context, q querier, projectID string) (ChangeRequest, error) {
	c, err := scanChange(q.QueryRow(ctx, "SELECT "+changeCols+` FROM changes c
		WHERE project_id = $1 AND status = 'accepted' AND NOT `+changeBuilt+`
		  AND NOT EXISTS (SELECT 1 FROM changes o WHERE o.project_id = $1 AND o.status = 'accepted' AND o.id <> c.id
		                  AND (EXISTS (SELECT 1 FROM builds b WHERE b.change_id = o.id)
		                       OR EXISTS (SELECT 1 FROM builds b WHERE b.task_change_id = o.id AND b.status IN ('queued', 'running', 'failed'))))
		ORDER BY seq LIMIT 1`, projectID))
	if err != nil {
		return ChangeRequest{}, err
	}
	// Not built: every step pending.
	c.Progress, c.StepNow = ChangeProgress(c, nil)
	return c, nil
}
