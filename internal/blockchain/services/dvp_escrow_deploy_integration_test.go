//go:build integration

package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/contracts/mocks"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	chainglobals "github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

type dvpDeployTestTokens struct {
	eurcAddr     common.Address
	usdcAddr     common.Address
	treasuryAddr common.Address
	otherAddr    common.Address
}

func deployMockStablecoinViaSigner(ctx context.Context, t *testing.T, name string) common.Address {
	t.Helper()

	var addr common.Address
	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		var deployTx *types.Transaction
		var derr error
		addr, deployTx, _, derr = mocks.DeployMockEIP3009Stablecoin(auth, chainglobals.EthClient, name, name, 6)
		return deployTx, derr
	})
	if err != nil {
		t.Fatalf("deploy %s mock: %v", name, err)
	}
	if _, err := utils.WaitDeployedTransaction(ctx, tx, true); err != nil {
		t.Fatalf("wait %s mock deployment: %v", name, err)
	}
	return addr
}

func newDvPDeployTestTokens(ctx context.Context, t *testing.T) dvpDeployTestTokens {
	t.Helper()

	treasuryKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}

	return dvpDeployTestTokens{
		eurcAddr:     deployMockStablecoinViaSigner(ctx, t, "EURC"),
		usdcAddr:     deployMockStablecoinViaSigner(ctx, t, "USDC"),
		treasuryAddr: crypto.PubkeyToAddress(treasuryKey.PublicKey),
		otherAddr:    crypto.PubkeyToAddress(otherKey.PublicKey),
	}
}

