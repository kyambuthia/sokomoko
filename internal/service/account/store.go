package account

import (
	"context"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
)

type store interface {
	GetOrderForUser(context.Context, int, int) (*db.Order, error)
	ListOrdersByUserPage(context.Context, int, int, int) ([]db.Order, int, error)
	CancelOrderByCustomer(ctx context.Context, userID, orderID int) error
	GetUserByID(context.Context, int) (*db.User, error)
	UpdateUserProfile(ctx context.Context, userID int, username, email string, clearEmailVerification bool) error
	CreateEmailVerificationToken(ctx context.Context, userID int, email, tokenHash string, expiresAt time.Time, setPending bool) error
	ConsumeEmailVerificationToken(ctx context.Context, tokenHash string, now time.Time) (userID int, email string, err error)
	ConsumeEmailVerificationTokenForUser(ctx context.Context, expectedUserID int, tokenHash string, now time.Time) (userID int, email string, err error)
	SetUserTOTP(ctx context.Context, userID int, secret string, enabled bool) error
	EnableUserTOTPWithRecoveryCodes(ctx context.Context, userID int, secret string, codeHashes []string) error
	GetUserTOTP(ctx context.Context, userID int) (secret string, enabled bool, lastStep int64, err error)
	DisableUserTOTP(ctx context.Context, userID int) error
	ReplaceRecoveryCodes(ctx context.Context, userID int, codeHashes []string) error
	SaveProduct(ctx context.Context, userID, productID int) error
	UnsaveProduct(ctx context.Context, userID, productID int) error
	IsProductSaved(ctx context.Context, userID, productID int) (bool, error)
	ListSavedProducts(ctx context.Context, userID int) ([]db.Product, error)
}

var _ store = (*db.Store)(nil)
