package services

import (
	"context"
	"database/sql"
	"errors"
	"time"

	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/delivery/database"
	"github.com/TookenOrg/tooken-services/pkg/logger"
)

// Deliver turns a paid order into tokens in the investor's wallet. Meant for a
// goroutine detached from the HTTP request: it reports through the order
// status and the logs, not through a return value.
//
// It serves one rule — an order is never minted twice — and most of its
// branches do nothing on purpose. An order is only marked failed when nothing
// can have been broadcast, or when the chain said no. In every other case,
// including "not mined yet", it is left alone: marking it failed is what would
// let a second mint start.
func (s *Service) Deliver(ctx context.Context, orderRef string) {

	logger.LogInfo("🚀 Starting delivery of order %s", orderRef)

	defer func() {
		if p := recover(); p != nil {
			_ = logger.LogError("Delivery of order %s panicked, the order is left as it is: %v", orderRef, p)
		}
	}()

	target, err := s.startDelivery(ctx, orderRef)
	if err != nil {
		switch {
		case errors.Is(err, database.ErrOrderNotDeliverable):
			logger.LogInfo("🆗 Order %s is not awaiting delivery any more", orderRef)
		case errors.Is(err, database.ErrDeliveryRefused):
			// StartDelivery already recorded the failure.
			logger.LogWarn("⚠️ Delivery of order %s refused: %s", orderRef, err.Error())
			if target.PaymentProvider == "ONCHAIN" {
				s.RefundEscrowOrder(ctx, orderRef, "PLATFORM")
			}
		default:
			_ = logger.LogError("Failed to start delivery of order %s: %s", orderRef, err.Error())
		}
		return
	}

	switch target.PaymentProvider {
	case "ONCHAIN":
		s.deliverOnChain(ctx, orderRef, target)
		return
	case "MANUAL":
		// Direct mint path below.
	default:
		s.fail(ctx, orderRef, "the order carries no valid payment record", nil, false)
		return
	}

	var (
		txHash string
		sent   bool
	)
	rawMinter, useRawMinter := s.minter.(RawTokenMinter)
	if useRawMinter && s.recordTxWithRaw != nil {
		txHash, sent, err = rawMinter.SendMintSharesWithRawTx(ctx, target.TokenAddress, target.Wallet, target.Shares,
			func(hash string, nonce uint64, rawTx []byte) error {
				return s.recordTxWithRaw(ctx, target.OrderID, hash, nonce, rawTx)
			})
	} else {
		txHash, sent, err = s.minter.SendMintShares(ctx, target.TokenAddress, target.Wallet, target.Shares,
			func(hash string) error {
				return s.recordTxHash(ctx, target.OrderID, hash)
			})
	}

	if !sent {
		s.reportMintNotSent(ctx, orderRef, txHash, err)
		return
	}

	var (
		found     bool
		succeeded bool
	)
	if useRawMinter {
		found, succeeded, err = rawMinter.MintTokenReceipt(ctx, txHash, target.TokenAddress, target.Wallet, target.Shares)
	} else {
		found, succeeded, err = s.minter.MintReceipt(ctx, txHash, target.Wallet, target.Shares)
	}
	if err != nil {
		// The chain had the last word and we failed to hear it. The hash is
		// stored and the order stays in progress: nothing settles it yet, it
		// has to be checked on chain by hand.
		_ = logger.LogError("Failed to read the receipt of mint %s: %s", txHash, err.Error())
		return
	}

	if !found {
		logger.LogWarn("⏳ Mint %s of order %s is not mined yet: the order waits", txHash, orderRef)
		return
	}

	if !succeeded {
		// The transaction is on the chain, so its hash stays on the order.
		s.fail(ctx, orderRef, "the mint was mined but did not create the shares", &txHash, true)
		return
	}

	if err := s.completeDelivery(ctx, orderRef, txHash); err != nil {
		if errors.Is(err, database.ErrOrderNotDeliverable) {
			logger.LogInfo("🆗 Order %s was already settled by someone else", orderRef)
			return
		}
		_ = logger.LogError("Mint %s succeeded but order %s could not be closed: %s", txHash, orderRef, err.Error())
		return
	}

	logger.LogInfo("✅ Order %s delivered and closed, %d shares minted to %s", orderRef, target.Shares, target.Wallet)

	s.markFundedIfSoldOut(ctx, target)
}

