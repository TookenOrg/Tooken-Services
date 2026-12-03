package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	authUtils "github.com/TookenOrg/tooken-services/internal/auth/utils"
	blkGlobals "github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	blockchainService "github.com/TookenOrg/tooken-services/internal/blockchain/services"
	"github.com/TookenOrg/tooken-services/internal/middleware"
	ordersDB "github.com/TookenOrg/tooken-services/internal/orders/database"
	ordersService "github.com/TookenOrg/tooken-services/internal/orders/services"
	paymentsDB "github.com/TookenOrg/tooken-services/internal/payments/database"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/gin-gonic/gin"
)

func (h *Handler) GetIssuanceOrderPaymentQuote(gCtx *gin.Context, orderRef string) {
	if !middleware.RequireRole(gCtx, authUtils.RoleUser) {
		return
	}
	claims, _ := middleware.GetUserClaims(gCtx)

	ctx := gCtx.Request.Context()
	in, err := h.dvpOrders.ValidateOrderForOnChainPayment(ctx, orderRef, claims.UserID)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to generate payment quote.")
		return
	}

	walletStatus, err := h.walletSvc.GetCurrentUserWallet(ctx, claims.UserID)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to verify investor wallet.")
		return
	}
	if !walletStatus.CanPayOnchain {
		gCtx.JSON(http.StatusConflict, server.APIResponse{
			Message: "investor wallet is not verified in the on-chain identity registry",
		})
		return
	}

	quote, _, _, err := h.dvpRelayer.BuildOrderPaymentQuote(ctx, toOrderQuoteParams(in))
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to generate payment quote.")
		return
	}

	gCtx.JSON(http.StatusOK, server.IssuanceOrderPaymentQuoteResponse{
		Data:    quote,
		Message: "Payment quote generated",
	})
}

func (h *Handler) SubmitIssuanceOrderAuthorization(gCtx *gin.Context, orderRef string) {
	if !middleware.RequireRole(gCtx, authUtils.RoleUser) {
		return
	}
	claims, _ := middleware.GetUserClaims(gCtx)

	var req server.SubmitIssuanceOrderAuthorizationRequest
	if err := decodeStrictJSONBody(gCtx, &req); err != nil {
		gCtx.JSON(http.StatusBadRequest, server.APIResponse{Message: err.Error()})
		return
	}

	ctx := gCtx.Request.Context()
	in, err := h.dvpOrders.ValidateOrderForOnChainPayment(ctx, orderRef, claims.UserID)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to submit payment authorization.")
		return
	}

	if h.blockchainSvc != nil && blkGlobals.EthClient == nil {
		gCtx.JSON(http.StatusServiceUnavailable, server.APIResponse{
			Message: "Blockchain service is temporarily unavailable.",
		})
		return
	}

	walletStatus, err := h.walletSvc.GetCurrentUserWallet(ctx, claims.UserID)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to verify investor wallet.")
		return
	}
	if !walletStatus.CanPayOnchain {
		gCtx.JSON(http.StatusConflict, server.APIResponse{
			Message: "investor wallet is not verified in the on-chain identity registry",
		})
		return
	}

	releaseSlot, ok := h.acquireOperationSlot()
	if !ok {
		gCtx.JSON(http.StatusServiceUnavailable, server.APIResponse{
			Message: "Server is shutting down.",
		})
		return
	}
	defer releaseSlot()

	opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()

	txHash, err := h.dvpRelayer.RelayDepositWithAuthorization(opCtx, toOrderQuoteParams(in), req)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to relay payment authorization.")
		return
	}

	outcome, err := h.paymentCoord.ConfirmOnChainPayment(opCtx, in.AssetID, in.OrderReference, txHash)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Escrow deposit relayed, but order confirmation failed.")
		return
	}

	bgCtx := context.WithoutCancel(ctx)
	message := "Escrow deposit confirmed and settlement scheduled"
	switch outcome {
	case paymentsDB.OnChainPaymentConfirmed:
		h.startContinuation(func() {
			h.deliverySvc.Deliver(bgCtx, in.OrderReference)
		})
	case paymentsDB.OnChainPaymentRequiresRefund:
		message = "Escrow deposit arrived after reservation expiry; automatic refund scheduled"
		h.startContinuation(func() {
			h.escrowRefundSvc.RefundEscrowOrder(bgCtx, in.OrderReference, "PLATFORM")
		})
	case paymentsDB.OnChainPaymentConflictManual:
		message = "Order was already confirmed manually; automatic escrow refund scheduled"
		h.startContinuation(func() {
			h.escrowRefundSvc.RefundSurplusEscrowDeposit(bgCtx, in.OrderReference)
		})
	}

	updatedOrder, err := h.dvpOrders.FetchIssuanceOrder(opCtx, in.OrderReference, false, claims.UserID)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to read updated order after payment.")
		return
	}

	gCtx.JSON(http.StatusOK, server.SubmitIssuanceOrderAuthorizationResponse{
		Data: server.SubmitIssuanceOrderAuthorizationData{
			Order:  updatedOrder,
			TxHash: txHash,
		},
		Message: message,
	})
}

func (h *Handler) CancelIssuanceOrder(gCtx *gin.Context, orderRef string) {
	if !middleware.RequireRole(gCtx, authUtils.RoleUser, authUtils.RoleAdmin) {
		return
	}
	claims, _ := middleware.GetUserClaims(gCtx)

	isAdmin := claims.Role == authUtils.RoleAdmin
	order, err := h.dvpOrders.CancelIssuanceOrder(gCtx.Request.Context(), orderRef, claims.UserID, isAdmin)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to cancel issuance order.")
		return
	}

	gCtx.JSON(http.StatusOK, server.CreateIssuanceOrderResponse{
		Data:    &order,
		Message: "Order cancelled",
	})
}

