package services

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strconv"
	"strings"
	"time"

	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rpc"
)

// ErrUnexpectedReceipt is returned when a transaction was mined with status 1
// (execution succeeded) but did not emit the contract event logs expected by the caller.
var ErrUnexpectedReceipt = errors.New("transaction succeeded on-chain without expected event logs")

var enforcedPauseSelectorHex = "0x" + hex.EncodeToString(crypto.Keccak256([]byte("EnforcedPause()"))[:4])

// IsDefinitiveChainRevert reports whether err came from a deterministic EVM
// contract execution revert during eth_call or eth_estimateGas, as opposed to
// a transient transport, timeout, nonce, gas-funding, operator-pause, or database error.
func IsDefinitiveChainRevert(err error) bool {
	if err == nil {
		return false
	}
	if dvpIsAmbiguousSendError(err) {
		return false
	}

	msg := strings.ToLower(err.Error())
	for _, nonRevert := range []string{
		"nonce too low",
		"nonce too high",
		"replacement transaction underpriced",
		"transaction underpriced",
		"already known",
		"insufficient funds",
		"rate limit",
		"too many requests",
		"connection refused",
		"connection reset",
		"header not found",
		"missing trie node",
		"enforcedpause",
		enforcedPauseSelectorHex,
		"pausable: paused",
		"fiattoken: paused",
	} {
		if strings.Contains(msg, nonRevert) {
			return false
		}
	}

	var dataErr rpc.DataError
	if errors.As(err, &dataErr) {
		revertHex := strings.ToLower(dvpExtractRevertHex(dataErr.ErrorData()))
		if strings.HasPrefix(revertHex, enforcedPauseSelectorHex) {
			return false
		}
		if len(revertHex) >= 10 {
			return true
		}
	}

	for _, marker := range []string{
		"execution reverted",
		"vm exception",
		"reverted with",
		"always failing transaction",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}

	var rpcErr rpc.Error
	if errors.As(err, &rpcErr) && rpcErr.ErrorCode() == 3 {
		return true
	}

	return false
}

// HasEscrowDeposit reads TookenDvPEscrow.getDeposit for orderRef. When the
// Ethereum client or DVP_ESCROW contract role is not configured, it returns
// (0, false, nil) so legacy off-chain orders proceed unaffected.
func (s *Service) HasEscrowDeposit(ctx context.Context, orderRef string) (status uint8, exists bool, err error) {
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil {
		return 0, false, err
	}
	if globals.EthClient == nil {
		return 0, false, nil
	}

	role, err := dvpLookupContractRole(ctx, globals.DvPEscrowName)
	if err != nil {
		if errors.Is(err, database.ErrContractRoleNotFound) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("look up %s contract role: %w", globals.DvPEscrowName, err)
	}
	if !common.IsHexAddress(role.Address) {
		return 0, false, nil
	}
	escrowAddr := common.HexToAddress(role.Address)
	if escrowAddr == (common.Address{}) {
		return 0, false, nil
	}

	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
	if err != nil {
		return 0, false, fmt.Errorf("bind TookenDvPEscrow at %s: %w", escrowAddr.Hex(), err)
	}

	dep, err := escrow.GetDeposit(&bind.CallOpts{Context: ctx}, orderKey)
	if err != nil {
		return 0, false, fmt.Errorf("read escrow deposit for order %s: %w", strings.TrimSpace(orderRef), err)
	}

	return dep.Status, dep.Status != 0, nil
}

const (
	dvpOutcomeLogWindowBlocks uint64 = 2_000
	dvpOutcomeLogMaxScanSpan  uint64 = 50_000
)

// InspectConfirmedEscrowDeposit reads TookenDvPEscrow.getDeposit at the
// confirmation-gated height as well as at chain tip, and resolves the canonical
// Settled/Refunded/EmergencyReclaimed log coordinates when confirmedStatus is 2 or 3.
func (s *Service) InspectConfirmedEscrowDeposit(
	ctx context.Context,
	orderRef string,
) (confirmedStatus, latestStatus uint8, exists bool, eventTxHash string, eventLogIndex *int, err error) {
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil {
		return 0, 0, false, "", nil, err
	}
	if globals.EthClient == nil {
		return 0, 0, false, "", nil, nil
	}

	role, err := dvpLookupContractRole(ctx, globals.DvPEscrowName)
	if err != nil {
		if errors.Is(err, database.ErrContractRoleNotFound) {
			return 0, 0, false, "", nil, nil
		}
		return 0, 0, false, "", nil, fmt.Errorf("look up %s contract role: %w", globals.DvPEscrowName, err)
	}
	if !common.IsHexAddress(role.Address) {
		return 0, 0, false, "", nil, nil
	}
	escrowAddr := common.HexToAddress(role.Address)
	if escrowAddr == (common.Address{}) {
		return 0, 0, false, "", nil, nil
	}

	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
	if err != nil {
		return 0, 0, false, "", nil, fmt.Errorf("bind TookenDvPEscrow at %s: %w", escrowAddr.Hex(), err)
	}

	chainID, err := globals.EthClient.ChainID(ctx)
	if err != nil {
		return 0, 0, false, "", nil, fmt.Errorf("read chain ID for deposit inspection: %w", err)
	}
	latest, err := globals.EthClient.BlockNumber(ctx)
	if err != nil {
		return 0, 0, false, "", nil, fmt.Errorf("read latest block for deposit inspection: %w", err)
	}

	reqConf := confirmationsForChain(chainID.Int64())
	var confirmedBlock uint64
	if latest > reqConf {
		confirmedBlock = latest - reqConf
	}

	depLatest, err := escrow.GetDeposit(&bind.CallOpts{Context: ctx}, orderKey)
	if err != nil {
		return 0, 0, false, "", nil, fmt.Errorf("read latest escrow deposit for order %s: %w", strings.TrimSpace(orderRef), err)
	}

	depConfirmed := depLatest
	if reqConf > 0 {
		depConfirmed, err = escrow.GetDeposit(&bind.CallOpts{
			Context:     ctx,
			BlockNumber: new(big.Int).SetUint64(confirmedBlock),
		}, orderKey)
		if err != nil {
			return 0, 0, false, "", nil, fmt.Errorf("read confirmed escrow deposit for order %s: %w", strings.TrimSpace(orderRef), err)
		}
	}

	confirmedStatus = depConfirmed.Status
	latestStatus = depLatest.Status
	exists = confirmedStatus != 0 || latestStatus != 0

	if confirmedStatus == 2 || confirmedStatus == 3 {
		eventTxHash, eventLogIndex, err = dvpFindConfirmedOrderOutcomeLog(ctx, escrowAddr, orderKey, confirmedStatus, confirmedBlock)
		if err != nil {
			return 0, 0, false, "", nil, err
		}
	}

	return confirmedStatus, latestStatus, exists, eventTxHash, eventLogIndex, nil
}

