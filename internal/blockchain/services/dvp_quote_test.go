package services

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

const (
	dvpTestOperatorPrivKeyHex = "ac0974bec39a17e36ba4a6b4d238ff944bacb478cbed5efcae784d7bf4f2ff80"
	dvpTestInvestorPrivKeyHex = "59c6995e998f97a5a0044966f0945389dc9e86dae88c7a8412f4603b6b78690d"
)

type dvpRPCErrorSpec struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type dvpJSONRPCRequest struct {
	JSONRPC string            `json:"jsonrpc"`
	ID      json.RawMessage   `json:"id"`
	Method  string            `json:"method"`
	Params  []json.RawMessage `json:"params"`
}

type dvpFakeTokenMeta struct {
	name         string
	symbol       string
	decimals     uint8
	domainVer    string
	failDomain   bool
	versionCall  string
	failVersion  bool
	failDecimals bool
	failSymbol   bool
	failName     bool
}

type dvpFakeRPCNode struct {
	mu sync.Mutex

	chainID               *big.Int
	failChainID           bool
	escrowAddr            common.Address
	secTokenAddr          common.Address
	escrowNotAgent        bool
	escrowPaused          bool
	secTokenPaused        bool
	secTokenSupply        *big.Int
	depositState          uint8
	confirmedDepositState *uint8
	depositToken          common.Address
	failDeposit           bool
	settleCallErr         *dvpRPCErrorSpec

	tokens map[common.Address]dvpFakeTokenMeta

	blockNumber         uint64
	failBlockNumber     bool
	autoAdvanceHead     bool
	txCount             uint64
	txCountSet          bool
	filterLogs          []types.Log
	filterLogsByRange   bool
	reorgReceiptHash    bool
	receiptNotFoundOnce bool
	estimateErr         *dvpRPCErrorSpec
	sendTxErr           *dvpRPCErrorSpec
	txLookupRaw         []byte
	receiptStatus       uint64
	receiptLogs         []types.Log
	hideReceipt         bool
}

