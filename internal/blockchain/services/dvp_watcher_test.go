package services

import (
	"context"
	"errors"
	"math"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

type fakeSub struct {
	errCh chan error
	once  sync.Once
}

func (s *fakeSub) Unsubscribe()      { s.once.Do(func() { close(s.errCh) }) }
func (s *fakeSub) Err() <-chan error { return s.errCh }

type fakeChainReader struct {
	mu          sync.Mutex
	chainID     int64
	chainErr    error
	blockNumber uint64
	blockErr    error
	headers     map[uint64]*types.Header
	headerErr   error
	logs        []types.Log
	filterErr   error
	subErr      error
	headOut     chan<- *types.Header
	sub         *fakeSub
}

func (r *fakeChainReader) ChainID(_ context.Context) (*big.Int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.chainErr != nil {
		return nil, r.chainErr
	}
	return big.NewInt(r.chainID), nil
}

func (r *fakeChainReader) BlockNumber(_ context.Context) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blockNumber, r.blockErr
}

func (r *fakeChainReader) HeaderByNumber(_ context.Context, number *big.Int) (*types.Header, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.headerErr != nil {
		return nil, r.headerErr
	}
	if number != nil && r.headers != nil {
		if hdr, ok := r.headers[number.Uint64()]; ok {
			return hdr, nil
		}
	}
	return nil, nil
}

func (r *fakeChainReader) FilterLogs(_ context.Context, q ethereum.FilterQuery) ([]types.Log, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.filterErr != nil {
		return nil, r.filterErr
	}
	var out []types.Log
	from := q.FromBlock.Uint64()
	to := q.ToBlock.Uint64()
	for _, l := range r.logs {
		if l.BlockNumber >= from && l.BlockNumber <= to {
			out = append(out, l)
		}
	}
	return out, nil
}

func (r *fakeChainReader) SubscribeNewHead(_ context.Context, ch chan<- *types.Header) (ethereum.Subscription, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.subErr != nil {
		return nil, r.subErr
	}
	r.headOut = ch
	r.sub = &fakeSub{errCh: make(chan error, 1)}
	return r.sub, nil
}

type fakeDvPCoordinator struct {
	mu          sync.Mutex
	ordersByKey map[[32]byte]string
	assetID     int
	findErr     error
	depErr      error
	setErr      error
	refErr      error

	deposited []string
	settled   []string
	refunded  []string
	emergency []string
}

func (c *fakeDvPCoordinator) FindOrderByOrderKey(_ context.Context, _ string, key [32]byte) (string, int, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.findErr != nil {
		return "", 0, false, c.findErr
	}
	ref, ok := c.ordersByKey[key]
	return ref, c.assetID, ok, nil
}

func (c *fakeDvPCoordinator) OnEscrowDeposited(_ context.Context, _ int, orderRef, _ string, _ *int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.depErr != nil {
		return c.depErr
	}
	c.deposited = append(c.deposited, orderRef)
	return nil
}

func (c *fakeDvPCoordinator) OnEscrowSettled(_ context.Context, _ int, orderRef, _ string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.setErr != nil {
		return c.setErr
	}
	c.settled = append(c.settled, orderRef)
	return nil
}

func (c *fakeDvPCoordinator) OnEscrowRefunded(_ context.Context, orderRef, _ string, _ *int, emergency bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refErr != nil {
		return c.refErr
	}
	if emergency {
		c.emergency = append(c.emergency, orderRef)
	} else {
		c.refunded = append(c.refunded, orderRef)
	}
	return nil
}

func buildEscrowLog(t *testing.T, escrow common.Address, block uint64, txHex string, eventName string, indexedTopics []common.Hash, nonIndexed ...any) types.Log {
	t.Helper()
	abiObj, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		t.Fatalf("get abi: %v", err)
	}
	ev := abiObj.Events[eventName]
	data, err := ev.Inputs.NonIndexed().Pack(nonIndexed...)
	if err != nil {
		t.Fatalf("pack %s: %v", eventName, err)
	}
	topics := append([]common.Hash{ev.ID}, indexedTopics...)
	return types.Log{
		Address:     escrow,
		Topics:      topics,
		Data:        data,
		BlockNumber: block,
		TxHash:      common.HexToHash(txHex),
	}
}