func dvpFindConfirmedOrderOutcomeLog(
	ctx context.Context,
	escrowAddr common.Address,
	orderKey [32]byte,
	status uint8,
	confirmedBlock uint64,
) (string, *int, error) {
	filterer, err := contracts.NewTookenDvPEscrowFilterer(escrowAddr, globals.EthClient)
	if err != nil {
		return "", nil, fmt.Errorf("bind escrow filterer at %s: %w", escrowAddr.Hex(), err)
	}

	var floor uint64
	if confirmedBlock > dvpOutcomeLogMaxScanSpan {
		floor = confirmedBlock - dvpOutcomeLogMaxScanSpan
	}

	end := confirmedBlock
	for {
		var start uint64
		if end > dvpOutcomeLogWindowBlocks-1 {
			start = end - (dvpOutcomeLogWindowBlocks - 1)
		}
		if start < floor {
			start = floor
		}

		endCopy := end
		opts := &bind.FilterOpts{
			Start:   start,
			End:     &endCopy,
			Context: ctx,
		}

		txHash, logIdx, found, scanErr := dvpScanOutcomeWindow(filterer, opts, orderKey, status)
		if scanErr != nil {
			return "", nil, scanErr
		}
		if found {
			return txHash, logIdx, nil
		}

		if start <= floor || start == 0 {
			break
		}
		end = start - 1
	}

	return "", nil, nil
}

func dvpScanOutcomeWindow(
	filterer *contracts.TookenDvPEscrowFilterer,
	opts *bind.FilterOpts,
	orderKey [32]byte,
	status uint8,
) (string, *int, bool, error) {
	keys := [][32]byte{orderKey}
	if status == 2 {
		it, err := filterer.FilterSettled(opts, keys, nil)
		if err != nil {
			return "", nil, false, fmt.Errorf("filter Settled logs [%d..%d]: %w", opts.Start, *opts.End, err)
		}
		defer it.Close()

		var match *types.Log
		for it.Next() {
			if !it.Event.Raw.Removed {
				raw := it.Event.Raw
				match = &raw
			}
		}
		if err := it.Error(); err != nil {
			return "", nil, false, fmt.Errorf("iterate Settled logs: %w", err)
		}
		if match != nil {
			idx := int(match.Index)
			return match.TxHash.Hex(), &idx, true, nil
		}
		return "", nil, false, nil
	}

	var best *types.Log
	itRef, err := filterer.FilterRefunded(opts, keys, nil)
	if err != nil {
		return "", nil, false, fmt.Errorf("filter Refunded logs [%d..%d]: %w", opts.Start, *opts.End, err)
	}
	for itRef.Next() {
		if !itRef.Event.Raw.Removed {
			raw := itRef.Event.Raw
			best = &raw
		}
	}
	refErr := itRef.Error()
	_ = itRef.Close()
	if refErr != nil {
		return "", nil, false, fmt.Errorf("iterate Refunded logs: %w", refErr)
	}

	itEmg, err := filterer.FilterEmergencyReclaimed(opts, keys, nil)
	if err != nil {
		return "", nil, false, fmt.Errorf("filter EmergencyReclaimed logs [%d..%d]: %w", opts.Start, *opts.End, err)
	}
	for itEmg.Next() {
		if !itEmg.Event.Raw.Removed {
			raw := itEmg.Event.Raw
			if best == nil || raw.BlockNumber > best.BlockNumber || (raw.BlockNumber == best.BlockNumber && raw.Index > best.Index) {
				best = &raw
			}
		}
	}
	emgErr := itEmg.Error()
	_ = itEmg.Close()
	if emgErr != nil {
		return "", nil, false, fmt.Errorf("iterate EmergencyReclaimed logs: %w", emgErr)
	}

	if best != nil {
		idx := int(best.Index)
		return best.TxHash.Hex(), &idx, true, nil
	}
	return "", nil, false, nil
}

