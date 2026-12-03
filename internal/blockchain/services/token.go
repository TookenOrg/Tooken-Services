package services

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"time"
	"unicode/utf8"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/samber/lo"
)

// CreateToken deploys a token suite on behalf of an HTTP caller. The factory salt is
// derived from the token name, which the idempotency check already keeps unique.
func (s *Service) CreateToken(ctx context.Context, req server.CreateTokenRequest) (newToken server.TokenInfos, err error) {
	_, newToken, err = s.CreateTokenWithSalt(ctx, req, req.TokenName)
	return
}

// CreateTokenWithSalt is the complete form of CreateToken.
//
// It returns the blk.token identifier, which is exactly what ass.real_estate.token_id
// needs in order to bind an asset to its token, and it takes the factory salt as an
// explicit argument.
//
// The salt and the name are two different things. The name is what an investor reads;
// the salt is what the factory hashes to derive the address of the suite. Passing the
// name as the salt makes two assets that happen to share a title collide on-chain, and
// the second deployment reverts. A caller tokenising an asset therefore passes a salt
// derived from the identity of that asset, which also makes the deployment replayable:
// the same asset always resolves to the same suite through TREXFactory.GetToken(salt).
func (s *Service) CreateTokenWithSalt(ctx context.Context, req server.CreateTokenRequest, salt string) (tokenID int, newToken server.TokenInfos, err error) {

	// 0 - Validate input (T-REX Token.init enforces decimals <= 18 on-chain)
	if req.NbDecimal < 0 || req.NbDecimal > 18 {
		err = errors.New("nbDecimal must be between 0 and 18")
		return
	}

	baseTotalShares, err := sharesToBaseUnits(req.TotalShares, req.NbDecimal)
	if err != nil {
		return
	}
	baseMaxSharesPerInvestor, err := sharesToBaseUnits(req.MaxSharesPerInvestor, req.NbDecimal)
	if err != nil {
		return
	}

	if baseMaxSharesPerInvestor.Cmp(baseTotalShares) > 0 {
		err = errors.New("maxSharesPerInvestor must not exceed totalShares")
		return
	}

	// An empty salt would send every token to the same factory address, so the second
	// deployment would revert on a salt already taken.
	if salt == "" {
		err = errors.New("deployment salt must not be empty")
		return
	}

	// blk.token: token_name is varchar(100), symbol is varchar(50). Postgres
	// counts those in characters, not bytes — a 100-character accented name is
	// 200 bytes and the column takes it — so the guard counts runes. len()
	// would reject names the column accepts.
	if n := utf8.RuneCountInString(req.TokenName); n == 0 || n > 100 {
		err = errors.New("token name must be between 1 and 100 characters")
		return
	}
	if n := utf8.RuneCountInString(req.Symbol); n == 0 || n > 50 {
		err = errors.New("token symbol must be between 1 and 50 characters")
		return
	}

	// 1 - Idempotency
	if !isIdempotentToken(ctx, req) {
		err = errors.New("Token already exists")
		return
	}

	// 2 - Resolve the shared infrastructure (one factory, one claim issuer, one module)
	factoryDetails, err := database.GetContractRoleByName(ctx, globals.TrexFactoryName)
	if err != nil {
		return
	}
	factoryAddr := common.HexToAddress(factoryDetails.Address)

	claimIssuerDetails, err := database.GetContractRoleByName(ctx, globals.ClaimIssuerName)
	if err != nil {
		return
	}
	claimIssuerAddr := common.HexToAddress(claimIssuerDetails.Address)

	transferRestrictModule, err := ensureSharedComplianceModule(ctx, globals.TransferRestrictionModuleName)
	if err != nil {
		err = fmt.Errorf("ensure shared transfer restriction module: %w", err)
		return
	}
	maxBalanceModule, err := ensureSharedComplianceModule(ctx, globals.MaxBalanceModuleName)
	if err != nil {
		err = fmt.Errorf("ensure shared max balance module: %w", err)
		return
	}
	supplyLimitModule, err := ensureSharedComplianceModule(ctx, globals.SupplyLimitModuleName)
	if err != nil {
		err = fmt.Errorf("ensure shared supply limit module: %w", err)
		return
	}

	complianceModules := []common.Address{maxBalanceModule, supplyLimitModule, transferRestrictModule}
	maxBalanceBytes, supplyLimitBytes, err := encodeCapSettings(baseMaxSharesPerInvestor, baseTotalShares)
	if err != nil {
		err = fmt.Errorf("encode cap settings: %w", err)
		return
	}
	complianceSettings := [][]byte{maxBalanceBytes, supplyLimitBytes}
	// 3 - Resolve the shared IRS (shared investor whitelist). Zero address => first
	//     token: the factory deploys a fresh IRS that we persist for the next tokens.
	sharedIRS, err := resolveSharedIRS(ctx)
	if err != nil {
		err = fmt.Errorf("resolve shared IRS: %w", err)
		return
	}

	// 3b - Resolve the optional DvP escrow singleton so new tokens authorize atomic
	//      escrow settlement directly at factory deployment without an extra transaction.
	escrowAddr, err := resolveDvPEscrow(ctx)
	if err != nil {
		err = fmt.Errorf("resolve DvP escrow: %w", err)
		return
	}

	// 4 - Build the suite parameters (owner & agents = the single platform manager + optional DvP escrow)
	ethFrom := utils.GetEthFrom()
	tokenDetails := buildTokenDetails(ethFrom, escrowAddr, req.TokenName, req.Symbol, req.NbDecimal, sharedIRS, complianceModules, complianceSettings)
	claimDetails := defineClaimSuiteDetails(claimIssuerAddr)

	// 5 - Deploy the token suite through the shared TREX factory
	deployment, suiteTxHash, err := deployTokenSuiteViaFactory(ctx, factoryAddr, salt, tokenDetails, claimDetails)
	if err != nil {
		return
	}
	tokenAddr := deployment.Token
	mcAddr := deployment.Mc

	onbehalfTransactions := []server.TxHashName{
		{OperationName: "DeployTREXSuite", TransactionHash: suiteTxHash},
	}

	// 6 - Persist the shared IRS the first time it is created. This row is the anchor of
	//     the shared investor whitelist: if it is lost, later tokens deploy their own IRS
	//     and fragment KYC, so a write failure must abort rather than be swallowed.
	if sharedIRS == (common.Address{}) {
		if _, err = database.InsertContractRole(ctx, suiteTxHash, deployment.Irs.Hex(), globals.SharedIdentityRegistryStorageName); err != nil {
			return
		}
	}

	// 7 - Unpause the token so transfers/mints become possible (ethFrom is a token agent)
	tokenInstance, err := createTokenInstance(tokenAddr)
	if err != nil {
		return
	}
	txUnpause, err := unpauseToken(ctx, tokenInstance)
	if err != nil {
		return
	}
	onbehalfTransactions = append(onbehalfTransactions, server.TxHashName{OperationName: "unpauseToken", TransactionHash: txUnpause.Hash().Hex()})

	// 8 - Persist the token. Mint/Burn resolve it by address from this row and idempotency
	//     keys on token_name, so a lost write leaves an un-mintable token and breaks
	//     retries (redeploy reverts on the reused factory salt) — treat a failure as fatal.
	//     The returned id is what binds an asset to its token.
	if tokenID, err = database.InsertToken(ctx, req.Symbol, req.TokenName, salt, tokenAddr.Hex(), req.NbDecimal, mcAddr.Hex()); err != nil {
		return
	}

	// 8b - Re-check DVP_ESCROW after persisting the token row so a concurrent
	//      DeployDvPEscrow call that finished while the suite was deploying still
	//      grants TokenAgent on this newly registered token.
	latestEscrowAddr, err := resolveDvPEscrow(ctx)
	if err != nil {
		err = fmt.Errorf("verify DvP escrow after token persistence: %w", err)
		return
	}
	if latestEscrowAddr != (common.Address{}) {
		if _, err = s.EnsureEscrowAgent(ctx, tokenAddr.Hex()); err != nil {
			err = fmt.Errorf("ensure DvP escrow agent on new token %s: %w", tokenAddr.Hex(), err)
			return
		}
	}

	// 9 - Build response
	newToken = server.TokenInfos{
		Symbol:                req.Symbol,
		TokenName:             req.TokenName,
		Salt:                  &salt,
		Address:               tokenAddr.Hex(),
		NbDecimal:             int64(req.NbDecimal),
		OnbehalfTransactions:  &onbehalfTransactions,
		CreatedAt:             time.Now(),
		ModularComplianceAddr: lo.ToPtr(mcAddr.Hex()),
	}

	return
}

