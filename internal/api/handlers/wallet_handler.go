package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	blockchainService "github.com/TookenOrg/tooken-services/internal/blockchain/services"
	"github.com/TookenOrg/tooken-services/internal/middleware"
	usersService "github.com/TookenOrg/tooken-services/internal/users/services"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/gin-gonic/gin"
)

func (h *Handler) GetCurrentUserWallet(gCtx *gin.Context) {
	claims, ok := middleware.GetUserClaims(gCtx)
	if !ok {
		gCtx.JSON(http.StatusUnauthorized, server.APIResponse{Message: "Authentication required."})
		return
	}

	status, err := h.walletSvc.GetCurrentUserWallet(gCtx.Request.Context(), claims.UserID)
	if err != nil {
		respondWalletError(gCtx, err, "Unable to read wallet status.")
		return
	}

	gCtx.JSON(http.StatusOK, status)
}

func (h *Handler) CreateCurrentUserWalletChallenge(gCtx *gin.Context) {
	claims, ok := middleware.GetUserClaims(gCtx)
	if !ok {
		gCtx.JSON(http.StatusUnauthorized, server.APIResponse{Message: "Authentication required."})
		return
	}

	var req server.UserWalletChallengeRequest
	if err := decodeStrictJSONBody(gCtx, &req); err != nil {
		gCtx.JSON(http.StatusBadRequest, server.APIResponse{Message: err.Error()})
		return
	}

	challenge, err := h.walletSvc.CreateWalletChallenge(gCtx.Request.Context(), claims.UserID, req.WalletAddress)
	if err != nil {
		respondWalletError(gCtx, err, "Unable to issue wallet challenge.")
		return
	}

	gCtx.JSON(http.StatusOK, challenge)
}

func (h *Handler) LinkCurrentUserWallet(gCtx *gin.Context) {
	claims, ok := middleware.GetUserClaims(gCtx)
	if !ok {
		gCtx.JSON(http.StatusUnauthorized, server.APIResponse{Message: "Authentication required."})
		return
	}

	var req server.UserWalletLinkRequest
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

	status, err := h.walletSvc.LinkCurrentUserWallet(opCtx, claims.UserID, req)
	if err != nil {
		respondWalletError(gCtx, err, "Unable to link wallet.")
		return
	}

	gCtx.JSON(http.StatusOK, status)
}

func decodeStrictJSONBody(gCtx *gin.Context, dst any) error {
	if gCtx.Request == nil || gCtx.Request.Body == nil {
		return errors.New("request body is required")
	}
	decoder := json.NewDecoder(http.MaxBytesReader(gCtx.Writer, gCtx.Request.Body, 1024*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("expected one JSON object")
	}
	return nil
}

func respondWalletError(gCtx *gin.Context, err error, fallback string) {
	switch {
	case errors.Is(err, usersService.ErrUserNotFound),
		errors.Is(err, sql.ErrNoRows):
		gCtx.JSON(http.StatusNotFound, server.APIResponse{Message: "User not found."})
	case errors.Is(err, blockchainService.ErrInvalidWalletInput),
		errors.Is(err, blockchainService.ErrInvalidWalletSignature),
		errors.Is(err, blockchainService.ErrWalletChallengeNotFound),
		errors.Is(err, blockchainService.ErrWalletChallengeExpired),
		errors.Is(err, blockchainService.ErrWalletChallengeConsumed):
		gCtx.JSON(http.StatusBadRequest, server.APIResponse{Message: err.Error()})
	case errors.Is(err, blockchainService.ErrWalletAlreadyInUse),
		errors.Is(err, blockchainService.ErrWalletRotationBlockedByOrder),
		errors.Is(err, blockchainService.ErrWalletRotationInProgress):
		gCtx.JSON(http.StatusConflict, server.APIResponse{Message: err.Error()})
	case isChainUnavailableError(err):
		logger.LogError("%s: %v", fallback, err)
		gCtx.JSON(http.StatusServiceUnavailable, server.APIResponse{Message: "Blockchain service is temporarily unavailable."})
	default:
		logger.LogError("%s: %v", fallback, err)
		gCtx.JSON(http.StatusInternalServerError, server.APIResponse{Message: fallback})
	}
}

func isChainUnavailableError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "ethereum client is not initialized") ||
		strings.Contains(msg, "blockchain node is unavailable") ||
		strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "dial tcp") ||
		strings.Contains(msg, "eof")
}
