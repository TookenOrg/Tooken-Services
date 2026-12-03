package services

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/TookenOrg/tooken-services/internal/api/server"
	contracts "github.com/TookenOrg/tooken-services/internal/blockchain/contracts/bindings"
	"github.com/TookenOrg/tooken-services/internal/blockchain/database"
	"github.com/TookenOrg/tooken-services/internal/blockchain/globals"
	"github.com/TookenOrg/tooken-services/internal/blockchain/utils"
	commonUtils "github.com/TookenOrg/tooken-services/internal/utils"
	"github.com/TookenOrg/tooken-services/pkg/logger"
	"github.com/ethereum/go-ethereum/accounts"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

const (
	defaultWalletChallengeTTL        = 10 * time.Minute
	maxWalletLabelRunes              = 50
	walletChallengeNonceBytes        = 32
	kycClaimTopicID                  = 7
	txNameRotateWalletForcedTransfer = "ROTATE_WALLET_FORCED_TRANSFER"
	txNameDeleteIdentity             = "DELETE_IDENTITY"
)

var (
	// ErrInvalidWalletInput marks malformed addresses, missing signatures, or invalid labels (400).
	ErrInvalidWalletInput = errors.New("invalid wallet input")
	// ErrInvalidWalletSignature marks an unrecoverable or mismatched EIP-191 personal_sign signature (401).
	ErrInvalidWalletSignature = errors.New("invalid wallet signature")

	ErrWalletAlreadyInUse           = database.ErrWalletAlreadyInUse
	ErrWalletChallengeNotFound      = database.ErrWalletChallengeNotFound
	ErrWalletChallengeExpired       = database.ErrWalletChallengeExpired
	ErrWalletChallengeConsumed      = database.ErrWalletChallengeConsumed
	ErrWalletRotationBlockedByOrder = database.ErrWalletRotationBlockedByOrder
	ErrWalletRotationInProgress     = database.ErrWalletRotationInProgress
)

// BuildWalletChallengeMessage formats the deterministic human-readable text
// signed by the investor via EIP-191 personal_sign to prove wallet ownership.
func BuildWalletChallengeMessage(userID int, walletEIP55 string, nonce string, expiresAt time.Time) string {
	canonical := walletEIP55
	if common.IsHexAddress(walletEIP55) {
		canonical = common.HexToAddress(walletEIP55).Hex()
	}

	return fmt.Sprintf(
		"Tooken Wallet Verification\n"+
			"Sign this message to prove you control this wallet and link it to your Tooken account.\n\n"+
			"Wallet: %s\n"+
			"User ID: %d\n"+
			"Nonce: %s\n"+
			"Expires At: %s",
		canonical,
		userID,
		nonce,
		expiresAt.UTC().Truncate(time.Second).Format(time.RFC3339),
	)
}

// VerifyEIP191PersonalSign checks that signatureHex is a valid 65-byte EIP-191
// personal_sign signature over message produced by expectedAddr.
func VerifyEIP191PersonalSign(message string, signatureHex string, expectedAddr common.Address) error {
	trimmed := strings.TrimSpace(signatureHex)
	if trimmed == "" {
		return fmt.Errorf("%w: signature is required", ErrInvalidWalletInput)
	}
	if expectedAddr == (common.Address{}) {
		return fmt.Errorf("%w: expected wallet address must not be zero", ErrInvalidWalletInput)
	}

	rawHex := strings.TrimPrefix(strings.TrimPrefix(trimmed, "0x"), "0X")
	sig, err := hex.DecodeString(rawHex)
	if err != nil || len(sig) != crypto.SignatureLength {
		return fmt.Errorf("%w: signature must be 65 hex-encoded bytes", ErrInvalidWalletSignature)
	}

	v := sig[crypto.RecoveryIDOffset]
	switch v {
	case 27, 28:
		v -= 27
	case 0, 1:
	default:
		return fmt.Errorf("%w: invalid recovery id %d", ErrInvalidWalletSignature, v)
	}
	sig[crypto.RecoveryIDOffset] = v

	r := new(big.Int).SetBytes(sig[:32])
	s := new(big.Int).SetBytes(sig[32:64])
	if !crypto.ValidateSignatureValues(v, r, s, true) {
		return fmt.Errorf("%w: non-canonical secp256k1 signature values", ErrInvalidWalletSignature)
	}

	digest := accounts.TextHash([]byte(message))
	pub, err := crypto.SigToPub(digest, sig)
	if err != nil || pub == nil {
		return fmt.Errorf("%w: public key recovery failed", ErrInvalidWalletSignature)
	}

	recovered := crypto.PubkeyToAddress(*pub)
	if recovered != expectedAddr {
		return fmt.Errorf("%w: recovered %s, expected %s", ErrInvalidWalletSignature, recovered.Hex(), expectedAddr.Hex())
	}

	return nil
}

