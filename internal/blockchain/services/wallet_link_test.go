package services

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	chainglobals "github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	appglobals "github.com/TookenOrg/tooken-services/internal/globals"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

func signPersonalForTest(t *testing.T, key *ecdsa.PrivateKey, message string, vOffset byte) string {
	t.Helper()
	sig, err := crypto.Sign(accounts.TextHash([]byte(message)), key)
	if err != nil {
		t.Fatalf("crypto.Sign: %v", err)
	}
	sig[crypto.RecoveryIDOffset] += vOffset
	return "0x" + hex.EncodeToString(sig)
}

func TestBuildWalletChallengeMessage(t *testing.T) {
	exp := time.Date(2026, 5, 14, 15, 30, 45, 987654321, time.FixedZone("CEST", 2*3600))
	rawWallet := "0x5272dede69bd79fdcb8d66ad173f15df984d4ed9"
	canonical := common.HexToAddress(rawWallet).Hex()
	nonce := "0x" + strings.Repeat("ab", 32)

	msg1 := BuildWalletChallengeMessage(42, rawWallet, nonce, exp)
	msg2 := BuildWalletChallengeMessage(42, canonical, nonce, exp.UTC())
	if msg1 != msg2 {
		t.Fatalf("expected deterministic EIP-55 canonicalized message:\n%s\nvs\n%s", msg1, msg2)
	}

	for _, want := range []string{
		"Tooken Wallet Verification",
		"Wallet: " + canonical,
		"User ID: 42",
		"Nonce: " + nonce,
		"Expires At: 2026-05-14T13:30:45Z",
	} {
		if !strings.Contains(msg1, want) {
			t.Fatalf("message %q missing substring %q", msg1, want)
		}
	}

	// Non-hex fallback keeps raw input without panicking.
	fallback := BuildWalletChallengeMessage(1, "not-hex", nonce, exp)
	if !strings.Contains(fallback, "Wallet: not-hex") {
		t.Fatalf("expected raw fallback in %q", fallback)
	}
}

func TestVerifyEIP191PersonalSign(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	addr := crypto.PubkeyToAddress(key.PublicKey)

	otherKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}

	exp := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	msg := BuildWalletChallengeMessage(7, addr.Hex(), "0x"+strings.Repeat("11", 32), exp)

	t.Run("accepts v in 0/1 and 27/28 as well as unprefixed or 0X-prefixed hex", func(t *testing.T) {
		sig0 := signPersonalForTest(t, key, msg, 0)
		if err := VerifyEIP191PersonalSign(msg, sig0, addr); err != nil {
			t.Fatalf("v=0/1 failed: %v", err)
		}

		sig27 := signPersonalForTest(t, key, msg, 27)
		if err := VerifyEIP191PersonalSign(msg, sig27, addr); err != nil {
			t.Fatalf("v=27/28 failed: %v", err)
		}

		noPrefix := strings.TrimPrefix(sig27, "0x")
		if err := VerifyEIP191PersonalSign(msg, noPrefix, addr); err != nil {
			t.Fatalf("unprefixed hex failed: %v", err)
		}

		upperPrefix := "0X" + noPrefix
		if err := VerifyEIP191PersonalSign(msg, "  "+upperPrefix+"  ", addr); err != nil {
			t.Fatalf("0X-prefixed hex failed: %v", err)
		}
	})

	t.Run("rejects empty signature or zero expected address as invalid input", func(t *testing.T) {
		if err := VerifyEIP191PersonalSign(msg, "   ", addr); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for blank signature, got %v", err)
		}
		sig27 := signPersonalForTest(t, key, msg, 27)
		if err := VerifyEIP191PersonalSign(msg, sig27, common.Address{}); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for zero address, got %v", err)
		}
	})

	t.Run("rejects malformed hex, wrong length, invalid v, non-canonical s, tampered text, and wrong signer", func(t *testing.T) {
		if err := VerifyEIP191PersonalSign(msg, "0xzzzz", addr); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature for bad hex, got %v", err)
		}
		if err := VerifyEIP191PersonalSign(msg, "0x1234", addr); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature for short sig, got %v", err)
		}

		rawSig, err := hex.DecodeString(strings.TrimPrefix(signPersonalForTest(t, key, msg, 0), "0x"))
		if err != nil {
			t.Fatal(err)
		}
		badV := append([]byte(nil), rawSig...)
		badV[64] = 29
		if err := VerifyEIP191PersonalSign(msg, "0x"+hex.EncodeToString(badV), addr); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature for v=29, got %v", err)
		}

		zeroRS := make([]byte, 65)
		zeroRS[64] = 27
		if err := VerifyEIP191PersonalSign(msg, "0x"+hex.EncodeToString(zeroRS), addr); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature for zero r/s, got %v", err)
		}

		validSig := signPersonalForTest(t, key, msg, 27)
		if err := VerifyEIP191PersonalSign(msg+" tampered", validSig, addr); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature for tampered message, got %v", err)
		}

		wrongSignerSig := signPersonalForTest(t, otherKey, msg, 27)
		if err := VerifyEIP191PersonalSign(msg, wrongSignerSig, addr); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature for wrong signer, got %v", err)
		}
	})
}

type fakeRotationBackend struct {
	ready            bool
	readyErr         error
	containsMap      map[common.Address]bool
	containsSequence map[common.Address][]bool
	containsErr      error
	countries        map[common.Address]uint16
	countryErr       error
	identities       map[common.Address]common.Address
	identityErr      error
	kycClaimValid    bool
	kycClaimErr      error
	registerErr      error
	tokens           []server.TokenInfos
	listTokensErr    error
	transferErr      error
	deleteErr        error

	registeredCalls []struct {
		wallet   common.Address
		identity common.Address
		country  int
	}
	transferredTokens []common.Address
	deletedWallets    []common.Address
}

func newFakeRotationBackend() *fakeRotationBackend {
	return &fakeRotationBackend{
		ready:            true,
		containsMap:      make(map[common.Address]bool),
		containsSequence: make(map[common.Address][]bool),
		countries:        make(map[common.Address]uint16),
		identities:       make(map[common.Address]common.Address),
	}
}

func (f *fakeRotationBackend) isReady(context.Context) (bool, error) {
	return f.ready, f.readyErr
}

func (f *fakeRotationBackend) contains(_ context.Context, w common.Address) (bool, error) {
	if f.containsErr != nil {
		return false, f.containsErr
	}
	if seq := f.containsSequence[w]; len(seq) > 0 {
		v := seq[0]
		f.containsSequence[w] = seq[1:]
		return v, nil
	}
	return f.containsMap[w], nil
}

func (f *fakeRotationBackend) investorCountry(_ context.Context, w common.Address) (uint16, error) {
	if f.countryErr != nil {
		return 0, f.countryErr
	}
	return f.countries[w], nil
}

func (f *fakeRotationBackend) identity(_ context.Context, w common.Address) (common.Address, error) {
	if f.identityErr != nil {
		return common.Address{}, f.identityErr
	}
	return f.identities[w], nil
}

func (f *fakeRotationBackend) hasVerifiedKYCClaim(context.Context, common.Address) (bool, error) {
	return f.kycClaimValid, f.kycClaimErr
}

func (f *fakeRotationBackend) registerIdentity(_ context.Context, wallet, identity common.Address, country int) error {
	if f.registerErr != nil {
		return f.registerErr
	}
	f.registeredCalls = append(f.registeredCalls, struct {
		wallet   common.Address
		identity common.Address
		country  int
	}{wallet: wallet, identity: identity, country: country})
	f.containsMap[wallet] = true
	f.identities[wallet] = identity
	f.countries[wallet] = uint16(country)
	return nil
}

func (f *fakeRotationBackend) listTokens(context.Context) ([]server.TokenInfos, error) {
	if f.listTokensErr != nil {
		return nil, f.listTokensErr
	}
	return f.tokens, nil
}

func (f *fakeRotationBackend) forcedTransferFullBalance(_ context.Context, tokenAddr, _, _ common.Address) error {
	if f.transferErr != nil {
		return f.transferErr
	}
	f.transferredTokens = append(f.transferredTokens, tokenAddr)
	return nil
}

