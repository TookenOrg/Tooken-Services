package services

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sync"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

var deployEscrowMu sync.Mutex

// ErrInvalidDvPEscrowInput marks a request validation error so handlers can
// reject malformed or conflicting input synchronously with 400 Bad Request.
var ErrInvalidDvPEscrowInput = errors.New("invalid DvP escrow input")

const (
	txNameAllowPaymentTokenEURC   = "ALLOW_PAYMENT_TOKEN_EURC"
	txNameAllowPaymentTokenUSDC   = "ALLOW_PAYMENT_TOKEN_USDC"
	txNameTransferEscrowOwnership = "TRANSFER_DVP_ESCROW_OWNERSHIP"
	txNameAddEscrowTokenAgent     = "ADD_ESCROW_TOKEN_AGENT"
)

type parsedDvPEscrowInput struct {
	eurc        common.Address
	usdc        common.Address
	feeTreasury common.Address
	hasOwner    bool
	owner       common.Address
}

// ValidateDeployDvPEscrowInput checks the initialization payload without any
// database or chain I/O so invalid inputs fail before starting background work.
func ValidateDeployDvPEscrowInput(req server.DeployDvPEscrowRequest) error {
	_, err := parseDvPEscrowInput(req)
	return err
}

func parseDvPEscrowInput(req server.DeployDvPEscrowRequest) (parsedDvPEscrowInput, error) {
	eurc, err := parseNonZeroHexAddress("eurcAddress", req.EurcAddress)
	if err != nil {
		return parsedDvPEscrowInput{}, err
	}

	usdc, err := parseNonZeroHexAddress("usdcAddress", req.UsdcAddress)
	if err != nil {
		return parsedDvPEscrowInput{}, err
	}

	if eurc == usdc {
		return parsedDvPEscrowInput{}, fmt.Errorf("%w: eurcAddress and usdcAddress must be distinct", ErrInvalidDvPEscrowInput)
	}

	treasury, err := parseNonZeroHexAddress("feeTreasuryAddress", req.FeeTreasuryAddress)
	if err != nil {
		return parsedDvPEscrowInput{}, err
	}

	out := parsedDvPEscrowInput{
		eurc:        eurc,
		usdc:        usdc,
		feeTreasury: treasury,
	}

	if req.OwnerAddress != nil && *req.OwnerAddress != "" {
		owner, err := parseNonZeroHexAddress("ownerAddress", *req.OwnerAddress)
		if err != nil {
			return parsedDvPEscrowInput{}, err
		}
		out.hasOwner = true
		out.owner = owner
	}

	return out, nil
}

func parseNonZeroHexAddress(field, raw string) (common.Address, error) {
	if !common.IsHexAddress(raw) {
		return common.Address{}, fmt.Errorf("%w: invalid %s %q", ErrInvalidDvPEscrowInput, field, raw)
	}
	addr := common.HexToAddress(raw)
	if addr == (common.Address{}) {
		return common.Address{}, fmt.Errorf("%w: %s must not be the zero address", ErrInvalidDvPEscrowInput, field)
	}
	return addr, nil
}