// GetCurrentUserWallet returns the active wallet status, custody mode, and
// on-chain verification eligibility for userID.
func (s *Service) GetCurrentUserWallet(ctx context.Context, userID int) (server.UserWalletStatus, error) {
	return defaultWalletLinkDeps().getCurrentUserWallet(ctx, userID)
}

// CreateWalletChallenge issues a fresh random EIP-191 challenge for rawWallet
// after verifying that the address is valid, unclaimed, and safe to rotate to.
func (s *Service) CreateWalletChallenge(ctx context.Context, userID int, rawWallet string) (server.UserWalletChallengeResponse, error) {
	return defaultWalletLinkDeps().createWalletChallenge(ctx, userID, rawWallet)
}

// LinkCurrentUserWallet verifies the investor's EIP-191 signature against the
// latest unconsumed challenge, rotates any on-chain identity/token state from a
// previous wallet when needed, and activates the external wallet in PostgreSQL.
func (s *Service) LinkCurrentUserWallet(ctx context.Context, userID int, req server.UserWalletLinkRequest) (server.UserWalletStatus, error) {
	return defaultWalletLinkDeps().linkCurrentUserWallet(ctx, userID, req)
}

// RecoverInterruptedWalletRotations resumes any wallet rotations that entered
// their on-chain mutation phase (onchain_started = true) and were interrupted
// by an RPC failure or process crash before activating the new wallet row.
func (s *Service) RecoverInterruptedWalletRotations(ctx context.Context, limit int) {
	defaultWalletLinkDeps().recoverInterruptedWalletRotations(ctx, limit)
}

type walletRotationBackend interface {
	isReady(ctx context.Context) (bool, error)
	contains(ctx context.Context, wallet common.Address) (bool, error)
	investorCountry(ctx context.Context, wallet common.Address) (uint16, error)
	identity(ctx context.Context, wallet common.Address) (common.Address, error)
	hasVerifiedKYCClaim(ctx context.Context, identityAddr common.Address) (bool, error)
	registerIdentity(ctx context.Context, wallet, identityAddr common.Address, country int) error
	listTokens(ctx context.Context) ([]server.TokenInfos, error)
	forcedTransferFullBalance(ctx context.Context, tokenAddr, oldWallet, newWallet common.Address) error
	deleteIdentity(ctx context.Context, oldWallet common.Address) error
}

type walletLinkDeps struct {
	randReader           io.Reader
	nowUTC               func(ctx context.Context) (time.Time, error)
	getActiveWallet      func(ctx context.Context, userID int) (*database.ActiveWalletDTO, error)
	getIdentityAddr      func(ctx context.Context, userID int) (*common.Address, error)
	isOwnedByOther       func(ctx context.Context, userID int, walletAddress string) (bool, error)
	hasInFlightOrder     func(ctx context.Context, userID int) (bool, error)
	hasActiveRotation    func(ctx context.Context, userID int) (bool, error)
	listEscrowCandidates func(ctx context.Context, userID int) ([]string, error)
	hasEscrowDeposit     func(ctx context.Context, orderRef string) (uint8, bool, error)
	getLatestCountry     func(ctx context.Context, userID int) (string, error)
	insertChallenge      func(ctx context.Context, userID int, walletAddress, nonce, message string, ttl time.Duration) (database.WalletChallengeDTO, error)
	getLatestChallenge   func(ctx context.Context, userID int, walletAddress string) (*database.WalletChallengeDTO, error)
	reserveChallenge     func(ctx context.Context, userID int, walletAddress string, verifyMessage func(string) error) (*database.WalletChallengeDTO, error)
	markOnChainStarted   func(ctx context.Context, challengeID int64, userID int, sourceWalletAddress string) error
	claimInterrupted     func(ctx context.Context, limit int) ([]database.WalletChallengeDTO, error)
	releaseChallenge     func(ctx context.Context, challengeID int64, userID int) error
	consumeAndActivate   func(ctx context.Context, challengeID int64, userID int, walletAddress string, label *string) (database.ActiveWalletDTO, error)
	checkChainVerified   func(ctx context.Context, walletAddress string) (bool, error)
	rotationBackend      walletRotationBackend
}

