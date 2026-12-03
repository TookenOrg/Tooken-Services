package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/locks"
	ordrDb "github.com/TookenOrg/tooken-services/internal/orders/database"
	usrDb "github.com/TookenOrg/tooken-services/internal/users/database"
	"github.com/TookenOrg/tooken-services/internal/utils"
)

var (
	// ErrOrderNotDeliverable means the order is not in PAYMENT_CONFIRMED any
	// more: nothing was written, and the caller must stop without raising an
	// alarm. This is what makes a second Deliver on the same order a no-op.
	ErrOrderNotDeliverable = errors.New("order is not deliverable")

	// ErrDeliveryRefused means the order was moved to DELIVERY_FAILED before any
	// on-chain action. The transaction committed, so the failure is
	// recorded; the reason is wrapped in the returned error.
	ErrDeliveryRefused = errors.New("delivery refused")

	// ErrDeliveryAlreadyRecorded means another delivery of the same order got
	// its hash in first. Nothing must be sent: that other one owns the mint.
	ErrDeliveryAlreadyRecorded = errors.New("a delivery transaction is already recorded for this order")

	// ErrOrderNotRefundable means the order is not eligible for automatic escrow refund.
	ErrOrderNotRefundable = errors.New("order is not refundable from escrow")

	// ErrRefundAlreadyRecorded means another refund worker already claimed refund_tx_hash.
	ErrRefundAlreadyRecorded = errors.New("a refund transaction is already recorded for this order")

	// ErrWalletRotationInProgress defers delivery transiently while an investor
	// wallet rotation is active so the order stays in PAYMENT_CONFIRMED instead
	// of failing or auto-refunding prematurely.
	ErrWalletRotationInProgress = errors.New("investor wallet rotation is currently in progress")
)

type DeliveryTargetDTO struct {
	OrderID         int64
	OrderReference  string
	PaymentProvider string // MANUAL or ONCHAIN
	UserID          int
	Shares          int    // iss.issuance_orders.quantity
	Wallet          string // blk.user_wallet.wallet_address (is_active)
	TokenAddress    string // ass.real_estate.contract_address
	RealEstateID    int    // iss.issuance_orders.asset_id
	TotalShares     int64  // ass.real_estate_shares_config.total_shares
}

