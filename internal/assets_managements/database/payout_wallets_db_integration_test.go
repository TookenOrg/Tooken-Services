//go:build integration

package database

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/ethereum/go-ethereum/common"
	"github.com/shopspring/decimal"
)

func useScratchAssetsDB(t *testing.T) *sql.DB {
	t.Helper()
	prev := globals.DB
	db := testenv.ScratchDatabase(t, "tooken_it_assets_payout_db")
	globals.DB = db
	t.Cleanup(func() {
		globals.DB = prev
	})
	return db
}

func dbStrPtr(s string) *string { return &s }
func dbIntPtr(v int) *int       { return &v }

func nullDec(v string) decimal.NullDecimal {
	return decimal.NullDecimal{Decimal: decimal.RequireFromString(v), Valid: true}
}

func seedTokenRow(t *testing.T, db *sql.DB, symbol, name, addrHex, salt string) int {
	t.Helper()
	var id int
	err := db.QueryRow(`
		INSERT INTO blk.token (symbol, token_name, address, nb_decimal, salt)
		VALUES ($1, $2, $3, 18, $4)
		RETURNING id
	`, symbol, name, common.HexToAddress(addrHex).Hex(), salt).Scan(&id)
	if err != nil {
		t.Fatalf("seed blk.token %s: %v", symbol, err)
	}
	return id
}

