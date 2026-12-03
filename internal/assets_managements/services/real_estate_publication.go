package services

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	"github.com/TookenOrg/tooken-services/internal/assets_managements/database"
)

// publicationRequirements is the single definition of a record complete enough
// to be shown to an investor.
//
// It is deliberately one list, consulted from the two places that need it — the
// publication, which refuses without it, and the patch, which refuses to strip
// a published asset of it. A second list would drift from this one, and the
// drift would show up as an asset visible on the site that the tokenization
// then refuses.
//
// What it demands, and why:
//
//   - the economics (shares, price, currency, yield and the rhythm it is paid
//     at): without them there is no
//     offer, only a photograph. An investor cannot evaluate, and the front has
//     nothing to put on the card;
//   - the issuer: an offer is made by a legal vehicle. Publishing one without
//     naming it is the kind of shortcut a regulator asks about;
//   - a description and a visual: a listing with neither is not browsable.
//
// Naming an issuer is not enough — it must also still stand behind the offer.
// That condition is checked by issuerStandsBehind rather than here: it is not a
// field the record is missing but the state of another record, and reading it
// costs a round trip this pure function is called too often to afford.
//
// Surface is deliberately absent: it helps compare assets, it does not prevent
// the offer from being understood, and demanding it would push a manager to
// invent a number to get past the check.
func publicationRequirements(in database.RealEstateWriteDTO) []string {
	var missing []string

	if in.IssuerId == nil {
		missing = append(missing, "issuer_id")
	}

	if strings.TrimSpace(derefString(in.Description)) == "" {
		missing = append(missing, "description")
	}

	// Either source of a visual is accepted: the gallery is the model going
	// forward, imageurl is what the assets created before it still carry.
	if len(in.Media) == 0 && strings.TrimSpace(derefString(in.Imageurl)) == "" {
		missing = append(missing, "media")
	}

	c := in.SharesConfig
	if c == nil {
		return append(missing,
			"configuration.total_shares",
			"configuration.max_shares_per_investor",
			"configuration.price_per_share",
			"configuration.currency_code",
			"configuration.yield",
			"configuration.payment_frequency",
			"configuration.payment_frequency_type_id",
		)
	}

	// The values are already known to be positive when present — toWriteDTO
	// refuses zero and negative. What is checked here is that they are there.
	if !c.TotalShares.IsPositive() {
		missing = append(missing, "configuration.total_shares")
	}
	if !c.MaxSharesPerInvestor.Decimal.IsPositive() {
		missing = append(missing, "configuration.max_shares_per_investor")
	}
	if !c.PricePerShare.IsPositive() {
		missing = append(missing, "configuration.price_per_share")
	}
	if strings.TrimSpace(c.CurrencyCode) == "" {
		missing = append(missing, "configuration.currency_code")
	}
	if !c.Yield.Valid {
		missing = append(missing, "configuration.yield")
	}
	// A yield with no rhythm cannot be compared to another offer, so the two
	// travel together: "4.25 %" is only meaningful next to "paid once a year".
	if c.PaymentFrequency == nil {
		missing = append(missing, "configuration.payment_frequency")
	}
	if c.PaymentFrequencyTypeId == nil {
		missing = append(missing, "configuration.payment_frequency_type_id")
	}

	return missing
}

// issuerStandsBehind reports whether the vehicle named by an asset is still
// active, and therefore able to carry an offer.
//
// An asset with no issuer at all is not this function's business:
// publicationRequirements already reports issuer_id as missing, and saying it
// twice in two different words would only make the answer harder to act on.
//
// An issuer_id pointing at nothing is treated as "does not stand behind"
// rather than as a failure: the foreign key makes it impossible, and if the row
// vanished anyway, refusing to publish is the safe reading.
func issuerStandsBehind(ctx context.Context, issuerID *int) (bool, error) {
	if issuerID == nil {
		return true, nil
	}

	status, err := database.GetIssuerStatus(ctx, *issuerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}

	return status == database.IssuerStatusActive, nil
}

