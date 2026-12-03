package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TookenOrg/tooken-services/internal/globals"
	commonUtils "github.com/TookenOrg/tooken-services/internal/utils"
	"github.com/lib/pq"
)

const (
	defaultExternalWalletLabel = "External Wallet"
	walletReservationLeaseTTL  = 15 * time.Minute
)

// WalletChallengeDTO mirrors a row in blk.wallet_challenge.
type WalletChallengeDTO struct {
	ID                  int64
	UserID              int
	WalletAddress       string
	Nonce               string
	Message             string
	ExpiresAt           time.Time
	ReservedAt          *time.Time
	OnChainStarted      bool
	SourceWalletAddress *string
	ConsumedAt          *time.Time
	CreatedAt           time.Time
}

// ReadDatabaseClockUTC returns PostgreSQL clock_timestamp() in UTC so service
// timestamps stay aligned with database-enforced challenge expiry checks.
func ReadDatabaseClockUTC(ctx context.Context) (time.Time, error) {
	var now time.Time
	if err := globals.DB.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return time.Time{}, fmt.Errorf("read database clock: %w", err)
	}
	return now.UTC(), nil
}

// InsertWalletChallenge stores a new EIP-191 ownership challenge using the
// database clock so expires_at is always strictly after created_at regardless
// of clock skew between the Go process and PostgreSQL.
func InsertWalletChallenge(ctx context.Context, userID int, walletAddress, nonce, message string, ttl time.Duration) (WalletChallengeDTO, error) {
	micros := ttl.Microseconds()
	if micros <= 0 {
		return WalletChallengeDTO{}, fmt.Errorf("wallet challenge ttl must be positive: %s", ttl)
	}

	canonicalAddr := canonicalHexOrRaw(walletAddress)

	row := globals.DB.QueryRowContext(ctx, `
		WITH ts AS (
			SELECT clock_timestamp() AS now_ts
		)
		INSERT INTO blk.wallet_challenge
			(user_id, wallet_address, nonce, message, created_at, expires_at)
		SELECT $1, $2, $3, $4, ts.now_ts, ts.now_ts + ($5 * interval '1 microsecond')
		FROM ts
		RETURNING id, user_id, wallet_address, nonce, message, expires_at, reserved_at, onchain_started, source_wallet_address, consumed_at, created_at
	`, userID, canonicalAddr, nonce, message, micros)

	dto, err := scanWalletChallenge(row)
	if err != nil {
		return WalletChallengeDTO{}, fmt.Errorf("insert wallet challenge: %w", err)
	}
	return dto, nil
}

// GetLatestWalletChallenge returns the most recent challenge issued for userID
// and walletAddress, or ErrWalletChallengeNotFound when none exists.
func GetLatestWalletChallenge(ctx context.Context, userID int, walletAddress string) (*WalletChallengeDTO, error) {
	row := globals.DB.QueryRowContext(ctx, `
		SELECT id, user_id, wallet_address, nonce, message, expires_at, reserved_at, onchain_started, source_wallet_address, consumed_at, created_at
		FROM blk.wallet_challenge
		WHERE user_id = $1
		  AND LOWER(wallet_address) = LOWER($2)
		ORDER BY onchain_started DESC, id DESC
		LIMIT 1
	`, userID, walletAddress)

	dto, err := scanWalletChallenge(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrWalletChallengeNotFound
		}
		return nil, fmt.Errorf("get latest wallet challenge: %w", err)
	}
	return &dto, nil
}

