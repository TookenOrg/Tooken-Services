package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/orders/database"
	"github.com/google/uuid"
)

type fakeChainLifecycle struct {
	depositStatus       uint8
	latestDepositStatus uint8
	depositExists       bool
	depositEventTxHash  string
	depositEventLogIdx  *int
	depositErr          error

	txKnown           bool
	txKnownErr        error
	reconcileOut      bool
	reconcileErr      error
	reconciled        int
	useAfterReconcile bool

	mintFound               bool
	mintOK                  bool
	mintErr                 error
	mintFoundAfterReconcile bool
	mintOKAfterReconcile    bool
	mintErrAfterReconcile   error

	settleFound bool
	settleOK    bool
	settleErr   error

	refundHash    string
	refundSent    bool
	refundSendErr error
	refundFound   bool
	refundOK      bool
	refundRcErr   error

	burnHash                string
	burnNonce               uint64
	burnRawTx               []byte
	burnSent                bool
	burnSendErr             error
	burnFound               bool
	burnOK                  bool
	burnRcErr               error
	burnFoundAfterReconcile bool
	burnOKAfterReconcile    bool
	burnErrAfterReconcile   error
}

func (f *fakeChainLifecycle) HasEscrowDeposit(_ context.Context, _ string) (uint8, bool, error) {
	return f.depositStatus, f.depositExists, f.depositErr
}

func (f *fakeChainLifecycle) InspectConfirmedEscrowDeposit(_ context.Context, _ string) (uint8, uint8, bool, string, *int, error) {
	latest := f.latestDepositStatus
	if latest == 0 {
		latest = f.depositStatus
	}
	evHash := f.depositEventTxHash
	if evHash == "" && (f.depositStatus == 2 || f.depositStatus == 3) {
		evHash = "0xcanonicalevent"
	}
	return f.depositStatus, latest, f.depositExists, evHash, f.depositEventLogIdx, f.depositErr
}

func (f *fakeChainLifecycle) IsTransactionKnown(_ context.Context, _ string) (bool, error) {
	return f.txKnown, f.txKnownErr
}

func (f *fakeChainLifecycle) ReconcileNonIdempotentTx(_ context.Context, _ string, _ *uint64, _ []byte) (bool, error) {
	f.reconciled++
	return f.reconcileOut, f.reconcileErr
}

func (f *fakeChainLifecycle) MintReceipt(_ context.Context, _, _ string, _ int) (bool, bool, error) {
	return f.mintFound, f.mintOK, f.mintErr
}

func (f *fakeChainLifecycle) MintTokenReceipt(_ context.Context, _, _, _ string, _ int) (bool, bool, error) {
	if f.useAfterReconcile && f.reconciled > 0 {
		return f.mintFoundAfterReconcile, f.mintOKAfterReconcile, f.mintErrAfterReconcile
	}
	return f.mintFound, f.mintOK, f.mintErr
}

func (f *fakeChainLifecycle) SettleReceipt(_ context.Context, _, _, _, _ string, _ int) (bool, bool, error) {
	return f.settleFound, f.settleOK, f.settleErr
}

func (f *fakeChainLifecycle) SendRefundOrder(_ context.Context, _ string, record func(string) error) (string, bool, error) {
	if f.refundHash != "" {
		if err := record(f.refundHash); err != nil {
			return f.refundHash, false, err
		}
	}
	return f.refundHash, f.refundSent, f.refundSendErr
}

func (f *fakeChainLifecycle) RefundReceipt(_ context.Context, _, _, _ string) (bool, bool, error) {
	return f.refundFound, f.refundOK, f.refundRcErr
}

func (f *fakeChainLifecycle) SendBurnShares(_ context.Context, _, _ string, _ int, record func(string) error) (string, bool, error) {
	if f.burnHash != "" {
		if err := record(f.burnHash); err != nil {
			return f.burnHash, false, err
		}
	}
	return f.burnHash, f.burnSent, f.burnSendErr
}

func (f *fakeChainLifecycle) SendBurnSharesWithRawTx(_ context.Context, _, _ string, _ int, record func(string, uint64, []byte) error) (string, bool, error) {
	if f.burnHash != "" {
		if err := record(f.burnHash, f.burnNonce, f.burnRawTx); err != nil {
			return f.burnHash, false, err
		}
	}
	return f.burnHash, f.burnSent, f.burnSendErr
}

func (f *fakeChainLifecycle) BurnReceipt(_ context.Context, txHash, _, _ string, _ int) (bool, bool, error) {
	if f.burnHash != "" && txHash != f.burnHash {
		return false, false, f.burnRcErr
	}
	if f.useAfterReconcile && f.reconciled > 0 {
		return f.burnFoundAfterReconcile, f.burnOKAfterReconcile, f.burnErrAfterReconcile
	}
	return f.burnFound, f.burnOK, f.burnRcErr
}

func stubOrderLifecycleDB(t *testing.T) {
	t.Helper()
	origQuote := dbGetOrderQuoteInputs
	origGet := dbGetIssuanceOrderByRef
	origList := dbListLapsedAwaitingOrders
	origMark := dbMarkOrderExpired
	origInspCancel := dbInspectCancelOrder
	origCommitCancel := dbCommitCancelOrder
	origInspRetry := dbInspectRetryDelivery
	origCommitRetry := dbCommitRetryDelivery
	origInspRefund := dbInspectRefundOrder
	origManualRefund := dbCommitManualUndeliveredRefund
	origPrepEscrow := dbPrepareEscrowRefund
	origRecEscrow := dbRecordEscrowRefundHash
	origClearEscrow := dbClearUnsentEscrowRefundHash
	origCompEscrow := dbCompleteEscrowRefund
	origPrepRev := dbPrepareShareReversal
	origRecRev := dbRecordReversalTxWithRaw
	origFailRev := dbFailShareReversal
	origCompRev := dbCompleteShareReversal
	origListStaleRefund := dbListStalePendingRefundRefs
	origListStaleRev := dbListStaleShareReversalRefs

	t.Cleanup(func() {
		dbGetOrderQuoteInputs = origQuote
		dbGetIssuanceOrderByRef = origGet
		dbListLapsedAwaitingOrders = origList
		dbMarkOrderExpired = origMark
		dbInspectCancelOrder = origInspCancel
		dbCommitCancelOrder = origCommitCancel
		dbInspectRetryDelivery = origInspRetry
		dbCommitRetryDelivery = origCommitRetry
		dbInspectRefundOrder = origInspRefund
		dbCommitManualUndeliveredRefund = origManualRefund
		dbPrepareEscrowRefund = origPrepEscrow
		dbRecordEscrowRefundHash = origRecEscrow
		dbClearUnsentEscrowRefundHash = origClearEscrow
		dbCompleteEscrowRefund = origCompEscrow
		dbPrepareShareReversal = origPrepRev
		dbRecordReversalTxWithRaw = origRecRev
		dbFailShareReversal = origFailRev
		dbCompleteShareReversal = origCompRev
		dbListStalePendingRefundRefs = origListStaleRefund
		dbListStaleShareReversalRefs = origListStaleRev
	})
}

