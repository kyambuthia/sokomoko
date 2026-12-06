package db

import (
	"database/sql"
	"time"

	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
)

const (
	RolePartner = domain.RolePartner
	RoleUser    = domain.RoleUser
	RoleStaff   = domain.RoleStaff
	RoleAdmin   = domain.RoleAdmin
	RoleCourier = domain.RoleCourier
)

// User represents an account in the system. Passwords are bcrypt hashes; the
// bcrypt format embeds its own salt.
type User struct {
	ID              int
	Username        string
	Email           string
	PasswordHash    string
	Role            string
	EmailVerifiedAt sql.NullTime
	PendingEmail    sql.NullString
	TOTPEnabledAt   sql.NullTime
	CreatedAt       time.Time
	UpdatedAt       time.Time
	DeletedAt       sql.NullTime
}

type Partner = domain.Partner

type Category struct {
	ID          int
	Name        string
	Slug        string
	Description string
	ParentID    sql.NullInt64
	CreatedAt   time.Time
	UpdatedAt   time.Time
	DeletedAt   sql.NullTime
}

// Product is a catalog listing. StockQuantity is the currently available
// quantity derived from inventory (on hand minus reserved and allocated).
type Product struct {
	ID            int
	Name          string
	Slug          string
	Description   string
	Price         money.Cents
	Currency      string
	StockQuantity int
	Category      string
	CategoryID    sql.NullInt64
	PartnerID     sql.NullInt64
	PartnerName   string
	PartnerSlug   string
	Images        []ProductImage
	VideoURL      string
	Video         *ProductVideo
	CreatedAt     time.Time
	UpdatedAt     time.Time

	// RemoveUploadedImages asks UpdateProduct to delete the blob-backed primary
	// image in the same transaction. Gallery images stay. This is not a stored
	// column. A new image that carries bytes takes precedence and replaces the
	// primary upload.
	RemoveUploadedImages bool
	// RemoveUploadedVideo asks UpdateProduct to delete the stored product video.
	RemoveUploadedVideo bool
}

// PrimaryImage returns the raw URL of the first image, or "" when none exist.
func (p Product) PrimaryImage() string {
	if len(p.Images) == 0 {
		return ""
	}
	return p.Images[0].URL
}

const MaxProductImageBytes = 256 * 1024

const MaxProductVideoBytes = 10 * 1024 * 1024

type ProductImage = domain.ProductImage

type ProductVideo = domain.ProductVideo

type Warehouse struct {
	ID        int
	Name      string
	Slug      string
	IsDefault bool
}

type InventoryStock struct {
	ProductID         int
	WarehouseID       int
	OnHandQuantity    int
	ReservedQuantity  int
	AllocatedQuantity int
	AvailableQuantity int
	UpdatedAt         time.Time
}

const (
	StockReservationStatusActive    = "active"
	StockReservationStatusReleased  = "released"
	StockReservationStatusExpired   = "expired"
	StockReservationStatusConverted = "converted"
)

type StockReservation struct {
	ID             int
	ProductID      int
	WarehouseID    int
	UserID         int
	ReservationKey string
	Quantity       int
	Status         string
	ExpiresAt      time.Time
	ReleasedAt     sql.NullTime
	CreatedAt      time.Time
}

type StockMovement struct {
	ID            int
	ProductID     int
	WarehouseID   int
	MovementType  string
	QuantityDelta int
	Reference     string
	CreatedAt     time.Time
}

type Session = domain.Session

type PasswordResetToken struct {
	ID        int
	TokenHash string
	UserID    int
	ExpiresAt time.Time
	UsedAt    sql.NullTime
	CreatedAt time.Time
}

type (
	StoreSettings = domain.StoreSettings
	CartItem      = domain.CartItem
)

type OrderItem struct {
	ProductID   int
	PartnerID   sql.NullInt64
	ProductName string
	Quantity    int
	UnitPrice   money.Cents
	LineTotal   money.Cents
}

const (
	OrderStatusPending    = domain.OrderStatusPending
	OrderStatusProcessing = domain.OrderStatusProcessing
	OrderStatusShipped    = domain.OrderStatusShipped
	OrderStatusDelivered  = domain.OrderStatusDelivered
	OrderStatusCancelled  = domain.OrderStatusCancelled
)

