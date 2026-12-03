package utils

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"testing"

	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
	"github.com/shopspring/decimal"
)

func TestFiatDecimalToStablecoinUnits(t *testing.T) {
	maxUint128 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1))
	maxUint128Fiat := decimal.NewFromBigInt(maxUint128, -StablecoinDecimals)
	overflowUint128Fiat := decimal.NewFromBigInt(new(big.Int).Add(maxUint128, big.NewInt(1)), -StablecoinDecimals)

	t.Run("scales valid fiat amounts without precision loss", func(t *testing.T) {
		cases := []struct {
			name string
			in   decimal.Decimal
			want string
		}{
			{name: "zero", in: decimal.Zero, want: "0"},
			{name: "two thousand forty euros", in: decimal.RequireFromString("2040.00"), want: "2040000000"},
			{name: "one cent", in: decimal.RequireFromString("0.01"), want: "10000"},
			{name: "six fractional digits", in: decimal.RequireFromString("123.456789"), want: "123456789"},
			{name: "single base unit", in: decimal.RequireFromString("0.000001"), want: "1"},
			{name: "uint128 upper bound", in: maxUint128Fiat, want: maxUint128.String()},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := FiatDecimalToStablecoinUnits(tc.in)
				if err != nil {
					t.Fatalf("FiatDecimalToStablecoinUnits(%s): unexpected error: %v", tc.in, err)
				}
				if got.String() != tc.want {
					t.Fatalf("FiatDecimalToStablecoinUnits(%s) = %s, want %s", tc.in, got, tc.want)
				}
			})
		}
	})

	t.Run("rejects negative, sub-unit fractional, and uint128-overflowing amounts", func(t *testing.T) {
		cases := []struct {
			name string
			in   decimal.Decimal
		}{
			{name: "negative cent", in: decimal.RequireFromString("-0.01")},
			{name: "negative integer", in: decimal.RequireFromString("-100")},
			{name: "seven decimal places", in: decimal.RequireFromString("1.0000001")},
			{name: "eight decimal places", in: decimal.RequireFromString("2040.12345678")},
			{name: "above uint128 max", in: overflowUint128Fiat},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := FiatDecimalToStablecoinUnits(tc.in)
				if !errors.Is(err, ErrInvalidMonetaryAmount) {
					t.Fatalf("expected ErrInvalidMonetaryAmount for %s, got (%v, %v)", tc.in, got, err)
				}
			})
		}
	})
}

func TestParseFiatStringToStablecoinUnits(t *testing.T) {
	got, err := ParseFiatStringToStablecoinUnits(" 2040.00 ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.String() != "2040000000" {
		t.Fatalf("got %s, want 2040000000", got)
	}

	for _, bad := range []string{"", "   ", "not-a-number", "10.1234567", "-1"} {
		if _, err := ParseFiatStringToStablecoinUnits(bad); !errors.Is(err, ErrInvalidMonetaryAmount) {
			t.Fatalf("ParseFiatStringToStablecoinUnits(%q): expected ErrInvalidMonetaryAmount, got %v", bad, err)
		}
	}
}

func TestOrderKeyFromReferenceAndHex(t *testing.T) {
	ref := "ISS-20260416-7K9P2M"
	key, err := OrderKeyFromReference("  " + ref + "  ")
	if err != nil {
		t.Fatalf("OrderKeyFromReference: %v", err)
	}

	want := crypto.Keccak256Hash([]byte(ref))
	if key != [32]byte(want) {
		t.Fatalf("OrderKeyFromReference = %x, want %x", key, want)
	}

	keyHex, err := OrderKeyHex(ref)
	if err != nil {
		t.Fatalf("OrderKeyHex: %v", err)
	}
	if keyHex != want.Hex() {
		t.Fatalf("OrderKeyHex = %s, want %s", keyHex, want.Hex())
	}

	for _, empty := range []string{"", "   "} {
		if _, err := OrderKeyFromReference(empty); err == nil {
			t.Fatalf("OrderKeyFromReference(%q): expected error", empty)
		}
		if _, err := OrderKeyHex(empty); err == nil {
			t.Fatalf("OrderKeyHex(%q): expected error", empty)
		}
	}
}

