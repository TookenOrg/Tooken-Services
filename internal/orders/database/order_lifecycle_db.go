package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/locks"
	"github.com/TookenOrg/tooken-services/internal/utils"
)

// Issuance order status IDs as defined in iss.issuance_order_statuses.
const (
	OrderStatusCreated            int = 1
	OrderStatusAwaitingPayment    int = 2
	OrderStatusPaymentConfirmed   int = 4
	OrderStatusClosed             int = 5
	OrderStatusCancelled          int = 6
	OrderStatusExpired            int = 7
	OrderStatusDeliveryInProgress int = 8
	OrderStatusDeliveryFailed     int = 9
	OrderStatusDelivered          int = 10
	OrderStatusReversalInProgress int = 11
	OrderStatusReversalFailed     int = 12
	OrderStatusRefundPending      int = 13
	OrderStatusRefunded           int = 14
)

var (
	ErrOrderForbidden           = errors.New("caller is not allowed to act on this order")
	ErrOrderCannotCancel        = errors.New("order cannot be cancelled")
	ErrOrderCannotRetryDelivery = errors.New("order is not in a retryable delivery state")
	ErrOrderCannotRefund        = errors.New("order cannot be refunded")
	ErrOrderNotAwaitingPayment  = errors.New("order is not awaiting payment")
	ErrInvestorWalletNotLinked  = errors.New("investor has no linked external wallet")
	ErrOrderMissingEscrowConfig = errors.New("order is missing payout wallet or token contract address")
)

// OrderQuoteInputsDTO holds all fields required to construct an on-chain DvP
// payment quote or relay an EIP-3009 authorization for an unpaid order.
type OrderQuoteInputsDTO struct {
	OrderID                int64
	OrderReference         string
	UserID                 int
	AssetID                int
	AssetStatusID          int
	AssetDeleted           bool
	StatusID               int
	Quantity               int
	CurrencyCode           string
	GrossAmount            string
	FeeAmount              string
	AmountDue              string
	ReservationExpiresAt   time.Time
	ReservationExpired     bool
	PayoutWalletAddress    sql.NullString
	SecurityTokenAddress   sql.NullString
	InvestorWallet         sql.NullString
	InvestorCustody        sql.NullString
	WalletRotationReserved bool
	PaymentProvider        sql.NullString
	PaymentTxHash          sql.NullString
}

// GetOrderQuoteInputs loads the order, its asset token contract, and the
// investor's active wallet for on-chain quote generation or EIP-3009 relay.
// Returns ErrOrderNotFound if the order does not exist or is owned by another user.
func GetOrderQuoteInputs(ctx context.Context, orderRef string, userID int) (OrderQuoteInputsDTO, error) {
	const query = `
SELECT
	ord.id,
	ord.order_reference,
	ord.user_id,
	ord.asset_id,
	COALESCE(ass.status_id, 0),
	COALESCE(ass.deleted_at IS NOT NULL, true),
	ord.status_id,
	ord.quantity,
	COALESCE(ord.currency_code, ''),
	COALESCE(ord.gross_amount::text, ''),
	COALESCE(ord.fee_amount::text, ''),
	COALESCE(ord.amount_due::text, ''),
	ord.reservation_expires_at,
	COALESCE(ord.reservation_expires_at <= clock_timestamp(), false),
	ord.payout_wallet_address,
	ass.contract_address,
	uw.wallet_address,
	uw.custody,
	EXISTS (
		SELECT 1
		FROM blk.wallet_challenge wc
		WHERE wc.user_id = ord.user_id
		  AND wc.consumed_at IS NULL
		  AND (
			  wc.onchain_started = true
			  OR (wc.reserved_at IS NOT NULL AND wc.reserved_at > clock_timestamp() - interval '15 minutes')
		  )
	),
	pay.provider,
	pay.tx_hash
FROM iss.issuance_orders ord
LEFT JOIN ass.real_estate ass ON ass.id = ord.asset_id
LEFT JOIN blk.user_wallet uw ON uw.user_id = ord.user_id AND uw.is_active = true
LEFT JOIN iss.issuance_order_payments pay ON pay.order_id = ord.id AND pay.kind = 'PAYMENT'
WHERE ord.order_reference = $1 AND ord.user_id = $2
`

	var (
		out       OrderQuoteInputsDTO
		expiresAt sql.NullTime
	)
	err := globals.DB.QueryRowContext(ctx, query, orderRef, userID).Scan(
		&out.OrderID,
		&out.OrderReference,
		&out.UserID,
		&out.AssetID,
		&out.AssetStatusID,
		&out.AssetDeleted,
		&out.StatusID,
		&out.Quantity,
		&out.CurrencyCode,
		&out.GrossAmount,
		&out.FeeAmount,
		&out.AmountDue,
		&expiresAt,
		&out.ReservationExpired,
		&out.PayoutWalletAddress,
		&out.SecurityTokenAddress,
		&out.InvestorWallet,
		&out.InvestorCustody,
		&out.WalletRotationReserved,
		&out.PaymentProvider,
		&out.PaymentTxHash,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return OrderQuoteInputsDTO{}, ErrOrderNotFound
	}
	if err != nil {
		return OrderQuoteInputsDTO{}, fmt.Errorf("read quote inputs for order %s: %w", orderRef, err)
	}
	if expiresAt.Valid {
		out.ReservationExpiresAt = expiresAt.Time
	}
	return out, nil
}

