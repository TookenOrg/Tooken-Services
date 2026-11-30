// Code generated - DO NOT EDIT.
// This file is a generated binding and any manual changes will be lost.

package mocks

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

// MockEIP3009StablecoinMetaData contains all meta data concerning the MockEIP3009Stablecoin contract.
var MockEIP3009StablecoinMetaData = &bind.MetaData{
	ABI: "[{\"inputs\":[{\"internalType\":\"string\",\"name\":\"name_\",\"type\":\"string\"},{\"internalType\":\"string\",\"name\":\"symbol_\",\"type\":\"string\"},{\"internalType\":\"uint8\",\"name\":\"decimals_\",\"type\":\"uint8\"}],\"stateMutability\":\"nonpayable\",\"type\":\"constructor\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"spender\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"allowance\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"needed\",\"type\":\"uint256\"}],\"name\":\"ERC20InsufficientAllowance\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"sender\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"balance\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"needed\",\"type\":\"uint256\"}],\"name\":\"ERC20InsufficientBalance\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"approver\",\"type\":\"address\"}],\"name\":\"ERC20InvalidApprover\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"receiver\",\"type\":\"address\"}],\"name\":\"ERC20InvalidReceiver\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"sender\",\"type\":\"address\"}],\"name\":\"ERC20InvalidSender\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"spender\",\"type\":\"address\"}],\"name\":\"ERC20InvalidSpender\",\"type\":\"error\"},{\"inputs\":[],\"name\":\"InvalidShortString\",\"type\":\"error\"},{\"inputs\":[{\"internalType\":\"string\",\"name\":\"str\",\"type\":\"string\"}],\"name\":\"StringTooLong\",\"type\":\"error\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"owner\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"spender\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"uint256\",\"name\":\"value\",\"type\":\"uint256\"}],\"name\":\"Approval\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"authorizer\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"bytes32\",\"name\":\"nonce\",\"type\":\"bytes32\"}],\"name\":\"AuthorizationUsed\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[],\"name\":\"EIP712DomainChanged\",\"type\":\"event\"},{\"anonymous\":false,\"inputs\":[{\"indexed\":true,\"internalType\":\"address\",\"name\":\"from\",\"type\":\"address\"},{\"indexed\":true,\"internalType\":\"address\",\"name\":\"to\",\"type\":\"address\"},{\"indexed\":false,\"internalType\":\"uint256\",\"name\":\"value\",\"type\":\"uint256\"}],\"name\":\"Transfer\",\"type\":\"event\"},{\"inputs\":[],\"name\":\"DOMAIN_SEPARATOR\",\"outputs\":[{\"internalType\":\"bytes32\",\"name\":\"\",\"type\":\"bytes32\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"RECEIVE_WITH_AUTHORIZATION_TYPEHASH\",\"outputs\":[{\"internalType\":\"bytes32\",\"name\":\"\",\"type\":\"bytes32\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"owner\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"spender\",\"type\":\"address\"}],\"name\":\"allowance\",\"outputs\":[{\"internalType\":\"uint256\",\"name\":\"\",\"type\":\"uint256\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"spender\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"value\",\"type\":\"uint256\"}],\"name\":\"approve\",\"outputs\":[{\"internalType\":\"bool\",\"name\":\"\",\"type\":\"bool\"}],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"authorizer\",\"type\":\"address\"},{\"internalType\":\"bytes32\",\"name\":\"nonce\",\"type\":\"bytes32\"}],\"name\":\"authorizationState\",\"outputs\":[{\"internalType\":\"bool\",\"name\":\"\",\"type\":\"bool\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"account\",\"type\":\"address\"}],\"name\":\"balanceOf\",\"outputs\":[{\"internalType\":\"uint256\",\"name\":\"\",\"type\":\"uint256\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"decimals\",\"outputs\":[{\"internalType\":\"uint8\",\"name\":\"\",\"type\":\"uint8\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"eip712Domain\",\"outputs\":[{\"internalType\":\"bytes1\",\"name\":\"fields\",\"type\":\"bytes1\"},{\"internalType\":\"string\",\"name\":\"name\",\"type\":\"string\"},{\"internalType\":\"string\",\"name\":\"version\",\"type\":\"string\"},{\"internalType\":\"uint256\",\"name\":\"chainId\",\"type\":\"uint256\"},{\"internalType\":\"address\",\"name\":\"verifyingContract\",\"type\":\"address\"},{\"internalType\":\"bytes32\",\"name\":\"salt\",\"type\":\"bytes32\"},{\"internalType\":\"uint256[]\",\"name\":\"extensions\",\"type\":\"uint256[]\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"to\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"amount\",\"type\":\"uint256\"}],\"name\":\"mint\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"name\",\"outputs\":[{\"internalType\":\"string\",\"name\":\"\",\"type\":\"string\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"from\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"to\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"value\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"validAfter\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"validBefore\",\"type\":\"uint256\"},{\"internalType\":\"bytes32\",\"name\":\"nonce\",\"type\":\"bytes32\"},{\"internalType\":\"bytes\",\"name\":\"signature\",\"type\":\"bytes\"}],\"name\":\"receiveWithAuthorization\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"from\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"to\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"value\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"validAfter\",\"type\":\"uint256\"},{\"internalType\":\"uint256\",\"name\":\"validBefore\",\"type\":\"uint256\"},{\"internalType\":\"bytes32\",\"name\":\"nonce\",\"type\":\"bytes32\"},{\"internalType\":\"uint8\",\"name\":\"v\",\"type\":\"uint8\"},{\"internalType\":\"bytes32\",\"name\":\"r\",\"type\":\"bytes32\"},{\"internalType\":\"bytes32\",\"name\":\"s\",\"type\":\"bytes32\"}],\"name\":\"receiveWithAuthorization\",\"outputs\":[],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"symbol\",\"outputs\":[{\"internalType\":\"string\",\"name\":\"\",\"type\":\"string\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[],\"name\":\"totalSupply\",\"outputs\":[{\"internalType\":\"uint256\",\"name\":\"\",\"type\":\"uint256\"}],\"stateMutability\":\"view\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"to\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"value\",\"type\":\"uint256\"}],\"name\":\"transfer\",\"outputs\":[{\"internalType\":\"bool\",\"name\":\"\",\"type\":\"bool\"}],\"stateMutability\":\"nonpayable\",\"type\":\"function\"},{\"inputs\":[{\"internalType\":\"address\",\"name\":\"from\",\"type\":\"address\"},{\"internalType\":\"address\",\"name\":\"to\",\"type\":\"address\"},{\"internalType\":\"uint256\",\"name\":\"value\",\"type\":\"uint256\"}],\"name\":\"transferFrom\",\"outputs\":[{\"internalType\":\"bool\",\"name\":\"\",\"type\":\"bool\"}],\"stateMutability\":\"nonpayable\",\"type\":\"function\"}]",
	Bin: "0x610180604052348015610010575f5ffd5b506040516116ca3803806116ca83398101604081905261002f9161020a565b6040805180820190915260018152601960f91b6020820152839081846003610057838261030b565b506004610064828261030b565b5050506100768261012760201b60201c565b6101205261008381610127565b61014052815160208084019190912060e052815190820120610100524660a05261010f60e05161010051604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201529081019290925260608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b60805250503060c05260ff16610160525061041d9050565b5f5f829050601f8151111561015a578260405163305a27a960e01b815260040161015191906103c5565b60405180910390fd5b8051610165826103fa565b179392505050565b634e487b7160e01b5f52604160045260245ffd5b5f82601f830112610190575f5ffd5b81516001600160401b038111156101a9576101a961016d565b604051601f8201601f19908116603f011681016001600160401b03811182821017156101d7576101d761016d565b6040528181528382016020018510156101ee575f5ffd5b8160208501602083015e5f918101602001919091529392505050565b5f5f5f6060848603121561021c575f5ffd5b83516001600160401b03811115610231575f5ffd5b61023d86828701610181565b602086015190945090506001600160401b0381111561025a575f5ffd5b61026686828701610181565b925050604084015160ff8116811461027c575f5ffd5b809150509250925092565b600181811c9082168061029b57607f821691505b6020821081036102b957634e487b7160e01b5f52602260045260245ffd5b50919050565b601f82111561030657805f5260205f20601f840160051c810160208510156102e45750805b601f840160051c820191505b81811015610303575f81556001016102f0565b50505b505050565b81516001600160401b038111156103245761032461016d565b610338816103328454610287565b846102bf565b6020601f82116001811461036a575f83156103535750848201515b5f19600385901b1c1916600184901b178455610303565b5f84815260208120601f198516915b828110156103995787850151825560209485019460019092019101610379565b50848210156103b657868401515f19600387901b60f8161c191681555b50505050600190811b01905550565b602081525f82518060208401528060208501604085015e5f604082850101526040601f19601f83011684010191505092915050565b805160208083015191908110156102b9575f1960209190910360031b1b16919050565b60805160a05160c05160e051610100516101205161014051610160516112526104785f395f61016c01525f61070801525f6106dd01525f61065201525f61062a01525f61058501525f6105af01525f6105d901526112525ff3fe608060405234801561000f575f5ffd5b50600436106100fb575f3560e01c80637f2eecc311610093578063a9059cbb11610063578063a9059cbb14610238578063dd62ed3e1461024b578063e94a010214610283578063ef55bec6146102bb575f5ffd5b80637f2eecc3146101db57806384b0196e1461020257806388b7ab631461021d57806395d89b4114610230575f5ffd5b8063313ce567116100ce578063313ce567146101655780633644e5151461019657806340c10f191461019e57806370a08231146101b3575f5ffd5b806306fdde03146100ff578063095ea7b31461011d57806318160ddd1461014057806323b872dd14610152575b5f5ffd5b6101076102ce565b6040516101149190610eb4565b60405180910390f35b61013061012b366004610ee1565b61035e565b6040519015158152602001610114565b6002545b604051908152602001610114565b610130610160366004610f09565b610377565b60405160ff7f0000000000000000000000000000000000000000000000000000000000000000168152602001610114565b61014461039c565b6101b16101ac366004610ee1565b6103aa565b005b6101446101c1366004610f43565b6001600160a01b03165f9081526020819052604090205490565b6101447fd099cc98ef71107a616c4f0f941f04c322d8e254fe26b3c6668db87aae413de881565b61020a6103b8565b6040516101149796959493929190610f5c565b6101b161022b366004611006565b6103fa565b610107610412565b610130610246366004610ee1565b610421565b6101446102593660046110fe565b6001600160a01b039182165f90815260016020908152604080832093909416825291909152205490565b610130610291366004610ee1565b6001600160a01b03919091165f908152600760209081526040808320938352929052205460ff1690565b6101b16102c936600461112f565b61042e565b6060600380546102dd906111b1565b80601f0160208091040260200160405190810160405280929190818152602001828054610309906111b1565b80156103545780601f1061032b57610100808354040283529160200191610354565b820191905f5260205f20905b81548152906001019060200180831161033757829003601f168201915b5050505050905090565b5f3361036b818585610489565b60019150505b92915050565b5f3361038485828561049b565b61038f85858561051c565b60019150505b9392505050565b5f6103a5610579565b905090565b6103b482826106a2565b5050565b5f6060805f5f5f60606103c96106d6565b6103d1610701565b604080515f80825260208201909252600f60f81b9b939a50919850469750309650945092509050565b6104098787878787878761072c565b50505050505050565b6060600480546102dd906111b1565b5f3361036b81858561051c565b61047e89898989898988888b60405160200161046a93929190928352602083019190915260f81b6001600160f81b031916604082015260410190565b60405160208183030381529060405261072c565b505050505050505050565b6104968383836001610a18565b505050565b6001600160a01b038381165f908152600160209081526040808320938616835292905220545f19811015610516578181101561050857604051637dc7a0d960e11b81526001600160a01b038416600482015260248101829052604481018390526064015b60405180910390fd5b61051684848484035f610a18565b50505050565b6001600160a01b03831661054557604051634b637e8f60e11b81525f60048201526024016104ff565b6001600160a01b03821661056e5760405163ec442f0560e01b81525f60048201526024016104ff565b610496838383610aea565b5f306001600160a01b037f0000000000000000000000000000000000000000000000000000000000000000161480156105d157507f000000000000000000000000000000000000000000000000000000000000000046145b156105fb57507f000000000000000000000000000000000000000000000000000000000000000090565b6103a5604080517f8b73c3c69bb8fe3d512ecc4cf759cc79239f7b179b0ffacaa9a75d522b39400f60208201527f0000000000000000000000000000000000000000000000000000000000000000918101919091527f000000000000000000000000000000000000000000000000000000000000000060608201524660808201523060a08201525f9060c00160405160208183030381529060405280519060200120905090565b6001600160a01b0382166106cb5760405163ec442f0560e01b81525f60048201526024016104ff565b6103b45f8383610aea565b60606103a57f0000000000000000000000000000000000000000000000000000000000000000610c10565b60606103a57f0000000000000000000000000000000000000000000000000000000000000000610c10565b6001600160a01b03861633146107925760405162461bcd60e51b815260206004820152602560248201527f46696174546f6b656e56323a2063616c6c6572206d7573742062652074686520604482015264706179656560d81b60648201526084016104ff565b8342116107f55760405162461bcd60e51b815260206004820152602b60248201527f46696174546f6b656e56323a20617574686f72697a6174696f6e206973206e6f60448201526a1d081e595d081d985b1a5960aa1b60648201526084016104ff565b8242106108525760405162461bcd60e51b815260206004820152602560248201527f46696174546f6b656e56323a20617574686f72697a6174696f6e2069732065786044820152641c1a5c995960da1b60648201526084016104ff565b6001600160a01b0387165f90815260076020908152604080832085845290915290205460ff16156108dc5760405162461bcd60e51b815260206004820152602e60248201527f46696174546f6b656e56323a20617574686f72697a6174696f6e20697320757360448201526d1959081bdc8818d85b98d95b195960921b60648201526084016104ff565b604080517fd099cc98ef71107a616c4f0f941f04c322d8e254fe26b3c6668db87aae413de86020808301919091526001600160a01b038a811683850152891660608301526080820188905260a0820187905260c0820186905260e08083018690528351808403909101815261010090920190925280519101205f61095f82610c4d565b905061096c898285610c79565b6109b85760405162461bcd60e51b815260206004820152601e60248201527f46696174546f6b656e56323a20696e76616c6964207369676e6174757265000060448201526064016104ff565b6001600160a01b0389165f818152600760209081526040808320888452909152808220805460ff19166001179055518692917f98de503528ee59b575ef0c0a2576a82497bfc029a5685b209e9ec333479b10a591a361047e89898961051c565b6001600160a01b038416610a415760405163e602df0560e01b81525f60048201526024016104ff565b6001600160a01b038316610a6a57604051634a1406b160e11b81525f60048201526024016104ff565b6001600160a01b038085165f908152600160209081526040808320938716835292905220829055801561051657826001600160a01b0316846001600160a01b03167f8c5be1e5ebec7d5bd14f71427d1e84f3dd0314c0f7b2291e5b200ac8c7c3b92584604051610adc91815260200190565b60405180910390a350505050565b6001600160a01b038316610b14578060025f828254610b0991906111e9565b90915550610b849050565b6001600160a01b0383165f9081526020819052604090205481811015610b665760405163391434e360e21b81526001600160a01b038516600482015260248101829052604481018390526064016104ff565b6001600160a01b0384165f9081526020819052604090209082900390555b6001600160a01b038216610ba057600280548290039055610bbe565b6001600160a01b0382165f9081526020819052604090208054820190555b816001600160a01b0316836001600160a01b03167fddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef83604051610c0391815260200190565b60405180910390a3505050565b60605f610c1c83610ce9565b6040805160208082528183019092529192505f91906020820181803683375050509182525060208101929092525090565b5f610371610c59610579565b8360405161190160f01b8152600281019290925260228201526042902090565b5f836001600160a01b03163b5f03610cd7575f5f610c978585610d10565b5090925090505f816003811115610cb057610cb0611208565b148015610cce5750856001600160a01b0316826001600160a01b0316145b92505050610395565b610ce2848484610d59565b9050610395565b5f60ff8216601f81111561037157604051632cd44ac360e21b815260040160405180910390fd5b5f5f5f8351604103610d47576020840151604085015160608601515f1a610d3988828585610dbe565b955095509550505050610d52565b505081515f91506002905b9250925092565b805160408051630b135d3f60e11b8082526004820186905260248201929092525f92906020820185604483015e5f82606483010152601f820160051c60051b915060205f60648401838a5afa9050825f5114601f3d1116811693505050509392505050565b5f80807f7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0841115610df757505f91506003905082610e7c565b604080515f808252602082018084528a905260ff891692820192909252606081018790526080810186905260019060a0016020604051602081039080840390855afa158015610e48573d5f5f3e3d5ffd5b5050604051601f1901519150506001600160a01b038116610e7357505f925060019150829050610e7c565b92505f91508190505b9450945094915050565b5f81518084528060208401602086015e5f602082860101526020601f19601f83011685010191505092915050565b602081525f6103956020830184610e86565b80356001600160a01b0381168114610edc575f5ffd5b919050565b5f5f60408385031215610ef2575f5ffd5b610efb83610ec6565b946020939093013593505050565b5f5f5f60608486031215610f1b575f5ffd5b610f2484610ec6565b9250610f3260208501610ec6565b929592945050506040919091013590565b5f60208284031215610f53575f5ffd5b61039582610ec6565b60ff60f81b8816815260e060208201525f610f7a60e0830189610e86565b8281036040840152610f8c8189610e86565b606084018890526001600160a01b038716608085015260a0840186905283810360c0850152845180825260208087019350909101905f5b81811015610fe1578351835260209384019390920191600101610fc3565b50909b9a5050505050505050505050565b634e487b7160e01b5f52604160045260245ffd5b5f5f5f5f5f5f5f60e0888a03121561101c575f5ffd5b61102588610ec6565b965061103360208901610ec6565b955060408801359450606088013593506080880135925060a0880135915060c088013567ffffffffffffffff81111561106a575f5ffd5b8801601f81018a1361107a575f5ffd5b803567ffffffffffffffff81111561109457611094610ff2565b604051601f8201601f19908116603f0116810167ffffffffffffffff811182821017156110c3576110c3610ff2565b6040528181528282016020018c10156110da575f5ffd5b816020840160208301375f6020838301015280935050505092959891949750929550565b5f5f6040838503121561110f575f5ffd5b61111883610ec6565b915061112660208401610ec6565b90509250929050565b5f5f5f5f5f5f5f5f5f6101208a8c031215611148575f5ffd5b6111518a610ec6565b985061115f60208b01610ec6565b975060408a0135965060608a0135955060808a0135945060a08a0135935060c08a013560ff81168114611190575f5ffd5b989b979a50959894979396929550929360e081013593506101000135919050565b600181811c908216806111c557607f821691505b6020821081036111e357634e487b7160e01b5f52602260045260245ffd5b50919050565b8082018082111561037157634e487b7160e01b5f52601160045260245ffd5b634e487b7160e01b5f52602160045260245ffdfea2646970667358221220e2e806adec964b30422b57f402f5658e645916a28e7bc5056bfefd9480d1a88064736f6c634300081c0033",
}

