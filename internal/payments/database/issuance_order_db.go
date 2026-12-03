package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/locks"
	"github.com/TookenOrg/tooken-services/internal/utils"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/shopspring/decimal"
)

// OnChainPaymentOutcome describes what ConfirmOnChainIssuanceOrderPayment did.
type OnChainPaymentOutcome int

const (
	// OnChainPaymentAlreadyRecorded means the deposit had already been ingested.
	OnChainPaymentAlreadyRecorded OnChainPaymentOutcome = iota
	// OnChainPaymentConfirmed means the order moved to PAYMENT_CONFIRMED and is ready for delivery.
	OnChainPaymentConfirmed
	// OnChainPaymentRequiresRefund means the deposit arrived after the order could no longer hold shares
	// and the order was moved to REFUND_PENDING for immediate on-chain refund.
	OnChainPaymentRequiresRefund
	// OnChainPaymentConflictManual means the order was already paid manually off-chain,
	// so the surplus on-chain escrow deposit must be refunded without altering order state.
	OnChainPaymentConflictManual
)

var (
	ErrOrderNotFound               = locks.ErrOrderNotFound                                                     // 404
	ErrOrderNotAwaitingPayment     = errors.New("order is not awaiting payment")                                // 409
	ErrOrderReservationExpired     = errors.New("reservation expired")                                          // 409
	ErrOnChainRefundBeforeDeposit  = errors.New("on-chain escrow refund observed before deposit was recorded")  // retryable
	ErrOnChainSettledBeforeDeposit = errors.New("on-chain escrow settled observed before deposit was recorded") // retryable
)

func lockOrderInvestor(ctx context.Context, tx *sql.Tx, userID int) error {
	var lockedID int
	if err := tx.QueryRowContext(ctx, `SELECT id FROM usr.users WHERE id = $1 FOR UPDATE`, userID).Scan(&lockedID); err != nil {
		return fmt.Errorf("lock order investor %d: %w", userID, err)
	}
	return nil
}

func ConfirmIssuanceOrderPayment(ctx context.Context, realEstateId int, orderReference string, userID int) (err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {

		// 1 - Locks first
		if err := locks.LockRealEstate(ctx, tx, realEstateId); err != nil {
			return err
		}

		if err := locks.LockIssuanceOrder(ctx, tx, orderReference); err != nil {
			return err
		}

		// 2 - The order, read under the lock.
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderReference)
		if err != nil {
			return err
		}

		if err := lockOrderInvestor(ctx, tx, order.UserId); err != nil {
			return err
		}

		// The order must not be already paid for the confirmation to proceed.
		// The delivery starts on its own right after this transaction commits,
		// so a second confirm-payment rarely finds the order still in
		// PAYMENT_CONFIRMED: it may already be on its way to CLOSED. All those
		// statuses mean the same thing to the caller — the payment is recorded,
		// there is nothing left to do — so they answer 200 and write nothing
		// (a double click must not be punished).
		if paymentAlreadyRecorded(order.StatusId) {
			logger.LogInfo("Order %s has already been paid", orderReference)
			return nil
		}

		// 3 - Check if the order is awaiting payment.
		if err := checkOrderForPaymentConfirmation(order); err != nil {
			return err
		}

		// 4 - Insert payment
		if err := InsertPayment(ctx, tx, order.Id, userID, order.AmountDue, order.CurrencyCode); err != nil {
			return err
		}

		// 5 - Insert payment history
		if err := InsertOrderStatusHistory(ctx, tx, order.Id, int(server.IssuanceOrderStatusIdAwaitingPayment), int(server.IssuanceOrderStatusIdPaymentConfirmed), userID, "Payment confirmed"); err != nil {
			return err
		}

		// 6 - Update the order status to reflect the payment confirmation.
		err = UpdateIssuanceOrderStatusToPaymentConfirmed(ctx, tx, orderReference)
		if err != nil {
			return err
		}

		return nil
	})

	return err
}