func TestDvPWatcherCatchUpAndEvents(t *testing.T) {
	origRole := watcherGetContractRole
	origGetCur := watcherGetCursor
	origUpsertCur := watcherUpsertCursor
	t.Cleanup(func() {
		watcherGetContractRole = origRole
		watcherGetCursor = origGetCur
		watcherUpsertCursor = origUpsertCur
	})

	escrow := common.HexToAddress("0x1111111111111111111111111111111111111111")
	payer := common.HexToAddress("0x2222222222222222222222222222222222222222")
	payTok := common.HexToAddress("0x3333333333333333333333333333333333333333")
	secTok := common.HexToAddress("0x4444444444444444444444444444444444444444")

	refDep := "ISS-20260417-DEP001"
	refSet := "ISS-20260417-SET001"
	refRef := "ISS-20260417-REF001"
	refEmg := "ISS-20260417-EMG001"
	refUnk := "ISS-20260417-UNK001"

	kDep, _ := utils.OrderKeyFromReference(refDep)
	kSet, _ := utils.OrderKeyFromReference(refSet)
	kRef, _ := utils.OrderKeyFromReference(refRef)
	kEmg, _ := utils.OrderKeyFromReference(refEmg)
	kUnk, _ := utils.OrderKeyFromReference(refUnk)

	var persisted database.ChainCursorDTO
	var hasPersisted bool

	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		return server.ContractDetails{Address: escrow.Hex()}, nil
	}
	watcherGetCursor = func(_ context.Context, _ string) (database.ChainCursorDTO, bool, error) {
		return persisted, hasPersisted, nil
	}
	watcherUpsertCursor = func(_ context.Context, name string, chainID int64, addr string, last uint64) error {
		persisted = database.ChainCursorDTO{
			CursorName:      name,
			ChainID:         chainID,
			ContractAddress: addr,
			LastBlock:       last,
		}
		hasPersisted = true
		return nil
	}

	logs := []types.Log{
		// Removed log should be ignored.
		{Removed: true, BlockNumber: 1, Topics: []common.Hash{common.HexToHash("0x01")}},
		buildEscrowLog(t, escrow, 2, "0xaa01", "Deposited",
			[]common.Hash{common.BytesToHash(kDep[:]), common.BytesToHash(payer.Bytes()), common.BytesToHash(payTok.Bytes())},
			secTok, big.NewInt(5), big.NewInt(500_000_000), big.NewInt(12_500_000),
		),
		buildEscrowLog(t, escrow, 3, "0xaa02", "Settled",
			[]common.Hash{common.BytesToHash(kSet[:]), common.BytesToHash(payer.Bytes())},
			big.NewInt(5), big.NewInt(500_000_000), big.NewInt(12_500_000),
		),
		buildEscrowLog(t, escrow, 4, "0xaa03", "Refunded",
			[]common.Hash{common.BytesToHash(kRef[:]), common.BytesToHash(payer.Bytes())},
			big.NewInt(512_500_000),
		),
		buildEscrowLog(t, escrow, 5, "0xaa04", "EmergencyReclaimed",
			[]common.Hash{common.BytesToHash(kEmg[:]), common.BytesToHash(payer.Bytes())},
			big.NewInt(512_500_000),
		),
		// Unmatched orderKey should be logged and skipped without blocking cursor.
		buildEscrowLog(t, escrow, 6, "0xaa05", "Deposited",
			[]common.Hash{common.BytesToHash(kUnk[:]), common.BytesToHash(payer.Bytes()), common.BytesToHash(payTok.Bytes())},
			secTok, big.NewInt(1), big.NewInt(100_000_000), big.NewInt(2_500_000),
		),
	}

	coord := &fakeDvPCoordinator{
		assetID: 9,
		ordersByKey: map[[32]byte]string{
			kDep: refDep,
			kSet: refSet,
			kRef: refRef,
			kEmg: refEmg,
		},
	}
	reader := &fakeChainReader{
		chainID:     31337,
		blockNumber: 6,
		logs:        logs,
	}

	w := NewDvPWatcher(coord)
	w.client = reader
	w.batchBlocks = 2 // Exercise multi-batch scanning across [0..1], [2..3], [4..5], [6..6].

	if err := w.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("CatchUpOnce failed: %v", err)
	}
	if !hasPersisted || persisted.LastBlock != 6 {
		t.Fatalf("expected cursor at block 6, got %+v (has=%t)", persisted, hasPersisted)
	}
	if len(coord.deposited) != 1 || coord.deposited[0] != refDep {
		t.Fatalf("unexpected deposited: %+v", coord.deposited)
	}
	if len(coord.settled) != 1 || coord.settled[0] != refSet {
		t.Fatalf("unexpected settled: %+v", coord.settled)
	}
	if len(coord.refunded) != 1 || coord.refunded[0] != refRef {
		t.Fatalf("unexpected refunded: %+v", coord.refunded)
	}
	if len(coord.emergency) != 1 || coord.emergency[0] != refEmg {
		t.Fatalf("unexpected emergency: %+v", coord.emergency)
	}

	// Second CatchUpOnce at same block is a clean no-op.
	if err := w.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("second CatchUpOnce failed: %v", err)
	}
	if len(coord.deposited) != 1 {
		t.Fatalf("expected idempotent no-op when cursor already at head")
	}

	// Transient coordinator error prevents cursor advancement.
	reader.blockNumber = 8
	reader.logs = append(reader.logs, buildEscrowLog(t, escrow, 8, "0xaa08", "Deposited",
		[]common.Hash{common.BytesToHash(kDep[:]), common.BytesToHash(payer.Bytes()), common.BytesToHash(payTok.Bytes())},
		secTok, big.NewInt(5), big.NewInt(500_000_000), big.NewInt(12_500_000),
	))
	coord.depErr = errors.New("temporary db outage")
	if err := w.CatchUpOnce(context.Background()); err == nil {
		t.Fatalf("expected error on transient db outage")
	}
	if persisted.LastBlock >= 8 {
		t.Fatalf("cursor must NOT advance past failed block 8, got %d", persisted.LastBlock)
	}
	coord.depErr = nil
	if err := w.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("recovery CatchUpOnce failed: %v", err)
	}
	if persisted.LastBlock != 8 || len(coord.deposited) != 2 {
		t.Fatalf("expected recovery to process block 8 and advance cursor, got last=%d dep=%d", persisted.LastBlock, len(coord.deposited))
	}
}