// ReconcileNonIdempotentTx decides whether a previously recorded non-idempotent
// transaction (manual share mint or reversal burn) has been provably excluded
// by a confirmed advance of the operator EOA's nonce. When the nonce has not
// advanced past txNonce at confirmed depth, it re-broadcasts rawTx (if stored)
// and returns excluded=false so the caller never signs a second mint or burn.
func (s *Service) ReconcileNonIdempotentTx(
	ctx context.Context,
	txHash string,
	txNonce *uint64,
	rawTx []byte,
) (excluded bool, err error) {
	hash, err := dvpParseTxHash(txHash)
	if err != nil {
		return false, err
	}
	if globals.EthClient == nil {
		return false, errors.New("ethereum client is not initialized")
	}

	privKey, err := utils.OperatorPrivateKey()
	if err != nil {
		return false, fmt.Errorf("load operator signer key: %w", err)
	}
	signer := crypto.PubkeyToAddress(privKey.PublicKey)

	lookupCtx, cancel := context.WithTimeout(ctx, mintLookupTimeout)
	defer cancel()

	chainID, err := globals.EthClient.ChainID(lookupCtx)
	if err != nil {
		return false, fmt.Errorf("read chain ID for nonce reconciliation: %w", err)
	}
	latest, err := globals.EthClient.BlockNumber(lookupCtx)
	if err != nil {
		return false, fmt.Errorf("read latest block for nonce reconciliation: %w", err)
	}

	reqConf := confirmationsForChain(chainID.Int64())
	var confirmedNum uint64
	if latest > reqConf {
		confirmedNum = latest - reqConf
	}
	confirmedBig := new(big.Int).SetUint64(confirmedNum)

	if txNonce != nil {
		confirmedHdr, hdrErr := globals.EthClient.HeaderByNumber(lookupCtx, confirmedBig)
		if hdrErr != nil {
			return false, fmt.Errorf("read confirmed header %d: %w", confirmedNum, hdrErr)
		}

		confirmedNonce, nErr := globals.EthClient.NonceAt(lookupCtx, signer, confirmedBig)
		if nErr != nil {
			return false, fmt.Errorf("read confirmed nonce at block %d: %w", confirmedNum, nErr)
		}

		if confirmedNonce > *txNonce {
			rc, rErr := globals.EthClient.TransactionReceipt(lookupCtx, hash)
			if rErr == nil && rc != nil {
				// The transaction itself mined; let the caller inspect its receipt.
				return false, nil
			}
			if rErr != nil && !errors.Is(rErr, ethereum.NotFound) {
				return false, fmt.Errorf("check receipt of %s after nonce advance: %w", hash.Hex(), rErr)
			}

			recheckHdr, hErr := globals.EthClient.HeaderByNumber(lookupCtx, confirmedBig)
			if hErr != nil {
				return false, fmt.Errorf("re-verify confirmed header %d: %w", confirmedNum, hErr)
			}
			if recheckHdr.Hash() != confirmedHdr.Hash() {
				return false, errors.New("confirmed chain tip shifted during nonce reconciliation")
			}

			// A different transaction consumed *txNonce at a confirmed height,
			// so hash can never be mined on this canonical chain.
			return true, nil
		}
	}

	// Nonce is not yet consumed at confirmed depth (or legacy row has no nonce):
	// if the node does not already know the transaction and we have its raw bytes,
	// re-broadcast the exact signed payload idempotently.
	if _, _, kErr := globals.EthClient.TransactionByHash(lookupCtx, hash); errors.Is(kErr, ethereum.NotFound) && len(rawTx) > 0 {
		var signedTx types.Transaction
		if decErr := signedTx.UnmarshalBinary(rawTx); decErr != nil {
			return false, fmt.Errorf("decode stored raw transaction %s: %w", hash.Hex(), decErr)
		}
		if signedTx.Hash() != hash {
			return false, fmt.Errorf("stored raw transaction hash %s does not match %s", signedTx.Hash().Hex(), hash.Hex())
		}
		if sendErr := globals.EthClient.SendTransaction(lookupCtx, &signedTx); sendErr != nil {
			lower := strings.ToLower(sendErr.Error())
			if !strings.Contains(lower, "already known") &&
				!strings.Contains(lower, "known transaction") &&
				!strings.Contains(lower, "nonce too low") {
				return false, fmt.Errorf("re-broadcast stored transaction %s: %w", hash.Hex(), sendErr)
			}
		}
	}

	return false, nil
}

// IsTransactionKnown reports whether txHash is currently present in the node's
// mempool or in a mined block. Operators use it alongside a staleness window to
// distinguish a still-pending transaction from a phantom or evicted hash.
func (s *Service) IsTransactionKnown(ctx context.Context, txHash string) (bool, error) {
	hash, err := dvpParseTxHash(txHash)
	if err != nil {
		return false, err
	}
	if globals.EthClient == nil {
		return false, errors.New("ethereum client is not initialized")
	}

	lookupCtx, cancel := context.WithTimeout(ctx, mintLookupTimeout)
	defer cancel()

	_, _, err = globals.EthClient.TransactionByHash(lookupCtx, hash)
	if err != nil {
		if errors.Is(err, ethereum.NotFound) {
			return false, nil
		}
		return false, fmt.Errorf("check transaction %s presence: %w", hash.Hex(), err)
	}
	return true, nil
}

