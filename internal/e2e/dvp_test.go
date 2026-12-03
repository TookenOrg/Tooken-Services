//go:build integration

package e2e

import (
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/contracts/mocks"
	chainsvc "github.com/TookenOrg/tooken-services/internal/blockchain/services"
	chainutils "github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	ordersvc "github.com/TookenOrg/tooken-services/internal/orders/services"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/google/uuid"
)

const (
	routeDvPEscrowInit = "/trex/init/dvp-escrow"

	statusCancelled = int(server.IssuanceOrderStatusIdCancelled)
	statusExpired   = int(server.IssuanceOrderStatusIdExpired)
	statusRefunded  = int(server.IssuanceOrderStatusIdRefunded)
)

type dvpPlatform struct {
	*platform
	eurcAddr     common.Address
	usdcAddr     common.Address
	escrowAddr   common.Address
	treasuryAddr common.Address
	eurc         *mocks.MockEIP3009Stablecoin
	usdc         *mocks.MockEIP3009Stablecoin
	escrow       *contracts.TookenDvPEscrow
	chainID      *big.Int
}

type externalInvestor struct {
	account
	key    *ecdsa.PrivateKey
	wallet common.Address
}

// TestOnChainDvP stands up a full platform with EIP-3009 EURC/USDC mocks and
// TookenDvPEscrow, then exercises all on-chain primary-market DvP journeys.
func TestOnChainDvP(t *testing.T) {
	dp := bootDvPPlatform(t)

	workerCtx, stopWorkers := context.WithCancel(context.Background())
	dp.handler.StartWorkers(workerCtx)
	t.Cleanup(func() {
		stopWorkers()
		dp.handler.StopWorkers()
	})

	t.Run("gasless EIP-3009 EURC payment settles atomically and splits principal and fee", func(t *testing.T) {
		dvpGaslessEURCSettlesAtomically(t, dp)
	})
	t.Run("direct on-chain USDC deposit is caught by watcher and pays asset override wallet", func(t *testing.T) {
		dvpDirectUSDCDepositWithAssetPayoutOverride(t, dp)
	})
	t.Run("manual off-chain confirmation coexists on the same platform", func(t *testing.T) {
		dvpManualConfirmationCoexists(t, dp)
	})
	t.Run("lapsed reservation rejects payment and sweeper expires order and frees shares", func(t *testing.T) {
		dvpLapsedReservationExpiresAndReleasesShares(t, dp)
	})
	t.Run("tampered quotes and forged EIP-3009 signatures are rejected", func(t *testing.T) {
		dvpTamperedQuoteAndSignatureRejected(t, dp)
	})
	t.Run("struck-off investor after escrow deposit triggers automatic full refund", func(t *testing.T) {
		dvpStruckOffAfterDepositRefundsFullAmount(t, dp)
	})
	t.Run("emergency reclaim before 72 hours reverts on chain", func(t *testing.T) {
		dvpEmergencyReclaimBeforeUnlockReverts(t, dp)
	})
	t.Run("watcher catches up missed deposits from persisted block cursor after downtime", func(t *testing.T) {
		dvpWatcherCatchesUpAfterDowntime(t, dp, &stopWorkers)
	})
	t.Run("external wallet challenge, link, post-KYC rotation and forged signature checks", func(t *testing.T) {
		dvpExternalWalletLinkAndPostKYCRotation(t, dp)
	})
	t.Run("investor cancellation, settled DvP refund refusal, and manual share burn refund", func(t *testing.T) {
		dvpCancelAndAdminPostDeliveryRefund(t, dp)
	})
	t.Run("paused escrow preserves deposit on settle revert until unpaused and retried", func(t *testing.T) {
		dvpPausedEscrowPreservesDepositUntilUnpauseAndRetry(t, dp)
	})
	t.Run("manual and on-chain payment collision is guarded and surplus deposit auto-refunded", func(t *testing.T) {
		dvpManualAndOnChainCollisionGuardedAndSurplusRefunded(t, dp)
	})
	t.Run("settling the final share via DvP transitions the asset to funded", func(t *testing.T) {
		dvpFinalShareTransitionsAssetToFunded(t, dp)
	})
	t.Run("emergency reclaim after 72 hours refunds investor and watcher reconciles order", func(t *testing.T) {
		dvpEmergencyReclaimAfterUnlockReconcilesOrder(t, dp)
	})
}

// ---- setup & helpers ------------------------------------------------------

func bootDvPPlatform(t *testing.T) *dvpPlatform {
	t.Helper()

	p := bootPlatform(t)
	ctx := context.Background()

	if hdr, err := p.eth.HeaderByNumber(ctx, nil); err == nil {
		nowUnix := time.Now().Unix()
		if hdr.Time > uint64(nowUnix)+60 {
			_ = p.eth.Client().Call(nil, "hardhat_reset")
			_ = p.eth.Client().Call(nil, "evm_setNextBlockTimestamp", nowUnix)
			_ = p.eth.Client().Call(nil, "evm_mine")
		} else if hdr.Time < uint64(nowUnix) {
			_ = p.eth.Client().Call(nil, "evm_setNextBlockTimestamp", nowUnix)
			_ = p.eth.Client().Call(nil, "evm_mine")
		}
	}

	var snapID string
	if err := p.eth.Client().Call(&snapID, "evm_snapshot"); err == nil && snapID != "" {
		t.Cleanup(func() {
			var reverted bool
			_ = p.eth.Client().Call(&reverted, "evm_revert", snapID)
		})
	}

	initialise(t, p)

	chainID, err := p.eth.ChainID(ctx)
	if err != nil {
		t.Fatalf("ChainID: %v", err)
	}

	eurcAddr, eurc := deployMockStablecoin(t, p, "Euro Coin", "EURC")
	usdcAddr, usdc := deployMockStablecoin(t, p, "USD Coin", "USDC")

	treasuryKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	treasuryAddr := crypto.PubkeyToAddress(treasuryKey.PublicKey)

	p.call(t, http.MethodPost, routeDvPEscrowInit, p.admin.token, server.DeployDvPEscrowRequest{
		EurcAddress:        eurcAddr.Hex(),
		UsdcAddress:        usdcAddr.Hex(),
		FeeTreasuryAddress: treasuryAddr.Hex(),
	}).expect(t, http.StatusAccepted, "deploy TookenDvPEscrow")
	p.handler.WaitBackground()

	var escrowHex string
	if err := p.db.QueryRow(`SELECT address FROM blk.contract_role WHERE contract_name = 'DVP_ESCROW'`).Scan(&escrowHex); err != nil {
		t.Fatalf("read DVP_ESCROW address: %v", err)
	}
	escrowAddr := common.HexToAddress(escrowHex)
	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, p.eth)
	if err != nil {
		t.Fatalf("bind TookenDvPEscrow: %v", err)
	}

	return &dvpPlatform{
		platform:     p,
		eurcAddr:     eurcAddr,
		usdcAddr:     usdcAddr,
		escrowAddr:   escrowAddr,
		treasuryAddr: treasuryAddr,
		eurc:         eurc,
		usdc:         usdc,
		escrow:       escrow,
		chainID:      chainID,
	}
}

func deployMockStablecoin(t *testing.T, p *platform, name, symbol string) (common.Address, *mocks.MockEIP3009Stablecoin) {
	t.Helper()

	ctx := context.Background()
	var (
		deployed common.Address
		binding  *mocks.MockEIP3009Stablecoin
	)
	tx, err := chainutils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
		addr, deployTx, inst, deployErr := mocks.DeployMockEIP3009Stablecoin(opts, p.eth, name, symbol, 6)
		if deployErr != nil {
			return nil, deployErr
		}
		deployed = addr
		binding = inst
		return deployTx, nil
	})
	if err != nil {
		t.Fatalf("deploy %s mock: %v", symbol, err)
	}
	if _, err := chainutils.WaitDeployedTransaction(ctx, tx, true); err != nil {
		t.Fatalf("wait %s mock deploy: %v", symbol, err)
	}
	return deployed, binding
}

func (dp *dvpPlatform) mintStablecoin(t *testing.T, coin *mocks.MockEIP3009Stablecoin, to common.Address, units int64) {
	t.Helper()

	ctx := context.Background()
	tx, err := chainutils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
		return coin.Mint(opts, to, big.NewInt(units))
	})
	if err != nil {
		t.Fatalf("mint stablecoin to %s: %v", to.Hex(), err)
	}
	if _, err := chainutils.WaitDeployedTransaction(ctx, tx, false); err != nil {
		t.Fatalf("wait stablecoin mint: %v", err)
	}
}