// DeployDvPEscrow deploys the singleton TookenDvPEscrow contract once, allow-lists
// EURC and USDC, persists the four singleton contract roles, and optionally starts
// a two-step ownership transfer after the onlyOwner configuration calls succeed.
//
// Each step is idempotent on an identical replay so an interrupted initialization
// can be resumed safely without redeploying or overwriting existing settings.
func (s *Service) DeployDvPEscrow(ctx context.Context, req server.DeployDvPEscrowRequest) (server.ContractDetails, error) {
	input, err := parseDvPEscrowInput(req)
	if err != nil {
		return server.ContractDetails{}, err
	}

	deployEscrowMu.Lock()
	defer deployEscrowMu.Unlock()

	signerAddr := utils.GetEthFrom()

	escrowAddr, escrow, err := ensureDvPEscrowContract(ctx, input.feeTreasury)
	if err != nil {
		return server.ContractDetails{}, err
	}

	if err := ensureAllowedPaymentToken(
		ctx,
		escrow,
		globals.StablecoinEURCName,
		txNameAllowPaymentTokenEURC,
		"EURC",
		input.eurc,
	); err != nil {
		return server.ContractDetails{}, err
	}

	if err := ensureAllowedPaymentToken(
		ctx,
		escrow,
		globals.StablecoinUSDCName,
		txNameAllowPaymentTokenUSDC,
		"USDC",
		input.usdc,
	); err != nil {
		return server.ContractDetails{}, err
	}

	if err := ensureEscrowAgentOnExistingTokens(ctx, escrowAddr); err != nil {
		return server.ContractDetails{}, err
	}

	if input.hasOwner && input.owner != signerAddr {
		if err := ensureEscrowOwnershipTransfer(ctx, escrow, signerAddr, input.owner); err != nil {
			return server.ContractDetails{}, err
		}
	}

	return server.ContractDetails{
		Name:    globals.DvPEscrowName,
		Address: escrowAddr.Hex(),
	}, nil
}

// EnsureEscrowAgent grants the TokenAgent role to the configured DvP escrow
// contract on tokenAddress when it does not already hold it. It is a no-op and
// sends zero transactions when the escrow is already a TokenAgent.
func (s *Service) EnsureEscrowAgent(ctx context.Context, tokenAddress string) (bool, error) {
	if !common.IsHexAddress(tokenAddress) {
		return false, fmt.Errorf("invalid token address %q", tokenAddress)
	}
	tokenAddr := common.HexToAddress(tokenAddress)
	if tokenAddr == (common.Address{}) {
		return false, errors.New("token address must not be the zero address")
	}

	escrowRole, err := database.GetContractRoleByName(ctx, globals.DvPEscrowName)
	if err != nil {
		return false, fmt.Errorf("read %s role: %w", globals.DvPEscrowName, err)
	}
	escrowAddr := common.HexToAddress(escrowRole.Address)
	if escrowAddr == (common.Address{}) {
		return false, fmt.Errorf("%s role has zero address", globals.DvPEscrowName)
	}

	return ensureEscrowAgentOnToken(ctx, tokenAddr, escrowAddr)
}

// EnsureEscrowAgentsAtStartup performs a best-effort idempotent startup check
// ensuring every existing security token grants the TokenAgent role to the
// configured TookenDvPEscrow contract. When DVP_ESCROW is not yet deployed or
// the Ethereum client is unavailable, it returns nil without sending any tx.
func (s *Service) EnsureEscrowAgentsAtStartup(ctx context.Context) error {
	if globals.EthClient == nil {
		return nil
	}
	escrowRole, err := database.GetContractRoleByName(ctx, globals.DvPEscrowName)
	if err != nil {
		if errors.Is(err, database.ErrContractRoleNotFound) {
			return nil
		}
		return err
	}
	if !common.IsHexAddress(escrowRole.Address) {
		return nil
	}
	escrowAddr := common.HexToAddress(escrowRole.Address)
	if escrowAddr == (common.Address{}) {
		return nil
	}
	return ensureEscrowAgentOnExistingTokens(ctx, escrowAddr)
}

func ensureEscrowAgentOnExistingTokens(ctx context.Context, escrowAddr common.Address) error {
	tokens, err := database.ListAllTokens(ctx)
	if err != nil {
		return fmt.Errorf("list existing tokens for escrow agent grant: %w", err)
	}
	var errs []error
	for _, tok := range tokens {
		if _, err := ensureEscrowAgentOnToken(ctx, common.HexToAddress(tok.Address), escrowAddr); err != nil {
			errs = append(errs, fmt.Errorf("grant escrow agent on token %s (%s): %w", tok.Symbol, tok.Address, err))
		}
	}
	return errors.Join(errs...)
}

