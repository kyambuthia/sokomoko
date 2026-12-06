// Package account serves a customer's own order history.
package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/auth"
	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/money"
	"golang.org/x/crypto/bcrypt"
)

const (
	emailVerificationTokenBytes = 32
	emailVerificationTokenTTL   = 24 * time.Hour
)

type OrderItem struct {
	ProductID   int
	ProductName string
	Quantity    int
	UnitPrice   money.Cents
	LineTotal   money.Cents
}

type Order struct {
	ID                    int
	Currency              string
	Status                string
	PartnerStatus         string
	DeliveryStatus        string
	DeliveryNotice        string
	DeliveryAddress       string
	Subtotal              money.Cents
	DiscountCode          string
	DiscountAmount        money.Cents
	ShippingFee           money.Cents
	TaxAmount             money.Cents
	TotalAmount           money.Cents
	CreatedAt             time.Time
	UpdatedAt             time.Time
	PaymentMethod         string
	PaymentStatus         string
	PaymentReviewRequired bool
	AwaitingPayment       bool // online payment still outstanding
	Cancellable           bool // the customer may still cancel it
	Items                 []OrderItem
}

var (
	ErrOrderNotFound       = errors.New("order not found")
	ErrOrderNotCancellable = errors.New("order can no longer be cancelled")
	ErrUserNotFound        = errors.New("user not found")
	ErrInvalidProfile      = errors.New("invalid profile")
	ErrProfileConflict     = errors.New("username or email already in use")
	ErrInvalidTOTPCode     = errors.New("invalid TOTP code")
	ErrInvalidPassword     = errors.New("current password is incorrect")
	ErrTOTPNotEnabled      = errors.New("two-factor authentication is not enabled")
	ErrTOTPAlreadyEnabled  = errors.New("two-factor authentication is already enabled")
	usernamePattern        = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{2,31}$`)
)

// ValidationError carries a user-facing profile validation message.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }
func (e *ValidationError) Unwrap() error { return ErrInvalidProfile }

type Profile struct {
	ID            int
	Username      string
	Email         string
	Role          string
	EmailVerified bool
	PendingEmail  string
	TOTPEnabled   bool
}

// GetProfile returns the signed-in user's current account settings.
func (s *Service) GetProfile(ctx context.Context, userID int) (*Profile, error) {
	if userID <= 0 {
		return nil, ErrUserNotFound
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	return profileFromUser(user), nil
}

// UpdateProfile validates and persists a signed-in user's username and email.
func (s *Service) UpdateProfile(ctx context.Context, userID int, username, email string) (*Profile, error) {
	if userID <= 0 {
		return nil, ErrUserNotFound
	}
	cleanUsername := strings.TrimSpace(username)
	cleanEmail := strings.ToLower(strings.TrimSpace(email))
	if !usernamePattern.MatchString(cleanUsername) {
		return nil, &ValidationError{Message: "Username must be 3-32 characters and use letters, numbers, dots, dashes, or underscores"}
	}
	if !isValidEmail(cleanEmail) {
		return nil, &ValidationError{Message: "Enter a valid email address"}
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	clearEmailVerification := !strings.EqualFold(user.Email, cleanEmail)
	user.Username = cleanUsername
	user.Email = cleanEmail
	if err := s.store.UpdateUserProfile(ctx, userID, cleanUsername, cleanEmail, clearEmailVerification); err != nil {
		if errors.Is(err, db.ErrUniqueConstraint) {
			return nil, ErrProfileConflict
		}
		return nil, err
	}
	if clearEmailVerification {
		user.EmailVerifiedAt = sql.NullTime{}
		user.PendingEmail = sql.NullString{}
	}
	return profileFromUser(user), nil
}

func profileFromUser(user *db.User) *Profile {
	return &Profile{
		ID:            user.ID,
		Username:      user.Username,
		Email:         user.Email,
		Role:          user.Role,
		EmailVerified: user.EmailVerifiedAt.Valid,
		PendingEmail:  user.PendingEmail.String,
		TOTPEnabled:   user.TOTPEnabledAt.Valid,
	}
}

// RequestEmailVerification creates a verification token for the user's current
// address or for a pending email change. Only the token hash is persisted.
func (s *Service) RequestEmailVerification(ctx context.Context, userID int, targetEmail string) (rawToken string, expiresAt time.Time, err error) {
	if userID <= 0 {
		return "", time.Time{}, ErrUserNotFound
	}
	cleanEmail := strings.ToLower(strings.TrimSpace(targetEmail))
	if !isValidEmail(cleanEmail) {
		return "", time.Time{}, &ValidationError{Message: "Enter a valid email address"}
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return "", time.Time{}, err
	}
	if user == nil {
		return "", time.Time{}, ErrUserNotFound
	}

	token := make([]byte, emailVerificationTokenBytes)
	if _, err := rand.Read(token); err != nil {
		return "", time.Time{}, err
	}
	rawToken = hex.EncodeToString(token)
	expiresAt = time.Now().UTC().Add(emailVerificationTokenTTL)
	if err := s.store.CreateEmailVerificationToken(ctx, userID, cleanEmail, hashToken(rawToken), expiresAt, cleanEmail != user.Email); err != nil {
		return "", time.Time{}, err
	}
	return rawToken, expiresAt, nil
}

// ConfirmEmailVerification consumes a verification token and applies its email.
// Unknown, expired, or already-consumed tokens return zero values and no error.
func (s *Service) ConfirmEmailVerification(ctx context.Context, rawToken string) (userID int, verifiedEmail string, err error) {
	return s.store.ConsumeEmailVerificationToken(ctx, hashToken(rawToken), time.Now().UTC())
}

// ConfirmEmailVerificationForUser consumes a verification token only when it
// belongs to expectedUserID, preventing cross-account token redemption. Unknown,
// expired, already-consumed, or mismatched tokens return zero values and no
// error.
func (s *Service) ConfirmEmailVerificationForUser(ctx context.Context, expectedUserID int, rawToken string) (int, string, error) {
	return s.store.ConsumeEmailVerificationTokenForUser(ctx, expectedUserID, hashToken(rawToken), time.Now().UTC())
}

// BeginTOTPSetup stores a pending TOTP secret and returns it with a provisioning
// URI. The secret is not enabled until the first code is confirmed.
func (s *Service) BeginTOTPSetup(ctx context.Context, userID int, issuer string) (secret string, otpauthURI string, err error) {
	if userID <= 0 {
		return "", "", ErrUserNotFound
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return "", "", err
	}
	if user == nil {
		return "", "", ErrUserNotFound
	}
	if user.TOTPEnabledAt.Valid {
		return "", "", ErrTOTPAlreadyEnabled
	}
	secret, err = auth.GenerateTOTPSecret()
	if err != nil {
		return "", "", err
	}
	if err := s.store.SetUserTOTP(ctx, userID, secret, false); err != nil {
		return "", "", err
	}
	return secret, auth.TOTPKeyURI(issuer, user.Username, secret), nil
}

// ConfirmTOTPSetup verifies the pending secret, enables TOTP, and replaces the
// user's recovery codes with a fresh set.
func (s *Service) ConfirmTOTPSetup(ctx context.Context, userID int, code string) (recoveryCodes []string, err error) {
	secret, _, _, err := s.store.GetUserTOTP(ctx, userID)
	if err != nil {
		return nil, err
	}
	if _, ok := auth.VerifyTOTPCode(secret, code, time.Now().UTC(), -1); !ok {
		return nil, ErrInvalidTOTPCode
	}
	plain, hashes, err := auth.GenerateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	if err := s.store.EnableUserTOTPWithRecoveryCodes(ctx, userID, secret, hashes); err != nil {
		return nil, err
	}
	return plain, nil
}

// DisableTOTP removes the user's TOTP secret and recovery codes.
func (s *Service) DisableTOTP(ctx context.Context, userID int) error {
	return s.store.DisableUserTOTP(ctx, userID)
}

// DisableTOTPWithPassword removes the user's TOTP secret and recovery codes
// after re-verifying their current password.
func (s *Service) DisableTOTPWithPassword(ctx context.Context, userID int, currentPassword string) error {
	if userID <= 0 {
		return ErrUserNotFound
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user == nil {
		return ErrUserNotFound
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(currentPassword)) != nil {
		return ErrInvalidPassword
	}
	return s.store.DisableUserTOTP(ctx, userID)
}

// RegenerateRecoveryCodes replaces the user's recovery codes with a fresh set
// of eight codes after re-verifying their current password. TOTP must already
// be enabled.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID int, currentPassword string) ([]string, error) {
	if userID <= 0 {
		return nil, ErrUserNotFound
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(currentPassword)) != nil {
		return nil, ErrInvalidPassword
	}
	_, enabled, _, err := s.store.GetUserTOTP(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrTOTPNotEnabled
	}
	plain, hashes, err := auth.GenerateRecoveryCodes(8)
	if err != nil {
		return nil, err
	}
	if err := s.store.ReplaceRecoveryCodes(ctx, userID, hashes); err != nil {
		return nil, err
	}
	return plain, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func isValidEmail(email string) bool {
	if email == "" || len(email) > 254 {
		return false
	}
	parsed, err := mail.ParseAddress(email)
	if err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(parsed.Address), email)
}

// CancelOrder cancels one of the user's orders before the vendor accepts it
// and before any payment is captured.
func (s *Service) CancelOrder(ctx context.Context, userID, orderID int) error {
	if userID <= 0 || orderID <= 0 {
		return ErrOrderNotFound
	}
	err := s.store.CancelOrderByCustomer(ctx, userID, orderID)
	switch {
	case errors.Is(err, db.ErrOrderNotFound):
		return ErrOrderNotFound
	case errors.Is(err, db.ErrOrderNotCancellable):
		return ErrOrderNotCancellable
	}
	return err
}

type Service struct {
	store store
}

func New(store store) *Service {
	return &Service{store: store}
}

func (s *Service) OrdersForUserPage(ctx context.Context, userID, page, limit int) ([]Order, int, error) {
	orders, total, err := s.store.ListOrdersByUserPage(ctx, userID, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, err
	}
	mapped := make([]Order, 0, len(orders))
	for _, order := range orders {
		mapped = append(mapped, mapOrder(order))
	}
	return mapped, total, nil
}

// OrderForUser returns one of the user's orders, or nil when it is not theirs.
func (s *Service) OrderForUser(ctx context.Context, userID, orderID int) (*Order, error) {
	order, err := s.store.GetOrderForUser(ctx, userID, orderID)
	if err != nil || order == nil {
		return nil, err
	}
	mapped := mapOrder(*order)
	return &mapped, nil
}

func mapOrder(order db.Order) Order {
	items := make([]OrderItem, 0, len(order.Items))
	for _, item := range order.Items {
		items = append(items, OrderItem{
			ProductID:   item.ProductID,
			ProductName: item.ProductName,
			Quantity:    item.Quantity,
			UnitPrice:   item.UnitPrice,
			LineTotal:   item.LineTotal,
		})
	}
	return Order{
		ID:                    order.ID,
		Currency:              order.Currency,
		Status:                order.Status,
		PartnerStatus:         order.PartnerStatus,
		DeliveryStatus:        order.DeliveryStatus,
		DeliveryNotice:        order.DeliveryNotice,
		DeliveryAddress:       order.DeliveryAddress,
		Subtotal:              order.Subtotal,
		DiscountCode:          order.DiscountCode,
		DiscountAmount:        order.DiscountAmount,
		ShippingFee:           order.ShippingFee,
		TaxAmount:             order.TaxAmount,
		TotalAmount:           order.TotalAmount,
		CreatedAt:             order.CreatedAt,
		UpdatedAt:             order.UpdatedAt,
		PaymentMethod:         order.PaymentMethod,
		PaymentStatus:         order.PaymentStatus,
		PaymentReviewRequired: order.PaymentReviewRequired,
		AwaitingPayment:       order.AwaitingPayment(),
		Cancellable: order.Status == db.OrderStatusPending && order.PartnerStatus == "new" &&
			order.PaymentStatus != db.PaymentStatusCaptured && order.PaymentStatus != db.PaymentStatusRefunded,
		Items: items,
	}
}
