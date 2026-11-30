//go:build integration

package mocks

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
)

const orderPaymentUnits = 2_040_000_000 // 2,040.00 EURC/USDC at 6 decimals

type receiveAuth struct {
	From, To                       common.Address
	Value, ValidAfter, ValidBefore *big.Int
	Nonce                          [32]byte
}

type tokenScene struct {
	ctx         context.Context
	client      *ethclient.Client
	relayerOpts *bind.TransactOpts
	relayerAddr common.Address
	token       *MockEIP3009Stablecoin
	address     common.Address
	chainID     *big.Int
}

func newTokenScene(t *testing.T, name string) tokenScene {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	client := testenv.DialNode(ctx, t)

	chainID, err := client.ChainID(ctx)
	if err != nil {
		t.Fatalf("ChainID: %v", err)
	}

	relayerKey, err := crypto.HexToECDSA(testenv.HardhatAccount0Key)
	if err != nil {
		t.Fatalf("parse Hardhat account #0 key: %v", err)
	}
	relayerAddr := crypto.PubkeyToAddress(relayerKey.PublicKey)

	relayerOpts, err := bind.NewKeyedTransactorWithChainID(relayerKey, chainID)
	if err != nil {
		t.Fatalf("NewKeyedTransactorWithChainID: %v", err)
	}
	relayerOpts.Context = ctx

	addr, tx, token, err := DeployMockEIP3009Stablecoin(relayerOpts, client, name, name, 6)
	if err != nil {
		t.Fatalf("DeployMockEIP3009Stablecoin(%s): %v", name, err)
	}
	if _, err := bind.WaitDeployed(ctx, client, tx); err != nil {
		t.Fatalf("WaitDeployed(%s): %v", name, err)
	}

	return tokenScene{
		ctx:         ctx,
		client:      client,
		relayerOpts: relayerOpts,
		relayerAddr: relayerAddr,
		token:       token,
		address:     addr,
		chainID:     chainID,
	}
}

func (s tokenScene) latestTimestamp(t *testing.T) uint64 {
	t.Helper()
	hdr, err := s.client.HeaderByNumber(s.ctx, nil)
	if err != nil {
		t.Fatalf("HeaderByNumber: %v", err)
	}
	return hdr.Time
}

func (s tokenScene) mustTokenBalance(t *testing.T, addr common.Address) *big.Int {
	t.Helper()
	bal, err := s.token.BalanceOf(nil, addr)
	if err != nil {
		t.Fatalf("BalanceOf(%s): %v", addr.Hex(), err)
	}
	return bal
}

func (s tokenScene) mustETHBalance(t *testing.T, addr common.Address) *big.Int {
	t.Helper()
	bal, err := s.client.BalanceAt(s.ctx, addr, nil)
	if err != nil {
		t.Fatalf("BalanceAt(%s): %v", addr.Hex(), err)
	}
	return bal
}

func (s tokenScene) mintInvestor(t *testing.T, amount int64) (*ecdsa.PrivateKey, common.Address) {
	t.Helper()
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	addr := crypto.PubkeyToAddress(key.PublicKey)

	tx, err := s.token.Mint(s.relayerOpts, addr, big.NewInt(amount))
	if _, err := sendAndWaitReceipt(s.ctx, s.client, tx, err); err != nil {
		t.Fatalf("Mint(%s, %d): %v", addr.Hex(), amount, err)
	}
	return key, addr
}

