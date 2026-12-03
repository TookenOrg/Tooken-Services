package services

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/delivery/database"
)

type fakeEscrowSettler struct {
	settleCalls        int
	settleReceiptCalls int
	diagnoseCalls      int
	refundCalls        int
	refundReceiptCalls int

	settleHash     string
	settleSent     bool
	settleDefRev   bool
	settleErr      error
	settleFound    bool
	settleOK       bool
	settleRcErr    error
	diagnoseDefRev bool
	diagnoseReason string

	refundHash  string
	refundSent  bool
	refundErr   error
	refundFound bool
	refundOK    bool
	refundRcErr error
}

func (f *fakeEscrowSettler) SendSettleOrder(_ context.Context, _ string, record func(txHash string) error) (string, bool, bool, error) {
	f.settleCalls++
	if record != nil && f.settleHash != "" {
		if err := record(f.settleHash); err != nil {
			return f.settleHash, false, false, err
		}
	}
	return f.settleHash, f.settleSent, f.settleDefRev, f.settleErr
}

func (f *fakeEscrowSettler) SettleReceipt(_ context.Context, _, _, _, _ string, _ int) (bool, bool, error) {
	f.settleReceiptCalls++
	return f.settleFound, f.settleOK, f.settleRcErr
}

func (f *fakeEscrowSettler) DiagnoseFailedSettle(_ context.Context, _ string) (bool, string) {
	f.diagnoseCalls++
	return f.diagnoseDefRev, f.diagnoseReason
}

func (f *fakeEscrowSettler) SendRefundOrder(_ context.Context, _ string, record func(txHash string) error) (string, bool, error) {
	f.refundCalls++
	if record != nil && f.refundHash != "" {
		if err := record(f.refundHash); err != nil {
			return f.refundHash, false, err
		}
	}
	return f.refundHash, f.refundSent, f.refundErr
}

func (f *fakeEscrowSettler) RefundReceipt(_ context.Context, _, _, _ string) (bool, bool, error) {
	f.refundReceiptCalls++
	return f.refundFound, f.refundOK, f.refundRcErr
}

type dvpProbe struct {
	deliveryProbe

	startRefundOrderID int64
	startRefundErr     error
	startRefundCalls   int

	recordRefundHash string
	recordRefundErr  error

	clearRefundCalls       int
	clearRefundErr         error
	clearFailedRefundCalls int

	completeRefundCalls int
	completeRefundHash  string
	completeRefundErr   error

	surplusRows          []database.SurplusEscrowRefundDTO
	claimSurplusCalls    int
	claimSurplusErr      error
	clearSurplusCalls    int
	completeSurplusCalls int
	completeSurplusHash  string
}

func (p *dvpProbe) buildService(minter TokenMinter, settler EscrowSettler) *Service {
	svc := NewService(minter).WithEscrowSettler(settler)
	svc.startDelivery = p.start
	svc.recordTxHash = p.record
	svc.failDelivery = p.fail
	svc.completeDelivery = p.complete
	svc.markFunded = p.markFunded
	svc.startEscrowRefund = func(_ context.Context, _, _ string) (int64, error) {
		p.startRefundCalls++
		return p.startRefundOrderID, p.startRefundErr
	}
	svc.recordRefundHash = func(_ context.Context, _ int64, hash string) error {
		p.recordRefundHash = hash
		return p.recordRefundErr
	}
	svc.clearRefundHash = func(_ context.Context, _ int64, _ string) error {
		p.clearRefundCalls++
		return p.clearRefundErr
	}
	svc.clearFailedRefundHash = func(_ context.Context, _ int64, _, _ string) error {
		p.clearFailedRefundCalls++
		return nil
	}
	svc.completeRefund = func(_ context.Context, _, hash string) error {
		p.completeRefundCalls++
		p.completeRefundHash = hash
		return p.completeRefundErr
	}
	svc.listAllSurplusRefunds = func(_ context.Context, _ int) ([]database.SurplusEscrowRefundDTO, error) {
		return p.surplusRows, nil
	}
	svc.listOrderSurplusRefunds = func(_ context.Context, _ string) ([]database.SurplusEscrowRefundDTO, error) {
		return p.surplusRows, nil
	}
	svc.claimSurplusRefundHash = func(_ context.Context, _ int64, _ string) error {
		p.claimSurplusCalls++
		return p.claimSurplusErr
	}
	svc.clearSurplusRefundHash = func(_ context.Context, _ int64, _ string) error {
		p.clearSurplusCalls++
		return nil
	}
	svc.completeSurplusRefund = func(_ context.Context, _, hash string) error {
		p.completeSurplusCalls++
		p.completeSurplusHash = hash
		return nil
	}
	return svc
}

func TestDeliverOnChainHappyPathAndMarkFunded(t *testing.T) {
	minter := &fakeMinter{supplyCmp: 0}
	settler := &fakeEscrowSettler{
		settleHash:  "0xsettle1",
		settleSent:  true,
		settleFound: true,
		settleOK:    true,
	}
	probe := &dvpProbe{
		deliveryProbe: deliveryProbe{
			t: t,
			target: database.DeliveryTargetDTO{
				OrderID:         42,
				OrderReference:  "ISS-20260417-ABCDEF",
				PaymentProvider: "ONCHAIN",
				Shares:          10,
				Wallet:          "0x1111111111111111111111111111111111111111",
				TokenAddress:    "0x2222222222222222222222222222222222222222",
				RealEstateID:    7,
				TotalShares:     10,
			},
		},
	}

	svc := probe.buildService(minter, settler)
	svc.Deliver(context.Background(), "ISS-20260417-ABCDEF")

	if minter.sendCalls != 0 {
		t.Fatalf("expected 0 direct mint calls on ONCHAIN order, got %d", minter.sendCalls)
	}
	if settler.settleCalls != 1 || probe.completeCalls != 1 || probe.completeTxHash != "0xsettle1" {
		t.Fatalf("unexpected settle state: settleCalls=%d completeCalls=%d hash=%s", settler.settleCalls, probe.completeCalls, probe.completeTxHash)
	}
	if probe.fundedCalls != 1 || probe.fundedID != 7 {
		t.Fatalf("expected asset 7 to be marked funded, got calls=%d id=%d", probe.fundedCalls, probe.fundedID)
	}
}

