package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

func (s *Store) GetStoreSettings(ctx context.Context) (*StoreSettings, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	settings := &StoreSettings{}
	err := s.DB.QueryRowContext(ctx,
		`SELECT store_name, store_slug, description, contact_email, initialized_at, updated_at
		 FROM store_settings
		 WHERE id = 1`,
	).Scan(
		&settings.StoreName,
		&settings.StoreSlug,
		&settings.Description,
		&settings.ContactEmail,
		&settings.InitializedAt,
		&settings.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return settings, nil
}

// UpsertStoreSettings writes marketplace settings for a trusted internal caller.
func (s *Store) UpsertStoreSettings(ctx context.Context, settings StoreSettings) error {
	return s.upsertStoreSettings(ctx, 0, "", settings, false)
}

// UpsertStoreSettingsForActor revalidates an admin or staff actor in the write transaction.
func (s *Store) UpsertStoreSettingsForActor(ctx context.Context, actorID int, actorRole string, settings StoreSettings) error {
	return s.upsertStoreSettings(ctx, actorID, actorRole, settings, true)
}

func (s *Store) upsertStoreSettings(ctx context.Context, actorID int, actorRole string, settings StoreSettings, requireActor bool) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if requireActor {
			if _, _, err := lockWorkspaceActorTx(ctx, tx, actorID, actorRole); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx,
			`INSERT INTO store_settings (id, store_name, store_slug, description, contact_email)
			 VALUES (1, $1, $2, $3, $4)
			 ON CONFLICT (id) DO UPDATE SET
			   store_name = EXCLUDED.store_name,
			   store_slug = EXCLUDED.store_slug,
			   description = EXCLUDED.description,
			   contact_email = EXCLUDED.contact_email`,
			strings.TrimSpace(settings.StoreName),
			strings.TrimSpace(settings.StoreSlug),
			strings.TrimSpace(settings.Description),
			strings.TrimSpace(settings.ContactEmail),
		)
		return wrapDBError(err)
	})
}

// UpsertPartner creates or updates a partner identified by slug and returns its id.
func (s *Store) UpsertPartner(ctx context.Context, partner Partner) (int64, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	status := strings.TrimSpace(partner.Status)
	if status == "" {
		status = "active"
	}
	var id int64
	err := s.DB.QueryRowContext(ctx,
		`INSERT INTO partners (name, slug, contact_email, status)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (slug) DO UPDATE SET
		   name = EXCLUDED.name,
		   contact_email = EXCLUDED.contact_email,
		   status = EXCLUDED.status
		 RETURNING id`,
		strings.TrimSpace(partner.Name),
		strings.ToLower(strings.TrimSpace(partner.Slug)),
		strings.ToLower(strings.TrimSpace(partner.ContactEmail)),
		status,
	).Scan(&id)
	return id, wrapDBError(err)
}

func (s *Store) GetPartnerBySlug(ctx context.Context, slug string) (*Partner, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	partner := &Partner{}
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, name, slug, contact_email, status, created_at, updated_at
		 FROM partners WHERE slug = $1`,
		strings.ToLower(strings.TrimSpace(slug)),
	).Scan(&partner.ID, &partner.Name, &partner.Slug, &partner.ContactEmail, &partner.Status, &partner.CreatedAt, &partner.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return partner, nil
}

func (s *Store) ListPartners(ctx context.Context) ([]Partner, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	rows, err := s.DB.QueryContext(ctx,
		`SELECT id, name, slug, contact_email, status, created_at, updated_at
		 FROM partners ORDER BY lower(name)`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	partners := []Partner{}
	for rows.Next() {
		var partner Partner
		if err := rows.Scan(&partner.ID, &partner.Name, &partner.Slug, &partner.ContactEmail, &partner.Status, &partner.CreatedAt, &partner.UpdatedAt); err != nil {
			return nil, err
		}
		partners = append(partners, partner)
	}
	return partners, rows.Err()
}

// PartnerIDForUser resolves an explicitly assigned active partner membership.
func (s *Store) PartnerIDForUser(ctx context.Context, userID int) (int, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	var id int
	err := s.DB.QueryRowContext(ctx, `SELECT p.id FROM partners p
 JOIN partner_users pu ON pu.partner_id = p.id
 JOIN users u ON u.id = pu.user_id
 WHERE pu.user_id = $1 AND p.status = 'active'
 AND u.role = 'partner' AND u.deleted_at IS NULL`, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// PartnerHasActiveUser reports whether a partner has a login that can receive
// buyer messages. Products from unstaffed partners should not offer messaging.
func (s *Store) PartnerHasActiveUser(ctx context.Context, partnerID int) (bool, error) {
	if partnerID <= 0 {
		return false, nil
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	var exists bool
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT 1 FROM partner_users pu
 JOIN users u ON u.id = pu.user_id
 WHERE pu.partner_id = $1 AND u.deleted_at IS NULL
)`, partnerID).Scan(&exists)
	return exists, err
}

