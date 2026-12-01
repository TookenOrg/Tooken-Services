package globals

import (
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/ethclient"
)

var EthClient *ethclient.Client

// Implementation contract names
const (
	ImplClaimsTopicRegistryName     = "CLAIMS_TOPIC_REGISTRY"
	ImplTrustedIssuerRegistryName   = "TRUSTED_ISSUER_REGISTRY"
	ImplIdentityRegistryStorageName = "IDENTITY_REGISTRY_STORAGE"
	ImplIdentityRegistryName        = "IDENTITY_REGISTRY"
	ImplModularComplianceName       = "MODULAR_COMPLIANCE"
	ImplTokenName                   = "TOKEN"
	ImplIdentityName                = "IDENTITY"
	ImplIdentityAuthorityName       = "IDENTITY_AUTHORITY"
	ImplTrexAuthorityName           = "TREX_AUTHORITY"
)

// Modules
const (
	MaxBalanceModuleName  = "MAX_BALANCE_MODULE"
	SupplyLimitModuleName = "SUPPLY_LIMIT_MODULE"
)

const (
	IdentityFactoryName = "IDENTITY_FACTORY"
	ClaimIssuerName     = "CLAIM_ISSUER"
	TrexFactoryName     = "TREX_FACTORY"
	TrexSuiteName       = "TREX_SUITE"

	// SharedIdentityRegistryStorageName is the contract_role key under which the
	// shared IdentityRegistryStorage (shared investor whitelist) is persisted, so
	// every token deployed via the factory can reuse the same IRS.
	SharedIdentityRegistryStorageName = "SHARED_IRS"

	// DvP escrow singleton and payment rail roles recorded in blk.contract_role.
	DvPEscrowName      = "DVP_ESCROW"
	TookenTreasuryName = "TOOKEN_TREASURY"
	StablecoinEURCName = "STABLECOIN_EURC"
	StablecoinUSDCName = "STABLECOIN_USDC"
)

const (
	TransferRestrictionModuleName = "TRANSFER_RESTRICTION_MODULE"
)

var TrexFactoryAddress common.Address
var ImplIdentityAuthorityAddress common.Address
