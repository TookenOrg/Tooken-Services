package utils

import (
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"os"
	"strings"

	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shopspring/decimal"
)

// StablecoinDecimals is the fixed base-unit scale of EURC and USDC.
const StablecoinDecimals = 6

const (
	dvpEscrowDomainName    = "TookenDvPEscrow"
	dvpEscrowDomainVersion = "1"
)

// ErrInvalidMonetaryAmount marks a fiat or token amount that is negative,
// malformed, carries fractional precision beyond StablecoinDecimals, or
// overflows the uint128 bound of TookenDvPEscrow.OrderQuote.
var ErrInvalidMonetaryAmount = errors.New("invalid monetary amount")

var (
	eip712DomainTypeHash = crypto.Keccak256Hash(
		[]byte("EIP712Domain(string name,string version,uint256 chainId,address verifyingContract)"),
	)
	orderQuoteTypeHash = crypto.Keccak256Hash(
		[]byte("OrderQuote(bytes32 orderKey,address payer,address securityToken,address paymentToken,address payoutWallet,uint256 sharesAmount,uint128 grossAmount,uint128 feeAmount,uint48 depositDeadline)"),
	)
	receiveWithAuthorizationTypeHash = crypto.Keccak256Hash(
		[]byte("ReceiveWithAuthorization(address from,address to,uint256 value,uint256 validAfter,uint256 validBefore,bytes32 nonce)"),
	)
)

// FiatDecimalToStablecoinUnits converts an exact decimal fiat amount into
// 6-decimal stablecoin base units without floating-point arithmetic.
func FiatDecimalToStablecoinUnits(amount decimal.Decimal) (*big.Int, error) {
	if amount.IsNegative() {
		return nil, fmt.Errorf("%w: negative value %s", ErrInvalidMonetaryAmount, amount.String())
	}

	scaled := amount.Shift(StablecoinDecimals)
	if !scaled.Equal(scaled.Truncate(0)) {
		return nil, fmt.Errorf("%w: %s exceeds %d decimal places", ErrInvalidMonetaryAmount, amount.String(), StablecoinDecimals)
	}

	units := scaled.BigInt()
	if units.BitLen() > 128 {
		return nil, fmt.Errorf("%w: %s overflows uint128", ErrInvalidMonetaryAmount, amount.String())
	}

	return units, nil
}

// ParseFiatStringToStablecoinUnits parses a decimal string and scales it into
// 6-decimal stablecoin base units.
func ParseFiatStringToStablecoinUnits(raw string) (*big.Int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty decimal string", ErrInvalidMonetaryAmount)
	}

	amount, err := decimal.NewFromString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: %q: %v", ErrInvalidMonetaryAmount, raw, err)
	}

	return FiatDecimalToStablecoinUnits(amount)
}

// OrderKeyFromReference computes keccak256(abi.encodePacked(orderReference))
// for a non-empty order reference.
func OrderKeyFromReference(orderRef string) ([32]byte, error) {
	trimmed := strings.TrimSpace(orderRef)
	if trimmed == "" {
		return [32]byte{}, errors.New("order reference must not be empty")
	}

	return crypto.Keccak256Hash([]byte(trimmed)), nil
}

// OrderKeyHex returns the 0x-prefixed lowercase hex representation of
// OrderKeyFromReference.
func OrderKeyHex(orderRef string) (string, error) {
	key, err := OrderKeyFromReference(orderRef)
	if err != nil {
		return "", err
	}

	return "0x" + hex.EncodeToString(key[:]), nil
}

// OperatorPrivateKey loads the ECDSA operator signing key from PRIVATE_KEY
// without terminating the process on configuration errors.
func OperatorPrivateKey() (*ecdsa.PrivateKey, error) {
	raw := strings.TrimSpace(os.Getenv("PRIVATE_KEY"))
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "0x"), "0X")
	if raw == "" {
		return nil, errors.New("PRIVATE_KEY environment variable is not set")
	}

	key, err := crypto.HexToECDSA(raw)
	if err != nil {
		return nil, fmt.Errorf("parse PRIVATE_KEY: %w", err)
	}

	return key, nil
}

