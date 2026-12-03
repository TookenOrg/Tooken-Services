package services

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
)

const maxUint48Unix = (int64(1) << 48) - 1

var (
	// ErrDvPEscrowNotConfigured reports that the on-chain escrow or stablecoin
	// singleton has not been deployed or wired in blk.contract_role yet.
	ErrDvPEscrowNotConfigured = errors.New("dvp escrow is not configured")

	// ErrUnsupportedOrderCurrency reports that the order currency has no
	// configured EIP-3009 stablecoin mapping.
	ErrUnsupportedOrderCurrency = errors.New("unsupported currency for on-chain payment")

	// ErrInvalidAuthorizationInput reports malformed EIP-3009 relay parameters
	// such as a mismatched nonce or an invalid validity window.
	ErrInvalidAuthorizationInput = errors.New("invalid authorization input")

	// ErrInvalidAuthorizationSignature reports an EIP-3009 authorization
	// signature that fails cryptographic recovery or does not match the payer.
	ErrInvalidAuthorizationSignature = errors.New("invalid EIP-3009 authorization signature")

	// ErrEscrowDepositAlreadyExists reports that TookenDvPEscrow already holds
	// a non-NONE deposit record for the order key.
	ErrEscrowDepositAlreadyExists = errors.New("an on-chain deposit already exists for this order")

	// ErrEscrowDepositReverted reports that TookenDvPEscrow or the underlying
	// stablecoin rejected depositWithAuthorization on-chain.
	ErrEscrowDepositReverted = errors.New("on-chain escrow deposit was rejected")
)

// Database indirections kept package-private so orchestration tests can
// exercise every branch without requiring a live PostgreSQL instance.
var (
	dvpLookupContractRole  = database.GetContractRoleByName
	dvpLookupTokenByAddr   = database.GetTokenByAddress
	dvpInsertEthTx         = database.InsertEthTransaction
	dvpPaymentTokenMetaABI = mustParsePaymentTokenMetadataABI()
)

// OrderQuoteParams carries the exact-decimal order inputs needed to construct
// an EIP-712 TookenDvPEscrow.OrderQuote and EIP-3009 authorization payload.
type OrderQuoteParams struct {
	OrderReference       string
	InvestorWallet       string
	SecurityTokenAddress string
	PayoutWalletAddress  string
	CurrencyCode         string
	Quantity             int
	GrossAmount          string
	FeeAmount            string
	DepositDeadlineUnix  int64
}

type dvpPaymentTokenMetadata struct {
	Name     string
	Symbol   string
	Version  string
	Decimals uint8
}

