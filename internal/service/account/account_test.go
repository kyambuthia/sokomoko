package account

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
	"golang.org/x/crypto/bcrypt"
)

type mockAccountStore struct {
	getOrderForUserFn                      func(ctx context.Context, userID, orderID int) (*db.Order, error)
	listOrdersByUserPageFn                 func(ctx context.Context, userID, limit, offset int) ([]db.Order, int, error)
	cancelOrderByCustomerFn                func(ctx context.Context, userID, orderID int) error
	getUserByIDFn                          func(ctx context.Context, id int) (*db.User, error)
	updateUserProfileFn                    func(ctx context.Context, userID int, username, email string, clearEmailVerification bool) error
	createEmailVerificationTokenFn         func(ctx context.Context, userID int, email, tokenHash string, expiresAt time.Time, setPending bool) error
	consumeEmailVerificationTokenFn        func(ctx context.Context, tokenHash string, now time.Time) (int, string, error)
	consumeEmailVerificationTokenForUserFn func(ctx context.Context, expectedUserID int, tokenHash string, now time.Time) (int, string, error)
	setUserTOTPFn                          func(ctx context.Context, userID int, secret string, enabled bool) error
	enableUserTOTPWithRecoveryCodesFn      func(ctx context.Context, userID int, secret string, codeHashes []string) error
	getUserTOTPFn                          func(ctx context.Context, userID int) (string, bool, int64, error)
	disableUserTOTPFn                      func(ctx context.Context, userID int) error
	replaceRecoveryCodesFn                 func(ctx context.Context, userID int, codeHashes []string) error
	saveProductFn                          func(ctx context.Context, userID, productID int) error
	unsaveProductFn                        func(ctx context.Context, userID, productID int) error
	isProductSavedFn                       func(ctx context.Context, userID, productID int) (bool, error)
	listSavedProductsFn                    func(ctx context.Context, userID int) ([]db.Product, error)
}

func (m *mockAccountStore) GetOrderForUser(ctx context.Context, userID, orderID int) (*db.Order, error) {
	if m.getOrderForUserFn != nil {
		return m.getOrderForUserFn(ctx, userID, orderID)
	}
	return nil, nil
}

func (m *mockAccountStore) ListOrdersByUserPage(ctx context.Context, userID, limit, offset int) ([]db.Order, int, error) {
	if m.listOrdersByUserPageFn != nil {
		return m.listOrdersByUserPageFn(ctx, userID, limit, offset)
	}
	return nil, 0, nil
}

func (m *mockAccountStore) CancelOrderByCustomer(ctx context.Context, userID, orderID int) error {
	if m.cancelOrderByCustomerFn != nil {
		return m.cancelOrderByCustomerFn(ctx, userID, orderID)
	}
	return nil
}

func (m *mockAccountStore) GetUserByID(ctx context.Context, id int) (*db.User, error) {
	if m.getUserByIDFn != nil {
		return m.getUserByIDFn(ctx, id)
	}
	return nil, nil
}

func (m *mockAccountStore) UpdateUserProfile(ctx context.Context, userID int, username, email string, clearEmailVerification bool) error {
	if m.updateUserProfileFn != nil {
		return m.updateUserProfileFn(ctx, userID, username, email, clearEmailVerification)
	}
	return nil
}

func (m *mockAccountStore) CreateEmailVerificationToken(ctx context.Context, userID int, email, tokenHash string, expiresAt time.Time, setPending bool) error {
	if m.createEmailVerificationTokenFn != nil {
		return m.createEmailVerificationTokenFn(ctx, userID, email, tokenHash, expiresAt, setPending)
	}
	return nil
}

func (m *mockAccountStore) ConsumeEmailVerificationToken(ctx context.Context, tokenHash string, now time.Time) (int, string, error) {
	if m.consumeEmailVerificationTokenFn != nil {
		return m.consumeEmailVerificationTokenFn(ctx, tokenHash, now)
	}
	return 0, "", nil
}

func (m *mockAccountStore) ConsumeEmailVerificationTokenForUser(ctx context.Context, expectedUserID int, tokenHash string, now time.Time) (int, string, error) {
	if m.consumeEmailVerificationTokenForUserFn != nil {
		return m.consumeEmailVerificationTokenForUserFn(ctx, expectedUserID, tokenHash, now)
	}
	return 0, "", nil
}

func (m *mockAccountStore) SetUserTOTP(ctx context.Context, userID int, secret string, enabled bool) error {
	if m.setUserTOTPFn != nil {
		return m.setUserTOTPFn(ctx, userID, secret, enabled)
	}
	return nil
}

func (m *mockAccountStore) EnableUserTOTPWithRecoveryCodes(ctx context.Context, userID int, secret string, codeHashes []string) error {
	if m.enableUserTOTPWithRecoveryCodesFn != nil {
		return m.enableUserTOTPWithRecoveryCodesFn(ctx, userID, secret, codeHashes)
	}
	return nil
}