func TestDeliverOnChainRefusalTriggersAutomaticEscrowRefund(t *testing.T) {
	minter := &fakeMinter{}
	settler := &fakeEscrowSettler{
		refundHash:  "0xrefund1",
		refundSent:  true,
		refundFound: true,
		refundOK:    true,
	}
	probe := &dvpProbe{
		deliveryProbe: deliveryProbe{
			t: t,
			target: database.DeliveryTargetDTO{
				OrderID:         99,
				OrderReference:  "ISS-20260417-REFUSE",
				PaymentProvider: "ONCHAIN",
			},
			startErr: database.ErrDeliveryRefused,
		},
		startRefundOrderID: 99,
	}

	svc := probe.buildService(minter, settler)
	svc.Deliver(context.Background(), "ISS-20260417-REFUSE")

	if settler.settleCalls != 0 {
		t.Fatalf("expected 0 settle calls after refusal, got %d", settler.settleCalls)
	}
	if settler.refundCalls != 1 || probe.completeRefundCalls != 1 || probe.completeRefundHash != "0xrefund1" {
		t.Fatalf("expected automatic refund to complete, refundCalls=%d complete=%d hash=%s",
			settler.refundCalls, probe.completeRefundCalls, probe.completeRefundHash)
	}
}

func TestDeliverOnChainMinedRevertTriggersAutomaticRefund(t *testing.T) {
	settler := &fakeEscrowSettler{
		settleHash:     "0xsettlefail",
		settleSent:     true,
		settleFound:    true,
		settleOK:       false,
		diagnoseDefRev: true,
		refundHash:     "0xrefund2",
		refundSent:     true,
		refundFound:    true,
		refundOK:       true,
	}
	probe := &dvpProbe{
		deliveryProbe: deliveryProbe{
			t: t,
			target: database.DeliveryTargetDTO{
				OrderID:         55,
				OrderReference:  "ISS-20260417-REVERT",
				PaymentProvider: "ONCHAIN",
				Shares:          5,
			},
		},
		startRefundOrderID: 55,
	}

	svc := probe.buildService(&fakeMinter{}, settler)
	svc.Deliver(context.Background(), "ISS-20260417-REVERT")

	if probe.failCalls != 1 || !probe.failReached {
		t.Fatalf("expected mined revert to mark delivery failed with reachedNetwork=true, got calls=%d reached=%v", probe.failCalls, probe.failReached)
	}
	if settler.refundCalls != 1 || probe.completeRefundCalls != 1 {
		t.Fatalf("expected automatic refund after mined revert, got refundCalls=%d complete=%d", settler.refundCalls, probe.completeRefundCalls)
	}
}