func newDvPFakeRPCNode(t *testing.T) (*dvpFakeRPCNode, *ethclient.Client) {
	t.Helper()

	node := &dvpFakeRPCNode{
		chainID:       big.NewInt(31337),
		tokens:        make(map[common.Address]dvpFakeTokenMeta),
		receiptStatus: types.ReceiptStatusSuccessful,
	}

	escrowABI, err := contracts.TookenDvPEscrowMetaData.GetAbi()
	if err != nil {
		t.Fatalf("load escrow ABI: %v", err)
	}
	tokenABI, err := contracts.TokenMetaData.GetAbi()
	if err != nil {
		t.Fatalf("load token ABI: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var req dvpJSONRPCRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		node.mu.Lock()
		defer node.mu.Unlock()

		writeResult := func(res any) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  res,
			})
		}
		writeError := func(spec *dvpRPCErrorSpec) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error":   spec,
			})
		}

		switch req.Method {
		case "eth_chainId":
			if node.failChainID {
				writeError(&dvpRPCErrorSpec{Code: -32000, Message: "chain id unavailable"})
				return
			}
			writeResult(hexutil.EncodeBig(node.chainID))

		case "net_version":
			writeResult(node.chainID.String())

		case "eth_blockNumber":
			if node.failBlockNumber {
				writeError(&dvpRPCErrorSpec{Code: -32000, Message: "block number unavailable"})
				return
			}
			if node.autoAdvanceHead {
				node.blockNumber++
			}
			headNum := node.blockNumber
			if headNum == 0 {
				headNum = 16
			}
			writeResult(hexutil.EncodeUint64(headNum))

		case "eth_getTransactionCount":
			if node.txCountSet {
				writeResult(hexutil.EncodeUint64(node.txCount))
				return
			}
			writeResult("0x1")

		case "eth_getLogs":
			var fq struct {
				FromBlock string `json:"fromBlock"`
				ToBlock   string `json:"toBlock"`
				Topics    []any  `json:"topics"`
			}
			if len(req.Params) > 0 {
				_ = json.Unmarshal(req.Params[0], &fq)
			}
			var fromNum, toNum uint64
			var hasFrom, hasTo bool
			if node.filterLogsByRange {
				if v, decErr := hexutil.DecodeUint64(fq.FromBlock); decErr == nil {
					fromNum, hasFrom = v, true
				}
				if v, decErr := hexutil.DecodeUint64(fq.ToBlock); decErr == nil {
					toNum, hasTo = v, true
				}
			}
			var wantTopic0 map[common.Hash]bool
			if len(fq.Topics) > 0 && fq.Topics[0] != nil {
				wantTopic0 = make(map[common.Hash]bool)
				switch v := fq.Topics[0].(type) {
				case string:
					wantTopic0[common.HexToHash(v)] = true
				case []any:
					for _, item := range v {
						if s, ok := item.(string); ok {
							wantTopic0[common.HexToHash(s)] = true
						}
					}
				}
			}
			logsOut := make([]types.Log, 0, len(node.filterLogs))
			for _, lg := range node.filterLogs {
				if hasFrom && lg.BlockNumber < fromNum {
					continue
				}
				if hasTo && lg.BlockNumber > toNum {
					continue
				}
				if len(wantTopic0) > 0 && (len(lg.Topics) == 0 || !wantTopic0[lg.Topics[0]]) {
					continue
				}
				logsOut = append(logsOut, lg)
			}
			writeResult(logsOut)

		case "eth_getBlockByNumber":
			hdrNum := uint64(16)
			if len(req.Params) > 0 {
				var blkArg string
				if err := json.Unmarshal(req.Params[0], &blkArg); err == nil {
					if blkArg == "latest" && node.blockNumber > 0 {
						hdrNum = node.blockNumber
					} else if parsed, decErr := hexutil.DecodeUint64(blkArg); decErr == nil {
						hdrNum = parsed
					}
				}
			}
			hdrBytes, _ := json.Marshal(dvpFakeHeader(hdrNum))
			writeResult(json.RawMessage(hdrBytes))

		case "eth_maxPriorityFeePerGas":
			writeResult("0x3b9aca00")

		case "eth_gasPrice":
			writeResult("0x77359400")

		case "eth_getCode":
			writeResult("0x6080604052")

		case "eth_estimateGas":
			if node.estimateErr != nil {
				writeError(node.estimateErr)
				return
			}
			writeResult("0x30d40")

		case "eth_sendRawTransaction":
			if len(req.Params) > 0 {
				var rawHex string
				if err := json.Unmarshal(req.Params[0], &rawHex); err == nil {
					if rawBytes, decErr := hexutil.Decode(rawHex); decErr == nil && node.sendTxErr == nil {
						node.txLookupRaw = rawBytes
					}
				}
			}
			if node.sendTxErr != nil {
				writeError(node.sendTxErr)
				return
			}
			var tx types.Transaction
			if err := tx.UnmarshalBinary(node.txLookupRaw); err == nil {
				writeResult(tx.Hash().Hex())
				return
			}
			writeResult(common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111").Hex())

		case "eth_getTransactionByHash":
			if len(node.txLookupRaw) == 0 {
				writeResult(nil)
				return
			}
			var tx types.Transaction
			if err := tx.UnmarshalBinary(node.txLookupRaw); err != nil {
				writeResult(nil)
				return
			}
			b, err := tx.MarshalJSON()
			if err != nil {
				writeResult(nil)
				return
			}
			writeResult(json.RawMessage(b))

		case "eth_getTransactionReceipt":
			if node.receiptNotFoundOnce {
				node.receiptNotFoundOnce = false
				writeResult(nil)
				return
			}
			if node.hideReceipt {
				writeResult(nil)
				return
			}
			var txHash common.Hash
			if len(req.Params) > 0 {
				var hashStr string
				if err := json.Unmarshal(req.Params[0], &hashStr); err == nil {
					txHash = common.HexToHash(hashStr)
				}
			}
			logs := make([]*types.Log, len(node.receiptLogs))
			for i := range node.receiptLogs {
				logCopy := node.receiptLogs[i]
				logCopy.TxHash = txHash
				logCopy.Index = uint(i)
				logs[i] = &logCopy
			}
			blkNum := int64(16)
			blkHash := dvpFakeHeader(16).Hash()
			if node.reorgReceiptHash {
				blkNum = 19
				blkHash = dvpFakeHeader(19).Hash()
			}
			rcpt := &types.Receipt{
				Type:              types.DynamicFeeTxType,
				Status:            node.receiptStatus,
				CumulativeGasUsed: 100_000,
				GasUsed:           100_000,
				EffectiveGasPrice: big.NewInt(2_000_000_000),
				TxHash:            txHash,
				BlockHash:         blkHash,
				BlockNumber:       big.NewInt(blkNum),
				Logs:              logs,
			}
			b, err := rcpt.MarshalJSON()
			if err != nil {
				writeError(&dvpRPCErrorSpec{Code: -32000, Message: err.Error()})
				return
			}
			writeResult(json.RawMessage(b))

		case "eth_call":
			var callObj struct {
				To    string `json:"to"`
				Data  string `json:"data"`
				Input string `json:"input"`
			}
			if len(req.Params) > 0 {
				_ = json.Unmarshal(req.Params[0], &callObj)
			}
			rawInput := callObj.Input
			if rawInput == "" {
				rawInput = callObj.Data
			}
			inputBytes, _ := hexutil.Decode(rawInput)
			if len(inputBytes) < 4 {
				writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted: short calldata"})
				return
			}
			selector := inputBytes[:4]
			toAddr := common.HexToAddress(callObj.To)

			if toAddr == node.escrowAddr && bytes.Equal(selector, escrowABI.Methods["paused"].ID) {
				packed, pErr := escrowABI.Methods["paused"].Outputs.Pack(node.escrowPaused)
				if pErr != nil {
					writeError(&dvpRPCErrorSpec{Code: -32000, Message: pErr.Error()})
					return
				}
				writeResult(hexutil.Encode(packed))
				return
			}

			if toAddr == node.escrowAddr && bytes.Equal(selector, escrowABI.Methods["getDeposit"].ID) {
				if node.failDeposit {
					writeError(&dvpRPCErrorSpec{Code: -32000, Message: "deposit call failed"})
					return
				}
				stateVal := node.depositState
				if len(req.Params) > 1 && node.confirmedDepositState != nil {
					var blkArg string
					if err := json.Unmarshal(req.Params[1], &blkArg); err == nil && blkArg != "latest" {
						stateVal = *node.confirmedDepositState
					}
				}
				dep := contracts.TookenDvPEscrowDeposit{
					SecurityToken: node.depositToken,
					SharesAmount:  big.NewInt(0),
					GrossAmount:   big.NewInt(0),
					FeeAmount:     big.NewInt(0),
					DepositedAt:   big.NewInt(0),
					Status:        stateVal,
				}
				packed, pErr := escrowABI.Methods["getDeposit"].Outputs.Pack(dep)
				if pErr != nil {
					writeError(&dvpRPCErrorSpec{Code: -32000, Message: pErr.Error()})
					return
				}
				writeResult(hexutil.Encode(packed))
				return
			}

			if toAddr == node.escrowAddr && bytes.Equal(selector, escrowABI.Methods["settle"].ID) {
				if node.settleCallErr != nil {
					writeError(node.settleCallErr)
					return
				}
				writeResult("0x")
				return
			}

			if toAddr == node.secTokenAddr && bytes.Equal(selector, tokenABI.Methods["paused"].ID) {
				packed, pErr := tokenABI.Methods["paused"].Outputs.Pack(node.secTokenPaused)
				if pErr != nil {
					writeError(&dvpRPCErrorSpec{Code: -32000, Message: pErr.Error()})
					return
				}
				writeResult(hexutil.Encode(packed))
				return
			}

			if toAddr == node.secTokenAddr && bytes.Equal(selector, tokenABI.Methods["isAgent"].ID) {
				packed, pErr := tokenABI.Methods["isAgent"].Outputs.Pack(!node.escrowNotAgent)
				if pErr != nil {
					writeError(&dvpRPCErrorSpec{Code: -32000, Message: pErr.Error()})
					return
				}
				writeResult(hexutil.Encode(packed))
				return
			}

			if toAddr == node.secTokenAddr && bytes.Equal(selector, tokenABI.Methods["totalSupply"].ID) {
				sup := node.secTokenSupply
				if sup == nil {
					sup = big.NewInt(0)
				}
				packed, pErr := tokenABI.Methods["totalSupply"].Outputs.Pack(sup)
				if pErr != nil {
					writeError(&dvpRPCErrorSpec{Code: -32000, Message: pErr.Error()})
					return
				}
				writeResult(hexutil.Encode(packed))
				return
			}

			meta, ok := node.tokens[toAddr]
			if !ok {
				writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted: unknown contract"})
				return
			}

			if bytes.Equal(selector, escrowABI.Methods["paused"].ID) {
				packed, _ := escrowABI.Methods["paused"].Outputs.Pack(false)
				writeResult(hexutil.Encode(packed))
				return
			}

			switch {
			case bytes.Equal(selector, dvpPaymentTokenMetaABI.Methods["name"].ID):
				if meta.failName {
					writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted"})
					return
				}
				out, _ := dvpPaymentTokenMetaABI.Methods["name"].Outputs.Pack(meta.name)
				writeResult(hexutil.Encode(out))

			case bytes.Equal(selector, dvpPaymentTokenMetaABI.Methods["symbol"].ID):
				if meta.failSymbol {
					writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted"})
					return
				}
				out, _ := dvpPaymentTokenMetaABI.Methods["symbol"].Outputs.Pack(meta.symbol)
				writeResult(hexutil.Encode(out))

			case bytes.Equal(selector, dvpPaymentTokenMetaABI.Methods["decimals"].ID):
				if meta.failDecimals {
					writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted"})
					return
				}
				out, _ := dvpPaymentTokenMetaABI.Methods["decimals"].Outputs.Pack(meta.decimals)
				writeResult(hexutil.Encode(out))

			case bytes.Equal(selector, dvpPaymentTokenMetaABI.Methods["eip712Domain"].ID):
				if meta.failDomain {
					writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted"})
					return
				}
				out, _ := dvpPaymentTokenMetaABI.Methods["eip712Domain"].Outputs.Pack(
					[1]byte{0x0f},
					meta.name,
					meta.domainVer,
					node.chainID,
					toAddr,
					[32]byte{},
					[]*big.Int{},
				)
				writeResult(hexutil.Encode(out))

			case bytes.Equal(selector, dvpPaymentTokenMetaABI.Methods["version"].ID):
				if meta.failVersion {
					writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted"})
					return
				}
				out, _ := dvpPaymentTokenMetaABI.Methods["version"].Outputs.Pack(meta.versionCall)
				writeResult(hexutil.Encode(out))

			default:
				writeError(&dvpRPCErrorSpec{Code: 3, Message: "execution reverted: unsupported selector"})
			}

		default:
			writeError(&dvpRPCErrorSpec{Code: -32601, Message: "method not found: " + req.Method})
		}
	}))
	t.Cleanup(srv.Close)

	client, err := ethclient.Dial(srv.URL)
	if err != nil {
		t.Fatalf("dial fake RPC server: %v", err)
	}
	t.Cleanup(client.Close)
	return node, client
}

