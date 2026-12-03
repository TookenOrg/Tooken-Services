//go:build integration

package services

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/contracts/mocks"
	"github.com/TookenOrg/tooken-services/internal/testenv"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/common/math"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/ethereum/go-ethereum/signer/core/apitypes"
)

const (
	escrowGrossUnits = int64(2_000_000_000) // 2,000.00 EURC/USDC (6 decimals)
	escrowFeeUnits   = int64(40_000_000)    // 40.00 EURC/USDC (6 decimals)
	escrowTotalUnits = escrowGrossUnits + escrowFeeUnits

	depositStatusNone      = uint8(0)
	depositStatusDeposited = uint8(1)
	depositStatusSettled   = uint8(2)
	depositStatusRefunded  = uint8(3)
)

type escrowScene struct {
	fixture      *trexFixture
	suite        *deployedSuite
	escrow       *contracts.TookenDvPEscrow
	escrowAddr   common.Address
	operatorKey  *ecdsa.PrivateKey
	operatorAddr common.Address
	operatorOpts *bind.TransactOpts
	eurc         *mocks.MockEIP3009Stablecoin
	eurcAddr     common.Address
	usdc         *mocks.MockEIP3009Stablecoin
	usdcAddr     common.Address
	payoutAddr   common.Address
	treasuryAddr common.Address
	chainID      *big.Int
}

func newEscrowScene(ctx context.Context, t *testing.T) *escrowScene {
	t.Helper()

	f := newTREXFixture(ctx, t)
	chainID, err := f.Client.ChainID(ctx)
	failOnErr(t, err, "ChainID")

	suite := f.DeploySuite(t, "re-12", "Tooken Villa Belair #12", "TVB12", common.Address{})

	eurcAddr, tx, eurc, err := mocks.DeployMockEIP3009Stablecoin(f.Auth, f.Client, "EURC", "EURC", 6)
	failOnErr(t, err, "deploy EURC mock")
	f.Mine(tx, "deploy EURC mock")

	usdcAddr, tx, usdc, err := mocks.DeployMockEIP3009Stablecoin(f.Auth, f.Client, "USDC", "USDC", 6)
	failOnErr(t, err, "deploy USDC mock")
	f.Mine(tx, "deploy USDC mock")

	operatorKey, err := crypto.GenerateKey()
	failOnErr(t, err, "generate operator key")
	operatorAddr := crypto.PubkeyToAddress(operatorKey.PublicKey)
	operatorOpts, err := bind.NewKeyedTransactorWithChainID(operatorKey, chainID)
	failOnErr(t, err, "operator transactor")
	operatorOpts.Context = ctx

	payoutKey, err := crypto.GenerateKey()
	failOnErr(t, err, "generate payout key")
	payoutAddr := crypto.PubkeyToAddress(payoutKey.PublicKey)

	treasuryKey, err := crypto.GenerateKey()
	failOnErr(t, err, "generate treasury key")
	treasuryAddr := crypto.PubkeyToAddress(treasuryKey.PublicKey)

	s := &escrowScene{
		fixture:      f,
		suite:        suite,
		operatorKey:  operatorKey,
		operatorAddr: operatorAddr,
		operatorOpts: operatorOpts,
		eurc:         eurc,
		eurcAddr:     eurcAddr,
		usdc:         usdc,
		usdcAddr:     usdcAddr,
		payoutAddr:   payoutAddr,
		treasuryAddr: treasuryAddr,
		chainID:      chainID,
	}

	// Fund the operator account from Hardhat account #0 so owner and operator stay distinct keys.
	tenETH := new(big.Int).Mul(big.NewInt(10), big.NewInt(1e18))
	s.fundETH(t, operatorAddr, tenETH)

	escrowAddr, tx, escrow, err := contracts.DeployTookenDvPEscrow(f.Auth, f.Client, f.Deployer, operatorAddr, treasuryAddr)
	failOnErr(t, err, "deploy TookenDvPEscrow")
	f.Mine(tx, "deploy TookenDvPEscrow")
	s.escrow = escrow
	s.escrowAddr = escrowAddr

	tx, err = escrow.SetAllowedPaymentToken(f.Auth, eurcAddr, true)
	failOnErr(t, err, "allow EURC")
	f.Mine(tx, "allow EURC")

	tx, err = escrow.SetAllowedPaymentToken(f.Auth, usdcAddr, true)
	failOnErr(t, err, "allow USDC")
	f.Mine(tx, "allow USDC")

	tx, err = suite.Token.AddAgent(f.Auth, escrowAddr)
	failOnErr(t, err, "Token.AddAgent(escrow)")
	f.Mine(tx, "Token.AddAgent(escrow)")

	return s
}

func (s *escrowScene) fundETH(t *testing.T, to common.Address, amountWei *big.Int) {
	t.Helper()
	if amountWei == nil || amountWei.Sign() <= 0 {
		return
	}

	deployerKey, err := crypto.HexToECDSA(testenv.HardhatAccount0Key)
	failOnErr(t, err, "parse deployer key for ETH funding")

	nonce, err := s.fixture.Client.PendingNonceAt(s.fixture.Ctx, s.fixture.Deployer)
	failOnErr(t, err, "PendingNonceAt")
	hdr, err := s.fixture.Client.HeaderByNumber(s.fixture.Ctx, nil)
	failOnErr(t, err, "HeaderByNumber")
	tip := big.NewInt(1_000_000_000)
	feeCap := new(big.Int).Add(new(big.Int).Mul(hdr.BaseFee, big.NewInt(2)), tip)

	signedTx, err := types.SignNewTx(deployerKey, types.LatestSignerForChainID(s.chainID), &types.DynamicFeeTx{
		ChainID:   s.chainID,
		Nonce:     nonce,
		GasTipCap: tip,
		GasFeeCap: feeCap,
		Gas:       21_000,
		To:        &to,
		Value:     amountWei,
	})
	failOnErr(t, err, "SignNewTx")
	failOnErr(t, s.fixture.Client.SendTransaction(s.fixture.Ctx, signedTx), "SendTransaction(fundETH)")
	s.fixture.Mine(signedTx, "fundETH")
}