func TestValidateOrderForOnChainPayment(t *testing.T) {
	stubOrderLifecycleDB(t)
	svc := NewService()

	base := database.OrderQuoteInputsDTO{
		OrderID:              1,
		OrderReference:       "ISS-20260417-QUOTE1",
		UserID:               42,
		AssetID:              10,
		AssetStatusID:        assetsDb.StatusFundraising,
		StatusID:             database.OrderStatusAwaitingPayment,
		Quantity:             5,
		CurrencyCode:         "EUR",
		GrossAmount:          "500.00",
		FeeAmount:            "12.50",
		AmountDue:            "512.50",
		PayoutWalletAddress:  sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
		SecurityTokenAddress: sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
		InvestorWallet:       sql.NullString{String: "0x3333333333333333333333333333333333333333", Valid: true},
		InvestorCustody:      sql.NullString{String: "external", Valid: true},
	}

	dbGetOrderQuoteInputs = func(_ context.Context, _ string, _ int) (database.OrderQuoteInputsDTO, error) {
		return base, nil
	}
	got, err := svc.ValidateOrderForOnChainPayment(context.Background(), "ISS-20260417-QUOTE1", 42)
	if err != nil || got.OrderID != 1 {
		t.Fatalf("expected valid quote inputs, got %+v, err=%v", got, err)
	}

	dbGetOrderQuoteInputs = func(_ context.Context, _ string, _ int) (database.OrderQuoteInputsDTO, error) {
		return database.OrderQuoteInputsDTO{}, database.ErrOrderNotFound
	}
	if _, err := svc.ValidateOrderForOnChainPayment(context.Background(), "ISS-X", 42); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound, got %v", err)
	}

	expired := base
	expired.ReservationExpired = true
	dbGetOrderQuoteInputs = func(_ context.Context, _ string, _ int) (database.OrderQuoteInputsDTO, error) {
		return expired, nil
	}
	if _, err := svc.ValidateOrderForOnChainPayment(context.Background(), "ISS-X", 42); !errors.Is(err, ErrOrderNotAwaitingPayment) {
		t.Fatalf("expected ErrOrderNotAwaitingPayment, got %v", err)
	}

	placeholder := base
	placeholder.InvestorCustody = sql.NullString{String: "placeholder", Valid: true}
	dbGetOrderQuoteInputs = func(_ context.Context, _ string, _ int) (database.OrderQuoteInputsDTO, error) {
		return placeholder, nil
	}
	if _, err := svc.ValidateOrderForOnChainPayment(context.Background(), "ISS-X", 42); !errors.Is(err, ErrInvestorWalletNotLinked) {
		t.Fatalf("expected ErrInvestorWalletNotLinked, got %v", err)
	}

	missingPayout := base
	missingPayout.PayoutWalletAddress = sql.NullString{}
	dbGetOrderQuoteInputs = func(_ context.Context, _ string, _ int) (database.OrderQuoteInputsDTO, error) {
		return missingPayout, nil
	}
	if _, err := svc.ValidateOrderForOnChainPayment(context.Background(), "ISS-X", 42); !errors.Is(err, ErrOrderMissingEscrowConfig) {
		t.Fatalf("expected ErrOrderMissingEscrowConfig, got %v", err)
	}

	fundedAsset := base
	fundedAsset.AssetStatusID = assetsDb.StatusFunded
	dbGetOrderQuoteInputs = func(_ context.Context, _ string, _ int) (database.OrderQuoteInputsDTO, error) {
		return fundedAsset, nil
	}
	if _, err := svc.ValidateOrderForOnChainPayment(context.Background(), "ISS-X", 42); !errors.Is(err, ErrRealEstateNotAvailable) {
		t.Fatalf("expected ErrRealEstateNotAvailable on closed asset, got %v", err)
	}

	rotating := base
	rotating.WalletRotationReserved = true
	dbGetOrderQuoteInputs = func(_ context.Context, _ string, _ int) (database.OrderQuoteInputsDTO, error) {
		return rotating, nil
	}
	if _, err := svc.ValidateOrderForOnChainPayment(context.Background(), "ISS-X", 42); !errors.Is(err, ErrInvestorWalletNotLinked) {
		t.Fatalf("expected ErrInvestorWalletNotLinked during wallet rotation, got %v", err)
	}
}

func TestExpirationSweeper(t *testing.T) {
	stubOrderLifecycleDB(t)

	var marked []string
	dbListLapsedAwaitingOrders = func(_ context.Context, _ int) ([]string, error) {
		return []string{"ISS-FUNDED", "ISS-ERR", "ISS-EXPIRE"}, nil
	}
	dbMarkOrderExpired = func(_ context.Context, ref string) (bool, error) {
		marked = append(marked, ref)
		return true, nil
	}

	callIdx := 0
	chain := &fakeChainLifecycle{}
	svc := NewService().WithChainLifecycle(chain)

	// Custom per-ref deposit responses via a wrapper.
	type perRefChain struct {
		*fakeChainLifecycle
	}
	_ = callIdx
	custom := &customDepositChain{
		results: map[string]struct {
			exists bool
			err    error
		}{
			"ISS-FUNDED": {exists: true},
			"ISS-ERR":    {err: errors.New("rpc glitch")},
			"ISS-EXPIRE": {exists: false},
		},
	}
	svc.WithChainLifecycle(custom)

	count, err := svc.SweepExpiredOrdersOnce(context.Background())
	if err != nil {
		t.Fatalf("SweepExpiredOrdersOnce failed: %v", err)
	}
	if count != 1 || len(marked) != 1 || marked[0] != "ISS-EXPIRE" {
		t.Fatalf("expected only ISS-EXPIRE marked, got count=%d marked=%v", count, marked)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	svc.RunExpirationSweeper(ctx, 10*time.Millisecond)
}

type customDepositChain struct {
	fakeChainLifecycle
	results map[string]struct {
		exists bool
		err    error
	}
}

func (c *customDepositChain) HasEscrowDeposit(_ context.Context, ref string) (uint8, bool, error) {
	r := c.results[ref]
	if r.exists {
		return 1, true, r.err
	}
	return 0, false, r.err
}

func TestCancelIssuanceOrder(t *testing.T) {
	stubOrderLifecycleDB(t)

	statusCancelled := database.OrderStatusCancelled
	dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{OrderRef: ref, StatusId: &statusCancelled, StatusCode: "CANCELLED"}, nil
	}

	t.Run("idempotent when already cancelled", func(t *testing.T) {
		dbInspectCancelOrder = func(_ context.Context, _ string, _ int, _ bool) (bool, int, error) {
			return true, 7, nil
		}
		ord, err := NewService().CancelIssuanceOrder(context.Background(), "ISS-C1", 7, false)
		if err != nil || ord.StatusCode != "CANCELLED" {
			t.Fatalf("expected CANCELLED order, got %+v, err=%v", ord, err)
		}
	})

	t.Run("refuses when escrow deposit exists on-chain", func(t *testing.T) {
		dbInspectCancelOrder = func(_ context.Context, _ string, _ int, _ bool) (bool, int, error) {
			return false, 7, nil
		}
		svc := NewService().WithChainLifecycle(&fakeChainLifecycle{depositStatus: 1, depositExists: true})
		_, err := svc.CancelIssuanceOrder(context.Background(), "ISS-C2", 7, false)
		if !errors.Is(err, ErrOrderCannotCancel) {
			t.Fatalf("expected ErrOrderCannotCancel, got %v", err)
		}
	})

	t.Run("surfaces chain unavailability when escrow check errors", func(t *testing.T) {
		dbInspectCancelOrder = func(_ context.Context, _ string, _ int, _ bool) (bool, int, error) {
			return false, 7, nil
		}
		svc := NewService().WithChainLifecycle(&fakeChainLifecycle{depositErr: errors.New("dial error")})
		_, err := svc.CancelIssuanceOrder(context.Background(), "ISS-C3", 7, false)
		if !errors.Is(err, ErrChainUnavailable) {
			t.Fatalf("expected ErrChainUnavailable, got %v", err)
		}
	})

	t.Run("commits cancellation when no escrow deposit exists", func(t *testing.T) {
		committed := false
		dbInspectCancelOrder = func(_ context.Context, _ string, _ int, _ bool) (bool, int, error) {
			return false, 7, nil
		}
		dbCommitCancelOrder = func(_ context.Context, _ string, _ int) error {
			committed = true
			return nil
		}
		svc := NewService().WithChainLifecycle(&fakeChainLifecycle{depositExists: false})
		ord, err := svc.CancelIssuanceOrder(context.Background(), "ISS-C4", 7, false)
		if err != nil || !committed || ord.StatusCode != "CANCELLED" {
			t.Fatalf("expected committed CANCELLED order, got committed=%t ord=%+v err=%v", committed, ord, err)
		}
	})
}

func TestPrepareRetryDelivery(t *testing.T) {
	stubOrderLifecycleDB(t)

	dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{OrderRef: ref}, nil
	}

	t.Run("already closed returns NeedsDeliver false", func(t *testing.T) {
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{StatusID: database.OrderStatusClosed}, nil
		}
		res, err := NewService().PrepareRetryDelivery(context.Background(), "ISS-R1", 1)
		if err != nil || res.NeedsDeliver {
			t.Fatalf("expected NeedsDeliver=false, got %+v err=%v", res, err)
		}
	})

	t.Run("non-retryable status returns ErrOrderCannotRetryDelivery", func(t *testing.T) {
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{StatusID: database.OrderStatusAwaitingPayment}, nil
		}
		_, err := NewService().PrepareRetryDelivery(context.Background(), "ISS-R2", 1)
		if !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("expected ErrOrderCannotRetryDelivery, got %v", err)
		}
	})

	t.Run("previous ONCHAIN settle reverted resets order and requests Deliver", func(t *testing.T) {
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				StatusID:        database.OrderStatusDeliveryFailed,
				PaymentProvider: "ONCHAIN",
				DeliveryTxHash:  sql.NullString{String: "0xabc", Valid: true},
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				Quantity:        5,
			}, nil
		}
		dbCommitRetryDelivery = func(_ context.Context, _ string, _ int, _ sql.NullString, _ string, confirmed bool) (bool, error) {
			if confirmed {
				t.Fatal("expected confirmed=false on reverted tx")
			}
			return true, nil
		}
		svc := NewService().WithChainLifecycle(&fakeChainLifecycle{settleFound: true, settleOK: false})
		res, err := svc.PrepareRetryDelivery(context.Background(), "ISS-R3", 1)
		if err != nil || !res.NeedsDeliver {
			t.Fatalf("expected NeedsDeliver=true, got %+v err=%v", res, err)
		}
	})

	t.Run("previous MANUAL mint already succeeded finalizes without second mint", func(t *testing.T) {
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				AssetID:         9,
				TotalShares:     100,
				StatusID:        database.OrderStatusDeliveryInProgress,
				PaymentProvider: "MANUAL",
				DeliveryTxHash:  sql.NullString{String: "0xdef", Valid: true},
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				Quantity:        10,
			}, nil
		}
		dbCommitRetryDelivery = func(_ context.Context, _ string, _ int, _ sql.NullString, _ string, confirmed bool) (bool, error) {
			if !confirmed {
				t.Fatal("expected confirmed=true")
			}
			return false, nil
		}
		svc := NewService().WithChainLifecycle(&fakeChainLifecycle{mintFound: true, mintOK: true})
		res, err := svc.PrepareRetryDelivery(context.Background(), "ISS-R4", 1)
		if err != nil || res.NeedsDeliver || !res.CheckFunded {
			t.Fatalf("expected finalized without second mint and CheckFunded=true, got %+v err=%v", res, err)
		}
	})

	t.Run("pending previous tx refuses retry", func(t *testing.T) {
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				StatusID:        database.OrderStatusDeliveryInProgress,
				PaymentProvider: "MANUAL",
				DeliveryTxHash:  sql.NullString{String: "0xpend", Valid: true},
			}, nil
		}
		svc := NewService().WithChainLifecycle(&fakeChainLifecycle{mintFound: false})
		if _, err := svc.PrepareRetryDelivery(context.Background(), "ISS-R5", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("expected ErrOrderCannotRetryDelivery, got %v", err)
		}
	})
}

