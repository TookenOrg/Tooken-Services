// Code generated - DO NOT EDIT.
// This file is a generated binding and any manual changes will be lost.

package contracts

import (
	"errors"
	"math/big"
	"strings"

	ethereum "github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/event"
)

// Reference imports to suppress errors if they are not otherwise used.
var (
	_ = errors.New
	_ = big.NewInt
	_ = strings.NewReader
	_ = ethereum.NotFound
	_ = bind.Bind
	_ = common.Big1
	_ = types.BloomLookup
	_ = event.NewSubscription
	_ = abi.ConvertType
)

// TookenDvPEscrowDeposit is an auto generated low-level Go binding around an user-defined struct.
type TookenDvPEscrowDeposit struct {
	Payer         common.Address
	SecurityToken common.Address
	PaymentToken  common.Address
	PayoutWallet  common.Address
	SharesAmount  *big.Int
	GrossAmount   *big.Int
	FeeAmount     *big.Int
	DepositedAt   *big.Int
	Status        uint8
}

// TookenDvPEscrowOrderQuote is an auto generated low-level Go binding around an user-defined struct.
type TookenDvPEscrowOrderQuote struct {
	OrderKey        [32]byte
	Payer           common.Address
	SecurityToken   common.Address
	PaymentToken    common.Address
	PayoutWallet    common.Address
	SharesAmount    *big.Int
	GrossAmount     *big.Int
	FeeAmount       *big.Int
	DepositDeadline *big.Int
}