func (s *escrowScene) newWallet(t *testing.T, ethWei *big.Int) (*ecdsa.PrivateKey, common.Address, *bind.TransactOpts) {
	t.Helper()
	key, err := crypto.GenerateKey()
	failOnErr(t, err, "GenerateKey")
	addr := crypto.PubkeyToAddress(key.PublicKey)
	s.fundETH(t, addr, ethWei)

	opts, err := bind.NewKeyedTransactorWithChainID(key, s.chainID)
	failOnErr(t, err, "NewKeyedTransactorWithChainID")
	opts.Context = s.fixture.Ctx
	return key, addr, opts
}

func (s *escrowScene) newKYCInvestor(t *testing.T, ethWei *big.Int) (*ecdsa.PrivateKey, common.Address) {
	t.Helper()
	key, addr, _ := s.newWallet(t, ethWei)
	_, identityAddr, identity := s.fixture.NewInvestorIdentity(t)
	s.fixture.AddKYCClaim(t, identityAddr, identity)

	tx, err := s.suite.IR.RegisterIdentity(s.fixture.Auth, addr, identityAddr, countryCode)
	failOnErr(t, err, "IR.RegisterIdentity")
	s.fixture.Mine(tx, "IR.RegisterIdentity")
	return key, addr
}

func (s *escrowScene) latestTimestamp(t *testing.T) uint64 {
	t.Helper()
	hdr, err := s.fixture.Client.HeaderByNumber(s.fixture.Ctx, nil)
	failOnErr(t, err, "HeaderByNumber")
	return hdr.Time
}

func (s *escrowScene) mustERC20Balance(t *testing.T, tok *mocks.MockEIP3009Stablecoin, holder common.Address) *big.Int {
	t.Helper()
	bal, err := tok.BalanceOf(s.fixture.Call, holder)
	failOnErr(t, err, "ERC20.BalanceOf")
	return bal
}

func (s *escrowScene) mustSharesBalance(t *testing.T, holder common.Address) *big.Int {
	t.Helper()
	bal, err := s.suite.Token.BalanceOf(s.fixture.Call, holder)
	failOnErr(t, err, "Token.BalanceOf")
	return bal
}

func (s *escrowScene) mustETHBalance(t *testing.T, holder common.Address) *big.Int {
	t.Helper()
	bal, err := s.fixture.Client.BalanceAt(s.fixture.Ctx, holder, nil)
	failOnErr(t, err, "BalanceAt")
	return bal
}

func (s *escrowScene) mintStablecoin(t *testing.T, tok *mocks.MockEIP3009Stablecoin, to common.Address, amount int64) {
	t.Helper()
	tx, err := tok.Mint(s.fixture.Auth, to, big.NewInt(amount))
	failOnErr(t, err, "MockEIP3009Stablecoin.Mint")
	s.fixture.Mine(tx, "MockEIP3009Stablecoin.Mint")
}

func buildQuoteTypedData(chainID *big.Int, escrow common.Address, q contracts.TookenDvPEscrowOrderQuote) apitypes.TypedData {
	return apitypes.TypedData{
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
			VerifyingContract: escrow.Hex(),
		},
		Message: apitypes.TypedDataMessage{
			"orderKey":        hexutil.Encode(q.OrderKey[:]),
			"payer":           q.Payer.Hex(),
			"securityToken":   q.SecurityToken.Hex(),
			"paymentToken":    q.PaymentToken.Hex(),
			"payoutWallet":    q.PayoutWallet.Hex(),
			"sharesAmount":    (*math.HexOrDecimal256)(q.SharesAmount),
			"grossAmount":     (*math.HexOrDecimal256)(q.GrossAmount),
			"feeAmount":       (*math.HexOrDecimal256)(q.FeeAmount),
			"depositDeadline": (*math.HexOrDecimal256)(q.DepositDeadline),
		},
	}
}

func signQuote(t *testing.T, key *ecdsa.PrivateKey, chainID *big.Int, escrow common.Address, q contracts.TookenDvPEscrowOrderQuote) []byte {
	t.Helper()
	td := buildQuoteTypedData(chainID, escrow, q)
	digest, _, err := apitypes.TypedDataAndHash(td)
	failOnErr(t, err, "TypedDataAndHash(OrderQuote)")

	sig, err := crypto.Sign(digest, key)
	failOnErr(t, err, "crypto.Sign(OrderQuote)")
	sig[64] += 27
	return sig
}

