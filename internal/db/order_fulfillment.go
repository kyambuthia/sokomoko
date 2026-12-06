package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/kyambuthia/sokomoko/internal/money"
)

// ListOrdersForFulfillment returns every order that is not cancelled and is
// either cash on delivery or paid online.
func (s *Store) ListOrdersForFulfillment(ctx context.Context) ([]Order, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	return s.listOrders(ctx, "WHERE o.status <> 'cancelled' AND "+paymentSettledSQL+" ORDER BY o.created_at DESC, o.id DESC")
}

// partnerOwnsOrderSQL matches open orders with at least one line where every
// line belongs to the partner in parameter $1.
const partnerOwnsOrderSQL = `o.status <> 'cancelled' AND ` + paymentSettledSQL + `
	AND EXISTS (SELECT 1 FROM order_items i WHERE i.order_id = o.id)
	AND NOT EXISTS (SELECT 1 FROM order_items i WHERE i.order_id = o.id AND i.partner_id IS DISTINCT FROM $1)`

// ListOrdersForPartner returns the open orders wholly owned by one partner.
// Orders that mix partners stay with admins and staff.
func (s *Store) ListOrdersForPartner(ctx context.Context, partnerID int) ([]Order, error) {
	if partnerID <= 0 {
		return []Order{}, nil
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	return s.listOrders(ctx, "WHERE "+partnerOwnsOrderSQL+" ORDER BY o.created_at DESC, o.id DESC", partnerID)
}

// PartnerOwnsOrder reports whether orderID is an open order wholly owned by
// partnerID.
func (s *Store) PartnerOwnsOrder(ctx context.Context, partnerID, orderID int) (bool, error) {
	if partnerID <= 0 || orderID <= 0 {
		return false, nil
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	var owned bool
	err := s.DB.QueryRowContext(ctx,
		"SELECT EXISTS (SELECT 1 FROM orders o WHERE o.id = $2 AND "+partnerOwnsOrderSQL+")",
		partnerID, orderID,
	).Scan(&owned)
	return owned, err
}

func partnerOwnsOrderTx(ctx context.Context, tx *sql.Tx, partnerID, orderID int) (bool, error) {
	var owned bool
	err := tx.QueryRowContext(ctx,
		"SELECT EXISTS (SELECT 1 FROM orders o WHERE o.id = $2 AND "+partnerOwnsOrderSQL+")",
		partnerID, orderID,
	).Scan(&owned)
	return owned, err
}

// GetOrderByID returns one order regardless of owner. Admin screens use it for
// the detail page; the caller enforces access.
func (s *Store) GetOrderByID(ctx context.Context, orderID int) (*Order, error) {
	if orderID <= 0 {
		return nil, nil
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	orders, err := s.listOrders(ctx, "WHERE o.id = $1", orderID)
	if err != nil || len(orders) == 0 {
		return nil, err
	}
	return &orders[0], nil
}

func (s *Store) ListAllOrders(ctx context.Context) ([]Order, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	return s.listOrders(ctx, "ORDER BY o.created_at DESC, o.id DESC")
}

func (s *Store) ListAllOrdersPage(ctx context.Context, limit, offset int) ([]Order, int, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	if limit < 1 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	var total int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM orders").Scan(&total); err != nil {
		return nil, 0, err
	}
	orders := []Order{}
	if orderPageHasRows(total, limit, offset) {
		orders, err = listOrdersQuery(ctx, tx, "ORDER BY o.created_at DESC, o.id DESC LIMIT $1 OFFSET $2", limit, offset)
		if err != nil {
			return nil, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, wrapDBError(err)
	}
	return orders, total, nil
}

// AdminOrderFilter narrows the admin order list. Empty or unknown values are
// ignored so a hand-edited URL cannot select arbitrary SQL.
type AdminOrderFilter struct {
	Status   string
	Payment  string
	Delivery string
	Query    string
}

var validPaymentStatuses = map[string]bool{
	PaymentStatusPending: true, PaymentStatusCaptured: true,
	PaymentStatusFailed: true, PaymentStatusRefunded: true,
}

func (f AdminOrderFilter) where() (string, []any) {
	conditions := []string{}
	args := []any{}
	add := func(format string, value any) {
		args = append(args, value)
		conditions = append(conditions, fmt.Sprintf(format, len(args)))
	}
	if status := strings.TrimSpace(f.Status); validOrderStatuses[status] {
		add("o.status = $%d", status)
	}
	if payment := strings.TrimSpace(f.Payment); validPaymentStatuses[payment] {
		add("pay.status = $%d", payment)
	}
	if delivery := strings.TrimSpace(f.Delivery); validDeliveryStatuses[delivery] {
		add("o.delivery_status = $%d", delivery)
	}
	if query := strings.TrimSpace(f.Query); query != "" {
		if len(query) > 100 {
			query = query[:100]
		}
		args = append(args, "%"+query+"%")
		index := len(args)
		conditions = append(conditions, fmt.Sprintf(
			"(o.id::text ILIKE $%d OR u.username ILIKE $%d OR o.delivery_address ILIKE $%d OR EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id AND oi.product_name ILIKE $%d))",
			index, index, index, index,
		))
	}
	if len(conditions) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(conditions, " AND "), args
}

const adminOrderCountSelect = `
SELECT count(*)
FROM orders o
JOIN users u ON u.id = o.user_id
LEFT JOIN LATERAL (
    SELECT p.status FROM payments p WHERE p.order_id = o.id ORDER BY p.id DESC LIMIT 1
) pay ON true`

// ListAdminOrdersPage applies the admin filters in SQL before loading items.
func (s *Store) ListAdminOrdersPage(ctx context.Context, filter AdminOrderFilter, limit, offset int) ([]Order, int, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	if limit < 1 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	where, args := filter.where()
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()

	var total int
	countSQL := adminOrderCountSelect
	if where != "" {
		countSQL += " " + where
	}
	if err := tx.QueryRowContext(ctx, countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	orders := []Order{}
	if orderPageHasRows(total, limit, offset) {
		suffix := fmt.Sprintf("ORDER BY o.created_at DESC, o.id DESC LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
		if where != "" {
			suffix = where + " " + suffix
		}
		pageArgs := append(append([]any{}, args...), limit, offset)
		orders, err = listOrdersQuery(ctx, tx, suffix, pageArgs...)
		if err != nil {
			return nil, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, wrapDBError(err)
	}
	return orders, total, nil
}

const (
	deliveryBoardSummarySQL = "SELECT " +
		"count(*) FILTER (WHERE o.status <> 'cancelled' AND o.delivery_status = 'queued'), " +
		"count(*) FILTER (WHERE o.status <> 'cancelled' AND o.delivery_status = 'processing'), " +
		"count(*) FILTER (WHERE o.status <> 'cancelled' AND o.delivery_status = 'shipped'), " +
		"count(*) FILTER (WHERE o.status <> 'cancelled' AND o.delivery_status = 'delivered'), " +
		"count(*) FILTER (WHERE o.status <> 'cancelled' AND o.delivery_status <> 'delivered') " +
		"FROM orders o"
	pendingDeliveryOrdersPredicate = "o.status <> 'cancelled' AND o.delivery_status <> 'delivered'"
)

// ListDeliveryBoardPage returns delivery counts and one oldest-first page of pending orders.
func (s *Store) ListDeliveryBoardPage(ctx context.Context, limit, offset int) ([]Order, DeliveryBoardSummary, int, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	if limit < 1 {
		limit = 50
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, DeliveryBoardSummary{}, 0, err
	}
	defer tx.Rollback()

	var summary DeliveryBoardSummary
	if err := tx.QueryRowContext(ctx, deliveryBoardSummarySQL).Scan(
		&summary.QueuedCount, &summary.ProcessingCount, &summary.ShippedCount,
		&summary.DeliveredCount, &summary.PendingCount,
	); err != nil {
		return nil, DeliveryBoardSummary{}, 0, err
	}
	total := summary.PendingCount
	orders := []Order{}
	if orderPageHasRows(total, limit, offset) {
		orders, err = listOrdersQuery(ctx, tx,
			"WHERE "+pendingDeliveryOrdersPredicate+" ORDER BY o.created_at ASC, o.id ASC LIMIT $1 OFFSET $2",
			limit, offset)
		if err != nil {
			return nil, DeliveryBoardSummary{}, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, DeliveryBoardSummary{}, 0, wrapDBError(err)
	}
	return orders, summary, total, nil
}

func fulfillmentPredicate(partnerID int) string {
	if partnerID > 0 {
		return partnerOwnsOrderSQL
	}
	return "o.status <> 'cancelled' AND " + paymentSettledSQL
}

// ListFulfillmentOrdersPage applies role scope and status filtering in
// SQL before loading order lines. partnerID=0 is the admin/staff queue.
func (s *Store) ListFulfillmentOrdersPage(ctx context.Context, partnerID int, status string, limit, offset int) ([]Order, int, error) {
	orders, _, total, err := s.listFulfillmentOrdersPage(ctx, partnerID, status, limit, offset, false)
	return orders, total, err
}

// ListFulfillmentOrdersPageWithSummary returns the queue page, its total, and
// the workspace status counts from one read-only database snapshot.
func (s *Store) ListFulfillmentOrdersPageWithSummary(ctx context.Context, partnerID int, status string, limit, offset int) ([]Order, PartnerOrderSummary, int, error) {
	return s.listFulfillmentOrdersPage(ctx, partnerID, status, limit, offset, true)
}

func (s *Store) listFulfillmentOrdersPage(ctx context.Context, partnerID int, status string, limit, offset int, includeSummary bool) ([]Order, PartnerOrderSummary, int, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	if limit < 1 {
		limit = 20
	} else if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	predicate := fulfillmentPredicate(partnerID)
	args := []any{}
	if partnerID > 0 {
		args = append(args, partnerID)
	}
	switch status {
	case "completed":
		predicate += " AND o.status = 'delivered'"
	case "dispatched":
		predicate += " AND o.partner_status = 'dispatched' AND o.status <> 'delivered'"
	case "", "all":
	default:
		args = append(args, status)
		predicate += fmt.Sprintf(" AND o.partner_status = $%d", len(args))
	}

	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, PartnerOrderSummary{}, 0, err
	}
	defer tx.Rollback()

	var total int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM orders o WHERE "+predicate, args...).Scan(&total); err != nil {
		return nil, PartnerOrderSummary{}, 0, err
	}
	var summary PartnerOrderSummary
	if includeSummary {
		summary, err = fulfillmentSummaryQuery(ctx, tx, partnerID)
		if err != nil {
			return nil, PartnerOrderSummary{}, 0, err
		}
	}
	orders := []Order{}
	if orderPageHasRows(total, limit, offset) {
		limitArg := fmt.Sprintf("$%d", len(args)+1)
		offsetArg := fmt.Sprintf("$%d", len(args)+2)
		orders, err = listOrdersQuery(ctx, tx, "WHERE "+predicate+" ORDER BY o.created_at DESC, o.id DESC LIMIT "+limitArg+" OFFSET "+offsetArg,
			append(args, limit, offset)...)
		if err != nil {
			return nil, PartnerOrderSummary{}, 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, PartnerOrderSummary{}, 0, wrapDBError(err)
	}
	return orders, summary, total, nil
}

func (s *Store) FulfillmentSummary(ctx context.Context, partnerID int) (PartnerOrderSummary, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	return fulfillmentSummaryQuery(ctx, s.DB, partnerID)
}

func fulfillmentSummaryQuery(ctx context.Context, q querier, partnerID int) (PartnerOrderSummary, error) {
	args := []any{}
	if partnerID > 0 {
		args = append(args, partnerID)
	}
	var summary PartnerOrderSummary
	err := q.QueryRowContext(ctx,
		`SELECT count(*) FILTER (WHERE o.partner_status = 'new'),
		        count(*) FILTER (WHERE o.partner_status IN ('accepted', 'packing')),
		        count(*) FILTER (WHERE o.partner_status = 'dispatched' AND o.status <> 'delivered'),
		        count(*) FILTER (WHERE o.status = 'delivered'),
		        count(*) FILTER (WHERE o.partner_status IN ('new', 'accepted') AND o.created_at <= now() - interval '2 hours')
		 FROM orders o WHERE `+fulfillmentPredicate(partnerID), args...).Scan(
		&summary.NewCount, &summary.InProgressCount, &summary.DispatchedCount, &summary.CompletedCount, &summary.OverdueCount)
	return summary, err
}

type lockedOrder struct {
	Status         string
	PartnerStatus  string
	DeliveryStatus string
	InventoryState string
}

func lockOrderTx(ctx context.Context, tx *sql.Tx, orderID int) (*lockedOrder, error) {
	var o lockedOrder
	err := tx.QueryRowContext(ctx,
		"SELECT status, partner_status, delivery_status, inventory_state FROM orders WHERE id = $1 FOR UPDATE",
		orderID,
	).Scan(&o.Status, &o.PartnerStatus, &o.DeliveryStatus, &o.InventoryState)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

// UpdateOrderFulfillment applies a partner fulfillment update. Partners control
// preparation; dispatching ships stock and sets delivery to shipped. The
// courier workflow owns later delivery-state changes.
func (s *Store) UpdateOrderFulfillment(ctx context.Context, orderID int, partnerStatus, deliveryStatus, deliveryNotice string) error {
	return s.updateOrderFulfillment(ctx, 0, "", orderID, partnerStatus, deliveryStatus, deliveryNotice)
}

// UpdateOrderFulfillmentForActor checks workspace authorization and order
// ownership in the same transaction as the fulfillment update.
func (s *Store) UpdateOrderFulfillmentForActor(ctx context.Context, actorID int, actorRole string, orderID int, partnerStatus, deliveryStatus, deliveryNotice string) error {
	if actorID <= 0 {
		return ErrOrderNotFound
	}
	return s.updateOrderFulfillment(ctx, actorID, actorRole, orderID, partnerStatus, deliveryStatus, deliveryNotice)
}

func (s *Store) updateOrderFulfillment(ctx context.Context, actorID int, actorRole string, orderID int, partnerStatus, deliveryStatus, deliveryNotice string) error {
	nextStatus, ok := partnerStatusToOrderStatus[partnerStatus]
	if !ok {
		return ErrInvalidPartnerStatus
	}
	if !validDeliveryStatuses[deliveryStatus] {
		return ErrInvalidDeliveryStatus
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	return s.withTx(ctx, func(tx *sql.Tx) error {
		partnerID, isPartner := 0, false
		if actorID > 0 {
			var err error
			partnerID, isPartner, err = lockWorkspaceActorTx(ctx, tx, actorID, actorRole)
			if errors.Is(err, ErrWorkspaceActorNotFound) {
				return ErrOrderNotFound
			}
			if err != nil {
				return err
			}
		}
		current, err := lockOrderTx(ctx, tx, orderID)
		if err != nil {
			return err
		}
		paymentSettled, err := orderPaymentSettledTx(ctx, tx, orderID)
		if err != nil {
			return err
		}
		if !paymentSettled {
			return ErrInvalidPartnerTransition
		}
		if isPartner {
			owned, err := partnerOwnsOrderTx(ctx, tx, partnerID, orderID)
			if err != nil {
				return err
			}
			if !owned {
				return ErrOrderNotFound
			}
		}
		retriedCompletedDispatch := current.PartnerStatus == "completed" && partnerStatus == "dispatched"
		if !isAllowedPartnerTransition(current.PartnerStatus, partnerStatus) && !retriedCompletedDispatch {
			return ErrInvalidPartnerTransition
		}
		// Partners control preparation, while courier accounts control the
		// delivery handoff. Once dispatched, a partner cannot complete or alter
		// delivery state. Dispatching advances the order to shipped atomically.
		if current.PartnerStatus == "dispatched" || retriedCompletedDispatch {
			if partnerStatus != "dispatched" {
				return ErrInvalidPartnerTransition
			}
			// A retried dispatch must not reopen a courier-completed order.
			nextStatus = current.Status
			partnerStatus = current.PartnerStatus
			deliveryStatus = current.DeliveryStatus
		} else if partnerStatus == "dispatched" {
			deliveryStatus = "shipped"
		} else {
			deliveryStatus = current.DeliveryStatus
		}
		if !validDeliveryStatuses[deliveryStatus] || !isAllowedDeliveryTransition(current.DeliveryStatus, deliveryStatus) {
			return ErrInvalidDeliveryTransition
		}
		return writeOrderStateTx(ctx, tx, orderID, current, nextStatus, partnerStatus, deliveryStatus, deliveryNotice)
	})
}

// UpdateOrderByAdmin lets a trusted internal caller set any valid status
// combination. Request handlers should use UpdateOrderByAdminForActor.
func (s *Store) UpdateOrderByAdmin(ctx context.Context, orderID int, status, partnerStatus, deliveryStatus, deliveryNotice string) error {
	return s.updateOrderByAdmin(ctx, 0, orderID, status, partnerStatus, deliveryStatus, deliveryNotice, false)
}

// UpdateOrderByAdminForActor revalidates the admin in the order transaction.
func (s *Store) UpdateOrderByAdminForActor(ctx context.Context, actorID, orderID int, status, partnerStatus, deliveryStatus, deliveryNotice string) error {
	return s.updateOrderByAdmin(ctx, actorID, orderID, status, partnerStatus, deliveryStatus, deliveryNotice, true)
}

func (s *Store) updateOrderByAdmin(ctx context.Context, actorID, orderID int, status, partnerStatus, deliveryStatus, deliveryNotice string, requireAdmin bool) error {
	if !validOrderStatuses[status] || !validPartnerStatuses[partnerStatus] || !validDeliveryStatuses[deliveryStatus] {
		return ErrInvalidOrderState
	}
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	return s.withTx(ctx, func(tx *sql.Tx) error {
		current, err := lockOrderTx(ctx, tx, orderID)
		if err != nil {
			return err
		}
		if requireAdmin {
			if _, _, err := lockWorkspaceActorTx(ctx, tx, actorID, RoleAdmin); err != nil {
				return err
			}
		}
		if !validAdminOrderState(current, status, partnerStatus, deliveryStatus) {
			return ErrInvalidOrderState
		}
		nextInventory := inventoryStateFor(status, partnerStatus)
		if current.InventoryState == "released" && nextInventory != "released" {
			return ErrInvalidOrderState
		}
		// Unpaid online orders stay out of fulfillment. Cash on delivery, and
		// captured online payments, can still be allocated or shipped.
		// Cancellation releases stock either way.
		if nextInventory == "allocated" || nextInventory == "shipped" {
			settled, err := orderPaymentSettledTx(ctx, tx, orderID)
			if err != nil {
				return err
			}
			if !settled {
				return ErrInvalidOrderState
			}
		}
		return writeOrderStateTx(ctx, tx, orderID, current, status, partnerStatus, deliveryStatus, deliveryNotice)
	})
}

// validAdminOrderState rejects status combinations that cannot describe the
// same order. Administrative completion may advance delivery without changing
// an already-shipped order status, and cancelling a shipped order may retain
// its delivery history. Those are the only cross-axis exceptions.
func validAdminOrderState(current *lockedOrder, status, partnerStatus, deliveryStatus string) bool {
	if status == OrderStatusCancelled {
		if partnerStatus == "completed" || deliveryStatus == "delivered" {
			return false
		}
	}
	if partnerStatus == "cancelled" && status != OrderStatusCancelled {
		return false
	}
	if deliveryStatus == "delivered" && status != OrderStatusDelivered {
		if status != OrderStatusShipped || current.Status != OrderStatusShipped {
			return false
		}
	}
	if status == OrderStatusDelivered && (partnerStatus == "cancelled" || deliveryStatus == "queued") {
		return false
	}
	if (deliveryStatus == "shipped" || deliveryStatus == "delivered") &&
		(status == OrderStatusPending || status == OrderStatusCancelled) {
		if status != OrderStatusCancelled || current.Status != OrderStatusShipped ||
			deliveryStatus != current.DeliveryStatus {
			return false
		}
	}
	return true
}

func writeOrderStateTx(ctx context.Context, tx *sql.Tx, orderID int, current *lockedOrder, status, partnerStatus, deliveryStatus, notice string) error {
	if _, err := tx.ExecContext(ctx,
		`UPDATE orders
		 SET status = $1, partner_status = $2, delivery_status = $3, delivery_notice = $4
		 WHERE id = $5`,
		status, partnerStatus, deliveryStatus, strings.TrimSpace(notice), orderID,
	); err != nil {
		return err
	}
	if status == OrderStatusCancelled && current.Status != OrderStatusCancelled {
		if err := openCancelledOrderExceptionTx(ctx, tx, orderID); err != nil {
			return err
		}
	}
	return applyOrderInventoryTransition(ctx, tx, orderID, current.InventoryState, inventoryStateFor(status, partnerStatus))
}

// openCancelledOrderExceptionTx queues one captured online charge for refund
// when its order is cancelled. The completed attempt is preferred so a retry
// that failed after the successful charge cannot hide the original reference.
func openCancelledOrderExceptionTx(ctx context.Context, tx *sql.Tx, orderID int) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO payment_exceptions
		    (payment_id, attempt_id, reason, affects_payment, provider, currency, amount_cents, request_reference)
		 SELECT p.id, a.id, 'cancelled_order', TRUE, p.provider, p.currency, p.amount_cents, a.request_reference
		 FROM payments p
		 JOIN LATERAL (
		     SELECT a.id, a.request_reference
		     FROM payment_attempts a
		     WHERE a.payment_id = p.id
		     ORDER BY (a.status = 'completed') DESC, a.id DESC
		     LIMIT 1
		 ) a ON TRUE
		 WHERE p.order_id = $1
		   AND p.method <> 'cash_on_delivery'
		   AND p.status = 'captured'
		   AND NOT EXISTS (
		       SELECT 1 FROM payment_exceptions e
		       WHERE e.attempt_id = a.id AND e.status <> 'refunded'
		   )
		 ORDER BY p.id DESC
		 LIMIT 1
		 ON CONFLICT (attempt_id) DO NOTHING`, orderID)
	return err
}

func (s *Store) GetPartnerOrderSummary(ctx context.Context) (PartnerOrderSummary, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	var summary PartnerOrderSummary
	err := s.DB.QueryRowContext(ctx,
		`SELECT
		    count(*) FILTER (WHERE partner_status = 'new'),
		    count(*) FILTER (WHERE partner_status IN ('accepted', 'packing')),
		    count(*) FILTER (WHERE partner_status = 'dispatched' AND status <> 'delivered'),
		    count(*) FILTER (WHERE status = 'delivered'),
		    count(*) FILTER (WHERE partner_status IN ('new', 'accepted') AND created_at <= now() - interval '2 hours')
		 FROM orders
		 WHERE status <> 'cancelled'`,
	).Scan(&summary.NewCount, &summary.InProgressCount, &summary.DispatchedCount, &summary.CompletedCount, &summary.OverdueCount)
	return summary, err
}

// salesRevenueSQL is captured online payments plus non-cancelled
// cash-on-delivery order totals. Pending or failed online charges are not
// revenue, nor are charges on cancelled orders or charges queued for refund.
const salesRevenueSQL = `SELECT COALESCE((
    SELECT SUM(p.amount_cents) FROM payments p
    JOIN orders o ON o.id = p.order_id
    WHERE p.method <> 'cash_on_delivery' AND p.status = 'captured'
      AND o.status <> 'cancelled'
      AND NOT EXISTS (
          SELECT 1 FROM payment_exceptions e
          WHERE e.payment_id = p.id
            AND e.status <> 'refunded'
            AND (e.affects_payment OR e.reason IN ('late_capture', 'cancelled_order'))
      )
), 0) + COALESCE((
    SELECT SUM(o.total_cents) FROM orders o
    WHERE o.status <> 'cancelled'
      AND EXISTS (
          SELECT 1 FROM payments cod
          WHERE cod.order_id = o.id AND cod.method = 'cash_on_delivery'
      )
), 0)`

// GetOrderReportData returns revenue and order-status totals from one snapshot.
// Revenue is captured online payments plus non-cancelled cash-on-delivery
// order totals. Order counts still include every status.
func (s *Store) GetOrderReportData(ctx context.Context) (money.Cents, map[string]int, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()

	var revenue money.Cents
	if err := tx.QueryRowContext(ctx, salesRevenueSQL).Scan(&revenue); err != nil {
		return 0, nil, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT status, count(*) FROM orders GROUP BY status")
	if err != nil {
		return 0, nil, err
	}
	counts := make(map[string]int, len(validOrderStatuses))
	for status := range validOrderStatuses {
		counts[status] = 0
	}
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			rows.Close()
			return 0, nil, err
		}
		counts[status] = count
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, nil, err
	}
	if err := rows.Close(); err != nil {
		return 0, nil, err
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, wrapDBError(err)
	}
	return revenue, counts, nil
}

func (s *Store) GetOrderStatusCounts(ctx context.Context) (map[string]int, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()

	rows, err := s.DB.QueryContext(ctx, "SELECT status, count(*) FROM orders GROUP BY status")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := map[string]int{}
	for status := range validOrderStatuses {
		counts[status] = 0
	}
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return nil, err
		}
		counts[status] = count
	}
	return counts, rows.Err()
}

// SumOrderRevenue totals non-cancelled orders.
func (s *Store) SumOrderRevenue(ctx context.Context) (money.Cents, error) {
	ctx, cancel := s.queryContext(ctx)
	defer cancel()
	var total money.Cents
	err := s.DB.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(total_cents), 0) FROM orders WHERE status <> 'cancelled'",
	).Scan(&total)
	return total, err
}
