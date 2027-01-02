package admin

import (
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/tenantscope"
	"crypto/subtle"
	"strings"
	"time"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/tokenhash"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// apiKeyHint returns the first 8 hex chars of SHA-256(key) — a stable,
// non-reversible identifier for audit logs so operators can distinguish
// which provisioned key performed an action without ever storing the key.
func apiKeyHint(key string) string {
	return tokenhash.Hash(key)[:8]
}

type Handler struct {
	logger       *zap.Logger
	apiKey       string // Empty refuses every request
	auditService audit.Service
	// introspector and accounts admit console accounts' access tokens;
	// nil until UseConsoleAccounts.
	introspector Introspector
	accounts     ConsoleAccounts
}

// NewHandler builds the admin Handler. auditService may be nil — the handler
// tolerates missing audit wiring so tests without the full DI graph still
// compile. In prod, main.go passes the live audit.Service so every
// authentication failure is captured.
func NewHandler(logger *zap.Logger, apiKey string, auditService audit.Service) *Handler {
	return &Handler{
		logger:       logger,
		apiKey:       apiKey,
		auditService: auditService,
	}
}

// logAuthFailure records an authentication failure synchronously. Failure
// events must not be dropped on buffer overflow, so we use Log (not LogAsync).
// Tenant is unknown at this point (auth has not succeeded), so we write
// uuid.Nil and stash the *attempted* tenant from the X-Tenant-ID header /
// query param into Details for operator forensics.
func (h *Handler) logAuthFailure(c *fiber.Ctx, reason string, errMsg string) {
	if h.auditService == nil {
		return
	}
	tenantAttempted := c.Query("tenant_id")
	if tenantAttempted == "" {
		tenantAttempted = c.Get(tenantscope.Header)
	}

	entry := &audit.AuditEntry{
		TenantID:     uuid.Nil,
		Action:       audit.ActionUserLoginFailed,
		Severity:     audit.SeverityWarning,
		ResourceType: "admin_console",
		ResourceID:   c.Path(),
		IPAddress:    c.IP(),
		UserAgent:    c.Get("User-Agent"),
		Success:      false,
		ErrorMsg:     errMsg,
		Details: map[string]any{
			"reason": reason,
			"method": c.Method(),
		},
	}
	if tenantAttempted != "" {
		entry.Details["tenant_id_attempted"] = tenantAttempted
	}
	if err := h.auditService.Log(c.UserContext(), entry); err != nil {
		h.logger.Error("Failed to write admin auth failure audit log",
			zap.Error(err),
			zap.String("reason", reason),
		)
	}
}

// GetAdminConsoleAuth returns a middleware for Admin Console API endpoints.
//
// Accepts EITHER:
//   - a console account's access token (consoleAccount) — a person at the
//     console, or
//   - the long-lived AUTHWAY_ADMIN_API_KEY — used by programmatic admin
//     scripts (curl, CI, integrations).
//
// Fail-closed: when the API key is unset the middleware refuses every
// request (503). Operators must set AUTHWAY_ADMIN_API_KEY in any
// non-development environment — this is enforced at config validation.
func (h *Handler) GetAdminConsoleAuth() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if h.apiKey == "" {
			h.logger.Warn("AdminConsoleAuth: refusing request — admin API key not configured",
				zap.String("path", c.Path()))
			h.logAuthFailure(c, "api_key_not_configured", "admin API key missing — fail-closed")
			return apierror.Refuse(c, fiber.StatusServiceUnavailable, "admin_api_not_configured", "Admin API is not configured (missing ADMIN_API_KEY)")
		}

		token := h.extractToken(c)
		if token == "" {
			h.logger.Warn("AdminConsoleAuth: No token provided", zap.String("path", c.Path()))
			h.logAuthFailure(c, "no_token", "missing or malformed Authorization header")
			return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "No authorization token provided")
		}

		if h.isAdminKey(c, token) {
			return c.Next()
		}
		if h.accounts != nil && h.introspector != nil {
			resp, err := h.introspector.IntrospectToken(token)
			if err != nil {
				return h.refuseUnchecked(c, err)
			}
			if handled, refusal := h.consoleAccount(c, resp); handled {
				if refusal != nil {
					return apierror.Write(c, refusal)
				}
				return c.Next()
			}
		}
		h.logger.Warn("AdminConsoleAuth: Token invalid or expired", zap.String("path", c.Path()))
		h.logAuthFailure(c, "invalid_or_expired_session", "token is neither the admin key nor a console account's")
		return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Invalid or expired session")
	}
}

// isAdminKey reports whether token is the deployment's admin key and, when it
// is, records the caller as one that administers every tenant. It writes no
// response: a caller that is not the key may still be a console account or a
// service credential.
func (h *Handler) isAdminKey(c *fiber.Ctx, token string) bool {
	if subtle.ConstantTimeCompare([]byte(token), []byte(h.apiKey)) != 1 {
		return false
	}
	c.Locals("admin_authenticated", true)
	c.Locals("is_admin_console", true)
	c.Locals("auth_method", "api_key")
	c.Locals("actor_type", "api_key")
	c.Locals("actor_key_hint", apiKeyHint(h.apiKey))
	h.setTenantIDLocal(c)
	tenantscope.SetScope(c, tenantscope.All())
	return true
}