func defaultWalletLinkDeps() walletLinkDeps {
	svc := NewService()
	return walletLinkDeps{
		randReader:           rand.Reader,
		nowUTC:               database.ReadDatabaseClockUTC,
		getActiveWallet:      database.GetActiveWalletDetailsByUserID,
		getIdentityAddr:      database.GetIdentityAddrByUserId,
		isOwnedByOther:       database.IsWalletOwnedByAnotherUser,
		hasInFlightOrder:     database.HasInFlightOrderForWalletRotation,
		hasActiveRotation:    database.HasActiveWalletRotation,
		listEscrowCandidates: database.ListCandidateOrderRefsForEscrowRotationCheck,
		hasEscrowDeposit:     svc.HasEscrowDeposit,
		getLatestCountry:     database.GetLatestDeclaredCountryAlpha2,
		insertChallenge:      database.InsertWalletChallenge,
		getLatestChallenge:   database.GetLatestWalletChallenge,
		reserveChallenge:     database.ReserveWalletChallenge,
		markOnChainStarted:   database.MarkWalletChallengeOnChainStarted,
		claimInterrupted:     database.ClaimInterruptedWalletRotations,
		releaseChallenge:     database.ReleaseWalletChallengeReservation,
		consumeAndActivate:   database.ConsumeChallengeAndActivateExternalWallet,
		checkChainVerified:   checkWalletVerifiedGraceful,
		rotationBackend:      liveWalletRotationBackend{},
	}
}

func (d walletLinkDeps) getCurrentUserWallet(ctx context.Context, userID int) (server.UserWalletStatus, error) {
	if userID <= 0 {
		return server.UserWalletStatus{}, fmt.Errorf("%w: invalid user id %d", ErrInvalidWalletInput, userID)
	}

	dto, err := d.getActiveWallet(ctx, userID)
	if err != nil {
		return server.UserWalletStatus{}, err
	}
	if dto == nil {
		return server.UserWalletStatus{
			UserId:        userID,
			HasWallet:     false,
			IsVerified:    false,
			CanPayOnchain: false,
		}, nil
	}

	isVerified, err := d.checkChainVerified(ctx, dto.WalletAddress)
	if err != nil {
		return server.UserWalletStatus{}, err
	}

	custody := server.UserWalletStatusCustody(dto.Custody)
	walletAddr := dto.WalletAddress

	return server.UserWalletStatus{
		UserId:          userID,
		HasWallet:       true,
		WalletAddress:   &walletAddr,
		Custody:         &custody,
		Label:           dto.Label,
		IdentityAddress: dto.IdentityAddress,
		IsVerified:      isVerified,
		CanPayOnchain:   dto.Custody == string(server.UserWalletCustodyExternal) && isVerified,
	}, nil
}