// BuildOrderPaymentQuote constructs and operator-signs an EIP-712 OrderQuote
// alongside the EIP-3009 ReceiveWithAuthorization parameters the investor's
// wallet must sign.
func (s *Service) BuildOrderPaymentQuote(
	ctx context.Context,
	params OrderQuoteParams,
) (server.IssuanceOrderPaymentQuote, contracts.TookenDvPEscrowOrderQuote, []byte, error) {
	var emptyResp server.IssuanceOrderPaymentQuote
	var emptyQuote contracts.TookenDvPEscrowOrderQuote

	orderKey, err := utils.OrderKeyFromReference(params.OrderReference)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}
	orderKeyHex := "0x" + hex.EncodeToString(orderKey[:])

	payerAddr, err := dvpParseEIP55Address("investor wallet", params.InvestorWallet)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}
	securityTokenAddr, err := dvpParseNonZeroAddress("security token", params.SecurityTokenAddress)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}
	payoutWalletAddr, err := dvpParseNonZeroAddress("payout wallet", params.PayoutWalletAddress)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}
	if params.Quantity <= 0 {
		return emptyResp, emptyQuote, nil, errors.New("order quantity must be greater than zero")
	}
	if params.DepositDeadlineUnix <= 0 || params.DepositDeadlineUnix > maxUint48Unix {
		return emptyResp, emptyQuote, nil, errors.New("deposit deadline must be a positive uint48 timestamp")
	}

	stablecoinRole, err := dvpStablecoinRoleForCurrency(params.CurrencyCode)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}

	grossUnits, err := utils.ParseFiatStringToStablecoinUnits(params.GrossAmount)
	if err != nil {
		return emptyResp, emptyQuote, nil, fmt.Errorf("parse gross amount: %w", err)
	}
	if grossUnits.Sign() <= 0 {
		return emptyResp, emptyQuote, nil, fmt.Errorf("%w: gross amount must be greater than zero", utils.ErrInvalidMonetaryAmount)
	}

	feeUnits, err := utils.ParseFiatStringToStablecoinUnits(params.FeeAmount)
	if err != nil {
		return emptyResp, emptyQuote, nil, fmt.Errorf("parse fee amount: %w", err)
	}

	if globals.EthClient == nil {
		return emptyResp, emptyQuote, nil, fmt.Errorf("%w: ethereum client is not initialized", ErrDvPEscrowNotConfigured)
	}

	escrowAddr, err := dvpResolveRequiredRole(ctx, globals.DvPEscrowName)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}
	if payerAddr == escrowAddr {
		return emptyResp, emptyQuote, nil, errors.New("investor wallet must not equal escrow contract address")
	}
	if payoutWalletAddr == escrowAddr {
		return emptyResp, emptyQuote, nil, errors.New("payout wallet must not equal escrow contract address")
	}
	paymentTokenAddr, err := dvpResolveRequiredRole(ctx, stablecoinRole)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}

	tok, err := dvpFindToken(ctx, securityTokenAddr)
	if err != nil {
		return emptyResp, emptyQuote, nil, fmt.Errorf("look up security token %s: %w", securityTokenAddr.Hex(), err)
	}

	sharesUnits, err := sharesToBaseUnits(strconv.Itoa(params.Quantity), int(tok.NbDecimal))
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}

	secToken, err := contracts.NewToken(securityTokenAddr, globals.EthClient)
	if err != nil {
		return emptyResp, emptyQuote, nil, fmt.Errorf("bind security token at %s: %w", securityTokenAddr.Hex(), err)
	}
	isAgent, err := secToken.IsAgent(&bind.CallOpts{Context: ctx}, escrowAddr)
	if err != nil {
		return emptyResp, emptyQuote, nil, fmt.Errorf("check escrow agent role on token %s: %w", securityTokenAddr.Hex(), err)
	}
	if !isAgent {
		return emptyResp, emptyQuote, nil, fmt.Errorf("%w: DvP escrow %s is not registered as a TokenAgent on security token %s", ErrDvPEscrowNotConfigured, escrowAddr.Hex(), securityTokenAddr.Hex())
	}

	chainID, err := globals.EthClient.ChainID(ctx)
	if err != nil {
		return emptyResp, emptyQuote, nil, fmt.Errorf("read chain ID: %w", err)
	}

	tokenMeta, err := dvpReadPaymentTokenMetadata(ctx, paymentTokenAddr)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}

	solidityQuote := contracts.TookenDvPEscrowOrderQuote{
		OrderKey:        orderKey,
		Payer:           payerAddr,
		SecurityToken:   securityTokenAddr,
		PaymentToken:    paymentTokenAddr,
		PayoutWallet:    payoutWalletAddr,
		SharesAmount:    sharesUnits,
		GrossAmount:     grossUnits,
		FeeAmount:       feeUnits,
		DepositDeadline: big.NewInt(params.DepositDeadlineUnix),
	}

	operatorKey, err := utils.OperatorPrivateKey()
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}

	quoteDigest, err := utils.ComputeOrderQuoteDigest(chainID, escrowAddr, solidityQuote)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}
	quoteSig, err := utils.SignOrderQuoteDigest(quoteDigest, operatorKey)
	if err != nil {
		return emptyResp, emptyQuote, nil, err
	}

	totalUnits := new(big.Int).Add(grossUnits, feeUnits)
	resp := server.IssuanceOrderPaymentQuote{
		OrderRef:      strings.TrimSpace(params.OrderReference),
		ChainId:       chainID.Int64(),
		EscrowAddress: escrowAddr.Hex(),
		PaymentToken: server.IssuanceOrderPaymentToken{
			Address:  paymentTokenAddr.Hex(),
			Decimals: int(tokenMeta.Decimals),
			Name:     tokenMeta.Name,
			Symbol:   tokenMeta.Symbol,
			Version:  tokenMeta.Version,
		},
		TotalAmount: totalUnits.String(),
		Quote: server.IssuanceOrderEscrowQuote{
			OrderKey:        orderKeyHex,
			Payer:           payerAddr.Hex(),
			SecurityToken:   securityTokenAddr.Hex(),
			PaymentToken:    paymentTokenAddr.Hex(),
			PayoutWallet:    payoutWalletAddr.Hex(),
			SharesAmount:    sharesUnits.String(),
			GrossAmount:     grossUnits.String(),
			FeeAmount:       feeUnits.String(),
			DepositDeadline: params.DepositDeadlineUnix,
		},
		QuoteSignature: "0x" + hex.EncodeToString(quoteSig),
		Authorization: server.IssuanceOrderEip3009Authorization{
			From:        payerAddr.Hex(),
			To:          escrowAddr.Hex(),
			Value:       totalUnits.String(),
			ValidAfter:  0,
			ValidBefore: params.DepositDeadlineUnix,
			Nonce:       orderKeyHex,
		},
	}

	return resp, solidityQuote, quoteSig, nil
}