func TestRefundIssuanceOrder(t *testing.T) {
	stubOrderLifecycleDB(t)

	statusRefunded := database.OrderStatusRefunded
	dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{OrderRef: ref, StatusId: &statusRefunded, StatusCode: "REFUNDED"}, nil
	}

	t.Run("rejects invalid refund reason", func(t *testing.T) {
		if _, err := NewService().RefundIssuanceOrder(context.Background(), "ISS-F1", "OTHER", 1); !errors.Is(err, ErrInvalidRefundReason) {
			t.Fatalf("expected ErrInvalidRefundReason, got %v", err)
		}
	})

	t.Run("idempotent when already refunded", func(t *testing.T) {
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{StatusID: database.OrderStatusRefunded}, nil
		}
		ord, err := NewService().RefundIssuanceOrder(context.Background(), "ISS-F2", "PLATFORM", 1)
		if err != nil || ord.StatusCode != "REFUNDED" {
			t.Fatalf("expected REFUNDED, got %+v err=%v", ord, err)
		}
	})

	t.Run("undelivered MANUAL order commits manual refund", func(t *testing.T) {
		var gotReason string
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				StatusID:        database.OrderStatusPaymentConfirmed,
				PaymentProvider: "MANUAL",
			}, nil
		}
		dbCommitManualUndeliveredRefund = func(_ context.Context, _, reason string, _ int) error {
			gotReason = reason
			return nil
		}
		ord, err := NewService().RefundIssuanceOrder(context.Background(), "ISS-F3", "investor_request", 1)
		if err != nil || gotReason != "INVESTOR_REQUEST" || ord.StatusCode != "REFUNDED" {
			t.Fatalf("expected INVESTOR_REQUEST manual refund, got reason=%q ord=%+v err=%v", gotReason, ord, err)
		}
	})

	t.Run("undelivered ONCHAIN order executes escrow refund", func(t *testing.T) {
		completed := false
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         55,
				StatusID:        database.OrderStatusDeliveryFailed,
				PaymentProvider: "ONCHAIN",
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			}, nil
		}
		dbPrepareEscrowRefund = func(_ context.Context, _, _ string, _ int, _ sql.NullString, _ bool) (int64, string, error) {
			return 55, "", nil
		}
		dbRecordEscrowRefundHash = func(_ context.Context, _ int64, _ string) error { return nil }
		dbCompleteEscrowRefund = func(_ context.Context, _, _, txHash string, _ int) error {
			completed = txHash == "0xescrowref"
			return nil
		}
		chain := &fakeChainLifecycle{
			refundHash:  "0xescrowref",
			refundSent:  true,
			refundFound: true,
			refundOK:    true,
		}
		ord, err := NewService().WithChainLifecycle(chain).RefundIssuanceOrder(context.Background(), "ISS-F4", "PLATFORM", 1)
		if err != nil || !completed || ord.StatusCode != "REFUNDED" {
			t.Fatalf("expected completed escrow refund, got completed=%t ord=%+v err=%v", completed, ord, err)
		}
	})

	t.Run("CLOSED MANUAL order burns investor shares then records refund", func(t *testing.T) {
		completed := false
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         77,
				AssetID:         3,
				Quantity:        4,
				StatusID:        database.OrderStatusClosed,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			}, nil
		}
		dbPrepareShareReversal = func(_ context.Context, _ int, _, _ string, _ int, _ sql.NullString, _ bool) (int64, string, string, error) {
			return 77, "", "0x2222222222222222222222222222222222222222", nil
		}
		dbRecordReversalTxWithRaw = func(_ context.Context, _ int64, _ string, _ uint64, _ []byte) error { return nil }
		dbCompleteShareReversal = func(_ context.Context, _, _, txHash string, _ int) error {
			completed = txHash == "0xburn1"
			return nil
		}
		chain := &fakeChainLifecycle{
			burnHash:  "0xburn1",
			burnSent:  true,
			burnFound: true,
			burnOK:    true,
		}
		ord, err := NewService().WithChainLifecycle(chain).RefundIssuanceOrder(context.Background(), "ISS-F5", "PLATFORM", 1)
		if err != nil || !completed || ord.StatusCode != "REFUNDED" {
			t.Fatalf("expected share burn + refund, got completed=%t ord=%+v err=%v", completed, ord, err)
		}
	})

	t.Run("CLOSED ONCHAIN order is refused with ErrOrderCannotRefund", func(t *testing.T) {
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         78,
				AssetID:         3,
				Quantity:        4,
				StatusID:        database.OrderStatusClosed,
				PaymentProvider: "ONCHAIN",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			}, nil
		}
		chain := &fakeChainLifecycle{burnFound: true, burnOK: true}
		if _, err := NewService().WithChainLifecycle(chain).RefundIssuanceOrder(context.Background(), "ISS-F5-OC", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("expected ErrOrderCannotRefund on settled ONCHAIN order, got %v", err)
		}
	})

	t.Run("burn revert marks REVERSAL_FAILED and returns ErrOrderCannotRefund", func(t *testing.T) {
		failedMarked := false
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         88,
				AssetID:         3,
				Quantity:        4,
				StatusID:        database.OrderStatusClosed,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			}, nil
		}
		dbPrepareShareReversal = func(_ context.Context, _ int, _, _ string, _ int, _ sql.NullString, _ bool) (int64, string, string, error) {
			return 88, "", "0x2222222222222222222222222222222222222222", nil
		}
		dbRecordReversalTxWithRaw = func(_ context.Context, _ int64, _ string, _ uint64, _ []byte) error { return nil }
		dbFailShareReversal = func(_ context.Context, _ string, _ sql.NullString, _ bool, _ string, _ int) error {
			failedMarked = true
			return nil
		}
		chain := &fakeChainLifecycle{
			burnHash:    "",
			burnSent:    false,
			burnSendErr: errors.New("execution reverted: insufficient balance"),
		}
		_, err := NewService().WithChainLifecycle(chain).RefundIssuanceOrder(context.Background(), "ISS-F6", "PLATFORM", 1)
		if !errors.Is(err, ErrOrderCannotRefund) || !failedMarked {
			t.Fatalf("expected ErrOrderCannotRefund + FailShareReversal, got failed=%t err=%v", failedMarked, err)
		}
	})

	t.Run("rejects unpaid order", func(t *testing.T) {
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{StatusID: database.OrderStatusAwaitingPayment}, nil
		}
		if _, err := NewService().RefundIssuanceOrder(context.Background(), "ISS-F7", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("expected ErrOrderCannotRefund, got %v", err)
		}
	})

	t.Run("escrow refund reconciles existing refund tx hash and handles nil chain", func(t *testing.T) {
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         91,
				StatusID:        database.OrderStatusRefundPending,
				PaymentProvider: "ONCHAIN",
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				RefundTxHash:    sql.NullString{String: "0xprevref", Valid: true},
			}, nil
		}
		if _, err := NewService().RefundIssuanceOrder(context.Background(), "ISS-F8", "PLATFORM", 1); !errors.Is(err, ErrChainUnavailable) {
			t.Fatalf("expected ErrChainUnavailable without chain, got %v", err)
		}

		completed := false
		dbCompleteEscrowRefund = func(_ context.Context, _, _, txHash string, _ int) error {
			completed = txHash == "0xprevref"
			return nil
		}
		chainOK := &fakeChainLifecycle{refundFound: true, refundOK: true}
		if _, err := NewService().WithChainLifecycle(chainOK).RefundIssuanceOrder(context.Background(), "ISS-F8", "PLATFORM", 1); err != nil || !completed {
			t.Fatalf("expected reconciliation of existing refund tx, got completed=%t err=%v", completed, err)
		}

		chainPending := &fakeChainLifecycle{refundFound: false}
		if _, err := NewService().WithChainLifecycle(chainPending).RefundIssuanceOrder(context.Background(), "ISS-F8", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("expected pending refund to return ErrOrderCannotRefund, got %v", err)
		}
	})

	t.Run("share reversal reconciles existing burn tx hash and handles reverted burn receipt", func(t *testing.T) {
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         92,
				AssetID:         3,
				Quantity:        4,
				StatusID:        database.OrderStatusReversalInProgress,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				ReversalTxHash:  sql.NullString{String: "0xprevburn", Valid: true},
			}, nil
		}
		if _, err := NewService().RefundIssuanceOrder(context.Background(), "ISS-F9", "PLATFORM", 1); !errors.Is(err, ErrChainUnavailable) {
			t.Fatalf("expected ErrChainUnavailable without chain, got %v", err)
		}

		reconciled := false
		dbCompleteShareReversal = func(_ context.Context, _, _, txHash string, _ int) error {
			reconciled = txHash == "0xprevburn"
			return nil
		}
		chainOK := &fakeChainLifecycle{burnFound: true, burnOK: true}
		if _, err := NewService().WithChainLifecycle(chainOK).RefundIssuanceOrder(context.Background(), "ISS-F9", "PLATFORM", 1); err != nil || !reconciled {
			t.Fatalf("expected reconciliation of existing burn tx, got reconciled=%t err=%v", reconciled, err)
		}

		// Reverted receipt on newly sent burn marks REVERSAL_FAILED.
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         93,
				AssetID:         3,
				Quantity:        4,
				StatusID:        database.OrderStatusClosed,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			}, nil
		}
		dbPrepareShareReversal = func(_ context.Context, _ int, _, _ string, _ int, _ sql.NullString, _ bool) (int64, string, string, error) {
			return 93, "0xrevertedburn", "0x2222222222222222222222222222222222222222", nil
		}
		failedCalled := false
		dbFailShareReversal = func(_ context.Context, _ string, _ sql.NullString, clearHash bool, _ string, _ int) error {
			failedCalled = clearHash
			return nil
		}
		chainReverted := &fakeChainLifecycle{burnFound: true, burnOK: false}
		if _, err := NewService().WithChainLifecycle(chainReverted).RefundIssuanceOrder(context.Background(), "ISS-F9", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) || !failedCalled {
			t.Fatalf("expected reverted burn receipt to mark failure, got failedCalled=%t err=%v", failedCalled, err)
		}

		// Pending burn receipt returns ErrOrderCannotRefund; receipt RPC error returns ErrChainUnavailable.
		dbPrepareShareReversal = func(_ context.Context, _ int, _, _ string, _ int, _ sql.NullString, _ bool) (int64, string, string, error) {
			return 93, "0xpendingburn", "0x2222222222222222222222222222222222222222", nil
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{burnFound: false}).RefundIssuanceOrder(context.Background(), "ISS-F9", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("expected pending burn to return ErrOrderCannotRefund, got %v", err)
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{burnRcErr: errors.New("rpc timeout")}).RefundIssuanceOrder(context.Background(), "ISS-F9", "PLATFORM", 1); !errors.Is(err, ErrChainUnavailable) {
			t.Fatalf("expected burn receipt RPC error to return ErrChainUnavailable, got %v", err)
		}
	})

	t.Run("escrow refund receipt RPC error returns ErrChainUnavailable and reverted receipt retries", func(t *testing.T) {
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         94,
				StatusID:        database.OrderStatusRefundPending,
				PaymentProvider: "ONCHAIN",
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				RefundTxHash:    sql.NullString{String: "0xoldref", Valid: true},
			}, nil
		}
		dbPrepareEscrowRefund = func(_ context.Context, _, _ string, _ int, _ sql.NullString, clearHash bool) (int64, string, error) {
			if clearHash {
				return 94, "", nil
			}
			return 94, "0xoldref", nil
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{refundRcErr: errors.New("rpc timeout")}).RefundIssuanceOrder(context.Background(), "ISS-F10", "PLATFORM", 1); !errors.Is(err, ErrChainUnavailable) {
			t.Fatalf("expected refund receipt RPC error to return ErrChainUnavailable, got %v", err)
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{refundFound: true, refundOK: false}).RefundIssuanceOrder(context.Background(), "ISS-F10", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("expected reverted refund receipt to return ErrOrderCannotRefund, got %v", err)
		}
	})

	t.Run("sweeper skips cancelled context, DB list errors, and mark errors", func(t *testing.T) {
		dbListLapsedAwaitingOrders = func(_ context.Context, _ int) ([]string, error) {
			return nil, errors.New("db down")
		}
		if _, err := NewService().SweepExpiredOrdersOnce(context.Background()); err == nil {
			t.Fatal("expected SweepExpiredOrdersOnce list error")
		}

		cancelledCtx, cancel := context.WithCancel(context.Background())
		cancel()
		dbListLapsedAwaitingOrders = func(_ context.Context, _ int) ([]string, error) {
			return []string{"ISS-CANCELLED-CTX"}, nil
		}
		if _, err := NewService().SweepExpiredOrdersOnce(cancelledCtx); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}

		dbMarkOrderExpired = func(_ context.Context, _ string) (bool, error) {
			return false, errors.New("mark failed")
		}
		if n, err := NewService().SweepExpiredOrdersOnce(context.Background()); err != nil || n != 0 {
			t.Fatalf("expected mark error to be skipped with n=0, got (%d, %v)", n, err)
		}

		// Default interval branch in RunExpirationSweeper exits cleanly on cancelled context.
		NewService().RunExpirationSweeper(cancelledCtx, 0)
	})

	t.Run("PrepareRetryDelivery and RefundIssuanceOrder guard stale mempool, settled ONCHAIN, and deposit state paths", func(t *testing.T) {
		svc := NewService()

		// Active non-stale DELIVERY_IN_PROGRESS without tx hash is refused.
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				StatusID:        database.OrderStatusDeliveryInProgress,
				PaymentProvider: "ONCHAIN",
				IsStale:         false,
			}, nil
		}
		if _, err := svc.PrepareRetryDelivery(context.Background(), "ISS-P1", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("active DELIVERY_IN_PROGRESS = %v, want ErrOrderCannotRetryDelivery", err)
		}

		// Unsupported payment provider is refused.
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				StatusID:        database.OrderStatusDeliveryFailed,
				PaymentProvider: "",
			}, nil
		}
		if _, err := svc.PrepareRetryDelivery(context.Background(), "ISS-P2", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("missing payment provider = %v, want ErrOrderCannotRetryDelivery", err)
		}

		// Stale ONCHAIN order with unmined hash checks IsTransactionKnown then HasEscrowDeposit.
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				StatusID:        database.OrderStatusDeliveryInProgress,
				PaymentProvider: "ONCHAIN",
				DeliveryTxHash:  sql.NullString{String: "0xphantomsettle", Valid: true},
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				Quantity:        2,
				IsStale:         true,
			}, nil
		}
		dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
			return server.IssuanceOrder{OrderRef: ref, StatusCode: "PAYMENT_CONFIRMED"}, nil
		}

		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{txKnownErr: errors.New("rpc down")}).PrepareRetryDelivery(context.Background(), "ISS-P3", 1); !errors.Is(err, ErrChainUnavailable) {
			t.Fatalf("txKnownErr = %v, want ErrChainUnavailable", err)
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{txKnown: true}).PrepareRetryDelivery(context.Background(), "ISS-P3", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("txKnown=true = %v, want ErrOrderCannotRetryDelivery", err)
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{depositExists: false}).PrepareRetryDelivery(context.Background(), "ISS-P3", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("no escrow deposit = %v, want ErrOrderCannotRetryDelivery", err)
		}

		var gotConfirmed bool
		dbCommitRetryDelivery = func(_ context.Context, _ string, _ int, _ sql.NullString, _ string, confirmed bool) (bool, error) {
			gotConfirmed = confirmed
			return !confirmed, nil
		}
		resSettled, err := NewService().WithChainLifecycle(&fakeChainLifecycle{depositExists: true, depositStatus: 2}).PrepareRetryDelivery(context.Background(), "ISS-P3", 1)
		if err != nil || !gotConfirmed || resSettled.NeedsDeliver {
			t.Fatalf("depositStatus=2 = (%+v, %v), gotConfirmed=%v", resSettled, err, gotConfirmed)
		}
		resActive, err := NewService().WithChainLifecycle(&fakeChainLifecycle{depositExists: true, depositStatus: 1}).PrepareRetryDelivery(context.Background(), "ISS-P3", 1)
		if err != nil || gotConfirmed || !resActive.NeedsDeliver {
			t.Fatalf("depositStatus=1 = (%+v, %v), gotConfirmed=%v", resActive, err, gotConfirmed)
		}

		// Settled ONCHAIN order refuses post-delivery refund with ErrOrderCannotRefund.
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				StatusID:        database.OrderStatusClosed,
				PaymentProvider: "ONCHAIN",
			}, nil
		}
		if _, err := svc.RefundIssuanceOrder(context.Background(), "ISS-SETTLED-ONCHAIN", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("settled ONCHAIN refund = %v, want ErrOrderCannotRefund", err)
		}

		// Stale ONCHAIN refund hash checks IsTransactionKnown and HasEscrowDeposit.
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         101,
				StatusID:        database.OrderStatusRefundPending,
				PaymentProvider: "ONCHAIN",
				RefundTxHash:    sql.NullString{String: "0xphantomrefund", Valid: true},
				IsStale:         true,
			}, nil
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{txKnown: true}).RefundIssuanceOrder(context.Background(), "ISS-STALE-REF", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("stale refund txKnown=true = %v, want ErrOrderCannotRefund", err)
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{depositExists: false}).RefundIssuanceOrder(context.Background(), "ISS-STALE-REF", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("stale refund missing deposit = %v, want ErrOrderCannotRefund", err)
		}
		reconciledStale := false
		dbCompleteEscrowRefund = func(_ context.Context, _, _, _ string, _ int) error {
			reconciledStale = true
			return nil
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{depositExists: true, depositStatus: 3}).RefundIssuanceOrder(context.Background(), "ISS-STALE-REF", "PLATFORM", 1); err != nil || !reconciledStale {
			t.Fatalf("stale refund depositStatus=3 = (reconciled=%v, err=%v)", reconciledStale, err)
		}

		// Stale MANUAL reversal burn hash checks IsTransactionKnown before clearing.
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         102,
				AssetID:         3,
				Quantity:        2,
				StatusID:        database.OrderStatusReversalInProgress,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				ReversalTxHash:  sql.NullString{String: "0xphantomburn", Valid: true},
				IsStale:         true,
			}, nil
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{txKnown: true}).RefundIssuanceOrder(context.Background(), "ISS-STALE-BURN", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("stale burn txKnown=true = %v, want ErrOrderCannotRefund", err)
		}

		// Stale MANUAL reversal burn superseded by confirmed nonce clears hash and sends fresh burn.
		origPrepRev := dbPrepareShareReversal
		origRecordBurnRaw := dbRecordReversalTxWithRaw
		origCompleteRev := dbCompleteShareReversal
		origFailRev := dbFailShareReversal
		origCommitRetry := dbCommitRetryDelivery
		origGetByRef := dbGetIssuanceOrderByRef
		origListStaleRef := dbListStalePendingRefundRefs
		origListStaleRev := dbListStaleShareReversalRefs
		origCompleteEscRef := dbCompleteEscrowRefund
		t.Cleanup(func() {
			dbPrepareShareReversal = origPrepRev
			dbRecordReversalTxWithRaw = origRecordBurnRaw
			dbCompleteShareReversal = origCompleteRev
			dbFailShareReversal = origFailRev
			dbCommitRetryDelivery = origCommitRetry
			dbGetIssuanceOrderByRef = origGetByRef
			dbListStalePendingRefundRefs = origListStaleRef
			dbListStaleShareReversalRefs = origListStaleRev
			dbCompleteEscrowRefund = origCompleteEscRef
		})

		clearedBurn := false
		recordedRawBurn := false
		completedBurn := false
		dbPrepareShareReversal = func(_ context.Context, _ int, _, _ string, _ int, _ sql.NullString, clearReverted bool) (int64, string, string, error) {
			clearedBurn = clearReverted
			return 102, "", "0x2222222222222222222222222222222222222222", nil
		}
		dbRecordReversalTxWithRaw = func(_ context.Context, _ int64, _ string, _ uint64, _ []byte) error {
			recordedRawBurn = true
			return nil
		}
		dbCompleteShareReversal = func(_ context.Context, _, _, _ string, _ int) error {
			completedBurn = true
			return nil
		}
		dbGetIssuanceOrderByRef = func(_ context.Context, _ string, _ bool, _ int) (server.IssuanceOrder, error) {
			return server.IssuanceOrder{StatusCode: "REFUNDED"}, nil
		}
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         102,
				AssetID:         3,
				Quantity:        2,
				StatusID:        database.OrderStatusReversalInProgress,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				ReversalTxHash:  sql.NullString{String: "0xphantomburn", Valid: true},
				ReversalTxNonce: sql.NullInt64{Int64: 7, Valid: true},
				ReversalRawTx:   []byte{0x02, 0xf8},
				IsStale:         true,
			}, nil
		}
		burnChain := &fakeChainLifecycle{
			reconcileOut: true,
			burnHash:     "0xfreshburn",
			burnNonce:    8,
			burnRawTx:    []byte{0x02, 0xf9},
			burnSent:     true,
			burnFound:    true,
			burnOK:       true,
		}
		if _, err := NewService().WithChainLifecycle(burnChain).RefundIssuanceOrder(context.Background(), "ISS-STALE-BURN", "PLATFORM", 1); err != nil || !clearedBurn || !recordedRawBurn || !completedBurn {
			t.Fatalf("superseded stale burn = (err=%v, cleared=%v, raw=%v, completed=%v)", err, clearedBurn, recordedRawBurn, completedBurn)
		}

		// PrepareRetryDelivery on stale MANUAL order reconciles via ReconcileNonIdempotentTx and MintTokenReceipt.
		committedManualRetry := false
		dbCommitRetryDelivery = func(_ context.Context, _ string, _ int, _ sql.NullString, _ string, alreadyConfirmed bool) (bool, error) {
			committedManualRetry = !alreadyConfirmed
			return !alreadyConfirmed, nil
		}
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				OrderID:         205,
				AssetID:         4,
				Quantity:        3,
				StatusID:        database.OrderStatusDeliveryInProgress,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				DeliveryTxHash:  sql.NullString{String: "0xstalemint", Valid: true},
				DeliveryTxNonce: sql.NullInt64{Int64: 5, Valid: true},
				IsStale:         true,
			}, nil
		}
		prepManual, err := NewService().WithChainLifecycle(&fakeChainLifecycle{reconcileOut: true}).PrepareRetryDelivery(context.Background(), "ISS-STALE-MINT", 1)
		if err != nil || !committedManualRetry || !prepManual.NeedsDeliver {
			t.Fatalf("stale manual mint superseded = (%+v, %v), committed=%v", prepManual, err, committedManualRetry)
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{reconcileOut: false, mintFound: false}).PrepareRetryDelivery(context.Background(), "ISS-STALE-MINT", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("stale manual mint still pending = %v, want ErrOrderCannotRetryDelivery", err)
		}

		// Tip-mined ONCHAIN settlement (latest=2, confirmed=1) refuses retry while awaiting confirmation depth.
		dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
			return database.RetryInspectionDTO{
				OrderID:         206,
				AssetID:         4,
				Quantity:        3,
				StatusID:        database.OrderStatusDeliveryInProgress,
				PaymentProvider: "ONCHAIN",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				DeliveryTxHash:  sql.NullString{String: "0xstalesettle", Valid: true},
				IsStale:         true,
			}, nil
		}
		if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{
			depositExists:       true,
			depositStatus:       1,
			latestDepositStatus: 2,
		}).PrepareRetryDelivery(context.Background(), "ISS-TIP-SETTLE", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("tip-settled ONCHAIN retry = %v, want ErrOrderCannotRetryDelivery", err)
		}

		// RecoverStaleLifecycleOperations reconciles mined refunds and reversals at startup.
		var recoveredRef, failedRev int
		dbListStalePendingRefundRefs = func(_ context.Context, _ int) ([]string, error) {
			return []string{"ISS-REC-REF"}, nil
		}
		dbListStaleShareReversalRefs = func(_ context.Context, _ int) ([]string, error) {
			return []string{"ISS-REC-REV"}, nil
		}
		dbInspectRefundOrder = func(_ context.Context, ref string) (database.RefundInspectionDTO, error) {
			if ref == "ISS-REC-REF" {
				return database.RefundInspectionDTO{
					OrderID:         301,
					StatusID:        database.OrderStatusRefundPending,
					PaymentProvider: "ONCHAIN",
					RefundTxHash:    sql.NullString{String: "0xrecref", Valid: true},
					InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
					IsStale:         true,
				}, nil
			}
			return database.RefundInspectionDTO{
				OrderID:         302,
				AssetID:         4,
				Quantity:        2,
				StatusID:        database.OrderStatusReversalInProgress,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				ReversalTxHash:  sql.NullString{String: "0xrecrev", Valid: true},
				IsStale:         true,
			}, nil
		}
		dbCompleteEscrowRefund = func(_ context.Context, _, _, _ string, _ int) error {
			recoveredRef++
			return nil
		}
		dbFailShareReversal = func(_ context.Context, _ string, _ sql.NullString, _ bool, _ string, _ int) error {
			failedRev++
			return nil
		}
		NewService().WithChainLifecycle(&fakeChainLifecycle{
			refundFound: true,
			refundOK:    true,
			burnFound:   true,
			burnOK:      false,
		}).RecoverStaleLifecycleOperations(context.Background(), 10)
		if recoveredRef != 1 || failedRev != 1 {
			t.Fatalf("RecoverStaleLifecycleOperations = (ref=%d, rev=%d), want (1, 1)", recoveredRef, failedRev)
		}

		// Additional stale share reversal and refund branches: nil chain, confirmed burn completion,
		// nonce-excluded unmined burn marked REVERSAL_FAILED, and re-checked post-reconcile burn completion.
		NewService().RecoverStaleLifecycleOperations(context.Background(), 10)

		var completedRev int
		dbCompleteShareReversal = func(_ context.Context, _, _, _ string, _ int) error {
			completedRev++
			return nil
		}
		dbListStalePendingRefundRefs = func(_ context.Context, _ int) ([]string, error) {
			return nil, errors.New("transient db error")
		}
		dbListStaleShareReversalRefs = func(_ context.Context, _ int) ([]string, error) {
			return []string{"ISS-REV-OK", "ISS-REV-SKIP"}, nil
		}
		dbInspectRefundOrder = func(_ context.Context, ref string) (database.RefundInspectionDTO, error) {
			if ref == "ISS-REV-SKIP" {
				return database.RefundInspectionDTO{StatusID: database.OrderStatusDelivered}, nil
			}
			return database.RefundInspectionDTO{
				OrderID:        303,
				Quantity:       2,
				StatusID:       database.OrderStatusReversalInProgress,
				RefundReason:   sql.NullString{String: "INVESTOR_REQUEST", Valid: true},
				TokenAddress:   sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet: sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				ReversalTxHash: sql.NullString{String: "0xburnok", Valid: true},
			}, nil
		}
		NewService().WithChainLifecycle(&fakeChainLifecycle{
			burnFound: true,
			burnOK:    true,
		}).RecoverStaleLifecycleOperations(context.Background(), 10)
		if completedRev != 1 {
			t.Fatalf("completedRev = %d, want 1", completedRev)
		}

		// Nonce-excluded unmined burn marks reversal failed without keeping the superseded hash.
		var keptHashOnFail bool
		dbFailShareReversal = func(_ context.Context, _ string, _ sql.NullString, keep bool, _ string, _ int) error {
			keptHashOnFail = keep
			failedRev++
			return nil
		}
		dbListStaleShareReversalRefs = func(_ context.Context, _ int) ([]string, error) {
			return []string{"ISS-REV-EXCL"}, nil
		}
		dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
			return database.RefundInspectionDTO{
				OrderID:         304,
				Quantity:        2,
				StatusID:        database.OrderStatusReversalInProgress,
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				ReversalTxHash:  sql.NullString{String: "0xburnexcl", Valid: true},
				ReversalTxNonce: sql.NullInt64{Int64: 9, Valid: true},
				ReversalRawTx:   []byte{0x02, 0x01},
			}, nil
		}
		NewService().WithChainLifecycle(&fakeChainLifecycle{
			burnFound:    false,
			reconcileOut: true,
		}).RecoverStaleLifecycleOperations(context.Background(), 10)
		if keptHashOnFail {
			t.Fatal("expected superseded burn hash not to be kept on REVERSAL_FAILED")
		}

		// Tip-mined escrow refund (latest=3, confirmed=1) returns ErrOrderCannotRefund,
		// and unsent SendRefundOrder failure clears the unsent escrow refund hash.
		var clearedUnsent int
		dbClearUnsentEscrowRefundHash = func(_ context.Context, _ int64, _ string) error {
			clearedUnsent++
			return nil
		}
		dbPrepareEscrowRefund = func(_ context.Context, _, _ string, _ int, _ sql.NullString, _ bool) (int64, string, error) {
			return 305, "", nil
		}
		dbRecordEscrowRefundHash = func(_ context.Context, _ int64, _ string) error { return nil }
		dbInspectRefundOrder = func(_ context.Context, ref string) (database.RefundInspectionDTO, error) {
			if ref == "ISS-TIP-REFUND" {
				return database.RefundInspectionDTO{
					OrderID:         305,
					StatusID:        database.OrderStatusRefundPending,
					PaymentProvider: "ONCHAIN",
					RefundTxHash:    sql.NullString{String: "0xoldstale", Valid: true},
					InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
					IsStale:         true,
				}, nil
			}
			return database.RefundInspectionDTO{
				OrderID:         305,
				StatusID:        database.OrderStatusDeliveryFailed,
				PaymentProvider: "ONCHAIN",
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			}, nil
		}
		_, err = NewService().WithChainLifecycle(&fakeChainLifecycle{
			depositExists:       true,
			depositStatus:       1,
			latestDepositStatus: 3,
		}).RefundIssuanceOrder(context.Background(), "ISS-TIP-REFUND", "PLATFORM", 1)
		if !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("tip-mined refund = %v, want ErrOrderCannotRefund", err)
		}

		_, err = NewService().WithChainLifecycle(&fakeChainLifecycle{
			depositExists:       true,
			depositStatus:       1,
			latestDepositStatus: 1,
			refundHash:          "0xunsentref",
			refundSent:          false,
			refundSendErr:       errors.New("rpc unavailable"),
		}).RefundIssuanceOrder(context.Background(), "ISS-UNSENT-REFUND", "PLATFORM", 1)
		if err == nil || clearedUnsent != 1 {
			t.Fatalf("unsent escrow refund = %v, clearedUnsent=%d, want error and 1", err, clearedUnsent)
		}
	})
}