// StartDelivery runs transaction A: it locks the order, checks it is still
// deliverable, reads the mint target, re-checks the KYC, and moves the order to
// DELIVERY_IN_PROGRESS.
//
// An order that is not in PAYMENT_CONFIRMED yields ErrOrderNotDeliverable and
// nothing is written. A refusal found before any on-chain action (no active
// wallet, asset without a token, invalid KYC) is recorded as DELIVERY_FAILED
// and yields ErrDeliveryRefused: the transaction must commit for that record to
// survive, so the refusal is carried out of the closure rather than returned
// from it. Any other error rolls the transaction back and leaves the order
// deliverable.
func StartDelivery(ctx context.Context, orderRef string) (DeliveryTargetDTO, error) {

	var deliveryTarget DeliveryTargetDTO
	var refusal string

	err := utils.InTransaction(ctx, func(tx *sql.Tx) error {
		// 1 - Lock issuance order
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}

		// 2 - Read locked order
		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}

		// 2A - Only a confirmed payment starts a delivery. Anything else means
		// the order was already taken care of: leave it untouched.
		if order.StatusId != int(server.IssuanceOrderStatusIdPaymentConfirmed) {
			return ErrOrderNotDeliverable
		}

		// Serialize against per-user wallet rotations under READ COMMITTED and
		// defer delivery if a rotation is currently in flight.
		var lockedUserID int
		if err := tx.QueryRowContext(ctx, `SELECT id FROM usr.users WHERE id = $1 FOR UPDATE`, order.UserId).Scan(&lockedUserID); err != nil {
			return fmt.Errorf("lock delivery investor %d: %w", order.UserId, err)
		}
		var rotationActive bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM blk.wallet_challenge
				WHERE user_id = $1
				  AND consumed_at IS NULL
				  AND (
					  onchain_started = true
					  OR (reserved_at IS NOT NULL AND reserved_at > clock_timestamp() - interval '15 minutes')
				  )
			)
		`, order.UserId).Scan(&rotationActive); err != nil {
			return fmt.Errorf("check active wallet rotation before delivery for user %d: %w", order.UserId, err)
		}
		if rotationActive {
			return ErrWalletRotationInProgress
		}

		// 2B - Verify an explicit, supported payment provider exists before touching the chain.
		if !order.PaymentProvider.Valid ||
			(order.PaymentProvider.String != "ONCHAIN" && order.PaymentProvider.String != "MANUAL") {
			refusal = "the order carries no valid payment record"
		}

		// 3 - Read the active wallet and the token address of the asset.
		var wallet string
		var tokenAddress *string
		if refusal == "" {
			wallet, tokenAddress, err = readWalletAndTokenAddressForMint(ctx, tx, order.Id)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				refusal = "the investor has no active wallet"
			case err != nil:
				return err
			case tokenAddress == nil:
				refusal = "the asset carries no token contract address"
			}
		}

		// 3A - Read the size of the offering, to know later whether it is sold out.
		var totalShares int64
		if refusal == "" {
			totalShares, err = readTotalShares(ctx, tx, order.AssetId)
			if err != nil {
				return err
			}
		}

		// 4 - Check KYC
		if refusal == "" {
			kycVerified, err := usrDb.CheckKYCisVerified(ctx, tx, order.UserId)
			if err != nil {
				return err
			}
			if !kycVerified {
				refusal = "the investor KYC is not verified or has expired"
			}
		}

		deliveryTarget = DeliveryTargetDTO{
			OrderID:         order.Id,
			OrderReference:  order.OrderReference,
			PaymentProvider: order.PaymentProvider.String,
			UserID:          order.UserId,
			Shares:          order.Quantity,
			Wallet:          wallet,
			RealEstateID:    order.AssetId,
			TotalShares:     totalShares,
		}
		if tokenAddress != nil {
			deliveryTarget.TokenAddress = *tokenAddress
		}

		// 5 - A refusal found here happens before anything is signed status is set to DELIVERY_FAILED and return
		if refusal != "" {
			return moveOrder(ctx, tx, order,
				int(server.IssuanceOrderStatusIdDeliveryFailed), refusal, nil)
		}

		// 6 - Move the order to DELIVERY_IN_PROGRESS as the delivery is now starting.
		if err := moveOrder(ctx, tx, order,
			int(server.IssuanceOrderStatusIdDeliveryInProgress), "delivery started", nil); err != nil {
			return err
		}

		return nil
	})
	if err != nil {
		return DeliveryTargetDTO{}, err
	}

	if refusal != "" {
		return deliveryTarget, fmt.Errorf("%w: %s", ErrDeliveryRefused, refusal)
	}

	return deliveryTarget, nil
}

// moveOrder writes a status change and the history row that goes with it. The
// actor is NULL: the delivery is automatic, no human asked for it. txHash is
// the transaction the transition is about, nil when there is none.
func moveOrder(ctx context.Context, tx *sql.Tx, order locks.LockedIssuanceOrderDTO,
	toStatusID int, reason string, txHash *string) error {

	if err := ordrDb.UpdateIssuanceOrderStatus(ctx, tx, order.Id, toStatusID); err != nil {
		return err
	}

	return ordrDb.InsertIssuanceOrderHistory(ctx, tx, order.Id, order.StatusId, toStatusID, nil, reason, txHash)
}

// FailDelivery records a delivery that failed after transaction A, once the
// order was already DELIVERY_IN_PROGRESS and the chain had the last word. It
// opens its own transaction and takes its own lock.
//
// txHash is the transaction to put on the timeline, nil when nothing was ever
// signed. reachedNetwork says whether that transaction actually left for the
// node: when it did not, iss.issuance_orders.delivery_tx_hash is
// cleared, so the column keeps answering one question only — what was
// broadcast — and nothing later waits on a transaction the chain never saw.
//
// An order that is no longer DELIVERY_IN_PROGRESS yields
// ErrOrderNotDeliverable and nothing is written: someone else settled it.
func FailDelivery(ctx context.Context, orderRef, reason string, txHash *string, reachedNetwork bool) error {

	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}

		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}

		if order.StatusId != int(server.IssuanceOrderStatusIdDeliveryInProgress) {
			return ErrOrderNotDeliverable
		}

		// Never clobber a delivery transaction recorded by another worker.
		if txHash == nil {
			if order.DeliveryTxHash.Valid {
				return ErrOrderNotDeliverable
			}
		} else if order.DeliveryTxHash.Valid && order.DeliveryTxHash.String != *txHash {
			return ErrOrderNotDeliverable
		}

		if err := moveOrder(ctx, tx, order,
			int(server.IssuanceOrderStatusIdDeliveryFailed), reason, txHash); err != nil {
			return err
		}

		if !reachedNetwork && txHash != nil {
			return clearDeliveryTxHash(ctx, tx, order.Id, *txHash)
		}

		return nil
	})
}

// clearDeliveryTxHash takes back the hash recorded before sending, for the one
// case where the send was refused and the node never saw the transaction. The
// history row keeps it, so the attempt is not lost.
func clearDeliveryTxHash(ctx context.Context, tx *sql.Tx, orderID int64, expectedHash string) error {
	const query = `
