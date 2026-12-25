package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/passwordless"
	"authway/apps/central/api/pkg/user"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// addressProofFor is how long a sign-in may wait for its account's address to
// be proved. The authorization server ends the login request itself in about
// the same time.
const addressProofFor = time.Hour

// addressProofs remembers, per login flow, the account a provider sign-in led
// to but could not enter because nobody had proved the account's address yet.
// The screen that offers to prove it knows only the flow: the account is never
// the caller's to name.
type addressProofs struct{ store ephemeral.Store }

func (p addressProofs) key(flow string) string {
	sum := sha256.Sum256([]byte(flow))
	return "signin:address-proof:" + hex.EncodeToString(sum[:])
}

func (p addressProofs) await(ctx context.Context, flow string, account uuid.UUID) error {
	return p.store.SetValue(ctx, p.key(flow), account.String(), addressProofFor)
}

func (p addressProofs) account(ctx context.Context, flow string) (uuid.UUID, bool, error) {
	value, ok, err := p.store.Value(ctx, p.key(flow))
	if err != nil || !ok {
		return uuid.Nil, false, err
	}
	id, err := uuid.Parse(value)
	return id, err == nil, err
}

// askForAddressProof keeps the sign-in of flow open for an account whose
// address nobody has proved, and sends the browser to the screen that offers
// to prove it. ok is false when it cannot, and the sign-in ends as any refused
// one does.
func (s *SocialHandler) askForAddressProof(c *fiber.Ctx, provider, flow string, account uuid.UUID) (to string, ok bool) {
	if flow == "" || account == uuid.Nil || s.stateStore == nil || s.userService == nil {
		return "", false
	}
	// Only a person's account signs in through a provider: for another, proving its address would
	// open no way in through the provider.
	if u, err := s.userService.GetByID(account); err != nil || !u.IsPerson() {
		return "", false
	}
	if err := (addressProofs{s.stateStore.store}).await(c.Context(), flow, account); err != nil {
		s.logger.Error("Failed to keep a sign-in waiting for its account's address", zap.Error(err))
		return "", false
	}
	q := url.Values{"flow": {flow}, "provider": {provider}}
	return strings.TrimRight(s.frontendURL, "/") + "/confirm-address?" + q.Encode(), true
}

// ProvesAddressesFor lets the handler mail the account a provider sign-in is
// waiting for (SendAddressProof). store is the one the social handler keeps
// its state in.
// ways says what else signs in to an account, and clears it when a reset is the
// first proof of the address.
func (h *EmailHandler) ProvesAddressesFor(store ephemeral.Store, ways *user.AddressProofs) *EmailHandler {
	h.addressProofs, h.ways = &addressProofs{store}, ways
	return h
}

// endSessions ends every session of the account. Applications that could not
// be told are logged: the sessions ended all the same.
func (h *EmailHandler) endSessions(account uuid.UUID) error {
	return endEverySession(h.hydraClient, h.logger, account)
}

// FirstProofByLink settles an account whose address an emailed sign-in link is
// the first to prove: its sessions end, then every way in added before goes.
func FirstProofByLink(hc *hydra.Client, ways *user.AddressProofs, users user.Service, logger *zap.Logger) passwordless.FirstProof {
	return func(u *user.User) (*user.User, bool, error) {
		had, err := ways.NeedsNewPassword(u)
		if err != nil {
			return nil, false, err
		}
		if err := handOver(hc, logger, u.ID, ways.ClaimByLink); err != nil {
			return nil, false, err
		}
		after, err := users.GetByID(u.ID)
		return after, had, err
	}
}

// handOver has claim take away what an account's former user left, with no
// session open around it: one open before could add a way in while claim runs,
// and one opened by a way in that claim then removed would outlive it.
func handOver(hc *hydra.Client, logger *zap.Logger, account uuid.UUID, claim func(uuid.UUID) error) error {
	if err := endEverySession(hc, logger, account); err != nil {
		return err
	}
	if err := claim(account); err != nil {
		return err
	}
	return endEverySession(hc, logger, account)
}

func endEverySession(hc *hydra.Client, logger *zap.Logger, account uuid.UUID) error {
	err := hc.RevokeUserSessions(account.String())
	if errors.Is(err, hydra.ErrApplicationsNotNotified) {
		logger.Warn("Ended an account's sessions, but not every application was told", zap.String("user_id", account.String()), zap.Error(err))
		return nil
	}
	return err
}

// SendAddressProof mails the account the flow's provider sign-in led to a link
// that proves its address; the person then continues the same sign-in.
//
// An account that already has a password is mailed a password reset instead of
// a verification link. Whoever set that password did so before anyone proved
// the address, so it may not be the mailbox's owner: the reset proves the
// address and replaces the password, where a verification alone would leave
// them a way into the account (ResetPassword removes what else was added). An
// account that signs in with a passkey or a provider account is mailed nothing:
// someone uses it already. Sessions open on the account end before the mail
// goes, so that none can add a way in while the link is on its way.
//
// POST /api/v1/login-flows/:flow/address-proof
func (h *EmailHandler) SendAddressProof(c *fiber.Ctx) error {
	flow := flowParam(c)
	req, err := h.hydraClient.GetLoginRequest(flow)
	if err != nil {
		return respondFlowLookupError(c, err)
	}
	id, waiting, err := h.addressProofs.account(c.Context(), flow)
	if err != nil {
		h.logger.Error("Failed to read which account a sign-in waits for", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The mail could not be sent. Try again shortly.")
	}
	if !waiting {
		return respondFlowLookupError(c, hydra.ErrFlowNotFound)
	}
	u, err := h.userSvc.GetByID(id)
	if err != nil {
		return respondFlowLookupError(c, hydra.ErrFlowNotFound)
	}
	if !u.Active {
		return respondFlowLookupError(c, errAccountSuspended)
	}
	// Proved meanwhile, in another tab or by an earlier mail: go on.
	if u.EmailVerified {
		return c.JSON(fiber.Map{"next": "form"})
	}
	inUse, err := h.ways.InUse(u.ID)
	if err != nil {
		h.logger.Error("Failed to read how an account signs in", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The mail could not be sent. Try again shortly.")
	}
	if inUse {
		return apierror.Refuse(c, fiber.StatusConflict, "account_in_use", "This account already signs in another way. Sign in that way, then connect the provider from the account screen.")
	}
	if err := h.endSessions(u.ID); err != nil {
		h.logger.Error("Failed to end an account's sessions before proving its address", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadGateway, "authorization_server_unavailable", "The authorization server is unavailable. Try again shortly.")
	}
	kind, send := "verification", func(c *fiber.Ctx, u *user.User) error { return h.sendVerification(c, u, req.Client.ClientID) }
	if u.PasswordHash != "" {
		cl, err := h.clientSvc.GetByClientID(req.Client.ClientID)
		if err != nil {
			return apierror.Refuse(c, fiber.StatusBadRequest, "client_not_registered", "This application is not registered with Authway.")
		}
		kind, send = "password_reset", func(c *fiber.Ctx, u *user.User) error { return h.sendReset(c, u, cl) }
	}
	if err := send(c, u); err != nil {
		h.logger.Error("Failed to prepare the mail that proves an address", zap.String("kind", kind), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The mail could not be sent. Try again shortly.")
	}
	return c.JSON(fiber.Map{"next": nextEmailSent, "mail": kind})
}