// ListLapsedAwaitingPaymentOrders returns references of orders still stored in
// AWAITING_PAYMENT whose reservation deadline has passed.
func ListLapsedAwaitingPaymentOrders(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	const query = `
SELECT order_reference
FROM iss.issuance_orders
WHERE status_id = $1
  AND reservation_expires_at <= clock_timestamp()
ORDER BY reservation_expires_at ASC, id ASC
LIMIT $2
`

	rows, err := globals.DB.QueryContext(ctx, query, OrderStatusAwaitingPayment, limit)
	if err != nil {
		return nil, fmt.Errorf("list lapsed awaiting-payment orders: %w", err)
	}
	defer rows.Close()

	var refs []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, fmt.Errorf("scan lapsed order reference: %w", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lapsed order references: %w", err)
	}
	return refs, nil
}

// MarkOrderExpired transitions a lapsed AWAITING_PAYMENT order to EXPIRED under
// the order row lock if it has still not received any payment.
func MarkOrderExpired(ctx context.Context, orderRef string) (expired bool, err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			if errors.Is(err, locks.ErrOrderNotFound) {
				return nil
			}
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		if order.StatusId != OrderStatusAwaitingPayment || !order.ReservationExpired || order.PaymentProvider.Valid {
			return nil
		}
		if err := UpdateIssuanceOrderStatus(ctx, tx, order.Id, OrderStatusExpired); err != nil {
			return err
		}
		if err := InsertIssuanceOrderHistory(
			ctx, tx, order.Id,
			OrderStatusAwaitingPayment, OrderStatusExpired,
			nil, "reservation expired without payment", nil,
		); err != nil {
			return err
		}
		expired = true
		return nil
	})
	return expired, err
}

// InspectCancelIssuanceOrder verifies ownership and whether an order can still
// be cancelled before running an on-chain escrow check.
func InspectCancelIssuanceOrder(ctx context.Context, orderRef string, callerUserID int, isAdmin bool) (alreadyCancelled bool, ownerUserID int, err error) {
	const query = `
SELECT
	ord.user_id,
	ord.status_id,
	COALESCE(ord.reservation_expires_at <= clock_timestamp(), false),
	pay.provider
FROM iss.issuance_orders ord
LEFT JOIN iss.issuance_order_payments pay ON pay.order_id = ord.id AND pay.kind = 'PAYMENT'
WHERE ord.order_reference = $1
`
	var (
		statusID        int
		expired         bool
		paymentProvider sql.NullString
	)
	err = globals.DB.QueryRowContext(ctx, query, orderRef).Scan(&ownerUserID, &statusID, &expired, &paymentProvider)
	if errors.Is(err, sql.ErrNoRows) {
		return false, 0, ErrOrderNotFound
	}
	if err != nil {
		return false, 0, fmt.Errorf("inspect order %s for cancellation: %w", orderRef, err)
	}
	if !isAdmin && ownerUserID != callerUserID {
		return false, 0, ErrOrderForbidden
	}
	if statusID == OrderStatusCancelled {
		return true, ownerUserID, nil
	}
	if statusID != OrderStatusAwaitingPayment || expired || paymentProvider.Valid {
		return false, ownerUserID, fmt.Errorf("%w: order status is %d (expired=%t)", ErrOrderCannotCancel, statusID, expired)
	}
	return false, ownerUserID, nil
}

// CommitCancelIssuanceOrder transitions an unpaid, non-expired order to CANCELLED
// under the order row lock. Idempotent when already CANCELLED.
func CommitCancelIssuanceOrder(ctx context.Context, orderRef string, actorUserID int) error {
	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		if order.StatusId == OrderStatusCancelled {
			return nil
		}
		if order.StatusId != OrderStatusAwaitingPayment || order.ReservationExpired || order.PaymentProvider.Valid {
			return fmt.Errorf("%w: order is no longer awaiting payment", ErrOrderCannotCancel)
		}
		if err := UpdateIssuanceOrderStatus(ctx, tx, order.Id, OrderStatusCancelled); err != nil {
			return err
		}
		return InsertIssuanceOrderHistory(
			ctx, tx, order.Id,
			OrderStatusAwaitingPayment, OrderStatusCancelled,
			&actorUserID, "order cancelled before payment", nil,
		)
	})
}

// RetryInspectionDTO summarizes an order's delivery state before checking any
// previously broadcast delivery transaction on-chain.
type RetryInspectionDTO struct {
	OrderID         int64
	AssetID         int
	Quantity        int
	StatusID        int
	IsStale         bool
	PaymentProvider string
	DeliveryTxHash  sql.NullString
	DeliveryTxNonce sql.NullInt64
	DeliveryRawTx   []byte
	TokenAddress    sql.NullString
	InvestorWallet  sql.NullString
	TotalShares     int64
}

// InspectRetryDelivery reads the order fields required to validate an admin
// delivery retry without holding a database lock across RPC calls.
func InspectRetryDelivery(ctx context.Context, orderRef string) (RetryInspectionDTO, error) {
	const query = `
SELECT
	ord.id,
	ord.asset_id,
	ord.quantity,
	ord.status_id,
	COALESCE(ord.updated_at <= clock_timestamp() - interval '2 minutes', false),
	COALESCE(pay.provider, ''),
	ord.delivery_tx_hash,
	ord.delivery_tx_nonce,
	ord.delivery_raw_tx,
	ass.contract_address,
	uw.wallet_address,
	COALESCE(sc.total_shares, 0)
FROM iss.issuance_orders ord
LEFT JOIN iss.issuance_order_payments pay ON pay.order_id = ord.id AND pay.kind = 'PAYMENT'
LEFT JOIN ass.real_estate ass ON ass.id = ord.asset_id
LEFT JOIN ass.real_estate_shares_config sc ON sc.real_estate_id = ord.asset_id
LEFT JOIN blk.user_wallet uw ON uw.user_id = ord.user_id AND uw.is_active = true
WHERE ord.order_reference = $1
`

	var out RetryInspectionDTO
	err := globals.DB.QueryRowContext(ctx, query, orderRef).Scan(
		&out.OrderID,
		&out.AssetID,
		&out.Quantity,
		&out.StatusID,
		&out.IsStale,
		&out.PaymentProvider,
		&out.DeliveryTxHash,
		&out.DeliveryTxNonce,
		&out.DeliveryRawTx,
		&out.TokenAddress,
		&out.InvestorWallet,
		&out.TotalShares,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return RetryInspectionDTO{}, ErrOrderNotFound
	}
	if err != nil {
		return RetryInspectionDTO{}, fmt.Errorf("inspect order %s for delivery retry: %w", orderRef, err)
	}
	return out, nil
}

