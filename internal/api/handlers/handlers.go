package handlers

import (
	"context"
	"os"
	"sync"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	assetsService "github.com/TookenOrg/tooken-services/internal/assets_managements/services"
	authService "github.com/TookenOrg/tooken-services/internal/auth/services"
	blockchainService "github.com/TookenOrg/tooken-services/internal/blockchain/services"
	deliveryService "github.com/TookenOrg/tooken-services/internal/delivery/services"
	ordersService "github.com/TookenOrg/tooken-services/internal/orders/services"
	paymentsService "github.com/TookenOrg/tooken-services/internal/payments/services"
	usersService "github.com/TookenOrg/tooken-services/internal/users/services"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/gin-gonic/gin"
)

// orderDeliverer is the delivery seen from the handler: one call, no answer.
// Declaring it here rather than taking the concrete service lets a test put a
// no-op in its place, so the handler suite can check the HTTP contract without
// a chain running behind it.
type orderDeliverer interface {
	Deliver(ctx context.Context, orderRef string)
}

type trexInitializer interface {
	DeployAllImplementations(ctx context.Context) ([]server.ContractDetails, error)
	DeployIdentityFactory(ctx context.Context) (server.ContractDetails, error)
	ConfigureAuthority(ctx context.Context) (server.TxHashName, error)
	DeployAndInitTrexFactory(ctx context.Context) error
	DeployTrexSuite(ctx context.Context) ([]server.ContractDetails, error)
	DeployDvPEscrow(ctx context.Context, req server.DeployDvPEscrowRequest) (server.ContractDetails, error)
}

var _ server.ServerInterface = (*Handler)(nil)

type Handler struct {
	blockchainSvc   *blockchainService.Service
	trexInitSvc     trexInitializer
	trexInitEnabled bool
	paymentsSvc     *paymentsService.Service
	paymentCoord    dvpPaymentCoordinator
	authSvc         *authService.Service
	userSvc         *usersService.Service
	realEstateSvc   *assetsService.Service
	orderSvc        *ordersService.Service
	dvpOrders       dvpOrderManager
	deliverySvc     orderDeliverer
	escrowRefundSvc escrowRefunder
	walletSvc       walletLinker
	dvpRelayer      dvpPaymentRelayer
	dvpWatcher      *blockchainService.DvPWatcher

	// background counts the jobs a request started and left running after
	// its answer: deployments, burns, deliveries. Start them with
	// startBackground, never with a bare go statement, or neither
	// WaitBackground nor CloseAndWait can see them.
	background sync.WaitGroup

	// workers tracks long-lived background loops (DvP event watcher and order
	// expiration sweeper) so WaitBackground stays scoped to request jobs while
	// CloseAndWait stops daemons cleanly before draining deliveries.
	workerMu       sync.Mutex
	workerCancel   context.CancelFunc
	workersStarted bool
	workers        sync.WaitGroup

	// closed is set by CloseAndWait, under closing: from then on no job
	// starts, which is what makes waiting for the running ones safe.
	closing sync.Mutex
	closed  bool
}

// startBackground runs job in the background and tracks it.
//
// Once CloseAndWait was called the job is dropped instead, and logged under
// what. The request asking for it gets no answer anyway: the server closes
// the connections before it closes the handler.
func (h *Handler) startBackground(what string, job func()) {
	h.closing.Lock()
	defer h.closing.Unlock()

	if h.closed {
		_ = logger.LogError("❌ Not started, the server is shutting down: %s", what)
		return
	}
	h.background.Go(job)
}

// acquireOperationSlot registers a synchronous on-chain HTTP mutation on the
// handler drain WaitGroup so graceful shutdown waits for in-flight chain and
// database work even if the 15-second HTTP request timeout closes the socket.
// When shutdown has already started, ok is false and the handler must reject
// the request with 503 Service Unavailable.
func (h *Handler) acquireOperationSlot() (release func(), ok bool) {
	h.closing.Lock()
	defer h.closing.Unlock()

	if h.closed {
		return nil, false
	}
	h.background.Add(1)
	var once sync.Once
	return func() {
		once.Do(h.background.Done)
	}, true
}

// startContinuation schedules follow-up work (such as post-deposit settlement
// or automatic refund) from inside a handler that already holds an active
// operation slot, so an already-committed deposit is never dropped if shutdown
// began while the synchronous request was running.
func (h *Handler) startContinuation(job func()) {
	h.background.Go(job)
}

// WaitBackground blocks until every job started in the background by a
// request has returned.
//
// Those jobs outlive the request on purpose, and keep writing to the database
// and to the chain after the answer was sent. Whoever tears the process down
// has to wait for them first: a test before it drops its database, a server
// before it exits.
//
// It only waits for the jobs already started. The requests that start them
// must have returned, or stopped arriving, before it is called: a job started
// while it waits on an empty set may be missed, which is why a server has to
// stop accepting requests first.
func (h *Handler) WaitBackground() {
	h.background.Wait()
}

// CloseAndWait stops the handler from starting background jobs, then blocks
// until the running ones have returned. It is the last step of a shutdown,
// once the server no longer serves requests.
//
// Unlike WaitBackground it is safe while requests are still running, as when
// the server gave up waiting for them: a job they try to start is refused
// rather than missed by the wait. It is meant to be called once; the handler
// starts no job afterwards.
func (h *Handler) CloseAndWait() {
	h.StopWorkers()

	h.closing.Lock()
	h.closed = true
	h.closing.Unlock()

	h.background.Wait()
}

func NewHandler() *Handler {

	// Share the same blockchain service instance across all dependent services.
	blockchainSvc := blockchainService.NewService()
	trexInitSetting := os.Getenv("TREX_INIT_ENABLED")
	switch trexInitSetting {
	case "true":
		logger.LogWarn("⚠️ TREX_INIT_ENABLED is enabled; initialization routes can send transactions")
	case "", "false":
		logger.LogInfo("🔒 TREX_INIT_ENABLED is disabled; initialization routes are blocked")
	default:
		logger.LogWarn("⚠️ Invalid TREX_INIT_ENABLED value; initialization routes are disabled")
	}

	realEstateSvc := assetsService.NewService(blockchainSvc)
	paymentsSvc := paymentsService.NewService()
	orderSvc := ordersService.NewService().WithChainLifecycle(blockchainSvc)
	delSvc := deliveryService.NewService(blockchainSvc).WithEscrowSettler(blockchainSvc)

	h := &Handler{
		blockchainSvc:   blockchainSvc,
		trexInitSvc:     blockchainSvc,
		trexInitEnabled: trexInitSetting == "true",
		paymentsSvc:     paymentsSvc,
		paymentCoord:    paymentsSvc,
		authSvc:         authService.NewService(),
		realEstateSvc:   realEstateSvc,
		orderSvc:        orderSvc,
		dvpOrders:       orderSvc,
		userSvc:         usersService.NewServiceWithDependencies(blockchainSvc, realEstateSvc),
		deliverySvc:     delSvc,
		escrowRefundSvc: delSvc,
		walletSvc:       blockchainSvc,
		dvpRelayer:      blockchainSvc,
	}
	h.dvpWatcher = blockchainService.NewDvPWatcher(h)
	return h
}

func (h *Handler) GetHealth(gCtx *gin.Context) {
	gCtx.JSON(200, gin.H{"status": "ok", "version": "v1.0.0"})
}
