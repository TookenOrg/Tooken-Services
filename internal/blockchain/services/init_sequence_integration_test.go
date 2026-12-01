//go:build integration

// Coverage of the initialisation sequence, on a database that starts empty.
//
// This is the test that did not exist, and whose absence let three blocking defects
// live: deployed implementations that were never recorded, an identity factory whose
// address was returned and thrown away, and a suite deployment that waited for an
// event it had already let pass. None of them could be caught by a unit test, and the
// existing integration tests all started from a T-REX infrastructure built in Go
// rather than through the production routes.
//
// Everything here goes through the real services, in the order an operator calls
// them, and no row is ever seeded by hand. If a step needs a manual INSERT to pass,
// the environment is not installable — which was exactly the situation on 2026-09-18.
//
// 🔴 It also runs on an auto-mining node, on purpose: that is the configuration that
// made CreateToken time out, and the one the default Hardhat setup gives.
//
// Requires both a node and a database:
//
//	cd tools/hardhat && npx hardhat node
//	TEST_DATABASE_URL="postgres://…" go test -tags integration ./internal/blockchain/services/...
package services

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	chainglobals "github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/ethereum/go-ethereum/common"
	_ "github.com/lib/pq"
)

// The nine implementations DeployAllImplementations is expected to record, under the
// names the rest of the code looks them up by. Taken from globals so a rename cannot
// silently desynchronise the test from production.
func expectedImplementationNames() []string {
	return []string{
		chainglobals.ImplClaimsTopicRegistryName,
		chainglobals.ImplTrustedIssuerRegistryName,
		chainglobals.ImplIdentityRegistryStorageName,
		chainglobals.ImplIdentityRegistryName,
		chainglobals.ImplModularComplianceName,
		chainglobals.ImplTokenName,
		chainglobals.ImplIdentityName,
		chainglobals.ImplIdentityAuthorityName,
		chainglobals.ImplTrexAuthorityName,
	}
}

func TestInitSequenceIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Second)
	defer cancel()

	env := newBareChainDBEnv(ctx, t)
	svc := NewService()

	// The sub-tests below are a sequence, not a set: each one is the precondition of
	// the next, exactly like the six calls an operator makes. Running them in order on
	// a database that started empty *is* the assertion.

	// ---- step 1: the implementations ------------------------------------------

	t.Run("DeployAllImplementations records the nine implementations", func(t *testing.T) {
		deployed, err := svc.DeployAllImplementations(ctx)
		if err != nil {
			t.Fatalf("DeployAllImplementations: %v", err)
		}
		if len(deployed) != len(expectedImplementationNames()) {
			t.Fatalf("expected %d contracts in the response, got %d", len(expectedImplementationNames()), len(deployed))
		}

		var rows int
		if err := env.DB.QueryRow(`SELECT count(*) FROM blk.contract_implementation`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != len(expectedImplementationNames()) {
			t.Fatalf("blk.contract_implementation must hold %d rows, found %d",
				len(expectedImplementationNames()), rows)
		}
	})

	t.Run("each implementation is readable under the name production uses", func(t *testing.T) {
		// Counting rows is not enough: a name typed by hand instead of taken from
		// globals fills the table just as well, and only shows up two calls later.
		for _, name := range expectedImplementationNames() {
			contract, err := database.GetImplementationContractByName(ctx, name)
			if err != nil {
				t.Fatalf("%s must be readable by name: %v", name, err)
			}
			if !common.IsHexAddress(contract.Address) || contract.Address == (common.Address{}).Hex() {
				t.Fatalf("%s recorded an unusable address: %q", name, contract.Address)
			}
		}
	})

	// ---- step 2: the identity factory -----------------------------------------

	var identityFactoryAddress string

	t.Run("DeployIdentityFactory records the role", func(t *testing.T) {
		details, err := svc.DeployIdentityFactory(ctx)
		if err != nil {
			t.Fatalf("DeployIdentityFactory: %v", err)
		}
		identityFactoryAddress = details.Address

		role, err := database.GetContractRoleByName(ctx, chainglobals.IdentityFactoryName)
		if err != nil {
			t.Fatalf("the identity factory must be recorded as a contract role: %v", err)
		}
		if !strings.EqualFold(role.Address, details.Address) {
			t.Fatalf("the recorded address %q must be the one returned %q", role.Address, details.Address)
		}
	})

	t.Run("DeployIdentityFactory replayed answers the same address without redeploying", func(t *testing.T) {
		// blk.contract_role is UNIQUE on contract_name: a second deployment would
		// either violate the constraint or silently orphan the first factory — which
		// is the contract every investor ONCHAINID is created by.
		details, err := svc.DeployIdentityFactory(ctx)
		if err != nil {
			t.Fatalf("a replayed init route must not fail: %v", err)
		}
		if !strings.EqualFold(details.Address, identityFactoryAddress) {
			t.Fatalf("a replay must answer the existing factory %q, got %q", identityFactoryAddress, details.Address)
		}

		var rows int
		if err := env.DB.QueryRow(
			`SELECT count(*) FROM blk.contract_role WHERE contract_name = $1`,
			chainglobals.IdentityFactoryName).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != 1 {
			t.Fatalf("exactly one identity factory must be recorded, found %d", rows)
		}
	})

	// ---- step 3: the authority ------------------------------------------------

	t.Run("ConfigureAuthority succeeds with no manual seeding", func(t *testing.T) {
		// 🔴 This is the step that stopped the installation on 2026-09-18: it reads
		// every implementation by name, and the table was empty.
		result, err := svc.ConfigureAuthority(ctx)
		if err != nil {
			t.Fatalf("ConfigureAuthority: %v", err)
		}
		if result.TransactionHash == "" {
			t.Fatal("ConfigureAuthority must report the transaction it sent")
		}
	})

	// ---- step 4: the TREX factory ---------------------------------------------

	t.Run("DeployAndInitTrexFactory succeeds and records the role", func(t *testing.T) {
		// 🔴 The second stop: it looks the identity factory up in blk.contract_role.
		if err := svc.DeployAndInitTrexFactory(ctx); err != nil {
			t.Fatalf("DeployAndInitTrexFactory: %v", err)
		}

		role, err := database.GetContractRoleByName(ctx, chainglobals.TrexFactoryName)
		if err != nil {
			t.Fatalf("the TREX factory must be recorded as a contract role: %v", err)
		}
		if !common.IsHexAddress(role.Address) {
			t.Fatalf("the TREX factory recorded an unusable address: %q", role.Address)
		}
	})

	// ---- step 5: the shared singletons ----------------------------------------

	t.Run("DeployTrexSuite records its three roles and traces its transaction", func(t *testing.T) {
		if _, err := svc.DeployTrexSuite(ctx); err != nil {
			t.Fatalf("DeployTrexSuite: %v", err)
		}

		// 🔴 SHARED_IRS used to be missing from this list. It is the anchor that keeps
		// a single KYC whitelist across every token, so it is the one role whose loss
		// would fragment the investor registry — and it was the only one unchecked.
		for _, name := range []string{
			chainglobals.ClaimIssuerName,
			chainglobals.TransferRestrictionModuleName,
			chainglobals.SharedIdentityRegistryStorageName,
		} {
			if _, err := database.GetContractRoleByName(ctx, name); err != nil {
				t.Fatalf("%s must be recorded as a contract role: %v", name, err)
			}
		}

		// 🔴 The audit trail, which this test used to ignore entirely: it asserted on
		// contract_role and never on eth_transaction. That blind spot let the heaviest
		// transaction of the whole sequence go untraced on Sepolia (3.87 M gas, 50
		// logs) without anything turning red — 17 rows recorded for 18 transactions.
		var traced int
		if err := env.DB.QueryRow(
			`SELECT count(*) FROM blk.eth_transaction WHERE tx_name = $1`,
			"DEPLOY_TREX_SUITE",
		).Scan(&traced); err != nil {
			t.Fatal(err)
		}
		if traced != 1 {
			t.Fatalf("blk.eth_transaction must hold exactly one DEPLOY_TREX_SUITE row at this point, found %d", traced)
		}

		var txHash string
		var blockNumber int64
		if err := env.DB.QueryRow(
			`SELECT tx_hash, block_number FROM blk.eth_transaction WHERE tx_name = $1`,
			"DEPLOY_TREX_SUITE",
		).Scan(&txHash, &blockNumber); err != nil {
			t.Fatalf("DEPLOY_TREX_SUITE must be traced in blk.eth_transaction: %v", err)
		}
		if blockNumber <= 0 {
			t.Fatalf("DEPLOY_TREX_SUITE recorded an unusable block number: %d", blockNumber)
		}

		// The role and the trace must name the same transaction. If they diverge, one
		// of the two was written from something other than the deployment itself —
		// which is how a plausible-looking row ends up pointing at nothing.
		var roleTxHash string
		if err := env.DB.QueryRow(
			`SELECT tx_hash FROM blk.contract_role WHERE contract_name = $1`,
			chainglobals.SharedIdentityRegistryStorageName,
		).Scan(&roleTxHash); err != nil {
			t.Fatal(err)
		}
		if !strings.EqualFold(txHash, roleTxHash) {
			t.Fatalf("SHARED_IRS points at %s while the traced transaction is %s", roleTxHash, txHash)
		}
	})

	// ---- step 6: the DvP escrow singleton -------------------------------------

	t.Run("DeployDvPEscrow records its four roles and traces its three transactions", func(t *testing.T) {
		tokens := newDvPDeployTestTokens(ctx, t)
		details, err := svc.DeployDvPEscrow(ctx, server.DeployDvPEscrowRequest{
			EurcAddress:        tokens.eurcAddr.Hex(),
			UsdcAddress:        tokens.usdcAddr.Hex(),
			FeeTreasuryAddress: tokens.treasuryAddr.Hex(),
		})
		if err != nil {
			t.Fatalf("DeployDvPEscrow: %v", err)
		}
		if !common.IsHexAddress(details.Address) || details.Address == (common.Address{}).Hex() {
			t.Fatalf("DeployDvPEscrow recorded an unusable address: %q", details.Address)
		}

		for _, name := range []string{
			chainglobals.DvPEscrowName,
			chainglobals.TookenTreasuryName,
			chainglobals.StablecoinEURCName,
			chainglobals.StablecoinUSDCName,
		} {
			if _, err := database.GetContractRoleByName(ctx, name); err != nil {
				t.Fatalf("%s must be recorded as a contract role: %v", name, err)
			}
		}

		for _, txName := range []string{
			chainglobals.DvPEscrowName,
			txNameAllowPaymentTokenEURC,
			txNameAllowPaymentTokenUSDC,
		} {
			var traced int
			if err := env.DB.QueryRow(
				`SELECT count(*) FROM blk.eth_transaction WHERE tx_name = $1`,
				txName,
			).Scan(&traced); err != nil {
				t.Fatal(err)
			}
			if traced != 1 {
				t.Fatalf("blk.eth_transaction must hold exactly one %s row, found %d", txName, traced)
			}
		}
	})

	// ---- step 7: a token, on an auto-mining node -------------------------------

	t.Run("CreateToken succeeds on an auto-mining node", func(t *testing.T) {
		// 🔴 The third stop, and the one that would have survived into production as an
		// intermittent failure. The previous implementation subscribed to a *future*
		// event after sending the transaction; on a node that mines immediately the
		// event was already gone, and the call waited two minutes for nothing.
		//
		// Nothing here slows the node down on purpose: the default Hardhat automine is
		// the configuration this test exists to cover.
		token, err := svc.CreateToken(ctx, server.CreateTokenRequest{
			TokenName: "Tooken Init Sequence",
			Symbol:    "TKIS",
			NbDecimal: 18,
			// The caps are part of every token.
			TotalShares:          "1000",
			MaxSharesPerInvestor: "100",
		})
		if err != nil {
			t.Fatalf("CreateToken: %v", err)
		}
		if !common.IsHexAddress(token.Address) {
			t.Fatalf("CreateToken must answer a token address, got %q", token.Address)
		}

		// And the whole point of the sequence: the platform can now onboard investors.
		if _, err := database.GetContractRoleByName(ctx, chainglobals.SharedIdentityRegistryStorageName); err != nil {
			t.Fatalf("the shared investor whitelist must be anchored: %v", err)
		}
	})

	t.Run("CreateToken refuses a salt already spent", func(t *testing.T) {
		// The spent-salt guard. It fired for real during the manual demo,
		// after the timeout above had left a suite on-chain with no row in blk.token.
		_, err := svc.CreateToken(ctx, server.CreateTokenRequest{
			TokenName: "Tooken Init Sequence",
			Symbol:    "TKIS",
			NbDecimal: 18,
			// The caps are part of every token.
			TotalShares:          "1000",
			MaxSharesPerInvestor: "100",
		})
		if err == nil {
			t.Fatal("deploying twice under the same salt must be refused")
		}
	})
}