// CommitRetryDelivery either finalizes an order whose previous delivery
// transaction was confirmed on-chain, or resets a failed order back to
// PAYMENT_CONFIRMED with delivery_tx_hash cleared so Deliver can run again.
func CommitRetryDelivery(ctx context.Context, orderRef string, adminUserID int, alreadyConfirmedOnChain bool) (needsDeliver bool, err error) {
	return commitRetryDelivery(ctx, orderRef, adminUserID, nil, "", alreadyConfirmedOnChain)
}

// CommitRetryDeliveryMatchingHash behaves like CommitRetryDelivery while also
// verifying under row lock that delivery_tx_hash still equals expectedTxHash,
// preventing a retry from wiping a live worker's newly recorded mint/settle tx.
func CommitRetryDeliveryMatchingHash(ctx context.Context, orderRef string, adminUserID int, expectedTxHash sql.NullString, alreadyConfirmedOnChain bool) (needsDeliver bool, err error) {
	return commitRetryDelivery(ctx, orderRef, adminUserID, &expectedTxHash, "", alreadyConfirmedOnChain)
}

// CommitRetryDeliveryWithResolvedHash finalizes or resets an order for retry
// while persisting resolvedTxHash as the canonical settlement transaction hash
// when an order was settled on-chain by a transaction other than expectedTxHash.
func CommitRetryDeliveryWithResolvedHash(ctx context.Context, orderRef string, adminUserID int, expectedTxHash sql.NullString, resolvedTxHash string, alreadyConfirmedOnChain bool) (needsDeliver bool, err error) {
	return commitRetryDelivery(ctx, orderRef, adminUserID, &expectedTxHash, resolvedTxHash, alreadyConfirmedOnChain)
}

func actorIDPtr(userID int) *int {
	if userID <= 0 {
		return nil
	}
	v := userID
	return &v
}

