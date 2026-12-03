package services

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

const (
	dvpCursorName           = "DVP_ESCROW"
	defaultLogBatchBlocks   = uint64(2000)
	defaultInitialLookback  = uint64(50_000)
	defaultPollInterval     = 4 * time.Second
	maxWatcherEventAttempts = 5
)

// DvPOrderCoordinator bridges on-chain TookenDvPEscrow events to the payment
// and delivery state machines without introducing cross-domain import cycles.
type DvPOrderCoordinator interface {
	FindOrderByOrderKey(ctx context.Context, payerWallet string, orderKey [32]byte) (orderRef string, assetID int, found bool, err error)
	OnEscrowDeposited(ctx context.Context, assetID int, orderRef, txHash string, logIndex *int) error
	OnEscrowSettled(ctx context.Context, assetID int, orderRef, txHash string) error
	OnEscrowRefunded(ctx context.Context, orderRef, txHash string, logIndex *int, emergency bool) error
}

// dvpChainReader is the subset of ethclient.Client required by DvPWatcher.
type dvpChainReader interface {
	ChainID(ctx context.Context) (*big.Int, error)
	BlockNumber(ctx context.Context) (uint64, error)
	HeaderByNumber(ctx context.Context, number *big.Int) (*types.Header, error)
	FilterLogs(ctx context.Context, q ethereum.FilterQuery) ([]types.Log, error)
	SubscribeNewHead(ctx context.Context, ch chan<- *types.Header) (ethereum.Subscription, error)
}

var (
	watcherGetContractRole     = database.GetContractRoleByName
	watcherGetCursor           = database.GetChainCursor
	watcherUpsertCursor        = database.UpsertChainCursor
	watcherRecordQuarantine    = database.RecordQuarantinedChainEvent
	watcherListQuarantine      = database.ListUnresolvedQuarantinedChainEvents
	watcherHasOrderQuarantine  = database.HasEarlierUnresolvedQuarantineForOrderKey
	watcherBumpQuarantine      = database.BumpQuarantinedChainEventFailure
	watcherResolveQuarantineID = database.ResolveQuarantinedChainEventByID
	watcherResolveQuarantine   = database.ResolveQuarantinedChainEvent
)

// DvPWatcher tails TookenDvPEscrow events (Deposited, Settled, Refunded,
// EmergencyReclaimed) using a persisted block cursor so missed events during
// downtime or direct wallet submissions are deterministically reconciled.
type DvPWatcher struct {
	coord        DvPOrderCoordinator
	client       dvpChainReader
	pollInterval time.Duration
	batchBlocks  uint64
	mu           sync.Mutex

	escrowABIEventTopics []common.Hash
	topicDeposited       common.Hash
	topicSettled         common.Hash
	topicRefunded        common.Hash
	topicEmergency       common.Hash
	parser               *contracts.TookenDvPEscrowFilterer
}

// NewDvPWatcher constructs a TookenDvPEscrow event watcher backed by coord.
func NewDvPWatcher(coord DvPOrderCoordinator) *DvPWatcher {
	parsedABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		panic(fmt.Sprintf("invalid TookenDvPEscrow ABI: %v", err))
	}
	filterer, err := contracts.NewTookenDvPEscrowFilterer(common.Address{}, nil)
	if err != nil {
		panic(fmt.Sprintf("failed to init TookenDvPEscrow log parser: %v", err))
	}

	tDep := parsedABI.Events["Deposited"].ID
	tSet := parsedABI.Events["Settled"].ID
	tRef := parsedABI.Events["Refunded"].ID
	tEmg := parsedABI.Events["EmergencyReclaimed"].ID

	return &DvPWatcher{
		coord:                coord,
		pollInterval:         defaultPollInterval,
		batchBlocks:          defaultLogBatchBlocks,
		escrowABIEventTopics: []common.Hash{tDep, tSet, tRef, tEmg},
		topicDeposited:       tDep,
		topicSettled:         tSet,
		topicRefunded:        tRef,
		topicEmergency:       tEmg,
		parser:               filterer,
	}
}

// WithPollInterval overrides the periodic catch-up interval.
func (w *DvPWatcher) WithPollInterval(d time.Duration) *DvPWatcher {
	if d > 0 {
		w.pollInterval = d
	}
	return w
}

