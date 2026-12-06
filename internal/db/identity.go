package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// CreateEmailVerificationToken stores a hashed email verification token for an
// active user. When setPending is true the target address is also recorded as
// the user's pending email, so verifying the token can apply an email change.
// The caller is responsible for hashing the raw token before passing it here.
func (s *Store) CreateEmailVerificationToken(ctx context.Context, userID int, email, tokenHash string, expiresAt time.Time, setPending bool) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	email = strings.ToLower(strings.TrimSpace(email))
	tokenHash = strings.TrimSpace(tokenHash)

	return s.withTx(ctx, func(tx *sql.Tx) error {
		var lockedUserID int
		err := tx.QueryRowContext(ctx,
			"SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE",
			userID,
		).Scan(&lockedUserID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUserInactive
		}
		if err != nil {
			return err
		}

		if setPending {
			if _, err := tx.ExecContext(ctx,
				"UPDATE users SET pending_email = $1 WHERE id = $2",
				email, lockedUserID,
			); err != nil {
				return wrapDBError(err)
			}
		}

		_, err = tx.ExecContext(ctx,
			`INSERT INTO email_verification_tokens (user_id, email, token_hash, expires_at)
			 VALUES ($1, $2, $3, $4)`,
			lockedUserID, email, tokenHash, expiresAt.UTC(),
		)
		return wrapDBError(err)
	})
}

// ConsumeEmailVerificationToken atomically consumes an unexpired verification
// token at now, marks the user's email verified, applies the token's address,
// and clears the pending email. Unknown, consumed, expired, or inactive-user
// tokens return a zero user ID, an empty email, and a nil error.
func (s *Store) ConsumeEmailVerificationToken(ctx context.Context, tokenHash string, now time.Time) (userID int, email string, err error) {
	return s.ConsumeEmailVerificationTokenForUser(ctx, 0, tokenHash, now)
}

// ConsumeEmailVerificationTokenForUser is ConsumeEmailVerificationToken bound to
// a specific account. When expectedUserID is positive only a token belonging to
// that user is consumed, which prevents one account from redeeming another
// account's verification token. A non-positive expectedUserID matches any user.
func (s *Store) ConsumeEmailVerificationTokenForUser(ctx context.Context, expectedUserID int, tokenHash string, now time.Time) (userID int, email string, err error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	tokenHash = strings.TrimSpace(tokenHash)
	now = now.UTC()

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		userID, email = 0, ""

		err := tx.QueryRowContext(ctx,
			`UPDATE email_verification_tokens AS tokens
			 SET consumed_at = $2
			 WHERE tokens.token_hash = $1
			   AND tokens.consumed_at IS NULL
			   AND tokens.expires_at > $2
			   AND ($3 <= 0 OR tokens.user_id = $3)
			   AND EXISTS (
			     SELECT 1 FROM users u
			     WHERE u.id = tokens.user_id AND u.deleted_at IS NULL
			   )
			 RETURNING tokens.user_id, tokens.email`,
			tokenHash, now, expectedUserID,
		).Scan(&userID, &email)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return wrapDBError(err)
		}

		result, err := tx.ExecContext(ctx,
			`UPDATE users
			 SET email = $2, pending_email = NULL, email_verified_at = $3
			 WHERE id = $1 AND deleted_at IS NULL`,
			userID, email, now,
		)
		if err != nil {
			return wrapDBError(err)
		}
		affected, err := rowsAffected(result)
		if err != nil {
			return err
		}
		if affected == 0 {
			return errEmailVerificationTargetMissing
		}
		return nil
	})
	if errors.Is(err, errEmailVerificationTargetMissing) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	return userID, email, nil
}

// errEmailVerificationTargetMissing rolls back token consumption when the user
// stops being active between the token update and the user update.
var errEmailVerificationTargetMissing = errors.New("email verification user missing")

// SetUserTOTP stores the TOTP secret and marks it enabled or pending. A pending
// secret (enabled=false) can be confirmed later by enabling it. Changing the
// secret resets replay protection to the initial step.
func (s *Store) SetUserTOTP(ctx context.Context, userID int, secret string, enabled bool) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	return setUserTOTP(ctx, s.DB, userID, secret, enabled)
}