// checkFundraisingPayoutWallet refuses to strip an asset currently open for
// fundraising of its effective payout wallet (either by clearing the asset
// override when the issuer has no default wallet, or by moving the asset onto
// an issuer without a default wallet when no asset override is set).
func checkFundraisingPayoutWallet(ctx context.Context, statusID int, current database.RealEstateDTO, after database.RealEstateWriteDTO) error {
	return checkFundraisingPayoutWalletWithLookup(statusID, current, after, func(issuerID int) (database.IssuerDTO, error) {
		return database.GetIssuerById(ctx, issuerID)
	})
}

func checkFundraisingPayoutWalletWithLookup(
	statusID int,
	current database.RealEstateDTO,
	after database.RealEstateWriteDTO,
	lookupIssuer func(int) (database.IssuerDTO, error),
) error {
	if statusID != database.StatusFundraising || effectivePayoutWallet(current) == nil {
		return nil
	}

	if after.SharesConfig != nil && after.SharesConfig.PayoutWalletAddress != nil {
		return nil
	}

	if after.IssuerId != nil {
		issuer, err := lookupIssuer(*after.IssuerId)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		if issuer.WalletAddress != nil && strings.TrimSpace(*issuer.WalletAddress) != "" {
			return nil
		}
	}

	return missingFieldsConflict(
		"an asset in fundraising cannot lose its payout wallet",
		[]string{"configuration.payout_wallet_address"})
}

// checkIssuerAttachment guards the two conditions a write must satisfy when it
// points an asset at a vehicle.
//
// Both are keyed on a CHANGE of issuer, for the reason checkStillPublishable
// already establishes: an asset attached to a vehicle that has since been
// withdrawn must stay editable, or every patch would be refused — including the
// one moving it to a vehicle that does stand behind it.
//
// Two conditions, deliberately separate:
//
//   - dissolved is refused whatever the asset's status. Dissolution is not a
//     suspension: the company has been liquidated and no longer exists, so even
//     a draft attached to it describes shares of nothing, and it could never be
//     published afterwards — a dead end offered as a valid choice.
//   - merely not active is refused only for an asset investors can see. That is
//     the mirror of the guard refusing to withdraw an issuer carrying published
//     assets: the same forbidden state, reached from the other side.
//
// An asset that keeps its issuer, or that names none, costs no round trip: the
// answer cannot depend on a record the write does not touch.
//
// A published asset whose issuer has since been withdrawn stays visible, which
// is a deliberate gap: the invariant held here is the one on ENTRY. Taking such
// assets off the market is wanted but not yet decided.
func checkIssuerAttachment(ctx context.Context, statusID int, before, after database.RealEstateWriteDTO) error {
	return checkIssuerAttachmentWithLookup(statusID, before, after, func(issuerID int) (int, error) {
		return database.GetIssuerStatus(ctx, issuerID)
	})
}

func checkIssuerAttachmentWithLookup(
	statusID int,
	before, after database.RealEstateWriteDTO,
	lookupStatus func(int) (int, error),
) error {
	if samePtrInt(before.IssuerId, after.IssuerId) || after.IssuerId == nil {
		return nil
	}

	status, err := lookupStatus(*after.IssuerId)
	if err != nil {
		// The foreign key makes a dangling issuer_id impossible; if the row
		// vanished anyway, the write itself fails on it and says so, which is a
		// better message than one invented here.
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}

	if status == database.IssuerStatusDissolved {
		return conflict("this issuer is dissolved and can no longer carry an asset")
	}

	if publicStatuses[statusID] && status != database.IssuerStatusActive {
		return conflict("a published asset cannot be moved onto an issuer that is not active")
	}

	return nil
}

func samePtrInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}

func derefString(v *string) string {
	if v == nil {
		return ""
	}

	return *v
}

// publicStatuses are the states in which investors can see the asset. Taken
// from is_public of migration 000006; a CHECK cannot query the referential, and
// neither can this code without a round trip on every write.
var publicStatuses = map[int]bool{3: true, 4: true, 5: true, 6: true}

