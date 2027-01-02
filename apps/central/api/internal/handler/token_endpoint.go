package handler

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/approle"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/clientdoc"
	"authway/apps/central/api/pkg/delegation"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/m2m"
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/sessiongrant"
	"authway/apps/central/api/pkg/user"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// grantTypeTokenExchange is the grant of RFC 8693 (OAuth 2.0 Token Exchange).
const grantTypeTokenExchange = "urn:ietf:params:oauth:grant-type:token-exchange"

// grantTypeClientCredentials is the grant by which a client gets a token about
// itself (RFC 6749 section 4.4).
const grantTypeClientCredentials = "client_credentials"

// ErrNoSuchClient is a client_id no client is registered with.
var ErrNoSuchClient = errors.New("no such client")

// ClientRegistrations reads what the token endpoint and the token hook need
// of a client's registration: its tenant and the resource servers it is
// registered for (audience).
//
// ErrNoSuchClient when nobody registered it; any other error means it could
// not be read.
type ClientRegistrations interface {
	Registration(clientID string) (tenantID string, audience []string, err error)
}

// MachineClients finds the machine-to-machine clients a tenant issued.
type MachineClients interface {
	ByHydraClientID(hydraClientID string) (*m2m.Client, error)
	StillAllowed(ctx context.Context, c *m2m.Client) (bool, error)
}

// RegisteredClients reads ClientRegistrations from the client registrations,
// from the service credentials — the clients a tenant's backend administers it
// with, which are registered for no resource server — and from the
// machine-to-machine clients the tenant issued for its own APIs. machines may
// be nil: then there are none.
func RegisteredClients(clients client.Service, services serviceclient.Service, machines MachineClients) ClientRegistrations {
	return registeredClients{clients, services, machines}
}

type registeredClients struct {
	clients  client.Service
	services serviceclient.Service
	machines MachineClients
}

// IsPublic reports whether clientID is registered as a public client — one
// that holds no credentials. A service credential never is.
func (r registeredClients) IsPublic(clientID string) bool {
	cl, err := r.clients.GetByClientID(clientID)
	return err == nil && cl.Public
}

// publicClients tells a public client — one with no credentials, whose
// refresh token is all it takes to use it — from one that has them.
type publicClients interface {
	IsPublic(clientID string) bool
}

