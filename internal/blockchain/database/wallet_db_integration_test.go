//go:build integration

// Coverage of blk.user_wallet against a real PostgreSQL.
//
// This file exists because of two defects that shipped through a compiler, a
// vet run and the whole integration suite without being noticed, and were only
// caught by hand:
//
//   - sql.ErrNoRows was wrapped as a failure, so "this user has no wallet yet" —
//     the nominal case when an identity is created — was reported as a database
//     error, and CreateIdentity refused every new investor;
//   - the address was scanned straight into a common.Address. That type does
//     implement sql.Scanner, which makes the code look right, but its Scan wants
//     20 raw bytes while the column is a varchar holding "0x…". Every read
//     failed with "can't scan string into Address".
//
// Neither is visible without a database. Hence these tests.
//
// Run them with the same disposable database as the handler suite:
//
//	TEST_DATABASE_URL="postgres://…" go test -tags integration ./internal/blockchain/database/...
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/ethereum/go-ethereum/common"
	"github.com/lib/pq"
)

// Probe rows live on user ids no fixture uses, and carry a label that makes
// them recognisable and easy to remove.
//
// Since 000026, blk.user_wallet references usr.users: these two ids must exist
// before a wallet can point at them. They are created by openProbeDB and removed
// with the rest — the foreign key is precisely what stops an ONCHAINID from being
// deployed for somebody who is not there.
const (
	probeUser      = 900001
	probeOtherUser = 900002
	probeLabel     = "wallet-db-probe"
	probeEmailHost = "@wallet-db-probe.local"
)

func openProbeDB(t *testing.T) *sql.DB {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	globals.DB = db

	// Clean before as well as after: a suite interrupted mid-run must not make
	// the next one fail. The repository expects two consecutive runs on a
	// database that is never emptied to give the same result.
	dropProbeRows(t, db)
	createProbeUsers(t, db)
	t.Cleanup(func() {
		dropProbeRows(t, db)
		db.Close()
	})

	return db
}

// cleanProbeRows removes every wallet this file wrote. It is called between
// sub-tests, so the investors themselves stay: they are the fixture, not the
// data under test.
func cleanProbeRows(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`DELETE FROM blk.user_wallet WHERE label = $1`, probeLabel); err != nil {
		t.Fatal(err)
	}
}

// dropProbeRows removes the wallets and then their owners — that order, because
// the foreign key added by 000026 refuses the other one.
//
// It runs from the same cleanup that closes the connection rather than from one
// of its own: t.Cleanup fires last-registered-first, so a separate cleanup
// registered earlier would run *after* db.Close() and quietly do nothing,
// leaving users behind for the next run to trip over.
func dropProbeRows(t *testing.T, db *sql.DB) {
	t.Helper()
	cleanProbeRows(t, db)
	if _, err := db.Exec(`DELETE FROM usr.users WHERE email LIKE '%' || $1`, probeEmailHost); err != nil {
		t.Fatal(err)
	}
}

// createProbeUsers inserts the two investors the wallets point at, with explicit
// ids so the rest of the file keeps naming them by constant.
func createProbeUsers(t *testing.T, db *sql.DB) {
	t.Helper()

	for _, id := range []int{probeUser, probeOtherUser} {
		if _, err := db.Exec(`
			INSERT INTO usr.users (id, full_name, email, password)
			VALUES ($1, $2, $3, 'not-a-real-hash')
			ON CONFLICT (id) DO NOTHING`,
			id, "Wallet probe", fmt.Sprintf("%d%s", id, probeEmailHost)); err != nil {
			t.Fatal(err)
		}
	}
}

func insertProbeWallet(t *testing.T, db *sql.DB, userID int, address string, active bool) {
	t.Helper()
	_, err := db.Exec(`
		INSERT INTO blk.user_wallet (user_id, wallet_address, label, is_active)
		VALUES ($1, $2, $3, $4)`,
		userID, address, probeLabel, active)
	if err != nil {
		t.Fatal(err)
	}
}