// checkStillPublishable refuses a change that would take away from a visible
// asset something investors rely on.
//
// Refusing is the deliberate choice over silently sending the asset back to
// draft: an asset can be under an ongoing fundraising, and taking it off the
// site because a field was cleared by mistake is far more brutal than asking
// for the field back.
//
// What is compared is before and after, not the result alone. Assets published
// before these requirements existed do not satisfy them, and judging only the
// result would freeze them: every patch would be refused, including the one
// that completes them. Only a requirement that was met and no longer is counts
// as a loss.
func checkStillPublishable(statusID int, before, after database.RealEstateWriteDTO) error {
	if !publicStatuses[statusID] {
		return nil
	}

	alreadyMissing := make(map[string]bool)
	for _, field := range publicationRequirements(before) {
		alreadyMissing[field] = true
	}

	var lost []string
	for _, field := range publicationRequirements(after) {
		if !alreadyMissing[field] {
			lost = append(lost, field)
		}
	}

	if len(lost) > 0 {
		return missingFieldsConflict(
			"a published asset cannot lose what investors rely on", lost)
	}

	return nil
}

// PublishRealEstate makes a draft visible to investors.
//
// The completeness of the STORED asset is what is checked, not of a payload:
// publication is a decision taken on the record as it is, possibly long after
// it was filled in, possibly by someone else.
func (s *Service) PublishRealEstate(ctx context.Context, id int) (server.RealEstate, error) {
	current, err := database.GetRealEstateById(ctx, id, true)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, ErrRealEstateNotFound
		}
		return server.RealEstate{}, err
	}

	state, err := database.GetRealEstateGuardState(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, ErrRealEstateNotFound
		}
		return server.RealEstate{}, err
	}

	// A deleted asset does not exist for anyone, so it cannot be resurrected by
	// publishing it.
	if state.Deleted {
		return server.RealEstate{}, ErrRealEstateNotFound
	}

	if state.StatusId > database.StatusPublished {
		return server.RealEstate{}, conflict(
			"an asset currently published cannot be published again")
	}

	// Reusing the write path to read the stored asset keeps one definition of
	// what an asset is made of. writePatch, not writeCreate: an asset stored
	// before those rules existed must still be publishable once completed.
	in, err := toWriteDTO(toWriteRequest(current), writePatch)
	if err != nil {
		return server.RealEstate{}, err
	}

	if missing := publicationRequirements(in); len(missing) > 0 {
		return server.RealEstate{}, missingFieldsConflict(
			"this asset is not complete enough to be published", missing)
	}

	// Naming a vehicle is not enough: it has to still stand behind the offer.
	// Publishing under a suspended or dissolved issuer would show investors an
	// offer nothing backs — the mirror image of the guard that refuses to
	// withdraw an issuer carrying published assets.
	standing, err := issuerStandsBehind(ctx, in.IssuerId)
	if err != nil {
		return server.RealEstate{}, err
	}
	if !standing {
		return server.RealEstate{}, conflict(
			"the issuer of this asset is not active; activate it before publishing")
	}

	// Deploy onchain first to avoid inconsistencies between the onchain state and the database.
	// if the token deployment fails, we should not proceed with publishing in the database and real estate stays draft.
	tokenID, err := s.tokenForPublication(ctx, id, in.Title, state.TokenId,
		in.SharesConfig.TotalShares, in.SharesConfig.MaxSharesPerInvestor.Decimal)
	if err != nil {
		return server.RealEstate{}, err
	}

	// Publishing an already published asset changes nothing and is not an
	// error: two managers clicking the same button must not produce a failure.
	if err := database.PublishRealEstate(ctx, id, tokenID); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, translateWriteError(err)
		}
		return s.afterLostPublishRace(ctx, id)
	}

	return s.GetRealEstateById(ctx, id, true)
}

func (s *Service) afterLostPublishRace(ctx context.Context, id int) (server.RealEstate, error) {
	state, err := database.GetRealEstateGuardState(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, ErrRealEstateNotFound
		}
		return server.RealEstate{}, err
	}
	if state.Deleted {
		return server.RealEstate{}, ErrRealEstateNotFound
	}
	if state.StatusId == database.StatusPublished {
		return s.GetRealEstateById(ctx, id, true)
	}
	if state.StatusId < database.StatusPublished {
		current, readErr := database.GetRealEstateById(ctx, id, true)
		if readErr == nil {
			if in, dtoErr := toWriteDTO(toWriteRequest(current), writePatch); dtoErr == nil {
				if standing, stErr := issuerStandsBehind(ctx, in.IssuerId); stErr == nil && !standing {
					return server.RealEstate{}, conflict(
						"the issuer of this asset is not active; activate it before publishing")
				}
			}
		}
	}
	return server.RealEstate{}, conflict(
		"an asset currently published cannot be published again")
}