func (w *DvPWatcher) chainReader() dvpChainReader {
	if w.client != nil {
		return w.client
	}
	if globals.EthClient == nil {
		return nil
	}
	return globals.EthClient
}

// Run executes an initial catch-up scan and then watches new blocks (via
// WebSocket heads when available plus a periodic ticker) until ctx is cancelled.
func (w *DvPWatcher) Run(ctx context.Context) {
	if err := w.CatchUpOnce(ctx); err != nil && ctx.Err() == nil {
		logger.LogWarn("⚠️ Initial DvP escrow catch-up failed: %v", err)
	}

	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	headers := make(chan *types.Header, 16)
	var sub ethereum.Subscription
	var subErrCh <-chan error

	trySubscribe := func() {
		reader := w.chainReader()
		if reader == nil || sub != nil {
			return
		}
		s, err := reader.SubscribeNewHead(ctx, headers)
		if err != nil {
			return
		}
		sub = s
		subErrCh = s.Err()
	}
	trySubscribe()
	defer func() {
		if sub != nil {
			sub.Unsubscribe()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case err := <-subErrCh:
			if sub != nil {
				sub.Unsubscribe()
				sub = nil
				subErrCh = nil
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				logger.LogWarn("⚠️ DvP watcher head subscription dropped, falling back to polling and reconnecting: %v", err)
			}
		case <-headers:
			if err := w.CatchUpOnce(ctx); err != nil && ctx.Err() == nil {
				logger.LogWarn("⚠️ DvP watcher catch-up on new head failed: %v", err)
			}
		case <-ticker.C:
			if sub == nil {
				trySubscribe()
			}
			if err := w.CatchUpOnce(ctx); err != nil && ctx.Err() == nil {
				logger.LogWarn("⚠️ DvP watcher periodic catch-up failed: %v", err)
			}
		}
	}
}