func ensureEscrowAgentOnToken(ctx context.Context, tokenAddr, escrowAddr common.Address) (bool, error) {
	tokenInstance, err := contracts.NewToken(tokenAddr, globals.EthClient)
	if err != nil {
		return false, fmt.Errorf("bind token %s: %w", tokenAddr.Hex(), err)
	}

	isAgent, err := tokenInstance.IsAgent(&bind.CallOpts{Context: ctx}, escrowAddr)
	if err != nil {
		return false, fmt.Errorf("check escrow agent on token %s: %w", tokenAddr.Hex(), err)
	}
	if isAgent {
		return false, nil
	}

	logger.LogInfo("💌 Granting TokenAgent role to DvP escrow %s on token %s...", escrowAddr.Hex(), tokenAddr.Hex())
	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return tokenInstance.AddAgent(auth, escrowAddr)
	})
	if err != nil {
		return false, fmt.Errorf("add escrow agent on token %s: %w", tokenAddr.Hex(), err)
	}

	deployedTx, err := utils.WaitDeployedTransaction(ctx, tx, false)
	if err != nil {
		return false, fmt.Errorf("wait add escrow agent on token %s: %w", tokenAddr.Hex(), err)
	}

	if err := database.InsertEthTransaction(
		ctx,
		deployedTx.Tx.Hash().Hex(),
		txNameAddEscrowTokenAgent,
		deployedTx.ToAddressHex(),
		deployedTx.BlockNumber.Int64(),
		big.Int{},
	); err != nil {
		return false, fmt.Errorf("trace add escrow agent on token %s: %w", tokenAddr.Hex(), err)
	}

	return true, nil
}