func (dp *dvpPlatform) fundETH(t *testing.T, to common.Address, wei *big.Int) {
	t.Helper()

	ctx := context.Background()
	tx, err := chainutils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
		nonce, err := dp.eth.PendingNonceAt(opts.Context, opts.From)
		if err != nil {
			return nil, err
		}
		gasTip, err := dp.eth.SuggestGasTipCap(opts.Context)
		if err != nil {
			return nil, err
		}
		hdr, err := dp.eth.HeaderByNumber(opts.Context, nil)
		if err != nil {
			return nil, err
		}
		gasFeeCap := new(big.Int).Add(new(big.Int).Mul(hdr.BaseFee, big.NewInt(2)), gasTip)
		unsigned := types.NewTx(&types.DynamicFeeTx{
			ChainID:   dp.chainID,
			Nonce:     nonce,
			GasTipCap: gasTip,
			GasFeeCap: gasFeeCap,
			Gas:       21_000,
			To:        &to,
			Value:     wei,
		})
		signed, err := opts.Signer(opts.From, unsigned)
		if err != nil {
			return nil, err
		}
		if err := dp.eth.SendTransaction(opts.Context, signed); err != nil {
			return nil, err
		}
		return signed, nil
	})
	if err != nil {
		t.Fatalf("fund ETH to %s: %v", to.Hex(), err)
	}
	if _, err := chainutils.WaitDeployedTransaction(ctx, tx, false); err != nil {
		t.Fatalf("wait ETH transfer: %v", err)
	}
}

func (dp *dvpPlatform) stablecoinBalance(t *testing.T, coin *mocks.MockEIP3009Stablecoin, holder common.Address) *big.Int {
	t.Helper()

	bal, err := coin.BalanceOf(&bind.CallOpts{}, holder)
	if err != nil {
		t.Fatalf("stablecoin balanceOf(%s): %v", holder.Hex(), err)
	}
	return bal
}

func signPersonalMessage(t *testing.T, key *ecdsa.PrivateKey, message string) string {
	t.Helper()

	prefixed := fmt.Sprintf("\x19Ethereum Signed Message:\n%d%s", len(message), message)
	digest := crypto.Keccak256([]byte(prefixed))
	sig, err := crypto.Sign(digest, key)
	if err != nil {
		t.Fatalf("sign personal message: %v", err)
	}
	sig[64] += 27
	return "0x" + hex.EncodeToString(sig)
}

func (dp *dvpPlatform) linkExternalWallet(t *testing.T, a account, key *ecdsa.PrivateKey) server.UserWalletStatus {
	t.Helper()

	walletAddr := crypto.PubkeyToAddress(key.PublicKey)
	chalResp := dp.call(t, http.MethodPost, "/users/me/wallet/challenge", a.token, server.UserWalletChallengeRequest{
		WalletAddress: walletAddr.Hex(),
	}).expect(t, http.StatusOK, "wallet challenge for "+a.email)
	chal := decode[server.UserWalletChallengeResponse](t, chalResp)

	sig := signPersonalMessage(t, key, chal.Message)
	linkResp := dp.call(t, http.MethodPost, "/users/me/wallet", a.token, server.UserWalletLinkRequest{
		WalletAddress: walletAddr.Hex(),
		Signature:     sig,
	}).expect(t, http.StatusOK, "wallet link for "+a.email)
	return decode[server.UserWalletStatus](t, linkResp)
}

// onboardExternalInvestor creates a user, links an external self-custodial EOA
// (with 0 ETH for gasless testing), and approves + syncs KYC onto the chain.
func (dp *dvpPlatform) onboardExternalInvestor(t *testing.T, fullName string) externalInvestor {
	t.Helper()

	a := dp.signUp(t, fullName)
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	walletAddr := crypto.PubkeyToAddress(key.PublicKey)

	linked := dp.linkExternalWallet(t, a, key)
	if linked.Custody == nil || string(*linked.Custody) != "external" {
		t.Fatalf("custody = %v, want external", linked.Custody)
	}

	verifID := dp.submitKyc(t, a, fullName)
	dp.approveKyc(t, verifID)
	synced := dp.syncKyc(t, verifID)
	if !strings.EqualFold(synced.WalletAddress, walletAddr.Hex()) {
		t.Fatalf("synced wallet = %s, want %s", synced.WalletAddress, walletAddr.Hex())
	}

	statusResp := dp.call(t, http.MethodGet, "/users/me/wallet", a.token, nil).
		expect(t, http.StatusOK, "wallet status after KYC")
	status := decode[server.UserWalletStatus](t, statusResp)
	if !status.CanPayOnchain || !status.IsVerified {
		t.Fatalf("external investor cannot pay on-chain after KYC sync: %+v", status)
	}

	a.wallet = walletAddr
	return externalInvestor{account: a, key: key, wallet: walletAddr}
}

type dvpAssetSpec struct {
	title               string
	currencyCode        string
	totalShares         int
	pricePerShare       string
	entryFeeRate        string
	maxPerInvestor      int
	issuerWallet        string
	payoutWalletAddress *string
}

func (dp *dvpPlatform) listDvPAsset(t *testing.T, spec dvpAssetSpec) (int, common.Address) {
	t.Helper()

	registration := fmt.Sprintf("DVP-%d", emailSequence.Add(1))
	issuerWallet := spec.issuerWallet
	r := dp.call(t, http.MethodPost, "/assets/issuers", dp.admin.token, server.IssuerWriteRequest{
		Name:               spec.title + " SPV",
		LegalForm:          "SAS",
		CountryCode:        "FR",
		RegistrationNumber: &registration,
		WalletAddress:      &issuerWallet,
	}).expect(t, http.StatusCreated, "issuer of "+spec.title)
	issuer := decode[server.Issuer](t, r)

	cfg := map[string]any{
		"total_shares":              strconv.Itoa(spec.totalShares),
		"price_per_share":           spec.pricePerShare,
		"currency_code":             strings.ToLower(spec.currencyCode),
		"yield":                     "5.00",
		"payment_frequency":         1,
		"payment_frequency_type_id": 1,
		"entry_fee_rate":            spec.entryFeeRate,
		"max_shares_per_investor":   strconv.Itoa(spec.maxPerInvestor),
	}
	if spec.payoutWalletAddress != nil {
		cfg["payout_wallet_address"] = *spec.payoutWalletAddress
	}

	payload := map[string]any{
		"title":          spec.title,
		"description":    "Real-estate offering configured for atomic DvP settlement.",
		"estate_type_id": 1,
		"issuer_id":      issuer.Id,
		"address": map[string]any{
			"street": "10 rue de la Paix", "postal_code": "75002", "city": "Paris", "country_code": "fr",
		},
		"configuration": cfg,
		"media":         []map[string]any{{"url": "https://e2e.test/dvp.jpg", "is_cover": true}},
	}

	r = dp.call(t, http.MethodPost, "/assets/real-estates", dp.admin.token, payload).
		expect(t, http.StatusCreated, "create DvP asset "+spec.title)
	assetID := decode[server.RealEstate](t, r).Id
	tokenAddr := dp.publish(t, assetID)
	dp.openFundraising(t, assetID)
	return assetID, tokenAddr
}

func (dp *dvpPlatform) getPaymentQuote(t *testing.T, inv externalInvestor, orderRef string) server.IssuanceOrderPaymentQuote {
	t.Helper()

	r := dp.call(t, http.MethodGet, "/assets/real-estate/issuance/orders/"+orderRef+"/payment-quote", inv.token, nil).
		expect(t, http.StatusOK, "payment quote for "+orderRef)
	return decode[server.IssuanceOrderPaymentQuoteResponse](t, r).Data
}

func (dp *dvpPlatform) signEIP3009Authorization(
	t *testing.T,
	key *ecdsa.PrivateKey,
	quote server.IssuanceOrderPaymentQuote,
) server.SubmitIssuanceOrderAuthorizationRequest {
	t.Helper()

	value, ok := new(big.Int).SetString(quote.Authorization.Value, 10)
	if !ok {
		t.Fatalf("invalid authorization value %q", quote.Authorization.Value)
	}
	nonceBytes, err := hex.DecodeString(strings.TrimPrefix(quote.Authorization.Nonce, "0x"))
	if err != nil || len(nonceBytes) != 32 {
		t.Fatalf("invalid authorization nonce %q: %v", quote.Authorization.Nonce, err)
	}
	var nonce [32]byte
	copy(nonce[:], nonceBytes)

	digest, err := chainutils.ComputeReceiveWithAuthorizationDigest(
		dp.chainID,
		common.HexToAddress(quote.PaymentToken.Address),
		quote.PaymentToken.Name,
		quote.PaymentToken.Version,
		common.HexToAddress(quote.Authorization.From),
		common.HexToAddress(quote.Authorization.To),
		value,
		big.NewInt(quote.Authorization.ValidAfter),
		big.NewInt(quote.Authorization.ValidBefore),
		nonce,
	)
	if err != nil {
		t.Fatalf("ComputeReceiveWithAuthorizationDigest: %v", err)
	}

	sig, err := crypto.Sign(digest[:], key)
	if err != nil {
		t.Fatalf("sign EIP-3009 digest: %v", err)
	}
	sig[64] += 27

	return server.SubmitIssuanceOrderAuthorizationRequest{
		ValidAfter:  quote.Authorization.ValidAfter,
		ValidBefore: quote.Authorization.ValidBefore,
		Nonce:       quote.Authorization.Nonce,
		Signature:   "0x" + hex.EncodeToString(sig),
	}
}

