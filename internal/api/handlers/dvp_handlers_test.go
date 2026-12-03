package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/router"
	"github.com/TookenOrg/tooken-services/internal/api/server"
	authUtils "github.com/TookenOrg/tooken-services/internal/auth/utils"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	blockchainGlobals "github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	blockchainService "github.com/TookenOrg/tooken-services/internal/blockchain/services"
	blockchainUtils "github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/TookenOrg/tooken-services/internal/globals"
	ordersDB "github.com/TookenOrg/tooken-services/internal/orders/database"
	ordersService "github.com/TookenOrg/tooken-services/internal/orders/services"
	paymentsDB "github.com/TookenOrg/tooken-services/internal/payments/database"
	paymentsService "github.com/TookenOrg/tooken-services/internal/payments/services"
	usersService "github.com/TookenOrg/tooken-services/internal/users/services"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/gin-gonic/gin"
	_ "github.com/jackc/pgx/v5/stdlib"
)

const (
	testInvestorWallet = "0x1111111111111111111111111111111111111111"
	testTokenAddress   = "0x2222222222222222222222222222222222222222"
	testPayoutWallet   = "0x3333333333333333333333333333333333333333"
	testEscrowAddress  = "0x4444444444444444444444444444444444444444"
	testUSDCAddress    = "0x5555555555555555555555555555555555555555"
	testTxHash         = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

type stubWalletLinker struct {
	mu sync.Mutex

	status       server.UserWalletStatus
	statusErr    error
	challenge    server.UserWalletChallengeResponse
	challengeErr error
	linkStatus   server.UserWalletStatus
	linkErr      error

	lastStatusUserID    int
	lastChallengeUserID int
	lastChallengeWallet string
	lastLinkUserID      int
	lastLinkReq         server.UserWalletLinkRequest
}

func (s *stubWalletLinker) GetCurrentUserWallet(_ context.Context, userID int) (server.UserWalletStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastStatusUserID = userID
	return s.status, s.statusErr
}

func (s *stubWalletLinker) CreateWalletChallenge(_ context.Context, userID int, rawWallet string) (server.UserWalletChallengeResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastChallengeUserID = userID
	s.lastChallengeWallet = rawWallet
	return s.challenge, s.challengeErr
}

func (s *stubWalletLinker) LinkCurrentUserWallet(_ context.Context, userID int, req server.UserWalletLinkRequest) (server.UserWalletStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastLinkUserID = userID
	s.lastLinkReq = req
	return s.linkStatus, s.linkErr
}

type stubDvPRelayer struct {
	mu sync.Mutex

	quote     server.IssuanceOrderPaymentQuote
	quoteErr  error
	relayHash string
	relayErr  error

	buildCalls int
	relayCalls int
	lastParams blockchainService.OrderQuoteParams
	lastAuth   server.SubmitIssuanceOrderAuthorizationRequest
}

func (s *stubDvPRelayer) BuildOrderPaymentQuote(
	_ context.Context,
	params blockchainService.OrderQuoteParams,
) (server.IssuanceOrderPaymentQuote, contracts.TookenDvPEscrowOrderQuote, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buildCalls++
	s.lastParams = params
	return s.quote, contracts.TookenDvPEscrowOrderQuote{}, nil, s.quoteErr
}

func (s *stubDvPRelayer) RelayDepositWithAuthorization(
	_ context.Context,
	params blockchainService.OrderQuoteParams,
	req server.SubmitIssuanceOrderAuthorizationRequest,
) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.relayCalls++
	s.lastParams = params
	s.lastAuth = req
	return s.relayHash, s.relayErr
}

type stubDvPOrderManager struct {
	mu sync.Mutex

	validateInputs ordersDB.OrderQuoteInputsDTO
	validateErr    error

	cancelOrder  server.IssuanceOrder
	cancelErr    error
	lastCancelBy int
	lastIsAdmin  bool

	retryResult ordersService.RetryDeliveryResult
	retryErr    error
	lastRetryBy int

	refundFn       func(orderRef, rawReason string, adminUserID int) (server.IssuanceOrder, error)
	refundOrder    server.IssuanceOrder
	refundErr      error
	lastRefundRef  string
	lastRefundWhy  string
	lastRefundByID int

	fetchedOrder server.IssuanceOrder
	fetchErr     error

	sweeperStarted chan time.Duration
	sweeperStopped chan struct{}
}

func (s *stubDvPOrderManager) ValidateOrderForOnChainPayment(_ context.Context, _ string, _ int) (ordersDB.OrderQuoteInputsDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.validateInputs, s.validateErr
}

func (s *stubDvPOrderManager) CancelIssuanceOrder(_ context.Context, _ string, callerUserID int, isAdmin bool) (server.IssuanceOrder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastCancelBy = callerUserID
	s.lastIsAdmin = isAdmin
	return s.cancelOrder, s.cancelErr
}

func (s *stubDvPOrderManager) PrepareRetryDelivery(_ context.Context, _ string, adminUserID int) (ordersService.RetryDeliveryResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastRetryBy = adminUserID
	return s.retryResult, s.retryErr
}

func (s *stubDvPOrderManager) RefundIssuanceOrder(_ context.Context, orderRef, rawReason string, adminUserID int) (server.IssuanceOrder, error) {
	s.mu.Lock()
	s.lastRefundRef = orderRef
	s.lastRefundWhy = rawReason
	s.lastRefundByID = adminUserID
	fn := s.refundFn
	ord := s.refundOrder
	err := s.refundErr
	s.mu.Unlock()

	if fn != nil {
		return fn(orderRef, rawReason, adminUserID)
	}
	return ord, err
}

func (s *stubDvPOrderManager) FetchIssuanceOrder(_ context.Context, _ string, _ bool, _ int) (server.IssuanceOrder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fetchedOrder, s.fetchErr
}

func (s *stubDvPOrderManager) RunExpirationSweeper(ctx context.Context, interval time.Duration) {
	s.mu.Lock()
	started := s.sweeperStarted
	stopped := s.sweeperStopped
	s.mu.Unlock()

	if started != nil {
		select {
		case started <- interval:
		default:
		}
	}
	<-ctx.Done()
	if stopped != nil {
		select {
		case stopped <- struct{}{}:
		default:
		}
	}
}

type recordedRefundRecord struct {
	orderRef      string
	refundTxHash  string
	defaultReason string
	historyNote   string
}

type stubDvPPaymentCoordinator struct {
	mu sync.Mutex

	confirmOutcome paymentsDB.OnChainPaymentOutcome
	confirmErr     error
	lastConfirmID  int
	lastConfirmRef string
	lastConfirmTx  string

	recordErr      error
	recordedRefund []recordedRefundRecord

	settledNewlyClosed bool
	settledTokenAddr   string
	settledTotalShares int64
	settledErr         error

	candidates []struct {
		ref     string
		assetID int
	}
	findErr error

	stalledOrders []paymentsDB.StalledOnChainOrderDTO
	stalledErr    error
}

func (s *stubDvPPaymentCoordinator) ConfirmOnChainPayment(ctx context.Context, realEstateID int, orderReference, txHash string) (paymentsDB.OnChainPaymentOutcome, error) {
	return s.ConfirmOnChainPaymentWithLog(ctx, realEstateID, orderReference, txHash, nil)
}

func (s *stubDvPPaymentCoordinator) ConfirmOnChainPaymentWithLog(_ context.Context, realEstateID int, orderReference, txHash string, _ *int) (paymentsDB.OnChainPaymentOutcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastConfirmID = realEstateID
	s.lastConfirmRef = orderReference
	s.lastConfirmTx = txHash
	return s.confirmOutcome, s.confirmErr
}

func (s *stubDvPPaymentCoordinator) RecordOnChainRefund(ctx context.Context, orderReference, refundTxHash, defaultReason, historyNote string) error {
	return s.RecordOnChainRefundWithLog(ctx, orderReference, refundTxHash, nil, defaultReason, historyNote)
}

func (s *stubDvPPaymentCoordinator) RecordOnChainRefundWithLog(_ context.Context, orderReference, refundTxHash string, _ *int, defaultReason, historyNote string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordedRefund = append(s.recordedRefund, recordedRefundRecord{
		orderRef:      orderReference,
		refundTxHash:  refundTxHash,
		defaultReason: defaultReason,
		historyNote:   historyNote,
	})
	return s.recordErr
}

func (s *stubDvPPaymentCoordinator) ReconcileOnChainSettled(_ context.Context, _ int, _, _ string) (bool, string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settledNewlyClosed, s.settledTokenAddr, s.settledTotalShares, s.settledErr
}

func (s *stubDvPPaymentCoordinator) FindOrderByPredicate(_ context.Context, _ string, match func(orderRef string) bool) (string, int, bool, error) {
	s.mu.Lock()
	candidates := append([]struct {
		ref     string
		assetID int
	}(nil), s.candidates...)
	err := s.findErr
	s.mu.Unlock()

	if err != nil {
		return "", 0, false, err
	}
	for _, c := range candidates {
		if match(c.ref) {
			return c.ref, c.assetID, true, nil
		}
	}
	return "", 0, false, nil
}

func (s *stubDvPPaymentCoordinator) ListStalledOnChainOrders(_ context.Context, _ time.Duration) ([]paymentsDB.StalledOnChainOrderDTO, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]paymentsDB.StalledOnChainOrderDTO(nil), s.stalledOrders...), s.stalledErr
}

type recordedDelivery struct {
	orderRef string
	ctxErr   error
}