// TookenDvPEscrowMetaData contains all meta data concerning the TookenDvPEscrow contract.
var TookenDvPEscrowMetaData = &bind.MetaData{
	ABI: "[{\"inputs\":[{\"internalType\":\"address\",\"name\":\"initialOwner\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"initialOperator\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"initialFeeTreasury\",\"type\":\"address\"}],\"stateMutability\":\"nonpayable\",\"type\":\"constructor\"},{\"inputs\":[],\"name\":\"AuthNonceMismatch\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"uint256\",\"name\":\"expected\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"received\",\"type\":\"uint256\"}],\"name\":\"BalanceDeltaMismatch\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"uint256\",\"name\":\"unlockAt\",\"type\":\"uint256\"}],\"name\":\"BeforeEmergencyUnlock\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"CallerNotOperator\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"CallerNotOperatorOrOwner\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"CallerNotPayer\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"}],\"name\":\"DepositAlreadyExists\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"uint48\",\"name\":\"deadline\",\"type\":\"uint48\"}],\"name\":\"DepositDeadlinePassed\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"EnforcedPause\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"ExpectedPause\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"FeeTreasuryNotSet\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"InvalidQuote\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"InvalidQuoteSignature\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"InvalidRecipient\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"InvalidShortString\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"}],\"name\":\"NotDeposited\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"owner\",\"type\":\"address\"}],\"name\":\"OwnableInvalidOwner\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"account\",\"type\":\"address\"}],\"name\":\"OwnableUnauthorizedAccount\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"token\",\"type\":\"address\"}],\"name\":\"PaymentTokenNotAllowed\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"ReentrancyGuardReentrantCall\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"token\",\"type\":\"address\"}],\"name\":\"SafeERC20FailedOperation\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"string\",\"name\":\"str\",\"type\":\"string\"}],\"name\":\"StringTooLong\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"ZeroAddress\",\"type\":\"error\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"paymentToken\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"address\",\"name\":\"securityToken\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"uint256\",\"name\":\"sharesAmount\",\"type\":\"uint256\"},{\"indexed\":false,\"internalType\":\"uint128\",\"name\":\"grossAmount\",\"type\":\"uint128\"},{\"indexed\":false,\"internalType\":\"uint128\",\"name\":\"feeAmount\",\"type\":\"uint128\"}],\"name\":\"Deposited\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[],\"name\":\"EIP712DomainChanged\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"uint256\",\"name\":\"totalAmount\",\"type\":\"uint256\"}],\"name\":\"EmergencyReclaimed\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"previousTreasury\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"newTreasury\",\"type\":\"address\"}],\"name\":\"FeeTreasuryUpdated\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"previousOperator\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"newOperator\",\"type\":\"address\"}],\"name\":\"OperatorUpdated\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"previousOwner\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"newOwner\",\"type\":\"address\"}],\"name\":\"OwnershipTransferStarted\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"previousOwner\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"newOwner\",\"type\":\"address\"}],\"name\":\"OwnershipTransferred\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":false,\"internalType\":\"address\",\"name\":\"account\",\"type\":\"address\"}],\"name\":\"Paused\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"token\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"bool\",\"name\":\"allowed\",\"type\":\"bool\"}],\"name\":\"PaymentTokenAllowed\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"uint256\",\"name\":\"totalAmount\",\"type\":\"uint256\"}],\"name\":\"Refunded\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"uint256\",\"name\":\"sharesAmount\",\"type\":\"uint256\"},{\"indexed\":false,\"internalType\":\"uint128\",\"name\":\"grossAmount\",\"type\":\"uint128\"},{\"indexed\":false,\"internalType\":\"uint128\",\"name\":\"feeAmount\",\"type\":\"uint128\"}],\"name\":\"Settled\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":false,\"internalType\":\"address\",\"name\":\"account\",\"type\":\"address\"}],\"name\":\"Unpaused\",\"type\":\"event\"},{\"inputs\":[],\"name\":\"DOMAIN_SEPARATOR\",\"outputs\":[{\"internalType\":\"bytes32\",\"name\":\"\",\"type\":\"bytes32\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"EMERGENCY_UNLOCK_DELAY\",\"outputs\":[{\"internalType\":\"uint48\",\"name\":\"\",\"type\":\"uint48\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"ORDER_QUOTE_TYPEHASH\",\"outputs\":[{\"internalType\":\"bytes32\",\"name\":\"\",\"type\":\"bytes32\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"acceptOwnership\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"token\",\"type\":\"address\"}],\"name\":\"allowedPaymentTokens\",\"outputs\":[{\"internalType\":\"bool\",\"name\":\"allowed\",\"type\":\"bool\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"components\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"},{\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"securityToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"paymentToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"payoutWallet\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"sharesAmount\",\"type\":\"uint256\"},{\"internalType\":\"uint128\",\"name\":\"grossAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint128\",\"name\":\"feeAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint48\",\"name\":\"depositDeadline\",\"type\":\"uint48\"}],\"internalType\":\"structTookenDvPEscrow.OrderQuote\",\"name\":\"quote\",\"type\":\"tuple\"},{\"internalType\":\"bytes\",\"name\":\"quoteSig\",\"type\":\"bytes\"}],\"name\":\"deposit\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"components\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"},{\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"securityToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"paymentToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"payoutWallet\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"sharesAmount\",\"type\":\"uint256\"},{\"internalType\":\"uint128\",\"name\":\"grossAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint128\",\"name\":\"feeAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint48\",\"name\":\"depositDeadline\",\"type\":\"uint48\"}],\"internalType\":\"structTookenDvPEscrow.OrderQuote\",\"name\":\"quote\",\"type\":\"tuple\"},{\"internalType\":\"bytes\",\"name\":\"quoteSig\",\"type\":\"bytes\"},{\"internalType\":\"uint256\",\"name\":\"validAfter\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"validBefore\",\"type\":\"uint256\"},{\"internalType\":\"bytes32\",\"name\":\"authNonce\",\"type\":\"bytes32\"},{\"internalType\":\"bytes\",\"name\":\"authSig\",\"type\":\"bytes\"}],\"name\":\"depositWithAuthorization\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"eip712Domain\",\"outputs\":[{\"internalType\":\"bytes1\",\"name\":\"fields\",\"type\":\"bytes1\"},{\"internalType\":\"string\",\"name\":\"name\",\"type\":\"string\"},{\"internalType\":\"string\",\"name\":\"version\",\"type\":\"string\"},{\"internalType\":\"uint256\",\"name\":\"chainId\",\"type\":\"uint256\"},{\"internalType\":\"address\",\"name\":\"verifyingContract\",\"type\":\"address\"},{\"internalType\":\"bytes32\",\"name\":\"salt\",\"type\":\"bytes32\"},{\"internalType\":\"uint256[]\",\"name\":\"extensions\",\"type\":\"uint256[]\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"}],\"name\":\"emergencyReclaim\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"feeTreasury\",\"outputs\":[{\"internalType\":\"address\",\"name\":\"\",\"type\":\"address\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"}],\"name\":\"getDeposit\",\"outputs\":[{\"components\":[{\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"securityToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"paymentToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"payoutWallet\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"sharesAmount\",\"type\":\"uint256\"},{\"internalType\":\"uint128\",\"name\":\"grossAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint128\",\"name\":\"feeAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint48\",\"name\":\"depositedAt\",\"type\":\"uint48\"},{\"internalType\":\"enumTookenDvPEscrow.DepositStatus\",\"name\":\"status\",\"type\":\"uint8\"}],\"internalType\":\"structTookenDvPEscrow.Deposit\",\"name\":\"\",\"type\":\"tuple\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"components\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"},{\"internalType\":\"address\",\"name\":\"payer\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"securityToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"paymentToken\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"payoutWallet\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"sharesAmount\",\"type\":\"uint256\"},{\"internalType\":\"uint128\",\"name\":\"grossAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint128\",\"name\":\"feeAmount\",\"type\":\"uint128\"},{\"internalType\":\"uint48\",\"name\":\"depositDeadline\",\"type\":\"uint48\"}],\"internalType\":\"structTookenDvPEscrow.OrderQuote\",\"name\":\"quote\",\"type\":\"tuple\"}],\"name\":\"hashOrderQuote\",\"outputs\":[{\"internalType\":\"bytes32\",\"name\":\"\",\"type\":\"bytes32\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"operator\",\"outputs\":[{\"internalType\":\"address\",\"name\":\"\",\"type\":\"address\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"owner\",\"outputs\":[{\"internalType\":\"address\",\"name\":\"\",\"type\":\"address\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"pause\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"paused\",\"outputs\":[{\"internalType\":\"bool\",\"name\":\"\",\"type\":\"bool\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"pendingOwner\",\"outputs\":[{\"internalType\":\"address\",\"name\":\"\",\"type\":\"address\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"}],\"name\":\"refund\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"renounceOwnership\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"token\",\"type\":\"address\"},{\"internalType\":\"bool\",\"name\":\"allowed\",\"type\":\"bool\"}],\"name\":\"setAllowedPaymentToken\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"newTreasury\",\"type\":\"address\"}],\"name\":\"setFeeTreasury\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"newOperator\",\"type\":\"address\"}],\"name\":\"setOperator\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"bytes32\",\"name\":\"orderKey\",\"type\":\"bytes32\"}],\"name\":\"settle\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"newOwner\",\"type\":\"address\"}],\"name\":\"transferOwnership\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"unpause\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"}]",
	Bin: "0x610160604052348015610010575f5ffd5b5060405161280238038061280283398101604081905261002f91610329565b826040518060400160405280600f81526020016e546f6f6b656e447650457363726f7760881b815250604051806040016040528060018152602001603160f81b8152506100818261026460201b60201c565b6101205261008e81610264565b61014052815160208084019190912060e052815190820120610100524660a05261011a60e05161010051604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201529081019290925260608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b60805250503060c0526001600160a01b03811661015157604051631e4fbdf760e01b81525f60048201526024015b60405180910390fd5b61015a816102a1565b5060017f9b779b17422d0df92223018b32b4d1fa46e071723d6817e2486d003becc55f00556001600160a01b0382166101a65760405163d92e233d60e01b815260040160405180910390fd5b306001600160a01b038216036101cf57604051634e46966960e11b815260040160405180910390fd5b600480546001600160a01b038085166001600160a01b0319928316811790935560058054918516919092161790556040515f907ffbe5b6cbafb274f445d7fed869dc77a838d8243a22c460de156560e8857cad03908290a36040516001600160a01b038216905f907fb213ad27ce6db647182439e573968415546e6db3ebfb04b3e84d6b0412025d41908290a35050506103c4565b5f5f829050601f8151111561028e578260405163305a27a960e01b81526004016101489190610369565b80516102998261039e565b179392505050565b600380546001600160a01b03191690556102ba816102bd565b50565b600280546001600160a01b038381166001600160a01b0319831681179093556040519116919082907f8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0905f90a35050565b80516001600160a01b0381168114610324575f5ffd5b919050565b5f5f5f6060848603121561033b575f5ffd5b6103448461030e565b92506103526020850161030e565b91506103606040850161030e565b90509250925092565b602081525f82518060208401528060208501604085015e5f604082850101526040601f19601f83011684010191505092915050565b805160208083015191908110156103be575f198160200360031b1b821691505b50919050565b60805160a05160c05160e0516101005161012051610140516123ed6104155f395f61119001525f61116501525f610fdb01525f610fb301525f610f0e01525f610f3801525f610f6201526123ed5ff3fe608060405234801561000f575f5ffd5b506004361061016d575f3560e01c80637a86983f116100d9578063b3ab15fb11610093578063d2fd3cd51161006e578063d2fd3cd514610345578063d7f5384e14610358578063e30c39781461036b578063f2fde38b1461037c575f5ffd5b8063b3ab15fb1461030c578063bfa37e371461031f578063d165ac5c14610332575f5ffd5b80637a86983f1461027e5780638456cb591461029e57806384b0196e146102a65780638da5cb5b146102c1578063987757dd146102d2578063a95a40ea146102e5575f5ffd5b806360dc23401161012a57806360dc234014610213578063624fd1d714610226578063697d312a14610239578063715018a61461025b5780637249fbb61461026357806379ba509714610276575f5ffd5b80630e075fa9146101715780631d3c6674146101975780633644e515146101ac5780633f4ba83a146101c2578063570ca735146101ca5780635c975abb146101f5575b5f5ffd5b61017b6203f48081565b60405165ffffffffffff90911681526020015b60405180910390f35b6101aa6101a5366004611f15565b61038f565b005b6101b461041c565b60405190815260200161018e565b6101aa61042a565b6004546101dd906001600160a01b031681565b6040516001600160a01b03909116815260200161018e565b600354600160a01b900460ff165b604051901515815260200161018e565b6005546101dd906001600160a01b031681565b6101b4610234366004611f65565b61043c565b610203610247366004611f80565b60066020525f908152604090205460ff1681565b6101aa61056c565b6101aa610271366004611f99565b61057d565b6101aa6106e8565b61029161028c366004611f99565b610729565b60405161018e9190611fe4565b6101aa610844565b6102ae610854565b60405161018e97969594939291906120c2565b6002546001600160a01b03166101dd565b6101aa6102e0366004611f99565b610896565b6101b47fbea384cb7ce1e04625feff0f0503e006770a55222891ea9b87ec1e8c8fe84d6981565b6101aa61031a366004611f80565b610af9565b6101aa61032d366004611f80565b610b79565b6101aa610340366004611f99565b610bfb565b6101aa61035336600461219d565b610d56565b6101aa61036636600461223f565b610dd2565b6003546001600160a01b03166101dd565b6101aa61038a366004611f80565b610e64565b610397610ed5565b6001600160a01b0382166103be5760405163d92e233d60e01b815260040160405180910390fd5b6001600160a01b0382165f81815260066020908152604091829020805460ff191685151590811790915591519182527f44fd9e401d43b510a520ef2a3cee9de208a5ee753db6e62ed7b96714290e81e0910160405180910390a25050565b5f610425610f02565b905090565b610432610ed5565b61043a61102b565b565b5f807fbea384cb7ce1e04625feff0f0503e006770a55222891ea9b87ec1e8c8fe84d6983356104716040860160208701611f80565b6104816060870160408801611f80565b6104916080880160608901611f80565b6104a160a0890160808a01611f80565b60a08901356104b660e08b0160c08c01612291565b6104c76101008c0160e08d01612291565b6104d96101208d016101008e016122b7565b60408051602081019b909b528a01989098526001600160a01b0396871660608a0152948616608089015292851660a0880152931660c086015260e08501929092526001600160801b039182166101008501521661012083015265ffffffffffff166101408201526101600160405160208183030381529060405280519060200120905061056581611080565b9392505050565b610574610ed5565b61043a5f6110b2565b6004546001600160a01b031633148015906105a357506002546001600160a01b03163314155b156105c15760405163b88a955f60e01b815260040160405180910390fd5b6105c96110cb565b5f81815260076020526040902060016006820154600160301b900460ff1660038111156105f8576105f8611fb0565b1461061e5760405163b1ee6d9160e01b8152600481018390526024015b60405180910390fd5b8054600282015460058301546001600160a01b039283169291909116905f90610659906001600160801b03600160801b8204811691166122f0565b60068501805460ff60301b1916660300000000000017905590506106876001600160a01b03831684836110e6565b826001600160a01b0316857ff552ca82e113ac3c539c3d617f29fcd19c172a0c75dad017555c9e109f7fe183836040516106c391815260200190565b60405180910390a3505050506106e560015f5160206123985f395f51905f5255565b50565b60035433906001600160a01b031681146107205760405163118cdaa760e01b81526001600160a01b0382166004820152602401610615565b6106e5816110b2565b61077560408051610120810182525f80825260208201819052918101829052606081018290526080810182905260a0810182905260c0810182905260e081018290529061010082015290565b5f8281526007602090815260409182902082516101208101845281546001600160a01b0390811682526001830154811693820193909352600282015483169381019390935260038082015490921660608401526004810154608084015260058101546001600160801b0380821660a0860152600160801b9091041660c0840152600681015465ffffffffffff811660e08501529091610100840191600160301b900460ff169081111561082a5761082a611fb0565b600381111561083b5761083b611fb0565b90525092915050565b61084c610ed5565b61043a61111b565b5f6060805f5f5f606061086561115e565b61086d611189565b604080515f80825260208201909252600f60f81b9b939a50919850469750309650945092509050565b6004546001600160a01b031633146108c15760405163a5523ee560e01b815260040160405180910390fd5b6108c96111b4565b6108d16110cb565b5f81815260076020526040902060016006820154600160301b900460ff16600381111561090057610900611fb0565b146109215760405163b1ee6d9160e01b815260048101839052602401610615565b60058054908201546001600160a01b0390911690600160801b90046001600160801b03161580159061095a57506001600160a01b038116155b156109785760405163ab90866f60e01b815260040160405180910390fd5b81546001830154600284015460038501546004808701546005880154600689018054660200000000000060ff60301b199091161790556040516340c10f1960e01b81526001600160a01b0397881693810184905260248101839052929695861695948516949093169290916001600160801b0380831692600160801b9004169086906340c10f19906044015f604051808303815f87803b158015610a1a575f5ffd5b505af1158015610a2c573d5f5f3e3d5ffd5b50610a4e925050506001600160a01b038616856001600160801b0385166110e6565b6001600160801b03811615610a7a57610a7a6001600160a01b038616896001600160801b0384166110e6565b866001600160a01b03168a7fa8e994a0c957bea447aa6e22c12421b055b1be4bbcaf15c4e6746923f169c007858585604051610ad2939291909283526001600160801b03918216602084015216604082015260600190565b60405180910390a35050505050505050506106e560015f5160206123985f395f51905f5255565b610b01610ed5565b6001600160a01b038116610b285760405163d92e233d60e01b815260040160405180910390fd5b600480546001600160a01b038381166001600160a01b0319831681179093556040519116919082907ffbe5b6cbafb274f445d7fed869dc77a838d8243a22c460de156560e8857cad03905f90a35050565b610b81610ed5565b306001600160a01b03821603610baa57604051634e46966960e11b815260040160405180910390fd5b600580546001600160a01b038381166001600160a01b0319831681179093556040519116919082907fb213ad27ce6db647182439e573968415546e6db3ebfb04b3e84d6b0412025d41905f90a35050565b610c036110cb565b5f81815260076020526040902060016006820154600160301b900460ff166003811115610c3257610c32611fb0565b14610c535760405163b1ee6d9160e01b815260048101839052602401610615565b80546001600160a01b03163314610c7d576040516320797f6560e01b815260040160405180910390fd5b60068101545f90610c9a906203f4809065ffffffffffff166122f0565b905080421015610cc05760405163238d9ce560e21b815260048101829052602401610615565b600282015460058301546001600160a01b03909116905f90610cf4906001600160801b03600160801b8204811691166122f0565b60068501805460ff60301b191666030000000000001790559050610d226001600160a01b03831633836110e6565b604051818152339086907f6616ad0e72f45e2b75257e8a9d3aa20de467ccc10f57813841edd19fb59bc4af906020016106c3565b610d5e6111b4565b610d666110cb565b610d718888886111df565b87358314610d9257604051630e0a4f9760e31b815260040160405180910390fd5b610d9b886114df565b610da98886868686866116ba565b610db2886118a9565b610dc860015f5160206123985f395f51905f5255565b5050505050505050565b610dda6111b4565b610de26110cb565b610df26040840160208501611f80565b6001600160a01b0316336001600160a01b031614610e23576040516320797f6560e01b815260040160405180910390fd5b610e2e8383836111df565b610e37836114df565b610e4083611970565b610e49836118a9565b610e5f60015f5160206123985f395f51905f5255565b505050565b610e6c610ed5565b600380546001600160a01b0383166001600160a01b03199091168117909155610e9d6002546001600160a01b031690565b6001600160a01b03167f38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e2270060405160405180910390a350565b6002546001600160a01b0316331461043a5760405163118cdaa760e01b8152336004820152602401610615565b5f306001600160a01b037f000000000000000000000000000000000000000000000000000000000000000016148015610f5a57507f000000000000000000000000000000000000000000000000000000000000000046145b15610f8457507f000000000000000000000000000000000000000000000000000000000000000090565b610425604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201527f0000000000000000000000000000000000000000000000000000000000000000918101919091527f000000000000000000000000000000000000000000000000000000000000000060608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b611033611afa565b6003805460ff60a01b191690557f5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa335b6040516001600160a01b03909116815260200160405180910390a1565b5f6110ac61108c610f02565b8360405161190160f01b8152600281019290925260228201526042902090565b92915050565b600380546001600160a01b03191690556106e581611b24565b6110d3611b75565b60025f5160206123985f395f51905f5255565b6110f38383836001611ba4565b610e5f57604051635274afe760e01b81526001600160a01b0384166004820152602401610615565b6111236111b4565b6003805460ff60a01b1916600160a01b1790557f62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a2586110633390565b60606104257f0000000000000000000000000000000000000000000000000000000000000000611c06565b60606104257f0000000000000000000000000000000000000000000000000000000000000000611c06565b600354600160a01b900460ff161561043a5760405163d93c066560e01b815260040160405180910390fd5b8235158061120457505f6111f96040850160208601611f80565b6001600160a01b0316145b8061122657505f61121b6060850160408601611f80565b6001600160a01b0316145b8061124857505f61123d6080850160608601611f80565b6001600160a01b0316145b8061126a57505f61125f60a0850160808601611f80565b6001600160a01b0316145b80611277575060a0830135155b80611298575061128d60e0840160c08501612291565b6001600160801b0316155b156112b657604051630f86180360e41b815260040160405180910390fd5b306112c76040850160208601611f80565b6001600160a01b031614806112f35750306112e860a0850160808601611f80565b6001600160a01b0316145b1561131157604051634e46966960e11b815260040160405180910390fd5b5f83355f90815260076020526040902060060154600160301b900460ff16600381111561134057611340611fb0565b1461136157604051633a233a5760e11b815283356004820152602401610615565b611373610120840161010085016122b7565b65ffffffffffff1642106113b757611393610120840161010085016122b7565b604051633d4d826160e01b815265ffffffffffff9091166004820152602401610615565b60065f6113ca6080860160608701611f80565b6001600160a01b0316815260208101919091526040015f205460ff1661141f576113fa6080840160608501611f80565b604051637d28d76360e11b81526001600160a01b039091166004820152602401610615565b5f611431610100850160e08601612291565b6001600160801b031611801561145057506005546001600160a01b0316155b1561146e5760405163ab90866f60e01b815260040160405180910390fd5b6004546114c2906001600160a01b03166114878561043c565b84848080601f0160208091040260200160405190810160405280939291908181526020018383808284375f92019190915250611c4392505050565b610e5f5760405163271613d560e21b815260040160405180910390fd5b6040518061012001604052808260200160208101906114fe9190611f80565b6001600160a01b0316815260200161151c6060840160408501611f80565b6001600160a01b0316815260200161153a6080840160608501611f80565b6001600160a01b0316815260200161155860a0840160808501611f80565b6001600160a01b0316815260a0830135602082015260400161158060e0840160c08501612291565b6001600160801b0316815260200161159f610100840160e08501612291565b6001600160801b0316815265ffffffffffff421660208201526040016001905281355f90815260076020908152604091829020835181546001600160a01b039182166001600160a01b031991821617835592850151600183018054918316918516919091179055928401516002820180549185169184169190911790556060840151600380830180549290951691909316179092556080830151600483015560a083015160c08401516001600160801b03908116600160801b02911617600583015560e083015160068301805465ffffffffffff90921665ffffffffffff1983168117825561010086015193919266ffffffffffffff19161790600160301b9084908111156116b0576116b0611fb0565b0217905550505050565b5f6116cc610100880160e08901612291565b6001600160801b03166116e560e0890160c08a01612291565b6001600160801b03166116f891906122f0565b90505f61170b6080890160608a01611f80565b6040516370a0823160e01b81523060048201529091505f906001600160a01b038316906370a0823190602401602060405180830381865afa158015611752573d5f5f3e3d5ffd5b505050506040513d601f19601f820116820180604052508101906117769190612303565b905061178860808a0160608b01611f80565b6001600160a01b03166388b7ab636117a660408c0160208d01611f80565b30868c8c8c8c8c6040518963ffffffff1660e01b81526004016117d098979695949392919061231a565b5f604051808303815f87803b1580156117e7575f5ffd5b505af11580156117f9573d5f5f3e3d5ffd5b50506040516370a0823160e01b81523060048201525f92508391506001600160a01b038516906370a0823190602401602060405180830381865afa158015611843573d5f5f3e3d5ffd5b505050506040513d601f19601f820116820180604052508101906118679190612303565b6118719190612384565b905083811461189d576040516307c777d560e51b81526004810185905260248101829052604401610615565b50505050505050505050565b6118b96080820160608301611f80565b6001600160a01b03166118d26040830160208401611f80565b6001600160a01b031682357fa85a7afe97d66c256d5a499200c0daebb388e2911cad018b5e55361d8123995361190e6060860160408701611f80565b60a086013561192360e0880160c08901612291565b611934610100890160e08a01612291565b604080516001600160a01b0395909516855260208501939093526001600160801b0391821684840152166060830152519081900360800190a450565b5f611982610100830160e08401612291565b6001600160801b031661199b60e0840160c08501612291565b6001600160801b03166119ae91906122f0565b90505f6119c16080840160608501611f80565b6040516370a0823160e01b81523060048201529091505f906001600160a01b038316906370a0823190602401602060405180830381865afa158015611a08573d5f5f3e3d5ffd5b505050506040513d601f19601f82011682018060405250810190611a2c9190612303565b9050611a53611a416040860160208701611f80565b6001600160a01b038416903086611cb4565b6040516370a0823160e01b81523060048201525f9082906001600160a01b038516906370a0823190602401602060405180830381865afa158015611a99573d5f5f3e3d5ffd5b505050506040513d601f19601f82011682018060405250810190611abd9190612303565b611ac79190612384565b9050838114611af3576040516307c777d560e51b81526004810185905260248101829052604401610615565b5050505050565b600354600160a01b900460ff1661043a57604051638dfc202b60e01b815260040160405180910390fd5b600280546001600160a01b038381166001600160a01b0319831681179093556040519116919082907f8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0905f90a35050565b5f5160206123985f395f51905f525460020361043a57604051633ee5aeb560e01b815260040160405180910390fd5b60405163a9059cbb60e01b5f8181526001600160a01b038616600452602485905291602083604481808b5af1925060015f51148316611bfa578383151615611bee573d5f823e3d81fd5b5f873b113d1516831692505b60405250949350505050565b60605f611c1283611cf0565b6040805160208082528183019092529192505f91906020820181803683375050509182525060208101929092525090565b5f836001600160a01b03163b5f03611ca1575f5f611c618585611d17565b5090925090505f816003811115611c7a57611c7a611fb0565b148015611c985750856001600160a01b0316826001600160a01b0316145b92505050610565565b611cac848484611d60565b949350505050565b611cc2848484846001611dc5565b611cea57604051635274afe760e01b81526001600160a01b0385166004820152602401610615565b50505050565b5f60ff8216601f8111156110ac57604051632cd44ac360e21b815260040160405180910390fd5b5f5f5f8351604103611d4e576020840151604085015160608601515f1a611d4088828585611e32565b955095509550505050611d59565b505081515f91506002905b9250925092565b805160408051630b135d3f60e11b8082526004820186905260248201929092525f92906020820185604483015e5f82606483010152601f820160051c60051b915060205f60648401838a5afa9050825f5114601f3d1116811693505050509392505050565b6040516323b872dd60e01b5f8181526001600160a01b038781166004528616602452604485905291602083606481808c5af1925060015f51148316611e21578383151615611e15573d5f823e3d81fd5b5f883b113d1516831692505b604052505f60605295945050505050565b5f80807f7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0841115611e6b57505f91506003905082611ef0565b604080515f808252602082018084528a905260ff891692820192909252606081018790526080810186905260019060a0016020604051602081039080840390855afa158015611ebc573d5f5f3e3d5ffd5b5050604051601f1901519150506001600160a01b038116611ee757505f925060019150829050611ef0565b92505f91508190505b9450945094915050565b80356001600160a01b0381168114611f10575f5ffd5b919050565b5f5f60408385031215611f26575f5ffd5b611f2f83611efa565b915060208301358015158114611f43575f5ffd5b809150509250929050565b5f6101208284031215611f5f575f5ffd5b50919050565b5f6101208284031215611f76575f5ffd5b6105658383611f4e565b5f60208284031215611f90575f5ffd5b61056582611efa565b5f60208284031215611fa9575f5ffd5b5035919050565b634e487b7160e01b5f52602160045260245ffd5b60048110611fe057634e487b7160e01b5f52602160045260245ffd5b9052565b81516001600160a01b03908116825260208084015182169083015260408084015182169083015260608084015191821690830152610120820190506080830151608083015260a083015161204360a08401826001600160801b03169052565b5060c083015161205e60c08401826001600160801b03169052565b5060e083015161207860e084018265ffffffffffff169052565b5061010083015161208d610100840182611fc4565b5092915050565b5f81518084528060208401602086015e5f602082860101526020601f19601f83011685010191505092915050565b60ff60f81b8816815260e060208201525f6120e060e0830189612094565b82810360408401526120f28189612094565b606084018890526001600160a01b038716608085015260a0840186905283810360c0850152845180825260208087019350909101905f5b81811015612147578351835260209384019390920191600101612129565b50909b9a5050505050505050505050565b5f5f83601f840112612168575f5ffd5b50813567ffffffffffffffff81111561217f575f5ffd5b602083019150836020828501011115612196575f5ffd5b9250929050565b5f5f5f5f5f5f5f5f6101c0898b0312156121b5575f5ffd5b6121bf8a8a611f4e565b975061012089013567ffffffffffffffff8111156121db575f5ffd5b6121e78b828c01612158565b9098509650506101408901359450610160890135935061018089013592506101a089013567ffffffffffffffff81111561221f575f5ffd5b61222b8b828c01612158565b999c989b5096995094979396929594505050565b5f5f5f6101408486031215612252575f5ffd5b61225c8585611f4e565b925061012084013567ffffffffffffffff811115612278575f5ffd5b61228486828701612158565b9497909650939450505050565b5f602082840312156122a1575f5ffd5b81356001600160801b0381168114610565575f5ffd5b5f602082840312156122c7575f5ffd5b813565ffffffffffff81168114610565575f5ffd5b634e487b7160e01b5f52601160045260245ffd5b808201808211156110ac576110ac6122dc565b5f60208284031215612313575f5ffd5b5051919050565b6001600160a01b0389811682528816602082015260408101879052606081018690526080810185905260a0810184905260e060c08201819052810182905281836101008301375f81830161010090810191909152601f909201601f19160101979650505050505050565b818103818111156110ac576110ac6122dc56fe9b779b17422d0df92223018b32b4d1fa46e071723d6817e2486d003becc55f00a2646970667358221220486f9e115ed9ea1d8a5320d0d6406e49482476ce76fcc61429008892de051d9c64736f6c634300081c0033",
}

