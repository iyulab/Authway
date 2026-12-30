package handler

import (
	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
)

// LogoutFlowHandler completes logout flows for the logout screen.
//
// Where the browser lands afterwards is decided by the authorization server:
// on RP-initiated logout it only starts a logout flow after checking the
// requested post_logout_redirect_uri against the URIs registered for the
// client, and it sends the browser there once the flow is accepted.
type LogoutFlowHandler struct {
	hydra    *hydra.Client
	signOuts SignOutRecorder
	clients  ClientRegistrations
	logger   *zap.Logger
}

// SignOutRecorder records that a user signed out (the user.logout audit
// entry, and the webhook event that follows it). subject is the
// authorization server's subject, the user's id; clientID the application that
// asked for it, "" when none did; everywhere whether every session ended.
type SignOutRecorder interface {
	RecordSignOut(c *fiber.Ctx, subject, clientID string, everywhere bool)
}

func NewLogoutFlowHandler(hydraClient *hydra.Client, signOuts SignOutRecorder, clients ClientRegistrations, logger *zap.Logger) *LogoutFlowHandler {
	return &LogoutFlowHandler{hydra: hydraClient, signOuts: signOuts, clients: clients, logger: logger}
}

// deviceClients tells an application installed on a device from one that runs
// in the browser or on a server.
type deviceClients interface {
	OnDevice(clientID string) (bool, error)
}

// stayingSignedIn names the clients whose sign-in does not end with the browser
// session it was made in: applications installed on the device, which only
// borrowed the browser to sign in — but never the one that asks for the
// sign-out. Nothing stays when the registrations do not tell them apart.
func stayingSignedIn(clients ClientRegistrations, asking string) func(clientID string) (bool, error) {
	return func(clientID string) (bool, error) {
		installed, ok := clients.(deviceClients)
		if !ok || clientID == asking {
			return false, nil
		}
		return installed.OnDevice(clientID)
	}
}

// completeLogoutRequest is what the sign-out screen says, after it asked.
type completeLogoutRequest struct {
	Confirmed bool `json:"confirmed"`
}

// CompleteLogout accepts a logout flow and ends the tokens the user was given in
// the browser that signs out; other browsers and devices go on. It answers
// {"next":"redirect","redirect_to":…}, or {"next":"confirm"} for a sign-out no
// application asked for with the user's ID token: any page can send a browser
// here, so the user is asked first and the screen comes back with
// {"confirmed":true} (OpenID Connect RP-Initiated Logout 1.0, section 2).
// POST /api/v1/logout-flows/:flow
func (h *LogoutFlowHandler) CompleteLogout(c *fiber.Ctx) error {
	flow := flowParam(c)

	logoutReq, err := h.hydra.GetLogoutRequest(flow)
	if err != nil {
		h.logger.Warn("Failed to get logout request from Hydra", zap.Error(err))
		return respondFlowLookupError(c, err)
	}

	var answer completeLogoutRequest
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&answer); err != nil {
			return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body")
		}
	}
	if !logoutReq.RPInitiated && !answer.Confirmed {
		return c.JSON(fiber.Map{"next": "confirm"})
	}

	resp, err := h.hydra.AcceptLogoutRequest(flow)
	if err != nil {
		h.logger.Error("Failed to accept logout request", zap.Error(err))
		return respondFlowLookupError(c, err)
	}

	// Accepting the logout only ends the browser's login session; tokens
	// issued in it stay valid, so they are ended here. Best effort: a
	// revocation failure must not strand the user on the logout screen
	// (POST /api/v1/logout, which ends every session, does fail on it).
	if logoutReq.Subject != "" {
		asking := ""
		if logoutReq.Client != nil {
			asking = logoutReq.Client.ClientID
		}
		logBestEffortRevocation(h.logger, "Signing out through the logout screen", logoutReq.Subject,
			h.hydra.SignOutSession(logoutReq.Subject, logoutReq.SessionID, asking, stayingSignedIn(h.clients, asking)))
		// The user signed out the way most do — through the screen — and
		// that is the same event as the sign-out API's.
		if h.signOuts != nil {
			h.signOuts.RecordSignOut(c, logoutReq.Subject, asking, false)
		}
	}
	return c.JSON(fiber.Map{"next": nextRedirect, "redirect_to": resp.RedirectTo})
}
