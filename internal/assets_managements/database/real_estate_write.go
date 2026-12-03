package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/utils"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var (
	// ErrIssuerDissolved reports that the target issuer became dissolved before
	// the asset write acquired its row lock.
	ErrIssuerDissolved = errors.New("issuer is dissolved")

	// ErrSupplyRecheckRequired reports that a share-burn reversal completed on
	// the asset after the caller inspected on-chain totalSupply, requiring the
	// caller to re-read totalSupply before marking the asset funded.
	ErrSupplyRecheckRequired = errors.New("share supply recheck required after concurrent reversal")

	errIssuerMovedBeforeLock = errors.New("asset issuer changed before row lock was acquired")
)

// ReadDatabaseClock returns PostgreSQL clock_timestamp() so callers comparing
// external observations against transactional row timestamps never suffer clock
// skew between the Go process and the database server.
func ReadDatabaseClock(ctx context.Context) (time.Time, error) {
	var now time.Time
	if err := globals.DB.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("read database clock: %w", err)
	}
	return now, nil
}

// Write side of ass.real_estate.
//
// An asset is spread over five tables. Writing them one statement at a time
// would let a failure halfway through leave an asset without its address or,
// worse, without its share configuration: readable, priced at nothing, and
// impossible to tell apart from a legitimately incomplete draft. Every write
// here runs in a single transaction.
//
// Amounts and measures are decimal.Decimal all the way to the driver. Passing
// a float64 would put back the rounding that migration 000001 and the DTOs were
// written to remove.

// StatusDraft is where an asset starts when its record is not complete enough
// to be shown to an investor. It is not public, so the trigger of migration
// 000006 derives active = false from it.
const StatusDraft = 1

// StatusPublished is the status of an asset offered to investors. A manager who
// creates a complete asset gets it directly, without a publication step nobody
// asked for; an incomplete one waits in StatusDraft. The trigger of migration
// 000006 derives active = true from it, so nothing else has to be set.
const StatusPublished = 3

// StatusFundraising is the status of an asset that is currently raising funds from investors.
const StatusFundraising = 4

// StatusFunded is the status of an asset whose shares are all issued: the
// primary market is over and no order is accepted any more.
const StatusFunded = 5

// StatusCancelled is the status a soft-deleted asset carries. Constraint
// real_estate_deleted_status_ck (migration 000011) forbids any other.
const StatusCancelled = 7

// RealEstateWriteDTO is the whole asset as accepted by a write.
//
// Every optional section is a pointer: nil means "this asset has no such
// section", which a write must translate into the absence of a row, not into a
// row full of NULLs.
type RealEstateWriteDTO struct {
	Title        string
	Description  *string
	Imageurl     *string
	EstateTypeId *int
	IssuerId     *int

	// nil means the asset has no address row. A create always supplies one;
	// a patch may leave an inherited asset without any, and refusing the write
	// would make such an asset impossible to edit at all.
	Address       *RealEstateAddressWriteDTO
	Specification *RealEstateSpecificationWriteDTO
	SharesConfig  *RealEstateSharesConfigWriteDTO
	Media         []RealEstateMediaWriteDTO
}

type RealEstateAddressWriteDTO struct {
	Street           string
	StreetComplement *string
	PostalCode       string
	City             string
	Region           *string
	CountryCode      string
	Latitude         decimal.NullDecimal
	Longitude        decimal.NullDecimal
}

type RealEstateSpecificationWriteDTO struct {
	SurfaceArea    decimal.NullDecimal
	LotSize        decimal.NullDecimal
	PoolSize       decimal.NullDecimal
	TerraceSize    decimal.NullDecimal
	BedroomNumber  *int
	BathroomNumber *int
	BuiltYear      *int
	EnergyClass    *string
	GesClass       *string
}

// RealEstateSharesConfigWriteDTO carries no TotalValuation: the column is
// GENERATED ALWAYS and PostgreSQL rejects any attempt to write it. The
// derivation lives in one place, which is why the three values can never
// disagree.
type RealEstateSharesConfigWriteDTO struct {
	TotalShares            decimal.Decimal
	PricePerShare          decimal.Decimal
	CurrencyCode           string
	Yield                  decimal.NullDecimal
	PaymentFrequency       *int
	PaymentFrequencyTypeId *int
	MinInvestment          decimal.NullDecimal
	MaxInvestment          decimal.NullDecimal
	EntryFeeRate           decimal.NullDecimal
	MgmtFeeRate            decimal.NullDecimal
	ExitFeeRate            decimal.NullDecimal
	MaxSharesPerInvestor   decimal.NullDecimal
	CompartmentRef         *string
	PayoutWalletAddress    *string
}