// TookenDvPEscrowABI is the input ABI used to generate the binding from.
// Deprecated: Use TookenDvPEscrowMetaData.ABI instead.
var TookenDvPEscrowABI = TookenDvPEscrowMetaData.ABI

// TookenDvPEscrowBin is the compiled bytecode used for deploying new contracts.
// Deprecated: Use TookenDvPEscrowMetaData.Bin instead.
var TookenDvPEscrowBin = TookenDvPEscrowMetaData.Bin

// DeployTookenDvPEscrow deploys a new Ethereum contract, binding an instance of TookenDvPEscrow to it.
func DeployTookenDvPEscrow(auth *bind.TransactOpts, backend bind.ContractBackend, initialOwner common.Address, initialOperator common.Address, initialFeeTreasury common.Address) (common.Address, *types.Transaction, *TookenDvPEscrow, error) {
	parsed, err := TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	if parsed == nil {
		return common.Address{}, nil, nil, errors.New("GetABI returned nil")
	}

	address, tx, contract, err := bind.DeployContract(auth, *parsed, common.FromHex(TookenDvPEscrowBin), backend, initialOwner, initialOperator, initialFeeTreasury)
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	return address, tx, &TookenDvPEscrow{TookenDvPEscrowCaller: TookenDvPEscrowCaller{contract: contract}, TookenDvPEscrowTransactor: TookenDvPEscrowTransactor{contract: contract}, TookenDvPEscrowFilterer: TookenDvPEscrowFilterer{contract: contract}}, nil
}