func dvpFakeHeader(num uint64) *types.Header {
	return &types.Header{
		ParentHash:  common.Hash{},
		UncleHash:   types.EmptyUncleHash,
		Coinbase:    common.Address{},
		Root:        types.EmptyRootHash,
		TxHash:      types.EmptyTxsHash,
		ReceiptHash: types.EmptyReceiptsHash,
		Bloom:       types.Bloom{},
		Difficulty:  big.NewInt(0),
		Number:      new(big.Int).SetUint64(num),
		GasLimit:    30_000_000,
		GasUsed:     0,
		Time:        1_700_000_000 + num,
		Extra:       []byte{},
		BaseFee:     big.NewInt(1_000_000_000),
	}
}

type dvpTestHarness struct {
	node         *dvpFakeRPCNode
	svc          *Service
	operatorKey  *ecdsa.PrivateKey
	operatorAddr common.Address
	investorKey  *ecdsa.PrivateKey
	investorAddr common.Address
	escrowAddr   common.Address
	eurcAddr     common.Address
	usdcAddr     common.Address
	secTokenAddr common.Address
	payoutAddr   common.Address

	roles      map[string]string
	roleErr    error
	tokensByAd map[string]*server.TokenInfos
	tokenErr   error

	mu         sync.Mutex
	tracedTxs  []string
	traceTxErr error
}