// MockEIP3009StablecoinABI is the input ABI used to generate the binding from.
// Deprecated: Use MockEIP3009StablecoinMetaData.ABI instead.
var MockEIP3009StablecoinABI = MockEIP3009StablecoinMetaData.ABI

// MockEIP3009StablecoinBin is the compiled bytecode used for deploying new contracts.
// Deprecated: Use MockEIP3009StablecoinMetaData.Bin instead.
var MockEIP3009StablecoinBin = MockEIP3009StablecoinMetaData.Bin

// DeployMockEIP3009Stablecoin deploys a new Ethereum contract, binding an instance of MockEIP3009Stablecoin to it.
func DeployMockEIP3009Stablecoin(auth *bind.TransactOpts, backend bind.ContractBackend, name_ string, symbol_ string, decimals_ uint8) (common.Address, *types.Transaction, *MockEIP3009Stablecoin, error) {
	parsed, err := MockEIP3009StablecoinMetaData.GetAbi()
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	if parsed == nil {
		return common.Address{}, nil, nil, errors.New("GetABI returned nil")
	}

	address, tx, contract, err := bind.DeployContract(auth, *parsed, common.FromHex(MockEIP3009StablecoinBin), backend, name_, symbol_, decimals_)
	if err != nil {
		return common.Address{}, nil, nil, err
	}
	return address, tx, &MockEIP3009Stablecoin{MockEIP3009StablecoinCaller: MockEIP3009StablecoinCaller{contract: contract}, MockEIP3009StablecoinTransactor: MockEIP3009StablecoinTransactor{contract: contract}, MockEIP3009StablecoinFilterer: MockEIP3009StablecoinFilterer{contract: contract}}, nil
}