// CreatePartner inserts a new partner for a trusted internal caller.
func (s *Store) CreatePartner(ctx context.Context, partner Partner) (int64, error) {
	return s.createPartner(ctx, 0, partner, false)
}

// CreatePartnerForActor revalidates the admin in the partner creation transaction.
func (s *Store) CreatePartnerForActor(ctx context.Context, actorID int, partner Partner) (int64, error) {
	return s.createPartner(ctx, actorID, partner, true)
}

func (s *Store) createPartner(ctx context.Context, actorID int, partner Partner, requireAdmin bool) (int64, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	var id int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if requireAdmin {
			if _, _, err := lockWorkspaceActorTx(ctx, tx, actorID, RoleAdmin); err != nil {
				return err
			}
		}
		if err := tx.QueryRowContext(ctx,
			`INSERT INTO partners (name, slug, contact_email) VALUES ($1, $2, $3) RETURNING id`,
			strings.TrimSpace(partner.Name),
			strings.ToLower(strings.TrimSpace(partner.Slug)),
			strings.ToLower(strings.TrimSpace(partner.ContactEmail)),
		).Scan(&id); err != nil {
			return err
		}
		SetAuditTarget(ctx, int(id))
		return nil
	})
	return id, wrapDBError(err)
}

func (s *Store) GetPartnerByID(ctx context.Context, id int) (*Partner, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	partner := &Partner{}
	err := s.DB.QueryRowContext(ctx,
		`SELECT id, name, slug, contact_email, status, created_at, updated_at FROM partners WHERE id = $1`, id,
	).Scan(&partner.ID, &partner.Name, &partner.Slug, &partner.ContactEmail, &partner.Status, &partner.CreatedAt, &partner.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return partner, nil
}

// UpdatePartnerDetails renames a partner for a trusted internal caller.
func (s *Store) UpdatePartnerDetails(ctx context.Context, id int, name, contactEmail string) (bool, error) {
	return s.updatePartnerDetails(ctx, 0, id, name, contactEmail, false)
}

// UpdatePartnerDetailsForActor revalidates the admin in the update transaction.
func (s *Store) UpdatePartnerDetailsForActor(ctx context.Context, actorID, partnerID int, name, contactEmail string) (bool, error) {
	return s.updatePartnerDetails(ctx, actorID, partnerID, name, contactEmail, true)
}

func (s *Store) updatePartnerDetails(ctx context.Context, actorID, partnerID int, name, contactEmail string, requireAdmin bool) (bool, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	found := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if requireAdmin {
			if _, _, err := lockWorkspaceActorTx(ctx, tx, actorID, RoleAdmin); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "UPDATE partners SET name = $1, contact_email = $2 WHERE id = $3",
			strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(contactEmail)), partnerID)
		if err != nil {
			return wrapDBError(err)
		}
		n, err := rowsAffected(result)
		found = n > 0
		if err == nil && !found {
			ClearAudit(ctx)
		}
		return err
	})
	return found, err
}

