package database

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"

	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum/common"
	"github.com/lib/pq"
)

// ChainCursorDTO represents one persisted block cursor in blk.chain_cursor.
type ChainCursorDTO struct {
	CursorName      string
	ChainID         int64
	ContractAddress string
	LastBlock       uint64
}

// GetChainCursor loads the persisted cursor for cursorName, returning found=false
// when no cursor row exists yet.
func GetChainCursor(ctx context.Context, cursorName string) (ChainCursorDTO, bool, error) {
	const q = `
		SELECT cursor_name, chain_id, contract_address, last_block
		FROM blk.chain_cursor
		WHERE cursor_name = $1`

	var (
		dto       ChainCursorDTO
		lastBlock int64
	)
	err := globals.DB.QueryRowContext(ctx, q, cursorName).Scan(
		&dto.CursorName,
		&dto.ChainID,
		&dto.ContractAddress,
		&lastBlock,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ChainCursorDTO{}, false, nil
		}
		return ChainCursorDTO{}, false, logger.LogError("failed to read chain cursor %s: %v", cursorName, err)
	}
	if lastBlock > 0 {
		dto.LastBlock = uint64(lastBlock)
	}
	return dto, true, nil
}

// UpsertChainCursor creates or advances the persisted block cursor for cursorName.
// When chain_id and contract_address are unchanged, last_block advances monotonically;
// switching chains or redeploying the watched contract resets last_block to the new value.
func UpsertChainCursor(ctx context.Context, cursorName string, chainID int64, contractAddress string, lastBlock uint64) error {
	if lastBlock > math.MaxInt64 {
		return logger.LogError("failed to upsert chain cursor %s: block %d overflows bigint", cursorName, lastBlock)
	}

	const q = `
		INSERT INTO blk.chain_cursor (cursor_name, chain_id, contract_address, last_block, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (cursor_name) DO UPDATE
		SET last_block = CASE
		        WHEN blk.chain_cursor.chain_id = EXCLUDED.chain_id
		         AND lower(blk.chain_cursor.contract_address) = lower(EXCLUDED.contract_address)
		        THEN GREATEST(blk.chain_cursor.last_block, EXCLUDED.last_block)
		        ELSE EXCLUDED.last_block
		    END,
		    chain_id         = EXCLUDED.chain_id,
		    contract_address = EXCLUDED.contract_address,
		    updated_at       = now()`

	if _, err := globals.DB.ExecContext(ctx, q, cursorName, chainID, contractAddress, int64(lastBlock)); err != nil {
		return logger.LogError("failed to upsert chain cursor %s at block %d: %v", cursorName, lastBlock, err)
	}
	return nil
}

// QuarantinedChainEventDTO represents an uningested on-chain log stored in
// blk.chain_event_quarantine so repeated failures on one event do not stall
// subsequent blocks or drop the raw payload.
type QuarantinedChainEventDTO struct {
	ID              int64
	CursorName      string
	ChainID         int64
	ContractAddress string
	BlockNumber     uint64
	BlockHash       string
	TxHash          string
	LogIndex        uint
	OrderKeyHex     *string
	Topics          []string
	DataHex         string
	LastError       string
	Attempts        int
}

func normalizeHashHex(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return (common.Hash{}).Hex()
	}
	return strings.ToLower(common.HexToHash(trimmed).Hex())
}

func normalizeOptionalOrderKeyHex(raw *string) *string {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	norm := strings.ToLower(common.HexToHash(trimmed).Hex())
	return &norm
}