// TookenDvPEscrow is an auto generated Go binding around an Ethereum contract.
type TookenDvPEscrow struct {
	TookenDvPEscrowCaller     // Read-only binding to the contract
	TookenDvPEscrowTransactor // Write-only binding to the contract
	TookenDvPEscrowFilterer   // Log filterer for contract events
}

// TookenDvPEscrowCaller is an auto generated read-only Go binding around an Ethereum contract.
type TookenDvPEscrowCaller struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// TookenDvPEscrowTransactor is an auto generated write-only Go binding around an Ethereum contract.
type TookenDvPEscrowTransactor struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// TookenDvPEscrowFilterer is an auto generated log filtering Go binding around an Ethereum contract events.
type TookenDvPEscrowFilterer struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// TookenDvPEscrowSession is an auto generated Go binding around an Ethereum contract,
// with pre-set call and transact options.
type TookenDvPEscrowSession struct {
	Contract     *TookenDvPEscrow  // Generic contract binding to set the session for
	CallOpts     bind.CallOpts     // Call options to use throughout this session
	TransactOpts bind.TransactOpts // Transaction auth options to use throughout this session
}

// TookenDvPEscrowCallerSession is an auto generated read-only Go binding around an Ethereum contract,
// with pre-set call options.
type TookenDvPEscrowCallerSession struct {
	Contract *TookenDvPEscrowCaller // Generic contract caller binding to set the session for
	CallOpts bind.CallOpts          // Call options to use throughout this session
}

// TookenDvPEscrowTransactorSession is an auto generated write-only Go binding around an Ethereum contract,
// with pre-set transact options.
type TookenDvPEscrowTransactorSession struct {
	Contract     *TookenDvPEscrowTransactor // Generic contract transactor binding to set the session for
	TransactOpts bind.TransactOpts          // Transaction auth options to use throughout this session
}

// TookenDvPEscrowRaw is an auto generated low-level Go binding around an Ethereum contract.
type TookenDvPEscrowRaw struct {
	Contract *TookenDvPEscrow // Generic contract binding to access the raw methods on
}

// TookenDvPEscrowCallerRaw is an auto generated low-level read-only Go binding around an Ethereum contract.
type TookenDvPEscrowCallerRaw struct {
	Contract *TookenDvPEscrowCaller // Generic read-only contract binding to access the raw methods on
}

// TookenDvPEscrowTransactorRaw is an auto generated low-level write-only Go binding around an Ethereum contract.
type TookenDvPEscrowTransactorRaw struct {
	Contract *TookenDvPEscrowTransactor // Generic write-only contract binding to access the raw methods on
}

// NewTookenDvPEscrow creates a new instance of TookenDvPEscrow, bound to a specific deployed contract.
func NewTookenDvPEscrow(address common.Address, backend bind.ContractBackend) (*TookenDvPEscrow, error) {
	contract, err := bindTookenDvPEscrow(address, backend, backend, backend)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrow{TookenDvPEscrowCaller: TookenDvPEscrowCaller{contract: contract}, TookenDvPEscrowTransactor: TookenDvPEscrowTransactor{contract: contract}, TookenDvPEscrowFilterer: TookenDvPEscrowFilterer{contract: contract}}, nil
}

// NewTookenDvPEscrowCaller creates a new read-only instance of TookenDvPEscrow, bound to a specific deployed contract.
func NewTookenDvPEscrowCaller(address common.Address, caller bind.ContractCaller) (*TookenDvPEscrowCaller, error) {
	contract, err := bindTookenDvPEscrow(address, caller, nil, nil)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowCaller{contract: contract}, nil
}

// NewTookenDvPEscrowTransactor creates a new write-only instance of TookenDvPEscrow, bound to a specific deployed contract.
func NewTookenDvPEscrowTransactor(address common.Address, transactor bind.ContractTransactor) (*TookenDvPEscrowTransactor, error) {
	contract, err := bindTookenDvPEscrow(address, nil, transactor, nil)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowTransactor{contract: contract}, nil
}

// NewTookenDvPEscrowFilterer creates a new log filterer instance of TookenDvPEscrow, bound to a specific deployed contract.
func NewTookenDvPEscrowFilterer(address common.Address, filterer bind.ContractFilterer) (*TookenDvPEscrowFilterer, error) {
	contract, err := bindTookenDvPEscrow(address, nil, nil, filterer)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowFilterer{contract: contract}, nil
}

// bindTookenDvPEscrow binds a generic wrapper to an already deployed contract.
func bindTookenDvPEscrow(address common.Address, caller bind.ContractCaller, transactor bind.ContractTransactor, filterer bind.ContractFilterer) (*bind.BoundContract, error) {
	parsed, err := TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	return bind.NewBoundContract(address, *parsed, caller, transactor, filterer), nil
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_TookenDvPEscrow *TookenDvPEscrowRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _TookenDvPEscrow.Contract.TookenDvPEscrowCaller.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_TookenDvPEscrow *TookenDvPEscrowRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.TookenDvPEscrowTransactor.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_TookenDvPEscrow *TookenDvPEscrowRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.TookenDvPEscrowTransactor.contract.Transact(opts, method, params...)
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_TookenDvPEscrow *TookenDvPEscrowCallerRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _TookenDvPEscrow.Contract.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_TookenDvPEscrow *TookenDvPEscrowTransactorRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_TookenDvPEscrow *TookenDvPEscrowTransactorRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.contract.Transact(opts, method, params...)
}

// DOMAINSEPARATOR is a free data retrieval call binding the contract method 0x3644e515.
//
// Solidity: function DOMAIN_SEPARATOR() view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) DOMAINSEPARATOR(opts *bind.CallOpts) ([32]byte, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "DOMAIN_SEPARATOR")

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// DOMAINSEPARATOR is a free data retrieval call binding the contract method 0x3644e515.
//
// Solidity: function DOMAIN_SEPARATOR() view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowSession) DOMAINSEPARATOR() ([32]byte, error) {
	return _TookenDvPEscrow.Contract.DOMAINSEPARATOR(&_TookenDvPEscrow.CallOpts)
}

// DOMAINSEPARATOR is a free data retrieval call binding the contract method 0x3644e515.
//
// Solidity: function DOMAIN_SEPARATOR() view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) DOMAINSEPARATOR() ([32]byte, error) {
	return _TookenDvPEscrow.Contract.DOMAINSEPARATOR(&_TookenDvPEscrow.CallOpts)
}

// EMERGENCYUNLOCKDELAY is a free data retrieval call binding the contract method 0x0e075fa9.
//
// Solidity: function EMERGENCY_UNLOCK_DELAY() view returns(uint48)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) EMERGENCYUNLOCKDELAY(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "EMERGENCY_UNLOCK_DELAY")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// EMERGENCYUNLOCKDELAY is a free data retrieval call binding the contract method 0x0e075fa9.
//
// Solidity: function EMERGENCY_UNLOCK_DELAY() view returns(uint48)
func (_TookenDvPEscrow *TookenDvPEscrowSession) EMERGENCYUNLOCKDELAY() (*big.Int, error) {
	return _TookenDvPEscrow.Contract.EMERGENCYUNLOCKDELAY(&_TookenDvPEscrow.CallOpts)
}

// EMERGENCYUNLOCKDELAY is a free data retrieval call binding the contract method 0x0e075fa9.
//
// Solidity: function EMERGENCY_UNLOCK_DELAY() view returns(uint48)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) EMERGENCYUNLOCKDELAY() (*big.Int, error) {
	return _TookenDvPEscrow.Contract.EMERGENCYUNLOCKDELAY(&_TookenDvPEscrow.CallOpts)
}

// ORDERQUOTETYPEHASH is a free data retrieval call binding the contract method 0xa95a40ea.
//
// Solidity: function ORDER_QUOTE_TYPEHASH() view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) ORDERQUOTETYPEHASH(opts *bind.CallOpts) ([32]byte, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "ORDER_QUOTE_TYPEHASH")

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// ORDERQUOTETYPEHASH is a free data retrieval call binding the contract method 0xa95a40ea.
//
// Solidity: function ORDER_QUOTE_TYPEHASH() view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowSession) ORDERQUOTETYPEHASH() ([32]byte, error) {
	return _TookenDvPEscrow.Contract.ORDERQUOTETYPEHASH(&_TookenDvPEscrow.CallOpts)
}

// ORDERQUOTETYPEHASH is a free data retrieval call binding the contract method 0xa95a40ea.
//
// Solidity: function ORDER_QUOTE_TYPEHASH() view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) ORDERQUOTETYPEHASH() ([32]byte, error) {
	return _TookenDvPEscrow.Contract.ORDERQUOTETYPEHASH(&_TookenDvPEscrow.CallOpts)
}

// AllowedPaymentTokens is a free data retrieval call binding the contract method 0x697d312a.
//
// Solidity: function allowedPaymentTokens(address token) view returns(bool allowed)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) AllowedPaymentTokens(opts *bind.CallOpts, token common.Address) (bool, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "allowedPaymentTokens", token)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// AllowedPaymentTokens is a free data retrieval call binding the contract method 0x697d312a.
//
// Solidity: function allowedPaymentTokens(address token) view returns(bool allowed)
func (_TookenDvPEscrow *TookenDvPEscrowSession) AllowedPaymentTokens(token common.Address) (bool, error) {
	return _TookenDvPEscrow.Contract.AllowedPaymentTokens(&_TookenDvPEscrow.CallOpts, token)
}

// AllowedPaymentTokens is a free data retrieval call binding the contract method 0x697d312a.
//
// Solidity: function allowedPaymentTokens(address token) view returns(bool allowed)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) AllowedPaymentTokens(token common.Address) (bool, error) {
	return _TookenDvPEscrow.Contract.AllowedPaymentTokens(&_TookenDvPEscrow.CallOpts, token)
}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) Eip712Domain(opts *bind.CallOpts) (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "eip712Domain")

	outstruct := new(struct {
		Fields            [1]byte
		Name              string
		Version           string
		ChainId           *big.Int
		VerifyingContract common.Address
		Salt              [32]byte
		Extensions        []*big.Int
	})
	if err != nil {
		return *outstruct, err
	}

	outstruct.Fields = *abi.ConvertType(out[0], new([1]byte)).(*[1]byte)
	outstruct.Name = *abi.ConvertType(out[1], new(string)).(*string)
	outstruct.Version = *abi.ConvertType(out[2], new(string)).(*string)
	outstruct.ChainId = *abi.ConvertType(out[3], new(*big.Int)).(**big.Int)
	outstruct.VerifyingContract = *abi.ConvertType(out[4], new(common.Address)).(*common.Address)
	outstruct.Salt = *abi.ConvertType(out[5], new([32]byte)).(*[32]byte)
	outstruct.Extensions = *abi.ConvertType(out[6], new([]*big.Int)).(*[]*big.Int)

	return *outstruct, err

}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_TookenDvPEscrow *TookenDvPEscrowSession) Eip712Domain() (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	return _TookenDvPEscrow.Contract.Eip712Domain(&_TookenDvPEscrow.CallOpts)
}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) Eip712Domain() (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	return _TookenDvPEscrow.Contract.Eip712Domain(&_TookenDvPEscrow.CallOpts)
}

// FeeTreasury is a free data retrieval call binding the contract method 0x60dc2340.
//
// Solidity: function feeTreasury() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) FeeTreasury(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "feeTreasury")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// FeeTreasury is a free data retrieval call binding the contract method 0x60dc2340.
//
// Solidity: function feeTreasury() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowSession) FeeTreasury() (common.Address, error) {
	return _TookenDvPEscrow.Contract.FeeTreasury(&_TookenDvPEscrow.CallOpts)
}