func quoteToContractStruct(t *testing.T, q server.IssuanceOrderPaymentQuote) (contracts.TookenDvPEscrowOrderQuote, []byte) {
	t.Helper()

	orderKeyBytes, err := hex.DecodeString(strings.TrimPrefix(q.Quote.OrderKey, "0x"))
	if err != nil || len(orderKeyBytes) != 32 {
		t.Fatalf("decode orderKey %q: %v", q.Quote.OrderKey, err)
	}
	var orderKey [32]byte
	copy(orderKey[:], orderKeyBytes)

	sharesAmt, ok := new(big.Int).SetString(q.Quote.SharesAmount, 10)
	if !ok {
		t.Fatalf("parse sharesAmount %q", q.Quote.SharesAmount)
	}
	grossAmt, ok := new(big.Int).SetString(q.Quote.GrossAmount, 10)
	if !ok {
		t.Fatalf("parse grossAmount %q", q.Quote.GrossAmount)
	}
	feeAmt, ok := new(big.Int).SetString(q.Quote.FeeAmount, 10)
	if !ok {
		t.Fatalf("parse feeAmount %q", q.Quote.FeeAmount)
	}

	opSig, err := hex.DecodeString(strings.TrimPrefix(q.QuoteSignature, "0x"))
	if err != nil {
		t.Fatalf("decode quoteSignature: %v", err)
	}

	return contracts.TookenDvPEscrowOrderQuote{
		OrderKey:        orderKey,
		Payer:           common.HexToAddress(q.Quote.Payer),
		PaymentToken:    common.HexToAddress(q.Quote.PaymentToken),
		SecurityToken:   common.HexToAddress(q.Quote.SecurityToken),
		PayoutWallet:    common.HexToAddress(q.Quote.PayoutWallet),
		SharesAmount:    sharesAmt,
		GrossAmount:     grossAmt,
		FeeAmount:       feeAmt,
		DepositDeadline: big.NewInt(q.Quote.DepositDeadline),
	}, opSig
}

// mineBlocks advances Hardhat's automined chain by n empty blocks so the
// confirmation-depth guard in DvPWatcher sees newly deposited events as finalized.
func (dp *dvpPlatform) mineBlocks(t *testing.T, n int) {
	t.Helper()
	for range n {
		if err := dp.eth.Client().Call(nil, "evm_mine"); err != nil {
			t.Fatalf("evm_mine: %v", err)
		}
	}
}

// ---- journeys -------------------------------------------------------------

func dvpGaslessEURCSettlesAtomically(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Villa Belair DvP EURC",
		currencyCode:   "EUR",
		totalShares:    100,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.5",
		maxPerInvestor: 50,
		issuerWallet:   issuerWallet.Hex(),
	})

	alice := dp.onboardExternalInvestor(t, "Alice Gasless EURC")
	// Alice has 0 ETH for gas and exact 1,025.00 EURC (10 shares * 100 + 2.5% fee).
	dp.mintStablecoin(t, dp.eurc, alice.wallet, 1_025_000_000)

	treasuryBefore := dp.stablecoinBalance(t, dp.eurc, dp.treasuryAddr)

	r, err := dp.placeOrder(alice.account, assetID, 10, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "place EURC order"))

	quote := dp.getPaymentQuote(t, alice, order.OrderRef)
	if !strings.EqualFold(quote.PaymentToken.Address, dp.eurcAddr.Hex()) {
		t.Fatalf("payment token = %s, want EURC %s", quote.PaymentToken.Address, dp.eurcAddr.Hex())
	}
	if quote.TotalAmount != "1025000000" {
		t.Fatalf("totalAmount = %s, want 1025000000", quote.TotalAmount)
	}

	authReq := dp.signEIP3009Authorization(t, alice.key, quote)
	subResp := dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+order.OrderRef+"/submit-authorization", alice.token, authReq).
		expect(t, http.StatusOK, "submit EIP-3009 authorization")
	sub := decode[server.SubmitIssuanceOrderAuthorizationResponse](t, subResp)
	if !strings.HasPrefix(sub.Data.TxHash, "0x") {
		t.Fatalf("expected deposit tx hash, got %q", sub.Data.TxHash)
	}

	dp.handler.WaitBackground()
	closed := dp.awaitOrder(t, alice.account, order.OrderRef, "CLOSED")
	if closed.DeliveryTxHash == nil || *closed.DeliveryTxHash == "" {
		t.Fatalf("closed order carries no settlement tx hash: %+v", closed)
	}

	if got := dp.balanceOf(t, tokenAddr, alice.wallet); got.Cmp(shares(10)) != 0 {
		t.Fatalf("Alice share balance = %s, want %s", got, shares(10))
	}
	if got := dp.stablecoinBalance(t, dp.eurc, alice.wallet); got.Sign() != 0 {
		t.Fatalf("Alice EURC balance = %s, want 0", got)
	}
	if got := dp.stablecoinBalance(t, dp.eurc, issuerWallet); got.Cmp(big.NewInt(1_000_000_000)) != 0 {
		t.Fatalf("issuer EURC balance = %s, want 1000000000", got)
	}
	treasuryDelta := new(big.Int).Sub(dp.stablecoinBalance(t, dp.eurc, dp.treasuryAddr), treasuryBefore)
	if treasuryDelta.Cmp(big.NewInt(25_000_000)) != 0 {
		t.Fatalf("treasury EURC delta = %s, want 25000000", treasuryDelta)
	}
	if got := dp.stablecoinBalance(t, dp.eurc, dp.escrowAddr); got.Sign() != 0 {
		t.Fatalf("escrow EURC balance = %s, want 0 after settlement", got)
	}
}

func dvpDirectUSDCDepositWithAssetPayoutOverride(t *testing.T, dp *dvpPlatform) {
	issuerDefaultKey, _ := crypto.GenerateKey()
	issuerDefaultWallet := crypto.PubkeyToAddress(issuerDefaultKey.PublicKey)

	overrideKey, _ := crypto.GenerateKey()
	overrideWallet := crypto.PubkeyToAddress(overrideKey.PublicKey)
	overrideHex := overrideWallet.Hex()

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:               "Manhattan Loft USDC",
		currencyCode:        "USD",
		totalShares:         50,
		pricePerShare:       "200.00",
		entryFeeRate:        "2.0",
		maxPerInvestor:      25,
		issuerWallet:        issuerDefaultWallet.Hex(),
		payoutWalletAddress: &overrideHex,
	})

	bob := dp.onboardExternalInvestor(t, "Bob Direct USDC")
	dp.fundETH(t, bob.wallet, big.NewInt(1e17)) // 0.1 ETH so Bob can send approve + deposit directly
	dp.mintStablecoin(t, dp.usdc, bob.wallet, 1_020_000_000)

	treasuryBefore := dp.stablecoinBalance(t, dp.usdc, dp.treasuryAddr)

	r, err := dp.placeOrder(bob.account, assetID, 5, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "place USDC order"))

	quote := dp.getPaymentQuote(t, bob, order.OrderRef)
	if !strings.EqualFold(quote.PaymentToken.Address, dp.usdcAddr.Hex()) {
		t.Fatalf("payment token = %s, want USDC %s", quote.PaymentToken.Address, dp.usdcAddr.Hex())
	}
	if !strings.EqualFold(quote.Quote.PayoutWallet, overrideWallet.Hex()) {
		t.Fatalf("quote payout wallet = %s, want override %s", quote.Quote.PayoutWallet, overrideWallet.Hex())
	}

	solQuote, opSig := quoteToContractStruct(t, quote)
	bobAuth, err := bind.NewKeyedTransactorWithChainID(bob.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}

	// Bob approves USDC and calls TookenDvPEscrow.deposit directly without calling /authorization.
	appTx, err := dp.usdc.Approve(bobAuth, dp.escrowAddr, big.NewInt(1_020_000_000))
	if err != nil {
		t.Fatalf("Bob USDC approve: %v", err)
	}
	if _, err := chainutils.WaitDeployedTransaction(context.Background(), appTx, false); err != nil {
		t.Fatalf("wait Bob USDC approve: %v", err)
	}

	depTx, err := dp.escrow.Deposit(bobAuth, solQuote, opSig)
	if err != nil {
		t.Fatalf("Bob direct escrow.Deposit: %v", err)
	}
	if _, err := chainutils.WaitDeployedTransaction(context.Background(), depTx, false); err != nil {
		t.Fatalf("wait Bob direct escrow.Deposit: %v", err)
	}
	dp.mineBlocks(t, 2)

	// DvPWatcher observes Deposited on-chain, confirms payment, and settles automatically.
	dp.awaitOrder(t, bob.account, order.OrderRef, "CLOSED")
	dp.handler.WaitBackground()

	if got := dp.balanceOf(t, tokenAddr, bob.wallet); got.Cmp(shares(5)) != 0 {
		t.Fatalf("Bob share balance = %s, want %s", got, shares(5))
	}
	if got := dp.stablecoinBalance(t, dp.usdc, overrideWallet); got.Cmp(big.NewInt(1_000_000_000)) != 0 {
		t.Fatalf("override payout USDC = %s, want 1000000000", got)
	}
	if got := dp.stablecoinBalance(t, dp.usdc, issuerDefaultWallet); got.Sign() != 0 {
		t.Fatalf("default issuer wallet received %s USDC despite asset override", got)
	}
	treasuryDelta := new(big.Int).Sub(dp.stablecoinBalance(t, dp.usdc, dp.treasuryAddr), treasuryBefore)
	if treasuryDelta.Cmp(big.NewInt(20_000_000)) != 0 {
		t.Fatalf("treasury USDC delta = %s, want 20000000", treasuryDelta)
	}
}