type stubOrderDeliverer struct {
	mu      sync.Mutex
	calls   []recordedDelivery
	blockCh <-chan struct{}
}

func (s *stubOrderDeliverer) Deliver(ctx context.Context, orderRef string) {
	s.mu.Lock()
	blockCh := s.blockCh
	s.mu.Unlock()

	if blockCh != nil {
		<-blockCh
	}

	s.mu.Lock()
	s.calls = append(s.calls, recordedDelivery{
		orderRef: orderRef,
		ctxErr:   ctx.Err(),
	})
	s.mu.Unlock()
}

func (s *stubOrderDeliverer) recorded() []recordedDelivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedDelivery(nil), s.calls...)
}

type recordedEscrowRefund struct {
	orderRef string
	reason   string
	ctxErr   error
}

type recordedFundedCheck struct {
	realEstateID int
	tokenAddress string
	totalShares  int64
}

type stubEscrowRefunder struct {
	mu             sync.Mutex
	refunds        []recordedEscrowRefund
	surplusRefunds []string
	fundedCheck    []recordedFundedCheck
}

func (s *stubEscrowRefunder) RefundEscrowOrder(ctx context.Context, orderRef, refundReason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refunds = append(s.refunds, recordedEscrowRefund{
		orderRef: orderRef,
		reason:   refundReason,
		ctxErr:   ctx.Err(),
	})
}

func (s *stubEscrowRefunder) RefundSurplusEscrowDeposit(_ context.Context, orderRef string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.surplusRefunds = append(s.surplusRefunds, orderRef)
}

func (s *stubEscrowRefunder) CheckAndMarkFunded(_ context.Context, realEstateID int, tokenAddress string, totalShares int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fundedCheck = append(s.fundedCheck, recordedFundedCheck{
		realEstateID: realEstateID,
		tokenAddress: tokenAddress,
		totalShares:  totalShares,
	})
}

func (s *stubEscrowRefunder) recordedRefunds() []recordedEscrowRefund {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedEscrowRefund(nil), s.refunds...)
}

func (s *stubEscrowRefunder) recordedFundedChecks() []recordedFundedCheck {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedFundedCheck(nil), s.fundedCheck...)
}

type dvpTestHarness struct {
	engine   *gin.Engine
	handler  *Handler
	wallet   *stubWalletLinker
	relayer  *stubDvPRelayer
	orders   *stubDvPOrderManager
	payments *stubDvPPaymentCoordinator
	delivery *stubOrderDeliverer
	refunder *stubEscrowRefunder
}

func newDvPTestHarness(t *testing.T) *dvpTestHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)

	wallet := &stubWalletLinker{}
	relayer := &stubDvPRelayer{}
	orders := &stubDvPOrderManager{}
	payments := &stubDvPPaymentCoordinator{}
	delivery := &stubOrderDeliverer{}
	refunder := &stubEscrowRefunder{}

	h := &Handler{
		walletSvc:       wallet,
		dvpRelayer:      relayer,
		dvpOrders:       orders,
		paymentCoord:    payments,
		deliverySvc:     delivery,
		escrowRefundSvc: refunder,
	}
	t.Cleanup(h.CloseAndWait)

	specPath := filepath.Join("..", "..", "..", "api", "openapi.yaml")
	engine, err := router.New(h, specPath, []string{"http://localhost:3000"})
	if err != nil {
		t.Fatalf("router.New: %v", err)
	}

	return &dvpTestHarness{
		engine:   engine,
		handler:  h,
		wallet:   wallet,
		relayer:  relayer,
		orders:   orders,
		payments: payments,
		delivery: delivery,
		refunder: refunder,
	}
}

func dvpIssueToken(t *testing.T, userID int, role string) string {
	t.Helper()
	tok, err := authUtils.GenerateJWT(userID, "investor@tooken.test", role)
	if err != nil {
		t.Fatalf("GenerateJWT: %v", err)
	}
	return tok
}

func doDvPRequest(engine *gin.Engine, method, path, token string, body []byte) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func sampleOrderQuoteInputs(orderRef string, expires time.Time) ordersDB.OrderQuoteInputsDTO {
	return ordersDB.OrderQuoteInputsDTO{
		OrderID:              101,
		OrderReference:       orderRef,
		UserID:               17,
		AssetID:              9,
		StatusID:             ordersDB.OrderStatusAwaitingPayment,
		Quantity:             5,
		CurrencyCode:         "USDC",
		GrossAmount:          "500.00",
		FeeAmount:            "10.00",
		AmountDue:            "510.00",
		ReservationExpiresAt: expires,
		PayoutWalletAddress:  sql.NullString{String: testPayoutWallet, Valid: true},
		SecurityTokenAddress: sql.NullString{String: testTokenAddress, Valid: true},
		InvestorWallet:       sql.NullString{String: testInvestorWallet, Valid: true},
	}
}

func sampleIssuanceOrder(orderRef, statusCode string) server.IssuanceOrder {
	now := time.Unix(1_700_000_000, 0).UTC()
	return server.IssuanceOrder{
		OrderRef:             orderRef,
		RealEstateId:         9,
		UserId:               17,
		TokenQuantity:        5,
		UnitPrice:            "100.00000000",
		GrossAmount:          "500.00",
		FeeAmount:            "10.00",
		AmountDue:            "510.00",
		CurrencyCode:         "USDC",
		Fees:                 []server.IssuanceOrderFee{},
		StatusCode:           statusCode,
		CreatedAt:            now,
		UpdatedAt:            now,
		ReservationExpiresAt: now.Add(15 * time.Minute),
	}
}