// FeeTreasury is a free data retrieval call binding the contract method 0x60dc2340.
//
// Solidity: function feeTreasury() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) FeeTreasury() (common.Address, error) {
	return _TookenDvPEscrow.Contract.FeeTreasury(&_TookenDvPEscrow.CallOpts)
}

// GetDeposit is a free data retrieval call binding the contract method 0x7a86983f.
//
// Solidity: function getDeposit(bytes32 orderKey) view returns((address,address,address,address,uint256,uint128,uint128,uint48,uint8))
func (_TookenDvPEscrow *TookenDvPEscrowCaller) GetDeposit(opts *bind.CallOpts, orderKey [32]byte) (TookenDvPEscrowDeposit, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "getDeposit", orderKey)

	if err != nil {
		return *new(TookenDvPEscrowDeposit), err
	}

	out0 := *abi.ConvertType(out[0], new(TookenDvPEscrowDeposit)).(*TookenDvPEscrowDeposit)

	return out0, err

}

// GetDeposit is a free data retrieval call binding the contract method 0x7a86983f.
//
// Solidity: function getDeposit(bytes32 orderKey) view returns((address,address,address,address,uint256,uint128,uint128,uint48,uint8))
func (_TookenDvPEscrow *TookenDvPEscrowSession) GetDeposit(orderKey [32]byte) (TookenDvPEscrowDeposit, error) {
	return _TookenDvPEscrow.Contract.GetDeposit(&_TookenDvPEscrow.CallOpts, orderKey)
}

// GetDeposit is a free data retrieval call binding the contract method 0x7a86983f.
//
// Solidity: function getDeposit(bytes32 orderKey) view returns((address,address,address,address,uint256,uint128,uint128,uint48,uint8))
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) GetDeposit(orderKey [32]byte) (TookenDvPEscrowDeposit, error) {
	return _TookenDvPEscrow.Contract.GetDeposit(&_TookenDvPEscrow.CallOpts, orderKey)
}

// HashOrderQuote is a free data retrieval call binding the contract method 0x624fd1d7.
//
// Solidity: function hashOrderQuote((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote) view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) HashOrderQuote(opts *bind.CallOpts, quote TookenDvPEscrowOrderQuote) ([32]byte, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "hashOrderQuote", quote)

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// HashOrderQuote is a free data retrieval call binding the contract method 0x624fd1d7.
//
// Solidity: function hashOrderQuote((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote) view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowSession) HashOrderQuote(quote TookenDvPEscrowOrderQuote) ([32]byte, error) {
	return _TookenDvPEscrow.Contract.HashOrderQuote(&_TookenDvPEscrow.CallOpts, quote)
}

// HashOrderQuote is a free data retrieval call binding the contract method 0x624fd1d7.
//
// Solidity: function hashOrderQuote((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote) view returns(bytes32)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) HashOrderQuote(quote TookenDvPEscrowOrderQuote) ([32]byte, error) {
	return _TookenDvPEscrow.Contract.HashOrderQuote(&_TookenDvPEscrow.CallOpts, quote)
}

// Operator is a free data retrieval call binding the contract method 0x570ca735.
//
// Solidity: function operator() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) Operator(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "operator")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Operator is a free data retrieval call binding the contract method 0x570ca735.
//
// Solidity: function operator() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowSession) Operator() (common.Address, error) {
	return _TookenDvPEscrow.Contract.Operator(&_TookenDvPEscrow.CallOpts)
}

// Operator is a free data retrieval call binding the contract method 0x570ca735.
//
// Solidity: function operator() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) Operator() (common.Address, error) {
	return _TookenDvPEscrow.Contract.Operator(&_TookenDvPEscrow.CallOpts)
}

// Owner is a free data retrieval call binding the contract method 0x8da5cb5b.
//
// Solidity: function owner() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) Owner(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "owner")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// Owner is a free data retrieval call binding the contract method 0x8da5cb5b.
//
// Solidity: function owner() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowSession) Owner() (common.Address, error) {
	return _TookenDvPEscrow.Contract.Owner(&_TookenDvPEscrow.CallOpts)
}

// Owner is a free data retrieval call binding the contract method 0x8da5cb5b.
//
// Solidity: function owner() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) Owner() (common.Address, error) {
	return _TookenDvPEscrow.Contract.Owner(&_TookenDvPEscrow.CallOpts)
}

// Paused is a free data retrieval call binding the contract method 0x5c975abb.
//
// Solidity: function paused() view returns(bool)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) Paused(opts *bind.CallOpts) (bool, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "paused")

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// Paused is a free data retrieval call binding the contract method 0x5c975abb.
//
// Solidity: function paused() view returns(bool)
func (_TookenDvPEscrow *TookenDvPEscrowSession) Paused() (bool, error) {
	return _TookenDvPEscrow.Contract.Paused(&_TookenDvPEscrow.CallOpts)
}

// Paused is a free data retrieval call binding the contract method 0x5c975abb.
//
// Solidity: function paused() view returns(bool)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) Paused() (bool, error) {
	return _TookenDvPEscrow.Contract.Paused(&_TookenDvPEscrow.CallOpts)
}

// PendingOwner is a free data retrieval call binding the contract method 0xe30c3978.
//
// Solidity: function pendingOwner() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCaller) PendingOwner(opts *bind.CallOpts) (common.Address, error) {
	var out []interface{}
	err := _TookenDvPEscrow.contract.Call(opts, &out, "pendingOwner")

	if err != nil {
		return *new(common.Address), err
	}

	out0 := *abi.ConvertType(out[0], new(common.Address)).(*common.Address)

	return out0, err

}

// PendingOwner is a free data retrieval call binding the contract method 0xe30c3978.
//
// Solidity: function pendingOwner() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowSession) PendingOwner() (common.Address, error) {
	return _TookenDvPEscrow.Contract.PendingOwner(&_TookenDvPEscrow.CallOpts)
}

// PendingOwner is a free data retrieval call binding the contract method 0xe30c3978.
//
// Solidity: function pendingOwner() view returns(address)
func (_TookenDvPEscrow *TookenDvPEscrowCallerSession) PendingOwner() (common.Address, error) {
	return _TookenDvPEscrow.Contract.PendingOwner(&_TookenDvPEscrow.CallOpts)
}

// AcceptOwnership is a paid mutator transaction binding the contract method 0x79ba5097.
//
// Solidity: function acceptOwnership() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) AcceptOwnership(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "acceptOwnership")
}

// AcceptOwnership is a paid mutator transaction binding the contract method 0x79ba5097.
//
// Solidity: function acceptOwnership() returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) AcceptOwnership() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.AcceptOwnership(&_TookenDvPEscrow.TransactOpts)
}

// AcceptOwnership is a paid mutator transaction binding the contract method 0x79ba5097.
//
// Solidity: function acceptOwnership() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) AcceptOwnership() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.AcceptOwnership(&_TookenDvPEscrow.TransactOpts)
}

// Deposit is a paid mutator transaction binding the contract method 0xd7f5384e.
//
// Solidity: function deposit((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote, bytes quoteSig) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) Deposit(opts *bind.TransactOpts, quote TookenDvPEscrowOrderQuote, quoteSig []byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "deposit", quote, quoteSig)
}

// Deposit is a paid mutator transaction binding the contract method 0xd7f5384e.
//
// Solidity: function deposit((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote, bytes quoteSig) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) Deposit(quote TookenDvPEscrowOrderQuote, quoteSig []byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Deposit(&_TookenDvPEscrow.TransactOpts, quote, quoteSig)
}

// Deposit is a paid mutator transaction binding the contract method 0xd7f5384e.
//
// Solidity: function deposit((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote, bytes quoteSig) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) Deposit(quote TookenDvPEscrowOrderQuote, quoteSig []byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Deposit(&_TookenDvPEscrow.TransactOpts, quote, quoteSig)
}

// DepositWithAuthorization is a paid mutator transaction binding the contract method 0xd2fd3cd5.
//
// Solidity: function depositWithAuthorization((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote, bytes quoteSig, uint256 validAfter, uint256 validBefore, bytes32 authNonce, bytes authSig) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) DepositWithAuthorization(opts *bind.TransactOpts, quote TookenDvPEscrowOrderQuote, quoteSig []byte, validAfter *big.Int, validBefore *big.Int, authNonce [32]byte, authSig []byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "depositWithAuthorization", quote, quoteSig, validAfter, validBefore, authNonce, authSig)
}

// DepositWithAuthorization is a paid mutator transaction binding the contract method 0xd2fd3cd5.
//
// Solidity: function depositWithAuthorization((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote, bytes quoteSig, uint256 validAfter, uint256 validBefore, bytes32 authNonce, bytes authSig) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) DepositWithAuthorization(quote TookenDvPEscrowOrderQuote, quoteSig []byte, validAfter *big.Int, validBefore *big.Int, authNonce [32]byte, authSig []byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.DepositWithAuthorization(&_TookenDvPEscrow.TransactOpts, quote, quoteSig, validAfter, validBefore, authNonce, authSig)
}

// DepositWithAuthorization is a paid mutator transaction binding the contract method 0xd2fd3cd5.
//
// Solidity: function depositWithAuthorization((bytes32,address,address,address,address,uint256,uint128,uint128,uint48) quote, bytes quoteSig, uint256 validAfter, uint256 validBefore, bytes32 authNonce, bytes authSig) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) DepositWithAuthorization(quote TookenDvPEscrowOrderQuote, quoteSig []byte, validAfter *big.Int, validBefore *big.Int, authNonce [32]byte, authSig []byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.DepositWithAuthorization(&_TookenDvPEscrow.TransactOpts, quote, quoteSig, validAfter, validBefore, authNonce, authSig)
}

// EmergencyReclaim is a paid mutator transaction binding the contract method 0xd165ac5c.
//
// Solidity: function emergencyReclaim(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) EmergencyReclaim(opts *bind.TransactOpts, orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "emergencyReclaim", orderKey)
}

// EmergencyReclaim is a paid mutator transaction binding the contract method 0xd165ac5c.
//
// Solidity: function emergencyReclaim(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) EmergencyReclaim(orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.EmergencyReclaim(&_TookenDvPEscrow.TransactOpts, orderKey)
}

// EmergencyReclaim is a paid mutator transaction binding the contract method 0xd165ac5c.
//
// Solidity: function emergencyReclaim(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) EmergencyReclaim(orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.EmergencyReclaim(&_TookenDvPEscrow.TransactOpts, orderKey)
}

// Pause is a paid mutator transaction binding the contract method 0x8456cb59.
//
// Solidity: function pause() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) Pause(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "pause")
}

// Pause is a paid mutator transaction binding the contract method 0x8456cb59.
//
// Solidity: function pause() returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) Pause() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Pause(&_TookenDvPEscrow.TransactOpts)
}

// Pause is a paid mutator transaction binding the contract method 0x8456cb59.
//
// Solidity: function pause() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) Pause() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Pause(&_TookenDvPEscrow.TransactOpts)
}

// Refund is a paid mutator transaction binding the contract method 0x7249fbb6.
//
// Solidity: function refund(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) Refund(opts *bind.TransactOpts, orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "refund", orderKey)
}

// Refund is a paid mutator transaction binding the contract method 0x7249fbb6.
//
// Solidity: function refund(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) Refund(orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Refund(&_TookenDvPEscrow.TransactOpts, orderKey)
}

// Refund is a paid mutator transaction binding the contract method 0x7249fbb6.
//
// Solidity: function refund(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) Refund(orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Refund(&_TookenDvPEscrow.TransactOpts, orderKey)
}