// paymentAlreadyRecorded reports whether the payment of this order is already
// in. The delivery starts on its own right after the confirmation commits, so
// a second confirm-payment may land on an order that has already moved to
// DELIVERY_IN_PROGRESS or DELIVERY_FAILED. All three mean the same thing to
// the caller — the money is recorded, there is nothing left to do.
//
// DELIVERED, CLOSED and the reversal statuses are deliberately absent: those
// orders are settled, and confirming a payment on one of them is an operator
// mistake worth a 409 rather than a silent 200.
func paymentAlreadyRecorded(statusID int) bool {
	switch statusID {
	case int(server.IssuanceOrderStatusIdPaymentConfirmed),
		int(server.IssuanceOrderStatusIdDeliveryInProgress),
		int(server.IssuanceOrderStatusIdDeliveryFailed):
		return true
	}
	return false
}

// checkOrderForPaymentConfirmation verifies that the order is in a state awaiting payment.
func checkOrderForPaymentConfirmation(a locks.LockedIssuanceOrderDTO) error {

	// Status must be 'awaiting payment' for the confirmation to proceed.
	if a.StatusId != int(server.IssuanceOrderStatusIdAwaitingPayment) {
		return ErrOrderNotAwaitingPayment
	}

	// The order must not be expired for the confirmation to proceed.
	if a.ReservationExpired {
		return ErrOrderReservationExpired
	}

	return nil
}