// SendSettleOrder signs TookenDvPEscrow.settle(orderKey), persists its hash
// through record before broadcasting, and submits the transaction. When gas
// estimation reverts on-chain, sent is false and definitiveRevert is true.
func (s *Service) SendSettleOrder(
	ctx context.Context,
	orderRef string,
	record func(txHash string) error,
) (txHash string, sent bool, definitiveRevert bool, err error) {
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil {
		return "", false, false, err
	}
	if record == nil {
		return "", false, false, errors.New("SendSettleOrder requires a record callback")
	}
	if globals.EthClient == nil {
		return "", false, false, fmt.Errorf("%w: ethereum client is not initialized", ErrDvPEscrowNotConfigured)
	}

	escrowAddr, err := dvpResolveRequiredRole(ctx, globals.DvPEscrowName)
	if err != nil {
		return "", false, false, err
	}

	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
	if err != nil {
		return "", false, false, fmt.Errorf("bind TookenDvPEscrow at %s: %w", escrowAddr.Hex(), err)
	}

	logger.LogInfo("🚀 Signing DvP settlement for order [%s] on escrow [%s]...", strings.TrimSpace(orderRef), escrowAddr.Hex())
	_, err = utils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
		opts.NoSend = true

		tx, buildErr := escrow.Settle(opts, orderKey)
		if buildErr != nil {
			if IsDefinitiveChainRevert(buildErr) && !dvpIsEscrowOrDepositTokenPaused(ctx, escrow, orderKey) {
				definitiveRevert = true
			}
			return nil, fmt.Errorf("sign settle transaction: %w", buildErr)
		}

		txHash = tx.Hash().Hex()
		if recErr := record(txHash); recErr != nil {
			return tx, fmt.Errorf("record settle hash %s before sending: %w", txHash, recErr)
		}

		if sendErr := globals.EthClient.SendTransaction(opts.Context, tx); sendErr != nil {
			maySent, finalErr := dvpConfirmSendOutcome(ctx, tx.Hash(), "settle", sendErr)
			sent = maySent
			if finalErr != nil {
				return tx, finalErr
			}
		}

		sent = true
		return tx, nil
	})
	if err != nil {
		return txHash, sent, definitiveRevert, err
	}

	logger.LogInfo("⏳ DvP settlement [%s] broadcast for order [%s]", txHash, strings.TrimSpace(orderRef))
	return txHash, true, false, nil
}

// DiagnoseFailedSettle inspects a settlement whose mined receipt had status 0
// to determine whether the deposit is still active and blocked by a permanent
// compliance/quote revert, as opposed to an operator pause or transient condition.
func (s *Service) DiagnoseFailedSettle(ctx context.Context, orderRef string) (definitiveRevert bool, reason string) {
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil || globals.EthClient == nil {
		return false, ""
	}

	diagCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mintLookupTimeout)
	defer cancel()

	escrowAddr, err := dvpResolveRequiredRole(diagCtx, globals.DvPEscrowName)
	if err != nil {
		return false, ""
	}
	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
	if err != nil {
		return false, ""
	}

	callOpts := &bind.CallOpts{Context: diagCtx}
	if paused, err := escrow.Paused(callOpts); err != nil || paused {
		if paused {
			return false, "escrow contract is paused"
		}
		return false, ""
	}

	dep, err := escrow.GetDeposit(callOpts, orderKey)
	if err != nil {
		return false, ""
	}
	if dep.Status != 1 {
		return false, fmt.Sprintf("escrow deposit status is %d", dep.Status)
	}

	if dep.SecurityToken != (common.Address{}) {
		if tok, tokErr := contracts.NewToken(dep.SecurityToken, globals.EthClient); tokErr == nil {
			if tokPaused, pErr := tok.Paused(callOpts); pErr != nil || tokPaused {
				if tokPaused {
					return false, "security token is paused"
				}
				return false, ""
			}
		}
	}

	parsedABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		return false, ""
	}
	callData, err := parsedABI.Pack("settle", orderKey)
	if err != nil {
		return false, ""
	}

	_, callErr := globals.EthClient.CallContract(diagCtx, ethereum.CallMsg{
		From: utils.GetEthFrom(),
		To:   &escrowAddr,
		Data: callData,
	}, nil)
	if callErr != nil && IsDefinitiveChainRevert(callErr) {
		return true, callErr.Error()
	}
	return false, ""
}

// SettleReceipt waits for a settlement transaction and verifies both the
// security token Transfer(0x0 -> wallet, sharesAmount) and TookenDvPEscrow
// Settled(orderKey, wallet, ...) logs.
func (s *Service) SettleReceipt(
	ctx context.Context,
	txHash, orderRef, tokenAddress, wallet string,
	shares int,
) (found bool, succeeded bool, err error) {
	hash, err := dvpParseTxHash(txHash)
	if err != nil {
		return false, false, err
	}
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil {
		return false, false, err
	}
	tokenAddr, walletAddr, err := dvpValidateShareTarget(tokenAddress, wallet, shares)
	if err != nil {
		return false, false, err
	}
	if globals.EthClient == nil {
		return false, false, fmt.Errorf("%w: ethereum client is not initialized", ErrDvPEscrowNotConfigured)
	}

	escrowAddr, err := dvpResolveRequiredRole(ctx, globals.DvPEscrowName)
	if err != nil {
		return false, false, err
	}

	tok, err := dvpFindToken(ctx, tokenAddr)
	if err != nil {
		return false, false, fmt.Errorf("look up token %s: %w", tokenAddr.Hex(), err)
	}
	expectedShares, err := sharesToBaseUnits(strconv.Itoa(shares), int(tok.NbDecimal))
	if err != nil {
		return false, false, err
	}

	receipt, mined, err := dvpWaitForReceipt(ctx, hash)
	if err != nil || !mined {
		return mined, false, err
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		return true, false, nil
	}

	tokenFilterer, err := contracts.NewTokenFilterer(tokenAddr, globals.EthClient)
	if err != nil {
		return true, false, fmt.Errorf("bind token filterer at %s: %w", tokenAddr.Hex(), err)
	}
	escrowFilterer, err := contracts.NewTookenDvPEscrowFilterer(escrowAddr, globals.EthClient)
	if err != nil {
		return true, false, fmt.Errorf("bind escrow filterer at %s: %w", escrowAddr.Hex(), err)
	}

	var hasTransfer, hasSettled bool
	for _, entry := range receipt.Logs {
		if entry == nil {
			continue
		}
		if entry.Address == tokenAddr {
			transfer, parseErr := tokenFilterer.ParseTransfer(*entry)
			if parseErr == nil &&
				transfer.From == (common.Address{}) &&
				transfer.To == walletAddr &&
				transfer.Value != nil &&
				transfer.Value.Cmp(expectedShares) == 0 {
				hasTransfer = true
			}
		}
		if entry.Address == escrowAddr {
			settled, parseErr := escrowFilterer.ParseSettled(*entry)
			if parseErr == nil &&
				settled.OrderKey == orderKey &&
				settled.Payer == walletAddr &&
				settled.SharesAmount != nil &&
				settled.SharesAmount.Cmp(expectedShares) == 0 {
				hasSettled = true
			}
		}
	}

	if !hasTransfer || !hasSettled {
		logger.LogWarn("⚠️ Settlement %s succeeded without expected Settled and Transfer logs for order %s", hash.Hex(), strings.TrimSpace(orderRef))
		return true, false, fmt.Errorf("%w: settlement %s missing expected Settled/Transfer logs for order %s", ErrUnexpectedReceipt, hash.Hex(), strings.TrimSpace(orderRef))
	}

	if traceErr := dvpInsertEthTx(
		ctx,
		hash.Hex(),
		"DVP_SETTLE",
		escrowAddr.Hex(),
		receipt.BlockNumber.Int64(),
		big.Int{},
	); traceErr != nil {
		logger.LogWarn("⚠️ Settlement %s verified on-chain, but eth_transaction trace failed: %v", hash.Hex(), traceErr)
	}

	return true, true, nil
}