func TestIssuerDatabaseCRUDAndPayoutWalletGuards(t *testing.T) {
	db := useScratchAssetsDB(t)
	ctx := context.Background()

	walletOne := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8").Hex()
	walletTwo := common.HexToAddress("0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC").Hex()
	assetOverride := common.HexToAddress("0x90F79bf6EB2c4f870365E785982E1f101E93b906").Hex()

	// Empty list initially.
	emptyList, err := GetIssuers(ctx)
	if err != nil {
		t.Fatalf("GetIssuers(empty) failed: %v", err)
	}
	if len(emptyList) != 0 {
		t.Fatalf("expected empty issuer list, got %d", len(emptyList))
	}

	// Missing issuer lookups return sql.ErrNoRows.
	if _, err := GetIssuerById(ctx, 99999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetIssuerById(missing) = %v, want sql.ErrNoRows", err)
	}
	if _, err := GetIssuerStatus(ctx, 99999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetIssuerStatus(missing) = %v, want sql.ErrNoRows", err)
	}
	if _, err := GetIssuerGuardState(ctx, 99999); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetIssuerGuardState(missing) = %v, want sql.ErrNoRows", err)
	}

	// Create issuer without wallet_address (draft) and issuer with wallet_address (active).
	draftID, err := CreateIssuer(ctx, IssuerWriteDTO{
		Name:        "Beta Patrimoine",
		LegalForm:   "SAS",
		CountryCode: "FR",
		StatusId:    IssuerStatusDraft,
	})
	if err != nil {
		t.Fatalf("CreateIssuer(without wallet) failed: %v", err)
	}

	regAlpha := "RCS-LUX-B298001"
	leiAlpha := "5493001KJTIIGC8Y1R12"
	activeID, err := CreateIssuer(ctx, IssuerWriteDTO{
		Name:               "Alpha Compartiment",
		LegalForm:          "SARL",
		RegistrationNumber: &regAlpha,
		CountryCode:        "LU",
		LeiCode:            &leiAlpha,
		WalletAddress:      &walletOne,
		StatusId:           IssuerStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateIssuer(with wallet) failed: %v", err)
	}

	// Constraint rejections on CreateIssuer (duplicate registration and zero wallet address).
	if _, err := CreateIssuer(ctx, IssuerWriteDTO{
		Name:               "Duplicate Reg",
		LegalForm:          "SA",
		RegistrationNumber: &regAlpha,
		CountryCode:        "LU",
		StatusId:           IssuerStatusActive,
	}); err == nil {
		t.Fatal("expected error for duplicate registration_number")
	}
	malformedWallet := "not-a-hex-wallet"
	if _, err := CreateIssuer(ctx, IssuerWriteDTO{
		Name:          "Malformed Wallet",
		LegalForm:     "SA",
		CountryCode:   "FR",
		WalletAddress: &malformedWallet,
		StatusId:      IssuerStatusDraft,
	}); err == nil {
		t.Fatal("expected check constraint error for malformed wallet_address")
	}

	// Read back both issuers and check alphabetical ordering + wallet fields.
	gotDraft, err := GetIssuerById(ctx, draftID)
	if err != nil {
		t.Fatalf("GetIssuerById(draft) failed: %v", err)
	}
	if gotDraft.WalletAddress != nil || gotDraft.StatusCode != "draft" || gotDraft.RealEstateCount != 0 {
		t.Fatalf("unexpected draft issuer: %+v", gotDraft)
	}

	gotActive, err := GetIssuerById(ctx, activeID)
	if err != nil {
		t.Fatalf("GetIssuerById(active) failed: %v", err)
	}
	if gotActive.WalletAddress == nil || *gotActive.WalletAddress != walletOne || gotActive.StatusCode != "active" {
		t.Fatalf("unexpected active issuer: %+v", gotActive)
	}
	status, err := GetIssuerStatus(ctx, activeID)
	if err != nil || status != IssuerStatusActive {
		t.Fatalf("GetIssuerStatus = (%d, %v), want (%d, nil)", status, err, IssuerStatusActive)
	}

	listed, err := GetIssuers(ctx)
	if err != nil {
		t.Fatalf("GetIssuers failed: %v", err)
	}
	if len(listed) != 2 || listed[0].Id != activeID || listed[1].Id != draftID {
		t.Fatalf("expected issuers ordered by name ASC [%d, %d], got %+v", activeID, draftID, listed)
	}

	// UpdateIssuer: set wallet on draft, rotate wallet on active, and fail on missing ID.
	if err := UpdateIssuer(ctx, 99999, IssuerWriteDTO{
		Name:        "Ghost",
		LegalForm:   "SA",
		CountryCode: "FR",
		StatusId:    IssuerStatusDraft,
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("UpdateIssuer(missing) = %v, want sql.ErrNoRows", err)
	}

	if err := UpdateIssuer(ctx, activeID, IssuerWriteDTO{
		Name:               "Alpha Compartiment",
		LegalForm:          "SARL",
		RegistrationNumber: &regAlpha,
		CountryCode:        "LU",
		LeiCode:            &leiAlpha,
		WalletAddress:      &walletTwo,
		StatusId:           IssuerStatusActive,
	}); err != nil {
		t.Fatalf("UpdateIssuer(rotate wallet) failed: %v", err)
	}

	// Attach a fundraising asset WITHOUT asset-level payout_wallet_address override.
	estateTypeID := 1
	assetID, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Villa Belair",
		EstateTypeId: &estateTypeID,
		IssuerId:     &activeID,
		SharesConfig: &RealEstateSharesConfigWriteDTO{
			TotalShares:          decimal.NewFromInt(100),
			PricePerShare:        decimal.RequireFromString("50.00"),
			CurrencyCode:         "EUR",
			MaxSharesPerInvestor: nullDec("25"),
			PayoutWalletAddress:  nil,
		},
	}, StatusDraft)
	if err != nil {
		t.Fatalf("CreateRealEstate failed: %v", err)
	}
	tokID := seedTokenRow(t, db, "TKN10", "Tooken Villa Belair #10", "0x1111111111111111111111111111111111111111", "re-10")
	if err := PublishRealEstate(ctx, assetID, tokID); err != nil {
		t.Fatalf("PublishRealEstate failed: %v", err)
	}
	if err := OpenFundraisingRealEstate(ctx, assetID); err != nil {
		t.Fatalf("OpenFundraisingRealEstate failed: %v", err)
	}

	guard, err := GetIssuerGuardState(ctx, activeID)
	if err != nil {
		t.Fatalf("GetIssuerGuardState failed: %v", err)
	}
	if guard.AttachedCount != 1 || guard.PublishedCount != 1 || guard.FundraisingWithoutOverrideCount != 1 {
		t.Fatalf("unexpected guard state: %+v", guard)
	}

	// SQL guard inside UpdateIssuer blocks suspending an issuer carrying published assets.
	if err := UpdateIssuer(ctx, activeID, IssuerWriteDTO{
		Name:               "Alpha Compartiment",
		LegalForm:          "SARL",
		RegistrationNumber: &regAlpha,
		CountryCode:        "LU",
		LeiCode:            &leiAlpha,
		WalletAddress:      &walletTwo,
		StatusId:           IssuerStatusSuspended,
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows when suspending issuer with published asset, got %v", err)
	}

	// SQL guard inside UpdateIssuer blocks clearing wallet_address while fundraising asset has no override.
	if err := UpdateIssuer(ctx, activeID, IssuerWriteDTO{
		Name:               "Alpha Compartiment",
		LegalForm:          "SARL",
		RegistrationNumber: &regAlpha,
		CountryCode:        "LU",
		LeiCode:            &leiAlpha,
		WalletAddress:      nil,
		StatusId:           IssuerStatusActive,
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows when clearing wallet_address needed by fundraising asset, got %v", err)
	}

	// Setting an asset-level payout_wallet_address override unblocks clearing issuer.wallet_address.
	if err := UpdateRealEstate(ctx, assetID, RealEstateWriteDTO{
		Title:        "Villa Belair",
		EstateTypeId: &estateTypeID,
		IssuerId:     &activeID,
		SharesConfig: &RealEstateSharesConfigWriteDTO{
			TotalShares:          decimal.NewFromInt(100),
			PricePerShare:        decimal.RequireFromString("50.00"),
			CurrencyCode:         "EUR",
			MaxSharesPerInvestor: nullDec("25"),
			PayoutWalletAddress:  &assetOverride,
		},
	}); err != nil {
		t.Fatalf("UpdateRealEstate(set override) failed: %v", err)
	}
	if err := UpdateIssuer(ctx, activeID, IssuerWriteDTO{
		Name:               "Alpha Compartiment",
		LegalForm:          "SARL",
		RegistrationNumber: &regAlpha,
		CountryCode:        "LU",
		LeiCode:            &leiAlpha,
		WalletAddress:      nil,
		StatusId:           IssuerStatusActive,
	}); err != nil {
		t.Fatalf("UpdateIssuer(clear wallet with override set) failed: %v", err)
	}

	// DissolveIssuer: blocked when carrying assets, succeeds on unattached issuer, second call returns sql.ErrNoRows.
	if err := DissolveIssuer(ctx, activeID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("DissolveIssuer(attached) = %v, want sql.ErrNoRows", err)
	}
	if err := DissolveIssuer(ctx, draftID); err != nil {
		t.Fatalf("DissolveIssuer(unattached) failed: %v", err)
	}
	if err := DissolveIssuer(ctx, draftID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("DissolveIssuer(already dissolved) = %v, want sql.ErrNoRows", err)
	}

	// Canceled context coverage on issuer queries.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := GetIssuers(canceledCtx); err == nil {
		t.Fatal("expected error from GetIssuers on canceled context")
	}
	if err := UpdateIssuer(canceledCtx, activeID, IssuerWriteDTO{Name: "X", LegalForm: "SA", CountryCode: "FR", StatusId: IssuerStatusActive}); err == nil {
		t.Fatal("expected error from UpdateIssuer on canceled context")
	}
	if err := DissolveIssuer(canceledCtx, activeID); err == nil {
		t.Fatal("expected error from DissolveIssuer on canceled context")
	}
}

