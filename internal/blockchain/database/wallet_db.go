package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/ethereum/go-ethereum/common"
)

var (
	ErrWalletAlreadyInUse           = errors.New("wallet address is already linked to another user")
	ErrWalletChallengeNotFound      = errors.New("wallet challenge not found")
	ErrWalletChallengeExpired       = errors.New("wallet challenge expired")
	ErrWalletChallengeConsumed      = errors.New("wallet challenge already consumed")
	ErrWalletRotationBlockedByOrder = errors.New("cannot change active wallet while an order is being settled or delivered")
	ErrWalletRotationInProgress     = errors.New("another wallet rotation is already in progress for this user")
)

// ActiveWalletDTO holds the investor's currently active wallet alongside the
// deployed ONCHAINID address attached to that investor, when one exists.
type ActiveWalletDTO struct {
	ID              int64
	UserID          int
	WalletAddress   string
	Custody         string
	Label           *string
	IsActive        bool
	IdentityAddress *string
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func canonicalHexOrRaw(raw string) string {
	if common.IsHexAddress(raw) {
		return common.HexToAddress(raw).Hex()
	}
	return raw
}

func GetWalletByUserId(ctx context.Context, userId int) (walletPubKey *common.Address, err error) {
	var hex string
	err = globals.DB.QueryRowContext(ctx, `
    SELECT wallet_address FROM blk.user_wallet
    WHERE user_id = $1 AND is_active
`, userId).Scan(&hex)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get wallet by user id: %w", err)
	}
	addr := common.HexToAddress(hex)
	return &addr, nil
}

func GetActiveWalletIDByUserID(ctx context.Context, userID int) (id int64, err error) {
	err = globals.DB.QueryRowContext(ctx, `
    SELECT id FROM blk.user_wallet
    WHERE user_id = $1 AND is_active
`, userID).Scan(&id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("failed to get active wallet id by user id: %w", err)
	}
	return id, nil
}

func InsertWallet(userID int, walletAddress, label string) (id int64, err error) {
	query := `
        INSERT INTO blk.user_wallet
            (user_id, wallet_address, label)
        VALUES ($1, $2, $3)
        RETURNING id
    `
	err = globals.DB.QueryRow(query, userID, walletAddress, label).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("failed to insert wallet: %w", err)
	}

	fmt.Printf("Wallet inserted with id: %d\n", id)
	return
}

// GetActiveWalletDetailsByUserID returns the active wallet row for userID joined
// with the user's ONCHAINID when present, or (nil, nil) when no wallet is active.
func GetActiveWalletDetailsByUserID(ctx context.Context, userID int) (*ActiveWalletDTO, error) {
	var (
		dto         ActiveWalletDTO
		rawWallet   string
		rawLabel    sql.NullString
		rawIdentity sql.NullString
	)

	err := globals.DB.QueryRowContext(ctx, `
		SELECT w.id, w.user_id, w.wallet_address, w.custody, w.label, w.is_active, i.address
		FROM blk.user_wallet w
		LEFT JOIN blk.identity i ON i.user_id = w.user_id
		WHERE w.user_id = $1 AND w.is_active
		ORDER BY i.id DESC NULLS LAST
		LIMIT 1
	`, userID).Scan(
		&dto.ID,
		&dto.UserID,
		&rawWallet,
		&dto.Custody,
		&rawLabel,
		&dto.IsActive,
		&rawIdentity,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("get active wallet details by user id: %w", err)
	}

	dto.WalletAddress = canonicalHexOrRaw(rawWallet)
	if rawLabel.Valid {
		lbl := rawLabel.String
		dto.Label = &lbl
	}
	if rawIdentity.Valid && rawIdentity.String != "" {
		idAddr := canonicalHexOrRaw(rawIdentity.String)
		dto.IdentityAddress = &idAddr
	}

	return &dto, nil
}

// IsWalletOwnedByAnotherUser reports whether walletAddress (matched
// case-insensitively) already belongs to a user other than userID.
func IsWalletOwnedByAnotherUser(ctx context.Context, userID int, walletAddress string) (bool, error) {
	return isWalletOwnedByAnotherUser(ctx, globals.DB, userID, walletAddress)
}

func isWalletOwnedByAnotherUser(ctx context.Context, q rowQuerier, userID int, walletAddress string) (bool, error) {
	var owned bool
	err := q.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM blk.user_wallet
			WHERE LOWER(wallet_address) = LOWER($1)
			  AND user_id <> $2
		)
	`, walletAddress, userID).Scan(&owned)
	if err != nil {
		return false, fmt.Errorf("check wallet ownership: %w", err)
	}
	return owned, nil
}

// HasInFlightOrderForWalletRotation reports whether userID currently has an
// order in settlement, delivery, reversal, refund, or an active reservation
// where rotating the active wallet would split settlement or strand compliance
// state.
func HasInFlightOrderForWalletRotation(ctx context.Context, userID int) (bool, error) {
	return hasInFlightOrderForWalletRotation(ctx, globals.DB, userID, true)
}

func hasInFlightOrderForWalletRotation(ctx context.Context, q rowQuerier, userID int, includeUnpaidReservations bool) (bool, error) {
	var blocked bool
	err := q.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM iss.issuance_orders o
			WHERE o.user_id = $1
			  AND (
				  o.status_id IN (4, 8, 9, 11, 12, 13)
				  OR (
					  $2
					  AND o.status_id = 2
					  AND o.reservation_expires_at > clock_timestamp()
				  )
			  )
		)
	`, userID, includeUnpaidReservations).Scan(&blocked)
	if err != nil {
		return false, fmt.Errorf("check in-flight orders for wallet rotation: %w", err)
	}
	return blocked, nil
}

// ListCandidateOrderRefsForEscrowRotationCheck returns recent unsettled order
// references for userID so wallet rotation can verify that none has an active
// unindexed deposit in TookenDvPEscrow before deleting the old wallet identity.
func ListCandidateOrderRefsForEscrowRotationCheck(ctx context.Context, userID int) ([]string, error) {
	rows, err := globals.DB.QueryContext(ctx, `
		SELECT order_reference
		FROM iss.issuance_orders
		WHERE user_id = $1
		  AND status_id IN (2, 6, 7)
		  AND created_at >= clock_timestamp() - interval '7 days'
		ORDER BY id DESC
		LIMIT 50
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("list candidate order refs for wallet rotation: %w", err)
	}
	defer rows.Close()

	var refs []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return nil, fmt.Errorf("scan candidate order ref for wallet rotation: %w", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate candidate order refs for wallet rotation: %w", err)
	}
	return refs, nil
}

// GetLatestDeclaredCountryAlpha2 returns the latest ISO-3166-1 alpha-2 country
// code recorded in usr.kyc_verification for userID, or ("", nil) when absent.
func GetLatestDeclaredCountryAlpha2(ctx context.Context, userID int) (string, error) {
	var country string
	err := globals.DB.QueryRowContext(ctx, `
		SELECT COALESCE(declared_country_code, '')
		FROM usr.kyc_verification
		WHERE user_id = $1
		ORDER BY id DESC
		LIMIT 1
	`, userID).Scan(&country)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", fmt.Errorf("get latest declared country code: %w", err)
	}
	return country, nil
}