func TestDeliverOnChainEstimateGasRevertVsPause(t *testing.T) {
	t.Run("compliance revert during gas estimation triggers automatic refund", func(t *testing.T) {
		settler := &fakeEscrowSettler{
			settleSent:   false,
			settleDefRev: true,
			settleErr:    errors.New("execution reverted: Identity is not verified."),
			refundHash:   "0xrefund3",
			refundSent:   true,
			refundFound:  true,
			refundOK:     true,
		}
		probe := &dvpProbe{
			deliveryProbe: deliveryProbe{
				t:      t,
				target: database.DeliveryTargetDTO{OrderID: 1, PaymentProvider: "ONCHAIN"},
			},
			startRefundOrderID: 1,
		}
		probe.buildService(&fakeMinter{}, settler).Deliver(context.Background(), "ISS-1")
		if settler.refundCalls != 1 || probe.completeRefundCalls != 1 {
			t.Fatalf("expected compliance revert to trigger refund, got %d / %d", settler.refundCalls, probe.completeRefundCalls)
		}
	})

	t.Run("EnforcedPause keeps deposit intact for later retry", func(t *testing.T) {
		settler := &fakeEscrowSettler{
			settleSent: false,
			settleErr:  errors.New("execution reverted: EnforcedPause()"),
		}
		probe := &dvpProbe{
			deliveryProbe: deliveryProbe{
				t:      t,
				target: database.DeliveryTargetDTO{OrderID: 2, PaymentProvider: "ONCHAIN"},
			},
			startRefundOrderID: 2,
		}
		probe.buildService(&fakeMinter{}, settler).Deliver(context.Background(), "ISS-2")
		if probe.failCalls != 1 {
			t.Fatalf("expected delivery to be marked failed, got %d", probe.failCalls)
		}
		if settler.refundCalls != 0 {
			t.Fatalf("expected no refund on EnforcedPause so admin can unpause and retry, got %d", settler.refundCalls)
		}
	})

	t.Run("mined pause revert keeps deposit intact for later retry", func(t *testing.T) {
		settler := &fakeEscrowSettler{
			settleHash:     "0xsettlepause",
			settleSent:     true,
			settleFound:    true,
			settleOK:       false,
			diagnoseDefRev: false,
		}
		probe := &dvpProbe{
			deliveryProbe: deliveryProbe{
				t:      t,
				target: database.DeliveryTargetDTO{OrderID: 21, PaymentProvider: "ONCHAIN"},
			},
			startRefundOrderID: 21,
		}
		probe.buildService(&fakeMinter{}, settler).Deliver(context.Background(), "ISS-21")
		if probe.failCalls != 1 || settler.diagnoseCalls != 1 || settler.refundCalls != 0 {
			t.Fatalf("expected mined pause revert to keep deposit without refund, fail=%d diag=%d refund=%d",
				probe.failCalls, settler.diagnoseCalls, settler.refundCalls)
		}
	})

	t.Run("RefundSurplusEscrowDeposit broadcasts refund without mutating manual order", func(t *testing.T) {
		settler := &fakeEscrowSettler{
			refundHash:  "0xsurplus",
			refundSent:  true,
			refundFound: true,
			refundOK:    true,
		}
		probe := &dvpProbe{
			surplusRows: []database.SurplusEscrowRefundDTO{
				{ID: 11, OrderID: 99, OrderReference: "ISS-SURPLUS"},
			},
		}
		probe.buildService(&fakeMinter{}, settler).RefundSurplusEscrowDeposit(context.Background(), "ISS-SURPLUS")
		if settler.refundCalls != 1 || probe.claimSurplusCalls != 1 || probe.completeSurplusCalls != 1 || probe.startRefundCalls != 0 || probe.completeRefundCalls != 0 {
			t.Fatalf("expected surplus refund without DB order mutation, refund=%d claim=%d surplusComplete=%d start=%d complete=%d",
				settler.refundCalls, probe.claimSurplusCalls, probe.completeSurplusCalls, probe.startRefundCalls, probe.completeRefundCalls)
		}
	})

	t.Run("missing settler marks delivery failed cleanly", func(t *testing.T) {
		probe := &dvpProbe{
			deliveryProbe: deliveryProbe{
				t:      t,
				target: database.DeliveryTargetDTO{OrderID: 3, PaymentProvider: "ONCHAIN"},
			},
		}
		probe.buildService(&fakeMinter{}, nil).Deliver(context.Background(), "ISS-3")
		if probe.failCalls != 1 || probe.failReached {
			t.Fatalf("expected missing settler failure, got calls=%d reached=%v", probe.failCalls, probe.failReached)
		}
	})
}