// SetPartnerStatus changes a partner's status for a trusted internal caller.
func (s *Store) SetPartnerStatus(ctx context.Context, id int, status string) (bool, error) {
	return s.setPartnerStatus(ctx, 0, id, status, false)
}

// SetPartnerStatusForActor revalidates the admin in the partner status
// transaction.
func (s *Store) SetPartnerStatusForActor(ctx context.Context, actorID, partnerID int, status string) (bool, error) {
	return s.setPartnerStatus(ctx, actorID, partnerID, status, true)
}

func (s *Store) setPartnerStatus(ctx context.Context, actorID, partnerID int, status string, requireAdmin bool) (bool, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	found := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if requireAdmin {
			if _, _, err := lockWorkspaceActorTx(ctx, tx, actorID, RoleAdmin); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, "UPDATE partners SET status = $1 WHERE id = $2", status, partnerID)
		if err != nil {
			return wrapDBError(err)
		}
		n, err := rowsAffected(result)
		if err != nil {
			return err
		}
		found = n > 0
		if !found {
			ClearAudit(ctx)
			return nil
		}
		if status != "suspended" {
			return nil
		}
		_, err = tx.ExecContext(ctx,
			"DELETE FROM sessions WHERE user_id IN (SELECT user_id FROM partner_users WHERE partner_id = $1)", partnerID)
		return err
	})
	return found, err
}

// CreatePartnerUser creates a partner login for a trusted internal caller.
func (s *Store) CreatePartnerUser(ctx context.Context, user User, partnerID int) (int64, error) {
	return s.createPartnerUser(ctx, 0, user, partnerID, false)
}

// CreatePartnerUserForActor revalidates the admin in the account creation transaction.
func (s *Store) CreatePartnerUserForActor(ctx context.Context, actorID int, user User, partnerID int) (int64, error) {
	return s.createPartnerUser(ctx, actorID, user, partnerID, true)
}

func (s *Store) createPartnerUser(ctx context.Context, actorID int, user User, partnerID int, requireAdmin bool) (int64, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	var id int64
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if requireAdmin {
			if _, _, err := lockWorkspaceActorTx(ctx, tx, actorID, RoleAdmin); err != nil {
				return err
			}
		}
		if err := tx.QueryRowContext(ctx,
			`INSERT INTO users (username, email, password_hash, role) VALUES ($1, $2, $3, 'partner') RETURNING id`,
			strings.TrimSpace(user.Username), strings.ToLower(strings.TrimSpace(user.Email)), user.PasswordHash,
		).Scan(&id); err != nil {
			return wrapDBError(err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO partner_users (user_id, partner_id) VALUES ($1, $2)", id, partnerID); err != nil {
			return wrapDBError(err)
		}
		SetAuditTarget(ctx, int(id))
		return nil
	})
	return id, err
}

// PartnerAccount is a partner login and the partner it belongs to.
type PartnerAccount struct {
	UserID      int
	Username    string
	Email       string
	PartnerID   int
	PartnerName string
}

// ListPartnerAccounts returns active partner logins ordered by partner name.
func (s *Store) ListPartnerAccounts(ctx context.Context) ([]PartnerAccount, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	rows, err := s.DB.QueryContext(ctx,
		`SELECT u.id, u.username, u.email, p.id, p.name
		 FROM partner_users pu
		 JOIN users u ON u.id = pu.user_id AND u.deleted_at IS NULL
		 JOIN partners p ON p.id = pu.partner_id
		 ORDER BY lower(p.name), lower(u.username)`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	accounts := []PartnerAccount{}
	for rows.Next() {
		var a PartnerAccount
		if err := rows.Scan(&a.UserID, &a.Username, &a.Email, &a.PartnerID, &a.PartnerName); err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	return accounts, rows.Err()
}
