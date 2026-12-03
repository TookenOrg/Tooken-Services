//go:build integration

package services

import (
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/contracts/mocks"
	chainglobals "github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestDvPChainServiceIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	env := newChainDBEnv(ctx, t)
	svc := NewService()

	eurcAddr := deployMockStablecoinViaSigner(ctx, t, "EURC")
	usdcAddr := deployMockStablecoinViaSigner(ctx, t, "USDC")

	treasuryKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	treasuryAddr := crypto.PubkeyToAddress(treasuryKey.PublicKey)

	payoutKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	payoutAddr := crypto.PubkeyToAddress(payoutKey.PublicKey)

	escrowDetails, err := svc.DeployDvPEscrow(ctx, server.DeployDvPEscrowRequest{
		EurcAddress:        eurcAddr.Hex(),
		UsdcAddress:        usdcAddr.Hex(),
		FeeTreasuryAddress: treasuryAddr.Hex(),
	})
	if err != nil {
		t.Fatalf("DeployDvPEscrow: %v", err)
	}
	escrowAddr := common.HexToAddress(escrowDetails.Address)

	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, chainglobals.EthClient)
	if err != nil {
		t.Fatalf("bind escrow: %v", err)
	}
	eurc, err := mocks.NewMockEIP3009Stablecoin(eurcAddr, chainglobals.EthClient)
	if err != nil {
		t.Fatalf("bind EURC mock: %v", err)
	}

	suite := env.Fixture.DeploySuite(t, "re-dvp-service", "Tooken Villa Belair #12", "TVB12", common.Address{})
	env.InsertTokenRow(t, suite.TokenAddr, "Tooken Villa Belair #12", "TVB12", 0)

	// Grant the DvP escrow agent permissions on the T-REX token so settle() can mint shares.
	agentTx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return suite.Token.AddAgent(auth, escrowAddr)
	})
	if err != nil {
		t.Fatalf("Token.AddAgent(escrow): %v", err)
	}
	if _, err := utils.WaitDeployedTransaction(ctx, agentTx, false); err != nil {
		t.Fatalf("wait Token.AddAgent(escrow): %v", err)
	}

	chainID, err := chainglobals.EthClient.ChainID(ctx)
	if err != nil {
		t.Fatalf("ChainID: %v", err)
	}
	callOpts := &bind.CallOpts{Context: ctx}

	t.Run("ComputeOrderQuoteDigest matches on-chain HashOrderQuote and settles a verified investor order", func(t *testing.T) {
		investorKey, err := crypto.GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
		investorAddr := crypto.PubkeyToAddress(investorKey.PublicKey)

		// Register KYC identity for the investor wallet without giving the investor any ETH (gasless flow).
		_, identityAddr, identity := env.Fixture.NewInvestorIdentity(t)
		env.Fixture.AddKYCClaim(t, identityAddr, identity)
		regTx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
			return suite.IR.RegisterIdentity(auth, investorAddr, identityAddr, countryCode)
		})
		if err != nil {
			t.Fatalf("RegisterIdentity: %v", err)
		}
		if _, err := utils.WaitDeployedTransaction(ctx, regTx, false); err != nil {
			t.Fatalf("wait RegisterIdentity: %v", err)
		}

		// Mint 2,040.00 EURC (2,040,000,000 units) to the gasless investor wallet.
		mintEURCTx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
			return eurc.Mint(auth, investorAddr, big.NewInt(2_040_000_000))
		})
		if err != nil {
			t.Fatalf("EURC.Mint: %v", err)
		}
		if _, err := utils.WaitDeployedTransaction(ctx, mintEURCTx, false); err != nil {
			t.Fatalf("wait EURC.Mint: %v", err)
		}

		hdr, err := chainglobals.EthClient.HeaderByNumber(ctx, nil)
		if err != nil {
			t.Fatalf("HeaderByNumber: %v", err)
		}
		deadlineUnix := int64(hdr.Time) + 3600

		params := OrderQuoteParams{
			OrderReference:       "ORD-IT-SETTLE-01",
			InvestorWallet:       investorAddr.Hex(),
			SecurityTokenAddress: suite.TokenAddr.Hex(),
			PayoutWalletAddress:  payoutAddr.Hex(),
			CurrencyCode:         "EUR",
			Quantity:             20,
			GrossAmount:          "2000.00",
			FeeAmount:            "40.00",
			DepositDeadlineUnix:  deadlineUnix,
		}

		quoteResp, solQuote, _, err := svc.BuildOrderPaymentQuote(ctx, params)
		if err != nil {
			t.Fatalf("BuildOrderPaymentQuote: %v", err)
		}

		offChainDigest, err := utils.ComputeOrderQuoteDigest(chainID, escrowAddr, solQuote)
		if err != nil {
			t.Fatalf("ComputeOrderQuoteDigest: %v", err)
		}
		onChainDigest, err := escrow.HashOrderQuote(callOpts, solQuote)
		if err != nil {
			t.Fatalf("escrow.HashOrderQuote: %v", err)
		}
		if offChainDigest != onChainDigest {
			t.Fatalf("digest mismatch: off-chain %x != on-chain %x", offChainDigest, onChainDigest)
		}

		// Sign EIP-3009 ReceiveWithAuthorization as the gasless investor.
		authDigest, err := utils.ComputeReceiveWithAuthorizationDigest(
			chainID,
			eurcAddr,
			quoteResp.PaymentToken.Name,
			quoteResp.PaymentToken.Version,
			investorAddr,
			escrowAddr,
			big.NewInt(2_040_000_000),
			big.NewInt(quoteResp.Authorization.ValidAfter),
			big.NewInt(quoteResp.Authorization.ValidBefore),
			solQuote.OrderKey,
		)
		if err != nil {
			t.Fatalf("ComputeReceiveWithAuthorizationDigest: %v", err)
		}
		rawAuthSig, err := crypto.Sign(authDigest[:], investorKey)
		if err != nil {
			t.Fatal(err)
		}
		rawAuthSig[64] += 27

		authReq := server.SubmitIssuanceOrderAuthorizationRequest{
			ValidAfter:  quoteResp.Authorization.ValidAfter,
			ValidBefore: quoteResp.Authorization.ValidBefore,
			Nonce:       quoteResp.Authorization.Nonce,
			Signature:   "0x" + hex.EncodeToString(rawAuthSig),
		}

		depTxHash, err := svc.RelayDepositWithAuthorization(ctx, params, authReq)
		if err != nil {
			t.Fatalf("RelayDepositWithAuthorization: %v", err)
		}
		if depTxHash == "" {
			t.Fatal("expected non-empty deposit tx hash")
		}

		// Duplicate relay on the same order must return ErrEscrowDepositAlreadyExists.
		if _, dupErr := svc.RelayDepositWithAuthorization(ctx, params, authReq); !errors.Is(dupErr, ErrEscrowDepositAlreadyExists) {
			t.Fatalf("duplicate RelayDepositWithAuthorization err = %v, want ErrEscrowDepositAlreadyExists", dupErr)
		}

		depStatus, depExists, err := svc.HasEscrowDeposit(ctx, params.OrderReference)
		if err != nil || !depExists || depStatus != 1 {
			t.Fatalf("HasEscrowDeposit after deposit = (%d, %v, %v), want (1, true, nil)", depStatus, depExists, err)
		}

		var recordedSettleTx string
		settleTxHash, sent, defRev, err := svc.SendSettleOrder(ctx, params.OrderReference, func(txHash string) error {
			recordedSettleTx = txHash
			return nil
		})
		if err != nil || !sent || defRev || settleTxHash != recordedSettleTx {
			t.Fatalf("SendSettleOrder = (%q, sent=%v, defRev=%v, err=%v)", settleTxHash, sent, defRev, err)
		}

		found, succeeded, err := svc.SettleReceipt(ctx, settleTxHash, params.OrderReference, suite.TokenAddr.Hex(), investorAddr.Hex(), params.Quantity)
		if err != nil || !found || !succeeded {
			t.Fatalf("SettleReceipt = (found=%v, succeeded=%v, err=%v)", found, succeeded, err)
		}

		// Verify atomic token delivery and EURC split between issuer payout wallet and treasury.
		sharesBal, err := suite.Token.BalanceOf(callOpts, investorAddr)
		if err != nil {
			t.Fatal(err)
		}
		if sharesBal.Cmp(big.NewInt(20)) != 0 {
			t.Fatalf("investor shares = %s, want 20", sharesBal)
		}

		payoutBal, err := eurc.BalanceOf(callOpts, payoutAddr)
		if err != nil {
			t.Fatal(err)
		}
		if payoutBal.Cmp(big.NewInt(2_000_000_000)) != 0 {
			t.Fatalf("payout EURC = %s, want 2000000000", payoutBal)
		}

		treasuryBal, err := eurc.BalanceOf(callOpts, treasuryAddr)
		if err != nil {
			t.Fatal(err)
		}
		if treasuryBal.Cmp(big.NewInt(40_000_000)) != 0 {
			t.Fatalf("treasury EURC = %s, want 40000000", treasuryBal)
		}

		// Verify reversal burn returns shares balance cleanly.
		burnTxHash, burnSent, err := svc.SendBurnShares(ctx, suite.TokenAddr.Hex(), investorAddr.Hex(), 5, func(string) error { return nil })
		if err != nil || !burnSent {
			t.Fatalf("SendBurnShares = (%q, %v, %v)", burnTxHash, burnSent, err)
		}
		burnFound, burnOK, err := svc.BurnReceipt(ctx, burnTxHash, suite.TokenAddr.Hex(), investorAddr.Hex(), 5)
		if err != nil || !burnFound || !burnOK {
			t.Fatalf("BurnReceipt = (%v, %v, %v)", burnFound, burnOK, err)
		}
		sharesAfterBurn, err := suite.Token.BalanceOf(callOpts, investorAddr)
		if err != nil {
			t.Fatal(err)
		}
		if sharesAfterBurn.Cmp(big.NewInt(15)) != 0 {
			t.Fatalf("investor shares after burn = %s, want 15", sharesAfterBurn)
		}
	})

	t.Run("unverified investor fails settle definitively and refunds locked EURC cleanly", func(t *testing.T) {
		unverifiedKey, err := crypto.GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
		unverifiedAddr := crypto.PubkeyToAddress(unverifiedKey.PublicKey)

		mintTx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
			return eurc.Mint(auth, unverifiedAddr, big.NewInt(1_020_000_000))
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := utils.WaitDeployedTransaction(ctx, mintTx, false); err != nil {
			t.Fatal(err)
		}

		hdr, err := chainglobals.EthClient.HeaderByNumber(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		params := OrderQuoteParams{
			OrderReference:       "ORD-IT-REFUND-02",
			InvestorWallet:       unverifiedAddr.Hex(),
			SecurityTokenAddress: suite.TokenAddr.Hex(),
			PayoutWalletAddress:  payoutAddr.Hex(),
			CurrencyCode:         "EUR",
			Quantity:             10,
			GrossAmount:          "1000.00",
			FeeAmount:            "20.00",
			DepositDeadlineUnix:  int64(hdr.Time) + 3600,
		}

		quoteResp, solQuote, _, err := svc.BuildOrderPaymentQuote(ctx, params)
		if err != nil {
			t.Fatalf("BuildOrderPaymentQuote: %v", err)
		}

		authDigest, err := utils.ComputeReceiveWithAuthorizationDigest(
			chainID,
			eurcAddr,
			quoteResp.PaymentToken.Name,
			quoteResp.PaymentToken.Version,
			unverifiedAddr,
			escrowAddr,
			big.NewInt(1_020_000_000),
			big.NewInt(quoteResp.Authorization.ValidAfter),
			big.NewInt(quoteResp.Authorization.ValidBefore),
			solQuote.OrderKey,
		)
		if err != nil {
			t.Fatal(err)
		}
		rawAuthSig, err := crypto.Sign(authDigest[:], unverifiedKey)
		if err != nil {
			t.Fatal(err)
		}
		rawAuthSig[64] += 27

		if _, err := svc.RelayDepositWithAuthorization(ctx, params, server.SubmitIssuanceOrderAuthorizationRequest{
			ValidAfter:  quoteResp.Authorization.ValidAfter,
			ValidBefore: quoteResp.Authorization.ValidBefore,
			Nonce:       quoteResp.Authorization.Nonce,
			Signature:   "0x" + hex.EncodeToString(rawAuthSig),
		}); err != nil {
			t.Fatalf("RelayDepositWithAuthorization: %v", err)
		}

		// Attempting to settle without KYC must fail estimation with definitiveRevert == true and sent == false.
		_, sent, defRev, settleErr := svc.SendSettleOrder(ctx, params.OrderReference, func(string) error {
			t.Fatal("record callback must not run when settle estimation reverts")
			return nil
		})
		if settleErr == nil || sent || !defRev {
			t.Fatalf("SendSettleOrder without KYC = (sent=%v, defRev=%v, err=%v), want definitive revert", sent, defRev, settleErr)
		}

		// DiagnoseFailedSettle reports definitiveRevert == true when unpaused and KYC fails,
		// and reports definitiveRevert == false when the escrow contract is paused.
		diagDef, diagReason := svc.DiagnoseFailedSettle(ctx, params.OrderReference)
		if !diagDef || diagReason == "" {
			t.Fatalf("DiagnoseFailedSettle(unpaused) = (%v, %q), want (true, non-empty)", diagDef, diagReason)
		}
		pauseTx, err := utils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
			return escrow.Pause(opts)
		})
		if err != nil {
			t.Fatalf("Pause escrow: %v", err)
		}
		if _, err := utils.WaitDeployedTransaction(ctx, pauseTx, false); err != nil {
			t.Fatalf("wait Pause escrow: %v", err)
		}
		diagPaused, pausedReason := svc.DiagnoseFailedSettle(ctx, params.OrderReference)
		if diagPaused || pausedReason != "escrow contract is paused" {
			t.Fatalf("DiagnoseFailedSettle(paused) = (%v, %q), want (false, paused)", diagPaused, pausedReason)
		}
		unpauseTx, err := utils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
			return escrow.Unpause(opts)
		})
		if err != nil {
			t.Fatalf("Unpause escrow: %v", err)
		}
		if _, err := utils.WaitDeployedTransaction(ctx, unpauseTx, false); err != nil {
			t.Fatalf("wait Unpause escrow: %v", err)
		}

		// Refund returns full principal + fee to the investor wallet.
		var recordedRefundTx string
		refundTxHash, refundSent, err := svc.SendRefundOrder(ctx, params.OrderReference, func(txHash string) error {
			recordedRefundTx = txHash
			return nil
		})
		if err != nil || !refundSent || refundTxHash != recordedRefundTx {
			t.Fatalf("SendRefundOrder = (%q, sent=%v, err=%v)", refundTxHash, refundSent, err)
		}

		known, err := svc.IsTransactionKnown(ctx, refundTxHash)
		if err != nil || !known {
			t.Fatalf("IsTransactionKnown(%s) = (%v, %v), want (true, nil)", refundTxHash, known, err)
		}
		knownMissing, err := svc.IsTransactionKnown(ctx, "0x9999999999999999999999999999999999999999999999999999999999999999")
		if err != nil || knownMissing {
			t.Fatalf("IsTransactionKnown(missing) = (%v, %v), want (false, nil)", knownMissing, err)
		}

		if _, _, mismatchErr := svc.RefundReceipt(ctx, refundTxHash, params.OrderReference, "0x1111111111111111111111111111111111111111"); !errors.Is(mismatchErr, ErrUnexpectedReceipt) {
			t.Fatalf("RefundReceipt(wrong wallet) = %v, want ErrUnexpectedReceipt", mismatchErr)
		}

		found, succeeded, err := svc.RefundReceipt(ctx, refundTxHash, params.OrderReference, unverifiedAddr.Hex())
		if err != nil || !found || !succeeded {
			t.Fatalf("RefundReceipt = (%v, %v, %v)", found, succeeded, err)
		}

		if afterDef, _ := svc.DiagnoseFailedSettle(ctx, params.OrderReference); afterDef {
			t.Fatal("DiagnoseFailedSettle after refund must return false")
		}

		depStatus, depExists, err := svc.HasEscrowDeposit(ctx, params.OrderReference)
		if err != nil || !depExists || depStatus != 3 {
			t.Fatalf("HasEscrowDeposit after refund = (%d, %v, %v), want (3, true, nil)", depStatus, depExists, err)
		}

		refundedBal, err := eurc.BalanceOf(callOpts, unverifiedAddr)
		if err != nil {
			t.Fatal(err)
		}
		if refundedBal.Cmp(big.NewInt(1_020_000_000)) != 0 {
			t.Fatalf("investor EURC after refund = %s, want 1020000000", refundedBal)
		}
	})
}