type RealEstateMediaWriteDTO struct {
	Url       string
	AltText   *string
	MediaType string
	Position  int
	IsCover   bool
}

// RealEstateGuardStateDTO is everything a business rule needs to decide whether
// a write is allowed, read in one query.
//
// Deleted is separate from StatusId because a cancelled asset and a deleted one
// are not the same thing: the first can be reopened, the second is gone.
type RealEstateGuardStateDTO struct {
	Id                   int
	StatusId             int
	TokenId              *int
	Deleted              bool
	ReservedShares       int64
	TotalShares          decimal.NullDecimal
	MaxSharesPerInvestor decimal.NullDecimal
}

// GetRealEstateGuardState reads the state a write must be checked against.
//
// It ignores active and status: a manager may perfectly well update a draft,
// and the caller needs to know that a deleted asset exists in order to answer
// 404 rather than pretend the write succeeded.
func GetRealEstateGuardState(ctx context.Context, id int) (RealEstateGuardStateDTO, error) {
	return getRealEstateGuardStateQ(ctx, globals.DB, id)
}

func getRealEstateGuardStateQ(ctx context.Context, q rowQueryer, id int) (RealEstateGuardStateDTO, error) {
	const query = `
SELECT re.id,
       re.status_id,
       re.token_id,
       re.deleted_at IS NOT NULL AS deleted,
       COALESCE(sold.reserved, 0)::bigint AS reserved,
       conf.total_shares,
       conf.max_shares_per_investor
FROM ass.real_estate re
LEFT JOIN ass.real_estate_shares_config conf
    ON conf.real_estate_id = re.id
` + reservedByAsset + `
WHERE re.id = $1
`

	var s RealEstateGuardStateDTO
	err := q.QueryRowContext(ctx, query, id).Scan(
		&s.Id, &s.StatusId, &s.TokenId, &s.Deleted, &s.ReservedShares, &s.TotalShares, &s.MaxSharesPerInvestor,
	)
	if err != nil {
		return RealEstateGuardStateDTO{}, err
	}

	return s, nil
}

// inAssetIssuerLockTx acquires row locks following the canonical hierarchy
// ass.issuer (ascending id) -> ass.real_estate before running fn. If the
// asset's issuer_id changed between the non-locking pre-read and acquiring the
// asset lock, the transaction rolls back and retries with the updated issuer
// set so lock order is never inverted.
func inAssetIssuerLockTx(ctx context.Context, realEstateID int, extraIssuerIDs []int, fn func(tx *sql.Tx) error) error {
	candidateSet := make(map[int]bool, len(extraIssuerIDs)+2)
	for _, id := range extraIssuerIDs {
		if id > 0 {
			candidateSet[id] = true
		}
	}

	var hintedIssuer sql.NullInt64
	err := globals.DB.QueryRowContext(ctx, `SELECT issuer_id FROM ass.real_estate WHERE id = $1`, realEstateID).Scan(&hintedIssuer)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read asset %d issuer hint: %w", realEstateID, err)
	}
	if hintedIssuer.Valid && hintedIssuer.Int64 > 0 {
		candidateSet[int(hintedIssuer.Int64)] = true
	}

	for attempt := 0; attempt < 3; attempt++ {
		sortedIssuers := make([]int32, 0, len(candidateSet))
		for id := range candidateSet {
			sortedIssuers = append(sortedIssuers, int32(id))
		}
		sort.Slice(sortedIssuers, func(i, j int) bool { return sortedIssuers[i] < sortedIssuers[j] })

		var newlyObservedIssuer int
		txErr := utils.InTransaction(ctx, func(tx *sql.Tx) error {
			if len(sortedIssuers) > 0 {
				rows, err := tx.QueryContext(ctx, `
					SELECT id
					FROM ass.issuer
					WHERE id = ANY($1)
					ORDER BY id ASC
					FOR UPDATE
				`, pq.Array(sortedIssuers))
				if err != nil {
					return fmt.Errorf("lock issuers for asset %d: %w", realEstateID, err)
				}
				for rows.Next() {
					var lockedID int
					if err := rows.Scan(&lockedID); err != nil {
						_ = rows.Close()
						return fmt.Errorf("scan locked issuer for asset %d: %w", realEstateID, err)
					}
				}
				if err := rows.Err(); err != nil {
					_ = rows.Close()
					return fmt.Errorf("iterate locked issuers for asset %d: %w", realEstateID, err)
				}
				if err := rows.Close(); err != nil {
					return fmt.Errorf("close locked issuers for asset %d: %w", realEstateID, err)
				}
			}

			var actualIssuer sql.NullInt64
			if err := tx.QueryRowContext(ctx, `SELECT issuer_id FROM ass.real_estate WHERE id = $1 FOR UPDATE`, realEstateID).Scan(&actualIssuer); err != nil {
				return err
			}
			if actualIssuer.Valid && actualIssuer.Int64 > 0 && !candidateSet[int(actualIssuer.Int64)] {
				newlyObservedIssuer = int(actualIssuer.Int64)
				return errIssuerMovedBeforeLock
			}

			return fn(tx)
		})
		if errors.Is(txErr, errIssuerMovedBeforeLock) {
			candidateSet[newlyObservedIssuer] = true
			continue
		}
		return txErr
	}

	return fmt.Errorf("lock asset %d with issuer: concurrent issuer reassignments exceeded retry budget", realEstateID)
}