func setupDvPTestHarness(t *testing.T) *dvpTestHarness {
	t.Helper()

	node, client := newDvPFakeRPCNode(t)
	opKey, err := crypto.HexToECDSA(dvpTestOperatorPrivKeyHex)
	if err != nil {
		t.Fatal(err)
	}
	invKey, err := crypto.HexToECDSA(dvpTestInvestorPrivKeyHex)
	if err != nil {
		t.Fatal(err)
	}

	escrowAddr := common.HexToAddress("0x1000000000000000000000000000000000000001")
	eurcAddr := common.HexToAddress("0x2000000000000000000000000000000000000002")
	usdcAddr := common.HexToAddress("0x3000000000000000000000000000000000000003")
	secTokenAddr := common.HexToAddress("0x4000000000000000000000000000000000000004")
	payoutAddr := common.HexToAddress("0x5000000000000000000000000000000000000005")

	node.escrowAddr = escrowAddr
	node.secTokenAddr = secTokenAddr
	node.tokens[eurcAddr] = dvpFakeTokenMeta{
		name:      "EURC",
		symbol:    "EURC",
		decimals:  6,
		domainVer: "1",
	}
	node.tokens[usdcAddr] = dvpFakeTokenMeta{
		name:        "USD Coin",
		symbol:      "USDC",
		decimals:    6,
		failDomain:  true,
		versionCall: "2",
	}

	nbDec := int64(0)
	h := &dvpTestHarness{
		node:         node,
		svc:          NewService(),
		operatorKey:  opKey,
		operatorAddr: crypto.PubkeyToAddress(opKey.PublicKey),
		investorKey:  invKey,
		investorAddr: crypto.PubkeyToAddress(invKey.PublicKey),
		escrowAddr:   escrowAddr,
		eurcAddr:     eurcAddr,
		usdcAddr:     usdcAddr,
		secTokenAddr: secTokenAddr,
		payoutAddr:   payoutAddr,
		roles: map[string]string{
			globals.DvPEscrowName:      escrowAddr.Hex(),
			globals.StablecoinEURCName: eurcAddr.Hex(),
			globals.StablecoinUSDCName: usdcAddr.Hex(),
		},
		tokensByAd: map[string]*server.TokenInfos{
			secTokenAddr.Hex(): {
				Address:   secTokenAddr.Hex(),
				Symbol:    "TVB12",
				TokenName: "Tooken Villa Belair #12",
				NbDecimal: nbDec,
			},
		},
	}

	prevClient := globals.EthClient
	globals.EthClient = client
	prevRoleLookup := dvpLookupContractRole
	prevTokenLookup := dvpLookupTokenByAddr
	prevInsertTx := dvpInsertEthTx

	dvpLookupContractRole = func(_ context.Context, name string) (server.ContractDetails, error) {
		if h.roleErr != nil {
			return server.ContractDetails{}, h.roleErr
		}
		addr, ok := h.roles[name]
		if !ok {
			return server.ContractDetails{}, database.ErrContractRoleNotFound
		}
		return server.ContractDetails{Name: name, Address: addr}, nil
	}
	dvpLookupTokenByAddr = func(_ context.Context, addr string) (*server.TokenInfos, error) {
		if h.tokenErr != nil {
			return nil, h.tokenErr
		}
		tok, ok := h.tokensByAd[common.HexToAddress(addr).Hex()]
		if !ok {
			return nil, sql.ErrNoRows
		}
		return tok, nil
	}
	dvpInsertEthTx = func(_ context.Context, _, txName, _ string, _ int64, _ big.Int) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.traceTxErr != nil {
			return h.traceTxErr
		}
		h.tracedTxs = append(h.tracedTxs, txName)
		return nil
	}

	t.Setenv("PRIVATE_KEY", dvpTestOperatorPrivKeyHex)
	t.Setenv("ETH_TX_WAIT", "80ms")

	t.Cleanup(func() {
		globals.EthClient = prevClient
		dvpLookupContractRole = prevRoleLookup
		dvpLookupTokenByAddr = prevTokenLookup
		dvpInsertEthTx = prevInsertTx
	})

	return h
}

