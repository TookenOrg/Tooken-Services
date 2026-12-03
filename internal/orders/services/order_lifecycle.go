package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/orders/database"
	"github.com/TookenOrg/tooken-services/pkg/logger"
)

var (
	ErrOrderForbidden           = database.ErrOrderForbidden           // 403
	ErrOrderCannotCancel        = database.ErrOrderCannotCancel        // 409
	ErrOrderCannotRetryDelivery = database.ErrOrderCannotRetryDelivery // 409
	ErrOrderCannotRefund        = database.ErrOrderCannotRefund        // 409
	ErrOrderNotAwaitingPayment  = database.ErrOrderNotAwaitingPayment  // 409
	ErrInvestorWalletNotLinked  = database.ErrInvestorWalletNotLinked  // 409
	ErrOrderMissingEscrowConfig = database.ErrOrderMissingEscrowConfig // 409
	ErrInvalidRefundReason      = errors.New("refund reason must be PLATFORM or INVESTOR_REQUEST")
	ErrChainUnavailable         = errors.New("blockchain node is unavailable")
)

const defaultExpirationSweepInterval = 30 * time.Second

// Package-private database indirections kept swappable for unit testing.
var (
	dbGetOrderQuoteInputs           = database.GetOrderQuoteInputs
	dbGetIssuanceOrderByRef         = database.GetIssuanceOrderByRef
	dbListLapsedAwaitingOrders      = database.ListLapsedAwaitingPaymentOrders
	dbMarkOrderExpired              = database.MarkOrderExpired
	dbInspectCancelOrder            = database.InspectCancelIssuanceOrder
	dbCommitCancelOrder             = database.CommitCancelIssuanceOrder
	dbInspectRetryDelivery          = database.InspectRetryDelivery
	dbCommitRetryDelivery           = database.CommitRetryDeliveryWithResolvedHash
	dbInspectRefundOrder            = database.InspectRefundOrder
	dbCommitManualUndeliveredRefund = database.CommitManualUndeliveredRefund
	dbPrepareEscrowRefund           = database.PrepareEscrowRefundMatchingHash
	dbRecordEscrowRefundHash        = database.RecordEscrowRefundHash
	dbClearUnsentEscrowRefundHash   = database.ClearUnsentEscrowRefundHash
	dbCompleteEscrowRefund          = database.CompleteEscrowRefund
	dbPrepareShareReversal          = database.PrepareShareReversalWithReason
	dbRecordReversalTxWithRaw       = database.RecordReversalTxWithRaw
	dbFailShareReversal             = database.FailShareReversalMatchingHash
	dbCompleteShareReversal         = database.CompleteShareReversal
	dbListStalePendingRefundRefs    = database.ListStalePendingEscrowRefundRefs
	dbListStaleShareReversalRefs    = database.ListStaleShareReversalRefs
)

// ValidateOrderForOnChainPayment loads and validates an investor's order before
// building an EIP-712 DvP quote or relaying an EIP-3009 authorization.
func (s *Service) ValidateOrderForOnChainPayment(ctx context.Context, orderRef string, userID int) (database.OrderQuoteInputsDTO, error) {
	in, err := dbGetOrderQuoteInputs(ctx, strings.TrimSpace(orderRef), userID)
	if err != nil {
		return database.OrderQuoteInputsDTO{}, err
	}
	if in.StatusID != database.OrderStatusAwaitingPayment || in.ReservationExpired || in.PaymentProvider.Valid {
		return database.OrderQuoteInputsDTO{}, fmt.Errorf("%w: order %s is no longer awaiting payment", ErrOrderNotAwaitingPayment, orderRef)
	}
	if in.AssetDeleted || in.AssetStatusID != assetsDb.StatusFundraising {
		return database.OrderQuoteInputsDTO{}, fmt.Errorf("%w: asset for order %s is no longer open for fundraising", ErrRealEstateNotAvailable, orderRef)
	}
	if in.WalletRotationReserved {
		return database.OrderQuoteInputsDTO{}, fmt.Errorf("%w: wallet rotation is currently in progress", ErrInvestorWalletNotLinked)
	}
	if !in.InvestorWallet.Valid || in.InvestorCustody.String != "external" {
		return database.OrderQuoteInputsDTO{}, fmt.Errorf("%w: link an external wallet before paying on-chain", ErrInvestorWalletNotLinked)
	}
	if !in.PayoutWalletAddress.Valid || !in.SecurityTokenAddress.Valid {
		return database.OrderQuoteInputsDTO{}, fmt.Errorf("%w: order %s cannot be settled on-chain", ErrOrderMissingEscrowConfig, orderRef)
	}
	return in, nil
}

