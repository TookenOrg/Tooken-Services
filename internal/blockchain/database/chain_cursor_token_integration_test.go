//go:build integration

package database

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/ethereum/go-ethereum/common"
)

func useScratchBlockchainDB(t *testing.T) *sql.DB {
	t.Helper()
	prev := globals.DB
	db := testenv.ScratchDatabase(t, "tooken_it_blk_cursor_db")
	globals.DB = db
	t.Cleanup(func() {
		globals.DB = prev
	})
	return db
}

func TestChainCursorLifecycle(t *testing.T) {
	useScratchBlockchainDB(t)
	ctx := context.Background()

	const (
		cursorName = "dvp_escrow"
		escrowAddr = "0x1111111111111111111111111111111111111111"
		otherAddr  = "0x2222222222222222222222222222222222222222"
	)

	t.Run("canceled context errors", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		if _, _, err := GetChainCursor(canceledCtx, cursorName); err == nil {
			t.Fatal("expected error from GetChainCursor on canceled context")
		}
		if err := UpsertChainCursor(canceledCtx, cursorName, 84532, escrowAddr, 10); err == nil {
			t.Fatal("expected error from UpsertChainCursor on canceled context")
		}
	})

	t.Run("missing cursor returns zero value and found false", func(t *testing.T) {
		got, found, err := GetChainCursor(ctx, "nonexistent_cursor")
		if err != nil {
			t.Fatalf("GetChainCursor(missing) unexpected error: %v", err)
		}
		if found {
			t.Fatalf("GetChainCursor(missing) found = true, want false (dto=%+v)", got)
		}
		if got != (ChainCursorDTO{}) {
			t.Fatalf("GetChainCursor(missing) dto = %+v, want zero ChainCursorDTO", got)
		}
	})

	t.Run("insert, monotonic advance, non-regression, and constraint validation", func(t *testing.T) {
		// Insert at block 0 first to cover the zero-block scan branch.
		if err := UpsertChainCursor(ctx, cursorName, 84532, escrowAddr, 0); err != nil {
			t.Fatalf("UpsertChainCursor(initial 0) failed: %v", err)
		}
		got, found, err := GetChainCursor(ctx, cursorName)
		if err != nil {
			t.Fatalf("GetChainCursor after initial 0 failed: %v", err)
		}
		if !found || got.LastBlock != 0 || got.ChainID != 84532 || got.ContractAddress != escrowAddr {
			t.Fatalf("unexpected cursor at block 0: found=%v dto=%+v", found, got)
		}

		// Monotonic advance from 0 to 150.
		if err := UpsertChainCursor(ctx, cursorName, 84532, escrowAddr, 150); err != nil {
			t.Fatalf("UpsertChainCursor(advance 150) failed: %v", err)
		}
		got, found, err = GetChainCursor(ctx, cursorName)
		if err != nil {
			t.Fatalf("GetChainCursor after advance 150 failed: %v", err)
		}
		if !found || got.LastBlock != 150 {
			t.Fatalf("expected LastBlock=150, got found=%v dto=%+v", found, got)
		}

		// Attempting to write a lower block for the same chain and contract must not regress.
		if err := UpsertChainCursor(ctx, cursorName, 84532, escrowAddr, 120); err != nil {
			t.Fatalf("UpsertChainCursor(lower 120) failed: %v", err)
		}
		got, found, err = GetChainCursor(ctx, cursorName)
		if err != nil {
			t.Fatalf("GetChainCursor after lower block write failed: %v", err)
		}
		if !found || got.LastBlock != 150 {
			t.Fatalf("cursor regressed from 150 to %d on lower block upsert", got.LastBlock)
		}

		// Switching to a redeployed contract address resets the cursor to the new block.
		if err := UpsertChainCursor(ctx, cursorName, 84532, otherAddr, 12); err != nil {
			t.Fatalf("UpsertChainCursor(redeployed contract) failed: %v", err)
		}
		got, found, err = GetChainCursor(ctx, cursorName)
		if err != nil {
			t.Fatalf("GetChainCursor after contract switch failed: %v", err)
		}
		if !found || got.ContractAddress != otherAddr || got.LastBlock != 12 {
			t.Fatalf("expected cursor reset on new contract address, got %+v", got)
		}

		// Invalid chain_id <= 0 or overflowed negative block must fail check constraints.
		if err := UpsertChainCursor(ctx, cursorName, 0, escrowAddr, 10); err == nil {
			t.Fatal("expected error for non-positive chain_id")
		}
		if err := UpsertChainCursor(ctx, cursorName, 84532, escrowAddr, ^uint64(0)); err == nil {
			t.Fatal("expected error when uint64 block overflows into negative bigint")
		}
	})
}