func countTracedEthTransactions(t *testing.T, env *chainDBEnv) int {
	t.Helper()
	var n int
	if err := env.DB.QueryRow(`SELECT count(*) FROM blk.eth_transaction`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func countTracedEthTransactionsByName(t *testing.T, env *chainDBEnv, txName string) int {
	t.Helper()
	var n int
	if err := env.DB.QueryRow(`SELECT count(*) FROM blk.eth_transaction WHERE tx_name = $1`, txName).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDvPEscrowDeployIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	env := newBareChainDBEnv(ctx, t)
	svc := NewService()
	tokens := newDvPDeployTestTokens(ctx, t)
	signerAddr := utils.GetEthFrom()

	// Pass lower-cased addresses on input to verify canonical EIP-55 persistence.
	baseReq := server.DeployDvPEscrowRequest{
		EurcAddress:        strings.ToLower(tokens.eurcAddr.Hex()),
		UsdcAddress:        strings.ToLower(tokens.usdcAddr.Hex()),
		FeeTreasuryAddress: strings.ToLower(tokens.treasuryAddr.Hex()),
	}

	var escrowAddr common.Address
	var escrow *contracts.TookenDvPEscrow

	t.Run("initial deployment records four EIP-55 roles, traces three transactions, and allow-lists EURC and USDC", func(t *testing.T) {
		details, err := svc.DeployDvPEscrow(ctx, baseReq)
		if err != nil {
			t.Fatalf("DeployDvPEscrow: %v", err)
		}
		if details.Name != chainglobals.DvPEscrowName {
			t.Fatalf("details.Name = %q, want %q", details.Name, chainglobals.DvPEscrowName)
		}

		escrowAddr = common.HexToAddress(details.Address)
		if details.Address != escrowAddr.Hex() {
			t.Fatalf("returned address %q is not canonical EIP-55 (%q)", details.Address, escrowAddr.Hex())
		}

		var errBind error
		escrow, errBind = contracts.NewTookenDvPEscrow(escrowAddr, chainglobals.EthClient)
		if errBind != nil {
			t.Fatalf("bind deployed escrow: %v", errBind)
		}

		callOpts := &bind.CallOpts{Context: ctx}
		onChainOwner, err := escrow.Owner(callOpts)
		if err != nil {
			t.Fatal(err)
		}
		if onChainOwner != signerAddr {
			t.Fatalf("owner = %s, want signer %s", onChainOwner.Hex(), signerAddr.Hex())
		}

		onChainOperator, err := escrow.Operator(callOpts)
		if err != nil {
			t.Fatal(err)
		}
		if onChainOperator != signerAddr {
			t.Fatalf("operator = %s, want signer %s", onChainOperator.Hex(), signerAddr.Hex())
		}

		onChainTreasury, err := escrow.FeeTreasury(callOpts)
		if err != nil {
			t.Fatal(err)
		}
		if onChainTreasury != tokens.treasuryAddr {
			t.Fatalf("feeTreasury = %s, want %s", onChainTreasury.Hex(), tokens.treasuryAddr.Hex())
		}

		for _, tok := range []struct {
			label string
			addr  common.Address
		}{
			{"EURC", tokens.eurcAddr},
			{"USDC", tokens.usdcAddr},
		} {
			allowed, err := escrow.AllowedPaymentTokens(callOpts, tok.addr)
			if err != nil {
				t.Fatal(err)
			}
			if !allowed {
				t.Fatalf("%s (%s) must be allow-listed on-chain", tok.label, tok.addr.Hex())
			}
		}

		wantRoles := map[string]string{
			chainglobals.DvPEscrowName:      escrowAddr.Hex(),
			chainglobals.TookenTreasuryName: tokens.treasuryAddr.Hex(),
			chainglobals.StablecoinEURCName: tokens.eurcAddr.Hex(),
			chainglobals.StablecoinUSDCName: tokens.usdcAddr.Hex(),
		}
		for roleName, wantAddr := range wantRoles {
			role, err := database.GetContractRoleByName(ctx, roleName)
			if err != nil {
				t.Fatalf("role %s missing: %v", roleName, err)
			}
			if role.Address != wantAddr {
				t.Fatalf("role %s address = %q, want canonical EIP-55 %q", roleName, role.Address, wantAddr)
			}
		}

		escrowDeployTxHash, err := database.GetContractRoleTxHashByName(ctx, chainglobals.DvPEscrowName)
		if err != nil {
			t.Fatal(err)
		}
		treasuryDeployTxHash, err := database.GetContractRoleTxHashByName(ctx, chainglobals.TookenTreasuryName)
		if err != nil {
			t.Fatal(err)
		}
		if treasuryDeployTxHash != escrowDeployTxHash {
			t.Fatalf("TOOKEN_TREASURY tx_hash = %q, want DVP_ESCROW tx_hash %q", treasuryDeployTxHash, escrowDeployTxHash)
		}

		if got := countTracedEthTransactions(t, env); got != 3 {
			t.Fatalf("eth_transaction count = %d, want 3", got)
		}
		for _, txName := range []string{
			chainglobals.DvPEscrowName,
			txNameAllowPaymentTokenEURC,
			txNameAllowPaymentTokenUSDC,
		} {
			if got := countTracedEthTransactionsByName(t, env, txName); got != 1 {
				t.Fatalf("eth_transaction[%s] count = %d, want 1", txName, got)
			}
		}
	})

	t.Run("identical replay sends zero transactions and keeps roles intact", func(t *testing.T) {
		// Remove the chain cursor row to verify idempotent replay re-seeds it from DVP_ESCROW's deploy receipt.
		if _, err := env.DB.ExecContext(ctx, `DELETE FROM blk.chain_cursor WHERE cursor_name = $1`, dvpCursorName); err != nil {
			t.Fatalf("delete chain cursor before replay: %v", err)
		}

		beforeTx := countTracedEthTransactions(t, env)
		beforeNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
		if err != nil {
			t.Fatal(err)
		}

		details, err := svc.DeployDvPEscrow(ctx, baseReq)
		if err != nil {
			t.Fatalf("idempotent replay failed: %v", err)
		}
		if details.Address != escrowAddr.Hex() {
			t.Fatalf("replay returned %q, want %q", details.Address, escrowAddr.Hex())
		}
		if _, hasCursor, err := database.GetChainCursor(ctx, dvpCursorName); err != nil || !hasCursor {
			t.Fatalf("GetChainCursor after replay = (hasCursor=%v, err=%v), want (true, nil)", hasCursor, err)
		}

		afterNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
		if err != nil {
			t.Fatal(err)
		}
		if afterNonce != beforeNonce {
			t.Fatalf("replay broadcast %d unexpected transaction(s)", afterNonce-beforeNonce)
		}
		if afterTx := countTracedEthTransactions(t, env); afterTx != beforeTx {
			t.Fatalf("eth_transaction count changed from %d to %d", beforeTx, afterTx)
		}
	})

	t.Run("replay with conflicting treasury or stablecoin addresses fails without broadcasting", func(t *testing.T) {
		beforeTx := countTracedEthTransactions(t, env)
		beforeNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
		if err != nil {
			t.Fatal(err)
		}

		conflicts := []struct {
			name string
			req  server.DeployDvPEscrowRequest
		}{
			{
				name: "different feeTreasuryAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        tokens.eurcAddr.Hex(),
					UsdcAddress:        tokens.usdcAddr.Hex(),
					FeeTreasuryAddress: tokens.otherAddr.Hex(),
				},
			},
			{
				name: "different eurcAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        tokens.otherAddr.Hex(),
					UsdcAddress:        tokens.usdcAddr.Hex(),
					FeeTreasuryAddress: tokens.treasuryAddr.Hex(),
				},
			},
			{
				name: "different usdcAddress",
				req: server.DeployDvPEscrowRequest{
					EurcAddress:        tokens.eurcAddr.Hex(),
					UsdcAddress:        tokens.otherAddr.Hex(),
					FeeTreasuryAddress: tokens.treasuryAddr.Hex(),
				},
			},
		}

		for _, tc := range conflicts {
			if _, err := svc.DeployDvPEscrow(ctx, tc.req); err == nil {
				t.Fatalf("%s: expected conflict error, got nil", tc.name)
			}
		}

		afterNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
		if err != nil {
			t.Fatal(err)
		}
		if afterNonce != beforeNonce {
			t.Fatalf("conflicting replay broadcast %d unexpected transaction(s)", afterNonce-beforeNonce)
		}
		if afterTx := countTracedEthTransactions(t, env); afterTx != beforeTx {
			t.Fatalf("eth_transaction count changed from %d to %d", beforeTx, afterTx)
		}
		for roleName, expected := range map[string]common.Address{
			chainglobals.DvPEscrowName:      escrowAddr,
			chainglobals.TookenTreasuryName: tokens.treasuryAddr,
			chainglobals.StablecoinEURCName: tokens.eurcAddr,
			chainglobals.StablecoinUSDCName: tokens.usdcAddr,
		} {
			gotRole, err := database.GetContractRoleByName(ctx, roleName)
			if err != nil || gotRole.Address != expected.Hex() {
				t.Fatalf("role %s after conflicts = %q (%v), want %q", roleName, gotRole.Address, err, expected.Hex())
			}
		}
	})

	t.Run("partial replay restores missing STABLECOIN_USDC role with a single allow-list transaction", func(t *testing.T) {
		env.SetContractRole(t, chainglobals.StablecoinUSDCName, common.Address{})
		beforeTx := countTracedEthTransactions(t, env)

		if _, err := svc.DeployDvPEscrow(ctx, baseReq); err != nil {
			t.Fatalf("partial USDC replay failed: %v", err)
		}

		if got := countTracedEthTransactions(t, env); got != beforeTx+1 {
			t.Fatalf("eth_transaction count = %d, want %d", got, beforeTx+1)
		}
		if got := countTracedEthTransactionsByName(t, env, txNameAllowPaymentTokenUSDC); got != 2 {
			t.Fatalf("ALLOW_PAYMENT_TOKEN_USDC count = %d, want 2", got)
		}
		role, err := database.GetContractRoleByName(ctx, chainglobals.StablecoinUSDCName)
		if err != nil {
			t.Fatalf("STABLECOIN_USDC not restored: %v", err)
		}
		if role.Address != tokens.usdcAddr.Hex() {
			t.Fatalf("STABLECOIN_USDC address = %q, want %q", role.Address, tokens.usdcAddr.Hex())
		}
	})

	t.Run("partial replay restores missing TOOKEN_TREASURY role with zero transactions", func(t *testing.T) {
		env.SetContractRole(t, chainglobals.TookenTreasuryName, common.Address{})
		beforeNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
		if err != nil {
			t.Fatal(err)
		}
		beforeTx := countTracedEthTransactions(t, env)

		if _, err := svc.DeployDvPEscrow(ctx, baseReq); err != nil {
			t.Fatalf("partial treasury replay failed: %v", err)
		}

		afterNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
		if err != nil {
			t.Fatal(err)
		}
		if afterNonce != beforeNonce {
			t.Fatalf("restoring TOOKEN_TREASURY broadcast %d unexpected transaction(s)", afterNonce-beforeNonce)
		}
		if afterTx := countTracedEthTransactions(t, env); afterTx != beforeTx {
			t.Fatalf("eth_transaction count changed from %d to %d", beforeTx, afterTx)
		}

		treasuryRole, err := database.GetContractRoleByName(ctx, chainglobals.TookenTreasuryName)
		if err != nil {
			t.Fatalf("TOOKEN_TREASURY not restored: %v", err)
		}
		if treasuryRole.Address != tokens.treasuryAddr.Hex() {
			t.Fatalf("TOOKEN_TREASURY address = %q, want %q", treasuryRole.Address, tokens.treasuryAddr.Hex())
		}

		escrowTxHash, err := database.GetContractRoleTxHashByName(ctx, chainglobals.DvPEscrowName)
		if err != nil {
			t.Fatal(err)
		}
		treasuryTxHash, err := database.GetContractRoleTxHashByName(ctx, chainglobals.TookenTreasuryName)
		if err != nil {
			t.Fatal(err)
		}
		if treasuryTxHash != escrowTxHash {
			t.Fatalf("TOOKEN_TREASURY tx_hash = %q, want DVP_ESCROW deploy tx_hash %q", treasuryTxHash, escrowTxHash)
		}
	})

	t.Run("detects DB treasury drift and on-chain allow-list drift", func(t *testing.T) {
		env.SetContractRole(t, chainglobals.TookenTreasuryName, tokens.otherAddr)
		if _, err := svc.DeployDvPEscrow(ctx, baseReq); err == nil {
			t.Fatal("expected error when DB TOOKEN_TREASURY disagrees with on-chain treasury")
		}
		env.SetContractRole(t, chainglobals.TookenTreasuryName, tokens.treasuryAddr)

		escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, chainglobals.EthClient)
		if err != nil {
			t.Fatal(err)
		}
		disableTx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
			return escrow.SetAllowedPaymentToken(auth, tokens.eurcAddr, false)
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := utils.WaitDeployedTransaction(ctx, disableTx, false); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.DeployDvPEscrow(ctx, baseReq); err == nil {
			t.Fatal("expected error when STABLECOIN_EURC is recorded in DB but disabled on-chain")
		}
		enableTx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
			return escrow.SetAllowedPaymentToken(auth, tokens.eurcAddr, true)
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := utils.WaitDeployedTransaction(ctx, enableTx, false); err != nil {
			t.Fatal(err)
		}
	})
}

