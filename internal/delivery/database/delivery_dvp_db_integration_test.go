//go:build integration

package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/locks"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/TookenOrg/tooken-services/pkg/logger"
)

const deliveryDvpScratchDB = "tooken_it_delivery_dvp_db"

var dvpDelSeq atomic.Int64

func dvpDelNext() int64 {
	return dvpDelSeq.Add(1)
}

func dvpDelAddr(n int64) string {
	return fmt.Sprintf("0x%040x", n+3000)
}

func dvpDelHash(n int64) string {
	return fmt.Sprintf("0x%064x", n+3000)
}

type dvpDelEnv struct {
	db *sql.DB
}

func newDvpDeliveryEnv(t *testing.T) *dvpDelEnv {
	t.Helper()
	db := testenv.ScratchDatabase(t, deliveryDvpScratchDB)
	logger.Init(true)

	prev := globals.DB
	globals.DB = db
	t.Cleanup(func() { globals.DB = prev })

	return &dvpDelEnv{db: db}
}

type dvpDelOrderSpec struct {
	statusID        int
	shares          int
	paymentProvider string // "", "MANUAL", "ONCHAIN"
	refundReason    string
	refundTxHash    string
	deliveryTxHash  string
	kycStatus       string
	activeWallet    bool
	tokenized       bool
}

type dvpDelSeeded struct {
	orderID      int64
	orderRef     string
	userID       int
	adminID      int
	assetID      int
	wallet       string
	tokenAddress string
}

