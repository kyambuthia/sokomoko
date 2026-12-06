// Package admin backs the platform administration workspace.
package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kyambuthia/sokomoko/internal/db"
	"github.com/kyambuthia/sokomoko/internal/domain"
	"github.com/kyambuthia/sokomoko/internal/money"
)

var (
	ErrForbiddenOrderUpdate       = errors.New("forbidden order update")
	ErrForbiddenUserAction        = errors.New("forbidden user action")
	ErrInvalidOrderID             = errors.New("invalid order id")
	ErrOrderNotFound              = errors.New("order not found")
	ErrInvalidOrderState          = errors.New("invalid order state")
	ErrInvalidUserID              = errors.New("invalid user id")
	ErrUserNotFound               = errors.New("user not found")
	ErrProtectedUser              = errors.New("protected user")
	ErrCourierHasActiveDeliveries = errors.New("courier has active deliveries")
)

type Service struct {
	store store
}

type Metrics struct {
	ProductCount int
	SessionCount int
	AdminCount   int
	StaffCount   int
	UserCount    int
}

type SalesReport struct {
	RevenueTotal   money.Cents
	OrderCount     int
	PendingCount   int
	ShippedCount   int
	DeliveredCount int
	CancelledCount int
}

type TrafficBreakdown struct {
	ClientKind       string
	Surface          string
	RequestCount     int64
	Error4xxCount    int64
	Error5xxCount    int64
	RateLimitedCount int64
}

type TrafficSummary struct {
	Last24h         []TrafficBreakdown
	Last7d          []TrafficBreakdown
	ActiveAPITokens int
}

type Product struct {
	ID            int
	Name          string
	Slug          string
	Description   string
	Category      string
	PartnerName   string
	Price         money.Cents
	Currency      string
	StockQuantity int
}

type OrderItem struct {
	ProductID   int
	ProductName string
	Quantity    int
	UnitPrice   money.Cents
	LineTotal   money.Cents
}

type Order struct {
	ID              int
	Currency        string
	CustomerName    string
	Status          string
	PartnerStatus   string
	DeliveryStatus  string
	DeliveryNotice  string
	DeliveryAddress string
	TotalAmount     money.Cents
	Subtotal        money.Cents
	DiscountCode    string
	DiscountAmount  money.Cents
	ShippingFee     money.Cents
	TaxAmount       money.Cents
	ItemSummary     string
	CreatedAt       time.Time
	PaymentMethod   string
	PaymentStatus   string
	Items           []OrderItem
}

// OrderFilter narrows the admin order list.
type OrderFilter struct {
	Status   string
	Payment  string
	Delivery string
	Query    string
}

func (f OrderFilter) Active() bool {
	return f.Status != "" || f.Payment != "" || f.Delivery != "" || f.Query != ""
}

type TeamMember struct {
	ID        int
	Username  string
	Email     string
	Role      string
	CreatedAt time.Time
}

type AuditLog struct {
	CreatedAt   time.Time
	ActorUserID sql.NullInt64
	ActorName   string
	Action      string
	TargetType  string
	TargetID    sql.NullInt64
	Details     string
}

type Actor struct {
	ID   int
	Role string
}

type UpdateOrderInput struct {
	OrderID        string
	Status         string
	PartnerStatus  string
	DeliveryStatus string
	DeliveryNotice string
}

func New(store *db.Store) *Service {
	return &Service{store: store}
}

func newWithStore(store store) *Service {
	return &Service{store: store}
}

func (s *Service) Metrics(ctx context.Context) (Metrics, error) {
	c, err := s.store.DashboardCounts(ctx)
	if err != nil {
		return Metrics{}, err
	}
	return Metrics{
		ProductCount: c.Products, SessionCount: c.Sessions,
		AdminCount: c.Admins, StaffCount: c.Staff, UserCount: c.Users,
	}, nil
}

func (s *Service) Products(ctx context.Context) ([]Product, error) {
	products, err := s.store.GetAllProducts(ctx)
	if err != nil {
		return nil, err
	}
	mapped := make([]Product, 0, len(products))
	for _, p := range products {
		mapped = append(mapped, Product{
			ID: p.ID, Name: p.Name, Slug: p.Slug, Description: p.Description,
			Category: p.Category, PartnerName: p.PartnerName,
			Price: p.Price, Currency: p.Currency, StockQuantity: p.StockQuantity,
		})
	}
	return mapped, nil
}

