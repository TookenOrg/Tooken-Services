package services

import (
	"context"
	"time"

	assetsDb "github.com/TookenOrg/tooken-services/internal/assets_managements/database"
	"github.com/TookenOrg/tooken-services/internal/delivery/database"
)

// TokenMinter is what delivery needs from the blockchain module.
type TokenMinter interface {
	// SendMintShares signs the mint, calls record with its hash, and sends it
	// only if record returned nil. sent=false means nothing reached the network.
	SendMintShares(ctx context.Context, tokenAddress, wallet string, shares int,
		record func(txHash string) error) (txHash string, sent bool, err error)

	// MintReceipt waits for the mint. succeeded needs status 1 and a
	// Transfer(0x0 → wallet, amount) in the logs. found=false means still not
	// mined — undecided, not failed.
	MintReceipt(ctx context.Context, txHash, wallet string, shares int) (
		found bool, succeeded bool, err error)

	// CompareTotalSupply reads totalSupply() of the token at the latest block
	// and compares it to shares whole shares in base units. It returns -1, 0 or
	// +1 like big.Int.Cmp, all in integers.
	CompareTotalSupply(ctx context.Context, tokenAddress string, shares int64) (int, error)
}

// RawTokenMinter extends TokenMinter with raw signed transaction persistence and
// token-contract-scoped receipt validation for non-idempotent share mints.
type RawTokenMinter interface {
	SendMintSharesWithRawTx(ctx context.Context, tokenAddress, wallet string, shares int,
		record func(txHash string, nonce uint64, rawTx []byte) error) (txHash string, sent bool, err error)
	MintTokenReceipt(ctx context.Context, txHash, tokenAddress, wallet string, shares int) (
		found bool, succeeded bool, err error)
}

// EscrowSettler is what delivery needs from the blockchain module to settle or
// refund orders paid through TookenDvPEscrow.
type EscrowSettler interface {
	SendSettleOrder(ctx context.Context, orderRef string,
		record func(txHash string) error) (txHash string, sent bool, definitiveRevert bool, err error)
	SettleReceipt(ctx context.Context, txHash, orderRef, tokenAddress, wallet string, shares int) (
		found bool, succeeded bool, err error)
	DiagnoseFailedSettle(ctx context.Context, orderRef string) (definitiveRevert bool, reason string)
	SendRefundOrder(ctx context.Context, orderRef string,
		record func(txHash string) error) (txHash string, sent bool, err error)
	RefundReceipt(ctx context.Context, txHash, orderRef, wallet string) (
		found bool, succeeded bool, err error)
}

// EscrowDepositInspector optionally exposes confirmation-gated deposit status
// and mempool checks so stale or interrupted surplus/automatic refunds can
// reconcile before signing a replacement transaction.
type EscrowDepositInspector interface {
	IsTransactionKnown(ctx context.Context, txHash string) (bool, error)
	InspectConfirmedEscrowDeposit(ctx context.Context, orderRef string) (
		confirmedStatus, latestStatus uint8, exists bool, eventTxHash string, eventLogIndex *int, err error)
}

// The database work Deliver relies on, as function types.
type (
	startDeliveryFn            func(ctx context.Context, orderRef string) (database.DeliveryTargetDTO, error)
	recordTxHashFn             func(ctx context.Context, orderID int64, txHash string) error
	recordTxWithRawFn          func(ctx context.Context, orderID int64, txHash string, nonce uint64, rawTx []byte) error
	failDeliveryFn             func(ctx context.Context, orderRef, reason string, txHash *string, reachedNetwork bool) error
	completeDeliveryFn         func(ctx context.Context, orderRef, txHash string) error
	markFundedFn               func(ctx context.Context, realEstateID int) error
	markFundedAfterFn          func(ctx context.Context, realEstateID int, supplyCheckedAt time.Time) error
	readDatabaseClockFn        func(ctx context.Context) (time.Time, error)
	startEscrowRefundFn        func(ctx context.Context, orderRef, refundReason string) (int64, error)
	recordRefundHashFn         func(ctx context.Context, orderID int64, txHash string) error
	clearRefundHashFn          func(ctx context.Context, orderID int64, expectedHash string) error
	clearFailedRefundHashFn    func(ctx context.Context, orderID int64, expectedHash, reason string) error
	completeRefundFn           func(ctx context.Context, orderRef, txHash string) error
	listAllSurplusRefundsFn    func(ctx context.Context, limit int) ([]database.SurplusEscrowRefundDTO, error)
	listOrderSurplusRefundsFn  func(ctx context.Context, orderRef string) ([]database.SurplusEscrowRefundDTO, error)
	claimSurplusRefundHashFn   func(ctx context.Context, surplusID int64, txHash string) error
	clearSurplusRefundHashFn   func(ctx context.Context, surplusID int64, expectedHash string) error
	completeSurplusRefundRowFn func(ctx context.Context, orderRef, txHash string) error
)

type Service struct {
	minter  TokenMinter
	settler EscrowSettler

	// Held as fields rather than called directly, so the orchestration — where
	// the no-double-mint rule lives — can be tested without a database.
	startDelivery           startDeliveryFn
	recordTxHash            recordTxHashFn
	recordTxWithRaw         recordTxWithRawFn
	failDelivery            failDeliveryFn
	completeDelivery        completeDeliveryFn
	markFunded              markFundedFn
	markFundedAfter         markFundedAfterFn
	readDatabaseClock       readDatabaseClockFn
	startEscrowRefund       startEscrowRefundFn
	recordRefundHash        recordRefundHashFn
	clearRefundHash         clearRefundHashFn
	clearFailedRefundHash   clearFailedRefundHashFn
	completeRefund          completeRefundFn
	listAllSurplusRefunds   listAllSurplusRefundsFn
	listOrderSurplusRefunds listOrderSurplusRefundsFn
	claimSurplusRefundHash  claimSurplusRefundHashFn
	clearSurplusRefundHash  clearSurplusRefundHashFn
	completeSurplusRefund   completeSurplusRefundRowFn
}

func NewService(minter TokenMinter) *Service {
	return &Service{
		minter:                  minter,
		startDelivery:           database.StartDelivery,
		recordTxHash:            database.RecordDeliveryTxHash,
		recordTxWithRaw:         database.RecordDeliveryTxWithRaw,
		failDelivery:            database.FailDelivery,
		completeDelivery:        database.CompleteDelivery,
		markFundedAfter:         assetsDb.MarkRealEstateFundedAfter,
		readDatabaseClock:       assetsDb.ReadDatabaseClock,
		startEscrowRefund:       database.StartAutomaticEscrowRefund,
		recordRefundHash:        database.RecordRefundTxHash,
		clearRefundHash:         database.ClearUnsentRefundTxHash,
		clearFailedRefundHash:   database.ClearFailedRefundTxHash,
		completeRefund:          database.CompleteAutomaticEscrowRefund,
		listAllSurplusRefunds:   database.ListPendingSurplusEscrowRefunds,
		listOrderSurplusRefunds: database.ListPendingSurplusEscrowRefundsForOrder,
		claimSurplusRefundHash:  database.ClaimSurplusRefundTxHash,
		clearSurplusRefundHash:  database.ClearSurplusRefundTxHash,
		completeSurplusRefund:   database.CompleteSurplusEscrowRefund,
	}
}

// WithEscrowSettler wires the TookenDvPEscrow settlement and refund driver for ONCHAIN orders.
func (s *Service) WithEscrowSettler(settler EscrowSettler) *Service {
	s.settler = settler
	return s
}