func signReceiveAuth(
	t *testing.T,
	key *ecdsa.PrivateKey,
	tokenName string,
	chainID *big.Int,
	token, to common.Address,
	value, validAfter, validBefore *big.Int,
	nonce [32]byte,
) []byte {
	t.Helper()
	from := crypto.PubkeyToAddress(key.PublicKey)
	td := apitypes.TypedData{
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
			Name:              tokenName,
			Version:           "2",
			ChainId:           (*math.HexOrDecimal256)(chainID),
			VerifyingContract: token.Hex(),
		},
		Message: apitypes.TypedDataMessage{
			"from":        from.Hex(),
			"to":          to.Hex(),
			"value":       (*math.HexOrDecimal256)(value),
			"validAfter":  (*math.HexOrDecimal256)(validAfter),
			"validBefore": (*math.HexOrDecimal256)(validBefore),
			"nonce":       hexutil.Encode(nonce[:]),
		},
	}
	digest, _, err := apitypes.TypedDataAndHash(td)
	failOnErr(t, err, "TypedDataAndHash(ReceiveWithAuthorization)")

	sig, err := crypto.Sign(digest, key)
	failOnErr(t, err, "crypto.Sign(ReceiveWithAuthorization)")
	sig[64] += 27
	return sig
}

func waitMinedReceipt(ctx context.Context, client *ethclient.Client, tx *types.Transaction, sendErr error) (*types.Receipt, error) {
	if sendErr != nil {
		return nil, sendErr
	}
	rcpt, err := bind.WaitMined(ctx, client, tx)
	if err != nil {
		return nil, err
	}
	if rcpt.Status != types.ReceiptStatusSuccessful {
		return rcpt, fmt.Errorf("transaction %s reverted", tx.Hash().Hex())
	}
	return rcpt, nil
}

func extractRevertBytes(v any) []byte {
	switch d := v.(type) {
	case string:
		if strings.HasPrefix(d, "0x") {
			if raw, err := hexutil.Decode(d); err == nil {
				return raw
			}
		}
	case map[string]any:
		if inner, ok := d["data"]; ok {
			return extractRevertBytes(inner)
		}
	}
	return nil
}

func expectEscrowError(t *testing.T, err error, name string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected custom error %s, but call succeeded", name)
	}

	parsedABI, abiErr := contracts.TookenDvPEscrowMetaData.GetAbi()
	if abiErr != nil {
		t.Fatalf("parse TookenDvPEscrow ABI: %v", abiErr)
	}
	wantErr, ok := parsedABI.Errors[name]
	if !ok {
		t.Fatalf("custom error %q not found in TookenDvPEscrow ABI", name)
	}

	var dataErr rpc.DataError
	if errors.As(err, &dataErr) {
		revertBytes := extractRevertBytes(dataErr.ErrorData())
		if len(revertBytes) >= 4 {
			if !bytes.Equal(revertBytes[:4], wantErr.ID[:4]) {
				gotName := fmt.Sprintf("0x%x", revertBytes[:4])
				if def, findErr := parsedABI.ErrorByID([4]byte(revertBytes[:4])); findErr == nil {
					gotName = def.Name
				}
				t.Fatalf("expected custom error %s (0x%x), got %s (raw err: %v)", name, wantErr.ID[:4], gotName, err)
			}
			return
		}
	}

	// Fallback if an RPC server omits structured revert bytes and formats the custom error in the message.
	if !strings.Contains(err.Error(), name) {
		t.Fatalf("expected revert error %s (0x%x), got: %v", name, wantErr.ID[:4], err)
	}
}

func increaseTime(ctx context.Context, t *testing.T, client *ethclient.Client, seconds uint64) {
	t.Helper()
	var ignored any
	if err := client.Client().CallContext(ctx, &ignored, "evm_increaseTime", seconds); err != nil {
		t.Fatalf("evm_increaseTime(%d): %v", seconds, err)
	}
	if err := client.Client().CallContext(ctx, &ignored, "evm_mine"); err != nil {
		t.Fatalf("evm_mine: %v", err)
	}
}

func assertBigIntEqual(t *testing.T, label string, got, want *big.Int) {
	t.Helper()
	if got.Cmp(want) != 0 {
		t.Fatalf("%s: got %s, want %s", label, got.String(), want.String())
	}
}

func orderKeyFromNumber(orderNumber string) [32]byte {
	var k [32]byte
	copy(k[:], crypto.Keccak256([]byte(orderNumber)))
	return k
}