func buildTypedData(domainName string, chainID *big.Int, token common.Address, a receiveAuth) apitypes.TypedData {
	return apitypes.TypedData{
		Types: apitypes.Types{
			"EIP712Domain": {
				{Name: "name", Type: "string"},
				{Name: "version", Type: "string"},
				{Name: "chainId", Type: "uint256"},
				{Name: "verifyingContract", Type: "address"},
			},
			"ReceiveWithAuthorization": {
				{Name: "from", Type: "address"},
				{Name: "to", Type: "address"},
				{Name: "value", Type: "uint256"},
				{Name: "validAfter", Type: "uint256"},
				{Name: "validBefore", Type: "uint256"},
				{Name: "nonce", Type: "bytes32"},
			},
		},
		PrimaryType: "ReceiveWithAuthorization",
		Domain: apitypes.TypedDataDomain{
			Name:              domainName,
			Version:           "2",
			ChainId:           (*math.HexOrDecimal256)(chainID),
			VerifyingContract: token.Hex(),
		},
		Message: apitypes.TypedDataMessage{
			"from":        a.From.Hex(),
			"to":          a.To.Hex(),
			"value":       (*math.HexOrDecimal256)(a.Value),
			"validAfter":  (*math.HexOrDecimal256)(a.ValidAfter),
			"validBefore": (*math.HexOrDecimal256)(a.ValidBefore),
			"nonce":       hexutil.Encode(a.Nonce[:]),
		},
	}
}

func signReceive(t *testing.T, key *ecdsa.PrivateKey, domainName string, chainID *big.Int, token common.Address, a receiveAuth) []byte {
	t.Helper()

	td := buildTypedData(domainName, chainID, token, a)
	digest, _, err := apitypes.TypedDataAndHash(td)
	if err != nil {
		t.Fatalf("TypedDataAndHash: %v", err)
	}

	sig, err := crypto.Sign(digest, key)
	if err != nil {
		t.Fatalf("crypto.Sign: %v", err)
	}
	// go-ethereum produces V in {0, 1}; EIP-712 / ECDSA on-chain expects {27, 28}.
	sig[64] += 27
	return sig
}

func splitVRS(t *testing.T, sig []byte) (v uint8, r, s [32]byte) {
	t.Helper()
	if len(sig) != 65 {
		t.Fatalf("expected 65-byte signature, got %d", len(sig))
	}
	copy(r[:], sig[0:32])
	copy(s[:], sig[32:64])
	v = sig[64]
	return v, r, s
}

func sendAndWaitReceipt(ctx context.Context, client bind.DeployBackend, tx *types.Transaction, sendErr error) (*types.Receipt, error) {
	if sendErr != nil {
		return nil, sendErr
	}
	rcpt, err := bind.WaitMined(ctx, client, tx)
	if err != nil {
		return nil, err
	}
	if rcpt.Status != types.ReceiptStatusSuccessful {
		return rcpt, fmt.Errorf("transaction %s reverted", tx.Hash().Hex())
	}
	return rcpt, nil
}

func expectRevert(t *testing.T, err error, reason string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected transaction to revert with %q, but it succeeded", reason)
	}
	if reason != "" && !strings.Contains(err.Error(), reason) {
		t.Fatalf("expected revert reason containing %q, got: %v", reason, err)
	}
}

func assertBigEqual(t *testing.T, label string, got, want *big.Int) {
	t.Helper()
	if got.Cmp(want) != 0 {
		t.Fatalf("%s: got %s, want %s", label, got.String(), want.String())
	}
}