func TestWalletEndpoints(t *testing.T) {
	custodyExternal := server.UserWalletStatusCustody("external")
	walletAddr := testInvestorWallet
	label := "Rabby"
	verifiedStatus := server.UserWalletStatus{
		UserId:        17,
		HasWallet:     true,
		CanPayOnchain: true,
		IsVerified:    true,
		Custody:       &custodyExternal,
		WalletAddress: &walletAddr,
		Label:         &label,
	}

	t.Run("rejects unauthenticated requests via middleware and direct context without claims", func(t *testing.T) {
		th := newDvPTestHarness(t)

		for _, tc := range []struct {
			method string
			path   string
			body   []byte
		}{
			{http.MethodGet, "/api/v1/users/me/wallet", nil},
			{http.MethodPost, "/api/v1/users/me/wallet/challenge", []byte(`{"wallet_address":"` + testInvestorWallet + `"}`)},
			{http.MethodPost, "/api/v1/users/me/wallet", []byte(`{"wallet_address":"` + testInvestorWallet + `","signature":"0xdead"}`)},
		} {
			rec := doDvPRequest(th.engine, tc.method, tc.path, "", tc.body)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s %s without token: status = %d, want 401", tc.method, tc.path, rec.Code)
			}
		}

		// Direct invocations without middleware claims exercise defensive guards.
		for _, fn := range []func(*gin.Context){
			th.handler.GetCurrentUserWallet,
			th.handler.CreateCurrentUserWalletChallenge,
			th.handler.LinkCurrentUserWallet,
		} {
			rec := httptest.NewRecorder()
			gCtx, _ := gin.CreateTestContext(rec)
			gCtx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
			fn(gCtx)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("direct call without claims: status = %d, want 401", rec.Code)
			}
		}
	})

	t.Run("decodeStrictJSONBody rejects nil body, malformed JSON, unknown fields, and trailing tokens", func(t *testing.T) {
		rec := httptest.NewRecorder()
		gCtx, _ := gin.CreateTestContext(rec)
		var dst server.UserWalletChallengeRequest
		if err := decodeStrictJSONBody(gCtx, &dst); err == nil {
			t.Fatal("expected error for nil Request")
		}
		gCtx.Request = &http.Request{Body: nil}
		if err := decodeStrictJSONBody(gCtx, &dst); err == nil {
			t.Fatal("expected error for nil Request.Body")
		}
		if isChainUnavailableError(nil) {
			t.Fatal("isChainUnavailableError(nil) = true, want false")
		}

		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)

		badBodies := []struct {
			name string
			raw  []byte
		}{
			{name: "empty body", raw: []byte{}},
			{name: "invalid syntax", raw: []byte(`{"wallet_address":`)},
			{name: "unknown field", raw: []byte(`{"wallet_address":"` + testInvestorWallet + `","extra":true}`)},
			{name: "trailing JSON object", raw: []byte(`{"wallet_address":"` + testInvestorWallet + `"} {"extra":1}`)},
		}

		for _, endpoint := range []string{"/api/v1/users/me/wallet/challenge", "/api/v1/users/me/wallet"} {
			for _, bb := range badBodies {
				res := doDvPRequest(th.engine, http.MethodPost, endpoint, userTok, bb.raw)
				if res.Code != http.StatusBadRequest {
					t.Fatalf("%s (%s): status = %d, want 400; body = %s", endpoint, bb.name, res.Code, res.Body.String())
				}
			}
		}
	})

	t.Run("GET /users/me/wallet returns wallet status and maps all error sentinels", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)

		th.wallet.status = verifiedStatus
		rec := doDvPRequest(th.engine, http.MethodGet, "/api/v1/users/me/wallet", userTok, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		var got server.UserWalletStatus
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("unmarshal UserWalletStatus: %v", err)
		}
		if !got.CanPayOnchain || got.WalletAddress == nil || *got.WalletAddress != testInvestorWallet || th.wallet.lastStatusUserID != 17 {
			t.Fatalf("unexpected wallet status response: %+v (userID=%d)", got, th.wallet.lastStatusUserID)
		}

		errCases := []struct {
			name       string
			err        error
			wantStatus int
		}{
			{name: "user not found", err: usersService.ErrUserNotFound, wantStatus: http.StatusNotFound},
			{name: "sql no rows", err: sql.ErrNoRows, wantStatus: http.StatusNotFound},
			{name: "invalid input", err: blockchainService.ErrInvalidWalletInput, wantStatus: http.StatusBadRequest},
			{name: "chain not initialized", err: errors.New("ethereum client is not initialized"), wantStatus: http.StatusServiceUnavailable},
			{name: "dial failure", err: errors.New("dial tcp 127.0.0.1:8545: connection refused"), wantStatus: http.StatusServiceUnavailable},
			{name: "unexpected error", err: errors.New("database failure"), wantStatus: http.StatusInternalServerError},
		}
		for _, tc := range errCases {
			th.wallet.statusErr = tc.err
			res := doDvPRequest(th.engine, http.MethodGet, "/api/v1/users/me/wallet", userTok, nil)
			if res.Code != tc.wantStatus {
				t.Fatalf("GET /users/me/wallet (%s): status = %d, want %d; body = %s", tc.name, res.Code, tc.wantStatus, res.Body.String())
			}
		}
	})

	t.Run("POST /users/me/wallet/challenge issues challenge and maps all error sentinels", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 23, authUtils.RoleUser)
		payload := []byte(`{"wallet_address":"` + testInvestorWallet + `"}`)

		expires := time.Unix(1_700_000_600, 0).UTC()
		th.wallet.challenge = server.UserWalletChallengeResponse{
			WalletAddress: testInvestorWallet,
			Nonce:         "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			Message:       "Sign this challenge",
			ExpiresAt:     expires,
		}

		rec := doDvPRequest(th.engine, http.MethodPost, "/api/v1/users/me/wallet/challenge", userTok, payload)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		if th.wallet.lastChallengeUserID != 23 || th.wallet.lastChallengeWallet != testInvestorWallet {
			t.Fatalf("captured (%d, %q), want (23, %q)", th.wallet.lastChallengeUserID, th.wallet.lastChallengeWallet, testInvestorWallet)
		}

		for _, tc := range []struct {
			name       string
			err        error
			wantStatus int
		}{
			{name: "invalid wallet address", err: blockchainService.ErrInvalidWalletInput, wantStatus: http.StatusBadRequest},
			{name: "missing user", err: usersService.ErrUserNotFound, wantStatus: http.StatusNotFound},
			{name: "wallet already in use", err: blockchainService.ErrWalletAlreadyInUse, wantStatus: http.StatusConflict},
			{name: "rotation blocked by order", err: blockchainService.ErrWalletRotationBlockedByOrder, wantStatus: http.StatusConflict},
			{name: "node unavailable", err: errors.New("blockchain node is unavailable"), wantStatus: http.StatusServiceUnavailable},
			{name: "unexpected failure", err: errors.New("unexpected insert error"), wantStatus: http.StatusInternalServerError},
		} {
			th.wallet.challengeErr = tc.err
			res := doDvPRequest(th.engine, http.MethodPost, "/api/v1/users/me/wallet/challenge", userTok, payload)
			if res.Code != tc.wantStatus {
				t.Fatalf("POST /users/me/wallet/challenge (%s): status = %d, want %d", tc.name, res.Code, tc.wantStatus)
			}
		}
	})

	t.Run("POST /users/me/wallet links wallet and maps all error sentinels", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 29, authUtils.RoleUser)
		payload := []byte(`{"wallet_address":"` + testInvestorWallet + `","signature":"0x1234","label":"Rabby"}`)

		th.wallet.linkStatus = verifiedStatus
		rec := doDvPRequest(th.engine, http.MethodPost, "/api/v1/users/me/wallet", userTok, payload)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		if th.wallet.lastLinkUserID != 29 || th.wallet.lastLinkReq.WalletAddress != testInvestorWallet || th.wallet.lastLinkReq.Label == nil || *th.wallet.lastLinkReq.Label != "Rabby" {
			t.Fatalf("unexpected captured link request: user=%d req=%+v", th.wallet.lastLinkUserID, th.wallet.lastLinkReq)
		}

		for _, tc := range []struct {
			name       string
			err        error
			wantStatus int
		}{
			{name: "invalid input", err: blockchainService.ErrInvalidWalletInput, wantStatus: http.StatusBadRequest},
			{name: "invalid signature", err: blockchainService.ErrInvalidWalletSignature, wantStatus: http.StatusBadRequest},
			{name: "challenge not found", err: blockchainService.ErrWalletChallengeNotFound, wantStatus: http.StatusBadRequest},
			{name: "challenge expired", err: blockchainService.ErrWalletChallengeExpired, wantStatus: http.StatusBadRequest},
			{name: "challenge consumed", err: blockchainService.ErrWalletChallengeConsumed, wantStatus: http.StatusBadRequest},
			{name: "user not found", err: usersService.ErrUserNotFound, wantStatus: http.StatusNotFound},
			{name: "wallet already in use", err: blockchainService.ErrWalletAlreadyInUse, wantStatus: http.StatusConflict},
			{name: "rotation blocked", err: blockchainService.ErrWalletRotationBlockedByOrder, wantStatus: http.StatusConflict},
			{name: "unexpected eof from rpc", err: errors.New("unexpected EOF"), wantStatus: http.StatusServiceUnavailable},
			{name: "unexpected failure", err: errors.New("tx commit failed"), wantStatus: http.StatusInternalServerError},
		} {
			th.wallet.linkErr = tc.err
			res := doDvPRequest(th.engine, http.MethodPost, "/api/v1/users/me/wallet", userTok, payload)
			if res.Code != tc.wantStatus {
				t.Fatalf("POST /users/me/wallet (%s): status = %d, want %d", tc.name, res.Code, tc.wantStatus)
			}
		}
	})
}

func TestGetIssuanceOrderPaymentQuote(t *testing.T) {
	const orderRef = "ISS-20260501-AAAAAA"
	path := "/api/v1/assets/real-estate/issuance/orders/" + orderRef + "/payment-quote"
	deadline := time.Unix(1_700_000_900, 0).UTC()

	t.Run("enforces authentication and USER role", func(t *testing.T) {
		th := newDvPTestHarness(t)

		if rec := doDvPRequest(th.engine, http.MethodGet, path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d, want 401", rec.Code)
		}
		for _, role := range []string{authUtils.RoleManager, authUtils.RoleAdmin} {
			tok := dvpIssueToken(t, 1, role)
			if rec := doDvPRequest(th.engine, http.MethodGet, path, tok, nil); rec.Code != http.StatusForbidden {
				t.Fatalf("role %s status = %d, want 403", role, rec.Code)
			}
		}
	})

	t.Run("returns 200 quote when wallet is verified and forwards exact quote params", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)

		th.orders.validateInputs = sampleOrderQuoteInputs(orderRef, deadline)
		th.wallet.status = server.UserWalletStatus{UserId: 17, HasWallet: true, IsVerified: true, CanPayOnchain: true}
		th.relayer.quote = server.IssuanceOrderPaymentQuote{
			OrderRef:       orderRef,
			ChainId:        31337,
			EscrowAddress:  testEscrowAddress,
			TotalAmount:    "510000000",
			QuoteSignature: "0x1234",
			PaymentToken: server.IssuanceOrderPaymentToken{
				Address:  testUSDCAddress,
				Decimals: 6,
				Symbol:   "USDC",
			},
		}

		rec := doDvPRequest(th.engine, http.MethodGet, path, userTok, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}

		var body server.IssuanceOrderPaymentQuoteResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if body.Data.OrderRef != orderRef || body.Data.TotalAmount != "510000000" {
			t.Fatalf("unexpected quote response: %+v", body)
		}

		gotParams := th.relayer.lastParams
		if gotParams.OrderReference != orderRef ||
			gotParams.InvestorWallet != testInvestorWallet ||
			gotParams.SecurityTokenAddress != testTokenAddress ||
			gotParams.PayoutWalletAddress != testPayoutWallet ||
			gotParams.CurrencyCode != "USDC" ||
			gotParams.Quantity != 5 ||
			gotParams.GrossAmount != "500.00" ||
			gotParams.FeeAmount != "10.00" ||
			gotParams.DepositDeadlineUnix != deadline.Unix() {
			t.Fatalf("unexpected OrderQuoteParams: %+v", gotParams)
		}
	})

	t.Run("maps validation, quote build, and wallet verification errors", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)
		th.orders.validateInputs = sampleOrderQuoteInputs(orderRef, deadline)

		for _, tc := range []struct {
			name        string
			validateErr error
			quoteErr    error
			walletErr   error
			canPay      bool
			wantStatus  int
		}{
			{name: "order not found", validateErr: ordersService.ErrOrderNotFound, wantStatus: http.StatusNotFound},
			{name: "asset not found", validateErr: ordersService.ErrRealEstateNotFound, wantStatus: http.StatusNotFound},
			{name: "investor not eligible", validateErr: ordersService.ErrInvestorNotEligible, wantStatus: http.StatusForbidden},
			{name: "not awaiting payment", validateErr: ordersService.ErrOrderNotAwaitingPayment, wantStatus: http.StatusConflict},
			{name: "wallet not linked", validateErr: ordersService.ErrInvestorWalletNotLinked, wantStatus: http.StatusConflict},
			{name: "missing escrow config", validateErr: ordersService.ErrOrderMissingEscrowConfig, wantStatus: http.StatusConflict},
			{name: "unsupported currency", canPay: true, quoteErr: blockchainService.ErrUnsupportedOrderCurrency, wantStatus: http.StatusConflict},
			{name: "escrow not configured", canPay: true, quoteErr: blockchainService.ErrDvPEscrowNotConfigured, wantStatus: http.StatusServiceUnavailable},
			{name: "quote internal error", canPay: true, quoteErr: errors.New("signing failure"), wantStatus: http.StatusInternalServerError},
			{name: "wallet rpc down", walletErr: errors.New("connection refused"), wantStatus: http.StatusServiceUnavailable},
			{name: "wallet internal error", walletErr: errors.New("db timeout"), wantStatus: http.StatusInternalServerError},
			{name: "wallet not verified on-chain", canPay: false, wantStatus: http.StatusConflict},
		} {
			th.orders.validateErr = tc.validateErr
			th.relayer.quoteErr = tc.quoteErr
			th.wallet.statusErr = tc.walletErr
			th.wallet.status = server.UserWalletStatus{CanPayOnchain: tc.canPay}

			res := doDvPRequest(th.engine, http.MethodGet, path, userTok, nil)
			if res.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d; body = %s", tc.name, res.Code, tc.wantStatus, res.Body.String())
			}
		}
	})
}