// SweepExpiredOrdersOnce transitions lapsed AWAITING_PAYMENT orders to EXPIRED
// when no deposit exists in TookenDvPEscrow.
func (s *Service) SweepExpiredOrdersOnce(ctx context.Context) (int, error) {
	refs, err := dbListLapsedAwaitingOrders(ctx, 200)
	if err != nil {
		return 0, err
	}

	expiredCount := 0
	for _, ref := range refs {
		if ctx.Err() != nil {
			return expiredCount, ctx.Err()
		}
		if s.chain != nil {
			_, exists, checkErr := s.chain.HasEscrowDeposit(ctx, ref)
			if checkErr != nil {
				logger.LogWarn("⚠️ Skipping expiration of order [%s]: escrow check failed: %v", ref, checkErr)
				continue
			}
			if exists {
				logger.LogInfo("⏳ Skipping expiration of order [%s]: on-chain escrow deposit detected", ref)
				continue
			}
		}

		marked, markErr := dbMarkOrderExpired(ctx, ref)
		if markErr != nil {
			logger.LogWarn("⚠️ Failed to mark order [%s] expired: %v", ref, markErr)
			continue
		}
		if marked {
			expiredCount++
		}
	}

	if expiredCount > 0 {
		logger.LogInfo("🧹 Marked %d lapsed primary-market order(s) as EXPIRED", expiredCount)
	}
	return expiredCount, nil
}

// RunExpirationSweeper runs SweepExpiredOrdersOnce immediately and then on
// every tick until ctx is cancelled.
func (s *Service) RunExpirationSweeper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = defaultExpirationSweepInterval
	}

	if _, err := s.SweepExpiredOrdersOnce(ctx); err != nil && ctx.Err() == nil {
		logger.LogWarn("⚠️ Initial order expiration sweep failed: %v", err)
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.SweepExpiredOrdersOnce(ctx); err != nil && ctx.Err() == nil {
				logger.LogWarn("⚠️ Periodic order expiration sweep failed: %v", err)
			}
		}
	}
}

// CancelIssuanceOrder cancels an unpaid, non-expired order owned by callerUserID
// (or any unpaid order when isAdmin is true), verifying first that no deposit
// exists in TookenDvPEscrow. Idempotent when already cancelled.
func (s *Service) CancelIssuanceOrder(ctx context.Context, orderRef string, callerUserID int, isAdmin bool) (server.IssuanceOrder, error) {
	ref := strings.TrimSpace(orderRef)
	alreadyCancelled, _, err := dbInspectCancelOrder(ctx, ref, callerUserID, isAdmin)
	if err != nil {
		return server.IssuanceOrder{}, err
	}
	if alreadyCancelled {
		return dbGetIssuanceOrderByRef(ctx, ref, true, callerUserID)
	}

	if s.chain != nil {
		_, exists, checkErr := s.chain.HasEscrowDeposit(ctx, ref)
		if checkErr != nil {
			return server.IssuanceOrder{}, fmt.Errorf("%w: %v", ErrChainUnavailable, checkErr)
		}
		if exists {
			return server.IssuanceOrder{}, fmt.Errorf("%w: an on-chain deposit already exists in escrow for order %s", ErrOrderCannotCancel, ref)
		}
	}

	if err := dbCommitCancelOrder(ctx, ref, callerUserID); err != nil {
		return server.IssuanceOrder{}, err
	}
	return dbGetIssuanceOrderByRef(ctx, ref, true, callerUserID)
}

