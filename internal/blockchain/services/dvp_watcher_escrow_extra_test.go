package services

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	appGlobals "github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	_ "github.com/lib/pq"
)

type stubEthService struct {
	callHandler func(call map[string]any) (string, error)
}

func (s *stubEthService) Call(call map[string]any, _ string) (string, error) {
	if s.callHandler == nil {
		return "0x", nil
	}
	return s.callHandler(call)
}

func newInProcessEthClient(t *testing.T, handler func(call map[string]any) (string, error)) *ethclient.Client {
	t.Helper()
	srv := rpc.NewServer()
	if err := srv.RegisterName("eth", &stubEthService{callHandler: handler}); err != nil {
		t.Fatalf("register in-process eth rpc service: %v", err)
	}
	rpcClient := rpc.DialInProc(srv)
	client := ethclient.NewClient(rpcClient)
	t.Cleanup(func() {
		client.Close()
		srv.Stop()
	})
	return client
}

func newClosedSQLDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", "")
	if err != nil {
		t.Fatalf("open inert sql.DB: %v", err)
	}
	_ = db.Close()
	return db
}

func TestDvPWatcherConfigurationAndGuardBranches(t *testing.T) {
	coord := &fakeDvPCoordinator{}
	w := NewDvPWatcher(coord)
	if w.pollInterval != defaultPollInterval {
		t.Fatalf("default pollInterval = %v, want %v", w.pollInterval, defaultPollInterval)
	}
	if w.batchBlocks != defaultLogBatchBlocks {
		t.Fatalf("default batchBlocks = %d, want %d", w.batchBlocks, defaultLogBatchBlocks)
	}

	// Non-positive poll intervals are ignored.
	w.WithPollInterval(0)
	w.WithPollInterval(-5 * time.Second)
	if w.pollInterval != defaultPollInterval {
		t.Fatalf("pollInterval mutated on non-positive input: %v", w.pollInterval)
	}
	w.WithPollInterval(42 * time.Millisecond)
	if w.pollInterval != 42*time.Millisecond {
		t.Fatalf("pollInterval = %v, want 42ms", w.pollInterval)
	}

	// Nil watcher or nil coordinator are safe no-ops in CatchUpOnce, and Run exits cleanly when ctx is cancelled.
	var nilWatcher *DvPWatcher
	if err := nilWatcher.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("nilWatcher.CatchUpOnce = %v, want nil", err)
	}
	noCoord := NewDvPWatcher(nil)
	cancelledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	noCoord.Run(cancelledCtx)
	if err := noCoord.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("noCoord.CatchUpOnce = %v, want nil", err)
	}

	// chainReader falls back to globals.EthClient when w.client is nil.
	prevEth := globals.EthClient
	t.Cleanup(func() { globals.EthClient = prevEth })

	globals.EthClient = nil
	if got := w.chainReader(); got != nil {
		t.Fatalf("expected nil chainReader when both w.client and globals.EthClient are nil")
	}
	if err := w.CatchUpOnce(context.Background()); err != nil {
		t.Fatalf("CatchUpOnce with nil chainReader = %v, want nil", err)
	}

	inProc := newInProcessEthClient(t, nil)
	globals.EthClient = inProc
	if got := w.chainReader(); got != inProc {
		t.Fatalf("expected chainReader to return globals.EthClient fallback")
	}
	globals.EthClient = nil

	// Confirmations and initialStartBlock edge cases.
	t.Setenv("ETH_CONFIRMATIONS", "invalid")
	if got := confirmationsForChain(1337); got != 0 {
		t.Fatalf("confirmationsForChain(1337) = %d, want 0", got)
	}
	if got := confirmationsForChain(31337); got != 0 {
		t.Fatalf("confirmationsForChain(31337) = %d, want 0", got)
	}
	if got := confirmationsForChain(84532); got != 2 {
		t.Fatalf("confirmationsForChain(84532) with invalid env = %d, want 2", got)
	}

	t.Setenv("ETH_WATCHER_START_BLOCK", "not-a-uint")
	if got := initialStartBlock(10); got != 0 {
		t.Fatalf("initialStartBlock(10) with invalid env = %d, want 0", got)
	}
	t.Setenv("ETH_WATCHER_START_BLOCK", "900")
	if got := initialStartBlock(500); got != 0 {
		t.Fatalf("initialStartBlock(500) with start>safe = %d, want 0", got)
	}
}