func (h *dvpTestHarness) baseQuoteParams() OrderQuoteParams {
	return OrderQuoteParams{
		OrderReference:       "ORD-2026-0001",
		InvestorWallet:       h.investorAddr.Hex(),
		SecurityTokenAddress: strings.ToLower(h.secTokenAddr.Hex()),
		PayoutWalletAddress:  strings.ToLower(h.payoutAddr.Hex()),
		CurrencyCode:         "EUR",
		Quantity:             20,
		GrossAmount:          "2000.00",
		FeeAmount:            "40.00",
		DepositDeadlineUnix:  1_800_000_000,
	}
}

func TestBuildOrderPaymentQuoteSuccessAndCurrencyMapping(t *testing.T) {
	h := setupDvPTestHarness(t)
	ctx := context.Background()

	t.Run("EUR maps to EURC via ERC-5267 domain and builds verifiable EIP-712 quote", func(t *testing.T) {
		params := h.baseQuoteParams()
		resp, solQuote, sig, err := h.svc.BuildOrderPaymentQuote(ctx, params)
		if err != nil {
			t.Fatalf("BuildOrderPaymentQuote(EUR): %v", err)
		}

		if resp.OrderRef != params.OrderReference {
			t.Fatalf("OrderRef = %q, want %q", resp.OrderRef, params.OrderReference)
		}
		if resp.ChainId != 31337 {
			t.Fatalf("ChainId = %d, want 31337", resp.ChainId)
		}
		if resp.EscrowAddress != h.escrowAddr.Hex() {
			t.Fatalf("EscrowAddress = %q, want %q", resp.EscrowAddress, h.escrowAddr.Hex())
		}
		if resp.TotalAmount != "2040000000" {
			t.Fatalf("TotalAmount = %q, want 2040000000", resp.TotalAmount)
		}
		if resp.PaymentToken.Address != h.eurcAddr.Hex() || resp.PaymentToken.Symbol != "EURC" || resp.PaymentToken.Version != "1" || resp.PaymentToken.Decimals != 6 {
			t.Fatalf("unexpected PaymentToken metadata: %+v", resp.PaymentToken)
		}
		if resp.Quote.Payer != h.investorAddr.Hex() || resp.Quote.PayoutWallet != h.payoutAddr.Hex() {
			t.Fatalf("unexpected Quote wallet fields: %+v", resp.Quote)
		}
		if resp.Quote.SharesAmount != "20" || resp.Quote.GrossAmount != "2000000000" || resp.Quote.FeeAmount != "40000000" {
			t.Fatalf("unexpected Quote amount fields: %+v", resp.Quote)
		}

		wantOrderKeyHex, _ := utils.OrderKeyHex(params.OrderReference)
		if resp.Authorization.Nonce != wantOrderKeyHex || resp.Quote.OrderKey != wantOrderKeyHex {
			t.Fatalf("nonce/orderKey mismatch: auth=%q quote=%q want=%q", resp.Authorization.Nonce, resp.Quote.OrderKey, wantOrderKeyHex)
		}
		if resp.Authorization.From != h.investorAddr.Hex() || resp.Authorization.To != h.escrowAddr.Hex() || resp.Authorization.Value != "2040000000" {
			t.Fatalf("unexpected Authorization payload: %+v", resp.Authorization)
		}
		if resp.Authorization.ValidAfter != 0 || resp.Authorization.ValidBefore != params.DepositDeadlineUnix {
			t.Fatalf("unexpected Authorization window: %+v", resp.Authorization)
		}

		digest, err := utils.ComputeOrderQuoteDigest(big.NewInt(31337), h.escrowAddr, solQuote)
		if err != nil {
			t.Fatalf("ComputeOrderQuoteDigest: %v", err)
		}
		recSig := append([]byte(nil), sig...)
		recSig[64] -= 27
		pub, err := crypto.SigToPub(digest[:], recSig)
		if err != nil {
			t.Fatalf("SigToPub: %v", err)
		}
		if crypto.PubkeyToAddress(*pub) != h.operatorAddr {
			t.Fatalf("quote signer = %s, want %s", crypto.PubkeyToAddress(*pub).Hex(), h.operatorAddr.Hex())
		}
	})

	t.Run("USD maps to USDC via version() fallback and scales 18-decimal security tokens", func(t *testing.T) {
		h.tokensByAd[h.secTokenAddr.Hex()] = &server.TokenInfos{
			Address:   h.secTokenAddr.Hex(),
			Symbol:    "TVB18",
			TokenName: "Tooken Villa Belair #18",
			NbDecimal: 18,
		}
		params := h.baseQuoteParams()
		params.CurrencyCode = " usd "
		params.Quantity = 3

		resp, solQuote, _, err := h.svc.BuildOrderPaymentQuote(ctx, params)
		if err != nil {
			t.Fatalf("BuildOrderPaymentQuote(USD): %v", err)
		}
		if resp.PaymentToken.Address != h.usdcAddr.Hex() || resp.PaymentToken.Symbol != "USDC" || resp.PaymentToken.Version != "2" {
			t.Fatalf("unexpected USDC metadata: %+v", resp.PaymentToken)
		}
		wantShares := "3000000000000000000"
		if resp.Quote.SharesAmount != wantShares || solQuote.SharesAmount.String() != wantShares {
			t.Fatalf("SharesAmount = %q, want %q", resp.Quote.SharesAmount, wantShares)
		}
	})

	t.Run("defaults EIP-712 token version to 2 when neither eip712Domain nor version exists", func(t *testing.T) {
		h.node.mu.Lock()
		meta := h.node.tokens[h.usdcAddr]
		meta.failDomain = true
		meta.failVersion = true
		h.node.tokens[h.usdcAddr] = meta
		h.node.mu.Unlock()

		params := h.baseQuoteParams()
		params.CurrencyCode = "USD"
		resp, _, _, err := h.svc.BuildOrderPaymentQuote(ctx, params)
		if err != nil {
			t.Fatalf("BuildOrderPaymentQuote fallback version: %v", err)
		}
		if resp.PaymentToken.Version != "2" {
			t.Fatalf("Version = %q, want 2", resp.PaymentToken.Version)
		}
	})
}