func TestDeliverOnChainEdgeBranches(t *testing.T) {
	t.Run("settle receipt error or unmined leaves order in progress", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			found bool
			err   error
		}{
			{name: "receipt error", err: errors.New("rpc down")},
			{name: "not mined yet", found: false},
		} {
			settler := &fakeEscrowSettler{
				settleHash:  "0xhash",
				settleSent:  true,
				settleFound: tc.found,
				settleRcErr: tc.err,
			}
			probe := &dvpProbe{
				deliveryProbe: deliveryProbe{
					t:      t,
					target: database.DeliveryTargetDTO{OrderID: 10, PaymentProvider: "ONCHAIN"},
				},
			}
			probe.buildService(&fakeMinter{}, settler).Deliver(context.Background(), "ISS-EDGE")
			if probe.failCalls != 0 || probe.completeCalls != 0 || settler.refundCalls != 0 {
				t.Fatalf("%s: expected order left untouched, fail=%d complete=%d refund=%d",
					tc.name, probe.failCalls, probe.completeCalls, settler.refundCalls)
			}
		}
	})

	t.Run("unsent refund clears locally recorded hash", func(t *testing.T) {
		settler := &fakeEscrowSettler{
			refundHash: "0xunsent",
			refundSent: false,
			refundErr:  errors.New("dial tcp timeout"),
		}
		probe := &dvpProbe{startRefundOrderID: 77}
		svc := probe.buildService(&fakeMinter{}, settler)
		svc.RefundEscrowOrder(context.Background(), "ISS-UNSENT", "PLATFORM")
		if probe.clearRefundCalls != 1 || probe.completeRefundCalls != 0 {
			t.Fatalf("expected unsent refund hash cleared once, clear=%d complete=%d", probe.clearRefundCalls, probe.completeRefundCalls)
		}
	})

	t.Run("duplicate refund record does not clear hash", func(t *testing.T) {
		settler := &fakeEscrowSettler{
			refundHash: "0xdup",
		}
		probe := &dvpProbe{
			startRefundOrderID: 78,
			recordRefundErr:    database.ErrRefundAlreadyRecorded,
		}
		svc := probe.buildService(&fakeMinter{}, settler)
		svc.RefundEscrowOrder(context.Background(), "ISS-DUP", "PLATFORM")
		if probe.clearRefundCalls != 0 || probe.completeRefundCalls != 0 {
			t.Fatalf("expected duplicate refund worker to exit cleanly, clear=%d complete=%d", probe.clearRefundCalls, probe.completeRefundCalls)
		}
	})

	t.Run("CheckAndMarkFunded guards empty inputs and marks sold-out token", func(t *testing.T) {
		minter := &fakeMinter{supplyCmp: 0}
		probe := &dvpProbe{}
		svc := probe.buildService(minter, nil)
		svc.CheckAndMarkFunded(context.Background(), 5, "", 100)
		if minter.supplyCalls != 0 {
			t.Fatalf("expected empty tokenAddress to skip supply check")
		}
		svc.CheckAndMarkFunded(context.Background(), 5, "0x3333333333333333333333333333333333333333", 100)
		if probe.fundedCalls != 1 || probe.fundedID != 5 {
			t.Fatalf("expected funded call for asset 5, got %d / %d", probe.fundedCalls, probe.fundedID)
		}
	})

	t.Run("RefundEscrowOrder handles nil settler, start errors, receipt failures, and complete errors", func(t *testing.T) {
		probeNil := &dvpProbe{}
		probeNil.buildService(&fakeMinter{}, nil).RefundEscrowOrder(context.Background(), "ISS-NIL", "PLATFORM")

		for _, startErr := range []error{database.ErrOrderNotRefundable, errors.New("db down")} {
			p := &dvpProbe{startRefundErr: startErr}
			p.buildService(&fakeMinter{}, &fakeEscrowSettler{}).RefundEscrowOrder(context.Background(), "ISS-START", "PLATFORM")
		}

		for _, tc := range []struct {
			found bool
			ok    bool
			err   error
		}{
			{err: errors.New("rpc timeout")},
			{found: false},
			{found: true, ok: false},
		} {
			s := &fakeEscrowSettler{
				refundHash:  "0xref",
				refundSent:  true,
				refundFound: tc.found,
				refundOK:    tc.ok,
				refundRcErr: tc.err,
			}
			p := &dvpProbe{startRefundOrderID: 11}
			p.buildService(&fakeMinter{}, s).RefundEscrowOrder(context.Background(), "ISS-RC", "PLATFORM")
			if p.completeRefundCalls != 0 {
				t.Fatalf("expected completeRefund not called, got %d", p.completeRefundCalls)
			}
		}

		for _, compErr := range []error{database.ErrOrderNotRefundable, errors.New("db commit failed")} {
			s := &fakeEscrowSettler{refundHash: "0xref", refundSent: true, refundFound: true, refundOK: true}
			p := &dvpProbe{startRefundOrderID: 12, completeRefundErr: compErr}
			p.buildService(&fakeMinter{}, s).RefundEscrowOrder(context.Background(), "ISS-COMP", "PLATFORM")
			if p.completeRefundCalls != 1 {
				t.Fatalf("expected completeRefund called once, got %d", p.completeRefundCalls)
			}
		}
	})

	t.Run("deliverOnChain completeDelivery errors do not trigger markFunded", func(t *testing.T) {
		for _, compErr := range []error{database.ErrOrderNotDeliverable, errors.New("db error")} {
			minter := &fakeMinter{supplyCmp: 0}
			settler := &fakeEscrowSettler{settleHash: "0xs", settleSent: true, settleFound: true, settleOK: true}
			p := &dvpProbe{
				deliveryProbe: deliveryProbe{
					t:           t,
					target:      database.DeliveryTargetDTO{OrderID: 20, PaymentProvider: "ONCHAIN", TotalShares: 10},
					completeErr: compErr,
				},
			}
			p.buildService(minter, settler).Deliver(context.Background(), "ISS-CD")
			if p.fundedCalls != 0 {
				t.Fatalf("expected fundedCalls=0 on completeDelivery error, got %d", p.fundedCalls)
			}
		}
	})
}

type fakeRawMinter struct {
	fakeMinter
	rawNonce    uint64
	rawBytes    []byte
	tokenRcptOK bool
}

func (f *fakeRawMinter) SendMintSharesWithRawTx(_ context.Context, _, _ string, _ int, record func(string, uint64, []byte) error) (string, bool, error) {
	if f.txHash != "" && record != nil {
		if err := record(f.txHash, f.rawNonce, f.rawBytes); err != nil {
			return f.txHash, false, err
		}
	}
	return f.txHash, f.sent, f.sendErr
}

func (f *fakeRawMinter) MintTokenReceipt(_ context.Context, _, _, _ string, _ int) (bool, bool, error) {
	return f.found, f.tokenRcptOK, f.receiptErr
}

type fakeInspectedEscrowSettler struct {
	fakeEscrowSettler
	txKnown       bool
	txKnownErr    error
	confStatus    uint8
	latestStatus  uint8
	depositExists bool
	eventTxHash   string
	inspectErr    error
}

func (f *fakeInspectedEscrowSettler) IsTransactionKnown(_ context.Context, _ string) (bool, error) {
	return f.txKnown, f.txKnownErr
}

func (f *fakeInspectedEscrowSettler) InspectConfirmedEscrowDeposit(_ context.Context, _ string) (uint8, uint8, bool, string, *int, error) {
	return f.confStatus, f.latestStatus, f.depositExists, f.eventTxHash, nil, f.inspectErr
}