// OnDevice reports whether clientID is registered as an application installed
// on a person's device.
func (r registeredClients) OnDevice(clientID string) (bool, error) {
	cl, err := r.clients.GetByClientID(clientID)
	if errors.Is(err, client.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return cl.OnDevice(), nil
}

func (r registeredClients) Registration(clientID string) (string, []string, error) {
	cl, err := r.clients.GetByClientID(clientID)
	if err == nil {
		return cl.TenantID.String(), []string(cl.Audience), nil
	}
	sc, scErr := r.services.GetByHydraClientID(clientID)
	if scErr == nil {
		return sc.TenantID.String(), nil, nil
	}
	if r.machines != nil {
		mc, mErr := r.machines.ByHydraClientID(clientID)
		if mErr == nil {
			return mc.TenantID.String(), []string(mc.Audience), nil
		}
		if !errors.Is(mErr, m2m.ErrNotFound) {
			return "", nil, mErr
		}
	}
	if errors.Is(err, client.ErrNotFound) && errors.Is(scErr, gorm.ErrRecordNotFound) {
		return "", nil, ErrNoSuchClient
	}
	return "", nil, errors.Join(err, scErr)
}

// documentClients says whether a client registered from its metadata
// document may still be used.
type documentClients interface {
	InForce(clientID string) bool
}

// InForce reports whether the client with that client_id may be used.
func (r registeredClients) InForce(clientID string) bool {
	cl, err := r.clients.GetByClientID(clientID)
	return err == nil && r.clients.InForce(cl)
}

// Machine finds the machine-to-machine client with that id; m2m.ErrNotFound
// when it is another kind of client.
func (r registeredClients) Machine(clientID string) (*m2m.Client, error) {
	if r.machines == nil {
		return nil, m2m.ErrNotFound
	}
	return r.machines.ByHydraClientID(clientID)
}

// Allowed reports whether the tenant's registration still covers the client.
func (r registeredClients) Allowed(ctx context.Context, c *m2m.Client) (bool, error) {
	if r.machines == nil {
		return false, nil
	}
	return r.machines.StillAllowed(ctx, c)
}

// machineRegistrations is what a ClientRegistrations offers when it also knows
// the tenant's machine-to-machine clients: the token hook asks it for what
// their tokens carry and whether they may still be given one.
type machineRegistrations interface {
	Allowed(ctx context.Context, c *m2m.Client) (bool, error)
	Machine(clientID string) (*m2m.Client, error)
}

// TokenEndpoint is the token endpoint that discovery advertises
// (token_endpoint). It stands in front of the authorization server's own: the
// grants the authorization server knows go to it unchanged — the body, the
// client's authentication, the answer — and the grants Authway assembles
// itself are answered here.
//
// A client authenticating with a signed assertion (private_key_jwt) addresses
// it to this endpoint; the authorization server accepts that audience because
// it is the token endpoint its discovery names.
type TokenEndpoint struct {
	// engineToken is the authorization server's own token endpoint.
	engineToken string
	http        *http.Client
	logger      *zap.Logger
	exchanger   *delegation.Exchanger
	audit       audit.Service
	clients     ClientRegistrations
	audiences   TokenAudiences
}

// TokenAudiences reads what the authorization server says of a token it
// issued (hydra.TokenFacts): which resource servers it is for, which client
// holds it, and whether it is still active.
type TokenAudiences interface {
	AudienceOf(token string) (hydra.TokenFacts, error)
}

// ReadsAudiencesWith has the endpoint check a public client's refresh request
// that names resource servers (RFC 8707) against the grant before the refresh
// token is spent, and read an opaque access token's audience. Without it, such
// a refresh naming other resource servers than its grant is refused only after
// the authorization server rotated the refresh token, and an opaque access
// token cannot be checked at all.
func (h *TokenEndpoint) ReadsAudiencesWith(a TokenAudiences) {
	h.audiences = a
}

// ExchangesDelegations has the endpoint answer token exchange (RFC 8693) of a
// delegation with x. Without it, token exchange is unsupported_grant_type.
func (h *TokenEndpoint) ExchangesDelegations(x *delegation.Exchanger, auditService audit.Service) {
	h.exchanger = x
	h.audit = auditService
}

// NewTokenEndpoint forwards to the token endpoint of the authorization server
// reachable at engineURL (its public address, or one inside the deployment's
// network that reaches the same server). clients may be nil: then a client's
// own token is for the resource servers its request names, and no others.
func NewTokenEndpoint(engineURL string, clients ClientRegistrations, logger *zap.Logger) *TokenEndpoint {
	return &TokenEndpoint{
		engineToken: strings.TrimRight(engineURL, "/") + "/oauth2/token",
		clients:     clients,
		http: &http.Client{
			Timeout: 30 * time.Second,
			// An answer is passed back as it is, a redirect included.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		logger: logger,
	}
}

// forwardedRequestHeaders are the headers of a token request the authorization
// server reads. Cookies are not among them: a token request is authenticated
// by the client, never by a browser session.
var forwardedRequestHeaders = []string{
	fiber.HeaderContentType,
	fiber.HeaderAuthorization,
	fiber.HeaderAccept,
	fiber.HeaderAcceptLanguage,
	fiber.HeaderUserAgent,
	"DPoP",
}

// returnedResponseHeaders are the headers of the authorization server's answer
// a client reads. Its CORS headers are not: whether a page may read the answer
// is decided by this API (middleware.CORS), as it is for every other route.
var returnedResponseHeaders = []string{
	fiber.HeaderContentType,
	fiber.HeaderCacheControl,
	fiber.HeaderPragma,
	fiber.HeaderWWWAuthenticate,
	"DPoP-Nonce",
}

// Token serves POST /oauth2/token.
//
// The request body is never logged: it carries client secrets, codes and
// refresh tokens.
func (h *TokenEndpoint) Token(c *fiber.Ctx) error {
	if form := tokenForm(c); len(form[resourceParameter]) > 0 {
		return h.withResources(c, form)
	}
	// Anything that is not a token exchange is the authorization server's to
	// judge, a malformed request included.
	switch grantType(c) {
	case grantTypeTokenExchange:
		if h.exchanger == nil {
			return tokenError(c, fiber.StatusBadRequest, "unsupported_grant_type", "Token exchange is not offered by this deployment.")
		}
		return h.exchange(c)
	case delegation.ApprovalGrant:
		if !h.exchanger.OffersApprovals() {
			return tokenError(c, fiber.StatusBadRequest, "unsupported_grant_type", "Approval requests are not offered by this deployment.")
		}
		return h.approved(c)
	case grantTypeClientCredentials:
		return h.forward(c, h.withRegisteredAudience(c, c.Body()))
	}
	return h.forward(c, c.Body())
}

// withRegisteredAudience is the body of a client credentials request, with
// the resource servers the client is registered for when the request names
// none — the rule a user's token follows (the contract's JwtAccessToken
// `aud`), where the authorization server would issue a token for none. The
// authorization server still authenticates the client and checks each value
// against the same registration.
//
// A machine-to-machine client that names no scope gets the ones it was issued
// with, as it gets its audience: the tenant's service issued it for those, and
// a token with none would be good for nothing.
func (h *TokenEndpoint) withRegisteredAudience(c *fiber.Ctx, body []byte) []byte {
	form, err := url.ParseQuery(string(body))
	if h.clients == nil || err != nil {
		return body
	}
	clientID := delegation.ClientFromRequest(c.Get(fiber.HeaderAuthorization), form)
	if clientID == "" {
		return body
	}
	changed := false
	// A parameter sent without a value counts as omitted (RFC 6749 section 3.2).
	// One among others that have a value is left out, and takes nothing from them.
	if named := withValue(form["audience"]); len(named) > 0 {
		changed = len(named) != len(form["audience"])
		form["audience"] = named
	} else {
		form.Del("audience")
		if _, audience, err := h.clients.Registration(clientID); err == nil {
			for _, value := range audience {
				form.Add("audience", value)
				changed = true
			}
		}
	}
	if len(withValue(form["scope"])) == 0 {
		if machines, ok := h.clients.(machineRegistrations); ok {
			if mc, err := machines.Machine(clientID); err == nil && len(mc.Scopes) > 0 {
				form.Set("scope", strings.Join(mc.Scopes, " "))
				changed = true
			}
		}
	}
	if !changed {
		return body
	}
	return []byte(form.Encode())
}

// withValue is values without the empty ones.
func withValue(values []string) []string {
	var some []string
	for _, v := range values {
		if v != "" {
			some = append(some, v)
		}
	}
	return some
}

// exchange answers a token exchange of a delegation: the authorization server
// issues the token by its assertion grant, to the client it authenticates,
// and the answer is put in the shape of RFC 8693 section 2.2.
func (h *TokenEndpoint) exchange(c *fiber.Ctx) error {
	form, _ := url.ParseQuery(string(c.Body()))
	clientID := delegation.ClientFromRequest(c.Get(fiber.HeaderAuthorization), form)
	if form.Get("subject_token_type") == delegation.TicketTokenType && h.exchanger.OffersTickets() {
		return h.exchangeTicket(c, form, clientID)
	}
	if form.Get("subject_token_type") == delegation.AccessTokenType && h.exchanger.OffersAccessTokens() {
		return h.exchangeAccessToken(c, form, clientID)
	}
	prepared, refused := h.exchanger.Prepare(c.UserContext(), form, clientID)
	return h.issue(c, prepared, refused, clientID, h.recordsDelegation(c, prepared, clientID, audit.ActionDelegationExchanged))
}

// exchangeTicket answers the exchange of a sign-in ticket for an access token
// of the account a program operates. A ticket is
// 256 random bits, once and for two minutes: there is nothing to guess.
func (h *TokenEndpoint) exchangeTicket(c *fiber.Ctx, form url.Values, clientID string) error {
	prepared, ticket, refused := h.exchanger.PrepareTicket(c.UserContext(), form, clientID)
	return h.issue(c, prepared, refused, clientID, func(refusal string) {
		if h.audit == nil || ticket == nil {
			return
		}
		entry := audit.EntryFromFiber(c, ticket.TenantID, audit.ActionUserTicketExchanged, "user", ticket.UserID.String())
		entry.ActorType = "client"
		entry.ActorID = nil
		entry.ActorEmail = ""
		entry.Details["client_id"] = clientID
		if refusal != "" {
			entry.Success = false
			entry.ErrorMsg = refusal
		}
		h.audit.LogAsync(entry)
	})
}

// exchangeAccessToken answers the exchange of the access token of a person who
// is using the client for one of another resource server.
func (h *TokenEndpoint) exchangeAccessToken(c *fiber.Ctx, form url.Values, clientID string) error {
	prepared, held, refused := h.exchanger.PrepareAccessToken(c.UserContext(), form, c.Get(fiber.HeaderAuthorization))
	return h.issue(c, prepared, refused, clientID, func(refusal string) {
		if h.audit == nil || held == nil {
			return
		}
		entry := audit.EntryFromFiber(c, held.TenantID, audit.ActionUserTokenExchanged, "user", held.UserID.String())
		entry.ActorType = "client"
		entry.ActorID = nil
		entry.ActorEmail = ""
		entry.Details["client_id"] = clientID
		entry.Details["issued_to"] = held.IssuedTo
		entry.Details["audience"] = form.Get("audience")
		if refusal != "" {
			entry.Success = false
			entry.ErrorMsg = refusal
		}
		h.audit.LogAsync(entry)
	})
}

// approved answers a poll of an approval request (delegation.ApprovalGrant):
// a refusal while it is pending, denied or expired, and once approved the
// token bound to it.
func (h *TokenEndpoint) approved(c *fiber.Ctx) error {
	form, _ := url.ParseQuery(string(c.Body()))
	clientID := delegation.ClientFromRequest(c.Get(fiber.HeaderAuthorization), form)
	prepared, refused := h.exchanger.PrepareApproved(c.UserContext(), form, c.Get(fiber.HeaderAuthorization))
	// Waiting is the ordinary answer of a poll, not a failure worth a record.
	if refused != nil && (refused.Code == "authorization_pending" || refused.Code == "slow_down") {
		return tokenError(c, refused.Status, refused.Code, refused.Description)
	}
	return h.issue(c, prepared, refused, clientID, h.recordsDelegation(c, prepared, clientID, audit.ActionApprovalExchanged))
}

// issue sends a prepared assertion grant request to the authorization server
// and answers in the shape of RFC 8693 section 2.2. record is told how it
// ended: "" when the token was issued, otherwise the refusal's code.
func (h *TokenEndpoint) issue(c *fiber.Ctx, prepared *delegation.Exchanged, refused *delegation.OAuthError, clientID string, record func(refusal string)) error {
	if refused != nil {
		record(refused.Code)
		return tokenError(c, refused.Status, refused.Code, refused.Description)
	}
	status, headers, body, err := h.send(c, []byte(prepared.Form.Encode()))
	if err != nil {
		return tokenError(c, fiber.StatusServiceUnavailable, "temporarily_unavailable", "The authorization server did not answer.")
	}
	if status != fiber.StatusOK {
		var engineErr struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &engineErr)
		// A trust that was replaced or removed behind the API's back is
		// checked again on the next exchange.
		if engineErr.Error == "invalid_grant" || engineErr.Error == "invalid_scope" {
			h.exchanger.Forget(clientID)
		}
		// The token hook refused: what stood when the request was read does not
		// any more — revoked, or used by another request — and that is the
		// grant's fault, not the client's.
		if engineErr.Error == "access_denied" {
			record("invalid_grant")
			return tokenError(c, fiber.StatusBadRequest, "invalid_grant", "What is exchanged is no longer valid.")
		}
		record(engineErr.Error)
		return h.relay(c, status, headers, body)
	}
	var issued map[string]any
	if err := json.Unmarshal(body, &issued); err != nil {
		return tokenError(c, fiber.StatusBadGateway, "server_error", "The authorization server's answer could not be read.")
	}
	issued["issued_token_type"] = delegation.AccessTokenType
	delete(issued, "refresh_token")
	record("")
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderPragma, "no-cache")
	return c.Status(fiber.StatusOK).JSON(issued)
}

