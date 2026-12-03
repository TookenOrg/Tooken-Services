package handlers

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	authUtils "github.com/TookenOrg/tooken-services/internal/auth/utils"
	"github.com/TookenOrg/tooken-services/internal/middleware"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/gin-gonic/gin"
)

func (h *Handler) ConfirmIssuanceOrderPayment(gCtx *gin.Context, orderRef string) {

	if !middleware.RequireRole(gCtx, authUtils.RoleAdmin) {
		return
	}

	claims, exists := middleware.GetUserClaims(gCtx)
	if !exists {
		gCtx.JSON(http.StatusUnauthorized, server.APIResponse{Message: "JWT not valid"})
		return
	}
	userID := claims.UserID

	if h.blockchainSvc != nil && strings.TrimSpace(orderRef) != "" {
		_, hasDeposit, depErr := h.blockchainSvc.HasEscrowDeposit(gCtx.Request.Context(), orderRef)
		if depErr != nil {
			logger.LogError("Failed to verify on-chain escrow deposit before manual payment confirmation for %s: %v", orderRef, depErr)
			gCtx.JSON(http.StatusServiceUnavailable, server.APIResponse{
				Message: "Blockchain service is temporarily unavailable.",
			})
			return
		}
		if hasDeposit {
			gCtx.JSON(http.StatusConflict, server.APIResponse{
				Message: "an on-chain escrow deposit already exists for this order; manual payment confirmation is blocked",
			})
			return
		}
	}

	logger.LogInfo("🚀 Starting the confirmation of issuance order payment for orderRef: %s", orderRef)

	opCtx, cancel := context.WithTimeout(context.WithoutCancel(gCtx.Request.Context()), 30*time.Second)
	defer cancel()

	order, err := h.paymentsSvc.ConfirmIssuanceOrderPayment(opCtx, orderRef, userID)
	if err != nil {
		respondIssuanceOrderError(gCtx, err, "Failed to confirm issuance order payment")
		return
	}
	logger.LogInfo("✅ Successfully confirmed issuance order payment for orderRef: %s", orderRef)

	logger.LogInfo("Starting async delivery for orderRef %s ....", orderRef)
	deliveryCtx := context.WithoutCancel(gCtx.Request.Context())
	h.startBackground("delivery of the paid order "+orderRef, func() { h.deliverySvc.Deliver(deliveryCtx, orderRef) })

	gCtx.JSON(http.StatusOK, server.CreateIssuanceOrderResponse{
		Data:    &order,
		Message: "Successfully confirmed issuance order payment for orderRef: " + orderRef,
	})
}