func (f *fakeRotationBackend) deleteIdentity(_ context.Context, oldWallet common.Address) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deletedWallets = append(f.deletedWallets, oldWallet)
	f.containsMap[oldWallet] = false
	return nil
}

func TestGetCurrentUserWalletUnit(t *testing.T) {
	ctx := context.Background()
	walletHex := common.HexToAddress("0x5272dede69bd79fdcb8d66ad173f15df984d4ed9").Hex()
	idHex := common.HexToAddress("0x9999999999999999999999999999999999999999").Hex()
	lbl := "Ledger"

	t.Run("rejects non-positive user id", func(t *testing.T) {
		deps := defaultWalletLinkDeps()
		if _, err := deps.getCurrentUserWallet(ctx, 0); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput, got %v", err)
		}
	})

	t.Run("returns unlinked status when user has no active wallet", func(t *testing.T) {
		deps := defaultWalletLinkDeps()
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return nil, nil
		}
		st, err := deps.getCurrentUserWallet(ctx, 11)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if st.HasWallet || st.IsVerified || st.CanPayOnchain || st.UserId != 11 {
			t.Fatalf("unexpected status: %+v", st)
		}
	})

	t.Run("custodial custody never sets CanPayOnchain even when verified", func(t *testing.T) {
		deps := defaultWalletLinkDeps()
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return &database.ActiveWalletDTO{
				ID:              1,
				UserID:          11,
				WalletAddress:   walletHex,
				Custody:         string(server.UserWalletCustodyCustodial),
				Label:           &lbl,
				IsActive:        true,
				IdentityAddress: &idHex,
			}, nil
		}
		deps.checkChainVerified = func(context.Context, string) (bool, error) {
			return true, nil
		}

		st, err := deps.getCurrentUserWallet(ctx, 11)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !st.HasWallet || !st.IsVerified || st.CanPayOnchain {
			t.Fatalf("expected verified custodial wallet with CanPayOnchain=false, got %+v", st)
		}
	})

	t.Run("external custody sets CanPayOnchain only when verified", func(t *testing.T) {
		verified := false
		deps := defaultWalletLinkDeps()
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return &database.ActiveWalletDTO{
				ID:              2,
				UserID:          11,
				WalletAddress:   walletHex,
				Custody:         "external",
				Label:           &lbl,
				IsActive:        true,
				IdentityAddress: &idHex,
			}, nil
		}
		deps.checkChainVerified = func(context.Context, string) (bool, error) {
			return verified, nil
		}

		stUnverified, err := deps.getCurrentUserWallet(ctx, 11)
		if err != nil {
			t.Fatal(err)
		}
		if stUnverified.IsVerified || stUnverified.CanPayOnchain {
			t.Fatalf("expected CanPayOnchain=false when unverified, got %+v", stUnverified)
		}

		verified = true
		stVerified, err := deps.getCurrentUserWallet(ctx, 11)
		if err != nil {
			t.Fatal(err)
		}
		if !stVerified.IsVerified || !stVerified.CanPayOnchain {
			t.Fatalf("expected CanPayOnchain=true when verified external, got %+v", stVerified)
		}
	})

	t.Run("propagates database and unexpected chain errors", func(t *testing.T) {
		dbBoom := errors.New("db down")
		deps := defaultWalletLinkDeps()
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return nil, dbBoom
		}
		if _, err := deps.getCurrentUserWallet(ctx, 11); !errors.Is(err, dbBoom) {
			t.Fatalf("expected db error, got %v", err)
		}

		rpcBoom := errors.New("rpc timeout")
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return &database.ActiveWalletDTO{ID: 1, UserID: 11, WalletAddress: walletHex, Custody: "external"}, nil
		}
		deps.checkChainVerified = func(context.Context, string) (bool, error) {
			return false, rpcBoom
		}
		if _, err := deps.getCurrentUserWallet(ctx, 11); !errors.Is(err, rpcBoom) {
			t.Fatalf("expected rpc error, got %v", err)
		}
	})
}

func TestIsMissingIdentityRegistryBootstrapAndGracefulCheck(t *testing.T) {
	if isMissingIdentityRegistryBootstrap(nil) {
		t.Fatal("nil error must not be treated as missing bootstrap")
	}

	missingCases := []error{
		sql.ErrNoRows,
		database.ErrContractRoleNotFound,
		fmt.Errorf("wrapped: %w", database.ErrContractRoleNotFound),
		errors.New("shared identity storage is not configured"),
		errors.New("no shared IdentityRegistryStorage recorded under SHARED_IRS"),
		errors.New("no IdentityRegistry is bound to the shared whitelist"),
		errors.New("no registry is bound to the shared identity storage"),
		errors.New("no linked identity registries"),
	}
	for _, err := range missingCases {
		if !isMissingIdentityRegistryBootstrap(err) {
			t.Fatalf("expected %v to be recognized as missing bootstrap", err)
		}
	}
	if isMissingIdentityRegistryBootstrap(errors.New("dial tcp connection refused")) {
		t.Fatal("unexpected transport error must not be swallowed as missing bootstrap")
	}

	prevClient := chainglobals.EthClient
	chainglobals.EthClient = nil
	t.Cleanup(func() { chainglobals.EthClient = prevClient })

	verified, err := checkWalletVerifiedGraceful(context.Background(), "0x5272DeDe69BD79fDCb8d66ad173f15dF984D4ED9")
	if err != nil || verified {
		t.Fatalf("expected (false, nil) when EthClient is nil, got (%v, %v)", verified, err)
	}
}

func TestCreateWalletChallengeUnit(t *testing.T) {
	ctx := context.Background()
	rawLower := "0x5272dede69bd79fdcb8d66ad173f15df984d4ed9"
	canonical := common.HexToAddress(rawLower).Hex()
	fixedNow := time.Date(2026, 7, 1, 9, 50, 0, 0, time.UTC)
	fixedExp := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)

	baseDeps := func() walletLinkDeps {
		deps := defaultWalletLinkDeps()
		deps.randReader = bytes.NewReader(bytes.Repeat([]byte{0xab}, 32))
		deps.nowUTC = func(context.Context) (time.Time, error) { return fixedNow, nil }
		deps.isOwnedByOther = func(context.Context, int, string) (bool, error) { return false, nil }
		deps.hasActiveRotation = func(context.Context, int) (bool, error) { return false, nil }
		deps.hasInFlightOrder = func(context.Context, int) (bool, error) { return false, nil }
		deps.listEscrowCandidates = func(context.Context, int) ([]string, error) { return nil, nil }
		deps.insertChallenge = func(_ context.Context, uid int, addr, nonce, message string, _ time.Duration) (database.WalletChallengeDTO, error) {
			return database.WalletChallengeDTO{
				ID:            99,
				UserID:        uid,
				WalletAddress: addr,
				Nonce:         nonce,
				Message:       message,
				ExpiresAt:     fixedExp,
			}, nil
		}
		return deps
	}

	t.Run("validates user id and wallet address", func(t *testing.T) {
		deps := baseDeps()
		if _, err := deps.createWalletChallenge(ctx, 0, rawLower); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for user 0, got %v", err)
		}
		if _, err := deps.createWalletChallenge(ctx, 5, "not-an-address"); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for malformed address, got %v", err)
		}
		if _, err := deps.createWalletChallenge(ctx, 5, "0x0000000000000000000000000000000000000000"); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for zero address, got %v", err)
		}
	})

	t.Run("rejects wallet owned by another user or blocked by in-flight order", func(t *testing.T) {
		deps := baseDeps()
		deps.isOwnedByOther = func(context.Context, int, string) (bool, error) { return true, nil }
		if _, err := deps.createWalletChallenge(ctx, 5, rawLower); !errors.Is(err, ErrWalletAlreadyInUse) {
			t.Fatalf("expected ErrWalletAlreadyInUse, got %v", err)
		}

		deps = baseDeps()
		deps.hasInFlightOrder = func(context.Context, int) (bool, error) { return true, nil }
		if _, err := deps.createWalletChallenge(ctx, 5, rawLower); !errors.Is(err, ErrWalletRotationBlockedByOrder) {
			t.Fatalf("expected ErrWalletRotationBlockedByOrder, got %v", err)
		}
	})

	t.Run("propagates ownership, order, rng, and insert errors", func(t *testing.T) {
		boom := errors.New("boom")

		deps := baseDeps()
		deps.isOwnedByOther = func(context.Context, int, string) (bool, error) { return false, boom }
		if _, err := deps.createWalletChallenge(ctx, 5, rawLower); !errors.Is(err, boom) {
			t.Fatalf("expected ownership error, got %v", err)
		}

		deps = baseDeps()
		deps.hasInFlightOrder = func(context.Context, int) (bool, error) { return false, boom }
		if _, err := deps.createWalletChallenge(ctx, 5, rawLower); !errors.Is(err, boom) {
			t.Fatalf("expected order error, got %v", err)
		}

		deps = baseDeps()
		deps.randReader = bytes.NewReader([]byte{1, 2, 3})
		if _, err := deps.createWalletChallenge(ctx, 5, rawLower); err == nil {
			t.Fatal("expected short random reader to fail")
		}

		deps = baseDeps()
		deps.nowUTC = func(context.Context) (time.Time, error) { return time.Time{}, boom }
		if _, err := deps.createWalletChallenge(ctx, 5, rawLower); !errors.Is(err, boom) {
			t.Fatalf("expected clock error, got %v", err)
		}

		deps = baseDeps()
		deps.insertChallenge = func(context.Context, int, string, string, string, time.Duration) (database.WalletChallengeDTO, error) {
			return database.WalletChallengeDTO{}, boom
		}
		if _, err := deps.createWalletChallenge(ctx, 5, rawLower); !errors.Is(err, boom) {
			t.Fatalf("expected insert error, got %v", err)
		}
	})

	t.Run("creates canonical EIP-55 challenge with 32-byte hex nonce", func(t *testing.T) {
		deps := baseDeps()
		resp, err := deps.createWalletChallenge(ctx, 5, rawLower)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.WalletAddress != canonical {
			t.Fatalf("expected canonical address %s, got %s", canonical, resp.WalletAddress)
		}
		wantNonce := "0x" + strings.Repeat("ab", 32)
		if resp.Nonce != wantNonce {
			t.Fatalf("expected nonce %s, got %s", wantNonce, resp.Nonce)
		}
		if !resp.ExpiresAt.Equal(fixedExp) {
			t.Fatalf("expected expiresAt %s, got %s", fixedExp, resp.ExpiresAt)
		}
		if resp.Message != BuildWalletChallengeMessage(5, canonical, wantNonce, fixedExp) {
			t.Fatalf("unexpected message:\n%s", resp.Message)
		}
	})
}

