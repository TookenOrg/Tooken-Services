package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"net"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

type dvpFakeRPCDataError struct {
	code int
	msg  string
	data any
}

func (e dvpFakeRPCDataError) Error() string          { return e.msg }
func (e dvpFakeRPCDataError) ErrorCode() int         { return e.code }
func (e dvpFakeRPCDataError) ErrorData() interface{} { return e.data }

type dvpFakeNetTimeoutError struct{}

func (dvpFakeNetTimeoutError) Error() string   { return "i/o timeout" }
func (dvpFakeNetTimeoutError) Timeout() bool   { return true }
func (dvpFakeNetTimeoutError) Temporary() bool { return true }

var _ net.Error = dvpFakeNetTimeoutError{}

func TestIsDefinitiveChainRevert(t *testing.T) {
	revertCases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil error", err: nil, want: false},
		{name: "context canceled", err: context.Canceled, want: false},
		{name: "wrapped deadline exceeded", err: fmt.Errorf("rpc call: %w", context.DeadlineExceeded), want: false},
		{name: "network timeout", err: dvpFakeNetTimeoutError{}, want: false},
		{
			name: "nonce too low inside DataError with nil data",
			err:  dvpFakeRPCDataError{code: -32000, msg: "nonce too low: next nonce 5, tx nonce 4", data: nil},
			want: false,
		},
		{
			name: "insufficient funds for gas",
			err:  dvpFakeRPCDataError{code: -32000, msg: "insufficient funds for gas * price + value", data: nil},
			want: false,
		},
		{
			name: "rate limited 429",
			err:  errors.New("429 Too Many Requests"),
			want: false,
		},
		{
			name: "missing trie node",
			err:  errors.New("missing trie node 0xabc"),
			want: false,
		},
		{
			name: "plain database persistence failure",
			err:  errors.New("pq: duplicate key value violates unique constraint"),
			want: false,
		},
		{
			name: "execution reverted reason string",
			err:  errors.New("execution reverted: Identity is not verified."),
			want: true,
		},
		{
			name: "hardhat VM Exception custom error",
			err:  errors.New("VM Exception while processing transaction: reverted with custom error 'InvalidDepositState(0)'"),
			want: true,
		},
		{
			name: "JSON-RPC code 3 revert",
			err:  dvpFakeRPCDataError{code: 3, msg: "reverted", data: nil},
			want: true,
		},
		{
			name: "custom error 4-byte selector in ErrorData",
			err:  dvpFakeRPCDataError{code: -32603, msg: "internal error", data: "0x08c379a0"},
			want: true,
		},
		{
			name: "nested revert data map in ErrorData",
			err:  dvpFakeRPCDataError{code: -32000, msg: "call exception", data: map[string]any{"data": "0x12345678"}},
			want: true,
		},
		{
			name: "map without revert data in ErrorData",
			err:  dvpFakeRPCDataError{code: -32000, msg: "call exception", data: map[string]any{"other": "value"}},
			want: false,
		},
		{
			name: "non-string ErrorData",
			err:  dvpFakeRPCDataError{code: -32000, msg: "call exception", data: 42},
			want: false,
		},
	}

	for _, tc := range revertCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsDefinitiveChainRevert(tc.err); got != tc.want {
				t.Fatalf("IsDefinitiveChainRevert(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestHasEscrowDeposit(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects empty order reference", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		if _, _, err := h.svc.HasEscrowDeposit(ctx, "   "); err == nil {
			t.Fatal("expected error for empty orderRef")
		}
	})

	t.Run("returns false without error when EthClient is nil or DVP_ESCROW is not configured", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		delete(h.roles, globals.DvPEscrowName)
		status, exists, err := h.svc.HasEscrowDeposit(ctx, "ORD-1")
		if err != nil || exists || status != 0 {
			t.Fatalf("got (%d, %v, %v), want (0, false, nil)", status, exists, err)
		}

		globals.EthClient = nil
		status, exists, err = h.svc.HasEscrowDeposit(ctx, "ORD-1")
		if err != nil || exists || status != 0 {
			t.Fatalf("got (%d, %v, %v), want (0, false, nil) when EthClient is nil", status, exists, err)
		}
	})

	t.Run("surfaces database lookup error", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.roleErr = errors.New("db connection lost")
		if _, _, err := h.svc.HasEscrowDeposit(ctx, "ORD-1"); err == nil {
			t.Fatal("expected db error")
		}
	})

	t.Run("reports NONE as false and DEPOSITED/SETTLED/REFUNDED as true", func(t *testing.T) {
		h := setupDvPTestHarness(t)

		h.node.depositState = 0
		status, exists, err := h.svc.HasEscrowDeposit(ctx, "ORD-1")
		if err != nil || exists || status != 0 {
			t.Fatalf("status=0: got (%d, %v, %v)", status, exists, err)
		}

		for _, st := range []uint8{1, 2, 3} {
			h.node.depositState = st
			status, exists, err = h.svc.HasEscrowDeposit(ctx, "ORD-1")
			if err != nil || !exists || status != st {
				t.Fatalf("status=%d: got (%d, %v, %v)", st, status, exists, err)
			}
		}
	})

	t.Run("surfaces RPC error on GetDeposit", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.node.failDeposit = true
		if _, _, err := h.svc.HasEscrowDeposit(ctx, "ORD-1"); err == nil {
			t.Fatal("expected GetDeposit RPC error")
		}
	})
}

func dvpMakeTransferLog(t *testing.T, tokenAddr, from, to common.Address, value *big.Int) types.Log {
	t.Helper()
	tokenABI, err := contracts.TokenMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	ev := tokenABI.Events["Transfer"]
	data, err := ev.Inputs.NonIndexed().Pack(value)
	if err != nil {
		t.Fatal(err)
	}
	return types.Log{
		Address: tokenAddr,
		Topics: []common.Hash{
			ev.ID,
			common.BytesToHash(from.Bytes()),
			common.BytesToHash(to.Bytes()),
		},
		Data: data,
	}
}

func dvpMakeSettledLog(t *testing.T, escrowAddr common.Address, orderKey [32]byte, payer common.Address, shares, gross, fee *big.Int) types.Log {
	t.Helper()
	escrowABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	ev := escrowABI.Events["Settled"]
	data, err := ev.Inputs.NonIndexed().Pack(shares, gross, fee)
	if err != nil {
		t.Fatal(err)
	}
	return types.Log{
		Address: escrowAddr,
		Topics: []common.Hash{
			ev.ID,
			common.BytesToHash(orderKey[:]),
			common.BytesToHash(payer.Bytes()),
		},
		Data: data,
	}
}

func dvpMakeRefundedLog(t *testing.T, escrowAddr common.Address, orderKey [32]byte, payer common.Address, total *big.Int) types.Log {
	t.Helper()
	escrowABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	ev := escrowABI.Events["Refunded"]
	data, err := ev.Inputs.NonIndexed().Pack(total)
	if err != nil {
		t.Fatal(err)
	}
	return types.Log{
		Address: escrowAddr,
		Topics: []common.Hash{
			ev.ID,
			common.BytesToHash(orderKey[:]),
			common.BytesToHash(payer.Bytes()),
		},
		Data: data,
	}
}

