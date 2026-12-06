package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
)

var (
	ErrDiscountNotFound      = db.ErrDiscountNotFound
	ErrDiscountInvalid       = db.ErrDiscountInvalid
	ErrDuplicateDiscountCode = errors.New("discount code already exists")
)

type DiscountCode struct {
	ID               int
	Code             string
	Kind             string
	AmountValue      int64
	MinSubtotalCents money.Cents
	MaxUses          int
	HasMaxUses       bool
	UsesCount        int
	Active           bool
	ExpiresAt        *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type CreateDiscountCodeInput struct {
	Code             string
	Kind             string
	AmountValue      int64
	MinSubtotalCents money.Cents
	MaxUses          int
	HasMaxUses       bool
	Active           bool
	ExpiresAt        *time.Time
}

// DiscountCodes lists every promotion code, newest first.
func (s *Service) DiscountCodes(ctx context.Context) ([]DiscountCode, error) {
	codes, err := s.store.ListDiscountCodes(ctx)
	if err != nil {
		return nil, err
	}
	mapped := make([]DiscountCode, 0, len(codes))
	for _, code := range codes {
		mapped = append(mapped, mapDiscountCode(code))
	}
	return mapped, nil
}

// CreateDiscountCode validates and stores a new promotion code.
func (s *Service) CreateDiscountCode(ctx context.Context, actor *Actor, input CreateDiscountCodeInput) (DiscountCode, error) {
	if actor == nil || actor.Role != domain.RoleAdmin {
		return DiscountCode{}, ErrForbiddenUserAction
	}
	code := db.NormalizeDiscountCode(input.Code)
	if !db.IsValidDiscountCode(code) ||
		(input.Kind != db.DiscountKindPercent && input.Kind != db.DiscountKindFixed) ||
		input.AmountValue <= 0 ||
		(input.Kind == db.DiscountKindPercent && input.AmountValue > 100) ||
		input.MinSubtotalCents < 0 ||
		(input.HasMaxUses && input.MaxUses <= 0) {
		return DiscountCode{}, ErrDiscountInvalid
	}
	settings, err := s.store.GetCommerceSettings(ctx)
	if err != nil {
		return DiscountCode{}, err
	}
	if input.Kind == db.DiscountKindFixed && !money.Cents(input.AmountValue).FitsCurrency(settings.Currency) {
		return DiscountCode{}, ErrDiscountInvalid
	}
	if !input.MinSubtotalCents.FitsCurrency(settings.Currency) {
		return DiscountCode{}, ErrDiscountInvalid
	}
	expiresAt := sql.NullTime{}
	if input.ExpiresAt != nil {
		expiresAt = sql.NullTime{Time: input.ExpiresAt.UTC(), Valid: true}
	}
	maxUses := sql.NullInt64{}
	if input.HasMaxUses {
		maxUses = sql.NullInt64{Int64: int64(input.MaxUses), Valid: true}
	}
	created, err := s.store.CreateDiscountCode(ctx, db.DiscountCode{
		Code:             code,
		Kind:             input.Kind,
		AmountValue:      input.AmountValue,
		MinSubtotalCents: input.MinSubtotalCents,
		MaxUses:          maxUses,
		Active:           input.Active,
		ExpiresAt:        expiresAt,
	})
	if err != nil {
		if db.IsUniqueConstraintError(err) {
			return DiscountCode{}, ErrDuplicateDiscountCode
		}
		return DiscountCode{}, err
	}
	_ = s.store.CreateAuditLog(ctx, actor.ID, "discount.create", "discount_code", created.ID,
		fmt.Sprintf("code=%s kind=%s amount=%d", created.Code, created.Kind, created.AmountValue))
	return mapDiscountCode(created), nil
}

// SetDiscountCodeActive enables or disables a promotion code.
func (s *Service) SetDiscountCodeActive(ctx context.Context, actor *Actor, id int, active bool) error {
	if actor == nil || actor.Role != domain.RoleAdmin {
		return ErrForbiddenUserAction
	}
	if id <= 0 {
		return ErrDiscountNotFound
	}
	if err := s.store.SetDiscountCodeActive(ctx, id, active); err != nil {
		if errors.Is(err, db.ErrDiscountNotFound) {
			return ErrDiscountNotFound
		}
		return err
	}
	_ = s.store.CreateAuditLog(ctx, actor.ID, "discount.toggle", "discount_code", id,
		fmt.Sprintf("active=%t", active))
	return nil
}

func mapDiscountCode(code db.DiscountCode) DiscountCode {
	mapped := DiscountCode{
		ID:               code.ID,
		Code:             code.Code,
		Kind:             code.Kind,
		AmountValue:      code.AmountValue,
		MinSubtotalCents: code.MinSubtotalCents,
		UsesCount:        code.UsesCount,
		Active:           code.Active,
		CreatedAt:        code.CreatedAt,
		UpdatedAt:        code.UpdatedAt,
	}
	if code.MaxUses.Valid {
		mapped.HasMaxUses = true
		mapped.MaxUses = int(code.MaxUses.Int64)
	}
	if code.ExpiresAt.Valid {
		expiresAt := code.ExpiresAt.Time
		mapped.ExpiresAt = &expiresAt
	}
	return mapped
}

func validDiscountCodeText(code string) bool {
	return db.IsValidDiscountCode(code)
}