func TestDvPEscrowDeployWithOwnerAddressIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	freshEnv := newBareChainDBEnv(ctx, t)
	signerAddr := utils.GetEthFrom()
	freshTokens := newDvPDeployTestTokens(ctx, t)
	svc := NewService()

	// Hardhat account #2 key, funded by default on Hardhat/Anvil nodes.
	account2Key, err := crypto.HexToECDSA("5de4111afa1a4b94908f83103eb1f1706367c2e68ca870fc3fb9a804cdab365a")
	if err != nil {
		t.Fatal(err)
	}
	account2Addr := crypto.PubkeyToAddress(account2Key.PublicKey)
	chainID, err := chainglobals.EthClient.ChainID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	account2Opts, err := bind.NewKeyedTransactorWithChainID(account2Key, chainID)
	if err != nil {
		t.Fatal(err)
	}
	account2Opts.Context = ctx

	typoOwnerHex := freshTokens.otherAddr.Hex()
	account2Hex := account2Addr.Hex()

	// Deploy from scratch with an initial pending owner (4 transactions: deploy, allow EURC, allow USDC, transferOwnership).
	details, err := svc.DeployDvPEscrow(ctx, server.DeployDvPEscrowRequest{
		EurcAddress:        freshTokens.eurcAddr.Hex(),
		UsdcAddress:        freshTokens.usdcAddr.Hex(),
		FeeTreasuryAddress: freshTokens.treasuryAddr.Hex(),
		OwnerAddress:       &typoOwnerHex,
	})
	if err != nil {
		t.Fatalf("DeployDvPEscrow with ownerAddress on fresh DB: %v", err)
	}

	if got := countTracedEthTransactions(t, freshEnv); got != 4 {
		t.Fatalf("eth_transaction count on fresh DB with ownerAddress = %d, want 4", got)
	}
	if got := countTracedEthTransactionsByName(t, freshEnv, txNameTransferEscrowOwnership); got != 1 {
		t.Fatalf("TRANSFER_DVP_ESCROW_OWNERSHIP count = %d, want 1", got)
	}

	freshEscrow, err := contracts.NewTookenDvPEscrow(common.HexToAddress(details.Address), chainglobals.EthClient)
	if err != nil {
		t.Fatal(err)
	}
	callOpts := &bind.CallOpts{Context: ctx}
	if gotOwner, err := freshEscrow.Owner(callOpts); err != nil || gotOwner != signerAddr {
		t.Fatalf("owner = %v (%v), want signer %s", gotOwner, err, signerAddr.Hex())
	}
	if gotPending, err := freshEscrow.PendingOwner(callOpts); err != nil || gotPending != freshTokens.otherAddr {
		t.Fatalf("pendingOwner = %v (%v), want %s", gotPending, err, freshTokens.otherAddr.Hex())
	}

	// Correcting a pendingOwner typo while signer is still owner triggers a single TransferOwnership transaction.
	reqAccount2 := server.DeployDvPEscrowRequest{
		EurcAddress:        freshTokens.eurcAddr.Hex(),
		UsdcAddress:        freshTokens.usdcAddr.Hex(),
		FeeTreasuryAddress: freshTokens.treasuryAddr.Hex(),
		OwnerAddress:       &account2Hex,
	}
	if _, err := svc.DeployDvPEscrow(ctx, reqAccount2); err != nil {
		t.Fatalf("correcting pendingOwner to Hardhat account #2 failed: %v", err)
	}
	if got := countTracedEthTransactions(t, freshEnv); got != 5 {
		t.Fatalf("eth_transaction count after correcting pendingOwner = %d, want 5", got)
	}
	if gotPending, err := freshEscrow.PendingOwner(callOpts); err != nil || gotPending != account2Addr {
		t.Fatalf("pendingOwner = %v (%v), want %s", gotPending, err, account2Addr.Hex())
	}

	// Replaying the same pendingOwner sends zero transactions.
	beforeNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeployDvPEscrow(ctx, reqAccount2); err != nil {
		t.Fatalf("replay with matching pendingOwner failed: %v", err)
	}
	afterNonce, err := chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
	if err != nil {
		t.Fatal(err)
	}
	if afterNonce != beforeNonce {
		t.Fatalf("pending ownership replay broadcast %d unexpected transaction(s)", afterNonce-beforeNonce)
	}

	// Hardhat account #2 accepts ownership; subsequent replay with account #2 sends zero transactions,
	// while asking for a different owner now fails because signer is no longer owner.
	acceptTx, err := freshEscrow.AcceptOwnership(account2Opts)
	if err != nil {
		t.Fatalf("AcceptOwnership: %v", err)
	}
	if _, err := utils.WaitDeployedTransaction(ctx, acceptTx, false); err != nil {
		t.Fatalf("wait AcceptOwnership: %v", err)
	}

	beforeNonce, err = chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeployDvPEscrow(ctx, reqAccount2); err != nil {
		t.Fatalf("replay after acceptOwnership failed: %v", err)
	}
	if _, err := svc.DeployDvPEscrow(ctx, server.DeployDvPEscrowRequest{
		EurcAddress:        freshTokens.eurcAddr.Hex(),
		UsdcAddress:        freshTokens.usdcAddr.Hex(),
		FeeTreasuryAddress: freshTokens.treasuryAddr.Hex(),
		OwnerAddress:       &typoOwnerHex,
	}); err == nil {
		t.Fatal("expected error when current owner is neither signer nor requested owner")
	}
	afterNonce, err = chainglobals.EthClient.PendingNonceAt(ctx, signerAddr)
	if err != nil {
		t.Fatal(err)
	}
	if afterNonce != beforeNonce {
		t.Fatalf("post-acceptOwnership replay broadcast %d unexpected transaction(s)", afterNonce-beforeNonce)
	}
}

func TestDvPEscrowTokenAgentIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	env := newChainDBEnv(ctx, t)
	env.SetContractRole(t, chainglobals.TrexFactoryName, env.Fixture.FactoryAddr)
	svc := NewService()
	tokens := newDvPDeployTestTokens(ctx, t)
	callOpts := &bind.CallOpts{Context: ctx}

	// 1. Deploy a token BEFORE DvP escrow exists.
	_, preToken, err := svc.CreateTokenWithSalt(ctx, server.CreateTokenRequest{
		TokenName:            "Villa Pre Escrow",
		Symbol:               "VPE",
		NbDecimal:            18,
		TotalShares:          "1000",
		MaxSharesPerInvestor: "500",
	}, "re-pre-escrow")
	if err != nil {
		t.Fatalf("CreateTokenWithSalt(pre): %v", err)
	}

	// Duplicate token name is rejected by idempotency check.
	if _, err := svc.CreateToken(ctx, server.CreateTokenRequest{
		TokenName:            "Villa Pre Escrow",
		Symbol:               "VPE2",
		NbDecimal:            18,
		TotalShares:          "1000",
		MaxSharesPerInvestor: "500",
	}); err == nil {
		t.Fatal("CreateToken duplicate name: expected error")
	}

	// Before DVP_ESCROW is deployed, EnsureEscrowAgentsAtStartup is a no-op and EnsureEscrowAgent reports missing role.
	if err := svc.EnsureEscrowAgentsAtStartup(ctx); err != nil {
		t.Fatalf("EnsureEscrowAgentsAtStartup before escrow deploy: %v", err)
	}
	if _, err := svc.EnsureEscrowAgent(ctx, preToken.Address); err == nil {
		t.Fatal("EnsureEscrowAgent before escrow deploy: expected missing DVP_ESCROW role error")
	}

	// 2. Deploy DvP escrow -> must automatically grant TokenAgent on preToken.
	escrowDetails, err := svc.DeployDvPEscrow(ctx, server.DeployDvPEscrowRequest{
		EurcAddress:        tokens.eurcAddr.Hex(),
		UsdcAddress:        tokens.usdcAddr.Hex(),
		FeeTreasuryAddress: tokens.treasuryAddr.Hex(),
	})
	if err != nil {
		t.Fatalf("DeployDvPEscrow: %v", err)
	}
	escrowAddr := common.HexToAddress(escrowDetails.Address)

	preTokenContract, err := contracts.NewToken(common.HexToAddress(preToken.Address), chainglobals.EthClient)
	if err != nil {
		t.Fatal(err)
	}
	isAgentPre, err := preTokenContract.IsAgent(callOpts, escrowAddr)
	if err != nil {
		t.Fatal(err)
	}
	if !isAgentPre {
		t.Fatal("DeployDvPEscrow must grant TokenAgent to pre-existing token")
	}
	if got := countTracedEthTransactionsByName(t, env, txNameAddEscrowTokenAgent); got != 1 {
		t.Fatalf("ADD_ESCROW_TOKEN_AGENT count = %d, want 1", got)
	}

	// 3. EnsureEscrowAgent on preToken is idempotent (added == false, zero extra tx).
	added, err := svc.EnsureEscrowAgent(ctx, preToken.Address)
	if err != nil {
		t.Fatalf("EnsureEscrowAgent(idempotent): %v", err)
	}
	if added {
		t.Fatal("EnsureEscrowAgent should return added=false when already agent")
	}

	// 4. Deploy a token AFTER DvP escrow exists -> escrow is registered directly in
	//    factory TokenAgents with zero extra ADD_ESCROW_TOKEN_AGENT transaction.
	_, postToken, err := svc.CreateTokenWithSalt(ctx, server.CreateTokenRequest{
		TokenName:            "Villa Post Escrow",
		Symbol:               "VPO",
		NbDecimal:            18,
		TotalShares:          "1000",
		MaxSharesPerInvestor: "500",
	}, "re-post-escrow")
	if err != nil {
		t.Fatalf("CreateTokenWithSalt(post): %v", err)
	}
	postTokenContract, err := contracts.NewToken(common.HexToAddress(postToken.Address), chainglobals.EthClient)
	if err != nil {
		t.Fatal(err)
	}
	isAgentPost, err := postTokenContract.IsAgent(callOpts, escrowAddr)
	if err != nil {
		t.Fatal(err)
	}
	if !isAgentPost {
		t.Fatal("CreateTokenWithSalt must register DVP_ESCROW in TokenAgents when escrow exists")
	}
	if got := countTracedEthTransactionsByName(t, env, txNameAddEscrowTokenAgent); got != 1 {
		t.Fatalf("ADD_ESCROW_TOKEN_AGENT count after postToken = %d, want still 1", got)
	}

	if err := svc.EnsureEscrowAgentsAtStartup(ctx); err != nil {
		t.Fatalf("EnsureEscrowAgentsAtStartup after escrow deploy: %v", err)
	}
	prevClient := chainglobals.EthClient
	chainglobals.EthClient = nil
	if err := svc.EnsureEscrowAgentsAtStartup(ctx); err != nil {
		chainglobals.EthClient = prevClient
		t.Fatalf("EnsureEscrowAgentsAtStartup with nil EthClient: %v", err)
	}
	chainglobals.EthClient = prevClient

	// Zero DVP_ESCROW role address is handled safely by startup and explicit checks.
	if _, err := env.DB.Exec(`UPDATE blk.contract_role SET address = '0x0000000000000000000000000000000000000000' WHERE contract_name = $1`, chainglobals.DvPEscrowName); err != nil {
		t.Fatal(err)
	}
	if err := svc.EnsureEscrowAgentsAtStartup(ctx); err != nil {
		t.Fatalf("EnsureEscrowAgentsAtStartup with zero address: %v", err)
	}
	if _, err := svc.EnsureEscrowAgent(ctx, postToken.Address); err == nil {
		t.Fatal("EnsureEscrowAgent: expected error when DVP_ESCROW role has zero address")
	}
	// Pointing DVP_ESCROW to an EOA (no bytecode) fails on-chain verification cleanly.
	if _, err := env.DB.Exec(`UPDATE blk.contract_role SET address = $1 WHERE contract_name = $2`, tokens.otherAddr.Hex(), chainglobals.DvPEscrowName); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeployDvPEscrow(ctx, server.DeployDvPEscrowRequest{
		EurcAddress:        tokens.eurcAddr.Hex(),
		UsdcAddress:        tokens.usdcAddr.Hex(),
		FeeTreasuryAddress: tokens.treasuryAddr.Hex(),
	}); err == nil {
		t.Fatal("DeployDvPEscrow: expected error when DVP_ESCROW points to an EOA")
	}
	if _, err := env.DB.Exec(`UPDATE blk.contract_role SET address = $1 WHERE contract_name = $2`, escrowDetails.Address, chainglobals.DvPEscrowName); err != nil {
		t.Fatal(err)
	}

	canceledCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()
	if _, err := svc.EnsureEscrowAgent(canceledCtx, postToken.Address); err == nil {
		t.Fatal("EnsureEscrowAgent: expected error on canceled context")
	}
	if err := svc.EnsureEscrowAgentsAtStartup(canceledCtx); err == nil {
		t.Fatal("EnsureEscrowAgentsAtStartup: expected error on canceled context")
	}
	if _, err := svc.DeployDvPEscrow(canceledCtx, server.DeployDvPEscrowRequest{
		EurcAddress:        tokens.eurcAddr.Hex(),
		UsdcAddress:        tokens.usdcAddr.Hex(),
		FeeTreasuryAddress: tokens.treasuryAddr.Hex(),
	}); err == nil {
		t.Fatal("DeployDvPEscrow: expected error on canceled context")
	}

	gotBySalt, err := svc.GetTokenBySalt(ctx, "re-post-escrow", true)
	if err != nil || gotBySalt == nil || gotBySalt.Address != postToken.Address {
		t.Fatalf("GetTokenBySalt: got (%+v, %v), want %s", gotBySalt, err, postToken.Address)
	}
	if err := svc.ValidateBurnInput(ctx, tokens.otherAddr.Hex(), tokens.treasuryAddr.Hex(), 1); !errors.Is(err, ErrInvalidBurnInput) {
		t.Fatalf("ValidateBurnInput unknown token = %v, want ErrInvalidBurnInput", err)
	}
	if err := svc.ValidateBurnInput(ctx, postToken.Address, "not-an-address", 1); !errors.Is(err, ErrInvalidBurnInput) {
		t.Fatalf("ValidateBurnInput invalid holder = %v, want ErrInvalidBurnInput", err)
	}
	if err := svc.ValidateBurnInput(ctx, postToken.Address, tokens.treasuryAddr.Hex(), 1); err != nil {
		t.Fatalf("ValidateBurnInput valid = %v, want nil", err)
	}
}