func TestSubmitIssuanceOrderAuthorization(t *testing.T) {
	const orderRef = "ISS-20260501-BBBBBB"
	path := "/api/v1/assets/real-estate/issuance/orders/" + orderRef + "/submit-authorization"
	deadline := time.Unix(1_700_000_900, 0).UTC()
	validBody := []byte(`{"nonce":"0xcccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","signature":"0x1234","validAfter":0,"validBefore":1700000900}`)

	t.Run("enforces authentication, USER role, and strict JSON body", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)

		if rec := doDvPRequest(th.engine, http.MethodPost, path, "", validBody); rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d, want 401", rec.Code)
		}
		for _, role := range []string{authUtils.RoleManager, authUtils.RoleAdmin} {
			tok := dvpIssueToken(t, 1, role)
			if rec := doDvPRequest(th.engine, http.MethodPost, path, tok, validBody); rec.Code != http.StatusForbidden {
				t.Fatalf("role %s status = %d, want 403", role, rec.Code)
			}
		}
		for _, bad := range [][]byte{{}, []byte(`{bad`), []byte(`{"nonce":"0x1","extra":1}`), []byte(`{"nonce":"0x1"}{}`)} {
			if rec := doDvPRequest(th.engine, http.MethodPost, path, userTok, bad); rec.Code != http.StatusBadRequest {
				t.Fatalf("bad body %q: status = %d, want 400", string(bad), rec.Code)
			}
		}
	})

	t.Run("returns 503 when shared blockchain service has no connected Ethereum client", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)
		th.orders.validateInputs = sampleOrderQuoteInputs(orderRef, deadline)

		chainSvc := blockchainService.NewService()
		th.handler.blockchainSvc = chainSvc
		th.handler.walletSvc = chainSvc

		rec := doDvPRequest(th.engine, http.MethodPost, path, userTok, validBody)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503; body = %s", rec.Code, rec.Body.String())
		}
		if th.relayer.relayCalls != 0 {
			t.Fatalf("relayCalls = %d, want 0", th.relayer.relayCalls)
		}
	})

	t.Run("schedules background delivery on confirmed deposit and waits cleanly", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)

		th.orders.validateInputs = sampleOrderQuoteInputs(orderRef, deadline)
		th.wallet.status = server.UserWalletStatus{CanPayOnchain: true}
		th.relayer.relayHash = testTxHash
		th.payments.confirmOutcome = paymentsDB.OnChainPaymentConfirmed
		th.orders.fetchedOrder = sampleIssuanceOrder(orderRef, "PAYMENT_CONFIRMED")

		rec := doDvPRequest(th.engine, http.MethodPost, path, userTok, validBody)
		th.handler.WaitBackground()

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		var resp server.SubmitIssuanceOrderAuthorizationResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.Data.TxHash != testTxHash || resp.Data.Order.OrderRef != orderRef || resp.Message != "Escrow deposit confirmed and settlement scheduled" {
			t.Fatalf("unexpected response: %+v", resp)
		}

		deliveries := th.delivery.recorded()
		if len(deliveries) != 1 || deliveries[0].orderRef != orderRef || deliveries[0].ctxErr != nil {
			t.Fatalf("deliveries = %+v, want one active-context delivery for %s", deliveries, orderRef)
		}
		if len(th.refunder.recordedRefunds()) != 0 {
			t.Fatalf("unexpected refunds: %+v", th.refunder.recordedRefunds())
		}
	})

	t.Run("schedules automatic PLATFORM refund when deposit arrives after expiry", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)

		th.orders.validateInputs = sampleOrderQuoteInputs(orderRef, deadline)
		th.wallet.status = server.UserWalletStatus{CanPayOnchain: true}
		th.relayer.relayHash = testTxHash
		th.payments.confirmOutcome = paymentsDB.OnChainPaymentRequiresRefund
		th.orders.fetchedOrder = sampleIssuanceOrder(orderRef, "REFUND_PENDING")

		rec := doDvPRequest(th.engine, http.MethodPost, path, userTok, validBody)
		th.handler.WaitBackground()

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		var resp server.SubmitIssuanceOrderAuthorizationResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.Message != "Escrow deposit arrived after reservation expiry; automatic refund scheduled" {
			t.Fatalf("unexpected message: %q", resp.Message)
		}
		refunds := th.refunder.recordedRefunds()
		if len(refunds) != 1 || refunds[0].orderRef != orderRef || refunds[0].reason != "PLATFORM" || refunds[0].ctxErr != nil {
			t.Fatalf("refunds = %+v, want one PLATFORM refund for %s", refunds, orderRef)
		}
		if len(th.delivery.recorded()) != 0 {
			t.Fatalf("unexpected deliveries: %+v", th.delivery.recorded())
		}
	})

	t.Run("does not duplicate background work when deposit was already recorded", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)

		th.orders.validateInputs = sampleOrderQuoteInputs(orderRef, deadline)
		th.wallet.status = server.UserWalletStatus{CanPayOnchain: true}
		th.relayer.relayHash = testTxHash
		th.payments.confirmOutcome = paymentsDB.OnChainPaymentAlreadyRecorded
		th.orders.fetchedOrder = sampleIssuanceOrder(orderRef, "PAYMENT_CONFIRMED")

		rec := doDvPRequest(th.engine, http.MethodPost, path, userTok, validBody)
		th.handler.WaitBackground()

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		if len(th.delivery.recorded()) != 0 || len(th.refunder.recordedRefunds()) != 0 {
			t.Fatalf("expected zero background jobs, got deliveries=%+v refunds=%+v", th.delivery.recorded(), th.refunder.recordedRefunds())
		}

		// Manual-payment conflict schedules RefundSurplusEscrowDeposit.
		th.payments.confirmOutcome = paymentsDB.OnChainPaymentConflictManual
		recManual := doDvPRequest(th.engine, http.MethodPost, path, userTok, validBody)
		th.handler.WaitBackground()
		if recManual.Code != http.StatusOK || len(th.refunder.surplusRefunds) != 1 || th.refunder.surplusRefunds[0] != orderRef {
			t.Fatalf("manual conflict status=%d surplusRefunds=%+v", recManual.Code, th.refunder.surplusRefunds)
		}

		// Shutdown guard rejects slot-acquiring endpoints with 503 Service Unavailable.
		th.handler.CloseAndWait()
		if recShut := doDvPRequest(th.engine, http.MethodPost, path, userTok, validBody); recShut.Code != http.StatusServiceUnavailable {
			t.Fatalf("shutdown authorize status = %d, want 503", recShut.Code)
		}
		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)
		if recShut := doDvPRequest(th.engine, http.MethodPost, "/api/v1/assets/real-estate/issuance/orders/"+orderRef+"/retry-delivery", adminTok, nil); recShut.Code != http.StatusServiceUnavailable {
			t.Fatalf("shutdown retry-delivery status = %d, want 503", recShut.Code)
		}
		if recShut := doDvPRequest(th.engine, http.MethodPost, "/api/v1/assets/real-estate/issuance/orders/"+orderRef+"/refund", adminTok, []byte(`{"reason":"PLATFORM"}`)); recShut.Code != http.StatusServiceUnavailable {
			t.Fatalf("shutdown refund status = %d, want 503", recShut.Code)
		}
		if recShut := doDvPRequest(th.engine, http.MethodPost, "/api/v1/users/me/wallet", userTok, []byte(`{"wallet_address":"`+testInvestorWallet+`","signature":"0x1234"}`)); recShut.Code != http.StatusServiceUnavailable {
			t.Fatalf("shutdown wallet link status = %d, want 503", recShut.Code)
		}

		for _, envVal := range []string{"true", "false", "invalid"} {
			t.Setenv("TREX_INIT_ENABLED", envVal)
			h := NewHandler()
			if h.trexInitEnabled != (envVal == "true") {
				t.Fatalf("NewHandler TREX_INIT_ENABLED=%q -> trexInitEnabled=%v", envVal, h.trexInitEnabled)
			}
			recHealth := httptest.NewRecorder()
			gCtx, _ := gin.CreateTestContext(recHealth)
			h.GetHealth(gCtx)
			if recHealth.Code != http.StatusOK {
				t.Fatalf("GetHealth status = %d, want 200", recHealth.Code)
			}
		}
	})

	t.Run("maps relay, wallet, confirmation, and post-payment read errors", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)
		th.orders.validateInputs = sampleOrderQuoteInputs(orderRef, deadline)
		th.relayer.relayHash = testTxHash
		th.payments.confirmOutcome = paymentsDB.OnChainPaymentAlreadyRecorded

		for _, tc := range []struct {
			name        string
			validateErr error
			walletErr   error
			unverified  bool
			relayErr    error
			confirmErr  error
			fetchErr    error
			wantStatus  int
		}{
			{name: "order not found", validateErr: ordersService.ErrOrderNotFound, wantStatus: http.StatusNotFound},
			{name: "wallet check error", walletErr: errors.New("blockchain node is unavailable"), wantStatus: http.StatusServiceUnavailable},
			{name: "wallet unverified", unverified: true, wantStatus: http.StatusConflict},
			{name: "invalid authorization input", relayErr: blockchainService.ErrInvalidAuthorizationInput, wantStatus: http.StatusBadRequest},
			{name: "invalid authorization signature", relayErr: blockchainService.ErrInvalidAuthorizationSignature, wantStatus: http.StatusBadRequest},
			{name: "deposit already exists", relayErr: blockchainService.ErrEscrowDepositAlreadyExists, wantStatus: http.StatusConflict},
			{name: "deposit reverted", relayErr: blockchainService.ErrEscrowDepositReverted, wantStatus: http.StatusConflict},
			{name: "escrow not configured", relayErr: blockchainService.ErrDvPEscrowNotConfigured, wantStatus: http.StatusServiceUnavailable},
			{name: "confirm reservation expired fallback", confirmErr: paymentsService.ErrOrderReservationExpired, wantStatus: http.StatusConflict},
			{name: "confirm unexpected error", confirmErr: errors.New("tx commit failed"), wantStatus: http.StatusInternalServerError},
			{name: "post-payment fetch failure", fetchErr: errors.New("read failed"), wantStatus: http.StatusInternalServerError},
		} {
			th.orders.validateErr = tc.validateErr
			th.wallet.status = server.UserWalletStatus{CanPayOnchain: !tc.unverified}
			th.wallet.statusErr = tc.walletErr
			th.relayer.relayErr = tc.relayErr
			th.payments.confirmErr = tc.confirmErr
			th.orders.fetchErr = tc.fetchErr

			res := doDvPRequest(th.engine, http.MethodPost, path, userTok, validBody)
			th.handler.WaitBackground()
			if res.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d; body = %s", tc.name, res.Code, tc.wantStatus, res.Body.String())
			}
		}
	})
}