// CatchUpOnce scans TookenDvPEscrow logs from the persisted cursor up to the
// latest confirmed block and advances blk.chain_cursor after each clean batch.
func (w *DvPWatcher) CatchUpOnce(ctx context.Context) error {
	if w == nil || w.coord == nil {
		return nil
	}
	reader := w.chainReader()
	if reader == nil {
		return nil
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	escrowRole, err := watcherGetContractRole(ctx, globals.DvPEscrowName)
	if errors.Is(err, database.ErrContractRoleNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lookup escrow contract role: %w", err)
	}
	if strings.TrimSpace(escrowRole.Address) == "" || !common.IsHexAddress(escrowRole.Address) {
		return nil
	}
	escrowAddr := common.HexToAddress(escrowRole.Address)

	chainIDBig, err := reader.ChainID(ctx)
	if err != nil {
		return fmt.Errorf("read chain id: %w", err)
	}
	chainID := chainIDBig.Int64()

	latestBlock, err := reader.BlockNumber(ctx)
	if err != nil {
		return fmt.Errorf("read latest block: %w", err)
	}

	confirmations := confirmationsForChain(chainID)
	if latestBlock < confirmations {
		return nil
	}
	safeBlock := latestBlock - confirmations

	w.replayQuarantinedEvents(ctx, reader, chainID, escrowAddr, safeBlock)

	cursor, hasCursor, err := watcherGetCursor(ctx, dvpCursorName)
	if err != nil {
		return err
	}

	var fromBlock uint64
	if hasCursor && cursor.ChainID == chainID && strings.EqualFold(cursor.ContractAddress, escrowAddr.Hex()) {
		if cursor.LastBlock >= safeBlock {
			return nil
		}
		fromBlock = cursor.LastBlock + 1
	} else {
		fromBlock = initialStartBlock(safeBlock)
	}

	batch := w.batchBlocks
	if batch == 0 {
		batch = defaultLogBatchBlocks
	}

	for start := fromBlock; start <= safeBlock; {
		end := start + batch - 1
		if end > safeBlock || end < start {
			end = safeBlock
		}

		logs, err := reader.FilterLogs(ctx, ethereum.FilterQuery{
			FromBlock: new(big.Int).SetUint64(start),
			ToBlock:   new(big.Int).SetUint64(end),
			Addresses: []common.Address{escrowAddr},
			Topics:    [][]common.Hash{w.escrowABIEventTopics},
		})
		if err != nil {
			return fmt.Errorf("filter escrow logs [%d..%d]: %w", start, end, err)
		}

		checkpointedUpTo := start
		hasCheckpoint := false

		for _, vLog := range logs {
			if vLog.Removed || len(vLog.Topics) == 0 {
				continue
			}

			orderKeyHex := w.extractOrderKeyHex(vLog)
			if orderKeyHex != nil {
				blockedByEarlier, qCheckErr := watcherHasOrderQuarantine(
					ctx,
					dvpCursorName,
					chainID,
					escrowAddr.Hex(),
					*orderKeyHex,
					vLog.BlockNumber,
					vLog.Index,
					0,
				)
				if qCheckErr != nil {
					if vLog.BlockNumber > start && (!hasCheckpoint || vLog.BlockNumber-1 > checkpointedUpTo) {
						if upErr := watcherUpsertCursor(ctx, dvpCursorName, chainID, escrowAddr.Hex(), vLog.BlockNumber-1); upErr == nil {
							checkpointedUpTo = vLog.BlockNumber - 1
							hasCheckpoint = true
						}
					}
					return qCheckErr
				}
				if blockedByEarlier {
					if _, qErr := w.recordLogInQuarantine(
						ctx,
						chainID,
						escrowAddr,
						vLog,
						orderKeyHex,
						"deferred behind unresolved quarantined earlier event on same order key",
						maxWatcherEventAttempts,
					); qErr != nil {
						return qErr
					}
					logger.LogWarn(
						"⚠️ Quarantining DvP escrow event behind unresolved causal predecessor (orderKey=%s tx=%s log=%d block=%d)",
						*orderKeyHex,
						vLog.TxHash.Hex(),
						vLog.Index,
						vLog.BlockNumber,
					)
					continue
				}
			}

			if err := w.handleLog(ctx, vLog); err != nil {
				// Save progress for every block strictly preceding the failing log so
				// earlier clean blocks in the batch are not rescanned on retry.
				if vLog.BlockNumber > start && (!hasCheckpoint || vLog.BlockNumber-1 > checkpointedUpTo) {
					if upErr := watcherUpsertCursor(ctx, dvpCursorName, chainID, escrowAddr.Hex(), vLog.BlockNumber-1); upErr == nil {
						checkpointedUpTo = vLog.BlockNumber - 1
						hasCheckpoint = true
					}
				}
				if ctx.Err() != nil {
					return err
				}

				attempts, qErr := w.recordLogInQuarantine(ctx, chainID, escrowAddr, vLog, orderKeyHex, err.Error(), 1)
				if qErr != nil || attempts < maxWatcherEventAttempts {
					return err
				}

				_ = logger.LogError(
					"Quarantining DvP escrow event after %d failed attempts (tx=%s log=%d block=%d): %v",
					attempts,
					vLog.TxHash.Hex(),
					vLog.Index,
					vLog.BlockNumber,
					err,
				)
				continue
			}
			_ = watcherResolveQuarantine(ctx, chainID, vLog.BlockHash.Hex(), vLog.TxHash.Hex(), vLog.Index)
		}

		if err := watcherUpsertCursor(ctx, dvpCursorName, chainID, escrowAddr.Hex(), end); err != nil {
			return err
		}
		if end == safeBlock {
			break
		}
		start = end + 1
	}
	return nil
}

func (w *DvPWatcher) extractOrderKeyHex(vLog types.Log) *string {
	if len(vLog.Topics) < 2 {
		return nil
	}
	switch vLog.Topics[0] {
	case w.topicDeposited, w.topicSettled, w.topicRefunded, w.topicEmergency:
		key := strings.ToLower(vLog.Topics[1].Hex())
		return &key
	default:
		return nil
	}
}

func (w *DvPWatcher) recordLogInQuarantine(
	ctx context.Context,
	chainID int64,
	escrowAddr common.Address,
	vLog types.Log,
	orderKeyHex *string,
	lastErr string,
	minAttempts int,
) (int, error) {
	topicsHex := make([]string, len(vLog.Topics))
	for i, t := range vLog.Topics {
		topicsHex[i] = t.Hex()
	}
	dataHex := "0x" + hex.EncodeToString(vLog.Data)
	return watcherRecordQuarantine(
		ctx,
		dvpCursorName,
		chainID,
		escrowAddr.Hex(),
		vLog.BlockNumber,
		vLog.BlockHash.Hex(),
		vLog.TxHash.Hex(),
		vLog.Index,
		orderKeyHex,
		topicsHex,
		dataHex,
		lastErr,
		minAttempts,
	)
}

func (w *DvPWatcher) replayQuarantinedEvents(
	ctx context.Context,
	reader dvpChainReader,
	chainID int64,
	escrowAddr common.Address,
	safeBlock uint64,
) {
	items, err := watcherListQuarantine(ctx, dvpCursorName, chainID, escrowAddr.Hex(), 20)
	if err != nil || len(items) == 0 {
		return
	}
	for _, item := range items {
		if ctx.Err() != nil {
			return
		}
		if item.BlockNumber > safeBlock {
			continue
		}

		expectedBlockHash := common.HexToHash(item.BlockHash)
		if expectedBlockHash != (common.Hash{}) && reader != nil {
			hdr, hdrErr := reader.HeaderByNumber(ctx, new(big.Int).SetUint64(item.BlockNumber))
			if hdrErr != nil {
				_ = watcherBumpQuarantine(ctx, item.ID, fmt.Sprintf("verify canonical block %d: %v", item.BlockNumber, hdrErr))
				continue
			}
			if hdr != nil && hdr.Hash() != expectedBlockHash {
				_ = watcherResolveQuarantineID(ctx, item.ID)
				logger.LogWarn(
					"⚠️ Discarding orphaned quarantined DvP escrow event id=%d tx=%s:%d (expected blockHash=%s, canonical=%s)",
					item.ID,
					item.TxHash,
					item.LogIndex,
					expectedBlockHash.Hex(),
					hdr.Hash().Hex(),
				)
				continue
			}
		}

		if item.OrderKeyHex != nil {
			blockedByEarlier, causalErr := watcherHasOrderQuarantine(
				ctx,
				dvpCursorName,
				chainID,
				escrowAddr.Hex(),
				*item.OrderKeyHex,
				item.BlockNumber,
				item.LogIndex,
				item.ID,
			)
			if causalErr != nil {
				continue
			}
			if blockedByEarlier {
				_ = watcherBumpQuarantine(ctx, item.ID, "waiting for earlier quarantined event on same order key")
				continue
			}
		}

		rawData, decErr := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(item.DataHex, "0x"), "0X"))
		if decErr != nil {
			_ = watcherBumpQuarantine(ctx, item.ID, fmt.Sprintf("decode quarantined log data: %v", decErr))
			continue
		}
		topics := make([]common.Hash, len(item.Topics))
		for i, t := range item.Topics {
			topics[i] = common.HexToHash(t)
		}
		vLog := types.Log{
			Address:     escrowAddr,
			Topics:      topics,
			Data:        rawData,
			BlockNumber: item.BlockNumber,
			BlockHash:   expectedBlockHash,
			TxHash:      common.HexToHash(item.TxHash),
			Index:       item.LogIndex,
		}
		if len(vLog.Topics) == 0 {
			_ = watcherResolveQuarantineID(ctx, item.ID)
			continue
		}
		if err := w.handleLog(ctx, vLog); err == nil {
			if item.ID > 0 {
				_ = watcherResolveQuarantineID(ctx, item.ID)
			} else {
				_ = watcherResolveQuarantine(ctx, chainID, item.BlockHash, item.TxHash, item.LogIndex)
			}
			logger.LogInfo("✅ Resolved quarantined DvP escrow event %s:%d on replay", item.TxHash, item.LogIndex)
		} else {
			_ = watcherBumpQuarantine(ctx, item.ID, err.Error())
		}
	}
}

