package handler

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"authway/apps/central/api/internal/hydra"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

const (
	// engineSessionCookie is the authorization server's session cookie; in its
	// development mode the name ends in "_dev".
	engineSessionCookie = "ory_hydra_session"
	// engineCookiePrefix begins the name of every cookie of the authorization
	// server. Those that are not the session tie one request to the browser.
	engineCookiePrefix = "ory_hydra_"
	tenantSessionName  = "authway_session_"
	// signOutAllName holds which sign-out this browser was asked to confirm
	// when it named no application, until its end.
	signOutAllName = "authway_sign_out_all"
	// maxTenantSessions bounds the cookies a browser sends with every request.
	maxTenantSessions = 10
	// signOutTime bounds a sign-out, which asks about every session.
	signOutTime = 20 * time.Second
)

// SessionFront stands in front of the authorization server's browser
// endpoints, at the issuer's address, and gives a browser one session per
// tenant (dev-docs/tenant-sessions.md). The authorization server knows one
// session cookie; the front keeps one of them for each tenant, under a name of
// the tenant, and sends the one of the requesting client's tenant and no other.
// It moves the cookies and never makes, reads or changes one.
//
// It is inert until a deployment routes the issuer's paths to this API.
type SessionFront struct {
	engine   string
	consent  string
	secure   bool
	tenants  ClientRegistrations
	sessions BrowserSessions
	signOuts SignOutRecorder
	errorURL string
	http     *http.Client
	logger   *zap.Logger
	now      func() time.Time
}

// BrowserSessions ends the session a browser holds, by the sign-out the
// authorization server opened for it.
type BrowserSessions interface {
	GetLogoutRequest(challenge string) (*hydra.LogoutRequest, error)
	SignOutSession(subject, sessionID, asking string, stays func(clientID string) (bool, error)) error
}