func TestTokenCRUDAndListing(t *testing.T) {
	useScratchBlockchainDB(t)
	ctx := context.Background()

	addr1 := common.HexToAddress("0x1000000000000000000000000000000000000001").Hex()
	addr2 := common.HexToAddress("0x2000000000000000000000000000000000000002").Hex()
	mcAddr := common.HexToAddress("0x3000000000000000000000000000000000000003").Hex()

	// Empty list before any deployment.
	initial, err := ListAllTokens(ctx)
	if err != nil {
		t.Fatalf("ListAllTokens(empty) failed: %v", err)
	}
	if len(initial) != 0 {
		t.Fatalf("expected 0 tokens initially, got %d", len(initial))
	}

	// Missing lookups across all three selectors.
	tok, err := GetTokenByName(ctx, "Missing Token", true)
	if err != nil || tok != nil {
		t.Fatalf("GetTokenByName(missing, allowed=true) = (%+v, %v), want (nil, nil)", tok, err)
	}
	if _, err := GetTokenByName(ctx, "Missing Token", false); err == nil {
		t.Fatal("GetTokenByName(missing, allowed=false) succeeded, want error")
	}

	tok, err = GetTokenBySalt(ctx, "re-999", true)
	if err != nil || tok != nil {
		t.Fatalf("GetTokenBySalt(missing, allowed=true) = (%+v, %v), want (nil, nil)", tok, err)
	}
	if _, err := GetTokenBySalt(ctx, "re-999", false); err == nil {
		t.Fatal("GetTokenBySalt(missing, allowed=false) succeeded, want error")
	}

	if _, err := GetTokenByAddress(ctx, "not-an-address"); err == nil {
		t.Fatal("GetTokenByAddress(invalid hex) succeeded, want error")
	}
	if _, err := GetTokenByAddress(ctx, addr1); err == nil {
		t.Fatal("GetTokenByAddress(missing) succeeded, want error")
	}

	// Insert first token without modular compliance address (NULL branch) and second with one.
	id1, err := InsertToken(ctx, "TKN1", "Tooken Residence One #1", "re-1", addr1, 18, "")
	if err != nil {
		t.Fatalf("InsertToken #1 failed: %v", err)
	}
	id2, err := InsertToken(ctx, "TKN2", "Tooken Residence Two #2", "re-2", addr2, 18, mcAddr)
	if err != nil {
		t.Fatalf("InsertToken #2 failed: %v", err)
	}
	if id1 <= 0 || id2 <= id1 {
		t.Fatalf("expected strictly increasing token IDs, got id1=%d id2=%d", id1, id2)
	}

	// Duplicate token_name, duplicate salt, or malformed address is rejected by constraints.
	if _, err := InsertToken(ctx, "TKN3", "Tooken Residence One #1", "re-3", common.HexToAddress("0x4000000000000000000000000000000000000004").Hex(), 18, ""); err == nil {
		t.Fatal("InsertToken with duplicate token_name succeeded, want error")
	}
	if _, err := InsertToken(ctx, "TKN3", "Tooken Duplicate #3", "re-1", common.HexToAddress("0x4000000000000000000000000000000000000004").Hex(), 18, ""); err == nil {
		t.Fatal("InsertToken with duplicate salt succeeded, want error")
	}
	if _, err := InsertToken(ctx, "TKN3", "Tooken Invalid Addr #3", "re-4", "invalid-hex", 18, ""); err == nil {
		t.Fatal("InsertToken with malformed address succeeded, want error")
	}

	// Lookup by lowercase address normalizes to EIP-55 checksum.
	byAddr, err := GetTokenByAddress(ctx, strings.ToLower(addr2))
	if err != nil {
		t.Fatalf("GetTokenByAddress(lowercase) failed: %v", err)
	}
	if byAddr.Id != id2 || byAddr.Address != addr2 || byAddr.Symbol != "TKN2" {
		t.Fatalf("unexpected GetTokenByAddress result: %+v", byAddr)
	}
	if byAddr.ModularComplianceAddr == nil || *byAddr.ModularComplianceAddr != mcAddr {
		t.Fatalf("expected ModularComplianceAddr=%s, got %v", mcAddr, byAddr.ModularComplianceAddr)
	}

	// Lookup by name and by asset salt ("re-<assetID>").
	byName, err := GetTokenByName(ctx, "Tooken Residence One #1", false)
	if err != nil {
		t.Fatalf("GetTokenByName failed: %v", err)
	}
	if byName.Id != id1 || byName.ModularComplianceAddr != nil {
		t.Fatalf("unexpected GetTokenByName result: %+v", byName)
	}

	bySalt, err := GetTokenBySalt(ctx, "re-1", false)
	if err != nil {
		t.Fatalf("GetTokenBySalt failed: %v", err)
	}
	if bySalt.Id != id1 || bySalt.Address != addr1 {
		t.Fatalf("unexpected GetTokenBySalt result: %+v", bySalt)
	}

	// Ordered listing of all deployed tokens.
	all, err := ListAllTokens(ctx)
	if err != nil {
		t.Fatalf("ListAllTokens(populated) failed: %v", err)
	}
	if len(all) != 2 || all[0].Id != id1 || all[1].Id != id2 {
		t.Fatalf("expected 2 tokens ordered by id ASC [%d, %d], got %+v", id1, id2, all)
	}

	// Canceled context propagates cleanly.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ListAllTokens(canceledCtx); err == nil {
		t.Fatal("expected error from ListAllTokens on canceled context")
	}
}