func TestGetWalletByUserId(t *testing.T) {
	db := openProbeDB(t)
	ctx := context.Background()

	// The case that lets through, and the reason this test matters most.
	//
	// An investor who has no wallet is not an anomaly: it is what every identity
	// creation starts from. The function must say "nothing here" without saying
	// "something went wrong", because isIdempotentIdentity treats any error as a
	// refusal. Written on its own, a guard that always refuses would look just
	// as green as a correct one.
	t.Run("a user without a wallet is not an error", func(t *testing.T) {
		got, err := GetWalletByUserId(ctx, probeUser)
		if err != nil {
			t.Fatalf("no wallet must not be an error, got %v", err)
		}
		if got != nil {
			t.Fatalf("expected no address, got %s", got.Hex())
		}
	})

	// The case that catches the scan defect. The assertion is on the value, not
	// on the absence of error: a read that returns the wrong address is worse
	// than one that fails.
	t.Run("an active wallet is returned, converted from its text column", func(t *testing.T) {
		const address = "0x5272DeDe69BD79fDCb8d66ad173f15dF984D4ED9"
		insertProbeWallet(t, db, probeUser, address, true)

		got, err := GetWalletByUserId(ctx, probeUser)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil {
			t.Fatal("expected an address, got none")
		}
		if *got != common.HexToAddress(address) {
			t.Fatalf("got %s, want %s", got.Hex(), address)
		}

		cleanProbeRows(t, db)
	})

	// The column is plain text, so nothing forces a casing. An address written
	// in lower case is the same address; if the read ever stopped going through
	// HexToAddress, this is where it would show.
	t.Run("casing in the column does not change the address", func(t *testing.T) {
		const canonical = "0x5272DeDe69BD79fDCb8d66ad173f15dF984D4ED9"
		insertProbeWallet(t, db, probeUser, strings.ToLower(canonical), true)

		got, err := GetWalletByUserId(ctx, probeUser)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || *got != common.HexToAddress(canonical) {
			t.Fatalf("got %v, want %s", got, canonical)
		}

		cleanProbeRows(t, db)
	})

	// Only one active wallet per investor is allowed, so a deactivated one must
	// not be mistaken for a live one. Without this filter a retired wallet would
	// keep an investor from ever getting a new identity.
	t.Run("a deactivated wallet is invisible", func(t *testing.T) {
		insertProbeWallet(t, db, probeUser, "0x1111111111111111111111111111111111111111", false)

		got, err := GetWalletByUserId(ctx, probeUser)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			t.Fatalf("a deactivated wallet must not be returned, got %s", got.Hex())
		}

		cleanProbeRows(t, db)
	})

	// A missing WHERE on user_id would still pass every test above, since they
	// only ever hold one row. This one fails if the query stops discriminating.
	t.Run("another investor's wallet is never returned", func(t *testing.T) {
		insertProbeWallet(t, db, probeOtherUser, "0x2222222222222222222222222222222222222222", true)

		got, err := GetWalletByUserId(ctx, probeUser)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			t.Fatalf("expected nothing for user %d, got %s", probeUser, got.Hex())
		}

		cleanProbeRows(t, db)
	})
}

func TestInsertWallet(t *testing.T) {
	db := openProbeDB(t)
	ctx := context.Background()

	// Reading back through GetWalletByUserId rather than through a raw SELECT is
	// deliberate: it proves the two functions agree on the format written into
	// the column. A writer storing raw bytes and a reader expecting hex would
	// both look correct in isolation.
	t.Run("what is written is what is read", func(t *testing.T) {
		const address = "0x3333333333333333333333333333333333333333"

		id, err := InsertWallet(probeUser, address, probeLabel)
		if err != nil {
			t.Fatal(err)
		}
		if id == 0 {
			t.Fatal("expected the generated id to be returned")
		}

		got, err := GetWalletByUserId(ctx, probeUser)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil || *got != common.HexToAddress(address) {
			t.Fatalf("got %v, want %s", got, address)
		}

		cleanProbeRows(t, db)
	})

	// A wallet is born usable. If the default ever changed, GetWalletByUserId
	// would stop seeing freshly created wallets and every second identity
	// creation would succeed instead of being refused.
	t.Run("a new wallet is active", func(t *testing.T) {
		const address = "0x4444444444444444444444444444444444444444"

		if _, err := InsertWallet(probeUser, address, probeLabel); err != nil {
			t.Fatal(err)
		}

		var active bool
		if err := db.QueryRow(
			`SELECT is_active FROM blk.user_wallet WHERE wallet_address = $1`,
			address).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if !active {
			t.Fatal("a newly inserted wallet must be active")
		}

		cleanProbeRows(t, db)
	})
}