// NewSessionFront returns a SessionFront for the authorization server reached
// at engineURL — an address that does not come back here — whose public
// address is issuer. apiURL is this API's own: where the authorization server
// asks for consent.
func NewSessionFront(engineURL, issuer, apiURL, errorURL string, tenants ClientRegistrations, sessions BrowserSessions, signOuts SignOutRecorder, logger *zap.Logger) *SessionFront {
	return &SessionFront{
		engine:   strings.TrimRight(engineURL, "/"),
		consent:  strings.TrimRight(apiURL, "/") + "/flows/consent",
		secure:   strings.HasPrefix(issuer, "https://"),
		tenants:  tenants,
		sessions: sessions,
		signOuts: signOuts,
		errorURL: errorURL,
		http: &http.Client{
			Timeout: 30 * time.Second,
			// A request here may carry a verifier that works once. A connection
			// that is not reused is never one the client sends again on.
			Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		logger: logger,
		now:    time.Now,
	}
}

// Authorize serves GET and POST /oauth2/auth, and the step after a device's
// code is confirmed (GET /oauth2/device/verify), at the issuer's address.
func (h *SessionFront) Authorize(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	query, values, err := authorizationRequest(c)
	if err != nil {
		return h.refuse(c, "invalid_request", "The authorization request could not be read.")
	}
	if c.Method() == fiber.MethodPost {
		// A request posted from another site carries no SameSite=Lax cookie; the
		// GET the browser makes next does.
		return c.Redirect(c.Path()+"?"+query, fiber.StatusSeeOther)
	}

	tenant := ""
	if clientID := values.Get("client_id"); clientID != "" {
		var known bool
		tenant, known, err = clientTenant(h.tenants, clientID)
		if err != nil {
			// Going on without the session would tell the application that nobody
			// is signed in.
			h.logger.Error("The tenant of an authorization request could not be read", zap.String("client_id", clientID), zap.Error(err))
			return h.refuse(c, "temporarily_unavailable", "The request could not be answered just now; try again.")
		}
		if !known {
			tenant = ""
		}
	}

	jar := readBrowserCookies(c.Get(fiber.HeaderCookie), h.secure)
	session := ""
	// The step that ends a sign-in or a consent knows its session from the
	// flow. A session sent along could only be the one of a tenant whose client
	// someone put in the address, to be ended there.
	if tenant != "" && !endsAStep(values) {
		session = jar.session(tenant)
	}

	resp, err := h.ask(c, c.Path(), query, jar.forEngine(session))
	if err != nil {
		h.logger.Error("The authorization server did not answer", zap.Error(err))
		return h.refuse(c, "temporarily_unavailable", "The request could not be answered just now; try again.")
	}
	defer resp.Body.Close()

	for _, cookie := range resp.Cookies() {
		if !isEngineSession(cookie.Name) {
			h.passCookie(c, cookie)
			continue
		}
		if tenant == "" {
			continue
		}
		if cookie.MaxAge < 0 || cookie.Value == "" {
			// It ends the session that was sent, or one it could not find; or
			// the sign-in just made is not to be remembered, and whoever was
			// signed in before is not signed in any more either.
			if session != "" || h.asksForConsent(resp.Header.Get(fiber.HeaderLocation)) && jar.session(tenant) != "" {
				h.expire(c, h.sessionName(tenant))
			}
			continue
		}
		// The authorization server saves a session before it checks that the
		// request is still the client's that started it. Only once it goes on
		// to ask for consent has it checked.
		if h.asksForConsent(resp.Header.Get(fiber.HeaderLocation)) {
			h.keep(c, jar, tenant, cookie)
		}
	}
	return h.answer(c, resp)
}

// SignOut serves GET and POST /oauth2/sessions/logout at the issuer's address.
//
// A sign-out that names a token (id_token_hint) ends the session the token
// names, whichever cookie comes with it. One that names nothing means this
// browser: after one confirmation every tenant's session in it ends.
func (h *SessionFront) SignOut(c *fiber.Ctx) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	query, values, err := authorizationRequest(c)
	if err != nil {
		return h.refuse(c, "invalid_request", "The sign-out request could not be read.")
	}
	if c.Method() == fiber.MethodPost {
		return c.Redirect(c.Path()+"?"+query, fiber.StatusSeeOther)
	}

	ctx, cancel := context.WithTimeout(c.UserContext(), signOutTime)
	defer cancel()
	c.SetUserContext(ctx)

	jar := readBrowserCookies(c.Get(fiber.HeaderCookie), h.secure)
	finishing := values.Get("logout_verifier") != ""
	all := !finishing && values.Get("id_token_hint") == ""
	sessions := jar.newestFirst()

	// There is nowhere to hand the state back to without an address to return
	// to. The authorization server would refuse the request for it, and leave
	// signed in someone who asked to be signed out.
	if all && values.Get("post_logout_redirect_uri") == "" && values.Has("state") {
		values.Del("state")
		query = values.Encode()
	}

	// The authorization server confirms the sign-out of one session: the newest
	// that is still alive. Confirming it ends that person's sessions; the step
	// after it has nothing left to look for.
	session := ""
	if all {
		session, err = h.firstAlive(c, sessions)
		if err != nil {
			// Going on would show someone who is still signed in the page that
			// says they are not.
			h.logger.Error("The sessions of a sign-out could not be read", zap.Error(err))
			return h.refuse(c, "temporarily_unavailable", "The request could not be answered just now; try again.")
		}
	}
	resp, err := h.ask(c, c.Path(), query, jar.forEngine(session))
	if err != nil {
		h.logger.Error("The authorization server did not answer a sign-out", zap.Error(err))
		return h.refuse(c, "temporarily_unavailable", "The request could not be answered just now; try again.")
	}
	defer resp.Body.Close()
	for _, cookie := range resp.Cookies() {
		if !isEngineSession(cookie.Name) {
			h.passCookie(c, cookie)
		}
	}

	switch challenge := signOutChallenge(resp); {
	case all && challenge != "":
		h.setCookie(c, &http.Cookie{Name: h.name(signOutAllName), Value: challenge, MaxAge: 3600})
	case !finishing:
		h.expire(c, h.name(signOutAllName))
	case h.confirmed(jar.signOutAll):
		for _, session := range sessions {
			h.end(c, session)
		}
		for _, name := range jar.sessionNames() {
			h.expire(c, name)
		}
		h.expire(c, h.name(signOutAllName))
	}
	return h.answer(c, resp)
}