func (d walletLinkDeps) createWalletChallenge(ctx context.Context, userID int, rawWallet string) (server.UserWalletChallengeResponse, error) {
	if userID <= 0 {
		return server.UserWalletChallengeResponse{}, fmt.Errorf("%w: invalid user id %d", ErrInvalidWalletInput, userID)
	}

	addr, err := parseWalletLinkAddress(rawWallet)
	if err != nil {
		return server.UserWalletChallengeResponse{}, err
	}

	ownedByOther, err := d.isOwnedByOther(ctx, userID, addr.Hex())
	if err != nil {
		return server.UserWalletChallengeResponse{}, err
	}
	if ownedByOther {
		return server.UserWalletChallengeResponse{}, ErrWalletAlreadyInUse
	}

	if d.hasActiveRotation != nil {
		activeRot, err := d.hasActiveRotation(ctx, userID)
		if err != nil {
			return server.UserWalletChallengeResponse{}, err
		}
		if activeRot {
			return server.UserWalletChallengeResponse{}, ErrWalletRotationInProgress
		}
	}

	blocked, err := d.hasInFlightOrder(ctx, userID)
	if err != nil {
		return server.UserWalletChallengeResponse{}, err
	}
	if blocked {
		return server.UserWalletChallengeResponse{}, ErrWalletRotationBlockedByOrder
	}
	if err := d.ensureNoActiveEscrowDeposit(ctx, userID); err != nil {
		return server.UserWalletChallengeResponse{}, err
	}

	nonce, err := generateWalletChallengeNonce(d.randReader)
	if err != nil {
		return server.UserWalletChallengeResponse{}, err
	}

	now, err := d.nowUTC(ctx)
	if err != nil {
		return server.UserWalletChallengeResponse{}, err
	}

	canonicalAddr := addr.Hex()
	expiresPreview := now.Add(defaultWalletChallengeTTL).UTC().Truncate(time.Second)
	msg := BuildWalletChallengeMessage(userID, canonicalAddr, nonce, expiresPreview)

	ch, err := d.insertChallenge(ctx, userID, canonicalAddr, nonce, msg, defaultWalletChallengeTTL)
	if err != nil {
		return server.UserWalletChallengeResponse{}, err
	}

	return server.UserWalletChallengeResponse{
		WalletAddress: ch.WalletAddress,
		Nonce:         ch.Nonce,
		Message:       ch.Message,
		ExpiresAt:     ch.ExpiresAt,
	}, nil
}

var walletLinkUserLocks [256]sync.Mutex

func lockWalletUser(userID int) func() {
	mu := &walletLinkUserLocks[uint(userID)%uint(len(walletLinkUserLocks))]
	mu.Lock()
	return mu.Unlock
}

func (d walletLinkDeps) ensureNoActiveEscrowDeposit(ctx context.Context, userID int) error {
	if d.listEscrowCandidates == nil || d.hasEscrowDeposit == nil {
		return nil
	}
	refs, err := d.listEscrowCandidates(ctx, userID)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		status, exists, err := d.hasEscrowDeposit(ctx, ref)
		if err != nil {
			return err
		}
		if exists && status == 1 {
			return ErrWalletRotationBlockedByOrder
		}
	}
	return nil
}