func TestDvPWatcherCatchUpErrorAndEventBranches(t *testing.T) {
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

	coord := &fakeDvPCoordinator{
		assetID:     7,
		ordersByKey: map[[32]byte]string{},
	}
	reader := &fakeChainReader{
		chainID:     84532, // 2 confirmations by default
		blockNumber: 10,
	}
	w := NewDvPWatcher(coord)
	w.client = reader
	w.batchBlocks = 0 // Exercise fallback to defaultLogBatchBlocks.

	ctx := context.Background()

	// 1. Missing contract role is a clean no-op; transient DB failure surfaces an error;
	// blank or non-hex role addresses are clean no-ops.
	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		return server.ContractDetails{}, database.ErrContractRoleNotFound
	}
	if err := w.CatchUpOnce(ctx); err != nil {
		t.Fatalf("expected nil when watcherGetContractRole returns ErrContractRoleNotFound, got %v", err)
	}
	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		return server.ContractDetails{}, errors.New("transient db failure")
	}
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when watcherGetContractRole fails transiently")
	}

	for _, addr := range []string{"   ", "bad-hex"} {
		watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
			return server.ContractDetails{Address: addr}, nil
		}
		if err := w.CatchUpOnce(ctx); err != nil {
			t.Fatalf("expected nil for role address %q, got %v", addr, err)
		}
	}

	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		return server.ContractDetails{Address: escrow.Hex()}, nil
	}

	// 3. ChainID, BlockNumber, latestBlock < confirmations, and GetCursor errors.
	reader.chainErr = errors.New("chain id rpc down")
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when ChainID fails")
	}
	reader.chainErr = nil

	reader.blockErr = errors.New("block number rpc down")
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when BlockNumber fails")
	}
	reader.blockErr = nil

	reader.blockNumber = 1 // < 2 confirmations on chain 84532
	if err := w.CatchUpOnce(ctx); err != nil {
		t.Fatalf("expected nil when latestBlock < confirmations, got %v", err)
	}
	reader.blockNumber = 10 // safeBlock = 8

	watcherGetCursor = func(_ context.Context, _ string) (database.ChainCursorDTO, bool, error) {
		return database.ChainCursorDTO{}, false, errors.New("cursor db down")
	}
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when watcherGetCursor fails")
	}

	// 4. Cursor reset when persisted contract address differs, FilterLogs error, and UpsertCursor error.
	watcherGetCursor = func(_ context.Context, _ string) (database.ChainCursorDTO, bool, error) {
		return database.ChainCursorDTO{
			CursorName:      dvpCursorName,
			ChainID:         84532,
			ContractAddress: "0x9999999999999999999999999999999999999999",
			LastBlock:       500,
		}, true, nil
	}
	reader.filterErr = errors.New("filter logs timeout")
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when FilterLogs fails")
	}
	reader.filterErr = nil

	watcherUpsertCursor = func(_ context.Context, _ string, _ int64, _ string, _ uint64) error {
		return errors.New("upsert cursor failed")
	}
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when watcherUpsertCursor fails")
	}

	// 5. Malformed logs, topicless logs, unknown topics, and unmatched Settled/Refunded/EmergencyReclaimed
	// are all skipped cleanly while advancing the cursor.
	var lastSaved uint64
	watcherUpsertCursor = func(_ context.Context, _ string, _ int64, _ string, last uint64) error {
		lastSaved = last
		return nil
	}

	abiObj, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		t.Fatalf("load escrow abi: %v", err)
	}

	kUnk, _ := utils.OrderKeyFromReference("ISS-20260418-NOMATCH")
	reader.logs = []types.Log{
		{Address: escrow, BlockNumber: 1, Topics: nil},
		{Address: escrow, BlockNumber: 1, Topics: []common.Hash{common.HexToHash("0xdeadbeef")}},
		// Malformed payload (truncated data / missing indexed topics) for each event kind.
		{Address: escrow, BlockNumber: 2, Topics: []common.Hash{abiObj.Events["Deposited"].ID}, Data: []byte{0x01}},
		{Address: escrow, BlockNumber: 2, Topics: []common.Hash{abiObj.Events["Settled"].ID}, Data: []byte{0x01}},
		{Address: escrow, BlockNumber: 2, Topics: []common.Hash{abiObj.Events["Refunded"].ID}, Data: []byte{0x01}},
		{Address: escrow, BlockNumber: 2, Topics: []common.Hash{abiObj.Events["EmergencyReclaimed"].ID}, Data: []byte{0x01}},
		// Unmatched order keys on Settled, Refunded, EmergencyReclaimed.
		buildEscrowLog(t, escrow, 3, "0xbb01", "Settled",
			[]common.Hash{common.BytesToHash(kUnk[:]), common.BytesToHash(payer.Bytes())},
			big.NewInt(1), big.NewInt(100), big.NewInt(2),
		),
		buildEscrowLog(t, escrow, 3, "0xbb02", "Refunded",
			[]common.Hash{common.BytesToHash(kUnk[:]), common.BytesToHash(payer.Bytes())},
			big.NewInt(102),
		),
		buildEscrowLog(t, escrow, 3, "0xbb03", "EmergencyReclaimed",
			[]common.Hash{common.BytesToHash(kUnk[:]), common.BytesToHash(payer.Bytes())},
			big.NewInt(102),
		),
	}

	if err := w.CatchUpOnce(ctx); err != nil {
		t.Fatalf("CatchUpOnce over ignorable logs failed: %v", err)
	}
	if lastSaved != 8 {
		t.Fatalf("expected cursor to advance to safeBlock=8, got %d", lastSaved)
	}

	// 6. Coordinator FindOrderByOrderKey and handler errors on every event type block cursor advancement.
	refKnown := "ISS-20260418-ERR001"
	kKnown, _ := utils.OrderKeyFromReference(refKnown)
	coord.ordersByKey[kKnown] = refKnown

	eventLogs := []struct {
		name string
		log  types.Log
	}{
		{
			name: "Deposited",
			log: buildEscrowLog(t, escrow, 4, "0xcc01", "Deposited",
				[]common.Hash{common.BytesToHash(kKnown[:]), common.BytesToHash(payer.Bytes()), common.BytesToHash(payTok.Bytes())},
				secTok, big.NewInt(1), big.NewInt(100), big.NewInt(2),
			),
		},
		{
			name: "Settled",
			log: buildEscrowLog(t, escrow, 4, "0xcc02", "Settled",
				[]common.Hash{common.BytesToHash(kKnown[:]), common.BytesToHash(payer.Bytes())},
				big.NewInt(1), big.NewInt(100), big.NewInt(2),
			),
		},
		{
			name: "Refunded",
			log: buildEscrowLog(t, escrow, 4, "0xcc03", "Refunded",
				[]common.Hash{common.BytesToHash(kKnown[:]), common.BytesToHash(payer.Bytes())},
				big.NewInt(102),
			),
		},
		{
			name: "EmergencyReclaimed",
			log: buildEscrowLog(t, escrow, 4, "0xcc04", "EmergencyReclaimed",
				[]common.Hash{common.BytesToHash(kKnown[:]), common.BytesToHash(payer.Bytes())},
				big.NewInt(102),
			),
		},
	}

	for _, tc := range eventLogs {
		reader.logs = []types.Log{tc.log}
		coord.findErr = errors.New("lookup failure")
		if err := w.CatchUpOnce(ctx); err == nil {
			t.Fatalf("%s: expected error when FindOrderByOrderKey fails", tc.name)
		}
		coord.findErr = nil
	}

	reader.logs = []types.Log{eventLogs[1].log}
	coord.setErr = errors.New("settle handler failure")
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when OnEscrowSettled fails")
	}
	coord.setErr = nil

	reader.logs = []types.Log{eventLogs[2].log}
	coord.refErr = errors.New("refund handler failure")
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when OnEscrowRefunded(normal) fails")
	}

	reader.logs = []types.Log{eventLogs[3].log}
	if err := w.CatchUpOnce(ctx); err == nil {
		t.Fatal("expected error when OnEscrowRefunded(emergency) fails")
	}
	coord.refErr = nil
}