func (s *Service) deliverOnChain(ctx context.Context, orderRef string, target database.DeliveryTargetDTO) {
	if s.settler == nil {
		s.fail(ctx, orderRef, "on-chain escrow settler is not configured", nil, false)
		return
	}

	txHash, sent, definitiveRevert, err := s.settler.SendSettleOrder(ctx, orderRef, func(hash string) error {
		return s.recordTxHash(ctx, target.OrderID, hash)
	})
	if !sent {
		s.reportMintNotSent(ctx, orderRef, txHash, err)
		if !errors.Is(err, database.ErrDeliveryAlreadyRecorded) && definitiveRevert {
			s.RefundEscrowOrder(ctx, orderRef, "PLATFORM")
		}
		return
	}

	found, succeeded, err := s.settler.SettleReceipt(ctx, txHash, orderRef, target.TokenAddress, target.Wallet, target.Shares)
	if err != nil {
		_ = logger.LogError("Failed to read the receipt of DvP settle %s: %s", txHash, err.Error())
		return
	}
	if !found {
		logger.LogWarn("⏳ DvP settle %s of order %s is not mined yet: the order waits", txHash, orderRef)
		return
	}
	if !succeeded {
		definitive, diagReason := s.settler.DiagnoseFailedSettle(ctx, orderRef)
		failReason := "the DvP settlement was mined but reverted on chain"
		if diagReason != "" {
			failReason = failReason + ": " + diagReason
		}
		s.fail(ctx, orderRef, failReason, &txHash, true)
		if definitive {
			s.RefundEscrowOrder(ctx, orderRef, "PLATFORM")
		} else {
			logger.LogWarn("⚠️ DvP settle %s of order %s reverted without confirmed permanent compliance failure; leaving deposit in escrow for operator inspection or retry", txHash, orderRef)
		}
		return
	}

	if err := s.completeDelivery(ctx, orderRef, txHash); err != nil {
		if errors.Is(err, database.ErrOrderNotDeliverable) {
			logger.LogInfo("🆗 Order %s was already settled by someone else", orderRef)
			return
		}
		_ = logger.LogError("DvP settle %s succeeded but order %s could not be closed: %s", txHash, orderRef, err.Error())
		return
	}

	logger.LogInfo("✅ Order %s settled via DvP escrow and closed, %d shares minted to %s", orderRef, target.Shares, target.Wallet)

	s.markFundedIfSoldOut(ctx, target)
}

// RefundEscrowOrder executes TookenDvPEscrow.refund(orderKey) for a failed or
// late-deposit ONCHAIN order and records the resulting REFUNDED state.
func (s *Service) RefundEscrowOrder(ctx context.Context, orderRef, refundReason string) {
	if s.settler == nil {
		_ = logger.LogError("Cannot refund escrow order %s: settler is not configured", orderRef)
		return
	}

	orderID, err := s.startEscrowRefund(ctx, orderRef, refundReason)
	if err != nil {
		if errors.Is(err, database.ErrOrderNotRefundable) {
			logger.LogInfo("🆗 Order %s is not awaiting automatic escrow refund", orderRef)
			return
		}
		_ = logger.LogError("Failed to start automatic escrow refund for order %s: %s", orderRef, err.Error())
		return
	}

	txHash, sent, err := s.settler.SendRefundOrder(ctx, orderRef, func(hash string) error {
		return s.recordRefundHash(ctx, orderID, hash)
	})
	if !sent {
		if errors.Is(err, database.ErrRefundAlreadyRecorded) {
			logger.LogInfo("🆗 Order %s is already being refunded by another worker", orderRef)
			return
		}
		if txHash != "" {
			if clearErr := s.clearRefundHash(ctx, orderID, txHash); clearErr != nil {
				_ = logger.LogError("Failed to clear unsent refund hash for order %s: %s", orderRef, clearErr.Error())
			}
		}
		_ = logger.LogError("Failed to broadcast escrow refund for order %s: %v", orderRef, err)
		return
	}

	found, succeeded, err := s.settler.RefundReceipt(ctx, txHash, orderRef, "")
	if err != nil {
		_ = logger.LogError("Failed to read receipt of escrow refund %s for order %s: %s", txHash, orderRef, err.Error())
		return
	}
	if !found {
		logger.LogWarn("⏳ Escrow refund %s of order %s is not mined yet", txHash, orderRef)
		return
	}
	if !succeeded {
		_ = logger.LogError("Escrow refund %s of order %s reverted on chain", txHash, orderRef)
		if s.clearFailedRefundHash != nil {
			if clearErr := s.clearFailedRefundHash(ctx, orderID, txHash, "automatic escrow refund reverted on chain"); clearErr != nil {
				_ = logger.LogError("Failed to clear reverted refund hash %s for order %s: %s", txHash, orderRef, clearErr.Error())
			}
		}
		return
	}

	if err := s.completeRefund(ctx, orderRef, txHash); err != nil {
		if errors.Is(err, database.ErrOrderNotRefundable) {
			logger.LogInfo("🆗 Order %s refund was already completed", orderRef)
			return
		}
		_ = logger.LogError("Escrow refund %s succeeded on chain but order %s could not be marked refunded: %s", txHash, orderRef, err.Error())
		return
	}

	logger.LogInfo("✅ Order %s refunded on chain (%s)", orderRef, txHash)
}

