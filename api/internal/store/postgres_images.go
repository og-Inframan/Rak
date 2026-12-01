package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The chat's images (images.go) on Postgres: a row an image, in chat_images
// (migration 0037), its bytes and its thumbnail's in the row.

const chatImageCols = `id, project_id::text, user_id::text, message_id, name, content_type, width, height,
	octet_length(data), asset_use, asset_path, asset_at, committed_at, created_at`

func scanChatImage(row pgx.Row, extra ...any) (ChatImage, error) {
	var c ChatImage
	dest := []any{&c.ID, &c.ProjectID, &c.UserID, &c.MessageID, &c.Name, &c.ContentType, &c.Width, &c.Height,
		&c.Bytes, &c.AssetUse, &c.AssetPath, &c.AssetAt, &c.CommittedAt, &c.CreatedAt}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return ChatImage{}, mapErr(err)
	}
	return c, nil
}

// AddChatImage keeps an uploaded image.
func (p *Postgres) AddChatImage(ctx context.Context, img ChatImage) (ChatImage, error) {
	if !isID(img.ProjectID) || !isID(img.UserID) {
		return ChatImage{}, ErrNotFound
	}
	if len(img.Data) == 0 || len(img.Thumb) == 0 || img.Width <= 0 || img.Height <= 0 {
		return ChatImage{}, errors.New("store: an image needs its bytes, its thumbnail and its size")
	}
	if img.ID == "" {
		id, err := NewImageID()
		if err != nil {
			return ChatImage{}, err
		}
		img.ID = id
	}
	if !ValidImageID(img.ID) {
		return ChatImage{}, fmt.Errorf("store: %q is no image's ID", img.ID)
	}
	return scanChatImage(p.pool.QueryRow(ctx, `INSERT INTO chat_images (id, project_id, user_id, name, content_type, width,
		height, data, thumb, thumb_type) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING `+chatImageCols,
		img.ID, img.ProjectID, img.UserID, img.Name, img.ContentType, img.Width, img.Height, img.Data, img.Thumb, img.ThumbType))
}

// ChatImage is the project's image of that ID, without its bytes.
func (p *Postgres) ChatImage(ctx context.Context, projectID, id string) (ChatImage, error) {
	if !isID(projectID) || !ValidImageID(id) {
		return ChatImage{}, ErrNotFound
	}
	return scanChatImage(p.pool.QueryRow(ctx, "SELECT "+chatImageCols+" FROM chat_images WHERE project_id = $1 AND id = $2",
		projectID, id))
}

// ChatImageData is the image with its bytes and its thumbnail's.
func (p *Postgres) ChatImageData(ctx context.Context, projectID, id string) (ChatImage, error) {
	if !isID(projectID) || !ValidImageID(id) {
		return ChatImage{}, ErrNotFound
	}
	var data, thumb []byte
	var thumbType string
	c, err := scanChatImage(p.pool.QueryRow(ctx, "SELECT "+chatImageCols+", data, thumb, thumb_type FROM chat_images WHERE project_id = $1 AND id = $2",
		projectID, id), &data, &thumb, &thumbType)
	if err != nil {
		return ChatImage{}, err
	}
	c.Data, c.Thumb, c.ThumbType = data, thumb, thumbType
	return c, nil
}

// ChatImages are the project's images that were sent, oldest first.
func (p *Postgres) ChatImages(ctx context.Context, projectID string) ([]ChatImage, error) {
	if !isID(projectID) {
		return []ChatImage{}, nil
	}
	return p.chatImages(ctx, "SELECT "+chatImageCols+` FROM chat_images WHERE project_id = $1 AND message_id IS NOT NULL
		ORDER BY created_at, id`, projectID)
}

