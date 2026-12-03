//go:build integration

package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/locks"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/lib/pq"
)

const lifecycleScratchDB = "tooken_it_orders_lifecycle_db"

var lcSeq atomic.Int64

func lcNext() int64 {
	return lcSeq.Add(1)
}

func lcAddr(n int64) string {
	return fmt.Sprintf("0x%040x", n+1000)
}

func lcHash(n int64) string {
	return fmt.Sprintf("0x%064x", n+1000)
}

type lcEnv struct {
	db *sql.DB
}

func newLifecycleEnv(t *testing.T) *lcEnv {
	t.Helper()
	db := testenv.ScratchDatabase(t, lifecycleScratchDB)
	logger.Init(true)

	prev := globals.DB
	globals.DB = db
	t.Cleanup(func() { globals.DB = prev })

	return &lcEnv{db: db}
}

func (e *lcEnv) createUser(t *testing.T, role, kycStatus string) int {
	t.Helper()
	seq := lcNext()
	verifiedAt := "NULL"
	if kycStatus == "verified" {
		verifiedAt = "now() - interval '1 day'"
	}
	var id int
	err := e.db.QueryRow(fmt.Sprintf(`
		INSERT INTO usr.users (full_name, email, password, role, kyc_status, kyc_verified_at)
		VALUES ($1, $2, 'not-a-real-hash', $3, $4, %s)
		RETURNING id`, verifiedAt),
		fmt.Sprintf("User %d", seq),
		fmt.Sprintf("user-%d@lifecycle.local", seq),
		role,
		kycStatus,
	).Scan(&id)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func (e *lcEnv) linkWallet(t *testing.T, userID int, custody string) string {
	t.Helper()
	addr := lcAddr(lcNext())
	if _, err := e.db.Exec(`
		INSERT INTO blk.user_wallet (user_id, wallet_address, label, custody, is_active)
		VALUES ($1, $2, 'primary', $3, true)`,
		userID, addr, custody,
	); err != nil {
		t.Fatalf("insert wallet: %v", err)
	}
	return addr
}

type lcAssetOpts struct {
	statusID     int
	tokenized    bool
	totalShares  int64
	payoutWallet string
}

func (e *lcEnv) createAsset(t *testing.T, opts lcAssetOpts) (assetID int, tokenAddr string) {
	t.Helper()
	seq := lcNext()
	if opts.statusID == 0 {
		opts.statusID = assetsDb.StatusFundraising
	}
	if opts.totalShares == 0 {
		opts.totalShares = 1000
	}

	var issuerID int
	if err := e.db.QueryRow(`
		INSERT INTO ass.issuer (name, legal_form, wallet_address)
		VALUES ($1, 'SAS', $2)
		RETURNING id`,
		fmt.Sprintf("Issuer %d", seq), lcAddr(seq*10+1),
	).Scan(&issuerID); err != nil {
		t.Fatalf("insert issuer: %v", err)
	}

	var tokenID *int64
	if opts.tokenized {
		tokenAddr = lcAddr(seq*10 + 2)
		var tid int64
		if err := e.db.QueryRow(`
			INSERT INTO blk.token (symbol, token_name, salt, address, nb_decimal)
			VALUES ('TKN', $1, $2, $3, 0)
			RETURNING id`,
			fmt.Sprintf("Tooken Villa %d", seq),
			fmt.Sprintf("re-%d", seq),
			tokenAddr,
		).Scan(&tid); err != nil {
			t.Fatalf("insert token: %v", err)
		}
		tokenID = &tid
	}

	if err := e.db.QueryRow(`
		INSERT INTO ass.real_estate (title, description, estate_type, issuer_id, status_id, token_id)
		SELECT $1, 'test property', min(id), $2, $3, $4 FROM ass.real_estate_type
		RETURNING id`,
		fmt.Sprintf("Villa Belair %d", seq), issuerID, opts.statusID, tokenID,
	).Scan(&assetID); err != nil {
		t.Fatalf("insert real estate: %v", err)
	}

	var payout any
	if opts.payoutWallet != "" {
		payout = opts.payoutWallet
	}
	if _, err := e.db.Exec(`
		INSERT INTO ass.real_estate_shares_config
			(real_estate_id, total_shares, price_per_share, entry_fee_rate, currency_code, payout_wallet_address)
		VALUES ($1, $2, 200.00, 2.00, 'EUR', $3)`,
		assetID, opts.totalShares, payout,
	); err != nil {
		t.Fatalf("insert shares config: %v", err)
	}

	return assetID, tokenAddr
}

type lcOrderOpts struct {
	userID          int
	assetID         int
	statusID        int
	quantity        int
	expiresInterval string // e.g. "15 minutes" or "-5 minutes"; empty => NULL when allowed
	payoutWallet    string
	deliveryTxHash  string
	refundTxHash    string
	reversalTxHash  string
	refundReason    string
	withFee         bool
	paymentProvider string // "", "MANUAL", "ONCHAIN"
	paymentAdminID  int
	paymentTxHash   string
}

type lcSeededOrder struct {
	id  int64
	ref string
}

func (e *lcEnv) createOrder(t *testing.T, o lcOrderOpts) lcSeededOrder {
	t.Helper()
	seq := lcNext()
	if o.quantity <= 0 {
		o.quantity = 5
	}
	ref := fmt.Sprintf("ISS-LC-%d", seq)

	gross := float64(o.quantity) * 200.00
	fee := 0.00
	if o.withFee {
		fee = gross * 0.02
	}
	due := gross + fee

	if o.statusID == OrderStatusClosed || o.statusID == OrderStatusDelivered ||
		o.statusID == OrderStatusReversalInProgress || o.statusID == OrderStatusReversalFailed {
		if o.deliveryTxHash == "" {
			o.deliveryTxHash = lcHash(lcNext())
		}
	}
	if o.statusID == OrderStatusRefundPending || o.statusID == OrderStatusRefunded {
		if o.refundReason == "" {
			o.refundReason = "PLATFORM"
		}
	}
	if o.statusID == OrderStatusAwaitingPayment && o.expiresInterval == "" {
		o.expiresInterval = "15 minutes"
	}

	expiresExpr := "NULL"
	if o.expiresInterval != "" {
		expiresExpr = fmt.Sprintf("now() + interval '%s'", o.expiresInterval)
	}

	nullIfEmpty := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}

	var orderID int64
	query := fmt.Sprintf(`
		INSERT INTO iss.issuance_orders (
			user_id, asset_id, quantity, status_id, order_reference,
			unit_price, currency_code, gross_amount, fee_amount, amount_due,
			created_at, updated_at, reservation_expires_at,
			payout_wallet_address, delivery_tx_hash, refund_tx_hash, reversal_tx_hash, refund_reason
		)
		VALUES (
			$1, $2, $3, $4, $5,
			200.00, 'EUR', $6, $7, $8,
			now() - interval '2 hours', now() - interval '2 hours', %s,
			$9, $10, $11, $12, $13
		)
		RETURNING id`, expiresExpr)

	if err := e.db.QueryRow(
		query,
		o.userID, o.assetID, o.quantity, o.statusID, ref,
		fmt.Sprintf("%.2f", gross), fmt.Sprintf("%.2f", fee), fmt.Sprintf("%.2f", due),
		nullIfEmpty(o.payoutWallet),
		nullIfEmpty(o.deliveryTxHash),
		nullIfEmpty(o.refundTxHash),
		nullIfEmpty(o.reversalTxHash),
		nullIfEmpty(o.refundReason),
	).Scan(&orderID); err != nil {
		t.Fatalf("insert order (%s, status %d): %v", ref, o.statusID, err)
	}

	if o.withFee {
		if _, err := e.db.Exec(`
			INSERT INTO iss.issuance_order_fees (order_id, fee_code, rate, base_amount, amount)
			VALUES ($1, 'ENTRY', 2.0000, $2, $3)`,
			orderID, fmt.Sprintf("%.2f", gross), fmt.Sprintf("%.2f", fee),
		); err != nil {
			t.Fatalf("insert order fee: %v", err)
		}
	}

	switch o.paymentProvider {
	case "MANUAL":
		if _, err := e.db.Exec(`
			INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, recorded_by_user_id)
			VALUES ($1, 'PAYMENT', 'MANUAL', $2, 'EUR', $3)`,
			orderID, fmt.Sprintf("%.2f", due), o.paymentAdminID,
		); err != nil {
			t.Fatalf("insert manual payment: %v", err)
		}
	case "ONCHAIN":
		txHash := o.paymentTxHash
		if txHash == "" {
			txHash = lcHash(lcNext())
		}
		if _, err := e.db.Exec(`
			INSERT INTO iss.issuance_order_payments (order_id, kind, provider, amount, currency_code, tx_hash)
			VALUES ($1, 'PAYMENT', 'ONCHAIN', $2, 'EUR', $3)`,
			orderID, fmt.Sprintf("%.2f", due), txHash,
		); err != nil {
			t.Fatalf("insert onchain payment: %v", err)
		}
	}

	return lcSeededOrder{id: orderID, ref: ref}
}