// RecordQuarantinedChainEvent inserts or increments the failure counter for an
// on-chain log and returns the updated attempt count. Passing minAttempts > 1
// initializes attempts to minAttempts when quarantining a causal successor
// behind an already-quarantined event on the same order key.
func RecordQuarantinedChainEvent(
	ctx context.Context,
	cursorName string,
	chainID int64,
	contractAddress string,
	blockNumber uint64,
	blockHash string,
	txHash string,
	logIndex uint,
	orderKeyHex *string,
	topics []string,
	dataHex string,
	lastErr string,
	minAttempts int,
) (int, error) {
	if globals.DB == nil {
		return 0, errors.New("database is not initialized")
	}
	if blockNumber > math.MaxInt64 || logIndex > math.MaxInt32 {
		return 0, logger.LogError("quarantine event overflow block=%d log=%d", blockNumber, logIndex)
	}
	if minAttempts < 1 {
		minAttempts = 1
	}
	normBlockHash := normalizeHashHex(blockHash)
	normTxHash := normalizeHashHex(txHash)
	normOrderKey := normalizeOptionalOrderKeyHex(orderKeyHex)

	const q = `
		INSERT INTO blk.chain_event_quarantine
			(cursor_name, chain_id, contract_address, block_number, block_hash, tx_hash, log_index, order_key_hex, topics, data_hex, last_error, attempts, resolved_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, NULL, now(), now())
		ON CONFLICT (chain_id, block_hash, tx_hash, log_index) DO UPDATE
		SET attempts         = GREATEST(blk.chain_event_quarantine.attempts + 1, EXCLUDED.attempts),
		    last_error       = EXCLUDED.last_error,
		    order_key_hex    = COALESCE(EXCLUDED.order_key_hex, blk.chain_event_quarantine.order_key_hex),
		    topics           = EXCLUDED.topics,
		    data_hex         = EXCLUDED.data_hex,
		    contract_address = EXCLUDED.contract_address,
		    resolved_at      = NULL,
		    updated_at       = now()
		RETURNING attempts`

	var attempts int
	if err := globals.DB.QueryRowContext(
		ctx,
		q,
		cursorName,
		chainID,
		contractAddress,
		int64(blockNumber),
		normBlockHash,
		normTxHash,
		int(logIndex),
		normOrderKey,
		pq.Array(topics),
		dataHex,
		lastErr,
		minAttempts,
	).Scan(&attempts); err != nil {
		return 0, logger.LogError("failed to record quarantined chain event %s:%d: %v", normTxHash, logIndex, err)
	}
	return attempts, nil
}

// ListUnresolvedQuarantinedChainEvents returns up to limit unresolved events
// for cursorName on chainID and contractAddress ordered by (updated_at ASC, id ASC)
// so failed replays bumped via BumpQuarantinedChainEventFailure rotate to the
// tail of the queue instead of starving newer events.
func ListUnresolvedQuarantinedChainEvents(
	ctx context.Context,
	cursorName string,
	chainID int64,
	contractAddress string,
	limit int,
) ([]QuarantinedChainEventDTO, error) {
	if globals.DB == nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	const q = `
		SELECT id, cursor_name, chain_id, contract_address, block_number, block_hash, tx_hash, log_index, order_key_hex, topics, data_hex, last_error, attempts
		FROM blk.chain_event_quarantine
		WHERE cursor_name = $1
		  AND chain_id = $2
		  AND lower(contract_address) = lower($3)
		  AND resolved_at IS NULL
		ORDER BY updated_at ASC, id ASC
		LIMIT $4`

	rows, err := globals.DB.QueryContext(ctx, q, cursorName, chainID, contractAddress, limit)
	if err != nil {
		return nil, logger.LogError("failed to list quarantined chain events for %s: %v", cursorName, err)
	}
	defer rows.Close()

	var out []QuarantinedChainEventDTO
	for rows.Next() {
		var (
			dto         QuarantinedChainEventDTO
			blockNum    int64
			logIdx      int
			rawOrderKey sql.NullString
			topics      pq.StringArray
		)
		if err := rows.Scan(
			&dto.ID,
			&dto.CursorName,
			&dto.ChainID,
			&dto.ContractAddress,
			&blockNum,
			&dto.BlockHash,
			&dto.TxHash,
			&logIdx,
			&rawOrderKey,
			&topics,
			&dto.DataHex,
			&dto.LastError,
			&dto.Attempts,
		); err != nil {
			return nil, logger.LogError("failed to scan quarantined chain event: %v", err)
		}
		if blockNum > 0 {
			dto.BlockNumber = uint64(blockNum)
		}
		if logIdx > 0 {
			dto.LogIndex = uint(logIdx)
		}
		if rawOrderKey.Valid && strings.TrimSpace(rawOrderKey.String) != "" {
			norm := strings.ToLower(common.HexToHash(rawOrderKey.String).Hex())
			dto.OrderKeyHex = &norm
		}
		dto.Topics = []string(topics)
		out = append(out, dto)
	}
	if err := rows.Err(); err != nil {
		return nil, logger.LogError("failed iterating quarantined chain events: %v", err)
	}
	return out, nil
}