// HasActiveWalletRotation reports whether userID already has an unconsumed
// wallet challenge with an active worker lease or an interrupted on-chain
// rotation that must complete before any new challenge can be issued.
func HasActiveWalletRotation(ctx context.Context, userID int) (bool, error) {
	var active bool
	err := globals.DB.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM blk.wallet_challenge
			WHERE user_id = $1
			  AND consumed_at IS NULL
			  AND (
				  onchain_started = true
				  OR (reserved_at IS NOT NULL AND reserved_at > clock_timestamp() - interval '15 minutes')
			  )
		)
	`, userID).Scan(&active)
	if err != nil {
		return false, fmt.Errorf("check active wallet rotation for user %d: %w", userID, err)
	}
	return active, nil
}

// ReserveWalletChallenge executes Phase 1 of two-phase wallet linking inside a
// short lock-bounded database transaction: it locks usr.users, verifies no
// conflicting orders, concurrent rotations, or wallet ownership exist,
// validates the caller-supplied signature callback against the latest challenge
// message, and stamps reserved_at so concurrent instances and quote endpoints
// observe the pending rotation while slow on-chain transactions run outside the
// database lock.
func ReserveWalletChallenge(
	ctx context.Context,
	userID int,
	walletAddress string,
	verifyMessage func(message string) error,
) (*WalletChallengeDTO, error) {
	canonicalAddr := canonicalHexOrRaw(walletAddress)
	var reserved WalletChallengeDTO

	err := commonUtils.InTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
			return fmt.Errorf("set wallet reservation lock timeout: %w", err)
		}

		var lockedUserID int
		if err := tx.QueryRowContext(ctx, `
			SELECT id FROM usr.users WHERE id = $1 FOR UPDATE
		`, userID).Scan(&lockedUserID); err != nil {
			return fmt.Errorf("lock user %d for wallet challenge reservation: %w", userID, err)
		}

		var otherRotationActive bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM blk.wallet_challenge
				WHERE user_id = $1
				  AND consumed_at IS NULL
				  AND LOWER(wallet_address) <> LOWER($2)
				  AND (
					  onchain_started = true
					  OR (reserved_at IS NOT NULL AND reserved_at > clock_timestamp() - interval '15 minutes')
				  )
			)
		`, userID, canonicalAddr).Scan(&otherRotationActive); err != nil {
			return fmt.Errorf("check concurrent wallet rotations for user %d: %w", userID, err)
		}
		if otherRotationActive {
			return ErrWalletRotationInProgress
		}

		row := tx.QueryRowContext(ctx, `
			SELECT id, user_id, wallet_address, nonce, message, expires_at, reserved_at, onchain_started, source_wallet_address, consumed_at, created_at
			FROM blk.wallet_challenge
			WHERE user_id = $1
			  AND LOWER(wallet_address) = LOWER($2)
			ORDER BY onchain_started DESC, id DESC
			LIMIT 1
			FOR UPDATE
		`, userID, canonicalAddr)

		dto, err := scanWalletChallenge(row)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrWalletChallengeNotFound
			}
			return fmt.Errorf("select wallet challenge for reservation: %w", err)
		}
		if dto.ConsumedAt != nil {
			return ErrWalletChallengeConsumed
		}

		blocked, err := hasInFlightOrderForWalletRotation(ctx, tx, userID, !dto.OnChainStarted)
		if err != nil {
			return err
		}
		if blocked {
			return ErrWalletRotationBlockedByOrder
		}

		ownedByOther, err := isWalletOwnedByAnotherUser(ctx, tx, userID, canonicalAddr)
		if err != nil {
			return err
		}
		if ownedByOther {
			return ErrWalletAlreadyInUse
		}

		var now time.Time
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return fmt.Errorf("read clock for challenge reservation: %w", err)
		}
		now = now.UTC()
		if !dto.OnChainStarted && !now.Before(dto.ExpiresAt) {
			return ErrWalletChallengeExpired
		}
		if dto.ReservedAt != nil && now.Sub(*dto.ReservedAt) < walletReservationLeaseTTL {
			if dto.OnChainStarted {
				return ErrWalletRotationInProgress
			}
			return ErrWalletChallengeConsumed
		}

		if verifyMessage != nil {
			if err := verifyMessage(dto.Message); err != nil {
				return err
			}
		}

		var reservedAt time.Time
		if err := tx.QueryRowContext(ctx, `
			UPDATE blk.wallet_challenge
			SET reserved_at = clock_timestamp()
			WHERE id = $1
			  AND consumed_at IS NULL
			RETURNING reserved_at
		`, dto.ID).Scan(&reservedAt); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrWalletChallengeConsumed
			}
			return fmt.Errorf("stamp reserved_at on wallet challenge %d: %w", dto.ID, err)
		}
		reservedAt = reservedAt.UTC()
		dto.ReservedAt = &reservedAt
		reserved = dto
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &reserved, nil
}

