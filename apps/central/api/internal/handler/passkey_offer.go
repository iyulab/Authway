package handler

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/middleware"
	"authway/apps/central/api/pkg/passkey"
	"authway/apps/central/api/pkg/tokenhash"
	"authway/apps/central/api/pkg/user"
)

// nextPasskeyOffer tells the sign-in screen at a login domain that the
// sign-in is done and accepted, and that it may offer to make a passkey for
// the host before it goes on to redirect_to. Skipping it is the screen simply
// going on.
const nextPasskeyOffer = "passkey_offer"

// passkeyOfferTTL bounds how long an offer can be taken up: the person is
// looking at the screen that made it.
const passkeyOfferTTL = 5 * time.Minute

// passkeyOffer is a sign-in at a login domain that may make a passkey for the
// host: the only thing that lets the screen there make one, since the account
// screen is the deployment's and closed to the host.
type passkeyOffer struct {
	Flow       string
	UserID     uuid.UUID
	TenantID   uuid.UUID
	Host       string
	RedirectTo string
	// Standing is what the sign-in rested on when it was accepted
	// (AuthenticationStore.Standing).
	Standing string
}

// PasskeyOfferStore keeps offers under a hash of the value handed to the
// screen.
type PasskeyOfferStore struct {
	store ephemeral.Store
}

func NewPasskeyOfferStore(store ephemeral.Store) *PasskeyOfferStore {
	return &PasskeyOfferStore{store: store}
}

func (s *PasskeyOfferStore) key(offer string) string {
	return "passkey_offer:" + tokenhash.Hash(offer)
}

func (s *PasskeyOfferStore) put(ctx context.Context, offer string, o passkeyOffer) error {
	return s.store.Put(ctx, s.key(offer), map[string]string{
		"flow": o.Flow, "user_id": o.UserID.String(), "tenant_id": o.TenantID.String(),
		"host": o.Host, "redirect_to": o.RedirectTo, "credentials": o.Standing,
	}, passkeyOfferTTL)
}

// read returns the offer for flow without using it up; take uses it up.
func (s *PasskeyOfferStore) read(ctx context.Context, offer, flow string, take bool) (*passkeyOffer, bool) {
	if offer == "" {
		return nil, false
	}
	var (
		fields map[string]string
		err    error
	)
	if take {
		fields, err = s.store.Take(ctx, s.key(offer))
	} else {
		fields, err = s.store.Fields(ctx, s.key(offer))
	}
	if err != nil || len(fields) == 0 || fields["flow"] != flow {
		return nil, false
	}
	userID, err1 := uuid.Parse(fields["user_id"])
	tenantID, err2 := uuid.Parse(fields["tenant_id"])
	if err1 != nil || err2 != nil || fields["host"] == "" {
		return nil, false
	}
	return &passkeyOffer{Flow: flow, UserID: userID, TenantID: tenantID, Host: fields["host"], RedirectTo: fields["redirect_to"], Standing: fields["credentials"]}, true
}

// OffersHostPasskeys lets a sign-in at a login domain offer to make a passkey
// for the host. list reads an account's passkeys.
func (h *AuthHandler) OffersHostPasskeys(offers *PasskeyOfferStore, list func(uuid.UUID) ([]user.Passkey, error)) {
	h.offers = offers
	h.passkeyList = list
}

// hostPasskeyOffer decides whether a sign-in just accepted for u by method on
// flow may be offered a passkey for the host its screen is at, and records the
// offer. "" when it may not: passkeys are not set up, the flow's client does
// not offer them or its screen is not at a proved login domain, the request
// did not come from the host's own page (no ceremony for the host can run
// anywhere else), the account is not a person's, the person came in by
// a ticket or has no way in of their own, or already has a passkey for the
// host.
func (h *AuthHandler) hostPasskeyOffer(c *fiber.Ctx, flow string, u *user.User, method signInMethod, redirectTo, standing string) string {
	if h.offers == nil || h.passkeyList == nil || h.passkeys == nil || h.screenHosts == nil {
		return ""
	}
	if !u.IsPerson() || method.isTicket() || (h.passkeyCount != nil && !hasWayIn(u, h.passkeyCount)) {
		return ""
	}
	clientID := h.flows.accepted.ClientOf(flow)
	if clientID == "" {
		return ""
	}
	cl, err := h.clientService.GetByClientID(clientID)
	if err != nil || cl.TenantID != u.TenantID || !cl.AllowsPasskey() {
		return ""
	}
	domain := cl.LoginDomain
	if cl.SystemKind == client.SystemKindConsole {
		// The console names none; its page is at the host it was served at
		// (loginHostOf), which has to be one its tenant proves.
		domain = strings.TrimPrefix(c.Get(fiber.HeaderOrigin), "https://")
	}
	if domain == "" {
		return ""
	}
	host := h.screenHosts.ScreenHost(c.UserContext(), cl.TenantID, domain)
	if host == "" || c.Get(fiber.HeaderOrigin) != "https://"+host {
		return ""
	}
	keys, err := h.passkeyList(u.ID)
	if err != nil {
		return ""
	}
	for _, k := range keys {
		if k.RPID == host {
			return ""
		}
	}
	offer, err := tokenhash.Generate()
	if err != nil {
		return ""
	}
	if err := h.offers.put(c.UserContext(), offer, passkeyOffer{Flow: flow, UserID: u.ID, TenantID: u.TenantID, Host: host, RedirectTo: redirectTo, Standing: standing}); err != nil {
		h.logger.Warn("Could not keep a passkey offer", zap.Error(err))
		return ""
	}
	return offer
}