UPDATE iss.issuance_orders
SET delivery_tx_hash = NULL,
    delivery_tx_nonce = NULL,
    delivery_raw_tx = NULL,
    updated_at = now()
WHERE id = $1
  AND delivery_tx_hash = $2
`

	if _, err := tx.ExecContext(ctx, query, orderID, expectedHash); err != nil {
		return fmt.Errorf("clear delivery tx hash of order %d: %w", orderID, err)
	}

	return nil
}

// readWalletAndTokenAddressForMint reads, in one statement, where the tokens
// must go and which contract must mint them. sql.ErrNoRows means the investor
// has no active wallet. A nil token address means the asset was never
// tokenised: ass.real_estate.contract_address is nullable.
func readWalletAndTokenAddressForMint(ctx context.Context, tx *sql.Tx, orderID int64) (string, *string, error) {
	const query = `
SELECT w.wallet_address, re.contract_address
FROM iss.issuance_orders o
JOIN blk.user_wallet w  ON w.user_id = o.user_id AND w.is_active
JOIN ass.real_estate re ON re.id = o.asset_id
WHERE o.id = $1
`

	var wallet string
	var tokenAddress sql.NullString
	err := tx.QueryRowContext(ctx, query, orderID).Scan(&wallet, &tokenAddress)
	if err != nil {
		return "", nil, err
	}

	if !tokenAddress.Valid {
		return wallet, nil, nil
	}

	return wallet, &tokenAddress.String, nil
}

// readTotalShares reads how many shares the asset offers in total.
func readTotalShares(ctx context.Context, tx *sql.Tx, realEstateID int) (int64, error) {
	const query = `SELECT total_shares::bigint FROM ass.real_estate_shares_config WHERE real_estate_id = $1`

	var total int64
	if err := tx.QueryRowContext(ctx, query, realEstateID).Scan(&total); err != nil {
		return 0, fmt.Errorf("read total shares of real estate %d: %w", realEstateID, err)
	}

	return total, nil
}

// RecordDeliveryTxHash is transaction B: it stores the hash of a mint that is
// signed but not sent yet.
//
// It is the gate that makes a double mint impossible. The WHERE clause accepts
// the write only while the order is still DELIVERY_IN_PROGRESS and carries no
// hash, so of two deliveries racing on the same order exactly one gets through.
// The other gets ErrDeliveryAlreadyRecorded and must not send anything.
//
// One statement, no lock: the UPDATE is atomic on its own, and holding a lock
// here would keep it across the network call that follows.
func RecordDeliveryTxHash(ctx context.Context, orderID int64, txHash string) error {
	const query = `
UPDATE iss.issuance_orders
SET delivery_tx_hash = $2,
    updated_at = now()
WHERE id = $1
  AND status_id = $3
  AND delivery_tx_hash IS NULL
`

	result, err := globals.DB.ExecContext(ctx, query, orderID, txHash,
		int(server.IssuanceOrderStatusIdDeliveryInProgress))
	if err != nil {
		return fmt.Errorf("record delivery tx hash of order %d: %w", orderID, err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("record delivery tx hash of order %d: %w", orderID, err)
	}

	if affected == 0 {
		return ErrDeliveryAlreadyRecorded
	}

	return nil
}

// RecordDeliveryTxWithRaw stores the hash, signer nonce, and RLP-encoded raw
// transaction of a non-idempotent mint before broadcasting it, allowing crash
// or retry reconciliation to prove nonce exclusion or safely re-broadcast the
// exact same signed transaction.
func RecordDeliveryTxWithRaw(ctx context.Context, orderID int64, txHash string, nonce uint64, rawTx []byte) error {
	if nonce > math.MaxInt64 {
		return fmt.Errorf("delivery transaction nonce %d overflows bigint", nonce)
	}
	const query = `