func (m *mockAccountStore) GetUserTOTP(ctx context.Context, userID int) (string, bool, int64, error) {
	if m.getUserTOTPFn != nil {
		return m.getUserTOTPFn(ctx, userID)
	}
	return "", false, -1, nil
}

func (m *mockAccountStore) DisableUserTOTP(ctx context.Context, userID int) error {
	if m.disableUserTOTPFn != nil {
		return m.disableUserTOTPFn(ctx, userID)
	}
	return nil
}

func (m *mockAccountStore) ReplaceRecoveryCodes(ctx context.Context, userID int, codeHashes []string) error {
	if m.replaceRecoveryCodesFn != nil {
		return m.replaceRecoveryCodesFn(ctx, userID, codeHashes)
	}
	return nil
}

func (m *mockAccountStore) SaveProduct(ctx context.Context, userID, productID int) error {
	if m.saveProductFn != nil {
		return m.saveProductFn(ctx, userID, productID)
	}
	return nil
}

func (m *mockAccountStore) UnsaveProduct(ctx context.Context, userID, productID int) error {
	if m.unsaveProductFn != nil {
		return m.unsaveProductFn(ctx, userID, productID)
	}
	return nil
}

func (m *mockAccountStore) IsProductSaved(ctx context.Context, userID, productID int) (bool, error) {
	if m.isProductSavedFn != nil {
		return m.isProductSavedFn(ctx, userID, productID)
	}
	return false, nil
}

func (m *mockAccountStore) ListSavedProducts(ctx context.Context, userID int) ([]db.Product, error) {
	if m.listSavedProductsFn != nil {
		return m.listSavedProductsFn(ctx, userID)
	}
	return nil, nil
}

func TestUpdateProfile(t *testing.T) {
	ctx := context.Background()

	t.Run("updates trimmed username and lowercase email while preserving role and password", func(t *testing.T) {
		var (
			savedUserID            int
			savedUsername          string
			savedEmail             string
			clearEmailVerification bool
			profileUpdateCalled    bool
		)
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{
					ID:              id,
					Username:        "old_name",
					Email:           "old@example.com",
					PasswordHash:    "hash123",
					Role:            "user",
					EmailVerifiedAt: sql.NullTime{Time: time.Now(), Valid: true},
					PendingEmail:    sql.NullString{String: "pending@example.com", Valid: true},
				}, nil
			},
			updateUserProfileFn: func(ctx context.Context, userID int, username, email string, clearVerification bool) error {
				profileUpdateCalled = true
				savedUserID = userID
				savedUsername = username
				savedEmail = email
				clearEmailVerification = clearVerification
				return nil
			},
		})
		profile, err := svc.UpdateProfile(ctx, 7, " new_name ", " NEW@Example.com ")
		if err != nil {
			t.Fatalf("UpdateProfile: %v", err)
		}
		if profile.Username != "new_name" || profile.Email != "new@example.com" || profile.Role != "user" {
			t.Fatalf("unexpected profile: %+v", profile)
		}
		if !profileUpdateCalled || savedUserID != 7 || savedUsername != "new_name" || savedEmail != "new@example.com" || !clearEmailVerification {
			t.Fatalf("unexpected profile update args: user=%d username=%q email=%q clear=%v", savedUserID, savedUsername, savedEmail, clearEmailVerification)
		}
		if profile.EmailVerified {
			t.Fatal("changing the email should clear the verified flag in the returned profile")
		}
	})

	t.Run("rejects invalid username or email before hitting store", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				t.Fatal("store should not be called on invalid input")
				return nil, nil
			},
		})
		if _, err := svc.UpdateProfile(ctx, 7, "x", "ok@example.com"); !errors.Is(err, ErrInvalidProfile) {
			t.Fatalf("expected ErrInvalidProfile for short username, got %v", err)
		}
		if _, err := svc.UpdateProfile(ctx, 7, "valid_name", "not-an-email"); !errors.Is(err, ErrInvalidProfile) {
			t.Fatalf("expected ErrInvalidProfile for bad email, got %v", err)
		}
	})

	t.Run("preserves verification state for a case-only email change", func(t *testing.T) {
		var clearEmailVerification bool
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{
					ID:              id,
					Username:        "old_name",
					Email:           "old@example.com",
					Role:            "user",
					EmailVerifiedAt: sql.NullTime{Time: time.Now(), Valid: true},
					PendingEmail:    sql.NullString{String: "pending@example.com", Valid: true},
				}, nil
			},
			updateUserProfileFn: func(ctx context.Context, userID int, username, email string, clear bool) error {
				clearEmailVerification = clear
				return nil
			},
		})
		profile, err := svc.UpdateProfile(ctx, 7, "new_name", "OLD@Example.com")
		if err != nil {
			t.Fatalf("UpdateProfile: %v", err)
		}
		if clearEmailVerification {
			t.Fatal("case-only email change must not clear verification")
		}
		if !profile.EmailVerified || profile.PendingEmail != "pending@example.com" {
			t.Fatalf("verification state changed for case-only update: %+v", profile)
		}
	})

	t.Run("maps unique constraint error to ErrProfileConflict", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, Username: "old_name", Email: "old@example.com", Role: "user"}, nil
			},
			updateUserProfileFn: func(context.Context, int, string, string, bool) error {
				return db.ErrUniqueConstraint
			},
		})
		if _, err := svc.UpdateProfile(ctx, 7, "taken_name", "old@example.com"); !errors.Is(err, ErrProfileConflict) {
			t.Fatalf("expected ErrProfileConflict, got %v", err)
		}
	})
}