func UpdateIssuanceOrderStatusToPaymentConfirmed(ctx context.Context, tx *sql.Tx, orderReference string) error {
	const query = `
	UPDATE iss.issuance_orders 
	SET 
		status_id = $1,
		updated_at = now() 
	WHERE order_reference = $2`
	result, err := tx.ExecContext(ctx, query, int(server.IssuanceOrderStatusIdPaymentConfirmed), orderReference)
	if err != nil {
		return fmt.Errorf("update issuance order status to payment confirmed for %s: %w", orderReference, err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("update issuance order status to payment confirmed for %s: %w", orderReference, err)
	}
	if rowsAffected == 0 {
		return ErrOrderNotFound
	}
	return nil
}

func InsertPayment(ctx context.Context, tx *sql.Tx, orderID int64, userID int, amount decimal.Decimal, currencyCode string) error {
	const query = `
	INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, recorded_by_user_id, created_at)
	VALUES ($1, $2, $3, $4, $5, $6, now())`
	_, err := tx.ExecContext(ctx, query, orderID, "PAYMENT", "MANUAL", amount, currencyCode, userID)
	if err != nil {
		return fmt.Errorf("insert payment for order %d: %w", orderID, err)
	}
	return nil
}

func InsertOrderStatusHistory(ctx context.Context, tx *sql.Tx, orderID int64, fromStatusID, toStatusID, userID int, reason string) error {
	const query = `
	INSERT INTO iss.issuance_order_status_history (order_id, from_status_id, to_status_id, actor_user_id, reason, created_at)
	VALUES ($1, $2, $3, $4, $5, now())`
	_, err := tx.ExecContext(ctx, query, orderID, fromStatusID, toStatusID, userID, reason)
	if err != nil {
		return fmt.Errorf("insert order status history for order %d: %w", orderID, err)
	}
	return nil
}

// FindOrderByPredicate locates an issuance order matching match(orderReference).
// It first checks orders belonging to the user linked to payerWallet, then falls
// back to all orders if the wallet was rotated or unlinked since the deposit.
func FindOrderByPredicate(ctx context.Context, payerWallet string, match func(orderRef string) bool) (orderRef string, realEstateID int, found bool, err error) {
	if strings.TrimSpace(payerWallet) != "" {
		const byPayerQuery = `
SELECT DISTINCT o.order_reference, o.asset_id, o.id
FROM iss.issuance_orders o
JOIN blk.user_wallet w ON w.user_id = o.user_id
WHERE LOWER(w.wallet_address) = LOWER($1)
ORDER BY o.id DESC
`
		ref, assetID, ok, err := scanMatchingOrder(ctx, byPayerQuery, match, payerWallet)
		if err != nil || ok {
			return ref, assetID, ok, err
		}
	}

	const fallbackQuery = `
SELECT order_reference, asset_id, id
FROM iss.issuance_orders
ORDER BY id DESC
`
	return scanMatchingOrder(ctx, fallbackQuery, match)
}

func scanMatchingOrder(ctx context.Context, query string, match func(string) bool, args ...any) (string, int, bool, error) {
	rows, err := globals.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return "", 0, false, fmt.Errorf("query candidate issuance orders: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			ref     string
			assetID int
			id      int64
		)
		if err := rows.Scan(&ref, &assetID, &id); err != nil {
			return "", 0, false, fmt.Errorf("scan candidate issuance order: %w", err)
		}
		if match(ref) {
			return ref, assetID, true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", 0, false, fmt.Errorf("iterate candidate issuance orders: %w", err)
	}
	return "", 0, false, nil
}

// ConfirmOnChainIssuanceOrderPayment idempotently records an on-chain escrow
// deposit without a specific log index. Prefer ConfirmOnChainIssuanceOrderPaymentWithLog
// when ingesting raw EVM logs so batched transactions preserve per-log uniqueness.
func ConfirmOnChainIssuanceOrderPayment(ctx context.Context, realEstateID int, orderReference, txHash string) (OnChainPaymentOutcome, error) {
	return ConfirmOnChainIssuanceOrderPaymentWithLog(ctx, realEstateID, orderReference, txHash, nil)
}

// ConfirmOnChainIssuanceOrderPaymentWithLog idempotently records an on-chain escrow
// deposit and transitions the order to PAYMENT_CONFIRMED when its shares are
// still available, or to REFUND_PENDING when the reservation was already lost.
func ConfirmOnChainIssuanceOrderPaymentWithLog(ctx context.Context, realEstateID int, orderReference, txHash string, logIndex *int) (outcome OnChainPaymentOutcome, err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockRealEstate(ctx, tx, realEstateID); err != nil {
			return err
		}
		if err := locks.LockIssuanceOrder(ctx, tx, orderReference); err != nil {
			return err
		}

		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderReference)
		if err != nil {
			return err
		}

		if err := lockOrderInvestor(ctx, tx, order.UserId); err != nil {
			return err
		}

		if order.PaymentProvider.Valid {
			if order.PaymentProvider.String != "ONCHAIN" {
				if err := insertPendingSurplusEscrowRefund(ctx, tx, order.Id, order.OrderReference, txHash, logIndex); err != nil {
					return err
				}
				logger.LogWarn(
					"⚠️ Surplus on-chain escrow deposit %s detected on %s-paid order %s; recorded durable automatic escrow refund",
					txHash, order.PaymentProvider.String, orderReference,
				)
				outcome = OnChainPaymentConflictManual
				return nil
			}
			outcome = OnChainPaymentAlreadyRecorded
			return nil
		}

		switch order.StatusId {
		case int(server.IssuanceOrderStatusIdPaymentConfirmed),
			int(server.IssuanceOrderStatusIdDeliveryInProgress),
			int(server.IssuanceOrderStatusIdDeliveryFailed),
			int(server.IssuanceOrderStatusIdDelivered),
			int(server.IssuanceOrderStatusIdClosed),
			int(server.IssuanceOrderStatusIdReversalInProgress),
			int(server.IssuanceOrderStatusIdReversalFailed),
			int(server.IssuanceOrderStatusIdRefundPending),
			int(server.IssuanceOrderStatusIdRefunded):
			outcome = OnChainPaymentAlreadyRecorded
			return nil
		}

		canDeliver := order.StatusId == int(server.IssuanceOrderStatusIdAwaitingPayment) && !order.ReservationExpired
		if !canDeliver && (order.StatusId == int(server.IssuanceOrderStatusIdAwaitingPayment) || order.StatusId == int(server.IssuanceOrderStatusIdExpired)) {
			ok, err := sharesStillAvailableUnderLock(ctx, tx, realEstateID, order.UserId, order.Quantity)
			if err != nil {
				return err
			}
			canDeliver = ok
		}

		inserted, existingProvider, err := insertOnChainPayment(ctx, tx, order.Id, order.AmountDue, order.CurrencyCode, txHash, logIndex)
		if err != nil {
			return err
		}
		if !inserted {
			if existingProvider != "ONCHAIN" {
				if err := insertPendingSurplusEscrowRefund(ctx, tx, order.Id, order.OrderReference, txHash, logIndex); err != nil {
					return err
				}
				logger.LogWarn(
					"⚠️ Surplus on-chain escrow deposit %s detected on %s-paid order %s; recorded durable automatic escrow refund",
					txHash, existingProvider, orderReference,
				)
				outcome = OnChainPaymentConflictManual
				return nil
			}
			outcome = OnChainPaymentAlreadyRecorded
			return nil
		}

		if canDeliver {
			if err := insertAutomatedOrderHistory(ctx, tx, order.Id, order.StatusId, int(server.IssuanceOrderStatusIdPaymentConfirmed), "On-chain escrow deposit confirmed", &txHash); err != nil {
				return err
			}
			if err := UpdateIssuanceOrderStatusToPaymentConfirmed(ctx, tx, orderReference); err != nil {
				return err
			}
			outcome = OnChainPaymentConfirmed
			return nil
		}

		const refundReason = "PLATFORM"
		if err := updateOrderToRefundPending(ctx, tx, order.Id, refundReason); err != nil {
			return err
		}
		if err := insertAutomatedOrderHistory(ctx, tx, order.Id, order.StatusId, int(server.IssuanceOrderStatusIdRefundPending), "Late on-chain deposit arrived after reservation release; scheduled for automatic refund", &txHash); err != nil {
			return err
		}
		outcome = OnChainPaymentRequiresRefund
		return nil
	})
	return outcome, err
}