func TestWalletChallengeExtraEdgeCases(t *testing.T) {
	db := useScratchBlockchainDB(t)
	ctx := context.Background()

	var userID int
	if err := db.QueryRowContext(ctx, `
		INSERT INTO usr.users (full_name, email, password)
		VALUES ('Alice Tester', 'alice.wallet.extra@example.com', 'not-a-real-hash')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	walletA := common.HexToAddress("0x70997970C51812dc3A010C7d01b50e0d17dc79C8").Hex()
	walletB := common.HexToAddress("0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC").Hex()

	nonceHex := func(suffix string) string {
		return "0x" + strings.Repeat("a", 64-len(suffix)) + suffix
	}

	// Invalid nonce format fails the check constraint cleanly.
	if _, err := InsertWalletChallenge(ctx, userID, walletA, "not-a-64-hex-nonce", "Sign bad", 5*time.Minute); err == nil {
		t.Fatal("expected check constraint error for malformed challenge nonce")
	}

	// ReadDatabaseClockUTC happy path + GetLatestWalletChallenge missing/found/expired/consumed states.
	nowUTC, err := ReadDatabaseClockUTC(ctx)
	if err != nil || nowUTC.IsZero() {
		t.Fatalf("ReadDatabaseClockUTC = (%v, %v)", nowUTC, err)
	}
	if _, err := GetLatestWalletChallenge(ctx, userID, walletA); !errors.Is(err, ErrWalletChallengeNotFound) {
		t.Fatalf("GetLatestWalletChallenge(missing) = %v, want ErrWalletChallengeNotFound", err)
	}

	// Blank whitespace label falls back to the default external wallet label.
	ch1, err := InsertWalletChallenge(ctx, userID, walletA, nonceHex("01"), "Sign A", 5*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge #1: %v", err)
	}
	latestCh1, err := GetLatestWalletChallenge(ctx, userID, strings.ToLower(walletA))
	if err != nil || latestCh1.ID != ch1.ID {
		t.Fatalf("GetLatestWalletChallenge(found) = (%+v, %v), want id=%d", latestCh1, err, ch1.ID)
	}
	blankLabel := "   "
	activatedA, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch1.ID, userID, walletA, &blankLabel)
	if err != nil {
		t.Fatalf("ConsumeChallengeAndActivateExternalWallet(blank label): %v", err)
	}
	if activatedA.Label == nil || *activatedA.Label != defaultExternalWalletLabel {
		t.Fatalf("expected default label %q, got %v", defaultExternalWalletLabel, activatedA.Label)
	}
	// Consuming the same challenge a second time returns ErrWalletChallengeConsumed.
	if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch1.ID, userID, walletA, nil); !errors.Is(err, ErrWalletChallengeConsumed) {
		t.Fatalf("expected ErrWalletChallengeConsumed on replay, got %v", err)
	}

	// Expired challenge returns ErrWalletChallengeExpired.
	chExp, err := InsertWalletChallenge(ctx, userID, walletA, nonceHex("02"), "Sign expired", 5*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge(expired): %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE blk.wallet_challenge
		SET created_at = now() - interval '10 minutes',
		    expires_at = now() - interval '5 minutes'
		WHERE id = $1
	`, chExp.ID); err != nil {
		t.Fatalf("expire challenge: %v", err)
	}
	if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, chExp.ID, userID, walletA, nil); !errors.Is(err, ErrWalletChallengeExpired) {
		t.Fatalf("expected ErrWalletChallengeExpired, got %v", err)
	}

	// Missing challenge ID returns ErrWalletChallengeNotFound.
	if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, 999999, userID, walletA, nil); !errors.Is(err, ErrWalletChallengeNotFound) {
		t.Fatalf("expected ErrWalletChallengeNotFound for missing ID, got %v", err)
	}

	// Rotate to walletB, then reactivate historical walletA with an explicit custom label
	// to cover the existing-row custom-label UPDATE branch.
	ch2, err := InsertWalletChallenge(ctx, userID, walletB, nonceHex("03"), "Sign B", 5*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge #2: %v", err)
	}
	if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch2.ID, userID, walletB, nil); err != nil {
		t.Fatalf("activate walletB: %v", err)
	}

	ch3, err := InsertWalletChallenge(ctx, userID, walletA, nonceHex("04"), "Sign A again", 5*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge #3: %v", err)
	}
	customLabel := "  Ledger Vault  "
	reactivatedA, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch3.ID, userID, walletA, &customLabel)
	if err != nil {
		t.Fatalf("reactivate walletA with custom label: %v", err)
	}
	if reactivatedA.Label == nil || *reactivatedA.Label != "Ledger Vault" {
		t.Fatalf("expected trimmed custom label 'Ledger Vault', got %v", reactivatedA.Label)
	}

	// Wallet already bound to another investor returns ErrWalletBoundToOtherUser.
	var user2ID int
	if err := db.QueryRowContext(ctx, `
		INSERT INTO usr.users (full_name, email, password)
		VALUES ('Bob Investor', 'bob.wallet.extra@example.com', 'not-a-real-hash')
		RETURNING id
	`).Scan(&user2ID); err != nil {
		t.Fatalf("seed user2: %v", err)
	}
	chOther, err := InsertWalletChallenge(ctx, user2ID, walletA, nonceHex("05"), "Sign stolen", 5*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge(user2): %v", err)
	}
	if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, chOther.ID, user2ID, walletA, nil); !errors.Is(err, ErrWalletAlreadyInUse) {
		t.Fatalf("expected ErrWalletAlreadyInUse, got %v", err)
	}

	// Wrong wallet address for an existing unconsumed challenge returns ErrWalletChallengeNotFound.
	ch4, err := InsertWalletChallenge(ctx, userID, walletA, nonceHex("06"), "Sign mismatch", 5*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge #4: %v", err)
	}
	if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch4.ID, userID, walletB, nil); !errors.Is(err, ErrWalletChallengeNotFound) {
		t.Fatalf("expected ErrWalletChallengeNotFound on mismatched wallet address, got %v", err)
	}

	// Non-existent user fails at row lock.
	if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch4.ID, 999999, walletA, nil); err == nil {
		t.Fatal("expected error for unknown user ID")
	}

	// Direct helper edge branches inside a transaction.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Unconsumed, non-expired challenge passed to classifyUnconsumedChallenge falls through to ErrWalletChallengeNotFound.
	if err := classifyUnconsumedChallenge(ctx, tx, ch4.ID, userID, walletA); !errors.Is(err, ErrWalletChallengeNotFound) {
		t.Fatalf("expected ErrWalletChallengeNotFound for still-valid challenge, got %v", err)
	}

	// Non-existent FK userID triggers non-unique error through mapWalletUniqueViolation.
	if _, err := upsertExternalWalletRow(ctx, tx, 999999, "0x9999999999999999999999999999999999999999", false, ""); err == nil {
		t.Fatal("expected FK violation error on unknown userID insert")
	}

	// Canceled context coverage on clock, challenge lookup, and internal helpers.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := ReadDatabaseClockUTC(canceledCtx); err == nil {
		t.Fatal("expected error from ReadDatabaseClockUTC on canceled context")
	}
	if _, err := GetLatestWalletChallenge(canceledCtx, userID, walletA); err == nil {
		t.Fatal("expected error from GetLatestWalletChallenge on canceled context")
	}
	if err := classifyUnconsumedChallenge(canceledCtx, tx, ch4.ID, userID, walletA); err == nil {
		t.Fatal("expected error from classifyUnconsumedChallenge on canceled context")
	}
	if _, err := upsertExternalWalletRow(canceledCtx, tx, userID, walletA, false, ""); err == nil {
		t.Fatal("expected error from upsertExternalWalletRow on canceled context")
	}
}