// RetryDeliveryResult describes the outcome of PrepareRetryDelivery so the
// HTTP handler knows whether to launch background delivery or check funded status.
type RetryDeliveryResult struct {
	Order        server.IssuanceOrder
	NeedsDeliver bool
	CheckFunded  bool
	AssetID      int
	TokenAddress string
	TotalShares  int64
}

// PrepareRetryDelivery safely prepares an order in PAYMENT_CONFIRMED,
// DELIVERY_FAILED, or DELIVERY_IN_PROGRESS for retry without risking a double
// mint or double DvP settlement when a previous transaction already reached the chain.
func (s *Service) PrepareRetryDelivery(ctx context.Context, orderRef string, adminUserID int) (RetryDeliveryResult, error) {
	ref := strings.TrimSpace(orderRef)
	info, err := dbInspectRetryDelivery(ctx, ref)
	if err != nil {
		return RetryDeliveryResult{}, err
	}

	if info.StatusID == database.OrderStatusClosed || info.StatusID == database.OrderStatusDelivered {
		ord, readErr := dbGetIssuanceOrderByRef(ctx, ref, true, adminUserID)
		if readErr != nil {
			return RetryDeliveryResult{}, readErr
		}
		return RetryDeliveryResult{Order: ord}, nil
	}

	if info.StatusID != database.OrderStatusPaymentConfirmed &&
		info.StatusID != database.OrderStatusDeliveryFailed &&
		info.StatusID != database.OrderStatusDeliveryInProgress {
		return RetryDeliveryResult{}, fmt.Errorf("%w: order %s is in status %d", ErrOrderCannotRetryDelivery, ref, info.StatusID)
	}
	if info.PaymentProvider != "MANUAL" && info.PaymentProvider != "ONCHAIN" {
		return RetryDeliveryResult{}, fmt.Errorf("%w: order %s has unsupported or missing payment provider %q", ErrOrderCannotRetryDelivery, ref, info.PaymentProvider)
	}
	if info.StatusID == database.OrderStatusDeliveryInProgress && !info.DeliveryTxHash.Valid && !info.IsStale {
		return RetryDeliveryResult{}, fmt.Errorf("%w: delivery worker for order %s is currently active", ErrOrderCannotRetryDelivery, ref)
	}

	alreadyConfirmed := false
	resolvedTxHash := ""
	if info.DeliveryTxHash.Valid {
		if s.chain == nil {
			return RetryDeliveryResult{}, fmt.Errorf("%w: cannot verify previous delivery transaction %s", ErrChainUnavailable, info.DeliveryTxHash.String)
		}
		var (
			found, succeeded bool
			rcErr            error
		)
		if info.PaymentProvider == "ONCHAIN" {
			found, succeeded, rcErr = s.chain.SettleReceipt(
				ctx,
				info.DeliveryTxHash.String,
				ref,
				info.TokenAddress.String,
				info.InvestorWallet.String,
				info.Quantity,
			)
		} else {
			if !info.TokenAddress.Valid || !info.InvestorWallet.Valid {
				return RetryDeliveryResult{}, fmt.Errorf("%w: token contract or investor wallet missing for order %s", ErrOrderCannotRetryDelivery, ref)
			}
			found, succeeded, rcErr = s.chain.MintTokenReceipt(
				ctx,
				info.DeliveryTxHash.String,
				info.TokenAddress.String,
				info.InvestorWallet.String,
				info.Quantity,
			)
		}
		if rcErr != nil {
			return RetryDeliveryResult{}, fmt.Errorf("%w: %v", ErrChainUnavailable, rcErr)
		}
		if !found {
			if !info.IsStale {
				return RetryDeliveryResult{}, fmt.Errorf("%w: previous delivery transaction %s is still pending on-chain", ErrOrderCannotRetryDelivery, info.DeliveryTxHash.String)
			}
			if info.PaymentProvider == "ONCHAIN" {
				known, knErr := s.chain.IsTransactionKnown(ctx, info.DeliveryTxHash.String)
				if knErr != nil {
					return RetryDeliveryResult{}, fmt.Errorf("%w: %v", ErrChainUnavailable, knErr)
				}
				if known {
					return RetryDeliveryResult{}, fmt.Errorf("%w: previous delivery transaction %s is still pending on-chain", ErrOrderCannotRetryDelivery, info.DeliveryTxHash.String)
				}
				confStatus, latestStatus, depExists, evTxHash, _, depErr := s.chain.InspectConfirmedEscrowDeposit(ctx, ref)
				if depErr != nil {
					return RetryDeliveryResult{}, fmt.Errorf("%w: %v", ErrChainUnavailable, depErr)
				}
				switch {
				case depExists && confStatus == 2:
					if strings.TrimSpace(evTxHash) == "" {
						return RetryDeliveryResult{}, fmt.Errorf("%w: escrow deposit for order %s is settled on-chain but settlement log could not be located", ErrChainUnavailable, ref)
					}
					alreadyConfirmed = true
					resolvedTxHash = evTxHash
				case latestStatus == 2:
					return RetryDeliveryResult{}, fmt.Errorf("%w: escrow settlement for order %s is mined at tip and awaiting confirmation depth", ErrOrderCannotRetryDelivery, ref)
				case depExists && confStatus == 1 && latestStatus == 1:
					alreadyConfirmed = false
				default:
					return RetryDeliveryResult{}, fmt.Errorf("%w: escrow deposit for order %s is not in a settleable state", ErrOrderCannotRetryDelivery, ref)
				}
			} else {
				var txNoncePtr *uint64
				if info.DeliveryTxNonce.Valid && info.DeliveryTxNonce.Int64 >= 0 {
					n := uint64(info.DeliveryTxNonce.Int64)
					txNoncePtr = &n
				}
				excluded, recErr := s.chain.ReconcileNonIdempotentTx(ctx, info.DeliveryTxHash.String, txNoncePtr, info.DeliveryRawTx)
				if recErr != nil {
					return RetryDeliveryResult{}, fmt.Errorf("%w: %v", ErrChainUnavailable, recErr)
				}
				if !excluded {
					foundAfter, okAfter, afterErr := s.chain.MintTokenReceipt(
						ctx,
						info.DeliveryTxHash.String,
						info.TokenAddress.String,
						info.InvestorWallet.String,
						info.Quantity,
					)
					if afterErr != nil {
						return RetryDeliveryResult{}, fmt.Errorf("%w: %v", ErrChainUnavailable, afterErr)
					}
					if foundAfter {
						alreadyConfirmed = okAfter
						resolvedTxHash = info.DeliveryTxHash.String
					} else {
						return RetryDeliveryResult{}, fmt.Errorf("%w: previous mint transaction %s has not been superseded by a confirmed higher signer nonce", ErrOrderCannotRetryDelivery, info.DeliveryTxHash.String)
					}
				}
			}
		} else {
			alreadyConfirmed = succeeded
			if succeeded {
				resolvedTxHash = info.DeliveryTxHash.String
			}
		}
	}

	needsDeliver, err := dbCommitRetryDelivery(ctx, ref, adminUserID, info.DeliveryTxHash, resolvedTxHash, alreadyConfirmed)
	if err != nil {
		return RetryDeliveryResult{}, err
	}
	ord, err := dbGetIssuanceOrderByRef(ctx, ref, true, adminUserID)
	if err != nil {
		return RetryDeliveryResult{}, err
	}
	return RetryDeliveryResult{
		Order:        ord,
		NeedsDeliver: needsDeliver,
		CheckFunded:  alreadyConfirmed && info.TokenAddress.Valid,
		AssetID:      info.AssetID,
		TokenAddress: info.TokenAddress.String,
		TotalShares:  info.TotalShares,
	}, nil
}