// Order is the shared order projection used by customer, partner, and admin
// views.
type Order struct {
	ID                    int
	UserID                int
	CustomerName          string
	Status                string
	PartnerStatus         string
	DeliveryStatus        string
	InventoryState        string
	DeliveryAddress       string
	DeliveryNotice        string
	Currency              string
	DiscountCode          string
	DiscountAmount        money.Cents
	Subtotal              money.Cents
	ShippingFee           money.Cents
	TaxAmount             money.Cents
	TotalAmount           money.Cents
	CreatedAt             time.Time
	UpdatedAt             time.Time
	PaymentMethod         string // newest payment's method
	PaymentStatus         string // newest payment's status
	PaymentReviewRequired bool   // an M-Pesa amount exception still needs resolution
	Items                 []OrderItem
}

// CourierDelivery is the dispatch and rider-facing projection for one order.
// It deliberately omits payment data and prices; riders receive only the
// customer name, delivery address, fulfillment state, and item quantities.
type (
	CourierDelivery     = domain.CourierDelivery
	CourierDeliveryItem = domain.CourierDeliveryItem
)

type CourierUser struct {
	ID               int
	Username         string
	ActiveDeliveries int
	FailedDeliveries int
}

const (
	CourierDeliveryAssigned       = "assigned"
	CourierDeliveryPickedUp       = "picked_up"
	CourierDeliveryOutForDelivery = "out_for_delivery"
	CourierDeliveryDelivered      = "delivered"
	CourierDeliveryFailed         = "delivery_failed"
)

// AwaitingPayment reports whether an online payment is still outstanding.
func (o Order) AwaitingPayment() bool {
	return o.PaymentMethod != "" && o.PaymentMethod != "cash_on_delivery" && o.PaymentStatus == PaymentStatusPending && o.Status != OrderStatusCancelled
}

// OrderTotals carries the priced breakdown for an order.
type OrderTotals struct {
	Subtotal       money.Cents
	ShippingFee    money.Cents
	TaxAmount      money.Cents
	Total          money.Cents
	DiscountCode   string
	DiscountAmount money.Cents
	Currency       string // empty means the store currency
}

const (
	CheckoutStatusOpen      = "open"
	CheckoutStatusCompleted = "completed"
	CheckoutStatusExpired   = "expired"
	CheckoutStatusCancelled = "cancelled"
)

type Checkout struct {
	ID              int
	UserID          int
	Token           string
	Status          string
	Currency        string
	DiscountCode    string
	DiscountAmount  money.Cents
	PaymentMethod   string
	SubtotalAmount  money.Cents
	ShippingFee     money.Cents
	TaxAmount       money.Cents
	TotalAmount     money.Cents
	DeliveryAddress string
	ExpiresAt       time.Time
	CompletedAt     sql.NullTime
	OrderID         sql.NullInt64
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Lines           []CheckoutLine
}

type CheckoutLine struct {
	ID          int
	CheckoutID  int
	ProductID   int
	ProductName string
	Quantity    int
	UnitPrice   money.Cents
	LineTotal   money.Cents
}

type CheckoutInput struct {
	Token          string
	Currency       string
	DiscountCode   string
	DiscountAmount money.Cents
	PaymentMethod  string
	SubtotalAmount money.Cents
	ShippingFee    money.Cents
	TaxAmount      money.Cents
	TotalAmount    money.Cents
	ExpiresAt      time.Time
	Lines          []CheckoutLineInput
}

type CheckoutLineInput struct {
	ProductID   int
	ProductName string
	Quantity    int
	UnitPrice   money.Cents
}

const (
	PaymentStatusPending  = "pending"
	PaymentStatusCaptured = "captured"
	PaymentStatusFailed   = "failed"
	PaymentStatusRefunded = "refunded"
)

const (
	PaymentAttemptStatusPending   = "pending"
	PaymentAttemptStatusCompleted = "completed"
	PaymentAttemptStatusFailed    = "failed"
)

type Payment struct {
	ID                int
	OrderID           int
	UserID            int
	Method            string
	Provider          string
	Status            string
	Currency          string
	Amount            money.Cents
	ExternalReference sql.NullString
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type PartnerOrderSummary struct {
	NewCount        int
	InProgressCount int
	DispatchedCount int
	CompletedCount  int
	OverdueCount    int
}

type DeliveryBoardSummary struct {
	QueuedCount     int
	ProcessingCount int
	ShippedCount    int
	DeliveredCount  int
	PendingCount    int
}

type AuditLog struct {
	ID          int
	ActorUserID sql.NullInt64
	ActorName   string
	Action      string
	TargetType  string
	TargetID    sql.NullInt64
	Details     string
	CreatedAt   time.Time
}

type CheckoutPlacement struct {
	OrderID        int64
	PaymentID      int64
	Subtotal       money.Cents
	ShippingFee    money.Cents
	TaxAmount      money.Cents
	TotalAmount    money.Cents
	Currency       string
	DiscountCode   string
	DiscountAmount money.Cents
	Reused         bool
}