// confirmed reports whether the sign-out this browser was asked about went
// through: the authorization server has used it up. The address alone proves
// nothing — any page can send a browser to it, with any verifier.
func (h *SessionFront) confirmed(challenge string) bool {
	if challenge == "" {
		return false
	}
	_, err := h.sessions.GetLogoutRequest(challenge)
	return errors.Is(err, hydra.ErrFlowExpired)
}

// signOutChallenge is the sign-out the authorization server asks to confirm,
// "" when it asks nothing.
func signOutChallenge(resp *http.Response) string {
	to, err := url.Parse(resp.Header.Get(fiber.HeaderLocation))
	if err != nil {
		return ""
	}
	return to.Query().Get("logout_challenge")
}

// firstAlive is the first of sessions the authorization server still knows,
// "" when it knows none of them. An error says that one could not be read and
// none of the others is alive.
func (h *SessionFront) firstAlive(c *fiber.Ctx, sessions []string) (string, error) {
	var unread error
	for _, session := range sessions {
		request, err := h.signOutRequestOf(c, session)
		if request != nil {
			return session, nil
		}
		unread = cmp.Or(unread, err)
	}
	return "", unread
}

// signOutRequestOf opens a sign-out for a session and reads whose it is; nil
// when the session has ended.
func (h *SessionFront) signOutRequestOf(c *fiber.Ctx, session string) (*hydra.LogoutRequest, error) {
	resp, err := h.ask(c, "/oauth2/sessions/logout", "", []string{session})
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if challenge := signOutChallenge(resp); challenge != "" {
		return h.sessions.GetLogoutRequest(challenge)
	}
	if to, err := url.Parse(resp.Header.Get(fiber.HeaderLocation)); err != nil || resp.StatusCode != http.StatusFound || to.Query().Has("error") {
		return nil, fmt.Errorf("the authorization server answered %d and named no sign-out", resp.StatusCode)
	}
	return nil, nil
}

// end signs out the person of one session of the browser, as the sign-out
// screen does. They asked to be signed out: a session that cannot be ended does
// not keep the others from ending.
func (h *SessionFront) end(c *fiber.Ctx, session string) {
	request, err := h.signOutRequestOf(c, session)
	if err != nil {
		h.logger.Error("A session was not ended: signing out of every application in the browser", zap.Error(err))
	}
	if request == nil || request.Subject == "" {
		return
	}
	logBestEffortRevocation(h.logger, "Signing out of every application in the browser", request.Subject,
		h.sessions.SignOutSession(request.Subject, request.SessionID, "", stayingSignedIn(h.tenants, "")))
	if h.signOuts != nil {
		h.signOuts.RecordSignOut(c, request.Subject, "", false)
	}
}

// ask sends a browser's request on: only the headers the authorization server
// reads, and only the cookies chosen for it. Nothing the caller says about
// where the request came from goes along.
func (h *SessionFront) ask(c *fiber.Ctx, path, query string, cookies []string) (*http.Response, error) {
	target := h.engine + path
	if query != "" {
		target += "?" + query
	}
	req, err := http.NewRequestWithContext(c.UserContext(), http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{fiber.HeaderAccept, fiber.HeaderAcceptLanguage, fiber.HeaderUserAgent} {
		if value := c.Get(name); value != "" {
			req.Header.Set(name, value)
		}
	}
	if len(cookies) > 0 {
		req.Header.Set(fiber.HeaderCookie, strings.Join(cookies, "; "))
	}
	resp, err := h.http.Do(req)
	// The error of a client names the whole address, and what is in it — a
	// token, a verifier — does not belong in a log.
	var failed *url.Error
	if errors.As(err, &failed) {
		err = failed.Err
	}
	return resp, err
}

// answer passes the authorization server's answer back as it is: a redirect,
// an error, or a page that posts the result to the application.
func (h *SessionFront) answer(c *fiber.Ctx, resp *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		h.logger.Error("The authorization server's answer broke off", zap.Error(err))
		return h.refuse(c, "temporarily_unavailable", "The request could not be answered just now; try again.")
	}
	for _, name := range []string{fiber.HeaderLocation, fiber.HeaderContentType} {
		if value := resp.Header.Get(name); value != "" {
			c.Set(name, value)
		}
	}
	return c.Status(resp.StatusCode).Send(body)
}