func sharesStillAvailableUnderLock(ctx context.Context, tx *sql.Tx, realEstateID, userID, quantity int) (bool, error) {
	asset, err := locks.ReadLockedRealEstate(ctx, tx, realEstateID)
	if err != nil {
		return false, err
	}
	if asset.Deleted || !asset.Active || asset.StatusID != assetsDb.StatusFundraising || !asset.Tokenized || !asset.HasSharesConfig {
		return false, nil
	}

	const reservedQuery = `
SELECT
    COALESCE(SUM(o.quantity), 0),
    COALESCE(SUM(o.quantity) FILTER (WHERE o.user_id = $2), 0)` + assetsDb.ReservedOrders + `
  AND o.asset_id = $1
`
	var onAsset, byUser int64
	if err := tx.QueryRowContext(ctx, reservedQuery, realEstateID, userID).Scan(&onAsset, &byUser); err != nil {
		return false, fmt.Errorf("read reserved shares for late deposit on real estate %d: %w", realEstateID, err)
	}

	req := int64(quantity)
	if req > asset.TotalShares-onAsset {
		return false, nil
	}
	if asset.MaxSharesPerInvestor.Valid && byUser+req > asset.MaxSharesPerInvestor.Int64 {
		return false, nil
	}
	return true, nil
}