func commitRetryDelivery(ctx context.Context, orderRef string, adminUserID int, expectedTxHash *sql.NullString, resolvedTxHash string, alreadyConfirmedOnChain bool) (needsDeliver bool, err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		if order.StatusId == OrderStatusClosed || order.StatusId == OrderStatusDelivered {
			needsDeliver = false
			return nil
		}
		if expectedTxHash != nil && order.DeliveryTxHash != *expectedTxHash {
			return fmt.Errorf("%w: delivery transaction changed concurrently", ErrOrderCannotRetryDelivery)
		}

		actor := actorIDPtr(adminUserID)
		if alreadyConfirmedOnChain {
			txHash := strings.TrimSpace(resolvedTxHash)
			if txHash == "" && order.DeliveryTxHash.Valid {
				txHash = order.DeliveryTxHash.String
			}
			if txHash == "" {
				return fmt.Errorf("%w: missing confirmed delivery transaction hash", ErrOrderCannotRetryDelivery)
			}
			if err := InsertIssuanceOrderHistory(
				ctx, tx, order.Id,
				order.StatusId, OrderStatusDelivered,
				actor, "previous delivery transaction confirmed on-chain", &txHash,
			); err != nil {
				return err
			}
			if err := InsertIssuanceOrderHistory(
				ctx, tx, order.Id,
				OrderStatusDelivered, OrderStatusClosed,
				actor, "issuance order settled", &txHash,
			); err != nil {
				return err
			}
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE iss.issuance_orders SET status_id = $2, delivery_tx_hash = $3, updated_at = now() WHERE id = $1`,
				order.Id, OrderStatusClosed, txHash,
			); err != nil {
				return fmt.Errorf("finalize confirmed retry on order %d: %w", order.Id, err)
			}
			needsDeliver = false
			return nil
		}

		if order.StatusId == OrderStatusPaymentConfirmed && !order.DeliveryTxHash.Valid {
			needsDeliver = true
			return nil
		}
		if order.StatusId != OrderStatusDeliveryFailed && order.StatusId != OrderStatusDeliveryInProgress && order.StatusId != OrderStatusPaymentConfirmed {
			return fmt.Errorf("%w: status %d cannot be retried", ErrOrderCannotRetryDelivery, order.StatusId)
		}
		if !order.PaymentProvider.Valid || (order.PaymentProvider.String != "MANUAL" && order.PaymentProvider.String != "ONCHAIN") {
			return fmt.Errorf("%w: order has unsupported or missing payment provider", ErrOrderCannotRetryDelivery)
		}
		if order.StatusId == OrderStatusDeliveryInProgress && !order.DeliveryTxHash.Valid && !order.IsStale {
			return fmt.Errorf("%w: delivery worker is currently active", ErrOrderCannotRetryDelivery)
		}

		if _, err := tx.ExecContext(
			ctx,
			`UPDATE iss.issuance_orders SET status_id = $2, delivery_tx_hash = NULL, delivery_tx_nonce = NULL, delivery_raw_tx = NULL, updated_at = now() WHERE id = $1`,
			order.Id, OrderStatusPaymentConfirmed,
		); err != nil {
			return fmt.Errorf("reset order %d for delivery retry: %w", order.Id, err)
		}
		if order.StatusId != OrderStatusPaymentConfirmed {
			if err := InsertIssuanceOrderHistory(
				ctx, tx, order.Id,
				order.StatusId, OrderStatusPaymentConfirmed,
				actor, "delivery retry requested by admin", nil,
			); err != nil {
				return err
			}
		}
		needsDeliver = true
		return nil
	})
	return needsDeliver, err
}

// RefundInspectionDTO holds the state required to choose the right refund path
// (manual off-chain refund, escrow refund, or ERC-3643 burn + off-chain refund).
type RefundInspectionDTO struct {
	OrderID         int64
	UserID          int
	AssetID         int
	AssetStatusID   int
	Quantity        int
	StatusID        int
	IsStale         bool
	CurrencyCode    string
	GrossAmount     string
	AmountDue       string
	PaymentProvider string
	RefundReason    sql.NullString
	RefundTxHash    sql.NullString
	ReversalTxHash  sql.NullString
	ReversalTxNonce sql.NullInt64
	ReversalRawTx   []byte
	TokenAddress    sql.NullString
	InvestorWallet  sql.NullString
}

// InspectRefundOrder loads the order, asset status, token contract, and investor
// wallet before executing any on-chain refund or burn call.
func InspectRefundOrder(ctx context.Context, orderRef string) (RefundInspectionDTO, error) {
	const query = `
SELECT
	ord.id,
	ord.user_id,
	ord.asset_id,
	COALESCE(ass.status_id, 0),
	ord.quantity,
	ord.status_id,
	COALESCE(ord.updated_at <= clock_timestamp() - interval '2 minutes', false),
	COALESCE(ord.currency_code, ''),
	COALESCE(ord.gross_amount::text, ''),
	COALESCE(ord.amount_due::text, ''),
	COALESCE(pay.provider, ''),
	ord.refund_reason,
	ord.refund_tx_hash,
	ord.reversal_tx_hash,
	ord.reversal_tx_nonce,
	ord.reversal_raw_tx,
	ass.contract_address,
	uw.wallet_address
FROM iss.issuance_orders ord
LEFT JOIN iss.issuance_order_payments pay ON pay.order_id = ord.id AND pay.kind = 'PAYMENT'
LEFT JOIN ass.real_estate ass ON ass.id = ord.asset_id
LEFT JOIN blk.user_wallet uw ON uw.user_id = ord.user_id AND uw.is_active = true
WHERE ord.order_reference = $1
`

	var out RefundInspectionDTO
	err := globals.DB.QueryRowContext(ctx, query, orderRef).Scan(
		&out.OrderID,
		&out.UserID,
		&out.AssetID,
		&out.AssetStatusID,
		&out.Quantity,
		&out.StatusID,
		&out.IsStale,
		&out.CurrencyCode,
		&out.GrossAmount,
		&out.AmountDue,
		&out.PaymentProvider,
		&out.RefundReason,
		&out.RefundTxHash,
		&out.ReversalTxHash,
		&out.ReversalTxNonce,
		&out.ReversalRawTx,
		&out.TokenAddress,
		&out.InvestorWallet,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return RefundInspectionDTO{}, ErrOrderNotFound
	}
	if err != nil {
		return RefundInspectionDTO{}, fmt.Errorf("inspect order %s for refund: %w", orderRef, err)
	}
	return out, nil
}

// CommitManualUndeliveredRefund records an off-chain refund for a MANUAL-paid
// order whose shares have not been delivered, setting refund_reason and status REFUNDED.
func CommitManualUndeliveredRefund(ctx context.Context, orderRef, reason string, adminUserID int) error {
	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		if order.StatusId == OrderStatusRefunded {
			return nil
		}
		if !order.PaymentProvider.Valid || order.PaymentProvider.String != "MANUAL" {
			return fmt.Errorf("%w: manual refund requires MANUAL payment provider", ErrOrderCannotRefund)
		}
		if order.StatusId != OrderStatusPaymentConfirmed &&
			order.StatusId != OrderStatusDeliveryFailed &&
			order.StatusId != OrderStatusRefundPending {
			return fmt.Errorf("%w: status %d cannot be refunded without share reversal", ErrOrderCannotRefund, order.StatusId)
		}

		refundAmount := order.GrossAmount
		if reason == "PLATFORM" {
			refundAmount = order.AmountDue
		}

		const insertRefund = `
INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, recorded_by_user_id)
VALUES ($1, 'REFUND', 'MANUAL', $2, $3, $4)
ON CONFLICT DO NOTHING
`
		if _, err := tx.ExecContext(ctx, insertRefund, order.Id, refundAmount, order.CurrencyCode, adminUserID); err != nil {
			return fmt.Errorf("insert manual refund for order %d: %w", order.Id, err)
		}
		if err := verifyOrderRefundProvider(ctx, tx, order.Id, "MANUAL"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE iss.issuance_orders SET status_id = $2, refund_reason = $3, updated_at = now() WHERE id = $1`,
			order.Id, OrderStatusRefunded, reason,
		); err != nil {
			return fmt.Errorf("mark order %d refunded: %w", order.Id, err)
		}
		return InsertIssuanceOrderHistory(
			ctx, tx, order.Id,
			order.StatusId, OrderStatusRefunded,
			&adminUserID, "manual order refund recorded", nil,
		)
	})
}