func TestCancelIssuanceOrder(t *testing.T) {
	const orderRef = "ISS-20260501-CCCCCC"
	path := "/api/v1/assets/real-estate/issuance/orders/" + orderRef + "/cancel"

	t.Run("rejects anonymous with 401 and MANAGER with 403", func(t *testing.T) {
		th := newDvPTestHarness(t)
		if rec := doDvPRequest(th.engine, http.MethodPost, path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d, want 401", rec.Code)
		}
		mgrTok := dvpIssueToken(t, 5, authUtils.RoleManager)
		if rec := doDvPRequest(th.engine, http.MethodPost, path, mgrTok, nil); rec.Code != http.StatusForbidden {
			t.Fatalf("MANAGER status = %d, want 403", rec.Code)
		}
	})

	t.Run("allows owner USER and ADMIN with accurate isAdmin flag", func(t *testing.T) {
		th := newDvPTestHarness(t)
		th.orders.cancelOrder = sampleIssuanceOrder(orderRef, "CANCELLED")

		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)
		recUser := doDvPRequest(th.engine, http.MethodPost, path, userTok, nil)
		if recUser.Code != http.StatusOK || th.orders.lastCancelBy != 17 || th.orders.lastIsAdmin {
			t.Fatalf("USER cancel: code=%d caller=%d isAdmin=%v", recUser.Code, th.orders.lastCancelBy, th.orders.lastIsAdmin)
		}

		adminTok := dvpIssueToken(t, 99, authUtils.RoleAdmin)
		recAdmin := doDvPRequest(th.engine, http.MethodPost, path, adminTok, nil)
		if recAdmin.Code != http.StatusOK || th.orders.lastCancelBy != 99 || !th.orders.lastIsAdmin {
			t.Fatalf("ADMIN cancel: code=%d caller=%d isAdmin=%v", recAdmin.Code, th.orders.lastCancelBy, th.orders.lastIsAdmin)
		}
	})

	t.Run("maps service errors to HTTP status codes", func(t *testing.T) {
		th := newDvPTestHarness(t)
		userTok := dvpIssueToken(t, 17, authUtils.RoleUser)
		for _, tc := range []struct {
			name       string
			err        error
			wantStatus int
		}{
			{name: "forbidden non-owner", err: ordersService.ErrOrderForbidden, wantStatus: http.StatusForbidden},
			{name: "not found", err: ordersService.ErrOrderNotFound, wantStatus: http.StatusNotFound},
			{name: "cannot cancel", err: ordersService.ErrOrderCannotCancel, wantStatus: http.StatusConflict},
			{name: "chain unavailable", err: ordersService.ErrChainUnavailable, wantStatus: http.StatusServiceUnavailable},
			{name: "unexpected", err: errors.New("db error"), wantStatus: http.StatusInternalServerError},
		} {
			th.orders.cancelErr = tc.err
			res := doDvPRequest(th.engine, http.MethodPost, path, userTok, nil)
			if res.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d", tc.name, res.Code, tc.wantStatus)
			}
		}
	})
}

func TestRetryIssuanceOrderDelivery(t *testing.T) {
	const orderRef = "ISS-20260501-DDDDDD"
	path := "/api/v1/assets/real-estate/issuance/orders/" + orderRef + "/retry-delivery"

	t.Run("rejects anonymous with 401 and USER or MANAGER with 403", func(t *testing.T) {
		th := newDvPTestHarness(t)
		if rec := doDvPRequest(th.engine, http.MethodPost, path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d, want 401", rec.Code)
		}
		for _, role := range []string{authUtils.RoleUser, authUtils.RoleManager} {
			tok := dvpIssueToken(t, 12, role)
			if rec := doDvPRequest(th.engine, http.MethodPost, path, tok, nil); rec.Code != http.StatusForbidden {
				t.Fatalf("role %s status = %d, want 403", role, rec.Code)
			}
		}
	})

	t.Run("schedules background Deliver for ADMIN when NeedsDeliver is true", func(t *testing.T) {
		th := newDvPTestHarness(t)
		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)
		th.orders.retryResult = ordersService.RetryDeliveryResult{
			Order:        sampleIssuanceOrder(orderRef, "PAYMENT_CONFIRMED"),
			NeedsDeliver: true,
		}

		rec := doDvPRequest(th.engine, http.MethodPost, path, adminTok, nil)
		th.handler.WaitBackground()

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body = %s", rec.Code, rec.Body.String())
		}
		var resp server.CreateIssuanceOrderResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.Message != "Order delivery retry scheduled" || th.orders.lastRetryBy != 88 {
			t.Fatalf("unexpected retry response: msg=%q admin=%d", resp.Message, th.orders.lastRetryBy)
		}
		deliveries := th.delivery.recorded()
		if len(deliveries) != 1 || deliveries[0].orderRef != orderRef || deliveries[0].ctxErr != nil {
			t.Fatalf("deliveries = %+v, want one delivery for %s", deliveries, orderRef)
		}
	})

	t.Run("runs CheckAndMarkFunded when already confirmed on-chain and skips when not needed", func(t *testing.T) {
		th := newDvPTestHarness(t)
		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)
		th.orders.retryResult = ordersService.RetryDeliveryResult{
			Order:        sampleIssuanceOrder(orderRef, "CLOSED"),
			NeedsDeliver: false,
			CheckFunded:  true,
			AssetID:      9,
			TokenAddress: testTokenAddress,
			TotalShares:  1000,
		}

		rec := doDvPRequest(th.engine, http.MethodPost, path, adminTok, nil)
		th.handler.WaitBackground()
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var resp server.CreateIssuanceOrderResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("unmarshal response: %v", err)
		}
		if resp.Message != "Order delivery already completed" {
			t.Fatalf("message = %q, want already completed", resp.Message)
		}
		checks := th.refunder.recordedFundedChecks()
		if len(checks) != 1 || checks[0].realEstateID != 9 || checks[0].tokenAddress != testTokenAddress || checks[0].totalShares != 1000 {
			t.Fatalf("funded checks = %+v, want one check for asset 9", checks)
		}
		if len(th.delivery.recorded()) != 0 {
			t.Fatalf("unexpected deliveries: %+v", th.delivery.recorded())
		}

		// Idempotent already-closed case without CheckFunded.
		th.orders.retryResult = ordersService.RetryDeliveryResult{
			Order:        sampleIssuanceOrder(orderRef, "CLOSED"),
			NeedsDeliver: false,
			CheckFunded:  false,
		}
		rec2 := doDvPRequest(th.engine, http.MethodPost, path, adminTok, nil)
		if rec2.Code != http.StatusOK || len(th.refunder.recordedFundedChecks()) != 1 {
			t.Fatalf("second retry status=%d checks=%d", rec2.Code, len(th.refunder.recordedFundedChecks()))
		}
	})

	t.Run("maps retry errors", func(t *testing.T) {
		th := newDvPTestHarness(t)
		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)
		for _, tc := range []struct {
			name       string
			err        error
			wantStatus int
		}{
			{name: "not found", err: ordersService.ErrOrderNotFound, wantStatus: http.StatusNotFound},
			{name: "cannot retry", err: ordersService.ErrOrderCannotRetryDelivery, wantStatus: http.StatusConflict},
			{name: "chain unavailable", err: ordersService.ErrChainUnavailable, wantStatus: http.StatusServiceUnavailable},
			{name: "unexpected", err: errors.New("db failure"), wantStatus: http.StatusInternalServerError},
		} {
			th.orders.retryErr = tc.err
			res := doDvPRequest(th.engine, http.MethodPost, path, adminTok, nil)
			if res.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d", tc.name, res.Code, tc.wantStatus)
			}
		}
	})
}

