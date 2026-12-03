// SPDX-License-Identifier: MIT
pragma solidity 0.8.28;

import {Ownable} from "@openzeppelin/contracts/access/Ownable.sol";
import {Ownable2Step} from "@openzeppelin/contracts/access/Ownable2Step.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {SafeERC20} from "@openzeppelin/contracts/token/ERC20/utils/SafeERC20.sol";
import {EIP712} from "@openzeppelin/contracts/utils/cryptography/EIP712.sol";
import {SignatureChecker} from "@openzeppelin/contracts/utils/cryptography/SignatureChecker.sol";
import {Pausable} from "@openzeppelin/contracts/utils/Pausable.sol";
import {ReentrancyGuard} from "@openzeppelin/contracts/utils/ReentrancyGuard.sol";

/// @notice Minimal ERC-3643 token interface required to issue shares during settlement.
interface IToken {
    /// @notice Mints `amount` security token base units to `to` (reverts if `to` is not KYC-verified).
    function mint(address to, uint256 amount) external;
}

/// @notice Minimal EIP-3009 interface matching Circle's FiatTokenV2_2 `bytes` signature overload.
interface IEIP3009 {
    /// @notice Pulls `value` tokens from `from` to `to` (must equal `msg.sender`) using a signed authorization.
    function receiveWithAuthorization(
        address from,
        address to,
        uint256 value,
        uint256 validAfter,
        uint256 validBefore,
        bytes32 nonce,
        bytes calldata signature
    ) external;
}