func (h *Handler) RetryIssuanceOrderDelivery(gCtx *gin.Context, orderRef string) {
	if !middleware.RequireRole(gCtx, authUtils.RoleAdmin) {
		return
	}
	claims, _ := middleware.GetUserClaims(gCtx)

	releaseSlot, ok := h.acquireOperationSlot()
	if !ok {
		gCtx.JSON(http.StatusServiceUnavailable, server.APIResponse{
			Message: "Server is shutting down.",
		})
		return
	}
	defer releaseSlot()

	ctx := gCtx.Request.Context()
	opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()

	res, err := h.dvpOrders.PrepareRetryDelivery(opCtx, orderRef, claims.UserID)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to retry order delivery.")
		return
	}

	if res.NeedsDeliver {
		bgCtx := context.WithoutCancel(ctx)
		h.startContinuation(func() {
			h.deliverySvc.Deliver(bgCtx, orderRef)
		})
	} else if res.CheckFunded && h.escrowRefundSvc != nil {
		h.escrowRefundSvc.CheckAndMarkFunded(opCtx, res.AssetID, res.TokenAddress, res.TotalShares)
	}

	message := "Order delivery already completed"
	if res.NeedsDeliver {
		message = "Order delivery retry scheduled"
	}
	gCtx.JSON(http.StatusOK, server.CreateIssuanceOrderResponse{
		Data:    &res.Order,
		Message: message,
	})
}

func (h *Handler) RefundIssuanceOrder(gCtx *gin.Context, orderRef string) {
	if !middleware.RequireRole(gCtx, authUtils.RoleAdmin) {
		return
	}
	claims, _ := middleware.GetUserClaims(gCtx)

	var req server.RefundIssuanceOrderRequest
	if err := decodeStrictJSONBody(gCtx, &req); err != nil {
		gCtx.JSON(http.StatusBadRequest, server.APIResponse{Message: err.Error()})
		return
	}

	releaseSlot, ok := h.acquireOperationSlot()
	if !ok {
		gCtx.JSON(http.StatusServiceUnavailable, server.APIResponse{
			Message: "Server is shutting down.",
		})
		return
	}
	defer releaseSlot()

	opCtx, cancel := context.WithTimeout(context.WithoutCancel(gCtx.Request.Context()), 2*time.Minute)
	defer cancel()

	order, err := h.dvpOrders.RefundIssuanceOrder(opCtx, orderRef, string(req.Reason), claims.UserID)
	if err != nil {
		respondDvPOrderError(gCtx, err, "Unable to refund issuance order.")
		return
	}

	gCtx.JSON(http.StatusOK, server.CreateIssuanceOrderResponse{
		Data:    &order,
		Message: "Order refunded",
	})
}

func toOrderQuoteParams(in ordersDB.OrderQuoteInputsDTO) blockchainService.OrderQuoteParams {
	return blockchainService.OrderQuoteParams{
		OrderReference:       in.OrderReference,
		InvestorWallet:       in.InvestorWallet.String,
		SecurityTokenAddress: in.SecurityTokenAddress.String,
		PayoutWalletAddress:  in.PayoutWalletAddress.String,
		CurrencyCode:         in.CurrencyCode,
		Quantity:             in.Quantity,
		GrossAmount:          in.GrossAmount,
		FeeAmount:            in.FeeAmount,
		DepositDeadlineUnix:  in.ReservationExpiresAt.Unix(),
	}
}

func respondDvPOrderError(gCtx *gin.Context, err error, fallback string) {
	switch {
	case errors.Is(err, ordersService.ErrInvalidRefundReason),
		errors.Is(err, blockchainService.ErrInvalidAuthorizationInput),
		errors.Is(err, blockchainService.ErrInvalidAuthorizationSignature):
		gCtx.JSON(http.StatusBadRequest, server.APIResponse{Message: err.Error()})
	case errors.Is(err, ordersService.ErrOrderForbidden),
		errors.Is(err, ordersService.ErrInvestorNotEligible):
		gCtx.JSON(http.StatusForbidden, server.APIResponse{Message: err.Error()})
	case errors.Is(err, ordersService.ErrOrderNotFound),
		errors.Is(err, ordersService.ErrRealEstateNotFound):
		gCtx.JSON(http.StatusNotFound, server.APIResponse{Message: err.Error()})
	case errors.Is(err, ordersService.ErrOrderNotAwaitingPayment),
		errors.Is(err, ordersService.ErrInvestorWalletNotLinked),
		errors.Is(err, ordersService.ErrOrderMissingEscrowConfig),
		errors.Is(err, ordersService.ErrOrderCannotCancel),
		errors.Is(err, ordersService.ErrOrderCannotRetryDelivery),
		errors.Is(err, ordersService.ErrOrderCannotRefund),
		errors.Is(err, blockchainService.ErrUnsupportedOrderCurrency),
		errors.Is(err, blockchainService.ErrEscrowDepositAlreadyExists),
		errors.Is(err, blockchainService.ErrEscrowDepositReverted):
		gCtx.JSON(http.StatusConflict, server.APIResponse{Message: err.Error()})
	case errors.Is(err, ordersService.ErrChainUnavailable),
		errors.Is(err, blockchainService.ErrDvPEscrowNotConfigured),
		isChainUnavailableError(err):
		logger.LogError("%s: %v", fallback, err)
		gCtx.JSON(http.StatusServiceUnavailable, server.APIResponse{
			Message: "Blockchain service is temporarily unavailable.",
		})
	default:
		respondIssuanceOrderError(gCtx, err, fallback)
	}
}