// RelayDepositWithAuthorization pre-validates the investor's EIP-3009
// ReceiveWithAuthorization signature off-chain, confirms no deposit exists yet
// on TookenDvPEscrow, and relays depositWithAuthorization on-chain.
func (s *Service) RelayDepositWithAuthorization(
	ctx context.Context,
	params OrderQuoteParams,
	req server.SubmitIssuanceOrderAuthorizationRequest,
) (string, error) {
	expectedNonce, err := utils.OrderKeyHex(params.OrderReference)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidAuthorizationInput, err)
	}

	trimmedNonce := strings.TrimSpace(req.Nonce)
	if len(trimmedNonce) != 66 || !strings.EqualFold(trimmedNonce, expectedNonce) {
		return "", fmt.Errorf("%w: nonce %q does not match order key %s", ErrInvalidAuthorizationInput, req.Nonce, expectedNonce)
	}
	if params.DepositDeadlineUnix <= 0 || req.ValidAfter < 0 || req.ValidBefore < params.DepositDeadlineUnix || req.ValidAfter >= req.ValidBefore {
		return "", fmt.Errorf(
			"%w: invalid validity window [validAfter=%d, validBefore=%d] for depositDeadline=%d",
			ErrInvalidAuthorizationInput,
			req.ValidAfter,
			req.ValidBefore,
			params.DepositDeadlineUnix,
		)
	}
	if strings.TrimSpace(req.Signature) == "" {
		return "", fmt.Errorf("%w: signature is required", ErrInvalidAuthorizationInput)
	}

	latestHeader, err := globals.EthClient.HeaderByNumber(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("read latest block header: %w", err)
	}
	if req.ValidAfter > 0 && uint64(req.ValidAfter) > latestHeader.Time+60 {
		return "", fmt.Errorf(
			"%w: authorization validAfter=%d is in the future relative to chain timestamp %d",
			ErrInvalidAuthorizationInput,
			req.ValidAfter,
			latestHeader.Time,
		)
	}

	quoteResp, solidityQuote, quoteSig, err := s.BuildOrderPaymentQuote(ctx, params)
	if err != nil {
		return "", err
	}

	escrowAddr := common.HexToAddress(quoteResp.EscrowAddress)
	totalUnits := new(big.Int).Add(solidityQuote.GrossAmount, solidityQuote.FeeAmount)

	authDigest, err := utils.ComputeReceiveWithAuthorizationDigest(
		big.NewInt(quoteResp.ChainId),
		solidityQuote.PaymentToken,
		quoteResp.PaymentToken.Name,
		quoteResp.PaymentToken.Version,
		solidityQuote.Payer,
		escrowAddr,
		totalUnits,
		big.NewInt(req.ValidAfter),
		big.NewInt(req.ValidBefore),
		solidityQuote.OrderKey,
	)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidAuthorizationInput, err)
	}

	authSig, err := utils.VerifyReceiveWithAuthorizationSignature(authDigest, req.Signature, solidityQuote.Payer)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidAuthorizationSignature, err)
	}

	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
	if err != nil {
		return "", fmt.Errorf("bind TookenDvPEscrow at %s: %w", escrowAddr.Hex(), err)
	}

	dep, err := escrow.GetDeposit(&bind.CallOpts{Context: ctx}, solidityQuote.OrderKey)
	if err != nil {
		return "", fmt.Errorf("read escrow deposit for order %s: %w", quoteResp.OrderRef, err)
	}
	if dep.Status != 0 {
		return "", fmt.Errorf("%w: order %s has status %d", ErrEscrowDepositAlreadyExists, quoteResp.OrderRef, dep.Status)
	}

	logger.LogInfo("🚀 Relaying gasless EIP-3009 escrow deposit for order %s...", quoteResp.OrderRef)
	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return escrow.DepositWithAuthorization(
			auth,
			solidityQuote,
			quoteSig,
			big.NewInt(req.ValidAfter),
			big.NewInt(req.ValidBefore),
			solidityQuote.OrderKey,
			authSig,
		)
	})
	if err != nil {
		if IsDefinitiveChainRevert(err) {
			return "", fmt.Errorf("%w: %v", ErrEscrowDepositReverted, err)
		}
		return "", fmt.Errorf("submit depositWithAuthorization for order %s: %w", quoteResp.OrderRef, err)
	}

	deployedTx, err := utils.WaitDeployedTransaction(ctx, tx, false)
	if err != nil {
		if strings.Contains(err.Error(), "failed with status 0") || IsDefinitiveChainRevert(err) {
			return "", fmt.Errorf("%w: %v", ErrEscrowDepositReverted, err)
		}
		return "", fmt.Errorf("wait for depositWithAuthorization %s: %w", tx.Hash().Hex(), err)
	}

	if confirmedReceipt, confirmed, confErr := dvpWaitConfirmations(ctx, &types.Receipt{
		Status:      types.ReceiptStatusSuccessful,
		TxHash:      deployedTx.Tx.Hash(),
		BlockNumber: new(big.Int).Set(&deployedTx.BlockNumber),
	}); confErr != nil {
		return "", fmt.Errorf("confirm depositWithAuthorization %s: %w", tx.Hash().Hex(), confErr)
	} else if !confirmed {
		return "", fmt.Errorf("wait for depositWithAuthorization %s confirmations timed out", tx.Hash().Hex())
	} else if confirmedReceipt != nil && confirmedReceipt.Status != types.ReceiptStatusSuccessful {
		return "", fmt.Errorf("%w: deposit receipt %s reverted after reorg check", ErrEscrowDepositReverted, tx.Hash().Hex())
	}

	txHash := deployedTx.Tx.Hash().Hex()
	if err := dvpInsertEthTx(
		ctx,
		txHash,
		"DVP_DEPOSIT_WITH_AUTH",
		deployedTx.ToAddressHex(),
		deployedTx.BlockNumber.Int64(),
		big.Int{},
	); err != nil {
		logger.LogWarn("⚠️ Escrow deposit %s mined for order %s, but eth_transaction trace failed: %v", txHash, quoteResp.OrderRef, err)
	}

	logger.LogInfo("✅ Escrow deposit for order %s confirmed in transaction %s", quoteResp.OrderRef, txHash)
	return txHash, nil
}

