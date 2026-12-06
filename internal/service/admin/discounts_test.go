package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
)

type discountAuditCall struct {
	actorUserID int
	action      string
	targetType  string
	targetID    int
	details     string
}

type discountStore struct {
	store
	settings     db.CommerceSettings
	settingsErr  error
	settingsCall int
	codes        []db.DiscountCode
	listErr      error
	createInput  db.DiscountCode
	createResult db.DiscountCode
	createErr    error
	createCalls  int
	setCalls     []struct {
		id     int
		active bool
	}
	setErr error
	audits []discountAuditCall
}

func (s *discountStore) GetCommerceSettings(context.Context) (db.CommerceSettings, error) {
	s.settingsCall++
	if s.settingsErr != nil {
		return db.CommerceSettings{}, s.settingsErr
	}
	if s.settings.Currency == "" {
		return db.CommerceSettings{Currency: "USD"}, nil
	}
	return s.settings, nil
}

func (s *discountStore) ListDiscountCodes(context.Context) ([]db.DiscountCode, error) {
	return s.codes, s.listErr
}

func (s *discountStore) CreateDiscountCode(_ context.Context, code db.DiscountCode) (db.DiscountCode, error) {
	s.createCalls++
	s.createInput = code
	return s.createResult, s.createErr
}

func (s *discountStore) SetDiscountCodeActive(_ context.Context, id int, active bool) error {
	s.setCalls = append(s.setCalls, struct {
		id     int
		active bool
	}{id: id, active: active})
	return s.setErr
}

func (s *discountStore) CreateAuditLog(_ context.Context, actorUserID int, action, targetType string, targetID int, details string) error {
	s.audits = append(s.audits, discountAuditCall{
		actorUserID: actorUserID,
		action:      action,
		targetType:  targetType,
		targetID:    targetID,
		details:     details,
	})
	return nil
}

func TestDiscountCodes(t *testing.T) {
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	expires := now.Add(24 * time.Hour)
	svc := newWithStore(&discountStore{codes: []db.DiscountCode{
		{
			ID: 2, Code: "SAVE20", Kind: db.DiscountKindPercent, AmountValue: 20,
			MinSubtotalCents: 1500, MaxUses: sql.NullInt64{Int64: 5, Valid: true},
			UsesCount: 2, Active: true, ExpiresAt: sql.NullTime{Time: expires, Valid: true},
			CreatedAt: now, UpdatedAt: now,
		},
		{
			ID: 1, Code: "FIXED", Kind: db.DiscountKindFixed, AmountValue: 300,
			Active: false, CreatedAt: now, UpdatedAt: now,
		},
	}})

	codes, err := svc.DiscountCodes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 2 {
		t.Fatalf("codes = %d, want 2", len(codes))
	}
	first := codes[0]
	if first.ID != 2 || first.Code != "SAVE20" || first.Kind != db.DiscountKindPercent ||
		first.AmountValue != 20 || first.MinSubtotalCents != 1500 || first.UsesCount != 2 ||
		!first.Active || !first.HasMaxUses || first.MaxUses != 5 || first.ExpiresAt == nil ||
		!first.ExpiresAt.Equal(expires) || !first.CreatedAt.Equal(now) || !first.UpdatedAt.Equal(now) {
		t.Fatalf("first code = %+v", first)
	}
	second := codes[1]
	if second.HasMaxUses || second.MaxUses != 0 || second.ExpiresAt != nil || second.Active {
		t.Fatalf("second code = %+v", second)
	}
}