func TestBuildOrderPaymentQuoteValidationAndErrors(t *testing.T) {
	h := setupDvPTestHarness(t)
	ctx := context.Background()

	cases := []struct {
		name    string
		mutate  func(*OrderQuoteParams)
		wantErr error
	}{
		{
			name:   "empty order reference",
			mutate: func(p *OrderQuoteParams) { p.OrderReference = "   " },
		},
		{
			name:   "non-EIP55 lowercase investor wallet rejected",
			mutate: func(p *OrderQuoteParams) { p.InvestorWallet = strings.ToLower(p.InvestorWallet) },
		},
		{
			name:   "zero investor wallet rejected",
			mutate: func(p *OrderQuoteParams) { p.InvestorWallet = (common.Address{}).Hex() },
		},
		{
			name:   "invalid security token address",
			mutate: func(p *OrderQuoteParams) { p.SecurityTokenAddress = "not-an-address" },
		},
		{
			name:   "zero payout wallet rejected",
			mutate: func(p *OrderQuoteParams) { p.PayoutWalletAddress = (common.Address{}).Hex() },
		},
		{
			name:    "unsupported currency",
			mutate:  func(p *OrderQuoteParams) { p.CurrencyCode = "GBP" },
			wantErr: ErrUnsupportedOrderCurrency,
		},
		{
			name:   "non-positive quantity",
			mutate: func(p *OrderQuoteParams) { p.Quantity = 0 },
		},
		{
			name:    "over-precision gross amount",
			mutate:  func(p *OrderQuoteParams) { p.GrossAmount = "10.1234567" },
			wantErr: utils.ErrInvalidMonetaryAmount,
		},
		{
			name:    "negative fee amount",
			mutate:  func(p *OrderQuoteParams) { p.FeeAmount = "-0.01" },
			wantErr: utils.ErrInvalidMonetaryAmount,
		},
		{
			name:    "gross amount overflows uint128",
			mutate:  func(p *OrderQuoteParams) { p.GrossAmount = "400000000000000000000000000000000" },
			wantErr: utils.ErrInvalidMonetaryAmount,
		},
		{
			name:   "non-positive deposit deadline",
			mutate: func(p *OrderQuoteParams) { p.DepositDeadlineUnix = 0 },
		},
		{
			name:   "deposit deadline exceeds uint48",
			mutate: func(p *OrderQuoteParams) { p.DepositDeadlineUnix = (1 << 48) },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := h.baseQuoteParams()
			tc.mutate(&p)
			_, _, _, err := h.svc.BuildOrderPaymentQuote(ctx, p)
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want errors.Is(_, %v)", err, tc.wantErr)
			}
		})
	}

	t.Run("missing DVP_ESCROW role returns ErrDvPEscrowNotConfigured", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		delete(h2.roles, globals.DvPEscrowName)
		_, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams())
		if !errors.Is(err, ErrDvPEscrowNotConfigured) {
			t.Fatalf("err = %v, want ErrDvPEscrowNotConfigured", err)
		}
	})

	t.Run("missing stablecoin role returns ErrDvPEscrowNotConfigured", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		delete(h2.roles, globals.StablecoinEURCName)
		_, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams())
		if !errors.Is(err, ErrDvPEscrowNotConfigured) {
			t.Fatalf("err = %v, want ErrDvPEscrowNotConfigured", err)
		}
	})

	t.Run("zero address in contract role returns ErrDvPEscrowNotConfigured", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		h2.roles[globals.DvPEscrowName] = (common.Address{}).Hex()
		_, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams())
		if !errors.Is(err, ErrDvPEscrowNotConfigured) {
			t.Fatalf("err = %v, want ErrDvPEscrowNotConfigured", err)
		}
	})

	t.Run("missing security token row fails cleanly", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		delete(h2.tokensByAd, h2.secTokenAddr.Hex())
		if _, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams()); err == nil {
			t.Fatal("expected error for unknown security token")
		}
	})

	t.Run("nil EthClient fails cleanly", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		globals.EthClient = nil
		if _, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams()); err == nil {
			t.Fatal("expected error when EthClient is nil")
		}
	})

	t.Run("chainID RPC error surfaces cleanly", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		h2.node.failChainID = true
		if _, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams()); err == nil {
			t.Fatal("expected error when ChainID fails")
		}
	})

	t.Run("payment token metadata read failure surfaces cleanly", func(t *testing.T) {
		for _, field := range []string{"name", "symbol", "decimals"} {
			h2 := setupDvPTestHarness(t)
			meta := h2.node.tokens[h2.eurcAddr]
			switch field {
			case "name":
				meta.failName = true
			case "symbol":
				meta.failSymbol = true
			case "decimals":
				meta.failDecimals = true
			}
			h2.node.tokens[h2.eurcAddr] = meta
			if _, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams()); err == nil {
				t.Fatalf("expected error when token %s call fails", field)
			}
		}
	})

	t.Run("database role error, corrupt role address, and nil token row surface cleanly", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		h2.roleErr = errors.New("postgres unavailable")
		if _, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams()); err == nil {
			t.Fatal("expected role db error")
		}

		h3 := setupDvPTestHarness(t)
		h3.roles[globals.DvPEscrowName] = "not-a-hex-address"
		if _, _, _, err := h3.svc.BuildOrderPaymentQuote(ctx, h3.baseQuoteParams()); !errors.Is(err, ErrDvPEscrowNotConfigured) {
			t.Fatalf("err = %v, want ErrDvPEscrowNotConfigured", err)
		}

		h4 := setupDvPTestHarness(t)
		h4.tokensByAd[h4.secTokenAddr.Hex()] = nil
		if _, _, _, err := h4.svc.BuildOrderPaymentQuote(ctx, h4.baseQuoteParams()); err == nil {
			t.Fatal("expected nil token record error")
		}
	})

	t.Run("missing PRIVATE_KEY fails quote signing", func(t *testing.T) {
		h2 := setupDvPTestHarness(t)
		t.Setenv("PRIVATE_KEY", "")
		if _, _, _, err := h2.svc.BuildOrderPaymentQuote(ctx, h2.baseQuoteParams()); err == nil {
			t.Fatal("expected error when PRIVATE_KEY is empty")
		}
	})
}