func ensureDvPEscrowContract(ctx context.Context, treasuryAddr common.Address) (common.Address, *contracts.TookenDvPEscrow, error) {
	existingEscrow, err := database.GetContractRoleByName(ctx, globals.DvPEscrowName)
	if err != nil && !errors.Is(err, database.ErrContractRoleNotFound) {
		return common.Address{}, nil, fmt.Errorf("read %s role: %w", globals.DvPEscrowName, err)
	}

	if errors.Is(err, database.ErrContractRoleNotFound) {
		logger.LogInfo("💌 Deploying TookenDvPEscrow singleton...")

		var escrowAddr common.Address
		tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
			if auth.Nonce != nil && crypto.CreateAddress(auth.From, auth.Nonce.Uint64()) == treasuryAddr {
				return nil, fmt.Errorf("%w: feeTreasuryAddress must not equal the deployed DvP escrow address", ErrInvalidDvPEscrowInput)
			}
			var deployTx *types.Transaction
			var derr error
			// Deploy with the backend signer as initialOwner so it can execute the
			// subsequent setAllowedPaymentToken calls before handing ownership over.
			escrowAddr, deployTx, _, derr = contracts.DeployTookenDvPEscrow(
				auth,
				globals.EthClient,
				auth.From,
				auth.From,
				treasuryAddr,
			)
			return deployTx, derr
		})
		if err != nil {
			return common.Address{}, nil, fmt.Errorf("deploy DvP escrow: %w", err)
		}

		deployedTx, err := utils.WaitDeployedTransaction(ctx, tx, true)
		if err != nil {
			return common.Address{}, nil, fmt.Errorf("wait DvP escrow deployment: %w", err)
		}

		deployTxHash := deployedTx.Tx.Hash().Hex()
		logger.LogInfo("📬 TookenDvPEscrow deployed at %s", escrowAddr.Hex())

		if err := database.InsertEthTransaction(
			ctx,
			deployTxHash,
			globals.DvPEscrowName,
			deployedTx.ToAddressHex(),
			deployedTx.BlockNumber.Int64(),
			big.Int{},
		); err != nil {
			return common.Address{}, nil, fmt.Errorf("trace DvP escrow deployment: %w", err)
		}

		if _, err := database.InsertContractRole(ctx, deployTxHash, escrowAddr.Hex(), globals.DvPEscrowName); err != nil {
			return common.Address{}, nil, fmt.Errorf("record %s role: %w", globals.DvPEscrowName, err)
		}

		if _, err := database.InsertContractRole(ctx, deployTxHash, treasuryAddr.Hex(), globals.TookenTreasuryName); err != nil {
			return common.Address{}, nil, fmt.Errorf("record %s role: %w", globals.TookenTreasuryName, err)
		}

		// Seed the block watcher cursor just before the deployment block so the
		// first catch-up scan always covers every event emitted since deployment.
		if deployedTx.BlockNumber.Uint64() > 0 {
			if chainID, chainErr := globals.EthClient.ChainID(ctx); chainErr == nil && chainID != nil {
				_ = database.UpsertChainCursor(ctx, dvpCursorName, chainID.Int64(), escrowAddr.Hex(), deployedTx.BlockNumber.Uint64()-1)
			}
		}

		escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
		if err != nil {
			return common.Address{}, nil, fmt.Errorf("bind DvP escrow: %w", err)
		}

		return escrowAddr, escrow, nil
	}

	escrowAddr := common.HexToAddress(existingEscrow.Address)
	if treasuryAddr == escrowAddr {
		return common.Address{}, nil, fmt.Errorf(
			"%w: feeTreasuryAddress must not equal DvP escrow address %s",
			ErrInvalidDvPEscrowInput,
			escrowAddr.Hex(),
		)
	}
	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
	if err != nil {
		return common.Address{}, nil, fmt.Errorf("bind existing DvP escrow at %s: %w", escrowAddr.Hex(), err)
	}

	onChainTreasury, err := escrow.FeeTreasury(&bind.CallOpts{Context: ctx})
	if err != nil {
		return common.Address{}, nil, fmt.Errorf("read DvP escrow fee treasury: %w", err)
	}
	if onChainTreasury != treasuryAddr {
		return common.Address{}, nil, fmt.Errorf(
			"verify fee treasury: on-chain address %s does not match requested %s",
			onChainTreasury.Hex(),
			treasuryAddr.Hex(),
		)
	}

	existingTreasury, err := database.GetContractRoleByName(ctx, globals.TookenTreasuryName)
	if errors.Is(err, database.ErrContractRoleNotFound) {
		deployTxHash, err := database.GetContractRoleTxHashByName(ctx, globals.DvPEscrowName)
		if err != nil {
			return common.Address{}, nil, fmt.Errorf("read %s deployment hash: %w", globals.DvPEscrowName, err)
		}
		if _, err := database.InsertContractRole(ctx, deployTxHash, treasuryAddr.Hex(), globals.TookenTreasuryName); err != nil {
			return common.Address{}, nil, fmt.Errorf("restore %s role: %w", globals.TookenTreasuryName, err)
		}
	} else if err != nil {
		return common.Address{}, nil, fmt.Errorf("read %s role: %w", globals.TookenTreasuryName, err)
	} else if common.HexToAddress(existingTreasury.Address) != treasuryAddr {
		return common.Address{}, nil, fmt.Errorf(
			"verify %s role: recorded address %s does not match requested %s",
			globals.TookenTreasuryName,
			existingTreasury.Address,
			treasuryAddr.Hex(),
		)
	}

	seedDvPCursorIfMissing(ctx, escrowAddr)

	return escrowAddr, escrow, nil
}

func seedDvPCursorIfMissing(ctx context.Context, escrowAddr common.Address) {
	if globals.EthClient == nil {
		return
	}
	_, hasCursor, err := database.GetChainCursor(ctx, dvpCursorName)
	if err != nil || hasCursor {
		return
	}
	deployTxHash, err := database.GetContractRoleTxHashByName(ctx, globals.DvPEscrowName)
	if err != nil || deployTxHash == "" {
		return
	}
	receipt, err := globals.EthClient.TransactionReceipt(ctx, common.HexToHash(deployTxHash))
	if err != nil || receipt == nil || receipt.BlockNumber == nil || receipt.BlockNumber.Uint64() == 0 {
		return
	}
	if chainID, chainErr := globals.EthClient.ChainID(ctx); chainErr == nil && chainID != nil {
		_ = database.UpsertChainCursor(ctx, dvpCursorName, chainID.Int64(), escrowAddr.Hex(), receipt.BlockNumber.Uint64()-1)
	}
}