func TestCreateDiscountCode(t *testing.T) {
	admin := &Actor{ID: 7, Role: domain.RoleAdmin}
	valid := CreateDiscountCodeInput{
		Code: "SAVE10", Kind: db.DiscountKindPercent, AmountValue: 10, Active: true,
	}

	t.Run("non-admin is forbidden before store access", func(t *testing.T) {
		fake := &discountStore{}
		svc := newWithStore(fake)
		for _, actor := range []*Actor{nil, {ID: 8, Role: domain.RoleStaff}} {
			if _, err := svc.CreateDiscountCode(t.Context(), actor, valid); !errors.Is(err, ErrForbiddenUserAction) {
				t.Fatalf("CreateDiscountCode(%+v) = %v, want ErrForbiddenUserAction", actor, err)
			}
		}
		if fake.createCalls != 0 || len(fake.audits) != 0 {
			t.Fatalf("store called for forbidden actor: calls=%d audits=%d", fake.createCalls, len(fake.audits))
		}
	})

	t.Run("validates input before store access", func(t *testing.T) {
		cases := []struct {
			name  string
			input CreateDiscountCodeInput
		}{
			{name: "invalid characters", input: CreateDiscountCodeInput{Code: "SAVE 10", Kind: db.DiscountKindPercent, AmountValue: 10}},
			{name: "non-ascii character", input: CreateDiscountCodeInput{Code: "CAFÉ", Kind: db.DiscountKindPercent, AmountValue: 10}},
			{name: "bad kind", input: CreateDiscountCodeInput{Code: "SAVE10", Kind: "bogo", AmountValue: 10}},
			{name: "percent over 100", input: CreateDiscountCodeInput{Code: "SAVE10", Kind: db.DiscountKindPercent, AmountValue: 101}},
			{name: "negative minimum subtotal", input: CreateDiscountCodeInput{Code: "SAVE10", Kind: db.DiscountKindFixed, AmountValue: 10, MinSubtotalCents: -1}},
			{name: "zero amount", input: CreateDiscountCodeInput{Code: "SAVE10", Kind: db.DiscountKindFixed, AmountValue: 0}},
			{name: "zero max uses", input: CreateDiscountCodeInput{Code: "SAVE10", Kind: db.DiscountKindFixed, AmountValue: 10, HasMaxUses: true, MaxUses: 0}},
			{name: "code too short", input: CreateDiscountCodeInput{Code: "X", Kind: db.DiscountKindFixed, AmountValue: 10}},
			{name: "code too long", input: CreateDiscountCodeInput{Code: "ABCDEFGHIJKLMNOPQRSTUVWXYZABCDEFGHIJKLMNO", Kind: db.DiscountKindFixed, AmountValue: 10}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake := &discountStore{}
				svc := newWithStore(fake)
				if _, err := svc.CreateDiscountCode(t.Context(), admin, tc.input); !errors.Is(err, ErrDiscountInvalid) {
					t.Fatalf("CreateDiscountCode(%+v) = %v, want ErrDiscountInvalid", tc.input, err)
				}
				if fake.createCalls != 0 || len(fake.audits) != 0 {
					t.Fatalf("store called for invalid input: calls=%d audits=%d", fake.createCalls, len(fake.audits))
				}
			})
		}
	})

	t.Run("maps duplicate code error", func(t *testing.T) {
		fake := &discountStore{createErr: fmt.Errorf("%w: %w", db.ErrDiscountInvalid, db.ErrUniqueConstraint)}
		svc := newWithStore(fake)
		if _, err := svc.CreateDiscountCode(t.Context(), admin, valid); !errors.Is(err, ErrDuplicateDiscountCode) {
			t.Fatalf("duplicate error = %v, want ErrDuplicateDiscountCode", err)
		}
		if len(fake.audits) != 0 {
			t.Fatalf("audit logged for failed create: %+v", fake.audits)
		}
	})

	t.Run("rejects fractional amounts for zero-digit currency", func(t *testing.T) {
		cases := []struct {
			name  string
			input CreateDiscountCodeInput
		}{
			{
				name:  "fractional fixed amount",
				input: CreateDiscountCodeInput{Code: "SAVE10", Kind: db.DiscountKindFixed, AmountValue: 1050, Active: true},
			},
			{
				name:  "fractional minimum subtotal",
				input: CreateDiscountCodeInput{Code: "SAVE10", Kind: db.DiscountKindFixed, AmountValue: 1000, MinSubtotalCents: 150, Active: true},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fake := &discountStore{settings: db.CommerceSettings{Currency: "UGX"}}
				svc := newWithStore(fake)
				if _, err := svc.CreateDiscountCode(t.Context(), admin, tc.input); !errors.Is(err, ErrDiscountInvalid) {
					t.Fatalf("CreateDiscountCode(%+v) = %v, want ErrDiscountInvalid", tc.input, err)
				}
				if fake.createCalls != 0 || len(fake.audits) != 0 {
					t.Fatalf("store called for currency-invalid input: calls=%d audits=%d", fake.createCalls, len(fake.audits))
				}
			})
		}

		fake := &discountStore{settings: db.CommerceSettings{Currency: "UGX"}}
		svc := newWithStore(fake)
		if _, err := svc.CreateDiscountCode(t.Context(), admin, CreateDiscountCodeInput{
			Code: "SAVE10", Kind: db.DiscountKindFixed, AmountValue: 1000, MinSubtotalCents: 5000, Active: true,
		}); err != nil {
			t.Fatalf("whole-unit UGX discount error = %v", err)
		}
		if fake.createCalls != 1 {
			t.Fatalf("create calls = %d, want 1", fake.createCalls)
		}
	})

	t.Run("propagates commerce settings errors", func(t *testing.T) {
		wantErr := errors.New("settings unavailable")
		fake := &discountStore{settingsErr: wantErr}
		svc := newWithStore(fake)
		if _, err := svc.CreateDiscountCode(t.Context(), admin, valid); !errors.Is(err, wantErr) {
			t.Fatalf("error = %v, want %v", err, wantErr)
		}
		if fake.createCalls != 0 {
			t.Fatalf("create calls = %d, want 0", fake.createCalls)
		}
	})

	t.Run("creates normalized code and records audit", func(t *testing.T) {
		expires := time.Date(2027, 1, 2, 3, 4, 5, 0, time.FixedZone("EAT", 3*60*60))
		now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
		fake := &discountStore{createResult: db.DiscountCode{
			ID: 42, Code: "SAVE20", Kind: db.DiscountKindPercent, AmountValue: 20,
			MinSubtotalCents: 1000, MaxUses: sql.NullInt64{Int64: 5, Valid: true},
			UsesCount: 1, Active: true, ExpiresAt: sql.NullTime{Time: expires.UTC(), Valid: true},
			CreatedAt: now, UpdatedAt: now,
		}}
		svc := newWithStore(fake)
		created, err := svc.CreateDiscountCode(t.Context(), admin, CreateDiscountCodeInput{
			Code: "  save20 ", Kind: db.DiscountKindPercent, AmountValue: 20,
			MinSubtotalCents: 1000, MaxUses: 5, HasMaxUses: true, Active: true, ExpiresAt: &expires,
		})
		if err != nil {
			t.Fatal(err)
		}
		if fake.createInput.Code != "SAVE20" || fake.createInput.Kind != db.DiscountKindPercent ||
			fake.createInput.AmountValue != 20 || fake.createInput.MinSubtotalCents != 1000 ||
			!fake.createInput.MaxUses.Valid || fake.createInput.MaxUses.Int64 != 5 ||
			!fake.createInput.ExpiresAt.Valid || !fake.createInput.ExpiresAt.Time.Equal(expires.UTC()) ||
			!fake.createInput.Active {
			t.Fatalf("store input = %+v", fake.createInput)
		}
		if created.ID != 42 || created.Code != "SAVE20" || !created.HasMaxUses ||
			created.MaxUses != 5 || created.ExpiresAt == nil || !created.ExpiresAt.Equal(expires) {
			t.Fatalf("created = %+v", created)
		}
		if len(fake.audits) != 1 {
			t.Fatalf("audits = %+v, want 1", fake.audits)
		}
		audit := fake.audits[0]
		if audit.actorUserID != admin.ID || audit.action != "discount.create" ||
			audit.targetType != "discount_code" || audit.targetID != 42 ||
			audit.details != "code=SAVE20 kind=percent amount=20" {
			t.Fatalf("audit = %+v", audit)
		}
	})
}