// CreateRealEstate inserts the asset and all its sections, and returns the new
// identifier.
// The status is decided by the service, from the completeness of the payload.
// published_at only makes sense for an asset that is actually published, so a
// draft is created without one.
func CreateRealEstate(ctx context.Context, in RealEstateWriteDTO, statusID int) (id int, err error) {
	err = utils.InTransaction(ctx, func(tx *sql.Tx) error {
		if in.IssuerId != nil && *in.IssuerId > 0 {
			var issuerStatus int
			lockErr := tx.QueryRowContext(ctx, `SELECT status_id FROM ass.issuer WHERE id = $1 FOR UPDATE`, *in.IssuerId).Scan(&issuerStatus)
			if lockErr != nil && !errors.Is(lockErr, sql.ErrNoRows) {
				return fmt.Errorf("lock issuer %d for create real estate: %w", *in.IssuerId, lockErr)
			}
			if lockErr == nil && issuerStatus == IssuerStatusDissolved {
				return ErrIssuerDissolved
			}
		}

		const query = `
INSERT INTO ass.real_estate (title, description, imageurl, estate_type, issuer_id, status_id, published_at)
VALUES ($1, $2, $3, $4, $5, $6, CASE WHEN $7 THEN now() END)
RETURNING id
`

		if err := tx.QueryRowContext(ctx, query,
			in.Title, in.Description, in.Imageurl, in.EstateTypeId, in.IssuerId, statusID,
			// A boolean rather than a second status parameter: comparing $6 with
			// itself left PostgreSQL unable to deduce one type for it.
			statusID == StatusPublished,
		).Scan(&id); err != nil {
			return fmt.Errorf("insert real estate: %w", err)
		}

		return writeSections(ctx, tx, id, in)
	})
	if err != nil {
		return 0, err
	}

	return id, nil
}

// UpdateRealEstate replaces the asset and its sections.
//
// It takes the asset in its entirety, already merged by the caller: the
// sections are deleted then reinserted rather than updated in place, which is
// the only form that can express "this asset now has no specification". The
// number of rows involved is a handful.
//
// It reports sql.ErrNoRows when the asset does not exist or was deleted, so a
// caller can answer 404 without a second round trip.
func UpdateRealEstate(ctx context.Context, id int, in RealEstateWriteDTO) error {
	var extra []int
	if in.IssuerId != nil && *in.IssuerId > 0 {
		extra = []int{*in.IssuerId}
	}
	return inAssetIssuerLockTx(ctx, id, extra, func(tx *sql.Tx) error {
		return applyRealEstateUpdateTx(ctx, tx, id, in)
	})
}