func (h *SessionFront) refuse(c *fiber.Ctx, code, description string) error {
	q := url.Values{"error": {code}, "error_description": {description}}
	return c.Redirect(h.errorURL+"?"+q.Encode(), fiber.StatusSeeOther)
}

// asksForConsent reports whether location is this API's consent entry, opened
// by the authorization server. An error is never: it goes to an address of the
// client's, which may look like anything.
func (h *SessionFront) asksForConsent(location string) bool {
	address, query, _ := strings.Cut(location, "?")
	values, err := url.ParseQuery(query)
	return err == nil && address == h.consent && values.Has("consent_challenge") && !values.Has("error")
}

// endsAStep reports whether an authorization request ends a sign-in or a
// consent: it carries the verifier of one, in the address or among the claims
// of a request object, which the authorization server reads as if they were
// there. A request object that cannot be read counts.
func endsAStep(values url.Values) bool {
	verifiers := []string{"login_verifier", "consent_verifier"}
	for _, name := range verifiers {
		if strings.TrimSpace(values.Get(name)) != "" {
			return true
		}
	}
	if values.Get("request_uri") != "" {
		return true
	}
	object := values.Get("request")
	if object == "" {
		return false
	}
	parts := strings.Split(object, ".")
	if len(parts) != 3 {
		return true
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return true
	}
	for _, name := range verifiers {
		if _, has := claims[name]; has {
			return true
		}
	}
	return false
}

// name is a cookie's name here. With "__Host-" a browser takes it only from
// this very host, over https: no neighbouring subdomain can plant one.
func (h *SessionFront) name(base string) string {
	if h.secure {
		return "__Host-" + base
	}
	return base
}

func (h *SessionFront) sessionName(tenant string) string { return h.name(tenantSessionName + tenant) }

// keep stores the session the authorization server gave as the tenant's, with
// the lifetime it gave, and lets go of the oldest beyond maxTenantSessions.
// What is let go only leaves this browser; it ends when it was to end.
func (h *SessionFront) keep(c *fiber.Ctx, jar *browserCookies, tenant string, cookie *http.Cookie) {
	stamped := strconv.FormatInt(h.now().Unix(), 10) + "." + cookie.Name + "=" + cookie.Value
	h.setCookie(c, &http.Cookie{Name: h.sessionName(tenant), Value: stamped, MaxAge: cookie.MaxAge, Expires: cookie.Expires, SameSite: cookie.SameSite})
	others := slices.DeleteFunc(slices.Clone(jar.tenantSessions), func(s tenantSession) bool { return s.name == h.sessionName(tenant) })
	for len(others) >= maxTenantSessions {
		oldest := others[len(others)-1]
		others = others[:len(others)-1]
		h.expire(c, oldest.name)
	}
}

func (h *SessionFront) expire(c *fiber.Ctx, name string) {
	h.setCookie(c, &http.Cookie{Name: name, MaxAge: -1})
}

func (h *SessionFront) setCookie(c *fiber.Ctx, cookie *http.Cookie) {
	cookie.Path = "/"
	cookie.HttpOnly = true
	if cookie.SameSite == 0 {
		cookie.SameSite = http.SameSiteLaxMode
	}
	cookie.Secure = h.secure
	c.Response().Header.Add(fiber.HeaderSetCookie, cookie.String())
}