func dvpManualConfirmationCoexists(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Lyon Residence Manual Wire",
		currencyCode:   "EUR",
		totalShares:    40,
		pricePerShare:  "150.00",
		entryFeeRate:   "1.0",
		maxPerInvestor: 20,
		issuerWallet:   issuerWallet.Hex(),
	})

	claire := dp.onboardInvestor(t, "Claire Manual Wire")
	r, err := dp.placeOrder(claire, assetID, 4, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Claire manual order"))

	rPay, err := dp.confirmPayment(dp.admin, order.OrderRef)
	if err != nil {
		t.Fatal(err)
	}
	rPay.expect(t, http.StatusOK, "confirm Claire manual payment")
	dp.handler.WaitBackground()
	dp.awaitOrder(t, claire, order.OrderRef, "CLOSED")

	if got := dp.balanceOf(t, tokenAddr, claire.wallet); got.Cmp(shares(4)) != 0 {
		t.Fatalf("Claire share balance = %s, want %s", got, shares(4))
	}
}

func dvpLapsedReservationExpiresAndReleasesShares(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Bordeaux Cellar Short TTL",
		currencyCode:   "EUR",
		totalShares:    5,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 5,
		issuerWallet:   issuerWallet.Hex(),
	})

	david := dp.onboardExternalInvestor(t, "David Slow Payer")
	dp.mintStablecoin(t, dp.eurc, david.wallet, 510_000_000)

	// Place David's order with a 2-second reservation TTL so it genuinely expires.
	t.Setenv("ORDER_RESERVATION_TTL", "2s")
	r, err := dp.placeOrder(david.account, assetID, 5, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "David 2s TTL order"))
	quote := dp.getPaymentQuote(t, david, order.OrderRef)
	authReq := dp.signEIP3009Authorization(t, david.key, quote)

	// Restore default TTL for subsequent orders and wait past David's 2-second window.
	t.Setenv("ORDER_RESERVATION_TTL", "15m")
	time.Sleep(2500 * time.Millisecond)

	// HTTP relay refuses the lapsed order with 409 Conflict.
	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+order.OrderRef+"/submit-authorization", david.token, authReq).
		expect(t, http.StatusConflict, "authorization after reservation expiry")

	// Mine blocks until chain timestamp is strictly past quote.DepositDeadline,
	// then verify TookenDvPEscrow.depositWithAuthorization reverts on-chain too.
	eva := dp.onboardExternalInvestor(t, "Eva Ready Buyer")
	dp.mintStablecoin(t, dp.eurc, eva.wallet, 510_000_000)
	waitDeadline := time.Now().Add(8 * time.Second)
	for {
		hdr, err := dp.eth.HeaderByNumber(context.Background(), nil)
		if err != nil {
			t.Fatalf("HeaderByNumber: %v", err)
		}
		if hdr.Time > uint64(quote.Quote.DepositDeadline) {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatalf("chain time %d did not pass deposit deadline %d", hdr.Time, quote.Quote.DepositDeadline)
		}
		time.Sleep(250 * time.Millisecond)
		dp.mineBlocks(t, 1)
	}

	solQuote, opSig := quoteToContractStruct(t, quote)
	rawSig, _ := hex.DecodeString(strings.TrimPrefix(authReq.Signature, "0x"))
	_, depErr := chainutils.Transact(context.Background(), func(opts *bind.TransactOpts) (*types.Transaction, error) {
		return dp.escrow.DepositWithAuthorization(
			opts,
			solQuote,
			opSig,
			big.NewInt(authReq.ValidAfter),
			big.NewInt(authReq.ValidBefore),
			solQuote.OrderKey,
			rawSig,
		)
	})
	if depErr == nil {
		t.Fatal("expected on-chain DepositWithAuthorization after deadline to revert")
	}

	// Trigger expiration sweep via the order service and confirm order transitions to EXPIRED.
	dp.awaitExpiredOrderOrSweep(t, david.account, order.OrderRef)

	// Eva can now purchase all 5 released shares and settle via DvP.
	rEva, err := dp.placeOrder(eva.account, assetID, 5, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	evaOrder := createdOrder(t, rEva.expect(t, http.StatusCreated, "Eva order after release"))
	evaQuote := dp.getPaymentQuote(t, eva, evaOrder.OrderRef)
	evaAuth := dp.signEIP3009Authorization(t, eva.key, evaQuote)
	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+evaOrder.OrderRef+"/submit-authorization", eva.token, evaAuth).
		expect(t, http.StatusOK, "Eva EIP-3009 payment")
	dp.handler.WaitBackground()
	dp.awaitOrder(t, eva.account, evaOrder.OrderRef, "CLOSED")

	if got := dp.balanceOf(t, tokenAddr, eva.wallet); got.Cmp(shares(5)) != 0 {
		t.Fatalf("Eva share balance = %s, want %s", got, shares(5))
	}
}

func (dp *dvpPlatform) awaitExpiredOrderOrSweep(t *testing.T, inv account, orderRef string) {
	t.Helper()

	// Run a sweep pass immediately rather than waiting up to 30s for the periodic ticker.
	if _, err := dp.orderServiceSweep(t); err != nil {
		t.Fatalf("sweep expired orders: %v", err)
	}
	got := dp.awaitOrder(t, inv, orderRef, "EXPIRED")
	if got.StatusCode != "EXPIRED" {
		t.Fatalf("order %s statusCode = %q, want EXPIRED", orderRef, got.StatusCode)
	}
}

func (dp *dvpPlatform) orderServiceSweep(t *testing.T) (int, error) {
	t.Helper()
	return dp.handlerSweep(context.Background())
}

func (dp *dvpPlatform) handlerSweep(ctx context.Context) (int, error) {
	// SweepExpiredOrdersOnce is invoked by the periodic worker; calling it on a
	// stateless orders.Service bound to the same database and blockchain client
	// exercises the exact production code path without waiting 30 seconds.
	return newStatelessOrderSweeper().SweepExpiredOrdersOnce(ctx)
}

func dvpTamperedQuoteAndSignatureRejected(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, _ := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Cannes Penthouse Tamper Check",
		currencyCode:   "EUR",
		totalShares:    50,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 20,
		issuerWallet:   issuerWallet.Hex(),
	})

	frank := dp.onboardExternalInvestor(t, "Frank Tamper Tester")
	dp.fundETH(t, frank.wallet, big.NewInt(1e17))
	dp.mintStablecoin(t, dp.eurc, frank.wallet, 510_000_000)

	r, err := dp.placeOrder(frank.account, assetID, 5, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Frank order"))
	quote := dp.getPaymentQuote(t, frank, order.OrderRef)

	// 1. Forged EIP-3009 signature signed by another private key is rejected with 400 Bad Request.
	attackerKey, _ := crypto.GenerateKey()
	forgedAuth := dp.signEIP3009Authorization(t, attackerKey, quote)
	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+order.OrderRef+"/submit-authorization", frank.token, forgedAuth).
		expect(t, http.StatusBadRequest, "forged EIP-3009 signature")

	// 2. Mismatched EIP-3009 nonce is rejected with 400 Bad Request.
	badNonceAuth := dp.signEIP3009Authorization(t, frank.key, quote)
	badNonceAuth.Nonce = "0x" + strings.Repeat("ab", 32)
	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+order.OrderRef+"/submit-authorization", frank.token, badNonceAuth).
		expect(t, http.StatusBadRequest, "mismatched EIP-3009 nonce")

	// 3. Tampering with sharesAmount or paymentToken on-chain fails InvalidOperatorQuote.
	solQuote, opSig := quoteToContractStruct(t, quote)
	frankAuth, err := bind.NewKeyedTransactorWithChainID(frank.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}
	appTx, err := dp.eurc.Approve(frankAuth, dp.escrowAddr, big.NewInt(510_000_000))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), appTx, false)

	tampered := solQuote
	tampered.SharesAmount = shares(50) // attempt to claim 10x more shares for the same payment
	if _, err := dp.escrow.Deposit(frankAuth, tampered, opSig); err == nil {
		t.Fatal("expected tampered OrderQuote.SharesAmount to revert on-chain")
	}

	tamperedToken := solQuote
	tamperedToken.PaymentToken = dp.usdcAddr
	if _, err := dp.escrow.Deposit(frankAuth, tamperedToken, opSig); err == nil {
		t.Fatal("expected tampered OrderQuote.PaymentToken to revert on-chain")
	}

	if got := dp.stablecoinBalance(t, dp.eurc, frank.wallet); got.Cmp(big.NewInt(510_000_000)) != 0 {
		t.Fatalf("Frank EURC moved despite rejected tamper attempts: %s", got)
	}
}