// Migration 000023 removed every key column from blk.user_wallet, because the
// platform never needs an investor's private key: mint, burn and forcedTransfer
// are signed by the token agent, and a wallet whose key is gone is recovered
// through the investor's ONCHAINID.
//
// The decision only holds as long as there is nowhere to write a key. A column
// that exists for a key eventually receives one, so the absence is the thing
// worth testing — not the code that happens not to write there today.
func TestUserWalletHoldsNoPrivateKey(t *testing.T) {
	db := openProbeDB(t)

	rows, err := db.Query(`
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = 'blk' AND table_name = 'user_wallet'
		  AND column_name ILIKE '%private%key%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	var found []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		found = append(found, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	if len(found) > 0 {
		t.Fatalf("blk.user_wallet must hold no private key, found: %s",
			strings.Join(found, ", "))
	}
}

func TestWalletChallengeAndActivationLifecycle(t *testing.T) {
	db := testenv.ScratchDatabase(t, "tooken_it_blk_wallet_db")
	prevDB := globals.DB
	globals.DB = db
	t.Cleanup(func() {
		globals.DB = prevDB
	})

	ctx := context.Background()

	createUser := func(t *testing.T, tag string, role string) int {
		t.Helper()
		var id int
		if err := db.QueryRowContext(ctx, `
			INSERT INTO usr.users (full_name, email, password, role)
			VALUES ($1, $2, 'not-a-real-hash', $3)
			RETURNING id
		`, "Wallet Link Investor "+tag, fmt.Sprintf("%s-%d@wallet-it.local", tag, time.Now().UnixNano()), role).Scan(&id); err != nil {
			t.Fatalf("insert user %s: %v", tag, err)
		}
		return id
	}

	createAsset := func(t *testing.T) int {
		t.Helper()
		var typeID int
		if err := db.QueryRowContext(ctx, `
			INSERT INTO ass.real_estate_type (name) VALUES ($1) RETURNING id
		`, fmt.Sprintf("Residential-%d", time.Now().UnixNano())).Scan(&typeID); err != nil {
			t.Fatalf("insert real_estate_type: %v", err)
		}
		var issuerID int
		if err := db.QueryRowContext(ctx, `
			INSERT INTO ass.issuer (name, legal_form, country_code, status_id)
			VALUES ('Villa Issuer', 'SARL', 'LU', 1)
			RETURNING id
		`).Scan(&issuerID); err != nil {
			t.Fatalf("insert issuer: %v", err)
		}
		var assetID int
		if err := db.QueryRowContext(ctx, `
			INSERT INTO ass.real_estate (title, estate_type, active, status_id, issuer_id)
			VALUES ('Tooken Villa Belair', $1, false, 1, $2)
			RETURNING id
		`, typeID, issuerID).Scan(&assetID); err != nil {
			t.Fatalf("insert real_estate: %v", err)
		}
		return assetID
	}

	nonceSeq := 0
	nextNonce := func() string {
		nonceSeq++
		return fmt.Sprintf("0x%064x", nonceSeq)
	}

	userA := createUser(t, "alice", "USER")
	userB := createUser(t, "bob", "USER")
	adminID := createUser(t, "admin", "ADMIN")
	assetID := createAsset(t)

	const (
		walletA1 = "0x5272dede69bd79fdcb8d66ad173f15df984d4ed9"
		walletA2 = "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
		walletB1 = "0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"
	)
	canonicalA1 := common.HexToAddress(walletA1).Hex()
	canonicalA2 := common.HexToAddress(walletA2).Hex()

	t.Run("active wallet details and country lookup return empty values before onboarding", func(t *testing.T) {
		activeID, err := GetActiveWalletIDByUserID(ctx, userA)
		if err != nil {
			t.Fatalf("GetActiveWalletIDByUserID: %v", err)
		}
		if activeID != 0 {
			t.Fatalf("expected active wallet id 0, got %d", activeID)
		}

		details, err := GetActiveWalletDetailsByUserID(ctx, userA)
		if err != nil {
			t.Fatalf("GetActiveWalletDetailsByUserID: %v", err)
		}
		if details != nil {
			t.Fatalf("expected nil active wallet details, got %+v", details)
		}

		country, err := GetLatestDeclaredCountryAlpha2(ctx, userA)
		if err != nil {
			t.Fatalf("GetLatestDeclaredCountryAlpha2: %v", err)
		}
		if country != "" {
			t.Fatalf("expected empty country code, got %q", country)
		}

		if _, err := GetLatestWalletChallenge(ctx, userA, canonicalA1); !errors.Is(err, ErrWalletChallengeNotFound) {
			t.Fatalf("expected ErrWalletChallengeNotFound, got %v", err)
		}
	})

	t.Run("declared country lookup returns the latest verification row", func(t *testing.T) {
		if _, err := db.ExecContext(ctx, `
			INSERT INTO usr.kyc_verification (user_id, status, declared_country_code)
			VALUES ($1, 'submitted', 'FR')
		`, userA); err != nil {
			t.Fatalf("insert first kyc_verification: %v", err)
		}
		if _, err := db.ExecContext(ctx, `
			INSERT INTO usr.kyc_verification (user_id, status, declared_country_code, decided_at, decided_by)
			VALUES ($1, 'approved', 'LU', now(), $2)
		`, userA, adminID); err != nil {
			t.Fatalf("insert second kyc_verification: %v", err)
		}

		country, err := GetLatestDeclaredCountryAlpha2(ctx, userA)
		if err != nil {
			t.Fatalf("GetLatestDeclaredCountryAlpha2: %v", err)
		}
		if country != "LU" {
			t.Fatalf("expected latest country LU, got %q", country)
		}
	})

	t.Run("InsertWalletChallenge enforces positive TTL, canonicalizes address, and returns latest challenge", func(t *testing.T) {
		if _, err := InsertWalletChallenge(ctx, userA, walletA1, nextNonce(), "msg", 0); err == nil {
			t.Fatal("expected zero TTL to fail")
		}
		if _, err := InsertWalletChallenge(ctx, userA, walletA1, nextNonce(), "msg", -time.Second); err == nil {
			t.Fatal("expected negative TTL to fail")
		}

		ch1, err := InsertWalletChallenge(ctx, userA, walletA1, nextNonce(), "direct challenge", 5*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge: %v", err)
		}
		if ch1.WalletAddress != canonicalA1 {
			t.Fatalf("expected canonical EIP-55 wallet %s, got %s", canonicalA1, ch1.WalletAddress)
		}
		if !ch1.ExpiresAt.After(ch1.CreatedAt) {
			t.Fatalf("expected expires_at (%s) > created_at (%s)", ch1.ExpiresAt, ch1.CreatedAt)
		}

		ch2, err := InsertWalletChallenge(ctx, userA, strings.ToLower(walletA1), nextNonce(), "second challenge", 10*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge(second): %v", err)
		}

		latest, err := GetLatestWalletChallenge(ctx, userA, strings.ToUpper(strings.TrimPrefix(canonicalA1, "0x")))
		if !errors.Is(err, ErrWalletChallengeNotFound) && latest != nil {
			// Without 0x prefix it does not match; with mixed case 0x it must match ch2.
			t.Fatalf("unexpected match without 0x prefix: %+v", latest)
		}

		latest, err = GetLatestWalletChallenge(ctx, userA, strings.ToLower(canonicalA1))
		if err != nil {
			t.Fatalf("GetLatestWalletChallenge: %v", err)
		}
		if latest.ID != ch2.ID {
			t.Fatalf("expected latest challenge id %d, got %d", ch2.ID, latest.ID)
		}
	})

	t.Run("consuming a valid challenge activates external wallet, prevents replay, and blocks cross-user reuse", func(t *testing.T) {
		ch, err := InsertWalletChallenge(ctx, userA, walletA1, nextNonce(), "link wallet A1", 10*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge: %v", err)
		}

		// Non-existent challenge ID is rejected as not found.
		if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch.ID+9999, userA, walletA1, nil); !errors.Is(err, ErrWalletChallengeNotFound) {
			t.Fatalf("expected ErrWalletChallengeNotFound for wrong id, got %v", err)
		}

		activated, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch.ID, userA, walletA1, nil)
		if err != nil {
			t.Fatalf("ConsumeChallengeAndActivateExternalWallet: %v", err)
		}
		if activated.WalletAddress != canonicalA1 || activated.Custody != "external" || !activated.IsActive {
			t.Fatalf("unexpected activated wallet: %+v", activated)
		}
		if activated.Label == nil || *activated.Label != defaultExternalWalletLabel {
			t.Fatalf("expected default label %q, got %v", defaultExternalWalletLabel, activated.Label)
		}

		// Replaying the exact same challenge fails with ErrWalletChallengeConsumed.
		if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch.ID, userA, walletA1, nil); !errors.Is(err, ErrWalletChallengeConsumed) {
			t.Fatalf("expected ErrWalletChallengeConsumed on replay, got %v", err)
		}

		// Another user sees the wallet as owned by someone else, regardless of hex case.
		ownedByOther, err := IsWalletOwnedByAnotherUser(ctx, userB, strings.ToLower(canonicalA1))
		if err != nil {
			t.Fatalf("IsWalletOwnedByAnotherUser(userB): %v", err)
		}
		if !ownedByOther {
			t.Fatal("expected wallet A1 to be reported as owned by another user for userB")
		}
		ownedBySelf, err := IsWalletOwnedByAnotherUser(ctx, userA, canonicalA1)
		if err != nil {
			t.Fatalf("IsWalletOwnedByAnotherUser(userA): %v", err)
		}
		if ownedBySelf {
			t.Fatal("expected userA's own wallet not to be reported as owned by another user")
		}

		// Even if userB obtained a challenge before userA linked walletA1, activation rejects it inside the transaction.
		chB, err := InsertWalletChallenge(ctx, userB, walletA1, nextNonce(), "bob tries A1", 10*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge(userB): %v", err)
		}
		if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, chB.ID, userB, walletA1, nil); !errors.Is(err, ErrWalletAlreadyInUse) {
			t.Fatalf("expected ErrWalletAlreadyInUse for userB, got %v", err)
		}
	})

	t.Run("expired challenges are rejected without modifying active wallet", func(t *testing.T) {
		ch, err := InsertWalletChallenge(ctx, userB, walletB1, nextNonce(), "short lived", 5*time.Millisecond)
		if err != nil {
			t.Fatalf("InsertWalletChallenge: %v", err)
		}
		time.Sleep(25 * time.Millisecond)

		if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch.ID, userB, walletB1, nil); !errors.Is(err, ErrWalletChallengeExpired) {
			t.Fatalf("expected ErrWalletChallengeExpired, got %v", err)
		}

		details, err := GetActiveWalletDetailsByUserID(ctx, userB)
		if err != nil {
			t.Fatalf("GetActiveWalletDetailsByUserID(userB): %v", err)
		}
		if details != nil {
			t.Fatalf("expected userB to still have no active wallet, got %+v", details)
		}
	})

	t.Run("rotating to a second wallet and back updates blk.identity.wallet_id and preserves single active wallet", func(t *testing.T) {
		activeID1, err := GetActiveWalletIDByUserID(ctx, userA)
		if err != nil || activeID1 == 0 {
			t.Fatalf("GetActiveWalletIDByUserID: id=%d err=%v", activeID1, err)
		}

		const identityHex = "0x9999999999999999999999999999999999999999"
		const deployTx = "0x1111111111111111111111111111111111111111111111111111111111111111"
		if err := InsertIdentity(ctx, userA, activeID1, identityHex, deployTx); err != nil {
			t.Fatalf("InsertIdentity: %v", err)
		}

		// Rotate from walletA1 to walletA2 with a custom label.
		customLabel := "Ledger Nano"
		ch2, err := InsertWalletChallenge(ctx, userA, walletA2, nextNonce(), "rotate to A2", 10*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge(A2): %v", err)
		}
		act2, err := ConsumeChallengeAndActivateExternalWallet(ctx, ch2.ID, userA, walletA2, &customLabel)
		if err != nil {
			t.Fatalf("ConsumeChallengeAndActivateExternalWallet(A2): %v", err)
		}
		if act2.WalletAddress != canonicalA2 || act2.Label == nil || *act2.Label != customLabel {
			t.Fatalf("unexpected rotated wallet A2: %+v", act2)
		}
		if act2.IdentityAddress == nil || *act2.IdentityAddress != common.HexToAddress(identityHex).Hex() {
			t.Fatalf("expected identity %s on rotated DTO, got %v", identityHex, act2.IdentityAddress)
		}

		var identityWalletID int64
		if err := db.QueryRowContext(ctx, `SELECT wallet_id FROM blk.identity WHERE user_id = $1`, userA).Scan(&identityWalletID); err != nil {
			t.Fatalf("query blk.identity.wallet_id: %v", err)
		}
		if identityWalletID != act2.ID {
			t.Fatalf("expected blk.identity.wallet_id=%d, got %d", act2.ID, identityWalletID)
		}

		// Re-link userA's own historical walletA1 without specifying a label (keeps existing label).
		chBack, err := InsertWalletChallenge(ctx, userA, strings.ToLower(canonicalA1), nextNonce(), "relink A1", 10*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge(relink A1): %v", err)
		}
		actBack, err := ConsumeChallengeAndActivateExternalWallet(ctx, chBack.ID, userA, strings.ToLower(canonicalA1), nil)
		if err != nil {
			t.Fatalf("ConsumeChallengeAndActivateExternalWallet(relink A1): %v", err)
		}
		if actBack.ID != activeID1 || actBack.WalletAddress != canonicalA1 {
			t.Fatalf("expected historical wallet row %d (%s) to be reactivated, got %+v", activeID1, canonicalA1, actBack)
		}
		if actBack.Label == nil || *actBack.Label != defaultExternalWalletLabel {
			t.Fatalf("expected previous label %q to be preserved when nil label passed, got %v", defaultExternalWalletLabel, actBack.Label)
		}

		details, err := GetActiveWalletDetailsByUserID(ctx, userA)
		if err != nil || details == nil {
			t.Fatalf("GetActiveWalletDetailsByUserID: details=%+v err=%v", details, err)
		}
		if details.ID != activeID1 || details.IdentityAddress == nil || *details.IdentityAddress != common.HexToAddress(identityHex).Hex() {
			t.Fatalf("unexpected active wallet details after relink: %+v", details)
		}
	})

	t.Run("in-flight settlement, delivery, refund, or on-chain awaiting-payment orders block wallet rotation", func(t *testing.T) {
		blocked, err := HasInFlightOrderForWalletRotation(ctx, userB)
		if err != nil {
			t.Fatalf("HasInFlightOrderForWalletRotation(empty): %v", err)
		}
		if blocked {
			t.Fatal("expected no in-flight order initially")
		}

		// An expired AWAITING_PAYMENT (status 2) without an ONCHAIN payment does NOT block rotation,
		// whereas an active reservation DOES block rotation to protect signed EIP-712 quotes.
		var orderID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO iss.issuance_orders
				(user_id, asset_id, quantity, status_id, unit_price, currency_code, gross_amount, fee_amount, amount_due, created_at, reservation_expires_at)
			VALUES ($1, $2, 1, 2, 100, 'EUR', 100, 0, 100, now() - interval '20 minutes', now() - interval '5 minutes')
			RETURNING id
		`, userB, assetID).Scan(&orderID); err != nil {
			t.Fatalf("insert expired awaiting_payment order: %v", err)
		}

		blocked, err = HasInFlightOrderForWalletRotation(ctx, userB)
		if err != nil {
			t.Fatalf("HasInFlightOrderForWalletRotation(expired status 2 without payment): %v", err)
		}
		if blocked {
			t.Fatal("expired status 2 without an ONCHAIN payment must not block wallet rotation")
		}

		// An active AWAITING_PAYMENT reservation blocks direct non-pre-reserved activation.
		var activeOrderID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO iss.issuance_orders
				(user_id, asset_id, quantity, status_id, unit_price, currency_code, gross_amount, fee_amount, amount_due, reservation_expires_at)
			VALUES ($1, $2, 1, 2, 100, 'EUR', 100, 0, 100, now() + interval '15 minutes')
			RETURNING id
		`, userB, assetID).Scan(&activeOrderID); err != nil {
			t.Fatalf("insert active awaiting_payment order: %v", err)
		}
		blocked, err = HasInFlightOrderForWalletRotation(ctx, userB)
		if err != nil {
			t.Fatalf("HasInFlightOrderForWalletRotation(active status 2): %v", err)
		}
		if !blocked {
			t.Fatal("active status 2 reservation must block wallet rotation while EIP-712 quote may be live")
		}

		chBlocked, err := InsertWalletChallenge(ctx, userB, walletB1, nextNonce(), "blocked by active reservation", 10*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge(userB): %v", err)
		}
		if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, chBlocked.ID, userB, walletB1, nil); !errors.Is(err, ErrWalletRotationBlockedByOrder) {
			t.Fatalf("expected ErrWalletRotationBlockedByOrder, got %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM iss.issuance_orders WHERE id = $1`, activeOrderID); err != nil {
			t.Fatalf("delete active order: %v", err)
		}

		// Verify each settlement/delivery/reversal/refund status blocks rotation as well.
		const sampleTx = "0x3333333333333333333333333333333333333333333333333333333333333333"
		for _, statusID := range []int{4, 8, 9, 11, 12, 13} {
			var deliveryHash any
			var refundReason any
			if statusID == 11 || statusID == 12 {
				deliveryHash = sampleTx
			}
			if statusID == 13 {
				refundReason = "PLATFORM"
			}
			if _, err := db.ExecContext(ctx, `
				UPDATE iss.issuance_orders
				SET status_id = $1,
				    reservation_expires_at = NULL,
				    delivery_tx_hash = $2,
				    refund_reason = $3
				WHERE id = $4
			`, statusID, deliveryHash, refundReason, orderID); err != nil {
				t.Fatalf("update order to status %d: %v", statusID, err)
			}

			b, err := HasInFlightOrderForWalletRotation(ctx, userB)
			if err != nil {
				t.Fatalf("HasInFlightOrderForWalletRotation(status %d): %v", statusID, err)
			}
			if !b {
				t.Fatalf("expected status %d to block wallet rotation", statusID)
			}
		}

		// Once the order reaches DELIVERED (status 10), wallet rotation is unblocked.
		if _, err := db.ExecContext(ctx, `
			UPDATE iss.issuance_orders
			SET status_id = 10,
			    delivery_tx_hash = $1,
			    refund_reason = NULL
			WHERE id = $2
		`, sampleTx, orderID); err != nil {
			t.Fatalf("update order to DELIVERED: %v", err)
		}
		blocked, err = HasInFlightOrderForWalletRotation(ctx, userB)
		if err != nil {
			t.Fatalf("HasInFlightOrderForWalletRotation(DELIVERED): %v", err)
		}
		if blocked {
			t.Fatal("DELIVERED order must not block wallet rotation")
		}

		// ListCandidateOrderRefsForEscrowRotationCheck returns recent non-settled order references for on-chain deposit verification.
		var candOrderID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO iss.issuance_orders
				(user_id, asset_id, quantity, status_id, unit_price, currency_code, gross_amount, fee_amount, amount_due, order_reference)
			VALUES ($1, $2, 1, 7, 100, 'EUR', 100, 0, 100, 'ISS-ROT-CAND-001')
			RETURNING id
		`, userB, assetID).Scan(&candOrderID); err != nil {
			t.Fatalf("insert candidate order: %v", err)
		}
		candRefs, err := ListCandidateOrderRefsForEscrowRotationCheck(ctx, userB)
		if err != nil || len(candRefs) == 0 {
			t.Fatalf("ListCandidateOrderRefsForEscrowRotationCheck = (%v, %v)", candRefs, err)
		}
		_, _ = db.ExecContext(ctx, `DELETE FROM iss.issuance_orders WHERE id = $1`, candOrderID)
	})

	t.Run("validates helper edge cases, consumed timestamp scanning, unique violation mapping, and canceled context errors", func(t *testing.T) {
		if got := canonicalHexOrRaw("not-hex"); got != "not-hex" {
			t.Fatalf("canonicalHexOrRaw = %q, want %q", got, "not-hex")
		}

		if _, err := InsertWalletChallenge(ctx, userA, walletA1, nextNonce(), "zero ttl", 0); err == nil {
			t.Fatal("expected zero ttl to be rejected")
		}

		// Reading back a consumed challenge populates ConsumedAt in UTC.
		consumedLatest, err := GetLatestWalletChallenge(ctx, userA, walletA1)
		if err != nil {
			t.Fatalf("GetLatestWalletChallenge(consumed): %v", err)
		}
		if consumedLatest.ConsumedAt == nil {
			t.Fatal("expected ConsumedAt to be populated after challenge consumption")
		}

		nowClock, err := ReadDatabaseClockUTC(ctx)
		if err != nil || nowClock.IsZero() {
			t.Fatalf("ReadDatabaseClockUTC: %v (%v)", nowClock, err)
		}

		pqUnique := &pq.Error{Code: "23505", Constraint: "user_wallet_wallet_address_key"}
		if !errors.Is(mapWalletUniqueViolation(pqUnique, "insert"), ErrWalletAlreadyInUse) {
			t.Fatal("expected mapWalletUniqueViolation to map user_wallet_wallet_address_key 23505 to ErrWalletAlreadyInUse")
		}
		otherErr := errors.New("boom")
		if !errors.Is(mapWalletUniqueViolation(otherErr, "insert"), otherErr) {
			t.Fatal("expected mapWalletUniqueViolation to wrap unrelated error")
		}

		// Locking a non-existent user fails cleanly inside the transaction.
		if _, err := ConsumeChallengeAndActivateExternalWallet(ctx, 1, 99999999, walletA1, nil); err == nil {
			t.Fatal("expected missing user lock error on ConsumeChallengeAndActivateExternalWallet")
		}

		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := ReadDatabaseClockUTC(canceledCtx); err == nil {
			t.Fatal("expected canceled context error on ReadDatabaseClockUTC")
		}
		if _, err := InsertWalletChallenge(canceledCtx, userA, walletA1, nextNonce(), "msg", time.Minute); err == nil {
			t.Fatal("expected canceled context error on InsertWalletChallenge")
		}
		if _, err := GetLatestWalletChallenge(canceledCtx, userA, walletA1); err == nil {
			t.Fatal("expected canceled context error on GetLatestWalletChallenge")
		}
		if _, err := GetActiveWalletDetailsByUserID(canceledCtx, userA); err == nil {
			t.Fatal("expected canceled context error on GetActiveWalletDetailsByUserID")
		}
		if _, err := IsWalletOwnedByAnotherUser(canceledCtx, userA, walletA1); err == nil {
			t.Fatal("expected canceled context error on IsWalletOwnedByAnotherUser")
		}
		if _, err := HasInFlightOrderForWalletRotation(canceledCtx, userA); err == nil {
			t.Fatal("expected canceled context error on HasInFlightOrderForWalletRotation")
		}
		if _, err := GetLatestDeclaredCountryAlpha2(canceledCtx, userA); err == nil {
			t.Fatal("expected canceled context error on GetLatestDeclaredCountryAlpha2")
		}
		if _, err := GetActiveWalletIDByUserID(canceledCtx, userA); err == nil {
			t.Fatal("expected canceled context error on GetActiveWalletIDByUserID")
		}
		if _, err := ConsumeChallengeAndActivateExternalWallet(canceledCtx, 1, userA, walletA1, nil); err == nil {
			t.Fatal("expected canceled context error on ConsumeChallengeAndActivateExternalWallet")
		}

		// Exercise two-phase ReserveWalletChallenge and ReleaseWalletChallengeReservation.
		const walletReserve = "0x9999999999999999999999999999999999999999"
		if _, err := ReserveWalletChallenge(ctx, userA, walletReserve, nil); !errors.Is(err, ErrWalletChallengeNotFound) {
			t.Fatalf("ReserveWalletChallenge(missing) = %v, want ErrWalletChallengeNotFound", err)
		}
		chRes, err := InsertWalletChallenge(ctx, userA, walletReserve, nextNonce(), "reserve test", 10*time.Minute)
		if err != nil {
			t.Fatalf("InsertWalletChallenge(walletReserve): %v", err)
		}
		sigErr := errors.New("bad signature")
		if _, err := ReserveWalletChallenge(ctx, userA, walletReserve, func(string) error { return sigErr }); !errors.Is(err, sigErr) {
			t.Fatalf("ReserveWalletChallenge(bad sig) = %v, want sigErr", err)
		}
		reservedDTO, err := ReserveWalletChallenge(ctx, userA, walletReserve, func(msg string) error {
			if msg != "reserve test" {
				return errors.New("unexpected message")
			}
			return nil
		})
		if err != nil || reservedDTO.ReservedAt == nil {
			t.Fatalf("ReserveWalletChallenge = (%+v, %v), want ReservedAt set", reservedDTO, err)
		}
		// While reserved lease is active, a second reservation attempt is rejected.
		if _, err := ReserveWalletChallenge(ctx, userA, walletReserve, nil); !errors.Is(err, ErrWalletChallengeConsumed) {
			t.Fatalf("second ReserveWalletChallenge = %v, want ErrWalletChallengeConsumed", err)
		}
		// Releasing the reservation clears reserved_at so the challenge can be reserved again.
		if err := ReleaseWalletChallengeReservation(ctx, chRes.ID, userA); err != nil {
			t.Fatalf("ReleaseWalletChallengeReservation: %v", err)
		}
		reReserved, err := ReserveWalletChallenge(ctx, userA, walletReserve, nil)
		if err != nil || reReserved.ReservedAt == nil {
			t.Fatalf("ReserveWalletChallenge after release = (%+v, %v)", reReserved, err)
		}

		// MarkWalletChallengeOnChainStarted records source_wallet_address and flips onchain_started = true.
		if err := MarkWalletChallengeOnChainStarted(ctx, chRes.ID, userA, walletA1); err != nil {
			t.Fatalf("MarkWalletChallengeOnChainStarted: %v", err)
		}
		// While onchain_started is true and lease is active, concurrent ReserveWalletChallenge returns ErrWalletRotationInProgress.
		if _, err := ReserveWalletChallenge(ctx, userA, walletReserve, nil); !errors.Is(err, ErrWalletRotationInProgress) {
			t.Fatalf("ReserveWalletChallenge while onchain_started active = %v, want ErrWalletRotationInProgress", err)
		}
		// Releasing the lease leaves onchain_started = true so ClaimInterruptedWalletRotations discovers it.
		if err := ReleaseWalletChallengeReservation(ctx, chRes.ID, userA); err != nil {
			t.Fatalf("ReleaseWalletChallengeReservation(onchain_started): %v", err)
		}
		claimedRot, err := ClaimInterruptedWalletRotations(ctx, 0)
		if err != nil || len(claimedRot) != 1 || claimedRot[0].ID != chRes.ID || claimedRot[0].SourceWalletAddress == nil {
			t.Fatalf("ClaimInterruptedWalletRotations = (%+v, %v), want 1 claimed row for challenge %d", claimedRot, err, chRes.ID)
		}
		// Even if expires_at has passed, an interrupted onchain_started challenge can still be re-reserved once released.
		if _, err := db.ExecContext(ctx, `UPDATE blk.wallet_challenge SET created_at = clock_timestamp() - interval '10 minutes', expires_at = clock_timestamp() - interval '1 minute', reserved_at = NULL WHERE id = $1`, chRes.ID); err != nil {
			t.Fatalf("expire interrupted challenge: %v", err)
		}
		pastExpReserved, err := ReserveWalletChallenge(ctx, userA, walletReserve, nil)
		if err != nil || !pastExpReserved.OnChainStarted {
			t.Fatalf("ReserveWalletChallenge(past expiry with onchain_started) = (%+v, %v)", pastExpReserved, err)
		}
		// Unknown challenge ID returns ErrWalletChallengeConsumed from MarkWalletChallengeOnChainStarted.
		if err := MarkWalletChallengeOnChainStarted(ctx, 99999999, userA, walletA1); !errors.Is(err, ErrWalletChallengeConsumed) {
			t.Fatalf("MarkWalletChallengeOnChainStarted(missing) = %v, want ErrWalletChallengeConsumed", err)
		}
	})
}