// RefundIssuanceOrder executes an admin refund across all eligible order states:
//   - Undelivered MANUAL payment: records off-chain REFUND row immediately.
//   - Undelivered ONCHAIN deposit: executes TookenDvPEscrow.refund(orderKey) and records ONCHAIN REFUND.
//   - Delivered/CLOSED MANUAL order on an open fundraising asset: burns the investor's ERC-3643 shares first, then records the off-chain REFUND.
//   - Delivered/CLOSED ONCHAIN order: refused with ErrOrderCannotRefund because stablecoins were atomically routed to the issuer and treasury on settlement.
func (s *Service) RefundIssuanceOrder(ctx context.Context, orderRef, rawReason string, adminUserID int) (server.IssuanceOrder, error) {
	ref := strings.TrimSpace(orderRef)
	reason := strings.ToUpper(strings.TrimSpace(rawReason))
	if reason != "PLATFORM" && reason != "INVESTOR_REQUEST" {
		return server.IssuanceOrder{}, ErrInvalidRefundReason
	}

	info, err := dbInspectRefundOrder(ctx, ref)
	if err != nil {
		return server.IssuanceOrder{}, err
	}

	if info.StatusID == database.OrderStatusRefunded {
		return dbGetIssuanceOrderByRef(ctx, ref, true, adminUserID)
	}

	switch info.StatusID {
	case database.OrderStatusPaymentConfirmed, database.OrderStatusDeliveryFailed, database.OrderStatusRefundPending:
		switch info.PaymentProvider {
		case "ONCHAIN":
			if err := s.refundOnChainDeposit(ctx, ref, reason, info, adminUserID); err != nil {
				return server.IssuanceOrder{}, err
			}
		case "MANUAL":
			if err := dbCommitManualUndeliveredRefund(ctx, ref, reason, adminUserID); err != nil {
				return server.IssuanceOrder{}, err
			}
		default:
			return server.IssuanceOrder{}, fmt.Errorf("%w: order %s has no refundable payment provider", ErrOrderCannotRefund, ref)
		}
		return dbGetIssuanceOrderByRef(ctx, ref, true, adminUserID)

	case database.OrderStatusClosed, database.OrderStatusDelivered, database.OrderStatusReversalInProgress, database.OrderStatusReversalFailed:
		switch info.PaymentProvider {
		case "MANUAL":
			if err := s.reverseDeliveredSharesAndRefund(ctx, ref, reason, info, adminUserID); err != nil {
				return server.IssuanceOrder{}, err
			}
			return dbGetIssuanceOrderByRef(ctx, ref, true, adminUserID)
		case "ONCHAIN":
			return server.IssuanceOrder{}, fmt.Errorf("%w: settled on-chain DvP order %s cannot be refunded after settlement", ErrOrderCannotRefund, ref)
		default:
			return server.IssuanceOrder{}, fmt.Errorf("%w: order %s has no refundable payment provider", ErrOrderCannotRefund, ref)
		}

	default:
		return server.IssuanceOrder{}, fmt.Errorf("%w: order %s is in status %d", ErrOrderCannotRefund, ref, info.StatusID)
	}
}