// SendRefundOrder signs TookenDvPEscrow.refund(orderKey), persists its hash
// through record before broadcasting, and submits the transaction.
func (s *Service) SendRefundOrder(
	ctx context.Context,
	orderRef string,
	record func(txHash string) error,
) (txHash string, sent bool, err error) {
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil {
		return "", false, err
	}
	if record == nil {
		return "", false, errors.New("SendRefundOrder requires a record callback")
	}
	if globals.EthClient == nil {
		return "", false, fmt.Errorf("%w: ethereum client is not initialized", ErrDvPEscrowNotConfigured)
	}

	escrowAddr, err := dvpResolveRequiredRole(ctx, globals.DvPEscrowName)
	if err != nil {
		return "", false, err
	}

	escrow, err := contracts.NewTookenDvPEscrow(escrowAddr, globals.EthClient)
	if err != nil {
		return "", false, fmt.Errorf("bind TookenDvPEscrow at %s: %w", escrowAddr.Hex(), err)
	}

	logger.LogInfo("🚀 Signing DvP refund for order [%s] on escrow [%s]...", strings.TrimSpace(orderRef), escrowAddr.Hex())
	_, err = utils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
		opts.NoSend = true

		tx, buildErr := escrow.Refund(opts, orderKey)
		if buildErr != nil {
			return nil, fmt.Errorf("sign refund transaction: %w", buildErr)
		}

		txHash = tx.Hash().Hex()
		if recErr := record(txHash); recErr != nil {
			return tx, fmt.Errorf("record refund hash %s before sending: %w", txHash, recErr)
		}

		if sendErr := globals.EthClient.SendTransaction(opts.Context, tx); sendErr != nil {
			maySent, finalErr := dvpConfirmSendOutcome(ctx, tx.Hash(), "refund", sendErr)
			sent = maySent
			if finalErr != nil {
				return tx, finalErr
			}
		}

		sent = true
		return tx, nil
	})
	if err != nil {
		return txHash, sent, err
	}

	logger.LogInfo("⏳ DvP refund [%s] broadcast for order [%s]", txHash, strings.TrimSpace(orderRef))
	return txHash, true, nil
}

// RefundReceipt waits for a refund transaction and verifies the TookenDvPEscrow
// Refunded(orderKey, wallet, totalAmount) event log.
func (s *Service) RefundReceipt(
	ctx context.Context,
	txHash, orderRef, wallet string,
) (found bool, succeeded bool, err error) {
	hash, err := dvpParseTxHash(txHash)
	if err != nil {
		return false, false, err
	}
	orderKey, err := utils.OrderKeyFromReference(orderRef)
	if err != nil {
		return false, false, err
	}
	var walletAddr common.Address
	if strings.TrimSpace(wallet) != "" {
		walletAddr, err = dvpParseNonZeroAddress("investor wallet", wallet)
		if err != nil {
			return false, false, err
		}
	}
	if globals.EthClient == nil {
		return false, false, fmt.Errorf("%w: ethereum client is not initialized", ErrDvPEscrowNotConfigured)
	}

	escrowAddr, err := dvpResolveRequiredRole(ctx, globals.DvPEscrowName)
	if err != nil {
		return false, false, err
	}

	receipt, mined, err := dvpWaitForReceipt(ctx, hash)
	if err != nil || !mined {
		return mined, false, err
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		return true, false, nil
	}

	escrowFilterer, err := contracts.NewTookenDvPEscrowFilterer(escrowAddr, globals.EthClient)
	if err != nil {
		return true, false, fmt.Errorf("bind escrow filterer at %s: %w", escrowAddr.Hex(), err)
	}

	var hasRefunded bool
	for _, entry := range receipt.Logs {
		if entry == nil || entry.Address != escrowAddr {
			continue
		}
		refunded, parseErr := escrowFilterer.ParseRefunded(*entry)
		if parseErr == nil &&
			refunded.OrderKey == orderKey &&
			(walletAddr == (common.Address{}) || refunded.Payer == walletAddr) &&
			refunded.TotalAmount != nil &&
			refunded.TotalAmount.Sign() > 0 {
			hasRefunded = true
			break
		}
	}

	if !hasRefunded {
		logger.LogWarn("⚠️ Refund %s succeeded without expected Refunded log for order %s", hash.Hex(), strings.TrimSpace(orderRef))
		return true, false, fmt.Errorf("%w: refund %s missing expected Refunded log for order %s", ErrUnexpectedReceipt, hash.Hex(), strings.TrimSpace(orderRef))
	}

	if traceErr := dvpInsertEthTx(
		ctx,
		hash.Hex(),
		"DVP_REFUND",
		escrowAddr.Hex(),
		receipt.BlockNumber.Int64(),
		big.Int{},
	); traceErr != nil {
		logger.LogWarn("⚠️ Refund %s verified on-chain, but eth_transaction trace failed: %v", hash.Hex(), traceErr)
	}

	return true, true, nil
}