// ComputeOrderQuoteDigest computes the EIP-712 typed-data digest of a
// TookenDvPEscrow.OrderQuote matching TookenDvPEscrow.hashOrderQuote on-chain.
func ComputeOrderQuoteDigest(
	chainID *big.Int,
	escrowAddr common.Address,
	quote contracts.TookenDvPEscrowOrderQuote,
) ([32]byte, error) {
	if err := validateChainID(chainID); err != nil {
		return [32]byte{}, err
	}
	if escrowAddr == (common.Address{}) {
		return [32]byte{}, errors.New("escrow contract address must not be zero")
	}
	if err := validateUnsignedBound("sharesAmount", quote.SharesAmount, 256); err != nil {
		return [32]byte{}, err
	}
	if err := validateUnsignedBound("grossAmount", quote.GrossAmount, 128); err != nil {
		return [32]byte{}, err
	}
	if err := validateUnsignedBound("feeAmount", quote.FeeAmount, 128); err != nil {
		return [32]byte{}, err
	}
	if err := validateUnsignedBound("depositDeadline", quote.DepositDeadline, 48); err != nil {
		return [32]byte{}, err
	}

	domainSep := computeEIP712DomainSeparator(dvpEscrowDomainName, dvpEscrowDomainVersion, chainID, escrowAddr)

	var encoded [10 * 32]byte
	copy(encoded[0:32], orderQuoteTypeHash[:])
	copy(encoded[32:64], quote.OrderKey[:])
	writeAddressSlot(encoded[64:96], quote.Payer)
	writeAddressSlot(encoded[96:128], quote.SecurityToken)
	writeAddressSlot(encoded[128:160], quote.PaymentToken)
	writeAddressSlot(encoded[160:192], quote.PayoutWallet)
	quote.SharesAmount.FillBytes(encoded[192:224])
	quote.GrossAmount.FillBytes(encoded[224:256])
	quote.FeeAmount.FillBytes(encoded[256:288])
	quote.DepositDeadline.FillBytes(encoded[288:320])

	structHash := crypto.Keccak256Hash(encoded[:])
	return crypto.Keccak256Hash([]byte{0x19, 0x01}, domainSep[:], structHash[:]), nil
}

// SignOrderQuoteDigest signs a 32-byte EIP-712 digest with privKey and encodes
// the recovery byte v as 27 or 28 for OpenZeppelin SignatureChecker.
func SignOrderQuoteDigest(digest [32]byte, privKey *ecdsa.PrivateKey) ([]byte, error) {
	if privKey == nil {
		return nil, errors.New("private key must not be nil")
	}

	sig, err := crypto.Sign(digest[:], privKey)
	if err != nil {
		return nil, fmt.Errorf("sign order quote digest: %w", err)
	}
	if sig[64] < 27 {
		sig[64] += 27
	}

	return sig, nil
}

// ComputeReceiveWithAuthorizationDigest computes the EIP-712 digest for an
// EIP-3009 ReceiveWithAuthorization message against the payment token domain.
func ComputeReceiveWithAuthorizationDigest(
	chainID *big.Int,
	tokenAddr common.Address,
	tokenName, tokenVersion string,
	from, to common.Address,
	value, validAfter, validBefore *big.Int,
	nonce [32]byte,
) ([32]byte, error) {
	if err := validateChainID(chainID); err != nil {
		return [32]byte{}, err
	}
	if tokenAddr == (common.Address{}) {
		return [32]byte{}, errors.New("payment token address must not be zero")
	}
	if tokenName == "" {
		return [32]byte{}, errors.New("payment token EIP-712 name must not be empty")
	}
	if tokenVersion == "" {
		return [32]byte{}, errors.New("payment token EIP-712 version must not be empty")
	}
	if from == (common.Address{}) {
		return [32]byte{}, errors.New("authorizer address must not be zero")
	}
	if to == (common.Address{}) {
		return [32]byte{}, errors.New("recipient address must not be zero")
	}
	if err := validateUnsignedBound("value", value, 256); err != nil {
		return [32]byte{}, err
	}
	if err := validateUnsignedBound("validAfter", validAfter, 256); err != nil {
		return [32]byte{}, err
	}
	if err := validateUnsignedBound("validBefore", validBefore, 256); err != nil {
		return [32]byte{}, err
	}

	domainSep := computeEIP712DomainSeparator(tokenName, tokenVersion, chainID, tokenAddr)

	var encoded [7 * 32]byte
	copy(encoded[0:32], receiveWithAuthorizationTypeHash[:])
	writeAddressSlot(encoded[32:64], from)
	writeAddressSlot(encoded[64:96], to)
	value.FillBytes(encoded[96:128])
	validAfter.FillBytes(encoded[128:160])
	validBefore.FillBytes(encoded[160:192])
	copy(encoded[192:224], nonce[:])

	structHash := crypto.Keccak256Hash(encoded[:])
	return crypto.Keccak256Hash([]byte{0x19, 0x01}, domainSep[:], structHash[:]), nil
}