func TestCancelOrder(t *testing.T) {
	ctx := context.Background()

	t.Run("invalid IDs return ErrOrderNotFound without touching store", func(t *testing.T) {
		svc := New(&mockAccountStore{
			cancelOrderByCustomerFn: func(ctx context.Context, userID, orderID int) error {
				t.Fatal("store should not be called for invalid IDs")
				return nil
			},
		})

		if err := svc.CancelOrder(ctx, 0, 10); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("expected ErrOrderNotFound, got %v", err)
		}
		if err := svc.CancelOrder(ctx, 5, 0); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("expected ErrOrderNotFound, got %v", err)
		}
		if err := svc.CancelOrder(ctx, -1, -2); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("expected ErrOrderNotFound, got %v", err)
		}
	})

	t.Run("translates db error types", func(t *testing.T) {
		svcNotFound := New(&mockAccountStore{
			cancelOrderByCustomerFn: func(ctx context.Context, userID, orderID int) error {
				return db.ErrOrderNotFound
			},
		})
		if err := svcNotFound.CancelOrder(ctx, 1, 2); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("expected ErrOrderNotFound, got %v", err)
		}

		svcNotCancellable := New(&mockAccountStore{
			cancelOrderByCustomerFn: func(ctx context.Context, userID, orderID int) error {
				return db.ErrOrderNotCancellable
			},
		})
		if err := svcNotCancellable.CancelOrder(ctx, 1, 2); !errors.Is(err, ErrOrderNotCancellable) {
			t.Fatalf("expected ErrOrderNotCancellable, got %v", err)
		}

		customErr := errors.New("db disconnect")
		svcCustom := New(&mockAccountStore{
			cancelOrderByCustomerFn: func(ctx context.Context, userID, orderID int) error {
				return customErr
			},
		})
		if err := svcCustom.CancelOrder(ctx, 1, 2); !errors.Is(err, customErr) {
			t.Fatalf("expected customErr, got %v", err)
		}
	})

	t.Run("success", func(t *testing.T) {
		var calledUser, calledOrder int
		svc := New(&mockAccountStore{
			cancelOrderByCustomerFn: func(ctx context.Context, userID, orderID int) error {
				calledUser = userID
				calledOrder = orderID
				return nil
			},
		})

		if err := svc.CancelOrder(ctx, 42, 99); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calledUser != 42 || calledOrder != 99 {
			t.Fatalf("called with %d, %d; want 42, 99", calledUser, calledOrder)
		}
	})
}

func TestOrderForUser(t *testing.T) {
	ctx := context.Background()

	t.Run("returns nil on nil store result or error", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getOrderForUserFn: func(ctx context.Context, userID, orderID int) (*db.Order, error) {
				return nil, nil
			},
		})
		order, err := svc.OrderForUser(ctx, 1, 10)
		if err != nil || order != nil {
			t.Fatalf("expected nil, nil; got %v, %v", order, err)
		}

		boomErr := errors.New("query failed")
		svcErr := New(&mockAccountStore{
			getOrderForUserFn: func(ctx context.Context, userID, orderID int) (*db.Order, error) {
				return nil, boomErr
			},
		})
		order, err = svcErr.OrderForUser(ctx, 1, 10)
		if !errors.Is(err, boomErr) || order != nil {
			t.Fatalf("expected boomErr, got %v, %v", order, err)
		}
	})

	t.Run("maps fields, cancellable state and items correctly", func(t *testing.T) {
		now := time.Now()
		svc := New(&mockAccountStore{
			getOrderForUserFn: func(ctx context.Context, userID, orderID int) (*db.Order, error) {
				return &db.Order{
					ID:              orderID,
					UserID:          userID,
					Currency:        "KES",
					Status:          db.OrderStatusPending,
					PartnerStatus:   "new",
					DeliveryStatus:  "unassigned",
					DeliveryNotice:  "Ring bell",
					DeliveryAddress: "123 Elm St",
					Subtotal:        money.Cents(1000),
					DiscountCode:    "SAVE100",
					DiscountAmount:  money.Cents(100),
					ShippingFee:     money.Cents(200),
					TaxAmount:       money.Cents(160),
					TotalAmount:     money.Cents(1360),
					CreatedAt:       now,
					UpdatedAt:       now,
					PaymentMethod:   "cod",
					PaymentStatus:   "pending",
					Items: []db.OrderItem{
						{
							ProductID:   7,
							ProductName: "Test Widget",
							Quantity:    2,
							UnitPrice:   money.Cents(500),
							LineTotal:   money.Cents(1000),
						},
					},
				}, nil
			},
		})

		order, err := svc.OrderForUser(ctx, 10, 20)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if order == nil {
			t.Fatal("expected order, got nil")
		}
		if order.ID != 20 || order.Currency != "KES" || order.TotalAmount != money.Cents(1360) {
			t.Fatalf("order mapped incorrectly: %+v", order)
		}
		if order.DiscountCode != "SAVE100" || order.DiscountAmount != money.Cents(100) {
			t.Fatalf("discount mapped incorrectly: %+v", order)
		}
		if !order.Cancellable {
			t.Fatal("pending new order without captured payment should be cancellable")
		}
		if len(order.Items) != 1 || order.Items[0].ProductName != "Test Widget" {
			t.Fatalf("items mapped incorrectly: %+v", order.Items)
		}
	})
}

