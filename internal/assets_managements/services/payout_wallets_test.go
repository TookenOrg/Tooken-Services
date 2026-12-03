//go:build integration

package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/ethereum/go-ethereum/common"
	"github.com/lib/pq"
)

type dbTokenDeployer struct {
	db       *sql.DB
	counter  int
	failErr  error
	onDeploy func()
	badID    int
}

func (d *dbTokenDeployer) CreateTokenWithSalt(ctx context.Context, req server.CreateTokenRequest, salt string) (int, server.TokenInfos, error) {
	if d.failErr != nil {
		return 0, server.TokenInfos{}, d.failErr
	}
	if d.onDeploy != nil {
		d.onDeploy()
	}
	if d.badID != 0 {
		return d.badID, server.TokenInfos{Id: d.badID, Symbol: req.Symbol, TokenName: req.TokenName}, nil
	}
	d.counter++
	addr := common.HexToAddress(fmt.Sprintf("0x%040x", 0xabc000+d.counter)).Hex()
	var id int
	err := d.db.QueryRowContext(ctx, `
		INSERT INTO blk.token (symbol, token_name, salt, address, nb_decimal)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id
	`, req.Symbol, req.TokenName, salt, addr, req.NbDecimal).Scan(&id)
	if err != nil {
		return 0, server.TokenInfos{}, err
	}
	return id, server.TokenInfos{
		Id:        id,
		Symbol:    req.Symbol,
		TokenName: req.TokenName,
		Salt:      &salt,
		Address:   addr,
		NbDecimal: int64(req.NbDecimal),
	}, nil
}

