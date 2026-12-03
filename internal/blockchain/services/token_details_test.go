package services

import (
	"math/big"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/ethereum/go-ethereum/common"
)

func TestBuildTokenDetails(t *testing.T) {
	owner := common.HexToAddress("0xAbC0000000000000000000000000000000000001")
	escrow := common.HexToAddress("0xAbC0000000000000000000000000000000000004")
	irs := common.HexToAddress("0xAbC0000000000000000000000000000000000002")
	module := common.HexToAddress("0xAbC0000000000000000000000000000000000003")

	td := buildTokenDetails(owner, common.Address{}, "MyToken", "MTK", 6, irs, []common.Address{module}, nil)

	// ERC-3643 conformance: the token ONCHAINID must be the zero address so the
	// TREX factory creates it via the IdFactory (never an EOA).
	if td.ONCHAINID != (common.Address{}) {
		t.Errorf("ONCHAINID must be zero, got %s", td.ONCHAINID.Hex())
	}
	if td.Owner != owner {
		t.Errorf("owner mismatch: got %s", td.Owner.Hex())
	}
	// The shared IRS must be passed through so the investor whitelist is shared.
	if td.Irs != irs {
		t.Errorf("irs must be passed through, got %s", td.Irs.Hex())
	}
	if td.Decimals != 6 {
		t.Errorf("decimals: want 6, got %d", td.Decimals)
	}
	if td.Name != "MyToken" || td.Symbol != "MTK" {
		t.Errorf("name/symbol mismatch: %q / %q", td.Name, td.Symbol)
	}
	if len(td.IrAgents) != 1 || td.IrAgents[0] != owner {
		t.Errorf("irAgents should be [owner]")
	}
	if len(td.TokenAgents) != 1 || td.TokenAgents[0] != owner {
		t.Errorf("tokenAgents should be [owner] when escrow is unset")
	}
	if len(td.ComplianceModules) != 1 || td.ComplianceModules[0] != module {
		t.Errorf("compliance modules mismatch")
	}

	tdWithEscrow := buildTokenDetails(owner, escrow, "MyToken", "MTK", 6, irs, []common.Address{module}, nil)
	if len(tdWithEscrow.TokenAgents) != 2 || tdWithEscrow.TokenAgents[0] != owner || tdWithEscrow.TokenAgents[1] != escrow {
		t.Errorf("tokenAgents should be [owner, escrow], got %v", tdWithEscrow.TokenAgents)
	}

	tdSameAsOwner := buildTokenDetails(owner, owner, "MyToken", "MTK", 6, irs, []common.Address{module}, nil)
	if len(tdSameAsOwner.TokenAgents) != 1 || tdSameAsOwner.TokenAgents[0] != owner {
		t.Errorf("tokenAgents should not duplicate owner, got %v", tdSameAsOwner.TokenAgents)
	}
}

func TestDefineClaimSuiteDetails(t *testing.T) {
	issuer := common.HexToAddress("0xAbC0000000000000000000000000000000000009")
	cd := defineClaimSuiteDetails(issuer)

	if len(cd.ClaimTopics) != 1 || cd.ClaimTopics[0].Cmp(big.NewInt(7)) != 0 {
		t.Errorf("expected a single claim topic 7 (KYC)")
	}
	if len(cd.Issuers) != 1 || cd.Issuers[0] != issuer {
		t.Errorf("expected the shared claim issuer as trusted issuer")
	}
	if len(cd.IssuerClaims) != 1 || len(cd.IssuerClaims[0]) != 1 || cd.IssuerClaims[0][0].Cmp(big.NewInt(7)) != 0 {
		t.Errorf("issuerClaims must map the issuer to topic 7")
	}
}

func TestDefineAuthorityVersion(t *testing.T) {
	v := defineAuthorityVersion()
	if v.Major != 1 || v.Minor != 0 || v.Patch != 0 {
		t.Errorf("want version 1.0.0, got %d.%d.%d", v.Major, v.Minor, v.Patch)
	}
}

func TestCreateTokenWithSaltValidationAndEscrowGuards(t *testing.T) {
	svc := NewService()
	ctx := t.Context()

	validReq := func() struct {
		name      string
		symbol    string
		decimals  int
		total     string
		maxShares string
	} {
		return struct {
			name      string
			symbol    string
			decimals  int
			total     string
			maxShares string
		}{
			name:      "Tooken Villa Belair",
			symbol:    "TVB",
			decimals:  18,
			total:     "1000",
			maxShares: "200",
		}
	}

	cases := []struct {
		label  string
		mutate func(r *struct {
			name      string
			symbol    string
			decimals  int
			total     string
			maxShares string
		})
		salt string
	}{
		{label: "negative decimals", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.decimals = -1
		}, salt: "re-1"},
		{label: "decimals above 18", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.decimals = 19
		}, salt: "re-1"},
		{label: "invalid totalShares", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.total = "abc"
		}, salt: "re-1"},
		{label: "invalid maxSharesPerInvestor", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.maxShares = "0"
		}, salt: "re-1"},
		{label: "maxSharesPerInvestor exceeds totalShares", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.maxShares = "2000"
		}, salt: "re-1"},
		{label: "empty salt", mutate: func(_ *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
		}, salt: ""},
		{label: "empty token name", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.name = ""
		}, salt: "re-1"},
		{label: "token name above 100 runes", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.name = "éééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééé1"
		}, salt: "re-1"},
		{label: "empty token symbol", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.symbol = ""
		}, salt: "re-1"},
		{label: "token symbol above 50 runes", mutate: func(r *struct {
			name, symbol     string
			decimals         int
			total, maxShares string
		}) {
			r.symbol = "ABCDEFGHIJKLMNOPQRSTUVWXYZABCDEFGHIJKLMNOPQRSTUVWXY"
		}, salt: "re-1"},
	}

	for _, tc := range cases {
		v := validReq()
		tc.mutate(&v)
		req := server.CreateTokenRequest{
			TokenName:            v.name,
			Symbol:               v.symbol,
			NbDecimal:            v.decimals,
			TotalShares:          v.total,
			MaxSharesPerInvestor: v.maxShares,
		}
		if _, _, err := svc.CreateTokenWithSalt(ctx, req, tc.salt); err == nil {
			t.Fatalf("%s: expected validation error", tc.label)
		}
	}

	blankOwner := "   "
	validAddr := "0xAbC0000000000000000000000000000000000001"
	otherAddr := "0xAbC0000000000000000000000000000000000002"
	treasuryAddr := "0xAbC0000000000000000000000000000000000003"
	if err := ValidateDeployDvPEscrowInput(server.DeployDvPEscrowRequest{
		EurcAddress:        validAddr,
		UsdcAddress:        otherAddr,
		FeeTreasuryAddress: treasuryAddr,
		OwnerAddress:       &blankOwner,
	}); err == nil {
		t.Fatal("ValidateDeployDvPEscrowInput with blank OwnerAddress: expected error")
	}

	if _, err := svc.EnsureEscrowAgent(ctx, "not-an-address"); err == nil {
		t.Fatal("EnsureEscrowAgent: expected invalid address error")
	}
	if _, err := svc.EnsureEscrowAgent(ctx, "0x0000000000000000000000000000000000000000"); err == nil {
		t.Fatal("EnsureEscrowAgent: expected zero address error")
	}
}
