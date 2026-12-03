package services

import (
	"errors"
	"strings"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
)

func strPtr(s string) *string { return &s }

func TestValidateDeployDvPEscrowInput(t *testing.T) {
	const (
		validEURC     = "0x808456652fdb597867f38412077A9182bf77359F"
		validUSDC     = "0x036CbD53842c5426634e7929541eC2318f3dCF7e"
		validTreasury = "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
		validOwner    = "0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"
		zeroAddr      = "0x0000000000000000000000000000000000000000"
	)

	base := func() server.DeployDvPEscrowRequest {
		return server.DeployDvPEscrowRequest{
			EurcAddress:        validEURC,
			UsdcAddress:        validUSDC,
			FeeTreasuryAddress: validTreasury,
		}
	}

	t.Run("accepts valid payload without ownerAddress", func(t *testing.T) {
		if err := ValidateDeployDvPEscrowInput(base()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("accepts valid payload with empty ownerAddress", func(t *testing.T) {
		req := base()
		req.OwnerAddress = strPtr("")
		if err := ValidateDeployDvPEscrowInput(req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("accepts valid payload with non-zero ownerAddress", func(t *testing.T) {
		req := base()
		req.OwnerAddress = strPtr(validOwner)
		if err := ValidateDeployDvPEscrowInput(req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	rejectCases := []struct {
		name   string
		mutate func(*server.DeployDvPEscrowRequest)
	}{
		{
			name:   "missing eurcAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.EurcAddress = "" },
		},
		{
			name:   "short eurcAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.EurcAddress = "0x123" },
		},
		{
			name:   "zero eurcAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.EurcAddress = zeroAddr },
		},
		{
			name:   "missing usdcAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.UsdcAddress = "" },
		},
		{
			name:   "zero usdcAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.UsdcAddress = zeroAddr },
		},
		{
			name:   "missing feeTreasuryAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.FeeTreasuryAddress = "" },
		},
		{
			name:   "zero feeTreasuryAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.FeeTreasuryAddress = zeroAddr },
		},
		{
			name: "identical eurcAddress and usdcAddress ignoring case",
			mutate: func(r *server.DeployDvPEscrowRequest) {
				r.EurcAddress = strings.ToLower(validEURC)
				r.UsdcAddress = validEURC
			},
		},
		{
			name:   "invalid ownerAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.OwnerAddress = strPtr("abc") },
		},
		{
			name:   "zero ownerAddress",
			mutate: func(r *server.DeployDvPEscrowRequest) { r.OwnerAddress = strPtr(zeroAddr) },
		},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			req := base()
			tc.mutate(&req)
			err := ValidateDeployDvPEscrowInput(req)
			if !errors.Is(err, ErrInvalidDvPEscrowInput) {
				t.Fatalf("ValidateDeployDvPEscrowInput(%+v) = %v, want wrapping ErrInvalidDvPEscrowInput", req, err)
			}
		})
	}
}

func TestEnsureEscrowAgentValidation(t *testing.T) {
	svc := NewService()

	if _, err := svc.EnsureEscrowAgent(t.Context(), "not-an-address"); err == nil {
		t.Fatal("expected error for malformed token address")
	}
	if _, err := svc.EnsureEscrowAgent(t.Context(), "0x0000000000000000000000000000000000000000"); err == nil {
		t.Fatal("expected error for zero token address")
	}
}
