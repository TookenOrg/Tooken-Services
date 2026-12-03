package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	orderDB "github.com/TookenOrg/tooken-services/internal/orders/database"
	"github.com/TookenOrg/tooken-services/internal/payments/database"
)

func TestConfirmationServiceUnit(t *testing.T) {
	origGet := payGetIssuanceOrderByRef
	origManual := payConfirmManualPayment
	origOnChain := payConfirmOnChainPaymentWithLog
	origRefund := payRecordOnChainRefundWithLog
	origSettled := payReconcileSettled
	origFind := payFindOrderByPredicate
	origStalled := payListStalledOnChain
	t.Cleanup(func() {
		payGetIssuanceOrderByRef = origGet
		payConfirmManualPayment = origManual
		payConfirmOnChainPaymentWithLog = origOnChain
		payRecordOnChainRefundWithLog = origRefund
		payReconcileSettled = origSettled
		payFindOrderByPredicate = origFind
		payListStalledOnChain = origStalled
	})

	svc := NewService()

	t.Run("ConfirmIssuanceOrderPayment maps sql.ErrNoRows to ErrOrderNotFound", func(t *testing.T) {
		payGetIssuanceOrderByRef = func(_ context.Context, _ string, _ bool, _ int) (server.IssuanceOrder, error) {
			return server.IssuanceOrder{}, sql.ErrNoRows
		}
		if _, err := svc.ConfirmIssuanceOrderPayment(context.Background(), "ISS-NONE", 1); !errors.Is(err, orderDB.ErrOrderNotFound) {
			t.Fatalf("expected ErrOrderNotFound, got %v", err)
		}
	})

	t.Run("ConfirmIssuanceOrderPayment propagates confirm error and post-read error", func(t *testing.T) {
		payGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
			return server.IssuanceOrder{OrderRef: ref, RealEstateId: 3}, nil
		}
		payConfirmManualPayment = func(_ context.Context, _ int, _ string, _ int) error {
			return ErrOrderNotAwaitingPayment
		}
		if _, err := svc.ConfirmIssuanceOrderPayment(context.Background(), "ISS-1", 1); !errors.Is(err, ErrOrderNotAwaitingPayment) {
			t.Fatalf("expected ErrOrderNotAwaitingPayment, got %v", err)
		}

		calls := 0
		payGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
			calls++
			if calls == 2 {
				return server.IssuanceOrder{}, sql.ErrNoRows
			}
			return server.IssuanceOrder{OrderRef: ref, RealEstateId: 3}, nil
		}
		payConfirmManualPayment = func(_ context.Context, _ int, _ string, _ int) error { return nil }
		if _, err := svc.ConfirmIssuanceOrderPayment(context.Background(), "ISS-1", 1); !errors.Is(err, orderDB.ErrOrderNotFound) {
			t.Fatalf("expected ErrOrderNotFound on second read, got %v", err)
		}

		payGetIssuanceOrderByRef = func(_ context.Context, ref string, _ bool, _ int) (server.IssuanceOrder, error) {
			return server.IssuanceOrder{OrderRef: ref, RealEstateId: 3, StatusCode: "PAYMENT_CONFIRMED"}, nil
		}
		ord, err := svc.ConfirmIssuanceOrderPayment(context.Background(), "ISS-1", 1)
		if err != nil || ord.StatusCode != "PAYMENT_CONFIRMED" {
			t.Fatalf("expected PAYMENT_CONFIRMED order, got %+v err=%v", ord, err)
		}
	})

	t.Run("On-chain confirmation, refund, settlement reconciliation, and lookup delegate cleanly", func(t *testing.T) {
		payConfirmOnChainPaymentWithLog = func(_ context.Context, _ int, _, _ string, _ *int) (database.OnChainPaymentOutcome, error) {
			return database.OnChainPaymentConfirmed, nil
		}
		outcome, err := svc.ConfirmOnChainPayment(context.Background(), 3, "ISS-OC", "0x1")
		if err != nil || outcome != database.OnChainPaymentConfirmed {
			t.Fatalf("expected OnChainPaymentConfirmed, got %v err=%v", outcome, err)
		}
		idx := 4
		outcomeLog, err := svc.ConfirmOnChainPaymentWithLog(context.Background(), 3, "ISS-OC", "0x1", &idx)
		if err != nil || outcomeLog != database.OnChainPaymentConfirmed {
			t.Fatalf("expected OnChainPaymentConfirmed with log, got %v err=%v", outcomeLog, err)
		}

		payRecordOnChainRefundWithLog = func(_ context.Context, _, _ string, _ *int, _, _ string) error { return nil }
		if err := svc.RecordOnChainRefund(context.Background(), "ISS-OC", "0x2", "PLATFORM", "refunded"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := svc.RecordOnChainRefundWithLog(context.Background(), "ISS-OC", "0x2", &idx, "PLATFORM", "refunded"); err != nil {
			t.Fatalf("unexpected error with log: %v", err)
		}

		payReconcileSettled = func(_ context.Context, _ int, _, _ string) (bool, string, int64, error) {
			return true, "0xtoken", 100, nil
		}
		closed, tok, shares, err := svc.ReconcileOnChainSettled(context.Background(), 3, "ISS-OC", "0x3")
		if err != nil || !closed || tok != "0xtoken" || shares != 100 {
			t.Fatalf("unexpected reconcile result: %v %s %d %v", closed, tok, shares, err)
		}

		payFindOrderByPredicate = func(_ context.Context, _ string, match func(string) bool) (string, int, bool, error) {
			if match("ISS-OC") {
				return "ISS-OC", 3, true, nil
			}
			return "", 0, false, nil
		}
		ref, assetID, found, err := svc.FindOrderByPredicate(context.Background(), "0xpayer", func(r string) bool { return r == "ISS-OC" })
		if err != nil || !found || ref != "ISS-OC" || assetID != 3 {
			t.Fatalf("unexpected find result: %s %d %v %v", ref, assetID, found, err)
		}

		payListStalledOnChain = func(_ context.Context, _ time.Duration) ([]database.StalledOnChainOrderDTO, error) {
			return []database.StalledOnChainOrderDTO{{OrderReference: "ISS-STALLED", NeedsRefund: true}}, nil
		}
		stalled, err := svc.ListStalledOnChainOrders(context.Background(), time.Second)
		if err != nil || len(stalled) != 1 || stalled[0].OrderReference != "ISS-STALLED" || !stalled[0].NeedsRefund {
			t.Fatalf("unexpected stalled result: %+v %v", stalled, err)
		}
	})
}
