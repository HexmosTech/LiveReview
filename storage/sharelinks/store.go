// Package sharelinks stores read-only review share links and the per-org
// sharing settings.
package sharelinks

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ErrNotFound is returned when no matching (and, for Resolve, usable) link exists.
var ErrNotFound = errors.New("share link not found")

// Link is one share link. Only a hash and an encrypted copy of the token are
// stored; Token and CanRevoke are filled in by the API for the caller.
type Link struct {
	ID           int64      `json:"id"`
	OrgID        int64      `json:"-"`
	ReviewID     int64      `json:"review_id"`
	CreatedBy    int64      `json:"created_by_user_id"`
	CreatedName  string     `json:"created_by_name"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    *time.Time `json:"expires_at"`
	RevokedAt    *time.Time `json:"revoked_at"`
	LastViewedAt *time.Time `json:"last_viewed_at"`
	ViewCount    int64      `json:"view_count"`
	Token        string     `json:"token,omitempty"`
	CanRevoke    bool       `json:"can_revoke"`

	TokenEncrypted string `json:"-"`
}

// Settings is an org's sharing configuration.
type Settings struct {
	Enabled           bool `json:"enabled"`
	DefaultExpiryDays *int `json:"default_expiry_days"`
}

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// Settings returns the org's sharing settings; enabled with no expiry when unset.
func (s *Store) Settings(ctx context.Context, orgID int64) (Settings, error) {
	out := Settings{Enabled: true}
	var days sql.NullInt32
	err := s.db.QueryRowContext(ctx,
		`SELECT enabled, default_expiry_days FROM org_share_settings WHERE org_id = $1`, orgID).
		Scan(&out.Enabled, &days)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if days.Valid {
		d := int(days.Int32)
		out.DefaultExpiryDays = &d
	}
	return out, nil
}

// SaveSettingsTx upserts the org's sharing settings.
func (s *Store) SaveSettingsTx(ctx context.Context, tx *sql.Tx, orgID int64, st Settings) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO org_share_settings (org_id, enabled, default_expiry_days)
		VALUES ($1, $2, $3)
		ON CONFLICT (org_id) DO UPDATE
		SET enabled = EXCLUDED.enabled, default_expiry_days = EXCLUDED.default_expiry_days, updated_at = now()`,
		orgID, st.Enabled, st.DefaultExpiryDays)
	return err
}

// CreateTx inserts a link and returns its id and creation time.
func (s *Store) CreateTx(ctx context.Context, tx *sql.Tx, orgID, reviewID, userID int64, tokenHash, tokenEncrypted string, expiresAt *time.Time) (Link, error) {
	l := Link{OrgID: orgID, ReviewID: reviewID, CreatedBy: userID, ExpiresAt: expiresAt}
	err := tx.QueryRowContext(ctx, `
		INSERT INTO review_share_links (org_id, review_id, created_by_user_id, token_hash, token_encrypted, expires_at)
		VALUES ($1, $2, $3, $4, NULLIF($6, ''), $5) RETURNING id, created_at`,
		orgID, reviewID, userID, tokenHash, expiresAt, tokenEncrypted).Scan(&l.ID, &l.CreatedAt)
	return l, err
}

// List returns the org's links, newest first; reviewID 0 means every review.
// Revoked links are left out.
func (s *Store) List(ctx context.Context, orgID, reviewID int64) ([]Link, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT l.id, l.review_id, l.created_by_user_id,
		       COALESCE(NULLIF(btrim(concat_ws(' ', u.first_name, u.last_name)), ''), u.email),
		       l.created_at, l.expires_at, l.revoked_at, l.last_viewed_at, l.view_count,
		       COALESCE(l.token_encrypted, '')
		FROM review_share_links l JOIN users u ON u.id = l.created_by_user_id
		WHERE l.org_id = $1 AND ($2 = 0 OR l.review_id = $2) AND l.revoked_at IS NULL
		ORDER BY l.id DESC LIMIT 500`, orgID, reviewID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Link{}
	for rows.Next() {
		l := Link{OrgID: orgID}
		if err := rows.Scan(&l.ID, &l.ReviewID, &l.CreatedBy, &l.CreatedName, &l.CreatedAt,
			&l.ExpiresAt, &l.RevokedAt, &l.LastViewedAt, &l.ViewCount, &l.TokenEncrypted); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// RevokeTx revokes a link of this org and review. onlyCreator, when non-zero,
// limits the revoke to links that user made.
func (s *Store) RevokeTx(ctx context.Context, tx *sql.Tx, orgID, reviewID, linkID, actorID, onlyCreator int64) error {
	res, err := tx.ExecContext(ctx, `
		UPDATE review_share_links SET revoked_at = now(), revoked_by_user_id = $4
		WHERE id = $1 AND org_id = $2 AND review_id = $3 AND revoked_at IS NULL
		  AND ($5 = 0 OR created_by_user_id = $5)`,
		linkID, orgID, reviewID, actorID, onlyCreator)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Resolve returns the link for a token hash only while it is usable: not
// revoked or expired, sharing enabled, org active, and its creator still an
// active, non-viewer member of the org (or a super admin).
func (s *Store) Resolve(ctx context.Context, tokenHash string) (Link, error) {
	var l Link
	err := s.db.QueryRowContext(ctx, `
		SELECT l.id, l.org_id, l.review_id, l.created_by_user_id, l.expires_at
		FROM review_share_links l
		JOIN orgs o ON o.id = l.org_id AND o.is_active
		JOIN reviews r ON r.id = l.review_id AND r.org_id = l.org_id
		JOIN users u ON u.id = l.created_by_user_id AND u.is_active
		LEFT JOIN org_share_settings st ON st.org_id = l.org_id
		WHERE l.token_hash = $1
		  AND l.revoked_at IS NULL
		  AND (l.expires_at IS NULL OR l.expires_at > now())
		  AND COALESCE(st.enabled, true)
		  AND EXISTS (
		      SELECT 1 FROM user_roles ur JOIN roles ro ON ro.id = ur.role_id
		      WHERE ur.user_id = l.created_by_user_id
		        AND ((ur.org_id = l.org_id AND ro.name <> 'viewer') OR ro.name = 'super_admin')
		  )`, tokenHash).Scan(&l.ID, &l.OrgID, &l.ReviewID, &l.CreatedBy, &l.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return l, ErrNotFound
	}
	return l, err
}

// TouchView counts a viewing session: at most one per link per hour. It
// reports whether this request started a new one.
func (s *Store) TouchView(ctx context.Context, linkID int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE review_share_links SET last_viewed_at = now(), view_count = view_count + 1
		WHERE id = $1 AND (last_viewed_at IS NULL OR last_viewed_at < now() - interval '1 hour')`, linkID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