func dvpStruckOffAfterDepositRefundsFullAmount(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Nice Promenade Revoked KYC",
		currencyCode:   "EUR",
		totalShares:    30,
		pricePerShare:  "100.00",
		entryFeeRate:   "3.0",
		maxPerInvestor: 10,
		issuerWallet:   issuerWallet.Hex(),
	})

	grace := dp.onboardExternalInvestor(t, "Grace Revoked Investor")
	dp.fundETH(t, grace.wallet, big.NewInt(1e17))
	dp.mintStablecoin(t, dp.eurc, grace.wallet, 515_000_000) // 500 + 15 fee

	r, err := dp.placeOrder(grace.account, assetID, 5, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Grace order"))
	quote := dp.getPaymentQuote(t, grace, order.OrderRef)
	solQuote, opSig := quoteToContractStruct(t, quote)

	// Pause background watcher briefly so we can strike Grace off IdentityRegistry
	// strictly between her on-chain deposit and the operator's settle() attempt.
	dp.handler.StopWorkers()
	defer dp.handler.StartWorkers(context.Background())

	graceAuth, err := bind.NewKeyedTransactorWithChainID(grace.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}
	appTx, err := dp.eurc.Approve(graceAuth, dp.escrowAddr, big.NewInt(515_000_000))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), appTx, false)

	depTx, err := dp.escrow.Deposit(graceAuth, solQuote, opSig)
	if err != nil {
		t.Fatalf("Grace escrow.Deposit: %v", err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), depTx, false)

	// Strike Grace off the on-chain IdentityRegistry after her EURC is locked in escrow.
	dp.strikeOff(t, tokenAddr, grace.wallet)
	dp.mineBlocks(t, 2)

	// Restart workers: DvPWatcher picks up Grace's deposit, settle() reverts because
	// Grace is no longer verified, and Tooken automatically refunds gross + fee (515 EURC).
	dp.handler.StartWorkers(context.Background())

	refunded := dp.awaitOrder(t, grace.account, order.OrderRef, "REFUNDED")
	dp.handler.WaitBackground()

	if refunded.StatusCode != "REFUNDED" {
		t.Fatalf("Grace order statusCode = %q, want REFUNDED", refunded.StatusCode)
	}
	if got := dp.balanceOf(t, tokenAddr, grace.wallet); got.Sign() != 0 {
		t.Fatalf("Grace received %s shares despite KYC revocation", got)
	}
	if got := dp.stablecoinBalance(t, dp.eurc, grace.wallet); got.Cmp(big.NewInt(515_000_000)) != 0 {
		t.Fatalf("Grace refunded EURC = %s, want full 515000000 (gross + fee)", got)
	}
	if got := dp.stablecoinBalance(t, dp.eurc, dp.escrowAddr); got.Sign() != 0 {
		t.Fatalf("escrow EURC = %s, want 0 after refund", got)
	}
}

func dvpEmergencyReclaimBeforeUnlockReverts(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Lille Loft Early Reclaim",
		currencyCode:   "EUR",
		totalShares:    20,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 10,
		issuerWallet:   issuerWallet.Hex(),
	})

	hugo := dp.onboardExternalInvestor(t, "Hugo Impatient Investor")
	dp.fundETH(t, hugo.wallet, big.NewInt(1e17))
	dp.mintStablecoin(t, dp.eurc, hugo.wallet, 204_000_000)

	r, err := dp.placeOrder(hugo.account, assetID, 2, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Hugo order"))
	quote := dp.getPaymentQuote(t, hugo, order.OrderRef)
	solQuote, opSig := quoteToContractStruct(t, quote)

	// Pause watcher so deposit stays in DEPOSITED state while Hugo attempts early reclaim.
	dp.handler.StopWorkers()

	hugoAuth, err := bind.NewKeyedTransactorWithChainID(hugo.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}
	appTx, err := dp.eurc.Approve(hugoAuth, dp.escrowAddr, big.NewInt(204_000_000))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), appTx, false)

	depTx, err := dp.escrow.Deposit(hugoAuth, solQuote, opSig)
	if err != nil {
		t.Fatalf("Hugo escrow.Deposit: %v", err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), depTx, false)

	// Attempt emergencyReclaim immediately (< 72h): must revert with BeforeEmergencyUnlock.
	if _, reclaimErr := dp.escrow.EmergencyReclaim(hugoAuth, solQuote.OrderKey); reclaimErr == nil {
		t.Fatal("expected emergencyReclaim before 72h unlock to revert")
	}
	dp.mineBlocks(t, 2)

	// Resume watcher and confirm Hugo's legitimate order settles cleanly.
	dp.handler.StartWorkers(context.Background())

	dp.awaitOrder(t, hugo.account, order.OrderRef, "CLOSED")
	dp.handler.WaitBackground()

	if got := dp.balanceOf(t, tokenAddr, hugo.wallet); got.Cmp(shares(2)) != 0 {
		t.Fatalf("Hugo share balance = %s, want %s", got, shares(2))
	}
}

func dvpWatcherCatchesUpAfterDowntime(t *testing.T, dp *dvpPlatform, stopWorkers *context.CancelFunc) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Marseille Harbor Watcher Catchup",
		currencyCode:   "EUR",
		totalShares:    30,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 10,
		issuerWallet:   issuerWallet.Hex(),
	})

	ines := dp.onboardExternalInvestor(t, "Ines Offline Depositor")
	dp.fundETH(t, ines.wallet, big.NewInt(1e17))
	dp.mintStablecoin(t, dp.eurc, ines.wallet, 306_000_000)

	r, err := dp.placeOrder(ines.account, assetID, 3, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Ines order"))
	quote := dp.getPaymentQuote(t, ines, order.OrderRef)
	solQuote, opSig := quoteToContractStruct(t, quote)

	// Simulate backend downtime: stop background workers completely.
	(*stopWorkers)()
	dp.handler.StopWorkers()

	inesAuth, err := bind.NewKeyedTransactorWithChainID(ines.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}
	appTx, err := dp.eurc.Approve(inesAuth, dp.escrowAddr, big.NewInt(306_000_000))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), appTx, false)

	depTx, err := dp.escrow.Deposit(inesAuth, solQuote, opSig)
	if err != nil {
		t.Fatalf("Ines offline escrow.Deposit: %v", err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), depTx, false)
	dp.mineBlocks(t, 2)

	// Restart workers: DvPWatcher reads blk.chain_cursor, scans missed blocks,
	// settles Ines's order once, and advances the cursor.
	newCtx, newCancel := context.WithCancel(context.Background())
	*stopWorkers = newCancel
	dp.handler.StartWorkers(newCtx)

	dp.awaitOrder(t, ines.account, order.OrderRef, "CLOSED")
	dp.handler.WaitBackground()

	if got := dp.balanceOf(t, tokenAddr, ines.wallet); got.Cmp(shares(3)) != 0 {
		t.Fatalf("Ines share balance = %s, want %s", got, shares(3))
	}
	if n := dp.count(t, `SELECT count(*) FROM iss.issuance_order_payments WHERE kind = 'PAYMENT' AND tx_hash = $1`, depTx.Hash().Hex()); n != 1 {
		t.Fatalf("payment rows for caught-up deposit = %d, want 1", n)
	}
}

