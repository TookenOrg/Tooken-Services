package services

import (
	"errors"
	"strings"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

func strPtrT(v string) *string { return &v }
func intPtrT(v int) *int       { return &v }
func boolPtrT(v bool) *bool    { return &v }

func validAddress() server.RealEstateAddress {
	return server.RealEstateAddress{
		Street:      "12 rue de la Gare",
		PostalCode:  "L-1611",
		City:        "Luxembourg",
		CountryCode: "LU",
	}
}

func validRequest() server.RealEstateWriteRequest {
	return server.RealEstateWriteRequest{
		Title:        "Villa Belair",
		EstateTypeId: 1,
		IssuerId:     1,
		Address:      validAddress(),
	}
}

// The payload is the only thing standing between a client and the registry:
// every value it can get wrong must be named, not silently coerced.
func TestToWriteDTORejectsInvalidPayloads(t *testing.T) {
	tests := []struct {
		name string
		req  func(*server.RealEstateWriteRequest)
	}{
		{"blank title", func(r *server.RealEstateWriteRequest) { r.Title = "   " }},
		{"missing issuer", func(r *server.RealEstateWriteRequest) { r.IssuerId = 0 }},
		{"negative issuer", func(r *server.RealEstateWriteRequest) { r.IssuerId = -1 }},
		{"missing street", func(r *server.RealEstateWriteRequest) { r.Address.Street = " " }},
		{"missing city", func(r *server.RealEstateWriteRequest) { r.Address.City = "" }},
		{"three letter country", func(r *server.RealEstateWriteRequest) { r.Address.CountryCode = "LUX" }},
		{"latitude without longitude", func(r *server.RealEstateWriteRequest) {
			r.Address.Latitude = strPtrT("49.6")
		}},
		{"latitude out of range", func(r *server.RealEstateWriteRequest) {
			r.Address.Latitude = strPtrT("91")
			r.Address.Longitude = strPtrT("6.1")
		}},
		{"latitude not a number", func(r *server.RealEstateWriteRequest) {
			r.Address.Latitude = strPtrT("north")
			r.Address.Longitude = strPtrT("6.1")
		}},
		{"fractional shares", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{TotalShares: "10.5", PricePerShare: "1"}
		}},
		{"zero shares", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{TotalShares: "0", PricePerShare: "1"}
		}},
		{"negative price", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{TotalShares: "10", PricePerShare: "-1"}
		}},
		{"price finer than the column", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{TotalShares: "10", PricePerShare: "1.123456789"}
		}},
		{"price not a number", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{TotalShares: "10", PricePerShare: "cheap"}
		}},
		{"fee above 100", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{
				TotalShares: "10", PricePerShare: "1", EntryFeeRate: strPtrT("101"),
			}
		}},
		{"min above max", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{
				TotalShares: "10", PricePerShare: "1",
				MinInvestment: strPtrT("500"), MaxInvestment: strPtrT("100"),
			}
		}},
		{"unknown currency", func(r *server.RealEstateWriteRequest) {
			r.Configuration = &server.RealEstateConfigurationInput{
				TotalShares: "10", PricePerShare: "1", CurrencyCode: "EURO",
			}
		}},
		{"negative surface", func(r *server.RealEstateWriteRequest) {
			r.Specification = &server.RealEstateSpecificationInput{SurfaceArea: strPtrT("-5")}
		}},
		{"negative bedrooms", func(r *server.RealEstateWriteRequest) {
			r.Specification = &server.RealEstateSpecificationInput{BedroomNumber: intPtrT(-1)}
		}},
		{"energy class out of scale", func(r *server.RealEstateWriteRequest) {
			r.Specification = &server.RealEstateSpecificationInput{EnergyClass: strPtrT("H")}
		}},
		{"media without url", func(r *server.RealEstateWriteRequest) {
			r.Media = &[]server.RealEstateMediaInput{{Url: "  "}}
		}},
		{"unknown media type", func(r *server.RealEstateWriteRequest) {
			r.Media = &[]server.RealEstateMediaInput{{Url: "a", MediaType: strPtrT("hologram")}}
		}},
		{"two covers", func(r *server.RealEstateWriteRequest) {
			r.Media = &[]server.RealEstateMediaInput{
				{Url: "a", IsCover: boolPtrT(true)},
				{Url: "b", IsCover: boolPtrT(true)},
			}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest()
			tt.req(&req)

			if _, err := toWriteDTO(req, writeCreate); !errors.Is(err, ErrInvalidRealEstate) {
				t.Errorf("want ErrInvalidRealEstate, got %v", err)
			}
		})
	}
}