func (s *Service) GetTokenBySalt(ctx context.Context, salt string, emptyResultAllowed bool) (token *server.TokenInfos, err error) {
	return database.GetTokenBySalt(ctx, salt, emptyResultAllowed)
}

// resolveSharedIRS returns the shared IdentityRegistryStorage address persisted as a
// contract role. It returns the zero address (and no error) when none has been recorded
// yet, so the factory deploys a fresh IRS for the first token. A real database error is
// propagated instead of being swallowed, otherwise a transient failure would silently
// deploy a second IRS and fragment the shared investor whitelist.
func resolveSharedIRS(ctx context.Context) (common.Address, error) {
	details, err := database.GetContractRoleByName(ctx, globals.SharedIdentityRegistryStorageName)
	if errors.Is(err, database.ErrContractRoleNotFound) {
		return common.Address{}, nil
	}
	if err != nil {
		return common.Address{}, err
	}
	return common.HexToAddress(details.Address), nil
}

// resolveDvPEscrow returns the DvP escrow contract address persisted as a singleton
// contract role, or the zero address when the escrow has not been deployed yet.
func resolveDvPEscrow(ctx context.Context) (common.Address, error) {
	details, err := database.GetContractRoleByName(ctx, globals.DvPEscrowName)
	if errors.Is(err, database.ErrContractRoleNotFound) {
		return common.Address{}, nil
	}
	if err != nil {
		return common.Address{}, err
	}
	return common.HexToAddress(details.Address), nil
}