// passCookie hands on a cookie that ties one request to the browser, as the
// authorization server made it.
func (h *SessionFront) passCookie(c *fiber.Ctx, cookie *http.Cookie) {
	c.Response().Header.Add(fiber.HeaderSetCookie, cookie.Raw)
}

func isEngineSession(name string) bool {
	return name == engineSessionCookie || name == engineSessionCookie+"_dev"
}

// tenantSession is one tenant's session as the browser holds it.
type tenantSession struct {
	name   string
	since  int64
	engine string // name=value, as the authorization server knows it
}

// browserCookies are the cookies of a request the front knows.
type browserCookies struct {
	tenantSessions []tenantSession // newest first
	plain          []string        // the authorization server's own session, from its own address
	binding        []string
	signOutAll     string // the sign-out to be confirmed
	secure         bool
}

// readBrowserCookies reads a Cookie header. A name that comes twice was set
// from two places, and which one is ours cannot be told: neither counts.
func readBrowserCookies(header string, secure bool) *browserCookies {
	jar := &browserCookies{secure: secure}
	prefix := ""
	if secure {
		prefix = "__Host-"
	}
	seen := map[string]int{}
	var pairs [][2]string
	for part := range strings.SplitSeq(header, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok {
			seen[name]++
			pairs = append(pairs, [2]string{name, value})
		}
	}
	for _, pair := range pairs {
		name, value := pair[0], pair[1]
		switch {
		case isEngineSession(name):
			if seen[name] == 1 {
				jar.plain = append(jar.plain, name+"="+value)
			}
		case strings.HasPrefix(name, engineCookiePrefix):
			jar.binding = append(jar.binding, name+"="+value)
		case seen[name] > 1:
		case name == prefix+signOutAllName:
			jar.signOutAll = value
		case strings.HasPrefix(name, prefix+tenantSessionName):
			stamp, engine, ok := strings.Cut(value, ".")
			since, err := strconv.ParseInt(stamp, 10, 64)
			engineName, _, named := strings.Cut(engine, "=")
			if ok && err == nil && named && isEngineSession(engineName) {
				jar.tenantSessions = append(jar.tenantSessions, tenantSession{name, since, engine})
			}
		}
	}
	slices.SortStableFunc(jar.tenantSessions, func(a, b tenantSession) int { return cmp.Compare(b.since, a.since) })
	return jar
}

// session is the tenant's session, "" when the browser holds none.
func (b *browserCookies) session(tenant string) string {
	prefix := ""
	if b.secure {
		prefix = "__Host-"
	}
	for _, s := range b.tenantSessions {
		if s.name == prefix+tenantSessionName+tenant {
			return s.engine
		}
	}
	return ""
}

// forEngine is the cookies to send: those that tie the request to the browser,
// and one session or none.
func (b *browserCookies) forEngine(session string) []string {
	cookies := slices.Clone(b.binding)
	if session != "" {
		cookies = append(cookies, session)
	}
	return cookies
}

// newestFirst is every session the browser holds, the one of the
// authorization server's own address last: a session from before the front, or
// of a request that went past it. No more than a browser is given: each costs
// questions to the authorization server.
func (b *browserCookies) newestFirst() []string {
	var all []string
	for _, s := range b.tenantSessions[:min(len(b.tenantSessions), maxTenantSessions)] {
		all = append(all, s.engine)
	}
	return append(all, b.plain...)
}

func (b *browserCookies) sessionNames() []string {
	var names []string
	for _, s := range b.tenantSessions {
		names = append(names, s.name)
	}
	for _, p := range b.plain {
		name, _, _ := strings.Cut(p, "=")
		names = append(names, name)
	}
	return names
}

// clientTenant reads the tenant of a client. known is false for a client nobody
// registered; an error says it could not be told.
func clientTenant(clients ClientRegistrations, clientID string) (tenant string, known bool, err error) {
	tenant, _, err = clients.Registration(clientID)
	if err == nil {
		return tenant, true, nil
	}
	if errors.Is(err, ErrNoSuchClient) {
		return "", false, nil
	}
	return "", false, err
}