func TestOrdersForUserPage(t *testing.T) {
	ctx := context.Background()

	t.Run("calculates offset and maps items", func(t *testing.T) {
		var capturedLimit, capturedOffset int
		svc := New(&mockAccountStore{
			listOrdersByUserPageFn: func(ctx context.Context, userID, limit, offset int) ([]db.Order, int, error) {
				capturedLimit = limit
				capturedOffset = offset
				return []db.Order{
					{
						ID:             101,
						Status:         db.OrderStatusProcessing,
						PartnerStatus:  "accepted",
						PaymentStatus:  db.PaymentStatusCaptured,
						DiscountCode:   "SAVE50",
						DiscountAmount: money.Cents(50),
					},
				}, 15, nil
			},
		})

		orders, total, err := svc.OrdersForUserPage(ctx, 5, 3, 5) // page 3, limit 5 -> offset 10
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if total != 15 {
			t.Fatalf("expected total 15, got %d", total)
		}
		if capturedLimit != 5 || capturedOffset != 10 {
			t.Fatalf("expected limit 5 offset 10, got limit %d offset %d", capturedLimit, capturedOffset)
		}
		if len(orders) != 1 {
			t.Fatalf("expected 1 order, got %d", len(orders))
		}
		if orders[0].Cancellable {
			t.Fatal("accepted order with captured payment must not be cancellable")
		}
		if orders[0].DiscountCode != "SAVE50" || orders[0].DiscountAmount != money.Cents(50) {
			t.Fatalf("discount mapped incorrectly: %+v", orders[0])
		}
	})

	t.Run("propagates error", func(t *testing.T) {
		errBoom := errors.New("timeout")
		svc := New(&mockAccountStore{
			listOrdersByUserPageFn: func(ctx context.Context, userID, limit, offset int) ([]db.Order, int, error) {
				return nil, 0, errBoom
			},
		})

		_, _, err := svc.OrdersForUserPage(ctx, 1, 1, 10)
		if !errors.Is(err, errBoom) {
			t.Fatalf("expected errBoom, got %v", err)
		}
	})
}

func TestGetProfile(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	t.Run("maps verification and TOTP state", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{
					ID:              id,
					Username:        "alice",
					Email:           "alice@example.com",
					Role:            db.RoleUser,
					EmailVerifiedAt: sql.NullTime{Time: now, Valid: true},
					PendingEmail:    sql.NullString{String: "new@example.com", Valid: true},
					TOTPEnabledAt:   sql.NullTime{Time: now, Valid: true},
				}, nil
			},
		})

		profile, err := svc.GetProfile(ctx, 7)
		if err != nil {
			t.Fatalf("GetProfile: %v", err)
		}
		if profile.ID != 7 || profile.Username != "alice" || profile.Email != "alice@example.com" || profile.Role != db.RoleUser {
			t.Fatalf("unexpected profile: %+v", profile)
		}
		if !profile.EmailVerified || profile.PendingEmail != "new@example.com" || !profile.TOTPEnabled {
			t.Fatalf("identity flags mapped incorrectly: %+v", profile)
		}
	})

	t.Run("missing user returns ErrUserNotFound", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, nil
			},
		})
		if _, err := svc.GetProfile(ctx, 7); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
		if _, err := svc.GetProfile(ctx, 0); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound for invalid ID, got %v", err)
		}
	})
}

