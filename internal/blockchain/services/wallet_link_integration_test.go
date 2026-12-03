//go:build integration

package services

import (
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	_ "github.com/lib/pq"
)

func signChallengePersonalSign(t *testing.T, key *ecdsa.PrivateKey, message string) string {
	t.Helper()

	sig, err := crypto.Sign(accounts.TextHash([]byte(message)), key)
	if err != nil {
		t.Fatalf("sign EIP-191 message: %v", err)
	}
	sig[crypto.RecoveryIDOffset] += 27
	return "0x" + hex.EncodeToString(sig)
}

func TestWalletLinkAndRotationOnChainIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	env := newChainDBEnv(ctx, t)
	fixture := env.Fixture
	svc := NewService()

	suite := fixture.DeploySuite(t, "WalletLinkSuite", "Tooken Villa Belair", "TKVB", common.Address{})
	env.SetSharedIRSRow(t, suite.IRSAddr)
	env.InsertTokenRow(t, suite.TokenAddr, "Tooken Villa Belair", "TKVB", 18)

	t.Run("linking an external wallet before KYC sync preserves external custody and enables on-chain payment after KYC", func(t *testing.T) {
		userID := env.NewUser(t)

		extKey, err := crypto.GenerateKey()
		if err != nil {
			t.Fatalf("generate external wallet key: %v", err)
		}
		extAddr := crypto.PubkeyToAddress(extKey.PublicKey)

		initialStatus, err := svc.GetCurrentUserWallet(ctx, userID)
		if err != nil {
			t.Fatalf("GetCurrentUserWallet(initial): %v", err)
		}
		if initialStatus.HasWallet || initialStatus.IsVerified || initialStatus.CanPayOnchain {
			t.Fatalf("expected unlinked user status, got %+v", initialStatus)
		}

		challenge, err := svc.CreateWalletChallenge(ctx, userID, extAddr.Hex())
		if err != nil {
			t.Fatalf("CreateWalletChallenge: %v", err)
		}
		sig := signChallengePersonalSign(t, extKey, challenge.Message)

		label := "MetaMask Vault"
		linkedStatus, err := svc.LinkCurrentUserWallet(ctx, userID, server.UserWalletLinkRequest{
			WalletAddress: extAddr.Hex(),
			Signature:     sig,
			Label:         &label,
		})
		if err != nil {
			t.Fatalf("LinkCurrentUserWallet(pre-KYC): %v", err)
		}
		if !linkedStatus.HasWallet || linkedStatus.WalletAddress == nil || *linkedStatus.WalletAddress != extAddr.Hex() {
			t.Fatalf("expected active wallet %s, got %+v", extAddr.Hex(), linkedStatus)
		}
		if linkedStatus.Custody == nil || *linkedStatus.Custody != server.UserWalletCustodyExternal {
			t.Fatalf("expected external custody, got %+v", linkedStatus.Custody)
		}
		if linkedStatus.IsVerified || linkedStatus.CanPayOnchain {
			t.Fatalf("pre-KYC external wallet must not be verified or eligible for on-chain payment yet: %+v", linkedStatus)
		}

		// Run the KYC on-chain synchronisation steps: existing external wallet must be reused, not replaced.
		ensuredWallet, identityAddr, _, err := EnsureWalletAndIdentity(ctx, userID)
		if err != nil {
			t.Fatalf("EnsureWalletAndIdentity: %v", err)
		}
		if ensuredWallet != extAddr {
			t.Fatalf("EnsureWalletAndIdentity replaced external wallet %s with %s", extAddr.Hex(), ensuredWallet.Hex())
		}

		if _, err := svc.AddClaimToIdentity(ctx, server.AddClaimRequest{
			UserId:     userID,
			ClaimTopic: kycClaimTopicID,
		}); err != nil {
			t.Fatalf("AddClaimToIdentity: %v", err)
		}

		if _, err := RegisterIdentityInSharedRegistry(ctx, extAddr, identityAddr, 250); err != nil {
			t.Fatalf("RegisterIdentityInSharedRegistry: %v", err)
		}

		verifiedStatus, err := svc.GetCurrentUserWallet(ctx, userID)
		if err != nil {
			t.Fatalf("GetCurrentUserWallet(post-KYC): %v", err)
		}
		if !verifiedStatus.HasWallet || verifiedStatus.WalletAddress == nil || *verifiedStatus.WalletAddress != extAddr.Hex() {
			t.Fatalf("expected external wallet %s after KYC sync, got %+v", extAddr.Hex(), verifiedStatus)
		}
		if verifiedStatus.Custody == nil || *verifiedStatus.Custody != server.UserWalletCustodyExternal {
			t.Fatalf("expected external custody to be preserved after KYC sync, got %+v", verifiedStatus.Custody)
		}
		if verifiedStatus.IdentityAddress == nil || *verifiedStatus.IdentityAddress != identityAddr.Hex() {
			t.Fatalf("expected identity address %s, got %v", identityAddr.Hex(), verifiedStatus.IdentityAddress)
		}
		if !verifiedStatus.IsVerified || !verifiedStatus.CanPayOnchain {
			t.Fatalf("expected verified external wallet with CanPayOnchain=true, got %+v", verifiedStatus)
		}
	})

	t.Run("rotating from a verified custodial wallet with minted shares transfers tokens, revokes old wallet, and rejects forged signatures", func(t *testing.T) {
		userID := env.NewUser(t)

		created, err := svc.CreateIdentity(ctx, server.CreateIdentityRequest{
			UserId:      userID,
			CountryCode: 250,
		})
		if err != nil {
			t.Fatalf("CreateIdentity: %v", err)
		}
		oldWallet := common.HexToAddress(created.WalletAddress)
		identityAddr := common.HexToAddress(created.IdentityAddress)

		if _, err := svc.AddClaimToIdentity(ctx, server.AddClaimRequest{
			UserId:     userID,
			ClaimTopic: kycClaimTopicID,
		}); err != nil {
			t.Fatalf("AddClaimToIdentity: %v", err)
		}

		custodialStatus, err := svc.GetCurrentUserWallet(ctx, userID)
		if err != nil {
			t.Fatalf("GetCurrentUserWallet(custodial): %v", err)
		}
		if custodialStatus.Custody == nil || *custodialStatus.Custody != server.UserWalletCustodyCustodial {
			t.Fatalf("expected custodial custody before rotation, got %+v", custodialStatus.Custody)
		}
		if !custodialStatus.IsVerified || custodialStatus.CanPayOnchain {
			t.Fatalf("verified custodial wallet must have IsVerified=true and CanPayOnchain=false, got %+v", custodialStatus)
		}

		mintedShares := new(big.Int).Mul(big.NewInt(25), new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil))
		mintTx, err := suite.Token.Mint(fixture.Auth, oldWallet, mintedShares)
		failOnErr(t, err, "Mint shares to custodial wallet")
		fixture.Mine(mintTx, "Mint shares")

		newKey, err := crypto.GenerateKey()
		if err != nil {
			t.Fatalf("generate new external wallet key: %v", err)
		}
		newWallet := crypto.PubkeyToAddress(newKey.PublicKey)

		attackerKey, err := crypto.GenerateKey()
		if err != nil {
			t.Fatalf("generate attacker key: %v", err)
		}

		challenge, err := svc.CreateWalletChallenge(ctx, userID, newWallet.Hex())
		if err != nil {
			t.Fatalf("CreateWalletChallenge: %v", err)
		}

		// Forged signature signed by a different private key must fail with ErrInvalidWalletSignature
		// without consuming the challenge or touching on-chain balances.
		forgedSig := signChallengePersonalSign(t, attackerKey, challenge.Message)
		if _, err := svc.LinkCurrentUserWallet(ctx, userID, server.UserWalletLinkRequest{
			WalletAddress: newWallet.Hex(),
			Signature:     forgedSig,
		}); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature for forged signature, got %v", err)
		}

		oldBalBefore, err := suite.Token.BalanceOf(fixture.Call, oldWallet)
		failOnErr(t, err, "BalanceOf(oldWallet) after forged attempt")
		if oldBalBefore.Cmp(mintedShares) != 0 {
			t.Fatalf("forged attempt must not move shares: expected %s, got %s", mintedShares, oldBalBefore)
		}

		// Valid signature with the unconsumed challenge rotates on-chain and in PostgreSQL.
		validSig := signChallengePersonalSign(t, newKey, challenge.Message)
		rotatedLabel := "Hardware Wallet"
		rotatedStatus, err := svc.LinkCurrentUserWallet(ctx, userID, server.UserWalletLinkRequest{
			WalletAddress: newWallet.Hex(),
			Signature:     validSig,
			Label:         &rotatedLabel,
		})
		if err != nil {
			t.Fatalf("LinkCurrentUserWallet(rotation): %v", err)
		}

		if !rotatedStatus.HasWallet || rotatedStatus.WalletAddress == nil || *rotatedStatus.WalletAddress != newWallet.Hex() {
			t.Fatalf("expected active wallet %s after rotation, got %+v", newWallet.Hex(), rotatedStatus)
		}
		if rotatedStatus.Custody == nil || *rotatedStatus.Custody != server.UserWalletCustodyExternal {
			t.Fatalf("expected external custody after rotation, got %+v", rotatedStatus.Custody)
		}
		if !rotatedStatus.IsVerified || !rotatedStatus.CanPayOnchain {
			t.Fatalf("expected IsVerified=true and CanPayOnchain=true after rotation, got %+v", rotatedStatus)
		}
		if rotatedStatus.IdentityAddress == nil || *rotatedStatus.IdentityAddress != identityAddr.Hex() {
			t.Fatalf("expected ONCHAINID %s to stay attached, got %v", identityAddr.Hex(), rotatedStatus.IdentityAddress)
		}

		// Verify T-REX token balances moved via ForcedTransfer.
		oldBalAfter, err := suite.Token.BalanceOf(fixture.Call, oldWallet)
		failOnErr(t, err, "BalanceOf(oldWallet) after rotation")
		if oldBalAfter.Sign() != 0 {
			t.Fatalf("expected old wallet share balance 0, got %s", oldBalAfter)
		}
		newBalAfter, err := suite.Token.BalanceOf(fixture.Call, newWallet)
		failOnErr(t, err, "BalanceOf(newWallet) after rotation")
		if newBalAfter.Cmp(mintedShares) != 0 {
			t.Fatalf("expected new wallet share balance %s, got %s", mintedShares, newBalAfter)
		}

		// Verify IdentityRegistry removed oldWallet and verified newWallet with the preserved country code.
		oldVerified, err := suite.IR.IsVerified(fixture.Call, oldWallet)
		failOnErr(t, err, "IR.IsVerified(oldWallet)")
		if oldVerified {
			t.Fatal("old custodial wallet must no longer be verified in IdentityRegistry")
		}
		oldContains, err := suite.IR.Contains(fixture.Call, oldWallet)
		failOnErr(t, err, "IR.Contains(oldWallet)")
		if oldContains {
			t.Fatal("old custodial wallet must be deleted from IdentityRegistry")
		}

		newVerified, err := suite.IR.IsVerified(fixture.Call, newWallet)
		failOnErr(t, err, "IR.IsVerified(newWallet)")
		if !newVerified {
			t.Fatal("new external wallet must be verified in IdentityRegistry")
		}
		country, err := suite.IR.InvestorCountry(fixture.Call, newWallet)
		failOnErr(t, err, "IR.InvestorCountry(newWallet)")
		if country != 250 {
			t.Fatalf("expected preserved investor country 250, got %d", country)
		}

		// Verify blk.identity.wallet_id points to the newly activated external wallet row.
		var (
			linkedWalletID int64
			activeWalletID int64
		)
		if err := env.DB.QueryRow(`SELECT wallet_id FROM blk.identity WHERE user_id = $1`, userID).Scan(&linkedWalletID); err != nil {
			t.Fatalf("query blk.identity.wallet_id: %v", err)
		}
		if err := env.DB.QueryRow(`SELECT id FROM blk.user_wallet WHERE user_id = $1 AND is_active`, userID).Scan(&activeWalletID); err != nil {
			t.Fatalf("query active blk.user_wallet.id: %v", err)
		}
		if linkedWalletID != activeWalletID {
			t.Fatalf("expected blk.identity.wallet_id (%d) == active wallet id (%d)", linkedWalletID, activeWalletID)
		}
	})
}