// HasEarlierUnresolvedQuarantineForOrderKey reports whether an unresolved
// quarantined event for the same orderKeyHex precedes (blockNumber, logIndex, currentID)
// in chain order, preventing Settled or Refunded events from overtaking a
// quarantined Deposited event for the same order.
func HasEarlierUnresolvedQuarantineForOrderKey(
	ctx context.Context,
	cursorName string,
	chainID int64,
	contractAddress string,
	orderKeyHex string,
	blockNumber uint64,
	logIndex uint,
	currentID int64,
) (bool, error) {
	if globals.DB == nil {
		return false, nil
	}
	if blockNumber > math.MaxInt64 || logIndex > math.MaxInt32 {
		return false, logger.LogError("quarantine order causality overflow block=%d log=%d", blockNumber, logIndex)
	}
	normKey := normalizeOptionalOrderKeyHex(&orderKeyHex)
	if normKey == nil {
		return false, nil
	}

	const q = `
		SELECT EXISTS (
			SELECT 1
			FROM blk.chain_event_quarantine
			WHERE cursor_name = $1
			  AND chain_id = $2
			  AND lower(contract_address) = lower($3)
			  AND order_key_hex = $4
			  AND resolved_at IS NULL
			  AND ($7 <= 0 OR id <> $7)
			  AND (
				  block_number < $5
				  OR (block_number = $5 AND log_index < $6)
				  OR ($7 > 0 AND block_number = $5 AND log_index = $6 AND id < $7)
			  )
		)`

	var exists bool
	if err := globals.DB.QueryRowContext(
		ctx,
		q,
		cursorName,
		chainID,
		contractAddress,
		*normKey,
		int64(blockNumber),
		int(logIndex),
		currentID,
	).Scan(&exists); err != nil {
		return false, logger.LogError("failed checking earlier quarantine for order key %s: %v", *normKey, err)
	}
	return exists, nil
}

// BumpQuarantinedChainEventFailure increments attempts and advances updated_at
// when a quarantine replay fails so the row moves behind newer quarantined
// items on subsequent rounds.
func BumpQuarantinedChainEventFailure(ctx context.Context, id int64, lastErr string) error {
	if globals.DB == nil || id <= 0 {
		return nil
	}
	const q = `
		UPDATE blk.chain_event_quarantine
		SET attempts   = attempts + 1,
		    last_error = $2,
		    updated_at = now()
		WHERE id = $1
		  AND resolved_at IS NULL`
	if _, err := globals.DB.ExecContext(ctx, q, id, lastErr); err != nil {
		return logger.LogError("failed to bump quarantined chain event %d: %v", id, err)
	}
	return nil
}

// ResolveQuarantinedChainEventByID marks a quarantined event resolved by primary
// key once replay succeeds or the originating block is detected as orphaned.
func ResolveQuarantinedChainEventByID(ctx context.Context, id int64) error {
	if globals.DB == nil || id <= 0 {
		return nil
	}
	const q = `
		UPDATE blk.chain_event_quarantine
		SET resolved_at = now(),
		    updated_at  = now()
		WHERE id = $1
		  AND resolved_at IS NULL`
	if _, err := globals.DB.ExecContext(ctx, q, id); err != nil {
		return logger.LogError("failed to resolve quarantined chain event id=%d: %v", id, err)
	}
	return nil
}

// ResolveQuarantinedChainEvent marks a quarantined event resolved once replay
// or normal ingestion succeeds.
func ResolveQuarantinedChainEvent(ctx context.Context, chainID int64, blockHash, txHash string, logIndex uint) error {
	if globals.DB == nil || logIndex > math.MaxInt32 {
		return nil
	}
	normBlockHash := normalizeHashHex(blockHash)
	normTxHash := normalizeHashHex(txHash)
	const q = `
		UPDATE blk.chain_event_quarantine
		SET resolved_at = now(),
		    updated_at  = now()
		WHERE chain_id = $1
		  AND block_hash = $2
		  AND tx_hash = $3
		  AND log_index = $4
		  AND resolved_at IS NULL`
	if _, err := globals.DB.ExecContext(ctx, q, chainID, normBlockHash, normTxHash, int(logIndex)); err != nil {
		return logger.LogError("failed to resolve quarantined chain event %s:%d: %v", normTxHash, logIndex, err)
	}
	return nil
}