func dvpSeedSignedTxInNode(t *testing.T, h *dvpTestHarness) string {
	t.Helper()
	tx, err := types.SignNewTx(h.operatorKey, types.LatestSignerForChainID(big.NewInt(31337)), &types.DynamicFeeTx{
		ChainID:   big.NewInt(31337),
		Nonce:     7,
		GasTipCap: big.NewInt(1_000_000_000),
		GasFeeCap: big.NewInt(2_000_000_000),
		Gas:       100_000,
		To:        &h.escrowAddr,
		Value:     big.NewInt(0),
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := tx.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	h.node.mu.Lock()
	h.node.txLookupRaw = raw
	h.node.mu.Unlock()
	return tx.Hash().Hex()
}

func TestSendSettleOrderAndSettleReceipt(t *testing.T) {
	ctx := context.Background()

	t.Run("validates arguments and missing client/escrow", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		if _, _, _, err := h.svc.SendSettleOrder(ctx, "", func(string) error { return nil }); err == nil {
			t.Fatal("expected error on empty orderRef")
		}
		if _, _, _, err := h.svc.SendSettleOrder(ctx, "ORD-1", nil); err == nil {
			t.Fatal("expected error on nil record callback")
		}
		delete(h.roles, globals.DvPEscrowName)
		if _, _, _, err := h.svc.SendSettleOrder(ctx, "ORD-1", func(string) error { return nil }); !errors.Is(err, ErrDvPEscrowNotConfigured) {
			t.Fatalf("err = %v, want ErrDvPEscrowNotConfigured", err)
		}
	})

	t.Run("flags definitiveRevert without calling record when settle estimation reverts", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.node.estimateErr = &dvpRPCErrorSpec{
			Code:    3,
			Message: "execution reverted: Identity is not verified.",
			Data:    "0x08c379a0",
		}
		recorded := false
		txHash, sent, defRev, err := h.svc.SendSettleOrder(ctx, "ORD-1", func(string) error {
			recorded = true
			return nil
		})
		if err == nil || sent || !defRev || txHash != "" || recorded {
			t.Fatalf("got (%q, sent=%v, defRev=%v, recorded=%v, err=%v)", txHash, sent, defRev, recorded, err)
		}
	})

	t.Run("does not broadcast when record callback fails", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		recErr := errors.New("cannot persist tx hash")
		_, sent, defRev, err := h.svc.SendSettleOrder(ctx, "ORD-1", func(string) error {
			return recErr
		})
		if !errors.Is(err, recErr) || sent || defRev {
			t.Fatalf("got (sent=%v, defRev=%v, err=%v), want record error", sent, defRev, err)
		}
	})

	t.Run("treats ambiguous broadcast error as sent when node already has tx", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		// First do one clean send to capture a valid raw tx in txLookupRaw, then force sendTxErr.
		var recordedHash string
		firstHash, sent, _, err := h.svc.SendSettleOrder(ctx, "ORD-1", func(hash string) error {
			recordedHash = hash
			return nil
		})
		if err != nil || !sent || firstHash != recordedHash {
			t.Fatalf("happy SendSettleOrder failed: hash=%q sent=%v err=%v", firstHash, sent, err)
		}

		// Now simulate SendTransaction returning a timeout while TransactionByHash finds the tx.
		h.node.sendTxErr = &dvpRPCErrorSpec{Code: -32000, Message: "connection reset after broadcast"}
		_, sent2, defRev2, err2 := h.svc.SendSettleOrder(ctx, "ORD-1", func(string) error { return nil })
		if err2 == nil || !sent2 || defRev2 {
			t.Fatalf("ambiguous send with visible tx: got (sent=%v, defRev=%v, err=%v)", sent2, defRev2, err2)
		}

		// When TransactionByHash returns nothing, sent must be false.
		h.node.txLookupRaw = nil
		_, sent3, _, err3 := h.svc.SendSettleOrder(ctx, "ORD-1", func(string) error { return nil })
		if err3 == nil || sent3 {
			t.Fatalf("failed send without visible tx: got (sent=%v, err=%v)", sent3, err3)
		}
	})

	t.Run("SettleReceipt verifies Transfer + Settled logs, timeout, and reverted receipts", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		orderRef := "ORD-SETTLE-42"
		orderKey, _ := utils.OrderKeyFromReference(orderRef)
		fakeTxHash := dvpSeedSignedTxInNode(t, h)

		// Input validation (including malformed, non-hex, and zero tx hashes)
		for _, badHash := range []string{"", "abcd", "0x1234", "0x" + fmt.Sprintf("%064s", "zz"), (common.Hash{}).Hex()} {
			if _, _, err := h.svc.SettleReceipt(ctx, badHash, orderRef, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 5); err == nil {
				t.Fatalf("expected error on bad txHash %q", badHash)
			}
		}
		if _, _, err := h.svc.SettleReceipt(ctx, fakeTxHash, orderRef, "bad-addr", h.investorAddr.Hex(), 5); err == nil {
			t.Fatal("expected error on invalid token address")
		}
		if _, _, err := h.svc.SettleReceipt(ctx, fakeTxHash, orderRef, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 0); err == nil {
			t.Fatal("expected error on zero shares")
		}

		// Unmined timeout -> (false, false, nil)
		h.node.hideReceipt = true
		found, ok, err := h.svc.SettleReceipt(ctx, fakeTxHash, orderRef, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 5)
		if err != nil || found || ok {
			t.Fatalf("unmined receipt: got (found=%v, ok=%v, err=%v)", found, ok, err)
		}
		h.node.hideReceipt = false

		// Reverted receipt -> (true, false, nil)
		h.node.receiptStatus = types.ReceiptStatusFailed
		found, ok, err = h.svc.SettleReceipt(ctx, fakeTxHash, orderRef, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 5)
		if err != nil || !found || ok {
			t.Fatalf("reverted receipt: got (found=%v, ok=%v, err=%v)", found, ok, err)
		}
		h.node.receiptStatus = types.ReceiptStatusSuccessful

		// Missing logs on status-1 receipt -> ErrUnexpectedReceipt
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, common.Address{}, h.investorAddr, big.NewInt(5)),
		}
		found, ok, err = h.svc.SettleReceipt(ctx, fakeTxHash, orderRef, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 5)
		if !errors.Is(err, ErrUnexpectedReceipt) || !found || ok {
			t.Fatalf("missing Settled log: got (found=%v, ok=%v, err=%v)", found, ok, err)
		}

		// Complete matching logs -> (true, true, nil), even if duplicate trace insert returns an error
		h.traceTxErr = sql.ErrNoRows
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, common.Address{}, h.investorAddr, big.NewInt(5)),
			dvpMakeSettledLog(t, h.escrowAddr, orderKey, h.investorAddr, big.NewInt(5), big.NewInt(500_000_000), big.NewInt(10_000_000)),
		}
		found, ok, err = h.svc.SettleReceipt(ctx, fakeTxHash, orderRef, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 5)
		if err != nil || !found || !ok {
			t.Fatalf("valid SettleReceipt: got (found=%v, ok=%v, err=%v)", found, ok, err)
		}
	})
}