func TestRequestEmailVerification(t *testing.T) {
	ctx := context.Background()

	t.Run("stores a hash and marks changed addresses as pending", func(t *testing.T) {
		var (
			capturedUserID  int
			capturedEmail   string
			capturedHash    string
			capturedExpiry  time.Time
			capturedPending bool
		)
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, Email: "old@example.com"}, nil
			},
			createEmailVerificationTokenFn: func(ctx context.Context, userID int, email, tokenHash string, expiresAt time.Time, setPending bool) error {
				capturedUserID = userID
				capturedEmail = email
				capturedHash = tokenHash
				capturedExpiry = expiresAt
				capturedPending = setPending
				return nil
			},
		})

		before := time.Now().UTC()
		rawToken, expiresAt, err := svc.RequestEmailVerification(ctx, 12, " New@Example.com ")
		if err != nil {
			t.Fatalf("RequestEmailVerification: %v", err)
		}
		if len(rawToken) != 64 {
			t.Fatalf("raw token length = %d, want 64", len(rawToken))
		}
		if _, err := hex.DecodeString(rawToken); err != nil {
			t.Fatalf("raw token is not hex: %v", err)
		}
		sum := sha256.Sum256([]byte(rawToken))
		if capturedHash != hex.EncodeToString(sum[:]) {
			t.Fatalf("stored hash = %q, want SHA-256 of raw token", capturedHash)
		}
		if capturedUserID != 12 || capturedEmail != "new@example.com" || !capturedPending {
			t.Fatalf("token stored with user=%d email=%q pending=%v", capturedUserID, capturedEmail, capturedPending)
		}
		if !expiresAt.Equal(capturedExpiry) {
			t.Fatalf("returned expiry %v != stored expiry %v", expiresAt, capturedExpiry)
		}
		if expiresAt.Location() != time.UTC {
			t.Fatalf("expiry location = %v, want UTC", expiresAt.Location())
		}
		if expiresAt.Sub(before) < 23*time.Hour {
			t.Fatalf("expiry %v is too soon", expiresAt)
		}
	})

	t.Run("verifying the current address does not set pending email", func(t *testing.T) {
		var pending bool
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, Email: "alice@example.com"}, nil
			},
			createEmailVerificationTokenFn: func(ctx context.Context, userID int, email, tokenHash string, expiresAt time.Time, setPending bool) error {
				pending = setPending
				return nil
			},
		})

		if _, _, err := svc.RequestEmailVerification(ctx, 12, " ALICE@example.com "); err != nil {
			t.Fatalf("RequestEmailVerification: %v", err)
		}
		if pending {
			t.Fatal("current address should not be stored as a pending change")
		}
	})

	t.Run("rejects invalid email before hitting store", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				t.Fatal("store should not be called for invalid email")
				return nil, nil
			},
		})
		if _, _, err := svc.RequestEmailVerification(ctx, 12, "not-an-email"); !errors.Is(err, ErrInvalidProfile) {
			t.Fatalf("expected ErrInvalidProfile, got %v", err)
		}
	})

	t.Run("returns user lookup errors and missing users", func(t *testing.T) {
		boom := errors.New("lookup failed")
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, boom
			},
		})
		if _, _, err := svc.RequestEmailVerification(ctx, 12, "alice@example.com"); !errors.Is(err, boom) {
			t.Fatalf("expected lookup error, got %v", err)
		}

		missing := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, nil
			},
		})
		if _, _, err := missing.RequestEmailVerification(ctx, 12, "alice@example.com"); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})
}

func TestConfirmEmailVerification(t *testing.T) {
	ctx := context.Background()

	t.Run("hashes the raw token and returns the verified identity", func(t *testing.T) {
		var capturedHash string
		svc := New(&mockAccountStore{
			consumeEmailVerificationTokenFn: func(ctx context.Context, tokenHash string, now time.Time) (int, string, error) {
				capturedHash = tokenHash
				return 42, "verified@example.com", nil
			},
		})

		userID, email, err := svc.ConfirmEmailVerification(ctx, "raw-token")
		if err != nil {
			t.Fatalf("ConfirmEmailVerification: %v", err)
		}
		sum := sha256.Sum256([]byte("raw-token"))
		if capturedHash != hex.EncodeToString(sum[:]) {
			t.Fatalf("consumed hash = %q, want SHA-256 of raw token", capturedHash)
		}
		if userID != 42 || email != "verified@example.com" {
			t.Fatalf("ConfirmEmailVerification = (%d, %q), want (42, verified@example.com)", userID, email)
		}
	})

	t.Run("unknown or expired token returns zero values", func(t *testing.T) {
		svc := New(&mockAccountStore{
			consumeEmailVerificationTokenFn: func(ctx context.Context, tokenHash string, now time.Time) (int, string, error) {
				return 0, "", nil
			},
		})
		userID, email, err := svc.ConfirmEmailVerification(ctx, "invalid-token")
		if err != nil || userID != 0 || email != "" {
			t.Fatalf("ConfirmEmailVerification = (%d, %q, %v), want zero values", userID, email, err)
		}
	})

	t.Run("propagates store errors", func(t *testing.T) {
		boom := errors.New("consume failed")
		svc := New(&mockAccountStore{
			consumeEmailVerificationTokenFn: func(ctx context.Context, tokenHash string, now time.Time) (int, string, error) {
				return 0, "", boom
			},
		})
		if _, _, err := svc.ConfirmEmailVerification(ctx, "raw-token"); !errors.Is(err, boom) {
			t.Fatalf("expected store error, got %v", err)
		}
	})
}