func TestLinkCurrentUserWalletAndRotationUnit(t *testing.T) {
	ctx := context.Background()

	newKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	newAddr := crypto.PubkeyToAddress(newKey.PublicKey)

	wrongKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}

	oldAddr := common.HexToAddress("0x1111111111111111111111111111111111111111")
	identityAddr := common.HexToAddress("0x2222222222222222222222222222222222222222")
	token1 := common.HexToAddress("0x3333333333333333333333333333333333333333")
	token2 := common.HexToAddress("0x4444444444444444444444444444444444444444")

	now := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	expires := now.Add(10 * time.Minute)
	nonce := "0x" + strings.Repeat("cd", 32)
	challengeMsg := BuildWalletChallengeMessage(15, newAddr.Hex(), nonce, expires)
	validSig := signPersonalForTest(t, newKey, challengeMsg, 27)

	makeSetup := func() (walletLinkDeps, *fakeRotationBackend, *bool) {
		backend := newFakeRotationBackend()
		consumed := false
		var activeDTO *database.ActiveWalletDTO

		deps := walletLinkDeps{
			randReader: rand.Reader,
			nowUTC:     func(context.Context) (time.Time, error) { return now, nil },
			getLatestChallenge: func(context.Context, int, string) (*database.WalletChallengeDTO, error) {
				return &database.WalletChallengeDTO{
					ID:            77,
					UserID:        15,
					WalletAddress: newAddr.Hex(),
					Nonce:         nonce,
					Message:       challengeMsg,
					ExpiresAt:     expires,
				}, nil
			},
			isOwnedByOther:   func(context.Context, int, string) (bool, error) { return false, nil },
			hasInFlightOrder: func(context.Context, int) (bool, error) { return false, nil },
			getActiveWallet: func(context.Context, int) (*database.ActiveWalletDTO, error) {
				return activeDTO, nil
			},
			getIdentityAddr: func(context.Context, int) (*common.Address, error) {
				return nil, nil
			},
			getLatestCountry: func(context.Context, int) (string, error) {
				return "FR", nil
			},
			consumeAndActivate: func(_ context.Context, _ int64, uid int, wallet string, label *string) (database.ActiveWalletDTO, error) {
				consumed = true
				lbl := "External Wallet"
				if label != nil {
					lbl = *label
				}
				idStr := identityAddr.Hex()
				dto := database.ActiveWalletDTO{
					ID:              55,
					UserID:          uid,
					WalletAddress:   wallet,
					Custody:         "external",
					Label:           &lbl,
					IsActive:        true,
					IdentityAddress: &idStr,
				}
				activeDTO = &dto
				return dto, nil
			},
			checkChainVerified: func(context.Context, string) (bool, error) { return true, nil },
			rotationBackend:    backend,
		}
		return deps, backend, &consumed
	}

	t.Run("validates request fields before touching database", func(t *testing.T) {
		deps, _, _ := makeSetup()
		if _, err := deps.linkCurrentUserWallet(ctx, 0, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for user 0, got %v", err)
		}
		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: "bad",
			Signature:     validSig,
		}); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for bad address, got %v", err)
		}
		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     "   ",
		}); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for blank signature, got %v", err)
		}
		tooLong := strings.Repeat("é", 51)
		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
			Label:         &tooLong,
		}); !errors.Is(err, ErrInvalidWalletInput) {
			t.Fatalf("expected ErrInvalidWalletInput for >50 rune label, got %v", err)
		}
	})

	t.Run("rejects missing, consumed, expired, or forged challenge without consuming", func(t *testing.T) {
		deps, _, consumed := makeSetup()
		deps.getLatestChallenge = func(context.Context, int, string) (*database.WalletChallengeDTO, error) {
			return nil, ErrWalletChallengeNotFound
		}
		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); !errors.Is(err, ErrWalletChallengeNotFound) {
			t.Fatalf("expected ErrWalletChallengeNotFound, got %v", err)
		}

		deps, _, consumed = makeSetup()
		deps.getLatestChallenge = func(context.Context, int, string) (*database.WalletChallengeDTO, error) {
			ts := now.Add(-time.Minute)
			return &database.WalletChallengeDTO{
				ID: 77, UserID: 15, WalletAddress: newAddr.Hex(),
				Message: challengeMsg, ExpiresAt: expires, ConsumedAt: &ts,
			}, nil
		}
		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); !errors.Is(err, ErrWalletChallengeConsumed) {
			t.Fatalf("expected ErrWalletChallengeConsumed, got %v", err)
		}

		deps, _, consumed = makeSetup()
		deps.nowUTC = func(context.Context) (time.Time, error) { return expires, nil }
		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); !errors.Is(err, ErrWalletChallengeExpired) {
			t.Fatalf("expected ErrWalletChallengeExpired, got %v", err)
		}

		deps, _, consumed = makeSetup()
		forged := signPersonalForTest(t, wrongKey, challengeMsg, 27)
		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     forged,
		}); !errors.Is(err, ErrInvalidWalletSignature) {
			t.Fatalf("expected ErrInvalidWalletSignature, got %v", err)
		}
		if *consumed {
			t.Fatal("forged signature must never consume challenge")
		}
	})

	t.Run("links first external wallet cleanly with blank label normalized to default", func(t *testing.T) {
		deps, backend, consumed := makeSetup()
		blank := "   "
		status, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: strings.ToLower(newAddr.Hex()),
			Signature:     validSig,
			Label:         &blank,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !*consumed {
			t.Fatal("expected challenge to be consumed")
		}
		if len(backend.registeredCalls) != 0 || len(backend.transferredTokens) != 0 || len(backend.deletedWallets) != 0 {
			t.Fatalf("first wallet link must not trigger rotation calls: %+v", backend)
		}
		if !status.HasWallet || !status.IsVerified || !status.CanPayOnchain {
			t.Fatalf("unexpected status: %+v", status)
		}
	})

	t.Run("rotates on-chain from verified custodial wallet: registers new, transfers shares, deletes old", func(t *testing.T) {
		deps, backend, consumed := makeSetup()
		idHex := identityAddr.Hex()
		current := &database.ActiveWalletDTO{
			ID:              10,
			UserID:          15,
			WalletAddress:   oldAddr.Hex(),
			Custody:         "platform",
			IsActive:        true,
			IdentityAddress: &idHex,
		}
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return current, nil
		}
		deps.consumeAndActivate = func(_ context.Context, _ int64, uid int, wallet string, label *string) (database.ActiveWalletDTO, error) {
			*consumed = true
			dto := database.ActiveWalletDTO{
				ID: 55, UserID: uid, WalletAddress: wallet, Custody: "external",
				Label: label, IsActive: true, IdentityAddress: &idHex,
			}
			current = &dto
			return dto, nil
		}

		backend.containsMap[oldAddr] = true
		backend.countries[oldAddr] = 442 // Luxembourg
		backend.tokens = []server.TokenInfos{
			{Id: 1, Address: token1.Hex()},
			{Id: 2, Address: "invalid-address"},
			{Id: 3, Address: "0x0000000000000000000000000000000000000000"},
			{Id: 4, Address: token2.Hex()},
		}

		lbl := "  Coldcard  "
		status, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
			Label:         &lbl,
		})
		if err != nil {
			t.Fatalf("linkCurrentUserWallet: %v", err)
		}
		if !*consumed {
			t.Fatal("expected DB activation after successful on-chain rotation")
		}
		if len(backend.registeredCalls) != 1 || backend.registeredCalls[0].wallet != newAddr || backend.registeredCalls[0].country != 442 {
			t.Fatalf("unexpected registerIdentity calls: %+v", backend.registeredCalls)
		}
		if len(backend.transferredTokens) != 2 || backend.transferredTokens[0] != token1 || backend.transferredTokens[1] != token2 {
			t.Fatalf("unexpected transferred tokens: %+v", backend.transferredTokens)
		}
		if len(backend.deletedWallets) != 1 || backend.deletedWallets[0] != oldAddr {
			t.Fatalf("unexpected deleted wallets: %+v", backend.deletedWallets)
		}
		if status.Label == nil || *status.Label != "Coldcard" {
			t.Fatalf("expected trimmed label Coldcard, got %v", status.Label)
		}
	})

	t.Run("rotates using KYC claim + declared country when old wallet was not in registry", func(t *testing.T) {
		deps, backend, consumed := makeSetup()
		current := &database.ActiveWalletDTO{
			ID:            10,
			UserID:        15,
			WalletAddress: oldAddr.Hex(),
			Custody:       "platform",
			IsActive:      true,
		}
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) { return current, nil }
		deps.getIdentityAddr = func(context.Context, int) (*common.Address, error) {
			c := identityAddr
			return &c, nil
		}
		deps.consumeAndActivate = func(_ context.Context, _ int64, uid int, wallet string, _ *string) (database.ActiveWalletDTO, error) {
			*consumed = true
			dto := database.ActiveWalletDTO{ID: 55, UserID: uid, WalletAddress: wallet, Custody: "external", IsActive: true}
			current = &dto
			return dto, nil
		}

		backend.kycClaimValid = true

		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(backend.registeredCalls) != 1 || backend.registeredCalls[0].country != 250 {
			t.Fatalf("expected FR -> 250 registration, got %+v", backend.registeredCalls)
		}
		if len(backend.deletedWallets) != 0 {
			t.Fatalf("must not delete old wallet when oldContains was false: %+v", backend.deletedWallets)
		}
	})

	t.Run(" handles idempotent pre-registered newWallet, conflicting on-chain identity, unbootstrapped chain, and chain failure aborting DB commit", func(t *testing.T) {
		// 1. Conflicting on-chain identity on newWallet -> ErrWalletAlreadyInUse without consuming challenge.
		deps, backend, consumed := makeSetup()
		idHex := identityAddr.Hex()
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return &database.ActiveWalletDTO{ID: 10, UserID: 15, WalletAddress: oldAddr.Hex(), Custody: "platform", IdentityAddress: &idHex}, nil
		}
		backend.containsMap[newAddr] = true
		backend.identities[newAddr] = common.HexToAddress("0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef")

		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); !errors.Is(err, ErrWalletAlreadyInUse) {
			t.Fatalf("expected ErrWalletAlreadyInUse for on-chain identity conflict, got %v", err)
		}
		if *consumed {
			t.Fatal("on-chain conflict must abort before consuming challenge")
		}

		// 2. ForcedTransfer error aborts before consuming challenge.
		deps, backend, consumed = makeSetup()
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return &database.ActiveWalletDTO{ID: 10, UserID: 15, WalletAddress: oldAddr.Hex(), Custody: "platform", IdentityAddress: &idHex}, nil
		}
		backend.containsMap[newAddr] = true
		backend.identities[newAddr] = identityAddr
		backend.tokens = []server.TokenInfos{{Id: 1, Address: token1.Hex()}}
		transferBoom := errors.New("forcedTransfer reverted")
		backend.transferErr = transferBoom

		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); !errors.Is(err, transferBoom) {
			t.Fatalf("expected transfer error, got %v", err)
		}
		if *consumed {
			t.Fatal("forcedTransfer failure must abort before consuming challenge")
		}

		// 3. Unbootstrapped chain (isReady == false) skips chain rotation and commits DB cleanly.
		deps, backend, consumed = makeSetup()
		current := &database.ActiveWalletDTO{ID: 10, UserID: 15, WalletAddress: oldAddr.Hex(), Custody: "platform", IdentityAddress: &idHex}
		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) { return current, nil }
		deps.consumeAndActivate = func(_ context.Context, _ int64, uid int, wallet string, _ *string) (database.ActiveWalletDTO, error) {
			*consumed = true
			dto := database.ActiveWalletDTO{ID: 55, UserID: uid, WalletAddress: wallet, Custody: "external", IsActive: true, IdentityAddress: &idHex}
			current = &dto
			return dto, nil
		}
		backend.ready = false

		if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); err != nil {
			t.Fatalf("expected unbootstrapped rotation to succeed, got %v", err)
		}
		if !*consumed {
			t.Fatal("expected challenge consumption when chain is unbootstrapped")
		}
	})

	t.Run("propagates secondary errors in linkCurrentUserWallet and rotateInvestorWalletOnChain", func(t *testing.T) {
		boom := errors.New("step failed")

		checkErr := func(mut func(*walletLinkDeps, *fakeRotationBackend)) {
			t.Helper()
			deps, backend, consumed := makeSetup()
			idHex := identityAddr.Hex()
			deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
				return &database.ActiveWalletDTO{ID: 10, UserID: 15, WalletAddress: oldAddr.Hex(), Custody: "platform", IdentityAddress: &idHex}, nil
			}
			mut(&deps, backend)
			if _, err := deps.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
				WalletAddress: newAddr.Hex(),
				Signature:     validSig,
			}); !errors.Is(err, boom) && !errors.Is(err, ErrWalletAlreadyInUse) && !errors.Is(err, ErrWalletRotationBlockedByOrder) {
				t.Fatalf("expected error, got %v", err)
			}
			if *consumed {
				t.Fatal("challenge must not be consumed on failure")
			}
		}

		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.nowUTC = func(context.Context) (time.Time, error) { return time.Time{}, boom }
		})
		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.isOwnedByOther = func(context.Context, int, string) (bool, error) { return true, nil }
		})
		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.isOwnedByOther = func(context.Context, int, string) (bool, error) { return false, boom }
		})
		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.hasInFlightOrder = func(context.Context, int) (bool, error) { return true, nil }
		})
		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.hasInFlightOrder = func(context.Context, int) (bool, error) { return false, boom }
		})
		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) { return nil, boom }
		})
		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
				return &database.ActiveWalletDTO{ID: 10, UserID: 15, WalletAddress: oldAddr.Hex(), Custody: "platform"}, nil
			}
			d.getIdentityAddr = func(context.Context, int) (*common.Address, error) { return nil, boom }
		})
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) { b.readyErr = boom })
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) { b.containsErr = boom })
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) {
			b.containsMap[oldAddr] = true
			b.countryErr = boom
		})
		checkErr(func(d *walletLinkDeps, _ *fakeRotationBackend) {
			d.getLatestCountry = func(context.Context, int) (string, error) { return "", boom }
		})
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) {
			b.containsMap[newAddr] = true
			b.identityErr = boom
		})
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) { b.kycClaimErr = boom })
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) {
			b.containsMap[oldAddr] = true
			b.registerErr = boom
		})
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) { b.listTokensErr = boom })
		checkErr(func(_ *walletLinkDeps, b *fakeRotationBackend) {
			b.containsMap[oldAddr] = true
			b.deleteErr = boom
		})
		checkErr(func(d *walletLinkDeps, b *fakeRotationBackend) {
			b.containsMap[oldAddr] = true
			b.countries[oldAddr] = 250
			d.markOnChainStarted = func(context.Context, int64, int, string) error { return boom }
		})
		checkErr(func(d *walletLinkDeps, b *fakeRotationBackend) {
			src := oldAddr.Hex()
			b.containsMap[oldAddr] = true
			b.countries[oldAddr] = 250
			d.reserveChallenge = func(_ context.Context, uid int, wallet string, verifyMessage func(string) error) (*database.WalletChallengeDTO, error) {
				if verifyMessage != nil {
					if err := verifyMessage(challengeMsg); err != nil {
						return nil, err
					}
				}
				return &database.WalletChallengeDTO{
					ID:                  77,
					UserID:              uid,
					WalletAddress:       wallet,
					Message:             challengeMsg,
					ExpiresAt:           expires,
					OnChainStarted:      true,
					SourceWalletAddress: &src,
				}, nil
			}
			d.consumeAndActivate = func(context.Context, int64, int, string, *string) (database.ActiveWalletDTO, error) {
				return database.ActiveWalletDTO{}, boom
			}
		})
	})

	t.Run("serializes concurrent LinkCurrentUserWallet calls for the same user", func(t *testing.T) {
		deps, backend, _ := makeSetup()
		idHex := identityAddr.Hex()
		var stateMu sync.Mutex
		activeAddr := oldAddr.Hex()
		inRotation := false
		overlapDetected := false

		deps.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			stateMu.Lock()
			defer stateMu.Unlock()
			return &database.ActiveWalletDTO{
				ID:              10,
				UserID:          999,
				WalletAddress:   activeAddr,
				Custody:         "platform",
				IsActive:        true,
				IdentityAddress: &idHex,
			}, nil
		}
		backend.containsMap[oldAddr] = true
		backend.countries[oldAddr] = 250
		deps.consumeAndActivate = func(_ context.Context, _ int64, uid int, wallet string, label *string) (database.ActiveWalletDTO, error) {
			stateMu.Lock()
			if inRotation {
				overlapDetected = true
			}
			inRotation = true
			stateMu.Unlock()

			time.Sleep(15 * time.Millisecond)

			stateMu.Lock()
			activeAddr = wallet
			inRotation = false
			stateMu.Unlock()

			return database.ActiveWalletDTO{
				ID: 11, UserID: uid, WalletAddress: wallet, Custody: "external",
				Label: label, IsActive: true, IdentityAddress: &idHex,
			}, nil
		}

		// Sign a challenge bound to userID 999.
		msg999 := BuildWalletChallengeMessage(999, newAddr.Hex(), nonce, expires)
		sig999 := signPersonalForTest(t, newKey, msg999, 27)
		deps.getLatestChallenge = func(context.Context, int, string) (*database.WalletChallengeDTO, error) {
			return &database.WalletChallengeDTO{
				ID:            77,
				UserID:        999,
				WalletAddress: newAddr.Hex(),
				Nonce:         nonce,
				Message:       msg999,
				ExpiresAt:     expires,
			}, nil
		}

		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, callErr := deps.linkCurrentUserWallet(ctx, 999, server.UserWalletLinkRequest{
					WalletAddress: newAddr.Hex(),
					Signature:     sig999,
				})
				errs <- callErr
			}()
		}
		wg.Wait()
		close(errs)

		for callErr := range errs {
			if callErr != nil {
				t.Fatalf("concurrent linkCurrentUserWallet failed: %v", callErr)
			}
		}
		if overlapDetected {
			t.Fatal("concurrent linkCurrentUserWallet calls overlapped for the same user")
		}
	})

	t.Run("rejects new challenge during active rotation and recovers interrupted rotations", func(t *testing.T) {
		deps, _, _ := makeSetup()
		deps.hasActiveRotation = func(context.Context, int) (bool, error) {
			return true, nil
		}
		if _, err := deps.createWalletChallenge(ctx, 77, newAddr.Hex()); !errors.Is(err, ErrWalletRotationInProgress) {
			t.Fatalf("createWalletChallenge during active rotation = %v, want ErrWalletRotationInProgress", err)
		}

		deps, backend, _ := makeSetup()
		oldHex := oldAddr.Hex()
		backend.containsMap[oldAddr] = true
		backend.identities[oldAddr] = identityAddr
		backend.countries[oldAddr] = 250
		deps.getIdentityAddr = func(context.Context, int) (*common.Address, error) {
			return &identityAddr, nil
		}

		deps.claimInterrupted = func(context.Context, int) ([]database.WalletChallengeDTO, error) {
			return []database.WalletChallengeDTO{
				{
					ID:                  91,
					UserID:              77,
					WalletAddress:       newAddr.Hex(),
					OnChainStarted:      true,
					SourceWalletAddress: &oldHex,
				},
			}, nil
		}
		var consumedID int64
		deps.consumeAndActivate = func(_ context.Context, chID int64, _ int, wallet string, _ *string) (database.ActiveWalletDTO, error) {
			consumedID = chID
			return database.ActiveWalletDTO{UserID: 77, WalletAddress: wallet, IsActive: true}, nil
		}

		deps.recoverInterruptedWalletRotations(ctx, 10)
		if consumedID != 91 {
			t.Fatalf("recoverInterruptedWalletRotations consumed challenge %d, want 91", consumedID)
		}
		if !backend.containsMap[newAddr] || backend.containsMap[oldAddr] {
			t.Fatalf("expected new wallet registered and old wallet deleted on-chain")
		}
	})

	t.Run("escrow deposit guard and interrupted rotation failure branches release reservation", func(t *testing.T) {
		// ensureNoActiveEscrowDeposit blocks when any candidate order has an active deposit (status == 1).
		guardDeps := walletLinkDeps{
			listEscrowCandidates: func(context.Context, int) ([]string, error) {
				return []string{"ISS-NONE", "ISS-LOCKED"}, nil
			},
			hasEscrowDeposit: func(_ context.Context, ref string) (uint8, bool, error) {
				if ref == "ISS-LOCKED" {
					return 1, true, nil
				}
				return 0, false, nil
			},
		}
		if err := guardDeps.ensureNoActiveEscrowDeposit(ctx, 7); !errors.Is(err, ErrWalletRotationBlockedByOrder) {
			t.Fatalf("ensureNoActiveEscrowDeposit = %v, want ErrWalletRotationBlockedByOrder", err)
		}

		guardErrDeps := walletLinkDeps{
			listEscrowCandidates: func(context.Context, int) ([]string, error) {
				return nil, errors.New("db error")
			},
			hasEscrowDeposit: func(context.Context, string) (uint8, bool, error) {
				return 0, false, nil
			},
		}
		if err := guardErrDeps.ensureNoActiveEscrowDeposit(ctx, 7); err == nil {
			t.Fatal("expected listEscrowCandidates error")
		}

		// Interrupted rotation failure paths release the claim so a subsequent sweep can retry.
		var releasedIDs []int64
		makeBaseDeps := func(ch database.WalletChallengeDTO) (walletLinkDeps, *fakeRotationBackend) {
			d, b, _ := makeSetup()
			d.claimInterrupted = func(context.Context, int) ([]database.WalletChallengeDTO, error) {
				return []database.WalletChallengeDTO{ch}, nil
			}
			d.releaseChallenge = func(_ context.Context, id int64, _ int) error {
				releasedIDs = append(releasedIDs, id)
				return nil
			}
			return d, b
		}

		// 1. Invalid address in stored challenge
		dBadAddr, _ := makeBaseDeps(database.WalletChallengeDTO{ID: 101, UserID: 77, WalletAddress: "not-hex"})
		dBadAddr.recoverInterruptedWalletRotations(ctx, 10)

		// 2. getActiveWallet error
		dWalletErr, _ := makeBaseDeps(database.WalletChallengeDTO{ID: 102, UserID: 77, WalletAddress: newAddr.Hex()})
		dWalletErr.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return nil, errors.New("db down")
		}
		dWalletErr.recoverInterruptedWalletRotations(ctx, 10)

		// 3. resolveUserIdentityAddress error
		dIdErr, _ := makeBaseDeps(database.WalletChallengeDTO{ID: 103, UserID: 77, WalletAddress: newAddr.Hex()})
		dIdErr.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) { return nil, nil }
		dIdErr.getIdentityAddr = func(context.Context, int) (*common.Address, error) { return nil, errors.New("identity lookup failed") }
		dIdErr.recoverInterruptedWalletRotations(ctx, 10)

		// 4. On-chain rotation error (also tests fallback to currentWallet when SourceWalletAddress is nil)
		idHex := identityAddr.Hex()
		dChainErr, bChainErr := makeBaseDeps(database.WalletChallengeDTO{ID: 104, UserID: 77, WalletAddress: newAddr.Hex()})
		dChainErr.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return &database.ActiveWalletDTO{UserID: 77, WalletAddress: oldAddr.Hex(), IdentityAddress: &idHex, IsActive: true}, nil
		}
		bChainErr.readyErr = errors.New("rpc node unreachable")
		dChainErr.recoverInterruptedWalletRotations(ctx, 10)

		// 5. consumeAndActivate error
		dConsumeErr, _ := makeBaseDeps(database.WalletChallengeDTO{ID: 105, UserID: 77, WalletAddress: newAddr.Hex()})
		dConsumeErr.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) { return nil, nil }
		dConsumeErr.getIdentityAddr = func(context.Context, int) (*common.Address, error) {
			return &identityAddr, nil
		}
		dConsumeErr.consumeAndActivate = func(context.Context, int64, int, string, *string) (database.ActiveWalletDTO, error) {
			return database.ActiveWalletDTO{}, errors.New("activate failed")
		}
		dConsumeErr.recoverInterruptedWalletRotations(ctx, 10)

		if len(releasedIDs) != 5 {
			t.Fatalf("releasedIDs = %v, want 5 released challenges", releasedIDs)
		}

		// Reserved linkCurrentUserWallet paths: markOnChainStarted + releaseReservation on failure, and claimInterrupted error.
		var linkReleased []int64
		var markedStartedWallet string
		dRes, bRes, _ := makeSetup()
		oldHex := oldAddr.Hex()
		idHex2 := identityAddr.Hex()
		dRes.reserveChallenge = func(_ context.Context, uid int, wallet string, verify func(string) error) (*database.WalletChallengeDTO, error) {
			if err := verify(challengeMsg); err != nil {
				return nil, err
			}
			return &database.WalletChallengeDTO{
				ID:                  88,
				UserID:              uid,
				WalletAddress:       wallet,
				Nonce:               nonce,
				Message:             challengeMsg,
				ExpiresAt:           expires,
				SourceWalletAddress: &oldHex,
			}, nil
		}
		dRes.releaseChallenge = func(_ context.Context, id int64, _ int) error {
			linkReleased = append(linkReleased, id)
			return nil
		}
		dRes.markOnChainStarted = func(_ context.Context, _ int64, _ int, src string) error {
			markedStartedWallet = src
			return errors.New("cannot persist on_chain_started")
		}
		dRes.getActiveWallet = func(context.Context, int) (*database.ActiveWalletDTO, error) {
			return &database.ActiveWalletDTO{UserID: 15, WalletAddress: oldHex, IdentityAddress: &idHex2, IsActive: true}, nil
		}
		bRes.containsMap[oldAddr] = true
		bRes.countries[oldAddr] = 250

		if _, err := dRes.linkCurrentUserWallet(ctx, 15, server.UserWalletLinkRequest{
			WalletAddress: newAddr.Hex(),
			Signature:     validSig,
		}); err == nil {
			t.Fatal("expected markOnChainStarted failure to abort rotation")
		}
		if markedStartedWallet != oldHex || len(linkReleased) != 1 || linkReleased[0] != 88 {
			t.Fatalf("markedStartedWallet=%q linkReleased=%v, want %q and [88]", markedStartedWallet, linkReleased, oldHex)
		}

		// recoverInterruptedWalletRotations handles nil and error from claimInterrupted gracefully.
		(walletLinkDeps{}).recoverInterruptedWalletRotations(ctx, 5)
		(walletLinkDeps{
			claimInterrupted: func(context.Context, int) ([]database.WalletChallengeDTO, error) {
				return nil, errors.New("claim scan failed")
			},
		}).recoverInterruptedWalletRotations(ctx, 5)
	})
}

