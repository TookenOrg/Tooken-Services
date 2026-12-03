package services

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	orderDB "github.com/TookenOrg/tooken-services/internal/orders/database"
	"github.com/TookenOrg/tooken-services/internal/payments/database"
)

var (
	ErrOrderNotAwaitingPayment = database.ErrOrderNotAwaitingPayment // 409
	ErrOrderReservationExpired = database.ErrOrderReservationExpired // 409

	payGetIssuanceOrderByRef        = orderDB.GetIssuanceOrderByRef
	payConfirmManualPayment         = database.ConfirmIssuanceOrderPayment
	payConfirmOnChainPaymentWithLog = database.ConfirmOnChainIssuanceOrderPaymentWithLog
	payRecordOnChainRefundWithLog   = database.RecordOnChainIssuanceOrderRefundWithLog
	payReconcileSettled             = database.ReconcileOnChainIssuanceOrderSettled
	payFindOrderByPredicate         = database.FindOrderByPredicate
	payListStalledOnChain           = database.ListStalledOnChainOrders
)

func (s *Service) ConfirmIssuanceOrderPayment(ctx context.Context, orderReference string, userID int) (order server.IssuanceOrder, err error) {

	// 1 - Get issuance order
	currentOrder, err := payGetIssuanceOrderByRef(ctx, orderReference, true, 0)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = orderDB.ErrOrderNotFound
		}
		return
	}

	// 2 - Confirm the payment in the database
	err = payConfirmManualPayment(ctx, currentOrder.RealEstateId, orderReference, userID)
	if err != nil {
		return
	}

	// 3 - Get updated issuance order
	order, err = payGetIssuanceOrderByRef(ctx, orderReference, true, 0)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = orderDB.ErrOrderNotFound
		}
		return
	}

	return
}

// ConfirmOnChainPayment records an on-chain deposit for orderReference.
func (s *Service) ConfirmOnChainPayment(ctx context.Context, realEstateID int, orderReference, txHash string) (database.OnChainPaymentOutcome, error) {
	return payConfirmOnChainPaymentWithLog(ctx, realEstateID, orderReference, txHash, nil)
}

// ConfirmOnChainPaymentWithLog records an on-chain deposit with its EVM log index.
func (s *Service) ConfirmOnChainPaymentWithLog(ctx context.Context, realEstateID int, orderReference, txHash string, logIndex *int) (database.OnChainPaymentOutcome, error) {
	return payConfirmOnChainPaymentWithLog(ctx, realEstateID, orderReference, txHash, logIndex)
}

// RecordOnChainRefund records an on-chain escrow refund or emergency reclaim.
func (s *Service) RecordOnChainRefund(ctx context.Context, orderReference, refundTxHash, defaultReason, historyNote string) error {
	return payRecordOnChainRefundWithLog(ctx, orderReference, refundTxHash, nil, defaultReason, historyNote)
}

// RecordOnChainRefundWithLog records an on-chain escrow refund with its EVM log index.
func (s *Service) RecordOnChainRefundWithLog(ctx context.Context, orderReference, refundTxHash string, logIndex *int, defaultReason, historyNote string) error {
	return payRecordOnChainRefundWithLog(ctx, orderReference, refundTxHash, logIndex, defaultReason, historyNote)
}

// ReconcileOnChainSettled closes an order whose DvP settlement event was observed on-chain.
func (s *Service) ReconcileOnChainSettled(ctx context.Context, realEstateID int, orderReference, settleTxHash string) (bool, string, int64, error) {
	return payReconcileSettled(ctx, realEstateID, orderReference, settleTxHash)
}

// FindOrderByPredicate locates an order matching match(orderReference).
func (s *Service) FindOrderByPredicate(ctx context.Context, payerWallet string, match func(orderRef string) bool) (string, int, bool, error) {
	return payFindOrderByPredicate(ctx, payerWallet, match)
}

// ListStalledOnChainOrders returns ONCHAIN-paid orders stuck awaiting settlement or refund broadcast.
func (s *Service) ListStalledOnChainOrders(ctx context.Context, minAge time.Duration) ([]database.StalledOnChainOrderDTO, error) {
	return payListStalledOnChain(ctx, minAge)
}