// recordsDelegation records the exchange of a delegation as action. A handle
// that names none has nothing to record against.
func (h *TokenEndpoint) recordsDelegation(c *fiber.Ctx, prepared *delegation.Exchanged, clientID string, action audit.AuditAction) func(string) {
	return func(refusal string) {
		if prepared != nil {
			h.logExchange(c, action, prepared.Delegation, clientID, refusal)
		}
	}
}

// logExchange records an exchange as action, failed when refused is the
// refusal's code.
func (h *TokenEndpoint) logExchange(c *fiber.Ctx, action audit.AuditAction, d *delegation.Standing, clientID, refused string) {
	if h.audit == nil || d == nil {
		return
	}
	entry := audit.EntryFromFiber(c, d.TenantID, action, "delegation", d.ID.String())
	entry.ActorType = "client"
	entry.ActorID = nil
	entry.ActorEmail = ""
	entry.Details["client_id"] = clientID
	entry.Details["user_id"] = d.UserID.String()
	if refused != "" {
		entry.Success = false
		entry.ErrorMsg = refused
	}
	h.audit.LogAsync(entry)
}

// grantType reads grant_type from a form body (RFC 6749 section 3.2), or ""
// when the body is not a form.
func grantType(c *fiber.Ctx) string {
	return tokenForm(c).Get("grant_type")
}

// tokenForm reads a token request's form body (RFC 6749 section 3.2), or nil
// when the body is not a form.
func tokenForm(c *fiber.Ctx) url.Values {
	if !strings.HasPrefix(c.Get(fiber.HeaderContentType), fiber.MIMEApplicationForm) {
		return nil
	}
	form, err := url.ParseQuery(string(c.Body()))
	if err != nil {
		return nil
	}
	return form
}