UPDATE iss.issuance_orders
SET delivery_tx_hash = $2,
    delivery_tx_nonce = $3,
    delivery_raw_tx = $4,
    updated_at = now()
WHERE id = $1
  AND status_id = $5
  AND delivery_tx_hash IS NULL
`

	result, err := globals.DB.ExecContext(ctx, query, orderID, txHash, int64(nonce), rawTx,
		int(server.IssuanceOrderStatusIdDeliveryInProgress))
	if err != nil {
		return fmt.Errorf("record delivery tx metadata of order %d: %w", orderID, err)
	}

	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("record delivery tx metadata of order %d: %w", orderID, err)
	}

	if affected == 0 {
		return ErrDeliveryAlreadyRecorded
	}

	return nil
}

// CompleteDelivery is transaction C: the mint is mined and verified, so the
// order becomes DELIVERED then CLOSED, both in the same transaction.
//
// It only accepts an order that is still DELIVERY_IN_PROGRESS and carries this
// very hash. Anything else means the order moved on without us, and nothing is
// written.
func CompleteDelivery(ctx context.Context, orderRef, txHash string) error {

	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}

		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}

		if order.StatusId != int(server.IssuanceOrderStatusIdDeliveryInProgress) ||
			!order.DeliveryTxHash.Valid || order.DeliveryTxHash.String != txHash {
			return ErrOrderNotDeliverable
		}

		delivered := int(server.IssuanceOrderStatusIdDelivered)
		if err := moveOrder(ctx, tx, order, delivered, "shares minted and verified on chain", &txHash); err != nil {
			return err
		}

		// The next transition starts where the previous one landed.
		order.StatusId = delivered

		return moveOrder(ctx, tx, order, int(server.IssuanceOrderStatusIdClosed),
			"nothing left to do on this order", &txHash)
	})
}

// StartAutomaticEscrowRefund moves a failed ONCHAIN order to REFUND_PENDING (or
// reuses an already REFUND_PENDING order that has no refund_tx_hash yet) so its
// escrowed stablecoins can be returned on-chain.
func StartAutomaticEscrowRefund(ctx context.Context, orderRef, refundReason string) (int64, error) {
	if refundReason == "" {
		refundReason = "PLATFORM"
	}

	var orderID int64
	err := utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}

		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}

		if order.PaymentProvider.String != "ONCHAIN" || order.RefundTxHash.Valid {
			return ErrOrderNotRefundable
		}

		if order.StatusId == int(server.IssuanceOrderStatusIdRefundPending) {
			orderID = order.Id
			return nil
		}

		if order.StatusId != int(server.IssuanceOrderStatusIdDeliveryFailed) {
			return ErrOrderNotRefundable
		}

		reasonToWrite := refundReason
		if order.RefundReason.Valid && order.RefundReason.String != "" {
			reasonToWrite = order.RefundReason.String
		}

		const query = `
UPDATE iss.issuance_orders
SET status_id = $2,
    refund_reason = $3,
    updated_at = now()
WHERE id = $1`
		toStatus := int(server.IssuanceOrderStatusIdRefundPending)
		if _, err := tx.ExecContext(ctx, query, order.Id, toStatus, reasonToWrite); err != nil {
			return fmt.Errorf("move order %d to refund pending: %w", order.Id, err)
		}

		if err := ordrDb.InsertIssuanceOrderHistory(ctx, tx, order.Id, order.StatusId, toStatus, nil, "automatic escrow refund started", nil); err != nil {
			return err
		}

		orderID = order.Id
		return nil
	})
	if err != nil {
		return 0, err
	}
	return orderID, nil
}

// RecordRefundTxHash claims refund_tx_hash before broadcasting TookenDvPEscrow.refund.
func RecordRefundTxHash(ctx context.Context, orderID int64, txHash string) error {
	const query = `
UPDATE iss.issuance_orders
SET refund_tx_hash = $2,
    updated_at = now()
WHERE id = $1
  AND status_id = $3
  AND refund_tx_hash IS NULL`

	result, err := globals.DB.ExecContext(ctx, query, orderID, txHash, int(server.IssuanceOrderStatusIdRefundPending))
	if err != nil {
		return fmt.Errorf("record refund tx hash of order %d: %w", orderID, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("record refund tx hash of order %d: %w", orderID, err)
	}
	if affected == 0 {
		return ErrRefundAlreadyRecorded
	}
	return nil
}

// ClearUnsentRefundTxHash clears refund_tx_hash when signing succeeded locally
// but broadcasting to the RPC failed before reaching the network.
func ClearUnsentRefundTxHash(ctx context.Context, orderID int64, expectedHash string) error {
	const query = `