func insertOnChainPayment(ctx context.Context, tx *sql.Tx, orderID int64, amount decimal.Decimal, currencyCode, txHash string, logIndex *int) (bool, string, error) {
	const query = `
INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, tx_hash, log_index, recorded_by_user_id, created_at)
VALUES ($1, 'PAYMENT', 'ONCHAIN', $2, $3, $4, $5, NULL, now())
ON CONFLICT (order_id) WHERE (kind = 'PAYMENT') DO NOTHING`
	res, err := tx.ExecContext(ctx, query, orderID, amount, currencyCode, txHash, logIndex)
	if err != nil {
		return false, "", fmt.Errorf("insert on-chain payment for order %d: %w", orderID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, "", fmt.Errorf("rows affected on-chain payment for order %d: %w", orderID, err)
	}
	if affected > 0 {
		return true, "ONCHAIN", nil
	}

	var existingProvider string
	const checkQuery = `
SELECT provider
FROM iss.issuance_order_payments
WHERE order_id = $1 AND kind = 'PAYMENT'`
	if err := tx.QueryRowContext(ctx, checkQuery, orderID).Scan(&existingProvider); err != nil {
		return false, "", fmt.Errorf("verify existing payment provider for order %d: %w", orderID, err)
	}
	return false, existingProvider, nil
}

func updateOrderToRefundPending(ctx context.Context, tx *sql.Tx, orderID int64, refundReason string) error {
	const query = `
UPDATE iss.issuance_orders
SET status_id = $2,
    refund_reason = $3,
    updated_at = now()
WHERE id = $1`
	if _, err := tx.ExecContext(ctx, query, orderID, int(server.IssuanceOrderStatusIdRefundPending), refundReason); err != nil {
		return fmt.Errorf("update order %d to refund pending: %w", orderID, err)
	}
	return nil
}

func insertAutomatedOrderHistory(ctx context.Context, tx *sql.Tx, orderID int64, fromStatusID, toStatusID int, reason string, txHash *string) error {
	const query = `
INSERT INTO iss.issuance_order_status_history (order_id, from_status_id, to_status_id, actor_user_id, reason, tx_hash, created_at)
VALUES ($1, $2, $3, NULL, $4, $5, now())`
	if _, err := tx.ExecContext(ctx, query, orderID, fromStatusID, toStatusID, reason, txHash); err != nil {
		return fmt.Errorf("insert automated order status history for order %d: %w", orderID, err)
	}
	return nil
}

func insertPendingSurplusEscrowRefund(ctx context.Context, tx *sql.Tx, orderID int64, orderRef, depositTxHash string, logIndex *int) error {
	var idxArg sql.NullInt64
	if logIndex != nil {
		idxArg = sql.NullInt64{Int64: int64(*logIndex), Valid: true}
	}
	const query = `
INSERT INTO blk.escrow_surplus_refunds (order_id, order_reference, deposit_tx_hash, deposit_log_index, status, created_at, updated_at)
VALUES ($1, $2, $3, $4, 'PENDING', now(), now())
ON CONFLICT (deposit_tx_hash, COALESCE(deposit_log_index, -1)) DO NOTHING`
	if _, err := tx.ExecContext(ctx, query, orderID, orderRef, depositTxHash, idxArg); err != nil {
		return fmt.Errorf("insert pending surplus escrow refund for order %d: %w", orderID, err)
	}
	return nil
}

func markSurplusEscrowRefundCompleted(ctx context.Context, tx *sql.Tx, orderID int64, refundTxHash string) error {
	const query = `
UPDATE blk.escrow_surplus_refunds
SET status = 'REFUNDED',
    refund_tx_hash = $2,
    updated_at = now()
WHERE id = (
    SELECT id
    FROM blk.escrow_surplus_refunds
    WHERE order_id = $1
      AND status = 'PENDING'
    ORDER BY id ASC
    LIMIT 1
    FOR UPDATE
)`
	if _, err := tx.ExecContext(ctx, query, orderID, refundTxHash); err != nil {
		return fmt.Errorf("mark surplus escrow refund completed for order %d: %w", orderID, err)
	}
	return nil
}

// RecordOnChainIssuanceOrderRefund idempotently records an on-chain escrow
// refund without a specific log index. Prefer RecordOnChainIssuanceOrderRefundWithLog
// when ingesting raw EVM logs so batched transactions preserve per-log uniqueness.
func RecordOnChainIssuanceOrderRefund(ctx context.Context, orderReference, refundTxHash, defaultReason, historyNote string) error {
	return RecordOnChainIssuanceOrderRefundWithLog(ctx, orderReference, refundTxHash, nil, defaultReason, historyNote)
}

// RecordOnChainIssuanceOrderRefundWithLog idempotently records an on-chain escrow
// refund (either operator-initiated or emergencyReclaim after 72h) and marks
// the order REFUNDED.
func RecordOnChainIssuanceOrderRefundWithLog(ctx context.Context, orderReference, refundTxHash string, logIndex *int, defaultReason, historyNote string) error {
	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderReference); err != nil {
			return err
		}

		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderReference)
		if err != nil {
			return err
		}

		if order.StatusId == int(server.IssuanceOrderStatusIdRefunded) {
			return nil
		}

		// Never transition an order to REFUNDED before its deposit has been ingested
		// into iss.issuance_order_payments: returning a retryable error lets the
		// watcher quarantine an out-of-order Refunded event until Deposited runs.
		if !order.PaymentProvider.Valid {
			return ErrOnChainRefundBeforeDeposit
		}

		// Never transition orders paid off-chain or orders whose shares were already
		// minted on-chain without burning them first, and do not consume their single
		// REFUND payment slot in iss.issuance_order_payments. When a surplus escrow
		// deposit was recorded in blk.escrow_surplus_refunds, mark it REFUNDED cleanly.
		if order.PaymentProvider.String != "ONCHAIN" {
			if err := markSurplusEscrowRefundCompleted(ctx, tx, order.Id, refundTxHash); err != nil {
				return err
			}
			logger.LogWarn(
				"⚠️ Surplus on-chain escrow refund %s observed on %s-paid order %s; marked surplus refund completed while leaving status %d intact",
				refundTxHash, order.PaymentProvider.String, orderReference, order.StatusId,
			)
			return nil
		}
		switch order.StatusId {
		case int(server.IssuanceOrderStatusIdDelivered),
			int(server.IssuanceOrderStatusIdClosed),
			int(server.IssuanceOrderStatusIdReversalInProgress),
			int(server.IssuanceOrderStatusIdReversalFailed):
			logger.LogWarn(
				"⚠️ Unexpected on-chain escrow refund %s observed on settled order %s (status=%d); leaving order intact",
				refundTxHash, orderReference, order.StatusId,
			)
			return nil
		}

		reason := defaultReason
		if order.RefundReason.Valid && order.RefundReason.String != "" {
			reason = order.RefundReason.String
		}
		if reason == "" {
			reason = "PLATFORM"
		}
		if historyNote == "" {
			historyNote = "On-chain escrow refund completed"
		}

		const insertRefundPayment = `
INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, tx_hash, log_index, recorded_by_user_id, created_at)
VALUES ($1, 'REFUND', 'ONCHAIN', $2, $3, $4, $5, NULL, now())
ON CONFLICT (order_id) WHERE (kind = 'REFUND') DO NOTHING`
		if _, err := tx.ExecContext(ctx, insertRefundPayment, order.Id, order.AmountDue, order.CurrencyCode, refundTxHash, logIndex); err != nil {
			return fmt.Errorf("insert on-chain refund payment for order %d: %w", order.Id, err)
		}
		var gotRefundProvider string
		if err := tx.QueryRowContext(
			ctx,
			`SELECT provider FROM iss.issuance_order_payments WHERE order_id = $1 AND kind = 'REFUND'`,
			order.Id,
		).Scan(&gotRefundProvider); err != nil {
			return fmt.Errorf("verify on-chain refund payment for order %d: %w", order.Id, err)
		}
		if gotRefundProvider != "ONCHAIN" {
			return fmt.Errorf("conflicting %s refund payment already recorded for order %d", gotRefundProvider, order.Id)
		}

		const updateOrder = `
UPDATE iss.issuance_orders
SET status_id = $2,
    refund_tx_hash = $3,
    refund_reason = $4,
    updated_at = now()
WHERE id = $1`
		if _, err := tx.ExecContext(ctx, updateOrder, order.Id, int(server.IssuanceOrderStatusIdRefunded), refundTxHash, reason); err != nil {
			return fmt.Errorf("mark order %d refunded: %w", order.Id, err)
		}

		return insertAutomatedOrderHistory(ctx, tx, order.Id, order.StatusId, int(server.IssuanceOrderStatusIdRefunded), historyNote, &refundTxHash)
	})
}