// withResources answers a token request that names resource servers
// (resource, RFC 8707). Each is one the client is registered for. A client's
// own token is for those; a token of a grant — a code, a refresh token, a
// device code — is for the resource servers the grant holds, which the
// request names exactly: the authorization server fixes a grant's audience
// and cannot narrow it here, so a request it would not honor is refused
// rather than answered with a token for other resource servers. A grant that
// acts for someone else does not take resource indicators.
func (h *TokenEndpoint) withResources(c *fiber.Ctx, form url.Values) error {
	resources := form[resourceParameter]
	grant := form.Get("grant_type")
	if grant == grantTypeTokenExchange || grant == delegation.ApprovalGrant {
		return tokenError(c, fiber.StatusBadRequest, errInvalidTarget, "This grant does not take resource indicators.")
	}
	registered, known := h.registeredAudience(c, form)
	if !known {
		registered = resources
	}
	if refusal := targetRefusal(resources, registered); refusal != "" {
		return tokenError(c, fiber.StatusBadRequest, errInvalidTarget, refusal)
	}

	if grant == grantTypeClientCredentials {
		for _, r := range resources {
			if !slices.Contains(form["audience"], r) {
				form.Add("audience", r)
			}
		}
		form.Del(resourceParameter)
		// The resource indicators stand for the audience; the scopes the
		// client was issued with still apply when it names none.
		return h.forward(c, h.withRegisteredAudience(c, []byte(form.Encode())))
	}

	// A public client's refresh token is all it takes to use it, so reading
	// its grant before the authorization server does tells its holder nothing
	// a refresh would not. A client with credentials has not been
	// authenticated yet here — leaving them out of the request does not make
	// it public: its refresh is judged by what is issued, or the endpoint
	// would tell whoever holds the token whether it is live and what it is
	// for.
	if grant == "refresh_token" && h.audiences != nil && presentsNoCredentials(c, form) && h.registeredPublic(form.Get("client_id")) {
		held, err := h.audiences.AudienceOf(form.Get("refresh_token"))
		if err != nil {
			return tokenError(c, fiber.StatusServiceUnavailable, "temporarily_unavailable", "The authorization server did not answer.")
		}
		// An inactive refresh token, or another client's, is the
		// authorization server's to refuse.
		if held.Active && held.ClientID == form.Get("client_id") && !sameTargets(held.Audience, resources) {
			return tokenError(c, fiber.StatusBadRequest, errInvalidTarget, refusedNarrowing)
		}
	}

	status, headers, answer, err := h.send(c, c.Body())
	if err != nil {
		return tokenError(c, fiber.StatusServiceUnavailable, "temporarily_unavailable", "The authorization server did not answer.")
	}
	if status == fiber.StatusOK {
		var issued struct {
			AccessToken string `json:"access_token"`
		}
		_ = json.Unmarshal(answer, &issued)
		audience, read := h.accessTokenAudience(issued.AccessToken)
		if !read {
			return tokenError(c, fiber.StatusBadGateway, "server_error", "The issued token's resource servers could not be read.")
		}
		// The token is not handed over: it is for other resource servers
		// than the request names.
		if !sameTargets(audience, resources) {
			return tokenError(c, fiber.StatusBadRequest, errInvalidTarget, refusedNarrowing)
		}
	}
	return h.relay(c, status, headers, answer)
}

// registeredPublic reports whether clientID is registered as a public client.
func (h *TokenEndpoint) registeredPublic(clientID string) bool {
	p, ok := h.clients.(publicClients)
	return ok && clientID != "" && p.IsPublic(clientID)
}

// presentsNoCredentials reports whether a token request authenticates no
// client — a public client's, which names itself with client_id only.
func presentsNoCredentials(c *fiber.Ctx, form url.Values) bool {
	return c.Get(fiber.HeaderAuthorization) == "" && !form.Has("client_secret") && !form.Has("client_assertion")
}

// refusedNarrowing is the answer to a token request whose resource
// indicators are not the resource servers its grant holds.
const refusedNarrowing = "The grant is for other resource servers than those named. A token for fewer is asked for at the authorization request."

// registeredAudience reads the resource servers the requesting client is
// registered for; known=false when the request does not say which client it
// is in a way read here (a signed assertion), or the registration cannot be
// read — the authorization server then authenticates it, and what it issues
// is checked against the request.
func (h *TokenEndpoint) registeredAudience(c *fiber.Ctx, form url.Values) (audience []string, known bool) {
	if h.clients == nil {
		return nil, false
	}
	clientID := delegation.ClientFromRequest(c.Get(fiber.HeaderAuthorization), form)
	if clientID == "" {
		return nil, false
	}
	_, audience, err := h.clients.Registration(clientID)
	if err != nil {
		return nil, false
	}
	return audience, true
}

// accessTokenAudience reads the aud of an access token the authorization
// server just issued: from the token itself when it is a JWT, else by asking
// the authorization server.
func (h *TokenEndpoint) accessTokenAudience(token string) ([]string, bool) {
	if audience, ok := jwtAudience(token); ok {
		return audience, true
	}
	if h.audiences == nil || token == "" {
		return nil, false
	}
	facts, err := h.audiences.AudienceOf(token)
	return facts.Audience, err == nil && facts.Active
}

// forward passes body, with the request's headers the authorization server
// reads, to its token endpoint and answers what it answers.
func (h *TokenEndpoint) forward(c *fiber.Ctx, body []byte) error {
	status, headers, answer, err := h.send(c, body)
	if err != nil {
		return tokenError(c, fiber.StatusServiceUnavailable, "temporarily_unavailable", "The authorization server did not answer.")
	}
	return h.relay(c, status, headers, answer)
}

// send posts body to the authorization server's token endpoint.
func (h *TokenEndpoint) send(c *fiber.Ctx, body []byte) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(c.UserContext(), http.MethodPost, h.engineToken, bytes.NewReader(body))
	if err != nil {
		h.logger.Error("Building the token request for the authorization server failed", zap.Error(err))
		return 0, nil, nil, err
	}
	for _, name := range forwardedRequestHeaders {
		if v := c.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}
	req.Header.Set("X-Forwarded-For", c.IP())

	res, err := h.http.Do(req)
	if err != nil {
		h.logger.Error("The authorization server's token endpoint did not answer", zap.Error(err))
		return 0, nil, nil, err
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		h.logger.Error("Reading the authorization server's token answer failed", zap.Error(err))
		return 0, nil, nil, err
	}
	return res.StatusCode, res.Header, answer, nil
}

// relay answers what the authorization server answered.
func (h *TokenEndpoint) relay(c *fiber.Ctx, status int, headers http.Header, body []byte) error {
	for _, name := range returnedResponseHeaders {
		if v := headers.Get(name); v != "" {
			c.Set(name, v)
		}
	}
	return c.Status(status).Send(body)
}