func TestBeginTOTPSetup(t *testing.T) {
	ctx := context.Background()

	t.Run("stores a pending secret and builds the provisioning URI", func(t *testing.T) {
		var (
			capturedSecret  string
			capturedEnabled bool
			capturedUserID  int
		)
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, Username: "alice"}, nil
			},
			setUserTOTPFn: func(ctx context.Context, userID int, secret string, enabled bool) error {
				capturedUserID = userID
				capturedSecret = secret
				capturedEnabled = enabled
				return nil
			},
		})

		secret, uri, err := svc.BeginTOTPSetup(ctx, 9, "Sokomoko")
		if err != nil {
			t.Fatalf("BeginTOTPSetup: %v", err)
		}
		if secret == "" || capturedSecret != secret {
			t.Fatalf("secret = %q, stored = %q", secret, capturedSecret)
		}
		if capturedUserID != 9 || capturedEnabled {
			t.Fatalf("SetUserTOTP called with user=%d enabled=%v", capturedUserID, capturedEnabled)
		}
		if want := auth.TOTPKeyURI("Sokomoko", "alice", secret); uri != want {
			t.Fatalf("uri = %q, want %q", uri, want)
		}
	})

	t.Run("does not store a secret for a missing user", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, nil
			},
			setUserTOTPFn: func(ctx context.Context, userID int, secret string, enabled bool) error {
				t.Fatal("SetUserTOTP should not be called for a missing user")
				return nil
			},
		})
		if _, _, err := svc.BeginTOTPSetup(ctx, 9, "Sokomoko"); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})

	t.Run("refuses to reconfigure an already enabled account", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, Username: "alice", TOTPEnabledAt: sql.NullTime{Time: time.Now(), Valid: true}}, nil
			},
			setUserTOTPFn: func(ctx context.Context, userID int, secret string, enabled bool) error {
				t.Fatal("SetUserTOTP must not be called for an already enabled account")
				return nil
			},
		})
		if _, _, err := svc.BeginTOTPSetup(ctx, 9, "Sokomoko"); !errors.Is(err, ErrTOTPAlreadyEnabled) {
			t.Fatalf("expected ErrTOTPAlreadyEnabled, got %v", err)
		}
	})
}

func TestConfirmTOTPSetup(t *testing.T) {
	ctx := context.Background()
	const secret = "JBSWY3DPEHPK3PXP"
	now := time.Now().UTC()
	code, err := auth.GenerateTOTPCode(secret, now)
	if err != nil {
		t.Fatalf("GenerateTOTPCode: %v", err)
	}

	t.Run("enables TOTP and stores hashed recovery codes", func(t *testing.T) {
		var (
			enabledSecret string
			storedHashes  []string
		)
		svc := New(&mockAccountStore{
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return secret, false, -1, nil
			},
			enableUserTOTPWithRecoveryCodesFn: func(ctx context.Context, userID int, gotSecret string, codeHashes []string) error {
				enabledSecret = gotSecret
				storedHashes = append([]string(nil), codeHashes...)
				return nil
			},
		})

		codes, err := svc.ConfirmTOTPSetup(ctx, 9, code)
		if err != nil {
			t.Fatalf("ConfirmTOTPSetup: %v", err)
		}
		if enabledSecret != secret {
			t.Fatalf("EnableUserTOTPWithRecoveryCodes called with secret=%q", enabledSecret)
		}
		if len(codes) != 8 {
			t.Fatalf("recovery code count = %d, want 8", len(codes))
		}
		if len(storedHashes) != 8 {
			t.Fatalf("stored hash count = %d, want 8", len(storedHashes))
		}
		seen := make(map[string]bool, len(codes))
		for i, recoveryCode := range codes {
			if recoveryCode == "" || seen[recoveryCode] {
				t.Fatalf("invalid or duplicate recovery code %q", recoveryCode)
			}
			seen[recoveryCode] = true
			if want := auth.HashRecoveryCode(recoveryCode); storedHashes[i] != want {
				t.Fatalf("stored hash %q, want %q", storedHashes[i], want)
			}
		}
	})

	t.Run("rejects an invalid TOTP code without enabling", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return secret, false, -1, nil
			},
			enableUserTOTPWithRecoveryCodesFn: func(ctx context.Context, userID int, gotSecret string, codeHashes []string) error {
				t.Fatal("EnableUserTOTPWithRecoveryCodes should not be called for an invalid code")
				return nil
			},
		})
		if _, err := svc.ConfirmTOTPSetup(ctx, 9, "not-a-code"); !errors.Is(err, ErrInvalidTOTPCode) {
			t.Fatalf("expected ErrInvalidTOTPCode, got %v", err)
		}
	})

	t.Run("propagates store errors", func(t *testing.T) {
		boom := errors.New("load TOTP failed")
		svc := New(&mockAccountStore{
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return "", false, -1, boom
			},
		})
		if _, err := svc.ConfirmTOTPSetup(ctx, 9, code); !errors.Is(err, boom) {
			t.Fatalf("expected load error, got %v", err)
		}

		enableErr := errors.New("enable failed")
		svc = New(&mockAccountStore{
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return secret, false, -1, nil
			},
			enableUserTOTPWithRecoveryCodesFn: func(ctx context.Context, userID int, gotSecret string, codeHashes []string) error {
				return enableErr
			},
		})
		if _, err := svc.ConfirmTOTPSetup(ctx, 9, code); !errors.Is(err, enableErr) {
			t.Fatalf("expected enable error, got %v", err)
		}
	})
}