// buildTokenDetails assembles the ITREXFactoryTokenDetails for a single token.
// irs is the shared IRS (zero lets the factory deploy a fresh one); ONCHAINID is left
// zero so the factory creates the token ONCHAINID through the IdFactory. When escrow
// is non-zero and distinct from owner, it is registered as an initial TokenAgent so
// atomic DvP settlement can mint shares without an extra setup transaction.
//
// The factory calls settings[i] on modules[i] for every i < len(settings), so the
// modules that need a setting must come first, in the same order.
func buildTokenDetails(owner, escrow common.Address, name, symbol string, decimals int, irs common.Address, modules []common.Address, settings [][]byte) contracts.ITREXFactoryTokenDetails {
	tokenAgents := []common.Address{owner}
	if escrow != (common.Address{}) && escrow != owner {
		tokenAgents = append(tokenAgents, escrow)
	}
	return contracts.ITREXFactoryTokenDetails{
		Owner:              owner,
		Name:               name,
		Symbol:             symbol,
		Decimals:           uint8(decimals),
		Irs:                irs,
		ONCHAINID:          common.Address{},
		IrAgents:           []common.Address{owner},
		TokenAgents:        tokenAgents,
		ComplianceModules:  modules,
		ComplianceSettings: settings,
	}
}

// deployTokenSuiteViaFactory deploys a token suite through the shared TREX factory and
// waits for the TREXSuiteDeployed event to retrieve the deployed addresses.
func deployTokenSuiteViaFactory(ctx context.Context, factoryAddr common.Address, salt string, tokenDetails contracts.ITREXFactoryTokenDetails, claimDetails contracts.ITREXFactoryClaimDetails) (deployment *contracts.TREXFactoryTREXSuiteDeployed, txHash string, err error) {

	factoryInstance, err := contracts.NewTREXFactory(factoryAddr, globals.EthClient)
	if err != nil {
		return
	}

	// A salt can only be spent once: the factory derives the suite address from it and
	// reverts on the second use.
	deployed, err := factoryInstance.GetToken(&bind.CallOpts{Context: ctx}, salt)
	if err != nil {
		err = fmt.Errorf("could not check whether salt %q is already spent: %w", salt, err)
		return
	}
	if deployed != (common.Address{}) {
		err = fmt.Errorf(
			"deployment salt %q is already spent by token %s: the suite exists on-chain but is not recorded in blk.token",
			salt, deployed.Hex())
		return
	}

	logger.LogInfo("💌 Deploying token suite via TREX factory (salt=%s)...", salt)
	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return factoryInstance.DeployTREXSuite(auth, salt, tokenDetails, claimDetails)
	})
	if err != nil {
		return
	}

	deployment, err = utils.WaitTREXSuiteDeployment(ctx, factoryInstance, tx, salt)
	if err != nil {
		return
	}
	txHash = tx.Hash().Hex()

	logger.LogInfo("📬 Token suite deployed: token=%s ir=%s irs=%s mc=%s", deployment.Token.Hex(), deployment.Ir.Hex(), deployment.Irs.Hex(), deployment.Mc.Hex())

	if derr := database.InsertEthTransaction(ctx, txHash, "DEPLOY_TREX_SUITE", factoryAddr.Hex(), int64(deployment.Raw.BlockNumber), big.Int{}); derr != nil {
		logger.LogWarn("could not persist DEPLOY_TREX_SUITE tx: %s", derr.Error())
	}

	return
}

func isIdempotentToken(ctx context.Context, tokenReq server.CreateTokenRequest) bool {
	existingTokenPtr, err := database.GetTokenByName(ctx, tokenReq.TokenName, true)
	if err != nil {
		logger.LogError("%s", err.Error())
		return false
	}
	return existingTokenPtr == nil
}

func createTokenInstance(tokenAddr common.Address) (instance contracts.Token, err error) {
	instancePtr, err := contracts.NewToken(tokenAddr, globals.EthClient)
	if instancePtr == nil {
		return contracts.Token{}, fmt.Errorf("Error when creating newToken instance: %+v", err)
	}
	return *instancePtr, nil
}

func unpauseToken(ctx context.Context, tokenInstance contracts.Token) (tx *types.Transaction, err error) {
	logger.LogInfo("💌 Unpause token...")
	tx, err = utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return tokenInstance.Unpause(auth)
	})
	if err != nil {
		return
	}

	deployedTxDetails, err := utils.WaitDeployedTransaction(ctx, tx, false)
	if err != nil {
		return
	}
	logger.LogInfo("📬 Token unpaused on transaction: %s", tx.Hash().Hex())

	err = database.InsertEthTransaction(ctx, deployedTxDetails.Tx.Hash().Hex(), "UNPAUSE_TOKEN", deployedTxDetails.ToAddressHex(), deployedTxDetails.BlockNumber.Int64(), big.Int{})
	if err != nil {
		return
	}
	return
}