// Normalisation is not cosmetic: the referential columns are CHAR(2), CHAR(3)
// and CHAR(1), and a lowercase code stored as-is would never match a lookup.
func TestToWriteDTONormalises(t *testing.T) {
	req := validRequest()
	req.Title = "  Villa Belair  "
	req.Description = strPtrT("   ")
	req.Address.CountryCode = "lu"
	req.Specification = &server.RealEstateSpecificationInput{EnergyClass: strPtrT(" c ")}
	req.Configuration = &server.RealEstateConfigurationInput{
		TotalShares: " 1500 ", PricePerShare: "199.99", CurrencyCode: "eur",
		PaymentFrequency: 1, PaymentFrequencyTypeId: 1,
	}
	req.Media = &[]server.RealEstateMediaInput{{Url: "https://x/1.jpg"}, {Url: "https://x/2.jpg"}}

	in, err := toWriteDTO(req, writeCreate)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if in.Title != "Villa Belair" {
		t.Errorf("title not trimmed: %q", in.Title)
	}
	// An empty description is no description: storing "" would create a second
	// way of saying "unknown", which every reader would then have to handle.
	if in.Description != nil {
		t.Errorf("blank description should be nil, got %q", *in.Description)
	}
	if in.Address.CountryCode != "LU" {
		t.Errorf("country code not upcased: %q", in.Address.CountryCode)
	}
	if *in.Specification.EnergyClass != "C" {
		t.Errorf("energy class not normalised: %q", *in.Specification.EnergyClass)
	}
	if in.SharesConfig.CurrencyCode != "EUR" {
		t.Errorf("currency not upcased: %q", in.SharesConfig.CurrencyCode)
	}
	if !in.SharesConfig.TotalShares.Equal(decimal.NewFromInt(1500)) {
		t.Errorf("total shares: %s", in.SharesConfig.TotalShares)
	}
	// The exact string must survive: 199.99 through a float64 comes back as
	// 199.99000000000000909.
	if in.SharesConfig.PricePerShare.String() != "199.99" {
		t.Errorf("price altered: %s", in.SharesConfig.PricePerShare)
	}
	// Positions default to the order the client sent, so the gallery does not
	// collapse into a pile of zeroes.
	if in.Media[0].Position != 0 || in.Media[1].Position != 1 {
		t.Errorf("positions not defaulted: %+v", in.Media)
	}
	if in.Media[0].MediaType != "image" {
		t.Errorf("media type not defaulted: %q", in.Media[0].MediaType)
	}
}

// A currency is never guessed. The column defaults to EUR, and that default
// used to be copied here: a manager who sent a price without a currency got a
// registry line saying EUR, which he had not chosen and had no reason to check.
func TestToWriteDTORequiresCurrency(t *testing.T) {
	req := validRequest()
	req.Configuration = &server.RealEstateConfigurationInput{
		TotalShares: "10", PricePerShare: "1",
		PaymentFrequency: 1, PaymentFrequencyTypeId: 1,
	}

	_, err := toWriteDTO(req, writeCreate)
	if err == nil {
		t.Fatal("a price was accepted without its currency")
	}
	if !strings.Contains(err.Error(), "currency_code") {
		t.Errorf("the missing field is not named: %v", err)
	}
}

func nullDec(v string) decimal.NullDecimal {
	d, _ := decimal.NewFromString(v)
	return decimal.NullDecimal{Decimal: d, Valid: true}
}

func config(totalShares string) *database.RealEstateSharesConfigWriteDTO {
	d, _ := decimal.NewFromString(totalShares)
	return &database.RealEstateSharesConfigWriteDTO{TotalShares: d}
}