func TestMockEIP3009Stablecoin(t *testing.T) {
	t.Run("metadata_and_domain_separator", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")

		name, err := sc.token.Name(nil)
		if err != nil {
			t.Fatalf("Name: %v", err)
		}
		if name != "EURC" {
			t.Fatalf("Name = %q, want EURC", name)
		}

		symbol, err := sc.token.Symbol(nil)
		if err != nil {
			t.Fatalf("Symbol: %v", err)
		}
		if symbol != "EURC" {
			t.Fatalf("Symbol = %q, want EURC", symbol)
		}

		decimals, err := sc.token.Decimals(nil)
		if err != nil {
			t.Fatalf("Decimals: %v", err)
		}
		if decimals != 6 {
			t.Fatalf("Decimals = %d, want 6", decimals)
		}

		onChainSep, err := sc.token.DOMAINSEPARATOR(nil)
		if err != nil {
			t.Fatalf("DOMAIN_SEPARATOR: %v", err)
		}

		td := buildTypedData("EURC", sc.chainID, sc.address, receiveAuth{
			Value:       big.NewInt(0),
			ValidAfter:  big.NewInt(0),
			ValidBefore: big.NewInt(0),
		})
		wantSep, err := td.HashStruct("EIP712Domain", td.Domain.Map())
		if err != nil {
			t.Fatalf("HashStruct(EIP712Domain): %v", err)
		}
		if common.BytesToHash(onChainSep[:]) != common.BytesToHash(wantSep) {
			t.Fatalf("DOMAIN_SEPARATOR = %x, want %x", onChainSep, wantSep)
		}
	})

	t.Run("vrs_overload_nominal_and_replay_rejected", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("ISS-20261121-7KQ4TX")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)
		v, r, s := splitVRS(t, sig)

		tx, err := sc.token.ReceiveWithAuthorization0(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			v, r, s,
		)
		rcpt, err := sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		if err != nil {
			t.Fatalf("ReceiveWithAuthorization0: %v", err)
		}

		assertBigEqual(t, "Alice EURC balance", sc.mustTokenBalance(t, aliceAddr), big.NewInt(0))
		assertBigEqual(t, "relayer EURC balance", sc.mustTokenBalance(t, sc.relayerAddr), big.NewInt(orderPaymentUnits))

		used, err := sc.token.AuthorizationState(nil, aliceAddr, nonce)
		if err != nil {
			t.Fatalf("AuthorizationState: %v", err)
		}
		if !used {
			t.Fatalf("expected authorizationState to be true")
		}

		var foundEvent bool
		for _, lg := range rcpt.Logs {
			ev, parseErr := sc.token.ParseAuthorizationUsed(*lg)
			if parseErr == nil {
				if ev.Authorizer == aliceAddr && ev.Nonce == nonce {
					foundEvent = true
					break
				}
			}
		}
		if !foundEvent {
			t.Fatalf("expected AuthorizationUsed(%s, %x) event in receipt", aliceAddr.Hex(), nonce)
		}

		assertBigEqual(t, "Alice ETH balance", sc.mustETHBalance(t, aliceAddr), big.NewInt(0))

		// Exact replay in the same scene must revert and leave balances untouched.
		replayTx, replayErr := sc.token.ReceiveWithAuthorization0(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			v, r, s,
		)
		_, replayErr = sendAndWaitReceipt(sc.ctx, sc.client, replayTx, replayErr)
		expectRevert(t, replayErr, "FiatTokenV2: authorization is used or canceled")

		assertBigEqual(t, "Alice EURC after replay", sc.mustTokenBalance(t, aliceAddr), big.NewInt(0))
		assertBigEqual(t, "relayer EURC after replay", sc.mustTokenBalance(t, sc.relayerAddr), big.NewInt(orderPaymentUnits))
	})

	t.Run("bytes_overload_nominal", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("ISS-20261121-9BM2PL")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		rcpt, err := sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		if err != nil {
			t.Fatalf("ReceiveWithAuthorization(bytes): %v", err)
		}

		assertBigEqual(t, "Alice EURC balance", sc.mustTokenBalance(t, aliceAddr), big.NewInt(0))
		assertBigEqual(t, "relayer EURC balance", sc.mustTokenBalance(t, sc.relayerAddr), big.NewInt(orderPaymentUnits))

		used, err := sc.token.AuthorizationState(nil, aliceAddr, nonce)
		if err != nil {
			t.Fatalf("AuthorizationState: %v", err)
		}
		if !used {
			t.Fatalf("expected authorizationState to be true")
		}

		var foundEvent bool
		for _, lg := range rcpt.Logs {
			if ev, parseErr := sc.token.ParseAuthorizationUsed(*lg); parseErr == nil && ev.Authorizer == aliceAddr && ev.Nonce == nonce {
				foundEvent = true
				break
			}
		}
		if !foundEvent {
			t.Fatalf("expected AuthorizationUsed event")
		}

		assertBigEqual(t, "Alice ETH balance", sc.mustETHBalance(t, aliceAddr), big.NewInt(0))
	})

	t.Run("wrong_payee_reverts", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		bobKey, _ := crypto.GenerateKey()
		bobAddr := crypto.PubkeyToAddress(bobKey.PublicKey)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("wrong-payee")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          bobAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: caller must be the payee")
	})

	t.Run("expired_authorization_reverts", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("expired")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: authorization is expired")
	})

	t.Run("future_valid_after_reverts", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("not-yet-valid")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  new(big.Int).SetUint64(now + 3600),
			ValidBefore: new(big.Int).SetUint64(now + 7200),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: authorization is not yet valid")
	})

	t.Run("tampered_value_reverts", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("tampered-value")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			big.NewInt(orderPaymentUnits+1),
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: invalid signature")
	})

	t.Run("wrong_signer_reverts", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		_, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		bobKey, _ := crypto.GenerateKey()
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("wrong-signer")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		sig := signReceive(t, bobKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: invalid signature")
	})

	t.Run("wrong_domain_token_reverts", func(t *testing.T) {
		eurc := newTokenScene(t, "EURC")
		usdc := newTokenScene(t, "USDC")
		aliceKey, aliceAddr := eurc.mintInvestor(t, orderPaymentUnits)
		now := eurc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("wrong-domain")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          eurc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		// Signed for the USDC token's EIP-712 domain, submitted to EURC.
		sig := signReceive(t, aliceKey, "USDC", usdc.chainID, usdc.address, auth)

		tx, err := eurc.token.ReceiveWithAuthorization(
			eurc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(eurc.ctx, eurc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: invalid signature")
	})

	t.Run("wrong_chain_id_reverts", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("wrong-chain-id")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		// Signed for Base Mainnet (8453) instead of local Hardhat (31337).
		sig := signReceive(t, aliceKey, "EURC", big.NewInt(8453), sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: invalid signature")
	})

	t.Run("insufficient_balance_reverts_and_keeps_nonce_unused", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("insufficient-balance")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits + 1),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig,
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		if err == nil {
			t.Fatalf("expected transaction to revert on insufficient balance, but it succeeded")
		}
		// OpenZeppelin ERC-20 5.x reverts with custom error ERC20InsufficientBalance (selector 0xe450d38c).
		if !strings.Contains(err.Error(), "ERC20InsufficientBalance") && !strings.Contains(strings.ToLower(err.Error()), "e450d38c") {
			t.Fatalf("expected ERC20InsufficientBalance revert, got: %v", err)
		}

		used, err := sc.token.AuthorizationState(nil, aliceAddr, nonce)
		if err != nil {
			t.Fatalf("AuthorizationState: %v", err)
		}
		if used {
			t.Fatalf("expected nonce to remain unused after balance revert")
		}

		assertBigEqual(t, "Alice EURC balance", sc.mustTokenBalance(t, aliceAddr), big.NewInt(orderPaymentUnits))
		assertBigEqual(t, "relayer EURC balance", sc.mustTokenBalance(t, sc.relayerAddr), big.NewInt(0))
	})

	t.Run("malformed_64_byte_signature_reverts", func(t *testing.T) {
		sc := newTokenScene(t, "EURC")
		aliceKey, aliceAddr := sc.mintInvestor(t, orderPaymentUnits)
		now := sc.latestTimestamp(t)

		var nonce [32]byte
		copy(nonce[:], crypto.Keccak256([]byte("short-signature")))

		auth := receiveAuth{
			From:        aliceAddr,
			To:          sc.relayerAddr,
			Value:       big.NewInt(orderPaymentUnits),
			ValidAfter:  big.NewInt(0),
			ValidBefore: new(big.Int).SetUint64(now + 900),
			Nonce:       nonce,
		}
		sig := signReceive(t, aliceKey, "EURC", sc.chainID, sc.address, auth)

		tx, err := sc.token.ReceiveWithAuthorization(
			sc.relayerOpts,
			auth.From,
			auth.To,
			auth.Value,
			auth.ValidAfter,
			auth.ValidBefore,
			auth.Nonce,
			sig[:64],
		)
		_, err = sendAndWaitReceipt(sc.ctx, sc.client, tx, err)
		expectRevert(t, err, "FiatTokenV2: invalid signature")
	})
}