func TestSendRefundOrderAndRefundReceipt(t *testing.T) {
	ctx := context.Background()

	t.Run("SendRefundOrder records before sending and validates inputs", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		if _, _, err := h.svc.SendRefundOrder(ctx, "", func(string) error { return nil }); err == nil {
			t.Fatal("expected error on empty orderRef")
		}
		if _, _, err := h.svc.SendRefundOrder(ctx, "ORD-REF-1", nil); err == nil {
			t.Fatal("expected error on nil record")
		}

		recErr := errors.New("db write failed")
		if _, sent, err := h.svc.SendRefundOrder(ctx, "ORD-REF-1", func(string) error { return recErr }); !errors.Is(err, recErr) || sent {
			t.Fatalf("record error: got (sent=%v, err=%v)", sent, err)
		}

		var recorded string
		txHash, sent, err := h.svc.SendRefundOrder(ctx, "ORD-REF-1", func(hash string) error {
			recorded = hash
			return nil
		})
		if err != nil || !sent || txHash != recorded {
			t.Fatalf("SendRefundOrder: hash=%q recorded=%q sent=%v err=%v", txHash, recorded, sent, err)
		}

		// Ambiguous send error with visible tx marks sent=true; without visible tx marks sent=false.
		h.node.sendTxErr = &dvpRPCErrorSpec{Code: -32000, Message: "connection dropped"}
		if _, sent2, err2 := h.svc.SendRefundOrder(ctx, "ORD-REF-1", func(string) error { return nil }); err2 == nil || !sent2 {
			t.Fatalf("ambiguous refund send: got (sent=%v, err=%v)", sent2, err2)
		}
		h.node.txLookupRaw = nil
		if _, sent3, err3 := h.svc.SendRefundOrder(ctx, "ORD-REF-1", func(string) error { return nil }); err3 == nil || sent3 {
			t.Fatalf("failed refund send: got (sent=%v, err=%v)", sent3, err3)
		}
		h.node.sendTxErr = nil

		h.node.estimateErr = &dvpRPCErrorSpec{Code: 3, Message: "execution reverted"}
		if _, sent4, err4 := h.svc.SendRefundOrder(ctx, "ORD-REF-1", func(string) error { return nil }); err4 == nil || sent4 {
			t.Fatalf("refund estimate revert: got (sent=%v, err=%v)", sent4, err4)
		}

		delete(h.roles, globals.DvPEscrowName)
		if _, _, err := h.svc.SendRefundOrder(ctx, "ORD-REF-1", func(string) error { return nil }); !errors.Is(err, ErrDvPEscrowNotConfigured) {
			t.Fatalf("missing escrow err = %v", err)
		}
		globals.EthClient = nil
		if _, _, err := h.svc.SendRefundOrder(ctx, "ORD-REF-1", func(string) error { return nil }); !errors.Is(err, ErrDvPEscrowNotConfigured) {
			t.Fatalf("nil EthClient err = %v", err)
		}
	})

	t.Run("RefundReceipt verifies Refunded log", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		orderRef := "ORD-REF-1"
		orderKey, _ := utils.OrderKeyFromReference(orderRef)
		fakeTxHash := dvpSeedSignedTxInNode(t, h)

		if _, _, err := h.svc.RefundReceipt(ctx, "", orderRef, h.investorAddr.Hex()); err == nil {
			t.Fatal("expected error on empty txHash")
		}
		if _, _, err := h.svc.RefundReceipt(ctx, fakeTxHash, "", h.investorAddr.Hex()); err == nil {
			t.Fatal("expected error on empty orderRef")
		}
		if _, _, err := h.svc.RefundReceipt(ctx, fakeTxHash, orderRef, "not-hex"); err == nil {
			t.Fatal("expected error on invalid wallet")
		}

		// Reverted receipt
		h.node.receiptStatus = types.ReceiptStatusFailed
		found, ok, err := h.svc.RefundReceipt(ctx, fakeTxHash, orderRef, h.investorAddr.Hex())
		if err != nil || !found || ok {
			t.Fatalf("reverted RefundReceipt: got (%v, %v, %v)", found, ok, err)
		}

		// Empty logs on status-1 receipt -> ErrUnexpectedReceipt
		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = nil
		found, ok, err = h.svc.RefundReceipt(ctx, fakeTxHash, orderRef, h.investorAddr.Hex())
		if !errors.Is(err, ErrUnexpectedReceipt) || !found || ok {
			t.Fatalf("empty logs RefundReceipt: got (%v, %v, %v)", found, ok, err)
		}

		// Valid Refunded log (plus trace insert failure resilience)
		h.node.receiptLogs = []types.Log{
			dvpMakeRefundedLog(t, h.escrowAddr, orderKey, h.investorAddr, big.NewInt(2_040_000_000)),
		}
		found, ok, err = h.svc.RefundReceipt(ctx, fakeTxHash, orderRef, h.investorAddr.Hex())
		if err != nil || !found || !ok {
			t.Fatalf("valid RefundReceipt: got (%v, %v, %v)", found, ok, err)
		}
		if len(h.tracedTxs) != 1 || h.tracedTxs[0] != "DVP_REFUND" {
			t.Fatalf("tracedTxs = %v, want [DVP_REFUND]", h.tracedTxs)
		}
		h.traceTxErr = errors.New("dup trace")
		if found2, ok2, err2 := h.svc.RefundReceipt(ctx, fakeTxHash, orderRef, h.investorAddr.Hex()); err2 != nil || !found2 || !ok2 {
			t.Fatalf("RefundReceipt with trace error: got (%v, %v, %v)", found2, ok2, err2)
		}
	})
}

func TestSendBurnSharesAndBurnReceipt(t *testing.T) {
	ctx := context.Background()

	t.Run("SendBurnShares validates inputs, respects record failure, and broadcasts", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		if _, _, err := h.svc.SendBurnShares(ctx, (common.Address{}).Hex(), h.investorAddr.Hex(), 3, func(string) error { return nil }); err == nil {
			t.Fatal("expected error on zero token address")
		}
		if _, _, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), (common.Address{}).Hex(), 3, func(string) error { return nil }); err == nil {
			t.Fatal("expected error on zero wallet")
		}
		if _, _, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 0, func(string) error { return nil }); err == nil {
			t.Fatal("expected error on non-positive shares")
		}
		if _, _, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, nil); err == nil {
			t.Fatal("expected error on nil record")
		}

		recErr := errors.New("burn record error")
		if _, sent, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(string) error { return recErr }); !errors.Is(err, recErr) || sent {
			t.Fatalf("burn record failure: got (sent=%v, err=%v)", sent, err)
		}

		var recorded string
		txHash, sent, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(hash string) error {
			recorded = hash
			return nil
		})
		if err != nil || !sent || txHash != recorded {
			t.Fatalf("SendBurnShares: hash=%q recorded=%q sent=%v err=%v", txHash, recorded, sent, err)
		}

		// Ambiguous send error with visible tx marks sent=true; without visible tx marks sent=false.
		h.node.sendTxErr = &dvpRPCErrorSpec{Code: -32000, Message: "connection dropped"}
		if _, sent2, err2 := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(string) error { return nil }); err2 == nil || !sent2 {
			t.Fatalf("ambiguous burn send: got (sent=%v, err=%v)", sent2, err2)
		}
		h.node.txLookupRaw = nil
		if _, sent3, err3 := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(string) error { return nil }); err3 == nil || sent3 {
			t.Fatalf("failed burn send: got (sent=%v, err=%v)", sent3, err3)
		}
		h.node.sendTxErr = nil

		h.node.estimateErr = &dvpRPCErrorSpec{Code: 3, Message: "execution reverted"}
		if _, sent4, err4 := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(string) error { return nil }); err4 == nil || sent4 {
			t.Fatalf("burn estimate revert: got (sent=%v, err=%v)", sent4, err4)
		}

		delete(h.tokensByAd, h.secTokenAddr.Hex())
		if _, _, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(string) error { return nil }); err == nil {
			t.Fatal("expected missing token error")
		}
		globals.EthClient = nil
		if _, _, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(string) error { return nil }); err == nil {
			t.Fatal("expected nil EthClient error")
		}
	})

	t.Run("BurnReceipt verifies Transfer to zero address", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		fakeTxHash := dvpSeedSignedTxInNode(t, h)

		if _, _, err := h.svc.BurnReceipt(ctx, "", h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected error on empty txHash")
		}
		if _, _, err := h.svc.BurnReceipt(ctx, fakeTxHash, "bad-token", h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected error on bad token")
		}

		// Reverted receipt
		h.node.receiptStatus = types.ReceiptStatusFailed
		found, ok, err := h.svc.BurnReceipt(ctx, fakeTxHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3)
		if err != nil || !found || ok {
			t.Fatalf("reverted BurnReceipt: got (%v, %v, %v)", found, ok, err)
		}

		// Missing burn log on status-1 receipt -> ErrUnexpectedReceipt
		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = nil
		found, ok, err = h.svc.BurnReceipt(ctx, fakeTxHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3)
		if !errors.Is(err, ErrUnexpectedReceipt) || !found || ok {
			t.Fatalf("empty logs BurnReceipt: got (%v, %v, %v)", found, ok, err)
		}

		// Valid burn Transfer(investor -> 0x0, 3) + trace insert failure resilience
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, h.investorAddr, common.Address{}, big.NewInt(3)),
		}
		found, ok, err = h.svc.BurnReceipt(ctx, fakeTxHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3)
		if err != nil || !found || !ok {
			t.Fatalf("valid BurnReceipt: got (%v, %v, %v)", found, ok, err)
		}
		if len(h.tracedTxs) != 1 || h.tracedTxs[0] != "REVERSAL_BURN_TOKEN" {
			t.Fatalf("tracedTxs = %v, want [REVERSAL_BURN_TOKEN]", h.tracedTxs)
		}
		h.traceTxErr = errors.New("dup trace")
		if found2, ok2, err2 := h.svc.BurnReceipt(ctx, fakeTxHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err2 != nil || !found2 || !ok2 {
			t.Fatalf("BurnReceipt with trace error: got (%v, %v, %v)", found2, ok2, err2)
		}

		delete(h.tokensByAd, h.secTokenAddr.Hex())
		if _, _, err := h.svc.BurnReceipt(ctx, fakeTxHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected missing token error")
		}
		globals.EthClient = nil
		if _, _, err := h.svc.BurnReceipt(ctx, fakeTxHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected nil EthClient error")
		}
	})
}