func TestOperatorPrivateKey(t *testing.T) {
	genKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	rawHex := hex.EncodeToString(crypto.FromECDSA(genKey))

	t.Run("parses raw and 0x-prefixed hex keys", func(t *testing.T) {
		for _, val := range []string{rawHex, "0x" + rawHex, "  0X" + rawHex + "  "} {
			t.Setenv("PRIVATE_KEY", val)
			loaded, err := OperatorPrivateKey()
			if err != nil {
				t.Fatalf("OperatorPrivateKey(%q): %v", val, err)
			}
			if crypto.PubkeyToAddress(loaded.PublicKey) != crypto.PubkeyToAddress(genKey.PublicKey) {
				t.Fatal("loaded key address mismatch")
			}
		}
	})

	t.Run("rejects missing or malformed keys", func(t *testing.T) {
		for _, bad := range []string{"", "   ", "0x", "not-hex"} {
			t.Setenv("PRIVATE_KEY", bad)
			if _, err := OperatorPrivateKey(); err == nil {
				t.Fatalf("OperatorPrivateKey(%q): expected error", bad)
			}
		}
	})
}

func TestComputeAndSignOrderQuoteDigest(t *testing.T) {
	operatorKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	operatorAddr := crypto.PubkeyToAddress(operatorKey.PublicKey)

	chainID := big.NewInt(84532)
	escrowAddr := common.HexToAddress("0x1111111111111111111111111111111111111111")
	orderKey, err := OrderKeyFromReference("ISS-20260416-ABCDEF")
	if err != nil {
		t.Fatalf("OrderKeyFromReference: %v", err)
	}

	quote := contracts.TookenDvPEscrowOrderQuote{
		OrderKey:        orderKey,
		Payer:           common.HexToAddress("0x2222222222222222222222222222222222222222"),
		SecurityToken:   common.HexToAddress("0x3333333333333333333333333333333333333333"),
		PaymentToken:    common.HexToAddress("0x4444444444444444444444444444444444444444"),
		PayoutWallet:    common.HexToAddress("0x5555555555555555555555555555555555555555"),
		SharesAmount:    new(big.Int).Mul(big.NewInt(20), new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)),
		GrossAmount:     big.NewInt(2_000_000_000),
		FeeAmount:       big.NewInt(40_000_000),
		DepositDeadline: big.NewInt(1_900_000_000),
	}

	digest, err := ComputeOrderQuoteDigest(chainID, escrowAddr, quote)
	if err != nil {
		t.Fatalf("ComputeOrderQuoteDigest: %v", err)
	}

	// Cross-verify against go-ethereum's standard EIP-712 TypedData encoder.
	typedData := apitypes.TypedData{
		Types: apitypes.Types{
			"EIP712Domain": {
				{Name: "name", Type: "string"},
				{Name: "version", Type: "string"},
				{Name: "chainId", Type: "uint256"},
				{Name: "verifyingContract", Type: "address"},
			},
			"OrderQuote": {
				{Name: "orderKey", Type: "bytes32"},
				{Name: "payer", Type: "address"},
				{Name: "securityToken", Type: "address"},
				{Name: "paymentToken", Type: "address"},
				{Name: "payoutWallet", Type: "address"},
				{Name: "sharesAmount", Type: "uint256"},
				{Name: "grossAmount", Type: "uint128"},
				{Name: "feeAmount", Type: "uint128"},
				{Name: "depositDeadline", Type: "uint48"},
			},
		},
		PrimaryType: "OrderQuote",
		Domain: apitypes.TypedDataDomain{
			Name:              "TookenDvPEscrow",
			Version:           "1",
			ChainId:           (*math.HexOrDecimal256)(chainID),
			VerifyingContract: escrowAddr.Hex(),
		},
		Message: apitypes.TypedDataMessage{
			"orderKey":        common.Hash(quote.OrderKey).Hex(),
			"payer":           quote.Payer.Hex(),
			"securityToken":   quote.SecurityToken.Hex(),
			"paymentToken":    quote.PaymentToken.Hex(),
			"payoutWallet":    quote.PayoutWallet.Hex(),
			"sharesAmount":    quote.SharesAmount.String(),
			"grossAmount":     quote.GrossAmount.String(),
			"feeAmount":       quote.FeeAmount.String(),
			"depositDeadline": quote.DepositDeadline.String(),
		},
	}
	wantDigest, _, err := apitypes.TypedDataAndHash(typedData)
	if err != nil {
		t.Fatalf("TypedDataAndHash: %v", err)
	}
	if common.Hash(digest) != common.BytesToHash(wantDigest) {
		t.Fatalf("digest mismatch: got %x, want %x", digest, wantDigest)
	}

	sig, err := SignOrderQuoteDigest(digest, operatorKey)
	if err != nil {
		t.Fatalf("SignOrderQuoteDigest: %v", err)
	}
	if len(sig) != 65 || (sig[64] != 27 && sig[64] != 28) {
		t.Fatalf("unexpected signature shape len=%d v=%d", len(sig), sig[64])
	}

	recovered, err := VerifyReceiveWithAuthorizationSignature(digest, "0x"+hex.EncodeToString(sig), operatorAddr)
	if err != nil {
		t.Fatalf("VerifyReceiveWithAuthorizationSignature on quote signature: %v", err)
	}
	if hex.EncodeToString(recovered) != hex.EncodeToString(sig) {
		t.Fatal("normalized quote signature mismatch")
	}

	if _, err := SignOrderQuoteDigest(digest, nil); err == nil {
		t.Fatal("SignOrderQuoteDigest(nil) must fail")
	}

	t.Run("rejects invalid chain ID, zero escrow, and out-of-range fields", func(t *testing.T) {
		overflow256 := new(big.Int).Lsh(big.NewInt(1), 256)
		overflow128 := new(big.Int).Lsh(big.NewInt(1), 128)
		overflow48 := new(big.Int).Lsh(big.NewInt(1), 48)

		if _, err := ComputeOrderQuoteDigest(nil, escrowAddr, quote); err == nil {
			t.Fatal("nil chainID must fail")
		}
		if _, err := ComputeOrderQuoteDigest(big.NewInt(0), escrowAddr, quote); err == nil {
			t.Fatal("zero chainID must fail")
		}
		if _, err := ComputeOrderQuoteDigest(overflow256, escrowAddr, quote); err == nil {
			t.Fatal("uint256-overflow chainID must fail")
		}
		if _, err := ComputeOrderQuoteDigest(chainID, common.Address{}, quote); err == nil {
			t.Fatal("zero escrow address must fail")
		}

		badNil := quote
		badNil.SharesAmount = nil
		if _, err := ComputeOrderQuoteDigest(chainID, escrowAddr, badNil); err == nil {
			t.Fatal("nil SharesAmount must fail")
		}

		badNeg := quote
		badNeg.GrossAmount = big.NewInt(-1)
		if _, err := ComputeOrderQuoteDigest(chainID, escrowAddr, badNeg); err == nil {
			t.Fatal("negative GrossAmount must fail")
		}

		badGross := quote
		badGross.GrossAmount = overflow128
		if _, err := ComputeOrderQuoteDigest(chainID, escrowAddr, badGross); err == nil {
			t.Fatal("uint128-overflow GrossAmount must fail")
		}

		badFee := quote
		badFee.FeeAmount = overflow128
		if _, err := ComputeOrderQuoteDigest(chainID, escrowAddr, badFee); err == nil {
			t.Fatal("uint128-overflow FeeAmount must fail")
		}

		badDeadline := quote
		badDeadline.DepositDeadline = overflow48
		if _, err := ComputeOrderQuoteDigest(chainID, escrowAddr, badDeadline); err == nil {
			t.Fatal("uint48-overflow DepositDeadline must fail")
		}
	})
}