// MarkWalletChallengeOnChainStarted durably marks challengeID as having entered
// its on-chain mutation phase, recording sourceWalletAddress before the first
// IdentityRegistry or forcedTransfer transaction is broadcast so an interrupted
// rotation blocks conflicting orders/rotations indefinitely until recovered.
func MarkWalletChallengeOnChainStarted(ctx context.Context, challengeID int64, userID int, sourceWalletAddress string) error {
	trimmedSource := strings.TrimSpace(sourceWalletAddress)
	if trimmedSource != "" {
		trimmedSource = canonicalHexOrRaw(trimmedSource)
	}
	res, err := globals.DB.ExecContext(ctx, `
		UPDATE blk.wallet_challenge
		SET onchain_started = true,
		    source_wallet_address = COALESCE(source_wallet_address, NULLIF($3, ''))
		WHERE id = $1
		  AND user_id = $2
		  AND consumed_at IS NULL
	`, challengeID, userID, trimmedSource)
	if err != nil {
		return fmt.Errorf("mark wallet challenge %d onchain_started: %w", challengeID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("mark wallet challenge %d onchain_started rows affected: %w", challengeID, err)
	}
	if n == 0 {
		return ErrWalletChallengeConsumed
	}
	return nil
}

// ClaimInterruptedWalletRotations atomically claims up to limit unconsumed
// challenges whose onchain_started flag is true and whose worker lease is
// either nil (previous attempt returned an error) or expired (previous process
// crashed), stamping reserved_at so only one recovery worker resumes each.
func ClaimInterruptedWalletRotations(ctx context.Context, limit int) ([]WalletChallengeDTO, error) {
	if limit <= 0 {
		limit = 25
	}
	var claimed []WalletChallengeDTO
	err := commonUtils.InTransaction(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			WITH candidates AS (
				SELECT id
				FROM blk.wallet_challenge
				WHERE consumed_at IS NULL
				  AND onchain_started = true
				  AND (
					  reserved_at IS NULL
					  OR reserved_at <= clock_timestamp() - interval '15 minutes'
				  )
				ORDER BY id ASC
				LIMIT $1
				FOR UPDATE SKIP LOCKED
			)
			UPDATE blk.wallet_challenge wc
			SET reserved_at = clock_timestamp()
			FROM candidates c
			WHERE wc.id = c.id
			RETURNING wc.id, wc.user_id, wc.wallet_address, wc.nonce, wc.message, wc.expires_at, wc.reserved_at, wc.onchain_started, wc.source_wallet_address, wc.consumed_at, wc.created_at
		`, limit)
		if err != nil {
			return fmt.Errorf("claim interrupted wallet rotations: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			dto, scanErr := scanWalletChallengeRow(rows)
			if scanErr != nil {
				return fmt.Errorf("scan claimed wallet rotation: %w", scanErr)
			}
			claimed = append(claimed, dto)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// ReleaseWalletChallengeReservation clears the active worker lease
// (reserved_at) on an unconsumed challenge when a rotation attempt exits
// without completing. Any onchain_started = true marker remains set so safety
// guards keep blocking conflicting operations until recovery finishes.
func ReleaseWalletChallengeReservation(ctx context.Context, challengeID int64, userID int) error {
	_, err := globals.DB.ExecContext(ctx, `
		UPDATE blk.wallet_challenge
		SET reserved_at = NULL
		WHERE id = $1
		  AND user_id = $2
		  AND consumed_at IS NULL
	`, challengeID, userID)
	if err != nil {
		return fmt.Errorf("release wallet challenge reservation %d: %w", challengeID, err)
	}
	return nil
}

// ConsumeChallengeAndActivateExternalWallet atomically consumes challengeID,
// deactivates any previous active wallet of userID, activates walletAddress as
// an external wallet, and re-points blk.identity.wallet_id when an ONCHAINID row
// exists for userID.
func ConsumeChallengeAndActivateExternalWallet(
	ctx context.Context,
	challengeID int64,
	userID int,
	walletAddress string,
	label *string,
) (ActiveWalletDTO, error) {
	canonicalAddr := canonicalHexOrRaw(walletAddress)

	var (
		hasCustomLabel bool
		trimmedLabel   string
	)
	if label != nil {
		if t := strings.TrimSpace(*label); t != "" {
			hasCustomLabel = true
			trimmedLabel = t
		}
	}

	var result ActiveWalletDTO

	err := commonUtils.InTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
			return fmt.Errorf("set wallet activation lock timeout: %w", err)
		}

		var lockedUserID int
		if err := tx.QueryRowContext(ctx, `
			SELECT id FROM usr.users WHERE id = $1 FOR UPDATE
		`, userID).Scan(&lockedUserID); err != nil {
			return fmt.Errorf("lock user %d for wallet activation: %w", userID, err)
		}

		var otherRotationActive bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1
				FROM blk.wallet_challenge
				WHERE user_id = $1
				  AND id <> $2
				  AND consumed_at IS NULL
				  AND (
					  onchain_started = true
					  OR (reserved_at IS NOT NULL AND reserved_at > clock_timestamp() - interval '15 minutes')
				  )
			)
		`, userID, challengeID).Scan(&otherRotationActive); err != nil {
			return fmt.Errorf("check concurrent wallet rotations before activation for user %d: %w", userID, err)
		}
		if otherRotationActive {
			return ErrWalletRotationInProgress
		}

		var wasPreReserved bool
		err := tx.QueryRowContext(ctx, `
			SELECT (reserved_at IS NOT NULL OR onchain_started = true)
			FROM blk.wallet_challenge
			WHERE id = $1
			  AND user_id = $2
			  AND LOWER(wallet_address) = LOWER($3)
			FOR UPDATE
		`, challengeID, userID, canonicalAddr).Scan(&wasPreReserved)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("inspect challenge reservation %d: %w", challengeID, err)
		}

		blocked, err := hasInFlightOrderForWalletRotation(ctx, tx, userID, !wasPreReserved)
		if err != nil {
			return err
		}
		if blocked {
			return ErrWalletRotationBlockedByOrder
		}

		ownedByOther, err := isWalletOwnedByAnotherUser(ctx, tx, userID, canonicalAddr)
		if err != nil {
			return err
		}
		if ownedByOther {
			return ErrWalletAlreadyInUse
		}

		updateRes, err := tx.ExecContext(ctx, `
			UPDATE blk.wallet_challenge
			SET consumed_at = clock_timestamp(),
			    reserved_at = NULL
			WHERE id = $1
			  AND user_id = $2
			  AND LOWER(wallet_address) = LOWER($3)
			  AND consumed_at IS NULL
			  AND (onchain_started = true OR reserved_at IS NOT NULL OR expires_at > clock_timestamp())
		`, challengeID, userID, canonicalAddr)
		if err != nil {
			return fmt.Errorf("consume wallet challenge %d: %w", challengeID, err)
		}

		affected, err := updateRes.RowsAffected()
		if err != nil {
			return fmt.Errorf("wallet challenge rows affected: %w", err)
		}
		if affected == 0 {
			return classifyUnconsumedChallenge(ctx, tx, challengeID, userID, canonicalAddr)
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE blk.user_wallet
			SET is_active = false,
			    updated_at = now()
			WHERE user_id = $1
			  AND is_active
			  AND LOWER(wallet_address) <> LOWER($2)
		`, userID, canonicalAddr); err != nil {
			return fmt.Errorf("deactivate previous active wallet: %w", err)
		}

		dto, err := upsertExternalWalletRow(ctx, tx, userID, canonicalAddr, hasCustomLabel, trimmedLabel)
		if err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE blk.identity
			SET wallet_id = $1,
			    updated_at = now()
			WHERE user_id = $2
		`, dto.ID, userID); err != nil {
			return fmt.Errorf("re-point user identity wallet_id: %w", err)
		}

		var rawIdentity sql.NullString
		err = tx.QueryRowContext(ctx, `
			SELECT address
			FROM blk.identity
			WHERE user_id = $1
			ORDER BY id DESC
			LIMIT 1
		`, userID).Scan(&rawIdentity)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read user identity address: %w", err)
		}
		if rawIdentity.Valid && rawIdentity.String != "" {
			idHex := canonicalHexOrRaw(rawIdentity.String)
			dto.IdentityAddress = &idHex
		}

		result = dto
		return nil
	})
	if err != nil {
		return ActiveWalletDTO{}, err
	}

	return result, nil
}