// RefundSurplusEscrowDeposit returns stablecoins locked in TookenDvPEscrow when
// an investor accidentally deposited on-chain for an order that was already paid
// manually off-chain, without altering the manual order lifecycle in PostgreSQL.
func (s *Service) RefundSurplusEscrowDeposit(ctx context.Context, orderRef string) {
	if s.settler == nil {
		_ = logger.LogError("Cannot refund surplus escrow deposit for %s: settler is not configured", orderRef)
		return
	}
	if s.listOrderSurplusRefunds == nil {
		return
	}

	rows, err := s.listOrderSurplusRefunds(ctx, orderRef)
	if err != nil {
		_ = logger.LogError("Failed to load pending surplus escrow refunds for order %s: %s", orderRef, err.Error())
		return
	}
	for _, row := range rows {
		s.processSurplusEscrowRefund(ctx, row)
	}
}

// ProcessPendingSurplusRefunds reconciles and retries unresolved surplus escrow
// deposits recorded in blk.escrow_surplus_refunds across crashes and restarts.
func (s *Service) ProcessPendingSurplusRefunds(ctx context.Context, limit int) {
	if s.settler == nil || s.listAllSurplusRefunds == nil {
		return
	}
	rows, err := s.listAllSurplusRefunds(ctx, limit)
	if err != nil {
		_ = logger.LogError("Failed to list pending surplus escrow refunds: %s", err.Error())
		return
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		s.processSurplusEscrowRefund(ctx, row)
	}
}