// --- In-process SQL + JSON-RPC harness for liveWalletRotationBackend coverage ---

var registerStubDriverOnce sync.Once

type stubQueryHandler func(query string, args []driver.NamedValue) (columns []string, rows [][]driver.Value, err error)

type stubSQLDriver struct {
	mu      sync.RWMutex
	handler stubQueryHandler
}

var globalStubDriver = &stubSQLDriver{}

func (d *stubSQLDriver) Open(string) (driver.Conn, error) {
	return &stubConn{drv: d}, nil
}

type stubConn struct{ drv *stubSQLDriver }

func (c *stubConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not implemented") }
func (c *stubConn) Close() error                        { return nil }
func (c *stubConn) Begin() (driver.Tx, error)           { return stubTx{}, nil }

func (c *stubConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.drv.mu.RLock()
	h := c.drv.handler
	c.drv.mu.RUnlock()
	cols, data, err := h(query, args)
	if err != nil {
		return nil, err
	}
	return &stubRows{cols: cols, data: data}, nil
}

type stubTx struct{}

func (stubTx) Commit() error   { return nil }
func (stubTx) Rollback() error { return nil }

type stubRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *stubRows) Columns() []string { return r.cols }
func (r *stubRows) Close() error      { return nil }
func (r *stubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func openStubDB(t *testing.T, h stubQueryHandler) *sql.DB {
	t.Helper()
	registerStubDriverOnce.Do(func() {
		sql.Register("wallet_link_stub_sql", globalStubDriver)
	})
	globalStubDriver.mu.Lock()
	globalStubDriver.handler = h
	globalStubDriver.mu.Unlock()

	db, err := sql.Open("wallet_link_stub_sql", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

type jsonRPCReq struct {
	JSONRPC string            `json:"jsonrpc"`
	ID      json.RawMessage   `json:"id"`
	Method  string            `json:"method"`
	Params  []json.RawMessage `json:"params"`
}

func mustPackABIOutput(t *testing.T, parsed abi.ABI, method string, values ...any) string {
	t.Helper()
	m, ok := parsed.Methods[method]
	if !ok {
		t.Fatalf("method %s not found in ABI", method)
	}
	out, err := m.Outputs.Pack(values...)
	if err != nil {
		t.Fatalf("pack %s output: %v", method, err)
	}
	return hexutil.Encode(out)
}

func TestLiveWalletRotationBackendAndServiceFacade(t *testing.T) {
	logger.Init(false)
	ctx := context.Background()

	signerKeyHex := "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"
	t.Setenv("PRIVATE_KEY", signerKeyHex)

	irsAddr := common.HexToAddress("0x1000000000000000000000000000000000000001")
	irAddr := common.HexToAddress("0x1000000000000000000000000000000000000002")
	claimIssuerAddr := common.HexToAddress("0x1000000000000000000000000000000000000003")
	identityAddr := common.HexToAddress("0x1000000000000000000000000000000000000004")
	tokZeroBal := common.HexToAddress("0x1000000000000000000000000000000000000005")
	tokPosBal := common.HexToAddress("0x1000000000000000000000000000000000000006")
	oldWallet := common.HexToAddress("0x2000000000000000000000000000000000000001")
	newWallet := common.HexToAddress("0x2000000000000000000000000000000000000002")

	irsABI, err := contracts.IdentityRegistryStorageMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	irABI, err := contracts.IdentityRegistryMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	idABI, err := contracts.IdentityMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	ciABI, err := contracts.ClaimIssuerMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}
	tokABI, err := contracts.TokenMetaData.GetAbi()
	if err != nil {
		t.Fatal(err)
	}

	claimID := [32]byte{1, 2, 3}
	var lastSentTxHash common.Hash
	var rpcMu sync.Mutex

	rpcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req jsonRPCReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode rpc: %v", err)
			return
		}

		var result any
		switch req.Method {
		case "eth_chainId", "net_version":
			result = "0x7a69"
		case "eth_getTransactionCount":
			result = "0x1"
		case "eth_maxPriorityFeePerGas":
			result = "0x3b9aca00"
		case "eth_getBlockByNumber":
			result = map[string]any{
				"number":           "0x10",
				"hash":             "0x" + strings.Repeat("aa", 32),
				"parentHash":       "0x" + strings.Repeat("00", 32),
				"sha3Uncles":       "0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347",
				"logsBloom":        "0x" + strings.Repeat("00", 256),
				"transactionsRoot": "0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421",
				"stateRoot":        "0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421",
				"receiptsRoot":     "0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421",
				"miner":            "0x0000000000000000000000000000000000000000",
				"difficulty":       "0x0",
				"totalDifficulty":  "0x0",
				"extraData":        "0x",
				"size":             "0x100",
				"gasLimit":         "0x1c9c380",
				"gasUsed":          "0x0",
				"timestamp":        "0x66000000",
				"transactions":     []any{},
				"uncles":           []any{},
				"baseFeePerGas":    "0x3b9aca00",
			}
		case "eth_estimateGas":
			result = "0x186a0"
		case "eth_getCode":
			result = "0x60016000"
		case "eth_sendRawTransaction":
			var rawHex string
			_ = json.Unmarshal(req.Params[0], &rawHex)
			rawBytes, _ := hexutil.Decode(rawHex)
			var tx types.Transaction
			_ = tx.UnmarshalBinary(rawBytes)
			rpcMu.Lock()
			lastSentTxHash = tx.Hash()
			rpcMu.Unlock()
			result = tx.Hash().Hex()
		case "eth_getTransactionReceipt":
			var txHashHex string
			_ = json.Unmarshal(req.Params[0], &txHashHex)
			rpcMu.Lock()
			h := lastSentTxHash
			rpcMu.Unlock()
			if txHashHex == "" {
				txHashHex = h.Hex()
			}
			result = map[string]any{
				"transactionHash":   txHashHex,
				"transactionIndex":  "0x0",
				"blockHash":         "0x" + strings.Repeat("aa", 32),
				"blockNumber":       "0x11",
				"from":              oldWallet.Hex(),
				"to":                irAddr.Hex(),
				"cumulativeGasUsed": "0x5208",
				"gasUsed":           "0x5208",
				"effectiveGasPrice": "0x77359400",
				"contractAddress":   nil,
				"logs":              []any{},
				"logsBloom":         "0x" + strings.Repeat("00", 256),
				"status":            "0x1",
				"type":              "0x2",
			}
		case "eth_call":
			var callObj struct {
				To    string `json:"to"`
				Input string `json:"input"`
				Data  string `json:"data"`
			}
			_ = json.Unmarshal(req.Params[0], &callObj)
			inputHex := callObj.Input
			if inputHex == "" {
				inputHex = callObj.Data
			}
			data, _ := hexutil.Decode(inputHex)
			toAddr := common.HexToAddress(callObj.To)
			sig4 := hex.EncodeToString(data[:4])

			switch toAddr {
			case irsAddr:
				result = mustPackABIOutput(t, *irsABI, "linkedIdentityRegistries", []common.Address{irAddr})
			case irAddr:
				switch sig4 {
				case hex.EncodeToString(irABI.Methods["isAgent"].ID):
					result = mustPackABIOutput(t, *irABI, "isAgent", true)
				case hex.EncodeToString(irABI.Methods["isVerified"].ID):
					result = mustPackABIOutput(t, *irABI, "isVerified", true)
				case hex.EncodeToString(irABI.Methods["contains"].ID):
					result = mustPackABIOutput(t, *irABI, "contains", true)
				case hex.EncodeToString(irABI.Methods["investorCountry"].ID):
					result = mustPackABIOutput(t, *irABI, "investorCountry", uint16(250))
				case hex.EncodeToString(irABI.Methods["identity"].ID):
					result = mustPackABIOutput(t, *irABI, "identity", identityAddr)
				}
			case identityAddr:
				switch sig4 {
				case hex.EncodeToString(idABI.Methods["getClaimIdsByTopic"].ID):
					result = mustPackABIOutput(t, *idABI, "getClaimIdsByTopic", [][32]byte{claimID})
				case hex.EncodeToString(idABI.Methods["getClaim"].ID):
					result = mustPackABIOutput(t, *idABI, "getClaim",
						big.NewInt(7),
						big.NewInt(1),
						claimIssuerAddr,
						[]byte{1, 2, 3},
						[]byte{4, 5, 6},
						"",
					)
				}
			case claimIssuerAddr:
				result = mustPackABIOutput(t, *ciABI, "isClaimValid", true)
			case tokZeroBal:
				result = mustPackABIOutput(t, *tokABI, "balanceOf", big.NewInt(0))
			case tokPosBal:
				result = mustPackABIOutput(t, *tokABI, "balanceOf", big.NewInt(500))
			}
		}

		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result":  result,
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer rpcSrv.Close()

	ethCli, err := ethclient.Dial(rpcSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer ethCli.Close()

	prevEth := chainglobals.EthClient
	chainglobals.EthClient = ethCli
	t.Cleanup(func() { chainglobals.EthClient = prevEth })

	now := time.Now().UTC().Truncate(time.Second)
	var insertedTxs []string
	var txMu sync.Mutex

	stubDB := openStubDB(t, func(q string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
		switch {
		case strings.Contains(q, "FROM blk.contract_role"):
			roleName := fmt.Sprint(args[0].Value)
			addr := irsAddr.Hex()
			if roleName == chainglobals.ClaimIssuerName {
				addr = claimIssuerAddr.Hex()
			}
			return []string{"id", "tx_hash", "address", "contract_name", "created_at"},
				[][]driver.Value{{int64(1), "0x" + strings.Repeat("11", 32), addr, roleName, now}}, nil
		case strings.Contains(q, "FROM blk.token"):
			return []string{"id", "symbol", "token_name", "salt", "address", "nb_decimal", "modular_compliance_addr", "created_at"},
				[][]driver.Value{
					{int64(1), "TKZ", "Zero Token", "s1", tokZeroBal.Hex(), int64(18), irAddr.Hex(), now},
					{int64(2), "TKP", "Pos Token", "s2", tokPosBal.Hex(), int64(18), irAddr.Hex(), now},
				}, nil
		case strings.Contains(q, "INSERT INTO blk.eth_transaction"):
			txMu.Lock()
			insertedTxs = append(insertedTxs, fmt.Sprint(args[1].Value))
			txMu.Unlock()
			return []string{"id"}, [][]driver.Value{{int64(1)}}, nil
		case strings.Contains(q, "FROM blk.user_wallet w"):
			return []string{"id", "user_id", "wallet_address", "custody", "label", "is_active", "address"},
				[][]driver.Value{{int64(7), int64(21), newWallet.Hex(), "external", "MetaMask", true, identityAddr.Hex()}}, nil
		default:
			return nil, nil, sql.ErrNoRows
		}
	})

	prevDB := appglobals.DB
	appglobals.DB = stubDB
	t.Cleanup(func() { appglobals.DB = prevDB })

	backend := liveWalletRotationBackend{}

	ready, err := backend.isReady(ctx)
	if err != nil || !ready {
		t.Fatalf("isReady = (%v, %v), want (true, nil)", ready, err)
	}

	hasWallet, err := backend.contains(ctx, oldWallet)
	if err != nil || !hasWallet {
		t.Fatalf("contains = (%v, %v), want (true, nil)", hasWallet, err)
	}

	country, err := backend.investorCountry(ctx, oldWallet)
	if err != nil || country != 250 {
		t.Fatalf("investorCountry = (%d, %v), want (250, nil)", country, err)
	}

	gotID, err := backend.identity(ctx, oldWallet)
	if err != nil || gotID != identityAddr {
		t.Fatalf("identity = (%s, %v), want (%s, nil)", gotID.Hex(), err, identityAddr.Hex())
	}

	hasKYC, err := backend.hasVerifiedKYCClaim(ctx, identityAddr)
	if err != nil || !hasKYC {
		t.Fatalf("hasVerifiedKYCClaim = (%v, %v), want (true, nil)", hasKYC, err)
	}

	if err := backend.registerIdentity(ctx, newWallet, identityAddr, 250); err != nil {
		t.Fatalf("registerIdentity: %v", err)
	}

	tokens, err := backend.listTokens(ctx)
	if err != nil || len(tokens) != 2 {
		t.Fatalf("listTokens = (%d, %v), want 2 tokens", len(tokens), err)
	}

	if err := backend.forcedTransferFullBalance(ctx, tokZeroBal, oldWallet, newWallet); err != nil {
		t.Fatalf("forcedTransferFullBalance(zero): %v", err)
	}
	if err := backend.forcedTransferFullBalance(ctx, tokPosBal, oldWallet, newWallet); err != nil {
		t.Fatalf("forcedTransferFullBalance(positive): %v", err)
	}
	if err := backend.deleteIdentity(ctx, oldWallet); err != nil {
		t.Fatalf("deleteIdentity: %v", err)
	}

	txMu.Lock()
	gotTxs := append([]string(nil), insertedTxs...)
	txMu.Unlock()
	if len(gotTxs) != 3 || gotTxs[0] != "REGISTER_IDENTITY" || gotTxs[1] != txNameRotateWalletForcedTransfer || gotTxs[2] != txNameDeleteIdentity {
		t.Fatalf("unexpected recorded eth transactions: %v", gotTxs)
	}

	svc := NewService()
	status, err := svc.GetCurrentUserWallet(ctx, 21)
	if err != nil {
		t.Fatalf("Service.GetCurrentUserWallet: %v", err)
	}
	if !status.HasWallet || !status.IsVerified || !status.CanPayOnchain {
		t.Fatalf("expected verified external wallet status, got %+v", status)
	}
	if _, err := svc.CreateWalletChallenge(ctx, 0, "bad"); !errors.Is(err, ErrInvalidWalletInput) {
		t.Fatalf("expected ErrInvalidWalletInput from Service.CreateWalletChallenge, got %v", err)
	}
	if _, err := svc.LinkCurrentUserWallet(ctx, 0, server.UserWalletLinkRequest{}); !errors.Is(err, ErrInvalidWalletInput) {
		t.Fatalf("expected ErrInvalidWalletInput from Service.LinkCurrentUserWallet, got %v", err)
	}

	// Verify graceful unbootstrapped behavior when SHARED_IRS is absent from blk.contract_role.
	unbootstrappedDB := openStubDB(t, func(q string, _ []driver.NamedValue) ([]string, [][]driver.Value, error) {
		if strings.Contains(q, "FROM blk.user_wallet w") {
			return []string{"id", "user_id", "wallet_address", "custody", "label", "is_active", "address"},
				[][]driver.Value{{int64(7), int64(21), newWallet.Hex(), "external", "MetaMask", true, nil}}, nil
		}
		return nil, nil, sql.ErrNoRows
	})
	appglobals.DB = unbootstrappedDB

	readyUnbootstrapped, err := backend.isReady(ctx)
	if err != nil || readyUnbootstrapped {
		t.Fatalf("expected isReady=(false, nil) when SHARED_IRS missing, got (%v, %v)", readyUnbootstrapped, err)
	}
	hasKYCUnbootstrapped, err := backend.hasVerifiedKYCClaim(ctx, identityAddr)
	if err != nil || hasKYCUnbootstrapped {
		t.Fatalf("expected hasVerifiedKYCClaim=(false, nil) when CLAIM_ISSUER missing, got (%v, %v)", hasKYCUnbootstrapped, err)
	}
	unbootstrappedStatus, err := svc.GetCurrentUserWallet(ctx, 21)
	if err != nil {
		t.Fatalf("Service.GetCurrentUserWallet(unbootstrapped): %v", err)
	}
	if !unbootstrappedStatus.HasWallet || unbootstrappedStatus.IsVerified || unbootstrappedStatus.CanPayOnchain {
		t.Fatalf("expected unverified external wallet when SHARED_IRS missing, got %+v", unbootstrappedStatus)
	}

	// Verify nil EthClient and contract_role edge cases in liveWalletRotationBackend.
	chainglobals.EthClient = nil
	if readyNil, err := backend.isReady(ctx); err != nil || readyNil {
		t.Fatalf("expected isReady=(false, nil) when EthClient is nil, got (%v, %v)", readyNil, err)
	}
	chainglobals.EthClient = ethCli

	zeroAddrDB := openStubDB(t, func(q string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
		if strings.Contains(q, "FROM blk.contract_role") {
			roleName := fmt.Sprint(args[0].Value)
			val := "0x0000000000000000000000000000000000000000"
			return []string{"id", "tx_hash", "address", "contract_name", "created_at"},
				[][]driver.Value{{int64(1), "0x" + strings.Repeat("11", 32), val, roleName, now}}, nil
		}
		return nil, nil, sql.ErrNoRows
	})
	appglobals.DB = zeroAddrDB
	if readyZero, err := backend.isReady(ctx); err != nil || readyZero {
		t.Fatalf("expected isReady=(false, nil) for zero SHARED_IRS, got (%v, %v)", readyZero, err)
	}
	if hasKYCZero, err := backend.hasVerifiedKYCClaim(ctx, identityAddr); err != nil || hasKYCZero {
		t.Fatalf("expected hasVerifiedKYCClaim=(false, nil) for zero CLAIM_ISSUER, got (%v, %v)", hasKYCZero, err)
	}

	badHexDB := openStubDB(t, func(q string, args []driver.NamedValue) ([]string, [][]driver.Value, error) {
		if strings.Contains(q, "FROM blk.contract_role") {
			roleName := fmt.Sprint(args[0].Value)
			return []string{"id", "tx_hash", "address", "contract_name", "created_at"},
				[][]driver.Value{{int64(1), "0x" + strings.Repeat("11", 32), "not-a-hex-address", roleName, now}}, nil
		}
		return nil, nil, sql.ErrNoRows
	})
	appglobals.DB = badHexDB
	if hasKYCBad, err := backend.hasVerifiedKYCClaim(ctx, identityAddr); err != nil || hasKYCBad {
		t.Fatalf("expected hasVerifiedKYCClaim=(false, nil) for non-hex CLAIM_ISSUER, got (%v, %v)", hasKYCBad, err)
	}

	dbErr := errors.New("database unreachable")
	errDB := openStubDB(t, func(string, []driver.NamedValue) ([]string, [][]driver.Value, error) {
		return nil, nil, dbErr
	})
	appglobals.DB = errDB
	if _, err := backend.isReady(ctx); !errors.Is(err, dbErr) {
		t.Fatalf("expected dbErr from isReady, got %v", err)
	}
	if _, err := backend.contains(ctx, oldWallet); !errors.Is(err, dbErr) {
		t.Fatalf("expected dbErr from contains, got %v", err)
	}
	if _, err := backend.investorCountry(ctx, oldWallet); !errors.Is(err, dbErr) {
		t.Fatalf("expected dbErr from investorCountry, got %v", err)
	}
	if _, err := backend.identity(ctx, oldWallet); !errors.Is(err, dbErr) {
		t.Fatalf("expected dbErr from identity, got %v", err)
	}
	if _, err := backend.hasVerifiedKYCClaim(ctx, identityAddr); !errors.Is(err, dbErr) {
		t.Fatalf("expected dbErr from hasVerifiedKYCClaim, got %v", err)
	}
	if _, err := checkWalletVerifiedGraceful(ctx, newWallet.Hex()); !errors.Is(err, dbErr) {
		t.Fatalf("expected dbErr from checkWalletVerifiedGraceful, got %v", err)
	}
	if err := backend.deleteIdentity(ctx, oldWallet); !errors.Is(err, dbErr) {
		t.Fatalf("expected dbErr from deleteIdentity, got %v", err)
	}
}