func (d *dbTokenDeployer) GetTokenBySalt(ctx context.Context, salt string, emptyResultAllowed bool) (*server.TokenInfos, error) {
	var info server.TokenInfos
	err := d.db.QueryRowContext(ctx, `
		SELECT id, symbol, token_name, salt, address, nb_decimal
		FROM blk.token
		WHERE salt = $1
	`, salt).Scan(&info.Id, &info.Symbol, &info.TokenName, &info.Salt, &info.Address, &info.NbDecimal)
	if err != nil {
		if emptyResultAllowed && errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &info, nil
}

func useScratchAssetsServiceDB(t *testing.T) (*sql.DB, *Service, *dbTokenDeployer) {
	t.Helper()
	prev := globals.DB
	db := testenv.ScratchDatabase(t, "tooken_it_assets_svc_db")
	globals.DB = db
	t.Cleanup(func() {
		globals.DB = prev
	})
	deployer := &dbTokenDeployer{db: db}
	return db, NewService(deployer), deployer
}

func buildPublishableAssetRequest(issuerID int, currency string, payoutWallet *string) server.RealEstateWriteRequest {
	return server.RealEstateWriteRequest{
		Title:        "Villa Belair",
		Description:  strPtr("Tokenized luxury residence in Luxembourg"),
		Imageurl:     strPtr("https://cdn.example.com/belair.jpg"),
		EstateTypeId: 1,
		IssuerId:     issuerID,
		Address: server.RealEstateAddress{
			Street:      "14 Rue des Aubepines",
			PostalCode:  "1145",
			City:        "Luxembourg",
			CountryCode: "lu",
			Latitude:    strPtr("49.6116"),
			Longitude:   strPtr("6.1319"),
		},
		Specification: &server.RealEstateSpecificationInput{
			SurfaceArea:    strPtr("185.00"),
			BedroomNumber:  intPtr(3),
			BathroomNumber: intPtr(2),
			BuildYear:      intPtr(2019),
			EnergyClass:    strPtr("b"),
			GesClass:       strPtr("a"),
		},
		Configuration: &server.RealEstateConfigurationInput{
			TotalShares:            "1000",
			MaxSharesPerInvestor:   strPtr("200"),
			PricePerShare:          "150.00",
			CurrencyCode:           currency,
			Yield:                  strPtr("5.25"),
			PaymentFrequency:       4,
			PaymentFrequencyTypeId: 1,
			MinInvestment:          strPtr("150.00"),
			MaxInvestment:          strPtr("30000.00"),
			EntryFeeRate:           strPtr("1.00"),
			MgmtFeeRate:            strPtr("0.50"),
			ExitFeeRate:            strPtr("0.50"),
			CompartmentRef:         strPtr("COMP-BELAIR-12"),
			PayoutWalletAddress:    payoutWallet,
		},
		Media: &[]server.RealEstateMediaInput{
			{
				Url:       "https://cdn.example.com/belair-cover.jpg",
				AltText:   strPtr("Front view"),
				MediaType: strPtr("image"),
				Position:  intPtr(0),
				IsCover:   boolPtr(true),
			},
		},
	}
}

func TestIssuerServiceLifecycleAndWalletValidation(t *testing.T) {
	_, svc, _ := useScratchAssetsServiceDB(t)
	ctx := context.Background()

	const (
		rawLowerWallet = "  0x70997970c51812dc3a010c7d01b50e0d17dc79c8  "
		wantChecksumA  = "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
		wantChecksumB  = "0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"
		zeroAddr       = "0x0000000000000000000000000000000000000000"
	)

	// 1. Validation rejections (400 ErrInvalidIssuer).
	invalidPayloads := []struct {
		name string
		req  server.IssuerWriteRequest
	}{
		{
			name: "malformed wallet_address",
			req: server.IssuerWriteRequest{
				Name:          "Bad Wallet Co",
				LegalForm:     "SARL",
				CountryCode:   "LU",
				WalletAddress: strPtr("not-a-hex-address"),
			},
		},
		{
			name: "zero wallet_address",
			req: server.IssuerWriteRequest{
				Name:          "Zero Wallet Co",
				LegalForm:     "SARL",
				CountryCode:   "LU",
				WalletAddress: strPtr(zeroAddr),
			},
		},
		{
			name: "invalid country_code",
			req: server.IssuerWriteRequest{
				Name:        "Bad Country Co",
				LegalForm:   "SARL",
				CountryCode: "LUX",
			},
		},
		{
			name: "invalid lei_code",
			req: server.IssuerWriteRequest{
				Name:        "Bad LEI Co",
				LegalForm:   "SARL",
				CountryCode: "LU",
				LeiCode:     strPtr("SHORTLEI"),
			},
		},
		{
			name: "unknown status_id",
			req: server.IssuerWriteRequest{
				Name:        "Bad Status Co",
				LegalForm:   "SARL",
				CountryCode: "LU",
				StatusId:    intPtr(99),
			},
		},
		{
			name: "dissolved on creation",
			req: server.IssuerWriteRequest{
				Name:        "Born Dissolved",
				LegalForm:   "SARL",
				CountryCode: "LU",
				StatusId:    intPtr(database.IssuerStatusDissolved),
			},
		},
	}

	for _, tc := range invalidPayloads {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := svc.CreateIssuer(ctx, tc.req); !errors.Is(err, ErrInvalidIssuer) {
				t.Fatalf("CreateIssuer(%s) = %v, want ErrInvalidIssuer", tc.name, err)
			}
		})
	}

	// Active issuer without registration_number is rejected at creation as ErrInvalidIssuer (400).
	if _, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:        "Unregistered Active",
		LegalForm:   "SARL",
		CountryCode: "LU",
		StatusId:    intPtr(database.IssuerStatusActive),
	}); !errors.Is(err, ErrInvalidIssuer) {
		t.Fatalf("expected ErrInvalidIssuer for active issuer without registration_number, got %v", err)
	}

	// 2. Create issuer with lowercase wallet_address -> stored and returned as EIP-55 checksum.
	activeStatus := database.IssuerStatusActive
	created, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:               "Tooken Compartiment Alpha",
		LegalForm:          "SARL",
		RegistrationNumber: strPtr("RCS-B200100"),
		CountryCode:        "lu",
		LeiCode:            strPtr("5493001kjtiigc8y1r12"),
		WalletAddress:      strPtr(rawLowerWallet),
		StatusId:           &activeStatus,
	})
	if err != nil {
		t.Fatalf("CreateIssuer(valid) failed: %v", err)
	}
	if created.WalletAddress == nil || *created.WalletAddress != wantChecksumA {
		t.Fatalf("WalletAddress = %v, want %q", created.WalletAddress, wantChecksumA)
	}
	if created.CountryCode != "LU" {
		t.Fatalf("CountryCode = %q, want LU", created.CountryCode)
	}

	// Duplicate registration_number and duplicate lei_code return ErrIssuerConflict (409).
	if _, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:               "Dup Reg Vehicle",
		LegalForm:          "SA",
		RegistrationNumber: strPtr("RCS-B200100"),
		CountryCode:        "LU",
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("expected ErrIssuerConflict on duplicate registration_number, got %v", err)
	}
	if _, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:               "Dup LEI Vehicle",
		LegalForm:          "SA",
		RegistrationNumber: strPtr("RCS-B200999"),
		CountryCode:        "LU",
		LeiCode:            strPtr("5493001KJTIIGC8Y1R12"),
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("expected ErrIssuerConflict on duplicate lei_code, got %v", err)
	}

	// 3. Create draft issuer without wallet_address, list both, get by ID, and check 404.
	draft, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:        "Tooken Draft Vehicle",
		LegalForm:   "SAS",
		CountryCode: "FR",
		StatusId:    intPtr(database.IssuerStatusDraft),
	})
	if err != nil {
		t.Fatalf("CreateIssuer(draft) failed: %v", err)
	}
	if draft.WalletAddress != nil {
		t.Fatalf("expected nil WalletAddress on draft issuer, got %v", draft.WalletAddress)
	}

	if _, err := svc.GetIssuerById(ctx, 999999); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("GetIssuerById(missing) = %v, want ErrIssuerNotFound", err)
	}
	got, err := svc.GetIssuerById(ctx, created.Id)
	if err != nil || got.WalletAddress == nil || *got.WalletAddress != wantChecksumA {
		t.Fatalf("GetIssuerById = (%+v, %v), want wallet %s", got, err, wantChecksumA)
	}
	list, err := svc.GetIssuers(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("GetIssuers len=%d err=%v, want 2", len(list), err)
	}

	// 4. PatchIssuer: reject invalid wallet, rotate wallet, clear wallet with "", and guard registration_number.
	if _, err := svc.PatchIssuer(ctx, 999999, server.IssuerPatchRequest{}); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("PatchIssuer(missing) = %v, want ErrIssuerNotFound", err)
	}
	if _, err := svc.PatchIssuer(ctx, created.Id, server.IssuerPatchRequest{
		WalletAddress: strPtr("0x123"),
	}); !errors.Is(err, ErrInvalidIssuer) {
		t.Fatalf("PatchIssuer(invalid wallet) = %v, want ErrInvalidIssuer", err)
	}
	if _, err := svc.PatchIssuer(ctx, created.Id, server.IssuerPatchRequest{
		RegistrationNumber: strPtr(""),
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("PatchIssuer(strip registration_number on active) = %v, want ErrIssuerConflict", err)
	}

	rotated, err := svc.PatchIssuer(ctx, created.Id, server.IssuerPatchRequest{
		WalletAddress: strPtr(strings.ToLower(wantChecksumB)),
	})
	if err != nil || rotated.WalletAddress == nil || *rotated.WalletAddress != wantChecksumB {
		t.Fatalf("PatchIssuer(rotate wallet) = (%+v, %v), want %s", rotated, err, wantChecksumB)
	}

	cleared, err := svc.PatchIssuer(ctx, created.Id, server.IssuerPatchRequest{
		WalletAddress: strPtr("   "),
	})
	if err != nil || cleared.WalletAddress != nil {
		t.Fatalf("PatchIssuer(clear wallet) = (%+v, %v), want nil WalletAddress", cleared, err)
	}

	// Activate draft fails without registration_number, succeeds once supplied.
	if _, err := svc.PatchIssuer(ctx, draft.Id, server.IssuerPatchRequest{
		StatusId: &activeStatus,
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("PatchIssuer(activate without reg) = %v, want ErrIssuerConflict", err)
	}
	if _, err := svc.PatchIssuer(ctx, draft.Id, server.IssuerPatchRequest{
		RegistrationNumber: strPtr("RCS-PARIS-9001"),
		StatusId:           &activeStatus,
	}); err != nil {
		t.Fatalf("PatchIssuer(activate with reg) failed: %v", err)
	}

	// 5. DeleteIssuer: dissolves unattached issuer, second call is idempotent, subsequent patch is 409.
	if err := svc.DeleteIssuer(ctx, 999999); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("DeleteIssuer(missing) = %v, want ErrIssuerNotFound", err)
	}
	if err := svc.DeleteIssuer(ctx, draft.Id); err != nil {
		t.Fatalf("DeleteIssuer(draft) failed: %v", err)
	}
	if err := svc.DeleteIssuer(ctx, draft.Id); err != nil {
		t.Fatalf("DeleteIssuer(idempotent second call) = %v, want nil", err)
	}
	if _, err := svc.PatchIssuer(ctx, draft.Id, server.IssuerPatchRequest{
		Name: strPtr("Cannot Rename Dissolved"),
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("PatchIssuer(dissolved) = %v, want ErrIssuerConflict", err)
	}

	// Direct race-refusal explanation helpers.
	if err := explainIssuerWriteRefusal(ctx, 999999, database.IssuerWriteDTO{}); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("explainIssuerWriteRefusal(missing) = %v, want ErrIssuerNotFound", err)
	}
	if err := explainIssuerDissolutionRefusal(ctx, draft.Id); err != nil {
		t.Fatalf("explainIssuerDissolutionRefusal(already dissolved) = %v, want nil", err)
	}
	if err := explainIssuerDissolutionRefusal(ctx, 999999); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("explainIssuerDissolutionRefusal(missing) = %v, want ErrIssuerNotFound", err)
	}
}

