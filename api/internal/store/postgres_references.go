package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// The references (references.go) on Postgres: a row a repository attached,
// in reference_repos (migration 0016), the project's newest its current one.

const referenceCols = `id, project_id::text, source, repo, url, branch, commit_sha, license, description, private, files, digest,
	digest_cut, stage, app_routes, app_notes, app_read_at, created_at`

func scanReference(row pgx.Row) (Reference, error) {
	var r Reference
	var stage string
	var routes []byte
	err := row.Scan(&r.ID, &r.ProjectID, &r.Source, &r.Repo, &r.URL, &r.Branch, &r.Commit, &r.License, &r.Description, &r.Private, &r.Files,
		&r.Digest, &r.DigestCut, &stage, &routes, &r.AppNotes, &r.AppReadAt, &r.CreatedAt)
	if err != nil {
		return Reference{}, mapErr(err)
	}
	r.Stage = ReferenceStage(stage)
	if err := json.Unmarshal(routes, &r.AppRoutes); err != nil {
		return Reference{}, fmt.Errorf("store: a reference's routes: %w", err)
	}
	if r.AppRoutes == nil {
		r.AppRoutes = []string{}
	}
	return r, nil
}

// checkReference refuses a reference with no repository or stage, and fills
// what an empty one reads as.
func checkReference(r *Reference) error {
	if strings.TrimSpace(r.Repo) == "" || r.Digest == "" {
		return fmt.Errorf("store: a reference needs its repository and its digest")
	}
	if r.Stage != ReferenceAtStart && r.Stage != ReferenceMidProject {
		return fmt.Errorf("store: %q is no reference stage", r.Stage)
	}
	switch r.Source {
	case "":
		r.Source = ReferenceGitHub
	case ReferenceGitHub, ReferenceUpload:
	default:
		return fmt.Errorf("store: %q is no reference source", r.Source)
	}
	if r.AppRoutes == nil {
		r.AppRoutes = []string{}
	}
	return nil
}

// AttachReference keeps the reference, then the message attaching it with
// the reference's ID in its card, in one transaction.
func (p *Postgres) AttachReference(ctx context.Context, r Reference, m Message) (Reference, Message, error) {
	if !isID(r.ProjectID) || m.ProjectID != r.ProjectID {
		return Reference{}, Message{}, ErrNotFound
	}
	if err := checkReference(&r); err != nil {
		return Reference{}, Message{}, err
	}
	if m.Kind != KindReference {
		return Reference{}, Message{}, fmt.Errorf("store: a reference is attached by a %s message, not a %s one", KindReference, m.Kind)
	}
	routes, err := json.Marshal(r.AppRoutes)
	if err != nil {
		return Reference{}, Message{}, err
	}
	var kept Reference
	var said Message
	err = p.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		kept, err = scanReference(tx.QueryRow(ctx, `INSERT INTO reference_repos (project_id, repo, url, branch, commit_sha,
			license, description, private, files, digest, digest_cut, stage, app_routes, app_notes, app_read_at, source)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb, $14, $15, $16) RETURNING `+referenceCols,
			r.ProjectID, r.Repo, r.URL, r.Branch, r.Commit, r.License, r.Description, r.Private, r.Files, r.Digest, r.DigestCut,
			string(r.Stage), string(routes), r.AppNotes, r.AppReadAt, r.Source))
		if err != nil {
			return err
		}
		var card ReferenceCard
		if len(m.Data) > 0 {
			if err := json.Unmarshal(m.Data, &card); err != nil {
				return fmt.Errorf("store: a reference message's data is not its card: %w", err)
			}
		}
		card.ReferenceID = kept.ID
		if m.Data, err = json.Marshal(card); err != nil {
			return err
		}
		if err := checkMessage(&m); err != nil {
			return err
		}
		said, err = scanMessage(tx.QueryRow(ctx, `INSERT INTO messages (project_id, user_id, role, kind, text, data)
			SELECT id, user_id, $2, $3, $4, $5::jsonb FROM projects WHERE id = $1 RETURNING `+messageCols,
			m.ProjectID, string(m.Role), string(m.Kind), m.Text, nullJSON(m.Data)))
		return err
	})
	if err != nil {
		return Reference{}, Message{}, err
	}
	return kept, said, nil
}

// CurrentReference is the project's newest reference.
func (p *Postgres) CurrentReference(ctx context.Context, projectID string) (Reference, error) {
	if !isID(projectID) {
		return Reference{}, ErrNotFound
	}
	return scanReference(p.pool.QueryRow(ctx, "SELECT "+referenceCols+
		" FROM reference_repos WHERE project_id = $1 ORDER BY id DESC LIMIT 1", projectID))
}