func (d walletLinkDeps) linkCurrentUserWallet(ctx context.Context, userID int, req server.UserWalletLinkRequest) (server.UserWalletStatus, error) {
	if userID <= 0 {
		return server.UserWalletStatus{}, fmt.Errorf("%w: invalid user id %d", ErrInvalidWalletInput, userID)
	}

	unlock := lockWalletUser(userID)
	defer unlock()

	newWallet, err := parseWalletLinkAddress(req.WalletAddress)
	if err != nil {
		return server.UserWalletStatus{}, err
	}
	if strings.TrimSpace(req.Signature) == "" {
		return server.UserWalletStatus{}, fmt.Errorf("%w: signature is required", ErrInvalidWalletInput)
	}
	trimmedLabel, err := normalizeWalletLabel(req.Label)
	if err != nil {
		return server.UserWalletStatus{}, err
	}

	var (
		challenge *database.WalletChallengeDTO
		reserved  bool
	)
	if d.reserveChallenge != nil {
		challenge, err = d.reserveChallenge(ctx, userID, newWallet.Hex(), func(message string) error {
			return VerifyEIP191PersonalSign(message, req.Signature, newWallet)
		})
		if err != nil {
			return server.UserWalletStatus{}, err
		}
		reserved = true
	} else {
		challenge, err = d.getLatestChallenge(ctx, userID, newWallet.Hex())
		if err != nil {
			return server.UserWalletStatus{}, err
		}
		if challenge.ConsumedAt != nil {
			return server.UserWalletStatus{}, ErrWalletChallengeConsumed
		}

		now, err := d.nowUTC(ctx)
		if err != nil {
			return server.UserWalletStatus{}, err
		}
		if !now.Before(challenge.ExpiresAt) {
			return server.UserWalletStatus{}, ErrWalletChallengeExpired
		}

		if err := VerifyEIP191PersonalSign(challenge.Message, req.Signature, newWallet); err != nil {
			return server.UserWalletStatus{}, err
		}

		ownedByOther, err := d.isOwnedByOther(ctx, userID, newWallet.Hex())
		if err != nil {
			return server.UserWalletStatus{}, err
		}
		if ownedByOther {
			return server.UserWalletStatus{}, ErrWalletAlreadyInUse
		}

		blocked, err := d.hasInFlightOrder(ctx, userID)
		if err != nil {
			return server.UserWalletStatus{}, err
		}
		if blocked {
			return server.UserWalletStatus{}, ErrWalletRotationBlockedByOrder
		}
	}

	releaseReservation := func() {
		if reserved && d.releaseChallenge != nil {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = d.releaseChallenge(releaseCtx, challenge.ID, userID)
		}
	}

	if err := d.ensureNoActiveEscrowDeposit(ctx, userID); err != nil {
		releaseReservation()
		return server.UserWalletStatus{}, err
	}

	currentWallet, err := d.getActiveWallet(ctx, userID)
	if err != nil {
		releaseReservation()
		return server.UserWalletStatus{}, err
	}

	identityAddr, err := d.resolveUserIdentityAddress(ctx, userID, currentWallet)
	if err != nil {
		releaseReservation()
		return server.UserWalletStatus{}, err
	}

	var oldWallet common.Address
	if challenge.SourceWalletAddress != nil && common.IsHexAddress(*challenge.SourceWalletAddress) {
		oldWallet = common.HexToAddress(*challenge.SourceWalletAddress)
	} else if currentWallet != nil && common.IsHexAddress(currentWallet.WalletAddress) {
		oldWallet = common.HexToAddress(currentWallet.WalletAddress)
	}

	if identityAddr != nil && oldWallet != (common.Address{}) && oldWallet != newWallet {
		markedStarted := challenge.OnChainStarted
		beforeFirstMutation := func() error {
			if markedStarted {
				return nil
			}
			if d.markOnChainStarted != nil {
				if err := d.markOnChainStarted(ctx, challenge.ID, userID, oldWallet.Hex()); err != nil {
					return err
				}
			}
			markedStarted = true
			return nil
		}
		if _, rotErr := d.rotateInvestorWalletOnChain(ctx, userID, oldWallet, newWallet, *identityAddr, beforeFirstMutation); rotErr != nil {
			releaseReservation()
			return server.UserWalletStatus{}, rotErr
		}
	}

	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if _, err := d.consumeAndActivate(commitCtx, challenge.ID, userID, newWallet.Hex(), trimmedLabel); err != nil {
		releaseReservation()
		return server.UserWalletStatus{}, err
	}

	return d.getCurrentUserWallet(commitCtx, userID)
}

func (d walletLinkDeps) recoverInterruptedWalletRotations(ctx context.Context, limit int) {
	if d.claimInterrupted == nil {
		return
	}
	claimed, err := d.claimInterrupted(ctx, limit)
	if err != nil {
		if ctx.Err() == nil {
			logger.LogWarn("⚠️ Interrupted wallet rotation recovery scan failed: %v", err)
		}
		return
	}

	for _, ch := range claimed {
		if ctx.Err() != nil {
			return
		}
		d.resumeOneWalletRotation(ctx, ch)
	}
}