func TestDisableTOTP(t *testing.T) {
	ctx := context.Background()

	t.Run("disables TOTP for the user", func(t *testing.T) {
		var calledUserID int
		svc := New(&mockAccountStore{
			disableUserTOTPFn: func(ctx context.Context, userID int) error {
				calledUserID = userID
				return nil
			},
		})
		if err := svc.DisableTOTP(ctx, 21); err != nil {
			t.Fatalf("DisableTOTP: %v", err)
		}
		if calledUserID != 21 {
			t.Fatalf("DisableUserTOTP called with %d, want 21", calledUserID)
		}
	})

	t.Run("propagates store errors", func(t *testing.T) {
		boom := errors.New("disable failed")
		svc := New(&mockAccountStore{
			disableUserTOTPFn: func(ctx context.Context, userID int) error {
				return boom
			},
		})
		if err := svc.DisableTOTP(ctx, 21); !errors.Is(err, boom) {
			t.Fatalf("expected store error, got %v", err)
		}
	})
}

func testPasswordHash(t *testing.T, password string) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("GenerateFromPassword: %v", err)
	}
	return string(hash)
}

func TestConfirmEmailVerificationForUser(t *testing.T) {
	ctx := context.Background()

	t.Run("binds the token to the expected user", func(t *testing.T) {
		var (
			capturedUserID int
			capturedHash   string
		)
		svc := New(&mockAccountStore{
			consumeEmailVerificationTokenForUserFn: func(ctx context.Context, expectedUserID int, tokenHash string, now time.Time) (int, string, error) {
				capturedUserID = expectedUserID
				capturedHash = tokenHash
				return expectedUserID, "verified@example.com", nil
			},
		})

		userID, email, err := svc.ConfirmEmailVerificationForUser(ctx, 42, "raw-token")
		if err != nil {
			t.Fatalf("ConfirmEmailVerificationForUser: %v", err)
		}
		sum := sha256.Sum256([]byte("raw-token"))
		if capturedHash != hex.EncodeToString(sum[:]) {
			t.Fatalf("consumed hash = %q, want SHA-256 of raw token", capturedHash)
		}
		if capturedUserID != 42 || userID != 42 || email != "verified@example.com" {
			t.Fatalf("ConfirmEmailVerificationForUser = (%d, %q), captured user %d", userID, email, capturedUserID)
		}
	})

	t.Run("mismatched or unknown token returns zero values", func(t *testing.T) {
		svc := New(&mockAccountStore{
			consumeEmailVerificationTokenForUserFn: func(ctx context.Context, expectedUserID int, tokenHash string, now time.Time) (int, string, error) {
				return 0, "", nil
			},
		})
		userID, email, err := svc.ConfirmEmailVerificationForUser(ctx, 42, "other-users-token")
		if err != nil || userID != 0 || email != "" {
			t.Fatalf("ConfirmEmailVerificationForUser = (%d, %q, %v), want zero values", userID, email, err)
		}
	})

	t.Run("propagates store errors", func(t *testing.T) {
		boom := errors.New("consume failed")
		svc := New(&mockAccountStore{
			consumeEmailVerificationTokenForUserFn: func(ctx context.Context, expectedUserID int, tokenHash string, now time.Time) (int, string, error) {
				return 0, "", boom
			},
		})
		if _, _, err := svc.ConfirmEmailVerificationForUser(ctx, 42, "raw-token"); !errors.Is(err, boom) {
			t.Fatalf("expected store error, got %v", err)
		}
	})
}

func TestDisableTOTPWithPassword(t *testing.T) {
	ctx := context.Background()
	const password = "correct horse battery staple"
	hash := testPasswordHash(t, password)

	t.Run("verifies the password and disables TOTP", func(t *testing.T) {
		var calledUserID int
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			disableUserTOTPFn: func(ctx context.Context, userID int) error {
				calledUserID = userID
				return nil
			},
		})

		if err := svc.DisableTOTPWithPassword(ctx, 21, password); err != nil {
			t.Fatalf("DisableTOTPWithPassword: %v", err)
		}
		if calledUserID != 21 {
			t.Fatalf("DisableUserTOTP called with %d, want 21", calledUserID)
		}
	})

	t.Run("rejects a wrong password without disabling", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			disableUserTOTPFn: func(ctx context.Context, userID int) error {
				t.Fatal("DisableUserTOTP should not be called with a wrong password")
				return nil
			},
		})

		if err := svc.DisableTOTPWithPassword(ctx, 21, "wrong-password"); !errors.Is(err, ErrInvalidPassword) {
			t.Fatalf("expected ErrInvalidPassword, got %v", err)
		}
	})

	t.Run("missing user returns ErrUserNotFound", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, nil
			},
		})
		if err := svc.DisableTOTPWithPassword(ctx, 21, password); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})

	t.Run("propagates lookup and disable errors", func(t *testing.T) {
		boom := errors.New("lookup failed")
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, boom
			},
		})
		if err := svc.DisableTOTPWithPassword(ctx, 21, password); !errors.Is(err, boom) {
			t.Fatalf("expected lookup error, got %v", err)
		}

		disableErr := errors.New("disable failed")
		svc = New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			disableUserTOTPFn: func(ctx context.Context, userID int) error {
				return disableErr
			},
		})
		if err := svc.DisableTOTPWithPassword(ctx, 21, password); !errors.Is(err, disableErr) {
			t.Fatalf("expected disable error, got %v", err)
		}
	})
}