func TestIssuanceOrdersUnit(t *testing.T) {
	origPlace := dbPlaceIssuanceOrder
	origGet := dbGetIssuanceOrderByRef
	origList := dbListIssuanceOrders
	t.Cleanup(func() {
		dbPlaceIssuanceOrder = origPlace
		dbGetIssuanceOrderByRef = origGet
		dbListIssuanceOrders = origList
	})

	svc := NewService()
	idemKey := uuid.New()

	if _, _, err := svc.CreateIssuanceOrder(context.Background(), server.CreateIssuanceOrderRequest{RealEstateId: 1, Quantity: 0}, 7, idemKey); !errors.Is(err, ErrQuantityInvalid) {
		t.Fatalf("expected ErrQuantityInvalid, got %v", err)
	}

	attempts := 0
	dbPlaceIssuanceOrder = func(_ context.Context, p database.PlaceOrderDTO) (database.PlacedOrderDTO, error) {
		attempts++
		if attempts == 1 {
			return database.PlacedOrderDTO{}, database.ErrDuplicateOrderReference
		}
		return database.PlacedOrderDTO{OrderReference: p.OrderReference, Replayed: false}, nil
	}
	dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{OrderRef: ref, StatusCode: "AWAITING_PAYMENT"}, nil
	}
	ord, created, err := svc.CreateIssuanceOrder(context.Background(), server.CreateIssuanceOrderRequest{RealEstateId: 1, Quantity: 5}, 7, idemKey)
	if err != nil || !created || attempts != 2 || ord.StatusCode != "AWAITING_PAYMENT" {
		t.Fatalf("expected retry + created order, got attempts=%d created=%t ord=%+v err=%v", attempts, created, ord, err)
	}

	dbListIssuanceOrders = func(_ context.Context, _ bool, _ int) ([]server.IssuanceOrder, error) {
		return []server.IssuanceOrder{{OrderRef: "ISS-1"}}, nil
	}
	list, err := svc.ListIssuanceOrders(context.Background(), false, 7)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 listed order, got %+v err=%v", list, err)
	}

	dbGetIssuanceOrderByRef = func(_ context.Context, _ string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{}, sql.ErrNoRows
	}
	if _, err := svc.FetchIssuanceOrder(context.Background(), "ISS-NONE", false, 7); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound, got %v", err)
	}

	dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{OrderRef: ref, StatusCode: "CLOSED"}, nil
	}
	fetched, err := svc.FetchIssuanceOrder(context.Background(), "ISS-OK", true, 7)
	if err != nil || fetched.StatusCode != "CLOSED" {
		t.Fatalf("expected CLOSED order, got %+v err=%v", fetched, err)
	}

	dbPlaceIssuanceOrder = func(_ context.Context, _ database.PlaceOrderDTO) (database.PlacedOrderDTO, error) {
		return database.PlacedOrderDTO{}, ErrNotEnoughShares
	}
	if _, _, err := svc.CreateIssuanceOrder(context.Background(), server.CreateIssuanceOrderRequest{RealEstateId: 1, Quantity: 5}, 7, idemKey); !errors.Is(err, ErrNotEnoughShares) {
		t.Fatalf("expected ErrNotEnoughShares, got %v", err)
	}
}