func setUserTOTP(ctx context.Context, q querier, userID int, secret string, enabled bool) error {
	var enabledAt any
	if enabled {
		enabledAt = time.Now().UTC()
	}

	result, err := q.ExecContext(ctx,
		`UPDATE users
		 SET totp_secret = $2, totp_enabled_at = $3, totp_last_step = -1
		 WHERE id = $1 AND deleted_at IS NULL`,
		userID, strings.TrimSpace(secret), enabledAt,
	)
	if err != nil {
		return wrapDBError(err)
	}
	affected, err := rowsAffected(result)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrUserInactive
	}
	return nil
}

// EnableUserTOTPWithRecoveryCodes enables TOTP and replaces all recovery codes
// in one transaction, so a confirmed setup can never leave TOTP enabled
// without a matching set of recovery codes.
func (s *Store) EnableUserTOTPWithRecoveryCodes(ctx context.Context, userID int, secret string, codeHashes []string) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	return s.withTx(ctx, func(tx *sql.Tx) error {
		if err := setUserTOTP(ctx, tx, userID, secret, true); err != nil {
			return err
		}
		return replaceRecoveryCodes(ctx, tx, userID, codeHashes)
	})
}

// GetUserTOTP returns the stored secret, whether TOTP is enabled, and the last
// accepted time step. A missing user returns the zero configuration
// ("", false, -1) without an error.
func (s *Store) GetUserTOTP(ctx context.Context, userID int) (secret string, enabled bool, lastStep int64, err error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	err = s.DB.QueryRowContext(ctx,
		`SELECT COALESCE(totp_secret, ''), totp_enabled_at IS NOT NULL,
		        COALESCE(totp_last_step, -1)
		 FROM users
		 WHERE id = $1 AND deleted_at IS NULL`,
		userID,
	).Scan(&secret, &enabled, &lastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, -1, nil
	}
	if err != nil {
		return "", false, -1, err
	}
	return secret, enabled, lastStep, nil
}

// AdvanceTOTPStep records a successfully verified TOTP time step for replay
// protection. It reports false when the step is not newer than the last
// accepted step or when no TOTP secret is configured.
func (s *Store) AdvanceTOTPStep(ctx context.Context, userID int, step int64) (bool, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	result, err := s.DB.ExecContext(ctx,
		`UPDATE users
		 SET totp_last_step = $2
		 WHERE id = $1 AND deleted_at IS NULL
		   AND totp_secret IS NOT NULL
		   AND totp_last_step < $2`,
		userID, step,
	)
	if err != nil {
		return false, wrapDBError(err)
	}
	affected, err := rowsAffected(result)
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// DisableUserTOTP removes the TOTP secret and replay state and revokes all
// outstanding recovery codes.
func (s *Store) DisableUserTOTP(ctx context.Context, userID int) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE users
			 SET totp_secret = NULL, totp_enabled_at = NULL, totp_last_step = -1
			 WHERE id = $1 AND deleted_at IS NULL`,
			userID,
		); err != nil {
			return wrapDBError(err)
		}
		_, err := tx.ExecContext(ctx,
			"DELETE FROM user_recovery_codes WHERE user_id = $1", userID,
		)
		return wrapDBError(err)
	})
}

// ReplaceRecoveryCodes atomically replaces every recovery code for a user.
// Callers pass hashes; an empty slice clears all existing codes.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID int, codeHashes []string) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	return s.withTx(ctx, func(tx *sql.Tx) error {
		return replaceRecoveryCodes(ctx, tx, userID, codeHashes)
	})
}

func replaceRecoveryCodes(ctx context.Context, q querier, userID int, codeHashes []string) error {
	if _, err := q.ExecContext(ctx,
		"DELETE FROM user_recovery_codes WHERE user_id = $1", userID,
	); err != nil {
		return wrapDBError(err)
	}
	for _, codeHash := range codeHashes {
		if _, err := q.ExecContext(ctx,
			"INSERT INTO user_recovery_codes (user_id, code_hash) VALUES ($1, $2)",
			userID, codeHash,
		); err != nil {
			return wrapDBError(err)
		}
	}
	return nil
}

// ConsumeRecoveryCode marks an unused recovery code as used. It reports false
// when the code is unknown, already used, or belongs to another user.
func (s *Store) ConsumeRecoveryCode(ctx context.Context, userID int, codeHash string) (bool, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	result, err := s.DB.ExecContext(ctx,
		`UPDATE user_recovery_codes
		 SET used_at = now()
		 WHERE user_id = $1 AND code_hash = $2 AND used_at IS NULL`,
		userID, codeHash,
	)
	if err != nil {
		return false, wrapDBError(err)
	}
	affected, err := rowsAffected(result)
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}