func (s *Service) refundOnChainDeposit(
	ctx context.Context,
	orderRef, reason string,
	info database.RefundInspectionDTO,
	adminUserID int,
) error {
	if s.chain == nil {
		return fmt.Errorf("%w: on-chain refund is unavailable", ErrChainUnavailable)
	}

	clearReverted := false
	if info.RefundTxHash.Valid {
		found, succeeded, rcErr := s.chain.RefundReceipt(ctx, info.RefundTxHash.String, orderRef, "")
		if rcErr != nil {
			return fmt.Errorf("%w: %v", ErrChainUnavailable, rcErr)
		}
		if found && succeeded {
			return dbCompleteEscrowRefund(ctx, orderRef, reason, info.RefundTxHash.String, adminUserID)
		}
		if !found {
			if !info.IsStale {
				return fmt.Errorf("%w: previous escrow refund transaction %s is still pending on-chain", ErrOrderCannotRefund, info.RefundTxHash.String)
			}
			known, knErr := s.chain.IsTransactionKnown(ctx, info.RefundTxHash.String)
			if knErr != nil {
				return fmt.Errorf("%w: %v", ErrChainUnavailable, knErr)
			}
			if known {
				return fmt.Errorf("%w: previous escrow refund transaction %s is still pending on-chain", ErrOrderCannotRefund, info.RefundTxHash.String)
			}
			confStatus, latestStatus, depExists, evTxHash, _, depErr := s.chain.InspectConfirmedEscrowDeposit(ctx, orderRef)
			if depErr != nil {
				return fmt.Errorf("%w: %v", ErrChainUnavailable, depErr)
			}
			if depExists && confStatus == 3 {
				if strings.TrimSpace(evTxHash) == "" {
					return fmt.Errorf("%w: escrow deposit for order %s is refunded on-chain but refund log could not be located", ErrChainUnavailable, orderRef)
				}
				return dbCompleteEscrowRefund(ctx, orderRef, reason, evTxHash, adminUserID)
			}
			if latestStatus == 3 {
				return fmt.Errorf("%w: escrow refund for order %s is mined at tip and awaiting confirmation depth", ErrOrderCannotRefund, orderRef)
			}
			if !depExists || confStatus != 1 || latestStatus != 1 {
				return fmt.Errorf("%w: escrow deposit for order %s is not refundable", ErrOrderCannotRefund, orderRef)
			}
		}
		clearReverted = true
	}

	orderID, txHash, err := dbPrepareEscrowRefund(ctx, orderRef, reason, adminUserID, info.RefundTxHash, clearReverted)
	if err != nil {
		return err
	}

	if txHash == "" {
		var ownedHash string
		sentHash, sent, sendErr := s.chain.SendRefundOrder(ctx, orderRef, func(h string) error {
			if recErr := dbRecordEscrowRefundHash(ctx, orderID, h); recErr != nil {
				return recErr
			}
			ownedHash = h
			return nil
		})
		if sendErr != nil {
			if !sent && ownedHash != "" {
				_ = dbClearUnsentEscrowRefundHash(ctx, orderID, ownedHash)
			}
			return fmt.Errorf("%w: escrow refund failed for order %s: %v", ErrOrderCannotRefund, orderRef, sendErr)
		}
		txHash = sentHash
	}

	found, succeeded, err := s.chain.RefundReceipt(ctx, txHash, orderRef, "")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrChainUnavailable, err)
	}
	if !found {
		return fmt.Errorf("%w: escrow refund transaction %s is still pending on-chain", ErrOrderCannotRefund, txHash)
	}
	if !succeeded {
		_ = dbClearUnsentEscrowRefundHash(ctx, orderID, txHash)
		return fmt.Errorf("%w: escrow refund transaction %s reverted on-chain", ErrOrderCannotRefund, txHash)
	}

	return dbCompleteEscrowRefund(ctx, orderRef, reason, txHash, adminUserID)
}

