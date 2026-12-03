//go:build integration

package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/locks"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/TookenOrg/tooken-services/pkg/logger"
)

const paymentsDvpScratchDB = "tooken_it_payments_dvp_db"

var dvpPaySeq atomic.Int64

func dvpPayNext() int64 {
	return dvpPaySeq.Add(1)
}

func dvpPayAddr(n int64) string {
	return fmt.Sprintf("0x%040x", n+2000)
}

func dvpPayHash(n int64) string {
	return fmt.Sprintf("0x%064x", n+2000)
}

type dvpPayEnv struct {
	db *sql.DB
}

func newDvpPayEnv(t *testing.T) *dvpPayEnv {
	t.Helper()
	db := testenv.ScratchDatabase(t, paymentsDvpScratchDB)
	logger.Init(true)

	prev := globals.DB
	globals.DB = db
	t.Cleanup(func() { globals.DB = prev })

	return &dvpPayEnv{db: db}
}

func (e *dvpPayEnv) createUser(t *testing.T, role string) int {
	t.Helper()
	seq := dvpPayNext()
	var id int
	if err := e.db.QueryRow(`
		INSERT INTO usr.users (full_name, email, password, role, kyc_status, kyc_verified_at)
		VALUES ($1, $2, 'not-a-real-hash', $3, 'verified', now() - interval '1 day')
		RETURNING id`,
		fmt.Sprintf("Dvp User %d", seq),
		fmt.Sprintf("dvp-user-%d@payments.local", seq),
		role,
	).Scan(&id); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func (e *dvpPayEnv) linkWallet(t *testing.T, userID int, active bool) string {
	t.Helper()
	addr := dvpPayAddr(dvpPayNext())
	if _, err := e.db.Exec(`
		INSERT INTO blk.user_wallet (user_id, wallet_address, label, custody, is_active)
		VALUES ($1, $2, 'wallet', 'external', $3)`,
		userID, addr, active,
	); err != nil {
		t.Fatalf("insert wallet: %v", err)
	}
	return addr
}

type dvpAssetOpts struct {
	statusID    int
	totalShares int64
	maxPerUser  *int64
}

func (e *dvpPayEnv) createAsset(t *testing.T, opts dvpAssetOpts) (assetID int, tokenAddr string) {
	t.Helper()
	seq := dvpPayNext()
	if opts.statusID == 0 {
		opts.statusID = assetsDb.StatusFundraising
	}
	if opts.totalShares == 0 {
		opts.totalShares = 100
	}

	var issuerID int
	if err := e.db.QueryRow(`
		INSERT INTO ass.issuer (name, legal_form, wallet_address)
		VALUES ($1, 'SAS', $2)
		RETURNING id`,
		fmt.Sprintf("Issuer %d", seq), dvpPayAddr(seq*10+1),
	).Scan(&issuerID); err != nil {
		t.Fatalf("insert issuer: %v", err)
	}

	tokenAddr = dvpPayAddr(seq*10 + 2)
	var tokenID int64
	if err := e.db.QueryRow(`
		INSERT INTO blk.token (symbol, token_name, salt, address, nb_decimal)
		VALUES ('DVP', $1, $2, $3, 0)
		RETURNING id`,
		fmt.Sprintf("Tooken DVP %d", seq),
		fmt.Sprintf("re-%d", seq),
		tokenAddr,
	).Scan(&tokenID); err != nil {
		t.Fatalf("insert token: %v", err)
	}

	if err := e.db.QueryRow(`
		INSERT INTO ass.real_estate (title, description, estate_type, issuer_id, status_id, token_id)
		SELECT $1, 'dvp asset', min(id), $2, $3, $4 FROM ass.real_estate_type
		RETURNING id`,
		fmt.Sprintf("Villa DVP %d", seq), issuerID, opts.statusID, tokenID,
	).Scan(&assetID); err != nil {
		t.Fatalf("insert real estate: %v", err)
	}

	var capVal any
	if opts.maxPerUser != nil {
		capVal = *opts.maxPerUser
	}
	if _, err := e.db.Exec(`
		INSERT INTO ass.real_estate_shares_config
			(real_estate_id, total_shares, price_per_share, entry_fee_rate, max_shares_per_investor, currency_code)
		VALUES ($1, $2, 100.00, 2.00, $3, 'EUR')`,
		assetID, opts.totalShares, capVal,
	); err != nil {
		t.Fatalf("insert shares config: %v", err)
	}

	return assetID, tokenAddr
}

type dvpOrderOpts struct {
	userID          int
	assetID         int
	statusID        int
	quantity        int
	expiresInterval string
	refundReason    string
	deliveryTxHash  string
	paymentProvider string
}

type dvpSeededOrder struct {
	id  int64
	ref string
}

func (e *dvpPayEnv) createOrder(t *testing.T, o dvpOrderOpts) dvpSeededOrder {
	t.Helper()
	seq := dvpPayNext()
	if o.quantity <= 0 {
		o.quantity = 10
	}
	ref := fmt.Sprintf("ISS-DVP-%d", seq)
	gross := float64(o.quantity) * 100.00
	fee := gross * 0.02
	due := gross + fee

	if o.statusID == int(server.IssuanceOrderStatusIdAwaitingPayment) && o.expiresInterval == "" {
		o.expiresInterval = "15 minutes"
	}
	if o.statusID == int(server.IssuanceOrderStatusIdClosed) ||
		o.statusID == int(server.IssuanceOrderStatusIdDelivered) ||
		o.statusID == int(server.IssuanceOrderStatusIdReversalInProgress) ||
		o.statusID == int(server.IssuanceOrderStatusIdReversalFailed) {
		if o.deliveryTxHash == "" {
			o.deliveryTxHash = dvpPayHash(dvpPayNext())
		}
	}
	if (o.statusID == int(server.IssuanceOrderStatusIdRefundPending) || o.statusID == int(server.IssuanceOrderStatusIdRefunded)) && o.refundReason == "" {
		o.refundReason = "PLATFORM"
	}

	expiresExpr := "NULL"
	if o.expiresInterval != "" {
		expiresExpr = fmt.Sprintf("now() + interval '%s'", o.expiresInterval)
	}
	nullStr := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}

	var id int64
	query := fmt.Sprintf(`
		INSERT INTO iss.issuance_orders (
			user_id, asset_id, quantity, status_id, order_reference,
			unit_price, currency_code, gross_amount, fee_amount, amount_due,
			created_at, updated_at, reservation_expires_at, delivery_tx_hash, refund_reason
		)
		VALUES (
			$1, $2, $3, $4, $5,
			100.00, 'EUR', $6, $7, $8,
			now() - interval '2 hours', now() - interval '2 hours', %s, $9, $10
		)
		RETURNING id`, expiresExpr)

	if err := e.db.QueryRow(
		query,
		o.userID, o.assetID, o.quantity, o.statusID, ref,
		fmt.Sprintf("%.2f", gross), fmt.Sprintf("%.2f", fee), fmt.Sprintf("%.2f", due),
		nullStr(o.deliveryTxHash), nullStr(o.refundReason),
	).Scan(&id); err != nil {
		t.Fatalf("insert order (%s, status %d): %v", ref, o.statusID, err)
	}
	if o.paymentProvider != "" {
		var payHash any
		if o.paymentProvider == "ONCHAIN" {
			payHash = dvpPayHash(dvpPayNext())
		}
		if _, err := e.db.Exec(`
			INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, tx_hash)
			VALUES ($1, 'PAYMENT', $2, $3, 'EUR', $4)`,
			id, o.paymentProvider, fmt.Sprintf("%.2f", due), payHash,
		); err != nil {
			t.Fatalf("insert seeded payment (%s, %s): %v", ref, o.paymentProvider, err)
		}
	}
	return dvpSeededOrder{id: id, ref: ref}
}