UPDATE iss.issuance_orders
SET refund_tx_hash = NULL,
    updated_at = now()
WHERE id = $1
  AND status_id = $2
  AND refund_tx_hash = $3`
	if _, err := globals.DB.ExecContext(ctx, query, orderID, int(server.IssuanceOrderStatusIdRefundPending), expectedHash); err != nil {
		return fmt.Errorf("clear unsent refund tx hash of order %d: %w", orderID, err)
	}
	return nil
}

// ClearFailedRefundTxHash clears a reverted refund_tx_hash on an order in
// REFUND_PENDING so automatic recovery or an operator can broadcast a fresh
// refund transaction once the on-chain blocker clears.
func ClearFailedRefundTxHash(ctx context.Context, orderID int64, expectedHash, _ string) error {
	if strings.TrimSpace(expectedHash) == "" {
		return nil
	}
	const updateQuery = `
UPDATE iss.issuance_orders
SET refund_tx_hash = NULL,
    updated_at = now()
WHERE id = $1
  AND status_id = $2
  AND refund_tx_hash = $3`
	pendingStatus := int(server.IssuanceOrderStatusIdRefundPending)
	if _, err := globals.DB.ExecContext(ctx, updateQuery, orderID, pendingStatus, expectedHash); err != nil {
		return fmt.Errorf("clear reverted refund tx hash of order %d: %w", orderID, err)
	}
	return nil
}

// SurplusEscrowRefundDTO represents a pending on-chain escrow deposit that
// arrived on an already manually paid order and must be refunded without
// mutating the manual order lifecycle.
type SurplusEscrowRefundDTO struct {
	ID              int64
	OrderID         int64
	OrderReference  string
	DepositTxHash   string
	DepositLogIndex sql.NullInt64
	RefundTxHash    sql.NullString
}

// ListPendingSurplusEscrowRefunds returns up to limit unresolved surplus escrow
// deposits across all orders, oldest-updated first so retries rotate fairly.
func ListPendingSurplusEscrowRefunds(ctx context.Context, limit int) ([]SurplusEscrowRefundDTO, error) {
	if limit <= 0 {
		limit = 25
	}
	const query = `
SELECT id, order_id, order_reference, deposit_tx_hash, deposit_log_index, refund_tx_hash
FROM blk.escrow_surplus_refunds
WHERE status = 'PENDING'
ORDER BY updated_at ASC, id ASC
LIMIT $1`
	rows, err := globals.DB.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("list pending surplus escrow refunds: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []SurplusEscrowRefundDTO
	for rows.Next() {
		var row SurplusEscrowRefundDTO
		if err := rows.Scan(&row.ID, &row.OrderID, &row.OrderReference, &row.DepositTxHash, &row.DepositLogIndex, &row.RefundTxHash); err != nil {
			return nil, fmt.Errorf("scan pending surplus escrow refund: %w", err)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ListPendingSurplusEscrowRefundsForOrder returns all pending surplus escrow
// refund rows for a specific order reference.
func ListPendingSurplusEscrowRefundsForOrder(ctx context.Context, orderRef string) ([]SurplusEscrowRefundDTO, error) {
	const query = `
SELECT id, order_id, order_reference, deposit_tx_hash, deposit_log_index, refund_tx_hash
FROM blk.escrow_surplus_refunds
WHERE order_reference = $1
  AND status = 'PENDING'
ORDER BY id ASC`
	rows, err := globals.DB.QueryContext(ctx, query, orderRef)
	if err != nil {
		return nil, fmt.Errorf("list pending surplus escrow refunds for order %s: %w", orderRef, err)
	}
	defer func() { _ = rows.Close() }()

	var out []SurplusEscrowRefundDTO
	for rows.Next() {
		var row SurplusEscrowRefundDTO
		if err := rows.Scan(&row.ID, &row.OrderID, &row.OrderReference, &row.DepositTxHash, &row.DepositLogIndex, &row.RefundTxHash); err != nil {
			return nil, fmt.Errorf("scan pending surplus escrow refund for order %s: %w", orderRef, err)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ClaimSurplusRefundTxHash records refund_tx_hash on a pending surplus refund
// row before broadcasting TookenDvPEscrow.refund(orderKey).
func ClaimSurplusRefundTxHash(ctx context.Context, surplusID int64, txHash string) error {
	const query = `