func (s *Service) reverseDeliveredSharesAndRefund(
	ctx context.Context,
	orderRef, reason string,
	info database.RefundInspectionDTO,
	adminUserID int,
) error {
	if s.chain == nil {
		return fmt.Errorf("%w: share burn reversal is unavailable", ErrChainUnavailable)
	}
	if !info.TokenAddress.Valid || !info.InvestorWallet.Valid {
		return fmt.Errorf("%w: token contract or investor wallet missing for order %s", ErrOrderCannotRefund, orderRef)
	}
	if info.StatusID == database.OrderStatusReversalInProgress && !info.ReversalTxHash.Valid && !info.IsStale {
		return fmt.Errorf("%w: share reversal worker for order %s is currently active", ErrOrderCannotRefund, orderRef)
	}

	clearReverted := false
	if info.ReversalTxHash.Valid {
		found, succeeded, rcErr := s.chain.BurnReceipt(ctx, info.ReversalTxHash.String, info.TokenAddress.String, info.InvestorWallet.String, info.Quantity)
		if rcErr != nil {
			return fmt.Errorf("%w: %v", ErrChainUnavailable, rcErr)
		}
		if found && succeeded {
			return dbCompleteShareReversal(ctx, orderRef, reason, info.ReversalTxHash.String, adminUserID)
		}
		if !found {
			if !info.IsStale {
				return fmt.Errorf("%w: previous share reversal transaction %s is still pending on-chain", ErrOrderCannotRefund, info.ReversalTxHash.String)
			}
			var burnNoncePtr *uint64
			if info.ReversalTxNonce.Valid && info.ReversalTxNonce.Int64 >= 0 {
				n := uint64(info.ReversalTxNonce.Int64)
				burnNoncePtr = &n
			}
			excluded, recErr := s.chain.ReconcileNonIdempotentTx(ctx, info.ReversalTxHash.String, burnNoncePtr, info.ReversalRawTx)
			if recErr != nil {
				return fmt.Errorf("%w: %v", ErrChainUnavailable, recErr)
			}
			if !excluded {
				foundAfter, okAfter, afterErr := s.chain.BurnReceipt(ctx, info.ReversalTxHash.String, info.TokenAddress.String, info.InvestorWallet.String, info.Quantity)
				if afterErr != nil {
					return fmt.Errorf("%w: %v", ErrChainUnavailable, afterErr)
				}
				if foundAfter && okAfter {
					return dbCompleteShareReversal(ctx, orderRef, reason, info.ReversalTxHash.String, adminUserID)
				}
				if !foundAfter {
					return fmt.Errorf("%w: previous share reversal transaction %s has not been superseded by a confirmed higher signer nonce", ErrOrderCannotRefund, info.ReversalTxHash.String)
				}
			}
		}
		clearReverted = true
	}

	orderID, txHash, lockedWallet, err := dbPrepareShareReversal(ctx, info.AssetID, orderRef, reason, adminUserID, info.ReversalTxHash, clearReverted)
	if err != nil {
		return err
	}
	burnWallet := info.InvestorWallet.String
	if lockedWallet != "" {
		burnWallet = lockedWallet
	}

	if txHash == "" {
		var ownedHash sql.NullString
		sentHash, sent, sendErr := s.chain.SendBurnSharesWithRawTx(
			ctx,
			info.TokenAddress.String,
			burnWallet,
			info.Quantity,
			func(h string, nonce uint64, rawTx []byte) error {
				if recErr := dbRecordReversalTxWithRaw(ctx, orderID, h, nonce, rawTx); recErr != nil {
					return recErr
				}
				ownedHash = sql.NullString{String: h, Valid: true}
				return nil
			},
		)
		if sendErr != nil {
			if ownedHash.Valid || (!sent && sentHash == "") {
				_ = dbFailShareReversal(ctx, orderRef, ownedHash, sent, fmt.Sprintf("share reversal burn failed: %v", sendErr), adminUserID)
			}
			return fmt.Errorf("%w: unable to burn investor shares for order %s: %v", ErrOrderCannotRefund, orderRef, sendErr)
		}
		txHash = sentHash
	}

	found, succeeded, err := s.chain.BurnReceipt(ctx, txHash, info.TokenAddress.String, burnWallet, info.Quantity)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrChainUnavailable, err)
	}
	if !found {
		return fmt.Errorf("%w: share reversal transaction %s is still pending on-chain", ErrOrderCannotRefund, txHash)
	}
	if !succeeded {
		expected := sql.NullString{String: txHash, Valid: true}
		_ = dbFailShareReversal(ctx, orderRef, expected, true, fmt.Sprintf("share reversal burn reverted in transaction %s", txHash), adminUserID)
		return fmt.Errorf("%w: share reversal burn reverted in transaction %s", ErrOrderCannotRefund, txHash)
	}

	return dbCompleteShareReversal(ctx, orderRef, reason, txHash, adminUserID)
}