// ReconcileOnChainIssuanceOrderSettled idempotently reconciles an on-chain
// Settled event when the order has not yet been closed locally.
func ReconcileOnChainIssuanceOrderSettled(ctx context.Context, realEstateID int, orderReference, settleTxHash string) (newlyClosed bool, tokenAddress string, totalShares int64, err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockRealEstate(ctx, tx, realEstateID); err != nil {
			return err
		}
		if err := locks.LockIssuanceOrder(ctx, tx, orderReference); err != nil {
			return err
		}

		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderReference)
		if err != nil {
			return err
		}

		if !order.PaymentProvider.Valid {
			return ErrOnChainSettledBeforeDeposit
		}

		if order.PaymentProvider.String != "ONCHAIN" {
			newlyClosed = false
			return nil
		}

		switch order.StatusId {
		case int(server.IssuanceOrderStatusIdClosed),
			int(server.IssuanceOrderStatusIdDelivered),
			int(server.IssuanceOrderStatusIdReversalInProgress),
			int(server.IssuanceOrderStatusIdReversalFailed),
			int(server.IssuanceOrderStatusIdRefunded):
			newlyClosed = false
			return nil
		}

		const setDeliveryHash = `
UPDATE iss.issuance_orders
SET delivery_tx_hash = $2,
    status_id = $3,
    updated_at = now()
WHERE id = $1`
		deliveredStatus := int(server.IssuanceOrderStatusIdDelivered)
		if _, err := tx.ExecContext(ctx, setDeliveryHash, order.Id, settleTxHash, deliveredStatus); err != nil {
			return fmt.Errorf("reconcile delivered order %d: %w", order.Id, err)
		}
		if err := insertAutomatedOrderHistory(ctx, tx, order.Id, order.StatusId, deliveredStatus, "On-chain DvP settlement reconciled", &settleTxHash); err != nil {
			return err
		}

		closedStatus := int(server.IssuanceOrderStatusIdClosed)
		const closeOrder = `
UPDATE iss.issuance_orders
SET status_id = $2,
    updated_at = now()
WHERE id = $1`
		if _, err := tx.ExecContext(ctx, closeOrder, order.Id, closedStatus); err != nil {
			return fmt.Errorf("close reconciled order %d: %w", order.Id, err)
		}
		if err := insertAutomatedOrderHistory(ctx, tx, order.Id, deliveredStatus, closedStatus, "nothing left to do on this order", &settleTxHash); err != nil {
			return err
		}

		const assetInfo = `
SELECT COALESCE(re.contract_address, ''), sc.total_shares::bigint
FROM ass.real_estate re
JOIN ass.real_estate_shares_config sc ON sc.real_estate_id = re.id
WHERE re.id = $1`
		if err := tx.QueryRowContext(ctx, assetInfo, realEstateID).Scan(&tokenAddress, &totalShares); err != nil {
			return fmt.Errorf("read asset info for reconciled order %d: %w", order.Id, err)
		}

		newlyClosed = true
		return nil
	})
	return newlyClosed, tokenAddress, totalShares, err
}