func TestDvPWatcherRunAndConfirmations(t *testing.T) {
	origRole := watcherGetContractRole
	origGetCur := watcherGetCursor
	origUpsertCur := watcherUpsertCursor
	t.Cleanup(func() {
		watcherGetContractRole = origRole
		watcherGetCursor = origGetCur
		watcherUpsertCursor = origUpsertCur
	})

	t.Setenv("ETH_CONFIRMATIONS", "3")
	if got := confirmationsForChain(31337); got != 3 {
		t.Fatalf("expected ETH_CONFIRMATIONS=3, got %d", got)
	}
	t.Setenv("ETH_CONFIRMATIONS", "")
	if got := confirmationsForChain(84532); got != 2 {
		t.Fatalf("expected default 2 confirmations on Base Sepolia, got %d", got)
	}

	t.Setenv("ETH_WATCHER_START_BLOCK", "100")
	if got := initialStartBlock(500); got != 100 {
		t.Fatalf("expected ETH_WATCHER_START_BLOCK=100, got %d", got)
	}
	t.Setenv("ETH_WATCHER_START_BLOCK", "")
	if got := initialStartBlock(100_000); got != 50_000 {
		t.Fatalf("expected lookback start block 50000, got %d", got)
	}

	// Missing DVP_ESCROW role is a clean no-op.
	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		return server.ContractDetails{}, nil
	}
	watcherGetCursor = func(_ context.Context, _ string) (database.ChainCursorDTO, bool, error) {
		return database.ChainCursorDTO{}, false, nil
	}
	watcherUpsertCursor = func(_ context.Context, _ string, _ int64, _ string, _ uint64) error { return nil }

	coord := &fakeDvPCoordinator{}
	reader := &fakeChainReader{chainID: 31337, blockNumber: 1}
	w := NewDvPWatcher(coord).WithPollInterval(15 * time.Millisecond)
	w.client = reader

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()

	time.Sleep(25 * time.Millisecond)
	reader.mu.Lock()
	if reader.headOut != nil {
		reader.headOut <- &types.Header{Number: big.NewInt(2)}
	}
	if reader.sub != nil {
		reader.sub.errCh <- errors.New("ws dropped")
	}
	reader.mu.Unlock()
	time.Sleep(25 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("DvPWatcher.Run did not exit on context cancel")
	}
}