// MockEIP3009Stablecoin is an auto generated Go binding around an Ethereum contract.
type MockEIP3009Stablecoin struct {
	MockEIP3009StablecoinCaller     // Read-only binding to the contract
	MockEIP3009StablecoinTransactor // Write-only binding to the contract
	MockEIP3009StablecoinFilterer   // Log filterer for contract events
}

// MockEIP3009StablecoinCaller is an auto generated read-only Go binding around an Ethereum contract.
type MockEIP3009StablecoinCaller struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockEIP3009StablecoinTransactor is an auto generated write-only Go binding around an Ethereum contract.
type MockEIP3009StablecoinTransactor struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockEIP3009StablecoinFilterer is an auto generated log filtering Go binding around an Ethereum contract events.
type MockEIP3009StablecoinFilterer struct {
	contract *bind.BoundContract // Generic contract wrapper for the low level calls
}

// MockEIP3009StablecoinSession is an auto generated Go binding around an Ethereum contract,
// with pre-set call and transact options.
type MockEIP3009StablecoinSession struct {
	Contract     *MockEIP3009Stablecoin // Generic contract binding to set the session for
	CallOpts     bind.CallOpts          // Call options to use throughout this session
	TransactOpts bind.TransactOpts      // Transaction auth options to use throughout this session
}