func (e *dvpDelEnv) seedOrder(t *testing.T, s dvpDelOrderSpec) dvpDelSeeded {
	t.Helper()
	seq := dvpDelNext()
	if s.shares <= 0 {
		s.shares = 10
	}
	if s.kycStatus == "" {
		s.kycStatus = "verified"
	}

	var adminID int
	if err := e.db.QueryRow(`
		INSERT INTO usr.users (full_name, email, password, role)
		VALUES ('Admin', $1, 'not-a-real-hash', 'ADMIN')
		RETURNING id`, fmt.Sprintf("admin-%d@delivery-dvp.local", seq),
	).Scan(&adminID); err != nil {
		t.Fatalf("insert admin: %v", err)
	}

	verifiedAt := "NULL"
	if s.kycStatus == "verified" {
		verifiedAt = "now() - interval '1 hour'"
	}
	var userID int
	if err := e.db.QueryRow(fmt.Sprintf(`
		INSERT INTO usr.users (full_name, email, password, kyc_status, kyc_verified_at)
		VALUES ('Investor', $1, 'not-a-real-hash', $2, %s)
		RETURNING id`, verifiedAt),
		fmt.Sprintf("investor-%d@delivery-dvp.local", seq), s.kycStatus,
	).Scan(&userID); err != nil {
		t.Fatalf("insert investor: %v", err)
	}

	wallet := dvpDelAddr(seq*10 + 1)
	if s.activeWallet {
		if _, err := e.db.Exec(`
			INSERT INTO blk.user_wallet (user_id, wallet_address, label, custody, is_active)
			VALUES ($1, $2, 'ext', 'external', true)`,
			userID, wallet,
		); err != nil {
			t.Fatalf("insert wallet: %v", err)
		}
	}

	var issuerID int
	if err := e.db.QueryRow(`
		INSERT INTO ass.issuer (name, legal_form, wallet_address)
		VALUES ($1, 'SAS', $2)
		RETURNING id`,
		fmt.Sprintf("Issuer %d", seq), dvpDelAddr(seq*10+2),
	).Scan(&issuerID); err != nil {
		t.Fatalf("insert issuer: %v", err)
	}

	var tokenID *int64
	tokenAddr := dvpDelAddr(seq*10 + 3)
	if s.tokenized {
		var tid int64
		if err := e.db.QueryRow(`
			INSERT INTO blk.token (symbol, token_name, salt, address, nb_decimal)
			VALUES ('TKN', $1, $2, $3, 0)
			RETURNING id`,
			fmt.Sprintf("Tooken Asset %d", seq),
			fmt.Sprintf("re-%d", seq),
			tokenAddr,
		).Scan(&tid); err != nil {
			t.Fatalf("insert token: %v", err)
		}
		tokenID = &tid
	}

	var assetID int
	if err := e.db.QueryRow(`
		INSERT INTO ass.real_estate (title, description, estate_type, issuer_id, status_id, token_id)
		SELECT $1, 'asset', min(id), $2, $3, $4 FROM ass.real_estate_type
		RETURNING id`,
		fmt.Sprintf("Villa %d", seq),
		issuerID,
		func() int {
			if s.tokenized {
				return 4
			}
			return 1
		}(),
		tokenID,
	).Scan(&assetID); err != nil {
		t.Fatalf("insert asset: %v", err)
	}

	if _, err := e.db.Exec(`
		INSERT INTO ass.real_estate_shares_config (real_estate_id, total_shares, price_per_share, currency_code)
		VALUES ($1, 500, 150.00, 'EUR')`, assetID,
	); err != nil {
		t.Fatalf("insert shares config: %v", err)
	}

	if s.statusID == int(server.IssuanceOrderStatusIdClosed) || s.statusID == int(server.IssuanceOrderStatusIdDelivered) {
		if s.deliveryTxHash == "" {
			s.deliveryTxHash = dvpDelHash(dvpDelNext())
		}
	}
	if (s.statusID == int(server.IssuanceOrderStatusIdRefundPending) || s.statusID == int(server.IssuanceOrderStatusIdRefunded)) && s.refundReason == "" {
		s.refundReason = "PLATFORM"
	}

	nullStr := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}

	orderRef := fmt.Sprintf("ISS-DEL-DVP-%d", seq)
	amount := fmt.Sprintf("%.2f", float64(s.shares)*150.00)
	var orderID int64
	if err := e.db.QueryRow(`
		INSERT INTO iss.issuance_orders (
			user_id, asset_id, quantity, status_id, order_reference,
			unit_price, currency_code, gross_amount, fee_amount, amount_due,
			delivery_tx_hash, refund_tx_hash, refund_reason
		)
		VALUES ($1, $2, $3, $4, $5, 150.00, 'EUR', $6, 0.00, $6, $7, $8, $9)
		RETURNING id`,
		userID, assetID, s.shares, s.statusID, orderRef, amount,
		nullStr(s.deliveryTxHash), nullStr(s.refundTxHash), nullStr(s.refundReason),
	).Scan(&orderID); err != nil {
		t.Fatalf("insert order: %v", err)
	}

	switch s.paymentProvider {
	case "MANUAL":
		if _, err := e.db.Exec(`
			INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, recorded_by_user_id)
			VALUES ($1, 'PAYMENT', 'MANUAL', $2, 'EUR', $3)`,
			orderID, amount, adminID,
		); err != nil {
			t.Fatalf("insert manual payment: %v", err)
		}
	case "ONCHAIN":
		if _, err := e.db.Exec(`
			INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, tx_hash)
			VALUES ($1, 'PAYMENT', 'ONCHAIN', $2, 'EUR', $3)`,
			orderID, amount, dvpDelHash(dvpDelNext()),
		); err != nil {
			t.Fatalf("insert onchain payment: %v", err)
		}
	}

	return dvpDelSeeded{
		orderID:      orderID,
		orderRef:     orderRef,
		userID:       userID,
		adminID:      adminID,
		assetID:      assetID,
		wallet:       wallet,
		tokenAddress: tokenAddr,
	}
}

func (e *dvpDelEnv) inspect(t *testing.T, orderID int64) (statusID int, delHash, refHash, refReason sql.NullString) {
	t.Helper()
	if err := e.db.QueryRow(`
		SELECT status_id, delivery_tx_hash, refund_tx_hash, refund_reason
		FROM iss.issuance_orders
		WHERE id = $1`, orderID,
	).Scan(&statusID, &delHash, &refHash, &refReason); err != nil {
		t.Fatalf("inspect order %d: %v", orderID, err)
	}
	return
}

func dvpDelCanceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestDeliveryDvpFlowAndEdgeCases(t *testing.T) {
	env := newDvpDeliveryEnv(t)
	ctx := context.Background()

	t.Run("ONCHAIN StartDelivery, RecordDeliveryTxHash, and CompleteDelivery end-to-end", func(t *testing.T) {
		ord := env.seedOrder(t, dvpDelOrderSpec{
			statusID:        int(server.IssuanceOrderStatusIdPaymentConfirmed),
			shares:          8,
			paymentProvider: "ONCHAIN",
			activeWallet:    true,
			tokenized:       true,
		})

		target, err := StartDelivery(ctx, ord.orderRef)
		if err != nil {
			t.Fatalf("StartDelivery: %v", err)
		}
		if target.PaymentProvider != "ONCHAIN" || target.OrderReference != ord.orderRef ||
			target.Wallet != ord.wallet || target.TokenAddress != ord.tokenAddress ||
			target.Shares != 8 || target.TotalShares != 500 {
			t.Fatalf("unexpected DeliveryTargetDTO: %+v", target)
		}

		settleHash := dvpDelHash(dvpDelNext())
		if err := RecordDeliveryTxHash(ctx, ord.orderID, settleHash); err != nil {
			t.Fatalf("RecordDeliveryTxHash: %v", err)
		}
		if err := RecordDeliveryTxHash(ctx, ord.orderID, dvpDelHash(dvpDelNext())); !errors.Is(err, ErrDeliveryAlreadyRecorded) {
			t.Fatalf("second RecordDeliveryTxHash = %v, want ErrDeliveryAlreadyRecorded", err)
		}

		if err := CompleteDelivery(ctx, ord.orderRef, dvpDelHash(dvpDelNext())); !errors.Is(err, ErrOrderNotDeliverable) {
			t.Fatalf("mismatched hash CompleteDelivery = %v, want ErrOrderNotDeliverable", err)
		}
		if err := CompleteDelivery(ctx, ord.orderRef, settleHash); err != nil {
			t.Fatalf("CompleteDelivery: %v", err)
		}

		st, delHash, _, _ := env.inspect(t, ord.orderID)
		if st != int(server.IssuanceOrderStatusIdClosed) || delHash.String != settleHash {
			t.Fatalf("completed order = (%d, %+v), want CLOSED with %s", st, delHash, settleHash)
		}
	})

	t.Run("FailDelivery clears unsent hash, keeps broadcast hash, and guards status/not-found", func(t *testing.T) {
		unsentHash := dvpDelHash(dvpDelNext())
		unsentOrd := env.seedOrder(t, dvpDelOrderSpec{
			statusID:        int(server.IssuanceOrderStatusIdDeliveryInProgress),
			paymentProvider: "ONCHAIN",
			deliveryTxHash:  unsentHash,
			activeWallet:    true,
			tokenized:       true,
		})
		otherHash := dvpDelHash(dvpDelNext())
		if err := FailDelivery(ctx, unsentOrd.orderRef, "stale attempt fail", &otherHash, false); !errors.Is(err, ErrOrderNotDeliverable) {
			t.Fatalf("FailDelivery with mismatched hash = %v, want ErrOrderNotDeliverable", err)
		}
		if err := FailDelivery(ctx, unsentOrd.orderRef, "rpc rejected send", &unsentHash, false); err != nil {
			t.Fatalf("FailDelivery(reachedNetwork=false): %v", err)
		}
		st, delHash, _, _ := env.inspect(t, unsentOrd.orderID)
		if st != int(server.IssuanceOrderStatusIdDeliveryFailed) || delHash.Valid {
			t.Fatalf("unsent failed state = (%d, %+v), want DELIVERY_FAILED with NULL hash", st, delHash)
		}

		// Calling FailDelivery again when already DELIVERY_FAILED returns ErrOrderNotDeliverable.
		if err := FailDelivery(ctx, unsentOrd.orderRef, "duplicate fail", nil, false); !errors.Is(err, ErrOrderNotDeliverable) {
			t.Fatalf("FailDelivery on DELIVERY_FAILED = %v, want ErrOrderNotDeliverable", err)
		}

		minedFailHash := dvpDelHash(dvpDelNext())
		minedOrd := env.seedOrder(t, dvpDelOrderSpec{
			statusID:        int(server.IssuanceOrderStatusIdDeliveryInProgress),
			paymentProvider: "ONCHAIN",
			deliveryTxHash:  minedFailHash,
			activeWallet:    true,
			tokenized:       true,
		})
		if err := FailDelivery(ctx, minedOrd.orderRef, "settle reverted on-chain", &minedFailHash, true); err != nil {
			t.Fatalf("FailDelivery(reachedNetwork=true): %v", err)
		}
		st, delHash, _, _ = env.inspect(t, minedOrd.orderID)
		if st != int(server.IssuanceOrderStatusIdDeliveryFailed) || delHash.String != minedFailHash {
			t.Fatalf("mined failed state = (%d, %+v), want DELIVERY_FAILED keeping %s", st, delHash, minedFailHash)
		}

		if _, err := StartDelivery(ctx, "ISS-MISSING"); !errors.Is(err, locks.ErrOrderNotFound) {
			t.Fatalf("StartDelivery missing = %v, want ErrOrderNotFound", err)
		}
		if err := FailDelivery(ctx, "ISS-MISSING", "err", nil, false); !errors.Is(err, locks.ErrOrderNotFound) {
			t.Fatalf("FailDelivery missing = %v, want ErrOrderNotFound", err)
		}
		if err := CompleteDelivery(ctx, "ISS-MISSING", dvpDelHash(dvpDelNext())); !errors.Is(err, locks.ErrOrderNotFound) {
			t.Fatalf("CompleteDelivery missing = %v, want ErrOrderNotFound", err)
		}
		if err := RecordDeliveryTxHash(dvpDelCanceledCtx(), minedOrd.orderID, dvpDelHash(dvpDelNext())); err == nil {
			t.Fatal("expected error from RecordDeliveryTxHash with canceled context")
		}
	})
}

