package handlers

import (
	"context"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	blockchainService "github.com/TookenOrg/tooken-services/internal/blockchain/services"
	blockchainUtils "github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	ordersDB "github.com/TookenOrg/tooken-services/internal/orders/database"
	ordersService "github.com/TookenOrg/tooken-services/internal/orders/services"
	paymentsDB "github.com/TookenOrg/tooken-services/internal/payments/database"
	"github.com/TookenOrg/tooken-services/pkg/logger"
)

const (
	defaultOrderExpirationSweepInterval = 30 * time.Second
	stalledOnChainOrderMinAge           = 15 * time.Second
	periodicRecoveryBatchLimit          = 25
)

type walletLinker interface {
	GetCurrentUserWallet(ctx context.Context, userID int) (server.UserWalletStatus, error)
	CreateWalletChallenge(ctx context.Context, userID int, rawWallet string) (server.UserWalletChallengeResponse, error)
	LinkCurrentUserWallet(ctx context.Context, userID int, req server.UserWalletLinkRequest) (server.UserWalletStatus, error)
}

type walletRotationRecoverer interface {
	RecoverInterruptedWalletRotations(ctx context.Context, limit int)
}

type dvpPaymentRelayer interface {
	BuildOrderPaymentQuote(
		ctx context.Context,
		params blockchainService.OrderQuoteParams,
	) (server.IssuanceOrderPaymentQuote, contracts.TookenDvPEscrowOrderQuote, []byte, error)
	RelayDepositWithAuthorization(
		ctx context.Context,
		params blockchainService.OrderQuoteParams,
		req server.SubmitIssuanceOrderAuthorizationRequest,
	) (string, error)
}

type escrowRefunder interface {
	RefundEscrowOrder(ctx context.Context, orderRef, refundReason string)
	RefundSurplusEscrowDeposit(ctx context.Context, orderRef string)
	CheckAndMarkFunded(ctx context.Context, realEstateID int, tokenAddress string, totalShares int64)
}

type surplusRefundProcessor interface {
	ProcessPendingSurplusRefunds(ctx context.Context, limit int)
}

type dvpOrderManager interface {
	ValidateOrderForOnChainPayment(ctx context.Context, orderRef string, userID int) (ordersDB.OrderQuoteInputsDTO, error)
	CancelIssuanceOrder(ctx context.Context, orderRef string, callerUserID int, isAdmin bool) (server.IssuanceOrder, error)
	PrepareRetryDelivery(ctx context.Context, orderRef string, adminUserID int) (ordersService.RetryDeliveryResult, error)
	RefundIssuanceOrder(ctx context.Context, orderRef, rawReason string, adminUserID int) (server.IssuanceOrder, error)
	FetchIssuanceOrder(ctx context.Context, orderRef string, isStaff bool, userID int) (server.IssuanceOrder, error)
	RunExpirationSweeper(ctx context.Context, interval time.Duration)
}

type staleLifecycleRecoverer interface {
	RecoverStaleLifecycleOperations(ctx context.Context, limit int)
}

type dvpPaymentCoordinator interface {
	ConfirmOnChainPayment(ctx context.Context, realEstateID int, orderReference, txHash string) (paymentsDB.OnChainPaymentOutcome, error)
	ConfirmOnChainPaymentWithLog(ctx context.Context, realEstateID int, orderReference, txHash string, logIndex *int) (paymentsDB.OnChainPaymentOutcome, error)
	RecordOnChainRefund(ctx context.Context, orderReference, refundTxHash, defaultReason, historyNote string) error
	RecordOnChainRefundWithLog(ctx context.Context, orderReference, refundTxHash string, logIndex *int, defaultReason, historyNote string) error
	ReconcileOnChainSettled(ctx context.Context, realEstateID int, orderReference, settleTxHash string) (bool, string, int64, error)
	FindOrderByPredicate(ctx context.Context, payerWallet string, match func(orderRef string) bool) (string, int, bool, error)
	ListStalledOnChainOrders(ctx context.Context, minAge time.Duration) ([]paymentsDB.StalledOnChainOrderDTO, error)
}

var _ blockchainService.DvPOrderCoordinator = (*Handler)(nil)

// FindOrderByOrderKey resolves an emitted bytes32 orderKey back to its
// canonical issuance order reference and asset ID.
func (h *Handler) FindOrderByOrderKey(ctx context.Context, payerWallet string, orderKey [32]byte) (string, int, bool, error) {
	return h.paymentCoord.FindOrderByPredicate(ctx, payerWallet, func(orderRef string) bool {
		computed, err := blockchainUtils.OrderKeyFromReference(orderRef)
		return err == nil && computed == orderKey
	})
}

// OnEscrowDeposited reconciles an on-chain Deposited event observed by DvPWatcher
// and launches either atomic DvP settlement or an automatic late/surplus deposit refund.
func (h *Handler) OnEscrowDeposited(ctx context.Context, assetID int, orderRef, txHash string, logIndex *int) error {
	outcome, err := h.paymentCoord.ConfirmOnChainPaymentWithLog(ctx, assetID, orderRef, txHash, logIndex)
	if err != nil {
		return err
	}

	bgCtx := context.WithoutCancel(ctx)
	switch outcome {
	case paymentsDB.OnChainPaymentConfirmed:
		h.startBackground("watcher DvP settlement of order "+orderRef, func() {
			h.deliverySvc.Deliver(bgCtx, orderRef)
		})
	case paymentsDB.OnChainPaymentRequiresRefund:
		h.startBackground("watcher automatic refund of late order "+orderRef, func() {
			h.escrowRefundSvc.RefundEscrowOrder(bgCtx, orderRef, "PLATFORM")
		})
	case paymentsDB.OnChainPaymentConflictManual:
		h.startBackground("watcher surplus escrow refund of manual order "+orderRef, func() {
			h.escrowRefundSvc.RefundSurplusEscrowDeposit(bgCtx, orderRef)
		})
	}
	return nil
}