// MockEIP3009StablecoinCallerSession is an auto generated read-only Go binding around an Ethereum contract,
// with pre-set call options.
type MockEIP3009StablecoinCallerSession struct {
	Contract *MockEIP3009StablecoinCaller // Generic contract caller binding to set the session for
	CallOpts bind.CallOpts                // Call options to use throughout this session
}

// MockEIP3009StablecoinTransactorSession is an auto generated write-only Go binding around an Ethereum contract,
// with pre-set transact options.
type MockEIP3009StablecoinTransactorSession struct {
	Contract     *MockEIP3009StablecoinTransactor // Generic contract transactor binding to set the session for
	TransactOpts bind.TransactOpts                // Transaction auth options to use throughout this session
}

// MockEIP3009StablecoinRaw is an auto generated low-level Go binding around an Ethereum contract.
type MockEIP3009StablecoinRaw struct {
	Contract *MockEIP3009Stablecoin // Generic contract binding to access the raw methods on
}

// MockEIP3009StablecoinCallerRaw is an auto generated low-level read-only Go binding around an Ethereum contract.
type MockEIP3009StablecoinCallerRaw struct {
	Contract *MockEIP3009StablecoinCaller // Generic read-only contract binding to access the raw methods on
}

// MockEIP3009StablecoinTransactorRaw is an auto generated low-level write-only Go binding around an Ethereum contract.
type MockEIP3009StablecoinTransactorRaw struct {
	Contract *MockEIP3009StablecoinTransactor // Generic write-only contract binding to access the raw methods on
}

// NewMockEIP3009Stablecoin creates a new instance of MockEIP3009Stablecoin, bound to a specific deployed contract.
func NewMockEIP3009Stablecoin(address common.Address, backend bind.ContractBackend) (*MockEIP3009Stablecoin, error) {
	contract, err := bindMockEIP3009Stablecoin(address, backend, backend, backend)
	if err != nil {
		return nil, err
	}
	return &MockEIP3009Stablecoin{MockEIP3009StablecoinCaller: MockEIP3009StablecoinCaller{contract: contract}, MockEIP3009StablecoinTransactor: MockEIP3009StablecoinTransactor{contract: contract}, MockEIP3009StablecoinFilterer: MockEIP3009StablecoinFilterer{contract: contract}}, nil
}

// NewMockEIP3009StablecoinCaller creates a new read-only instance of MockEIP3009Stablecoin, bound to a specific deployed contract.
func NewMockEIP3009StablecoinCaller(address common.Address, caller bind.ContractCaller) (*MockEIP3009StablecoinCaller, error) {
	contract, err := bindMockEIP3009Stablecoin(address, caller, nil, nil)
	if err != nil {
		return nil, err
	}
	return &MockEIP3009StablecoinCaller{contract: contract}, nil
}

// NewMockEIP3009StablecoinTransactor creates a new write-only instance of MockEIP3009Stablecoin, bound to a specific deployed contract.
func NewMockEIP3009StablecoinTransactor(address common.Address, transactor bind.ContractTransactor) (*MockEIP3009StablecoinTransactor, error) {
	contract, err := bindMockEIP3009Stablecoin(address, nil, transactor, nil)
	if err != nil {
		return nil, err
	}
	return &MockEIP3009StablecoinTransactor{contract: contract}, nil
}

// NewMockEIP3009StablecoinFilterer creates a new log filterer instance of MockEIP3009Stablecoin, bound to a specific deployed contract.
func NewMockEIP3009StablecoinFilterer(address common.Address, filterer bind.ContractFilterer) (*MockEIP3009StablecoinFilterer, error) {
	contract, err := bindMockEIP3009Stablecoin(address, nil, nil, filterer)
	if err != nil {
		return nil, err
	}
	return &MockEIP3009StablecoinFilterer{contract: contract}, nil
}

// bindMockEIP3009Stablecoin binds a generic wrapper to an already deployed contract.
func bindMockEIP3009Stablecoin(address common.Address, caller bind.ContractCaller, transactor bind.ContractTransactor, filterer bind.ContractFilterer) (*bind.BoundContract, error) {
	parsed, err := MockEIP3009StablecoinMetaData.GetAbi()
	if err != nil {
		return nil, err
	}
	return bind.NewBoundContract(address, *parsed, caller, transactor, filterer), nil
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _MockEIP3009Stablecoin.Contract.MockEIP3009StablecoinCaller.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.MockEIP3009StablecoinTransactor.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.MockEIP3009StablecoinTransactor.contract.Transact(opts, method, params...)
}

// Call invokes the (constant) contract method with params as input values and
// sets the output to result. The result type might be a single field for simple
// returns, a slice of interfaces for anonymous returns and a struct for named
// returns.
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerRaw) Call(opts *bind.CallOpts, result *[]interface{}, method string, params ...interface{}) error {
	return _MockEIP3009Stablecoin.Contract.contract.Call(opts, result, method, params...)
}

// Transfer initiates a plain transaction to move funds to the contract, calling
// its default method if one is available.
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorRaw) Transfer(opts *bind.TransactOpts) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.contract.Transfer(opts)
}

// Transact invokes the (paid) contract method with params as input values.
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorRaw) Transact(opts *bind.TransactOpts, method string, params ...interface{}) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.contract.Transact(opts, method, params...)
}

// DOMAINSEPARATOR is a free data retrieval call binding the contract method 0x3644e515.
//
// Solidity: function DOMAIN_SEPARATOR() view returns(bytes32)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) DOMAINSEPARATOR(opts *bind.CallOpts) ([32]byte, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "DOMAIN_SEPARATOR")

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// DOMAINSEPARATOR is a free data retrieval call binding the contract method 0x3644e515.
//
// Solidity: function DOMAIN_SEPARATOR() view returns(bytes32)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) DOMAINSEPARATOR() ([32]byte, error) {
	return _MockEIP3009Stablecoin.Contract.DOMAINSEPARATOR(&_MockEIP3009Stablecoin.CallOpts)
}

// DOMAINSEPARATOR is a free data retrieval call binding the contract method 0x3644e515.
//
// Solidity: function DOMAIN_SEPARATOR() view returns(bytes32)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) DOMAINSEPARATOR() ([32]byte, error) {
	return _MockEIP3009Stablecoin.Contract.DOMAINSEPARATOR(&_MockEIP3009Stablecoin.CallOpts)
}

