package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/testaccount"
)

// OffersTestAccounts lets a login flow be signed in to by choosing one of the
// tenant's test accounts. Called only where the installation has them on (see
// test-accounts in dev-docs).
func (h *AuthHandler) OffersTestAccounts(accounts *testaccount.Store) {
	h.testAccounts = accounts
	h.flows.testAccounts = true
}

// ChooseTestAccountRequest is the body of POST
// /api/v1/login-flows/:flow/test-account.
type ChooseTestAccountRequest struct {
	Key string `json:"key"`
}

// ChooseTestAccount signs a login flow in as the test account named. Nothing
// is proved, so it answers for test accounts alone, and never at the account
// screen or the console, where one could change the tenant.
func (h *AuthHandler) ChooseTestAccount(c *fiber.Ctx) error {
	if h.testAccounts == nil {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Not found")
	}
	flow := flowParam(c)
	var req ChooseTestAccountRequest
	if err := c.BodyParser(&req); err != nil || req.Key == "" {
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", "key is required", fiber.Map{"field": "key"})
	}
	loginReq, err := h.hydraClient.GetLoginRequest(flow)
	if err != nil {
		return respondFlowLookupError(c, err)
	}
	if loginReq.Client == nil {
		return respondFlowLookupError(c, errors.New("the login flow names no client"))
	}
	requestedClient, err := h.clientService.GetByClientID(loginReq.Client.ClientID)
	if err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "client_not_registered", "This application is not registered with Authway.")
	}
	if requestedClient.System {
		return apierror.Refuse(c, fiber.StatusForbidden, "test_account_not_allowed", "Test accounts do not open the account screen or the console")
	}
	if !h.clientService.InForce(requestedClient) {
		return apierror.Refuse(c, fiber.StatusForbidden, "unauthorized_client", clientTurnedOff)
	}
	id, err := h.testAccounts.UserOf(c.Context(), requestedClient.TenantID, req.Key)
	if errors.Is(err, testaccount.ErrNotFound) {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Test account not found")
	}
	if err != nil {
		h.logger.Error("Failed to find a test account", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Failed to sign in")
	}
	u, err := h.userService.GetByID(id)
	if err != nil || !u.IsTest() {
		return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Test account not found")
	}
	return h.firstFactorPassed(c, flow, u, byChoice, false)
}