func TestWalletRotationLeaseAndChainQuarantineIntegration(t *testing.T) {
	db := useScratchBlockchainDB(t)
	ctx := context.Background()

	var userID int
	if err := db.QueryRowContext(ctx, `
		INSERT INTO usr.users (full_name, email, password)
		VALUES ('Rotation Lease Tester', 'rotation-lease@tooken.test', 'not-a-real-hash')
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	walletOld := "0x1111111111111111111111111111111111111111"
	walletNew := "0x2222222222222222222222222222222222222222"
	walletAlt := "0x3333333333333333333333333333333333333333"
	nonce1 := "0x" + strings.Repeat("b", 63) + "1"
	nonce2 := "0x" + strings.Repeat("b", 63) + "2"

	if active, err := HasActiveWalletRotation(ctx, userID); err != nil || active {
		t.Fatalf("initial HasActiveWalletRotation = (%v, %v), want (false, nil)", active, err)
	}

	chNew, err := InsertWalletChallenge(ctx, userID, walletNew, nonce1, "msg-new", 10*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge new: %v", err)
	}
	_, err = InsertWalletChallenge(ctx, userID, walletAlt, nonce2, "msg-alt", 10*time.Minute)
	if err != nil {
		t.Fatalf("InsertWalletChallenge alt: %v", err)
	}

	reserved, err := ReserveWalletChallenge(ctx, userID, walletNew, func(msg string) error {
		if msg != "msg-new" {
			t.Fatalf("unexpected challenge message %q", msg)
		}
		return nil
	})
	if err != nil || reserved.ID != chNew.ID {
		t.Fatalf("ReserveWalletChallenge = (%+v, %v)", reserved, err)
	}

	if active, err := HasActiveWalletRotation(ctx, userID); err != nil || !active {
		t.Fatalf("reserved HasActiveWalletRotation = (%v, %v), want (true, nil)", active, err)
	}

	// Competing rotation to a different wallet for the same user is rejected with ErrWalletRotationInProgress.
	if _, err := ReserveWalletChallenge(ctx, userID, walletAlt, func(string) error { return nil }); !errors.Is(err, ErrWalletRotationInProgress) {
		t.Fatalf("competing ReserveWalletChallenge = %v, want ErrWalletRotationInProgress", err)
	}

	if err := MarkWalletChallengeOnChainStarted(ctx, chNew.ID, userID, walletOld); err != nil {
		t.Fatalf("MarkWalletChallengeOnChainStarted: %v", err)
	}

	// ReleaseWalletChallengeReservation is a no-op once onchain_started is true.
	if err := ReleaseWalletChallengeReservation(ctx, chNew.ID, userID); err != nil {
		t.Fatalf("ReleaseWalletChallengeReservation on onchain_started: %v", err)
	}
	if active, err := HasActiveWalletRotation(ctx, userID); err != nil || !active {
		t.Fatalf("onchain_started HasActiveWalletRotation = (%v, %v), want (true, nil)", active, err)
	}

	// Simulate an expired lease on an interrupted on-chain rotation and claim it for recovery.
	if _, err := db.ExecContext(ctx, `UPDATE blk.wallet_challenge SET reserved_at = now() - interval '20 minutes' WHERE id = $1`, chNew.ID); err != nil {
		t.Fatalf("backdate reserved_at: %v", err)
	}
	claimed, err := ClaimInterruptedWalletRotations(ctx, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != chNew.ID || claimed[0].SourceWalletAddress == nil || *claimed[0].SourceWalletAddress != walletOld {
		t.Fatalf("ClaimInterruptedWalletRotations = (%+v, %v)", claimed, err)
	}

	// Chain event quarantine: FIFO rotation, block_hash keying, and causal order_key ordering.
	const (
		cursorName = "DVP_ESCROW_IT"
		chainID    = int64(8453)
		escrowHex  = "0x4444444444444444444444444444444444444444"
	)
	orderKey := "0x5555555555555555555555555555555555555555555555555555555555555555"
	blk10 := "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	blk11 := "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	tx10 := "0x1010101010101010101010101010101010101010101010101010101010101010"
	tx11 := "0x1111111111111111111111111111111111111111111111111111111111111111"

	tries1, err := RecordQuarantinedChainEvent(ctx, cursorName, chainID, escrowHex, 10, blk10, tx10, 0, &orderKey, []string{"0x01"}, "0x", "db timeout", 1)
	if err != nil || tries1 != 1 {
		t.Fatalf("RecordQuarantinedChainEvent #1 = (%d, %v)", tries1, err)
	}
	tries2, err := RecordQuarantinedChainEvent(ctx, cursorName, chainID, escrowHex, 11, blk11, tx11, 2, &orderKey, []string{"0x02"}, "0x", "deferred", 5)
	if err != nil || tries2 != 5 {
		t.Fatalf("RecordQuarantinedChainEvent #2 = (%d, %v)", tries2, err)
	}

	items, err := ListUnresolvedQuarantinedChainEvents(ctx, cursorName, chainID, escrowHex, 10)
	if err != nil || len(items) != 2 {
		t.Fatalf("ListUnresolvedQuarantinedChainEvents = (%+v, %v)", items, err)
	}

	// Later event (block 11) sees earlier unresolved quarantine (block 10) for the same orderKey.
	hasEarlier, err := HasEarlierUnresolvedQuarantineForOrderKey(ctx, cursorName, chainID, escrowHex, orderKey, 11, 2, items[1].ID)
	if err != nil || !hasEarlier {
		t.Fatalf("HasEarlierUnresolvedQuarantineForOrderKey(block 11) = (%v, %v), want (true, nil)", hasEarlier, err)
	}
	// Earlier event (block 10) has no predecessor.
	hasEarlier0, err := HasEarlierUnresolvedQuarantineForOrderKey(ctx, cursorName, chainID, escrowHex, orderKey, 10, 0, items[0].ID)
	if err != nil || hasEarlier0 {
		t.Fatalf("HasEarlierUnresolvedQuarantineForOrderKey(block 10) = (%v, %v), want (false, nil)", hasEarlier0, err)
	}

	// Bumping item[0] rotates it behind item[1] in (updated_at ASC, id ASC).
	time.Sleep(5 * time.Millisecond)
	if err := BumpQuarantinedChainEventFailure(ctx, items[0].ID, "retry failed"); err != nil {
		t.Fatalf("BumpQuarantinedChainEventFailure: %v", err)
	}
	rotated, err := ListUnresolvedQuarantinedChainEvents(ctx, cursorName, chainID, escrowHex, 10)
	if err != nil || len(rotated) != 2 || rotated[0].ID != items[1].ID {
		t.Fatalf("expected bumped event to rotate to tail, got %+v (err=%v)", rotated, err)
	}

	if err := ResolveQuarantinedChainEvent(ctx, chainID, blk10, tx10, 0); err != nil {
		t.Fatalf("ResolveQuarantinedChainEvent: %v", err)
	}
	if err := ResolveQuarantinedChainEventByID(ctx, items[1].ID); err != nil {
		t.Fatalf("ResolveQuarantinedChainEventByID: %v", err)
	}
	remaining, err := ListUnresolvedQuarantinedChainEvents(ctx, cursorName, chainID, escrowHex, 10)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 unresolved quarantined events, got %+v (err=%v)", remaining, err)
	}
}