func dvpStablecoinRoleForCurrency(currency string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "EUR":
		return globals.StablecoinEURCName, nil
	case "USD":
		return globals.StablecoinUSDCName, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrUnsupportedOrderCurrency, currency)
	}
}

func dvpResolveRequiredRole(ctx context.Context, roleName string) (common.Address, error) {
	role, err := dvpLookupContractRole(ctx, roleName)
	if err != nil {
		if errors.Is(err, database.ErrContractRoleNotFound) {
			return common.Address{}, fmt.Errorf("%w: missing %s contract role", ErrDvPEscrowNotConfigured, roleName)
		}
		return common.Address{}, fmt.Errorf("look up %s contract role: %w", roleName, err)
	}

	if !common.IsHexAddress(role.Address) {
		return common.Address{}, fmt.Errorf("%w: invalid %s address %q", ErrDvPEscrowNotConfigured, roleName, role.Address)
	}
	addr := common.HexToAddress(role.Address)
	if addr == (common.Address{}) {
		return common.Address{}, fmt.Errorf("%w: zero %s address", ErrDvPEscrowNotConfigured, roleName)
	}

	return addr, nil
}

func dvpFindToken(ctx context.Context, canonical common.Address) (*server.TokenInfos, error) {
	tok, err := dvpLookupTokenByAddr(ctx, canonical.Hex())
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, errors.New("token record is nil")
	}
	return tok, nil
}

func dvpParseEIP55Address(label, raw string) (common.Address, error) {
	trimmed := strings.TrimSpace(raw)
	addr, err := dvpParseNonZeroAddress(label, trimmed)
	if err != nil {
		return common.Address{}, err
	}
	if trimmed != addr.Hex() {
		return common.Address{}, fmt.Errorf("%s address %q must use EIP-55 checksum (%s)", label, raw, addr.Hex())
	}
	return addr, nil
}