func TestDeliverRawMinterSurplusRefundsAndClockFundedRetry(t *testing.T) {
	ctx := context.Background()

	t.Run("Deliver uses RawTokenMinter and retries markFundedAfter on ErrSupplyRecheckRequired", func(t *testing.T) {
		rm := &fakeRawMinter{
			fakeMinter: fakeMinter{
				txHash:    "0xmintraw",
				sent:      true,
				found:     true,
				supplyCmp: 0,
			},
			rawNonce:    9,
			rawBytes:    []byte{0x02, 0xf8},
			tokenRcptOK: true,
		}
		var (
			gotRawHash  string
			gotRawNonce uint64
			gotRawBytes []byte
			afterCalls  int
		)
		p := &dvpProbe{
			deliveryProbe: deliveryProbe{
				t: t,
				target: database.DeliveryTargetDTO{
					OrderID:         501,
					OrderReference:  "ISS-RAWMINT",
					PaymentProvider: "MANUAL",
					Shares:          5,
					TotalShares:     5,
					RealEstateID:    12,
					TokenAddress:    "0x2222222222222222222222222222222222222222",
					Wallet:          "0x1111111111111111111111111111111111111111",
				},
			},
		}
		svc := p.buildService(rm, nil)
		svc.recordTxWithRaw = func(_ context.Context, _ int64, hash string, nonce uint64, raw []byte) error {
			gotRawHash = hash
			gotRawNonce = nonce
			gotRawBytes = append([]byte(nil), raw...)
			return nil
		}
		svc.markFunded = nil
		svc.readDatabaseClock = func(context.Context) (time.Time, error) {
			return time.Date(2026, 4, 18, 12, 0, 0, 0, time.UTC), nil
		}
		svc.markFundedAfter = func(_ context.Context, _ int, _ time.Time) error {
			afterCalls++
			if afterCalls == 1 {
				return assetsDb.ErrSupplyRecheckRequired
			}
			return nil
		}

		svc.Deliver(ctx, "ISS-RAWMINT")
		if gotRawHash != "0xmintraw" || gotRawNonce != 9 || len(gotRawBytes) != 2 {
			t.Fatalf("recordTxWithRaw got (%q, %d, %v)", gotRawHash, gotRawNonce, gotRawBytes)
		}
		if p.completeCalls != 1 || afterCalls != 2 {
			t.Fatalf("completeCalls=%d afterCalls=%d, want (1, 2)", p.completeCalls, afterCalls)
		}
	})

	t.Run("RefundEscrowOrder clears reverted refund hash via clearFailedRefundHash", func(t *testing.T) {
		settler := &fakeEscrowSettler{
			refundHash:  "0xrefreverted",
			refundSent:  true,
			refundFound: true,
			refundOK:    false,
		}
		p := &dvpProbe{
			deliveryProbe:      deliveryProbe{t: t},
			startRefundOrderID: 77,
		}
		svc := p.buildService(&fakeMinter{}, settler)
		svc.RefundEscrowOrder(ctx, "ISS-REF-REV", "wallet_mismatch")
		if p.clearFailedRefundCalls != 1 || p.completeRefundCalls != 0 {
			t.Fatalf("clearFailedRefundCalls=%d completeRefundCalls=%d, want (1, 0)", p.clearFailedRefundCalls, p.completeRefundCalls)
		}
	})

	t.Run("ProcessPendingSurplusRefunds and RefundSurplusEscrowDeposit reconcile existing and fresh hashes", func(t *testing.T) {
		// Case 1: existing RefundTxHash already mined and succeeded -> completes directly.
		s1 := &fakeInspectedEscrowSettler{
			fakeEscrowSettler: fakeEscrowSettler{refundFound: true, refundOK: true},
		}
		p1 := &dvpProbe{
			deliveryProbe: deliveryProbe{t: t},
			surplusRows: []database.SurplusEscrowRefundDTO{
				{ID: 1, OrderReference: "ISS-SURP-1", RefundTxHash: sql.NullString{String: "0xexistingok", Valid: true}},
			},
		}
		p1.buildService(&fakeMinter{}, s1).ProcessPendingSurplusRefunds(ctx, 10)
		if p1.completeSurplusCalls != 1 || p1.completeSurplusHash != "0xexistingok" {
			t.Fatalf("case 1 completeSurplus=(%d, %q), want (1, 0xexistingok)", p1.completeSurplusCalls, p1.completeSurplusHash)
		}

		// Case 2: existing RefundTxHash unmined, evicted from mempool, confirmed refunded on-chain -> reconciles canonical hash.
		s2 := &fakeInspectedEscrowSettler{
			fakeEscrowSettler: fakeEscrowSettler{refundFound: false},
			txKnown:           false,
			depositExists:     true,
			confStatus:        3,
			latestStatus:      3,
			eventTxHash:       "0xonchainrefund",
		}
		p2 := &dvpProbe{
			deliveryProbe: deliveryProbe{t: t},
			surplusRows: []database.SurplusEscrowRefundDTO{
				{ID: 2, OrderReference: "ISS-SURP-2", RefundTxHash: sql.NullString{String: "0xstalehash", Valid: true}},
			},
		}
		p2.buildService(&fakeMinter{}, s2).RefundSurplusEscrowDeposit(ctx, "ISS-SURP-2")
		if p2.completeSurplusCalls != 1 || p2.completeSurplusHash != "0xonchainrefund" {
			t.Fatalf("case 2 completeSurplus=(%d, %q), want (1, 0xonchainrefund)", p2.completeSurplusCalls, p2.completeSurplusHash)
		}

		// Case 3: existing RefundTxHash unmined, evicted, deposit still active (status 1) -> clears stale hash and broadcasts fresh refund.
		s3 := &fakeInspectedEscrowSettler{
			fakeEscrowSettler: fakeEscrowSettler{
				refundHash:  "0xfreshsurplus",
				refundSent:  true,
				refundFound: true,
				refundOK:    true,
			},
			txKnown:       false,
			depositExists: true,
			confStatus:    1,
			latestStatus:  1,
		}
		p3 := &dvpProbe{
			deliveryProbe: deliveryProbe{t: t},
			surplusRows: []database.SurplusEscrowRefundDTO{
				{ID: 3, OrderReference: "ISS-SURP-3", RefundTxHash: sql.NullString{String: "0xevicted", Valid: true}},
			},
		}
		calls := 0
		s3Custom := &surplusFlipSettler{fakeInspectedEscrowSettler: s3, flipAfter: 1, calls: &calls}
		svc3 := p3.buildService(&fakeMinter{}, s3Custom)
		svc3.RefundSurplusEscrowDeposit(ctx, "ISS-SURP-3")
		if p3.clearSurplusCalls != 1 || p3.claimSurplusCalls != 1 || p3.completeSurplusCalls != 1 || p3.completeSurplusHash != "0xfreshsurplus" {
			t.Fatalf("case 3 clear=%d claim=%d complete=%d hash=%q", p3.clearSurplusCalls, p3.claimSurplusCalls, p3.completeSurplusCalls, p3.completeSurplusHash)
		}
	})
}

