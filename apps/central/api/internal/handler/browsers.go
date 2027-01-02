package handler

import (
	"net/http"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
)

// browserCookieName is the cookie that names a browser.
const browserCookieName = "authway_browser_id"

// browserKnownFor is as long as browsers keep a cookie.
const browserKnownFor = 400 * 24 * time.Hour

// Browsers tells which login sessions are in one browser. A person who signs in
// again there — asked to by an application, or after the session ran out — gets
// a new session, and the authorization server does not say which one it
// replaces. The browser carries an id of its own that says nothing about who
// uses it.
type Browsers struct {
	hydra    *hydra.Client
	sessions *AuthenticationStore
	secure   bool
	logger   *zap.Logger
}

// NewBrowsers returns a Browsers; secure says that browsers reach the API over
// https.
func NewBrowsers(hydraClient *hydra.Client, sessions *AuthenticationStore, secure bool, logger *zap.Logger) *Browsers {
	return &Browsers{hydra: hydraClient, sessions: sessions, secure: secure, logger: logger}
}

func (b *Browsers) cookieName() string {
	if b.secure {
		return "__Host-" + browserCookieName
	}
	return browserCookieName
}

// Note records that the session of a login flow is in the browser that asks,
// and gives a browser without an id one. A failure does not keep anyone from
// signing in: a later sign-out then ends only what was given in its own session.
func (b *Browsers) Note(c *fiber.Ctx, flow string) {
	if b == nil || flow == "" {
		return
	}
	login, err := b.hydra.GetLoginRequest(flow)
	if err != nil || login.SessionID == "" {
		return // the step that follows says so
	}
	id, err := uuid.Parse(c.Cookies(b.cookieName()))
	if err != nil {
		// A request that does not carry the cookie, from inside another
		// site's page for one, is no other browser: the session is what the
		// browser holds. It gets the id again, in case it never kept it.
		known, err := b.sessions.BrowserOf(login.SessionID)
		if err != nil {
			b.logger.Error("Failed to read the browser of a session", zap.Error(err))
			return
		}
		if id, err = uuid.Parse(known); err != nil {
			id = uuid.New()
		}
	}
	if err := b.sessions.RecordBrowser(login.SessionID, id.String()); err != nil {
		b.logger.Error("Failed to note the browser of a session", zap.Error(err))
		return
	}
	if err := b.sessions.RecordDevice(login.SessionID, deviceOf(c.Get(fiber.HeaderUserAgent))); err != nil {
		b.logger.Error("Failed to note the device of a session", zap.Error(err)) // shown as unknown
	}
	cookie := &http.Cookie{
		Name: b.cookieName(), Value: id.String(), Path: "/", MaxAge: int(browserKnownFor.Seconds()),
		HttpOnly: true, Secure: b.secure, SameSite: http.SameSiteLaxMode,
	}
	c.Response().Header.Add(fiber.HeaderSetCookie, cookie.String())
}