func (d walletLinkDeps) resumeOneWalletRotation(ctx context.Context, ch database.WalletChallengeDTO) {
	unlock := lockWalletUser(ch.UserID)
	defer unlock()

	release := func() {
		if d.releaseChallenge != nil {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = d.releaseChallenge(releaseCtx, ch.ID, ch.UserID)
		}
	}

	newWallet, err := parseWalletLinkAddress(ch.WalletAddress)
	if err != nil {
		logger.LogWarn("⚠️ Cannot resume interrupted wallet rotation %d for user %d: %v", ch.ID, ch.UserID, err)
		release()
		return
	}

	currentWallet, err := d.getActiveWallet(ctx, ch.UserID)
	if err != nil {
		logger.LogWarn("⚠️ Failed to read active wallet while resuming rotation %d for user %d: %v", ch.ID, ch.UserID, err)
		release()
		return
	}

	identityAddr, err := d.resolveUserIdentityAddress(ctx, ch.UserID, currentWallet)
	if err != nil {
		logger.LogWarn("⚠️ Failed to read identity while resuming rotation %d for user %d: %v", ch.ID, ch.UserID, err)
		release()
		return
	}

	var oldWallet common.Address
	if ch.SourceWalletAddress != nil && common.IsHexAddress(*ch.SourceWalletAddress) {
		oldWallet = common.HexToAddress(*ch.SourceWalletAddress)
	} else if currentWallet != nil && common.IsHexAddress(currentWallet.WalletAddress) {
		oldWallet = common.HexToAddress(currentWallet.WalletAddress)
	}

	if identityAddr != nil && oldWallet != (common.Address{}) && oldWallet != newWallet {
		if _, rotErr := d.rotateInvestorWalletOnChain(ctx, ch.UserID, oldWallet, newWallet, *identityAddr, nil); rotErr != nil {
			logger.LogWarn("⚠️ Interrupted wallet rotation %d for user %d not yet complete: %v", ch.ID, ch.UserID, rotErr)
			release()
			return
		}
	}

	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if _, err := d.consumeAndActivate(commitCtx, ch.ID, ch.UserID, newWallet.Hex(), nil); err != nil {
		logger.LogWarn("⚠️ Interrupted wallet rotation %d for user %d could not activate wallet: %v", ch.ID, ch.UserID, err)
		release()
		return
	}
	logger.LogInfo("✅ Recovered interrupted wallet rotation %d for user %d (%s)", ch.ID, ch.UserID, newWallet.Hex())
}

func (d walletLinkDeps) resolveUserIdentityAddress(ctx context.Context, userID int, currentWallet *database.ActiveWalletDTO) (*common.Address, error) {
	if currentWallet != nil && currentWallet.IdentityAddress != nil && common.IsHexAddress(*currentWallet.IdentityAddress) {
		addr := common.HexToAddress(*currentWallet.IdentityAddress)
		if addr != (common.Address{}) {
			return &addr, nil
		}
	}
	return d.getIdentityAddr(ctx, userID)
}

func (d walletLinkDeps) rotateInvestorWalletOnChain(
	ctx context.Context,
	userID int,
	oldWallet common.Address,
	newWallet common.Address,
	identityAddr common.Address,
	beforeFirstMutation func() error,
) (mutated bool, err error) {
	ready, err := d.rotationBackend.isReady(ctx)
	if err != nil {
		return false, err
	}
	if !ready {
		return false, nil
	}

	markMutation := func() error {
		if beforeFirstMutation != nil {
			if err := beforeFirstMutation(); err != nil {
				return err
			}
		}
		mutated = true
		return nil
	}

	oldContains, err := d.rotationBackend.contains(ctx, oldWallet)
	if err != nil {
		return false, err
	}

	var countryCode uint16
	if oldContains {
		countryCode, err = d.rotationBackend.investorCountry(ctx, oldWallet)
		if err != nil {
			return false, err
		}
	} else {
		alpha2, err := d.getLatestCountry(ctx, userID)
		if err != nil {
			return false, err
		}
		if alpha2 != "" {
			if num, convErr := commonUtils.CountryAlpha2ToNumeric(alpha2); convErr == nil && num >= 0 && num <= math.MaxUint16 {
				countryCode = uint16(num)
			}
		}
	}

	newContains, err := d.rotationBackend.contains(ctx, newWallet)
	if err != nil {
		return false, err
	}
	if newContains {
		boundIdentity, err := d.rotationBackend.identity(ctx, newWallet)
		if err != nil {
			return false, err
		}
		if boundIdentity != identityAddr {
			return false, fmt.Errorf("%w: wallet %s is already bound on-chain to identity %s", ErrWalletAlreadyInUse, newWallet.Hex(), boundIdentity.Hex())
		}
	} else {
		shouldRegister := oldContains
		if !shouldRegister {
			shouldRegister, err = d.rotationBackend.hasVerifiedKYCClaim(ctx, identityAddr)
			if err != nil {
				return false, err
			}
		}
		if shouldRegister {
			if err := markMutation(); err != nil {
				return false, err
			}
			if err := d.rotationBackend.registerIdentity(ctx, newWallet, identityAddr, int(countryCode)); err != nil {
				return true, err
			}
		}
	}

	tokens, err := d.rotationBackend.listTokens(ctx)
	if err != nil {
		return mutated, err
	}
	for _, tok := range tokens {
		if !common.IsHexAddress(tok.Address) {
			continue
		}
		tokAddr := common.HexToAddress(tok.Address)
		if tokAddr == (common.Address{}) {
			continue
		}
		if err := markMutation(); err != nil {
			return mutated, err
		}
		if err := d.rotationBackend.forcedTransferFullBalance(ctx, tokAddr, oldWallet, newWallet); err != nil {
			return true, err
		}
	}

	if oldContains {
		stillContains, err := d.rotationBackend.contains(ctx, oldWallet)
		if err != nil {
			return mutated, err
		}
		if stillContains {
			if err := markMutation(); err != nil {
				return mutated, err
			}
			if err := d.rotationBackend.deleteIdentity(ctx, oldWallet); err != nil {
				return true, err
			}
		}
	}

	return mutated, nil
}

