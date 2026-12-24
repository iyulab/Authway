package handler

import (
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	// defaultSessionTimeout is a tenant's session_timeout when it has none.
	defaultSessionTimeout = time.Hour

	// keepSignedInFor is how long a session lasts when the user asked to stay
	// signed in on the browser. It is also the longest the authorization
	// server keeps a session unless its own limit is raised.
	keepSignedInFor = 30 * 24 * time.Hour

	// autoConsentRememberedFor is how long a consent given on the user's
	// behalf — the client is registered to skip the question — is remembered.
	// It has to outlast the session: the authorization server answers a
	// silent request (prompt=none) with consent_required unless it finds a
	// remembered consent, whatever the client's registration says. It is
	// bounded so that turning skip_consent off takes effect.
	autoConsentRememberedFor = keepSignedInFor

	// longestSlidingSession is how long after the sign-in a session that goes
	// on while it is used ends all the same: a stolen one does not live for
	// as long as its thief uses it.
	longestSlidingSession = 180 * 24 * time.Hour
)

// SessionPolicy says how long the session a sign-in opens lasts.
//
// The authorization server has no session that ends with the browser: a
// sign-in is either not remembered at all or remembered for a set time. So
// every sign-in is remembered, for the tenant's session_timeout — or, when
// the user asked to stay signed in, for keepSignedInFor, which is also the
// most a session_timeout can ask for.
type SessionPolicy struct {
	// Timeout returns a tenant's session_timeout; zero or less means it has
	// none. A nil Timeout gives every tenant the default.
	Timeout func(tenantID uuid.UUID) time.Duration
	// Slides reports whether a tenant's sessions go on while they are used
	// (its sliding_sessions). A nil Slides leaves every session to end when
	// its sign-in said.
	Slides func(tenantID uuid.UUID) bool
}

// sliding is what a session opened now lasts from each use of it, or zero
// when it ends lifetime after the sign-in whether it is used or not.
func (p SessionPolicy) sliding(tenantID uuid.UUID, keepSignedIn bool) time.Duration {
	if p.Slides == nil || !p.Slides(tenantID) {
		return 0
	}
	return p.lifetime(tenantID, keepSignedIn)
}

// extension is how long from now a session lasts that is used now, or zero
// when using it changes nothing: it was not opened as a sliding one, the
// tenant no longer has those, it is over, or its last day has come.
func (p SessionPolicy) extension(tenantID uuid.UUID, a Authentication, now time.Time) time.Duration {
	if a.Slides <= 0 || a.over(now) || p.Slides == nil || !p.Slides(tenantID) {
		return 0
	}
	// Whole seconds are what the authorization server is told, and it takes
	// zero of them for a session without an end.
	return max(0, min(a.Slides, a.At.Add(longestSlidingSession).Sub(now)).Truncate(time.Second))
}

func (p SessionPolicy) lifetime(tenantID uuid.UUID, keepSignedIn bool) time.Duration {
	timeout := defaultSessionTimeout
	if p.Timeout != nil {
		if t := p.Timeout(tenantID); t > 0 {
			timeout = t
		}
	}
	if keepSignedIn || timeout > keepSignedInFor {
		return keepSignedInFor
	}
	return timeout
}

// askingForSignIn returns the authorization request at requestURL started
// again with prompt=login, which the authorization server answers with a login
// request that wants a sign-in instead of one that reuses the browser's
// session. It reports false when there is no request to start again from, or
// when the request already asks for a sign-in — starting it again would come
// back to the same place.
//
// A login request that reuses a session can only be accepted for that
// session's own user: accepted for anyone else, the authorization server drops
// the answer and sends the browser to sign in again. So when the session is of
// no use to the client and a person has to sign in, the sign-in has to be
// asked for on a request that does not reuse it.
func askingForSignIn(requestURL string) (string, bool) {
	u, err := url.Parse(requestURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	q := u.Query()
	prompts := strings.Fields(q.Get("prompt"))
	for _, p := range prompts {
		if p == "login" {
			return "", false
		}
	}
	q.Set("prompt", strings.Join(append(prompts, "login"), " "))
	u.RawQuery = q.Encode()
	return u.String(), true
}

// startAgain returns the address that starts the authorization request at
// requestURL over, "" when it is not one a browser can start over (a device
// sign-in goes on from a code already used).
//
// The authorization server ties a login or consent request to the browser with
// one cookie per client, so the request opened last takes the cookie from the
// ones before it: finishing an earlier one ends in request_forbidden at the
// application, whoever signs in. Only the browser knows it opened a later one.
func startAgain(requestURL string) string {
	u, err := url.Parse(requestURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || !strings.HasSuffix(u.Path, "/oauth2/auth") {
		return ""
	}
	return requestURL
}

// asksForNoPrompt reports whether the authorization request at requestURL
// carries prompt=none: the application wants an answer without the user being
// shown anything.
func asksForNoPrompt(requestURL string) bool {
	u, err := url.Parse(requestURL)
	if err != nil {
		return false
	}
	for _, p := range strings.Fields(u.Query().Get("prompt")) {
		if p == "none" {
			return true
		}
	}
	return false
}