// RECEIVEWITHAUTHORIZATIONTYPEHASH is a free data retrieval call binding the contract method 0x7f2eecc3.
//
// Solidity: function RECEIVE_WITH_AUTHORIZATION_TYPEHASH() view returns(bytes32)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) RECEIVEWITHAUTHORIZATIONTYPEHASH(opts *bind.CallOpts) ([32]byte, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "RECEIVE_WITH_AUTHORIZATION_TYPEHASH")

	if err != nil {
		return *new([32]byte), err
	}

	out0 := *abi.ConvertType(out[0], new([32]byte)).(*[32]byte)

	return out0, err

}

// RECEIVEWITHAUTHORIZATIONTYPEHASH is a free data retrieval call binding the contract method 0x7f2eecc3.
//
// Solidity: function RECEIVE_WITH_AUTHORIZATION_TYPEHASH() view returns(bytes32)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) RECEIVEWITHAUTHORIZATIONTYPEHASH() ([32]byte, error) {
	return _MockEIP3009Stablecoin.Contract.RECEIVEWITHAUTHORIZATIONTYPEHASH(&_MockEIP3009Stablecoin.CallOpts)
}

// RECEIVEWITHAUTHORIZATIONTYPEHASH is a free data retrieval call binding the contract method 0x7f2eecc3.
//
// Solidity: function RECEIVE_WITH_AUTHORIZATION_TYPEHASH() view returns(bytes32)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) RECEIVEWITHAUTHORIZATIONTYPEHASH() ([32]byte, error) {
	return _MockEIP3009Stablecoin.Contract.RECEIVEWITHAUTHORIZATIONTYPEHASH(&_MockEIP3009Stablecoin.CallOpts)
}

// Allowance is a free data retrieval call binding the contract method 0xdd62ed3e.
//
// Solidity: function allowance(address owner, address spender) view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) Allowance(opts *bind.CallOpts, owner common.Address, spender common.Address) (*big.Int, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "allowance", owner, spender)

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// Allowance is a free data retrieval call binding the contract method 0xdd62ed3e.
//
// Solidity: function allowance(address owner, address spender) view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Allowance(owner common.Address, spender common.Address) (*big.Int, error) {
	return _MockEIP3009Stablecoin.Contract.Allowance(&_MockEIP3009Stablecoin.CallOpts, owner, spender)
}

// Allowance is a free data retrieval call binding the contract method 0xdd62ed3e.
//
// Solidity: function allowance(address owner, address spender) view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) Allowance(owner common.Address, spender common.Address) (*big.Int, error) {
	return _MockEIP3009Stablecoin.Contract.Allowance(&_MockEIP3009Stablecoin.CallOpts, owner, spender)
}

// AuthorizationState is a free data retrieval call binding the contract method 0xe94a0102.
//
// Solidity: function authorizationState(address authorizer, bytes32 nonce) view returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) AuthorizationState(opts *bind.CallOpts, authorizer common.Address, nonce [32]byte) (bool, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "authorizationState", authorizer, nonce)

	if err != nil {
		return *new(bool), err
	}

	out0 := *abi.ConvertType(out[0], new(bool)).(*bool)

	return out0, err

}

// AuthorizationState is a free data retrieval call binding the contract method 0xe94a0102.
//
// Solidity: function authorizationState(address authorizer, bytes32 nonce) view returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) AuthorizationState(authorizer common.Address, nonce [32]byte) (bool, error) {
	return _MockEIP3009Stablecoin.Contract.AuthorizationState(&_MockEIP3009Stablecoin.CallOpts, authorizer, nonce)
}

// AuthorizationState is a free data retrieval call binding the contract method 0xe94a0102.
//
// Solidity: function authorizationState(address authorizer, bytes32 nonce) view returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) AuthorizationState(authorizer common.Address, nonce [32]byte) (bool, error) {
	return _MockEIP3009Stablecoin.Contract.AuthorizationState(&_MockEIP3009Stablecoin.CallOpts, authorizer, nonce)
}

// BalanceOf is a free data retrieval call binding the contract method 0x70a08231.
//
// Solidity: function balanceOf(address account) view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) BalanceOf(opts *bind.CallOpts, account common.Address) (*big.Int, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "balanceOf", account)

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// BalanceOf is a free data retrieval call binding the contract method 0x70a08231.
//
// Solidity: function balanceOf(address account) view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) BalanceOf(account common.Address) (*big.Int, error) {
	return _MockEIP3009Stablecoin.Contract.BalanceOf(&_MockEIP3009Stablecoin.CallOpts, account)
}

// BalanceOf is a free data retrieval call binding the contract method 0x70a08231.
//
// Solidity: function balanceOf(address account) view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) BalanceOf(account common.Address) (*big.Int, error) {
	return _MockEIP3009Stablecoin.Contract.BalanceOf(&_MockEIP3009Stablecoin.CallOpts, account)
}

// Decimals is a free data retrieval call binding the contract method 0x313ce567.
//
// Solidity: function decimals() view returns(uint8)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) Decimals(opts *bind.CallOpts) (uint8, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "decimals")

	if err != nil {
		return *new(uint8), err
	}

	out0 := *abi.ConvertType(out[0], new(uint8)).(*uint8)

	return out0, err

}

// Decimals is a free data retrieval call binding the contract method 0x313ce567.
//
// Solidity: function decimals() view returns(uint8)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Decimals() (uint8, error) {
	return _MockEIP3009Stablecoin.Contract.Decimals(&_MockEIP3009Stablecoin.CallOpts)
}

// Decimals is a free data retrieval call binding the contract method 0x313ce567.
//
// Solidity: function decimals() view returns(uint8)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) Decimals() (uint8, error) {
	return _MockEIP3009Stablecoin.Contract.Decimals(&_MockEIP3009Stablecoin.CallOpts)
}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) Eip712Domain(opts *bind.CallOpts) (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "eip712Domain")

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
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Eip712Domain() (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	return _MockEIP3009Stablecoin.Contract.Eip712Domain(&_MockEIP3009Stablecoin.CallOpts)
}

// Eip712Domain is a free data retrieval call binding the contract method 0x84b0196e.
//
// Solidity: function eip712Domain() view returns(bytes1 fields, string name, string version, uint256 chainId, address verifyingContract, bytes32 salt, uint256[] extensions)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) Eip712Domain() (struct {
	Fields            [1]byte
	Name              string
	Version           string
	ChainId           *big.Int
	VerifyingContract common.Address
	Salt              [32]byte
	Extensions        []*big.Int
}, error) {
	return _MockEIP3009Stablecoin.Contract.Eip712Domain(&_MockEIP3009Stablecoin.CallOpts)
}

// Name is a free data retrieval call binding the contract method 0x06fdde03.
//
// Solidity: function name() view returns(string)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) Name(opts *bind.CallOpts) (string, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "name")

	if err != nil {
		return *new(string), err
	}

	out0 := *abi.ConvertType(out[0], new(string)).(*string)

	return out0, err

}

// Name is a free data retrieval call binding the contract method 0x06fdde03.
//
// Solidity: function name() view returns(string)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Name() (string, error) {
	return _MockEIP3009Stablecoin.Contract.Name(&_MockEIP3009Stablecoin.CallOpts)
}

// Name is a free data retrieval call binding the contract method 0x06fdde03.
//
// Solidity: function name() view returns(string)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) Name() (string, error) {
	return _MockEIP3009Stablecoin.Contract.Name(&_MockEIP3009Stablecoin.CallOpts)
}