func dvpParseNonZeroAddress(label, raw string) (common.Address, error) {
	trimmed := strings.TrimSpace(raw)
	if !common.IsHexAddress(trimmed) {
		return common.Address{}, fmt.Errorf("invalid %s address %q", label, raw)
	}
	addr := common.HexToAddress(trimmed)
	if addr == (common.Address{}) {
		return common.Address{}, fmt.Errorf("%s address must not be zero", label)
	}
	return addr, nil
}

func dvpReadPaymentTokenMetadata(ctx context.Context, tokenAddr common.Address) (dvpPaymentTokenMetadata, error) {
	bound := bind.NewBoundContract(tokenAddr, dvpPaymentTokenMetaABI, globals.EthClient, nil, nil)
	callOpts := &bind.CallOpts{Context: ctx}

	var nameOut []any
	if err := bound.Call(callOpts, &nameOut, "name"); err != nil || len(nameOut) == 0 {
		return dvpPaymentTokenMetadata{}, fmt.Errorf("read payment token name at %s: %w", tokenAddr.Hex(), err)
	}
	tokenName := *abi.ConvertType(nameOut[0], new(string)).(*string)

	var symOut []any
	if err := bound.Call(callOpts, &symOut, "symbol"); err != nil || len(symOut) == 0 {
		return dvpPaymentTokenMetadata{}, fmt.Errorf("read payment token symbol at %s: %w", tokenAddr.Hex(), err)
	}
	tokenSymbol := *abi.ConvertType(symOut[0], new(string)).(*string)

	var decOut []any
	if err := bound.Call(callOpts, &decOut, "decimals"); err != nil || len(decOut) == 0 {
		return dvpPaymentTokenMetadata{}, fmt.Errorf("read payment token decimals at %s: %w", tokenAddr.Hex(), err)
	}
	decimals := *abi.ConvertType(decOut[0], new(uint8)).(*uint8)
	if decimals != utils.StablecoinDecimals {
		return dvpPaymentTokenMetadata{}, fmt.Errorf(
			"payment token %s has %d decimals, expected %d",
			tokenAddr.Hex(),
			decimals,
			utils.StablecoinDecimals,
		)
	}

	version := "2"
	var domainOut []any
	if err := bound.Call(callOpts, &domainOut, "eip712Domain"); err == nil && len(domainOut) >= 3 {
		domainName := *abi.ConvertType(domainOut[1], new(string)).(*string)
		domainVersion := *abi.ConvertType(domainOut[2], new(string)).(*string)
		if domainName != "" {
			tokenName = domainName
		}
		if domainVersion != "" {
			version = domainVersion
		}
	} else {
		var verOut []any
		if err := bound.Call(callOpts, &verOut, "version"); err == nil && len(verOut) > 0 {
			if v := *abi.ConvertType(verOut[0], new(string)).(*string); v != "" {
				version = v
			}
		}
	}

	return dvpPaymentTokenMetadata{
		Name:     tokenName,
		Symbol:   tokenSymbol,
		Version:  version,
		Decimals: decimals,
	}, nil
}

func mustParsePaymentTokenMetadataABI() abi.ABI {
	const rawABI = `[
		{"type":"function","name":"name","inputs":[],"outputs":[{"type":"string"}],"stateMutability":"view"},
		{"type":"function","name":"symbol","inputs":[],"outputs":[{"type":"string"}],"stateMutability":"view"},
		{"type":"function","name":"decimals","inputs":[],"outputs":[{"type":"uint8"}],"stateMutability":"view"},
		{"type":"function","name":"version","inputs":[],"outputs":[{"type":"string"}],"stateMutability":"view"},
		{"type":"function","name":"eip712Domain","inputs":[],"outputs":[
			{"name":"fields","type":"bytes1"},
			{"name":"name","type":"string"},
			{"name":"version","type":"string"},
			{"name":"chainId","type":"uint256"},
			{"name":"verifyingContract","type":"address"},
			{"name":"salt","type":"bytes32"},
			{"name":"extensions","type":"uint256[]"}
		],"stateMutability":"view"}
	]`
	parsed, err := abi.JSON(strings.NewReader(rawABI))
	if err != nil {
		panic("invalid payment token metadata ABI: " + err.Error())
	}
	return parsed
}