func TestSetDiscountCodeActive(t *testing.T) {
	admin := &Actor{ID: 7, Role: domain.RoleAdmin}

	t.Run("enables and disables with audit entries", func(t *testing.T) {
		fake := &discountStore{}
		svc := newWithStore(fake)
		if err := svc.SetDiscountCodeActive(t.Context(), admin, 12, false); err != nil {
			t.Fatal(err)
		}
		if err := svc.SetDiscountCodeActive(t.Context(), admin, 12, true); err != nil {
			t.Fatal(err)
		}
		if len(fake.setCalls) != 2 ||
			fake.setCalls[0].id != 12 || fake.setCalls[0].active ||
			fake.setCalls[1].id != 12 || !fake.setCalls[1].active {
			t.Fatalf("set calls = %+v", fake.setCalls)
		}
		if len(fake.audits) != 2 {
			t.Fatalf("audits = %+v, want 2", fake.audits)
		}
		for i, wantActive := range []bool{false, true} {
			audit := fake.audits[i]
			if audit.actorUserID != admin.ID || audit.action != "discount.toggle" ||
				audit.targetType != "discount_code" || audit.targetID != 12 ||
				audit.details != fmt.Sprintf("active=%t", wantActive) {
				t.Fatalf("audit[%d] = %+v", i, audit)
			}
		}
	})

	t.Run("missing code returns not found without audit", func(t *testing.T) {
		fake := &discountStore{setErr: db.ErrDiscountNotFound}
		svc := newWithStore(fake)
		if err := svc.SetDiscountCodeActive(t.Context(), admin, 99, false); !errors.Is(err, ErrDiscountNotFound) {
			t.Fatalf("error = %v, want ErrDiscountNotFound", err)
		}
		if len(fake.audits) != 0 {
			t.Fatalf("audit logged for missing code: %+v", fake.audits)
		}
		if err := svc.SetDiscountCodeActive(t.Context(), admin, 0, false); !errors.Is(err, ErrDiscountNotFound) {
			t.Fatalf("invalid id error = %v, want ErrDiscountNotFound", err)
		}
		if len(fake.setCalls) != 1 {
			t.Fatalf("set calls = %+v, want only the valid id", fake.setCalls)
		}
	})

	t.Run("non-admin is forbidden before store access", func(t *testing.T) {
		fake := &discountStore{}
		svc := newWithStore(fake)
		for _, actor := range []*Actor{nil, {ID: 9, Role: domain.RoleUser}} {
			if err := svc.SetDiscountCodeActive(t.Context(), actor, 12, true); !errors.Is(err, ErrForbiddenUserAction) {
				t.Fatalf("SetDiscountCodeActive(%+v) = %v, want ErrForbiddenUserAction", actor, err)
			}
		}
		if len(fake.setCalls) != 0 || len(fake.audits) != 0 {
			t.Fatalf("store called for forbidden actor: calls=%+v audits=%+v", fake.setCalls, fake.audits)
		}
	})
}

func TestOrdersDiscountMapping(t *testing.T) {
	svc := newWithStore(ordersStore{orders: []db.Order{{
		ID:             10,
		Subtotal:       money.Cents(5000),
		DiscountCode:   "SAVE500",
		DiscountAmount: money.Cents(500),
		TotalAmount:    money.Cents(4500),
	}}})

	orders, err := svc.Orders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(orders) != 1 || orders[0].DiscountCode != "SAVE500" ||
		orders[0].DiscountAmount != money.Cents(500) {
		t.Fatalf("orders = %+v", orders)
	}
}