// MintTokenReceipt waits for a security-token mint transaction at confirmation
// depth and verifies the exact Transfer(0x0 -> wallet, sharesInBaseUnits) log
// on tokenAddress. A status-1 receipt missing that log returns ErrUnexpectedReceipt
// so callers never mistake a non-mint transaction for a clean revert.
func (s *Service) MintTokenReceipt(
	ctx context.Context,
	txHash, tokenAddress, wallet string,
	shares int,
) (found bool, succeeded bool, err error) {
	hash, err := dvpParseTxHash(txHash)
	if err != nil {
		return false, false, err
	}
	tokenAddr, walletAddr, err := dvpValidateShareTarget(tokenAddress, wallet, shares)
	if err != nil {
		return false, false, err
	}
	if globals.EthClient == nil {
		return false, false, errors.New("ethereum client is not initialized")
	}

	tok, err := dvpFindToken(ctx, tokenAddr)
	if err != nil {
		return false, false, fmt.Errorf("look up token %s: %w", tokenAddr.Hex(), err)
	}
	expectedAmount, err := sharesToBaseUnits(strconv.Itoa(shares), int(tok.NbDecimal))
	if err != nil {
		return false, false, err
	}

	receipt, mined, err := dvpWaitForReceipt(ctx, hash)
	if err != nil || !mined {
		return mined, false, err
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		return true, false, nil
	}

	tokenFilterer, err := contracts.NewTokenFilterer(tokenAddr, globals.EthClient)
	if err != nil {
		return true, false, fmt.Errorf("bind token filterer at %s: %w", tokenAddr.Hex(), err)
	}

	var minted bool
	for _, entry := range receipt.Logs {
		if entry == nil || entry.Address != tokenAddr {
			continue
		}
		transfer, parseErr := tokenFilterer.ParseTransfer(*entry)
		if parseErr == nil &&
			transfer.From == (common.Address{}) &&
			transfer.To == walletAddr &&
			transfer.Value != nil &&
			transfer.Value.Cmp(expectedAmount) == 0 {
			minted = true
			break
		}
	}

	if !minted {
		logger.LogWarn("⚠️ Mint %s succeeded without expected Transfer log of %d shares to %s on %s",
			hash.Hex(), shares, walletAddr.Hex(), tokenAddr.Hex())
		return true, false, fmt.Errorf("%w: mint %s missing expected Transfer log of %d shares to %s on %s",
			ErrUnexpectedReceipt, hash.Hex(), shares, walletAddr.Hex(), tokenAddr.Hex())
	}

	return true, true, nil
}

// SendBurnShares signs Token.burn(wallet, sharesInBaseUnits), persists its hash
// through record before broadcasting, and submits the transaction.
func (s *Service) SendBurnShares(
	ctx context.Context,
	tokenAddress, wallet string,
	shares int,
	record func(txHash string) error,
) (txHash string, sent bool, err error) {
	if record == nil {
		return "", false, errors.New("SendBurnShares requires a record callback")
	}
	return s.SendBurnSharesWithRawTx(ctx, tokenAddress, wallet, shares, func(txHash string, _ uint64, _ []byte) error {
		return record(txHash)
	})
}

// SendBurnSharesWithRawTx signs Token.burn(wallet, sharesInBaseUnits), persists
// its hash, signer nonce, and raw RLP-encoded bytes through record before
// broadcasting, and treats any ambiguous network failure as potentially sent.
func (s *Service) SendBurnSharesWithRawTx(
	ctx context.Context,
	tokenAddress, wallet string,
	shares int,
	record func(txHash string, nonce uint64, rawTx []byte) error,
) (txHash string, sent bool, err error) {
	tokenAddr, walletAddr, err := dvpValidateShareTarget(tokenAddress, wallet, shares)
	if err != nil {
		return "", false, err
	}
	if record == nil {
		return "", false, errors.New("SendBurnShares requires a record callback")
	}
	if globals.EthClient == nil {
		return "", false, errors.New("ethereum client is not initialized")
	}

	tok, err := dvpFindToken(ctx, tokenAddr)
	if err != nil {
		return "", false, fmt.Errorf("look up token %s: %w", tokenAddr.Hex(), err)
	}
	amount, err := sharesToBaseUnits(strconv.Itoa(shares), int(tok.NbDecimal))
	if err != nil {
		return "", false, err
	}

	tokenInstance, err := contracts.NewToken(tokenAddr, globals.EthClient)
	if err != nil {
		return "", false, fmt.Errorf("bind token at %s: %w", tokenAddr.Hex(), err)
	}

	logger.LogInfo("🚀 Signing reversal burn of [%d] shares ([%s] base units) on token [%s] from wallet [%s]...",
		shares, amount.String(), tokenAddr.Hex(), walletAddr.Hex())

	_, err = utils.Transact(ctx, func(opts *bind.TransactOpts) (*types.Transaction, error) {
		opts.NoSend = true

		tx, buildErr := tokenInstance.Burn(opts, walletAddr, amount)
		if buildErr != nil {
			return nil, fmt.Errorf("sign burn transaction: %w", buildErr)
		}

		rawTx, marshalErr := tx.MarshalBinary()
		if marshalErr != nil {
			return nil, fmt.Errorf("encode signed burn transaction: %w", marshalErr)
		}

		txHash = tx.Hash().Hex()
		if recErr := record(txHash, tx.Nonce(), rawTx); recErr != nil {
			return tx, fmt.Errorf("record burn hash %s before sending: %w", txHash, recErr)
		}

		if sendErr := globals.EthClient.SendTransaction(opts.Context, tx); sendErr != nil {
			maySent, finalErr := dvpConfirmNonIdempotentSendOutcome(ctx, tx.Hash(), "burn", sendErr)
			sent = maySent
			if finalErr != nil {
				return tx, finalErr
			}
		}

		sent = true
		return tx, nil
	})
	if err != nil {
		return txHash, sent, err
	}

	logger.LogInfo("⏳ Reversal burn [%s] broadcast for wallet [%s]", txHash, walletAddr.Hex())
	return txHash, true, nil
}