// OnEscrowSettled reconciles an on-chain Settled event and updates asset funded
// status if the reconciliation closed the order locally for the first time.
func (h *Handler) OnEscrowSettled(ctx context.Context, assetID int, orderRef, txHash string) error {
	newlyClosed, tokenAddr, totalShares, err := h.paymentCoord.ReconcileOnChainSettled(ctx, assetID, orderRef, txHash)
	if err != nil {
		return err
	}
	if newlyClosed && h.escrowRefundSvc != nil {
		h.escrowRefundSvc.CheckAndMarkFunded(ctx, assetID, tokenAddr, totalShares)
	}
	return nil
}

// OnEscrowRefunded reconciles an on-chain Refunded or EmergencyReclaimed event.
func (h *Handler) OnEscrowRefunded(ctx context.Context, orderRef, txHash string, logIndex *int, emergency bool) error {
	note := "On-chain escrow refund observed"
	if emergency {
		note = "Escrow deposit reclaimed by investor after 72h emergency timeout"
	}
	return h.paymentCoord.RecordOnChainRefundWithLog(ctx, orderRef, txHash, logIndex, "PLATFORM", note)
}

// StartWorkers launches the long-lived DvP event watcher and unpaid-order
// expiration sweeper tied to parentCtx, after performing a best-effort startup
// TokenAgent verification on existing security tokens.
func (h *Handler) StartWorkers(parentCtx context.Context) {
	h.workerMu.Lock()
	defer h.workerMu.Unlock()

	if h.workersStarted {
		return
	}

	workerCtx, cancel := context.WithCancel(parentCtx)
	h.workerCancel = cancel
	h.workersStarted = true

	if h.blockchainSvc != nil {
		h.workers.Go(func() {
			if err := h.blockchainSvc.EnsureEscrowAgentsAtStartup(workerCtx); err != nil {
				logger.LogWarn("⚠️ Could not ensure TookenDvPEscrow TokenAgent roles at startup: %v", err)
			}
		})
	}

	if h.dvpWatcher != nil {
		h.workers.Go(func() {
			h.dvpWatcher.Run(workerCtx)
		})
	}

	if h.dvpOrders != nil {
		h.workers.Go(func() {
			h.dvpOrders.RunExpirationSweeper(workerCtx, defaultOrderExpirationSweepInterval)
		})
	}

	if h.paymentCoord != nil || h.escrowRefundSvc != nil || h.dvpOrders != nil || h.walletSvc != nil {
		h.workers.Go(func() {
			h.runStalledOnChainOrderRecovery(workerCtx, defaultOrderExpirationSweepInterval)
		})
	}
}

func (h *Handler) runStalledOnChainOrderRecovery(ctx context.Context, interval time.Duration) {
	h.recoverStalledOnChainOrders(ctx)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.recoverStalledOnChainOrders(ctx)
		}
	}
}

func (h *Handler) recoverStalledOnChainOrders(ctx context.Context) {
	bgCtx := context.WithoutCancel(ctx)

	if rotRec, ok := h.walletSvc.(walletRotationRecoverer); ok && ctx.Err() == nil {
		h.startBackground("recover interrupted wallet rotations", func() {
			rotRec.RecoverInterruptedWalletRotations(bgCtx, periodicRecoveryBatchLimit)
		})
	}

	if surplusProc, ok := h.escrowRefundSvc.(surplusRefundProcessor); ok && ctx.Err() == nil {
		h.startBackground("process pending surplus escrow refunds", func() {
			surplusProc.ProcessPendingSurplusRefunds(bgCtx, periodicRecoveryBatchLimit)
		})
	}

	if lifeRec, ok := h.dvpOrders.(staleLifecycleRecoverer); ok && ctx.Err() == nil {
		h.startBackground("recover stale order lifecycle operations", func() {
			lifeRec.RecoverStaleLifecycleOperations(bgCtx, periodicRecoveryBatchLimit)
		})
	}

	if h.paymentCoord == nil || (h.deliverySvc == nil && h.escrowRefundSvc == nil) {
		return
	}

	stalled, err := h.paymentCoord.ListStalledOnChainOrders(ctx, stalledOnChainOrderMinAge)
	if err != nil {
		if ctx.Err() == nil {
			logger.LogWarn("⚠️ Stalled on-chain order recovery scan failed: %v", err)
		}
		return
	}

	for _, ord := range stalled {
		ref := ord.OrderReference
		if ord.NeedsRefund {
			if h.escrowRefundSvc != nil {
				h.startBackground("recover automatic refund of stalled order "+ref, func() {
					h.escrowRefundSvc.RefundEscrowOrder(bgCtx, ref, "PLATFORM")
				})
			}
		} else if h.deliverySvc != nil {
			h.startBackground("recover DvP settlement of stalled order "+ref, func() {
				h.deliverySvc.Deliver(bgCtx, ref)
			})
		}
	}
}

// StopWorkers cancels long-lived background loops and waits for them to exit.
func (h *Handler) StopWorkers() {
	h.workerMu.Lock()
	cancel := h.workerCancel
	h.workerCancel = nil
	h.workersStarted = false
	h.workerMu.Unlock()

	if cancel != nil {
		cancel()
	}
	h.workers.Wait()
}