func TestRegenerateRecoveryCodes(t *testing.T) {
	ctx := context.Background()
	const password = "correct horse battery staple"
	hash := testPasswordHash(t, password)

	t.Run("replaces recovery codes when TOTP is enabled", func(t *testing.T) {
		var storedHashes []string
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return "JBSWY3DPEHPK3PXP", true, 5, nil
			},
			replaceRecoveryCodesFn: func(ctx context.Context, userID int, codeHashes []string) error {
				storedHashes = append([]string(nil), codeHashes...)
				return nil
			},
		})

		codes, err := svc.RegenerateRecoveryCodes(ctx, 9, password)
		if err != nil {
			t.Fatalf("RegenerateRecoveryCodes: %v", err)
		}
		if len(codes) != 8 || len(storedHashes) != 8 {
			t.Fatalf("codes = %d, stored hashes = %d, want 8 each", len(codes), len(storedHashes))
		}
		seen := make(map[string]bool, len(codes))
		for i, code := range codes {
			if code == "" || seen[code] {
				t.Fatalf("invalid or duplicate recovery code %q", code)
			}
			seen[code] = true
			if want := auth.HashRecoveryCode(code); storedHashes[i] != want {
				t.Fatalf("stored hash %q, want %q", storedHashes[i], want)
			}
		}
	})

	t.Run("rejects a wrong password without touching recovery codes", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				t.Fatal("GetUserTOTP should not be called with a wrong password")
				return "", false, -1, nil
			},
			replaceRecoveryCodesFn: func(ctx context.Context, userID int, codeHashes []string) error {
				t.Fatal("ReplaceRecoveryCodes should not be called with a wrong password")
				return nil
			},
		})

		if _, err := svc.RegenerateRecoveryCodes(ctx, 9, "wrong-password"); !errors.Is(err, ErrInvalidPassword) {
			t.Fatalf("expected ErrInvalidPassword, got %v", err)
		}
	})

	t.Run("returns ErrTOTPNotEnabled when TOTP is disabled", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return "", false, -1, nil
			},
			replaceRecoveryCodesFn: func(ctx context.Context, userID int, codeHashes []string) error {
				t.Fatal("ReplaceRecoveryCodes should not be called when TOTP is disabled")
				return nil
			},
		})

		if _, err := svc.RegenerateRecoveryCodes(ctx, 9, password); !errors.Is(err, ErrTOTPNotEnabled) {
			t.Fatalf("expected ErrTOTPNotEnabled, got %v", err)
		}
	})

	t.Run("missing user returns ErrUserNotFound", func(t *testing.T) {
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, nil
			},
		})
		if _, err := svc.RegenerateRecoveryCodes(ctx, 9, password); !errors.Is(err, ErrUserNotFound) {
			t.Fatalf("expected ErrUserNotFound, got %v", err)
		}
	})

	t.Run("propagates lookup, TOTP and replace errors", func(t *testing.T) {
		boom := errors.New("lookup failed")
		svc := New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return nil, boom
			},
		})
		if _, err := svc.RegenerateRecoveryCodes(ctx, 9, password); !errors.Is(err, boom) {
			t.Fatalf("expected lookup error, got %v", err)
		}

		totpErr := errors.New("totp load failed")
		svc = New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return "", false, -1, totpErr
			},
		})
		if _, err := svc.RegenerateRecoveryCodes(ctx, 9, password); !errors.Is(err, totpErr) {
			t.Fatalf("expected TOTP error, got %v", err)
		}

		replaceErr := errors.New("replace failed")
		svc = New(&mockAccountStore{
			getUserByIDFn: func(ctx context.Context, id int) (*db.User, error) {
				return &db.User{ID: id, PasswordHash: hash}, nil
			},
			getUserTOTPFn: func(ctx context.Context, userID int) (string, bool, int64, error) {
				return "JBSWY3DPEHPK3PXP", true, 5, nil
			},
			replaceRecoveryCodesFn: func(ctx context.Context, userID int, codeHashes []string) error {
				return replaceErr
			},
		})
		if _, err := svc.RegenerateRecoveryCodes(ctx, 9, password); !errors.Is(err, replaceErr) {
			t.Fatalf("expected replace error, got %v", err)
		}
	})
}