// Symbol is a free data retrieval call binding the contract method 0x95d89b41.
//
// Solidity: function symbol() view returns(string)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) Symbol(opts *bind.CallOpts) (string, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "symbol")

	if err != nil {
		return *new(string), err
	}

	out0 := *abi.ConvertType(out[0], new(string)).(*string)

	return out0, err

}

// Symbol is a free data retrieval call binding the contract method 0x95d89b41.
//
// Solidity: function symbol() view returns(string)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Symbol() (string, error) {
	return _MockEIP3009Stablecoin.Contract.Symbol(&_MockEIP3009Stablecoin.CallOpts)
}

// Symbol is a free data retrieval call binding the contract method 0x95d89b41.
//
// Solidity: function symbol() view returns(string)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) Symbol() (string, error) {
	return _MockEIP3009Stablecoin.Contract.Symbol(&_MockEIP3009Stablecoin.CallOpts)
}

// TotalSupply is a free data retrieval call binding the contract method 0x18160ddd.
//
// Solidity: function totalSupply() view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCaller) TotalSupply(opts *bind.CallOpts) (*big.Int, error) {
	var out []interface{}
	err := _MockEIP3009Stablecoin.contract.Call(opts, &out, "totalSupply")

	if err != nil {
		return *new(*big.Int), err
	}

	out0 := *abi.ConvertType(out[0], new(*big.Int)).(**big.Int)

	return out0, err

}

// TotalSupply is a free data retrieval call binding the contract method 0x18160ddd.
//
// Solidity: function totalSupply() view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) TotalSupply() (*big.Int, error) {
	return _MockEIP3009Stablecoin.Contract.TotalSupply(&_MockEIP3009Stablecoin.CallOpts)
}

// TotalSupply is a free data retrieval call binding the contract method 0x18160ddd.
//
// Solidity: function totalSupply() view returns(uint256)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinCallerSession) TotalSupply() (*big.Int, error) {
	return _MockEIP3009Stablecoin.Contract.TotalSupply(&_MockEIP3009Stablecoin.CallOpts)
}

// Approve is a paid mutator transaction binding the contract method 0x095ea7b3.
//
// Solidity: function approve(address spender, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactor) Approve(opts *bind.TransactOpts, spender common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.contract.Transact(opts, "approve", spender, value)
}

// Approve is a paid mutator transaction binding the contract method 0x095ea7b3.
//
// Solidity: function approve(address spender, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Approve(spender common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.Approve(&_MockEIP3009Stablecoin.TransactOpts, spender, value)
}

// Approve is a paid mutator transaction binding the contract method 0x095ea7b3.
//
// Solidity: function approve(address spender, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorSession) Approve(spender common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.Approve(&_MockEIP3009Stablecoin.TransactOpts, spender, value)
}

// Mint is a paid mutator transaction binding the contract method 0x40c10f19.
//
// Solidity: function mint(address to, uint256 amount) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactor) Mint(opts *bind.TransactOpts, to common.Address, amount *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.contract.Transact(opts, "mint", to, amount)
}

// Mint is a paid mutator transaction binding the contract method 0x40c10f19.
//
// Solidity: function mint(address to, uint256 amount) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Mint(to common.Address, amount *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.Mint(&_MockEIP3009Stablecoin.TransactOpts, to, amount)
}

// Mint is a paid mutator transaction binding the contract method 0x40c10f19.
//
// Solidity: function mint(address to, uint256 amount) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorSession) Mint(to common.Address, amount *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.Mint(&_MockEIP3009Stablecoin.TransactOpts, to, amount)
}

// ReceiveWithAuthorization is a paid mutator transaction binding the contract method 0x88b7ab63.
//
// Solidity: function receiveWithAuthorization(address from, address to, uint256 value, uint256 validAfter, uint256 validBefore, bytes32 nonce, bytes signature) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactor) ReceiveWithAuthorization(opts *bind.TransactOpts, from common.Address, to common.Address, value *big.Int, validAfter *big.Int, validBefore *big.Int, nonce [32]byte, signature []byte) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.contract.Transact(opts, "receiveWithAuthorization", from, to, value, validAfter, validBefore, nonce, signature)
}

// ReceiveWithAuthorization is a paid mutator transaction binding the contract method 0x88b7ab63.
//
// Solidity: function receiveWithAuthorization(address from, address to, uint256 value, uint256 validAfter, uint256 validBefore, bytes32 nonce, bytes signature) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) ReceiveWithAuthorization(from common.Address, to common.Address, value *big.Int, validAfter *big.Int, validBefore *big.Int, nonce [32]byte, signature []byte) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.ReceiveWithAuthorization(&_MockEIP3009Stablecoin.TransactOpts, from, to, value, validAfter, validBefore, nonce, signature)
}

// ReceiveWithAuthorization is a paid mutator transaction binding the contract method 0x88b7ab63.
//
// Solidity: function receiveWithAuthorization(address from, address to, uint256 value, uint256 validAfter, uint256 validBefore, bytes32 nonce, bytes signature) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorSession) ReceiveWithAuthorization(from common.Address, to common.Address, value *big.Int, validAfter *big.Int, validBefore *big.Int, nonce [32]byte, signature []byte) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.ReceiveWithAuthorization(&_MockEIP3009Stablecoin.TransactOpts, from, to, value, validAfter, validBefore, nonce, signature)
}

// ReceiveWithAuthorization0 is a paid mutator transaction binding the contract method 0xef55bec6.
//
// Solidity: function receiveWithAuthorization(address from, address to, uint256 value, uint256 validAfter, uint256 validBefore, bytes32 nonce, uint8 v, bytes32 r, bytes32 s) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactor) ReceiveWithAuthorization0(opts *bind.TransactOpts, from common.Address, to common.Address, value *big.Int, validAfter *big.Int, validBefore *big.Int, nonce [32]byte, v uint8, r [32]byte, s [32]byte) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.contract.Transact(opts, "receiveWithAuthorization0", from, to, value, validAfter, validBefore, nonce, v, r, s)
}

// ReceiveWithAuthorization0 is a paid mutator transaction binding the contract method 0xef55bec6.
//
// Solidity: function receiveWithAuthorization(address from, address to, uint256 value, uint256 validAfter, uint256 validBefore, bytes32 nonce, uint8 v, bytes32 r, bytes32 s) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) ReceiveWithAuthorization0(from common.Address, to common.Address, value *big.Int, validAfter *big.Int, validBefore *big.Int, nonce [32]byte, v uint8, r [32]byte, s [32]byte) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.ReceiveWithAuthorization0(&_MockEIP3009Stablecoin.TransactOpts, from, to, value, validAfter, validBefore, nonce, v, r, s)
}

// ReceiveWithAuthorization0 is a paid mutator transaction binding the contract method 0xef55bec6.
//
// Solidity: function receiveWithAuthorization(address from, address to, uint256 value, uint256 validAfter, uint256 validBefore, bytes32 nonce, uint8 v, bytes32 r, bytes32 s) returns()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorSession) ReceiveWithAuthorization0(from common.Address, to common.Address, value *big.Int, validAfter *big.Int, validBefore *big.Int, nonce [32]byte, v uint8, r [32]byte, s [32]byte) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.ReceiveWithAuthorization0(&_MockEIP3009Stablecoin.TransactOpts, from, to, value, validAfter, validBefore, nonce, v, r, s)
}