func logIndexPtr(idx uint) *int {
	if idx > math.MaxInt32 {
		return nil
	}
	v := int(idx)
	return &v
}

func (w *DvPWatcher) handleLog(ctx context.Context, vLog types.Log) error {
	txHash := vLog.TxHash.Hex()
	logIdx := logIndexPtr(vLog.Index)
	switch vLog.Topics[0] {
	case w.topicDeposited:
		ev, err := w.parser.ParseDeposited(vLog)
		if err != nil {
			logger.LogWarn("⚠️ Skipping malformed Deposited log in tx %s: %v", txHash, err)
			return nil
		}
		orderRef, assetID, found, err := w.coord.FindOrderByOrderKey(ctx, ev.Payer.Hex(), ev.OrderKey)
		if err != nil {
			return err
		}
		if !found {
			logger.LogWarn("⚠️ Ignoring unmatched Deposited orderKey=%x payer=%s tx=%s", ev.OrderKey, ev.Payer.Hex(), txHash)
			return nil
		}
		return w.coord.OnEscrowDeposited(ctx, assetID, orderRef, txHash, logIdx)

	case w.topicSettled:
		ev, err := w.parser.ParseSettled(vLog)
		if err != nil {
			logger.LogWarn("⚠️ Skipping malformed Settled log in tx %s: %v", txHash, err)
			return nil
		}
		orderRef, assetID, found, err := w.coord.FindOrderByOrderKey(ctx, ev.Payer.Hex(), ev.OrderKey)
		if err != nil {
			return err
		}
		if !found {
			logger.LogWarn("⚠️ Ignoring unmatched Settled orderKey=%x payer=%s tx=%s", ev.OrderKey, ev.Payer.Hex(), txHash)
			return nil
		}
		return w.coord.OnEscrowSettled(ctx, assetID, orderRef, txHash)

	case w.topicRefunded:
		ev, err := w.parser.ParseRefunded(vLog)
		if err != nil {
			logger.LogWarn("⚠️ Skipping malformed Refunded log in tx %s: %v", txHash, err)
			return nil
		}
		orderRef, _, found, err := w.coord.FindOrderByOrderKey(ctx, ev.Payer.Hex(), ev.OrderKey)
		if err != nil {
			return err
		}
		if !found {
			logger.LogWarn("⚠️ Ignoring unmatched Refunded orderKey=%x payer=%s tx=%s", ev.OrderKey, ev.Payer.Hex(), txHash)
			return nil
		}
		return w.coord.OnEscrowRefunded(ctx, orderRef, txHash, logIdx, false)

	case w.topicEmergency:
		ev, err := w.parser.ParseEmergencyReclaimed(vLog)
		if err != nil {
			logger.LogWarn("⚠️ Skipping malformed EmergencyReclaimed log in tx %s: %v", txHash, err)
			return nil
		}
		orderRef, _, found, err := w.coord.FindOrderByOrderKey(ctx, ev.Payer.Hex(), ev.OrderKey)
		if err != nil {
			return err
		}
		if !found {
			logger.LogWarn("⚠️ Ignoring unmatched EmergencyReclaimed orderKey=%x payer=%s tx=%s", ev.OrderKey, ev.Payer.Hex(), txHash)
			return nil
		}
		return w.coord.OnEscrowRefunded(ctx, orderRef, txHash, logIdx, true)
	}
	return nil
}

func confirmationsForChain(chainID int64) uint64 {
	if raw := strings.TrimSpace(os.Getenv("ETH_CONFIRMATIONS")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err == nil {
			return parsed
		}
		logger.LogWarn("⚠️ Invalid ETH_CONFIRMATIONS=%q (%v); falling back to chain default", raw, err)
	}
	if chainID == 31337 || chainID == 1337 {
		return 0
	}
	return 2
}

func initialStartBlock(safeBlock uint64) uint64 {
	if raw := strings.TrimSpace(os.Getenv("ETH_WATCHER_START_BLOCK")); raw != "" {
		parsed, err := strconv.ParseUint(raw, 10, 64)
		if err == nil && parsed <= safeBlock {
			return parsed
		}
		logger.LogWarn("⚠️ Ignoring ETH_WATCHER_START_BLOCK=%q (safeBlock=%d, err=%v); falling back to default lookback", raw, safeBlock, err)
	}
	if safeBlock <= defaultInitialLookback {
		return 0
	}
	return safeBlock - defaultInitialLookback
}