func dvpSignInvestorReceiveAuth(t *testing.T, h *dvpTestHarness, params OrderQuoteParams, validAfter, validBefore int64) server.SubmitIssuanceOrderAuthorizationRequest {
	t.Helper()

	orderKey, err := utils.OrderKeyFromReference(params.OrderReference)
	if err != nil {
		t.Fatal(err)
	}
	orderKeyHex, _ := utils.OrderKeyHex(params.OrderReference)

	digest, err := utils.ComputeReceiveWithAuthorizationDigest(
		big.NewInt(31337),
		h.eurcAddr,
		"EURC",
		"1",
		h.investorAddr,
		h.escrowAddr,
		big.NewInt(2_040_000_000),
		big.NewInt(validAfter),
		big.NewInt(validBefore),
		orderKey,
	)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := crypto.Sign(digest[:], h.investorKey)
	if err != nil {
		t.Fatal(err)
	}
	sig[64] += 27

	return server.SubmitIssuanceOrderAuthorizationRequest{
		ValidAfter:  validAfter,
		ValidBefore: validBefore,
		Nonce:       orderKeyHex,
		Signature:   "0x" + hex.EncodeToString(sig),
	}
}

func TestRelayDepositWithAuthorization(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects malformed authorization window or mismatched nonce", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		params := h.baseQuoteParams()
		validReq := dvpSignInvestorReceiveAuth(t, h, params, 0, params.DepositDeadlineUnix+60)

		badCases := []struct {
			name   string
			mutate func(*server.SubmitIssuanceOrderAuthorizationRequest)
		}{
			{
				name:   "wrong nonce",
				mutate: func(r *server.SubmitIssuanceOrderAuthorizationRequest) { r.Nonce = "0x" + strings.Repeat("ab", 32) },
			},
			{
				name:   "negative validAfter",
				mutate: func(r *server.SubmitIssuanceOrderAuthorizationRequest) { r.ValidAfter = -1 },
			},
			{
				name: "validBefore earlier than quote deposit deadline",
				mutate: func(r *server.SubmitIssuanceOrderAuthorizationRequest) {
					r.ValidBefore = params.DepositDeadlineUnix - 1
				},
			},
			{
				name: "validAfter not strictly before validBefore",
				mutate: func(r *server.SubmitIssuanceOrderAuthorizationRequest) {
					r.ValidAfter = params.DepositDeadlineUnix
					r.ValidBefore = params.DepositDeadlineUnix
				},
			},
		}

		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				reqCopy := validReq
				tc.mutate(&reqCopy)
				_, err := h.svc.RelayDepositWithAuthorization(ctx, params, reqCopy)
				if !errors.Is(err, ErrInvalidAuthorizationInput) {
					t.Fatalf("err = %v, want ErrInvalidAuthorizationInput", err)
				}
			})
		}
	})

	t.Run("rejects wrong signer or tampered signature off-chain before gas spend", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		params := h.baseQuoteParams()
		req := dvpSignInvestorReceiveAuth(t, h, params, 0, params.DepositDeadlineUnix+60)

		// Sign the digest with the operator key instead of the investor wallet.
		orderKey, _ := utils.OrderKeyFromReference(params.OrderReference)
		digest, _ := utils.ComputeReceiveWithAuthorizationDigest(
			big.NewInt(31337), h.eurcAddr, "EURC", "1",
			h.investorAddr, h.escrowAddr, big.NewInt(2_040_000_000),
			big.NewInt(req.ValidAfter), big.NewInt(req.ValidBefore), orderKey,
		)
		wrongSig, _ := crypto.Sign(digest[:], h.operatorKey)
		wrongSig[64] += 27
		req.Signature = "0x" + hex.EncodeToString(wrongSig)

		_, err := h.svc.RelayDepositWithAuthorization(ctx, params, req)
		if !errors.Is(err, ErrInvalidAuthorizationSignature) {
			t.Fatalf("err = %v, want ErrInvalidAuthorizationSignature", err)
		}
	})

	t.Run("returns ErrEscrowDepositAlreadyExists when deposit slot is occupied", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.node.depositState = 1
		params := h.baseQuoteParams()
		req := dvpSignInvestorReceiveAuth(t, h, params, 0, params.DepositDeadlineUnix+60)

		_, err := h.svc.RelayDepositWithAuthorization(ctx, params, req)
		if !errors.Is(err, ErrEscrowDepositAlreadyExists) {
			t.Fatalf("err = %v, want ErrEscrowDepositAlreadyExists", err)
		}
	})

	t.Run("wraps on-chain revert during deposit estimation with ErrEscrowDepositReverted", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		h.node.estimateErr = &dvpRPCErrorSpec{
			Code:    3,
			Message: "execution reverted: ERC20: transfer amount exceeds balance",
			Data:    "0x08c379a0",
		}
		params := h.baseQuoteParams()
		req := dvpSignInvestorReceiveAuth(t, h, params, 0, params.DepositDeadlineUnix+60)

		_, err := h.svc.RelayDepositWithAuthorization(ctx, params, req)
		if !errors.Is(err, ErrEscrowDepositReverted) {
			t.Fatalf("err = %v, want ErrEscrowDepositReverted", err)
		}
	})

	t.Run("relays valid EIP-3009 authorization, waits for receipt, and traces transaction", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		params := h.baseQuoteParams()
		req := dvpSignInvestorReceiveAuth(t, h, params, 0, params.DepositDeadlineUnix+60)
		// Accept uppercase 0X prefix on nonce as well, and tolerate best-effort trace insert warning.
		req.Nonce = strings.ToUpper(req.Nonce)

		txHash, err := h.svc.RelayDepositWithAuthorization(ctx, params, req)
		if err != nil {
			t.Fatalf("RelayDepositWithAuthorization: %v", err)
		}
		if !strings.HasPrefix(txHash, "0x") || len(txHash) != 66 {
			t.Fatalf("unexpected txHash %q", txHash)
		}
		if len(h.tracedTxs) != 1 || h.tracedTxs[0] != "DVP_DEPOSIT_WITH_AUTH" {
			t.Fatalf("tracedTxs = %v, want [DVP_DEPOSIT_WITH_AUTH]", h.tracedTxs)
		}

		// Best-effort trace insert failure must not fail a mined deposit.
		h.traceTxErr = errors.New("duplicate tx hash")
		if _, err := h.svc.RelayDepositWithAuthorization(ctx, params, req); err != nil {
			t.Fatalf("RelayDepositWithAuthorization with trace error: %v", err)
		}
	})

	t.Run("handles empty orderRef, empty signature, quote error, GetDeposit failure, transient RPC error, and mined status 0 revert", func(t *testing.T) {
		h := setupDvPTestHarness(t)
		params := h.baseQuoteParams()
		req := dvpSignInvestorReceiveAuth(t, h, params, 0, params.DepositDeadlineUnix+60)

		badRef := params
		badRef.OrderReference = ""
		if _, err := h.svc.RelayDepositWithAuthorization(ctx, badRef, req); !errors.Is(err, ErrInvalidAuthorizationInput) {
			t.Fatalf("empty orderRef err = %v, want ErrInvalidAuthorizationInput", err)
		}

		emptySig := req
		emptySig.Signature = "   "
		if _, err := h.svc.RelayDepositWithAuthorization(ctx, params, emptySig); !errors.Is(err, ErrInvalidAuthorizationInput) {
			t.Fatalf("empty signature err = %v, want ErrInvalidAuthorizationInput", err)
		}

		badCur := params
		badCur.CurrencyCode = "CHF"
		if _, err := h.svc.RelayDepositWithAuthorization(ctx, badCur, req); !errors.Is(err, ErrUnsupportedOrderCurrency) {
			t.Fatalf("bad currency err = %v, want ErrUnsupportedOrderCurrency", err)
		}

		h.node.failDeposit = true
		if _, err := h.svc.RelayDepositWithAuthorization(ctx, params, req); err == nil {
			t.Fatal("expected GetDeposit RPC error")
		}
		h.node.failDeposit = false

		h.node.estimateErr = &dvpRPCErrorSpec{Code: -32000, Message: "connection reset by peer"}
		_, transientErr := h.svc.RelayDepositWithAuthorization(ctx, params, req)
		if transientErr == nil || errors.Is(transientErr, ErrEscrowDepositReverted) {
			t.Fatalf("transient RPC error should not wrap ErrEscrowDepositReverted: %v", transientErr)
		}
		h.node.estimateErr = nil

		h.node.receiptStatus = types.ReceiptStatusFailed
		_, minedRevertErr := h.svc.RelayDepositWithAuthorization(ctx, params, req)
		if !errors.Is(minedRevertErr, ErrEscrowDepositReverted) {
			t.Fatalf("mined status=0 receipt err = %v, want ErrEscrowDepositReverted", minedRevertErr)
		}
	})
}