func (h *Handler) setTenantIDLocal(c *fiber.Ctx) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		tenantID = c.Get(tenantscope.Header)
	}
	if tenantID != "" {
		c.Locals(tenantscope.LocalKey, tenantID)
	}
}

// GetClientAuth returns middleware for routes that accept EITHER admin auth
// (API key / console account — see GetAdminConsoleAuth) OR a scoped service_client
// credential validated via Hydra token introspection. requiredScope gates
// which scope a service_client's granted_scopes must include (e.g.
// "admin.clients:write"); the admin-auth legs are exempt from this check —
// an admin caller already has full access.
//
// Auth is attempted cheap-to-expensive: constant-time API-key compare, then
// (only if it misses) a Hydra introspection call.
//
// An agent's credential (dev-docs/agent-access.md) is let in only where
// agentPermissions names one it has; the handler, or a middleware after this
// one, then holds it to what that permission reaches (AgentPermission).
func (h *Handler) GetClientAuth(hydraClient *hydra.Client, svc serviceclient.Service, requiredScope string, agentPermissions ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if h.apiKey == "" {
			h.logger.Warn("GetClientAuth: refusing request — admin API key not configured",
				zap.String("path", c.Path()))
			h.logAuthFailure(c, "api_key_not_configured", "admin API key missing — fail-closed")
			return apierror.Refuse(c, fiber.StatusServiceUnavailable, "admin_api_not_configured", "Admin API is not configured (missing ADMIN_API_KEY)")
		}

		token := h.extractToken(c)
		if token == "" {
			h.logAuthFailure(c, "no_token", "missing or malformed Authorization header")
			return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "No authorization token provided")
		}

		if h.isAdminKey(c, token) {
			return c.Next()
		}

		introspectResp, err := hydraClient.IntrospectToken(token)
		if err != nil {
			return h.refuseUnchecked(c, err)
		}
		if handled, refusal := h.consoleAccount(c, introspectResp); handled {
			if refusal != nil {
				return apierror.Write(c, refusal)
			}
			return c.Next()
		}
		if !introspectResp.Active || introspectResp.ClientID == "" || introspectResp.ClientID != introspectResp.Subject {
			h.logAuthFailure(c, "invalid_credential", "token rejected by api key, console account, and service-client introspection")
			return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Invalid or expired session")
		}

		sc, err := svc.GetByHydraClientID(introspectResp.ClientID)
		if err != nil || !sc.Usable(time.Now()) {
			h.logAuthFailure(c, "unknown_or_revoked_service_client", "hydra_client_id not found in service_clients, revoked, or past its end")
			return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Invalid or expired session")
		}
		if sc.Kind == serviceclient.KindAgent {
			var has []string
			for _, p := range agentPermissions {
				if sc.HasScope(p) {
					has = append(has, p)
				}
			}
			if len(has) == 0 {
				return apierror.Refuse(c, fiber.StatusForbidden, "insufficient_scope", "This is outside what was approved for the agent")
			}
			c.Locals(serviceclient.AgentLocal, has)
		} else if requiredScope == noServiceScope {
			// As on a route for administrators alone.
			h.logAuthFailure(c, "invalid_credential", "a service credential on a route no service credential reaches")
			return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Invalid or expired session")
		} else if !sc.HasScope(requiredScope) {
			return apierror.Refuse(c, fiber.StatusForbidden, "insufficient_scope", "Insufficient scope")
		}

		// The credential acts in its own tenant. A request that names another
		// gets the answer for a tenant that does not exist, rather than its
		// own tenant's data under another tenant's name.
		h.setTenantIDLocal(c)
		named, ok, err := tenantscope.Named(c)
		if err != nil {
			return err
		}
		if ok && named != sc.TenantID {
			return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "tenant not found")
		}

		c.Locals("admin_authenticated", false)
		c.Locals("is_admin_console", false)
		c.Locals("auth_method", "service_client")
		c.Locals("actor_type", "service_client")
		c.Locals("tenant_id", sc.TenantID.String())
		c.Locals("service_client_id", sc.ID)
		c.Locals(serviceclient.ScopesLocal, []string(sc.GrantedScopes))
		if sc.ApplicationID != nil {
			c.Locals(serviceclient.ApplicationLocal, *sc.ApplicationID)
		}
		tenantscope.SetScope(c, tenantscope.Only(map[uuid.UUID]tenantscope.Role{sc.TenantID: tenantscope.RoleService}))
		return c.Next()
	}
}

// GetAgentAuth is GetClientAuth for a route no service credential is let in to
// but an agent's with one of permissions.
func (h *Handler) GetAgentAuth(hydraClient *hydra.Client, svc serviceclient.Service, permissions ...string) fiber.Handler {
	return h.GetClientAuth(hydraClient, svc, noServiceScope, permissions...)
}

// noServiceScope is a scope no service credential is granted.
const noServiceScope = "-"

// extractToken extracts bearer token from Authorization header
func (h *Handler) extractToken(c *fiber.Ctx) string {
	auth := c.Get("Authorization")
	if auth == "" {
		return ""
	}

	if !strings.HasPrefix(auth, "Bearer ") {
		return ""
	}

	return strings.TrimPrefix(auth, "Bearer ")
}
