package handler

import (
	"errors"
	"strings"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/console"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

// ConsoleEntryHandler answers the console's first question: which client does
// it sign console accounts in with?
type ConsoleEntryHandler struct {
	clients     client.Service
	console     *console.Service
	consoleURLs []string
	logger      *zap.Logger
}

// NewConsoleEntryHandler builds the handler. consoleURLs are the public
// addresses the console is served at; without one, console accounts have no
// sign-in.
func NewConsoleEntryHandler(clients client.Service, consoleService *console.Service, consoleURLs []string, logger *zap.Logger) *ConsoleEntryHandler {
	return &ConsoleEntryHandler{clients: clients, console: consoleService, consoleURLs: consoleURLs, logger: logger}
}

// Get answers with the console's client in the system tenant — registered the
// first time the console asks, and brought to the configured address after.
// Public: everything in the answer is what a browser sees anyway. 404
// console_sign_in_unavailable while the deployment names no console address or
// no system tenant: nobody can sign in to the console yet.
// GET /api/v1/console/entry
func (h *ConsoleEntryHandler) Get(c *fiber.Ctx) error {
	if len(h.consoleURLs) == 0 {
		return unavailable(c, "This deployment names no console address (AUTHWAY_APP_CONSOLE_URL).")
	}
	systemTenant, err := h.console.SystemTenantID(c.UserContext())
	if errors.Is(err, console.ErrNoSystemTenant) {
		return unavailable(c, "This deployment has no system tenant: console accounts are users of it.")
	}
	if err != nil {
		h.logger.Error("Failed to read the system tenant", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to read the system tenant")
	}
	app, err := h.clients.EnsureConsoleClient(systemTenant, h.consoleURLs...)
	if err != nil {
		h.logger.Error("Failed to get the console's client", zap.String("tenant_id", systemTenant.String()), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusBadGateway, "console_sign_in_unavailable", "Console sign-in is not available right now. Try again shortly.")
	}
	return c.JSON(fiber.Map{
		"client_id":    app.ClientID,
		"redirect_uri": callbackFor(app.RedirectURIs, c.Get(fiber.HeaderOrigin), c.BaseURL()),
		"scope":        "openid email profile",
		"audience":     client.ConsoleAudience,
	})
}

// callbackFor is the console callback on the origin of the page that asks — a
// browser names it, or leaves it out when the page shares the API's own — and
// the first one for any other caller.
func callbackFor(callbacks []string, origin, self string) string {
	if origin == "" {
		origin = self
	}
	for _, callback := range callbacks {
		if strings.HasPrefix(callback, origin+"/") {
			return callback
		}
	}
	if len(callbacks) == 0 {
		return ""
	}
	return callbacks[0]
}

func unavailable(c *fiber.Ctx, detail string) error {
	return apierror.RefuseWith(c, fiber.StatusNotFound, "console_sign_in_unavailable", detail,
		fiber.Map{"hint": "Set the console address, and invite the first operator with POST /api/v1/console/invitations and the admin key."})
}