// Transfer is a paid mutator transaction binding the contract method 0xa9059cbb.
//
// Solidity: function transfer(address to, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactor) Transfer(opts *bind.TransactOpts, to common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.contract.Transact(opts, "transfer", to, value)
}

// Transfer is a paid mutator transaction binding the contract method 0xa9059cbb.
//
// Solidity: function transfer(address to, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) Transfer(to common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.Transfer(&_MockEIP3009Stablecoin.TransactOpts, to, value)
}

// Transfer is a paid mutator transaction binding the contract method 0xa9059cbb.
//
// Solidity: function transfer(address to, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorSession) Transfer(to common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.Transfer(&_MockEIP3009Stablecoin.TransactOpts, to, value)
}

// TransferFrom is a paid mutator transaction binding the contract method 0x23b872dd.
//
// Solidity: function transferFrom(address from, address to, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactor) TransferFrom(opts *bind.TransactOpts, from common.Address, to common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.contract.Transact(opts, "transferFrom", from, to, value)
}

// TransferFrom is a paid mutator transaction binding the contract method 0x23b872dd.
//
// Solidity: function transferFrom(address from, address to, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinSession) TransferFrom(from common.Address, to common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.TransferFrom(&_MockEIP3009Stablecoin.TransactOpts, from, to, value)
}

// TransferFrom is a paid mutator transaction binding the contract method 0x23b872dd.
//
// Solidity: function transferFrom(address from, address to, uint256 value) returns(bool)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinTransactorSession) TransferFrom(from common.Address, to common.Address, value *big.Int) (*types.Transaction, error) {
	return _MockEIP3009Stablecoin.Contract.TransferFrom(&_MockEIP3009Stablecoin.TransactOpts, from, to, value)
}

// MockEIP3009StablecoinApprovalIterator is returned from FilterApproval and is used to iterate over the raw logs and unpacked data for Approval events raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinApprovalIterator struct {
	Event *MockEIP3009StablecoinApproval // Event containing the contract specifics and raw log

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
func (it *MockEIP3009StablecoinApprovalIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(MockEIP3009StablecoinApproval)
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
		it.Event = new(MockEIP3009StablecoinApproval)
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
func (it *MockEIP3009StablecoinApprovalIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *MockEIP3009StablecoinApprovalIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// MockEIP3009StablecoinApproval represents a Approval event raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinApproval struct {
	Owner   common.Address
	Spender common.Address
	Value   *big.Int
	Raw     types.Log // Blockchain specific contextual infos
}

// FilterApproval is a free log retrieval operation binding the contract event 0x8c5be1e5ebec7d5bd14f71427d1e84f3dd0314c0f7b2291e5b200ac8c7c3b925.
//
// Solidity: event Approval(address indexed owner, address indexed spender, uint256 value)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) FilterApproval(opts *bind.FilterOpts, owner []common.Address, spender []common.Address) (*MockEIP3009StablecoinApprovalIterator, error) {

	var ownerRule []interface{}
	for _, ownerItem := range owner {
		ownerRule = append(ownerRule, ownerItem)
	}
	var spenderRule []interface{}
	for _, spenderItem := range spender {
		spenderRule = append(spenderRule, spenderItem)
	}

	logs, sub, err := _MockEIP3009Stablecoin.contract.FilterLogs(opts, "Approval", ownerRule, spenderRule)
	if err != nil {
		return nil, err
	}
	return &MockEIP3009StablecoinApprovalIterator{contract: _MockEIP3009Stablecoin.contract, event: "Approval", logs: logs, sub: sub}, nil
}