func TestAutomaticEscrowRefundLifecycle(t *testing.T) {
	env := newDvpDeliveryEnv(t)
	ctx := context.Background()

	t.Run("full automatic escrow refund lifecycle: start, clear unsent hash, race claim, complete, and replay", func(t *testing.T) {
		ord := env.seedOrder(t, dvpDelOrderSpec{
			statusID:        int(server.IssuanceOrderStatusIdDeliveryFailed),
			shares:          6,
			paymentProvider: "ONCHAIN",
			activeWallet:    true,
			tokenized:       true,
		})

		// Empty refundReason defaults to PLATFORM.
		orderID, err := StartAutomaticEscrowRefund(ctx, ord.orderRef, "")
		if err != nil || orderID != ord.orderID {
			t.Fatalf("StartAutomaticEscrowRefund = (%d, %v), want (%d, nil)", orderID, err, ord.orderID)
		}
		st, _, refHash, refReason := env.inspect(t, ord.orderID)
		if st != int(server.IssuanceOrderStatusIdRefundPending) || refHash.Valid || refReason.String != "PLATFORM" {
			t.Fatalf("after start = (%d, %+v, %+v)", st, refHash, refReason)
		}

		// Calling StartAutomaticEscrowRefund while already REFUND_PENDING (and no hash yet) reuses the order idempotently.
		reusedID, err := StartAutomaticEscrowRefund(ctx, ord.orderRef, "PLATFORM")
		if err != nil || reusedID != ord.orderID {
			t.Fatalf("reused StartAutomaticEscrowRefund = (%d, %v)", reusedID, err)
		}

		// Claim hash, then clear unsent hash so retry can claim a fresh hash.
		unsentHash := dvpDelHash(dvpDelNext())
		if err := RecordRefundTxHash(ctx, ord.orderID, unsentHash); err != nil {
			t.Fatalf("RecordRefundTxHash(unsent): %v", err)
		}
		// Once refund_tx_hash is set, StartAutomaticEscrowRefund refuses to start another worker.
		if _, err := StartAutomaticEscrowRefund(ctx, ord.orderRef, "PLATFORM"); !errors.Is(err, ErrOrderNotRefundable) {
			t.Fatalf("StartAutomaticEscrowRefund with hash set = %v, want ErrOrderNotRefundable", err)
		}

		// A mismatched hash will not clear the active worker's refund_tx_hash.
		if err := ClearUnsentRefundTxHash(ctx, ord.orderID, dvpDelHash(dvpDelNext())); err != nil {
			t.Fatalf("ClearUnsentRefundTxHash(mismatch): %v", err)
		}
		if _, _, refHash, _ = env.inspect(t, ord.orderID); !refHash.Valid || refHash.String != unsentHash {
			t.Fatalf("expected refund_tx_hash preserved on mismatch, got %+v", refHash)
		}

		if err := ClearUnsentRefundTxHash(ctx, ord.orderID, unsentHash); err != nil {
			t.Fatalf("ClearUnsentRefundTxHash: %v", err)
		}
		if _, _, refHash, _ = env.inspect(t, ord.orderID); refHash.Valid {
			t.Fatalf("expected refund_tx_hash cleared, got %+v", refHash)
		}

		// Race two workers calling RecordRefundTxHash: exactly one wins, the other gets ErrRefundAlreadyRecorded.
		h1 := dvpDelHash(dvpDelNext())
		h2 := dvpDelHash(dvpDelNext())
		var wg sync.WaitGroup
		errs := make([]error, 2)
		hashes := []string{h1, h2}
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				errs[idx] = RecordRefundTxHash(ctx, ord.orderID, hashes[idx])
			}(i)
		}
		wg.Wait()

		var winningHash string
		switch {
		case errs[0] == nil && errors.Is(errs[1], ErrRefundAlreadyRecorded):
			winningHash = h1
		case errs[1] == nil && errors.Is(errs[0], ErrRefundAlreadyRecorded):
			winningHash = h2
		default:
			t.Fatalf("concurrent RecordRefundTxHash results = (%v, %v), want one nil and one ErrRefundAlreadyRecorded", errs[0], errs[1])
		}

		// Wrong hash is rejected by CompleteAutomaticEscrowRefund.
		if err := CompleteAutomaticEscrowRefund(ctx, ord.orderRef, dvpDelHash(dvpDelNext())); !errors.Is(err, ErrOrderNotRefundable) {
			t.Fatalf("CompleteAutomaticEscrowRefund wrong hash = %v, want ErrOrderNotRefundable", err)
		}

		// Matching hash records ONCHAIN REFUND payment, sets REFUNDED, and appends history.
		if err := CompleteAutomaticEscrowRefund(ctx, ord.orderRef, winningHash); err != nil {
			t.Fatalf("CompleteAutomaticEscrowRefund: %v", err)
		}
		st, _, refHash, refReason = env.inspect(t, ord.orderID)
		if st != int(server.IssuanceOrderStatusIdRefunded) || refHash.String != winningHash || refReason.String != "PLATFORM" {
			t.Fatalf("completed refund = (%d, %+v, %+v)", st, refHash, refReason)
		}

		var refundPayments int
		var refundAmount string
		if err := env.db.QueryRow(`
			SELECT count(*), COALESCE(max(amount)::text, '')
			FROM iss.issuance_order_payments
			WHERE order_id = $1 AND kind = 'REFUND' AND provider = 'ONCHAIN'`, ord.orderID,
		).Scan(&refundPayments, &refundAmount); err != nil {
			t.Fatalf("query refund payment: %v", err)
		}
		if refundPayments != 1 || refundAmount != "900.00" {
			t.Fatalf("refund payment = (%d, %s), want (1, 900.00)", refundPayments, refundAmount)
		}

		// Idempotent replay when already REFUNDED returns nil without writing another row.
		if err := CompleteAutomaticEscrowRefund(ctx, ord.orderRef, winningHash); err != nil {
			t.Fatalf("idempotent CompleteAutomaticEscrowRefund: %v", err)
		}
	})

	t.Run("preserves pre-existing RefundReason and rejects MANUAL or ineligible orders", func(t *testing.T) {
		investorReasonOrd := env.seedOrder(t, dvpDelOrderSpec{
			statusID:        int(server.IssuanceOrderStatusIdDeliveryFailed),
			paymentProvider: "ONCHAIN",
			refundReason:    "INVESTOR_REQUEST",
			activeWallet:    true,
			tokenized:       true,
		})
		if _, err := StartAutomaticEscrowRefund(ctx, investorReasonOrd.orderRef, "PLATFORM"); err != nil {
			t.Fatalf("StartAutomaticEscrowRefund preserving reason: %v", err)
		}
		_, _, _, refReason := env.inspect(t, investorReasonOrd.orderID)
		if refReason.String != "INVESTOR_REQUEST" {
			t.Fatalf("RefundReason = %q, want preserved INVESTOR_REQUEST", refReason.String)
		}

		manualOrd := env.seedOrder(t, dvpDelOrderSpec{
			statusID:        int(server.IssuanceOrderStatusIdDeliveryFailed),
			paymentProvider: "MANUAL",
			activeWallet:    true,
			tokenized:       true,
		})
		if _, err := StartAutomaticEscrowRefund(ctx, manualOrd.orderRef, "PLATFORM"); !errors.Is(err, ErrOrderNotRefundable) {
			t.Fatalf("MANUAL order StartAutomaticEscrowRefund = %v, want ErrOrderNotRefundable", err)
		}

		confirmedOrd := env.seedOrder(t, dvpDelOrderSpec{
			statusID:        int(server.IssuanceOrderStatusIdPaymentConfirmed),
			paymentProvider: "ONCHAIN",
			activeWallet:    true,
			tokenized:       true,
		})
		if _, err := StartAutomaticEscrowRefund(ctx, confirmedOrd.orderRef, "PLATFORM"); !errors.Is(err, ErrOrderNotRefundable) {
			t.Fatalf("PAYMENT_CONFIRMED StartAutomaticEscrowRefund = %v, want ErrOrderNotRefundable", err)
		}
		if err := CompleteAutomaticEscrowRefund(ctx, confirmedOrd.orderRef, dvpDelHash(dvpDelNext())); !errors.Is(err, ErrOrderNotRefundable) {
			t.Fatalf("PAYMENT_CONFIRMED CompleteAutomaticEscrowRefund = %v, want ErrOrderNotRefundable", err)
		}

		if _, err := StartAutomaticEscrowRefund(ctx, "ISS-MISSING", "PLATFORM"); !errors.Is(err, locks.ErrOrderNotFound) {
			t.Fatalf("missing StartAutomaticEscrowRefund = %v, want ErrOrderNotFound", err)
		}
		if err := CompleteAutomaticEscrowRefund(ctx, "ISS-MISSING", dvpDelHash(dvpDelNext())); !errors.Is(err, locks.ErrOrderNotFound) {
			t.Fatalf("missing CompleteAutomaticEscrowRefund = %v, want ErrOrderNotFound", err)
		}
		if err := RecordRefundTxHash(dvpDelCanceledCtx(), confirmedOrd.orderID, dvpDelHash(dvpDelNext())); err == nil {
			t.Fatal("expected error from RecordRefundTxHash with canceled context")
		}
		if err := ClearUnsentRefundTxHash(dvpDelCanceledCtx(), confirmedOrd.orderID, dvpDelHash(dvpDelNext())); err == nil {
			t.Fatal("expected error from ClearUnsentRefundTxHash with canceled context")
		}
	})
}