func TestInspectConfirmedEscrowDepositAndNonIdempotentReconcile(t *testing.T) {
	ctx := context.Background()
	const orderRef = "ISS-20260417-000088"
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil {
		t.Fatalf("orderKey: %v", err)
	}

	t.Run("InspectConfirmedEscrowDeposit reads confirmed state and scans logs", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.node.blockNumber = 25

		if _, _, _, _, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, ""); err == nil {
			t.Fatal("expected error on empty order reference")
		}

		// Tip settled (2) while confirmed height is still deposited (1): returns conf=1, latest=2, txHash=""
		t.Setenv("ETH_CONFIRMATIONS", "2")
		confDeposited := uint8(1)
		h.node.depositState = 2
		h.node.confirmedDepositState = &confDeposited
		confSt, latestSt, exists, foundHash, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil {
			t.Fatalf("InspectConfirmedEscrowDeposit tip vs confirmed: %v", err)
		}
		if confSt != 1 || latestSt != 2 || !exists || foundHash != "" {
			t.Fatalf("got (%d, %d, %v, %q), want (1, 2, true, \"\")", confSt, latestSt, exists, foundHash)
		}

		// Confirmed settled (2) resolves Settled event transaction hash via log scan
		settledTx := common.HexToHash("0x7777777777777777777777777777777777777777777777777777777777777777")
		settledLog := dvpMakeSettledLog(t, h.escrowAddr, orderKey, h.secTokenAddr, big.NewInt(5), big.NewInt(5_000_000), big.NewInt(0))
		settledLog.TxHash = settledTx
		settledLog.BlockNumber = 20
		h.node.confirmedDepositState = nil
		h.node.depositState = 2
		h.node.filterLogs = []types.Log{settledLog}

		confSt, latestSt, exists, foundHash, _, err = h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil {
			t.Fatalf("InspectConfirmedEscrowDeposit settled: %v", err)
		}
		if confSt != 2 || latestSt != 2 || !exists || foundHash != settledTx.Hex() {
			t.Fatalf("settled got (%d, %d, %v, %q), want (2, 2, true, %q)", confSt, latestSt, exists, foundHash, settledTx.Hex())
		}

		// Confirmed refunded (3) resolves Refunded event transaction hash via log scan
		refundedTx := common.HexToHash("0x8888888888888888888888888888888888888888888888888888888888888888")
		refundedLog := dvpMakeRefundedLog(t, h.escrowAddr, orderKey, h.investorAddr, big.NewInt(5_000_000))
		refundedLog.TxHash = refundedTx
		refundedLog.BlockNumber = 21
		h.node.depositState = 3
		h.node.filterLogs = []types.Log{refundedLog}

		confSt, latestSt, exists, foundHash, _, err = h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil {
			t.Fatalf("InspectConfirmedEscrowDeposit refunded: %v", err)
		}
		if confSt != 3 || latestSt != 3 || !exists || foundHash != refundedTx.Hex() {
			t.Fatalf("refunded got (%d, %d, %v, %q), want (3, 3, true, %q)", confSt, latestSt, exists, foundHash, refundedTx.Hex())
		}

		globals.EthClient = nil
		if confSt, latestSt, exists, _, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef); err != nil || exists || confSt != 0 || latestSt != 0 {
			t.Fatalf("expected clean no-op when EthClient is nil, got (%d, %d, %v, %v)", confSt, latestSt, exists, err)
		}
	})

	t.Run("SendMintSharesWithRawTx MintTokenReceipt and ReconcileNonIdempotentTx", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.node.blockNumber = 25

		var (
			recordedHash  string
			recordedNonce uint64
			recordedRaw   []byte
		)
		txHash, sent, err := h.svc.SendMintSharesWithRawTx(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 4, func(hash string, nonce uint64, raw []byte) error {
			recordedHash = hash
			recordedNonce = nonce
			recordedRaw = append([]byte(nil), raw...)
			return nil
		})
		if err != nil || !sent || txHash == "" || txHash != recordedHash || len(recordedRaw) == 0 {
			t.Fatalf("SendMintSharesWithRawTx: hash=%q sent=%v rawLen=%d err=%v", txHash, sent, len(recordedRaw), err)
		}

		// MintTokenReceipt: status-1 without Transfer log returns ErrUnexpectedReceipt
		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = nil
		if found, ok, rErr := h.svc.MintTokenReceipt(ctx, txHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 4); !errors.Is(rErr, ErrUnexpectedReceipt) || !found || ok {
			t.Fatalf("MintTokenReceipt missing log: got (%v, %v, %v)", found, ok, rErr)
		}

		// MintTokenReceipt: reverted receipt returns found=true, succeeded=false, err=nil
		h.node.receiptStatus = types.ReceiptStatusFailed
		if found, ok, rErr := h.svc.MintTokenReceipt(ctx, txHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 4); rErr != nil || !found || ok {
			t.Fatalf("MintTokenReceipt reverted: got (%v, %v, %v)", found, ok, rErr)
		}

		// MintTokenReceipt: matching Transfer(0x0 -> investor, 4) succeeds
		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, common.Address{}, h.investorAddr, big.NewInt(4)),
		}
		if found, ok, rErr := h.svc.MintTokenReceipt(ctx, txHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 4); rErr != nil || !found || !ok {
			t.Fatalf("MintTokenReceipt valid: got (%v, %v, %v)", found, ok, rErr)
		}

		// ReconcileNonIdempotentTx while tx is still known in mempool -> cannot clear
		h.node.hideReceipt = true
		nonceCopy := recordedNonce
		cannotMine, err := h.svc.ReconcileNonIdempotentTx(ctx, txHash, &nonceCopy, recordedRaw)
		if err != nil || cannotMine {
			t.Fatalf("ReconcileNonIdempotentTx while known: (%v, %v), want (false, nil)", cannotMine, err)
		}

		// Evicted from mempool, nonce not yet consumed -> re-broadcasts rawTx and keeps hash
		h.node.txLookupRaw = nil
		h.node.txCountSet = true
		h.node.txCount = recordedNonce
		cannotMine, err = h.svc.ReconcileNonIdempotentTx(ctx, txHash, &nonceCopy, recordedRaw)
		if err != nil || cannotMine {
			t.Fatalf("ReconcileNonIdempotentTx rebroadcast: (%v, %v), want (false, nil)", cannotMine, err)
		}
		if len(h.node.txLookupRaw) == 0 {
			t.Fatal("expected ReconcileNonIdempotentTx to re-broadcast stored raw transaction")
		}

		// Evicted from mempool AND confirmed signer nonce strictly exceeds recordedNonce -> safe to clear
		h.node.txLookupRaw = nil
		h.node.txCount = recordedNonce + 1
		cannotMine, err = h.svc.ReconcileNonIdempotentTx(ctx, txHash, &nonceCopy, recordedRaw)
		if err != nil || !cannotMine {
			t.Fatalf("ReconcileNonIdempotentTx superseded nonce: (%v, %v), want (true, nil)", cannotMine, err)
		}

		// Legacy row without recorded nonce -> never claims superseded
		cannotMine, err = h.svc.ReconcileNonIdempotentTx(ctx, txHash, nil, nil)
		if err != nil || cannotMine {
			t.Fatalf("ReconcileNonIdempotentTx nil nonce: (%v, %v), want (false, nil)", cannotMine, err)
		}
	})

	t.Run("Non-idempotent send keeps hash on ambiguous RPC failure and confirmation depth handles reorgs", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.node.sendTxErr = &dvpRPCErrorSpec{Code: -32000, Message: "upstream gateway timeout"}
		h.node.txLookupRaw = nil

		// Even when eth_getTransactionByHash returns nil right after send failure,
		// non-idempotent burn/mint must return sent=true so callers retain the hash.
		burnHash, sent, err := h.svc.SendBurnSharesWithRawTx(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 2, func(string, uint64, []byte) error {
			return nil
		})
		if err == nil || !sent || burnHash == "" {
			t.Fatalf("SendBurnSharesWithRawTx ambiguous failure: hash=%q sent=%v err=%v", burnHash, sent, err)
		}

		mintHash, sent, err := h.svc.SendMintSharesWithRawTx(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 2, func(string, uint64, []byte) error {
			return nil
		})
		if err == nil || !sent || mintHash == "" {
			t.Fatalf("SendMintSharesWithRawTx ambiguous failure: hash=%q sent=%v err=%v", mintHash, sent, err)
		}

		// Confirmation depth check: ETH_CONFIRMATIONS=3 at block 16 requires head >= 18
		h.node.sendTxErr = nil
		validHash, _, err := h.svc.SendMintSharesWithRawTx(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 2, func(string, uint64, []byte) error {
			return nil
		})
		if err != nil {
			t.Fatalf("SendMintSharesWithRawTx valid: %v", err)
		}
		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, common.Address{}, h.investorAddr, big.NewInt(2)),
		}

		t.Setenv("ETH_CONFIRMATIONS", "3")
		t.Setenv("ETH_TX_WAIT", "80ms")
		h.node.blockNumber = 17 // latest=17 < 16+3=19 confirmations
		found, ok, err := h.svc.MintTokenReceipt(ctx, validHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 2)
		if err != nil || found || ok {
			t.Fatalf("under-confirmed MintTokenReceipt: got (%v, %v, %v), want (false, false, nil)", found, ok, err)
		}

		h.node.blockNumber = 20 // >= 16+3, but shallow reorg re-mined tx in block 19 (< 19+3=22)
		h.node.reorgReceiptHash = true
		found, ok, err = h.svc.MintTokenReceipt(ctx, validHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 2)
		if err != nil || found || ok {
			t.Fatalf("reorged MintTokenReceipt: got (%v, %v, %v), want (false, false, nil)", found, ok, err)
		}

		h.node.reorgReceiptHash = false
		found, ok, err = h.svc.MintTokenReceipt(ctx, validHash, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 2)
		if err != nil || !found || !ok {
			t.Fatalf("confirmed canonical MintTokenReceipt: got (%v, %v, %v), want (true, true, nil)", found, ok, err)
		}
	})

	t.Run("multi-window outcome pagination EmergencyReclaimed fallback ReconcileNonIdempotentTx and pause diagnosis", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		t.Setenv("ETH_CONFIRMATIONS", "2")

		const orderRef = "ISS-2026-PAGINATED"
		orderKey, err := utils.OrderKeyFromReference(orderRef)
		if err != nil {
			t.Fatal(err)
		}

		// Multi-window Settled scan across > 2000 blocks: head=4502, confirmed=4500, event at block 1800 (second window).
		settledTx := common.HexToHash("0x9191919191919191919191919191919191919191919191919191919191919191")
		settledLog := dvpMakeSettledLog(t, h.escrowAddr, orderKey, h.secTokenAddr, big.NewInt(5), big.NewInt(5_000_000), big.NewInt(0))
		settledLog.TxHash = settledTx
		settledLog.BlockNumber = 1800
		settledLog.Index = 4

		h.node.blockNumber = 4502
		h.node.filterLogsByRange = true
		h.node.depositState = 2
		h.node.filterLogs = []types.Log{settledLog}

		confSt, _, exists, foundHash, foundIdx, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil || confSt != 2 || !exists || foundHash != settledTx.Hex() || foundIdx == nil || *foundIdx != 4 {
			t.Fatalf("multi-window settled got (%d, %v, %q, %v, %v)", confSt, exists, foundHash, foundIdx, err)
		}

		// EmergencyReclaimed fallback when status == 3 and EmergencyReclaimed sits at a later block/index than Refunded.
		escrowABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
		if err != nil {
			t.Fatal(err)
		}
		emgEv := escrowABI.Events["EmergencyReclaimed"]
		emgData, err := emgEv.Inputs.NonIndexed().Pack(big.NewInt(5_000_000))
		if err != nil {
			t.Fatal(err)
		}
		emgTx := common.HexToHash("0x9292929292929292929292929292929292929292929292929292929292929292")
		emgLog := types.Log{
			Address:     h.escrowAddr,
			Topics:      []common.Hash{emgEv.ID, common.BytesToHash(orderKey[:]), common.BytesToHash(h.investorAddr.Bytes())},
			Data:        emgData,
			TxHash:      emgTx,
			BlockNumber: 4100,
			Index:       7,
		}
		refLog := dvpMakeRefundedLog(t, h.escrowAddr, orderKey, h.investorAddr, big.NewInt(5_000_000))
		refLog.TxHash = common.HexToHash("0x9393939393939393939393939393939393939393939393939393939393939393")
		refLog.BlockNumber = 4100
		refLog.Index = 2

		h.node.depositState = 3
		h.node.filterLogs = []types.Log{refLog, emgLog}
		confSt, _, exists, foundHash, foundIdx, err = h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil || confSt != 3 || !exists || foundHash != emgTx.Hex() || foundIdx == nil || *foundIdx != 7 {
			t.Fatalf("emergency reclaim scan got (%d, %v, %q, %v, %v)", confSt, exists, foundHash, foundIdx, err)
		}

		// Empty logs across entire lookback returns empty hash without error.
		h.node.filterLogs = nil
		confSt, _, exists, foundHash, foundIdx, err = h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil || confSt != 3 || !exists || foundHash != "" || foundIdx != nil {
			t.Fatalf("empty outcome scan got (%d, %v, %q, %v, %v)", confSt, exists, foundHash, foundIdx, err)
		}

		// DiagnoseFailedSettle detects paused escrow contract.
		h.node.depositState = 1
		h.node.escrowPaused = true
		defRev, diagReason := h.svc.DiagnoseFailedSettle(ctx, orderRef)
		if defRev || diagReason == "" {
			t.Fatalf("DiagnoseFailedSettle(paused) = (%v, %q), want (false, non-empty)", defRev, diagReason)
		}
		h.node.escrowPaused = false

		// ReconcileNonIdempotentTx: invalid hash, mined receipt at advanced nonce, and rawTx re-broadcast.
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, "invalid-hash", nil, nil); err == nil {
			t.Fatal("expected error for invalid tx hash")
		}

		privKey, err := crypto.HexToECDSA(dvpTestOperatorPrivKeyHex)
		if err != nil {
			t.Fatal(err)
		}
		signedTx, err := types.SignNewTx(privKey, types.LatestSignerForChainID(big.NewInt(31337)), &types.DynamicFeeTx{
			ChainID:   big.NewInt(31337),
			Nonce:     5,
			GasTipCap: big.NewInt(1_000_000_000),
			GasFeeCap: big.NewInt(2_000_000_000),
			Gas:       21_000,
			To:        &h.investorAddr,
			Value:     big.NewInt(0),
		})
		if err != nil {
			t.Fatal(err)
		}
		rawBytes, err := signedTx.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}

		// Advanced confirmed nonce (8 > 5) with no receipt -> excluded=true.
		txNonce := uint64(5)
		h.node.txCountSet = true
		h.node.txCount = 8
		h.node.hideReceipt = true
		h.node.txLookupRaw = nil
		excl, err := h.svc.ReconcileNonIdempotentTx(ctx, signedTx.Hash().Hex(), &txNonce, rawBytes)
		if err != nil || !excl {
			t.Fatalf("ReconcileNonIdempotentTx(excluded) = (%v, %v), want (true, nil)", excl, err)
		}

		// Advanced confirmed nonce (8 > 5) where receipt actually exists -> excluded=false.
		h.node.hideReceipt = false
		excl, err = h.svc.ReconcileNonIdempotentTx(ctx, signedTx.Hash().Hex(), &txNonce, rawBytes)
		if err != nil || excl {
			t.Fatalf("ReconcileNonIdempotentTx(mined) = (%v, %v), want (false, nil)", excl, err)
		}

		// Nonce not yet consumed (3 <= 5) and unknown to node -> re-broadcasts rawBytes cleanly.
		h.node.txCount = 3
		h.node.hideReceipt = true
		h.node.txLookupRaw = nil
		excl, err = h.svc.ReconcileNonIdempotentTx(ctx, signedTx.Hash().Hex(), &txNonce, rawBytes)
		if err != nil || excl || len(h.node.txLookupRaw) == 0 {
			t.Fatalf("ReconcileNonIdempotentTx(rebroadcast) = (%v, %v), rawLen=%d", excl, err, len(h.node.txLookupRaw))
		}

		// Corrupt raw bytes and mismatched hash surface explicit errors when unknown to node.
		h.node.txLookupRaw = nil
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, signedTx.Hash().Hex(), &txNonce, []byte{0xff, 0x00}); err == nil {
			t.Fatal("expected decode error for corrupt raw transaction")
		}
		otherHash := common.HexToHash("0x9494949494949494949494949494949494949494949494949494949494949494")
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, otherHash.Hex(), &txNonce, rawBytes); err == nil {
			t.Fatal("expected hash mismatch error for raw transaction")
		}
	})

	t.Run("confirmation wait polling shallow reorg recovery evicted reorg and failed settle diagnostics", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		const orderRef = "ISS-2026-CONF-WAIT"

		if !IsDefinitiveChainRevert(errors.New("execution reverted: 0x08c379a0")) {
			t.Fatal("expected Error(string) selector to be definitive")
		}
		if IsDefinitiveChainRevert(errors.New("execution reverted: 0xd93c0665")) {
			t.Fatal("expected EnforcedPause selector not to be treated as definitive revert")
		}

		// DiagnoseFailedSettle covers paused security token, non-active deposit status, and definitive eth_call revert.
		h.node.depositState = 1
		h.node.depositToken = h.secTokenAddr
		h.node.secTokenPaused = true
		if defRev, reason := h.svc.DiagnoseFailedSettle(ctx, orderRef); defRev || reason != "security token is paused" {
			t.Fatalf("DiagnoseFailedSettle(secTokenPaused) = (%v, %q), want (false, security token is paused)", defRev, reason)
		}
		h.node.secTokenPaused = false

		h.node.depositState = 2
		if defRev, reason := h.svc.DiagnoseFailedSettle(ctx, orderRef); defRev || reason == "" {
			t.Fatalf("DiagnoseFailedSettle(status=2) = (%v, %q), want (false, non-empty)", defRev, reason)
		}

		h.node.depositState = 1
		h.node.settleCallErr = &dvpRPCErrorSpec{
			Code:    3,
			Message: "execution reverted: Identity is not verified.",
			Data:    "0x08c379a0",
		}
		if defRev, reason := h.svc.DiagnoseFailedSettle(ctx, orderRef); !defRev || reason == "" {
			t.Fatalf("DiagnoseFailedSettle(revert) = (%v, %q), want (true, non-empty)", defRev, reason)
		}
		h.node.settleCallErr = nil

		// Multi-tick confirmation wait: receipt mined at block 16, ETH_CONFIRMATIONS=2, head advances across ticks.
		t.Setenv("ETH_CONFIRMATIONS", "2")
		t.Setenv("ETH_TX_WAIT", "4s")
		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, common.Address{}, h.investorAddr, big.NewInt(1)),
		}
		h.node.blockNumber = 16
		h.node.autoAdvanceHead = true
		mintHash, sent, err := h.svc.SendMintSharesWithRawTx(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 1, func(string, uint64, []byte) error {
			return nil
		})
		if err != nil || !sent || mintHash == "" {
			t.Fatalf("SendMintSharesWithRawTx(autoAdvanceHead) = (%q, %v, %v)", mintHash, sent, err)
		}

		// Shallow reorg during confirmation wait: receipt disappears once, tx is still known in mempool, re-mines and confirms.
		privKey, err := crypto.HexToECDSA(dvpTestOperatorPrivKeyHex)
		if err != nil {
			t.Fatal(err)
		}
		txObj, err := types.SignNewTx(privKey, types.LatestSignerForChainID(big.NewInt(31337)), &types.DynamicFeeTx{
			ChainID:   big.NewInt(31337),
			Nonce:     99,
			GasTipCap: big.NewInt(1_000_000_000),
			GasFeeCap: big.NewInt(2_000_000_000),
			Gas:       21_000,
			To:        &h.investorAddr,
			Value:     big.NewInt(0),
		})
		if err != nil {
			t.Fatal(err)
		}
		rawReorgTx, err := txObj.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		h.node.txLookupRaw = rawReorgTx
		h.node.blockNumber = 16
		h.node.receiptNotFoundOnce = true
		rcptReorg, ok, err := dvpWaitConfirmations(ctx, &types.Receipt{
			TxHash:      txObj.Hash(),
			BlockNumber: big.NewInt(16),
			Status:      types.ReceiptStatusSuccessful,
		})
		if err != nil || !ok || rcptReorg == nil {
			t.Fatalf("dvpWaitConfirmations(shallow reorg) = (%v, %v, %v), want non-nil true nil", rcptReorg, ok, err)
		}

		// Evicted reorg during confirmation wait: receipt disappears and TransactionByHash is also NotFound.
		h.node.autoAdvanceHead = false
		h.node.blockNumber = 20
		h.node.hideReceipt = true
		h.node.txLookupRaw = nil
		rcptEvicted, ok, err := dvpWaitConfirmations(ctx, &types.Receipt{
			TxHash:      txObj.Hash(),
			BlockNumber: big.NewInt(16),
			Status:      types.ReceiptStatusSuccessful,
		})
		if err != nil || ok || rcptEvicted != nil {
			t.Fatalf("dvpWaitConfirmations(evicted reorg) = (%v, %v, %v), want (nil, false, nil)", rcptEvicted, ok, err)
		}
	})

	t.Run("InspectConfirmedEscrowDeposit, ReconcileNonIdempotentTx, IsTransactionKnown, MintReceipt and CompareTotalSupply edge cases", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		orderRef := "ORD-EDGE-99"
		orderKey, err := utils.OrderKeyFromReference(orderRef)
		if err != nil {
			t.Fatal(err)
		}

		// DiagnoseFailedSettle when escrow itself is paused.
		h.node.escrowPaused = true
		if defRev, reason := h.svc.DiagnoseFailedSettle(ctx, orderRef); defRev || reason != "escrow contract is paused" {
			t.Fatalf("DiagnoseFailedSettle(escrowPaused) = (%v, %q), want (false, escrow contract is paused)", defRev, reason)
		}
		h.node.escrowPaused = false

		// InspectConfirmedEscrowDeposit validation & unconfigured branches.
		if _, _, _, _, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, "   "); err == nil {
			t.Fatal("expected error for blank orderRef")
		}
		savedEth := globals.EthClient
		globals.EthClient = nil
		if cs, ls, ex, _, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef); err != nil || cs != 0 || ls != 0 || ex {
			t.Fatalf("InspectConfirmedEscrowDeposit(nil EthClient) = (%d, %d, %v, %v)", cs, ls, ex, err)
		}
		if _, err := h.svc.IsTransactionKnown(ctx, txHashSample()); err == nil {
			t.Fatal("expected IsTransactionKnown error when EthClient is nil")
		}
		var nonceZero uint64
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, txHashSample(), &nonceZero, nil); err == nil {
			t.Fatal("expected ReconcileNonIdempotentTx error when EthClient is nil")
		}
		if _, err := h.svc.CompareTotalSupply(ctx, h.secTokenAddr.Hex(), 1); err == nil {
			t.Fatal("expected CompareTotalSupply error when EthClient is nil")
		}
		globals.EthClient = savedEth

		savedRoleFn := dvpLookupContractRole
		dvpLookupContractRole = func(context.Context, string) (server.ContractDetails, error) {
			return server.ContractDetails{}, errors.New("role db down")
		}
		if _, _, _, _, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef); err == nil {
			t.Fatal("expected InspectConfirmedEscrowDeposit role error")
		}
		dvpLookupContractRole = func(context.Context, string) (server.ContractDetails, error) {
			return server.ContractDetails{Address: "not-hex"}, nil
		}
		if _, _, ex, _, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef); err != nil || ex {
			t.Fatalf("InspectConfirmedEscrowDeposit(non-hex) = (%v, %v)", ex, err)
		}
		dvpLookupContractRole = func(context.Context, string) (server.ContractDetails, error) {
			return server.ContractDetails{Address: (common.Address{}).Hex()}, nil
		}
		if _, _, ex, _, _, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef); err != nil || ex {
			t.Fatalf("InspectConfirmedEscrowDeposit(zero) = (%v, %v)", ex, err)
		}
		dvpLookupContractRole = savedRoleFn

		// InspectConfirmedEscrowDeposit confirmedStatus == 2 (Settled) and == 3 (Refunded) scanning filterLogs.
		escrowABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
		if err != nil {
			t.Fatal(err)
		}
		settledData, err := escrowABI.Events["Settled"].Inputs.NonIndexed().Pack(big.NewInt(2), big.NewInt(200), big.NewInt(5))
		if err != nil {
			t.Fatal(err)
		}
		settledTxHash := common.HexToHash("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
		h.node.filterLogs = []types.Log{
			{
				Address:     h.escrowAddr,
				Topics:      []common.Hash{escrowABI.Events["Settled"].ID, common.BytesToHash(orderKey[:]), common.BytesToHash(h.investorAddr.Bytes())},
				Data:        settledData,
				BlockNumber: 15,
				TxHash:      settledTxHash,
				Index:       3,
			},
		}
		st2 := uint8(2)
		h.node.depositState = 2
		h.node.confirmedDepositState = &st2
		h.node.blockNumber = 20
		t.Setenv("ETH_CONFIRMATIONS", "2")
		cs, ls, ex, evTx, evIdx, err := h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil || cs != 2 || ls != 2 || !ex || evTx != settledTxHash.Hex() || evIdx == nil || *evIdx != 3 {
			t.Fatalf("InspectConfirmedEscrowDeposit(Settled) = (%d, %d, %v, %q, %v, %v)", cs, ls, ex, evTx, evIdx, err)
		}

		refundedData, err := escrowABI.Events["Refunded"].Inputs.NonIndexed().Pack(big.NewInt(205))
		if err != nil {
			t.Fatal(err)
		}
		refundTxHash := common.HexToHash("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
		h.node.filterLogs = []types.Log{
			{
				Address:     h.escrowAddr,
				Topics:      []common.Hash{escrowABI.Events["Refunded"].ID, common.BytesToHash(orderKey[:]), common.BytesToHash(h.investorAddr.Bytes())},
				Data:        refundedData,
				BlockNumber: 15,
				TxHash:      refundTxHash,
				Index:       1,
			},
		}
		st3 := uint8(3)
		h.node.depositState = 3
		h.node.confirmedDepositState = &st3
		cs, _, ex, evTx, evIdx, err = h.svc.InspectConfirmedEscrowDeposit(ctx, orderRef)
		if err != nil || cs != 3 || !ex || evTx != refundTxHash.Hex() || evIdx == nil || *evIdx != 1 {
			t.Fatalf("InspectConfirmedEscrowDeposit(Refunded) = (%d, %v, %q, %v, %v)", cs, ex, evTx, evIdx, err)
		}
		h.node.confirmedDepositState = nil
		t.Setenv("ETH_CONFIRMATIONS", "0")

		// IsTransactionKnown & ReconcileNonIdempotentTx branches.
		if _, err := h.svc.IsTransactionKnown(ctx, "not-a-hash"); err == nil {
			t.Fatal("expected IsTransactionKnown parse error")
		}
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, "not-a-hash", nil, nil); err == nil {
			t.Fatal("expected ReconcileNonIdempotentTx parse error")
		}
		h.node.txLookupRaw = nil
		known, err := h.svc.IsTransactionKnown(ctx, txHashSample())
		if err != nil || known {
			t.Fatalf("IsTransactionKnown(NotFound) = (%v, %v), want (false, nil)", known, err)
		}

		// Nonce superseded at confirmed depth while receipt is missing -> replaced=true.
		h.node.txCountSet = true
		h.node.txCount = 5
		h.node.hideReceipt = true
		nonceTwo := uint64(2)
		replaced, err := h.svc.ReconcileNonIdempotentTx(ctx, txHashSample(), &nonceTwo, nil)
		if err != nil || !replaced {
			t.Fatalf("ReconcileNonIdempotentTx(nonce superseded) = (%v, %v), want (true, nil)", replaced, err)
		}

		// Nonce advanced BECAUSE the transaction itself mined -> replaced=false.
		h.node.hideReceipt = false
		replaced, err = h.svc.ReconcileNonIdempotentTx(ctx, txHashSample(), &nonceTwo, nil)
		if err != nil || replaced {
			t.Fatalf("ReconcileNonIdempotentTx(already mined) = (%v, %v), want (false, nil)", replaced, err)
		}

		// Re-broadcast rawTx edge cases: corrupt bytes, mismatched hash, already-known error, and fatal send error.
		h.node.txCount = 0
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, txHashSample(), &nonceTwo, []byte{0x01, 0x02}); err == nil {
			t.Fatal("expected decode error for corrupt rawTx")
		}
		privKey, err := crypto.HexToECDSA(dvpTestOperatorPrivKeyHex)
		if err != nil {
			t.Fatal(err)
		}
		signedTx, err := types.SignNewTx(privKey, types.LatestSignerForChainID(big.NewInt(31337)), &types.DynamicFeeTx{
			ChainID:   big.NewInt(31337),
			Nonce:     2,
			GasTipCap: big.NewInt(1_000_000_000),
			GasFeeCap: big.NewInt(2_000_000_000),
			Gas:       21_000,
			To:        &h.investorAddr,
			Value:     big.NewInt(0),
		})
		if err != nil {
			t.Fatal(err)
		}
		rawBytes, err := signedTx.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, txHashSample(), &nonceTwo, rawBytes); err == nil {
			t.Fatal("expected hash mismatch error")
		}
		h.node.sendTxErr = &dvpRPCErrorSpec{Code: -32000, Message: "already known"}
		if rep, err := h.svc.ReconcileNonIdempotentTx(ctx, signedTx.Hash().Hex(), &nonceTwo, rawBytes); err != nil || rep {
			t.Fatalf("ReconcileNonIdempotentTx(already known) = (%v, %v), want (false, nil)", rep, err)
		}
		h.node.sendTxErr = &dvpRPCErrorSpec{Code: -32000, Message: "insufficient funds"}
		if _, err := h.svc.ReconcileNonIdempotentTx(ctx, signedTx.Hash().Hex(), &nonceTwo, rawBytes); err == nil {
			t.Fatal("expected fatal rebroadcast error")
		}
		h.node.sendTxErr = nil
		h.node.txLookupRaw = rawBytes
		if known, err := h.svc.IsTransactionKnown(ctx, signedTx.Hash().Hex()); err != nil || !known {
			t.Fatalf("IsTransactionKnown(known) = (%v, %v), want (true, nil)", known, err)
		}

		// CompareTotalSupply and MintReceipt branches (mint.go).
		if _, err := h.svc.CompareTotalSupply(ctx, "invalid-addr", 5); err == nil {
			t.Fatal("expected CompareTotalSupply invalid address error")
		}
		h.node.secTokenSupply = big.NewInt(5)
		if cmp, err := h.svc.CompareTotalSupply(ctx, h.secTokenAddr.Hex(), 5); err != nil || cmp != 0 {
			t.Fatalf("CompareTotalSupply(equal) = (%d, %v), want (0, nil)", cmp, err)
		}
		if cmp, err := h.svc.CompareTotalSupply(ctx, h.secTokenAddr.Hex(), 10); err != nil || cmp != -1 {
			t.Fatalf("CompareTotalSupply(below) = (%d, %v), want (-1, nil)", cmp, err)
		}

		// MintReceipt: reverted, missing Transfer log, and valid Transfer log.
		h.node.receiptStatus = types.ReceiptStatusFailed
		if found, ok, err := h.svc.MintReceipt(ctx, signedTx.Hash().Hex(), h.investorAddr.Hex(), 3); err != nil || !found || ok {
			t.Fatalf("MintReceipt(reverted) = (%v, %v, %v), want (true, false, nil)", found, ok, err)
		}
		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = nil
		if found, ok, err := h.svc.MintReceipt(ctx, signedTx.Hash().Hex(), h.investorAddr.Hex(), 3); err != nil || !found || ok {
			t.Fatalf("MintReceipt(no logs) = (%v, %v, %v), want (true, false, nil)", found, ok, err)
		}
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, common.Address{}, h.investorAddr, big.NewInt(3)),
		}
		if found, ok, err := h.svc.MintReceipt(ctx, signedTx.Hash().Hex(), h.investorAddr.Hex(), 3); err != nil || !found || !ok {
			t.Fatalf("MintReceipt(valid) = (%v, %v, %v), want (true, true, nil)", found, ok, err)
		}

		// SettleReceipt and RefundReceipt reverted status=0 paths.
		h.node.receiptStatus = types.ReceiptStatusFailed
		if found, ok, err := h.svc.SettleReceipt(ctx, signedTx.Hash().Hex(), orderRef, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err != nil || !found || ok {
			t.Fatalf("SettleReceipt(reverted) = (%v, %v, %v), want (true, false, nil)", found, ok, err)
		}
		if found, ok, err := h.svc.RefundReceipt(ctx, signedTx.Hash().Hex(), orderRef, h.investorAddr.Hex()); err != nil || !found || ok {
			t.Fatalf("RefundReceipt(reverted) = (%v, %v, %v), want (true, false, nil)", found, ok, err)
		}

		// MintTokenReceipt, SendBurnShares, and BurnReceipt validation + receipt verification branches.
		if _, _, err := h.svc.MintTokenReceipt(ctx, "invalid-hash", h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected MintTokenReceipt invalid hash error")
		}
		if _, _, err := h.svc.MintTokenReceipt(ctx, signedTx.Hash().Hex(), "bad-token", h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected MintTokenReceipt invalid target error")
		}
		if _, _, err := h.svc.BurnReceipt(ctx, "invalid-hash", h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected BurnReceipt invalid hash error")
		}
		if _, _, err := h.svc.BurnReceipt(ctx, signedTx.Hash().Hex(), "bad-token", h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected BurnReceipt invalid target error")
		}
		if _, _, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, nil); err == nil {
			t.Fatal("expected SendBurnShares nil callback error")
		}
		if _, _, err := h.svc.SendBurnSharesWithRawTx(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, nil); err == nil {
			t.Fatal("expected SendBurnSharesWithRawTx nil callback error")
		}

		savedEth2 := globals.EthClient
		globals.EthClient = nil
		if _, _, err := h.svc.MintTokenReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected MintTokenReceipt nil EthClient error")
		}
		if _, _, err := h.svc.BurnReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err == nil {
			t.Fatal("expected BurnReceipt nil EthClient error")
		}
		if _, _, err := h.svc.SendBurnSharesWithRawTx(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(string, uint64, []byte) error { return nil }); err == nil {
			t.Fatal("expected SendBurnSharesWithRawTx nil EthClient error")
		}
		globals.EthClient = savedEth2

		var recordedBurnHash string
		burnHash, burnSent, err := h.svc.SendBurnShares(ctx, h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3, func(txHash string) error {
			recordedBurnHash = txHash
			return nil
		})
		if err != nil || !burnSent || burnHash == "" || burnHash != recordedBurnHash {
			t.Fatalf("SendBurnShares = (%q, %v, %v), recorded=%q", burnHash, burnSent, err, recordedBurnHash)
		}

		// MintTokenReceipt & BurnReceipt reverted, missing Transfer log, and valid Transfer log.
		h.node.receiptStatus = types.ReceiptStatusFailed
		if found, ok, err := h.svc.MintTokenReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err != nil || !found || ok {
			t.Fatalf("MintTokenReceipt(reverted) = (%v, %v, %v), want (true, false, nil)", found, ok, err)
		}
		if found, ok, err := h.svc.BurnReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err != nil || !found || ok {
			t.Fatalf("BurnReceipt(reverted) = (%v, %v, %v), want (true, false, nil)", found, ok, err)
		}

		h.node.receiptStatus = types.ReceiptStatusSuccessful
		h.node.receiptLogs = nil
		if _, _, err := h.svc.MintTokenReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); !errors.Is(err, ErrUnexpectedReceipt) {
			t.Fatalf("MintTokenReceipt(no logs) err = %v, want ErrUnexpectedReceipt", err)
		}
		if _, _, err := h.svc.BurnReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); !errors.Is(err, ErrUnexpectedReceipt) {
			t.Fatalf("BurnReceipt(no logs) err = %v, want ErrUnexpectedReceipt", err)
		}

		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, common.Address{}, h.investorAddr, big.NewInt(3)),
		}
		if found, ok, err := h.svc.MintTokenReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err != nil || !found || !ok {
			t.Fatalf("MintTokenReceipt(valid) = (%v, %v, %v), want (true, true, nil)", found, ok, err)
		}

		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, h.investorAddr, common.Address{}, big.NewInt(3)),
		}
		if found, ok, err := h.svc.BurnReceipt(ctx, signedTx.Hash().Hex(), h.secTokenAddr.Hex(), h.investorAddr.Hex(), 3); err != nil || !found || !ok {
			t.Fatalf("BurnReceipt(valid) = (%v, %v, %v), want (true, true, nil)", found, ok, err)
		}

		// MintReceipt additional log filtering branches (unrelated token sql.ErrNoRows + non-zero sender).
		otherToken := common.HexToAddress("0x8888888888888888888888888888888888888888")
		h.node.receiptLogs = []types.Log{
			dvpMakeTransferLog(t, h.secTokenAddr, h.investorAddr, h.investorAddr, big.NewInt(3)),
			dvpMakeTransferLog(t, otherToken, common.Address{}, h.investorAddr, big.NewInt(3)),
		}
		if found, ok, err := h.svc.MintReceipt(ctx, signedTx.Hash().Hex(), h.investorAddr.Hex(), 3); err != nil || !found || ok {
			t.Fatalf("MintReceipt(non-matching logs) = (%v, %v, %v), want (true, false, nil)", found, ok, err)
		}

		// dvpWaitConfirmations guard & RPC failure branches.
		if rec, conf, err := dvpWaitConfirmations(ctx, nil); err != nil || !conf || rec != nil {
			t.Fatalf("dvpWaitConfirmations(nil) = (%v, %v, %v), want (nil, true, nil)", rec, conf, err)
		}
		sampleReceipt := &types.Receipt{TxHash: signedTx.Hash(), BlockNumber: big.NewInt(10), Status: types.ReceiptStatusSuccessful}
		t.Setenv("ETH_CONFIRMATIONS", "2")
		h.node.failChainID = true
		if _, _, err := dvpWaitConfirmations(ctx, sampleReceipt); err == nil {
			t.Fatal("expected dvpWaitConfirmations error when ChainID fails")
		}
		h.node.failChainID = false
		h.node.failBlockNumber = true
		if _, _, err := dvpWaitConfirmations(ctx, sampleReceipt); err == nil {
			t.Fatal("expected dvpWaitConfirmations error when BlockNumber fails")
		}
		h.node.failBlockNumber = false
		canceledCtx, cancelFn := context.WithCancel(ctx)
		cancelFn()
		h.node.blockNumber = 10
		if _, conf, err := dvpWaitConfirmations(canceledCtx, sampleReceipt); err != nil || conf {
			t.Fatalf("dvpWaitConfirmations(canceled) = (%v, %v), want (false, nil)", conf, err)
		}
		t.Setenv("ETH_CONFIRMATIONS", "0")
	})
}

func txHashSample() string {
	return "0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
}