// OpenFundraisingRealEstate opens the subscription of a published asset.
// It is a plain write: the token was bound at publication, so nothing reaches
// the chain here.
func (s *Service) OpenFundraisingRealEstate(ctx context.Context, id int) (server.RealEstate, error) {
	current, err := database.GetRealEstateById(ctx, id, true)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, ErrRealEstateNotFound
		}
		return server.RealEstate{}, err
	}

	state, err := database.GetRealEstateGuardState(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, ErrRealEstateNotFound
		}
		return server.RealEstate{}, err
	}

	// A deleted asset does not exist for anyone, so its fundraising cannot be
	// opened either.
	if state.Deleted {
		return server.RealEstate{}, ErrRealEstateNotFound
	}

	// Two managers clicking the same button must not produce a failure.
	if state.StatusId == database.StatusFundraising {
		return s.GetRealEstateById(ctx, id, true)
	}

	if state.StatusId != database.StatusPublished {
		return server.RealEstate{}, conflict(
			"an asset currently not published cannot be opened for fundraising")
	}

	in, err := toWriteDTO(toWriteRequest(current), writePatch)
	if err != nil {
		return server.RealEstate{}, err
	}

	// The issuer may have been suspended since publication. Opening a
	// subscription under a vehicle that can no longer issue would collect money
	// for shares nobody can deliver.
	standing, err := issuerStandsBehind(ctx, in.IssuerId)
	if err != nil {
		return server.RealEstate{}, err
	}
	if !standing {
		return server.RealEstate{}, conflict(
			"the issuer of this asset is not active; activate it before opening the fundraising")
	}

	if effectivePayoutWallet(current) == nil {
		return server.RealEstate{}, missingFieldsConflict(
			"this asset has no payout wallet configured on the asset or its issuer",
			[]string{"configuration.payout_wallet_address"})
	}

	if err := database.OpenFundraisingRealEstate(ctx, id); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, translateWriteError(err)
		}
		// No row matched: the asset moved between the read above and the
		// write. Read it again to answer for the state it is actually in.
		return s.afterLostFundraisingRace(ctx, id)
	}

	return s.GetRealEstateById(ctx, id, true)
}

// afterLostFundraisingRace answers a call whose UPDATE matched no row. Another
// manager opening the same asset is the common case and is not an error; any
// other move (deleted, funded) is reported for what it is.
func (s *Service) afterLostFundraisingRace(ctx context.Context, id int) (server.RealEstate, error) {
	state, err := database.GetRealEstateGuardState(ctx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return server.RealEstate{}, ErrRealEstateNotFound
		}
		return server.RealEstate{}, err
	}
	if state.Deleted {
		return server.RealEstate{}, ErrRealEstateNotFound
	}
	if state.StatusId == database.StatusFundraising {
		return s.GetRealEstateById(ctx, id, true)
	}
	if state.StatusId == database.StatusPublished {
		current, readErr := database.GetRealEstateById(ctx, id, true)
		if readErr == nil {
			in, dtoErr := toWriteDTO(toWriteRequest(current), writePatch)
			if dtoErr == nil {
				if standing, stErr := issuerStandsBehind(ctx, in.IssuerId); stErr == nil && !standing {
					return server.RealEstate{}, conflict(
						"the issuer of this asset is not active; activate it before opening the fundraising")
				}
			}
			if effectivePayoutWallet(current) == nil {
				return server.RealEstate{}, missingFieldsConflict(
					"this asset has no payout wallet configured on the asset or its issuer",
					[]string{"configuration.payout_wallet_address"})
			}
		}
	}
	return server.RealEstate{}, conflict(
		"the asset changed while its fundraising was being opened and is no longer published")
}