// RecoverStaleLifecycleOperations reconciles stale REFUND_PENDING and
// REVERSAL_IN_PROGRESS orders so interrupted background or operator mutations
// converge without waiting for manual intervention.
func (s *Service) RecoverStaleLifecycleOperations(ctx context.Context, limit int) {
	if s.chain == nil {
		return
	}

	refundRefs, err := dbListStalePendingRefundRefs(ctx, limit)
	if err != nil {
		logger.LogWarn("⚠️ Failed to list stale pending escrow refunds: %v", err)
	} else {
		for _, ref := range refundRefs {
			if ctx.Err() != nil {
				return
			}
			info, inspErr := dbInspectRefundOrder(ctx, ref)
			if inspErr != nil {
				logger.LogWarn("⚠️ Failed to inspect stale pending escrow refund [%s]: %v", ref, inspErr)
				continue
			}
			if info.StatusID != database.OrderStatusRefundPending || info.PaymentProvider != "ONCHAIN" {
				continue
			}
			reason := "PLATFORM"
			if info.RefundReason.Valid && (info.RefundReason.String == "PLATFORM" || info.RefundReason.String == "INVESTOR_REQUEST") {
				reason = info.RefundReason.String
			}
			if recErr := s.refundOnChainDeposit(ctx, ref, reason, info, 0); recErr != nil {
				logger.LogWarn("⏳ Stale escrow refund recovery for [%s] not finalized yet: %v", ref, recErr)
			} else {
				logger.LogInfo("✅ Recovered stale escrow refund for order [%s]", ref)
			}
		}
	}

	reversalRefs, err := dbListStaleShareReversalRefs(ctx, limit)
	if err != nil {
		logger.LogWarn("⚠️ Failed to list stale share reversals: %v", err)
		return
	}
	for _, ref := range reversalRefs {
		if ctx.Err() != nil {
			return
		}
		s.recoverSingleStaleShareReversal(ctx, ref)
	}
}