func checkWalletVerifiedGraceful(ctx context.Context, walletAddress string) (bool, error) {
	if globals.EthClient == nil {
		return false, nil
	}
	verified, err := FetchIsVerifiedOnSharedIdentityRegistry(ctx, walletAddress)
	if err != nil {
		if isMissingIdentityRegistryBootstrap(err) {
			return false, nil
		}
		return false, err
	}
	return verified, nil
}

func isMissingIdentityRegistryBootstrap(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, database.ErrContractRoleNotFound) || errors.Is(err, bind.ErrNoCode) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "shared identity storage is not configured") ||
		strings.Contains(msg, "no shared identityregistrystorage recorded") ||
		strings.Contains(msg, "no identityregistry is bound") ||
		strings.Contains(msg, "no linked identity registries") ||
		strings.Contains(msg, "no registry is bound")
}

func parseWalletLinkAddress(raw string) (common.Address, error) {
	trimmed := strings.TrimSpace(raw)
	if !common.IsHexAddress(trimmed) {
		return common.Address{}, fmt.Errorf("%w: invalid wallet address %q", ErrInvalidWalletInput, raw)
	}
	addr := common.HexToAddress(trimmed)
	if addr == (common.Address{}) {
		return common.Address{}, fmt.Errorf("%w: wallet address must not be the zero address", ErrInvalidWalletInput)
	}
	return addr, nil
}

func normalizeWalletLabel(label *string) (*string, error) {
	if label == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*label)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > maxWalletLabelRunes {
		return nil, fmt.Errorf("%w: wallet label exceeds %d characters", ErrInvalidWalletInput, maxWalletLabelRunes)
	}
	return &trimmed, nil
}

func generateWalletChallengeNonce(r io.Reader) (string, error) {
	buf := make([]byte, walletChallengeNonceBytes)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", fmt.Errorf("generate wallet challenge nonce: %w", err)
	}
	return "0x" + hex.EncodeToString(buf), nil
}

type liveWalletRotationBackend struct{}