func dvpExternalWalletLinkAndPostKYCRotation(t *testing.T, dp *dvpPlatform) {
	ules := dp.signUp(t, "Jules Wallet Rotator")
	key1, _ := crypto.GenerateKey()
	addr1 := crypto.PubkeyToAddress(key1.PublicKey)

	// 1. Forged EIP-191 signature is rejected with 400 Bad Request.
	chalResp := dp.call(t, http.MethodPost, "/users/me/wallet/challenge", ules.token, server.UserWalletChallengeRequest{
		WalletAddress: addr1.Hex(),
	}).expect(t, http.StatusOK, "challenge for wallet 1")
	chal := decode[server.UserWalletChallengeResponse](t, chalResp)

	wrongKey, _ := crypto.GenerateKey()
	forgedSig := signPersonalMessage(t, wrongKey, chal.Message)
	dp.call(t, http.MethodPost, "/users/me/wallet", ules.token, server.UserWalletLinkRequest{
		WalletAddress: addr1.Hex(),
		Signature:     forgedSig,
	}).expect(t, http.StatusBadRequest, "forged wallet link signature")

	// 2. Valid link before KYC sets custody=external, canPayOnchain=false until KYC sync.
	preKycStatus := dp.linkExternalWallet(t, ules, key1)
	if preKycStatus.Custody == nil || string(*preKycStatus.Custody) != "external" || preKycStatus.CanPayOnchain {
		t.Fatalf("unexpected pre-KYC status: %+v", preKycStatus)
	}

	verifID := dp.submitKyc(t, ules, "Jules Wallet Rotator")
	dp.approveKyc(t, verifID)
	dp.syncKyc(t, verifID)

	postKycResp := dp.call(t, http.MethodGet, "/users/me/wallet", ules.token, nil).
		expect(t, http.StatusOK, "wallet 1 post-KYC status")
	postKyc := decode[server.UserWalletStatus](t, postKycResp)
	if !postKyc.CanPayOnchain || !postKyc.IsVerified {
		t.Fatalf("wallet 1 not verified post-KYC: %+v", postKyc)
	}

	// 3. Issue a challenge for wallet 2 before any in-flight settlement exists,
	// then put an order into DELIVERY_FAILED so settlement is in flight: both
	// challenge and link must be refused with 409 Conflict until delivery resolves.
	issuerKey, _ := crypto.GenerateKey()
	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Nantes Townhouse Wallet Rotation",
		currencyCode:   "EUR",
		totalShares:    20,
		pricePerShare:  "100.00",
		entryFeeRate:   "1.0",
		maxPerInvestor: 10,
		issuerWallet:   crypto.PubkeyToAddress(issuerKey.PublicKey).Hex(),
	})

	key2, _ := crypto.GenerateKey()
	addr2 := crypto.PubkeyToAddress(key2.PublicKey)
	chal2Resp := dp.call(t, http.MethodPost, "/users/me/wallet/challenge", ules.token, server.UserWalletChallengeRequest{
		WalletAddress: addr2.Hex(),
	}).expect(t, http.StatusOK, "challenge for wallet 2 before in-flight order")
	chal2 := decode[server.UserWalletChallengeResponse](t, chal2Resp)
	sig2 := signPersonalMessage(t, key2, chal2.Message)

	rOrder, err := dp.placeOrder(ules, assetID, 1, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	activeOrder := createdOrder(t, rOrder.expect(t, http.StatusCreated, "Jules active order"))

	// Temporarily strike addr1 off IdentityRegistry so manual payment confirmation lands in DELIVERY_FAILED.
	dp.strikeOff(t, tokenAddr, addr1)
	rPay, err := dp.confirmPayment(dp.admin, activeOrder.OrderRef)
	if err != nil {
		t.Fatal(err)
	}
	rPay.expect(t, http.StatusOK, "confirm Jules manual payment")
	dp.handler.WaitBackground()
	dp.awaitOrder(t, ules, activeOrder.OrderRef, "DELIVERY_FAILED")

	dp.call(t, http.MethodPost, "/users/me/wallet/challenge", ules.token, server.UserWalletChallengeRequest{
		WalletAddress: addr2.Hex(),
	}).expect(t, http.StatusConflict, "wallet challenge blocked while order is in DELIVERY_FAILED")
	dp.call(t, http.MethodPost, "/users/me/wallet", ules.token, server.UserWalletLinkRequest{
		WalletAddress: addr2.Hex(),
		Signature:     sig2,
	}).expect(t, http.StatusConflict, "wallet link blocked while order is in DELIVERY_FAILED")

	// Restore KYC on-chain and retry delivery via the admin endpoint until CLOSED.
	dp.syncKyc(t, verifID)
	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+activeOrder.OrderRef+"/retry-delivery", dp.admin.token, nil).
		expect(t, http.StatusOK, "retry Jules failed delivery")
	dp.handler.WaitBackground()
	dp.awaitOrder(t, ules, activeOrder.OrderRef, "CLOSED")
	if got := dp.balanceOf(t, tokenAddr, addr1); got.Cmp(shares(1)) != 0 {
		t.Fatalf("addr1 shares before rotation = %s, want %s", got, shares(1))
	}

	// Now rotate to wallet 2: IdentityRegistry moves ONCHAINID to addr2 and migrates the 1 share.
	rotated := dp.linkExternalWallet(t, ules, key2)
	if !rotated.CanPayOnchain || !rotated.IsVerified || rotated.WalletAddress == nil || !strings.EqualFold(*rotated.WalletAddress, addr2.Hex()) {
		t.Fatalf("wallet 2 rotation status invalid: %+v", rotated)
	}

	// Confirm on-chain IdentityRegistry removed addr1, verified addr2, and transferred Jules's share.
	irAddr, err := dp.token(t, tokenAddr).IdentityRegistry(&bind.CallOpts{})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := contracts.NewIdentityRegistry(irAddr, dp.eth)
	if err != nil {
		t.Fatal(err)
	}
	if v1, _ := ir.IsVerified(&bind.CallOpts{}, addr1); v1 {
		t.Fatalf("old wallet %s remained verified after rotation", addr1.Hex())
	}
	if v2, _ := ir.IsVerified(&bind.CallOpts{}, addr2); !v2 {
		t.Fatalf("new wallet %s is not verified after rotation", addr2.Hex())
	}
	if got1 := dp.balanceOf(t, tokenAddr, addr1); got1.Sign() != 0 {
		t.Fatalf("old wallet %s still holds %s shares after rotation", addr1.Hex(), got1)
	}
	if got2 := dp.balanceOf(t, tokenAddr, addr2); got2.Cmp(shares(1)) != 0 {
		t.Fatalf("new wallet %s holds %s shares after rotation, want %s", addr2.Hex(), got2, shares(1))
	}
}