// UpdateRealEstateChecked locks the asset and its old/new issuer rows in
// canonical order, reads the asset and its guard state on fresh READ COMMITTED
// snapshots inside the transaction, runs build to validate business invariants,
// and applies the update atomically.
func UpdateRealEstateChecked(
	ctx context.Context,
	id int,
	patchedIssuerID *int,
	build func(current RealEstateDTO, state RealEstateGuardStateDTO, getIssuer func(int) (IssuerDTO, error)) (RealEstateWriteDTO, error),
) error {
	var extra []int
	if patchedIssuerID != nil && *patchedIssuerID > 0 {
		extra = []int{*patchedIssuerID}
	}
	return inAssetIssuerLockTx(ctx, id, extra, func(tx *sql.Tx) error {
		state, err := getRealEstateGuardStateQ(ctx, tx, id)
		if err != nil {
			return err
		}
		if state.Deleted {
			return sql.ErrNoRows
		}
		current, err := getRealEstateByIdQ(ctx, tx, id, true)
		if err != nil {
			return err
		}
		in, err := build(current, state, func(issuerID int) (IssuerDTO, error) {
			return getIssuerByIdQ(ctx, tx, issuerID)
		})
		if err != nil {
			return err
		}
		return applyRealEstateUpdateTx(ctx, tx, id, in)
	})
}

func applyRealEstateUpdateTx(ctx context.Context, tx *sql.Tx, id int, in RealEstateWriteDTO) error {
	const query = `
UPDATE ass.real_estate
SET title = $2,
    description = $3,
    imageurl = $4,
    estate_type = $5,
    issuer_id = $6,
    updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
`

	res, err := tx.ExecContext(ctx, query,
		id, in.Title, in.Description, in.Imageurl, in.EstateTypeId, in.IssuerId,
	)
	if err != nil {
		return fmt.Errorf("update real estate: %w", err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}

	for _, table := range []string{
		"ass.real_estate_address",
		"ass.real_estate_specification",
		"ass.real_estate_shares_config",
		"ass.real_estate_media",
	} {
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM "+table+" WHERE real_estate_id = $1", id,
		); err != nil {
			return fmt.Errorf("clear %s: %w", table, err)
		}
	}

	return writeSections(ctx, tx, id, in)
}

// SoftDeleteRealEstate cancels and dates the asset instead of removing it.
//
// Both columns are set in the same statement: constraint
// real_estate_deleted_status_ck rejects a row dated without being cancelled, so
// splitting them in two would fail on the first one. Tokenized assets are
// excluded in SQL so concurrent publication cannot leave a deployed token
// attached to a soft-deleted asset.
//
// Deleting twice reports sql.ErrNoRows: the second call changes nothing, and
// saying so is more useful than pretending it deleted something.
func SoftDeleteRealEstate(ctx context.Context, id int) error {
	const query = `
UPDATE ass.real_estate
SET status_id = $2,
    deleted_at = now(),
    updated_at = now()
WHERE id = $1
  AND deleted_at IS NULL
  AND token_id IS NULL
`

	res, err := globals.DB.ExecContext(ctx, query, id, StatusCancelled)
	if err != nil {
		return err
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}

	return nil
}

// writeSections inserts the one-to-one tables and the gallery for an asset
// whose row already exists.
func writeSections(ctx context.Context, tx *sql.Tx, id int, in RealEstateWriteDTO) error {
	if err := insertAddress(ctx, tx, id, in.Address); err != nil {
		return err
	}
	if err := insertSpecification(ctx, tx, id, in.Specification); err != nil {
		return err
	}
	if err := insertSharesConfig(ctx, tx, id, in.SharesConfig); err != nil {
		return err
	}

	return insertMedia(ctx, tx, id, in.Media)
}

func insertAddress(ctx context.Context, tx *sql.Tx, id int, a *RealEstateAddressWriteDTO) error {
	if a == nil {
		return nil
	}

	const query = `
INSERT INTO ass.real_estate_address
    (real_estate_id, street, street_complement, postal_code, city, region, country_code, latitude, longitude)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
`

	_, err := tx.ExecContext(ctx, query,
		id, a.Street, a.StreetComplement, a.PostalCode, a.City, a.Region,
		a.CountryCode, a.Latitude, a.Longitude,
	)
	if err != nil {
		return fmt.Errorf("insert address: %w", err)
	}

	return nil
}

func insertSpecification(ctx context.Context, tx *sql.Tx, id int, s *RealEstateSpecificationWriteDTO) error {
	if s == nil {
		return nil
	}

	const query = `
INSERT INTO ass.real_estate_specification
    (real_estate_id, surface_area, lot_size, pool_size, terrace_size,
     bedroom_number, bathroom_number, built_year, energy_class, ges_class)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
`

	_, err := tx.ExecContext(ctx, query,
		id, s.SurfaceArea, s.LotSize, s.PoolSize, s.TerraceSize,
		s.BedroomNumber, s.BathroomNumber, s.BuiltYear, s.EnergyClass, s.GesClass,
	)
	if err != nil {
		return fmt.Errorf("insert specification: %w", err)
	}

	return nil
}