// RenounceOwnership is a paid mutator transaction binding the contract method 0x715018a6.
//
// Solidity: function renounceOwnership() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) RenounceOwnership(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "renounceOwnership")
}

// RenounceOwnership is a paid mutator transaction binding the contract method 0x715018a6.
//
// Solidity: function renounceOwnership() returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) RenounceOwnership() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.RenounceOwnership(&_TookenDvPEscrow.TransactOpts)
}

// RenounceOwnership is a paid mutator transaction binding the contract method 0x715018a6.
//
// Solidity: function renounceOwnership() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) RenounceOwnership() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.RenounceOwnership(&_TookenDvPEscrow.TransactOpts)
}

// SetAllowedPaymentToken is a paid mutator transaction binding the contract method 0x1d3c6674.
//
// Solidity: function setAllowedPaymentToken(address token, bool allowed) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) SetAllowedPaymentToken(opts *bind.TransactOpts, token common.Address, allowed bool) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "setAllowedPaymentToken", token, allowed)
}

// SetAllowedPaymentToken is a paid mutator transaction binding the contract method 0x1d3c6674.
//
// Solidity: function setAllowedPaymentToken(address token, bool allowed) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) SetAllowedPaymentToken(token common.Address, allowed bool) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.SetAllowedPaymentToken(&_TookenDvPEscrow.TransactOpts, token, allowed)
}

// SetAllowedPaymentToken is a paid mutator transaction binding the contract method 0x1d3c6674.
//
// Solidity: function setAllowedPaymentToken(address token, bool allowed) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) SetAllowedPaymentToken(token common.Address, allowed bool) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.SetAllowedPaymentToken(&_TookenDvPEscrow.TransactOpts, token, allowed)
}

// SetFeeTreasury is a paid mutator transaction binding the contract method 0xbfa37e37.
//
// Solidity: function setFeeTreasury(address newTreasury) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) SetFeeTreasury(opts *bind.TransactOpts, newTreasury common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "setFeeTreasury", newTreasury)
}

// SetFeeTreasury is a paid mutator transaction binding the contract method 0xbfa37e37.
//
// Solidity: function setFeeTreasury(address newTreasury) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) SetFeeTreasury(newTreasury common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.SetFeeTreasury(&_TookenDvPEscrow.TransactOpts, newTreasury)
}

// SetFeeTreasury is a paid mutator transaction binding the contract method 0xbfa37e37.
//
// Solidity: function setFeeTreasury(address newTreasury) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) SetFeeTreasury(newTreasury common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.SetFeeTreasury(&_TookenDvPEscrow.TransactOpts, newTreasury)
}

// SetOperator is a paid mutator transaction binding the contract method 0xb3ab15fb.
//
// Solidity: function setOperator(address newOperator) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) SetOperator(opts *bind.TransactOpts, newOperator common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "setOperator", newOperator)
}

// SetOperator is a paid mutator transaction binding the contract method 0xb3ab15fb.
//
// Solidity: function setOperator(address newOperator) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) SetOperator(newOperator common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.SetOperator(&_TookenDvPEscrow.TransactOpts, newOperator)
}

// SetOperator is a paid mutator transaction binding the contract method 0xb3ab15fb.
//
// Solidity: function setOperator(address newOperator) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) SetOperator(newOperator common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.SetOperator(&_TookenDvPEscrow.TransactOpts, newOperator)
}

// Settle is a paid mutator transaction binding the contract method 0x987757dd.
//
// Solidity: function settle(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) Settle(opts *bind.TransactOpts, orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "settle", orderKey)
}

// Settle is a paid mutator transaction binding the contract method 0x987757dd.
//
// Solidity: function settle(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) Settle(orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Settle(&_TookenDvPEscrow.TransactOpts, orderKey)
}

// Settle is a paid mutator transaction binding the contract method 0x987757dd.
//
// Solidity: function settle(bytes32 orderKey) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) Settle(orderKey [32]byte) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Settle(&_TookenDvPEscrow.TransactOpts, orderKey)
}

// TransferOwnership is a paid mutator transaction binding the contract method 0xf2fde38b.
//
// Solidity: function transferOwnership(address newOwner) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) TransferOwnership(opts *bind.TransactOpts, newOwner common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "transferOwnership", newOwner)
}

// TransferOwnership is a paid mutator transaction binding the contract method 0xf2fde38b.
//
// Solidity: function transferOwnership(address newOwner) returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) TransferOwnership(newOwner common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.TransferOwnership(&_TookenDvPEscrow.TransactOpts, newOwner)
}

// TransferOwnership is a paid mutator transaction binding the contract method 0xf2fde38b.
//
// Solidity: function transferOwnership(address newOwner) returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) TransferOwnership(newOwner common.Address) (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.TransferOwnership(&_TookenDvPEscrow.TransactOpts, newOwner)
}

// Unpause is a paid mutator transaction binding the contract method 0x3f4ba83a.
//
// Solidity: function unpause() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactor) Unpause(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _TookenDvPEscrow.contract.Transact(opts, "unpause")
}

// Unpause is a paid mutator transaction binding the contract method 0x3f4ba83a.
//
// Solidity: function unpause() returns()
func (_TookenDvPEscrow *TookenDvPEscrowSession) Unpause() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Unpause(&_TookenDvPEscrow.TransactOpts)
}

// Unpause is a paid mutator transaction binding the contract method 0x3f4ba83a.
//
// Solidity: function unpause() returns()
func (_TookenDvPEscrow *TookenDvPEscrowTransactorSession) Unpause() (*types.Transaction, error) {
	return _TookenDvPEscrow.Contract.Unpause(&_TookenDvPEscrow.TransactOpts)
}

// TookenDvPEscrowDepositedIterator is returned from FilterDeposited and is used to iterate over the raw logs and unpacked data for Deposited events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowDepositedIterator struct {
	Event *TookenDvPEscrowDeposited // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowDepositedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowDeposited)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowDeposited)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowDepositedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowDepositedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowDeposited represents a Deposited event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowDeposited struct {
	OrderKey      [32]byte
	Payer         common.Address
	PaymentToken  common.Address
	SecurityToken common.Address
	SharesAmount  *big.Int
	GrossAmount   *big.Int
	FeeAmount     *big.Int
	Raw           types.Log // Blockchain specific contextual infos
}

// FilterDeposited is a free log retrieval operation binding the contract event 0xa85a7afe97d66c256d5a499200c0daebb388e2911cad018b5e55361d81239953.
//
// Solidity: event Deposited(bytes32 indexed orderKey, address indexed payer, address indexed paymentToken, address securityToken, uint256 sharesAmount, uint128 grossAmount, uint128 feeAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterDeposited(opts *bind.FilterOpts, orderKey [][32]byte, payer []common.Address, paymentToken []common.Address) (*TookenDvPEscrowDepositedIterator, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}
	var paymentTokenRule []interface{}
	for _, paymentTokenItem := range paymentToken {
		paymentTokenRule = append(paymentTokenRule, paymentTokenItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "Deposited", orderKeyRule, payerRule, paymentTokenRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowDepositedIterator{contract: _TookenDvPEscrow.contract, event: "Deposited", logs: logs, sub: sub}, nil
}

// WatchDeposited is a free log subscription operation binding the contract event 0xa85a7afe97d66c256d5a499200c0daebb388e2911cad018b5e55361d81239953.
//
// Solidity: event Deposited(bytes32 indexed orderKey, address indexed payer, address indexed paymentToken, address securityToken, uint256 sharesAmount, uint128 grossAmount, uint128 feeAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchDeposited(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowDeposited, orderKey [][32]byte, payer []common.Address, paymentToken []common.Address) (event.Subscription, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}
	var paymentTokenRule []interface{}
	for _, paymentTokenItem := range paymentToken {
		paymentTokenRule = append(paymentTokenRule, paymentTokenItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "Deposited", orderKeyRule, payerRule, paymentTokenRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowDeposited)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "Deposited", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseDeposited is a log parse operation binding the contract event 0xa85a7afe97d66c256d5a499200c0daebb388e2911cad018b5e55361d81239953.
//
// Solidity: event Deposited(bytes32 indexed orderKey, address indexed payer, address indexed paymentToken, address securityToken, uint256 sharesAmount, uint128 grossAmount, uint128 feeAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseDeposited(log types.Log) (*TookenDvPEscrowDeposited, error) {
	event := new(TookenDvPEscrowDeposited)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "Deposited", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowEIP712DomainChangedIterator is returned from FilterEIP712DomainChanged and is used to iterate over the raw logs and unpacked data for EIP712DomainChanged events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowEIP712DomainChangedIterator struct {
	Event *TookenDvPEscrowEIP712DomainChanged // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowEIP712DomainChangedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowEIP712DomainChanged)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowEIP712DomainChanged)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowEIP712DomainChangedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowEIP712DomainChangedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowEIP712DomainChanged represents a EIP712DomainChanged event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowEIP712DomainChanged struct {
	Raw types.Log // Blockchain specific contextual infos
}

// FilterEIP712DomainChanged is a free log retrieval operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterEIP712DomainChanged(opts *bind.FilterOpts) (*TookenDvPEscrowEIP712DomainChangedIterator, error) {

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "EIP712DomainChanged")
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowEIP712DomainChangedIterator{contract: _TookenDvPEscrow.contract, event: "EIP712DomainChanged", logs: logs, sub: sub}, nil
}

// WatchEIP712DomainChanged is a free log subscription operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchEIP712DomainChanged(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowEIP712DomainChanged) (event.Subscription, error) {

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "EIP712DomainChanged")
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowEIP712DomainChanged)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "EIP712DomainChanged", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseEIP712DomainChanged is a log parse operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseEIP712DomainChanged(log types.Log) (*TookenDvPEscrowEIP712DomainChanged, error) {
	event := new(TookenDvPEscrowEIP712DomainChanged)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "EIP712DomainChanged", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowEmergencyReclaimedIterator is returned from FilterEmergencyReclaimed and is used to iterate over the raw logs and unpacked data for EmergencyReclaimed events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowEmergencyReclaimedIterator struct {
	Event *TookenDvPEscrowEmergencyReclaimed // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowEmergencyReclaimedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowEmergencyReclaimed)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowEmergencyReclaimed)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowEmergencyReclaimedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowEmergencyReclaimedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowEmergencyReclaimed represents a EmergencyReclaimed event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowEmergencyReclaimed struct {
	OrderKey    [32]byte
	Payer       common.Address
	TotalAmount *big.Int
	Raw         types.Log // Blockchain specific contextual infos
}

// FilterEmergencyReclaimed is a free log retrieval operation binding the contract event 0x6616ad0e72f45e2b75257e8a9d3aa20de467ccc10f57813841edd19fb59bc4af.
//
// Solidity: event EmergencyReclaimed(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterEmergencyReclaimed(opts *bind.FilterOpts, orderKey [][32]byte, payer []common.Address) (*TookenDvPEscrowEmergencyReclaimedIterator, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "EmergencyReclaimed", orderKeyRule, payerRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowEmergencyReclaimedIterator{contract: _TookenDvPEscrow.contract, event: "EmergencyReclaimed", logs: logs, sub: sub}, nil
}