func dvpCancelAndAdminPostDeliveryRefund(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Strasbourg Suites Cancel & Burn",
		currencyCode:   "EUR",
		totalShares:    20,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 10,
		issuerWallet:   issuerWallet.Hex(),
	})

	karim := dp.onboardExternalInvestor(t, "Karim Cancel & Refund")
	dp.mintStablecoin(t, dp.eurc, karim.wallet, 1_020_000_000)

	// 1. Investor cancels an unpaid order -> CANCELLED (idempotent on repeat), shares freed.
	r1, err := dp.placeOrder(karim.account, assetID, 10, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	ord1 := createdOrder(t, r1.expect(t, http.StatusCreated, "Karim order 1"))

	cResp := dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+ord1.OrderRef+"/cancel", karim.token, nil).
		expect(t, http.StatusOK, "cancel unpaid order")
	cancelled := decode[server.CreateIssuanceOrderResponse](t, cResp).Data
	if cancelled == nil || cancelled.StatusCode != "CANCELLED" {
		t.Fatalf("cancelled status = %+v, want CANCELLED", cancelled)
	}
	// Idempotent repeat cancel returns 200 OK.
	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+ord1.OrderRef+"/cancel", karim.token, nil).
		expect(t, http.StatusOK, "idempotent repeat cancel")

	// 2. Karim places a new order for 10 shares and settles via on-chain DvP.
	// Settled ONCHAIN orders cannot be refunded via /refund because principal and
	// fee were already transferred atomically to the issuer and treasury.
	r2, err := dp.placeOrder(karim.account, assetID, 10, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	ord2 := createdOrder(t, r2.expect(t, http.StatusCreated, "Karim order 2"))
	quote2 := dp.getPaymentQuote(t, karim, ord2.OrderRef)
	auth2 := dp.signEIP3009Authorization(t, karim.key, quote2)

	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+ord2.OrderRef+"/submit-authorization", karim.token, auth2).
		expect(t, http.StatusOK, "Karim order 2 authorization")

	// Cancel once payment is confirmed must be rejected with 409 Conflict.
	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+ord2.OrderRef+"/cancel", karim.token, nil).
		expect(t, http.StatusConflict, "cancel paid order refused")

	dp.handler.WaitBackground()
	dp.awaitOrder(t, karim.account, ord2.OrderRef, "CLOSED")
	if got := dp.balanceOf(t, tokenAddr, karim.wallet); got.Cmp(shares(10)) != 0 {
		t.Fatalf("Karim shares before refund attempt = %s, want %s", got, shares(10))
	}

	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+ord2.OrderRef+"/refund", dp.admin.token, server.RefundIssuanceOrderRequest{
		Reason: server.RefundIssuanceOrderReasonINVESTORREQUEST,
	}).expect(t, http.StatusConflict, "settled ONCHAIN refund refused")

	if got := dp.balanceOf(t, tokenAddr, karim.wallet); got.Cmp(shares(10)) != 0 {
		t.Fatalf("Karim shares after refused ONCHAIN refund = %s, want %s", got, shares(10))
	}
	dp.awaitOrder(t, karim.account, ord2.OrderRef, "CLOSED")

	// 3. A MANUAL off-chain settled order on the same open fundraising asset can
	// still be refunded post-delivery: its ERC-3643 shares are burned first.
	omar := dp.onboardExternalInvestor(t, "Omar Manual Burn Refund")
	r3, err := dp.placeOrder(omar.account, assetID, 5, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	ord3 := createdOrder(t, r3.expect(t, http.StatusCreated, "Omar manual order"))
	cr3, err := dp.confirmPayment(dp.admin, ord3.OrderRef)
	if err != nil {
		t.Fatal(err)
	}
	cr3.expect(t, http.StatusOK, "confirm manual payment for Omar")
	dp.handler.WaitBackground()

	dp.awaitOrder(t, omar.account, ord3.OrderRef, "CLOSED")
	if got := dp.balanceOf(t, tokenAddr, omar.wallet); got.Cmp(shares(5)) != 0 {
		t.Fatalf("Omar shares before manual refund = %s, want %s", got, shares(5))
	}

	refResp := dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+ord3.OrderRef+"/refund", dp.admin.token, server.RefundIssuanceOrderRequest{
		Reason: server.RefundIssuanceOrderReasonINVESTORREQUEST,
	}).expect(t, http.StatusOK, "admin post-delivery manual refund")
	refOrder := decode[server.CreateIssuanceOrderResponse](t, refResp).Data
	if refOrder == nil || refOrder.StatusCode != "REFUNDED" {
		t.Fatalf("refunded manual order = %+v, want REFUNDED", refOrder)
	}

	if got := dp.balanceOf(t, tokenAddr, omar.wallet); got.Sign() != 0 {
		t.Fatalf("Omar shares after manual burn refund = %s, want 0", got)
	}
	if supply := dp.totalSupply(t, tokenAddr); supply.Cmp(shares(10)) != 0 {
		t.Fatalf("token totalSupply after manual burn refund = %s, want Karim's %s", supply, shares(10))
	}
}

func dvpPausedEscrowPreservesDepositUntilUnpauseAndRetry(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Bordeaux Pause Safe Escrow",
		currencyCode:   "EUR",
		totalShares:    20,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 10,
		issuerWallet:   issuerWallet.Hex(),
	})

	paul := dp.onboardExternalInvestor(t, "Paul Paused Escrow Buyer")
	dp.fundETH(t, paul.wallet, big.NewInt(1e17))
	dp.mintStablecoin(t, dp.eurc, paul.wallet, 204_000_000)

	r, err := dp.placeOrder(paul.account, assetID, 2, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Paul order"))
	quote := dp.getPaymentQuote(t, paul, order.OrderRef)
	solQuote, opSig := quoteToContractStruct(t, quote)

	// Stop background workers, deposit into escrow, then pause the escrow contract
	// before the watcher attempts atomic settlement.
	dp.handler.StopWorkers()
	t.Cleanup(func() {
		if paused, pErr := dp.escrow.Paused(&bind.CallOpts{Context: context.Background()}); pErr == nil && paused {
			tx, uErr := chainutils.Transact(context.Background(), func(opts *bind.TransactOpts) (*types.Transaction, error) {
				return dp.escrow.Unpause(opts)
			})
			if uErr == nil {
				_, _ = chainutils.WaitDeployedTransaction(context.Background(), tx, false)
			}
		}
	})

	paulAuth, err := bind.NewKeyedTransactorWithChainID(paul.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}
	appTx, err := dp.eurc.Approve(paulAuth, dp.escrowAddr, big.NewInt(204_000_000))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), appTx, false)

	depTx, err := dp.escrow.Deposit(paulAuth, solQuote, opSig)
	if err != nil {
		t.Fatalf("Paul escrow.Deposit: %v", err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), depTx, false)

	pauseTx, err := chainutils.Transact(context.Background(), func(opts *bind.TransactOpts) (*types.Transaction, error) {
		return dp.escrow.Pause(opts)
	})
	if err != nil {
		t.Fatalf("escrow.Pause: %v", err)
	}
	if _, err := chainutils.WaitDeployedTransaction(context.Background(), pauseTx, false); err != nil {
		t.Fatalf("wait escrow.Pause: %v", err)
	}
	dp.mineBlocks(t, 2)

	// Resume workers: watcher confirms deposit and launches Deliver, which hits
	// EnforcedPause and MUST leave the deposit untouched in escrow (no auto-refund).
	dp.handler.StartWorkers(context.Background())

	dp.awaitOrder(t, paul.account, order.OrderRef, "DELIVERY_FAILED")
	dp.handler.WaitBackground()

	depState, err := dp.escrow.GetDeposit(&bind.CallOpts{Context: context.Background()}, solQuote.OrderKey)
	if err != nil {
		t.Fatalf("read escrow deposit while paused: %v", err)
	}
	if depState.Status != 1 {
		t.Fatalf("escrow deposit status after EnforcedPause = %d, want 1 (DEPOSITED preserved)", depState.Status)
	}
	if got := dp.stablecoinBalance(t, dp.eurc, dp.escrowAddr); got.Cmp(big.NewInt(204_000_000)) != 0 {
		t.Fatalf("escrow EURC while paused = %s, want 204000000", got)
	}

	// Unpause escrow and trigger admin retry-delivery -> settles cleanly to CLOSED.
	unpauseTx, err := chainutils.Transact(context.Background(), func(opts *bind.TransactOpts) (*types.Transaction, error) {
		return dp.escrow.Unpause(opts)
	})
	if err != nil {
		t.Fatalf("escrow.Unpause: %v", err)
	}
	if _, err := chainutils.WaitDeployedTransaction(context.Background(), unpauseTx, false); err != nil {
		t.Fatalf("wait escrow.Unpause: %v", err)
	}

	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+order.OrderRef+"/retry-delivery", dp.admin.token, nil).
		expect(t, http.StatusOK, "retry delivery after unpause")
	dp.handler.WaitBackground()

	dp.awaitOrder(t, paul.account, order.OrderRef, "CLOSED")
	if got := dp.balanceOf(t, tokenAddr, paul.wallet); got.Cmp(shares(2)) != 0 {
		t.Fatalf("Paul shares after unpause retry = %s, want %s", got, shares(2))
	}
	if got := dp.stablecoinBalance(t, dp.eurc, issuerWallet); got.Cmp(big.NewInt(200_000_000)) != 0 {
		t.Fatalf("issuer EURC after unpause retry = %s, want 200000000", got)
	}
}