func (s *Service) processSurplusEscrowRefund(ctx context.Context, row database.SurplusEscrowRefundDTO) {
	orderRef := row.OrderReference
	inspector, hasInspector := s.settler.(EscrowDepositInspector)

	if row.RefundTxHash.Valid {
		existingHash := row.RefundTxHash.String
		found, succeeded, rcErr := s.settler.RefundReceipt(ctx, existingHash, orderRef, "")
		if rcErr != nil {
			_ = logger.LogError("Failed to inspect surplus escrow refund %s for order %s: %s", existingHash, orderRef, rcErr.Error())
			return
		}
		if found && succeeded {
			if err := s.completeSurplusRefund(ctx, orderRef, existingHash); err != nil {
				_ = logger.LogError("Surplus escrow refund %s succeeded on chain for order %s but could not be marked completed: %s", existingHash, orderRef, err.Error())
				return
			}
			logger.LogInfo("✅ Surplus escrow deposit on manually paid order %s reconciled as refunded (%s)", orderRef, existingHash)
			return
		}
		if !found {
			if !hasInspector {
				logger.LogWarn("⏳ Surplus escrow refund %s of order %s is still pending", existingHash, orderRef)
				return
			}
			known, knErr := inspector.IsTransactionKnown(ctx, existingHash)
			if knErr != nil {
				_ = logger.LogError("Failed to check mempool status of surplus refund %s for order %s: %s", existingHash, orderRef, knErr.Error())
				return
			}
			if known {
				logger.LogWarn("⏳ Surplus escrow refund %s of order %s is still in mempool", existingHash, orderRef)
				return
			}
			confStatus, latestStatus, exists, evHash, _, depErr := inspector.InspectConfirmedEscrowDeposit(ctx, orderRef)
			if depErr != nil {
				_ = logger.LogError("Failed to inspect escrow deposit of order %s for surplus refund: %s", orderRef, depErr.Error())
				return
			}
			if exists && confStatus == 3 {
				resolvedHash := existingHash
				if evHash != "" {
					resolvedHash = evHash
				}
				if err := s.completeSurplusRefund(ctx, orderRef, resolvedHash); err != nil {
					_ = logger.LogError("Failed to mark surplus escrow refund completed for order %s: %s", orderRef, err.Error())
				}
				return
			}
			if latestStatus == 3 {
				logger.LogWarn("⏳ Surplus escrow refund for order %s is mined at tip and awaiting confirmation depth", orderRef)
				return
			}
			if !exists && confStatus == 0 && latestStatus == 0 {
				_ = s.completeSurplusRefund(ctx, orderRef, existingHash)
				return
			}
		}
		if clearErr := s.clearSurplusRefundHash(ctx, row.ID, existingHash); clearErr != nil {
			_ = logger.LogError("Failed to clear failed surplus refund hash %s for order %s: %s", existingHash, orderRef, clearErr.Error())
			return
		}
	} else if hasInspector {
		confStatus, latestStatus, exists, evHash, _, depErr := inspector.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if depErr != nil {
			_ = logger.LogError("Failed to inspect escrow deposit of order %s before surplus refund: %s", orderRef, depErr.Error())
			return
		}
		if exists && confStatus == 3 {
			if err := s.completeSurplusRefund(ctx, orderRef, evHash); err != nil {
				_ = logger.LogError("Failed to complete already-refunded surplus deposit for order %s: %s", orderRef, err.Error())
			}
			return
		}
		if latestStatus == 3 {
			logger.LogWarn("⏳ Surplus escrow refund for order %s is mined at tip and awaiting confirmation depth", orderRef)
			return
		}
		if !exists && confStatus == 0 && latestStatus == 0 {
			_ = s.completeSurplusRefund(ctx, orderRef, "")
			return
		}
	}

	var claimedHash string
	txHash, sent, err := s.settler.SendRefundOrder(ctx, orderRef, func(h string) error {
		if claimErr := s.claimSurplusRefundHash(ctx, row.ID, h); claimErr != nil {
			return claimErr
		}
		claimedHash = h
		return nil
	})
	if !sent {
		if errors.Is(err, database.ErrRefundAlreadyRecorded) {
			logger.LogInfo("🆗 Surplus escrow deposit for order %s is already being refunded by another worker", orderRef)
			return
		}
		if claimedHash != "" {
			if clearErr := s.clearSurplusRefundHash(ctx, row.ID, claimedHash); clearErr != nil {
				_ = logger.LogError("Failed to clear unsent surplus refund hash for order %s: %s", orderRef, clearErr.Error())
			}
		}
		_ = logger.LogError("Failed to broadcast surplus escrow refund for order %s: %v", orderRef, err)
		return
	}

	found, succeeded, err := s.settler.RefundReceipt(ctx, txHash, orderRef, "")
	if err != nil {
		_ = logger.LogError("Failed to read receipt of surplus escrow refund %s for order %s: %s", txHash, orderRef, err.Error())
		return
	}
	if !found {
		logger.LogWarn("⏳ Surplus escrow refund %s of order %s is not mined yet", txHash, orderRef)
		return
	}
	if !succeeded {
		_ = logger.LogError("Surplus escrow refund %s of order %s reverted on chain", txHash, orderRef)
		if clearErr := s.clearSurplusRefundHash(ctx, row.ID, txHash); clearErr != nil {
			_ = logger.LogError("Failed to clear reverted surplus refund hash %s for order %s: %s", txHash, orderRef, clearErr.Error())
		}
		return
	}

	if err := s.completeSurplusRefund(ctx, orderRef, txHash); err != nil {
		_ = logger.LogError("Surplus escrow refund %s succeeded on chain for order %s but could not be marked completed: %s", txHash, orderRef, err.Error())
		return
	}

	logger.LogInfo("✅ Surplus escrow deposit on manually paid order %s refunded on chain (%s)", orderRef, txHash)
}