// WatchEmergencyReclaimed is a free log subscription operation binding the contract event 0x6616ad0e72f45e2b75257e8a9d3aa20de467ccc10f57813841edd19fb59bc4af.
//
// Solidity: event EmergencyReclaimed(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchEmergencyReclaimed(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowEmergencyReclaimed, orderKey [][32]byte, payer []common.Address) (event.Subscription, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "EmergencyReclaimed", orderKeyRule, payerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowEmergencyReclaimed)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "EmergencyReclaimed", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseEmergencyReclaimed is a log parse operation binding the contract event 0x6616ad0e72f45e2b75257e8a9d3aa20de467ccc10f57813841edd19fb59bc4af.
//
// Solidity: event EmergencyReclaimed(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseEmergencyReclaimed(log types.Log) (*TookenDvPEscrowEmergencyReclaimed, error) {
	event := new(TookenDvPEscrowEmergencyReclaimed)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "EmergencyReclaimed", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowFeeTreasuryUpdatedIterator is returned from FilterFeeTreasuryUpdated and is used to iterate over the raw logs and unpacked data for FeeTreasuryUpdated events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowFeeTreasuryUpdatedIterator struct {
	Event *TookenDvPEscrowFeeTreasuryUpdated // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowFeeTreasuryUpdatedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowFeeTreasuryUpdated)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowFeeTreasuryUpdated)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowFeeTreasuryUpdatedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowFeeTreasuryUpdatedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowFeeTreasuryUpdated represents a FeeTreasuryUpdated event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowFeeTreasuryUpdated struct {
	PreviousTreasury common.Address
	NewTreasury      common.Address
	Raw              types.Log // Blockchain specific contextual infos
}

// FilterFeeTreasuryUpdated is a free log retrieval operation binding the contract event 0xb213ad27ce6db647182439e573968415546e6db3ebfb04b3e84d6b0412025d41.
//
// Solidity: event FeeTreasuryUpdated(address indexed previousTreasury, address indexed newTreasury)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterFeeTreasuryUpdated(opts *bind.FilterOpts, previousTreasury []common.Address, newTreasury []common.Address) (*TookenDvPEscrowFeeTreasuryUpdatedIterator, error) {

	var previousTreasuryRule []interface{}
	for _, previousTreasuryItem := range previousTreasury {
		previousTreasuryRule = append(previousTreasuryRule, previousTreasuryItem)
	}
	var newTreasuryRule []interface{}
	for _, newTreasuryItem := range newTreasury {
		newTreasuryRule = append(newTreasuryRule, newTreasuryItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "FeeTreasuryUpdated", previousTreasuryRule, newTreasuryRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowFeeTreasuryUpdatedIterator{contract: _TookenDvPEscrow.contract, event: "FeeTreasuryUpdated", logs: logs, sub: sub}, nil
}

// WatchFeeTreasuryUpdated is a free log subscription operation binding the contract event 0xb213ad27ce6db647182439e573968415546e6db3ebfb04b3e84d6b0412025d41.
//
// Solidity: event FeeTreasuryUpdated(address indexed previousTreasury, address indexed newTreasury)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchFeeTreasuryUpdated(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowFeeTreasuryUpdated, previousTreasury []common.Address, newTreasury []common.Address) (event.Subscription, error) {

	var previousTreasuryRule []interface{}
	for _, previousTreasuryItem := range previousTreasury {
		previousTreasuryRule = append(previousTreasuryRule, previousTreasuryItem)
	}
	var newTreasuryRule []interface{}
	for _, newTreasuryItem := range newTreasury {
		newTreasuryRule = append(newTreasuryRule, newTreasuryItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "FeeTreasuryUpdated", previousTreasuryRule, newTreasuryRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowFeeTreasuryUpdated)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "FeeTreasuryUpdated", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseFeeTreasuryUpdated is a log parse operation binding the contract event 0xb213ad27ce6db647182439e573968415546e6db3ebfb04b3e84d6b0412025d41.
//
// Solidity: event FeeTreasuryUpdated(address indexed previousTreasury, address indexed newTreasury)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseFeeTreasuryUpdated(log types.Log) (*TookenDvPEscrowFeeTreasuryUpdated, error) {
	event := new(TookenDvPEscrowFeeTreasuryUpdated)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "FeeTreasuryUpdated", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowOperatorUpdatedIterator is returned from FilterOperatorUpdated and is used to iterate over the raw logs and unpacked data for OperatorUpdated events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowOperatorUpdatedIterator struct {
	Event *TookenDvPEscrowOperatorUpdated // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowOperatorUpdatedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowOperatorUpdated)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowOperatorUpdated)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowOperatorUpdatedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowOperatorUpdatedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowOperatorUpdated represents a OperatorUpdated event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowOperatorUpdated struct {
	PreviousOperator common.Address
	NewOperator      common.Address
	Raw              types.Log // Blockchain specific contextual infos
}

// FilterOperatorUpdated is a free log retrieval operation binding the contract event 0xfbe5b6cbafb274f445d7fed869dc77a838d8243a22c460de156560e8857cad03.
//
// Solidity: event OperatorUpdated(address indexed previousOperator, address indexed newOperator)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterOperatorUpdated(opts *bind.FilterOpts, previousOperator []common.Address, newOperator []common.Address) (*TookenDvPEscrowOperatorUpdatedIterator, error) {

	var previousOperatorRule []interface{}
	for _, previousOperatorItem := range previousOperator {
		previousOperatorRule = append(previousOperatorRule, previousOperatorItem)
	}
	var newOperatorRule []interface{}
	for _, newOperatorItem := range newOperator {
		newOperatorRule = append(newOperatorRule, newOperatorItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "OperatorUpdated", previousOperatorRule, newOperatorRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowOperatorUpdatedIterator{contract: _TookenDvPEscrow.contract, event: "OperatorUpdated", logs: logs, sub: sub}, nil
}

// WatchOperatorUpdated is a free log subscription operation binding the contract event 0xfbe5b6cbafb274f445d7fed869dc77a838d8243a22c460de156560e8857cad03.
//
// Solidity: event OperatorUpdated(address indexed previousOperator, address indexed newOperator)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchOperatorUpdated(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowOperatorUpdated, previousOperator []common.Address, newOperator []common.Address) (event.Subscription, error) {

	var previousOperatorRule []interface{}
	for _, previousOperatorItem := range previousOperator {
		previousOperatorRule = append(previousOperatorRule, previousOperatorItem)
	}
	var newOperatorRule []interface{}
	for _, newOperatorItem := range newOperator {
		newOperatorRule = append(newOperatorRule, newOperatorItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "OperatorUpdated", previousOperatorRule, newOperatorRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowOperatorUpdated)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "OperatorUpdated", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseOperatorUpdated is a log parse operation binding the contract event 0xfbe5b6cbafb274f445d7fed869dc77a838d8243a22c460de156560e8857cad03.
//
// Solidity: event OperatorUpdated(address indexed previousOperator, address indexed newOperator)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseOperatorUpdated(log types.Log) (*TookenDvPEscrowOperatorUpdated, error) {
	event := new(TookenDvPEscrowOperatorUpdated)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "OperatorUpdated", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowOwnershipTransferStartedIterator is returned from FilterOwnershipTransferStarted and is used to iterate over the raw logs and unpacked data for OwnershipTransferStarted events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowOwnershipTransferStartedIterator struct {
	Event *TookenDvPEscrowOwnershipTransferStarted // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowOwnershipTransferStartedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowOwnershipTransferStarted)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowOwnershipTransferStarted)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowOwnershipTransferStartedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowOwnershipTransferStartedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowOwnershipTransferStarted represents a OwnershipTransferStarted event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowOwnershipTransferStarted struct {
	PreviousOwner common.Address
	NewOwner      common.Address
	Raw           types.Log // Blockchain specific contextual infos
}

// FilterOwnershipTransferStarted is a free log retrieval operation binding the contract event 0x38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e22700.
//
// Solidity: event OwnershipTransferStarted(address indexed previousOwner, address indexed newOwner)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterOwnershipTransferStarted(opts *bind.FilterOpts, previousOwner []common.Address, newOwner []common.Address) (*TookenDvPEscrowOwnershipTransferStartedIterator, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "OwnershipTransferStarted", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowOwnershipTransferStartedIterator{contract: _TookenDvPEscrow.contract, event: "OwnershipTransferStarted", logs: logs, sub: sub}, nil
}

// WatchOwnershipTransferStarted is a free log subscription operation binding the contract event 0x38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e22700.
//
// Solidity: event OwnershipTransferStarted(address indexed previousOwner, address indexed newOwner)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchOwnershipTransferStarted(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowOwnershipTransferStarted, previousOwner []common.Address, newOwner []common.Address) (event.Subscription, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "OwnershipTransferStarted", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowOwnershipTransferStarted)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "OwnershipTransferStarted", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseOwnershipTransferStarted is a log parse operation binding the contract event 0x38d16b8cac22d99fc7c124b9cd0de2d3fa1faef420bfe791d8c362d765e22700.
//
// Solidity: event OwnershipTransferStarted(address indexed previousOwner, address indexed newOwner)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseOwnershipTransferStarted(log types.Log) (*TookenDvPEscrowOwnershipTransferStarted, error) {
	event := new(TookenDvPEscrowOwnershipTransferStarted)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "OwnershipTransferStarted", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowOwnershipTransferredIterator is returned from FilterOwnershipTransferred and is used to iterate over the raw logs and unpacked data for OwnershipTransferred events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowOwnershipTransferredIterator struct {
	Event *TookenDvPEscrowOwnershipTransferred // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowOwnershipTransferredIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowOwnershipTransferred)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowOwnershipTransferred)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowOwnershipTransferredIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowOwnershipTransferredIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowOwnershipTransferred represents a OwnershipTransferred event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowOwnershipTransferred struct {
	PreviousOwner common.Address
	NewOwner      common.Address
	Raw           types.Log // Blockchain specific contextual infos
}

// FilterOwnershipTransferred is a free log retrieval operation binding the contract event 0x8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0.
//
// Solidity: event OwnershipTransferred(address indexed previousOwner, address indexed newOwner)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterOwnershipTransferred(opts *bind.FilterOpts, previousOwner []common.Address, newOwner []common.Address) (*TookenDvPEscrowOwnershipTransferredIterator, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "OwnershipTransferred", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowOwnershipTransferredIterator{contract: _TookenDvPEscrow.contract, event: "OwnershipTransferred", logs: logs, sub: sub}, nil
}

// WatchOwnershipTransferred is a free log subscription operation binding the contract event 0x8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0.
//
// Solidity: event OwnershipTransferred(address indexed previousOwner, address indexed newOwner)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchOwnershipTransferred(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowOwnershipTransferred, previousOwner []common.Address, newOwner []common.Address) (event.Subscription, error) {

	var previousOwnerRule []interface{}
	for _, previousOwnerItem := range previousOwner {
		previousOwnerRule = append(previousOwnerRule, previousOwnerItem)
	}
	var newOwnerRule []interface{}
	for _, newOwnerItem := range newOwner {
		newOwnerRule = append(newOwnerRule, newOwnerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "OwnershipTransferred", previousOwnerRule, newOwnerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowOwnershipTransferred)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "OwnershipTransferred", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseOwnershipTransferred is a log parse operation binding the contract event 0x8be0079c531659141344cd1fd0a4f28419497f9722a3daafe3b4186f6b6457e0.
//
// Solidity: event OwnershipTransferred(address indexed previousOwner, address indexed newOwner)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseOwnershipTransferred(log types.Log) (*TookenDvPEscrowOwnershipTransferred, error) {
	event := new(TookenDvPEscrowOwnershipTransferred)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "OwnershipTransferred", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowPausedIterator is returned from FilterPaused and is used to iterate over the raw logs and unpacked data for Paused events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowPausedIterator struct {
	Event *TookenDvPEscrowPaused // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowPausedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowPaused)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowPaused)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowPausedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowPausedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowPaused represents a Paused event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowPaused struct {
	Account common.Address
	Raw     types.Log // Blockchain specific contextual infos
}

// FilterPaused is a free log retrieval operation binding the contract event 0x62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a258.
//
// Solidity: event Paused(address account)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterPaused(opts *bind.FilterOpts) (*TookenDvPEscrowPausedIterator, error) {

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "Paused")
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowPausedIterator{contract: _TookenDvPEscrow.contract, event: "Paused", logs: logs, sub: sub}, nil
}

// WatchPaused is a free log subscription operation binding the contract event 0x62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a258.
//
// Solidity: event Paused(address account)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchPaused(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowPaused) (event.Subscription, error) {

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "Paused")
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowPaused)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "Paused", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParsePaused is a log parse operation binding the contract event 0x62e78cea01bee320cd4e420270b5ea74000d11b0c9f74754ebdbfc544b05a258.
//
// Solidity: event Paused(address account)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParsePaused(log types.Log) (*TookenDvPEscrowPaused, error) {
	event := new(TookenDvPEscrowPaused)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "Paused", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowPaymentTokenAllowedIterator is returned from FilterPaymentTokenAllowed and is used to iterate over the raw logs and unpacked data for PaymentTokenAllowed events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowPaymentTokenAllowedIterator struct {
	Event *TookenDvPEscrowPaymentTokenAllowed // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowPaymentTokenAllowedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowPaymentTokenAllowed)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowPaymentTokenAllowed)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowPaymentTokenAllowedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowPaymentTokenAllowedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowPaymentTokenAllowed represents a PaymentTokenAllowed event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowPaymentTokenAllowed struct {
	Token   common.Address
	Allowed bool
	Raw     types.Log // Blockchain specific contextual infos
}