// NormalizeECDSASignature parses a 65-byte 0x-prefixed hex signature, enforces
// EIP-2 non-malleable r/s bounds, and normalizes v from {0,1,27,28} to {27,28}.
func NormalizeECDSASignature(sigHex string) ([]byte, error) {
	trimmed := strings.TrimSpace(sigHex)
	if !strings.HasPrefix(trimmed, "0x") && !strings.HasPrefix(trimmed, "0X") {
		return nil, errors.New("signature must carry 0x prefix")
	}
	hexBody := trimmed[2:]
	if len(hexBody) != 130 {
		return nil, fmt.Errorf("signature must be 65 bytes (130 hex chars), got %d hex chars", len(hexBody))
	}

	sig, err := hex.DecodeString(hexBody)
	if err != nil {
		return nil, fmt.Errorf("decode signature hex: %w", err)
	}

	v := sig[64]
	if v == 0 || v == 1 {
		v += 27
	}
	if v != 27 && v != 28 {
		return nil, fmt.Errorf("invalid signature recovery byte v=%d", sig[64])
	}

	r := new(big.Int).SetBytes(sig[0:32])
	s := new(big.Int).SetBytes(sig[32:64])
	if !crypto.ValidateSignatureValues(v-27, r, s, true) {
		return nil, errors.New("signature r/s values are out of secp256k1 bounds")
	}

	sig[64] = v
	return sig, nil
}

// VerifyReceiveWithAuthorizationSignature normalizes sigHex, recovers the
// signer of digest, verifies it matches expectedFrom, and returns the 65-byte
// normalized signature ready for Solidity receiveWithAuthorization.
func VerifyReceiveWithAuthorizationSignature(
	digest [32]byte,
	sigHex string,
	expectedFrom common.Address,
) ([]byte, error) {
	if expectedFrom == (common.Address{}) {
		return nil, errors.New("expected signer address must not be zero")
	}

	normalized, err := NormalizeECDSASignature(sigHex)
	if err != nil {
		return nil, err
	}

	var recSig [65]byte
	copy(recSig[:], normalized)
	recSig[64] -= 27

	pubKey, err := crypto.SigToPub(digest[:], recSig[:])
	if err != nil {
		return nil, fmt.Errorf("recover signature public key: %w", err)
	}

	recovered := crypto.PubkeyToAddress(*pubKey)
	if recovered != expectedFrom {
		return nil, fmt.Errorf("signature signer %s does not match expected payer %s", recovered.Hex(), expectedFrom.Hex())
	}

	return normalized, nil
}

func computeEIP712DomainSeparator(name, version string, chainID *big.Int, verifyingContract common.Address) [32]byte {
	nameHash := crypto.Keccak256Hash([]byte(name))
	versionHash := crypto.Keccak256Hash([]byte(version))

	var encoded [5 * 32]byte
	copy(encoded[0:32], eip712DomainTypeHash[:])
	copy(encoded[32:64], nameHash[:])
	copy(encoded[64:96], versionHash[:])
	chainID.FillBytes(encoded[96:128])
	writeAddressSlot(encoded[128:160], verifyingContract)

	return crypto.Keccak256Hash(encoded[:])
}

func writeAddressSlot(dst []byte, addr common.Address) {
	clear(dst[:12])
	copy(dst[12:32], addr[:])
}

func validateChainID(chainID *big.Int) error {
	if chainID == nil || chainID.Sign() <= 0 {
		return errors.New("chain ID must be positive")
	}
	if chainID.BitLen() > 256 {
		return errors.New("chain ID overflows uint256")
	}
	return nil
}

func validateUnsignedBound(field string, v *big.Int, maxBits int) error {
	if v == nil {
		return fmt.Errorf("%s must not be nil", field)
	}
	if v.Sign() < 0 {
		return fmt.Errorf("%s must not be negative", field)
	}
	if v.BitLen() > maxBits {
		return fmt.Errorf("%s overflows uint%d", field, maxBits)
	}
	return nil
}