func classifyUnconsumedChallenge(
	ctx context.Context,
	tx *sql.Tx,
	challengeID int64,
	userID int,
	walletAddress string,
) error {
	var (
		isConsumed bool
		isExpired  bool
	)
	err := tx.QueryRowContext(ctx, `
		SELECT consumed_at IS NOT NULL, expires_at <= clock_timestamp()
		FROM blk.wallet_challenge
		WHERE id = $1
		  AND user_id = $2
		  AND LOWER(wallet_address) = LOWER($3)
	`, challengeID, userID, walletAddress).Scan(&isConsumed, &isExpired)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrWalletChallengeNotFound
		}
		return fmt.Errorf("inspect wallet challenge %d: %w", challengeID, err)
	}
	if isConsumed {
		return ErrWalletChallengeConsumed
	}
	if isExpired {
		return ErrWalletChallengeExpired
	}
	return ErrWalletChallengeNotFound
}

func upsertExternalWalletRow(
	ctx context.Context,
	tx *sql.Tx,
	userID int,
	canonicalAddr string,
	hasCustomLabel bool,
	trimmedLabel string,
) (ActiveWalletDTO, error) {
	var existingID int64
	err := tx.QueryRowContext(ctx, `
		SELECT id
		FROM blk.user_wallet
		WHERE user_id = $1
		  AND LOWER(wallet_address) = LOWER($2)
		FOR UPDATE
	`, userID, canonicalAddr).Scan(&existingID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ActiveWalletDTO{}, fmt.Errorf("check existing user wallet row: %w", err)
	}

	var (
		dto       ActiveWalletDTO
		rawWallet string
		rawLabel  sql.NullString
	)

	if err == nil {
		labelArg := sql.NullString{String: trimmedLabel, Valid: hasCustomLabel}
		if err := tx.QueryRowContext(ctx, `
			UPDATE blk.user_wallet
			SET wallet_address = $1,
			    custody = 'external',
			    is_active = true,
			    label = COALESCE($2, label),
			    updated_at = now()
			WHERE id = $3
			RETURNING id, user_id, wallet_address, custody, label, is_active
		`, canonicalAddr, labelArg, existingID).Scan(
			&dto.ID,
			&dto.UserID,
			&rawWallet,
			&dto.Custody,
			&rawLabel,
			&dto.IsActive,
		); err != nil {
			return ActiveWalletDTO{}, mapWalletUniqueViolation(err, "reactivate existing wallet")
		}
	} else {
		insertLabel := defaultExternalWalletLabel
		if hasCustomLabel {
			insertLabel = trimmedLabel
		}
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO blk.user_wallet
				(user_id, wallet_address, label, custody, is_active)
			VALUES ($1, $2, $3, 'external', true)
			RETURNING id, user_id, wallet_address, custody, label, is_active
		`, userID, canonicalAddr, insertLabel).Scan(
			&dto.ID,
			&dto.UserID,
			&rawWallet,
			&dto.Custody,
			&rawLabel,
			&dto.IsActive,
		); err != nil {
			return ActiveWalletDTO{}, mapWalletUniqueViolation(err, "insert external wallet")
		}
	}

	dto.WalletAddress = canonicalHexOrRaw(rawWallet)
	if rawLabel.Valid {
		lbl := rawLabel.String
		dto.Label = &lbl
	}
	return dto, nil
}

func mapWalletUniqueViolation(err error, op string) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == "user_wallet_wallet_address_key" {
		return ErrWalletAlreadyInUse
	}
	return fmt.Errorf("%s: %w", op, err)
}

type challengeScanner interface {
	Scan(dest ...any) error
}

func scanWalletChallenge(row *sql.Row) (WalletChallengeDTO, error) {
	return scanWalletChallengeRow(row)
}

func scanWalletChallengeRow(row challengeScanner) (WalletChallengeDTO, error) {
	var (
		dto             WalletChallengeDTO
		rawWallet       string
		rawReservedAt   sql.NullTime
		rawSourceWallet sql.NullString
		rawConsumedAt   sql.NullTime
	)
	if err := row.Scan(
		&dto.ID,
		&dto.UserID,
		&rawWallet,
		&dto.Nonce,
		&dto.Message,
		&dto.ExpiresAt,
		&rawReservedAt,
		&dto.OnChainStarted,
		&rawSourceWallet,
		&rawConsumedAt,
		&dto.CreatedAt,
	); err != nil {
		return WalletChallengeDTO{}, err
	}

	dto.WalletAddress = canonicalHexOrRaw(rawWallet)
	dto.ExpiresAt = dto.ExpiresAt.UTC()
	dto.CreatedAt = dto.CreatedAt.UTC()
	if rawReservedAt.Valid {
		t := rawReservedAt.Time.UTC()
		dto.ReservedAt = &t
	}
	if rawSourceWallet.Valid && strings.TrimSpace(rawSourceWallet.String) != "" {
		src := canonicalHexOrRaw(rawSourceWallet.String)
		dto.SourceWalletAddress = &src
	}
	if rawConsumedAt.Valid {
		t := rawConsumedAt.Time.UTC()
		dto.ConsumedAt = &t
	}
	return dto, nil
}