// StalledOnChainOrderDTO identifies an ONCHAIN-paid order whose background
// settlement or automatic refund was interrupted before broadcasting a tx.
type StalledOnChainOrderDTO struct {
	OrderReference string
	NeedsRefund    bool
}

// ListStalledOnChainOrders returns ONCHAIN-paid orders stuck in PAYMENT_CONFIRMED
// (without delivery_tx_hash) or REFUND_PENDING (without refund_tx_hash) for at
// least minAge so a restarted process can resume background execution even if
// the block cursor already advanced past the deposit block.
func ListStalledOnChainOrders(ctx context.Context, minAge time.Duration) ([]StalledOnChainOrderDTO, error) {
	cutoffSeconds := minAge.Seconds()
	if cutoffSeconds < 0 {
		cutoffSeconds = 0
	}

	const query = `
SELECT o.order_reference, (o.status_id = $2) AS needs_refund
FROM iss.issuance_orders o
WHERE (
      (o.status_id = $1 AND o.delivery_tx_hash IS NULL AND EXISTS (
          SELECT 1
          FROM iss.issuance_order_payments p
          WHERE p.order_id = o.id
            AND p.kind = 'PAYMENT'
            AND p.provider IN ('ONCHAIN', 'MANUAL')
      ))
   OR (o.status_id = $2 AND o.refund_tx_hash IS NULL AND EXISTS (
          SELECT 1
          FROM iss.issuance_order_payments p
          WHERE p.order_id = o.id
            AND p.kind = 'PAYMENT'
            AND p.provider = 'ONCHAIN'
      ))
  )
  AND o.updated_at <= now() - ($3 * interval '1 second')
ORDER BY o.id ASC
LIMIT 100
`
	rows, err := globals.DB.QueryContext(
		ctx,
		query,
		int(server.IssuanceOrderStatusIdPaymentConfirmed),
		int(server.IssuanceOrderStatusIdRefundPending),
		cutoffSeconds,
	)
	if err != nil {
		return nil, fmt.Errorf("list stalled on-chain orders: %w", err)
	}
	defer rows.Close()

	var out []StalledOnChainOrderDTO
	for rows.Next() {
		var row StalledOnChainOrderDTO
		if err := rows.Scan(&row.OrderReference, &row.NeedsRefund); err != nil {
			return nil, fmt.Errorf("scan stalled on-chain order: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stalled on-chain orders: %w", err)
	}
	return out, nil
}
