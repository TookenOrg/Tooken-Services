package services

import "context"

// ChainLifecycle exposes the on-chain escrow and ERC-3643 inspection, refund,
// and burn primitives needed by primary-issuance order lifecycle operations
// without coupling internal/orders to internal/blockchain.
type ChainLifecycle interface {
	HasEscrowDeposit(ctx context.Context, orderRef string) (status uint8, exists bool, err error)
	InspectConfirmedEscrowDeposit(ctx context.Context, orderRef string) (confirmedStatus, latestStatus uint8, exists bool, eventTxHash string, eventLogIndex *int, err error)
	IsTransactionKnown(ctx context.Context, txHash string) (known bool, err error)
	ReconcileNonIdempotentTx(ctx context.Context, txHash string, txNonce *uint64, rawTx []byte) (excluded bool, err error)
	MintReceipt(ctx context.Context, txHash, wallet string, shares int) (found, succeeded bool, err error)
	MintTokenReceipt(ctx context.Context, txHash, tokenAddress, wallet string, shares int) (found, succeeded bool, err error)
	SettleReceipt(ctx context.Context, txHash, orderRef, tokenAddress, wallet string, shares int) (found, succeeded bool, err error)
	SendRefundOrder(ctx context.Context, orderRef string, record func(txHash string) error) (txHash string, sent bool, err error)
	RefundReceipt(ctx context.Context, txHash, orderRef, wallet string) (found, succeeded bool, err error)
	SendBurnShares(ctx context.Context, tokenAddress, wallet string, shares int, record func(txHash string) error) (txHash string, sent bool, err error)
	SendBurnSharesWithRawTx(ctx context.Context, tokenAddress, wallet string, shares int, record func(txHash string, nonce uint64, rawTx []byte) error) (txHash string, sent bool, err error)
	BurnReceipt(ctx context.Context, txHash, tokenAddress, wallet string, shares int) (found, succeeded bool, err error)
}

type Service struct {
	chain ChainLifecycle
}

func NewService() *Service {
	return &Service{}
}

// WithChainLifecycle attaches the blockchain lifecycle adapter for escrow
// deposit checks, delivery receipt inspection, escrow refunds, and share burns.
func (s *Service) WithChainLifecycle(chain ChainLifecycle) *Service {
	s.chain = chain
	return s
}