func insertSharesConfig(ctx context.Context, tx *sql.Tx, id int, c *RealEstateSharesConfigWriteDTO) error {
	if c == nil {
		return nil
	}

	const query = `
INSERT INTO ass.real_estate_shares_config
    (real_estate_id, total_shares, price_per_share, currency_code, yield,
     payment_frequency, payment_frequency_type, min_investment, max_investment,
     entry_fee_rate, mgmt_fee_rate, exit_fee_rate, compartment_ref, max_shares_per_investor,
     payout_wallet_address)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
`

	_, err := tx.ExecContext(ctx, query,
		id, c.TotalShares, c.PricePerShare, c.CurrencyCode, c.Yield,
		c.PaymentFrequency, c.PaymentFrequencyTypeId, c.MinInvestment, c.MaxInvestment,
		c.EntryFeeRate, c.MgmtFeeRate, c.ExitFeeRate, c.CompartmentRef, c.MaxSharesPerInvestor,
		c.PayoutWalletAddress,
	)
	if err != nil {
		return fmt.Errorf("insert shares config: %w", err)
	}

	return nil
}

func insertMedia(ctx context.Context, tx *sql.Tx, id int, media []RealEstateMediaWriteDTO) error {
	const query = `
INSERT INTO ass.real_estate_media
    (real_estate_id, url, alt_text, media_type, position, is_cover)
VALUES ($1, $2, $3, $4, $5, $6)
`

	for _, m := range media {
		if _, err := tx.ExecContext(ctx, query,
			id, m.Url, m.AltText, m.MediaType, m.Position, m.IsCover,
		); err != nil {
			return fmt.Errorf("insert media %q: %w", m.Url, err)
		}
	}

	return nil
}

// PublishRealEstate moves an asset to the published status and binds it to the
// token that backs it.
//
// Both columns move in one UPDATE because they describe a single event. Writing
// them separately would open a window in which the asset is already visible to
// investors while it still carries no token.
//
// published_at is only set the first time: it records when investors were first
// shown the asset, which unpublishing and republishing must not rewrite.
// updated_at keeps tracking the last change, so nothing is lost.
//
// token_id follows the same rule for a stronger reason. The token exists on
// chain and investors hold it, so no off-chain write may point the asset at a
// different one; COALESCE makes that impossible to express, whatever a caller
// passes when republishing an asset that is already tokenised. Repointing an
// asset, if it is ever needed, has to be a deliberate statement of its own.
func PublishRealEstate(ctx context.Context, realEstateID, tokenID int) error {
	return inAssetIssuerLockTx(ctx, realEstateID, nil, func(tx *sql.Tx) error {
		var allowed bool
		const guardQuery = `
SELECT EXISTS (
    SELECT 1
    FROM ass.real_estate re
    WHERE re.id = $1
      AND re.deleted_at IS NULL
      AND re.status_id <= $2
      AND (re.status_id = $2
           OR EXISTS (
               SELECT 1
               FROM ass.issuer i
               WHERE i.id = re.issuer_id
                 AND i.status_id = $3
           ))
)
`
		if err := tx.QueryRowContext(ctx, guardQuery, realEstateID, StatusPublished, IssuerStatusActive).Scan(&allowed); err != nil {
			return fmt.Errorf("evaluate publish guard for asset %d: %w", realEstateID, err)
		}
		if !allowed {
			return sql.ErrNoRows
		}

		const query = `
UPDATE ass.real_estate
SET status_id = $2,
    token_id = COALESCE(token_id, $3),
    published_at = COALESCE(published_at, now()),
    updated_at = now()
WHERE id = $1
  AND deleted_at IS NULL
  AND status_id <= $2
`
		res, err := tx.ExecContext(ctx, query, realEstateID, StatusPublished, tokenID)
		if err != nil {
			return err
		}

		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return sql.ErrNoRows
		}

		return nil
	})
}