func TestRefundIssuanceOrder(t *testing.T) {
	const orderRef = "ISS-20260501-EEEEEE"
	path := "/api/v1/assets/real-estate/issuance/orders/" + orderRef + "/refund"

	t.Run("rejects anonymous with 401, USER or MANAGER with 403, and malformed JSON with 400", func(t *testing.T) {
		th := newDvPTestHarness(t)
		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)

		if rec := doDvPRequest(th.engine, http.MethodPost, path, "", []byte(`{"reason":"PLATFORM"}`)); rec.Code != http.StatusUnauthorized {
			t.Fatalf("anonymous status = %d, want 401", rec.Code)
		}
		for _, role := range []string{authUtils.RoleUser, authUtils.RoleManager} {
			tok := dvpIssueToken(t, 12, role)
			if rec := doDvPRequest(th.engine, http.MethodPost, path, tok, []byte(`{"reason":"PLATFORM"}`)); rec.Code != http.StatusForbidden {
				t.Fatalf("role %s status = %d, want 403", role, rec.Code)
			}
		}
		for _, bad := range [][]byte{{}, []byte(`{bad`), []byte(`{"reason":"PLATFORM","extra":true}`), []byte(`{"reason":"PLATFORM"} 123`)} {
			if rec := doDvPRequest(th.engine, http.MethodPost, path, adminTok, bad); rec.Code != http.StatusBadRequest {
				t.Fatalf("bad body %q: status = %d, want 400", string(bad), rec.Code)
			}
		}
	})

	t.Run("forwards explicit reason and empty JSON object to refund manager", func(t *testing.T) {
		th := newDvPTestHarness(t)
		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)

		th.orders.refundFn = func(ref, rawReason string, _ int) (server.IssuanceOrder, error) {
			if rawReason == "" {
				rawReason = "PLATFORM"
			}
			ord := sampleIssuanceOrder(ref, "REFUNDED")
			ord.RefundReason = &rawReason
			return ord, nil
		}

		for _, tc := range []struct {
			body    []byte
			wantRaw string
		}{
			{body: []byte(`{}`), wantRaw: ""},
			{body: []byte(`{"reason":"PLATFORM"}`), wantRaw: "PLATFORM"},
			{body: []byte(`{"reason":"INVESTOR_REQUEST"}`), wantRaw: "INVESTOR_REQUEST"},
		} {
			rec := doDvPRequest(th.engine, http.MethodPost, path, adminTok, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("body %s: status = %d, want 200; resp = %s", string(tc.body), rec.Code, rec.Body.String())
			}
			if th.orders.lastRefundWhy != tc.wantRaw || th.orders.lastRefundByID != 88 || th.orders.lastRefundRef != orderRef {
				t.Fatalf("captured (%q, %q, %d), want (%q, %q, 88)",
					th.orders.lastRefundRef, th.orders.lastRefundWhy, th.orders.lastRefundByID, orderRef, tc.wantRaw)
			}
		}
	})

	t.Run("maps refund errors to HTTP status codes", func(t *testing.T) {
		th := newDvPTestHarness(t)
		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)
		body := []byte(`{"reason":"PLATFORM"}`)

		for _, tc := range []struct {
			name       string
			err        error
			wantStatus int
		}{
			{name: "invalid refund reason", err: ordersService.ErrInvalidRefundReason, wantStatus: http.StatusBadRequest},
			{name: "not found", err: ordersService.ErrOrderNotFound, wantStatus: http.StatusNotFound},
			{name: "cannot refund", err: ordersService.ErrOrderCannotRefund, wantStatus: http.StatusConflict},
			{name: "chain unavailable", err: ordersService.ErrChainUnavailable, wantStatus: http.StatusServiceUnavailable},
			{name: "unexpected", err: errors.New("tx failure"), wantStatus: http.StatusInternalServerError},
		} {
			th.orders.refundErr = tc.err
			res := doDvPRequest(th.engine, http.MethodPost, path, adminTok, body)
			if res.Code != tc.wantStatus {
				t.Fatalf("%s: status = %d, want %d", tc.name, res.Code, tc.wantStatus)
			}
		}
	})
}