// BurnReceipt waits for a burn transaction and verifies the security token
// Transfer(wallet -> 0x0, sharesInBaseUnits) event log.
func (s *Service) BurnReceipt(
	ctx context.Context,
	txHash, tokenAddress, wallet string,
	shares int,
) (found bool, succeeded bool, err error) {
	hash, err := dvpParseTxHash(txHash)
	if err != nil {
		return false, false, err
	}
	tokenAddr, walletAddr, err := dvpValidateShareTarget(tokenAddress, wallet, shares)
	if err != nil {
		return false, false, err
	}
	if globals.EthClient == nil {
		return false, false, errors.New("ethereum client is not initialized")
	}

	tok, err := dvpFindToken(ctx, tokenAddr)
	if err != nil {
		return false, false, fmt.Errorf("look up token %s: %w", tokenAddr.Hex(), err)
	}
	expectedAmount, err := sharesToBaseUnits(strconv.Itoa(shares), int(tok.NbDecimal))
	if err != nil {
		return false, false, err
	}

	receipt, mined, err := dvpWaitForReceipt(ctx, hash)
	if err != nil || !mined {
		return mined, false, err
	}
	if receipt.Status != types.ReceiptStatusSuccessful {
		return true, false, nil
	}

	tokenFilterer, err := contracts.NewTokenFilterer(tokenAddr, globals.EthClient)
	if err != nil {
		return true, false, fmt.Errorf("bind token filterer at %s: %w", tokenAddr.Hex(), err)
	}

	var burned bool
	for _, entry := range receipt.Logs {
		if entry == nil || entry.Address != tokenAddr {
			continue
		}
		transfer, parseErr := tokenFilterer.ParseTransfer(*entry)
		if parseErr == nil &&
			transfer.From == walletAddr &&
			transfer.To == (common.Address{}) &&
			transfer.Value != nil &&
			transfer.Value.Cmp(expectedAmount) == 0 {
			burned = true
			break
		}
	}

	if !burned {
		logger.LogWarn("⚠️ Burn %s succeeded without expected Transfer burn log of %d shares from %s", hash.Hex(), shares, walletAddr.Hex())
		return true, false, fmt.Errorf("%w: burn %s missing expected Transfer burn log of %d shares from %s", ErrUnexpectedReceipt, hash.Hex(), shares, walletAddr.Hex())
	}

	burnedUnitsCopy := new(big.Int).Set(expectedAmount)
	if traceErr := dvpInsertEthTx(
		ctx,
		hash.Hex(),
		"REVERSAL_BURN_TOKEN",
		tokenAddr.Hex(),
		receipt.BlockNumber.Int64(),
		*burnedUnitsCopy,
	); traceErr != nil {
		logger.LogWarn("⚠️ Reversal burn %s verified on-chain, but eth_transaction trace failed: %v", hash.Hex(), traceErr)
	}

	return true, true, nil
}

func dvpValidateShareTarget(tokenAddress, wallet string, shares int) (common.Address, common.Address, error) {
	tokenAddr, err := dvpParseNonZeroAddress("security token", tokenAddress)
	if err != nil {
		return common.Address{}, common.Address{}, err
	}
	walletAddr, err := dvpParseNonZeroAddress("investor wallet", wallet)
	if err != nil {
		return common.Address{}, common.Address{}, err
	}
	if shares <= 0 {
		return common.Address{}, common.Address{}, fmt.Errorf("shares amount must be greater than zero: %d", shares)
	}
	return tokenAddr, walletAddr, nil
}

func dvpParseTxHash(raw string) (common.Hash, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "0x") && !strings.HasPrefix(trimmed, "0X") {
		return common.Hash{}, fmt.Errorf("invalid transaction hash %q: missing 0x prefix", raw)
	}
	if len(trimmed) != 66 {
		return common.Hash{}, fmt.Errorf("invalid transaction hash %q: expected 66 chars", raw)
	}
	if _, err := hex.DecodeString(trimmed[2:]); err != nil {
		return common.Hash{}, fmt.Errorf("invalid transaction hash %q: %w", raw, err)
	}
	h := common.HexToHash(trimmed)
	if h == (common.Hash{}) {
		return common.Hash{}, errors.New("transaction hash must not be zero")
	}
	return h, nil
}