// OpenFundraisingRealEstate moves a published asset to fundraising.
//
// The issuer and asset rows are locked FOR UPDATE in canonical order before
// verifying on a fresh READ COMMITTED snapshot that the issuer is still active
// and that an effective payout wallet exists. sql.ErrNoRows means "not eligible
// any more", not necessarily "missing" — the caller reads it again.
func OpenFundraisingRealEstate(ctx context.Context, realEstateID int) error {
	return inAssetIssuerLockTx(ctx, realEstateID, nil, func(tx *sql.Tx) error {
		var allowed bool
		const guardQuery = `
SELECT EXISTS (
    SELECT 1
    FROM ass.real_estate re
    JOIN ass.issuer i ON i.id = re.issuer_id
    LEFT JOIN ass.real_estate_shares_config conf ON conf.real_estate_id = re.id
    WHERE re.id = $1
      AND re.deleted_at IS NULL
      AND re.status_id = $2
      AND i.status_id = $3
      AND COALESCE(NULLIF(BTRIM(conf.payout_wallet_address), ''), NULLIF(BTRIM(i.wallet_address), '')) IS NOT NULL
)
`
		if err := tx.QueryRowContext(ctx, guardQuery, realEstateID, StatusPublished, IssuerStatusActive).Scan(&allowed); err != nil {
			return fmt.Errorf("evaluate open fundraising guard for asset %d: %w", realEstateID, err)
		}
		if !allowed {
			return sql.ErrNoRows
		}

		const query = `
UPDATE ass.real_estate
SET status_id = $2,
    updated_at = now()
WHERE id = $1
  AND deleted_at IS NULL
  AND status_id = $3
`
		res, err := tx.ExecContext(ctx, query, realEstateID, StatusFundraising, StatusPublished)
		if err != nil {
			return err
		}

		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return sql.ErrNoRows
		}

		return nil
	})
}

// MarkRealEstateFunded moves a fundraising asset to funded.
//
// Same contract as OpenFundraisingRealEstate: the status condition is checked
// under FOR UPDATE on ass.real_estate, and in-flight or failed share-burn
// reversals are checked in a separate statement so READ COMMITTED evaluates
// iss.issuance_orders on a fresh snapshot after acquiring the asset lock.
func MarkRealEstateFunded(ctx context.Context, realEstateID int) error {
	return MarkRealEstateFundedAfter(ctx, realEstateID, time.Time{})
}

// MarkRealEstateFundedAfter behaves like MarkRealEstateFunded while also
// detecting whether a share-burn reversal completed after supplyCheckedAt
// (returning ErrSupplyRecheckRequired so the caller re-checks totalSupply).
func MarkRealEstateFundedAfter(ctx context.Context, realEstateID int, supplyCheckedAt time.Time) error {
	return utils.InTransaction(ctx, func(tx *sql.Tx) error {
		var statusID int
		var deleted bool
		if err := tx.QueryRowContext(ctx, `
			SELECT status_id, deleted_at IS NOT NULL
			FROM ass.real_estate
			WHERE id = $1
			FOR UPDATE
		`, realEstateID).Scan(&statusID, &deleted); err != nil {
			return err
		}
		if deleted || statusID != StatusFundraising {
			return sql.ErrNoRows
		}

		var hasActiveOrFailedReversal bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM iss.issuance_orders
				WHERE asset_id = $1
				  AND status_id IN (11, 12)
			)
		`, realEstateID).Scan(&hasActiveOrFailedReversal); err != nil {
			return fmt.Errorf("check active reversals for asset %d: %w", realEstateID, err)
		}
		if hasActiveOrFailedReversal {
			return sql.ErrNoRows
		}

		if !supplyCheckedAt.IsZero() {
			var completedReversalAfterCheck bool
			if err := tx.QueryRowContext(ctx, `
				SELECT EXISTS (
					SELECT 1
					FROM iss.issuance_orders
					WHERE asset_id = $1
					  AND status_id = 14
					  AND reversal_tx_hash IS NOT NULL
					  AND updated_at >= $2
				)
			`, realEstateID, supplyCheckedAt).Scan(&completedReversalAfterCheck); err != nil {
				return fmt.Errorf("check completed reversals after supply read for asset %d: %w", realEstateID, err)
			}
			if completedReversalAfterCheck {
				return ErrSupplyRecheckRequired
			}
		}

		const query = `
UPDATE ass.real_estate
SET status_id = $2,
    updated_at = now()
WHERE id = $1
  AND deleted_at IS NULL
  AND status_id = $3
`
		res, err := tx.ExecContext(ctx, query, realEstateID, StatusFunded, StatusFundraising)
		if err != nil {
			return err
		}

		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return sql.ErrNoRows
		}

		return nil
	})
}
