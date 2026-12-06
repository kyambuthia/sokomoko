package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/money"
)

const (
	DiscountKindPercent = "percent"
	DiscountKindFixed   = "fixed"
)

var (
	ErrDiscountNotFound    = errors.New("discount code not found")
	ErrDiscountInvalid     = errors.New("invalid discount code")
	ErrDiscountInactive    = errors.New("discount code is inactive")
	ErrDiscountExpired     = errors.New("discount code has expired")
	ErrDiscountUsageLimit  = errors.New("discount code usage limit reached")
	ErrDiscountMinSubtotal = errors.New("discount code minimum subtotal not met")
)

var discountCodePattern = regexp.MustCompile(`^[A-Z0-9_-]{2,40}$`)

// DiscountCode is a percent or fixed-cent promotion. AmountValue is a whole
// percentage for percent codes and cents for fixed codes.
type DiscountCode struct {
	ID               int
	Code             string
	Kind             string
	AmountValue      int64
	MinSubtotalCents money.Cents
	MaxUses          sql.NullInt64
	UsesCount        int
	Active           bool
	ExpiresAt        sql.NullTime
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

const discountCodeColumns = `id, code, kind, amount_value, min_subtotal_cents,
	max_uses, uses_count, active, expires_at, created_at, updated_at`

// NormalizeDiscountCode trims surrounding whitespace and uppercases a code so
// lookups and storage share one canonical representation.
func NormalizeDiscountCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// IsValidDiscountCode reports whether raw is a well-formed promotion code
// after normalization. Malformed codes are rejected before database lookups so
// callers can distinguish bad input from an unknown code.
func IsValidDiscountCode(raw string) bool {
	return discountCodePattern.MatchString(NormalizeDiscountCode(raw))
}

// CalculateDiscount validates a code against the current order state and
// returns the amount it takes off subtotal. Percent calculations round half up
// and every result is clamped to the subtotal.
func CalculateDiscount(d DiscountCode, subtotal money.Cents, now time.Time) (money.Cents, error) {
	if !d.Active {
		return 0, ErrDiscountInactive
	}
	if d.ExpiresAt.Valid && !d.ExpiresAt.Time.After(now) {
		return 0, ErrDiscountExpired
	}
	if d.MaxUses.Valid && int64(d.UsesCount) >= d.MaxUses.Int64 {
		return 0, ErrDiscountUsageLimit
	}
	return discountAmount(d, subtotal)
}

func discountAmount(d DiscountCode, subtotal money.Cents) (money.Cents, error) {
	if subtotal < 0 || d.AmountValue <= 0 || d.MinSubtotalCents < 0 {
		return 0, ErrDiscountInvalid
	}
	if subtotal < d.MinSubtotalCents {
		return 0, ErrDiscountMinSubtotal
	}

	var amount money.Cents
	switch d.Kind {
	case DiscountKindPercent:
		if d.AmountValue > 100 {
			return 0, ErrDiscountInvalid
		}
		amount = subtotal.MulBasisPoints(d.AmountValue * 100)
	case DiscountKindFixed:
		amount = money.Cents(d.AmountValue)
	default:
		return 0, ErrDiscountInvalid
	}
	if amount > subtotal {
		amount = subtotal
	}
	return amount, nil
}

func validateDiscountCode(d DiscountCode) error {
	code := NormalizeDiscountCode(d.Code)
	if !IsValidDiscountCode(code) {
		return ErrDiscountInvalid
	}
	if d.Kind != DiscountKindPercent && d.Kind != DiscountKindFixed {
		return ErrDiscountInvalid
	}
	if d.AmountValue <= 0 || (d.Kind == DiscountKindPercent && d.AmountValue > 100) {
		return ErrDiscountInvalid
	}
	if d.MinSubtotalCents < 0 || d.UsesCount < 0 {
		return ErrDiscountInvalid
	}
	if d.MaxUses.Valid && d.MaxUses.Int64 <= 0 {
		return ErrDiscountInvalid
	}
	return nil
}

func scanDiscountCode(row interface{ Scan(...any) error }) (*DiscountCode, error) {
	d := &DiscountCode{}
	if err := row.Scan(
		&d.ID, &d.Code, &d.Kind, &d.AmountValue, &d.MinSubtotalCents,
		&d.MaxUses, &d.UsesCount, &d.Active, &d.ExpiresAt, &d.CreatedAt, &d.UpdatedAt,
	); err != nil {
		return nil, err
	}
	return d, nil
}

// CreateDiscountCode normalizes and validates a new code, then stores it.
func (s *Store) CreateDiscountCode(ctx context.Context, d DiscountCode) (DiscountCode, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	d.Code = NormalizeDiscountCode(d.Code)
	if err := validateDiscountCode(d); err != nil {
		return DiscountCode{}, err
	}

	created, err := scanDiscountCode(s.DB.QueryRowContext(ctx,
		`INSERT INTO discount_codes
		     (code, kind, amount_value, min_subtotal_cents, max_uses, uses_count, active, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 RETURNING `+discountCodeColumns,
		d.Code, d.Kind, d.AmountValue, int64(d.MinSubtotalCents), d.MaxUses, d.UsesCount, d.Active, d.ExpiresAt,
	))
	if err != nil {
		if IsUniqueConstraintError(err) {
			return DiscountCode{}, fmt.Errorf("%w: %w", ErrDiscountInvalid, wrapDBError(err))
		}
		if pgCode(err) == pgCheckViolation {
			return DiscountCode{}, fmt.Errorf("%w: %w", ErrDiscountInvalid, err)
		}
		return DiscountCode{}, wrapDBError(err)
	}
	return *created, nil
}

// ListDiscountCodes returns every code newest first.
func (s *Store) ListDiscountCodes(ctx context.Context) ([]DiscountCode, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	rows, err := s.DB.QueryContext(ctx,
		`SELECT `+discountCodeColumns+`
		 FROM discount_codes
		 ORDER BY created_at DESC, id DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	codes := []DiscountCode{}
	for rows.Next() {
		d, err := scanDiscountCode(rows)
		if err != nil {
			return nil, err
		}
		codes = append(codes, *d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return codes, nil
}

// SetDiscountCodeActive enables or disables a code.
func (s *Store) SetDiscountCodeActive(ctx context.Context, id int, active bool) error {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	result, err := s.DB.ExecContext(ctx,
		"UPDATE discount_codes SET active = $1 WHERE id = $2",
		active, id,
	)
	if err != nil {
		return wrapDBError(err)
	}
	affected, err := rowsAffected(result)
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrDiscountNotFound
	}
	return nil
}

// GetDiscountCodeByCode performs a case-insensitive lookup.
func (s *Store) GetDiscountCodeByCode(ctx context.Context, code string) (*DiscountCode, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	return getDiscountCodeByCode(ctx, s.DB, code)
}

func getDiscountCodeByCode(ctx context.Context, q querier, code string) (*DiscountCode, error) {
	code = NormalizeDiscountCode(code)
	if code == "" {
		return nil, ErrDiscountNotFound
	}
	d, err := scanDiscountCode(q.QueryRowContext(ctx,
		`SELECT `+discountCodeColumns+`
		 FROM discount_codes
		 WHERE lower(code) = lower($1)`,
		code,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrDiscountNotFound
	}
	if err != nil {
		return nil, err
	}
	return d, nil
}

// ValidateDiscountCode loads a code and checks it against the order state
// without consuming a use.
func (s *Store) ValidateDiscountCode(ctx context.Context, code string, subtotal money.Cents, now time.Time) (*DiscountCode, money.Cents, error) {
	code = NormalizeDiscountCode(code)
	if code != "" && !IsValidDiscountCode(code) {
		return nil, 0, ErrDiscountInvalid
	}

	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	d, err := getDiscountCodeByCode(ctx, s.DB, code)
	if err != nil {
		return nil, 0, err
	}
	amount, err := CalculateDiscount(*d, subtotal, now)
	if err != nil {
		return nil, 0, err
	}
	return d, amount, nil
}

// RedeemDiscountCode atomically consumes one use and returns the redeemed code
// with the amount to apply.
func (s *Store) RedeemDiscountCode(ctx context.Context, code string, subtotal money.Cents, now time.Time) (*DiscountCode, money.Cents, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	return redeemDiscountCodeTx(ctx, s.DB, code, subtotal, now)
}

func redeemDiscountCodeTx(ctx context.Context, q querier, code string, subtotal money.Cents, now time.Time) (*DiscountCode, money.Cents, error) {
	code = NormalizeDiscountCode(code)
	if code == "" {
		return nil, 0, ErrDiscountNotFound
	}

	d, err := scanDiscountCode(q.QueryRowContext(ctx,
		`UPDATE discount_codes
		 SET uses_count = uses_count + 1
		 WHERE lower(code) = lower($1)
		   AND active
		   AND (expires_at IS NULL OR expires_at > $2)
		   AND (max_uses IS NULL OR uses_count < max_uses)
		   AND min_subtotal_cents <= $3
		 RETURNING `+discountCodeColumns,
		code, now.UTC(), int64(subtotal),
	))
	if err == nil {
		amount, amountErr := discountAmount(*d, subtotal)
		if amountErr != nil {
			return nil, 0, amountErr
		}
		return d, amount, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, 0, err
	}

	// The conditional update failed. Reload to report the precise reason.
	current, lookupErr := getDiscountCodeByCode(ctx, q, code)
	if lookupErr != nil {
		return nil, 0, lookupErr
	}
	if _, validationErr := CalculateDiscount(*current, subtotal, now); validationErr != nil {
		return nil, 0, validationErr
	}
	return nil, 0, fmt.Errorf("%w: discount code changed during redemption", ErrDiscountInvalid)
}