func TestDeliveryConstraintMissingConfigAndLegacyOrderErrors(t *testing.T) {
	env := newDvpDeliveryEnv(t)
	ctx := context.Background()

	seeded := env.seedOrder(t, dvpDelOrderSpec{
		statusID:        int(server.IssuanceOrderStatusIdPaymentConfirmed),
		paymentProvider: "ONCHAIN",
		activeWallet:    true,
		tokenized:       true,
	})

	// Legacy order with NULL pricing columns triggers ReadLockedIssuanceOrder scan errors.
	legacyRef := fmt.Sprintf("ISS-DEL-LEG-%06d", dvpDelNext())
	if _, err := env.db.Exec(`
		INSERT INTO iss.issuance_orders (user_id, asset_id, quantity, status_id, order_reference)
		VALUES ($1, $2, 2, $3, $4)`,
		seeded.userID, seeded.assetID, int(server.IssuanceOrderStatusIdCreated), legacyRef,
	); err != nil {
		t.Fatalf("insert legacy null-amounts order: %v", err)
	}
	if _, err := StartDelivery(ctx, legacyRef); err == nil {
		t.Fatal("expected scan error from StartDelivery on null-amounts order")
	}
	if err := FailDelivery(ctx, legacyRef, "reason", nil, false); err == nil {
		t.Fatal("expected scan error from FailDelivery on null-amounts order")
	}
	if err := CompleteDelivery(ctx, legacyRef, dvpDelHash(dvpDelNext())); err == nil {
		t.Fatal("expected scan error from CompleteDelivery on null-amounts order")
	}
	if _, err := StartAutomaticEscrowRefund(ctx, legacyRef, "PLATFORM"); err == nil {
		t.Fatal("expected scan error from StartAutomaticEscrowRefund on null-amounts order")
	}
	if err := CompleteAutomaticEscrowRefund(ctx, legacyRef, dvpDelHash(dvpDelNext())); err == nil {
		t.Fatal("expected scan error from CompleteAutomaticEscrowRefund on null-amounts order")
	}

	// StartDelivery on an asset without ass.real_estate_shares_config surfaces readTotalShares error.
	noCfg := env.seedOrder(t, dvpDelOrderSpec{
		statusID:     int(server.IssuanceOrderStatusIdPaymentConfirmed),
		activeWallet: true,
		tokenized:    true,
	})
	if _, err := env.db.Exec(`DELETE FROM ass.real_estate_shares_config WHERE real_estate_id = $1`, noCfg.assetID); err != nil {
		t.Fatalf("delete shares config: %v", err)
	}
	if _, err := StartDelivery(ctx, noCfg.orderRef); err == nil {
		t.Fatal("expected error from StartDelivery when shares config is missing")
	}

	// FailDelivery with malformed txHash violates history check constraint inside moveOrder.
	inProg := env.seedOrder(t, dvpDelOrderSpec{
		statusID:     int(server.IssuanceOrderStatusIdDeliveryInProgress),
		activeWallet: true,
		tokenized:    true,
	})
	badHash := "not-a-valid-hash"
	if err := FailDelivery(ctx, inProg.orderRef, "failed", &badHash, true); err == nil {
		t.Fatal("expected check constraint error from FailDelivery with invalid txHash")
	}

	// StartAutomaticEscrowRefund with invalid refundReason violates issuance_orders_refund_reason_ck.
	failedOnChain := env.seedOrder(t, dvpDelOrderSpec{
		statusID:        int(server.IssuanceOrderStatusIdDeliveryFailed),
		paymentProvider: "ONCHAIN",
		activeWallet:    true,
		tokenized:       true,
	})
	if _, err := StartAutomaticEscrowRefund(ctx, failedOnChain.orderRef, "INVALID_REASON"); err == nil {
		t.Fatal("expected check constraint error from StartAutomaticEscrowRefund with invalid reason")
	}

	// ClearFailedRefundTxHash clears matching REFUND_PENDING hash and ignores empty or mismatched hashes.
	pendingRefund := env.seedOrder(t, dvpDelOrderSpec{
		statusID:        int(server.IssuanceOrderStatusIdDeliveryFailed),
		paymentProvider: "ONCHAIN",
		activeWallet:    true,
		tokenized:       true,
	})
	if _, err := StartAutomaticEscrowRefund(ctx, pendingRefund.orderRef, "PLATFORM"); err != nil {
		t.Fatalf("StartAutomaticEscrowRefund: %v", err)
	}
	failedRefHash := dvpDelHash(dvpDelNext())
	if err := RecordRefundTxHash(ctx, pendingRefund.orderID, failedRefHash); err != nil {
		t.Fatalf("RecordRefundTxHash: %v", err)
	}
	if err := ClearFailedRefundTxHash(ctx, pendingRefund.orderID, "", "ignored"); err != nil {
		t.Fatalf("ClearFailedRefundTxHash(empty): %v", err)
	}
	if err := ClearFailedRefundTxHash(ctx, pendingRefund.orderID, dvpDelHash(dvpDelNext()), "mismatch"); err != nil {
		t.Fatalf("ClearFailedRefundTxHash(mismatch): %v", err)
	}
	if err := ClearFailedRefundTxHash(ctx, pendingRefund.orderID, failedRefHash, "reverted"); err != nil {
		t.Fatalf("ClearFailedRefundTxHash(match): %v", err)
	}
	if st, _, gotRef, _ := env.inspect(t, pendingRefund.orderID); st != int(server.IssuanceOrderStatusIdRefundPending) || gotRef.Valid {
		t.Fatalf("after ClearFailedRefundTxHash = (%d, %+v), want REFUND_PENDING with NULL hash", st, gotRef)
	}

	// RecordDeliveryTxWithRaw persists hash, nonce, and raw transaction bytes atomically.
	rawMintOrd := env.seedOrder(t, dvpDelOrderSpec{
		statusID:     int(server.IssuanceOrderStatusIdDeliveryInProgress),
		activeWallet: true,
		tokenized:    true,
	})
	rawHash := dvpDelHash(dvpDelNext())
	if err := RecordDeliveryTxWithRaw(ctx, rawMintOrd.orderID, rawHash, 42, []byte{0x02, 0xf8, 0x01}); err != nil {
		t.Fatalf("RecordDeliveryTxWithRaw: %v", err)
	}
	if err := RecordDeliveryTxWithRaw(ctx, rawMintOrd.orderID, dvpDelHash(dvpDelNext()), 43, []byte{0x02}); !errors.Is(err, ErrDeliveryAlreadyRecorded) {
		t.Fatalf("duplicate RecordDeliveryTxWithRaw = %v, want ErrDeliveryAlreadyRecorded", err)
	}

	// Surplus escrow refund queue lifecycle: list, claim, clear unsent/reverted hash, re-claim, and complete.
	surplusDepHash := dvpDelHash(dvpDelNext())
	if _, err := env.db.ExecContext(ctx, `
		INSERT INTO blk.escrow_surplus_refunds (order_id, order_reference, deposit_tx_hash, deposit_log_index, status)
		VALUES ($1, $2, $3, 1, 'PENDING')`,
		rawMintOrd.orderID, rawMintOrd.orderRef, surplusDepHash,
	); err != nil {
		t.Fatalf("insert surplus escrow refund: %v", err)
	}
	allSurplus, err := ListPendingSurplusEscrowRefunds(ctx, 0)
	if err != nil || len(allSurplus) == 0 {
		t.Fatalf("ListPendingSurplusEscrowRefunds = (%+v, %v)", allSurplus, err)
	}
	ordSurplus, err := ListPendingSurplusEscrowRefundsForOrder(ctx, rawMintOrd.orderRef)
	if err != nil || len(ordSurplus) != 1 {
		t.Fatalf("ListPendingSurplusEscrowRefundsForOrder = (%+v, %v)", ordSurplus, err)
	}
	surplusClaim1 := dvpDelHash(dvpDelNext())
	if err := ClaimSurplusRefundTxHash(ctx, ordSurplus[0].ID, surplusClaim1); err != nil {
		t.Fatalf("ClaimSurplusRefundTxHash: %v", err)
	}
	if err := ClaimSurplusRefundTxHash(ctx, ordSurplus[0].ID, dvpDelHash(dvpDelNext())); !errors.Is(err, ErrRefundAlreadyRecorded) {
		t.Fatalf("duplicate ClaimSurplusRefundTxHash = %v, want ErrRefundAlreadyRecorded", err)
	}
	if err := ClearSurplusRefundTxHash(ctx, ordSurplus[0].ID, ""); err != nil {
		t.Fatalf("ClearSurplusRefundTxHash(empty): %v", err)
	}
	if err := ClearSurplusRefundTxHash(ctx, ordSurplus[0].ID, surplusClaim1); err != nil {
		t.Fatalf("ClearSurplusRefundTxHash(match): %v", err)
	}
	surplusFinal := dvpDelHash(dvpDelNext())
	if err := ClaimSurplusRefundTxHash(ctx, ordSurplus[0].ID, surplusFinal); err != nil {
		t.Fatalf("re-claim surplus refund hash: %v", err)
	}
	if err := CompleteSurplusEscrowRefund(ctx, rawMintOrd.orderRef, surplusFinal); err != nil {
		t.Fatalf("CompleteSurplusEscrowRefund: %v", err)
	}
	ordSurplusAfter, err := ListPendingSurplusEscrowRefundsForOrder(ctx, rawMintOrd.orderRef)
	if err != nil || len(ordSurplusAfter) != 0 {
		t.Fatalf("expected 0 pending surplus refunds after completion, got (%+v, %v)", ordSurplusAfter, err)
	}
}