// CheckAndMarkFunded marks realEstateID as funded when all its offered shares
// exist on-chain. Used after reconciling a Settled event during crash recovery.
func (s *Service) CheckAndMarkFunded(ctx context.Context, realEstateID int, tokenAddress string, totalShares int64) {
	if tokenAddress == "" || totalShares <= 0 {
		return
	}
	s.markFundedIfSoldOut(ctx, database.DeliveryTargetDTO{
		RealEstateID: realEstateID,
		TokenAddress: tokenAddress,
		TotalShares:  totalShares,
	})
}

// markFundedIfSoldOut runs after a delivery is closed: when every share of the
// asset exists on chain, the asset is funded. It never fails the delivery, the
// shares are already in the wallet: every problem is logged and the asset
// stays as it is.
func (s *Service) markFundedIfSoldOut(ctx context.Context, target database.DeliveryTargetDTO) {
	for attempt := 0; attempt < 2; attempt++ {
		var supplyCheckedAt time.Time
		if s.markFunded == nil && s.readDatabaseClock != nil {
			now, err := s.readDatabaseClock(ctx)
			if err != nil {
				_ = logger.LogError("Failed to read database clock before supply check for real estate %d: %s",
					target.RealEstateID, err.Error())
				return
			}
			supplyCheckedAt = now
		}

		cmp, err := s.minter.CompareTotalSupply(ctx, target.TokenAddress, target.TotalShares)
		if err != nil {
			_ = logger.LogError("Failed to read the total supply of token %s, real estate %d is left as it is: %s",
				target.TokenAddress, target.RealEstateID, err.Error())
			return
		}

		switch {
		case cmp < 0:
			return
		case cmp > 0:
			// More shares than the asset offers: not a sale to celebrate.
			_ = logger.LogError("Token %s supply exceeds the %d shares of real estate %d: not marking it funded",
				target.TokenAddress, target.TotalShares, target.RealEstateID)
			return
		}

		var markErr error
		if s.markFunded != nil {
			markErr = s.markFunded(ctx, target.RealEstateID)
		} else if s.markFundedAfter != nil {
			markErr = s.markFundedAfter(ctx, target.RealEstateID, supplyCheckedAt)
		}

		if errors.Is(markErr, assetsDb.ErrSupplyRecheckRequired) && attempt == 0 {
			continue
		}
		if markErr != nil {
			if errors.Is(markErr, sql.ErrNoRows) {
				logger.LogInfo("🆗 Real estate %d is not fundraising any more", target.RealEstateID)
				return
			}
			_ = logger.LogError("Failed to mark real estate %d as funded: %s", target.RealEstateID, markErr.Error())
			return
		}

		logger.LogInfo("✅ Real estate %d is funded: all %d shares are on chain", target.RealEstateID, target.TotalShares)
		return
	}
}

// reportMintNotSent decides what to do when the mint never reached the network.
func (s *Service) reportMintNotSent(ctx context.Context, orderRef, txHash string, err error) {

	if errors.Is(err, database.ErrDeliveryAlreadyRecorded) {
		// Another delivery owns this mint: touching the order would fight it.
		logger.LogInfo("🆗 Order %s is already being minted by another delivery", orderRef)
		return
	}

	reason := "the mint could not be sent"
	if err != nil {
		reason = err.Error()
	}

	// Signed but never broadcast: the timeline keeps the attempt, the order
	// column does not.
	var hash *string
	if txHash != "" {
		hash = &txHash
	}

	s.fail(ctx, orderRef, reason, hash, false)
}

// fail records a delivery failure and says so, since nobody is waiting on a
// return value.
func (s *Service) fail(ctx context.Context, orderRef, reason string, txHash *string, reachedNetwork bool) {

	if err := s.failDelivery(ctx, orderRef, reason, txHash, reachedNetwork); err != nil {
		if errors.Is(err, database.ErrOrderNotDeliverable) {
			logger.LogInfo("🆗 Order %s was already settled by someone else", orderRef)
			return
		}
		_ = logger.LogError("Failed to mark order %s as failed: %s", orderRef, err.Error())
		return
	}

	logger.LogWarn("⚠️ Delivery of order %s failed: %s", orderRef, reason)
}