func (e *lcEnv) orderRowState(t *testing.T, orderID int64) (statusID int, deliveryHash, refundHash, reversalHash, refundReason sql.NullString) {
	t.Helper()
	if err := e.db.QueryRow(`
		SELECT status_id, delivery_tx_hash, refund_tx_hash, reversal_tx_hash, refund_reason
		FROM iss.issuance_orders
		WHERE id = $1`, orderID,
	).Scan(&statusID, &deliveryHash, &refundHash, &reversalHash, &refundReason); err != nil {
		t.Fatalf("read order %d: %v", orderID, err)
	}
	return
}

func (e *lcEnv) historyCount(t *testing.T, orderID int64) int {
	t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM iss.issuance_order_status_history WHERE order_id = $1`, orderID).Scan(&n); err != nil {
		t.Fatalf("count history: %v", err)
	}
	return n
}

func canceledCtx() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestOrderDB_ColumnsAndHelpers(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	t.Run("isDuplicateReferenceErr classifies errors accurately", func(t *testing.T) {
		if isDuplicateReferenceErr(errors.New("plain error")) {
			t.Fatal("expected false for plain error")
		}
		if isDuplicateReferenceErr(&pq.Error{Code: "23505", Constraint: "other_constraint"}) {
			t.Fatal("expected false for unrelated constraint")
		}
		if !isDuplicateReferenceErr(&pq.Error{Code: "23505", Constraint: orderReferenceConstraint}) {
			t.Fatal("expected true for order_reference unique constraint violation")
		}
	})

	t.Run("GetIssuanceOrderByRef and ListIssuanceOrders project all DvP fields and fees", func(t *testing.T) {
		investor := env.createUser(t, "USER", "verified")
		otherUser := env.createUser(t, "USER", "verified")
		assetID, _ := env.createAsset(t, lcAssetOpts{tokenized: true})

		payout := lcAddr(lcNext())
		payHash := lcHash(lcNext())
		delHash := lcHash(lcNext())
		refHash := lcHash(lcNext())
		revHash := lcHash(lcNext())

		seeded := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusRefunded,
			quantity:        4,
			payoutWallet:    payout,
			deliveryTxHash:  delHash,
			refundTxHash:    refHash,
			reversalTxHash:  revHash,
			refundReason:    "INVESTOR_REQUEST",
			withFee:         true,
			paymentProvider: "ONCHAIN",
			paymentTxHash:   payHash,
		})

		got, err := GetIssuanceOrderByRef(ctx, seeded.ref, false, investor)
		if err != nil {
			t.Fatalf("GetIssuanceOrderByRef owner: %v", err)
		}
		if got.PayoutWalletAddress == nil || *got.PayoutWalletAddress != payout {
			t.Fatalf("PayoutWalletAddress = %v, want %s", got.PayoutWalletAddress, payout)
		}
		if got.PaymentProvider == nil || *got.PaymentProvider != "ONCHAIN" {
			t.Fatalf("PaymentProvider = %v, want ONCHAIN", got.PaymentProvider)
		}
		if got.PaymentTxHash == nil || *got.PaymentTxHash != payHash {
			t.Fatalf("PaymentTxHash = %v, want %s", got.PaymentTxHash, payHash)
		}
		if got.DeliveryTxHash == nil || *got.DeliveryTxHash != delHash {
			t.Fatalf("DeliveryTxHash = %v, want %s", got.DeliveryTxHash, delHash)
		}
		if got.RefundTxHash == nil || *got.RefundTxHash != refHash {
			t.Fatalf("RefundTxHash = %v, want %s", got.RefundTxHash, refHash)
		}
		if got.ReversalTxHash == nil || *got.ReversalTxHash != revHash {
			t.Fatalf("ReversalTxHash = %v, want %s", got.ReversalTxHash, revHash)
		}
		if got.RefundReason == nil || *got.RefundReason != "INVESTOR_REQUEST" {
			t.Fatalf("RefundReason = %v, want INVESTOR_REQUEST", got.RefundReason)
		}
		if len(got.Fees) != 1 || got.Fees[0].Code != "ENTRY" {
			t.Fatalf("Fees = %+v, want 1 ENTRY fee", got.Fees)
		}

		if _, err := GetIssuanceOrderByRef(ctx, seeded.ref, false, otherUser); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("other user GetIssuanceOrderByRef error = %v, want sql.ErrNoRows", err)
		}

		staffView, err := GetIssuanceOrderByRef(ctx, seeded.ref, true, otherUser)
		if err != nil || staffView.OrderRef != seeded.ref {
			t.Fatalf("staff GetIssuanceOrderByRef = (%+v, %v)", staffView, err)
		}

		ownList, err := ListIssuanceOrders(ctx, false, investor)
		if err != nil || len(ownList) != 1 || ownList[0].OrderRef != seeded.ref {
			t.Fatalf("ListIssuanceOrders owner = (%+v, %v)", ownList, err)
		}

		allList, err := ListIssuanceOrders(ctx, true, 0)
		if err != nil || len(allList) == 0 {
			t.Fatalf("ListIssuanceOrders staff = (%d, %v)", len(allList), err)
		}

		if _, err := ListIssuanceOrders(canceledCtx(), false, investor); err == nil {
			t.Fatal("expected error from ListIssuanceOrders with canceled context")
		}
		if _, err := getIssuanceOrderFees(canceledCtx(), int(seeded.id)); err == nil {
			t.Fatal("expected error from getIssuanceOrderFees with canceled context")
		}
	})
}

func TestGetOrderQuoteInputs(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	investor := env.createUser(t, "USER", "verified")
	otherUser := env.createUser(t, "USER", "verified")
	walletAddr := env.linkWallet(t, investor, "external")
	payoutAddr := lcAddr(lcNext())
	assetID, tokenAddr := env.createAsset(t, lcAssetOpts{tokenized: true, payoutWallet: payoutAddr})
	payHash := lcHash(lcNext())

	activeOrder := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusAwaitingPayment,
		quantity:        3,
		expiresInterval: "20 minutes",
		payoutWallet:    payoutAddr,
		withFee:         true,
		paymentProvider: "ONCHAIN",
		paymentTxHash:   payHash,
	})

	in, err := GetOrderQuoteInputs(ctx, activeOrder.ref, investor)
	if err != nil {
		t.Fatalf("GetOrderQuoteInputs: %v", err)
	}
	if in.OrderID != activeOrder.id || in.UserID != investor || in.AssetID != assetID || in.Quantity != 3 {
		t.Fatalf("unexpected quote inputs identity: %+v", in)
	}
	if in.ReservationExpired || in.ReservationExpiresAt.IsZero() {
		t.Fatalf("expected active reservation, got expired=%v at=%v", in.ReservationExpired, in.ReservationExpiresAt)
	}
	if !in.PayoutWalletAddress.Valid || in.PayoutWalletAddress.String != payoutAddr {
		t.Fatalf("PayoutWalletAddress = %+v, want %s", in.PayoutWalletAddress, payoutAddr)
	}
	if !in.SecurityTokenAddress.Valid || in.SecurityTokenAddress.String != tokenAddr {
		t.Fatalf("SecurityTokenAddress = %+v, want %s", in.SecurityTokenAddress, tokenAddr)
	}
	if !in.InvestorWallet.Valid || in.InvestorWallet.String != walletAddr || in.InvestorCustody.String != "external" {
		t.Fatalf("InvestorWallet = (%+v, %+v), want (%s, external)", in.InvestorWallet, in.InvestorCustody, walletAddr)
	}
	if !in.PaymentProvider.Valid || in.PaymentProvider.String != "ONCHAIN" || in.PaymentTxHash.String != payHash {
		t.Fatalf("payment = (%+v, %+v)", in.PaymentProvider, in.PaymentTxHash)
	}

	// Nullable columns all NULL (no wallet, untokenized draft asset, no reservation_expires_at, no payment).
	bareUser := env.createUser(t, "USER", "none")
	draftAssetID, _ := env.createAsset(t, lcAssetOpts{statusID: assetsDb.StatusDraft, tokenized: false})
	bareOrder := env.createOrder(t, lcOrderOpts{
		userID:   bareUser,
		assetID:  draftAssetID,
		statusID: OrderStatusCancelled,
	})
	bareIn, err := GetOrderQuoteInputs(ctx, bareOrder.ref, bareUser)
	if err != nil {
		t.Fatalf("GetOrderQuoteInputs nullable order: %v", err)
	}
	if bareIn.InvestorWallet.Valid || bareIn.SecurityTokenAddress.Valid || bareIn.PayoutWalletAddress.Valid || bareIn.PaymentProvider.Valid {
		t.Fatalf("expected nullable fields to be invalid: %+v", bareIn)
	}
	if !bareIn.ReservationExpiresAt.IsZero() {
		t.Fatalf("expected zero ReservationExpiresAt, got %v", bareIn.ReservationExpiresAt)
	}

	if _, err := GetOrderQuoteInputs(ctx, activeOrder.ref, otherUser); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("wrong user error = %v, want ErrOrderNotFound", err)
	}
	if _, err := GetOrderQuoteInputs(ctx, "ISS-UNKNOWN", investor); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("unknown ref error = %v, want ErrOrderNotFound", err)
	}
	if _, err := GetOrderQuoteInputs(canceledCtx(), activeOrder.ref, investor); err == nil {
		t.Fatal("expected error for canceled context")
	}
}

func TestLapsedOrdersAndMarkOrderExpired(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{tokenized: true})

	// Ensure no pre-existing overdue orders exist before checking the empty case.
	initialRefs, err := ListLapsedAwaitingPaymentOrders(ctx, 0)
	if err != nil || len(initialRefs) != 0 {
		t.Fatalf("initial lapsed orders = (%v, %v), want empty", initialRefs, err)
	}

	overdueOlder := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusAwaitingPayment,
		expiresInterval: "-30 minutes",
	})
	overdueNewer := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusAwaitingPayment,
		expiresInterval: "-10 minutes",
	})
	overdueButPaid := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusAwaitingPayment,
		expiresInterval: "-5 minutes",
		paymentProvider: "MANUAL",
		paymentAdminID:  admin,
	})
	futureOrder := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusAwaitingPayment,
		expiresInterval: "30 minutes",
	})
	cancelledOrder := env.createOrder(t, lcOrderOpts{
		userID:   investor,
		assetID:  assetID,
		statusID: OrderStatusCancelled,
	})

	limited, err := ListLapsedAwaitingPaymentOrders(ctx, 1)
	if err != nil || len(limited) != 1 || limited[0] != overdueOlder.ref {
		t.Fatalf("ListLapsedAwaitingPaymentOrders(limit=1) = (%v, %v), want [%s]", limited, err, overdueOlder.ref)
	}

	allLapsed, err := ListLapsedAwaitingPaymentOrders(ctx, 0)
	if err != nil || len(allLapsed) != 3 {
		t.Fatalf("ListLapsedAwaitingPaymentOrders(default) = (%v, %v), want 3 overdue awaiting orders", allLapsed, err)
	}

	// Expire the two genuinely unpaid overdue orders.
	for _, ord := range []lcSeededOrder{overdueOlder, overdueNewer} {
		marked, err := MarkOrderExpired(ctx, ord.ref)
		if err != nil || !marked {
			t.Fatalf("MarkOrderExpired(%s) = (%v, %v), want (true, nil)", ord.ref, marked, err)
		}
		st, _, _, _, _ := env.orderRowState(t, ord.id)
		if st != OrderStatusExpired {
			t.Fatalf("status of %s = %d, want EXPIRED (%d)", ord.ref, st, OrderStatusExpired)
		}
		if env.historyCount(t, ord.id) != 1 {
			t.Fatalf("expected 1 history row for %s", ord.ref)
		}
	}

	// Paid overdue order, future order, non-awaiting order, already-expired order, and unknown order are all skipped.
	for _, ref := range []string{overdueButPaid.ref, futureOrder.ref, cancelledOrder.ref, overdueOlder.ref, "ISS-DOES-NOT-EXIST"} {
		marked, err := MarkOrderExpired(ctx, ref)
		if err != nil || marked {
			t.Fatalf("MarkOrderExpired(%s) = (%v, %v), want (false, nil)", ref, marked, err)
		}
	}
	if st, _, _, _, _ := env.orderRowState(t, overdueButPaid.id); st != OrderStatusAwaitingPayment {
		t.Fatalf("paid order status changed to %d", st)
	}
	if st, _, _, _, _ := env.orderRowState(t, futureOrder.id); st != OrderStatusAwaitingPayment {
		t.Fatalf("future order status changed to %d", st)
	}

	if _, err := ListLapsedAwaitingPaymentOrders(canceledCtx(), 10); err == nil {
		t.Fatal("expected error from ListLapsedAwaitingPaymentOrders with canceled context")
	}
	if _, err := MarkOrderExpired(canceledCtx(), futureOrder.ref); err == nil {
		t.Fatal("expected error from MarkOrderExpired with canceled context")
	}
}

func TestCancelIssuanceOrderLifecycle(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	owner := env.createUser(t, "USER", "verified")
	stranger := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{tokenized: true})

	t.Run("owner inspects and commits cancellation, replay is idempotent", func(t *testing.T) {
		ord := env.createOrder(t, lcOrderOpts{
			userID:          owner,
			assetID:         assetID,
			statusID:        OrderStatusAwaitingPayment,
			expiresInterval: "15 minutes",
		})

		already, gotOwner, err := InspectCancelIssuanceOrder(ctx, ord.ref, owner, false)
		if err != nil || already || gotOwner != owner {
			t.Fatalf("InspectCancelIssuanceOrder = (%v, %d, %v)", already, gotOwner, err)
		}

		if err := CommitCancelIssuanceOrder(ctx, ord.ref, owner); err != nil {
			t.Fatalf("CommitCancelIssuanceOrder: %v", err)
		}
		if st, _, _, _, _ := env.orderRowState(t, ord.id); st != OrderStatusCancelled {
			t.Fatalf("status = %d, want CANCELLED", st)
		}
		if env.historyCount(t, ord.id) != 1 {
			t.Fatalf("expected 1 history row after cancel")
		}

		// Idempotent replay on both inspect and commit.
		already, gotOwner, err = InspectCancelIssuanceOrder(ctx, ord.ref, owner, false)
		if err != nil || !already || gotOwner != owner {
			t.Fatalf("replayed InspectCancelIssuanceOrder = (%v, %d, %v)", already, gotOwner, err)
		}
		if err := CommitCancelIssuanceOrder(ctx, ord.ref, owner); err != nil {
			t.Fatalf("replayed CommitCancelIssuanceOrder: %v", err)
		}
		if env.historyCount(t, ord.id) != 1 {
			t.Fatalf("expected still 1 history row after idempotent replay")
		}
	})

	t.Run("admin cancels on behalf of investor, non-owner is forbidden", func(t *testing.T) {
		ord := env.createOrder(t, lcOrderOpts{
			userID:          owner,
			assetID:         assetID,
			statusID:        OrderStatusAwaitingPayment,
			expiresInterval: "15 minutes",
		})

		if _, _, err := InspectCancelIssuanceOrder(ctx, ord.ref, stranger, false); !errors.Is(err, ErrOrderForbidden) {
			t.Fatalf("stranger InspectCancelIssuanceOrder = %v, want ErrOrderForbidden", err)
		}

		already, gotOwner, err := InspectCancelIssuanceOrder(ctx, ord.ref, admin, true)
		if err != nil || already || gotOwner != owner {
			t.Fatalf("admin InspectCancelIssuanceOrder = (%v, %d, %v)", already, gotOwner, err)
		}
		if err := CommitCancelIssuanceOrder(ctx, ord.ref, admin); err != nil {
			t.Fatalf("admin CommitCancelIssuanceOrder: %v", err)
		}
	})

	t.Run("not found, paid, expired, and non-awaiting orders are rejected", func(t *testing.T) {
		if _, _, err := InspectCancelIssuanceOrder(ctx, "ISS-MISSING", owner, false); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing inspect = %v, want ErrOrderNotFound", err)
		}
		if err := CommitCancelIssuanceOrder(ctx, "ISS-MISSING", owner); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing commit = %v, want ErrOrderNotFound", err)
		}

		paidAwaiting := env.createOrder(t, lcOrderOpts{
			userID:          owner,
			assetID:         assetID,
			statusID:        OrderStatusAwaitingPayment,
			expiresInterval: "15 minutes",
			paymentProvider: "ONCHAIN",
		})
		expiredAwaiting := env.createOrder(t, lcOrderOpts{
			userID:          owner,
			assetID:         assetID,
			statusID:        OrderStatusAwaitingPayment,
			expiresInterval: "-5 minutes",
		})
		confirmed := env.createOrder(t, lcOrderOpts{
			userID:   owner,
			assetID:  assetID,
			statusID: OrderStatusPaymentConfirmed,
		})

		for _, ord := range []lcSeededOrder{paidAwaiting, expiredAwaiting, confirmed} {
			if _, _, err := InspectCancelIssuanceOrder(ctx, ord.ref, owner, false); !errors.Is(err, ErrOrderCannotCancel) {
				t.Fatalf("InspectCancelIssuanceOrder(%s) = %v, want ErrOrderCannotCancel", ord.ref, err)
			}
			if err := CommitCancelIssuanceOrder(ctx, ord.ref, owner); !errors.Is(err, ErrOrderCannotCancel) {
				t.Fatalf("CommitCancelIssuanceOrder(%s) = %v, want ErrOrderCannotCancel", ord.ref, err)
			}
		}

		if _, _, err := InspectCancelIssuanceOrder(canceledCtx(), confirmed.ref, owner, false); err == nil {
			t.Fatal("expected error from InspectCancelIssuanceOrder with canceled context")
		}
	})
}

func TestInspectRetryDelivery(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	investor := env.createUser(t, "USER", "verified")
	walletAddr := env.linkWallet(t, investor, "external")
	assetID, tokenAddr := env.createAsset(t, lcAssetOpts{tokenized: true, totalShares: 750})
	delHash := lcHash(lcNext())

	ord := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusDeliveryFailed,
		quantity:        6,
		deliveryTxHash:  delHash,
		paymentProvider: "ONCHAIN",
	})

	if _, err := InspectRetryDelivery(canceledCtx(), ord.ref); err == nil {
		t.Fatal("expected error for canceled context")
	}

	got, err := InspectRetryDelivery(ctx, ord.ref)
	if err != nil {
		t.Fatalf("InspectRetryDelivery(%s): %v", ord.ref, err)
	}
	if got.OrderID != ord.id || got.AssetID != assetID || got.Quantity != 6 || got.StatusID != OrderStatusDeliveryFailed {
		t.Fatalf("unexpected RetryInspectionDTO: %+v", got)
	}
	if got.PaymentProvider != "ONCHAIN" || got.DeliveryTxHash.String != delHash {
		t.Fatalf("unexpected payment/hash: %+v", got)
	}
	if got.TokenAddress.String != tokenAddr || got.InvestorWallet.String != walletAddr || got.TotalShares != 750 {
		t.Fatalf("unexpected asset/wallet fields: %+v", got)
	}

	if _, err := InspectRetryDelivery(ctx, "ISS-UNKNOWN"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("unknown ref error = %v, want ErrOrderNotFound", err)
	}
}

func TestCommitRetryDelivery(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{tokenized: true})

	t.Run("resets DELIVERY_FAILED without tx hash to PAYMENT_CONFIRMED", func(t *testing.T) {
		ord := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusDeliveryFailed,
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		needsDeliver, err := CommitRetryDelivery(ctx, ord.ref, admin, false)
		if err != nil || !needsDeliver {
			t.Fatalf("CommitRetryDelivery = (%v, %v), want (true, nil)", needsDeliver, err)
		}
		st, delHash, _, _, _ := env.orderRowState(t, ord.id)
		if st != OrderStatusPaymentConfirmed || delHash.Valid {
			t.Fatalf("state = (%d, %+v), want PAYMENT_CONFIRMED with NULL hash", st, delHash)
		}
		if env.historyCount(t, ord.id) != 1 {
			t.Fatalf("expected 1 retry history row")
		}

		noPaymentOrd := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: OrderStatusDeliveryFailed,
		})
		if _, err := CommitRetryDelivery(ctx, noPaymentOrd.ref, admin, false); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("CommitRetryDelivery without payment provider = %v, want ErrOrderCannotRetryDelivery", err)
		}
	})

	t.Run("clears stale delivery_tx_hash on unconfirmed DELIVERY_IN_PROGRESS", func(t *testing.T) {
		ord := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusDeliveryInProgress,
			deliveryTxHash:  lcHash(lcNext()),
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		needsDeliver, err := CommitRetryDelivery(ctx, ord.ref, admin, false)
		if err != nil || !needsDeliver {
			t.Fatalf("CommitRetryDelivery = (%v, %v), want (true, nil)", needsDeliver, err)
		}
		st, delHash, _, _, _ := env.orderRowState(t, ord.id)
		if st != OrderStatusPaymentConfirmed || delHash.Valid {
			t.Fatalf("state = (%d, %+v), want PAYMENT_CONFIRMED with NULL hash", st, delHash)
		}
	})

	t.Run("finalizes order to CLOSED when previous delivery tx was confirmed on-chain", func(t *testing.T) {
		txHash := lcHash(lcNext())
		ord := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusDeliveryFailed,
			deliveryTxHash:  txHash,
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		needsDeliver, err := CommitRetryDelivery(ctx, ord.ref, admin, true)
		if err != nil || needsDeliver {
			t.Fatalf("CommitRetryDelivery confirmed = (%v, %v), want (false, nil)", needsDeliver, err)
		}
		st, delHash, _, _, _ := env.orderRowState(t, ord.id)
		if st != OrderStatusClosed || delHash.String != txHash {
			t.Fatalf("state = (%d, %+v), want CLOSED with %s", st, delHash, txHash)
		}
		if env.historyCount(t, ord.id) != 2 {
			t.Fatalf("expected 2 history rows (DELIVERED + CLOSED), got %d", env.historyCount(t, ord.id))
		}
	})

	t.Run("handles PAYMENT_CONFIRMED with and without hash, settled orders, and errors", func(t *testing.T) {
		cleanConfirmed := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusPaymentConfirmed,
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		needsDeliver, err := CommitRetryDelivery(ctx, cleanConfirmed.ref, admin, false)
		if err != nil || !needsDeliver || env.historyCount(t, cleanConfirmed.id) != 0 {
			t.Fatalf("cleanConfirmed = (%v, %v)", needsDeliver, err)
		}

		staleHashConfirmed := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusPaymentConfirmed,
			deliveryTxHash:  lcHash(lcNext()),
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		needsDeliver, err = CommitRetryDelivery(ctx, staleHashConfirmed.ref, admin, false)
		if err != nil || !needsDeliver {
			t.Fatalf("staleHashConfirmed = (%v, %v)", needsDeliver, err)
		}
		if _, delHash, _, _, _ := env.orderRowState(t, staleHashConfirmed.id); delHash.Valid {
			t.Fatalf("expected stale hash cleared, got %+v", delHash)
		}

		for _, settledStatus := range []int{OrderStatusDelivered, OrderStatusClosed} {
			ord := env.createOrder(t, lcOrderOpts{
				userID:   investor,
				assetID:  assetID,
				statusID: settledStatus,
			})
			needsDeliver, err := CommitRetryDelivery(ctx, ord.ref, admin, false)
			if err != nil || needsDeliver {
				t.Fatalf("settled status %d = (%v, %v), want (false, nil)", settledStatus, needsDeliver, err)
			}
		}

		unpaid := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: OrderStatusAwaitingPayment,
		})
		if _, err := CommitRetryDelivery(ctx, unpaid.ref, admin, false); !errors.Is(err, ErrOrderCannotRetryDelivery) {
			t.Fatalf("unpaid CommitRetryDelivery = %v, want ErrOrderCannotRetryDelivery", err)
		}
		if _, err := CommitRetryDelivery(ctx, "ISS-MISSING", admin, false); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing CommitRetryDelivery = %v, want ErrOrderNotFound", err)
		}
	})
}

func TestInspectRefundOrder(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	investor := env.createUser(t, "USER", "verified")
	walletAddr := env.linkWallet(t, investor, "external")
	assetID, tokenAddr := env.createAsset(t, lcAssetOpts{statusID: assetsDb.StatusFundraising, tokenized: true})
	refHash := lcHash(lcNext())
	revHash := lcHash(lcNext())

	onchainOrd := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusRefundPending,
		quantity:        5,
		withFee:         true,
		refundTxHash:    refHash,
		reversalTxHash:  revHash,
		refundReason:    "PLATFORM",
		paymentProvider: "ONCHAIN",
	})

	got, err := InspectRefundOrder(ctx, onchainOrd.ref)
	if err != nil {
		t.Fatalf("InspectRefundOrder: %v", err)
	}
	if got.OrderID != onchainOrd.id || got.UserID != investor || got.AssetID != assetID || got.AssetStatusID != assetsDb.StatusFundraising {
		t.Fatalf("unexpected RefundInspectionDTO identity: %+v", got)
	}
	if got.PaymentProvider != "ONCHAIN" || got.RefundTxHash.String != refHash || got.ReversalTxHash.String != revHash {
		t.Fatalf("unexpected refund hashes/provider: %+v", got)
	}
	if got.TokenAddress.String != tokenAddr || got.InvestorWallet.String != walletAddr {
		t.Fatalf("unexpected token/wallet: %+v", got)
	}
	if got.GrossAmount != "1000.00" || got.AmountDue != "1020.00" || got.CurrencyCode != "EUR" {
		t.Fatalf("unexpected amounts: %+v", got)
	}

	// Without a PAYMENT row, PaymentProvider is empty rather than defaulting to MANUAL.
	unpaidOrd := env.createOrder(t, lcOrderOpts{
		userID:   investor,
		assetID:  assetID,
		statusID: OrderStatusAwaitingPayment,
	})
	unpaidInfo, err := InspectRefundOrder(ctx, unpaidOrd.ref)
	if err != nil || unpaidInfo.PaymentProvider != "" {
		t.Fatalf("unpaid InspectRefundOrder = (%+v, %v), want empty provider", unpaidInfo, err)
	}

	if _, err := InspectRefundOrder(ctx, "ISS-MISSING"); !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("missing InspectRefundOrder = %v, want ErrOrderNotFound", err)
	}
	if _, err := InspectRefundOrder(canceledCtx(), onchainOrd.ref); err == nil {
		t.Fatal("expected error for canceled context")
	}
}

func TestEscrowRefundPreparationAndHashTracking(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{tokenized: true})

	t.Run("prepares escrow refund, tracks hash, and clears reverted hash when requested", func(t *testing.T) {
		ord := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusDeliveryFailed,
			paymentProvider: "ONCHAIN",
		})

		orderID, existingHash, err := PrepareEscrowRefund(ctx, ord.ref, "PLATFORM", admin, false)
		if err != nil || orderID != ord.id || existingHash != "" {
			t.Fatalf("PrepareEscrowRefund = (%d, %q, %v)", orderID, existingHash, err)
		}
		st, _, refHash, _, reason := env.orderRowState(t, ord.id)
		if st != OrderStatusRefundPending || refHash.Valid || reason.String != "PLATFORM" {
			t.Fatalf("state = (%d, %+v, %+v)", st, refHash, reason)
		}
		if env.historyCount(t, ord.id) != 1 {
			t.Fatalf("expected 1 history row")
		}

		firstHash := lcHash(lcNext())
		if err := RecordEscrowRefundHash(ctx, ord.id, firstHash); err != nil {
			t.Fatalf("RecordEscrowRefundHash: %v", err)
		}
		if err := RecordEscrowRefundHash(ctx, ord.id, lcHash(lcNext())); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("duplicate RecordEscrowRefundHash = %v, want ErrOrderCannotRefund", err)
		}

		// Calling PrepareEscrowRefund without clearRevertedHash returns existingHash without adding history.
		_, existingHash, err = PrepareEscrowRefund(ctx, ord.ref, "PLATFORM", admin, false)
		if err != nil || existingHash != firstHash || env.historyCount(t, ord.id) != 1 {
			t.Fatalf("re-prepare without clear = (%q, %v)", existingHash, err)
		}

		// Calling PrepareEscrowRefund with clearRevertedHash clears refund_tx_hash so a new hash can be recorded.
		_, existingHash, err = PrepareEscrowRefund(ctx, ord.ref, "INVESTOR_REQUEST", admin, true)
		if err != nil || existingHash != "" {
			t.Fatalf("re-prepare with clear = (%q, %v)", existingHash, err)
		}
		_, _, refHash, _, reason = env.orderRowState(t, ord.id)
		if refHash.Valid || reason.String != "INVESTOR_REQUEST" {
			t.Fatalf("expected cleared hash and updated reason, got (%+v, %+v)", refHash, reason)
		}

		secondHash := lcHash(lcNext())
		if err := RecordEscrowRefundHash(ctx, ord.id, secondHash); err != nil {
			t.Fatalf("RecordEscrowRefundHash after clear: %v", err)
		}
	})

	t.Run("idempotent on REFUNDED and rejects invalid statuses or missing orders", func(t *testing.T) {
		refunded := env.createOrder(t, lcOrderOpts{
			userID:       investor,
			assetID:      assetID,
			statusID:     OrderStatusRefunded,
			refundReason: "PLATFORM",
		})
		id, existing, err := PrepareEscrowRefund(ctx, refunded.ref, "PLATFORM", admin, false)
		if err != nil || id != refunded.id || existing != "" {
			t.Fatalf("PrepareEscrowRefund on REFUNDED = (%d, %q, %v)", id, existing, err)
		}

		closedOrd := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: OrderStatusClosed,
		})
		if _, _, err := PrepareEscrowRefund(ctx, closedOrd.ref, "PLATFORM", admin, false); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("PrepareEscrowRefund on CLOSED = %v, want ErrOrderCannotRefund", err)
		}
		if _, _, err := PrepareEscrowRefund(ctx, "ISS-MISSING", "PLATFORM", admin, false); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("PrepareEscrowRefund missing = %v, want ErrOrderNotFound", err)
		}
		if err := RecordEscrowRefundHash(canceledCtx(), closedOrd.id, lcHash(lcNext())); err == nil {
			t.Fatal("expected error from RecordEscrowRefundHash with canceled context")
		}
	})
}

func TestShareReversalPreparationHashAndFailure(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	fundraisingAsset, _ := env.createAsset(t, lcAssetOpts{statusID: assetsDb.StatusFundraising, tokenized: true})
	fundedAsset, _ := env.createAsset(t, lcAssetOpts{statusID: assetsDb.StatusFunded, tokenized: true})

	t.Run("prepares reversal from CLOSED, records burn hash, handles network vs local failure, and retries", func(t *testing.T) {
		ord := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         fundraisingAsset,
			statusID:        OrderStatusClosed,
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})

		orderID, existingHash, err := PrepareShareReversal(ctx, fundraisingAsset, ord.ref, admin, false)
		if err != nil || orderID != ord.id || existingHash != "" {
			t.Fatalf("PrepareShareReversal = (%d, %q, %v)", orderID, existingHash, err)
		}
		st, _, _, revHash, _ := env.orderRowState(t, ord.id)
		if st != OrderStatusReversalInProgress || revHash.Valid {
			t.Fatalf("state = (%d, %+v), want REVERSAL_IN_PROGRESS", st, revHash)
		}

		burnHash1 := lcHash(lcNext())
		if err := RecordReversalHash(ctx, ord.id, burnHash1); err != nil {
			t.Fatalf("RecordReversalHash: %v", err)
		}
		if err := RecordReversalHash(ctx, ord.id, lcHash(lcNext())); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("duplicate RecordReversalHash = %v, want ErrOrderCannotRefund", err)
		}

		// Re-inspecting without clearing returns existing burn hash.
		_, existingHash, err = PrepareShareReversal(ctx, fundraisingAsset, ord.ref, admin, false)
		if err != nil || existingHash != burnHash1 {
			t.Fatalf("re-prepare reversal without clear = (%q, %v)", existingHash, err)
		}

		// Local send failure (reachedNetwork = false) clears reversal_tx_hash and sets REVERSAL_FAILED.
		if err := FailShareReversal(ctx, ord.ref, false, "rpc unreachable", admin); err != nil {
			t.Fatalf("FailShareReversal(reachedNetwork=false): %v", err)
		}
		st, _, _, revHash, _ = env.orderRowState(t, ord.id)
		if st != OrderStatusReversalFailed || revHash.Valid {
			t.Fatalf("after local fail state = (%d, %+v), want REVERSAL_FAILED with NULL hash", st, revHash)
		}

		// Calling FailShareReversal when no longer REVERSAL_IN_PROGRESS is a no-op.
		if err := FailShareReversal(ctx, ord.ref, false, "ignored", admin); err != nil {
			t.Fatalf("idempotent FailShareReversal: %v", err)
		}

		// Retry from REVERSAL_FAILED, record burn hash, then fail on-chain (reachedNetwork = true) preserving hash.
		if _, _, err := PrepareShareReversal(ctx, fundraisingAsset, ord.ref, admin, false); err != nil {
			t.Fatalf("PrepareShareReversal from REVERSAL_FAILED: %v", err)
		}
		burnHash2 := lcHash(lcNext())
		if err := RecordReversalHash(ctx, ord.id, burnHash2); err != nil {
			t.Fatalf("RecordReversalHash 2: %v", err)
		}
		if err := FailShareReversal(ctx, ord.ref, true, "burn reverted on-chain", admin); err != nil {
			t.Fatalf("FailShareReversal(reachedNetwork=true): %v", err)
		}
		st, _, _, revHash, _ = env.orderRowState(t, ord.id)
		if st != OrderStatusReversalFailed || revHash.String != burnHash2 {
			t.Fatalf("after on-chain fail state = (%d, %+v), want REVERSAL_FAILED keeping %s", st, revHash, burnHash2)
		}

		// Clearing a reverted burn hash transitions back to REVERSAL_IN_PROGRESS with NULL hash.
		_, existingHash, err = PrepareShareReversal(ctx, fundraisingAsset, ord.ref, admin, true)
		if err != nil || existingHash != "" {
			t.Fatalf("PrepareShareReversal(clearRevertedHash=true) = (%q, %v)", existingHash, err)
		}
		st, _, _, revHash, _ = env.orderRowState(t, ord.id)
		if st != OrderStatusReversalInProgress || revHash.Valid {
			t.Fatalf("after clearRevertedHash state = (%d, %+v)", st, revHash)
		}
	})

	t.Run("rejects funded assets, unknown ids, and ineligible statuses; idempotent on REFUNDED", func(t *testing.T) {
		fundedOrd := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  fundedAsset,
			statusID: OrderStatusClosed,
		})
		if _, _, err := PrepareShareReversal(ctx, fundedAsset, fundedOrd.ref, admin, false); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("funded asset PrepareShareReversal = %v, want ErrOrderCannotRefund", err)
		}

		if _, _, err := PrepareShareReversal(ctx, 999999, fundedOrd.ref, admin, false); !errors.Is(err, locks.ErrOrderAssetNotFound) {
			t.Fatalf("unknown asset PrepareShareReversal = %v, want ErrOrderAssetNotFound", err)
		}
		if _, _, err := PrepareShareReversal(ctx, fundraisingAsset, "ISS-MISSING", admin, false); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("unknown order PrepareShareReversal = %v, want ErrOrderNotFound", err)
		}

		unpaid := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  fundraisingAsset,
			statusID: OrderStatusAwaitingPayment,
		})
		if _, _, err := PrepareShareReversal(ctx, fundraisingAsset, unpaid.ref, admin, false); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("unpaid PrepareShareReversal = %v, want ErrOrderCannotRefund", err)
		}

		refunded := env.createOrder(t, lcOrderOpts{
			userID:       investor,
			assetID:      fundraisingAsset,
			statusID:     OrderStatusRefunded,
			refundReason: "PLATFORM",
		})
		if id, existing, err := PrepareShareReversal(ctx, fundraisingAsset, refunded.ref, admin, false); err != nil || id != refunded.id || existing != "" {
			t.Fatalf("refunded PrepareShareReversal = (%d, %q, %v)", id, existing, err)
		}

		if err := FailShareReversal(ctx, "ISS-MISSING", false, "err", admin); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing FailShareReversal = %v, want ErrOrderNotFound", err)
		}
		if err := RecordReversalHash(canceledCtx(), unpaid.id, lcHash(lcNext())); err == nil {
			t.Fatal("expected error from RecordReversalHash with canceled context")
		}
	})
}

func TestCommitManualUndeliveredRefund(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{tokenized: true})

	t.Run("guard rails: unknown order, already refunded, and ineligible status", func(t *testing.T) {
		if err := CommitManualUndeliveredRefund(ctx, "ISS-MISSING", "PLATFORM", admin); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing order = %v, want ErrOrderNotFound", err)
		}

		alreadyRefunded := env.createOrder(t, lcOrderOpts{
			userID:       investor,
			assetID:      assetID,
			statusID:     OrderStatusRefunded,
			refundReason: "PLATFORM",
		})
		if err := CommitManualUndeliveredRefund(ctx, alreadyRefunded.ref, "PLATFORM", admin); err != nil {
			t.Fatalf("idempotent already refunded: %v", err)
		}

		closedOrd := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: OrderStatusClosed,
		})
		if err := CommitManualUndeliveredRefund(ctx, closedOrd.ref, "PLATFORM", admin); !errors.Is(err, ErrOrderCannotRefund) {
			t.Fatalf("closed order = %v, want ErrOrderCannotRefund", err)
		}
	})

	t.Run("PLATFORM refunds AmountDue and INVESTOR_REQUEST refunds GrossAmount", func(t *testing.T) {
		platformOrd := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusPaymentConfirmed,
			quantity:        5,
			withFee:         true,
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		if err := CommitManualUndeliveredRefund(ctx, platformOrd.ref, "PLATFORM", admin); err != nil {
			t.Errorf("CommitManualUndeliveredRefund(PLATFORM): %v", err)
		} else {
			st, _, _, _, reason := env.orderRowState(t, platformOrd.id)
			if st != OrderStatusRefunded || reason.String != "PLATFORM" {
				t.Fatalf("platform refund state = (%d, %+v)", st, reason)
			}
			var amount string
			if err := env.db.QueryRow(`SELECT amount::text FROM iss.issuance_order_payments WHERE order_id = $1 AND kind = 'REFUND'`, platformOrd.id).Scan(&amount); err != nil || amount != "1020.00" {
				t.Fatalf("platform refund amount = (%q, %v), want 1020.00", amount, err)
			}
		}

		investorReqOrd := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusDeliveryFailed,
			quantity:        5,
			withFee:         true,
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		if err := CommitManualUndeliveredRefund(ctx, investorReqOrd.ref, "INVESTOR_REQUEST", admin); err != nil {
			t.Errorf("CommitManualUndeliveredRefund(INVESTOR_REQUEST): %v", err)
		} else {
			var amount string
			if err := env.db.QueryRow(`SELECT amount::text FROM iss.issuance_order_payments WHERE order_id = $1 AND kind = 'REFUND'`, investorReqOrd.id).Scan(&amount); err != nil || amount != "1000.00" {
				t.Fatalf("investor request refund amount = (%q, %v), want 1000.00", amount, err)
			}
		}
	})
}

func TestCompleteEscrowRefundAndCompleteShareReversal(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{tokenized: true})

	t.Run("CompleteEscrowRefund guard rails and completion", func(t *testing.T) {
		if err := CompleteEscrowRefund(ctx, "ISS-MISSING", "PLATFORM", lcHash(lcNext()), admin); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing CompleteEscrowRefund = %v, want ErrOrderNotFound", err)
		}

		alreadyRefunded := env.createOrder(t, lcOrderOpts{
			userID:       investor,
			assetID:      assetID,
			statusID:     OrderStatusRefunded,
			refundReason: "PLATFORM",
		})
		if err := CompleteEscrowRefund(ctx, alreadyRefunded.ref, "PLATFORM", lcHash(lcNext()), admin); err != nil {
			t.Fatalf("idempotent CompleteEscrowRefund: %v", err)
		}

		refHash := lcHash(lcNext())
		pendingOrd := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusRefundPending,
			refundTxHash:    refHash,
			refundReason:    "PLATFORM",
			paymentProvider: "ONCHAIN",
		})
		if err := CompleteEscrowRefund(ctx, pendingOrd.ref, "PLATFORM", refHash, admin); err != nil {
			t.Errorf("CompleteEscrowRefund: %v", err)
		} else {
			st, _, gotHash, _, reason := env.orderRowState(t, pendingOrd.id)
			if st != OrderStatusRefunded || gotHash.String != refHash || reason.String != "PLATFORM" {
				t.Fatalf("escrow refund state = (%d, %+v, %+v)", st, gotHash, reason)
			}
		}
	})

	t.Run("CompleteShareReversal guard rails and completion", func(t *testing.T) {
		if err := CompleteShareReversal(ctx, "ISS-MISSING", "PLATFORM", lcHash(lcNext()), admin); !errors.Is(err, ErrOrderNotFound) {
			t.Fatalf("missing CompleteShareReversal = %v, want ErrOrderNotFound", err)
		}

		alreadyRefunded := env.createOrder(t, lcOrderOpts{
			userID:       investor,
			assetID:      assetID,
			statusID:     OrderStatusRefunded,
			refundReason: "PLATFORM",
		})
		if err := CompleteShareReversal(ctx, alreadyRefunded.ref, "PLATFORM", lcHash(lcNext()), admin); err != nil {
			t.Fatalf("idempotent CompleteShareReversal: %v", err)
		}

		for _, reason := range []string{"PLATFORM", "INVESTOR_REQUEST"} {
			burnHash := lcHash(lcNext())
			revOrd := env.createOrder(t, lcOrderOpts{
				userID:          investor,
				assetID:         assetID,
				statusID:        OrderStatusReversalInProgress,
				quantity:        5,
				withFee:         true,
				reversalTxHash:  burnHash,
				paymentProvider: "MANUAL",
				paymentAdminID:  admin,
			})
			if err := CompleteShareReversal(ctx, revOrd.ref, reason, burnHash, admin); err != nil {
				t.Errorf("CompleteShareReversal(%s): %v", reason, err)
			} else {
				st, _, _, gotRevHash, gotReason := env.orderRowState(t, revOrd.id)
				if st != OrderStatusRefunded || gotRevHash.String != burnHash || gotReason.String != reason {
					t.Fatalf("share reversal state = (%d, %+v, %+v)", st, gotRevHash, gotReason)
				}
			}
		}

		// Automated recovery (adminUserID=0, empty reason) resolves reason and recorded_by_user_id from payment/history.
		autoBurnHash := lcHash(lcNext())
		autoRevOrd := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusReversalInProgress,
			quantity:        3,
			withFee:         true,
			reversalTxHash:  autoBurnHash,
			paymentProvider: "MANUAL",
			paymentAdminID:  admin,
		})
		if err := CompleteShareReversal(ctx, autoRevOrd.ref, "", autoBurnHash, 0); err != nil {
			t.Fatalf("CompleteShareReversal(automated recovery): %v", err)
		}
		st, _, _, gotRevHash, gotReason := env.orderRowState(t, autoRevOrd.id)
		if st != OrderStatusRefunded || gotRevHash.String != autoBurnHash || gotReason.String != "PLATFORM" {
			t.Fatalf("automated reversal state = (%d, %+v, %+v)", st, gotRevHash, gotReason)
		}
	})
}

func TestLifecycleConstraintLegacyAndLockErrors(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{statusID: assetsDb.StatusFundraising, tokenized: true})

	t.Run("legacy order without amounts reads empty strings and surfaces scan errors on locked mutations", func(t *testing.T) {
		legacyRef := fmt.Sprintf("ISS-LEG-%06d", lcNext())
		if _, err := env.db.Exec(`
			INSERT INTO iss.issuance_orders (user_id, asset_id, quantity, status_id, order_reference)
			VALUES ($1, $2, 3, $3, $4)`,
			investor, assetID, OrderStatusCreated, legacyRef,
		); err != nil {
			t.Fatalf("insert legacy null-amounts order: %v", err)
		}

		dto, err := GetIssuanceOrderByRef(ctx, legacyRef, false, investor)
		if err != nil {
			t.Fatalf("GetIssuanceOrderByRef(legacy): %v", err)
		}
		if dto.UnitPrice != "" || dto.GrossAmount != "" || dto.FeeAmount != "" || dto.AmountDue != "" {
			t.Fatalf("expected empty amount strings for legacy order, got %+v", dto)
		}
		if _, err := GetIssuanceOrderByRef(canceledCtx(), legacyRef, false, investor); err == nil {
			t.Fatal("expected error from GetIssuanceOrderByRef with canceled context")
		}

		if _, err := MarkOrderExpired(ctx, legacyRef); err == nil {
			t.Fatal("expected scan error from MarkOrderExpired on null-amounts order")
		}
		if err := CommitCancelIssuanceOrder(ctx, legacyRef, investor); err == nil {
			t.Fatal("expected scan error from CommitCancelIssuanceOrder on null-amounts order")
		}
		if _, err := CommitRetryDelivery(ctx, legacyRef, admin, false); err == nil {
			t.Fatal("expected scan error from CommitRetryDelivery on null-amounts order")
		}
		if err := CommitManualUndeliveredRefund(ctx, legacyRef, "PLATFORM", admin); err == nil {
			t.Fatal("expected scan error from CommitManualUndeliveredRefund on null-amounts order")
		}
		if _, _, err := PrepareEscrowRefund(ctx, legacyRef, "PLATFORM", admin, false); err == nil {
			t.Fatal("expected scan error from PrepareEscrowRefund on null-amounts order")
		}
		if err := CompleteEscrowRefund(ctx, legacyRef, "PLATFORM", lcHash(lcNext()), admin); err == nil {
			t.Fatal("expected scan error from CompleteEscrowRefund on null-amounts order")
		}
		if _, _, err := PrepareShareReversal(ctx, assetID, legacyRef, admin, false); err == nil {
			t.Fatal("expected scan error from PrepareShareReversal on null-amounts order")
		}
		if err := FailShareReversal(ctx, legacyRef, false, "err", admin); err == nil {
			t.Fatal("expected scan error from FailShareReversal on null-amounts order")
		}
		if err := CompleteShareReversal(ctx, legacyRef, "PLATFORM", lcHash(lcNext()), admin); err == nil {
			t.Fatal("expected scan error from CompleteShareReversal on null-amounts order")
		}
	})

	t.Run("foreign key and check constraint violations roll back cleanly", func(t *testing.T) {
		const unknownActorID = 999999

		retryConfirmed := env.createOrder(t, lcOrderOpts{
			userID:         investor,
			assetID:        assetID,
			statusID:       OrderStatusDeliveryFailed,
			deliveryTxHash: lcHash(lcNext()),
		})
		if _, err := CommitRetryDelivery(ctx, retryConfirmed.ref, unknownActorID, true); err == nil {
			t.Fatal("expected FK error from CommitRetryDelivery(alreadyConfirmedOnChain=true) with invalid actor")
		}
		if _, err := CommitRetryDelivery(ctx, retryConfirmed.ref, unknownActorID, false); err == nil {
			t.Fatal("expected FK error from CommitRetryDelivery(alreadyConfirmedOnChain=false) with invalid actor")
		}

		escrowOrd := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusDeliveryFailed,
			paymentProvider: "ONCHAIN",
		})
		if _, _, err := PrepareEscrowRefund(ctx, escrowOrd.ref, "INVALID_REASON", admin, true); err == nil {
			t.Fatal("expected check constraint error from PrepareEscrowRefund(clearRevertedHash=true)")
		}
		if _, _, err := PrepareEscrowRefund(ctx, escrowOrd.ref, "INVALID_REASON", admin, false); err == nil {
			t.Fatal("expected check constraint error from PrepareEscrowRefund(clearRevertedHash=false)")
		}
		if _, _, err := PrepareEscrowRefund(ctx, escrowOrd.ref, "PLATFORM", unknownActorID, false); err == nil {
			t.Fatal("expected FK error from PrepareEscrowRefund with invalid actor")
		}

		closedOrd := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: OrderStatusClosed,
		})
		if _, _, err := PrepareShareReversal(ctx, assetID, closedOrd.ref, unknownActorID, false); err == nil {
			t.Fatal("expected FK error from PrepareShareReversal with invalid actor")
		}
	})

	t.Run("lock timeouts inside transactions surface underlying errors", func(t *testing.T) {
		withStatusLocked := func(statusID int, fn func(context.Context)) {
			t.Helper()
			tx, err := env.db.Begin()
			if err != nil {
				t.Fatalf("begin lock tx: %v", err)
			}
			defer func() { _ = tx.Rollback() }()

			var one int
			if err := tx.QueryRow(`SELECT 1 FROM iss.issuance_order_statuses WHERE id = $1 FOR UPDATE`, statusID).Scan(&one); err != nil {
				t.Fatalf("lock status %d: %v", statusID, err)
			}
			shortCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
			defer cancel()
			fn(shortCtx)
		}

		overdueOrd := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusAwaitingPayment,
			expiresInterval: "-5 minutes",
		})

		// Lock the order row itself to exercise non-ErrOrderNotFound error from LockIssuanceOrder in MarkOrderExpired.
		func() {
			tx, err := env.db.Begin()
			if err != nil {
				t.Fatalf("begin order lock tx: %v", err)
			}
			defer func() { _ = tx.Rollback() }()
			var one int
			if err := tx.QueryRow(`SELECT 1 FROM iss.issuance_orders WHERE id = $1 FOR UPDATE`, overdueOrd.id).Scan(&one); err != nil {
				t.Fatalf("lock order: %v", err)
			}
			shortCtx, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
			defer cancel()
			if _, err := MarkOrderExpired(shortCtx, overdueOrd.ref); err == nil {
				t.Fatal("expected lock timeout from MarkOrderExpired when order row is locked")
			}
		}()

		withStatusLocked(OrderStatusExpired, func(shortCtx context.Context) {
			if _, err := MarkOrderExpired(shortCtx, overdueOrd.ref); err == nil {
				t.Fatal("expected timeout updating status to EXPIRED")
			}
		})

		awaitingOrd := env.createOrder(t, lcOrderOpts{
			userID:          investor,
			assetID:         assetID,
			statusID:        OrderStatusAwaitingPayment,
			expiresInterval: "15 minutes",
		})
		withStatusLocked(OrderStatusCancelled, func(shortCtx context.Context) {
			if err := CommitCancelIssuanceOrder(shortCtx, awaitingOrd.ref, investor); err == nil {
				t.Fatal("expected timeout updating status to CANCELLED")
			}
		})

		retryOrd := env.createOrder(t, lcOrderOpts{
			userID:         investor,
			assetID:        assetID,
			statusID:       OrderStatusDeliveryFailed,
			deliveryTxHash: lcHash(lcNext()),
		})
		withStatusLocked(OrderStatusClosed, func(shortCtx context.Context) {
			if _, err := CommitRetryDelivery(shortCtx, retryOrd.ref, admin, true); err == nil {
				t.Fatal("expected timeout settling retry delivery to CLOSED")
			}
		})
		withStatusLocked(OrderStatusPaymentConfirmed, func(shortCtx context.Context) {
			if _, err := CommitRetryDelivery(shortCtx, retryOrd.ref, admin, false); err == nil {
				t.Fatal("expected timeout resetting retry delivery to PAYMENT_CONFIRMED")
			}
		})

		closedOrd := env.createOrder(t, lcOrderOpts{
			userID:   investor,
			assetID:  assetID,
			statusID: OrderStatusClosed,
		})
		withStatusLocked(OrderStatusReversalInProgress, func(shortCtx context.Context) {
			if _, _, err := PrepareShareReversal(shortCtx, assetID, closedOrd.ref, admin, true); err == nil {
				t.Fatal("expected timeout preparing share reversal with clearRevertedHash=true")
			}
		})
		withStatusLocked(OrderStatusReversalInProgress, func(shortCtx context.Context) {
			if _, _, err := PrepareShareReversal(shortCtx, assetID, closedOrd.ref, admin, false); err == nil {
				t.Fatal("expected timeout preparing share reversal with clearRevertedHash=false")
			}
		})

		revOrd := env.createOrder(t, lcOrderOpts{
			userID:         investor,
			assetID:        assetID,
			statusID:       OrderStatusReversalInProgress,
			reversalTxHash: lcHash(lcNext()),
		})
		withStatusLocked(OrderStatusReversalFailed, func(shortCtx context.Context) {
			if err := FailShareReversal(shortCtx, revOrd.ref, true, "err", admin); err == nil {
				t.Fatal("expected timeout failing share reversal (reachedNetwork=true)")
			}
		})
		withStatusLocked(OrderStatusReversalFailed, func(shortCtx context.Context) {
			if err := FailShareReversal(shortCtx, revOrd.ref, false, "err", admin); err == nil {
				t.Fatal("expected timeout failing share reversal (reachedNetwork=false)")
			}
		})
	})
}

func TestMatchingHashCompareAndSwapGuards(t *testing.T) {
	env := newLifecycleEnv(t)
	ctx := context.Background()

	admin := env.createUser(t, "ADMIN", "verified")
	investor := env.createUser(t, "USER", "verified")
	assetID, _ := env.createAsset(t, lcAssetOpts{statusID: assetsDb.StatusFundraising, tokenized: true})

	// 1. CommitRetryDeliveryMatchingHash refuses to wipe a concurrently updated delivery_tx_hash.
	delHashA := lcHash(lcNext())
	delHashB := lcHash(lcNext())
	retryOrd := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusDeliveryFailed,
		deliveryTxHash:  delHashB,
		paymentProvider: "MANUAL",
		paymentAdminID:  admin,
	})
	if _, err := CommitRetryDeliveryMatchingHash(ctx, retryOrd.ref, admin, sql.NullString{String: delHashA, Valid: true}, false); !errors.Is(err, ErrOrderCannotRetryDelivery) {
		t.Fatalf("expected ErrOrderCannotRetryDelivery on mismatched delivery hash, got %v", err)
	}
	if needsDeliver, err := CommitRetryDeliveryMatchingHash(ctx, retryOrd.ref, admin, sql.NullString{String: delHashB, Valid: true}, false); err != nil || !needsDeliver {
		t.Fatalf("expected matching delivery hash to reset order, got (%v, %v)", needsDeliver, err)
	}

	// 2. PrepareEscrowRefundMatchingHash refuses to clear a concurrently updated refund_tx_hash.
	refHashA := lcHash(lcNext())
	refHashB := lcHash(lcNext())
	escrowOrd := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusRefundPending,
		refundTxHash:    refHashB,
		refundReason:    "PLATFORM",
		paymentProvider: "ONCHAIN",
	})
	if _, _, err := PrepareEscrowRefundMatchingHash(ctx, escrowOrd.ref, "PLATFORM", admin, sql.NullString{String: refHashA, Valid: true}, true); !errors.Is(err, ErrOrderCannotRefund) {
		t.Fatalf("expected ErrOrderCannotRefund on mismatched refund hash, got %v", err)
	}
	if _, gotHash, err := PrepareEscrowRefundMatchingHash(ctx, escrowOrd.ref, "PLATFORM", admin, sql.NullString{String: refHashB, Valid: true}, true); err != nil || gotHash != "" {
		t.Fatalf("expected matching refund hash to clear cleanly, got (%q, %v)", gotHash, err)
	}

	// 3. PrepareShareReversalMatchingHash and FailShareReversalMatchingHash fence reversal_tx_hash.
	revHashA := lcHash(lcNext())
	revHashB := lcHash(lcNext())
	revOrd := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusReversalInProgress,
		reversalTxHash:  revHashB,
		paymentProvider: "MANUAL",
		paymentAdminID:  admin,
	})
	if _, _, _, err := PrepareShareReversalMatchingHash(ctx, assetID, revOrd.ref, admin, sql.NullString{String: revHashA, Valid: true}, true); !errors.Is(err, ErrOrderCannotRefund) {
		t.Fatalf("expected ErrOrderCannotRefund on mismatched reversal hash, got %v", err)
	}
	if err := FailShareReversalMatchingHash(ctx, revOrd.ref, sql.NullString{String: revHashA, Valid: true}, false, "other worker", admin); err != nil {
		t.Fatalf("mismatched FailShareReversalMatchingHash must no-op cleanly, got %v", err)
	}
	st, _, _, curRev, _ := env.orderRowState(t, revOrd.id)
	if st != OrderStatusReversalInProgress || curRev.String != revHashB {
		t.Fatalf("mismatched FailShareReversalMatchingHash mutated row: status=%d hash=%+v", st, curRev)
	}
	if err := FailShareReversalMatchingHash(ctx, revOrd.ref, sql.NullString{String: revHashB, Valid: true}, false, "matching worker", admin); err != nil {
		t.Fatalf("matching FailShareReversalMatchingHash: %v", err)
	}
	st, _, _, curRev, _ = env.orderRowState(t, revOrd.id)
	if st != OrderStatusReversalFailed || curRev.Valid {
		t.Fatalf("expected REVERSAL_FAILED with cleared hash, got status=%d hash=%+v", st, curRev)
	}

	// 4. ClearUnsentEscrowRefundHash, RecordReversalTxWithRaw, ListStalePendingEscrowRefundRefs, and ListStaleShareReversalRefs.
	unsentHash := lcHash(lcNext())
	staleEscrow := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusRefundPending,
		refundTxHash:    unsentHash,
		refundReason:    "PLATFORM",
		paymentProvider: "ONCHAIN",
	})
	if err := ClearUnsentEscrowRefundHash(ctx, staleEscrow.id, ""); err != nil {
		t.Fatalf("ClearUnsentEscrowRefundHash(empty): %v", err)
	}
	if err := ClearUnsentEscrowRefundHash(ctx, staleEscrow.id, unsentHash); err != nil {
		t.Fatalf("ClearUnsentEscrowRefundHash(match): %v", err)
	}
	if _, err := env.db.ExecContext(ctx, `UPDATE iss.issuance_orders SET updated_at = now() - interval '20 minutes' WHERE id = $1`, staleEscrow.id); err != nil {
		t.Fatalf("backdate staleEscrow: %v", err)
	}
	staleRefundRefs, err := ListStalePendingEscrowRefundRefs(ctx, 0)
	if err != nil || len(staleRefundRefs) == 0 {
		t.Fatalf("ListStalePendingEscrowRefundRefs = (%v, %v)", staleRefundRefs, err)
	}

	rawRevOrd := env.createOrder(t, lcOrderOpts{
		userID:          investor,
		assetID:         assetID,
		statusID:        OrderStatusReversalInProgress,
		paymentProvider: "MANUAL",
		paymentAdminID:  admin,
	})
	rawRevHash := lcHash(lcNext())
	if err := RecordReversalTxWithRaw(ctx, rawRevOrd.id, rawRevHash, 17, []byte{0x02, 0xf8, 0x02}); err != nil {
		t.Fatalf("RecordReversalTxWithRaw: %v", err)
	}
	if err := RecordReversalTxWithRaw(ctx, rawRevOrd.id, lcHash(lcNext()), 18, []byte{0x02}); !errors.Is(err, ErrOrderCannotRefund) {
		t.Fatalf("duplicate RecordReversalTxWithRaw = %v, want ErrOrderCannotRefund", err)
	}
	if _, err := env.db.ExecContext(ctx, `UPDATE iss.issuance_orders SET updated_at = now() - interval '20 minutes' WHERE id = $1`, rawRevOrd.id); err != nil {
		t.Fatalf("backdate rawRevOrd: %v", err)
	}
	staleRevRefs, err := ListStaleShareReversalRefs(ctx, 0)
	if err != nil || len(staleRevRefs) == 0 {
		t.Fatalf("ListStaleShareReversalRefs = (%v, %v)", staleRevRefs, err)
	}
}