func TestDvPWatcherQuarantineReorgAndCausalOrdering(t *testing.T) {
	origRole := watcherGetContractRole
	origGetCur := watcherGetCursor
	origUpsertCur := watcherUpsertCursor
	origRecordQ := watcherRecordQuarantine
	origListQ := watcherListQuarantine
	origHasOrderQ := watcherHasOrderQuarantine
	origBumpQ := watcherBumpQuarantine
	origResolveQID := watcherResolveQuarantineID
	origResolveQ := watcherResolveQuarantine
	t.Cleanup(func() {
		watcherGetContractRole = origRole
		watcherGetCursor = origGetCur
		watcherUpsertCursor = origUpsertCur
		watcherRecordQuarantine = origRecordQ
		watcherListQuarantine = origListQ
		watcherHasOrderQuarantine = origHasOrderQ
		watcherBumpQuarantine = origBumpQ
		watcherResolveQuarantineID = origResolveQID
		watcherResolveQuarantine = origResolveQ
	})

	escrow := common.HexToAddress("0x1111111111111111111111111111111111111111")
	payer := common.HexToAddress("0x2222222222222222222222222222222222222222")
	ref := "ISS-20260417-CAUSAL1"
	orderKey, _ := utils.OrderKeyFromReference(ref)
	orderKeyHex := common.BytesToHash(orderKey[:]).Hex()

	canonHdr10 := &types.Header{Number: big.NewInt(10), Extra: []byte("canon-10")}
	canonHdr11 := &types.Header{Number: big.NewInt(11), Extra: []byte("canon-11")}
	settledLog := buildEscrowLog(t, escrow, 11, "0xbb11", "Settled",
		[]common.Hash{common.BytesToHash(orderKey[:]), common.BytesToHash(payer.Bytes())},
		big.NewInt(5), big.NewInt(500_000_000), big.NewInt(0),
	)
	settledLog.BlockHash = canonHdr11.Hash()

	var (
		resolvedByID     []int64
		bumpedIDs        []int64
		recordedMinTries []int
	)

	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		return server.ContractDetails{Address: escrow.Hex()}, nil
	}
	watcherGetCursor = func(_ context.Context, _ string) (database.ChainCursorDTO, bool, error) {
		return database.ChainCursorDTO{
			CursorName:      dvpCursorName,
			ChainID:         31337,
			ContractAddress: escrow.Hex(),
			LastBlock:       10,
		}, true, nil
	}
	watcherUpsertCursor = func(_ context.Context, _ string, _ int64, _ string, _ uint64) error { return nil }
	watcherResolveQuarantineID = func(_ context.Context, id int64) error {
		resolvedByID = append(resolvedByID, id)
		return nil
	}
	watcherResolveQuarantine = func(_ context.Context, _ int64, _, _ string, _ uint) error { return nil }
	watcherBumpQuarantine = func(_ context.Context, id int64, _ string) error {
		bumpedIDs = append(bumpedIDs, id)
		return nil
	}
	watcherRecordQuarantine = func(_ context.Context, _ string, _ int64, _ string, _ uint64, _, _ string, _ uint, _ *string, _ []string, _, _ string, minAttempts int) (int, error) {
		recordedMinTries = append(recordedMinTries, minAttempts)
		return minAttempts, nil
	}

	// Quarantine contains:
	// - ID 1: orphaned reorged event at block 10 (mismatched block hash) -> resolved/discarded immediately
	// - ID 2: canonical Settled event at block 11 blocked by an earlier unresolved quarantine on the same orderKey -> bumped/deferred
	topicsStr := make([]string, len(settledLog.Topics))
	for i, tp := range settledLog.Topics {
		topicsStr[i] = tp.Hex()
	}
	watcherListQuarantine = func(_ context.Context, _ string, _ int64, _ string, _ int) ([]database.QuarantinedChainEventDTO, error) {
		return []database.QuarantinedChainEventDTO{
			{
				ID:              1,
				CursorName:      dvpCursorName,
				ChainID:         31337,
				ContractAddress: escrow.Hex(),
				BlockNumber:     10,
				BlockHash:       common.HexToHash("0xdeadbeef").Hex(),
				TxHash:          common.HexToHash("0xaa10").Hex(),
				OrderKeyHex:     &orderKeyHex,
				Topics:          topicsStr,
			},
			{
				ID:              2,
				CursorName:      dvpCursorName,
				ChainID:         31337,
				ContractAddress: escrow.Hex(),
				BlockNumber:     11,
				BlockHash:       canonHdr11.Hash().Hex(),
				TxHash:          settledLog.TxHash.Hex(),
				OrderKeyHex:     &orderKeyHex,
				Topics:          topicsStr,
			},
		}, nil
	}
	watcherHasOrderQuarantine = func(_ context.Context, _ string, _ int64, _, _ string, _ uint64, _ uint, _ int64) (bool, error) {
		return true, nil
	}

	coord := &fakeDvPCoordinator{
		assetID:     9,
		ordersByKey: map[[32]byte]string{orderKey: ref},
	}
	reader := &fakeChainReader{
		chainID:     31337,
		blockNumber: 11,
		headers: map[uint64]*types.Header{
			10: canonHdr10,
			11: canonHdr11,
		},
		logs: []types.Log{settledLog},
	}

	w := NewDvPWatcher(coord)
	w.client = reader
	if err := w.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("CatchUpOnce with quarantine reorg + causal deferral failed: %v", err)
	}
	if len(resolvedByID) != 1 || resolvedByID[0] != 1 {
		t.Fatalf("resolvedByID = %v, want [1] (orphaned reorged row)", resolvedByID)
	}
	if len(bumpedIDs) != 1 || bumpedIDs[0] != 2 {
		t.Fatalf("bumpedIDs = %v, want [2] (causally blocked row)", bumpedIDs)
	}
	if len(recordedMinTries) != 1 || recordedMinTries[0] != maxWatcherEventAttempts {
		t.Fatalf("recordedMinTries = %v, want [%d] for live log behind quarantined predecessor", recordedMinTries, maxWatcherEventAttempts)
	}
	if len(coord.settled) != 0 {
		t.Fatalf("expected Settled not to execute ahead of quarantined predecessor, got %v", coord.settled)
	}
}