func (liveWalletRotationBackend) isReady(ctx context.Context) (bool, error) {
	if globals.EthClient == nil {
		return false, nil
	}
	sharedIRS, err := resolveSharedIRS(ctx)
	if err != nil {
		if isMissingIdentityRegistryBootstrap(err) {
			return false, nil
		}
		return false, err
	}
	if sharedIRS == (common.Address{}) {
		return false, nil
	}
	if _, err := resolveIdentityRegistryInstance(ctx); err != nil {
		if isMissingIdentityRegistryBootstrap(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (liveWalletRotationBackend) contains(ctx context.Context, wallet common.Address) (bool, error) {
	ir, err := resolveIdentityRegistryInstance(ctx)
	if err != nil {
		return false, err
	}
	return ir.Contains(&bind.CallOpts{Context: ctx}, wallet)
}

func (liveWalletRotationBackend) investorCountry(ctx context.Context, wallet common.Address) (uint16, error) {
	ir, err := resolveIdentityRegistryInstance(ctx)
	if err != nil {
		return 0, err
	}
	return ir.InvestorCountry(&bind.CallOpts{Context: ctx}, wallet)
}

func (liveWalletRotationBackend) identity(ctx context.Context, wallet common.Address) (common.Address, error) {
	ir, err := resolveIdentityRegistryInstance(ctx)
	if err != nil {
		return common.Address{}, err
	}
	return ir.Identity(&bind.CallOpts{Context: ctx}, wallet)
}

func (liveWalletRotationBackend) hasVerifiedKYCClaim(ctx context.Context, identityAddr common.Address) (bool, error) {
	role, err := database.GetContractRoleByName(ctx, globals.ClaimIssuerName)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || errors.Is(err, database.ErrContractRoleNotFound) {
			return false, nil
		}
		return false, err
	}
	if !common.IsHexAddress(role.Address) {
		return false, nil
	}
	claimIssuerAddr := common.HexToAddress(role.Address)
	if claimIssuerAddr == (common.Address{}) {
		return false, nil
	}

	callOpts := &bind.CallOpts{Context: ctx}
	idContract, err := contracts.NewIdentity(identityAddr, globals.EthClient)
	if err != nil {
		return false, err
	}
	topic := big.NewInt(kycClaimTopicID)
	claimIDs, err := idContract.GetClaimIdsByTopic(callOpts, topic)
	if err != nil {
		if errors.Is(err, bind.ErrNoCode) {
			return false, nil
		}
		return false, err
	}
	if len(claimIDs) == 0 {
		return false, nil
	}

	issuerContract, err := contracts.NewClaimIssuer(claimIssuerAddr, globals.EthClient)
	if err != nil {
		return false, err
	}
	for _, id := range claimIDs {
		claim, err := idContract.GetClaim(callOpts, id)
		if err != nil {
			return false, err
		}
		if claim.Issuer != claimIssuerAddr {
			continue
		}
		valid, err := issuerContract.IsClaimValid(callOpts, identityAddr, topic, claim.Signature, claim.Data)
		if err != nil {
			return false, err
		}
		if valid {
			return true, nil
		}
	}
	return false, nil
}

func (liveWalletRotationBackend) registerIdentity(ctx context.Context, wallet, identityAddr common.Address, country int) error {
	_, err := registerIdentity(ctx, wallet, identityAddr, country)
	return err
}

func (liveWalletRotationBackend) listTokens(ctx context.Context) ([]server.TokenInfos, error) {
	return database.ListAllTokens(ctx)
}

func (liveWalletRotationBackend) forcedTransferFullBalance(ctx context.Context, tokenAddr, oldWallet, newWallet common.Address) error {
	tok, err := contracts.NewToken(tokenAddr, globals.EthClient)
	if err != nil {
		return err
	}
	bal, err := tok.BalanceOf(&bind.CallOpts{Context: ctx}, oldWallet)
	if err != nil {
		return fmt.Errorf("read token %s balance for %s: %w", tokenAddr.Hex(), oldWallet.Hex(), err)
	}
	if bal.Sign() <= 0 {
		return nil
	}

	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return tok.ForcedTransfer(auth, oldWallet, newWallet, bal)
	})
	if err != nil {
		return fmt.Errorf("forcedTransfer on token %s from %s to %s: %w", tokenAddr.Hex(), oldWallet.Hex(), newWallet.Hex(), err)
	}

	deployed, err := utils.WaitDeployedTransaction(ctx, tx, false)
	if err != nil {
		return err
	}

	return database.InsertEthTransaction(
		ctx,
		deployed.Tx.Hash().Hex(),
		txNameRotateWalletForcedTransfer,
		deployed.ToAddressHex(),
		deployed.BlockNumber.Int64(),
		big.Int{},
	)
}

func (liveWalletRotationBackend) deleteIdentity(ctx context.Context, oldWallet common.Address) error {
	ir, err := resolveIdentityRegistryInstance(ctx)
	if err != nil {
		return err
	}

	tx, err := utils.Transact(ctx, func(auth *bind.TransactOpts) (*types.Transaction, error) {
		return ir.DeleteIdentity(auth, oldWallet)
	})
	if err != nil {
		return fmt.Errorf("deleteIdentity for %s: %w", oldWallet.Hex(), err)
	}

	deployed, err := utils.WaitDeployedTransaction(ctx, tx, false)
	if err != nil {
		return err
	}

	return database.InsertEthTransaction(
		ctx,
		deployed.Tx.Hash().Hex(),
		txNameDeleteIdentity,
		deployed.ToAddressHex(),
		deployed.BlockNumber.Int64(),
		big.Int{},
	)
}