func TestOrderLifecycleAdditionalBranches(t *testing.T) {
	origInspectRetry := dbInspectRetryDelivery
	origCommitRetry := dbCommitRetryDelivery
	origInspectRefund := dbInspectRefundOrder
	origPrepareEscrow := dbPrepareEscrowRefund
	origPrepareRev := dbPrepareShareReversal
	origGet := dbGetIssuanceOrderByRef
	t.Cleanup(func() {
		dbInspectRetryDelivery = origInspectRetry
		dbCommitRetryDelivery = origCommitRetry
		dbInspectRefundOrder = origInspectRefund
		dbPrepareEscrowRefund = origPrepareEscrow
		dbPrepareShareReversal = origPrepareRev
		dbGetIssuanceOrderByRef = origGet
	})

	dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{OrderRef: ref, StatusCode: "CLOSED"}, nil
	}

	// PrepareRetryDelivery: nil chain when previous tx hash exists, missing token guard, and MANUAL MintTokenReceipt path.
	dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
		return database.RetryInspectionDTO{
			StatusID:        database.OrderStatusDeliveryInProgress,
			PaymentProvider: "MANUAL",
			Quantity:        3,
			DeliveryTxHash:  sql.NullString{String: "0xmint1", Valid: true},
			InvestorWallet:  sql.NullString{String: "0xwallet", Valid: true},
		}, nil
	}
	if _, err := NewService().PrepareRetryDelivery(context.Background(), "ISS-M1", 1); !errors.Is(err, ErrChainUnavailable) {
		t.Fatalf("expected ErrChainUnavailable, got %v", err)
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{mintFound: true, mintOK: true}).PrepareRetryDelivery(context.Background(), "ISS-M1", 1); !errors.Is(err, ErrOrderCannotRetryDelivery) {
		t.Fatalf("expected ErrOrderCannotRetryDelivery when TokenAddress missing, got %v", err)
	}
	dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
		return database.RetryInspectionDTO{
			StatusID:        database.OrderStatusDeliveryInProgress,
			PaymentProvider: "MANUAL",
			Quantity:        3,
			DeliveryTxHash:  sql.NullString{String: "0xmint1", Valid: true},
			TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
			InvestorWallet:  sql.NullString{String: "0xwallet", Valid: true},
		}, nil
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{mintErr: errors.New("rpc down")}).PrepareRetryDelivery(context.Background(), "ISS-M1", 1); !errors.Is(err, ErrChainUnavailable) {
		t.Fatalf("expected ErrChainUnavailable on MintTokenReceipt error, got %v", err)
	}
	dbCommitRetryDelivery = func(_ context.Context, _ string, _ int, _ sql.NullString, _ string, confirmed bool) (bool, error) {
		return !confirmed, nil
	}
	res, err := NewService().WithChainLifecycle(&fakeChainLifecycle{mintFound: true, mintOK: true}).PrepareRetryDelivery(context.Background(), "ISS-M1", 1)
	if err != nil || res.NeedsDeliver {
		t.Fatalf("expected MintTokenReceipt reconciliation, got %+v err=%v", res, err)
	}

	// refundOnChainDeposit: proceeds even without active wallet row, and refuses settled ONCHAIN orders.
	dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
		return database.RefundInspectionDTO{
			StatusID:        database.OrderStatusClosed,
			PaymentProvider: "ONCHAIN",
		}, nil
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{}).RefundIssuanceOrder(context.Background(), "ISS-SETTLED", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
		t.Fatalf("expected ErrOrderCannotRefund on settled ONCHAIN order, got %v", err)
	}

	dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
		return database.RefundInspectionDTO{
			StatusID:        database.OrderStatusRefundPending,
			PaymentProvider: "ONCHAIN",
			InvestorWallet:  sql.NullString{String: "0xwallet", Valid: true},
			RefundTxHash:    sql.NullString{String: "0xold", Valid: true},
		}, nil
	}
	dbPrepareEscrowRefund = func(_ context.Context, _, _ string, _ int, _ sql.NullString, clearReverted bool) (int64, string, error) {
		if !clearReverted {
			t.Fatalf("expected clearReverted=true")
		}
		return 10, "", nil
	}
	origClearEscrow := dbClearUnsentEscrowRefundHash
	dbClearUnsentEscrowRefundHash = func(context.Context, int64, string) error { return nil }
	defer func() { dbClearUnsentEscrowRefundHash = origClearEscrow }()
	chainFailRefund := &fakeChainLifecycle{
		refundFound:   true,
		refundOK:      false,
		refundSendErr: errors.New("revert"),
	}
	if _, err := NewService().WithChainLifecycle(chainFailRefund).RefundIssuanceOrder(context.Background(), "ISS-E2", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
		t.Fatalf("expected ErrOrderCannotRefund on send error, got %v", err)
	}

	// reverseDeliveredSharesAndRefund: missing token/wallet & pending previous burn.
	dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
		return database.RefundInspectionDTO{
			StatusID:        database.OrderStatusClosed,
			PaymentProvider: "MANUAL",
		}, nil
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{}).RefundIssuanceOrder(context.Background(), "ISS-B1", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
		t.Fatalf("expected ErrOrderCannotRefund on missing token/wallet, got %v", err)
	}

	dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
		return database.RefundInspectionDTO{
			StatusID:        database.OrderStatusReversalInProgress,
			PaymentProvider: "MANUAL",
			TokenAddress:    sql.NullString{String: "0xtok", Valid: true},
			InvestorWallet:  sql.NullString{String: "0xwal", Valid: true},
			ReversalTxHash:  sql.NullString{String: "0xpendingburn", Valid: true},
		}, nil
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{burnFound: false}).RefundIssuanceOrder(context.Background(), "ISS-B2", "PLATFORM", 1); !errors.Is(err, ErrOrderCannotRefund) {
		t.Fatalf("expected ErrOrderCannotRefund on pending burn, got %v", err)
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{burnRcErr: errors.New("rpc down")}).RefundIssuanceOrder(context.Background(), "ISS-B2", "PLATFORM", 1); !errors.Is(err, ErrChainUnavailable) {
		t.Fatalf("expected ErrChainUnavailable on burn receipt error, got %v", err)
	}

	dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
		return database.RefundInspectionDTO{
			StatusID:        database.OrderStatusRefundPending,
			PaymentProvider: "ONCHAIN",
			InvestorWallet:  sql.NullString{String: "0xwal", Valid: true},
			RefundTxHash:    sql.NullString{String: "0xref", Valid: true},
		}, nil
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{refundRcErr: errors.New("rpc down")}).RefundIssuanceOrder(context.Background(), "ISS-E3", "PLATFORM", 1); !errors.Is(err, ErrChainUnavailable) {
		t.Fatalf("expected ErrChainUnavailable on refund receipt error, got %v", err)
	}

	dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
		return database.RefundInspectionDTO{}, ErrOrderNotFound
	}
	if _, err := NewService().RefundIssuanceOrder(context.Background(), "ISS-404", "PLATFORM", 1); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound, got %v", err)
	}

	dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
		return database.RetryInspectionDTO{}, ErrOrderNotFound
	}
	if _, err := NewService().PrepareRetryDelivery(context.Background(), "ISS-404", 1); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound, got %v", err)
	}

	origInspectCancel := dbInspectCancelOrder
	t.Cleanup(func() { dbInspectCancelOrder = origInspectCancel })
	dbInspectCancelOrder = func(_ context.Context, _ string, _ int, _ bool) (bool, int, error) {
		return false, 0, ErrOrderNotFound
	}
	if _, err := NewService().CancelIssuanceOrder(context.Background(), "ISS-404", 1, false); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("expected ErrOrderNotFound, got %v", err)
	}

	origListLapsed := dbListLapsedAwaitingOrders
	t.Cleanup(func() { dbListLapsedAwaitingOrders = origListLapsed })
	dbListLapsedAwaitingOrders = func(_ context.Context, _ int) ([]string, error) { return nil, nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	NewService().RunExpirationSweeper(ctx, 0)
}