func TestPayoutWalletResolutionAndFundraisingTransitions(t *testing.T) {
	_, svc, deployer := useScratchAssetsServiceDB(t)
	ctx := context.Background()

	const (
		issuerWalletHex = "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
		assetWalletHex  = "0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"
		zeroAddr        = "0x0000000000000000000000000000000000000000"
	)

	activeStatus := database.IssuerStatusActive
	suspendedStatus := database.IssuerStatusSuspended

	// Issuer WITHOUT default wallet_address.
	noWalletIssuer, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:               "No Wallet Vehicle",
		LegalForm:          "SARL",
		RegistrationNumber: strPtr("RCS-NW-001"),
		CountryCode:        "LU",
		StatusId:           &activeStatus,
	})
	if err != nil {
		t.Fatalf("CreateIssuer(noWalletIssuer) failed: %v", err)
	}

	// Issuer WITH default wallet_address.
	walletIssuer, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:               "Funded Wallet Vehicle",
		LegalForm:          "SARL",
		RegistrationNumber: strPtr("RCS-FW-002"),
		CountryCode:        "LU",
		WalletAddress:      strPtr(strings.ToLower(issuerWalletHex)),
		StatusId:           &activeStatus,
	})
	if err != nil {
		t.Fatalf("CreateIssuer(walletIssuer) failed: %v", err)
	}

	// 1. CreateRealEstate rejects invalid or zero payout_wallet_address with ErrInvalidRealEstate (400).
	badReq := buildPublishableAssetRequest(noWalletIssuer.Id, "EUR", strPtr("invalid-wallet"))
	if _, err := svc.CreateRealEstate(ctx, badReq); !errors.Is(err, ErrInvalidRealEstate) {
		t.Fatalf("CreateRealEstate(invalid payout wallet) = %v, want ErrInvalidRealEstate", err)
	}
	zeroReq := buildPublishableAssetRequest(noWalletIssuer.Id, "EUR", strPtr(zeroAddr))
	if _, err := svc.CreateRealEstate(ctx, zeroReq); !errors.Is(err, ErrInvalidRealEstate) {
		t.Fatalf("CreateRealEstate(zero payout wallet) = %v, want ErrInvalidRealEstate", err)
	}

	// Non-existent FK on issuer_id translates to ErrInvalidRealEstate.
	missingIssuerReq := buildPublishableAssetRequest(999999, "EUR", nil)
	if _, err := svc.CreateRealEstate(ctx, missingIssuerReq); !errors.Is(err, ErrInvalidRealEstate) {
		t.Fatalf("CreateRealEstate(missing issuer FK) = %v, want ErrInvalidRealEstate", err)
	}

	// 2. Scenario A: Neither asset.payout_wallet_address nor issuer.wallet_address is set.
	// Publication succeeds, but transitioning to fundraising MUST be blocked!
	reqNoWallet := buildPublishableAssetRequest(noWalletIssuer.Id, "EUR", nil)
	reqNoWallet.Configuration.CompartmentRef = strPtr("COMP-NOWALLET-01")
	assetNoWallet, err := svc.CreateRealEstate(ctx, reqNoWallet)
	if err != nil {
		t.Fatalf("CreateRealEstate(assetNoWallet) failed: %v", err)
	}
	if assetNoWallet.Configuration.PayoutWalletAddress != nil || assetNoWallet.Configuration.EffectivePayoutWalletAddress != nil {
		t.Fatalf("expected nil payout and effective wallet, got %+v", assetNoWallet.Configuration)
	}

	// Duplicate compartment_ref returns ErrRealEstateConflict (409).
	if _, err := svc.CreateRealEstate(ctx, reqNoWallet); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("expected ErrRealEstateConflict on duplicate compartment_ref, got %v", err)
	}

	// Cannot open fundraising before publishing.
	if _, err := svc.OpenFundraisingRealEstate(ctx, assetNoWallet.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("OpenFundraisingRealEstate(draft) = %v, want ErrRealEstateConflict", err)
	}

	// Deployment failure keeps asset in draft.
	deployer.failErr = errors.New("simulated deployer outage")
	if _, err := svc.PublishRealEstate(ctx, assetNoWallet.Id); err == nil {
		t.Fatal("expected PublishRealEstate to propagate token deployment failure")
	}
	deployer.failErr = nil

	pubNoWallet, err := svc.PublishRealEstate(ctx, assetNoWallet.Id)
	if err != nil {
		t.Fatalf("PublishRealEstate(assetNoWallet) failed: %v", err)
	}
	if pubNoWallet.Status == nil || *pubNoWallet.Status != "published" {
		t.Fatalf("expected status published, got %v", pubNoWallet.Status)
	}
	// Idempotent second PublishRealEstate succeeds.
	if _, err := svc.PublishRealEstate(ctx, assetNoWallet.Id); err != nil {
		t.Fatalf("idempotent PublishRealEstate failed: %v", err)
	}

	// BLOCKED: OpenFundraisingRealEstate fails because neither asset nor issuer has a wallet!
	_, err = svc.OpenFundraisingRealEstate(ctx, assetNoWallet.Id)
	if !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("OpenFundraisingRealEstate(no wallet anywhere) = %v, want ErrRealEstateConflict", err)
	}
	var missingErr *MissingFieldsConflict
	if !errors.As(err, &missingErr) || len(missingErr.Fields) != 1 || missingErr.Fields[0] != "configuration.payout_wallet_address" {
		t.Fatalf("expected MissingFieldsConflict naming configuration.payout_wallet_address, got %T (%v)", err, err)
	}
	if _, err := svc.afterLostFundraisingRace(ctx, assetNoWallet.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("afterLostFundraisingRace(published without wallet) = %v, want ErrRealEstateConflict", err)
	}

	// Now patch asset-level payout_wallet_address (lowercase -> normalized EIP-55) -> fundraising SUCCEEDS!
	patchedOverride, err := svc.PatchRealEstate(ctx, assetNoWallet.Id, server.RealEstatePatchRequest{
		Configuration: &server.RealEstateConfigurationPatch{
			PayoutWalletAddress: strPtr(strings.ToLower(assetWalletHex)),
		},
	})
	if err != nil {
		t.Fatalf("PatchRealEstate(set payout override) failed: %v", err)
	}
	if patchedOverride.Configuration.PayoutWalletAddress == nil || *patchedOverride.Configuration.PayoutWalletAddress != assetWalletHex {
		t.Fatalf("expected normalized PayoutWalletAddress=%s, got %v", assetWalletHex, patchedOverride.Configuration.PayoutWalletAddress)
	}
	if patchedOverride.Configuration.EffectivePayoutWalletAddress == nil || *patchedOverride.Configuration.EffectivePayoutWalletAddress != assetWalletHex {
		t.Fatalf("expected EffectivePayoutWalletAddress=%s, got %v", assetWalletHex, patchedOverride.Configuration.EffectivePayoutWalletAddress)
	}

	fundraisingA, err := svc.OpenFundraisingRealEstate(ctx, assetNoWallet.Id)
	if err != nil {
		t.Fatalf("OpenFundraisingRealEstate(with asset override) failed: %v", err)
	}
	if fundraisingA.Status == nil || *fundraisingA.Status != "fundraising" {
		t.Fatalf("expected fundraising status, got %v", fundraisingA.Status)
	}
	// Idempotent second OpenFundraisingRealEstate succeeds.
	if _, err := svc.OpenFundraisingRealEstate(ctx, assetNoWallet.Id); err != nil {
		t.Fatalf("idempotent OpenFundraisingRealEstate failed: %v", err)
	}

	// While in fundraising under noWalletIssuer, clearing asset.payout_wallet_address is refused!
	if _, err := svc.PatchRealEstate(ctx, assetNoWallet.Id, server.RealEstatePatchRequest{
		Configuration: &server.RealEstateConfigurationPatch{
			PayoutWalletAddress: strPtr(""),
		},
	}); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("expected ErrRealEstateConflict when stripping sole payout wallet in fundraising, got %v", err)
	}

	// Tokenized asset refuses title change, total_shares change, and deletion.
	if _, err := svc.PatchRealEstate(ctx, assetNoWallet.Id, server.RealEstatePatchRequest{
		Title: strPtr("Renamed After Tokenization"),
	}); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("expected ErrRealEstateConflict on tokenized title change, got %v", err)
	}
	if err := svc.DeleteRealEstate(ctx, assetNoWallet.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("expected ErrRealEstateConflict deleting tokenized asset, got %v", err)
	}

	// 3. Scenario B: Asset has NO payout_wallet_address, but issuer.wallet_address IS set (USD currency).
	// EffectivePayoutWalletAddress resolves to issuer.wallet_address and fundraising SUCCEEDS!
	reqIssuerFallback := buildPublishableAssetRequest(walletIssuer.Id, "usd", nil)
	reqIssuerFallback.Configuration.CompartmentRef = strPtr("COMP-ISSUERWALLET-02")
	assetFallback, err := svc.CreateRealEstate(ctx, reqIssuerFallback)
	if err != nil {
		t.Fatalf("CreateRealEstate(assetFallback USD) failed: %v", err)
	}
	if assetFallback.Configuration.CurrencyCode == nil || *assetFallback.Configuration.CurrencyCode != "USD" {
		t.Fatalf("expected CurrencyCode=USD, got %v", assetFallback.Configuration.CurrencyCode)
	}
	if assetFallback.Configuration.PayoutWalletAddress != nil {
		t.Fatalf("expected nil asset PayoutWalletAddress, got %v", assetFallback.Configuration.PayoutWalletAddress)
	}
	if assetFallback.Configuration.EffectivePayoutWalletAddress == nil || *assetFallback.Configuration.EffectivePayoutWalletAddress != issuerWalletHex {
		t.Fatalf("expected EffectivePayoutWalletAddress=%s from issuer, got %v", issuerWalletHex, assetFallback.Configuration.EffectivePayoutWalletAddress)
	}

	if _, err := svc.PublishRealEstate(ctx, assetFallback.Id); err != nil {
		t.Fatalf("PublishRealEstate(assetFallback) failed: %v", err)
	}
	fundraisingB, err := svc.OpenFundraisingRealEstate(ctx, assetFallback.Id)
	if err != nil {
		t.Fatalf("OpenFundraisingRealEstate(with issuer default wallet) failed: %v", err)
	}
	if fundraisingB.Status == nil || *fundraisingB.Status != "fundraising" {
		t.Fatalf("expected fundraising status, got %v", fundraisingB.Status)
	}

	// Clearing walletIssuer.wallet_address while assetFallback relies on it in fundraising is blocked!
	if _, err := svc.PatchIssuer(ctx, walletIssuer.Id, server.IssuerPatchRequest{
		WalletAddress: strPtr(""),
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("expected ErrIssuerConflict clearing issuer wallet relied upon by fundraising asset, got %v", err)
	}
	// Withdrawing walletIssuer while carrying published/fundraising asset is also blocked!
	if _, err := svc.PatchIssuer(ctx, walletIssuer.Id, server.IssuerPatchRequest{
		StatusId: &suspendedStatus,
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("expected ErrIssuerConflict suspending issuer with active asset, got %v", err)
	}
	// Dissolving walletIssuer while carrying assets is blocked!
	if err := svc.DeleteIssuer(ctx, walletIssuer.Id); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("expected ErrIssuerConflict dissolving issuer carrying assets, got %v", err)
	}

	// Once assetFallback sets its own override, clearing walletIssuer.wallet_address succeeds;
	// and when both are set, asset override wins in EffectivePayoutWalletAddress!
	withBoth, err := svc.PatchRealEstate(ctx, assetFallback.Id, server.RealEstatePatchRequest{
		Configuration: &server.RealEstateConfigurationPatch{
			PayoutWalletAddress: strPtr(assetWalletHex),
		},
	})
	if err != nil {
		t.Fatalf("PatchRealEstate(assetFallback override) failed: %v", err)
	}
	if *withBoth.Configuration.EffectivePayoutWalletAddress != assetWalletHex {
		t.Fatalf("expected asset override %s to take precedence over issuer wallet, got %s", assetWalletHex, *withBoth.Configuration.EffectivePayoutWalletAddress)
	}
	if _, err := svc.PatchIssuer(ctx, walletIssuer.Id, server.IssuerPatchRequest{
		WalletAddress: strPtr(""),
	}); err != nil {
		t.Fatalf("PatchIssuer(clear wallet after asset override set) failed: %v", err)
	}

	// 4. Catalogue reads (staff vs public address redaction) and draft deletion.
	publicView, err := svc.GetRealEstateById(ctx, assetFallback.Id, false)
	if err != nil {
		t.Fatalf("GetRealEstateById(public) failed: %v", err)
	}
	if publicView.Address != nil {
		t.Fatalf("public view leaked full street address: %+v", publicView.Address)
	}
	staffView, err := svc.GetRealEstateById(ctx, assetFallback.Id, true)
	if err != nil || staffView.Address == nil {
		t.Fatalf("staff view missing full street address: err=%v addr=%v", err, staffView.Address)
	}

	allPublic, err := svc.GetRealEstates(ctx, false)
	if err != nil || len(allPublic) != 2 {
		t.Fatalf("GetRealEstates(public) len=%d err=%v, want 2", len(allPublic), err)
	}
	byIDsEmpty, err := svc.GetRealEstatesByIDs(ctx, nil, false)
	if err != nil || len(byIDsEmpty) != 0 {
		t.Fatalf("GetRealEstatesByIDs(empty) = (%+v, %v), want empty", byIDsEmpty, err)
	}
	byIDs, err := svc.GetRealEstatesByIDs(ctx, []int{assetNoWallet.Id, assetFallback.Id}, false)
	if err != nil || len(byIDs) != 2 {
		t.Fatalf("GetRealEstatesByIDs len=%d err=%v, want 2", len(byIDs), err)
	}

	// Draft creation, incomplete publication refusal, and soft-deletion.
	draftOnly, err := svc.CreateRealEstate(ctx, server.RealEstateWriteRequest{
		Title:        "Incomplete Draft",
		EstateTypeId: 1,
		IssuerId:     walletIssuer.Id,
		Address: server.RealEstateAddress{
			Street:      "1 Rue Test",
			PostalCode:  "75001",
			City:        "Paris",
			CountryCode: "FR",
		},
	})
	if err != nil {
		t.Fatalf("CreateRealEstate(incomplete draft) failed: %v", err)
	}
	if _, err := svc.PublishRealEstate(ctx, draftOnly.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("PublishRealEstate(incomplete) = %v, want ErrRealEstateConflict", err)
	}
	if err := svc.DeleteRealEstate(ctx, draftOnly.Id); err != nil {
		t.Fatalf("DeleteRealEstate(draft) failed: %v", err)
	}
	if err := svc.DeleteRealEstate(ctx, draftOnly.Id); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("DeleteRealEstate(already deleted) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.GetRealEstateById(ctx, 999999, true); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("GetRealEstateById(missing) = %v, want ErrRealEstateNotFound", err)
	}
}