// PrepareEscrowRefund moves an unsettled ONCHAIN-paid order into REFUND_PENDING
// (if not already there) and clears any reverted refund_tx_hash when requested.
func PrepareEscrowRefund(ctx context.Context, orderRef, reason string, adminUserID int, clearRevertedHash bool) (orderID int64, existingTxHash string, err error) {
	return prepareEscrowRefund(ctx, orderRef, reason, adminUserID, nil, clearRevertedHash)
}

// PrepareEscrowRefundMatchingHash behaves like PrepareEscrowRefund while also
// verifying under row lock that refund_tx_hash still equals expectedTxHash
// before clearing a reverted transaction hash.
func PrepareEscrowRefundMatchingHash(ctx context.Context, orderRef, reason string, adminUserID int, expectedTxHash sql.NullString, clearRevertedHash bool) (orderID int64, existingTxHash string, err error) {
	return prepareEscrowRefund(ctx, orderRef, reason, adminUserID, &expectedTxHash, clearRevertedHash)
}

func prepareEscrowRefund(ctx context.Context, orderRef, reason string, adminUserID int, expectedTxHash *sql.NullString, clearRevertedHash bool) (orderID int64, existingTxHash string, err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		orderID = order.Id
		if order.StatusId == OrderStatusRefunded {
			return nil
		}
		if !order.PaymentProvider.Valid || order.PaymentProvider.String != "ONCHAIN" {
			return fmt.Errorf("%w: escrow refund requires ONCHAIN payment provider", ErrOrderCannotRefund)
		}
		if order.StatusId != OrderStatusPaymentConfirmed &&
			order.StatusId != OrderStatusDeliveryFailed &&
			order.StatusId != OrderStatusRefundPending {
			return fmt.Errorf("%w: status %d is not eligible for escrow refund", ErrOrderCannotRefund, order.StatusId)
		}
		if clearRevertedHash && expectedTxHash != nil && order.RefundTxHash != *expectedTxHash {
			return fmt.Errorf("%w: escrow refund transaction changed concurrently", ErrOrderCannotRefund)
		}

		if order.RefundTxHash.Valid && !clearRevertedHash {
			existingTxHash = order.RefundTxHash.String
		}

		if clearRevertedHash {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE iss.issuance_orders SET status_id = $2, refund_reason = $3, refund_tx_hash = NULL, updated_at = now() WHERE id = $1`,
				order.Id, OrderStatusRefundPending, reason,
			); err != nil {
				return fmt.Errorf("prepare escrow refund for order %d: %w", order.Id, err)
			}
		} else {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE iss.issuance_orders SET status_id = $2, refund_reason = $3, updated_at = now() WHERE id = $1`,
				order.Id, OrderStatusRefundPending, reason,
			); err != nil {
				return fmt.Errorf("prepare escrow refund for order %d: %w", order.Id, err)
			}
		}

		if order.StatusId != OrderStatusRefundPending {
			if err := InsertIssuanceOrderHistory(
				ctx, tx, order.Id,
				order.StatusId, OrderStatusRefundPending,
				actorIDPtr(adminUserID), "on-chain escrow refund initiated", nil,
			); err != nil {
				return err
			}
		}
		return nil
	})
	return orderID, existingTxHash, err
}