func TestOrderLifecycleReconcileAfterRebroadcastAndStartupRecoveryBranches(t *testing.T) {
	stubOrderLifecycleDB(t)
	ctx := context.Background()

	dbGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
		return server.IssuanceOrder{OrderRef: ref, StatusCode: "CLOSED"}, nil
	}

	// PrepareRetryDelivery on stale MANUAL order: re-broadcast mines immediately (foundAfter=true, okAfter=true) or errors (afterErr!=nil).
	var gotAlreadyConfirmed bool
	dbCommitRetryDelivery = func(_ context.Context, _ string, _ int, _ sql.NullString, _ string, alreadyConfirmed bool) (bool, error) {
		gotAlreadyConfirmed = alreadyConfirmed
		return !alreadyConfirmed, nil
	}
	dbInspectRetryDelivery = func(_ context.Context, _ string) (database.RetryInspectionDTO, error) {
		return database.RetryInspectionDTO{
			OrderID:         401,
			AssetID:         7,
			Quantity:        3,
			StatusID:        database.OrderStatusDeliveryInProgress,
			PaymentProvider: "MANUAL",
			TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
			InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			DeliveryTxHash:  sql.NullString{String: "0xrebroadcastmint", Valid: true},
			DeliveryTxNonce: sql.NullInt64{Int64: 4, Valid: true},
			IsStale:         true,
		}, nil
	}
	resAfter, err := NewService().WithChainLifecycle(&fakeChainLifecycle{
		useAfterReconcile:       true,
		mintFoundAfterReconcile: true,
		mintOKAfterReconcile:    true,
	}).PrepareRetryDelivery(ctx, "ISS-REBROAD-MINT", 1)
	if err != nil || !gotAlreadyConfirmed || resAfter.NeedsDeliver {
		t.Fatalf("PrepareRetryDelivery after rebroadcast = (%+v, %v), confirmed=%v", resAfter, err, gotAlreadyConfirmed)
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{
		useAfterReconcile:     true,
		mintErrAfterReconcile: errors.New("rpc timeout"),
	}).PrepareRetryDelivery(ctx, "ISS-REBROAD-MINT", 1); !errors.Is(err, ErrChainUnavailable) {
		t.Fatalf("PrepareRetryDelivery afterErr = %v, want ErrChainUnavailable", err)
	}

	// RefundIssuanceOrder on stale MANUAL reversal: re-broadcast mines immediately (okAfter=true) or errors (afterErr!=nil).
	completedRev := 0
	dbCompleteShareReversal = func(_ context.Context, _, _, _ string, _ int) error {
		completedRev++
		return nil
	}
	dbInspectRefundOrder = func(_ context.Context, _ string) (database.RefundInspectionDTO, error) {
		return database.RefundInspectionDTO{
			OrderID:         402,
			AssetID:         7,
			Quantity:        3,
			StatusID:        database.OrderStatusReversalInProgress,
			PaymentProvider: "MANUAL",
			TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
			InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
			ReversalTxHash:  sql.NullString{String: "0xrebroadcastburn", Valid: true},
			ReversalTxNonce: sql.NullInt64{Int64: 6, Valid: true},
			RefundReason:    sql.NullString{String: "INVESTOR_REQUEST", Valid: true},
			IsStale:         true,
		}, nil
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{
		useAfterReconcile:       true,
		burnFoundAfterReconcile: true,
		burnOKAfterReconcile:    true,
	}).RefundIssuanceOrder(ctx, "ISS-REBROAD-BURN", "INVESTOR_REQUEST", 1); err != nil || completedRev != 1 {
		t.Fatalf("RefundIssuanceOrder after rebroadcast = (err=%v, completed=%d)", err, completedRev)
	}
	if _, err := NewService().WithChainLifecycle(&fakeChainLifecycle{
		useAfterReconcile:     true,
		burnErrAfterReconcile: errors.New("rpc timeout"),
	}).RefundIssuanceOrder(ctx, "ISS-REBROAD-BURN", "INVESTOR_REQUEST", 1); !errors.Is(err, ErrChainUnavailable) {
		t.Fatalf("RefundIssuanceOrder afterErr = %v, want ErrChainUnavailable", err)
	}

	// RecoverStaleLifecycleOperations covers nil chain, list errors, inspect errors, missing addresses, excluded nonce, and post-rebroadcast receipts.
	NewService().RecoverStaleLifecycleOperations(ctx, 0)

	dbListStalePendingRefundRefs = func(_ context.Context, _ int) ([]string, error) {
		return nil, errors.New("list refund err")
	}
	dbListStaleShareReversalRefs = func(_ context.Context, _ int) ([]string, error) {
		return nil, errors.New("list reversal err")
	}
	NewService().WithChainLifecycle(&fakeChainLifecycle{}).RecoverStaleLifecycleOperations(ctx, 5)

	dbListStalePendingRefundRefs = func(_ context.Context, _ int) ([]string, error) {
		return []string{"ISS-ERR-INSP", "ISS-NOT-PENDING"}, nil
	}
	dbListStaleShareReversalRefs = func(_ context.Context, _ int) ([]string, error) {
		return []string{"ISS-ERR-INSP", "ISS-NO-TOKEN", "ISS-EXCL", "ISS-REBROAD-OK", "ISS-REBROAD-FAIL"}, nil
	}
	var gotReasons []string
	var failCount int
	dbCompleteShareReversal = func(_ context.Context, _, reason, _ string, _ int) error {
		gotReasons = append(gotReasons, reason)
		return nil
	}
	dbFailShareReversal = func(_ context.Context, _ string, _ sql.NullString, _ bool, _ string, _ int) error {
		failCount++
		return nil
	}
	dbInspectRefundOrder = func(_ context.Context, ref string) (database.RefundInspectionDTO, error) {
		switch ref {
		case "ISS-ERR-INSP":
			return database.RefundInspectionDTO{}, errors.New("inspect err")
		case "ISS-NOT-PENDING":
			return database.RefundInspectionDTO{StatusID: database.OrderStatusClosed}, nil
		case "ISS-NO-TOKEN":
			return database.RefundInspectionDTO{
				StatusID:       database.OrderStatusReversalInProgress,
				ReversalTxHash: sql.NullString{String: "0x1", Valid: true},
			}, nil
		default:
			return database.RefundInspectionDTO{
				OrderID:         500,
				AssetID:         7,
				Quantity:        2,
				StatusID:        database.OrderStatusReversalInProgress,
				PaymentProvider: "MANUAL",
				TokenAddress:    sql.NullString{String: "0x1111111111111111111111111111111111111111", Valid: true},
				InvestorWallet:  sql.NullString{String: "0x2222222222222222222222222222222222222222", Valid: true},
				ReversalTxHash:  sql.NullString{String: "0x2", Valid: true},
				ReversalTxNonce: sql.NullInt64{Int64: 9, Valid: true},
				RefundReason:    sql.NullString{String: "INVESTOR_REQUEST", Valid: true},
			}, nil
		}
	}

	// Excluded by nonce -> marks REVERSAL_FAILED.
	sExcl := NewService().WithChainLifecycle(&fakeChainLifecycle{reconcileOut: true})
	sExcl.recoverSingleStaleShareReversal(ctx, "ISS-EXCL")
	// Post-rebroadcast mined ok -> completes with INVESTOR_REQUEST reason.
	sRebOK := NewService().WithChainLifecycle(&fakeChainLifecycle{useAfterReconcile: true, burnFoundAfterReconcile: true, burnOKAfterReconcile: true})
	sRebOK.recoverSingleStaleShareReversal(ctx, "ISS-REBROAD-OK")
	// Post-rebroadcast mined reverted -> marks REVERSAL_FAILED.
	sRebFail := NewService().WithChainLifecycle(&fakeChainLifecycle{useAfterReconcile: true, burnFoundAfterReconcile: true, burnOKAfterReconcile: false})
	sRebFail.recoverSingleStaleShareReversal(ctx, "ISS-REBROAD-FAIL")
	// Receipt & reconcile RPC errors return cleanly.
	NewService().WithChainLifecycle(&fakeChainLifecycle{burnRcErr: errors.New("rcpt err")}).recoverSingleStaleShareReversal(ctx, "ISS-REBROAD-OK")
	NewService().WithChainLifecycle(&fakeChainLifecycle{reconcileErr: errors.New("rec err")}).recoverSingleStaleShareReversal(ctx, "ISS-REBROAD-OK")
	// Inspect & non-active branches via RecoverStaleLifecycleOperations.
	dbListStaleShareReversalRefs = func(_ context.Context, _ int) ([]string, error) {
		return []string{"ISS-ERR-INSP", "ISS-NO-TOKEN"}, nil
	}
	NewService().WithChainLifecycle(&fakeChainLifecycle{}).RecoverStaleLifecycleOperations(ctx, 5)

	if failCount != 2 || len(gotReasons) != 1 || gotReasons[0] != "INVESTOR_REQUEST" {
		t.Fatalf("startup reversal recovery: failCount=%d gotReasons=%v, want (2, [INVESTOR_REQUEST])", failCount, gotReasons)
	}
}