func (s *Service) recoverSingleStaleShareReversal(ctx context.Context, orderRef string) {
	info, err := dbInspectRefundOrder(ctx, orderRef)
	if err != nil {
		logger.LogWarn("⚠️ Failed to inspect stale share reversal [%s]: %v", orderRef, err)
		return
	}
	if info.StatusID != database.OrderStatusReversalInProgress || !info.ReversalTxHash.Valid {
		return
	}
	if !info.TokenAddress.Valid || !info.InvestorWallet.Valid {
		return
	}

	reason := "PLATFORM"
	if info.RefundReason.Valid && (info.RefundReason.String == "PLATFORM" || info.RefundReason.String == "INVESTOR_REQUEST") {
		reason = info.RefundReason.String
	}

	txHash := info.ReversalTxHash.String
	found, succeeded, rcErr := s.chain.BurnReceipt(ctx, txHash, info.TokenAddress.String, info.InvestorWallet.String, info.Quantity)
	if rcErr != nil {
		logger.LogWarn("⏳ Could not verify burn receipt %s for stale share reversal [%s]: %v", txHash, orderRef, rcErr)
		return
	}
	if found {
		if succeeded {
			if compErr := dbCompleteShareReversal(ctx, orderRef, reason, txHash, 0); compErr != nil {
				logger.LogWarn("⚠️ Failed to finalize recovered share reversal [%s]: %v", orderRef, compErr)
			} else {
				logger.LogInfo("✅ Finalized recovered share reversal for order [%s] (%s)", orderRef, txHash)
			}
			return
		}
		_ = dbFailShareReversal(ctx, orderRef, info.ReversalTxHash, true, fmt.Sprintf("share reversal burn reverted in transaction %s", txHash), 0)
		return
	}

	var burnNoncePtr *uint64
	if info.ReversalTxNonce.Valid && info.ReversalTxNonce.Int64 >= 0 {
		n := uint64(info.ReversalTxNonce.Int64)
		burnNoncePtr = &n
	}
	excluded, recErr := s.chain.ReconcileNonIdempotentTx(ctx, txHash, burnNoncePtr, info.ReversalRawTx)
	if recErr != nil {
		logger.LogWarn("⏳ Could not reconcile unmined share reversal %s for [%s]: %v", txHash, orderRef, recErr)
		return
	}
	if excluded {
		_ = dbFailShareReversal(ctx, orderRef, info.ReversalTxHash, false, fmt.Sprintf("share reversal burn %s excluded by higher confirmed signer nonce", txHash), 0)
		logger.LogInfo("🧹 Marked excluded stale share reversal [%s] as REVERSAL_FAILED for safe operator retry", orderRef)
		return
	}

	foundAfter, okAfter, afterErr := s.chain.BurnReceipt(ctx, txHash, info.TokenAddress.String, info.InvestorWallet.String, info.Quantity)
	if afterErr == nil && foundAfter {
		if okAfter {
			_ = dbCompleteShareReversal(ctx, orderRef, reason, txHash, 0)
		} else {
			_ = dbFailShareReversal(ctx, orderRef, info.ReversalTxHash, true, fmt.Sprintf("share reversal burn reverted in transaction %s", txHash), 0)
		}
	}
}