func TestRealEstateWriteAndReadWithPayoutWalletsAndCurrencies(t *testing.T) {
	db := useScratchAssetsDB(t)
	ctx := context.Background()

	issuerWallet := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8").Hex()
	payoutEUR := common.HexToAddress("0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC").Hex()
	payoutUSD := common.HexToAddress("0x90F79bf6EB2c4f870365E785982E1f101E93b906").Hex()

	reg := "RCS-LUX-B777001"
	issuerID, err := CreateIssuer(ctx, IssuerWriteDTO{
		Name:               "Horizon Vehicles",
		LegalForm:          "SCA",
		RegistrationNumber: &reg,
		CountryCode:        "LU",
		WalletAddress:      &issuerWallet,
		StatusId:           IssuerStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateIssuer failed: %v", err)
	}

	estateTypeID := 1
	payFreqTypeID := 1

	// 1. Create full EUR real estate with address, specification, shares_config (payout_wallet_address + EUR), and media.
	eurID, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Residence Kirchberg",
		Description:  dbStrPtr("Prime office residence in Kirchberg"),
		Imageurl:     dbStrPtr("https://cdn.example.com/kirchberg.jpg"),
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
		Address: &RealEstateAddressWriteDTO{
			Street:           "12 Avenue John F. Kennedy",
			StreetComplement: dbStrPtr("Building B"),
			PostalCode:       "1855",
			City:             "Luxembourg",
			Region:           dbStrPtr("Centre"),
			CountryCode:      "LU",
			Latitude:         nullDec("49.627800"),
			Longitude:        nullDec("6.159200"),
		},
		Specification: &RealEstateSpecificationWriteDTO{
			SurfaceArea:    nullDec("240.50"),
			LotSize:        nullDec("500.00"),
			PoolSize:       nullDec("24.00"),
			TerraceSize:    nullDec("35.00"),
			BedroomNumber:  dbIntPtr(4),
			BathroomNumber: dbIntPtr(3),
			BuiltYear:      dbIntPtr(2021),
			EnergyClass:    dbStrPtr("A"),
			GesClass:       dbStrPtr("B"),
		},
		SharesConfig: &RealEstateSharesConfigWriteDTO{
			TotalShares:            decimal.NewFromInt(1000),
			PricePerShare:          decimal.RequireFromString("250.50"),
			CurrencyCode:           "EUR",
			Yield:                  nullDec("5.75"),
			PaymentFrequency:       dbIntPtr(4),
			PaymentFrequencyTypeId: &payFreqTypeID,
			MinInvestment:          nullDec("250.50"),
			MaxInvestment:          nullDec("25050.00"),
			EntryFeeRate:           nullDec("1.50"),
			MgmtFeeRate:            nullDec("0.80"),
			ExitFeeRate:            nullDec("0.50"),
			MaxSharesPerInvestor:   nullDec("100"),
			CompartmentRef:         dbStrPtr("COMP-KIRCH-01"),
			PayoutWalletAddress:    &payoutEUR,
		},
		Media: []RealEstateMediaWriteDTO{
			{Url: "https://cdn.example.com/cover.jpg", AltText: dbStrPtr("Facade"), MediaType: "image", Position: 0, IsCover: true},
			{Url: "https://cdn.example.com/plan.jpg", AltText: nil, MediaType: "floorplan", Position: 1, IsCover: false},
		},
	}, StatusDraft)
	if err != nil {
		t.Fatalf("CreateRealEstate(EUR) failed: %v", err)
	}

	// 2. Create USD real estate without asset-level payout override, then update it to USD + payoutUSD.
	usdID, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Hudson Loft",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
		SharesConfig: &RealEstateSharesConfigWriteDTO{
			TotalShares:          decimal.NewFromInt(500),
			PricePerShare:        decimal.RequireFromString("100.00"),
			CurrencyCode:         "USD",
			MaxSharesPerInvestor: nullDec("50"),
			PayoutWalletAddress:  nil,
		},
	}, StatusDraft)
	if err != nil {
		t.Fatalf("CreateRealEstate(USD) failed: %v", err)
	}

	// Malformed payout wallet triggers check constraint and transactional rollback in CreateRealEstate.
	badPayout := "not-a-hex-wallet"
	if _, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Broken Payout",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
		SharesConfig: &RealEstateSharesConfigWriteDTO{
			TotalShares:         decimal.NewFromInt(10),
			PricePerShare:       decimal.NewFromInt(10),
			CurrencyCode:        "EUR",
			PayoutWalletAddress: &badPayout,
		},
	}, StatusDraft); err == nil {
		t.Fatal("expected check constraint error for malformed payout_wallet_address")
	}

	// Read back as staff vs non-staff while still in draft.
	if _, err := GetRealEstateById(ctx, eurID, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetRealEstateById(draft, public) = %v, want sql.ErrNoRows", err)
	}
	eurDTO, err := GetRealEstateById(ctx, eurID, true)
	if err != nil {
		t.Fatalf("GetRealEstateById(draft, staff) failed: %v", err)
	}
	if eurDTO.SharesConfig == nil || eurDTO.SharesConfig.CurrencyCode == nil || *eurDTO.SharesConfig.CurrencyCode != "EUR" {
		t.Fatalf("expected EUR currency_code, got %+v", eurDTO.SharesConfig)
	}
	if eurDTO.SharesConfig.PayoutWalletAddress == nil || *eurDTO.SharesConfig.PayoutWalletAddress != payoutEUR {
		t.Fatalf("expected PayoutWalletAddress=%s, got %v", payoutEUR, eurDTO.SharesConfig.PayoutWalletAddress)
	}
	if eurDTO.Issuer == nil || eurDTO.Issuer.WalletAddress == nil || *eurDTO.Issuer.WalletAddress != issuerWallet {
		t.Fatalf("expected joined issuer wallet_address=%s, got %+v", issuerWallet, eurDTO.Issuer)
	}
	if len(eurDTO.Media) != 2 || eurDTO.Address == nil || eurDTO.Specification == nil {
		t.Fatalf("expected address, specification, and 2 media rows, got addr=%v spec=%v media=%d", eurDTO.Address, eurDTO.Specification, len(eurDTO.Media))
	}

	// Guard state before and after publication.
	if _, err := GetRealEstateGuardState(ctx, 99999); err == nil {
		t.Fatalf("expected error for GetRealEstateGuardState(missing)")
	}
	guardDraft, err := GetRealEstateGuardState(ctx, eurID)
	if err != nil || guardDraft.Deleted || guardDraft.TokenId != nil || guardDraft.StatusId != StatusDraft {
		t.Fatalf("GetRealEstateGuardState(draft) = (%+v, %v)", guardDraft, err)
	}

	// Publish EUR asset, open fundraising, mark funded, and check public listing + GetRealEstatesByIDs.
	tokEUR := seedTokenRow(t, db, "TKNEUR", "Tooken Residence Kirchberg #1", "0x5555555555555555555555555555555555555555", "re-eur")
	if err := PublishRealEstate(ctx, eurID, tokEUR); err != nil {
		t.Fatalf("PublishRealEstate(EUR) failed: %v", err)
	}
	// Idempotent second PublishRealEstate preserves first token_id via COALESCE.
	if err := PublishRealEstate(ctx, eurID, 999999); err != nil {
		t.Fatalf("PublishRealEstate(idempotent) failed: %v", err)
	}
	if err := OpenFundraisingRealEstate(ctx, eurID); err != nil {
		t.Fatalf("OpenFundraisingRealEstate(EUR) failed: %v", err)
	}
	if err := PublishRealEstate(ctx, eurID, tokEUR); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("PublishRealEstate(while fundraising) = %v, want sql.ErrNoRows", err)
	}

	guardFundraising, err := GetRealEstateGuardState(ctx, eurID)
	if err != nil || guardFundraising.Deleted || guardFundraising.TokenId == nil || *guardFundraising.TokenId != tokEUR || guardFundraising.StatusId != StatusFundraising {
		t.Fatalf("GetRealEstateGuardState(fundraising) = (%+v, %v)", guardFundraising, err)
	}

	publicList, err := GetRealEstates(ctx, false)
	if err != nil || len(publicList) != 1 || publicList[0].Id != eurID {
		t.Fatalf("GetRealEstates(public) = (%+v, %v), want only eurID=%d", publicList, err, eurID)
	}
	staffList, err := GetRealEstates(ctx, true)
	if err != nil || len(staffList) != 2 {
		t.Fatalf("GetRealEstates(staff) len=%d err=%v, want 2", len(staffList), err)
	}

	emptyByIDs, err := GetRealEstatesByIDs(ctx, nil, true)
	if err != nil || len(emptyByIDs) != 0 {
		t.Fatalf("GetRealEstatesByIDs(nil) = (%+v, %v), want empty", emptyByIDs, err)
	}
	publicByIDs, err := GetRealEstatesByIDs(ctx, []int{eurID, usdID}, false)
	if err != nil || len(publicByIDs) != 1 || publicByIDs[0].Id != eurID {
		t.Fatalf("GetRealEstatesByIDs(public) = (%+v, %v), want only eurID=%d", publicByIDs, err, eurID)
	}

	if err := MarkRealEstateFunded(ctx, eurID); err != nil {
		t.Fatalf("MarkRealEstateFunded failed: %v", err)
	}

	// Update USD draft with payoutUSD, then strip optional sections, then soft-delete.
	if err := UpdateRealEstate(ctx, usdID, RealEstateWriteDTO{
		Title:        "Hudson Loft Updated",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
		SharesConfig: &RealEstateSharesConfigWriteDTO{
			TotalShares:          decimal.NewFromInt(500),
			PricePerShare:        decimal.RequireFromString("125.00"),
			CurrencyCode:         "USD",
			MaxSharesPerInvestor: nullDec("50"),
			PayoutWalletAddress:  &payoutUSD,
		},
	}); err != nil {
		t.Fatalf("UpdateRealEstate(USD payout) failed: %v", err)
	}
	usdDTO, err := GetRealEstateById(ctx, usdID, true)
	if err != nil {
		t.Fatalf("GetRealEstateById(USD) failed: %v", err)
	}
	if usdDTO.SharesConfig == nil || *usdDTO.SharesConfig.CurrencyCode != "USD" || *usdDTO.SharesConfig.PayoutWalletAddress != payoutUSD {
		t.Fatalf("unexpected USD shares config: %+v", usdDTO.SharesConfig)
	}

	// Soft-delete untokenized USD asset; subsequent update and second delete return sql.ErrNoRows.
	if err := SoftDeleteRealEstate(ctx, usdID); err != nil {
		t.Fatalf("SoftDeleteRealEstate(USD) failed: %v", err)
	}
	if err := SoftDeleteRealEstate(ctx, usdID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("SoftDeleteRealEstate(second call) = %v, want sql.ErrNoRows", err)
	}
	if err := UpdateRealEstate(ctx, usdID, RealEstateWriteDTO{
		Title:        "Deleted Asset",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("UpdateRealEstate(deleted) = %v, want sql.ErrNoRows", err)
	}
}