func TestCheckSharesConfigChange(t *testing.T) {
	tokenID := 42

	tests := []struct {
		name     string
		state    database.RealEstateGuardStateDTO
		in       *database.RealEstateSharesConfigWriteDTO
		conflict bool
	}{
		{
			name:  "untouched asset can be reconfigured freely",
			state: database.RealEstateGuardStateDTO{TotalShares: nullDec("1000")},
			in:    config("10"),
		},
		{
			name:     "tokenized asset freezes the total",
			state:    database.RealEstateGuardStateDTO{TokenId: &tokenID, TotalShares: nullDec("1000")},
			in:       config("1001"),
			conflict: true,
		},
		{
			name:  "tokenized asset accepts an unchanged total",
			state: database.RealEstateGuardStateDTO{TokenId: &tokenID, TotalShares: nullDec("1000")},
			in:    config("1000"),
		},
		{
			name:     "cannot shrink under the reserved shares",
			state:    database.RealEstateGuardStateDTO{ReservedShares: 400, TotalShares: nullDec("1000")},
			in:       config("399"),
			conflict: true,
		},
		{
			name:  "can shrink down to the reserved shares",
			state: database.RealEstateGuardStateDTO{ReservedShares: 400, TotalShares: nullDec("1000")},
			in:    config("400"),
		},
		{
			name:  "can always grow",
			state: database.RealEstateGuardStateDTO{ReservedShares: 400, TotalShares: nullDec("1000")},
			in:    config("5000"),
		},
		{
			name:     "cannot drop the configuration of a sold asset",
			state:    database.RealEstateGuardStateDTO{ReservedShares: 400, TotalShares: nullDec("1000")},
			in:       nil,
			conflict: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkSharesConfigChange(tt.state, tt.in)

			if tt.conflict && !errors.Is(err, ErrRealEstateConflict) {
				t.Errorf("want ErrRealEstateConflict, got %v", err)
			}
			if !tt.conflict && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

// A create without an address is refused; a patch of an asset that never had
// one is not, otherwise an inherited record could never be corrected.
func TestAddressRequiredOnCreateOnly(t *testing.T) {
	req := validRequest()
	req.Address = server.RealEstateAddress{}

	if _, err := toWriteDTO(req, writeCreate); !errors.Is(err, ErrInvalidRealEstate) {
		t.Errorf("a create without an address must be refused, got %v", err)
	}

	in, err := toWriteDTO(req, writePatch)
	if err != nil {
		t.Fatalf("a patch without an address must be accepted, got %v", err)
	}
	if in.Address != nil {
		t.Errorf("no address should mean no row, got %+v", in.Address)
	}

	// A half-filled address is a mistake, not an omission: it stays refused
	// whatever the mode.
	req.Address.City = "Luxembourg"
	if _, err := toWriteDTO(req, writePatch); !errors.Is(err, ErrInvalidRealEstate) {
		t.Errorf("a partial address must be refused even on a patch, got %v", err)
	}
}

// The issuer is demanded on creation but inherited on a patch, and a zero must
// never reach the column: the foreign key would reject it with a message about
// a constraint the caller never mentioned.
func TestIssuerRequiredOnCreateOnly(t *testing.T) {
	req := validRequest()
	req.IssuerId = 0

	if _, err := toWriteDTO(req, writeCreate); !errors.Is(err, ErrInvalidRealEstate) {
		t.Errorf("a create without an issuer must be refused, got %v", err)
	}

	in, err := toWriteDTO(req, writePatch)
	if err != nil {
		t.Fatalf("a patch without an issuer must be accepted, got %v", err)
	}
	if in.IssuerId != nil {
		t.Errorf("no issuer should stay NULL, got %v", *in.IssuerId)
	}

	req.IssuerId = 7
	in, err = toWriteDTO(req, writeCreate)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if in.IssuerId == nil || *in.IssuerId != 7 {
		t.Errorf("the issuer must land unchanged, got %v", in.IssuerId)
	}
}

// applyPatch is where a field can silently disappear: every omission must be a
// no-op, and every supplied value must land.
func TestApplyPatch(t *testing.T) {
	current := validRequest()
	current.Description = strPtrT("Nice")
	current.Specification = &server.RealEstateSpecificationInput{SurfaceArea: strPtrT("128.50")}
	current.Configuration = &server.RealEstateConfigurationInput{
		TotalShares: "1500", PricePerShare: "199.99", CurrencyCode: "EUR",
	}
	current.Media = &[]server.RealEstateMediaInput{{Url: "a"}, {Url: "b"}}

	t.Run("an empty patch changes nothing", func(t *testing.T) {
		got := applyPatch(current, server.RealEstatePatchRequest{})

		if got.Title != current.Title || *got.Description != "Nice" {
			t.Errorf("scalars altered: %+v", got)
		}
		if got.Specification == nil || got.Configuration == nil || got.Media == nil {
			t.Errorf("sections dropped: %+v", got)
		}
		if got.Configuration.TotalShares != "1500" {
			t.Errorf("total shares altered: %q", got.Configuration.TotalShares)
		}
	})

	t.Run("a section patch merges field by field", func(t *testing.T) {
		got := applyPatch(current, server.RealEstatePatchRequest{
			Configuration: &server.RealEstateConfigurationPatch{PricePerShare: strPtrT("250")},
			Address:       &server.RealEstateAddressPatch{City: strPtrT("Esch")},
		})

		if got.Configuration.PricePerShare != "250" {
			t.Errorf("price not applied: %q", got.Configuration.PricePerShare)
		}
		if got.Configuration.TotalShares != "1500" {
			t.Errorf("total shares lost by a patch that never mentioned it: %q", got.Configuration.TotalShares)
		}
		if got.Address.City != "Esch" {
			t.Errorf("city not applied: %q", got.Address.City)
		}
		if got.Address.Street != current.Address.Street {
			t.Errorf("street lost by a patch that never mentioned it: %q", got.Address.Street)
		}
	})

	t.Run("a supplied gallery replaces the whole list", func(t *testing.T) {
		got := applyPatch(current, server.RealEstatePatchRequest{
			Media: &[]server.RealEstateMediaInput{{Url: "only"}},
		})

		if len(*got.Media) != 1 || (*got.Media)[0].Url != "only" {
			t.Errorf("gallery not replaced: %+v", *got.Media)
		}
	})

	t.Run("an empty string clears an optional value", func(t *testing.T) {
		got := applyPatch(current, server.RealEstatePatchRequest{Description: strPtrT("")})

		in, err := toWriteDTO(got, writePatch)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if in.Description != nil {
			t.Errorf("description not cleared: %q", *in.Description)
		}
	})

	t.Run("allocates nil Specification and Configuration sections and merges all optional fields", func(t *testing.T) {
		bare := validRequest()
		bare.Specification = nil
		bare.Configuration = nil
		estateType := 2
		issuerID := 11
		freq := 4
		freqType := 1
		beds := 4
		baths := 3
		year := 2022

		got := applyPatch(bare, server.RealEstatePatchRequest{
			Title:        strPtrT("Villa Belair Updated"),
			EstateTypeId: &estateType,
			IssuerId:     &issuerID,
			Address: &server.RealEstateAddressPatch{
				Street:      strPtrT("99 Avenue Monterey"),
				PostalCode:  strPtrT("2163"),
				CountryCode: strPtrT("LU"),
			},
			Specification: &server.RealEstateSpecificationInput{
				SurfaceArea:    strPtrT("210.00"),
				BedroomNumber:  &beds,
				BathroomNumber: &baths,
				BuildYear:      &year,
				EnergyClass:    strPtrT("A"),
				GesClass:       strPtrT("B"),
			},
			Configuration: &server.RealEstateConfigurationPatch{
				TotalShares:            strPtrT("2500"),
				PricePerShare:          strPtrT("120.00"),
				CurrencyCode:           strPtrT("EUR"),
				Yield:                  strPtrT("6.10"),
				PaymentFrequency:       &freq,
				PaymentFrequencyTypeId: &freqType,
				PayoutWalletAddress:    strPtrT("0x3333333333333333333333333333333333333333"),
			},
		})
		if got.Title != "Villa Belair Updated" || got.EstateTypeId != 2 || got.IssuerId != 11 {
			t.Fatalf("top-level scalars not applied: %+v", got)
		}
		if got.Specification == nil || *got.Specification.SurfaceArea != "210.00" || *got.Specification.BedroomNumber != 4 {
			t.Fatalf("specification not allocated/applied: %+v", got.Specification)
		}
		if got.Configuration == nil || got.Configuration.TotalShares != "2500" || got.Configuration.CurrencyCode != "EUR" ||
			got.Configuration.PaymentFrequency != 4 || got.Configuration.PaymentFrequencyTypeId != 1 ||
			got.Configuration.PayoutWalletAddress == nil || *got.Configuration.PayoutWalletAddress != "0x3333333333333333333333333333333333333333" {
			t.Fatalf("configuration not allocated/applied: %+v", got.Configuration)
		}
	})
}

// A primary key collision comes from a sequence sitting behind its data, never
// from the payload. Reporting it as a conflict sent the caller looking for a
// duplicate value they never sent.
func TestTranslateWriteErrorTellsPrimaryKeyFromUserConflict(t *testing.T) {
	tests := []struct {
		name         string
		constraint   string
		wantSentinel error
	}{
		{"generated name", "real_estate_pkey", nil},
		{"handwritten name", "pk_real_estates", nil},
		{"a value the caller did send", "real_estate_shares_config_compartment_ref_uk", ErrRealEstateConflict},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := translateWriteError(&pq.Error{
				Code:       "23505",
				Constraint: tc.constraint,
				Detail:     "Key (id)=(1) already exists.",
			})

			if tc.wantSentinel != nil {
				if !errors.Is(err, tc.wantSentinel) {
					t.Fatalf("got %v, want a %v", err, tc.wantSentinel)
				}
				return
			}

			if errors.Is(err, ErrRealEstateConflict) || errors.Is(err, ErrInvalidRealEstate) {
				t.Fatalf("a sequence gap must not be reported to the caller as their mistake: %v", err)
			}
			if !strings.Contains(err.Error(), "000013") {
				t.Errorf("the message must point at the repair, got %q", err)
			}
		})
	}
}

// The payment rhythm goes with the yield, and both columns are nullable: an
// asset stored before the rule carries neither. Demanding them on a patch would
// freeze those assets, including the patch that fills them in.
func TestPaymentRhythmRequiredOnCreateOnly(t *testing.T) {
	config := func() *server.RealEstateConfigurationInput {
		return &server.RealEstateConfigurationInput{
			TotalShares: "10", PricePerShare: "1", CurrencyCode: "EUR",
		}
	}

	t.Run("a create must name it", func(t *testing.T) {
		req := validRequest()
		req.Configuration = config()

		_, err := toWriteDTO(req, writeCreate)
		if err == nil {
			t.Fatal("a configuration was created without a payment rhythm")
		}
		if !strings.Contains(err.Error(), "payment_frequency") {
			t.Errorf("the missing field is not named: %v", err)
		}
	})

	t.Run("a patch of an asset that never had one is accepted", func(t *testing.T) {
		req := validRequest()
		req.Configuration = config()

		in, err := toWriteDTO(req, writePatch)
		if err != nil {
			t.Fatalf("a legacy asset became unpatchable: %v", err)
		}
		if in.SharesConfig.PaymentFrequency != nil {
			t.Errorf("a rhythm was invented: %v", *in.SharesConfig.PaymentFrequency)
		}
	})

	t.Run("a negative value is refused in both modes", func(t *testing.T) {
		for _, mode := range []writeMode{writeCreate, writePatch} {
			req := validRequest()
			req.Configuration = config()
			req.Configuration.PaymentFrequency = -1
			req.Configuration.PaymentFrequencyTypeId = 1

			if _, err := toWriteDTO(req, mode); err == nil {
				t.Errorf("a negative frequency was accepted in mode %v", mode)
			}
		}
	})
}

// The per-investor cap becomes the MaxBalance setting of the token, so every
// value the module could not hold is refused here, as a 400 naming the field.
// Letting it through would end on constraint I10 — a 500 — or, for a
// fractional value, on NUMERIC(20,0) rounding it away without a word.
func TestMaxSharesPerInvestorValidation(t *testing.T) {
	tests := []struct {
		name    string
		value   *string
		valid   bool
		want    string // stored value, "" when absent
		message string // part of the error, when refused
	}{
		{"absent means no cap", nil, true, "", ""},
		{"blank means no cap", strPtrT(""), true, "", ""},
		{"a cap under the total", strPtrT("50"), true, "50", ""},
		{"a cap equal to the total", strPtrT("1500"), true, "1500", ""},
		{"zero", strPtrT("0"), false, "", "greater than zero"},
		{"negative", strPtrT("-1"), false, "", "greater than zero"},
		{"half a share", strPtrT("1.5"), false, "", "whole number"},
		{"not a number", strPtrT("abc"), false, "", "max_shares_per_investor"},
		{"above the total", strPtrT("1501"), false, "", "cannot exceed total shares"},
	}

	for _, tt := range tests {
		for _, mode := range []writeMode{writeCreate, writePatch} {
			t.Run(tt.name, func(t *testing.T) {
				req := completeRequest()
				req.Configuration.TotalShares = "1500"
				req.Configuration.MaxSharesPerInvestor = tt.value

				in, err := toWriteDTO(req, mode)

				if !tt.valid {
					if !errors.Is(err, ErrInvalidRealEstate) {
						t.Fatalf("want ErrInvalidRealEstate, got %v", err)
					}
					if !strings.Contains(err.Error(), tt.message) {
						t.Errorf("error %q does not say %q", err, tt.message)
					}
					return
				}

				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				got := in.SharesConfig.MaxSharesPerInvestor
				if tt.want == "" {
					if got.Valid {
						t.Errorf("an absent cap was stored as %s", got.Decimal)
					}
					return
				}
				if !got.Valid || got.Decimal.String() != tt.want {
					t.Errorf("cap = %v; want %s", got, tt.want)
				}
			})
		}
	}
}

func capConfig(totalShares, maxSharesPerInvestor string) *database.RealEstateSharesConfigWriteDTO {
	c := config(totalShares)
	if maxSharesPerInvestor != "" {
		c.MaxSharesPerInvestor = nullDec(maxSharesPerInvestor)
	}

	return c
}

// The cap lives on-chain once the token is deployed, like total_shares: a
// change in the database alone would make it disagree with the module that
// actually refuses the transfers.
func TestCheckSharesConfigChangeFreezesTheCap(t *testing.T) {
	tokenID := 42

	tests := []struct {
		name     string
		state    database.RealEstateGuardStateDTO
		in       *database.RealEstateSharesConfigWriteDTO
		conflict bool
	}{
		{
			name:  "a draft can change its cap",
			state: database.RealEstateGuardStateDTO{TotalShares: nullDec("1500"), MaxSharesPerInvestor: nullDec("50")},
			in:    capConfig("1500", "60"),
		},
		{
			name:  "a draft can drop its cap",
			state: database.RealEstateGuardStateDTO{TotalShares: nullDec("1500"), MaxSharesPerInvestor: nullDec("50")},
			in:    capConfig("1500", ""),
		},
		{
			name:  "an asset with orders but no token can still change it",
			state: database.RealEstateGuardStateDTO{ReservedShares: 10, TotalShares: nullDec("1500"), MaxSharesPerInvestor: nullDec("50")},
			in:    capConfig("1500", "60"),
		},
		{
			name:     "a tokenized asset cannot raise it",
			state:    database.RealEstateGuardStateDTO{TokenId: &tokenID, TotalShares: nullDec("1500"), MaxSharesPerInvestor: nullDec("50")},
			in:       capConfig("1500", "60"),
			conflict: true,
		},
		{
			name:     "a tokenized asset cannot drop it",
			state:    database.RealEstateGuardStateDTO{TokenId: &tokenID, TotalShares: nullDec("1500"), MaxSharesPerInvestor: nullDec("50")},
			in:       capConfig("1500", ""),
			conflict: true,
		},
		{
			name:  "a tokenized asset accepts the same cap sent back",
			state: database.RealEstateGuardStateDTO{TokenId: &tokenID, TotalShares: nullDec("1500"), MaxSharesPerInvestor: nullDec("50")},
			in:    capConfig("1500", "50.0"),
		},
		{
			// Tokens deployed before the cap existed carry none: they must stay
			// patchable as long as the patch does not invent one.
			name:  "a legacy tokenized asset without cap stays editable",
			state: database.RealEstateGuardStateDTO{TokenId: &tokenID, TotalShares: nullDec("1500")},
			in:    capConfig("1500", ""),
		},
		{
			name:     "a legacy tokenized asset cannot gain a cap off-chain",
			state:    database.RealEstateGuardStateDTO{TokenId: &tokenID, TotalShares: nullDec("1500")},
			in:       capConfig("1500", "50"),
			conflict: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkSharesConfigChange(tt.state, tt.in)

			if tt.conflict {
				if !errors.Is(err, ErrRealEstateConflict) {
					t.Fatalf("want ErrRealEstateConflict, got %v", err)
				}
				if !strings.Contains(err.Error(), "max_shares_per_investor") {
					t.Errorf("the frozen field is not named: %v", err)
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

// Every write path rebuilds the asset from what is stored: a patch merges onto
// toWriteRequest(current), and publication reads its requirements from the
// same. A cap that does not survive the round trip is erased by the first
// unrelated patch, and makes every publication answer 409.
func TestCapSurvivesTheWritePaths(t *testing.T) {
	stored := database.RealEstateDTO{
		Title: strPtrT("Villa Belair"),
		SharesConfig: &database.RealEstateSharesConfigDTO{
			TotalShares:          nullDec("1500"),
			PricePerShare:        nullDec("199.99"),
			CurrencyCode:         strPtrT("EUR"),
			MaxSharesPerInvestor: nullDec("50"),
		},
	}

	t.Run("toWriteRequest carries it", func(t *testing.T) {
		got := toWriteRequest(stored).Configuration.MaxSharesPerInvestor
		if got == nil || *got != "50" {
			t.Fatalf("cap = %v; want \"50\"", got)
		}
	})

	t.Run("an absent cap stays absent", func(t *testing.T) {
		none := database.RealEstateDTO{SharesConfig: &database.RealEstateSharesConfigDTO{TotalShares: nullDec("1500")}}
		if got := toWriteRequest(none).Configuration.MaxSharesPerInvestor; got != nil {
			t.Fatalf("a cap was invented: %q", *got)
		}
	})

	t.Run("the read model exposes it", func(t *testing.T) {
		got := toServerRealEstateSummary(stored).Configuration.MaxSharesPerInvestor
		if got == nil || *got != "50" {
			t.Fatalf("cap = %v; want \"50\"", got)
		}
	})

	current := toWriteRequest(stored)

	t.Run("a patch that never mentions it keeps it", func(t *testing.T) {
		got := applyPatch(current, server.RealEstatePatchRequest{
			Configuration: &server.RealEstateConfigurationPatch{PricePerShare: strPtrT("250")},
		})
		if c := got.Configuration.MaxSharesPerInvestor; c == nil || *c != "50" {
			t.Fatalf("cap lost by an unrelated patch: %v", c)
		}
	})

	t.Run("a patch can change it", func(t *testing.T) {
		got := applyPatch(current, server.RealEstatePatchRequest{
			Configuration: &server.RealEstateConfigurationPatch{MaxSharesPerInvestor: strPtrT("60")},
		})
		if c := got.Configuration.MaxSharesPerInvestor; c == nil || *c != "60" {
			t.Fatalf("cap not applied: %v", c)
		}
	})

	t.Run("an empty string removes it", func(t *testing.T) {
		got := applyPatch(current, server.RealEstatePatchRequest{
			Configuration: &server.RealEstateConfigurationPatch{MaxSharesPerInvestor: strPtrT("")},
		})
		in, err := toWriteDTO(got, writePatch)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if in.SharesConfig.MaxSharesPerInvestor.Valid {
			t.Errorf("cap not removed: %s", in.SharesConfig.MaxSharesPerInvestor.Decimal)
		}
	})
}