func ensureAllowedPaymentToken(
	ctx context.Context,
	escrow *contracts.TookenDvPEscrow,
	roleName string,
	txName string,
	label string,
	tokenAddr common.Address,
) error {
	existing, err := database.GetContractRoleByName(ctx, roleName)
	if err == nil {
		if common.HexToAddress(existing.Address) != tokenAddr {
			return fmt.Errorf(
				"allow %s: recorded %s (%s) does not match requested %s",
				label,
				roleName,
				existing.Address,
				tokenAddr.Hex(),
			)
		}
		allowed, err := escrow.AllowedPaymentTokens(&bind.CallOpts{Context: ctx}, tokenAddr)
		if err != nil {
			return fmt.Errorf("allow %s: check on-chain allow-list: %w", label, err)
		}
		if !allowed {
			return fmt.Errorf(
				"allow %s: %s is recorded as %s but not allow-listed on-chain",
				label,
				tokenAddr.Hex(),
				roleName,
			)
		}
		return nil
	}
	if !errors.Is(err, database.ErrContractRoleNotFound) {
		return fmt.Errorf("allow %s: read %s role: %w", label, roleName, err)
	}

	logger.LogInfo("💌 Allow-listing %s (%s) on TookenDvPEscrow...", label, tokenAddr.Hex())
	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return escrow.SetAllowedPaymentToken(auth, tokenAddr, true)
	})
	if err != nil {
		return fmt.Errorf("allow %s: %w", label, err)
	}

	deployedTx, err := utils.WaitDeployedTransaction(ctx, tx, false)
	if err != nil {
		return fmt.Errorf("allow %s: wait transaction: %w", label, err)
	}

	txHash := deployedTx.Tx.Hash().Hex()
	if err := database.InsertEthTransaction(
		ctx,
		txHash,
		txName,
		deployedTx.ToAddressHex(),
		deployedTx.BlockNumber.Int64(),
		big.Int{},
	); err != nil {
		return fmt.Errorf("allow %s: trace transaction: %w", label, err)
	}

	if _, err := database.InsertContractRole(ctx, txHash, tokenAddr.Hex(), roleName); err != nil {
		return fmt.Errorf("allow %s: record %s role: %w", label, roleName, err)
	}

	return nil
}

func ensureEscrowOwnershipTransfer(
	ctx context.Context,
	escrow *contracts.TookenDvPEscrow,
	signerAddr common.Address,
	targetOwner common.Address,
) error {
	callOpts := &bind.CallOpts{Context: ctx}

	currentOwner, err := escrow.Owner(callOpts)
	if err != nil {
		return fmt.Errorf("transfer ownership: read current owner: %w", err)
	}
	if currentOwner == targetOwner {
		return nil
	}

	pendingOwner, err := escrow.PendingOwner(callOpts)
	if err != nil {
		return fmt.Errorf("transfer ownership: read pending owner: %w", err)
	}

	if currentOwner != signerAddr {
		return fmt.Errorf(
			"transfer ownership: current owner %s is neither signer %s nor requested %s",
			currentOwner.Hex(),
			signerAddr.Hex(),
			targetOwner.Hex(),
		)
	}

	if pendingOwner == targetOwner {
		return nil
	}

	logger.LogInfo("💌 Initiating two-step ownership transfer of TookenDvPEscrow to %s...", targetOwner.Hex())
	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return escrow.TransferOwnership(auth, targetOwner)
	})
	if err != nil {
		return fmt.Errorf("transfer ownership: %w", err)
	}

	deployedTx, err := utils.WaitDeployedTransaction(ctx, tx, false)
	if err != nil {
		return fmt.Errorf("transfer ownership: wait transaction: %w", err)
	}

	if err := database.InsertEthTransaction(
		ctx,
		deployedTx.Tx.Hash().Hex(),
		txNameTransferEscrowOwnership,
		deployedTx.ToAddressHex(),
		deployedTx.BlockNumber.Int64(),
		big.Int{},
	); err != nil {
		return fmt.Errorf("transfer ownership: trace transaction: %w", err)
	}

	return nil
}