type surplusFlipSettler struct {
	*fakeInspectedEscrowSettler
	flipAfter int
	calls     *int
}

func (s *surplusFlipSettler) RefundReceipt(_ context.Context, _, _, _ string) (bool, bool, error) {
	*s.calls++
	if *s.calls <= s.flipAfter {
		return false, false, nil
	}
	return true, true, nil
}

func TestSurplusEscrowRefundBranchCoverage(t *testing.T) {
	ctx := context.Background()

	// Missing settler or list callbacks return cleanly without panicking.
	NewService(&fakeMinter{}).RefundSurplusEscrowDeposit(ctx, "ISS-NO-SETTLER")
	NewService(&fakeMinter{}).ProcessPendingSurplusRefunds(ctx, 10)

	svcNilList := NewService(&fakeMinter{}).WithEscrowSettler(&fakeEscrowSettler{})
	svcNilList.listOrderSurplusRefunds = nil
	svcNilList.RefundSurplusEscrowDeposit(ctx, "ISS-NIL-LIST")

	svcListErr := NewService(&fakeMinter{}).WithEscrowSettler(&fakeEscrowSettler{})
	svcListErr.listOrderSurplusRefunds = func(_ context.Context, _ string) ([]database.SurplusEscrowRefundDTO, error) {
		return nil, errors.New("db unavailable")
	}
	svcListErr.listAllSurplusRefunds = func(_ context.Context, _ int) ([]database.SurplusEscrowRefundDTO, error) {
		return nil, errors.New("db unavailable")
	}
	svcListErr.RefundSurplusEscrowDeposit(ctx, "ISS-ERR-LIST")
	svcListErr.ProcessPendingSurplusRefunds(ctx, 10)

	// Existing hash still pending when settler does not implement EscrowDepositInspector.
	pPendingPlain := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 10, OrderReference: "ISS-SURP-PLAIN", RefundTxHash: sql.NullString{String: "0xplain", Valid: true}},
		},
	}
	pPendingPlain.buildService(&fakeMinter{}, &fakeEscrowSettler{refundFound: false}).RefundSurplusEscrowDeposit(ctx, "ISS-SURP-PLAIN")
	if pPendingPlain.completeSurplusCalls != 0 {
		t.Fatalf("expected plain pending surplus refund to remain open")
	}

	// Existing hash still known in mempool stays pending; tip-mined refund (latest=3) stays pending; absent deposit (0,0,false) completes.
	for _, tc := range []struct {
		name         string
		hasHash      bool
		txKnown      bool
		exists       bool
		confStatus   uint8
		latestStatus uint8
		evHash       string
		wantComplete int
	}{
		{name: "hash-in-mempool", hasHash: true, txKnown: true, wantComplete: 0},
		{name: "hash-tip-mined", hasHash: true, txKnown: false, exists: true, confStatus: 1, latestStatus: 3, wantComplete: 0},
		{name: "hash-no-deposit", hasHash: true, txKnown: false, exists: false, confStatus: 0, latestStatus: 0, wantComplete: 1},
		{name: "unhashed-confirmed-refunded", hasHash: false, exists: true, confStatus: 3, latestStatus: 3, evHash: "0xalreadyref", wantComplete: 1},
		{name: "unhashed-tip-mined", hasHash: false, exists: true, confStatus: 1, latestStatus: 3, wantComplete: 0},
		{name: "unhashed-no-deposit", hasHash: false, exists: false, confStatus: 0, latestStatus: 0, wantComplete: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := database.SurplusEscrowRefundDTO{ID: 20, OrderReference: "ISS-" + tc.name}
			if tc.hasHash {
				row.RefundTxHash = sql.NullString{String: "0xhash", Valid: true}
			}
			probe := &dvpProbe{
				deliveryProbe: deliveryProbe{t: t},
				surplusRows:   []database.SurplusEscrowRefundDTO{row},
			}
			settler := &fakeInspectedEscrowSettler{
				fakeEscrowSettler: fakeEscrowSettler{refundFound: false},
				txKnown:           tc.txKnown,
				depositExists:     tc.exists,
				confStatus:        tc.confStatus,
				latestStatus:      tc.latestStatus,
				eventTxHash:       tc.evHash,
			}
			probe.buildService(&fakeMinter{}, settler).ProcessPendingSurplusRefunds(ctx, 10)
			if probe.completeSurplusCalls != tc.wantComplete {
				t.Fatalf("%s: completeSurplusCalls=%d, want %d", tc.name, probe.completeSurplusCalls, tc.wantComplete)
			}
		})
	}

	// Unsent broadcast failure after claiming refund_tx_hash clears the unsent hash for retry; ErrRefundAlreadyRecorded is treated as benign race.
	pUnsent := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 30, OrderReference: "ISS-SURP-UNSENT"},
		},
	}
	sUnsent := &fakeInspectedEscrowSettler{
		fakeEscrowSettler: fakeEscrowSettler{
			refundHash: "0xunsent",
			refundSent: false,
			refundErr:  errors.New("rpc down"),
		},
		depositExists: true,
		confStatus:    1,
		latestStatus:  1,
	}
	pUnsent.buildService(&fakeMinter{}, sUnsent).ProcessPendingSurplusRefunds(ctx, 10)
	if pUnsent.claimSurplusCalls != 1 || pUnsent.clearSurplusCalls != 1 {
		t.Fatalf("unsent surplus refund: claim=%d clear=%d, want (1, 1)", pUnsent.claimSurplusCalls, pUnsent.clearSurplusCalls)
	}

	pRace := &dvpProbe{
		deliveryProbe:   deliveryProbe{t: t},
		claimSurplusErr: database.ErrRefundAlreadyRecorded,
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 31, OrderReference: "ISS-SURP-RACE"},
		},
	}
	sRace := &fakeInspectedEscrowSettler{
		fakeEscrowSettler: fakeEscrowSettler{refundHash: "0xrace", refundSent: false},
		depositExists:     true,
		confStatus:        1,
		latestStatus:      1,
	}
	pRace.buildService(&fakeMinter{}, sRace).ProcessPendingSurplusRefunds(ctx, 10)
	if pRace.clearSurplusCalls != 0 {
		t.Fatalf("expected race loser not to clear winner hash, clear=%d", pRace.clearSurplusCalls)
	}

	// Canceled context stops ProcessPendingSurplusRefunds loop early.
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	pCanceled := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 32, OrderReference: "ISS-SURP-CANCEL"},
		},
	}
	pCanceled.buildService(&fakeMinter{}, sUnsent).ProcessPendingSurplusRefunds(cancelCtx, 10)
	if pCanceled.claimSurplusCalls != 0 {
		t.Fatalf("expected canceled context to skip processing")
	}

	// Reverted existing surplus refund hash clears hash; receipt error and fresh pending/reverted receipts are handled cleanly.
	pRev := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 40, OrderReference: "ISS-SURP-REV", RefundTxHash: sql.NullString{String: "0xrev", Valid: true}},
		},
	}
	pRev.buildService(&fakeMinter{}, &fakeInspectedEscrowSettler{
		fakeEscrowSettler: fakeEscrowSettler{refundFound: true, refundOK: false},
	}).ProcessPendingSurplusRefunds(ctx, 10)
	if pRev.clearSurplusCalls != 1 || pRev.completeSurplusCalls != 0 {
		t.Fatalf("reverted surplus refund: clear=%d complete=%d, want (1, 0)", pRev.clearSurplusCalls, pRev.completeSurplusCalls)
	}

	// Receipt error, IsTransactionKnown error, and InspectConfirmedEscrowDeposit errors exit without clearing or completing.
	for _, sErr := range []*fakeInspectedEscrowSettler{
		{fakeEscrowSettler: fakeEscrowSettler{refundRcErr: errors.New("rcpt err")}},
		{txKnownErr: errors.New("mempool err")},
		{inspectErr: errors.New("inspect err")},
	} {
		pErr := &dvpProbe{
			deliveryProbe: deliveryProbe{t: t},
			surplusRows: []database.SurplusEscrowRefundDTO{
				{ID: 41, OrderReference: "ISS-SURP-ERR", RefundTxHash: sql.NullString{String: "0xh", Valid: true}},
			},
		}
		pErr.buildService(&fakeMinter{}, sErr).ProcessPendingSurplusRefunds(ctx, 10)
		if pErr.clearSurplusCalls != 0 || pErr.completeSurplusCalls != 0 {
			t.Fatalf("expected RPC errors to preserve hash, got clear=%d complete=%d", pErr.clearSurplusCalls, pErr.completeSurplusCalls)
		}
	}

	// Unhashed InspectConfirmedEscrowDeposit error, fresh pending receipt, fresh receipt error, and fresh reverted receipt.
	pUnhashedErr := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows:   []database.SurplusEscrowRefundDTO{{ID: 42, OrderReference: "ISS-SURP-DEP-ERR"}},
	}
	pUnhashedErr.buildService(&fakeMinter{}, &fakeInspectedEscrowSettler{inspectErr: errors.New("inspect err")}).ProcessPendingSurplusRefunds(ctx, 10)
	if pUnhashedErr.claimSurplusCalls != 0 {
		t.Fatal("expected unhashed inspect error to abort before claiming")
	}

	for _, freshCase := range []struct {
		found     bool
		ok        bool
		rcErr     error
		wantClear int
	}{
		{found: false, ok: false, wantClear: 0},
		{rcErr: errors.New("rcpt timeout"), wantClear: 0},
		{found: true, ok: false, wantClear: 1},
	} {
		pf := &dvpProbe{
			deliveryProbe: deliveryProbe{t: t},
			surplusRows:   []database.SurplusEscrowRefundDTO{{ID: 43, OrderReference: "ISS-SURP-FRESH"}},
		}
		sf := &fakeInspectedEscrowSettler{
			fakeEscrowSettler: fakeEscrowSettler{
				refundHash:  "0xfresh",
				refundSent:  true,
				refundFound: freshCase.found,
				refundOK:    freshCase.ok,
				refundRcErr: freshCase.rcErr,
			},
			depositExists: true,
			confStatus:    1,
			latestStatus:  1,
		}
		pf.buildService(&fakeMinter{}, sf).ProcessPendingSurplusRefunds(ctx, 10)
		if pf.clearSurplusCalls != freshCase.wantClear {
			t.Fatalf("fresh surplus receipt (%v,%v,%v): clear=%d, want %d", freshCase.found, freshCase.ok, freshCase.rcErr, pf.clearSurplusCalls, freshCase.wantClear)
		}
	}

	// Reverted settle receipt invokes DiagnoseFailedSettle (non-definitive pause vs definitive revert) and unsupported provider fails cleanly.
	pDiagPause := &dvpProbe{
		deliveryProbe: deliveryProbe{
			t: t,
			target: database.DeliveryTargetDTO{
				OrderID:         601,
				OrderReference:  "ISS-DIAG-PAUSE",
				PaymentProvider: "ONCHAIN",
				Shares:          2,
				TotalShares:     10,
				RealEstateID:    7,
				TokenAddress:    "0x2222222222222222222222222222222222222222",
				Wallet:          "0x1111111111111111111111111111111111111111",
			},
		},
	}
	pDiagPause.buildService(&fakeMinter{}, &fakeEscrowSettler{
		settleHash:     "0xsettlerev",
		settleSent:     true,
		settleFound:    true,
		settleOK:       false,
		diagnoseDefRev: false,
		diagnoseReason: "security token is paused",
	}).Deliver(ctx, "ISS-DIAG-PAUSE")
	if pDiagPause.failCalls != 1 || pDiagPause.startRefundCalls != 0 {
		t.Fatalf("paused settle revert: fail=%d startRefund=%d, want (1, 0)", pDiagPause.failCalls, pDiagPause.startRefundCalls)
	}

	pBadProv := &dvpProbe{
		deliveryProbe: deliveryProbe{
			t: t,
			target: database.DeliveryTargetDTO{
				OrderID:         602,
				OrderReference:  "ISS-BAD-PROV",
				PaymentProvider: "CARD",
				Shares:          1,
				TotalShares:     10,
				RealEstateID:    7,
				TokenAddress:    "0x2222222222222222222222222222222222222222",
				Wallet:          "0x1111111111111111111111111111111111111111",
			},
		},
	}
	svcBadProv := pBadProv.buildService(&fakeMinter{}, &fakeEscrowSettler{})
	svcBadProv.failDelivery = func(_ context.Context, _, _ string, _ *string, _ bool) error {
		pBadProv.failCalls++
		return errors.New("db fail error")
	}
	svcBadProv.Deliver(ctx, "ISS-BAD-PROV")
	if pBadProv.failCalls != 1 {
		t.Fatalf("unsupported provider failCalls=%d, want 1", pBadProv.failCalls)
	}

	// Surplus refund DB callback failure branches (completeSurplusRefund and clearSurplusRefundHash) and clock failure in markFundedIfSoldOut.
	pCompleteExistingErr := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 70, OrderReference: "ISS-SURP-COMP-ERR1", RefundTxHash: sql.NullString{String: "0xok1", Valid: true}},
		},
	}
	svcCompErr1 := pCompleteExistingErr.buildService(&fakeMinter{}, &fakeInspectedEscrowSettler{
		fakeEscrowSettler: fakeEscrowSettler{refundFound: true, refundOK: true},
	})
	svcCompErr1.completeSurplusRefund = func(_ context.Context, _, _ string) error {
		return errors.New("complete surplus db error")
	}
	svcCompErr1.RefundSurplusEscrowDeposit(ctx, "ISS-SURP-COMP-ERR1")

	pClearExistingErr := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 71, OrderReference: "ISS-SURP-CLR-ERR1", RefundTxHash: sql.NullString{String: "0xrev1", Valid: true}},
		},
	}
	svcClearErr1 := pClearExistingErr.buildService(&fakeMinter{}, &fakeInspectedEscrowSettler{
		fakeEscrowSettler: fakeEscrowSettler{refundFound: true, refundOK: false},
	})
	svcClearErr1.clearSurplusRefundHash = func(_ context.Context, _ int64, _ string) error {
		return errors.New("clear surplus db error")
	}
	svcClearErr1.RefundSurplusEscrowDeposit(ctx, "ISS-SURP-CLR-ERR1")

	pFreshErrs := &dvpProbe{
		deliveryProbe: deliveryProbe{t: t},
		surplusRows: []database.SurplusEscrowRefundDTO{
			{ID: 72, OrderReference: "ISS-SURP-FRESH-ERR"},
		},
	}
	svcFreshCompErr := pFreshErrs.buildService(&fakeMinter{}, &fakeInspectedEscrowSettler{
		fakeEscrowSettler: fakeEscrowSettler{
			refundHash:  "0xfreshok",
			refundSent:  true,
			refundFound: true,
			refundOK:    true,
		},
		depositExists: true,
		confStatus:    1,
		latestStatus:  1,
	})
	svcFreshCompErr.completeSurplusRefund = func(_ context.Context, _, _ string) error {
		return errors.New("fresh complete db error")
	}
	svcFreshCompErr.RefundSurplusEscrowDeposit(ctx, "ISS-SURP-FRESH-ERR")

	svcClockErr := NewService(&fakeMinter{})
	svcClockErr.markFunded = nil
	svcClockErr.readDatabaseClock = func(context.Context) (time.Time, error) {
		return time.Time{}, errors.New("clock query failed")
	}
	svcClockErr.CheckAndMarkFunded(ctx, 11, "0x2222222222222222222222222222222222222222", 100)
}