func (p *Postgres) chatImages(ctx context.Context, sql string, args ...any) ([]ChatImage, error) {
	rows, err := p.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatImage{}
	for rows.Next() {
		c, err := scanChatImage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddMessageWithImages keeps the message and makes each image its own, in
// one transaction.
func (p *Postgres) AddMessageWithImages(ctx context.Context, m Message, ids []string) (Message, error) {
	if !isID(m.ProjectID) {
		return Message{}, ErrNotFound
	}
	if m.Role != RoleUser || (m.Kind != "" && m.Kind != KindText) {
		return Message{}, fmt.Errorf("store: images are carried by the customer's words, not a %s %s message", m.Role, m.Kind)
	}
	if len(ids) == 0 || len(ids) > MaxImagesPerMessage || hasDuplicate(ids) {
		return Message{}, fmt.Errorf("store: a message carries 1 to %d images, each once", MaxImagesPerMessage)
	}
	for _, id := range ids {
		if !ValidImageID(id) {
			return Message{}, fmt.Errorf("%w: %q is no image's ID", ErrConflict, id)
		}
	}
	var said Message
	err := p.inTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, name, content_type, width, height FROM chat_images
			WHERE project_id = $1 AND id = ANY($2) AND message_id IS NULL FOR UPDATE`, m.ProjectID, ids)
		if err != nil {
			return err
		}
		found := map[string]MessageImage{}
		for rows.Next() {
			var im MessageImage
			if err := rows.Scan(&im.ID, &im.Name, &im.ContentType, &im.Width, &im.Height); err != nil {
				rows.Close()
				return err
			}
			found[im.ID] = im
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		mi := MessageImages{}
		for _, id := range ids {
			im, ok := found[id]
			if !ok {
				return fmt.Errorf("%w: the image %s is not one of the project's waiting to be sent", ErrConflict, id)
			}
			mi.Images = append(mi.Images, im)
		}
		data, err := json.Marshal(mi)
		if err != nil {
			return err
		}
		m.Kind, m.Data = KindText, data
		if err := checkMessage(&m); err != nil {
			return err
		}
		said, err = scanMessage(tx.QueryRow(ctx, `INSERT INTO messages (project_id, user_id, role, kind, text, data)
			SELECT id, user_id, $2, $3, $4, $5::jsonb FROM projects WHERE id = $1 RETURNING `+messageCols,
			m.ProjectID, string(m.Role), string(m.Kind), m.Text, nullJSON(m.Data)))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE chat_images SET message_id = $3 WHERE project_id = $1 AND id = ANY($2)", m.ProjectID, ids, said.ID)
		return err
	})
	if err != nil {
		return Message{}, mapErr(err)
	}
	return said, nil
}

func hasDuplicate(ids []string) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return true
		}
		seen[id] = true
	}
	return false
}

// checkAssetUse is use trimmed, or why it is refused.
func checkAssetUse(use string) (string, error) {
	use = strings.Join(strings.Fields(use), " ")
	if use == "" {
		return "", errors.New("store: an asset needs its use")
	}
	if utf8.RuneCountInString(use) > MaxAssetUse {
		return "", fmt.Errorf("store: an asset's use is at most %d characters", MaxAssetUse)
	}
	return use, nil
}

// MarkImageAsset marks a sent image as part of the app; its path is given
// the first time, the next free one of the project's.
func (p *Postgres) MarkImageAsset(ctx context.Context, projectID, id, use string) (ChatImage, error) {
	if !isID(projectID) || !ValidImageID(id) {
		return ChatImage{}, ErrNotFound
	}
	use, err := checkAssetUse(use)
	if err != nil {
		return ChatImage{}, err
	}
	var out ChatImage
	err = p.inTx(ctx, func(tx pgx.Tx) error {
		// One asset of the project is named at a time, so two never take
		// one path.
		if _, err := tx.Exec(ctx, "SELECT id FROM projects WHERE id = $1 FOR UPDATE", projectID); err != nil {
			return err
		}
		cur, err := scanChatImage(tx.QueryRow(ctx, "SELECT "+chatImageCols+" FROM chat_images WHERE project_id = $1 AND id = $2 FOR UPDATE",
			projectID, id))
		if err != nil {
			return err
		}
		if cur.MessageID == nil {
			return fmt.Errorf("%w: the image %s was not sent", ErrNotFound, id)
		}
		path := cur.AssetPath
		if path == "" {
			taken := map[string]bool{}
			rows, err := tx.Query(ctx, "SELECT asset_path FROM chat_images WHERE project_id = $1 AND asset_path <> ''", projectID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var p string
				if err := rows.Scan(&p); err != nil {
					rows.Close()
					return err
				}
				taken[p] = true
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			for n := 1; ; n++ {
				if path = AssetFileName(use, cur.Name, cur.ContentType, n); !taken[path] {
					break
				}
			}
		}
		out, err = scanChatImage(tx.QueryRow(ctx, `UPDATE chat_images SET asset_use = $3, asset_path = $4, asset_at = clock_timestamp()
			WHERE project_id = $1 AND id = $2 RETURNING `+chatImageCols, projectID, id, use, path))
		return err
	})
	if err != nil {
		return ChatImage{}, mapErr(err)
	}
	return out, nil
}

// UnmarkImageAsset makes the image no asset again; its path is kept, so one
// marked again is the same file.
func (p *Postgres) UnmarkImageAsset(ctx context.Context, projectID, id string) (ChatImage, error) {
	if !isID(projectID) || !ValidImageID(id) {
		return ChatImage{}, ErrNotFound
	}
	return scanChatImage(p.pool.QueryRow(ctx, `UPDATE chat_images SET asset_use = '', asset_at = NULL
		WHERE project_id = $1 AND id = $2 AND message_id IS NOT NULL RETURNING `+chatImageCols, projectID, id))
}

// ProjectAssets are the project's assets, with the bytes of those not in
// its repository yet.
func (p *Postgres) ProjectAssets(ctx context.Context, projectID string) ([]ChatImage, error) {
	if !isID(projectID) {
		return []ChatImage{}, nil
	}
	rows, err := p.pool.Query(ctx, "SELECT "+chatImageCols+`, CASE WHEN committed_at IS NULL THEN data END
		FROM chat_images WHERE project_id = $1 AND asset_use <> '' ORDER BY asset_at, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatImage{}
	for rows.Next() {
		var data []byte
		c, err := scanChatImage(rows, &data)
		if err != nil {
			return nil, err
		}
		c.Data = data
		out = append(out, c)
	}
	return out, rows.Err()
}

// MarkAssetsCommitted records that the assets are in the repository.
func (p *Postgres) MarkAssetsCommitted(ctx context.Context, projectID string, ids []string, at time.Time) error {
	if !isID(projectID) || len(ids) == 0 {
		return nil
	}
	_, err := p.pool.Exec(ctx, "UPDATE chat_images SET committed_at = $3 WHERE project_id = $1 AND id = ANY($2) AND committed_at IS NULL",
		projectID, ids, at)
	return err
}

// ChatImageCounts are the customer's uploads since a time, and the images the
// project keeps.
func (p *Postgres) ChatImageCounts(ctx context.Context, userID, projectID string, since time.Time) (int, int, error) {
	if !isID(userID) || !isID(projectID) {
		return 0, 0, nil
	}
	var byUser, inProject int
	err := p.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM chat_images WHERE user_id = $1 AND created_at >= $3),
		(SELECT count(*) FROM chat_images WHERE project_id = $2)`, userID, projectID, since).Scan(&byUser, &inProject)
	return byUser, inProject, err
}

// SweepChatImages deletes the project's images never sent, uploaded before a
// time.
func (p *Postgres) SweepChatImages(ctx context.Context, projectID string, before time.Time) error {
	if !isID(projectID) {
		return nil
	}
	_, err := p.pool.Exec(ctx, "DELETE FROM chat_images WHERE project_id = $1 AND message_id IS NULL AND created_at < $2", projectID, before)
	return err
}