func (s *Service) ProductsPage(ctx context.Context, page, limit int) ([]Product, int, error) {
	if page < 1 {
		page = 1
	} else if page > 1_000_000 {
		page = 1_000_000
	}
	if limit < 1 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	products, total, err := s.store.ListProductsPage(ctx, db.ProductFilter{
		Limit: limit, Offset: (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}
	mapped := make([]Product, 0, len(products))
	for _, p := range products {
		mapped = append(mapped, Product{
			ID: p.ID, Name: p.Name, Slug: p.Slug, Description: p.Description,
			Category: p.Category, PartnerName: p.PartnerName,
			Price: p.Price, Currency: p.Currency, StockQuantity: p.StockQuantity,
		})
	}
	return mapped, total, nil
}

func (s *Service) Orders(ctx context.Context) ([]Order, error) {
	orders, err := s.store.ListAllOrders(ctx)
	if err != nil {
		return nil, err
	}
	mapped := make([]Order, 0, len(orders))
	for _, order := range orders {
		mapped = append(mapped, mapAdminOrder(order))
	}
	return mapped, nil
}

// Order returns one order for the admin detail screen.
func (s *Service) Order(ctx context.Context, id int) (*Order, error) {
	if id <= 0 {
		return nil, ErrInvalidOrderID
	}
	order, err := s.store.GetOrderByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if order == nil {
		return nil, ErrOrderNotFound
	}
	mapped := mapAdminOrder(*order)
	return &mapped, nil
}

func (s *Service) OrdersPage(ctx context.Context, page, limit int) ([]Order, int, error) {
	return s.OrdersPageFiltered(ctx, OrderFilter{}, page, limit)
}

func (s *Service) OrdersPageFiltered(ctx context.Context, filter OrderFilter, page, limit int) ([]Order, int, error) {
	if page < 1 {
		page = 1
	} else if page > 1_000_000 {
		page = 1_000_000
	}
	if limit < 1 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	orders, total, err := s.store.ListAdminOrdersPage(ctx, db.AdminOrderFilter{
		Status: filter.Status, Payment: filter.Payment, Delivery: filter.Delivery, Query: filter.Query,
	}, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, err
	}
	mapped := make([]Order, 0, len(orders))
	for _, order := range orders {
		mapped = append(mapped, mapAdminOrder(order))
	}
	return mapped, total, nil
}

func mapAdminOrder(order db.Order) Order {
	items := make([]OrderItem, 0, len(order.Items))
	summary := ""
	for _, item := range order.Items {
		items = append(items, OrderItem{
			ProductID: item.ProductID, ProductName: item.ProductName, Quantity: item.Quantity,
			UnitPrice: item.UnitPrice, LineTotal: item.LineTotal,
		})
	}
	if len(items) > 0 {
		summary = fmt.Sprintf("%s × %d", items[0].ProductName, items[0].Quantity)
		if extra := len(items) - 1; extra > 0 {
			summary += fmt.Sprintf(" +%d more", extra)
		}
	}
	return Order{
		ID: order.ID, Currency: order.Currency, CustomerName: order.CustomerName,
		Status: order.Status, PartnerStatus: order.PartnerStatus, DeliveryStatus: order.DeliveryStatus,
		DeliveryNotice: order.DeliveryNotice, DeliveryAddress: order.DeliveryAddress,
		TotalAmount: order.TotalAmount, Subtotal: order.Subtotal,
		DiscountCode: order.DiscountCode, DiscountAmount: order.DiscountAmount,
		ShippingFee: order.ShippingFee, TaxAmount: order.TaxAmount,
		ItemSummary: summary, CreatedAt: order.CreatedAt,
		PaymentMethod: order.PaymentMethod, PaymentStatus: order.PaymentStatus, Items: items,
	}
}

// DeliveryBoard summarizes the delivery pipeline: how many open orders are in
// each delivery status, and the orders still waiting to be delivered, oldest
// first.
type DeliveryBoard struct {
	QueuedCount     int
	ProcessingCount int
	ShippedCount    int
	DeliveredCount  int
	PendingCount    int
	Pending         []Order
}

func (s *Service) Deliveries(ctx context.Context) (DeliveryBoard, error) {
	orders, err := s.Orders(ctx)
	if err != nil {
		return DeliveryBoard{}, err
	}
	var board DeliveryBoard
	for _, order := range orders {
		if order.Status == db.OrderStatusCancelled {
			continue
		}
		switch order.DeliveryStatus {
		case "queued":
			board.QueuedCount++
		case "processing":
			board.ProcessingCount++
		case "shipped":
			board.ShippedCount++
		case "delivered":
			board.DeliveredCount++
			continue
		}
		board.Pending = append(board.Pending, order)
	}
	// Orders arrive newest first; the board works oldest first.
	for i, j := 0, len(board.Pending)-1; i < j; i, j = i+1, j-1 {
		board.Pending[i], board.Pending[j] = board.Pending[j], board.Pending[i]
	}
	board.PendingCount = len(board.Pending)
	return board, nil
}

func (s *Service) DeliveriesPage(ctx context.Context, page, limit int) (DeliveryBoard, int, error) {
	if page < 1 {
		page = 1
	} else if page > 1_000_000 {
		page = 1_000_000
	}
	if limit < 1 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	orders, summary, total, err := s.store.ListDeliveryBoardPage(ctx, limit, (page-1)*limit)
	if err != nil {
		return DeliveryBoard{}, 0, err
	}
	board := DeliveryBoard{
		QueuedCount: summary.QueuedCount, ProcessingCount: summary.ProcessingCount,
		ShippedCount: summary.ShippedCount, DeliveredCount: summary.DeliveredCount,
		PendingCount: total, Pending: make([]Order, 0, len(orders)),
	}
	for _, order := range orders {
		board.Pending = append(board.Pending, mapAdminOrder(order))
	}
	return board, total, nil
}

func (s *Service) Reports(ctx context.Context) (SalesReport, error) {
	revenue, counts, err := s.store.GetOrderReportData(ctx)
	if err != nil {
		return SalesReport{}, err
	}
	report := SalesReport{
		RevenueTotal:   revenue,
		PendingCount:   counts[db.OrderStatusPending] + counts[db.OrderStatusProcessing],
		ShippedCount:   counts[db.OrderStatusShipped],
		DeliveredCount: counts[db.OrderStatusDelivered],
		CancelledCount: counts[db.OrderStatusCancelled],
	}
	for _, count := range counts {
		report.OrderCount += count
	}
	return report, nil
}

// TrafficSummary returns recent 24h and 7d traffic rollups and active API token count.
func (s *Service) TrafficSummary(ctx context.Context) (TrafficSummary, error) {
	summary, err := s.store.GetTrafficSummary(ctx, time.Now().UTC())
	if err != nil {
		return TrafficSummary{}, err
	}
	mapRows := func(rows []db.TrafficBreakdownRow) []TrafficBreakdown {
		out := make([]TrafficBreakdown, 0, len(rows))
		for _, row := range rows {
			out = append(out, TrafficBreakdown{
				ClientKind:       row.ClientKind,
				Surface:          row.Surface,
				RequestCount:     row.RequestCount,
				Error4xxCount:    row.Error4xxCount,
				Error5xxCount:    row.Error5xxCount,
				RateLimitedCount: row.RateLimitedCount,
			})
		}
		return out
	}
	return TrafficSummary{
		Last24h:         mapRows(summary.Last24h),
		Last7d:          mapRows(summary.Last7d),
		ActiveAPITokens: summary.ActiveAPITokens,
	}, nil
}

func (s *Service) UpdateOrder(ctx context.Context, actor *Actor, input UpdateOrderInput) error {
	if actor == nil || actor.Role != domain.RoleAdmin {
		return ErrForbiddenOrderUpdate
	}
	orderID, err := parsePositiveInt(input.OrderID)
	if err != nil {
		return ErrInvalidOrderID
	}
	status := strings.TrimSpace(input.Status)
	partnerStatus := strings.TrimSpace(input.PartnerStatus)
	deliveryStatus := strings.TrimSpace(input.DeliveryStatus)
	notice := strings.TrimSpace(input.DeliveryNotice)

	ctx = db.WithAudit(ctx, actor.ID, "order.update", "order", orderID,
		"status="+status+",partner="+partnerStatus+",delivery="+deliveryStatus)
	if err := s.store.UpdateOrderByAdminForActor(ctx, actor.ID, orderID, status, partnerStatus, deliveryStatus, notice); err != nil {
		switch {
		case errors.Is(err, db.ErrWorkspaceActorNotFound):
			return ErrForbiddenOrderUpdate
		case errors.Is(err, db.ErrOrderNotFound):
			return ErrOrderNotFound
		case errors.Is(err, db.ErrInvalidOrderState), errors.Is(err, db.ErrInsufficientStock):
			return ErrInvalidOrderState
		default:
			return err
		}
	}
	return nil
}

// TeamMembers returns one page of active accounts, optionally filtered by a
// username or email search, and the total that match.
func (s *Service) TeamMembers(ctx context.Context, query string, page, limit int) ([]TeamMember, int, error) {
	if page < 1 {
		page = 1
	} else if page > 1_000_000 {
		page = 1_000_000
	}
	if limit < 1 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	users, total, err := s.store.ListUsersByRoles(ctx, db.UserSearch{
		Roles:  []string{domain.RoleAdmin, domain.RoleStaff, domain.RolePartner, domain.RoleCourier, domain.RoleUser},
		Query:  query,
		Limit:  limit,
		Offset: (page - 1) * limit,
	})
	if err != nil {
		return nil, 0, err
	}
	members := make([]TeamMember, 0, len(users))
	for _, u := range users {
		members = append(members, TeamMember{ID: u.ID, Username: u.Username, Email: u.Email, Role: u.Role, CreatedAt: u.CreatedAt})
	}
	return members, total, nil
}

func (s *Service) DeactivateUser(ctx context.Context, actor *Actor, userIDRaw string) error {
	if actor == nil || actor.Role != domain.RoleAdmin {
		return ErrForbiddenUserAction
	}
	userID, err := parsePositiveInt(userIDRaw)
	if err != nil {
		return ErrInvalidUserID
	}
	if userID == actor.ID {
		return ErrProtectedUser
	}
	target, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if target == nil {
		return ErrUserNotFound
	}
	if target.Role == domain.RoleAdmin {
		return ErrProtectedUser
	}
	ctx = db.WithAudit(ctx, actor.ID, "user.deactivate", "user", userID, "deactivated via admin team")
	if err := s.store.DeleteUserForActor(ctx, actor.ID, userID); err != nil {
		if errors.Is(err, db.ErrWorkspaceActorNotFound) {
			return ErrForbiddenUserAction
		}
		if errors.Is(err, db.ErrCourierHasActiveDeliveries) {
			return ErrCourierHasActiveDeliveries
		}
		if errors.Is(err, db.ErrLastAdmin) {
			return ErrProtectedUser
		}
		return err
	}
	return nil
}

// DeactivatedMembers lists recently deactivated accounts an admin can restore.
func (s *Service) DeactivatedMembers(ctx context.Context) ([]TeamMember, error) {
	users, err := s.store.ListDeactivatedUsers(ctx, 50)
	if err != nil {
		return nil, err
	}
	members := make([]TeamMember, 0, len(users))
	for _, u := range users {
		members = append(members, TeamMember{ID: u.ID, Username: u.Username, Email: u.Email, Role: u.Role, CreatedAt: u.CreatedAt})
	}
	return members, nil
}

// ReactivateUser restores a deactivated account. The user signs in again with
// their existing password.
func (s *Service) ReactivateUser(ctx context.Context, actor *Actor, userIDRaw string) error {
	if actor == nil || actor.Role != domain.RoleAdmin {
		return ErrForbiddenUserAction
	}
	userID, err := parsePositiveInt(userIDRaw)
	if err != nil {
		return ErrInvalidUserID
	}
	ctx = db.WithAudit(ctx, actor.ID, "user.reactivate", "user", userID, "reactivated via admin team")
	found, err := s.store.ReactivateUserForActor(ctx, actor.ID, userID)
	if errors.Is(err, db.ErrWorkspaceActorNotFound) {
		return ErrForbiddenUserAction
	}
	if err != nil {
		return err
	}
	if !found {
		return ErrUserNotFound
	}
	return nil
}

func (s *Service) AuditLogs(ctx context.Context, limit int) ([]AuditLog, error) {
	logs, err := s.store.ListAuditLogs(ctx, limit)
	if err != nil {
		return nil, err
	}
	mapped := make([]AuditLog, 0, len(logs))
	for _, entry := range logs {
		mapped = append(mapped, AuditLog{
			CreatedAt:   entry.CreatedAt,
			ActorUserID: entry.ActorUserID,
			ActorName:   entry.ActorName,
			Action:      entry.Action,
			TargetType:  entry.TargetType,
			TargetID:    entry.TargetID,
			Details:     entry.Details,
		})
	}
	return mapped, nil
}

func parsePositiveInt(raw string) (int, error) {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value <= 0 {
		return 0, errors.New("invalid positive integer")
	}
	return value, nil
}