/// @title TookenDvPEscrow
/// @notice Atomic Delivery-versus-Payment (DvP) escrow for primary ERC-3643 security token
///         issuance settled in regulated EIP-3009 stablecoins (such as Circle EURC and USDC).
/// @dev Investors lock stablecoins against an operator-signed EIP-712 `OrderQuote` (either
///      gaslessly via EIP-3009 `receiveWithAuthorization` or directly via ERC-20 `approve` +
///      `deposit`). During `settle`, the escrow atomically mints the ERC-3643 shares to the
///      investor and splits the locked stablecoins between the issuer's `payoutWallet` and
///      the platform `feeTreasury`. If minting reverts, no stablecoins move and the deposit
///      remains refundable. Emergency pause blocks new deposits and settlements while never
///      blocking `refund` or the 72-hour investor-initiated `emergencyReclaim`.
contract TookenDvPEscrow is EIP712, Ownable2Step, Pausable, ReentrancyGuard {
    using SafeERC20 for IERC20;

    /// @notice Delay after which the payer can unilaterally reclaim an unsettled deposit.
    uint48 public constant EMERGENCY_UNLOCK_DELAY = 72 hours;

    /// @notice EIP-712 typehash for `OrderQuote`.
    bytes32 public constant ORDER_QUOTE_TYPEHASH =
        keccak256(
            "OrderQuote(bytes32 orderKey,address payer,address securityToken,address paymentToken,address payoutWallet,uint256 sharesAmount,uint128 grossAmount,uint128 feeAmount,uint48 depositDeadline)"
        );

    /// @notice Lifecycle state of an escrowed order deposit.
    enum DepositStatus {
        NONE,
        DEPOSITED,
        SETTLED,
        REFUNDED
    }

    /// @notice Escrowed order parameters and current lifecycle state.
    struct Deposit {
        address payer;
        address securityToken;
        address paymentToken;
        address payoutWallet;
        uint256 sharesAmount;
        uint128 grossAmount;
        uint128 feeAmount;
        uint48 depositedAt;
        DepositStatus status;
    }

    /// @notice Operator-signed EIP-712 quote authorizing an investor deposit.
    struct OrderQuote {
        bytes32 orderKey;
        address payer;
        address securityToken;
        address paymentToken;
        address payoutWallet;
        uint256 sharesAmount;
        uint128 grossAmount;
        uint128 feeAmount;
        uint48 depositDeadline;
    }

    /// @notice Backend operator authorized to sign order quotes, settle, and refund deposits.
    address public operator;

    /// @notice Platform wallet receiving `feeAmount` on settlement (may be zero when no fees are charged).
    address public feeTreasury;

    /// @notice Whitelist of ERC-20 / EIP-3009 stablecoins accepted for deposits.
    mapping(address token => bool allowed) public allowedPaymentTokens;

    mapping(bytes32 orderKey => Deposit) private _deposits;

    event Deposited(
        bytes32 indexed orderKey,
        address indexed payer,
        address indexed paymentToken,
        address securityToken,
        uint256 sharesAmount,
        uint128 grossAmount,
        uint128 feeAmount
    );
    event Settled(
        bytes32 indexed orderKey,
        address indexed payer,
        uint256 sharesAmount,
        uint128 grossAmount,
        uint128 feeAmount
    );
    event Refunded(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount);
    event EmergencyReclaimed(bytes32 indexed orderKey, address indexed payer, uint256 totalAmount);
    event OperatorUpdated(address indexed previousOperator, address indexed newOperator);
    event FeeTreasuryUpdated(address indexed previousTreasury, address indexed newTreasury);
    event PaymentTokenAllowed(address indexed token, bool allowed);

    error ZeroAddress();
    error InvalidRecipient();
    error InvalidQuote();
    error InvalidQuoteSignature();
    error AuthNonceMismatch();
    error DepositAlreadyExists(bytes32 orderKey);
    error DepositDeadlinePassed(uint48 deadline);
    error PaymentTokenNotAllowed(address token);
    error FeeTreasuryNotSet();
    error NotDeposited(bytes32 orderKey);
    error CallerNotPayer();
    error CallerNotOperator();
    error CallerNotOperatorOrOwner();
    error BeforeEmergencyUnlock(uint256 unlockAt);
    error BalanceDeltaMismatch(uint256 expected, uint256 received);

    modifier onlyOperator() {
        if (msg.sender != operator) {
            revert CallerNotOperator();
        }
        _;
    }

    modifier onlyOperatorOrOwner() {
        if (msg.sender != operator && msg.sender != owner()) {
            revert CallerNotOperatorOrOwner();
        }
        _;
    }

    /// @notice Initializes the escrow with an administrative owner, a quote/settlement operator, and an optional fee treasury.
    /// @param initialOwner Administrative owner (two-step transferable).
    /// @param initialOperator Backend operator key that signs quotes and triggers settlement.
    /// @param initialFeeTreasury Platform fee recipient (may be zero if only zero-fee quotes are used).
    constructor(
        address initialOwner,
        address initialOperator,
        address initialFeeTreasury
    ) EIP712("TookenDvPEscrow", "1") Ownable(initialOwner) {
        if (initialOperator == address(0)) {
            revert ZeroAddress();
        }
        if (initialFeeTreasury == address(this)) {
            revert InvalidRecipient();
        }
        operator = initialOperator;
        feeTreasury = initialFeeTreasury;

        emit OperatorUpdated(address(0), initialOperator);
        emit FeeTreasuryUpdated(address(0), initialFeeTreasury);
    }

    /// @notice Updates the operator address authorized to sign quotes and settle orders.
    function setOperator(address newOperator) external onlyOwner {
        if (newOperator == address(0)) {
            revert ZeroAddress();
        }
        address previousOperator = operator;
        operator = newOperator;
        emit OperatorUpdated(previousOperator, newOperator);
    }

    /// @notice Updates the platform fee treasury address (setting zero disables positive-fee quotes).
    function setFeeTreasury(address newTreasury) external onlyOwner {
        if (newTreasury == address(this)) {
            revert InvalidRecipient();
        }
        address previousTreasury = feeTreasury;
        feeTreasury = newTreasury;
        emit FeeTreasuryUpdated(previousTreasury, newTreasury);
    }

    /// @notice Adds or removes an ERC-20 / EIP-3009 payment token from the deposit whitelist.
    function setAllowedPaymentToken(address token, bool allowed) external onlyOwner {
        if (token == address(0)) {
            revert ZeroAddress();
        }
        allowedPaymentTokens[token] = allowed;
        emit PaymentTokenAllowed(token, allowed);
    }

    /// @notice Pauses deposits and settlements while keeping `refund` and `emergencyReclaim` available.
    function pause() external onlyOwner {
        _pause();
    }

    /// @notice Resumes deposits and settlements after an emergency pause.
    function unpause() external onlyOwner {
        _unpause();
    }

    /// @notice Locks `grossAmount + feeAmount` stablecoins via an EIP-3009 `receiveWithAuthorization`
    ///         signed by `quote.payer`, so any relayer can submit the transaction without the payer holding ETH.
    /// @param quote Operator-signed order parameters.
    /// @param quoteSig Operator signature (EOA or ERC-1271) over `hashOrderQuote(quote)`.
    /// @param validAfter EIP-3009 lower timestamp bound signed by `quote.payer`.
    /// @param validBefore EIP-3009 upper timestamp bound signed by `quote.payer`.
    /// @param authNonce EIP-3009 authorization nonce; must equal `quote.orderKey`.
    /// @param authSig Payer signature (EOA or ERC-1271) for `receiveWithAuthorization`.
    function depositWithAuthorization(
        OrderQuote calldata quote,
        bytes calldata quoteSig,
        uint256 validAfter,
        uint256 validBefore,
        bytes32 authNonce,
        bytes calldata authSig
    ) external whenNotPaused nonReentrant {
        _validateQuote(quote, quoteSig);
        if (authNonce != quote.orderKey) {
            revert AuthNonceMismatch();
        }

        _storeDeposit(quote);
        _pullWithAuthorization(quote, validAfter, validBefore, authNonce, authSig);
        _emitDeposited(quote);
    }

    /// @notice Locks `grossAmount + feeAmount` stablecoins directly from `msg.sender` (`quote.payer`)
    ///         after a standard ERC-20 `approve`.
    /// @param quote Operator-signed order parameters.
    /// @param quoteSig Operator signature (EOA or ERC-1271) over `hashOrderQuote(quote)`.
    function deposit(
        OrderQuote calldata quote,
        bytes calldata quoteSig
    ) external whenNotPaused nonReentrant {
        if (msg.sender != quote.payer) {
            revert CallerNotPayer();
        }
        _validateQuote(quote, quoteSig);

        _storeDeposit(quote);
        _pullDirect(quote);
        _emitDeposited(quote);
    }

    /// @notice Atomically mints `sharesAmount` ERC-3643 tokens to `payer` and transfers `grossAmount`
    ///         to `payoutWallet` plus `feeAmount` to `feeTreasury`. Reverts atomically if minting fails.
    /// @param orderKey Escrowed order identifier (`keccak256(bytes(order_number))`).
    function settle(bytes32 orderKey) external onlyOperator whenNotPaused nonReentrant {
        Deposit storage dep = _deposits[orderKey];
        if (dep.status != DepositStatus.DEPOSITED) {
            revert NotDeposited(orderKey);
        }

        address treasury = feeTreasury;
        if (dep.feeAmount > 0 && treasury == address(0)) {
            revert FeeTreasuryNotSet();
        }

        address payer = dep.payer;
        address securityToken = dep.securityToken;
        IERC20 paymentToken = IERC20(dep.paymentToken);
        address payoutWallet = dep.payoutWallet;
        uint256 sharesAmount = dep.sharesAmount;
        uint128 grossAmount = dep.grossAmount;
        uint128 feeAmount = dep.feeAmount;

        dep.status = DepositStatus.SETTLED;

        IToken(securityToken).mint(payer, sharesAmount);
        paymentToken.safeTransfer(payoutWallet, uint256(grossAmount));
        if (feeAmount > 0) {
            paymentToken.safeTransfer(treasury, uint256(feeAmount));
        }

        emit Settled(orderKey, payer, sharesAmount, grossAmount, feeAmount);
    }

    /// @notice Returns the full `grossAmount + feeAmount` of an unsettled deposit to `payer`.
    ///         Remains callable even while the contract is paused.
    /// @param orderKey Escrowed order identifier.
    function refund(bytes32 orderKey) external onlyOperatorOrOwner nonReentrant {
        Deposit storage dep = _deposits[orderKey];
        if (dep.status != DepositStatus.DEPOSITED) {
            revert NotDeposited(orderKey);
        }

        address payer = dep.payer;
        IERC20 paymentToken = IERC20(dep.paymentToken);
        uint256 totalAmount = uint256(dep.grossAmount) + uint256(dep.feeAmount);

        dep.status = DepositStatus.REFUNDED;

        paymentToken.safeTransfer(payer, totalAmount);

        emit Refunded(orderKey, payer, totalAmount);
    }

    /// @notice Allows `payer` to unilaterally recover `grossAmount + feeAmount` if the deposit
    ///         has remained unsettled for at least `EMERGENCY_UNLOCK_DELAY` (72 hours).
    ///         Remains callable even while the contract is paused.
    /// @param orderKey Escrowed order identifier.
    function emergencyReclaim(bytes32 orderKey) external nonReentrant {
        Deposit storage dep = _deposits[orderKey];
        if (dep.status != DepositStatus.DEPOSITED) {
            revert NotDeposited(orderKey);
        }
        if (msg.sender != dep.payer) {
            revert CallerNotPayer();
        }

        uint256 unlockAt = uint256(dep.depositedAt) + uint256(EMERGENCY_UNLOCK_DELAY);
        if (block.timestamp < unlockAt) {
            revert BeforeEmergencyUnlock(unlockAt);
        }

        IERC20 paymentToken = IERC20(dep.paymentToken);
        uint256 totalAmount = uint256(dep.grossAmount) + uint256(dep.feeAmount);

        dep.status = DepositStatus.REFUNDED;

        paymentToken.safeTransfer(msg.sender, totalAmount);

        emit EmergencyReclaimed(orderKey, msg.sender, totalAmount);
    }

    /// @notice Returns the stored `Deposit` record for `orderKey` (`status == NONE` if unknown).
    function getDeposit(bytes32 orderKey) external view returns (Deposit memory) {
        return _deposits[orderKey];
    }

    /// @notice Returns the EIP-712 digest signed by `operator` for `quote`.
    function hashOrderQuote(OrderQuote calldata quote) public view returns (bytes32) {
        bytes32 structHash = keccak256(
            abi.encode(
                ORDER_QUOTE_TYPEHASH,
                quote.orderKey,
                quote.payer,
                quote.securityToken,
                quote.paymentToken,
                quote.payoutWallet,
                quote.sharesAmount,
                quote.grossAmount,
                quote.feeAmount,
                quote.depositDeadline
            )
        );
        return _hashTypedDataV4(structHash);
    }

    /// @notice Returns the EIP-712 domain separator of this contract on the active chain.
    function DOMAIN_SEPARATOR() external view returns (bytes32) {
        return _domainSeparatorV4();
    }

    function _validateQuote(OrderQuote calldata quote, bytes calldata quoteSig) internal view {
        if (
            quote.orderKey == bytes32(0) ||
            quote.payer == address(0) ||
            quote.securityToken == address(0) ||
            quote.paymentToken == address(0) ||
            quote.payoutWallet == address(0) ||
            quote.sharesAmount == 0 ||
            quote.grossAmount == 0
        ) {
            revert InvalidQuote();
        }
        if (quote.payer == address(this) || quote.payoutWallet == address(this)) {
            revert InvalidRecipient();
        }
        if (_deposits[quote.orderKey].status != DepositStatus.NONE) {
            revert DepositAlreadyExists(quote.orderKey);
        }
        if (block.timestamp >= quote.depositDeadline) {
            revert DepositDeadlinePassed(quote.depositDeadline);
        }
        if (!allowedPaymentTokens[quote.paymentToken]) {
            revert PaymentTokenNotAllowed(quote.paymentToken);
        }
        if (quote.feeAmount > 0 && feeTreasury == address(0)) {
            revert FeeTreasuryNotSet();
        }
        if (!SignatureChecker.isValidSignatureNow(operator, hashOrderQuote(quote), quoteSig)) {
            revert InvalidQuoteSignature();
        }
    }

    function _storeDeposit(OrderQuote calldata quote) internal {
        _deposits[quote.orderKey] = Deposit({
            payer: quote.payer,
            securityToken: quote.securityToken,
            paymentToken: quote.paymentToken,
            payoutWallet: quote.payoutWallet,
            sharesAmount: quote.sharesAmount,
            grossAmount: quote.grossAmount,
            feeAmount: quote.feeAmount,
            depositedAt: uint48(block.timestamp),
            status: DepositStatus.DEPOSITED
        });
    }

    function _pullWithAuthorization(
        OrderQuote calldata quote,
        uint256 validAfter,
        uint256 validBefore,
        bytes32 authNonce,
        bytes calldata authSig
    ) internal {
        uint256 totalAmount = uint256(quote.grossAmount) + uint256(quote.feeAmount);
        IERC20 paymentToken = IERC20(quote.paymentToken);
        uint256 balanceBefore = paymentToken.balanceOf(address(this));

        IEIP3009(quote.paymentToken).receiveWithAuthorization(
            quote.payer,
            address(this),
            totalAmount,
            validAfter,
            validBefore,
            authNonce,
            authSig
        );

        uint256 received = paymentToken.balanceOf(address(this)) - balanceBefore;
        if (received != totalAmount) {
            revert BalanceDeltaMismatch(totalAmount, received);
        }
    }

    function _pullDirect(OrderQuote calldata quote) internal {
        uint256 totalAmount = uint256(quote.grossAmount) + uint256(quote.feeAmount);
        IERC20 paymentToken = IERC20(quote.paymentToken);
        uint256 balanceBefore = paymentToken.balanceOf(address(this));

        paymentToken.safeTransferFrom(quote.payer, address(this), totalAmount);

        uint256 received = paymentToken.balanceOf(address(this)) - balanceBefore;
        if (received != totalAmount) {
            revert BalanceDeltaMismatch(totalAmount, received);
        }
    }

    function _emitDeposited(OrderQuote calldata quote) internal {
        emit Deposited(
            quote.orderKey,
            quote.payer,
            quote.paymentToken,
            quote.securityToken,
            quote.sharesAmount,
            quote.grossAmount,
            quote.feeAmount
        );
    }
}