func TestDvPOrderCoordinatorAndWorkers(t *testing.T) {
	t.Run("FindOrderByOrderKey matches canonical order key and propagates errors", func(t *testing.T) {
		th := newDvPTestHarness(t)
		const targetRef = "ISS-20260501-FFFFFF"
		targetKey, err := blockchainUtils.OrderKeyFromReference(targetRef)
		if err != nil {
			t.Fatalf("OrderKeyFromReference: %v", err)
		}

		th.payments.candidates = []struct {
			ref     string
			assetID int
		}{
			{ref: "   ", assetID: 1},
			{ref: "ISS-20260501-OTHER1", assetID: 2},
			{ref: targetRef, assetID: 42},
		}

		ref, assetID, found, err := th.handler.FindOrderByOrderKey(context.Background(), testInvestorWallet, targetKey)
		if err != nil || !found || ref != targetRef || assetID != 42 {
			t.Fatalf("got (%q, %d, %v, %v), want (%q, 42, true, nil)", ref, assetID, found, err, targetRef)
		}

		otherKey, _ := blockchainUtils.OrderKeyFromReference("ISS-20260501-MISS99")
		if _, _, found, err := th.handler.FindOrderByOrderKey(context.Background(), testInvestorWallet, otherKey); err != nil || found {
			t.Fatalf("expected miss without error, got found=%v err=%v", found, err)
		}

		th.payments.findErr = errors.New("query failed")
		if _, _, _, err := th.handler.FindOrderByOrderKey(context.Background(), testInvestorWallet, targetKey); err == nil {
			t.Fatal("expected error from FindOrderByOrderKey")
		}
	})

	t.Run("OnEscrowDeposited handles confirmed, late refund, manual conflict, already recorded, and error outcomes", func(t *testing.T) {
		th := newDvPTestHarness(t)

		logIdx := 2
		reqCtx, cancel := context.WithCancel(context.Background())
		th.payments.confirmOutcome = paymentsDB.OnChainPaymentConfirmed
		if err := th.handler.OnEscrowDeposited(reqCtx, 9, "ISS-20260501-CONF01", testTxHash, &logIdx); err != nil {
			t.Fatalf("OnEscrowDeposited confirmed: %v", err)
		}
		cancel()
		th.handler.WaitBackground()

		deliveries := th.delivery.recorded()
		if len(deliveries) != 1 || deliveries[0].orderRef != "ISS-20260501-CONF01" || deliveries[0].ctxErr != nil {
			t.Fatalf("deliveries = %+v, want one detached delivery", deliveries)
		}

		th.payments.confirmOutcome = paymentsDB.OnChainPaymentRequiresRefund
		if err := th.handler.OnEscrowDeposited(context.Background(), 9, "ISS-20260501-LATE01", testTxHash, &logIdx); err != nil {
			t.Fatalf("OnEscrowDeposited late: %v", err)
		}
		th.handler.WaitBackground()

		refunds := th.refunder.recordedRefunds()
		if len(refunds) != 1 || refunds[0].orderRef != "ISS-20260501-LATE01" || refunds[0].reason != "PLATFORM" {
			t.Fatalf("refunds = %+v, want one PLATFORM refund", refunds)
		}

		th.payments.confirmOutcome = paymentsDB.OnChainPaymentConflictManual
		if err := th.handler.OnEscrowDeposited(context.Background(), 9, "ISS-20260501-MAN001", testTxHash, &logIdx); err != nil {
			t.Fatalf("OnEscrowDeposited manual conflict: %v", err)
		}
		th.handler.WaitBackground()
		if len(th.refunder.surplusRefunds) != 1 || th.refunder.surplusRefunds[0] != "ISS-20260501-MAN001" {
			t.Fatalf("surplusRefunds = %+v, want [ISS-20260501-MAN001]", th.refunder.surplusRefunds)
		}

		th.payments.confirmOutcome = paymentsDB.OnChainPaymentAlreadyRecorded
		if err := th.handler.OnEscrowDeposited(context.Background(), 9, "ISS-20260501-DUP001", testTxHash, &logIdx); err != nil {
			t.Fatalf("OnEscrowDeposited duplicate: %v", err)
		}
		th.handler.WaitBackground()
		if len(th.delivery.recorded()) != 1 || len(th.refunder.recordedRefunds()) != 1 {
			t.Fatal("unexpected background work on already-recorded deposit")
		}

		th.payments.confirmErr = errors.New("db write error")
		if err := th.handler.OnEscrowDeposited(context.Background(), 9, "ISS-20260501-ERR001", testTxHash, &logIdx); err == nil {
			t.Fatal("expected error from OnEscrowDeposited")
		}
	})

	t.Run("OnEscrowSettled marks asset funded only when newly closed", func(t *testing.T) {
		th := newDvPTestHarness(t)

		th.payments.settledNewlyClosed = true
		th.payments.settledTokenAddr = testTokenAddress
		th.payments.settledTotalShares = 500
		if err := th.handler.OnEscrowSettled(context.Background(), 14, "ISS-20260501-SET001", testTxHash); err != nil {
			t.Fatalf("OnEscrowSettled (assetID > 0): %v", err)
		}
		if err := th.handler.OnEscrowSettled(context.Background(), 0, "ISS-20260501-SET002", testTxHash); err != nil {
			t.Fatalf("OnEscrowSettled (assetID == 0): %v", err)
		}

		th.payments.settledNewlyClosed = false
		if err := th.handler.OnEscrowSettled(context.Background(), 14, "ISS-20260501-SET003", testTxHash); err != nil {
			t.Fatalf("OnEscrowSettled (already closed): %v", err)
		}

		checks := th.refunder.recordedFundedChecks()
		if len(checks) != 2 || checks[0].realEstateID != 14 || checks[1].realEstateID != 0 {
			t.Fatalf("checks = %+v, want two funded checks (14 and 0)", checks)
		}

		th.payments.settledErr = errors.New("reconcile failed")
		if err := th.handler.OnEscrowSettled(context.Background(), 14, "ISS-20260501-SET004", testTxHash); err == nil {
			t.Fatal("expected error from OnEscrowSettled")
		}
	})

	t.Run("OnEscrowRefunded records normal and emergency notes and propagates errors", func(t *testing.T) {
		th := newDvPTestHarness(t)

		rIdx := 1
		if err := th.handler.OnEscrowRefunded(context.Background(), "ISS-20260501-REF001", testTxHash, &rIdx, false); err != nil {
			t.Fatalf("OnEscrowRefunded standard: %v", err)
		}
		if err := th.handler.OnEscrowRefunded(context.Background(), "ISS-20260501-REF002", testTxHash, &rIdx, true); err != nil {
			t.Fatalf("OnEscrowRefunded emergency: %v", err)
		}

		got := th.payments.recordedRefund
		if len(got) != 2 ||
			got[0].defaultReason != "PLATFORM" ||
			got[0].historyNote != "On-chain escrow refund observed" ||
			got[1].historyNote != "Escrow deposit reclaimed by investor after 72h emergency timeout" {
			t.Fatalf("unexpected recorded refunds: %+v", got)
		}

		th.payments.recordErr = errors.New("refund record error")
		if err := th.handler.OnEscrowRefunded(context.Background(), "ISS-20260501-REF003", testTxHash, &rIdx, false); err == nil {
			t.Fatal("expected error from OnEscrowRefunded")
		}
	})

	t.Run("StartWorkers, StopWorkers, and CloseAndWait coordinate daemons and in-flight jobs", func(t *testing.T) {
		th := newDvPTestHarness(t)
		th.orders.sweeperStarted = make(chan time.Duration, 2)
		th.orders.sweeperStopped = make(chan struct{}, 2)
		th.handler.blockchainSvc = blockchainService.NewService()
		th.handler.dvpWatcher = blockchainService.NewDvPWatcher(th.handler).WithPollInterval(time.Hour)

		th.handler.StartWorkers(context.Background())
		// Calling StartWorkers again while running must be a no-op.
		th.handler.StartWorkers(context.Background())

		select {
		case gotInterval := <-th.orders.sweeperStarted:
			if gotInterval != defaultOrderExpirationSweepInterval {
				t.Fatalf("sweeper interval = %v, want %v", gotInterval, defaultOrderExpirationSweepInterval)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for expiration sweeper to start")
		}

		th.handler.StopWorkers()
		select {
		case <-th.orders.sweeperStopped:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for expiration sweeper to stop")
		}
		// Stopping again when idle is safe.
		th.handler.StopWorkers()

		// Restart workers and verify CloseAndWait stops workers and drains background jobs.
		th.handler.StartWorkers(context.Background())
		select {
		case <-th.orders.sweeperStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for restarted sweeper")
		}

		releaseDelivery := make(chan struct{})
		th.delivery.blockCh = releaseDelivery
		th.payments.confirmOutcome = paymentsDB.OnChainPaymentConfirmed
		if err := th.handler.OnEscrowDeposited(context.Background(), 9, "ISS-20260501-DRAIN1", testTxHash, nil); err != nil {
			t.Fatalf("OnEscrowDeposited: %v", err)
		}

		closedDone := make(chan struct{})
		go func() {
			th.handler.CloseAndWait()
			close(closedDone)
		}()

		close(releaseDelivery)
		select {
		case <-closedDone:
		case <-time.After(2 * time.Second):
			t.Fatal("CloseAndWait did not finish after releasing background job")
		}

		if len(th.delivery.recorded()) != 1 {
			t.Fatalf("expected drained delivery, got %+v", th.delivery.recorded())
		}

		// Verify stalled on-chain order recovery dispatches Deliver and RefundEscrowOrder.
		th2 := newDvPTestHarness(t)
		th2.payments.stalledOrders = []paymentsDB.StalledOnChainOrderDTO{
			{OrderReference: "ISS-STALL-DEL", NeedsRefund: false},
			{OrderReference: "ISS-STALL-REF", NeedsRefund: true},
		}
		th2.handler.recoverStalledOnChainOrders(context.Background())
		th2.handler.WaitBackground()

		if got := th2.delivery.recorded(); len(got) != 1 || got[0].orderRef != "ISS-STALL-DEL" {
			t.Fatalf("expected recovered delivery for ISS-STALL-DEL, got %+v", got)
		}
		if got := th2.refunder.recordedRefunds(); len(got) != 1 || got[0].orderRef != "ISS-STALL-REF" || got[0].reason != "PLATFORM" {
			t.Fatalf("expected recovered refund for ISS-STALL-REF, got %+v", got)
		}

		// Exercise ListStalledOnChainOrders failure, nil paymentCoord guard, ticker firing, and ConfirmIssuanceOrderPayment chain-unavailable guard.
		th2.payments.stalledErr = errors.New("scan query failed")
		th2.handler.recoverStalledOnChainOrders(context.Background())

		thNilCoord := newDvPTestHarness(t)
		thNilCoord.handler.paymentCoord = nil
		thNilCoord.handler.recoverStalledOnChainOrders(context.Background())

		tickCtx, tickCancel := context.WithTimeout(context.Background(), 12*time.Millisecond)
		thNilCoord.handler.runStalledOnChainOrderRecovery(tickCtx, 2*time.Millisecond)
		tickCancel()

		adminTok := dvpIssueToken(t, 88, authUtils.RoleAdmin)
		userTok := dvpIssueToken(t, 77, authUtils.RoleUser)
		thChainDown := newDvPTestHarness(t)
		thChainDown.handler.blockchainSvc = blockchainService.NewService()
		closedDB, openErr := sql.Open("pgx", "postgres://invalid:invalid@127.0.0.1:1/invalid?sslmode=disable")
		if openErr != nil {
			t.Fatalf("sql.Open: %v", openErr)
		}
		_ = closedDB.Close()
		prevDB := globals.DB
		globals.DB = closedDB
		prevEth := blockchainGlobals.EthClient
		blockchainGlobals.EthClient = new(ethclient.Client)
		defer func() {
			blockchainGlobals.EthClient = prevEth
			globals.DB = prevDB
		}()

		recForbidden := doDvPRequest(thChainDown.engine, http.MethodPost, "/api/v1/assets/real-estate/issuance/orders/ISS-20260501-CHAIN0/confirm-payment", userTok, nil)
		if recForbidden.Code != http.StatusForbidden {
			t.Fatalf("ConfirmIssuanceOrderPayment(non-admin) status = %d, want 403", recForbidden.Code)
		}
		rec := doDvPRequest(thChainDown.engine, http.MethodPost, "/api/v1/assets/real-estate/issuance/orders/ISS-20260501-CHAIN0/confirm-payment", adminTok, nil)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("ConfirmIssuanceOrderPayment(chain unavailable) status = %d, want 503", rec.Code)
		}
	})
}

type fakeTrexInitializer struct {
	err error
}

func (f *fakeTrexInitializer) DeployAllImplementations(context.Context) ([]server.ContractDetails, error) {
	return []server.ContractDetails{{Name: "TOKEN"}}, f.err
}
func (f *fakeTrexInitializer) DeployIdentityFactory(context.Context) (server.ContractDetails, error) {
	return server.ContractDetails{Name: "IDENTITY_FACTORY"}, f.err
}
func (f *fakeTrexInitializer) ConfigureAuthority(context.Context) (server.TxHashName, error) {
	return server.TxHashName{}, f.err
}
func (f *fakeTrexInitializer) DeployAndInitTrexFactory(context.Context) error {
	return f.err
}
func (f *fakeTrexInitializer) DeployTrexSuite(context.Context) ([]server.ContractDetails, error) {
	return []server.ContractDetails{{Name: "IRS"}}, f.err
}
func (f *fakeTrexInitializer) DeployDvPEscrow(_ context.Context, _ server.DeployDvPEscrowRequest) (server.ContractDetails, error) {
	return server.ContractDetails{Name: "DVP_ESCROW"}, f.err
}