func TestServicePublicationRaceGuardsAndErrorTranslators(t *testing.T) {
	_, svc, deployer := useScratchAssetsServiceDB(t)
	ctx := context.Background()

	issuerWallet := common.HexToAddress("0x7777777777777777777777777777777777777777").Hex()
	activeIssuer, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:               "Race Guard Active SPV",
		LegalForm:          "SAS",
		RegistrationNumber: strPtr("RCS-RACE-01"),
		CountryCode:        "FR",
		WalletAddress:      &issuerWallet,
	})
	if err != nil {
		t.Fatalf("CreateIssuer(active) failed: %v", err)
	}

	draftIssuer, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:        "Race Guard Draft SPV",
		LegalForm:   "SAS",
		CountryCode: "FR",
		StatusId:    intPtr(database.IssuerStatusDraft),
	})
	if err != nil {
		t.Fatalf("CreateIssuer(draft) failed: %v", err)
	}

	dissolvedIssuer, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:        "Race Guard Dissolved SPV",
		LegalForm:   "SAS",
		CountryCode: "FR",
		StatusId:    intPtr(database.IssuerStatusDraft),
	})
	if err != nil {
		t.Fatalf("CreateIssuer(dissolved) failed: %v", err)
	}
	if err := svc.DeleteIssuer(ctx, dissolvedIssuer.Id); err != nil {
		t.Fatalf("DeleteIssuer failed: %v", err)
	}

	// 1. Direct refusal-explanation helpers for concurrent race paths on issuers.
	if err := explainIssuerWriteRefusal(ctx, 999999, database.IssuerWriteDTO{StatusId: database.IssuerStatusActive}); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("explainIssuerWriteRefusal(missing) = %v, want ErrIssuerNotFound", err)
	}
	if err := explainIssuerWriteRefusal(ctx, activeIssuer.Id, database.IssuerWriteDTO{StatusId: database.IssuerStatusActive}); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("explainIssuerWriteRefusal(no conflict) = %v, want ErrIssuerNotFound", err)
	}
	if err := explainIssuerDissolutionRefusal(ctx, 999999); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("explainIssuerDissolutionRefusal(missing) = %v, want ErrIssuerNotFound", err)
	}
	if err := explainIssuerDissolutionRefusal(ctx, dissolvedIssuer.Id); err != nil {
		t.Fatalf("explainIssuerDissolutionRefusal(already dissolved) = %v, want nil", err)
	}
	if err := explainIssuerDissolutionRefusal(ctx, activeIssuer.Id); !errors.Is(err, ErrIssuerNotFound) {
		t.Fatalf("explainIssuerDissolutionRefusal(active empty) = %v, want ErrIssuerNotFound", err)
	}

	// Create, publish, and open fundraising on an asset backed by activeIssuer.
	assetReq := buildPublishableAssetRequest(activeIssuer.Id, "EUR", nil)
	assetReq.Configuration.CompartmentRef = strPtr("COMP-RACE-01")
	asset, err := svc.CreateRealEstate(ctx, assetReq)
	if err != nil {
		t.Fatalf("CreateRealEstate failed: %v", err)
	}

	// Token deployer failure keeps asset in draft; dangling token FK and concurrent race are handled cleanly.
	deployer.failErr = errors.New("simulated chain rpc failure")
	if _, err := svc.PublishRealEstate(ctx, asset.Id); err == nil {
		t.Fatal("expected PublishRealEstate to propagate token deployment error")
	}
	deployer.failErr = nil

	deployer.badID = 999999
	if _, err := svc.PublishRealEstate(ctx, asset.Id); err == nil {
		t.Fatal("expected PublishRealEstate to fail when token FK does not exist")
	}
	deployer.badID = 0

	raceReq := buildPublishableAssetRequest(activeIssuer.Id, "EUR", nil)
	raceReq.Configuration.CompartmentRef = strPtr("COMP-RACE-CONC")
	raceAsset, err := svc.CreateRealEstate(ctx, raceReq)
	if err != nil {
		t.Fatalf("CreateRealEstate(raceAsset) failed: %v", err)
	}
	deployer.onDeploy = func() {
		_, _ = globals.DB.ExecContext(ctx, `UPDATE ass.real_estate SET status_id = $2, deleted_at = now() WHERE id = $1`, raceAsset.Id, database.StatusCancelled)
	}
	if _, err := svc.PublishRealEstate(ctx, raceAsset.Id); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("PublishRealEstate(concurrent delete during deploy) = %v, want ErrRealEstateNotFound", err)
	}
	deployer.onDeploy = nil

	// Cannot open fundraising while still in draft.
	if _, err := svc.OpenFundraisingRealEstate(ctx, asset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("OpenFundraisingRealEstate(draft) = %v, want ErrRealEstateConflict", err)
	}

	// Publish asset and inspect race helpers in published state.
	if _, err := svc.PublishRealEstate(ctx, asset.Id); err != nil {
		t.Fatalf("PublishRealEstate failed: %v", err)
	}
	if got, err := svc.afterLostPublishRace(ctx, asset.Id); err != nil || got.Id != asset.Id {
		t.Fatalf("afterLostPublishRace(published) = (%+v, %v)", got, err)
	}
	if _, err := svc.afterLostFundraisingRace(ctx, asset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("afterLostFundraisingRace(published) = %v, want ErrRealEstateConflict", err)
	}

	// Moving a published asset onto a draft or dissolved issuer is rejected.
	if _, err := svc.PatchRealEstate(ctx, asset.Id, server.RealEstatePatchRequest{
		IssuerId: &draftIssuer.Id,
	}); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("PatchRealEstate(move published to draft issuer) = %v, want ErrRealEstateConflict", err)
	}
	if _, err := svc.PatchRealEstate(ctx, asset.Id, server.RealEstatePatchRequest{
		IssuerId: &dissolvedIssuer.Id,
	}); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("PatchRealEstate(move to dissolved issuer) = %v, want ErrRealEstateConflict", err)
	}
	// Renaming a tokenized asset or deleting it is rejected.
	if _, err := svc.PatchRealEstate(ctx, asset.Id, server.RealEstatePatchRequest{
		Title: strPtr("Renamed After Tokenization"),
	}); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("PatchRealEstate(rename tokenized) = %v, want ErrRealEstateConflict", err)
	}
	if err := svc.DeleteRealEstate(ctx, asset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("DeleteRealEstate(tokenized) = %v, want ErrRealEstateConflict", err)
	}
	// Stripping a publication requirement (e.g. description) from a published asset is rejected.
	if _, err := svc.PatchRealEstate(ctx, asset.Id, server.RealEstatePatchRequest{
		Description: strPtr(""),
	}); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("PatchRealEstate(strip description on published) = %v, want ErrRealEstateConflict", err)
	}

	// Open fundraising + idempotent second call + race helper checks.
	if _, err := svc.OpenFundraisingRealEstate(ctx, asset.Id); err != nil {
		t.Fatalf("OpenFundraisingRealEstate failed: %v", err)
	}
	if again, err := svc.OpenFundraisingRealEstate(ctx, asset.Id); err != nil || again.Id != asset.Id {
		t.Fatalf("OpenFundraisingRealEstate(idempotent) = (%+v, %v)", again, err)
	}
	if _, err := svc.PublishRealEstate(ctx, asset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("PublishRealEstate(already fundraising) = %v, want ErrRealEstateConflict", err)
	}
	if _, err := svc.afterLostPublishRace(ctx, asset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("afterLostPublishRace(fundraising) = %v, want ErrRealEstateConflict", err)
	}
	if got, err := svc.afterLostFundraisingRace(ctx, asset.Id); err != nil || got.Id != asset.Id {
		t.Fatalf("afterLostFundraisingRace(fundraising) = (%+v, %v)", got, err)
	}

	// Issuer refusal helpers now report published and fundraising-without-override counts.
	if err := explainIssuerWriteRefusal(ctx, activeIssuer.Id, database.IssuerWriteDTO{
		StatusId: database.IssuerStatusSuspended,
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("explainIssuerWriteRefusal(published assets) = %v, want ErrIssuerConflict", err)
	}
	if err := explainIssuerWriteRefusal(ctx, activeIssuer.Id, database.IssuerWriteDTO{
		StatusId:      database.IssuerStatusActive,
		WalletAddress: nil,
	}); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("explainIssuerWriteRefusal(fundraising without override) = %v, want ErrIssuerConflict", err)
	}
	if err := explainIssuerDissolutionRefusal(ctx, activeIssuer.Id); !errors.Is(err, ErrIssuerConflict) {
		t.Fatalf("explainIssuerDissolutionRefusal(attached assets) = %v, want ErrIssuerConflict", err)
	}

	// Missing and soft-deleted asset branches across Patch, Publish, OpenFundraising, and race helpers.
	if _, err := svc.PatchRealEstate(ctx, 999999, server.RealEstatePatchRequest{}); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("PatchRealEstate(missing) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.PublishRealEstate(ctx, 999999); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("PublishRealEstate(missing) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.OpenFundraisingRealEstate(ctx, 999999); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("OpenFundraisingRealEstate(missing) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.afterLostPublishRace(ctx, 999999); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("afterLostPublishRace(missing) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.afterLostFundraisingRace(ctx, 999999); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("afterLostFundraisingRace(missing) = %v, want ErrRealEstateNotFound", err)
	}
	if err := svc.DeleteRealEstate(ctx, 999999); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("DeleteRealEstate(missing) = %v, want ErrRealEstateNotFound", err)
	}

	// Draft asset: full patch of all nested sections, draft under inactive issuer refusal, then soft-delete checks.
	draftReq := buildPublishableAssetRequest(draftIssuer.Id, "EUR", &issuerWallet)
	draftReq.Configuration.CompartmentRef = strPtr("COMP-DRAFT-PATCH-01")
	draftAsset, err := svc.CreateRealEstate(ctx, draftReq)
	if err != nil {
		t.Fatalf("CreateRealEstate(draftAsset) failed: %v", err)
	}
	if _, err := svc.PublishRealEstate(ctx, draftAsset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("PublishRealEstate(under draft issuer) = %v, want ErrRealEstateConflict", err)
	}
	if _, err := svc.afterLostPublishRace(ctx, draftAsset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("afterLostPublishRace(under draft issuer) = %v, want ErrRealEstateConflict", err)
	}

	estateType2 := 2
	bedrooms := 4
	bathrooms := 2
	buildYear := 2021
	freq := 4
	freqType := 1
	patchedDraft, err := svc.PatchRealEstate(ctx, draftAsset.Id, server.RealEstatePatchRequest{
		Title:        strPtr("Patched Residence"),
		Description:  strPtr("Updated description"),
		Imageurl:     strPtr("https://cdn.example.com/hero.jpg"),
		EstateTypeId: &estateType2,
		Address: &server.RealEstateAddressPatch{
			Street:           strPtr("99 Rue Neuve"),
			StreetComplement: strPtr("Bat B"),
			PostalCode:       strPtr("69002"),
			City:             strPtr("Lyon"),
			Region:           strPtr("ARA"),
			CountryCode:      strPtr("FR"),
			Latitude:         strPtr("45.7578"),
			Longitude:        strPtr("4.8320"),
		},
		Specification: &server.RealEstateSpecificationInput{
			SurfaceArea:    strPtr("140.5"),
			LotSize:        strPtr("300"),
			PoolSize:       strPtr("25"),
			TerraceSize:    strPtr("18"),
			BedroomNumber:  &bedrooms,
			BathroomNumber: &bathrooms,
			BuildYear:      &buildYear,
			EnergyClass:    strPtr("B"),
			GesClass:       strPtr("A"),
		},
		Configuration: &server.RealEstateConfigurationPatch{
			TotalShares:            strPtr("2000"),
			MaxSharesPerInvestor:   strPtr("500"),
			PricePerShare:          strPtr("75"),
			CurrencyCode:           strPtr("USD"),
			Yield:                  strPtr("6.0"),
			PaymentFrequency:       &freq,
			PaymentFrequencyTypeId: &freqType,
			MinInvestment:          strPtr("75"),
			MaxInvestment:          strPtr("37500"),
			EntryFeeRate:           strPtr("1.0"),
			MgmtFeeRate:            strPtr("0.5"),
			ExitFeeRate:            strPtr("0.5"),
		},
		Media: &[]server.RealEstateMediaInput{
			{Url: "https://cdn.example.com/1.jpg", MediaType: strPtr("image"), IsCover: boolPtr(true)},
		},
	})
	if err != nil || patchedDraft.Title == nil || *patchedDraft.Title != "Patched Residence" {
		t.Fatalf("PatchRealEstate(full nested sections) = (%+v, %v)", patchedDraft, err)
	}

	// Length boundary validation on title, description, and imageurl.
	if _, err := svc.PatchRealEstate(ctx, draftAsset.Id, server.RealEstatePatchRequest{
		Title: strPtr(strings.Repeat("T", 256)),
	}); !errors.Is(err, ErrInvalidRealEstate) {
		t.Fatalf("expected ErrInvalidRealEstate for overlong title, got %v", err)
	}
	if _, err := svc.PatchRealEstate(ctx, draftAsset.Id, server.RealEstatePatchRequest{
		Description: strPtr(strings.Repeat("D", 2001)),
	}); !errors.Is(err, ErrInvalidRealEstate) {
		t.Fatalf("expected ErrInvalidRealEstate for overlong description, got %v", err)
	}
	if _, err := svc.PatchRealEstate(ctx, draftAsset.Id, server.RealEstatePatchRequest{
		Imageurl: strPtr("https://example.com/" + strings.Repeat("u", 500)),
	}); !errors.Is(err, ErrInvalidRealEstate) {
		t.Fatalf("expected ErrInvalidRealEstate for overlong imageurl, got %v", err)
	}

	if err := svc.DeleteRealEstate(ctx, draftAsset.Id); err != nil {
		t.Fatalf("DeleteRealEstate(draftAsset) failed: %v", err)
	}
	if _, err := svc.PatchRealEstate(ctx, draftAsset.Id, server.RealEstatePatchRequest{Title: strPtr("Ghost")}); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("PatchRealEstate(deleted) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.PublishRealEstate(ctx, draftAsset.Id); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("PublishRealEstate(deleted) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.OpenFundraisingRealEstate(ctx, draftAsset.Id); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("OpenFundraisingRealEstate(deleted) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.afterLostPublishRace(ctx, draftAsset.Id); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("afterLostPublishRace(deleted) = %v, want ErrRealEstateNotFound", err)
	}
	if _, err := svc.afterLostFundraisingRace(ctx, draftAsset.Id); !errors.Is(err, ErrRealEstateNotFound) {
		t.Fatalf("afterLostFundraisingRace(deleted) = %v, want ErrRealEstateNotFound", err)
	}

	// Suspend a dedicated active issuer after publishing an asset, then verify OpenFundraisingRealEstate
	// blocks opening subscription under a non-active vehicle (after first unpublishing or direct DB state).
	tempIssuer, err := svc.CreateIssuer(ctx, server.IssuerWriteRequest{
		Name:               "Post-Publish Suspended SPV",
		LegalForm:          "SAS",
		RegistrationNumber: strPtr("RCS-POST-SUSP"),
		CountryCode:        "FR",
		WalletAddress:      &issuerWallet,
	})
	if err != nil {
		t.Fatalf("CreateIssuer(tempIssuer) failed: %v", err)
	}
	tempAssetReq := buildPublishableAssetRequest(tempIssuer.Id, "EUR", nil)
	tempAssetReq.Configuration.CompartmentRef = strPtr("COMP-POST-SUSP")
	tempAsset, err := svc.CreateRealEstate(ctx, tempAssetReq)
	if err != nil {
		t.Fatalf("CreateRealEstate(tempAsset) failed: %v", err)
	}
	if _, err := svc.PublishRealEstate(ctx, tempAsset.Id); err != nil {
		t.Fatalf("PublishRealEstate(tempAsset) failed: %v", err)
	}
	// Simulate legacy issuer withdrawal on a published asset and verify OpenFundraisingRealEstate refuses it.
	if _, err := globals.DB.ExecContext(ctx, `UPDATE ass.issuer SET status_id = $2 WHERE id = $1`, tempIssuer.Id, database.IssuerStatusSuspended); err != nil {
		t.Fatalf("set legacy suspended issuer: %v", err)
	}
	if _, err := svc.OpenFundraisingRealEstate(ctx, tempAsset.Id); !errors.Is(err, ErrRealEstateConflict) {
		t.Fatalf("OpenFundraisingRealEstate(suspended issuer) = %v, want ErrRealEstateConflict", err)
	}

	// Pure unit coverage for helper edge cases, canceled contexts, and PostgreSQL error translators.
	missingIssID := 999999
	if ok, err := issuerStandsBehind(ctx, nil); err != nil || !ok {
		t.Fatalf("issuerStandsBehind(nil) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := issuerStandsBehind(ctx, &missingIssID); err != nil || ok {
		t.Fatalf("issuerStandsBehind(missing) = (%v, %v), want (false, nil)", ok, err)
	}
	if err := checkIssuerAttachment(ctx, database.StatusDraft, database.RealEstateWriteDTO{}, database.RealEstateWriteDTO{IssuerId: &missingIssID}); err != nil {
		t.Fatalf("checkIssuerAttachment(missing FK) = %v, want nil", err)
	}
	if err := checkIssuerAttachment(ctx, database.StatusDraft, database.RealEstateWriteDTO{}, database.RealEstateWriteDTO{IssuerId: &activeIssuer.Id}); err != nil {
		t.Fatalf("checkIssuerAttachment(active issuer) = %v, want nil", err)
	}

	// checkFundraisingPayoutWallet with issuer fallback wallet vs missing issuer row.
	curWithPayout := database.RealEstateDTO{
		SharesConfig: &database.RealEstateSharesConfigDTO{PayoutWalletAddress: &issuerWallet},
	}
	if err := checkFundraisingPayoutWallet(ctx, database.StatusFundraising, curWithPayout, database.RealEstateWriteDTO{
		IssuerId: &activeIssuer.Id,
	}); err != nil {
		t.Fatalf("checkFundraisingPayoutWallet(issuer fallback wallet) = %v, want nil", err)
	}
	if err := checkFundraisingPayoutWallet(ctx, database.StatusFundraising, curWithPayout, database.RealEstateWriteDTO{
		IssuerId: &missingIssID,
	}); err != nil {
		t.Fatalf("checkFundraisingPayoutWallet(missing issuer) = %v, want nil", err)
	}

	missingReqs := publicationRequirements(database.RealEstateWriteDTO{})
	if len(missingReqs) < 9 {
		t.Fatalf("expected all missing fields when SharesConfig is nil, got %v", missingReqs)
	}
	emptyCfgReqs := publicationRequirements(database.RealEstateWriteDTO{
		SharesConfig: &database.RealEstateSharesConfigWriteDTO{},
	})
	if len(emptyCfgReqs) < 9 {
		t.Fatalf("expected all missing fields when SharesConfig is zero-valued, got %v", emptyCfgReqs)
	}

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.GetRealEstates(canceledCtx, true); err == nil {
		t.Fatal("expected error from GetRealEstates on canceled context")
	}
	if _, err := svc.GetRealEstatesByIDs(canceledCtx, []int{asset.Id}, true); err == nil {
		t.Fatal("expected error from GetRealEstatesByIDs on canceled context")
	}
	if _, err := svc.GetRealEstateById(canceledCtx, asset.Id, true); err == nil {
		t.Fatal("expected error from GetRealEstateById on canceled context")
	}
	if _, err := svc.PublishRealEstate(canceledCtx, asset.Id); err == nil {
		t.Fatal("expected error from PublishRealEstate on canceled context")
	}
	if _, err := svc.afterLostPublishRace(canceledCtx, asset.Id); err == nil {
		t.Fatal("expected error from afterLostPublishRace on canceled context")
	}
	if _, err := svc.OpenFundraisingRealEstate(canceledCtx, asset.Id); err == nil {
		t.Fatal("expected error from OpenFundraisingRealEstate on canceled context")
	}
	if _, err := svc.afterLostFundraisingRace(canceledCtx, asset.Id); err == nil {
		t.Fatal("expected error from afterLostFundraisingRace on canceled context")
	}
	if _, err := issuerStandsBehind(canceledCtx, &activeIssuer.Id); err == nil {
		t.Fatal("expected error from issuerStandsBehind on canceled context")
	}
	if err := checkIssuerAttachment(canceledCtx, database.StatusDraft, database.RealEstateWriteDTO{}, database.RealEstateWriteDTO{IssuerId: &activeIssuer.Id}); err == nil {
		t.Fatal("expected error from checkIssuerAttachment on canceled context")
	}
	if err := checkFundraisingPayoutWallet(canceledCtx, database.StatusFundraising, curWithPayout, database.RealEstateWriteDTO{IssuerId: &activeIssuer.Id}); err == nil {
		t.Fatal("expected error from checkFundraisingPayoutWallet on canceled context")
	}

	plainErr := errors.New("plain db failure")
	if got := translateIssuerWriteError(plainErr); got != plainErr {
		t.Fatalf("translateIssuerWriteError(non-pq) = %v, want plainErr", got)
	}
	if got := translateWriteError(plainErr); got != plainErr {
		t.Fatalf("translateWriteError(non-pq) = %v, want plainErr", got)
	}

	issuerPQCases := []struct {
		pqErr   *pq.Error
		wantErr error
	}{
		{&pq.Error{Code: "23505", Constraint: "issuer_pkey"}, nil},
		{&pq.Error{Code: "23505", Constraint: "other_uk"}, ErrIssuerConflict},
		{&pq.Error{Code: "23503", Constraint: "issuer_status_id_fkey"}, ErrInvalidIssuer},
		{&pq.Error{Code: "23503", Constraint: "other_fkey"}, ErrInvalidIssuer},
		{&pq.Error{Code: "23514", Constraint: "issuer_country_code_ck"}, ErrInvalidIssuer},
		{&pq.Error{Code: "23514", Constraint: "issuer_lei_ck"}, ErrInvalidIssuer},
		{&pq.Error{Code: "23514", Constraint: "issuer_wallet_address_ck"}, ErrInvalidIssuer},
		{&pq.Error{Code: "23514", Constraint: "other_ck"}, ErrInvalidIssuer},
		{&pq.Error{Code: "22001", Column: "name"}, ErrInvalidIssuer},
		{&pq.Error{Code: "23502", Column: "name"}, ErrInvalidIssuer},
		{&pq.Error{Code: "40001"}, nil},
	}
	for _, tc := range issuerPQCases {
		got := translateIssuerWriteError(tc.pqErr)
		if tc.wantErr != nil && !errors.Is(got, tc.wantErr) {
			t.Fatalf("translateIssuerWriteError(%+v) = %v, want %v", tc.pqErr, got, tc.wantErr)
		}
		if got == nil {
			t.Fatalf("translateIssuerWriteError(%+v) returned nil", tc.pqErr)
		}
	}

	assetPQCases := []struct {
		pqErr   *pq.Error
		wantErr error
	}{
		{&pq.Error{Code: "23503", Constraint: "real_estate_estate_type_fkey"}, ErrInvalidRealEstate},
		{&pq.Error{Code: "23503", Constraint: "other_fkey"}, ErrInvalidRealEstate},
		{&pq.Error{Code: "23505", Constraint: "pk_real_estate"}, nil},
		{&pq.Error{Code: "23505", Constraint: "real_estate_shares_config_compartment_ref_uk"}, ErrRealEstateConflict},
		{&pq.Error{Code: "23505", Constraint: "other_uk"}, ErrRealEstateConflict},
		{&pq.Error{Code: "23514", Constraint: "real_estate_shares_config_payout_wallet_ck"}, ErrInvalidRealEstate},
		{&pq.Error{Code: "23514", Constraint: "other_ck"}, ErrInvalidRealEstate},
		{&pq.Error{Code: "22001", Column: "title"}, ErrInvalidRealEstate},
		{&pq.Error{Code: "23502", Column: "title"}, ErrInvalidRealEstate},
		{&pq.Error{Code: "40001"}, nil},
	}
	for _, tc := range assetPQCases {
		got := translateWriteError(tc.pqErr)
		if tc.wantErr != nil && !errors.Is(got, tc.wantErr) {
			t.Fatalf("translateWriteError(%+v) = %v, want %v", tc.pqErr, got, tc.wantErr)
		}
		if got == nil {
			t.Fatalf("translateWriteError(%+v) returned nil", tc.pqErr)
		}
	}
}