// RecordEscrowRefundHash stores refund_tx_hash on the order before broadcasting
// TookenDvPEscrow.refund(orderKey).
func RecordEscrowRefundHash(ctx context.Context, orderID int64, txHash string) error {
	res, err := globals.DB.ExecContext(
		ctx,
		`UPDATE iss.issuance_orders SET refund_tx_hash = $2, updated_at = now() WHERE id = $1 AND status_id = $3 AND refund_tx_hash IS NULL`,
		orderID, txHash, OrderStatusRefundPending,
	)
	if err != nil {
		return fmt.Errorf("record escrow refund hash on order %d: %w", orderID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("record escrow refund hash on order %d: %w", orderID, err)
	}
	if n == 0 {
		return fmt.Errorf("%w: order %d is no longer awaiting escrow refund hash", ErrOrderCannotRefund, orderID)
	}
	return nil
}

// ClearUnsentEscrowRefundHash clears refund_tx_hash on an order in
// REFUND_PENDING when SendRefundOrder failed before reaching the network,
// guarded by expectedTxHash so a concurrent worker's hash is never wiped.
func ClearUnsentEscrowRefundHash(ctx context.Context, orderID int64, expectedTxHash string) error {
	if strings.TrimSpace(expectedTxHash) == "" {
		return nil
	}
	_, err := globals.DB.ExecContext(
		ctx,
		`UPDATE iss.issuance_orders SET refund_tx_hash = NULL, updated_at = now() WHERE id = $1 AND status_id = $2 AND refund_tx_hash = $3`,
		orderID, OrderStatusRefundPending, expectedTxHash,
	)
	if err != nil {
		return fmt.Errorf("clear unsent escrow refund hash on order %d: %w", orderID, err)
	}
	return nil
}

// CompleteEscrowRefund finalizes an ONCHAIN escrow refund once RefundReceipt
// confirms the Refunded event on-chain.
func CompleteEscrowRefund(ctx context.Context, orderRef, reason, txHash string, adminUserID int) error {
	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		if order.StatusId == OrderStatusRefunded {
			return nil
		}

		const insertRefund = `
INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, tx_hash)
VALUES ($1, 'REFUND', 'ONCHAIN', $2, $3, $4)
ON CONFLICT DO NOTHING
`
		if _, err := tx.ExecContext(ctx, insertRefund, order.Id, order.AmountDue, order.CurrencyCode, txHash); err != nil {
			return fmt.Errorf("insert on-chain refund for order %d: %w", order.Id, err)
		}
		if err := verifyOrderRefundProvider(ctx, tx, order.Id, "ONCHAIN"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE iss.issuance_orders SET status_id = $2, refund_reason = $3, refund_tx_hash = $4, updated_at = now() WHERE id = $1`,
			order.Id, OrderStatusRefunded, reason, txHash,
		); err != nil {
			return fmt.Errorf("mark order %d refunded: %w", order.Id, err)
		}
		return InsertIssuanceOrderHistory(
			ctx, tx, order.Id,
			order.StatusId, OrderStatusRefunded,
			actorIDPtr(adminUserID), "escrow deposit refunded on-chain", &txHash,
		)
	})
}

// PrepareShareReversal locks the asset and the order (in the canonical lock order
// LockRealEstate -> LockIssuanceOrder), verifies the asset is still in fundraising
// (not funded/closed), and transitions the order into REVERSAL_IN_PROGRESS.
func PrepareShareReversal(ctx context.Context, assetID int, orderRef string, adminUserID int, clearRevertedHash bool) (orderID int64, existingTxHash string, err error) {
	orderID, existingTxHash, _, err = prepareShareReversal(ctx, assetID, orderRef, "", adminUserID, nil, clearRevertedHash)
	return orderID, existingTxHash, err
}

// PrepareShareReversalMatchingHash behaves like PrepareShareReversal while also
// verifying under row lock that reversal_tx_hash still equals expectedTxHash
// before clearing a reverted burn transaction hash and returning the investor's
// active wallet locked against concurrent wallet rotation.
func PrepareShareReversalMatchingHash(ctx context.Context, assetID int, orderRef string, adminUserID int, expectedTxHash sql.NullString, clearRevertedHash bool) (orderID int64, existingTxHash string, targetWallet string, err error) {
	return prepareShareReversal(ctx, assetID, orderRef, "", adminUserID, &expectedTxHash, clearRevertedHash)
}

// PrepareShareReversalWithReason behaves like PrepareShareReversalMatchingHash
// while also persisting refund_reason up front so crash recovery after a mined
// burn knows whether to record a PLATFORM or INVESTOR_REQUEST refund amount.
func PrepareShareReversalWithReason(ctx context.Context, assetID int, orderRef, reason string, adminUserID int, expectedTxHash sql.NullString, clearRevertedHash bool) (orderID int64, existingTxHash string, targetWallet string, err error) {
	return prepareShareReversal(ctx, assetID, orderRef, reason, adminUserID, &expectedTxHash, clearRevertedHash)
}

func prepareShareReversal(ctx context.Context, assetID int, orderRef, reason string, adminUserID int, expectedTxHash *sql.NullString, clearRevertedHash bool) (orderID int64, existingTxHash string, targetWallet string, err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockRealEstate(ctx, tx, assetID); err != nil {
			return err
		}
		asset, err := locks.ReadLockedRealEstate(ctx, tx, assetID)
		if err != nil {
			return err
		}
		if asset.StatusID != assetsDb.StatusFundraising {
			return fmt.Errorf("%w: asset is no longer in fundraising", ErrOrderCannotRefund)
		}

		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		orderID = order.Id
		if order.StatusId == OrderStatusRefunded {
			return nil
		}
		if !order.PaymentProvider.Valid || order.PaymentProvider.String != "MANUAL" {
			return fmt.Errorf("%w: settled order reversal requires MANUAL payment provider", ErrOrderCannotRefund)
		}
		if order.StatusId != OrderStatusClosed &&
			order.StatusId != OrderStatusDelivered &&
			order.StatusId != OrderStatusReversalInProgress &&
			order.StatusId != OrderStatusReversalFailed {
			return fmt.Errorf("%w: status %d is not eligible for share reversal", ErrOrderCannotRefund, order.StatusId)
		}
		if order.StatusId == OrderStatusReversalInProgress && !order.ReversalTxHash.Valid && !order.IsStale {
			return fmt.Errorf("%w: share reversal worker is currently active", ErrOrderCannotRefund)
		}
		if clearRevertedHash && expectedTxHash != nil && order.ReversalTxHash != *expectedTxHash {
			return fmt.Errorf("%w: share reversal transaction changed concurrently", ErrOrderCannotRefund)
		}

		var lockedUserID int
		if err := tx.QueryRowContext(ctx, `SELECT id FROM usr.users WHERE id = $1 FOR UPDATE`, order.UserId).Scan(&lockedUserID); err != nil {
			return fmt.Errorf("lock user %d for share reversal: %w", order.UserId, err)
		}
		var walletRotationReserved bool
		if err := tx.QueryRowContext(
			ctx,
			`SELECT EXISTS (
				SELECT 1 FROM blk.wallet_challenge
				WHERE user_id = $1
				  AND consumed_at IS NULL
				  AND (
				      onchain_started = true
				      OR (reserved_at IS NOT NULL AND reserved_at > clock_timestamp() - interval '15 minutes')
				  )
			)`,
			order.UserId,
		).Scan(&walletRotationReserved); err != nil {
			return fmt.Errorf("check wallet rotation for user %d: %w", order.UserId, err)
		}
		if walletRotationReserved {
			return fmt.Errorf("%w: investor wallet rotation is currently in progress", ErrOrderCannotRefund)
		}
		if err := tx.QueryRowContext(
			ctx,
			`SELECT wallet_address FROM blk.user_wallet WHERE user_id = $1 AND is_active = true LIMIT 1`,
			order.UserId,
		).Scan(&targetWallet); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read active wallet for user %d: %w", order.UserId, err)
		}

		if order.ReversalTxHash.Valid && !clearRevertedHash {
			existingTxHash = order.ReversalTxHash.String
		}

		trimmedReason := strings.TrimSpace(reason)
		if clearRevertedHash {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE iss.issuance_orders SET status_id = $2, refund_reason = COALESCE(NULLIF($3, ''), refund_reason), reversal_tx_hash = NULL, reversal_tx_nonce = NULL, reversal_raw_tx = NULL, updated_at = now() WHERE id = $1`,
				order.Id, OrderStatusReversalInProgress, trimmedReason,
			); err != nil {
				return fmt.Errorf("prepare share reversal for order %d: %w", order.Id, err)
			}
		} else if order.StatusId != OrderStatusReversalInProgress || trimmedReason != "" {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE iss.issuance_orders SET status_id = $2, refund_reason = COALESCE(NULLIF($3, ''), refund_reason), updated_at = now() WHERE id = $1`,
				order.Id, OrderStatusReversalInProgress, trimmedReason,
			); err != nil {
				return fmt.Errorf("prepare share reversal for order %d: %w", order.Id, err)
			}
		}

		if order.StatusId != OrderStatusReversalInProgress {
			if err := InsertIssuanceOrderHistory(
				ctx, tx, order.Id,
				order.StatusId, OrderStatusReversalInProgress,
				actorIDPtr(adminUserID), "share reversal burn initiated", nil,
			); err != nil {
				return err
			}
		}
		return nil
	})
	return orderID, existingTxHash, targetWallet, err
}

// RecordReversalHash stores reversal_tx_hash on the order before broadcasting
// Token.burn(wallet, shares).
func RecordReversalHash(ctx context.Context, orderID int64, txHash string) error {
	res, err := globals.DB.ExecContext(
		ctx,
		`UPDATE iss.issuance_orders SET reversal_tx_hash = $2, updated_at = now() WHERE id = $1 AND status_id = $3 AND reversal_tx_hash IS NULL`,
		orderID, txHash, OrderStatusReversalInProgress,
	)
	if err != nil {
		return fmt.Errorf("record reversal hash on order %d: %w", orderID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("record reversal hash on order %d: %w", orderID, err)
	}
	if n == 0 {
		return fmt.Errorf("%w: order %d is no longer awaiting reversal hash", ErrOrderCannotRefund, orderID)
	}
	return nil
}

// RecordReversalTxWithRaw stores the hash, signer nonce, and signed RLP bytes
// of a non-idempotent Token.burn transaction before broadcasting it.
func RecordReversalTxWithRaw(ctx context.Context, orderID int64, txHash string, nonce uint64, rawTx []byte) error {
	if nonce > 1<<62 {
		return fmt.Errorf("reversal transaction nonce %d overflows bigint", nonce)
	}
	res, err := globals.DB.ExecContext(
		ctx,
		`UPDATE iss.issuance_orders SET reversal_tx_hash = $2, reversal_tx_nonce = $3, reversal_raw_tx = $4, updated_at = now() WHERE id = $1 AND status_id = $5 AND reversal_tx_hash IS NULL`,
		orderID, txHash, int64(nonce), rawTx, OrderStatusReversalInProgress,
	)
	if err != nil {
		return fmt.Errorf("record reversal tx metadata on order %d: %w", orderID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("record reversal tx metadata on order %d: %w", orderID, err)
	}
	if n == 0 {
		return fmt.Errorf("%w: order %d is no longer awaiting reversal hash", ErrOrderCannotRefund, orderID)
	}
	return nil
}

// FailShareReversal moves REVERSAL_IN_PROGRESS to REVERSAL_FAILED, clearing
// reversal_tx_hash when the burn transaction never reached the network.
func FailShareReversal(ctx context.Context, orderRef string, reachedNetwork bool, failureReason string, adminUserID int) error {
	return failShareReversal(ctx, orderRef, nil, reachedNetwork, failureReason, adminUserID)
}

// FailShareReversalMatchingHash moves REVERSAL_IN_PROGRESS to REVERSAL_FAILED
// only if reversal_tx_hash still equals expectedTxHash, so a losing concurrent
// caller cannot clear a live burn transaction hash owned by another worker.
func FailShareReversalMatchingHash(ctx context.Context, orderRef string, expectedTxHash sql.NullString, reachedNetwork bool, failureReason string, adminUserID int) error {
	return failShareReversal(ctx, orderRef, &expectedTxHash, reachedNetwork, failureReason, adminUserID)
}

func failShareReversal(ctx context.Context, orderRef string, expectedTxHash *sql.NullString, reachedNetwork bool, failureReason string, adminUserID int) error {
	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		if order.StatusId != OrderStatusReversalInProgress {
			return nil
		}
		if expectedTxHash != nil && order.ReversalTxHash != *expectedTxHash {
			return nil
		}

		var recordedHash *string
		if reachedNetwork && order.ReversalTxHash.Valid {
			h := order.ReversalTxHash.String
			recordedHash = &h
			if err := UpdateIssuanceOrderStatus(ctx, tx, order.Id, OrderStatusReversalFailed); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(
				ctx,
				`UPDATE iss.issuance_orders SET status_id = $2, reversal_tx_hash = NULL, reversal_tx_nonce = NULL, reversal_raw_tx = NULL, updated_at = now() WHERE id = $1`,
				order.Id, OrderStatusReversalFailed,
			); err != nil {
				return fmt.Errorf("fail share reversal on order %d: %w", order.Id, err)
			}
		}
		return InsertIssuanceOrderHistory(
			ctx, tx, order.Id,
			OrderStatusReversalInProgress, OrderStatusReversalFailed,
			actorIDPtr(adminUserID), failureReason, recordedHash,
		)
	})
}

// CompleteShareReversal records the off-chain refund row after Token.burn
// succeeds on-chain and transitions the order to REFUNDED.
//
// It acquires LockRealEstate -> LockIssuanceOrder in canonical order and writes
// updated_at = clock_timestamp() so concurrent MarkRealEstateFundedAfter calls
// serialize on the asset lock and detect any burn completed after totalSupply
// was sampled.
func CompleteShareReversal(ctx context.Context, orderRef, reason, burnTxHash string, adminUserID int) error {
	var assetID int
	if err := globals.DB.QueryRowContext(
		ctx,
		`SELECT asset_id FROM iss.issuance_orders WHERE order_reference = $1`,
		orderRef,
	).Scan(&assetID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return locks.ErrOrderNotFound
		}
		return fmt.Errorf("lookup asset for reversal completion on order %s: %w", orderRef, err)
	}

	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockRealEstate(ctx, tx, assetID); err != nil {
			return err
		}
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}
		if order.StatusId == OrderStatusRefunded {
			return nil
		}

		effectiveReason := strings.TrimSpace(reason)
		if effectiveReason == "" && order.RefundReason.Valid {
			effectiveReason = order.RefundReason.String
		}
		if effectiveReason == "" {
			effectiveReason = "PLATFORM"
		}

		refundAmount := order.GrossAmount
		if effectiveReason == "PLATFORM" {
			refundAmount = order.AmountDue
		}

		recordedBy := adminUserID
		if recordedBy <= 0 {
			if err := tx.QueryRowContext(
				ctx,
				`SELECT COALESCE(
					(SELECT actor_user_id FROM iss.issuance_order_status_history WHERE order_id = $1 AND actor_user_id IS NOT NULL ORDER BY id DESC LIMIT 1),
					(SELECT recorded_by_user_id FROM iss.issuance_order_payments WHERE order_id = $1 AND kind = 'PAYMENT')
				)`,
				order.Id,
			).Scan(&recordedBy); err != nil {
				return fmt.Errorf("resolve recorded_by_user_id for reversed order %d: %w", order.Id, err)
			}
		}

		const insertRefund = `
INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, recorded_by_user_id)
VALUES ($1, 'REFUND', 'MANUAL', $2, $3, $4)
ON CONFLICT DO NOTHING
`
		if _, err := tx.ExecContext(ctx, insertRefund, order.Id, refundAmount, order.CurrencyCode, recordedBy); err != nil {
			return fmt.Errorf("insert reversal refund for order %d: %w", order.Id, err)
		}
		if err := verifyOrderRefundProvider(ctx, tx, order.Id, "MANUAL"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(
			ctx,
			`UPDATE iss.issuance_orders SET status_id = $2, refund_reason = $3, reversal_tx_hash = $4, updated_at = clock_timestamp() WHERE id = $1`,
			order.Id, OrderStatusRefunded, effectiveReason, burnTxHash,
		); err != nil {
			return fmt.Errorf("mark reversed order %d refunded: %w", order.Id, err)
		}
		return InsertIssuanceOrderHistory(
			ctx, tx, order.Id,
			order.StatusId, OrderStatusRefunded,
			actorIDPtr(adminUserID), "shares burned and off-chain refund recorded", &burnTxHash,
		)
	})
}

// ListStalePendingEscrowRefundRefs returns up to limit order references stuck
// in REFUND_PENDING for more than 2 minutes so periodic recovery can reconcile
// or re-broadcast their on-chain refund.
func ListStalePendingEscrowRefundRefs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 25
	}
	const query = `
SELECT order_reference
FROM iss.issuance_orders
WHERE status_id = $1
  AND updated_at <= clock_timestamp() - interval '2 minutes'
ORDER BY updated_at ASC, id ASC
LIMIT $2`
	rows, err := globals.DB.QueryContext(ctx, query, OrderStatusRefundPending, limit)
	if err != nil {
		return nil, fmt.Errorf("list stale pending escrow refunds: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, fmt.Errorf("scan stale pending escrow refund: %w", err)
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// ListStaleShareReversalRefs returns up to limit order references stuck in
// REVERSAL_IN_PROGRESS with a recorded reversal_tx_hash for more than 2 minutes
// so periodic recovery can reconcile or re-broadcast the burn transaction.
func ListStaleShareReversalRefs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 25
	}
	const query = `
SELECT order_reference
FROM iss.issuance_orders
WHERE status_id = $1
  AND reversal_tx_hash IS NOT NULL
  AND updated_at <= clock_timestamp() - interval '2 minutes'
ORDER BY updated_at ASC, id ASC
LIMIT $2`
	rows, err := globals.DB.QueryContext(ctx, query, OrderStatusReversalInProgress, limit)
	if err != nil {
		return nil, fmt.Errorf("list stale share reversals: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, fmt.Errorf("scan stale share reversal: %w", err)
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

func verifyOrderRefundProvider(ctx context.Context, tx *sql.Tx, orderID int64, expectedProvider string) error {
	var gotProvider string
	if err := tx.QueryRowContext(
		ctx,
		`SELECT provider FROM iss.issuance_order_payments WHERE order_id = $1 AND kind = 'REFUND'`,
		orderID,
	).Scan(&gotProvider); err != nil {
		return fmt.Errorf("verify refund payment row for order %d: %w", orderID, err)
	}
	if gotProvider != expectedProvider {
		return fmt.Errorf("%w: conflicting %s refund already recorded for order %d", ErrOrderCannotRefund, gotProvider, orderID)
	}
	return nil
}