func TestDvPWatcherRunReconnectAndLiveHeaders(t *testing.T) {
	origRole := watcherGetContractRole
	origGetCur := watcherGetCursor
	origUpsertCur := watcherUpsertCursor
	t.Cleanup(func() {
		watcherGetContractRole = origRole
		watcherGetCursor = origGetCur
		watcherUpsertCursor = origUpsertCur
	})

	var roleErr atomic.Bool
	roleErr.Store(true) // Fail initial CatchUpOnce and first header/tick catch-up, then recover.

	watcherGetContractRole = func(_ context.Context, _ string) (server.ContractDetails, error) {
		if roleErr.Load() {
			return server.ContractDetails{}, errors.New("transient db error")
		}
		return server.ContractDetails{}, database.ErrContractRoleNotFound
	}
	watcherGetCursor = func(_ context.Context, _ string) (database.ChainCursorDTO, bool, error) {
		return database.ChainCursorDTO{}, false, nil
	}
	watcherUpsertCursor = func(_ context.Context, _ string, _ int64, _ string, _ uint64) error {
		return nil
	}

	coord := &fakeDvPCoordinator{}
	// Start with subscription failure so Run falls back to ticker polling first.
	reader := &fakeChainReader{
		chainID:     31337,
		blockNumber: 1,
		subErr:      errors.New("ws dial refused"),
	}
	w := NewDvPWatcher(coord).WithPollInterval(10 * time.Millisecond)
	w.client = reader

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		w.Run(ctx)
		close(done)
	}()

	// Let initial CatchUpOnce fail and at least one polling tick run with sub == nil.
	time.Sleep(25 * time.Millisecond)

	// Allow subscription to succeed on the next tick.
	reader.mu.Lock()
	reader.subErr = nil
	reader.mu.Unlock()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		reader.mu.Lock()
		subscribed := reader.headOut != nil
		reader.mu.Unlock()
		if subscribed {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Send a nil header (ignored) and a real header while roleErr is still true, then clear roleErr.
	reader.mu.Lock()
	headOut := reader.headOut
	reader.mu.Unlock()
	if headOut == nil {
		cancel()
		t.Fatal("watcher did not establish head subscription after retry")
	}
	headOut <- nil
	headOut <- &types.Header{Number: big.NewInt(2)}
	roleErr.Store(false)
	headOut <- &types.Header{Number: big.NewInt(3)}

	time.Sleep(15 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("DvPWatcher.Run did not stop after context cancellation")
	}
}