func TestTookenDvPEscrowIntegration(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)

	sc := newEscrowScene(ctx, t)
	var snapshotID string
	if err := sc.fixture.Client.Client().CallContext(ctx, &snapshotID, "evm_snapshot"); err == nil && snapshotID != "" {
		t.Cleanup(func() {
			var reverted bool
			_ = sc.fixture.Client.Client().CallContext(context.Background(), &reverted, "evm_revert", snapshotID)
		})
	}
	tenShares := new(big.Int).Mul(big.NewInt(10), big.NewInt(1e18))
	oneETH := big.NewInt(1e18)

	// Shared actors across scenarios.
	aliceKey, aliceAddr := sc.newKYCInvestor(t, big.NewInt(0)) // 0 ETH for gasless EIP-3009 flow
	bobKey, bobAddr := sc.newKYCInvestor(t, oneETH)
	bobOpts, err := bind.NewKeyedTransactorWithChainID(bobKey, sc.chainID)
	failOnErr(t, err, "bob transactor")
	bobOpts.Context = ctx

	malloryKey, malloryAddr, malloryOpts := sc.newWallet(t, oneETH)

	primaryOrderKey := orderKeyFromNumber("ISS-20261121-7KQ4TX")

	t.Run("deployment_roles_and_eip712_hashes", func(t *testing.T) {
		owner, err := sc.escrow.Owner(sc.fixture.Call)
		failOnErr(t, err, "Owner")
		if owner != sc.fixture.Deployer {
			t.Fatalf("Owner = %s, want %s", owner.Hex(), sc.fixture.Deployer.Hex())
		}

		op, err := sc.escrow.Operator(sc.fixture.Call)
		failOnErr(t, err, "Operator")
		if op != sc.operatorAddr || op == owner {
			t.Fatalf("Operator = %s (owner = %s), want distinct %s", op.Hex(), owner.Hex(), sc.operatorAddr.Hex())
		}

		treasury, err := sc.escrow.FeeTreasury(sc.fixture.Call)
		failOnErr(t, err, "FeeTreasury")
		if treasury != sc.treasuryAddr {
			t.Fatalf("FeeTreasury = %s, want %s", treasury.Hex(), sc.treasuryAddr.Hex())
		}

		delay, err := sc.escrow.EMERGENCYUNLOCKDELAY(sc.fixture.Call)
		failOnErr(t, err, "EMERGENCY_UNLOCK_DELAY")
		assertBigIntEqual(t, "EMERGENCY_UNLOCK_DELAY", delay, big.NewInt(259200))

		isAgent, err := sc.suite.Token.IsAgent(sc.fixture.Call, sc.escrowAddr)
		failOnErr(t, err, "Token.IsAgent(escrow)")
		if !isAgent {
			t.Fatalf("expected escrow %s to be registered as Token agent", sc.escrowAddr.Hex())
		}

		sampleQuote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        primaryOrderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: big.NewInt(int64(sc.latestTimestamp(t) + 900)),
		}

		td := buildQuoteTypedData(sc.chainID, sc.escrowAddr, sampleQuote)
		wantDomainSep, err := td.HashStruct("EIP712Domain", td.Domain.Map())
		failOnErr(t, err, "HashStruct(EIP712Domain)")
		gotDomainSep, err := sc.escrow.DOMAINSEPARATOR(sc.fixture.Call)
		failOnErr(t, err, "DOMAIN_SEPARATOR")
		if common.BytesToHash(gotDomainSep[:]) != common.BytesToHash(wantDomainSep) {
			t.Fatalf("DOMAIN_SEPARATOR = %x, want %x", gotDomainSep, wantDomainSep)
		}

		wantDigest, _, err := apitypes.TypedDataAndHash(td)
		failOnErr(t, err, "TypedDataAndHash")
		gotDigest, err := sc.escrow.HashOrderQuote(sc.fixture.Call, sampleQuote)
		failOnErr(t, err, "HashOrderQuote")
		if common.BytesToHash(gotDigest[:]) != common.BytesToHash(wantDigest) {
			t.Fatalf("HashOrderQuote = %x, want %x", gotDigest, wantDigest)
		}
	})

	t.Run("gasless_eip3009_deposit_and_atomic_settle", func(t *testing.T) {
		sc.mintStablecoin(t, sc.eurc, aliceAddr, escrowTotalUnits)
		assertBigIntEqual(t, "Alice initial ETH", sc.mustETHBalance(t, aliceAddr), big.NewInt(0))

		now := sc.latestTimestamp(t)
		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        primaryOrderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)

		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, primaryOrderKey,
		)

		depTx, depErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, primaryOrderKey, authSig,
		)
		depRcpt, err := waitMinedReceipt(ctx, sc.fixture.Client, depTx, depErr)
		failOnErr(t, err, "DepositWithAuthorization")

		var sawDeposited bool
		for _, lg := range depRcpt.Logs {
			if ev, parseErr := sc.escrow.ParseDeposited(*lg); parseErr == nil {
				if ev.OrderKey == primaryOrderKey && ev.Payer == aliceAddr && ev.PaymentToken == sc.eurcAddr {
					assertBigIntEqual(t, "Deposited.SharesAmount", ev.SharesAmount, tenShares)
					assertBigIntEqual(t, "Deposited.GrossAmount", ev.GrossAmount, big.NewInt(escrowGrossUnits))
					assertBigIntEqual(t, "Deposited.FeeAmount", ev.FeeAmount, big.NewInt(escrowFeeUnits))
					sawDeposited = true
				}
			}
		}
		if !sawDeposited {
			t.Fatalf("expected Deposited event in receipt")
		}

		dep, err := sc.escrow.GetDeposit(sc.fixture.Call, primaryOrderKey)
		failOnErr(t, err, "GetDeposit")
		if dep.Status != depositStatusDeposited {
			t.Fatalf("deposit status = %d, want DEPOSITED (%d)", dep.Status, depositStatusDeposited)
		}
		assertBigIntEqual(t, "escrow locked EURC", sc.mustERC20Balance(t, sc.eurc, sc.escrowAddr), big.NewInt(escrowTotalUnits))

		settleTx, settleErr := sc.escrow.Settle(sc.operatorOpts, primaryOrderKey)
		settleRcpt, err := waitMinedReceipt(ctx, sc.fixture.Client, settleTx, settleErr)
		failOnErr(t, err, "Settle")

		var sawSettled bool
		for _, lg := range settleRcpt.Logs {
			if ev, parseErr := sc.escrow.ParseSettled(*lg); parseErr == nil {
				if ev.OrderKey == primaryOrderKey && ev.Payer == aliceAddr {
					assertBigIntEqual(t, "Settled.SharesAmount", ev.SharesAmount, tenShares)
					assertBigIntEqual(t, "Settled.GrossAmount", ev.GrossAmount, big.NewInt(escrowGrossUnits))
					assertBigIntEqual(t, "Settled.FeeAmount", ev.FeeAmount, big.NewInt(escrowFeeUnits))
					sawSettled = true
				}
			}
		}
		if !sawSettled {
			t.Fatalf("expected Settled event in receipt")
		}

		dep, err = sc.escrow.GetDeposit(sc.fixture.Call, primaryOrderKey)
		failOnErr(t, err, "GetDeposit after settle")
		if dep.Status != depositStatusSettled {
			t.Fatalf("deposit status = %d, want SETTLED (%d)", dep.Status, depositStatusSettled)
		}

		assertBigIntEqual(t, "Alice shares", sc.mustSharesBalance(t, aliceAddr), tenShares)
		assertBigIntEqual(t, "payout EURC", sc.mustERC20Balance(t, sc.eurc, sc.payoutAddr), big.NewInt(escrowGrossUnits))
		assertBigIntEqual(t, "treasury EURC", sc.mustERC20Balance(t, sc.eurc, sc.treasuryAddr), big.NewInt(escrowFeeUnits))
		assertBigIntEqual(t, "escrow EURC after settle", sc.mustERC20Balance(t, sc.eurc, sc.escrowAddr), big.NewInt(0))
		assertBigIntEqual(t, "Alice ETH after gasless DvP", sc.mustETHBalance(t, aliceAddr), big.NewInt(0))
	})

	t.Run("direct_approve_deposit_zero_fee_and_settle", func(t *testing.T) {
		sc.mintStablecoin(t, sc.usdc, bobAddr, escrowGrossUnits)
		orderKey := orderKeyFromNumber("ISS-20261121-BOB001")
		now := sc.latestTimestamp(t)

		approveTx, approveErr := sc.usdc.Approve(bobOpts, sc.escrowAddr, big.NewInt(escrowGrossUnits))
		_, err := waitMinedReceipt(ctx, sc.fixture.Client, approveTx, approveErr)
		failOnErr(t, err, "USDC.Approve")

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           bobAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.usdcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(0),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)

		depTx, depErr := sc.escrow.Deposit(bobOpts, quote, quoteSig)
		_, err = waitMinedReceipt(ctx, sc.fixture.Client, depTx, depErr)
		failOnErr(t, err, "Deposit")

		settleTx, settleErr := sc.escrow.Settle(sc.operatorOpts, orderKey)
		_, err = waitMinedReceipt(ctx, sc.fixture.Client, settleTx, settleErr)
		failOnErr(t, err, "Settle(zero fee)")

		assertBigIntEqual(t, "Bob shares", sc.mustSharesBalance(t, bobAddr), tenShares)
		assertBigIntEqual(t, "payout USDC", sc.mustERC20Balance(t, sc.usdc, sc.payoutAddr), big.NewInt(escrowGrossUnits))
		assertBigIntEqual(t, "treasury USDC", sc.mustERC20Balance(t, sc.usdc, sc.treasuryAddr), big.NewInt(0))
		assertBigIntEqual(t, "escrow USDC", sc.mustERC20Balance(t, sc.usdc, sc.escrowAddr), big.NewInt(0))
	})

	t.Run("direct_deposit_by_non_payer_reverts", func(t *testing.T) {
		sc.mintStablecoin(t, sc.usdc, bobAddr, escrowGrossUnits)
		bobBefore := sc.mustERC20Balance(t, sc.usdc, bobAddr)
		orderKey := orderKeyFromNumber("ISS-20261121-CALLER")
		now := sc.latestTimestamp(t)

		approveTx, approveErr := sc.usdc.Approve(bobOpts, sc.escrowAddr, big.NewInt(escrowGrossUnits))
		_, err := waitMinedReceipt(ctx, sc.fixture.Client, approveTx, approveErr)
		failOnErr(t, err, "USDC.Approve")

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           bobAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.usdcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(0),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)

		tx, sendErr := sc.escrow.Deposit(malloryOpts, quote, quoteSig)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "CallerNotPayer")
		assertBigIntEqual(t, "Bob USDC unchanged", sc.mustERC20Balance(t, sc.usdc, bobAddr), bobBefore)
	})

	t.Run("expired_deposit_deadline_reverts_without_consuming_nonce", func(t *testing.T) {
		sc.mintStablecoin(t, sc.eurc, aliceAddr, escrowTotalUnits)
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)

		orderKey := orderKeyFromNumber("ISS-20261121-EXPIRE")
		now := sc.latestTimestamp(t)

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, orderKey,
		)

		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, orderKey, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "DepositDeadlinePassed")

		used, err := sc.eurc.AuthorizationState(sc.fixture.Call, aliceAddr, orderKey)
		failOnErr(t, err, "AuthorizationState")
		if used {
			t.Fatalf("expected EIP-3009 authorizationState to remain false after reverted deposit")
		}
		assertBigIntEqual(t, "Alice EURC unchanged", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceBefore)
	})

	t.Run("tampered_quote_amount_reverts", func(t *testing.T) {
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		orderKey := orderKeyFromNumber("ISS-20261121-TAMPER")
		now := sc.latestTimestamp(t)

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)

		tampered := quote
		tampered.GrossAmount = big.NewInt(escrowGrossUnits + 1)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits+1), validAfter, validBefore, orderKey,
		)

		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, tampered, quoteSig, validAfter, validBefore, orderKey, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "InvalidQuoteSignature")
		assertBigIntEqual(t, "Alice EURC unchanged", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceBefore)
	})

	t.Run("forged_signer_or_wrong_chain_id_reverts", func(t *testing.T) {
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		orderKey := orderKeyFromNumber("ISS-20261121-FORGED")
		now := sc.latestTimestamp(t)

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, orderKey,
		)

		mallorySig := signQuote(t, malloryKey, sc.chainID, sc.escrowAddr, quote)
		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, mallorySig, validAfter, validBefore, orderKey, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "InvalidQuoteSignature")

		wrongChainSig := signQuote(t, sc.operatorKey, big.NewInt(8453), sc.escrowAddr, quote)
		tx, sendErr = sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, wrongChainSig, validAfter, validBefore, orderKey, authSig,
		)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "InvalidQuoteSignature")
		assertBigIntEqual(t, "Alice EURC unchanged", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceBefore)
	})

	t.Run("zero_shares_quote_reverts", func(t *testing.T) {
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		orderKey := orderKeyFromNumber("ISS-20261121-ZSHARES")
		now := sc.latestTimestamp(t)

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    big.NewInt(0),
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, orderKey,
		)

		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, orderKey, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "InvalidQuote")
		assertBigIntEqual(t, "Alice EURC unchanged", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceBefore)
	})

	t.Run("disallowed_payment_token_reverts", func(t *testing.T) {
		eurxAddr, deployTx, eurx, err := mocks.DeployMockEIP3009Stablecoin(sc.fixture.Auth, sc.fixture.Client, "EURX", "EURX", 6)
		failOnErr(t, err, "deploy EURX")
		sc.fixture.Mine(deployTx, "deploy EURX")
		sc.mintStablecoin(t, eurx, aliceAddr, escrowTotalUnits)

		orderKey := orderKeyFromNumber("ISS-20261121-UNAUTHTOK")
		now := sc.latestTimestamp(t)

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    eurxAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURX", sc.chainID, eurxAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, orderKey,
		)

		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, orderKey, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "PaymentTokenNotAllowed")
		assertBigIntEqual(t, "Alice EURX unchanged", sc.mustERC20Balance(t, eurx, aliceAddr), big.NewInt(escrowTotalUnits))
	})

	t.Run("mismatched_auth_nonce_reverts", func(t *testing.T) {
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		orderKey := orderKeyFromNumber("ISS-20261121-NONCE")
		wrongNonce := orderKeyFromNumber("ISS-20261121-OTHER")
		now := sc.latestTimestamp(t)

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, wrongNonce,
		)

		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, wrongNonce, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "AuthNonceMismatch")
		assertBigIntEqual(t, "Alice EURC unchanged", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceBefore)
	})

	t.Run("redeposit_same_order_key_reverts", func(t *testing.T) {
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		now := sc.latestTimestamp(t)

		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        primaryOrderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, primaryOrderKey,
		)

		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, primaryOrderKey, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "DepositAlreadyExists")
		assertBigIntEqual(t, "Alice EURC unchanged", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceBefore)
	})

	t.Run("positive_fee_without_fee_treasury_reverts", func(t *testing.T) {
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		zeroTx, err := sc.escrow.SetFeeTreasury(sc.fixture.Auth, common.Address{})
		failOnErr(t, err, "SetFeeTreasury(0)")
		sc.fixture.Mine(zeroTx, "SetFeeTreasury(0)")

		defer func() {
			restoreTx, restoreErr := sc.escrow.SetFeeTreasury(sc.fixture.Auth, sc.treasuryAddr)
			failOnErr(t, restoreErr, "restore SetFeeTreasury")
			sc.fixture.Mine(restoreTx, "restore SetFeeTreasury")
		}()

		orderKey := orderKeyFromNumber("ISS-20261121-NOTREAS")
		now := sc.latestTimestamp(t)
		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, orderKey,
		)

		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, orderKey, authSig,
		)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "FeeTreasuryNotSet")
		assertBigIntEqual(t, "Alice EURC unchanged", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceBefore)
	})

	t.Run("revoked_kyc_rolls_back_settle_and_refund_returns_funds", func(t *testing.T) {
		aliceIdentity, err := sc.suite.IR.Identity(sc.fixture.Call, aliceAddr)
		failOnErr(t, err, "IR.Identity(alice)")

		aliceEURCBeforeDeposit := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		aliceSharesBefore := sc.mustSharesBalance(t, aliceAddr)
		payoutBefore := sc.mustERC20Balance(t, sc.eurc, sc.payoutAddr)
		treasuryBefore := sc.mustERC20Balance(t, sc.eurc, sc.treasuryAddr)

		orderKey := orderKeyFromNumber("ISS-20261121-KYCREV")
		now := sc.latestTimestamp(t)
		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, orderKey,
		)

		depTx, depErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, orderKey, authSig,
		)
		_, err = waitMinedReceipt(ctx, sc.fixture.Client, depTx, depErr)
		failOnErr(t, err, "DepositWithAuthorization(revoked KYC scenario)")

		// Revoke Alice's KYC before settlement.
		delTx, err := sc.suite.IR.DeleteIdentity(sc.fixture.Auth, aliceAddr)
		failOnErr(t, err, "IR.DeleteIdentity(alice)")
		sc.fixture.Mine(delTx, "IR.DeleteIdentity(alice)")
		defer func() {
			regTx, regErr := sc.suite.IR.RegisterIdentity(sc.fixture.Auth, aliceAddr, aliceIdentity, countryCode)
			failOnErr(t, regErr, "restore IR.RegisterIdentity(alice)")
			sc.fixture.Mine(regTx, "restore IR.RegisterIdentity(alice)")
		}()

		settleTx, settleErr := sc.escrow.Settle(sc.operatorOpts, orderKey)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, settleTx, settleErr)
		if callErr == nil || !strings.Contains(callErr.Error(), "Identity is not verified") {
			t.Fatalf("expected T-REX 'Identity is not verified' revert, got: %v", callErr)
		}

		dep, err := sc.escrow.GetDeposit(sc.fixture.Call, orderKey)
		failOnErr(t, err, "GetDeposit after failed settle")
		if dep.Status != depositStatusDeposited {
			t.Fatalf("deposit status = %d, want DEPOSITED (%d)", dep.Status, depositStatusDeposited)
		}
		assertBigIntEqual(t, "escrow keeps full EURC", sc.mustERC20Balance(t, sc.eurc, sc.escrowAddr), big.NewInt(escrowTotalUnits))
		assertBigIntEqual(t, "Alice shares unchanged", sc.mustSharesBalance(t, aliceAddr), aliceSharesBefore)
		assertBigIntEqual(t, "payout EURC unchanged", sc.mustERC20Balance(t, sc.eurc, sc.payoutAddr), payoutBefore)
		assertBigIntEqual(t, "treasury EURC unchanged", sc.mustERC20Balance(t, sc.eurc, sc.treasuryAddr), treasuryBefore)

		refTx, refErr := sc.escrow.Refund(sc.operatorOpts, orderKey)
		refRcpt, err := waitMinedReceipt(ctx, sc.fixture.Client, refTx, refErr)
		failOnErr(t, err, "Refund(revoked KYC scenario)")

		var sawRefunded bool
		for _, lg := range refRcpt.Logs {
			if ev, parseErr := sc.escrow.ParseRefunded(*lg); parseErr == nil {
				if ev.OrderKey == orderKey && ev.Payer == aliceAddr {
					assertBigIntEqual(t, "Refunded.TotalAmount", ev.TotalAmount, big.NewInt(escrowTotalUnits))
					sawRefunded = true
				}
			}
		}
		if !sawRefunded {
			t.Fatalf("expected Refunded event in receipt")
		}

		dep, err = sc.escrow.GetDeposit(sc.fixture.Call, orderKey)
		failOnErr(t, err, "GetDeposit after refund")
		if dep.Status != depositStatusRefunded {
			t.Fatalf("deposit status = %d, want REFUNDED (%d)", dep.Status, depositStatusRefunded)
		}
		assertBigIntEqual(t, "Alice EURC fully refunded", sc.mustERC20Balance(t, sc.eurc, aliceAddr), aliceEURCBeforeDeposit)
		assertBigIntEqual(t, "escrow EURC empty", sc.mustERC20Balance(t, sc.eurc, sc.escrowAddr), big.NewInt(0))

		tx2, sendErr2 := sc.escrow.Refund(sc.operatorOpts, orderKey)
		_, callErr2 := waitMinedReceipt(ctx, sc.fixture.Client, tx2, sendErr2)
		expectEscrowError(t, callErr2, "NotDeposited")

		tx3, sendErr3 := sc.escrow.Settle(sc.operatorOpts, orderKey)
		_, callErr3 := waitMinedReceipt(ctx, sc.fixture.Client, tx3, sendErr3)
		expectEscrowError(t, callErr3, "NotDeposited")
	})

	// Prepare two live EURC deposits for role-separation, pause, and 72-hour reclaim checks.
	pauseDepositKey1 := orderKeyFromNumber("ISS-20261121-PAUSE-A")
	pauseDepositKey2 := orderKeyFromNumber("ISS-20261121-PAUSE-B")

	depositEURC := func(t *testing.T, orderKey [32]byte) {
		t.Helper()
		sc.mintStablecoin(t, sc.eurc, aliceAddr, escrowTotalUnits)
		now := sc.latestTimestamp(t)
		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        orderKey,
			Payer:           aliceAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.eurcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(escrowFeeUnits),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)
		validAfter := big.NewInt(0)
		validBefore := new(big.Int).SetUint64(now + 900)
		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), validAfter, validBefore, orderKey,
		)
		tx, sendErr := sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, validAfter, validBefore, orderKey, authSig,
		)
		_, err := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		failOnErr(t, err, "depositEURC")
	}

	depositEURC(t, pauseDepositKey1)
	depositEURC(t, pauseDepositKey2)

	t.Run("role_separation_and_unauthorized_calls", func(t *testing.T) {
		tx, sendErr := sc.escrow.Settle(sc.fixture.Auth, pauseDepositKey1)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "CallerNotOperator")

		tx, sendErr = sc.escrow.Refund(malloryOpts, pauseDepositKey1)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "CallerNotOperatorOrOwner")

		tx, sendErr = sc.escrow.SetOperator(malloryOpts, malloryAddr)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "OwnableUnauthorizedAccount")

		tx, sendErr = sc.escrow.Pause(malloryOpts)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "OwnableUnauthorizedAccount")
	})

	t.Run("pause_blocks_deposits_and_settle_but_allows_owner_refund", func(t *testing.T) {
		pauseTx, err := sc.escrow.Pause(sc.fixture.Auth)
		failOnErr(t, err, "Pause")
		sc.fixture.Mine(pauseTx, "Pause")

		now := sc.latestTimestamp(t)
		blockedKey := orderKeyFromNumber("ISS-20261121-BLOCKED")
		quote := contracts.TookenDvPEscrowOrderQuote{
			OrderKey:        blockedKey,
			Payer:           bobAddr,
			SecurityToken:   sc.suite.TokenAddr,
			PaymentToken:    sc.usdcAddr,
			PayoutWallet:    sc.payoutAddr,
			SharesAmount:    tenShares,
			GrossAmount:     big.NewInt(escrowGrossUnits),
			FeeAmount:       big.NewInt(0),
			DepositDeadline: new(big.Int).SetUint64(now + 900),
		}
		quoteSig := signQuote(t, sc.operatorKey, sc.chainID, sc.escrowAddr, quote)

		tx, sendErr := sc.escrow.Deposit(bobOpts, quote, quoteSig)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "EnforcedPause")

		authSig := signReceiveAuth(
			t, aliceKey, "EURC", sc.chainID, sc.eurcAddr, sc.escrowAddr,
			big.NewInt(escrowTotalUnits), big.NewInt(0), new(big.Int).SetUint64(now+900), blockedKey,
		)
		tx, sendErr = sc.escrow.DepositWithAuthorization(
			sc.operatorOpts, quote, quoteSig, big.NewInt(0), new(big.Int).SetUint64(now+900), blockedKey, authSig,
		)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "EnforcedPause")

		tx, sendErr = sc.escrow.Settle(sc.operatorOpts, pauseDepositKey1)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "EnforcedPause")

		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)
		refTx, refErr := sc.escrow.Refund(sc.fixture.Auth, pauseDepositKey1)
		_, err = waitMinedReceipt(ctx, sc.fixture.Client, refTx, refErr)
		failOnErr(t, err, "Owner Refund while paused")

		assertBigIntEqual(
			t,
			"Alice refunded while paused",
			sc.mustERC20Balance(t, sc.eurc, aliceAddr),
			new(big.Int).Add(aliceBefore, big.NewInt(escrowTotalUnits)),
		)
		dep, err := sc.escrow.GetDeposit(sc.fixture.Call, pauseDepositKey1)
		failOnErr(t, err, "GetDeposit(pauseDepositKey1)")
		if dep.Status != depositStatusRefunded {
			t.Fatalf("status = %d, want REFUNDED (%d)", dep.Status, depositStatusRefunded)
		}
	})

	t.Run("emergency_reclaim_after_72h_while_still_paused", func(t *testing.T) {
		var snapID string
		if err := sc.fixture.Client.Client().CallContext(ctx, &snapID, "evm_snapshot"); err == nil && snapID != "" {
			t.Cleanup(func() {
				var reverted bool
				_ = sc.fixture.Client.Client().CallContext(context.Background(), &reverted, "evm_revert", snapID)
			})
		}

		paused, err := sc.escrow.Paused(sc.fixture.Call)
		failOnErr(t, err, "Paused")
		if !paused {
			t.Fatalf("expected escrow to still be paused")
		}

		// Fund Alice with ETH so she can submit emergencyReclaim directly without Tooken.
		sc.fundETH(t, aliceAddr, oneETH)
		aliceOpts, err := bind.NewKeyedTransactorWithChainID(aliceKey, sc.chainID)
		failOnErr(t, err, "alice transactor")
		aliceOpts.Context = ctx

		tx, sendErr := sc.escrow.EmergencyReclaim(malloryOpts, pauseDepositKey2)
		_, callErr := waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "CallerNotPayer")

		increaseTime(ctx, t, sc.fixture.Client, 3600) // +1 hour (< 72 hours)
		tx, sendErr = sc.escrow.EmergencyReclaim(aliceOpts, pauseDepositKey2)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "BeforeEmergencyUnlock")

		increaseTime(ctx, t, sc.fixture.Client, 72*3600) // past the 72-hour unlock threshold
		aliceBefore := sc.mustERC20Balance(t, sc.eurc, aliceAddr)

		reclaimTx, reclaimErr := sc.escrow.EmergencyReclaim(aliceOpts, pauseDepositKey2)
		rcpt, err := waitMinedReceipt(ctx, sc.fixture.Client, reclaimTx, reclaimErr)
		failOnErr(t, err, "EmergencyReclaim after 72h")

		var sawReclaimed bool
		for _, lg := range rcpt.Logs {
			if ev, parseErr := sc.escrow.ParseEmergencyReclaimed(*lg); parseErr == nil {
				if ev.OrderKey == pauseDepositKey2 && ev.Payer == aliceAddr {
					assertBigIntEqual(t, "EmergencyReclaimed.TotalAmount", ev.TotalAmount, big.NewInt(escrowTotalUnits))
					sawReclaimed = true
				}
			}
		}
		if !sawReclaimed {
			t.Fatalf("expected EmergencyReclaimed event in receipt")
		}

		assertBigIntEqual(
			t,
			"Alice EURC after emergencyReclaim",
			sc.mustERC20Balance(t, sc.eurc, aliceAddr),
			new(big.Int).Add(aliceBefore, big.NewInt(escrowTotalUnits)),
		)
		assertBigIntEqual(t, "escrow EURC empty", sc.mustERC20Balance(t, sc.eurc, sc.escrowAddr), big.NewInt(0))

		dep, err := sc.escrow.GetDeposit(sc.fixture.Call, pauseDepositKey2)
		failOnErr(t, err, "GetDeposit(pauseDepositKey2)")
		if dep.Status != depositStatusRefunded {
			t.Fatalf("status = %d, want REFUNDED (%d)", dep.Status, depositStatusRefunded)
		}

		tx, sendErr = sc.escrow.EmergencyReclaim(aliceOpts, pauseDepositKey2)
		_, callErr = waitMinedReceipt(ctx, sc.fixture.Client, tx, sendErr)
		expectEscrowError(t, callErr, "NotDeposited")
	})
}