func TestRealEstateDBErrorAndHelperBranches(t *testing.T) {
	useScratchAssetsDB(t)
	ctx := context.Background()

	issuerID, err := CreateIssuer(ctx, IssuerWriteDTO{
		Name:               "Helper Branch Issuer",
		LegalForm:          "SAS",
		RegistrationNumber: dbStrPtr("RCS-HLPR-1"),
		CountryCode:        "FR",
		StatusId:           IssuerStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateIssuer failed: %v", err)
	}

	estateTypeID := 1
	assetID, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Minimal Draft Without Optional Sections",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
	}, StatusDraft)
	if err != nil {
		t.Fatalf("CreateRealEstate(minimal) failed: %v", err)
	}

	// Read back asset with nil optional 1-1 sections and empty gallery.
	minimalDTO, err := GetRealEstateById(ctx, assetID, true)
	if err != nil {
		t.Fatalf("GetRealEstateById(minimal) failed: %v", err)
	}
	if minimalDTO.Address != nil || minimalDTO.Specification != nil || minimalDTO.SharesConfig != nil || minimalDTO.Token != nil || len(minimalDTO.Media) != 0 {
		t.Fatalf("expected nil optional sections on minimal draft, got %+v", minimalDTO)
	}

	// Direct internal helper edge cases: nil pointers and missing referenced IDs.
	missingID := 999999
	if iss, err := getRealEstateIssuerQ(ctx, globals.DB, nil); err != nil || iss != nil {
		t.Fatalf("getRealEstateIssuerQ(nil) = (%+v, %v), want (nil, nil)", iss, err)
	}
	if iss, err := getRealEstateIssuerQ(ctx, globals.DB, &missingID); err != nil || iss != nil {
		t.Fatalf("getRealEstateIssuerQ(missing) = (%+v, %v), want (nil, nil)", iss, err)
	}
	if tok, err := getRealEstateTokenQ(ctx, globals.DB, &missingID); err != nil || tok != nil {
		t.Fatalf("getRealEstateTokenQ(missing) = (%+v, %v), want (nil, nil)", tok, err)
	}

	// Constraint violation rollbacks across sub-section inserts.
	badEstateType := 999999
	if _, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Bad FK",
		EstateTypeId: &badEstateType,
		IssuerId:     &issuerID,
	}, StatusDraft); err == nil {
		t.Fatal("expected FK violation for unknown estate_type_id")
	}
	if _, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Bad Address",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
		Address: &RealEstateAddressWriteDTO{
			Street:      "1 Rue Bad",
			PostalCode:  "75001",
			City:        "Paris",
			CountryCode: "INVALID",
		},
	}, StatusDraft); err == nil {
		t.Fatal("expected check violation for invalid address country_code")
	}
	badEnergy := "ZZZ"
	if _, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Bad Spec",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
		Specification: &RealEstateSpecificationWriteDTO{
			EnergyClass: &badEnergy,
		},
	}, StatusDraft); err == nil {
		t.Fatal("expected check violation for invalid energy_class")
	}
	if _, err := CreateRealEstate(ctx, RealEstateWriteDTO{
		Title:        "Bad Media",
		EstateTypeId: &estateTypeID,
		IssuerId:     &issuerID,
		Media: []RealEstateMediaWriteDTO{
			{Url: "https://cdn.example.com/a.jpg", MediaType: "invalid_type", Position: 0, IsCover: true},
		},
	}, StatusDraft); err == nil {
		t.Fatal("expected check violation for invalid media_type")
	}

	// Canceled-context error propagation on read and write queries.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := GetIssuers(canceledCtx); err == nil {
		t.Fatal("expected error from GetIssuers on canceled context")
	}
	if _, err := GetIssuerById(canceledCtx, issuerID); err == nil {
		t.Fatal("expected error from GetIssuerById on canceled context")
	}
	if _, err := GetIssuerStatus(canceledCtx, issuerID); err == nil {
		t.Fatal("expected error from GetIssuerStatus on canceled context")
	}
	if _, err := GetIssuerGuardState(canceledCtx, issuerID); err == nil {
		t.Fatal("expected error from GetIssuerGuardState on canceled context")
	}
	if err := UpdateIssuer(canceledCtx, issuerID, IssuerWriteDTO{
		Name: "X", LegalForm: "SAS", RegistrationNumber: dbStrPtr("R"), CountryCode: "FR", StatusId: IssuerStatusActive,
	}); err == nil {
		t.Fatal("expected error from UpdateIssuer on canceled context")
	}
	if err := DissolveIssuer(canceledCtx, issuerID); err == nil {
		t.Fatal("expected error from DissolveIssuer on canceled context")
	}
	if _, err := GetRealEstates(canceledCtx, true); err == nil {
		t.Fatal("expected error from GetRealEstates on canceled context")
	}
	if _, err := GetRealEstatesByIDs(canceledCtx, []int{assetID}, true); err == nil {
		t.Fatal("expected error from GetRealEstatesByIDs on canceled context")
	}
	if _, err := getRealEstateAddressQ(canceledCtx, globals.DB, assetID); err == nil {
		t.Fatal("expected error from getRealEstateAddressQ on canceled context")
	}
	if _, err := getRealEstateIssuerQ(canceledCtx, globals.DB, &issuerID); err == nil {
		t.Fatal("expected error from getRealEstateIssuerQ on canceled context")
	}
	if _, err := getRealEstateTokenQ(canceledCtx, globals.DB, &missingID); err == nil {
		t.Fatal("expected error from getRealEstateTokenQ on canceled context")
	}
	if _, err := getRealEstateMediaQ(canceledCtx, globals.DB, assetID); err == nil {
		t.Fatal("expected error from getRealEstateMediaQ on canceled context")
	}
	if _, err := GetRealEstateGuardState(canceledCtx, assetID); err == nil {
		t.Fatal("expected error from GetRealEstateGuardState on canceled context")
	}
	if err := UpdateRealEstate(canceledCtx, assetID, RealEstateWriteDTO{Title: "T"}); err == nil {
		t.Fatal("expected error from UpdateRealEstate on canceled context")
	}
	if err := SoftDeleteRealEstate(canceledCtx, assetID); err == nil {
		t.Fatal("expected error from SoftDeleteRealEstate on canceled context")
	}
	if err := PublishRealEstate(canceledCtx, assetID, 1); err == nil {
		t.Fatal("expected error from PublishRealEstate on canceled context")
	}
	if err := OpenFundraisingRealEstate(canceledCtx, assetID); err == nil {
		t.Fatal("expected error from OpenFundraisingRealEstate on canceled context")
	}
	if err := MarkRealEstateFunded(canceledCtx, assetID); err == nil {
		t.Fatal("expected error from MarkRealEstateFunded on canceled context")
	}
}