func dvpWaitForReceipt(ctx context.Context, hash common.Hash) (*types.Receipt, bool, error) {
	waitCtx, cancel := context.WithTimeout(ctx, utils.TxWaitTimeout())
	defer cancel()

	tx, _, err := globals.EthClient.TransactionByHash(waitCtx, hash)
	if err != nil {
		if errors.Is(err, ethereum.NotFound) || waitCtx.Err() != nil {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("look up transaction %s: %w", hash.Hex(), err)
	}

	receipt, err := bind.WaitMined(waitCtx, globals.EthClient, tx)
	if err != nil {
		if waitCtx.Err() != nil {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("wait for transaction %s: %w", hash.Hex(), err)
	}

	finalReceipt, confirmed, err := dvpWaitConfirmations(waitCtx, receipt)
	if err != nil {
		return nil, false, err
	}
	if !confirmed {
		return nil, false, nil
	}

	return finalReceipt, true, nil
}

func dvpWaitConfirmations(ctx context.Context, receipt *types.Receipt) (*types.Receipt, bool, error) {
	if receipt == nil || receipt.BlockNumber == nil || globals.EthClient == nil {
		return receipt, true, nil
	}

	chainID, err := globals.EthClient.ChainID(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read chain ID for receipt confirmations: %w", err)
	}

	reqConf := confirmationsForChain(chainID.Int64())
	if reqConf == 0 {
		return receipt, true, nil
	}

	current := receipt
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		latest, bErr := globals.EthClient.BlockNumber(ctx)
		if bErr != nil {
			if ctx.Err() != nil {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("read block number for receipt confirmations: %w", bErr)
		}
		targetBlock := current.BlockNumber.Uint64() + reqConf
		if latest >= targetBlock {
			verified, rErr := globals.EthClient.TransactionReceipt(ctx, current.TxHash)
			if rErr != nil {
				if ctx.Err() != nil {
					return nil, false, nil
				}
				if errors.Is(rErr, ethereum.NotFound) {
					// A reorg returned the transaction to the mempool (or evicted it);
					// wait for it to be re-mined within the remaining wait budget.
					tx, _, txErr := globals.EthClient.TransactionByHash(ctx, current.TxHash)
					if txErr != nil {
						if errors.Is(txErr, ethereum.NotFound) || ctx.Err() != nil {
							return nil, false, nil
						}
						return nil, false, fmt.Errorf("re-lookup reorged transaction %s: %w", current.TxHash.Hex(), txErr)
					}
					remined, wErr := bind.WaitMined(ctx, globals.EthClient, tx)
					if wErr != nil {
						if ctx.Err() != nil {
							return nil, false, nil
						}
						return nil, false, fmt.Errorf("wait for reorged transaction %s: %w", current.TxHash.Hex(), wErr)
					}
					if remined == nil || remined.BlockNumber == nil {
						return nil, false, nil
					}
					current = remined
					continue
				}
				return nil, false, fmt.Errorf("re-verify confirmed receipt %s: %w", current.TxHash.Hex(), rErr)
			}
			if verified == nil || verified.BlockNumber == nil {
				return nil, false, nil
			}
			if latest < verified.BlockNumber.Uint64()+reqConf {
				// Re-mined in a newer block after a shallow reorg: wait until the
				// new inclusion height also accumulates reqConf confirmations.
				current = verified
				goto waitNextTick
			}
			return verified, true, nil
		}

	waitNextTick:
		select {
		case <-ctx.Done():
			return nil, false, nil
		case <-ticker.C:
		}
	}
}

func dvpConfirmSendOutcome(ctx context.Context, hash common.Hash, label string, sendErr error) (sent bool, err error) {
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mintLookupTimeout)
	defer cancel()

	_, _, byHashErr := globals.EthClient.TransactionByHash(lookupCtx, hash)
	if !mintMayHaveBeenSent(byHashErr) {
		return false, fmt.Errorf("send %s %s: %w", label, hash.Hex(), sendErr)
	}

	logger.LogWarn("⚠️ Sending %s [%s] returned an error (%v) and the node cannot rule out broadcast (lookup=%v): treating it as sent",
		label, hash.Hex(), sendErr, byHashErr)
	return true, fmt.Errorf("send %s %s: %w", label, hash.Hex(), sendErr)
}

// dvpConfirmNonIdempotentSendOutcome protects non-idempotent token mint and
// burn calls against false NotFound responses from lagging RPC replicas: an
// ambiguous transport/timeout failure always counts as potentially broadcast so
// the persisted (tx_hash, nonce, raw_tx) stays pinned until reconciled.
func dvpConfirmNonIdempotentSendOutcome(ctx context.Context, hash common.Hash, label string, sendErr error) (sent bool, err error) {
	if dvpIsAmbiguousSendError(sendErr) {
		logger.LogWarn("⚠️ Sending non-idempotent %s [%s] hit an ambiguous transport error (%v): keeping hash pinned as potentially broadcast",
			label, hash.Hex(), sendErr)
		return true, fmt.Errorf("send %s %s: %w", label, hash.Hex(), sendErr)
	}
	return dvpConfirmSendOutcome(ctx, hash, label, sendErr)
}

func dvpIsAmbiguousSendError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, needle := range []string{
		"timeout",
		"deadline exceeded",
		"eof",
		"connection reset",
		"broken pipe",
	} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func dvpIsEscrowOrDepositTokenPaused(ctx context.Context, escrow *contracts.TookenDvPEscrow, orderKey [32]byte) bool {
	if globals.EthClient == nil || escrow == nil {
		return false
	}
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mintLookupTimeout)
	defer cancel()
	callOpts := &bind.CallOpts{Context: checkCtx}

	paused, err := escrow.Paused(callOpts)
	if err != nil || paused {
		return true
	}
	dep, err := escrow.GetDeposit(callOpts, orderKey)
	if err != nil {
		return true
	}
	if dep.SecurityToken != (common.Address{}) {
		if tok, tokErr := contracts.NewToken(dep.SecurityToken, globals.EthClient); tokErr == nil {
			if tokPaused, pErr := tok.Paused(callOpts); pErr != nil || tokPaused {
				return true
			}
		}
	}
	return false
}

func dvpExtractRevertHex(data any) string {
	if data == nil {
		return ""
	}
	switch v := data.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "0x") || strings.HasPrefix(trimmed, "0X") {
			return trimmed
		}
		return ""
	case map[string]any:
		if inner, ok := v["data"]; ok {
			return dvpExtractRevertHex(inner)
		}
		return ""
	default:
		return ""
	}
}