// tokenError answers in the error shape of RFC 6749 section 5.2, which every
// OAuth client library reads at the token endpoint.
func tokenError(c *fiber.Ctx, status int, code, description string) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderPragma, "no-cache")
	return c.Status(status).JSON(fiber.Map{"error": code, "error_description": description})
}

// ApprovalRequests serves POST /oauth2/approval-requests: a client acting for
// a user asks the user to approve one action (delegation.RequestApproval).
// It answers the polling secret and the address of the approval screen,
// which the client brings to the user by its own means.
func (h *TokenEndpoint) ApprovalRequests(c *fiber.Ctx) error {
	form, _ := url.ParseQuery(string(c.Body()))
	clientID := delegation.ClientFromRequest(c.Get(fiber.HeaderAuthorization), form)
	answer, d, refused := h.exchanger.RequestApproval(c.UserContext(), form, c.Get(fiber.HeaderAuthorization))
	if refused != nil {
		if refused.Code == "invalid_client" {
			c.Set(fiber.HeaderWWWAuthenticate, `Basic realm="approval-requests"`)
		}
		if d != nil {
			h.logExchange(c, audit.ActionApprovalRequested, d, clientID, refused.Code)
		}
		return tokenError(c, refused.Status, refused.Code, refused.Description)
	}
	if h.audit != nil {
		entry := audit.EntryFromFiber(c, d.TenantID, audit.ActionApprovalRequested, "approval_request", answer.Request.ID.String())
		entry.ActorType = "client"
		entry.ActorID = nil
		entry.ActorEmail = ""
		entry.Details["client_id"] = clientID
		entry.Details["user_id"] = d.UserID.String()
		entry.Details["delegation_id"] = d.ID.String()
		h.audit.LogAsync(entry)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set(fiber.HeaderPragma, "no-cache")
	return c.JSON(answer)
}

// ClientExchangeScopes reads from the client registrations what a client may
// be granted by an exchange (delegation.ClientScopes).
func ClientExchangeScopes(clients client.Service) delegation.ClientScopes {
	return clientExchangeScopes{clients}
}

type clientExchangeScopes struct{ clients client.Service }

func (s clientExchangeScopes) ExchangeScopes(clientID string) ([]string, []string, bool, error) {
	cl, err := s.clients.GetByClientID(clientID)
	if err != nil {
		return nil, nil, false, err
	}
	return []string(cl.Scopes), []string(cl.Audience), cl.MayActForUsers(), nil
}

// TokenHookHeader carries the key the authorization server presents when it
// calls the token hook (its OAUTH2_TOKEN_HOOK_AUTH_CONFIG_NAME).
const TokenHookHeader = "X-Authway-Hook-Key"

// TokenHook is called by the authorization server before it issues any token
// (its OAUTH2_TOKEN_HOOK_URL). For the assertion grant — the token of a
// delegation exchange — it decides whether the token may be issued and names
// the client as the actor. A client's own token (client credentials) gets the
// client's tenant, as a user's token carries the user's. A user's token gets
// their roles and their groups, when it was granted the scope for them. Every
// other token it leaves as it is.
type TokenHook struct {
	keys     [][]byte
	exchange *delegation.Exchanger
	clients  ClientRegistrations
	logger   *zap.Logger
	// users and authentications refuse the first token of a sign-in that is
	// outdated by then (RefusesOutdatedSignIns); nil refuses none.
	users           user.Service
	authentications *AuthenticationStore
	// standing refuses what an agent holds once its access ended
	// and test accounts' tokens where those are off (RefusesAccounts).
	standing AccountStanding
	// roles are what a token says of a user's roles (TellsRoles); nil says
	// nothing.
	roles RoleTeller
	// groups are what a token says of a user's groups (TellsGroups); nil says
	// nothing.
	groups func(ctx context.Context, tenantID, userID uuid.UUID) (map[string]any, error)
	// grants keeps in which session each grant was made (RecordsGrants).
	grants GrantRecorder
}

// GrantRecorder writes down a grant whose tokens are about to be issued
// (sessiongrant.Store).
type GrantRecorder interface {
	Record(ctx context.Context, g sessiongrant.Grant) error
}

// RecordsGrants has the hook write down in which login session each grant was
// made, for signing out of one session to end what was given in it.
func (h *TokenHook) RecordsGrants(grants GrantRecorder) *TokenHook {
	h.grants = grants
	return h
}

// RoleTeller reads what tokens say of a user's roles (approle.Store).
type RoleTeller interface {
	Tell(ctx context.Context, tenantID, userID uuid.UUID, clientID string, audience []string) (approle.Told, error)
}

// TellsRoles has the hook put a user's roles in the application of the client
// into the tokens of a grant that has the scope roles, read anew for each, a
// refreshed one included.
func (h *TokenHook) TellsRoles(roles RoleTeller) *TokenHook {
	h.roles = roles
	return h
}

// TellsGroups has the hook read a user's groups anew for the tokens of a grant
// that has the scope groups (group.Store.Claims), a refreshed one included.
func (h *TokenHook) TellsGroups(claimsOf func(ctx context.Context, tenantID, userID uuid.UUID) (map[string]any, error)) *TokenHook {
	h.groups = claimsOf
	return h
}

// RefusesAccounts has the hook issue nothing for an account that standing
// stops, a refreshed token included: what an agent signed in must not outlive
// what it was allowed, and an installation that has test accounts off may have
// some from when they were on. An agent whose own access ended gets none either.
func (h *TokenHook) RefusesAccounts(standing AccountStanding) *TokenHook {
	h.standing = standing
	return h
}

// RefusesOutdatedSignIns has the hook refuse to exchange a code whose user was
// suspended, or replaced the credentials they signed in with, before the
// exchange, or whose session ended (AuthenticationStore.Outdated), and to
// refresh what was given in a session that ended (refreshesEnded).
func (h *TokenHook) RefusesOutdatedSignIns(users user.Service, store ephemeral.Store) *TokenHook {
	h.users, h.authentications = users, NewAuthenticationStore(store)
	return h
}

// NewTokenHook accepts calls that present one of keys in TokenHookHeader.
// More than one key is accepted while the key is being changed. exchange may
// be nil: then an assertion grant is refused, since only Authway's own
// assertions are meant to reach the authorization server. clients may be nil:
// then a client's own token is issued as the authorization server makes it.
func NewTokenHook(keys []string, exchange *delegation.Exchanger, clients ClientRegistrations, logger *zap.Logger) *TokenHook {
	h := &TokenHook{exchange: exchange, clients: clients, logger: logger}
	for _, k := range keys {
		if k != "" {
			h.keys = append(h.keys, []byte(k))
		}
	}
	return h
}

// tokenHookRequest is the part of the authorization server's hook call read
// here.
type tokenHookRequest struct {
	Session struct {
		IDToken struct {
			Subject string `json:"subject"`
			Claims  struct {
				// Extra is what Authway put into the ID token, and what the
				// authorization server added to it (sid).
				Extra map[string]any `json:"ext"`
			} `json:"id_token_claims"`
			// ExpiresAt is when each kind of token of the grant runs out.
			ExpiresAt map[string]time.Time `json:"expires_at"`
		} `json:"id_token"`
		// ConsentID is the consent the token is issued under; a grant made
		// without one (an assertion, a client's own) has none.
		ConsentID string `json:"consent_challenge"`
		// Extra is what Authway put into the access token (withSession).
		Extra map[string]any `json:"extra"`
	} `json:"session"`
	Request struct {
		ClientID   string   `json:"client_id"`
		GrantTypes []string `json:"grant_types"`
		// Scopes are what the grant holds, and Audience what the token about to
		// be issued is for. The authorization server names neither when a code
		// is exchanged (firstTokensSayRoles).
		Scopes   []string                   `json:"granted_scopes"`
		Asked    []string                   `json:"requested_scopes"`
		Audience []string                   `json:"granted_audience"`
		Payload  map[string]json.RawMessage `json:"payload"`
	} `json:"request"`
}

// Hook serves POST /internal/token-hook. 204 tells the authorization server
// to issue the token unchanged; 200 adds claims to it; 403 refuses it.
func (h *TokenHook) Hook(c *fiber.Ctx) error {
	if !h.accepts([]byte(c.Get(TokenHookHeader))) {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	var call tokenHookRequest
	read := json.NewDecoder(bytes.NewReader(c.Body()))
	// What is answered back is written as it came: a stored claim may be a
	// number a float64 does not hold.
	read.UseNumber()
	if err := read.Decode(&call); err != nil {
		return c.SendStatus(fiber.StatusBadRequest)
	}
	if agents := h.standing.Agents; agents != nil {
		over, err := agents.ClientEnded(c.UserContext(), call.Request.ClientID)
		if err != nil {
			h.logger.Error("Token hook could not tell whether an agent's access ended", zap.Error(err))
			return c.SendStatus(fiber.StatusInternalServerError)
		}
		if over {
			h.logger.Warn("Token hook refused a token: the agent's access ended", zap.String("client_id", call.Request.ClientID))
			return c.SendStatus(fiber.StatusForbidden)
		}
	}
	if id, err := uuid.Parse(call.Session.IDToken.Subject); err == nil {
		why, err := h.standing.Stopped(c.UserContext(), id)
		if err != nil {
			// Not a refusal: an application would take that for the end of
			// the session.
			h.logger.Error("Token hook could not tell how an account stands", zap.String("user_id", id.String()), zap.Error(err))
			return c.SendStatus(fiber.StatusInternalServerError)
		}
		if why != "" {
			h.logger.Warn("Token hook refused a token: "+why, zap.String("client_id", call.Request.ClientID), zap.String("user_id", id.String()))
			return c.SendStatus(fiber.StatusForbidden)
		}
	}
	if slices.Contains(call.Request.GrantTypes, grantTypeClientCredentials) && h.clients != nil {
		return h.clientToken(c, call.Request.ClientID, call.Request.Audience)
	}
	// A client named by its metadata document gets no token, a refreshed one
	// included, once its document or its tenant no longer vouches for it.
	if documents, ok := h.clients.(documentClients); ok && clientdoc.IsClientIDURL(call.Request.ClientID) && !documents.InForce(call.Request.ClientID) {
		h.logger.Warn("Token hook refused a token: the client's metadata document no longer vouches for it", zap.String("client_id", call.Request.ClientID))
		return c.SendStatus(fiber.StatusForbidden)
	}
	// Written down before it is judged: a session that ends meanwhile either
	// finds the grant, or is found to have ended by the next check.
	if err := h.recordGrant(c.UserContext(), call); err != nil {
		h.logger.Error("Token hook could not write down a grant", zap.String("client_id", call.Request.ClientID), zap.Error(err))
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if h.outdatedSignIn(call) {
		return c.SendStatus(fiber.StatusForbidden)
	}
	if over, err := h.refreshesEnded(call); err != nil {
		// Not a refusal: the application would take that for the end of the
		// session.
		h.logger.Error("Token hook could not tell whether a session ended", zap.String("client_id", call.Request.ClientID), zap.Error(err))
		return c.SendStatus(fiber.StatusInternalServerError)
	} else if over {
		h.logger.Warn("Token hook refused to refresh a token: its session ended", zap.String("client_id", call.Request.ClientID), zap.String("user_id", call.Session.IDToken.Subject))
		return c.SendStatus(fiber.StatusForbidden)
	}
	asksRoles := h.roles != nil && (slices.Contains(call.Request.Scopes, approle.Scope) || call.firstTokensSayRoles())
	var told approle.Told
	if asksRoles {
		var err error
		if told, err = h.rolesFor(c.UserContext(), call); err != nil {
			// Not left out and not repeated from before: the client tries
			// again with the code or the refresh token it still has.
			h.logger.Error("Token hook could not read a user's roles", zap.String("client_id", call.Request.ClientID), zap.String("subject", call.Session.IDToken.Subject), zap.Error(err))
			return c.SendStatus(fiber.StatusInternalServerError)
		}
	}
	if !slices.Contains(call.Request.GrantTypes, hydra.JWTBearerGrant) {
		asksGroups := h.groups != nil && (slices.Contains(call.Request.Scopes, group.Scope) || call.firstTokensSayGroups())
		if !asksRoles && !call.saysRoles() && !asksGroups && !call.saysGroups() {
			return c.SendStatus(fiber.StatusNoContent)
		}
		var groups map[string]any
		if asksGroups {
			groups = h.groupsFor(c.UserContext(), call)
		}
		// The answer replaces everything both tokens say, so all of it goes
		// back.
		return c.JSON(fiber.Map{"session": fiber.Map{
			"access_token": withGroups(withRoles(call.Session.Extra, told.Roles, told.InAccessToken), groups),
			"id_token":     withGroups(withRoles(call.Session.IDToken.Claims.Extra, told.Roles, true), groups),
		}})
	}
	if h.exchange == nil {
		return c.SendStatus(fiber.StatusForbidden)
	}
	answer := h.exchange.Judge(c.UserContext(), payloadValue(call.Request.Payload["assertion"]), call.Request.ClientID)
	if answer.Err != nil {
		h.logger.Error("Token hook could not judge an assertion grant", zap.String("client_id", call.Request.ClientID), zap.Error(answer.Err))
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	if answer.Refuse != "" {
		h.logger.Warn("Token hook refused an assertion grant", zap.String("client_id", call.Request.ClientID), zap.String("reason", answer.Refuse))
		return c.SendStatus(fiber.StatusForbidden)
	}
	// A program that acts for a person has not got the person's roles.
	if _, acts := answer.Claims["act"]; asksRoles && !acts {
		answer.Claims = withRoles(answer.Claims, told.Roles, told.InAccessToken)
	}
	return c.JSON(fiber.Map{"session": fiber.Map{"access_token": answer.Claims}})
}

// saysRoles reports whether the session holds a claim roles. Without the scope
// that is one a backend stored before the claim was Authway's own, and nobody
// gave the person those roles: it is taken out.
func (r tokenHookRequest) saysRoles() bool {
	_, access := r.Session.Extra[approle.Scope]
	_, id := r.Session.IDToken.Claims.Extra[approle.Scope]
	return access || id
}

// rolesFor reads the roles of the user a token is about to be issued for.
// Nothing is told of a subject that is not a user of a tenant.
func (h *TokenHook) rolesFor(ctx context.Context, call tokenHookRequest) (approle.Told, error) {
	userID, err := uuid.Parse(call.Session.IDToken.Subject)
	if err != nil {
		return approle.Told{}, nil
	}
	id, err := h.tenantOf(call.Request.ClientID)
	if err != nil {
		return approle.Told{}, err
	}
	told, err := h.roles.Tell(ctx, id, userID, call.Request.ClientID, call.Request.Audience)
	if call.firstTokensSayRoles() {
		// The call names no audience to judge by; the consent did.
		_, told.InAccessToken = call.Session.Extra[approle.Scope]
	}
	return told, err
}

// tenantOf is the tenant the client is registered in, whose accounts it signs in.
func (h *TokenHook) tenantOf(clientID string) (uuid.UUID, error) {
	tenantID, _, err := h.clients.Registration(clientID)
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.Parse(tenantID)
}

// groupsFor reads what a token about to be issued says of the user's groups.
// When they cannot be read it says nothing of them, as a sign-in does: an
// application can tell that from a person who is in none, and groups from
// before are not repeated.
func (h *TokenHook) groupsFor(ctx context.Context, call tokenHookRequest) map[string]any {
	userID, err := uuid.Parse(call.Session.IDToken.Subject)
	if err != nil {
		return nil
	}
	tenantID, err := h.tenantOf(call.Request.ClientID)
	var groups map[string]any
	if err == nil {
		groups, err = h.groups(ctx, tenantID, userID)
	}
	if err != nil {
		h.logger.Error("Token hook could not read a user's groups", zap.String("client_id", call.Request.ClientID), zap.String("user_id", userID.String()), zap.Error(err))
		return nil
	}
	return groups
}

// saysGroups reports whether the session says anything of the user's groups.
// Without the scope that is a claim a backend stored before the names were
// Authway's own: it is taken out.
func (r tokenHookRequest) saysGroups() bool {
	for _, name := range groupClaimNames {
		if _, says := r.Session.Extra[name]; says {
			return true
		}
		if _, says := r.Session.IDToken.Claims.Extra[name]; says {
			return true
		}
	}
	return false
}

// firstTokensSayGroups is firstTokensSayRoles for the user's groups, which the
// consent puts into both tokens.
func (r tokenHookRequest) firstTokensSayGroups() bool {
	return len(r.Request.Scopes) == 0 && !slices.Contains(r.Request.GrantTypes, "refresh_token") && r.saysGroups()
}

// groupClaimNames are the claims that speak of a user's groups; a token has
// one of them or neither (group.Store.Claims).
var groupClaimNames = []string{"groups", "groups_overage"}

// withGroups returns claims that say this of the user's groups, and nothing
// they said before.
func withGroups(said, groups map[string]any) map[string]any {
	out := maps.Clone(said)
	if out == nil {
		out = map[string]any{}
	}
	for _, name := range groupClaimNames {
		delete(out, name)
	}
	maps.Copy(out, groups)
	return out
}

// firstTokensSayRoles reports whether the call exchanges a code whose tokens
// say the user's roles. The authorization server tells the hook neither the
// scopes nor the audience granted then, so what the consent put into the
// session says it (AuthHandler.TellsRoles); the roles themselves are read anew.
func (r tokenHookRequest) firstTokensSayRoles() bool {
	if len(r.Request.Scopes) > 0 || slices.Contains(r.Request.GrantTypes, "refresh_token") {
		return false
	}
	_, says := r.Session.IDToken.Claims.Extra[approle.Scope]
	return says
}

// withRoles returns claims with these roles in place of any they had; without
// any when they are not to be said.
func withRoles(said map[string]any, roles []string, say bool) map[string]any {
	out := maps.Clone(said)
	if out == nil {
		out = map[string]any{}
	}
	delete(out, "roles")
	if say && roles != nil {
		out["roles"] = roles
	}
	return out
}

// sessionID is the login session the token is issued in, "" for none.
func (r tokenHookRequest) sessionID() string {
	if id, _ := r.Session.Extra[sessionClaim].(string); id != "" {
		return id
	}
	id, _ := r.Session.IDToken.Claims.Extra[sessionClaim].(string)
	return id
}

// grantEnds is when the last token of the grant runs out. The authorization
// server names no scopes when a code is exchanged, so whether there will be a
// refresh token is judged by what was asked for.
func (r tokenHookRequest) grantEnds(now time.Time) time.Time {
	kind := "access_token"
	if slices.ContainsFunc(append(slices.Clone(r.Request.Scopes), r.Request.Asked...), func(s string) bool { return s == "offline_access" || s == "offline" }) {
		kind = "refresh_token"
	}
	if ends := r.Session.IDToken.ExpiresAt[kind]; ends.After(now) {
		return ends
	}
	// It does not say, or the token never runs out.
	return now.AddDate(10, 0, 0)
}

// sessionEnds is when a login session is over at the latest. Its applications are
// told of a sign-out then still, also one whose tokens ran out long before.
func (h *TokenHook) sessionEnds(sessionID, userID string, now time.Time) time.Time {
	a, _ := h.authentications.Lookup(sessionID, userID)
	if !a.Ends.IsZero() && a.Slides == 0 {
		return a.Ends
	}
	return now.Add(recordedFor(a))
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// recordGrant writes down in which session the grant was made (RecordsGrants).
func (h *TokenHook) recordGrant(ctx context.Context, call tokenHookRequest) error {
	user, err := uuid.Parse(call.Session.IDToken.Subject)
	session := call.sessionID()
	if h.grants == nil || err != nil || session == "" || call.Session.ConsentID == "" {
		return nil
	}
	browser, err := h.authentications.BrowserOf(session)
	if err != nil {
		return err
	}
	return h.grants.Record(ctx, sessiongrant.Grant{
		ConsentID: call.Session.ConsentID, SessionID: session, BrowserID: browser, UserID: user,
		ClientID: call.Request.ClientID, EndsAt: latest(call.grantEnds(time.Now()), h.sessionEnds(session, user.String(), time.Now())),
	})
}

// refreshesEnded reports whether the call refreshes a token whose session has
// ended. The token ended with it, unless it was missed
// (AuthenticationStore.EndedFor).
func (h *TokenHook) refreshesEnded(call tokenHookRequest) (bool, error) {
	if !slices.Contains(call.Request.GrantTypes, "refresh_token") {
		return false, nil
	}
	return h.authentications.EndedFor(call.sessionID(), call.Session.IDToken.Subject, func(asking string) (bool, error) {
		return stayingSignedIn(h.clients, asking)(call.Request.ClientID)
	})
}

// outdatedSignIn reports whether the call exchanges the code of a sign-in that
// no longer counts (RefusesOutdatedSignIns).
func (h *TokenHook) outdatedSignIn(call tokenHookRequest) bool {
	if h.users == nil || slices.Contains(call.Request.GrantTypes, "refresh_token") {
		return false
	}
	sessionID := call.sessionID()
	id, err := uuid.Parse(call.Session.IDToken.Subject)
	if sessionID == "" || err != nil {
		return false
	}
	u, err := h.users.GetByID(id)
	if err != nil {
		h.logger.Warn("Token hook refused a code: its user cannot be read", zap.String("user_id", id.String()), zap.Error(err))
		return true
	}
	stale, err := h.authentications.Outdated(sessionID, u)
	if err != nil {
		h.logger.Error("Token hook refused a code", zap.Error(err))
		return true
	}
	if stale || !u.Active {
		h.logger.Warn("Token hook refused a code: the sign-in is outdated", zap.String("user_id", id.String()), zap.Bool("active", u.Active))
		return true
	}
	return false
}

// clientToken adds the client's tenant to its own token. A token without it
// would not be one the contract describes (JwtClientAccessToken), so when the
// registration cannot be read the token is refused.
//
// So is a token for no resource server of a client that is registered for some:
// the token endpoint fills those in (withRegisteredAudience), so the request
// went to the authorization server's own address instead, and every resource
// server would refuse what it got there without saying why.
func (h *TokenHook) clientToken(c *fiber.Ctx, clientID string, audience []string) error {
	// Its subject is its client_id, and resource servers tell it from a
	// user's token by that: one in the form of a user's id is not issued,
	// whenever it was registered.
	if _, err := uuid.Parse(clientID); err == nil {
		h.logger.Warn("Token hook refused a client token: the client_id has the form of a user's id", zap.String("client_id", clientID))
		return c.SendStatus(fiber.StatusForbidden)
	}
	tenantID, registered, err := h.clients.Registration(clientID)
	if err != nil {
		h.logger.Error("Token hook could not read the client's tenant", zap.String("client_id", clientID), zap.Error(err))
		return c.SendStatus(fiber.StatusForbidden)
	}
	if len(registered) > 0 && len(audience) == 0 {
		h.logger.Warn("Token hook refused a client token for no resource server: it was asked for past the token endpoint discovery names", zap.String("client_id", clientID))
		return c.SendStatus(fiber.StatusForbidden)
	}
	said := fiber.Map{"tenant_id": tenantID}
	// A machine-to-machine client's token carries what the tenant's service
	// attached to it (they nest under ext) — and is not issued once the client
	// is revoked or past its end.
	if machines, ok := h.clients.(machineRegistrations); ok {
		mc, err := machines.Machine(clientID)
		switch {
		case err == nil:
			allowed, aErr := machines.Allowed(c.UserContext(), mc)
			if aErr != nil {
				h.logger.Error("Token hook could not read what the tenant allows", zap.String("client_id", clientID), zap.Error(aErr))
				return c.SendStatus(fiber.StatusForbidden)
			}
			if !mc.Usable(time.Now()) || !allowed {
				h.logger.Warn("Token hook refused a machine-to-machine client's token: it is revoked, past its end or no longer covered by what the tenant allows", zap.String("client_id", clientID))
				return c.SendStatus(fiber.StatusForbidden)
			}
			for k, v := range mc.Metadata {
				// One attached before the name became Authway's own is not said.
				if !claims.IsReserved(k) {
					said[k] = v
				}
			}
		case errors.Is(err, m2m.ErrNotFound):
		default:
			h.logger.Error("Token hook could not read a machine-to-machine client", zap.String("client_id", clientID), zap.Error(err))
			return c.SendStatus(fiber.StatusForbidden)
		}
	}
	return c.JSON(fiber.Map{"session": fiber.Map{"access_token": said}})
}

// payloadValue reads a request parameter the authorization server passes on
// as a string or as a list of strings.
func payloadValue(raw json.RawMessage) string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil && len(many) > 0 {
		return many[0]
	}
	return ""
}

func (h *TokenHook) accepts(presented []byte) bool {
	ok := false
	for _, k := range h.keys {
		if subtle.ConstantTimeCompare(presented, k) == 1 {
			ok = true
		}
	}
	return ok
}