func TestBlockchainHandlerGuardsAndValidation(t *testing.T) {
	closedDB, err := sql.Open("pgx", "postgres://invalid:invalid@127.0.0.1:1/invalid?sslmode=disable")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	_ = closedDB.Close()
	prevDB := globals.DB
	globals.DB = closedDB
	t.Cleanup(func() { globals.DB = prevDB })

	th := newDvPTestHarness(t)
	fakeInit := &fakeTrexInitializer{}
	th.handler.blockchainSvc = blockchainService.NewService()
	th.handler.trexInitSvc = fakeInit
	th.handler.orderSvc = ordersService.NewService()
	th.handler.userSvc = usersService.NewService()

	userTok := dvpIssueToken(t, 17, authUtils.RoleUser)
	adminTok := dvpIssueToken(t, 1, authUtils.RoleAdmin)

	// Initialization routes reject USER with 403 and ADMIN with 403 while trexInitEnabled is false.
	for _, path := range []string{
		"/api/v1/trex/init/implementations",
		"/api/v1/trex/init/contract/factory/identity",
		"/api/v1/trex/init/authority/configure",
		"/api/v1/trex/init/contract/factory/trexFactory",
		"/api/v1/trex/init/suite/deploy",
		"/api/v1/trex/init/dvp-escrow",
	} {
		if rec := doDvPRequest(th.engine, http.MethodPost, path, userTok, []byte(`{}`)); rec.Code != http.StatusForbidden {
			t.Fatalf("USER %s: status = %d, want 403", path, rec.Code)
		}
		if rec := doDvPRequest(th.engine, http.MethodPost, path, adminTok, []byte(`{}`)); rec.Code != http.StatusForbidden {
			t.Fatalf("ADMIN disabled %s: status = %d, want 403", path, rec.Code)
		}
	}

	th.handler.trexInitEnabled = true

	// DeployDvPEscrowAsync rejects malformed JSON and invalid addresses synchronously with 400.
	if rec := doDvPRequest(th.engine, http.MethodPost, "/api/v1/trex/init/dvp-escrow", adminTok, []byte(`{bad`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON status = %d, want 400", rec.Code)
	}
	if rec := doDvPRequest(th.engine, http.MethodPost, "/api/v1/trex/init/dvp-escrow", adminTok, []byte(`{"eurcAddress":"0x0"}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid address status = %d, want 400", rec.Code)
	}

	validEscrowBody := []byte(`{"eurcAddress":"` + testInvestorWallet + `","usdcAddress":"` + testUSDCAddress + `","feeTreasuryAddress":"` + testPayoutWallet + `"}`)

	// Both success and error paths of all 6 initialization routes.
	for _, wantErr := range []error{nil, errors.New("boom")} {
		fakeInit.err = wantErr
		syncWant := http.StatusOK
		if wantErr != nil {
			syncWant = http.StatusInternalServerError
		}
		for _, tc := range []struct {
			path string
			body []byte
			want int
		}{
			{path: "/api/v1/trex/init/implementations", body: []byte(`{}`), want: http.StatusAccepted},
			{path: "/api/v1/trex/init/contract/factory/identity", body: []byte(`{}`), want: syncWant},
			{path: "/api/v1/trex/init/authority/configure", body: []byte(`{}`), want: syncWant},
			{path: "/api/v1/trex/init/contract/factory/trexFactory", body: []byte(`{}`), want: http.StatusAccepted},
			{path: "/api/v1/trex/init/suite/deploy", body: []byte(`{}`), want: http.StatusAccepted},
			{path: "/api/v1/trex/init/dvp-escrow", body: validEscrowBody, want: http.StatusAccepted},
		} {
			rec := doDvPRequest(th.engine, http.MethodPost, tc.path, adminTok, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("err=%v %s status = %d, want %d; body = %s", wantErr, tc.path, rec.Code, tc.want, rec.Body.String())
			}
		}
		th.handler.WaitBackground()
	}

	// Read-only info routes and malformed JSON / role / DB error guards on blockchain endpoints.
	if rec := doDvPRequest(th.engine, http.MethodGet, "/api/v1/trex/suite", adminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /trex/suite status = %d, want 200", rec.Code)
	}
	if rec := doDvPRequest(th.engine, http.MethodGet, "/api/v1/contract/token/"+testTokenAddress+"/infos", adminTok, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /contract/token/:addr/infos status = %d, want 200", rec.Code)
	}

	for _, tc := range []struct {
		path        string
		validBody   []byte
		wantDBError int
	}{
		{path: "/api/v1/contract/identity", validBody: []byte(`{"walletAddress":"` + testInvestorWallet + `"}`), wantDBError: http.StatusInternalServerError},
		{path: "/api/v1/contract/identity/claims/add", validBody: []byte(`{"identityAddress":"` + testInvestorWallet + `","claimTopic":7}`), wantDBError: http.StatusBadRequest},
		{path: "/api/v1/contract/token", validBody: []byte(`{"tokenName":"T","symbol":"T","nbDecimal":-1,"totalShares":"10","maxSharesPerInvestor":"5"}`), wantDBError: http.StatusBadRequest},
		{path: "/api/v1/contract/token/burn", validBody: []byte(`{"tokenContractAddress":"` + testTokenAddress + `","to":"` + testInvestorWallet + `","amount":1}`), wantDBError: http.StatusInternalServerError},
	} {
		if rec := doDvPRequest(th.engine, http.MethodPost, tc.path, userTok, []byte(`{}`)); rec.Code != http.StatusForbidden {
			t.Fatalf("USER %s status = %d, want 403", tc.path, rec.Code)
		}
		if rec := doDvPRequest(th.engine, http.MethodPost, tc.path, adminTok, []byte(`{bad`)); rec.Code != http.StatusInternalServerError {
			t.Fatalf("bad JSON %s status = %d, want 500", tc.path, rec.Code)
		}
		if rec := doDvPRequest(th.engine, http.MethodPost, tc.path, adminTok, tc.validBody); rec.Code != tc.wantDBError {
			t.Fatalf("validBody %s status = %d, want %d; body = %s", tc.path, rec.Code, tc.wantDBError, rec.Body.String())
		}
	}

	// Closed-DB error paths on user/order handlers.
	if rec := doDvPRequest(th.engine, http.MethodGet, "/api/v1/users/me/kyc/onchain", userTok, nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET /users/me/kyc/onchain closed DB status = %d, want 500", rec.Code)
	}
	if rec := doDvPRequest(th.engine, http.MethodGet, "/api/v1/users/17/favorites/real-estates", userTok, nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET favorites closed DB status = %d, want 500", rec.Code)
	}
	if rec := doDvPRequest(th.engine, http.MethodPatch, "/api/v1/users/17/role", adminTok, []byte(`{"role":"MANAGER","extra":1}`)); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH role unknown field status = %d, want 400", rec.Code)
	}
	if rec := doDvPRequest(th.engine, http.MethodPatch, "/api/v1/users/17/role", adminTok, []byte(`{"role":"MANAGER"}`)); rec.Code != http.StatusInternalServerError {
		t.Fatalf("PATCH role closed DB status = %d, want 500", rec.Code)
	}
	if rec := doDvPRequest(th.engine, http.MethodGet, "/api/v1/assets/real-estate/issuance/orders", userTok, nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET orders closed DB status = %d, want 500", rec.Code)
	}

	// Closed-DB and payload validation paths on KYC handlers.
	for _, kycCase := range []struct {
		method string
		path   string
		tok    string
		body   []byte
		want   int
	}{
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications", tok: userTok, body: []byte(`{bad`), want: http.StatusBadRequest},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications", tok: userTok, body: []byte(`{"declared_full_name":"","declared_country_code":"FR"}`), want: http.StatusBadRequest},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications", tok: userTok, body: []byte(`{"declared_full_name":"Claire Dupont","declared_country_code":"FR"}`), want: http.StatusInternalServerError},
		{method: http.MethodGet, path: "/api/v1/users/kyc/verifications?status=invalid", tok: adminTok, want: http.StatusBadRequest},
		{method: http.MethodGet, path: "/api/v1/users/kyc/verifications?status=submitted", tok: adminTok, want: http.StatusInternalServerError},
		{method: http.MethodGet, path: "/api/v1/users/kyc/verifications/42", tok: adminTok, want: http.StatusInternalServerError},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications/42/approve", tok: adminTok, body: []byte(`{bad`), want: http.StatusBadRequest},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications/42/approve", tok: adminTok, body: []byte(`{"expires_at":"2030-01-01T00:00:00Z"}`), want: http.StatusInternalServerError},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications/42/reject", tok: adminTok, body: []byte(`{bad`), want: http.StatusBadRequest},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications/42/reject", tok: adminTok, body: []byte(`{"reason":"expired doc"}`), want: http.StatusInternalServerError},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications/42/revoke", tok: adminTok, body: []byte(`{bad`), want: http.StatusBadRequest},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications/42/revoke", tok: adminTok, body: []byte(`{"reason":"sanctions"}`), want: http.StatusInternalServerError},
		{method: http.MethodPost, path: "/api/v1/users/kyc/verifications/42/sync-onchain", tok: adminTok, body: []byte(`{}`), want: http.StatusInternalServerError},
	} {
		if rec := doDvPRequest(th.engine, kycCase.method, kycCase.path, kycCase.tok, kycCase.body); rec.Code != kycCase.want {
			t.Fatalf("%s %s status = %d, want %d; body = %s", kycCase.method, kycCase.path, rec.Code, kycCase.want, rec.Body.String())
		}
	}
}