func TestDvPWatcherQuarantineEdgeBranchesAndHelperCoverage(t *testing.T) {
	origRole := watcherGetContractRole
	origGetCur := watcherGetCursor
	origUpsertCur := watcherUpsertCursor
	origRecordQ := watcherRecordQuarantine
	origListQ := watcherListQuarantine
	origHasOrderQ := watcherHasOrderQuarantine
	origBumpQ := watcherBumpQuarantine
	origResolveQID := watcherResolveQuarantineID
	origResolveQ := watcherResolveQuarantine
	t.Cleanup(func() {
		watcherGetContractRole = origRole
		watcherGetCursor = origGetCur
		watcherUpsertCursor = origUpsertCur
		watcherRecordQuarantine = origRecordQ
		watcherListQuarantine = origListQ
		watcherHasOrderQuarantine = origHasOrderQ
		watcherBumpQuarantine = origBumpQ
		watcherResolveQuarantineID = origResolveQID
		watcherResolveQuarantine = origResolveQ
	})
	t.Setenv("ETH_CONFIRMATIONS", "0")

	escrow := common.HexToAddress("0x3333333333333333333333333333333333333333")
	investor := common.HexToAddress("0x5555555555555555555555555555555555555555")
	token := common.HexToAddress("0x4444444444444444444444444444444444444444")

	orderKey, err := utils.OrderKeyFromReference("ISS-EDGE-QUAR")
	if err != nil {
		t.Fatal(err)
	}

	coord := &fakeDvPCoordinator{ordersByKey: map[[32]byte]string{}}
	w := NewDvPWatcher(coord)

	// logIndexPtr and extractOrderKeyHex edge cases.
	if got := logIndexPtr(uint(math.MaxInt32) + 1); got != nil {
		t.Fatalf("logIndexPtr(overflow) = %v, want nil", got)
	}
	if got := w.extractOrderKeyHex(types.Log{}); got != nil {
		t.Fatalf("extractOrderKeyHex(empty) = %v, want nil", got)
	}
	if got := w.extractOrderKeyHex(types.Log{Topics: []common.Hash{common.HexToHash("0xdead"), common.BytesToHash(orderKey[:])}}); got != nil {
		t.Fatalf("extractOrderKeyHex(unknown topic) = %v, want nil", got)
	}
	refLog := buildEscrowLog(t, escrow, 10, "0xcc01", "Refunded",
		[]common.Hash{common.BytesToHash(orderKey[:]), common.BytesToHash(investor.Bytes())},
		big.NewInt(100),
	)
	if got := w.extractOrderKeyHex(refLog); got == nil || *got == "" {
		t.Fatalf("extractOrderKeyHex(Refunded) = %v, want non-empty", got)
	}
	emgLog := buildEscrowLog(t, escrow, 10, "0xcc02", "EmergencyReclaimed",
		[]common.Hash{common.BytesToHash(orderKey[:]), common.BytesToHash(investor.Bytes())},
		big.NewInt(100),
	)
	if got := w.extractOrderKeyHex(emgLog); got == nil || *got == "" {
		t.Fatalf("extractOrderKeyHex(EmergencyReclaimed) = %v, want non-empty", got)
	}

	// replayQuarantinedEvents skips items above safeBlock, bumps header error, resolves empty topics, and handles corrupt hex data.
	var bumpedIDs, resolvedIDs []int64
	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		return server.ContractDetails{Address: escrow.Hex()}, nil
	}
	watcherUpsertCursor = func(_ context.Context, _ string, _ int64, _ string, _ uint64) error { return nil }
	watcherResolveQuarantineID = func(_ context.Context, id int64) error {
		resolvedIDs = append(resolvedIDs, id)
		return nil
	}
	watcherResolveQuarantine = func(_ context.Context, _ int64, _, _ string, _ uint) error { return nil }
	watcherBumpQuarantine = func(_ context.Context, id int64, _ string) error {
		bumpedIDs = append(bumpedIDs, id)
		return nil
	}

	canonHdr10 := &types.Header{Number: big.NewInt(10), Extra: []byte("edge-10")}
	watcherGetCursor = func(_ context.Context, _ string) (database.ChainCursorDTO, bool, error) {
		return database.ChainCursorDTO{
			CursorName:      dvpCursorName,
			ChainID:         31337,
			ContractAddress: escrow.Hex(),
			LastBlock:       10,
		}, true, nil
	}
	watcherListQuarantine = func(_ context.Context, _ string, _ int64, _ string, _ int) ([]database.QuarantinedChainEventDTO, error) {
		return []database.QuarantinedChainEventDTO{
			{ID: 11, BlockNumber: 99, BlockHash: canonHdr10.Hash().Hex()}, // above safeBlock -> skipped
			{ID: 12, BlockNumber: 9, BlockHash: canonHdr10.Hash().Hex()},  // missing header -> bumped
			{ID: 13, BlockNumber: 10, BlockHash: canonHdr10.Hash().Hex()}, // empty topics -> resolved
			{
				ID:          14,
				BlockNumber: 10,
				BlockHash:   canonHdr10.Hash().Hex(),
				DataHex:     "0xzz", // invalid hex -> bumped
			},
		}, nil
	}

	reader := &fakeChainReader{
		chainID:     31337,
		blockNumber: 10,
		headers: map[uint64]*types.Header{
			10: canonHdr10,
		},
	}
	w.client = reader
	if err := w.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("CatchUpOnce quarantine edge cases failed: %v", err)
	}
	if len(bumpedIDs) != 1 || bumpedIDs[0] != 14 || len(resolvedIDs) != 2 {
		t.Fatalf("bumpedIDs=%v resolvedIDs=%v, want [14] bumped and [12 13] resolved", bumpedIDs, resolvedIDs)
	}

	// Header RPC error during quarantine replay bumps the item without aborting CatchUpOnce.
	bumpedIDs = nil
	reader.headerErr = errors.New("header rpc down")
	watcherListQuarantine = func(_ context.Context, _ string, _ int64, _ string, _ int) ([]database.QuarantinedChainEventDTO, error) {
		return []database.QuarantinedChainEventDTO{
			{ID: 15, BlockNumber: 10, BlockHash: canonHdr10.Hash().Hex()},
		}, nil
	}
	if err := w.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("CatchUpOnce headerErr failed: %v", err)
	}
	reader.headerErr = nil
	if len(bumpedIDs) != 1 || bumpedIDs[0] != 15 {
		t.Fatalf("headerErr bumpedIDs = %v, want [15]", bumpedIDs)
	}

	// Live processBlockRange checkpoints vLog.BlockNumber - 1 when watcherHasOrderQuarantine returns a DB error.
	watcherListQuarantine = func(_ context.Context, _ string, _ int64, _ string, _ int) ([]database.QuarantinedChainEventDTO, error) {
		return nil, nil
	}
	watcherHasOrderQuarantine = func(_ context.Context, _ string, _ int64, _, _ string, _ uint64, _ uint, _ int64) (bool, error) {
		return false, errors.New("db query timeout")
	}
	var savedBlocks []uint64
	watcherUpsertCursor = func(_ context.Context, _ string, _ int64, _ string, blk uint64) error {
		savedBlocks = append(savedBlocks, blk)
		return nil
	}
	hdr12 := &types.Header{Number: big.NewInt(12), Extra: []byte("edge-12")}
	depLog12 := buildEscrowLog(t, escrow, 12, "0xcc12", "Deposited",
		[]common.Hash{common.BytesToHash(orderKey[:]), common.BytesToHash(investor.Bytes()), common.BytesToHash(token.Bytes())},
		token, big.NewInt(1), big.NewInt(100_000_000), big.NewInt(2_500_000),
	)
	depLog12.BlockHash = hdr12.Hash()
	reader.blockNumber = 12
	reader.headers[12] = hdr12
	reader.logs = []types.Log{depLog12}

	if err := w.CatchUpOnce(context.Background()); err == nil {
		t.Fatal("expected CatchUpOnce to surface watcherHasOrderQuarantine error")
	}
	if len(savedBlocks) != 1 || savedBlocks[0] != 11 {
		t.Fatalf("savedBlocks = %v, want [11] checkpoint before block 12 failure", savedBlocks)
	}
}