func (e *dvpPayEnv) readOrder(t *testing.T, orderID int64) (statusID int, delHash, refHash, refReason sql.NullString) {
	t.Helper()
	if err := e.db.QueryRow(`
		SELECT status_id, delivery_tx_hash, refund_tx_hash, refund_reason
		FROM iss.issuance_orders
		WHERE id = $1`, orderID,
	).Scan(&statusID, &delHash, &refHash, &refReason); err != nil {
		t.Fatalf("read order %d: %v", orderID, err)
	}
	return
}

func (e *dvpPayEnv) countPayments(t *testing.T, orderID int64, kind string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM iss.issuance_order_payments WHERE order_id = $1 AND kind = $2`, orderID, kind).Scan(&n); err != nil {
		t.Fatalf("count payments: %v", err)
	}
	return n
}

func dvpCanceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestManualPaymentConfirmation_DvpSuite(t *testing.T) {
	env := newDvpPayEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN")
	investor := env.createUser(t, "USER")
	assetID, _ := env.createAsset(t, dvpAssetOpts{})

	t.Run("confirms awaiting order and replays idempotently across post-payment states", func(t *testing.T) {
		ord := env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdAwaitingPayment),
		})

		if err := ConfirmIssuanceOrderPayment(ctx, assetID, ord.ref, admin); err != nil {
			t.Fatalf("ConfirmIssuanceOrderPayment: %v", err)
		}
		st, _, _, _ := env.readOrder(t, ord.id)
		if st != int(server.IssuanceOrderStatusIdPaymentConfirmed) {
			t.Fatalf("status = %d, want PAYMENT_CONFIRMED", st)
		}
		if env.countPayments(t, ord.id, "PAYMENT") != 1 {
			t.Fatalf("expected 1 PAYMENT row")
		}

		// Replay on PAYMENT_CONFIRMED, DELIVERY_IN_PROGRESS, and DELIVERY_FAILED writes nothing.
		for _, s := range []int{
			int(server.IssuanceOrderStatusIdPaymentConfirmed),
			int(server.IssuanceOrderStatusIdDeliveryInProgress),
			int(server.IssuanceOrderStatusIdDeliveryFailed),
		} {
			if _, err := env.db.Exec(`UPDATE iss.issuance_orders SET status_id = $2 WHERE id = $1`, ord.id, s); err != nil {
				t.Fatal(err)
			}
			if err := ConfirmIssuanceOrderPayment(ctx, assetID, ord.ref, admin); err != nil {
				t.Fatalf("idempotent replay in status %d: %v", s, err)
			}
		}
		if env.countPayments(t, ord.id, "PAYMENT") != 1 {
			t.Fatalf("expected still 1 PAYMENT row after replays")
		}
	})

	t.Run("rejects expired, non-awaiting, missing order, and missing asset", func(t *testing.T) {
		expired := env.createOrder(t, dvpOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        int(server.IssuanceOrderStatusIdAwaitingPayment),
			expiresInterval: "-10 minutes",
		})
		if err := ConfirmIssuanceOrderPayment(ctx, assetID, expired.ref, admin); !errors.Is(err, ErrOrderReservationExpired) {
			t.Fatalf("expired error = %v, want ErrOrderReservationExpired", err)
		}

		cancelled := env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdCancelled),
		})
		if err := ConfirmIssuanceOrderPayment(ctx, assetID, cancelled.ref, admin); !errors.Is(err, ErrOrderNotAwaitingPayment) {
			t.Fatalf("cancelled error = %v, want ErrOrderNotAwaitingPayment", err)
		}

		if err := ConfirmIssuanceOrderPayment(ctx, assetID, "ISS-MISSING", admin); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing order error = %v, want ErrOrderNotFound", err)
		}
		if err := ConfirmIssuanceOrderPayment(ctx, 999999, cancelled.ref, admin); !errors.Is(err, locks.ErrOrderAssetNotFound) {
			t.Fatalf("missing asset error = %v, want ErrOrderAssetNotFound", err)
		}

		tx, err := env.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := UpdateIssuanceOrderStatusToPaymentConfirmed(ctx, tx, "ISS-NO-SUCH-REF"); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("UpdateIssuanceOrderStatusToPaymentConfirmed missing = %v, want ErrOrderNotFound", err)
		}
	})
}

func TestFindOrderByPredicate(t *testing.T) {
	env := newDvpPayEnv(t)
	ctx := context.Background()

	alice := env.createUser(t, "USER")
	bob := env.createUser(t, "USER")
	aliceWallet := env.linkWallet(t, alice, true)
	assetID, _ := env.createAsset(t, dvpAssetOpts{})

	aliceOrd1 := env.createOrder(t, dvpOrderOpts{userID: alice, assetID: assetID, statusID: int(server.IssuanceOrderStatusIdAwaitingPayment)})
	aliceOrd2 := env.createOrder(t, dvpOrderOpts{userID: alice, assetID: assetID, statusID: int(server.IssuanceOrderStatusIdAwaitingPayment)})
	bobOrd := env.createOrder(t, dvpOrderOpts{userID: bob, assetID: assetID, statusID: int(server.IssuanceOrderStatusIdAwaitingPayment)})

	// Case-insensitive match via payerWallet.
	ref, gotAsset, found, err := FindOrderByPredicate(ctx, strings.ToUpper(aliceWallet), func(r string) bool {
		return r == aliceOrd1.ref || r == aliceOrd2.ref
	})
	if err != nil || !found || ref != aliceOrd2.ref || gotAsset != assetID {
		t.Fatalf("FindOrderByPredicate by wallet = (%q, %d, %v, %v), want newest %s", ref, gotAsset, found, err, aliceOrd2.ref)
	}

	// Fallback to global scan when payerWallet does not own the matching order or is empty.
	ref, gotAsset, found, err = FindOrderByPredicate(ctx, aliceWallet, func(r string) bool {
		return r == bobOrd.ref
	})
	if err != nil || !found || ref != bobOrd.ref || gotAsset != assetID {
		t.Fatalf("FindOrderByPredicate fallback = (%q, %d, %v, %v), want %s", ref, gotAsset, found, err, bobOrd.ref)
	}

	ref, gotAsset, found, err = FindOrderByPredicate(ctx, "   ", func(r string) bool {
		return r == aliceOrd1.ref
	})
	if err != nil || !found || ref != aliceOrd1.ref || gotAsset != assetID {
		t.Fatalf("FindOrderByPredicate empty wallet = (%q, %d, %v, %v)", ref, gotAsset, found, err)
	}

	// Non-matching predicate returns ("", 0, false, nil).
	ref, gotAsset, found, err = FindOrderByPredicate(ctx, aliceWallet, func(string) bool { return false })
	if err != nil || found || ref != "" || gotAsset != 0 {
		t.Fatalf("FindOrderByPredicate no match = (%q, %d, %v, %v)", ref, gotAsset, found, err)
	}

	if _, _, _, err := FindOrderByPredicate(dvpCanceledCtx(), aliceWallet, func(string) bool { return true }); err == nil {
		t.Fatal("expected error for canceled context with wallet")
	}
	if _, _, _, err := FindOrderByPredicate(dvpCanceledCtx(), "", func(string) bool { return true }); err == nil {
		t.Fatal("expected error for canceled context on fallback scan")
	}
}

func TestConfirmOnChainIssuanceOrderPayment(t *testing.T) {
	env := newDvpPayEnv(t)
	ctx := context.Background()

	investor := env.createUser(t, "USER")
	otherInvestor := env.createUser(t, "USER")

	t.Run("confirms active AWAITING_PAYMENT order and replays idempotently", func(t *testing.T) {
		assetID, _ := env.createAsset(t, dvpAssetOpts{totalShares: 100})
		ord := env.createOrder(t, dvpOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        int(server.IssuanceOrderStatusIdAwaitingPayment),
			quantity:        10,
			expiresInterval: "15 minutes",
		})
		txHash := dvpPayHash(dvpPayNext())

		outcome, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, ord.ref, txHash)
		if err != nil || outcome != OnChainPaymentConfirmed {
			t.Fatalf("ConfirmOnChainIssuanceOrderPayment = (%v, %v), want OnChainPaymentConfirmed", outcome, err)
		}

		st, _, _, _ := env.readOrder(t, ord.id)
		if st != int(server.IssuanceOrderStatusIdPaymentConfirmed) {
			t.Fatalf("status = %d, want PAYMENT_CONFIRMED", st)
		}

		var provider, storedHash string
		var recordedBy sql.NullInt64
		if err := env.db.QueryRow(`
			SELECT provider, tx_hash, recorded_by_user_id
			FROM iss.issuance_order_payments
			WHERE order_id = $1 AND kind = 'PAYMENT'`, ord.id,
		).Scan(&provider, &storedHash, &recordedBy); err != nil {
			t.Fatalf("read payment row: %v", err)
		}
		if provider != "ONCHAIN" || storedHash != txHash || recordedBy.Valid {
			t.Fatalf("payment row = (%s, %s, %+v)", provider, storedHash, recordedBy)
		}

		// Replay with PaymentProvider already valid returns OnChainPaymentAlreadyRecorded.
		outcome, err = ConfirmOnChainIssuanceOrderPayment(ctx, assetID, ord.ref, txHash)
		if err != nil || outcome != OnChainPaymentAlreadyRecorded {
			t.Fatalf("replay outcome = (%v, %v), want OnChainPaymentAlreadyRecorded", outcome, err)
		}

		// Also cover status switch when no PAYMENT row is attached yet.
		settledNoPayRow := env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdClosed),
		})
		outcome, err = ConfirmOnChainIssuanceOrderPayment(ctx, assetID, settledNoPayRow.ref, dvpPayHash(dvpPayNext()))
		if err != nil || outcome != OnChainPaymentAlreadyRecorded {
			t.Fatalf("settled status switch outcome = (%v, %v), want OnChainPaymentAlreadyRecorded", outcome, err)
		}
	})

	t.Run("reconciles late deposit on EXPIRED or overdue AWAITING_PAYMENT when shares remain", func(t *testing.T) {
		cap50 := int64(50)
		assetID, _ := env.createAsset(t, dvpAssetOpts{totalShares: 100, maxPerUser: &cap50})

		overdueAwaiting := env.createOrder(t, dvpOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        int(server.IssuanceOrderStatusIdAwaitingPayment),
			quantity:        15,
			expiresInterval: "-5 minutes",
		})
		outcome, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, overdueAwaiting.ref, dvpPayHash(dvpPayNext()))
		if err != nil || outcome != OnChainPaymentConfirmed {
			t.Fatalf("overdue awaiting late deposit = (%v, %v), want OnChainPaymentConfirmed", outcome, err)
		}

		expiredOrd := env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdExpired),
			quantity: 20,
		})
		outcome, err = ConfirmOnChainIssuanceOrderPayment(ctx, assetID, expiredOrd.ref, dvpPayHash(dvpPayNext()))
		if err != nil || outcome != OnChainPaymentConfirmed {
			t.Fatalf("expired late deposit with available shares = (%v, %v), want OnChainPaymentConfirmed", outcome, err)
		}
		if st, _, _, _ := env.readOrder(t, expiredOrd.id); st != int(server.IssuanceOrderStatusIdPaymentConfirmed) {
			t.Fatalf("status = %d, want PAYMENT_CONFIRMED", st)
		}
	})

	t.Run("schedules automatic refund on CANCELLED, sold-out, cap-exceeded, or closed-offering late deposits", func(t *testing.T) {
		cap25 := int64(25)
		assetID, _ := env.createAsset(t, dvpAssetOpts{totalShares: 40, maxPerUser: &cap25})

		// CANCELLED order always goes to REFUND_PENDING when a deposit arrives.
		cancelledOrd := env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdCancelled),
			quantity: 5,
		})
		outcome, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, cancelledOrd.ref, dvpPayHash(dvpPayNext()))
		if err != nil || outcome != OnChainPaymentRequiresRefund {
			t.Fatalf("cancelled late deposit = (%v, %v), want OnChainPaymentRequiresRefund", outcome, err)
		}
		st, _, _, reason := env.readOrder(t, cancelledOrd.id)
		if st != int(server.IssuanceOrderStatusIdRefundPending) || reason.String != "PLATFORM" {
			t.Fatalf("cancelled order state = (%d, %+v), want REFUND_PENDING / PLATFORM", st, reason)
		}
		if env.countPayments(t, cancelledOrd.id, "PAYMENT") != 1 {
			t.Fatalf("expected ONCHAIN PAYMENT row recorded alongside REFUND_PENDING")
		}

		// Reserve 20 shares for investor so a late 10-share EXPIRED order exceeds max_shares_per_investor (25).
		_ = env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdPaymentConfirmed),
			quantity: 20,
		})
		capExceededExpired := env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdExpired),
			quantity: 10,
		})
		outcome, err = ConfirmOnChainIssuanceOrderPayment(ctx, assetID, capExceededExpired.ref, dvpPayHash(dvpPayNext()))
		if err != nil || outcome != OnChainPaymentRequiresRefund {
			t.Fatalf("cap exceeded late deposit = (%v, %v), want OnChainPaymentRequiresRefund", outcome, err)
		}

		// Reserve another 15 shares by otherInvestor (total reserved = 35 / 40), so 10-share EXPIRED order is sold out.
		_ = env.createOrder(t, dvpOrderOpts{
			userID:   otherInvestor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdPaymentConfirmed),
			quantity: 15,
		})
		soldOutExpired := env.createOrder(t, dvpOrderOpts{
			userID:   otherInvestor,
			assetID:  assetID,
			statusID: int(server.IssuanceOrderStatusIdExpired),
			quantity: 10,
		})
		outcome, err = ConfirmOnChainIssuanceOrderPayment(ctx, assetID, soldOutExpired.ref, dvpPayHash(dvpPayNext()))
		if err != nil || outcome != OnChainPaymentRequiresRefund {
			t.Fatalf("sold out late deposit = (%v, %v), want OnChainPaymentRequiresRefund", outcome, err)
		}

		// Asset already funded (status 5) rejects late deposit into REFUND_PENDING.
		fundedAssetID, _ := env.createAsset(t, dvpAssetOpts{statusID: assetsDb.StatusFunded, totalShares: 100})
		fundedExpired := env.createOrder(t, dvpOrderOpts{
			userID:   investor,
			assetID:  fundedAssetID,
			statusID: int(server.IssuanceOrderStatusIdExpired),
			quantity: 5,
		})
		outcome, err = ConfirmOnChainIssuanceOrderPayment(ctx, fundedAssetID, fundedExpired.ref, dvpPayHash(dvpPayNext()))
		if err != nil || outcome != OnChainPaymentRequiresRefund {
			t.Fatalf("funded asset late deposit = (%v, %v), want OnChainPaymentRequiresRefund", outcome, err)
		}

		if _, err := ConfirmOnChainIssuanceOrderPayment(ctx, 999999, fundedExpired.ref, dvpPayHash(dvpPayNext())); !errors.Is(err, locks.ErrOrderAssetNotFound) {
			t.Fatalf("unknown asset = %v, want ErrOrderAssetNotFound", err)
		}
		if _, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, "ISS-MISSING", dvpPayHash(dvpPayNext())); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("unknown order = %v, want ErrOrderNotFound", err)
		}
	})
}

func TestRecordOnChainIssuanceOrderRefund(t *testing.T) {
	env := newDvpPayEnv(t)
	ctx := context.Background()

	investor := env.createUser(t, "USER")
	assetID, _ := env.createAsset(t, dvpAssetOpts{})

	t.Run("rejects out-of-order Refunded before Deposited is recorded", func(t *testing.T) {
		for _, statusID := range []int{
			int(server.IssuanceOrderStatusIdAwaitingPayment),
			int(server.IssuanceOrderStatusIdExpired),
			int(server.IssuanceOrderStatusIdCancelled),
		} {
			ord := env.createOrder(t, dvpOrderOpts{
				userID:   investor,
				assetID:  assetID,
				statusID: statusID,
				quantity: 4,
			})
			txHash := dvpPayHash(dvpPayNext())
			if err := RecordOnChainIssuanceOrderRefund(ctx, ord.ref, txHash, "PLATFORM", ""); !errors.Is(err, ErrOnChainRefundBeforeDeposit) {
				t.Fatalf("status %d without deposit: err = %v, want ErrOnChainRefundBeforeDeposit", statusID, err)
			}
			if env.countPayments(t, ord.id, "REFUND") != 0 {
				t.Fatalf("expected 0 orphan REFUND rows before deposit")
			}

			// Once Deposited is processed first, Refunded succeeds and balances the ledger.
			depHash := dvpPayHash(dvpPayNext())
			depOutcome, depErr := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, ord.ref, depHash)
			if depErr != nil {
				t.Fatalf("ConfirmOnChainIssuanceOrderPayment: %v", depErr)
			}
			if statusID == int(server.IssuanceOrderStatusIdCancelled) && depOutcome != OnChainPaymentRequiresRefund {
				t.Fatalf("expected OnChainPaymentRequiresRefund on cancelled order, got %v", depOutcome)
			}
			if statusID != int(server.IssuanceOrderStatusIdCancelled) && depOutcome != OnChainPaymentConfirmed {
				t.Fatalf("expected OnChainPaymentConfirmed on status %d, got %v", statusID, depOutcome)
			}
			if err := RecordOnChainIssuanceOrderRefund(ctx, ord.ref, txHash, "PLATFORM", ""); err != nil {
				t.Fatalf("RecordOnChainIssuanceOrderRefund after deposit: %v", err)
			}
			if env.countPayments(t, ord.id, "PAYMENT") != 1 || env.countPayments(t, ord.id, "REFUND") != 1 {
				t.Fatalf("expected balanced 1 PAYMENT + 1 REFUND ledger rows for order %d", ord.id)
			}
		}
	})

	t.Run("transitions orders across statuses to REFUNDED with ONCHAIN REFUND row and defaults", func(t *testing.T) {
		for _, statusID := range []int{
			int(server.IssuanceOrderStatusIdRefundPending),
			int(server.IssuanceOrderStatusIdDeliveryFailed),
			int(server.IssuanceOrderStatusIdPaymentConfirmed),
		} {
			ord := env.createOrder(t, dvpOrderOpts{
				userID:          investor,
				assetID:         assetID,
				statusID:        statusID,
				quantity:        4,
				paymentProvider: "ONCHAIN",
			})
			txHash := dvpPayHash(dvpPayNext())

			// Pass empty defaultReason and historyNote to exercise fallback defaults.
			if err := RecordOnChainIssuanceOrderRefund(ctx, ord.ref, txHash, "", ""); err != nil {
				t.Fatalf("RecordOnChainIssuanceOrderRefund(status=%d): %v", statusID, err)
			}

			st, _, refHash, refReason := env.readOrder(t, ord.id)
			if st != int(server.IssuanceOrderStatusIdRefunded) || refHash.String != txHash || refReason.String != "PLATFORM" {
				t.Fatalf("refunded order state = (%d, %+v, %+v)", st, refHash, refReason)
			}
			if env.countPayments(t, ord.id, "REFUND") != 1 {
				t.Fatalf("expected 1 REFUND payment row for order %d", ord.id)
			}

			// Replay when already REFUNDED is a no-op.
			if err := RecordOnChainIssuanceOrderRefund(ctx, ord.ref, txHash, "INVESTOR_REQUEST", "replay"); err != nil {
				t.Fatalf("idempotent replay: %v", err)
			}
			if env.countPayments(t, ord.id, "REFUND") != 1 {
				t.Fatalf("expected still 1 REFUND payment row after replay")
			}
		}
	})

	t.Run("preserves existing RefundReason over defaultReason and errors on unknown order", func(t *testing.T) {
		ord := env.createOrder(t, dvpOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        int(server.IssuanceOrderStatusIdRefundPending),
			refundReason:    "INVESTOR_REQUEST",
			paymentProvider: "ONCHAIN",
		})
		txHash := dvpPayHash(dvpPayNext())
		if err := RecordOnChainIssuanceOrderRefund(ctx, ord.ref, txHash, "PLATFORM", "emergency reclaim observed"); err != nil {
			t.Fatalf("RecordOnChainIssuanceOrderRefund: %v", err)
		}
		_, _, _, refReason := env.readOrder(t, ord.id)
		if refReason.String != "INVESTOR_REQUEST" {
			t.Fatalf("RefundReason = %q, want preserved INVESTOR_REQUEST", refReason.String)
		}

		if err := RecordOnChainIssuanceOrderRefund(ctx, "ISS-MISSING", dvpPayHash(dvpPayNext()), "PLATFORM", ""); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing order = %v, want ErrOrderNotFound", err)
		}
	})
}

func TestReconcileOnChainIssuanceOrderSettled(t *testing.T) {
	env := newDvpPayEnv(t)
	ctx := context.Background()

	investor := env.createUser(t, "USER")
	assetID, tokenAddr := env.createAsset(t, dvpAssetOpts{totalShares: 250})

	unpaidOrd := env.createOrder(t, dvpOrderOpts{
		userID:   investor,
		assetID:  assetID,
		statusID: int(server.IssuanceOrderStatusIdAwaitingPayment),
		quantity: 10,
	})
	if _, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, assetID, unpaidOrd.ref, dvpPayHash(dvpPayNext())); !errors.Is(err, ErrOnChainSettledBeforeDeposit) {
		t.Fatalf("unpaid order settled before deposit = %v, want ErrOnChainSettledBeforeDeposit", err)
	}

	for _, startStatus := range []int{
		int(server.IssuanceOrderStatusIdPaymentConfirmed),
		int(server.IssuanceOrderStatusIdDeliveryInProgress),
	} {
		ord := env.createOrder(t, dvpOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        startStatus,
			quantity:        10,
			paymentProvider: "ONCHAIN",
		})
		settleHash := dvpPayHash(dvpPayNext())

		newlyClosed, gotToken, gotShares, err := ReconcileOnChainIssuanceOrderSettled(ctx, assetID, ord.ref, settleHash)
		if err != nil || !newlyClosed || gotToken != tokenAddr || gotShares != 250 {
			t.Fatalf("ReconcileOnChainIssuanceOrderSettled(status=%d) = (%v, %q, %d, %v)", startStatus, newlyClosed, gotToken, gotShares, err)
		}

		st, delHash, _, _ := env.readOrder(t, ord.id)
		if st != int(server.IssuanceOrderStatusIdClosed) || delHash.String != settleHash {
			t.Fatalf("reconciled order = (%d, %+v), want CLOSED with %s", st, delHash, settleHash)
		}

		var histCount int
		if err := env.db.QueryRow(`SELECT count(*) FROM iss.issuance_order_status_history WHERE order_id = $1`, ord.id).Scan(&histCount); err != nil || histCount != 2 {
			t.Fatalf("history count = (%d, %v), want 2", histCount, err)
		}

		// Replaying on an already CLOSED order returns newlyClosed=false and adds no history.
		newlyClosed, gotToken, gotShares, err = ReconcileOnChainIssuanceOrderSettled(ctx, assetID, ord.ref, settleHash)
		if err != nil || newlyClosed || gotToken != "" || gotShares != 0 {
			t.Fatalf("replayed reconcile = (%v, %q, %d, %v), want (false, \"\", 0, nil)", newlyClosed, gotToken, gotShares, err)
		}
	}

	// Terminal/post-delivery statuses also short-circuit cleanly.
	for _, terminalStatus := range []int{
		int(server.IssuanceOrderStatusIdDelivered),
		int(server.IssuanceOrderStatusIdReversalInProgress),
		int(server.IssuanceOrderStatusIdReversalFailed),
		int(server.IssuanceOrderStatusIdRefunded),
	} {
		ord := env.createOrder(t, dvpOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        terminalStatus,
			paymentProvider: "ONCHAIN",
		})
		newlyClosed, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, assetID, ord.ref, dvpPayHash(dvpPayNext()))
		if err != nil || newlyClosed {
			t.Fatalf("terminal status %d = (%v, %v), want (false, nil)", terminalStatus, newlyClosed, err)
		}
	}

	if _, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, 999999, "ISS-ANY", dvpPayHash(dvpPayNext())); !errors.Is(err, locks.ErrOrderAssetNotFound) {
		t.Fatalf("unknown asset = %v, want ErrOrderAssetNotFound", err)
	}
	if _, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, assetID, "ISS-MISSING", dvpPayHash(dvpPayNext())); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("unknown order = %v, want ErrOrderNotFound", err)
	}
}

func TestPaymentsConstraintAndLegacyOrderErrors(t *testing.T) {
	env := newDvpPayEnv(t)
	ctx := context.Background()

	investor := env.createUser(t, "USER")
	assetID, _ := env.createAsset(t, dvpAssetOpts{totalShares: 100})

	// Legacy order with NULL pricing columns triggers ReadLockedIssuanceOrder scan errors.
	legacyRef := fmt.Sprintf("ISS-PAY-LEG-%06d", dvpPayNext())
	if _, err := env.db.Exec(`
		INSERT INTO iss.issuance_orders (user_id, asset_id, quantity, status_id, order_reference)
		VALUES ($1, $2, 2, $3, $4)`,
		investor, assetID, int(server.IssuanceOrderStatusIdCreated), legacyRef,
	); err != nil {
		t.Fatalf("insert legacy null-amounts order: %v", err)
	}
	if err := ConfirmIssuanceOrderPayment(ctx, assetID, legacyRef, investor); err == nil {
		t.Fatal("expected scan error from ConfirmIssuanceOrderPayment on null-amounts order")
	}
	if _, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, legacyRef, dvpPayHash(dvpPayNext())); err == nil {
		t.Fatal("expected scan error from ConfirmOnChainIssuanceOrderPayment on null-amounts order")
	}
	if err := RecordOnChainIssuanceOrderRefund(ctx, legacyRef, dvpPayHash(dvpPayNext()), "PLATFORM", ""); err == nil {
		t.Fatal("expected scan error from RecordOnChainIssuanceOrderRefund on null-amounts order")
	}
	if _, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, assetID, legacyRef, dvpPayHash(dvpPayNext())); err == nil {
		t.Fatal("expected scan error from ReconcileOnChainIssuanceOrderSettled on null-amounts order")
	}

	// Foreign key and check constraint violations roll back cleanly.
	awaitingOrd := env.createOrder(t, dvpOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        int(server.IssuanceOrderStatusIdAwaitingPayment),
		expiresInterval: "15 minutes",
	})
	if err := ConfirmIssuanceOrderPayment(ctx, assetID, awaitingOrd.ref, 999999); err == nil {
		t.Fatal("expected FK error from ConfirmIssuanceOrderPayment with unknown recorder userID")
	}
	if _, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, awaitingOrd.ref, "not-a-valid-hash"); err == nil {
		t.Fatal("expected check constraint error from ConfirmOnChainIssuanceOrderPayment with invalid hash")
	}
	if err := RecordOnChainIssuanceOrderRefund(ctx, awaitingOrd.ref, "not-a-valid-hash", "PLATFORM", ""); err == nil {
		t.Fatal("expected check constraint error from RecordOnChainIssuanceOrderRefund with invalid hash")
	}
	if err := RecordOnChainIssuanceOrderRefund(ctx, awaitingOrd.ref, dvpPayHash(dvpPayNext()), "INVALID_REASON", ""); err == nil {
		t.Fatal("expected check constraint error from RecordOnChainIssuanceOrderRefund with invalid reason")
	}
	if _, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, assetID, awaitingOrd.ref, "not-a-valid-hash"); err == nil {
		t.Fatal("expected check constraint error from ReconcileOnChainIssuanceOrderSettled with invalid hash")
	}

	// Asset without a shares configuration row surfaces an error in ReconcileOnChainIssuanceOrderSettled.
	unconfiguredAssetID, _ := env.createAsset(t, dvpAssetOpts{})
	unconfOrd := env.createOrder(t, dvpOrderOpts{
		userID:          investor,
		assetID:         unconfiguredAssetID,
		statusID:        int(server.IssuanceOrderStatusIdPaymentConfirmed),
		paymentProvider: "ONCHAIN",
	})
	if _, err := env.db.Exec(`DELETE FROM ass.real_estate_shares_config WHERE real_estate_id = $1`, unconfiguredAssetID); err != nil {
		t.Fatalf("delete shares config: %v", err)
	}
	if _, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, unconfiguredAssetID, unconfOrd.ref, dvpPayHash(dvpPayNext())); err == nil {
		t.Fatal("expected error reconciling settled order on asset without shares config")
	}
}

func TestStalledOnChainOrdersAndManualDeliveredGuards(t *testing.T) {
	env := newDvpPayEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN")
	investor := env.createUser(t, "USER")
	assetID, _ := env.createAsset(t, dvpAssetOpts{})

	// 1. MANUAL-paid and DELIVERED orders are protected against stray on-chain Refunded/Settled transitions,
	// while surplus escrow deposits on MANUAL orders are durably queued in blk.escrow_surplus_refunds.
	manualConfirmed := env.createOrder(t, dvpOrderOpts{
		userID:   investor,
		assetID:  assetID,
		statusID: int(server.IssuanceOrderStatusIdAwaitingPayment),
	})
	if err := ConfirmIssuanceOrderPayment(ctx, assetID, manualConfirmed.ref, admin); err != nil {
		t.Fatalf("ConfirmIssuanceOrderPayment: %v", err)
	}
	surplusDepHash := dvpPayHash(dvpPayNext())
	logIdx := 3
	if outcome, err := ConfirmOnChainIssuanceOrderPaymentWithLog(ctx, assetID, manualConfirmed.ref, surplusDepHash, &logIdx); err != nil || outcome != OnChainPaymentConflictManual {
		t.Fatalf("expected (OnChainPaymentConflictManual, nil) on MANUAL order, got (%v, %v)", outcome, err)
	}
	// Duplicate replay of the same surplus deposit log is idempotent.
	if outcome, err := ConfirmOnChainIssuanceOrderPaymentWithLog(ctx, assetID, manualConfirmed.ref, surplusDepHash, &logIdx); err != nil || outcome != OnChainPaymentConflictManual {
		t.Fatalf("expected (OnChainPaymentConflictManual, nil) on duplicate surplus deposit replay, got (%v, %v)", outcome, err)
	}
	var surplusStatus string
	if err := env.db.QueryRow(`SELECT status FROM blk.escrow_surplus_refunds WHERE order_id = $1`, manualConfirmed.id).Scan(&surplusStatus); err != nil || surplusStatus != "PENDING" {
		t.Fatalf("surplus refund queue status = (%q, %v), want PENDING", surplusStatus, err)
	}
	surplusRefundHash := dvpPayHash(dvpPayNext())
	if err := RecordOnChainIssuanceOrderRefund(ctx, manualConfirmed.ref, surplusRefundHash, "PLATFORM", ""); err != nil {
		t.Fatalf("RecordOnChainIssuanceOrderRefund on MANUAL order: %v", err)
	}
	if err := env.db.QueryRow(`SELECT status FROM blk.escrow_surplus_refunds WHERE order_id = $1`, manualConfirmed.id).Scan(&surplusStatus); err != nil || surplusStatus != "REFUNDED" {
		t.Fatalf("surplus refund queue status after refund = (%q, %v), want REFUNDED", surplusStatus, err)
	}
	if st, _, _, _ := env.readOrder(t, manualConfirmed.id); st != int(server.IssuanceOrderStatusIdPaymentConfirmed) {
		t.Fatalf("MANUAL order status changed to %d on on-chain refund", st)
	}
	if closed, _, _, err := ReconcileOnChainIssuanceOrderSettled(ctx, assetID, manualConfirmed.ref, dvpPayHash(dvpPayNext())); err != nil || closed {
		t.Fatalf("MANUAL order ReconcileOnChainIssuanceOrderSettled = (%v, %v), want (false, nil)", closed, err)
	}

	deliveredOnChain := env.createOrder(t, dvpOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        int(server.IssuanceOrderStatusIdDelivered),
		paymentProvider: "ONCHAIN",
	})
	if err := RecordOnChainIssuanceOrderRefund(ctx, deliveredOnChain.ref, dvpPayHash(dvpPayNext()), "PLATFORM", ""); err != nil {
		t.Fatalf("RecordOnChainIssuanceOrderRefund on DELIVERED order: %v", err)
	}
	if st, _, _, _ := env.readOrder(t, deliveredOnChain.id); st != int(server.IssuanceOrderStatusIdDelivered) {
		t.Fatalf("DELIVERED order status changed to %d without burning shares", st)
	}

	// 2. ListStalledOnChainOrders finds both MANUAL and ONCHAIN orders stranded without tx hashes past minAge.
	stalledDeliver := env.createOrder(t, dvpOrderOpts{
		userID:   investor,
		assetID:  assetID,
		statusID: int(server.IssuanceOrderStatusIdAwaitingPayment),
	})
	if _, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, stalledDeliver.ref, dvpPayHash(dvpPayNext())); err != nil {
		t.Fatalf("ConfirmOnChainIssuanceOrderPayment(stalledDeliver): %v", err)
	}
	stalledRefund := env.createOrder(t, dvpOrderOpts{
		userID:   investor,
		assetID:  assetID,
		statusID: int(server.IssuanceOrderStatusIdCancelled),
	})
	if _, err := ConfirmOnChainIssuanceOrderPayment(ctx, assetID, stalledRefund.ref, dvpPayHash(dvpPayNext())); err != nil {
		t.Fatalf("ConfirmOnChainIssuanceOrderPayment(stalledRefund): %v", err)
	}
	if _, err := env.db.Exec(`UPDATE iss.issuance_orders SET updated_at = now() - interval '2 minutes' WHERE id IN ($1, $2, $3)`,
		stalledDeliver.id, stalledRefund.id, manualConfirmed.id); err != nil {
		t.Fatalf("age stalled orders: %v", err)
	}

	stalled, err := ListStalledOnChainOrders(ctx, 15*time.Second)
	if err != nil {
		t.Fatalf("ListStalledOnChainOrders: %v", err)
	}
	found := map[string]bool{}
	for _, s := range stalled {
		found[s.OrderReference] = s.NeedsRefund
	}
	if needsRefund, ok := found[manualConfirmed.ref]; !ok || needsRefund {
		t.Fatalf("expected manualConfirmed NeedsRefund=false in %+v", stalled)
	}
	if needsRefund, ok := found[stalledDeliver.ref]; !ok || needsRefund {
		t.Fatalf("expected stalledDeliver NeedsRefund=false in %+v", stalled)
	}
	if needsRefund, ok := found[stalledRefund.ref]; !ok || !needsRefund {
		t.Fatalf("expected stalledRefund NeedsRefund=true in %+v", stalled)
	}
}