func TestComputeAndVerifyReceiveWithAuthorization(t *testing.T) {
	// Verify the EIP-3009 typehash matches Circle / MockEIP3009Stablecoin constant.
	const wantTypeHash = "0xd099cc98ef71107a616c4f0f941f04c322d8e254fe26b3c6668db87aae413de8"
	if receiveWithAuthorizationTypeHash.Hex() != wantTypeHash {
		t.Fatalf("receiveWithAuthorizationTypeHash = %s, want %s", receiveWithAuthorizationTypeHash.Hex(), wantTypeHash)
	}

	payerKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	payerAddr := crypto.PubkeyToAddress(payerKey.PublicKey)

	otherKey, err := crypto.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	otherAddr := crypto.PubkeyToAddress(otherKey.PublicKey)

	chainID := big.NewInt(31337)
	tokenAddr := common.HexToAddress("0x6666666666666666666666666666666666666666")
	escrowAddr := common.HexToAddress("0x7777777777777777777777777777777777777777")
	nonce, err := OrderKeyFromReference("ISS-20260416-XYZ987")
	if err != nil {
		t.Fatalf("OrderKeyFromReference: %v", err)
	}

	value := big.NewInt(2_040_000_000)
	validAfter := big.NewInt(0)
	validBefore := big.NewInt(1_900_000_500)

	digest, err := ComputeReceiveWithAuthorizationDigest(
		chainID,
		tokenAddr,
		"Euro Coin",
		"2",
		payerAddr,
		escrowAddr,
		value,
		validAfter,
		validBefore,
		nonce,
	)
	if err != nil {
		t.Fatalf("ComputeReceiveWithAuthorizationDigest: %v", err)
	}

	// Cross-verify against go-ethereum's standard EIP-712 TypedData encoder.
	typedData := apitypes.TypedData{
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
			Name:              "Euro Coin",
			Version:           "2",
			ChainId:           (*math.HexOrDecimal256)(chainID),
			VerifyingContract: tokenAddr.Hex(),
		},
		Message: apitypes.TypedDataMessage{
			"from":        payerAddr.Hex(),
			"to":          escrowAddr.Hex(),
			"value":       value.String(),
			"validAfter":  validAfter.String(),
			"validBefore": validBefore.String(),
			"nonce":       common.Hash(nonce).Hex(),
		},
	}
	wantDigest, _, err := apitypes.TypedDataAndHash(typedData)
	if err != nil {
		t.Fatalf("TypedDataAndHash: %v", err)
	}
	if common.Hash(digest) != common.BytesToHash(wantDigest) {
		t.Fatalf("digest mismatch: got %x, want %x", digest, wantDigest)
	}

	rawSig, err := crypto.Sign(digest[:], payerKey)
	if err != nil {
		t.Fatalf("crypto.Sign: %v", err)
	}
	origRecID := rawSig[64] // 0 or 1

	t.Run("accepts both raw recovery ID (0/1) and Ethereum v (27/28)", func(t *testing.T) {
		sigRawV := append([]byte(nil), rawSig...)
		sigRawV[64] = origRecID // 0 or 1

		sigEthV := append([]byte(nil), rawSig...)
		sigEthV[64] = origRecID + 27 // 27 or 28

		for _, candidate := range [][]byte{sigRawV, sigEthV} {
			got, err := VerifyReceiveWithAuthorizationSignature(
				digest,
				"0x"+strings.ToUpper(hex.EncodeToString(candidate)),
				payerAddr,
			)
			if err != nil {
				t.Fatalf("VerifyReceiveWithAuthorizationSignature(v=%d): %v", candidate[64], err)
			}
			if got[64] != origRecID+27 {
				t.Fatalf("normalized v = %d, want %d", got[64], origRecID+27)
			}
		}

		// Also verify the complementary v parity normalizes cleanly via NormalizeECDSASignature.
		otherParity := byte(1 - origRecID)
		otherCandidate := append([]byte(nil), rawSig...)
		otherCandidate[64] = otherParity
		normOther, err := NormalizeECDSASignature("0x" + hex.EncodeToString(otherCandidate))
		if err != nil {
			t.Fatalf("NormalizeECDSASignature(v=%d): %v", otherParity, err)
		}
		if normOther[64] != otherParity+27 {
			t.Fatalf("normalized v = %d, want %d", normOther[64], otherParity+27)
		}
	})

	t.Run("rejects wrong signer and tampered value, deadline, nonce, or recipient", func(t *testing.T) {
		validSigHex := "0x" + hex.EncodeToString(rawSig)

		if _, err := VerifyReceiveWithAuthorizationSignature(digest, validSigHex, otherAddr); err == nil {
			t.Fatal("wrong expected signer must be rejected")
		}
		if _, err := VerifyReceiveWithAuthorizationSignature(digest, validSigHex, common.Address{}); err == nil {
			t.Fatal("zero expected signer must be rejected")
		}

		tamperedValueDigest, _ := ComputeReceiveWithAuthorizationDigest(
			chainID, tokenAddr, "Euro Coin", "2", payerAddr, escrowAddr,
			big.NewInt(2_040_000_001), validAfter, validBefore, nonce,
		)
		if _, err := VerifyReceiveWithAuthorizationSignature(tamperedValueDigest, validSigHex, payerAddr); err == nil {
			t.Fatal("tampered value must fail signature verification")
		}

		tamperedDeadlineDigest, _ := ComputeReceiveWithAuthorizationDigest(
			chainID, tokenAddr, "Euro Coin", "2", payerAddr, escrowAddr,
			value, validAfter, big.NewInt(1_900_000_501), nonce,
		)
		if _, err := VerifyReceiveWithAuthorizationSignature(tamperedDeadlineDigest, validSigHex, payerAddr); err == nil {
			t.Fatal("tampered validBefore must fail signature verification")
		}

		var tamperedNonce [32]byte = nonce
		tamperedNonce[31] ^= 0xff
		tamperedNonceDigest, _ := ComputeReceiveWithAuthorizationDigest(
			chainID, tokenAddr, "Euro Coin", "2", payerAddr, escrowAddr,
			value, validAfter, validBefore, tamperedNonce,
		)
		if _, err := VerifyReceiveWithAuthorizationSignature(tamperedNonceDigest, validSigHex, payerAddr); err == nil {
			t.Fatal("tampered nonce must fail signature verification")
		}

		tamperedToDigest, _ := ComputeReceiveWithAuthorizationDigest(
			chainID, tokenAddr, "Euro Coin", "2", payerAddr, otherAddr,
			value, validAfter, validBefore, nonce,
		)
		if _, err := VerifyReceiveWithAuthorizationSignature(tamperedToDigest, validSigHex, payerAddr); err == nil {
			t.Fatal("tampered recipient must fail signature verification")
		}
	})

	t.Run("rejects malformed signatures and invalid digest arguments", func(t *testing.T) {
		badV := append([]byte(nil), rawSig...)
		badV[64] = 29
		var zeroSig [65]byte
		zeroSig[64] = 27

		badSigs := []string{
			"",
			hex.EncodeToString(rawSig), // missing 0x prefix
			"0x1234",                   // wrong length
			"0x" + strings.Repeat("zz", 65),
			"0x" + hex.EncodeToString(badV),
			"0x" + hex.EncodeToString(zeroSig[:]),
		}
		for _, bad := range badSigs {
			if _, err := VerifyReceiveWithAuthorizationSignature(digest, bad, payerAddr); err == nil {
				t.Fatalf("expected error for malformed signature %q", bad)
			}
		}

		if _, err := ComputeReceiveWithAuthorizationDigest(nil, tokenAddr, "Euro Coin", "2", payerAddr, escrowAddr, value, validAfter, validBefore, nonce); err == nil {
			t.Fatal("nil chainID must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, common.Address{}, "Euro Coin", "2", payerAddr, escrowAddr, value, validAfter, validBefore, nonce); err == nil {
			t.Fatal("zero tokenAddr must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, tokenAddr, "", "2", payerAddr, escrowAddr, value, validAfter, validBefore, nonce); err == nil {
			t.Fatal("empty tokenName must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, tokenAddr, "Euro Coin", "", payerAddr, escrowAddr, value, validAfter, validBefore, nonce); err == nil {
			t.Fatal("empty tokenVersion must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, tokenAddr, "Euro Coin", "2", common.Address{}, escrowAddr, value, validAfter, validBefore, nonce); err == nil {
			t.Fatal("zero from must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, tokenAddr, "Euro Coin", "2", payerAddr, common.Address{}, value, validAfter, validBefore, nonce); err == nil {
			t.Fatal("zero to must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, tokenAddr, "Euro Coin", "2", payerAddr, escrowAddr, nil, validAfter, validBefore, nonce); err == nil {
			t.Fatal("nil value must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, tokenAddr, "Euro Coin", "2", payerAddr, escrowAddr, value, big.NewInt(-1), validBefore, nonce); err == nil {
			t.Fatal("negative validAfter must fail")
		}
		if _, err := ComputeReceiveWithAuthorizationDigest(chainID, tokenAddr, "Euro Coin", "2", payerAddr, escrowAddr, value, validAfter, nil, nonce); err == nil {
			t.Fatal("nil validBefore must fail")
		}
	})
}