// WatchApproval is a free log subscription operation binding the contract event 0x8c5be1e5ebec7d5bd14f71427d1e84f3dd0314c0f7b2291e5b200ac8c7c3b925.
//
// Solidity: event Approval(address indexed owner, address indexed spender, uint256 value)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) WatchApproval(opts *bind.WatchOpts, sink chan<- *MockEIP3009StablecoinApproval, owner []common.Address, spender []common.Address) (event.Subscription, error) {

	var ownerRule []interface{}
	for _, ownerItem := range owner {
		ownerRule = append(ownerRule, ownerItem)
	}
	var spenderRule []interface{}
	for _, spenderItem := range spender {
		spenderRule = append(spenderRule, spenderItem)
	}

	logs, sub, err := _MockEIP3009Stablecoin.contract.WatchLogs(opts, "Approval", ownerRule, spenderRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(MockEIP3009StablecoinApproval)
				if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "Approval", log); err != nil {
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

// ParseApproval is a log parse operation binding the contract event 0x8c5be1e5ebec7d5bd14f71427d1e84f3dd0314c0f7b2291e5b200ac8c7c3b925.
//
// Solidity: event Approval(address indexed owner, address indexed spender, uint256 value)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) ParseApproval(log types.Log) (*MockEIP3009StablecoinApproval, error) {
	event := new(MockEIP3009StablecoinApproval)
	if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "Approval", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// MockEIP3009StablecoinAuthorizationUsedIterator is returned from FilterAuthorizationUsed and is used to iterate over the raw logs and unpacked data for AuthorizationUsed events raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinAuthorizationUsedIterator struct {
	Event *MockEIP3009StablecoinAuthorizationUsed // Event containing the contract specifics and raw log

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
func (it *MockEIP3009StablecoinAuthorizationUsedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(MockEIP3009StablecoinAuthorizationUsed)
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
		it.Event = new(MockEIP3009StablecoinAuthorizationUsed)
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
func (it *MockEIP3009StablecoinAuthorizationUsedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *MockEIP3009StablecoinAuthorizationUsedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// MockEIP3009StablecoinAuthorizationUsed represents a AuthorizationUsed event raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinAuthorizationUsed struct {
	Authorizer common.Address
	Nonce      [32]byte
	Raw        types.Log // Blockchain specific contextual infos
}

// FilterAuthorizationUsed is a free log retrieval operation binding the contract event 0x98de503528ee59b575ef0c0a2576a82497bfc029a5685b209e9ec333479b10a5.
//
// Solidity: event AuthorizationUsed(address indexed authorizer, bytes32 indexed nonce)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) FilterAuthorizationUsed(opts *bind.FilterOpts, authorizer []common.Address, nonce [][32]byte) (*MockEIP3009StablecoinAuthorizationUsedIterator, error) {

	var authorizerRule []interface{}
	for _, authorizerItem := range authorizer {
		authorizerRule = append(authorizerRule, authorizerItem)
	}
	var nonceRule []interface{}
	for _, nonceItem := range nonce {
		nonceRule = append(nonceRule, nonceItem)
	}

	logs, sub, err := _MockEIP3009Stablecoin.contract.FilterLogs(opts, "AuthorizationUsed", authorizerRule, nonceRule)
	if err != nil {
		return nil, err
	}
	return &MockEIP3009StablecoinAuthorizationUsedIterator{contract: _MockEIP3009Stablecoin.contract, event: "AuthorizationUsed", logs: logs, sub: sub}, nil
}

// WatchAuthorizationUsed is a free log subscription operation binding the contract event 0x98de503528ee59b575ef0c0a2576a82497bfc029a5685b209e9ec333479b10a5.
//
// Solidity: event AuthorizationUsed(address indexed authorizer, bytes32 indexed nonce)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) WatchAuthorizationUsed(opts *bind.WatchOpts, sink chan<- *MockEIP3009StablecoinAuthorizationUsed, authorizer []common.Address, nonce [][32]byte) (event.Subscription, error) {

	var authorizerRule []interface{}
	for _, authorizerItem := range authorizer {
		authorizerRule = append(authorizerRule, authorizerItem)
	}
	var nonceRule []interface{}
	for _, nonceItem := range nonce {
		nonceRule = append(nonceRule, nonceItem)
	}

	logs, sub, err := _MockEIP3009Stablecoin.contract.WatchLogs(opts, "AuthorizationUsed", authorizerRule, nonceRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(MockEIP3009StablecoinAuthorizationUsed)
				if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "AuthorizationUsed", log); err != nil {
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

// ParseAuthorizationUsed is a log parse operation binding the contract event 0x98de503528ee59b575ef0c0a2576a82497bfc029a5685b209e9ec333479b10a5.
//
// Solidity: event AuthorizationUsed(address indexed authorizer, bytes32 indexed nonce)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) ParseAuthorizationUsed(log types.Log) (*MockEIP3009StablecoinAuthorizationUsed, error) {
	event := new(MockEIP3009StablecoinAuthorizationUsed)
	if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "AuthorizationUsed", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// MockEIP3009StablecoinEIP712DomainChangedIterator is returned from FilterEIP712DomainChanged and is used to iterate over the raw logs and unpacked data for EIP712DomainChanged events raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinEIP712DomainChangedIterator struct {
	Event *MockEIP3009StablecoinEIP712DomainChanged // Event containing the contract specifics and raw log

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
func (it *MockEIP3009StablecoinEIP712DomainChangedIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(MockEIP3009StablecoinEIP712DomainChanged)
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
		it.Event = new(MockEIP3009StablecoinEIP712DomainChanged)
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
func (it *MockEIP3009StablecoinEIP712DomainChangedIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *MockEIP3009StablecoinEIP712DomainChangedIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// MockEIP3009StablecoinEIP712DomainChanged represents a EIP712DomainChanged event raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinEIP712DomainChanged struct {
	Raw types.Log // Blockchain specific contextual infos
}

// FilterEIP712DomainChanged is a free log retrieval operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) FilterEIP712DomainChanged(opts *bind.FilterOpts) (*MockEIP3009StablecoinEIP712DomainChangedIterator, error) {

	logs, sub, err := _MockEIP3009Stablecoin.contract.FilterLogs(opts, "EIP712DomainChanged")
	if err != nil {
		return nil, err
	}
	return &MockEIP3009StablecoinEIP712DomainChangedIterator{contract: _MockEIP3009Stablecoin.contract, event: "EIP712DomainChanged", logs: logs, sub: sub}, nil
}

// WatchEIP712DomainChanged is a free log subscription operation binding the contract event 0x0a6387c9ea3628b88a633bb4f3b151770f70085117a15f9bf3787cda53f13d31.
//
// Solidity: event EIP712DomainChanged()
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) WatchEIP712DomainChanged(opts *bind.WatchOpts, sink chan<- *MockEIP3009StablecoinEIP712DomainChanged) (event.Subscription, error) {

	logs, sub, err := _MockEIP3009Stablecoin.contract.WatchLogs(opts, "EIP712DomainChanged")
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(MockEIP3009StablecoinEIP712DomainChanged)
				if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "EIP712DomainChanged", log); err != nil {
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
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) ParseEIP712DomainChanged(log types.Log) (*MockEIP3009StablecoinEIP712DomainChanged, error) {
	event := new(MockEIP3009StablecoinEIP712DomainChanged)
	if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "EIP712DomainChanged", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}

// MockEIP3009StablecoinTransferIterator is returned from FilterTransfer and is used to iterate over the raw logs and unpacked data for Transfer events raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinTransferIterator struct {
	Event *MockEIP3009StablecoinTransfer // Event containing the contract specifics and raw log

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
func (it *MockEIP3009StablecoinTransferIterator) Next() bool {
	// If the iterator failed, stop iterating
	if it.fail != nil {
		return false
	}
	// If the iterator completed, deliver directly whatever's available
	if it.done {
		select {
		case log := <-it.logs:
			it.Event = new(MockEIP3009StablecoinTransfer)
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
		it.Event = new(MockEIP3009StablecoinTransfer)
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
func (it *MockEIP3009StablecoinTransferIterator) Error() error {
	return it.fail
}

// Close terminates the iteration process, releasing any pending underlying
// resources.
func (it *MockEIP3009StablecoinTransferIterator) Close() error {
	it.sub.Unsubscribe()
	return nil
}

// MockEIP3009StablecoinTransfer represents a Transfer event raised by the MockEIP3009Stablecoin contract.
type MockEIP3009StablecoinTransfer struct {
	From  common.Address
	To    common.Address
	Value *big.Int
	Raw   types.Log // Blockchain specific contextual infos
}

// FilterTransfer is a free log retrieval operation binding the contract event 0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef.
//
// Solidity: event Transfer(address indexed from, address indexed to, uint256 value)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) FilterTransfer(opts *bind.FilterOpts, from []common.Address, to []common.Address) (*MockEIP3009StablecoinTransferIterator, error) {

	var fromRule []interface{}
	for _, fromItem := range from {
		fromRule = append(fromRule, fromItem)
	}
	var toRule []interface{}
	for _, toItem := range to {
		toRule = append(toRule, toItem)
	}

	logs, sub, err := _MockEIP3009Stablecoin.contract.FilterLogs(opts, "Transfer", fromRule, toRule)
	if err != nil {
		return nil, err
	}
	return &MockEIP3009StablecoinTransferIterator{contract: _MockEIP3009Stablecoin.contract, event: "Transfer", logs: logs, sub: sub}, nil
}

// WatchTransfer is a free log subscription operation binding the contract event 0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef.
//
// Solidity: event Transfer(address indexed from, address indexed to, uint256 value)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) WatchTransfer(opts *bind.WatchOpts, sink chan<- *MockEIP3009StablecoinTransfer, from []common.Address, to []common.Address) (event.Subscription, error) {

	var fromRule []interface{}
	for _, fromItem := range from {
		fromRule = append(fromRule, fromItem)
	}
	var toRule []interface{}
	for _, toItem := range to {
		toRule = append(toRule, toItem)
	}

	logs, sub, err := _MockEIP3009Stablecoin.contract.WatchLogs(opts, "Transfer", fromRule, toRule)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		defer sub.Unsubscribe()
		for {
			select {
			case log := <-logs:
				// New log arrived, parse the event and forward to the user
				event := new(MockEIP3009StablecoinTransfer)
				if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "Transfer", log); err != nil {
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

// ParseTransfer is a log parse operation binding the contract event 0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef.
//
// Solidity: event Transfer(address indexed from, address indexed to, uint256 value)
func (_MockEIP3009Stablecoin *MockEIP3009StablecoinFilterer) ParseTransfer(log types.Log) (*MockEIP3009StablecoinTransfer, error) {
	event := new(MockEIP3009StablecoinTransfer)
	if err := _MockEIP3009Stablecoin.contract.UnpackLog(event, "Transfer", log); err != nil {
		return nil, err
	}
	event.Raw = log
	return event, nil
}