func dvpManualAndOnChainCollisionGuardedAndSurplusRefunded(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Nantes Collision & Surplus Guard",
		currencyCode:   "EUR",
		totalShares:    20,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 10,
		issuerWallet:   issuerWallet.Hex(),
	})

	quentin := dp.onboardExternalInvestor(t, "Quentin Dual Payer")
	dp.fundETH(t, quentin.wallet, big.NewInt(1e17))
	dp.mintStablecoin(t, dp.eurc, quentin.wallet, 408_000_000)

	// Case A: On-chain deposit exists in escrow before watcher runs -> manual
	// confirm-payment must be rejected with 409 Conflict.
	rA, err := dp.placeOrder(quentin.account, assetID, 2, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	ordA := createdOrder(t, rA.expect(t, http.StatusCreated, "Quentin order A"))
	quoteA := dp.getPaymentQuote(t, quentin, ordA.OrderRef)
	solQuoteA, opSigA := quoteToContractStruct(t, quoteA)

	dp.handler.StopWorkers()

	qAuth, err := bind.NewKeyedTransactorWithChainID(quentin.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}
	appTxA, err := dp.eurc.Approve(qAuth, dp.escrowAddr, big.NewInt(408_000_000))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), appTxA, false)

	depTxA, err := dp.escrow.Deposit(qAuth, solQuoteA, opSigA)
	if err != nil {
		t.Fatalf("Quentin order A Deposit: %v", err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), depTxA, false)

	crA, err := dp.confirmPayment(dp.admin, ordA.OrderRef)
	if err != nil {
		t.Fatal(err)
	}
	crA.expect(t, http.StatusConflict, "manual confirm refused when escrow deposit exists")

	dp.mineBlocks(t, 2)
	dp.handler.StartWorkers(context.Background())
	dp.awaitOrder(t, quentin.account, ordA.OrderRef, "CLOSED")
	dp.handler.WaitBackground()

	// Case B: Investor fetches quote first, admin confirms manual payment and shares
	// are delivered, then investor broadcasts the signed quote to escrow anyway ->
	// watcher detects surplus deposit on manually paid order and refunds 100% EURC
	// without disturbing the CLOSED order or its minted shares.
	rB, err := dp.placeOrder(quentin.account, assetID, 2, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	ordB := createdOrder(t, rB.expect(t, http.StatusCreated, "Quentin order B"))
	quoteB := dp.getPaymentQuote(t, quentin, ordB.OrderRef)
	solQuoteB, opSigB := quoteToContractStruct(t, quoteB)

	crB, err := dp.confirmPayment(dp.admin, ordB.OrderRef)
	if err != nil {
		t.Fatal(err)
	}
	crB.expect(t, http.StatusOK, "manual confirm order B")
	dp.handler.WaitBackground()
	dp.awaitOrder(t, quentin.account, ordB.OrderRef, "CLOSED")

	depTxB, err := dp.escrow.Deposit(qAuth, solQuoteB, opSigB)
	if err != nil {
		t.Fatalf("Quentin surplus Deposit on order B: %v", err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), depTxB, false)
	dp.mineBlocks(t, 2)

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		dp.handler.WaitBackground()
		depB, dErr := dp.escrow.GetDeposit(&bind.CallOpts{Context: context.Background()}, solQuoteB.OrderKey)
		if dErr == nil && depB.Status == 3 {
			break
		}
		dp.mineBlocks(t, 1)
		time.Sleep(150 * time.Millisecond)
	}

	depB, err := dp.escrow.GetDeposit(&bind.CallOpts{Context: context.Background()}, solQuoteB.OrderKey)
	if err != nil {
		t.Fatalf("read surplus deposit B: %v", err)
	}
	if depB.Status != 3 {
		t.Fatalf("surplus deposit B status = %d, want 3 (REFUNDED)", depB.Status)
	}
	if got := dp.stablecoinBalance(t, dp.eurc, quentin.wallet); got.Cmp(big.NewInt(204_000_000)) != 0 {
		t.Fatalf("Quentin EURC after surplus deposit refund = %s, want 204000000", got)
	}
	dp.awaitOrder(t, quentin.account, ordB.OrderRef, "CLOSED")
	if got := dp.balanceOf(t, tokenAddr, quentin.wallet); got.Cmp(shares(4)) != 0 {
		t.Fatalf("Quentin total shares across orders A+B = %s, want %s", got, shares(4))
	}
}

func dvpFinalShareTransitionsAssetToFunded(t *testing.T, dp *dvpPlatform) {
	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Toulouse Studio Final Share",
		currencyCode:   "EUR",
		totalShares:    4,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.0",
		maxPerInvestor: 4,
		issuerWallet:   issuerWallet.Hex(),
	})

	lea := dp.onboardExternalInvestor(t, "Lea Final Share Buyer")
	dp.mintStablecoin(t, dp.eurc, lea.wallet, 408_000_000)

	r, err := dp.placeOrder(lea.account, assetID, 4, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Lea full-offering order"))
	quote := dp.getPaymentQuote(t, lea, order.OrderRef)
	authReq := dp.signEIP3009Authorization(t, lea.key, quote)

	dp.call(t, http.MethodPost, "/assets/real-estate/issuance/orders/"+order.OrderRef+"/submit-authorization", lea.token, authReq).
		expect(t, http.StatusOK, "Lea EIP-3009 authorization")
	dp.handler.WaitBackground()

	dp.awaitOrder(t, lea.account, order.OrderRef, "CLOSED")
	dp.awaitAssetStatus(t, assetID, "funded")

	if got := dp.balanceOf(t, tokenAddr, lea.wallet); got.Cmp(shares(4)) != 0 {
		t.Fatalf("Lea share balance = %s, want %s", got, shares(4))
	}

	// Any subsequent order on the funded asset must be rejected with 409 Conflict.
	marc := dp.onboardExternalInvestor(t, "Marc Late Buyer")
	rLate, err := dp.placeOrder(marc.account, assetID, 1, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	rLate.expect(t, http.StatusConflict, "order on already-funded asset")
}

func dvpEmergencyReclaimAfterUnlockReconcilesOrder(t *testing.T, dp *dvpPlatform) {
	// Snapshot EVM state before advancing time by +72h so Hardhat's block clock
	// is restored cleanly when this final subtest finishes.
	var snapshotID string
	if err := dp.eth.Client().Call(&snapshotID, "evm_snapshot"); err != nil {
		t.Fatalf("evm_snapshot: %v", err)
	}
	t.Cleanup(func() {
		var reverted bool
		if err := dp.eth.Client().Call(&reverted, "evm_revert", snapshotID); err != nil || !reverted {
			t.Errorf("evm_revert(%s): reverted=%v err=%v", snapshotID, reverted, err)
		}
		var resetDelta any
		_ = dp.eth.Client().Call(&resetDelta, "evm_increaseTime", -int64(72*3600+120))
		var mined any
		_ = dp.eth.Client().Call(&mined, "evm_mine")
	})

	issuerKey, _ := crypto.GenerateKey()
	issuerWallet := crypto.PubkeyToAddress(issuerKey.PublicKey)

	assetID, tokenAddr := dp.listDvPAsset(t, dvpAssetSpec{
		title:          "Annecy Chalet 72h Emergency Reclaim",
		currencyCode:   "EUR",
		totalShares:    20,
		pricePerShare:  "100.00",
		entryFeeRate:   "2.5",
		maxPerInvestor: 10,
		issuerWallet:   issuerWallet.Hex(),
	})

	nora := dp.onboardExternalInvestor(t, "Nora Emergency Reclaimer")
	dp.fundETH(t, nora.wallet, big.NewInt(1e17))
	dp.mintStablecoin(t, dp.eurc, nora.wallet, 410_000_000) // 4 shares * 100 + 10 fee

	r, err := dp.placeOrder(nora.account, assetID, 4, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	order := createdOrder(t, r.expect(t, http.StatusCreated, "Nora order"))
	quote := dp.getPaymentQuote(t, nora, order.OrderRef)
	solQuote, opSig := quoteToContractStruct(t, quote)

	// Stop workers while Nora deposits and 72 hours elapse without operator settlement.
	dp.handler.StopWorkers()

	noraAuth, err := bind.NewKeyedTransactorWithChainID(nora.key, dp.chainID)
	if err != nil {
		t.Fatal(err)
	}
	appTx, err := dp.eurc.Approve(noraAuth, dp.escrowAddr, big.NewInt(410_000_000))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), appTx, false)

	depTx, err := dp.escrow.Deposit(noraAuth, solQuote, opSig)
	if err != nil {
		t.Fatalf("Nora escrow.Deposit: %v", err)
	}
	_, _ = chainutils.WaitDeployedTransaction(context.Background(), depTx, false)

	// Advance EVM time past the 72-hour emergency unlock window.
	var delta any
	if err := dp.eth.Client().Call(&delta, "evm_increaseTime", int64(72*3600+120)); err != nil {
		t.Fatalf("evm_increaseTime: %v", err)
	}
	dp.mineBlocks(t, 1)

	reclaimTx, err := dp.escrow.EmergencyReclaim(noraAuth, solQuote.OrderKey)
	if err != nil {
		t.Fatalf("Nora emergencyReclaim after 72h: %v", err)
	}
	if _, err := chainutils.WaitDeployedTransaction(context.Background(), reclaimTx, false); err != nil {
		t.Fatalf("wait Nora emergencyReclaim: %v", err)
	}
	dp.mineBlocks(t, 2)

	if got := dp.stablecoinBalance(t, dp.eurc, nora.wallet); got.Cmp(big.NewInt(410_000_000)) != 0 {
		t.Fatalf("Nora reclaimed EURC = %s, want full 410000000", got)
	}

	// Restart workers: DvPWatcher processes Deposited + EmergencyReclaimed and reconciles Nora's order to REFUNDED.
	workerCtx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		dp.handler.StopWorkers()
	}()
	dp.handler.StartWorkers(workerCtx)

	reconciled := dp.awaitOrder(t, nora.account, order.OrderRef, "REFUNDED")
	dp.handler.WaitBackground()

	if reconciled.StatusCode != "REFUNDED" {
		t.Fatalf("reconciled order statusCode = %q, want REFUNDED", reconciled.StatusCode)
	}
	if got := dp.balanceOf(t, tokenAddr, nora.wallet); got.Sign() != 0 {
		t.Fatalf("Nora share balance = %s, want 0 after emergency reclaim", got)
	}
}

func newStatelessOrderSweeper() *ordersvc.Service {
	return ordersvc.NewService().WithChainLifecycle(chainsvc.NewService())
}