// FilterPaymentTokenAllowed is a free log retrieval operation binding the contract event 0x44fd9e401d43b510a520ef2a3cee9de208a5ee753db6e62ed7b96714290e81e0.
//
// Solidity: event PaymentTokenAllowed(address indexed token, bool allowed)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterPaymentTokenAllowed(opts *bind.FilterOpts, token []common.Address) (*TookenDvPEscrowPaymentTokenAllowedIterator, error) {

	var tokenRule []interface{}
	for _, tokenItem := range token {
		tokenRule = append(tokenRule, tokenItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "PaymentTokenAllowed", tokenRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowPaymentTokenAllowedIterator{contract: _TookenDvPEscrow.contract, event: "PaymentTokenAllowed", logs: logs, sub: sub}, nil
}

// WatchPaymentTokenAllowed is a free log subscription operation binding the contract event 0x44fd9e401d43b510a520ef2a3cee9de208a5ee753db6e62ed7b96714290e81e0.
//
// Solidity: event PaymentTokenAllowed(address indexed token, bool allowed)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchPaymentTokenAllowed(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowPaymentTokenAllowed, token []common.Address) (event.Subscription, error) {

	var tokenRule []interface{}
	for _, tokenItem := range token {
		tokenRule = append(tokenRule, tokenItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "PaymentTokenAllowed", tokenRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowPaymentTokenAllowed)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "PaymentTokenAllowed", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParsePaymentTokenAllowed is a log parse operation binding the contract event 0x44fd9e401d43b510a520ef2a3cee9de208a5ee753db6e62ed7b96714290e81e0.
//
// Solidity: event PaymentTokenAllowed(address indexed token, bool allowed)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParsePaymentTokenAllowed(log types.Log) (*TookenDvPEscrowPaymentTokenAllowed, error) {
	event := new(TookenDvPEscrowPaymentTokenAllowed)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "PaymentTokenAllowed", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowRefundedIterator is returned from FilterRefunded and is used to iterate over the raw logs and unpacked data for Refunded events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowRefundedIterator struct {
	Event *TookenDvPEscrowRefunded // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowRefundedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowRefunded)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowRefunded)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowRefundedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowRefundedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowRefunded represents a Refunded event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowRefunded struct {
	OrderKey    [32]byte
	Payer       common.Address
	TotalAmount *big.Int
	Raw         types.Log // Blockchain specific contextual infos
}

// FilterRefunded is a free log retrieval operation binding the contract event 0xf552ca82e113ac3c539c3d617f29fcd19c172a0c75dad017555c9e109f7fe183.
//
// Solidity: event Refunded(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterRefunded(opts *bind.FilterOpts, orderKey [][32]byte, payer []common.Address) (*TookenDvPEscrowRefundedIterator, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "Refunded", orderKeyRule, payerRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowRefundedIterator{contract: _TookenDvPEscrow.contract, event: "Refunded", logs: logs, sub: sub}, nil
}

// WatchRefunded is a free log subscription operation binding the contract event 0xf552ca82e113ac3c539c3d617f29fcd19c172a0c75dad017555c9e109f7fe183.
//
// Solidity: event Refunded(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchRefunded(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowRefunded, orderKey [][32]byte, payer []common.Address) (event.Subscription, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "Refunded", orderKeyRule, payerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowRefunded)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "Refunded", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseRefunded is a log parse operation binding the contract event 0xf552ca82e113ac3c539c3d617f29fcd19c172a0c75dad017555c9e109f7fe183.
//
// Solidity: event Refunded(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseRefunded(log types.Log) (*TookenDvPEscrowRefunded, error) {
	event := new(TookenDvPEscrowRefunded)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "Refunded", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowSettledIterator is returned from FilterSettled and is used to iterate over the raw logs and unpacked data for Settled events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowSettledIterator struct {
	Event *TookenDvPEscrowSettled // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowSettledIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowSettled)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowSettled)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowSettledIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowSettledIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowSettled represents a Settled event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowSettled struct {
	OrderKey     [32]byte
	Payer        common.Address
	SharesAmount *big.Int
	GrossAmount  *big.Int
	FeeAmount    *big.Int
	Raw          types.Log // Blockchain specific contextual infos
}

// FilterSettled is a free log retrieval operation binding the contract event 0xa8e994a0c957bea447aa6e22c12421b055b1be4bbcaf15c4e6746923f169c007.
//
// Solidity: event Settled(bytes32 indexed orderKey, address indexed payer, uint256 sharesAmount, uint128 grossAmount, uint128 feeAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterSettled(opts *bind.FilterOpts, orderKey [][32]byte, payer []common.Address) (*TookenDvPEscrowSettledIterator, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "Settled", orderKeyRule, payerRule)
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowSettledIterator{contract: _TookenDvPEscrow.contract, event: "Settled", logs: logs, sub: sub}, nil
}

// WatchSettled is a free log subscription operation binding the contract event 0xa8e994a0c957bea447aa6e22c12421b055b1be4bbcaf15c4e6746923f169c007.
//
// Solidity: event Settled(bytes32 indexed orderKey, address indexed payer, uint256 sharesAmount, uint128 grossAmount, uint128 feeAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchSettled(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowSettled, orderKey [][32]byte, payer []common.Address) (event.Subscription, error) {

	var orderKeyRule []interface{}
	for _, orderKeyItem := range orderKey {
		orderKeyRule = append(orderKeyRule, orderKeyItem)
	}
	var payerRule []interface{}
	for _, payerItem := range payer {
		payerRule = append(payerRule, payerItem)
	}

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "Settled", orderKeyRule, payerRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowSettled)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "Settled", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseSettled is a log parse operation binding the contract event 0xa8e994a0c957bea447aa6e22c12421b055b1be4bbcaf15c4e6746923f169c007.
//
// Solidity: event Settled(bytes32 indexed orderKey, address indexed payer, uint256 sharesAmount, uint128 grossAmount, uint128 feeAmount)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseSettled(log types.Log) (*TookenDvPEscrowSettled, error) {
	event := new(TookenDvPEscrowSettled)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "Settled", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// TookenDvPEscrowUnpausedIterator is returned from FilterUnpaused and is used to iterate over the raw logs and unpacked data for Unpaused events raised by the TookenDvPEscrow contract.
type TookenDvPEscrowUnpausedIterator struct {
	Event *TookenDvPEscrowUnpaused // Event containing the contract specifics and raw log

	contract *bind.BoundContract // Generic contract to use for unpacking event data
	event    string              // Event name to use for unpacking event data

	logs chan types.Log        // Log channel receiving the found contract events
	sub  ethereum.Subscription // Subscription for errors, completion and termination
	done bool                  // Whether the subscription completed delivering logs
	fail error                 // Occurred error to stop iteration
}

// Next advances the iterator to the subsequent event, returning whether there
// are any more events found. In case of a retrieval or parsing error, false is
// returned and Error() can be queried for the exact failure.
func (it *TookenDvPEscrowUnpausedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(TookenDvPEscrowUnpaused)
			if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
				it.fail = err
				return false
			}
			it.Event.Raw = log
			return true

		default:
			return false
		}
	}
	// Iterator still in progress, wait for either a data or an error event
	select {
	case log := <-it.logs:
		it.Event = new(TookenDvPEscrowUnpaused)
		if err := it.contract.UnpackLog(it.Event, it.event, log); err != nil {
			it.fail = err
			return false
		}
		it.Event.Raw = log
		return true

	case err := <-it.sub.Err():
		it.done = true
		it.fail = err
		return it.Next()
	}
}

// Error returns any retrieval or parsing error occurred during filtering.
func (it *TookenDvPEscrowUnpausedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *TookenDvPEscrowUnpausedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// TookenDvPEscrowUnpaused represents a Unpaused event raised by the TookenDvPEscrow contract.
type TookenDvPEscrowUnpaused struct {
	Account common.Address
	Raw     types.Log // Blockchain specific contextual infos
}

// FilterUnpaused is a free log retrieval operation binding the contract event 0x5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa.
//
// Solidity: event Unpaused(address account)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) FilterUnpaused(opts *bind.FilterOpts) (*TookenDvPEscrowUnpausedIterator, error) {

	logs, sub, err := _TookenDvPEscrow.contract.FilterLogs(opts, "Unpaused")
	if err != nil {
		return nil, err
	}
	return &TookenDvPEscrowUnpausedIterator{contract: _TookenDvPEscrow.contract, event: "Unpaused", logs: logs, sub: sub}, nil
}

// WatchUnpaused is a free log subscription operation binding the contract event 0x5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa.
//
// Solidity: event Unpaused(address account)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) WatchUnpaused(opts *bind.WatchOpts, sink chan<- *TookenDvPEscrowUnpaused) (event.Subscription, error) {

	logs, sub, err := _TookenDvPEscrow.contract.WatchLogs(opts, "Unpaused")
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(TookenDvPEscrowUnpaused)
				if err := _TookenDvPEscrow.contract.UnpackLog(event, "Unpaused", log); err != nil {
					return err
				}
				event.Raw = log

				select {
				case sink <- event:
				case err := <-sub.Err():
					return err
				case <-quit:
					return nil
				}
			case err := <-sub.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// ParseUnpaused is a log parse operation binding the contract event 0x5db9ee0a495bf2e6ff9c91a7834c1ba4fdd244a5e8aa4e537bd38aeae4b073aa.
//
// Solidity: event Unpaused(address account)
func (_TookenDvPEscrow *TookenDvPEscrowFilterer) ParseUnpaused(log types.Log) (*TookenDvPEscrowUnpaused, error) {
	event := new(TookenDvPEscrowUnpaused)
	if err := _TookenDvPEscrow.contract.UnpackLog(event, "Unpaused", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}