UPDATE blk.escrow_surplus_refunds
SET refund_tx_hash = $2,
    updated_at = now()
WHERE id = $1
  AND status = 'PENDING'
  AND refund_tx_hash IS NULL`
	res, err := globals.DB.ExecContext(ctx, query, surplusID, txHash)
	if err != nil {
		return fmt.Errorf("claim surplus refund tx hash on row %d: %w", surplusID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("claim surplus refund tx hash on row %d: %w", surplusID, err)
	}
	if n == 0 {
		return ErrRefundAlreadyRecorded
	}
	return nil
}

// ClearSurplusRefundTxHash clears an unsent, reverted, or dropped refund_tx_hash
// on a pending surplus refund row so the next pass can retry cleanly.
func ClearSurplusRefundTxHash(ctx context.Context, surplusID int64, expectedHash string) error {
	if strings.TrimSpace(expectedHash) == "" {
		return nil
	}
	const query = `
UPDATE blk.escrow_surplus_refunds
SET refund_tx_hash = NULL,
    updated_at = now()
WHERE id = $1
  AND status = 'PENDING'
  AND refund_tx_hash = $2`
	if _, err := globals.DB.ExecContext(ctx, query, surplusID, expectedHash); err != nil {
		return fmt.Errorf("clear surplus refund tx hash on row %d: %w", surplusID, err)
	}
	return nil
}

// CompleteSurplusEscrowRefund marks all pending surplus escrow refund rows for
// orderRef as REFUNDED once the Refunded event is confirmed on-chain.
func CompleteSurplusEscrowRefund(ctx context.Context, orderRef, txHash string) error {
	const query = `
UPDATE blk.escrow_surplus_refunds
SET status = 'REFUNDED',
    refund_tx_hash = COALESCE(NULLIF($2, ''), refund_tx_hash),
    updated_at = now()
WHERE order_reference = $1
  AND status = 'PENDING'`
	if _, err := globals.DB.ExecContext(ctx, query, orderRef, txHash); err != nil {
		return fmt.Errorf("complete surplus escrow refund for order %s: %w", orderRef, err)
	}
	return nil
}

// CompleteAutomaticEscrowRefund records the REFUND payment row and transitions
// the order from REFUND_PENDING to REFUNDED once the refund receipt succeeds.
func CompleteAutomaticEscrowRefund(ctx context.Context, orderRef, txHash string) error {
	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if err := locks.LockIssuanceOrder(ctx, tx, orderRef); err != nil {
			return err
		}

		order, err := locks.ReadLockedIssuanceOrder(ctx, tx, orderRef)
		if err != nil {
			return err
		}

		if order.StatusId == int(server.IssuanceOrderStatusIdRefunded) {
			return nil
		}

		if order.StatusId != int(server.IssuanceOrderStatusIdRefundPending) ||
			!order.RefundTxHash.Valid || order.RefundTxHash.String != txHash {
			return ErrOrderNotRefundable
		}

		const insertRefund = `
INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, tx_hash, recorded_by_user_id, created_at)
VALUES ($1, 'REFUND', 'ONCHAIN', $2, $3, $4, NULL, now())
ON CONFLICT (order_id) WHERE (kind = 'REFUND') DO NOTHING`
		if _, err := tx.ExecContext(ctx, insertRefund, order.Id, order.AmountDue, order.CurrencyCode, txHash); err != nil {
			return fmt.Errorf("insert automatic escrow refund payment for order %d: %w", order.Id, err)
		}

		reason := "PLATFORM"
		if order.RefundReason.Valid && order.RefundReason.String != "" {
			reason = order.RefundReason.String
		}

		const updateOrder = `
UPDATE iss.issuance_orders
SET status_id = $2,
    refund_reason = $3,
    updated_at = now()
WHERE id = $1`
		toStatus := int(server.IssuanceOrderStatusIdRefunded)
		if _, err := tx.ExecContext(ctx, updateOrder, order.Id, toStatus, reason); err != nil {
			return fmt.Errorf("complete automatic escrow refund for order %d: %w", order.Id, err)
		}

		return ordrDb.InsertIssuanceOrderHistory(ctx, tx, order.Id, order.StatusId, toStatus, nil, "escrow deposit refunded on chain", &txHash)
	})
}