func TestDvPEscrowUnitAndStartupPaths(t *testing.T) {
	svc := NewService()
	ctx := context.Background()

	// 1. DeployDvPEscrow rejects invalid payloads synchronously before touching chain or DB.
	if _, err := svc.DeployDvPEscrow(ctx, server.DeployDvPEscrowRequest{}); !errors.Is(err, ErrInvalidDvPEscrowInput) {
		t.Fatalf("DeployDvPEscrow(empty) = %v, want wrapping ErrInvalidDvPEscrowInput", err)
	}

	// 2. EnsureEscrowAgentsAtStartup returns nil immediately when EthClient is nil.
	prevEth := globals.EthClient
	prevDB := appGlobals.DB
	t.Cleanup(func() {
		globals.EthClient = prevEth
		appGlobals.DB = prevDB
	})

	globals.EthClient = nil
	if err := svc.EnsureEscrowAgentsAtStartup(ctx); err != nil {
		t.Fatalf("EnsureEscrowAgentsAtStartup with nil EthClient = %v, want nil", err)
	}

	// 3. With a closed DB and an in-process RPC client (no network), DB errors propagate cleanly.
	appGlobals.DB = newClosedSQLDB(t)
	tokenAddr := common.HexToAddress("0x1000000000000000000000000000000000000001")
	escrowAddr := common.HexToAddress("0x2000000000000000000000000000000000000002")

	if _, err := svc.EnsureEscrowAgent(ctx, tokenAddr.Hex()); err == nil {
		t.Fatal("expected error from EnsureEscrowAgent when database is closed")
	}
	if err := ensureEscrowAgentOnExistingTokens(ctx, escrowAddr); err == nil {
		t.Fatal("expected error from ensureEscrowAgentOnExistingTokens when database is closed")
	}

	globals.EthClient = newInProcessEthClient(t, nil)
	if err := svc.EnsureEscrowAgentsAtStartup(ctx); err == nil {
		t.Fatal("expected error from EnsureEscrowAgentsAtStartup when database returns unexpected error")
	}

	// 4. ensureEscrowAgentOnToken short-circuits with (false, nil) when isAgent() returns true,
	// and propagates RPC errors when eth_call fails.
	trueWord := "0x" + strings.Repeat("0", 63) + "1"
	globals.EthClient = newInProcessEthClient(t, func(_ map[string]any) (string, error) {
		return trueWord, nil
	})
	granted, err := ensureEscrowAgentOnToken(ctx, tokenAddr, escrowAddr)
	if err != nil || granted {
		t.Fatalf("ensureEscrowAgentOnToken(already agent) = (%v, %v), want (false, nil)", granted, err)
	}

	globals.EthClient = newInProcessEthClient(t, func(_ map[string]any) (string, error) {
		return "", errors.New("in-process rpc failure")
	})
	if _, err := ensureEscrowAgentOnToken(ctx, tokenAddr, escrowAddr); err == nil {
		t.Fatal("expected error from ensureEscrowAgentOnToken when isAgent RPC call fails")
	}

	// 5. ensureEscrowOwnershipTransfer pure read-check branches via in-process ABI responses.
	escrowABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		t.Fatalf("load escrow abi: %v", err)
	}
	ownerSel := "0x" + hex.EncodeToString(escrowABI.Methods["owner"].ID)
	pendingSel := "0x" + hex.EncodeToString(escrowABI.Methods["pendingOwner"].ID)

	encodeAddrWord := func(a common.Address) string {
		return "0x" + strings.Repeat("0", 24) + strings.ToLower(a.Hex()[2:])
	}

	signer := common.HexToAddress("0x3000000000000000000000000000000000000003")
	target := common.HexToAddress("0x4000000000000000000000000000000000000004")
	stranger := common.HexToAddress("0x5000000000000000000000000000000000000005")

	extractInput := func(call map[string]any) string {
		if v, ok := call["input"].(string); ok && v != "" {
			return v
		}
		if v, ok := call["data"].(string); ok {
			return v
		}
		return ""
	}

	// Case A: targetOwner is already owner -> immediate nil.
	clientAlreadyOwner := newInProcessEthClient(t, func(call map[string]any) (string, error) {
		if strings.HasPrefix(extractInput(call), ownerSel) {
			return encodeAddrWord(target), nil
		}
		return encodeAddrWord(common.Address{}), nil
	})
	escrowBinding, err := contracts.NewTookenDvPEscrow(escrowAddr, clientAlreadyOwner)
	if err != nil {
		t.Fatalf("bind escrow: %v", err)
	}
	if err := ensureEscrowOwnershipTransfer(ctx, escrowBinding, signer, target); err != nil {
		t.Fatalf("ensureEscrowOwnershipTransfer(already owner) = %v, want nil", err)
	}

	// Case B: signer is owner and targetOwner is already pendingOwner -> immediate nil.
	clientAlreadyPending := newInProcessEthClient(t, func(call map[string]any) (string, error) {
		in := extractInput(call)
		switch {
		case strings.HasPrefix(in, ownerSel):
			return encodeAddrWord(signer), nil
		case strings.HasPrefix(in, pendingSel):
			return encodeAddrWord(target), nil
		default:
			return encodeAddrWord(common.Address{}), nil
		}
	})
	escrowPending, _ := contracts.NewTookenDvPEscrow(escrowAddr, clientAlreadyPending)
	if err := ensureEscrowOwnershipTransfer(ctx, escrowPending, signer, target); err != nil {
		t.Fatalf("ensureEscrowOwnershipTransfer(already pending) = %v, want nil", err)
	}

	// Case C: currentOwner is neither signer nor targetOwner -> error.
	clientStrangerOwner := newInProcessEthClient(t, func(call map[string]any) (string, error) {
		if strings.HasPrefix(extractInput(call), ownerSel) {
			return encodeAddrWord(stranger), nil
		}
		return encodeAddrWord(common.Address{}), nil
	})
	escrowStranger, _ := contracts.NewTookenDvPEscrow(escrowAddr, clientStrangerOwner)
	if err := ensureEscrowOwnershipTransfer(ctx, escrowStranger, signer, target); err == nil {
		t.Fatal("expected error when current owner is neither signer nor targetOwner")
	}

	// Case D: owner() RPC error and pendingOwner() RPC error.
	clientOwnerErr := newInProcessEthClient(t, func(_ map[string]any) (string, error) {
		return "", errors.New("owner call failed")
	})
	escrowOwnerErr, _ := contracts.NewTookenDvPEscrow(escrowAddr, clientOwnerErr)
	if err := ensureEscrowOwnershipTransfer(ctx, escrowOwnerErr, signer, target); err == nil {
		t.Fatal("expected error when owner() call fails")
	}

	clientPendingErr := newInProcessEthClient(t, func(call map[string]any) (string, error) {
		if strings.HasPrefix(extractInput(call), ownerSel) {
			return encodeAddrWord(signer), nil
		}
		return "", errors.New("pendingOwner call failed")
	})
	escrowPendingErr, _ := contracts.NewTookenDvPEscrow(escrowAddr, clientPendingErr)
	if err := ensureEscrowOwnershipTransfer(ctx, escrowPendingErr, signer, target); err == nil {
		t.Fatal("expected error when pendingOwner() call fails")
	}
}