// takeUpOffer finds the offer a request names and the account it is for, and
// the host's ceremonies — once its proof still holds for the account's tenant.
// It writes the refusal itself and returns nils.
func (h *AuthHandler) takeUpOffer(c *fiber.Ctx, offerValue string, take bool) (*passkeyOffer, *user.User, *passkey.Ceremonies) {
	refuse := func() {
		_ = apierror.Refuse(c, fiber.StatusBadRequest, "offer_expired", "This offer has ended. Continue to the application.")
	}
	if h.offers == nil || h.passkeys == nil {
		_ = apierror.Refuse(c, fiber.StatusNotFound, "passkeys_unavailable", "Passkeys are not set up on this server.")
		return nil, nil, nil
	}
	offer, ok := h.offers.read(c.UserContext(), offerValue, flowParam(c), take)
	if !ok {
		refuse()
		return nil, nil, nil
	}
	u, err := h.userService.GetByID(offer.UserID)
	if err != nil || u.TenantID != offer.TenantID || !u.IsPerson() || !u.Active {
		refuse()
		return nil, nil, nil
	}
	if ended, err := h.authentications.lapsed(offer.Standing, "", u); err != nil || ended {
		refuse()
		return nil, nil, nil
	}
	// The host must still be the tenant's: proved now, by this tenant.
	if h.screenHosts == nil || h.screenHosts.ScreenHost(c.UserContext(), offer.TenantID, offer.Host) != offer.Host {
		refuse()
		return nil, nil, nil
	}
	ceremonies, err := h.passkeys.At(offer.Host)
	if err != nil {
		h.logger.Error("Failed to set up the passkeys of a login domain", zap.Error(err))
		_ = apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The passkey could not be started. Continue to the application.")
		return nil, nil, nil
	}
	return offer, u, ceremonies
}

type passkeyOfferBeginRequest struct {
	Offer string `json:"passkey_offer"`
}

// BeginPasskeyOffer starts making a passkey for the host a sign-in was just
// accepted at.
// POST /api/v1/login-flows/:flow/passkey-offer/begin
func (h *AuthHandler) BeginPasskeyOffer(c *fiber.Ctx) error {
	var req passkeyOfferBeginRequest
	if err := c.BodyParser(&req); err != nil || req.Offer == "" {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "passkey_offer is required")
	}
	_, u, ceremonies := h.takeUpOffer(c, req.Offer, false)
	if u == nil {
		return nil
	}
	reg, err := ceremonies.BeginRegistration(c.UserContext(), u, u.Email)
	if err != nil {
		h.logger.Error("Failed to begin a passkey registration at a login domain", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The passkey could not be started. Continue to the application.")
	}
	return c.JSON(fiber.Map{"ceremony_id": reg.CeremonyID, "options": reg.Options})
}

type passkeyOfferFinishRequest struct {
	Offer      string          `json:"passkey_offer"`
	CeremonyID string          `json:"ceremony_id"`
	Credential json.RawMessage `json:"credential"`
	Name       string          `json:"name"`
}

// FinishPasskeyOffer stores the passkey the device made for the host, and
// sends the screen on to the application. The offer is used up whatever the
// outcome: a refused answer is not tried again with it.
// POST /api/v1/login-flows/:flow/passkey-offer/finish
func (h *AuthHandler) FinishPasskeyOffer(c *fiber.Ctx) error {
	var req passkeyOfferFinishRequest
	if err := c.BodyParser(&req); err != nil || req.Offer == "" || req.CeremonyID == "" || len(req.Credential) == 0 {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "passkey_offer, ceremony_id and credential are required")
	}
	offer, u, ceremonies := h.takeUpOffer(c, req.Offer, true)
	if u == nil {
		return nil
	}
	p, err := ceremonies.FinishRegistration(c.UserContext(), u, req.CeremonyID, req.Credential, req.Name)
	switch {
	case errors.Is(err, passkey.ErrCeremonyNotFound):
		middleware.IncrementRateLimitOnFailure(c)
		return apierror.Refuse(c, fiber.StatusBadRequest, "ceremony_expired", "The passkey was not saved in time. Continue to the application.")
	case errors.Is(err, passkey.ErrRejected):
		h.logger.Warn("A passkey registration at a login domain was refused", zap.String("user_id", u.ID.String()), zap.Error(err))
		middleware.IncrementRateLimitOnFailure(c)
		return apierror.Refuse(c, fiber.StatusBadRequest, "passkey_rejected", "The passkey could not be verified. Continue to the application.")
	case errors.Is(err, user.ErrPasskeyTaken):
		return apierror.Refuse(c, fiber.StatusConflict, "passkey_already_registered", "This passkey is already registered.")
	case err != nil:
		h.logger.Error("Failed to finish a passkey registration at a login domain", zap.String("user_id", u.ID.String()), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "The passkey could not be saved. Continue to the application.")
	}
	h.logUserAudit(c, u, audit.ActionUserPasskeyAdded, map[string]any{"passkey_id": p.ID.String(), "login_domain": offer.Host})
	return c.JSON(fiber.Map{"next": nextRedirect, "redirect_to": offer.RedirectTo})
}
