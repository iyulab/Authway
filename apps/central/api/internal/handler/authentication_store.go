package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/user"
)

// authenticationTTL bounds how long what is recorded of a session is kept: as
// long as the session can last, since one nothing is recorded of cannot be
// told to be outdated (see Outdated).
const authenticationTTL = keepSignedInFor

// recordedFor is how long what is recorded of a session is kept.
func recordedFor(a Authentication) time.Duration {
	if a.Slides > 0 {
		return longestSlidingSession
	}
	return authenticationTTL
}

// Authentication is when and how the user of a browser session last proved
// who they are.
type Authentication struct {
	At time.Time
	// Methods are Authentication Method Reference values (the amr claim).
	Methods []string
	// Slides is how long the session lasts from each use of it; zero for one
	// that ends when the sign-in said.
	Slides time.Duration
	// Ends is when the session is over; zero for one recorded before this was
	// kept.
	Ends time.Time
}

// over reports whether the session has ended. The authorization server leaves
// that to the browser, which drops the session's cookie then: one copied from
// it goes on being accepted. So a session nothing is known of (the zero
// Authentication) is over: what is recorded of one is gone some time after
// its end. One whose end was not kept ends when the longest would.
func (a Authentication) over(now time.Time) bool {
	ends := a.Ends
	if ends.IsZero() {
		ends = a.At.Add(keepSignedInFor)
	}
	return !now.Before(ends)
}

// AuthenticationStore remembers a user's last authentication in a browser
// session, keyed by the authorization server's session id and the user: someone
// else signing in on the same browser says nothing about this user, and must
// not make their session last.
//
// A session is reused without signing in again (single sign-on), so the time
// a token was issued says nothing about when, or how, its holder last
// authenticated. Tokens carry that as auth_time and amr, and an operation
// that must not run on a long-lived or stolen session — deleting the account
// — checks the time. The authorization server keeps both but hands neither to
// the steps where Authway sets a token's claims; hence this store.
type AuthenticationStore struct {
	store  ephemeral.Store
	prefix string
}

func NewAuthenticationStore(store ephemeral.Store) *AuthenticationStore {
	// The prefix predates the methods; it stays so that sessions recorded
	// before keep their authentication time.
	return &AuthenticationStore{store: store, prefix: "auth_time:"}
}

type storedAuthentication struct {
	At      int64    `json:"at"`
	Methods []string `json:"amr,omitempty"`
	Slides  int64    `json:"slides,omitempty"` // seconds
	Ends    int64    `json:"ends,omitempty"`
}

func (s *AuthenticationStore) key(sessionID, userID string) string {
	return s.prefix + sessionID + ":" + userID
}

// Record notes how the user authenticated in the session.
func (s *AuthenticationStore) Record(sessionID, userID string, a Authentication) {
	if s == nil || s.store == nil || sessionID == "" {
		return
	}
	kept := storedAuthentication{At: a.At.Unix(), Methods: a.Methods, Slides: int64(a.Slides.Seconds())}
	if !a.Ends.IsZero() {
		kept.Ends = a.Ends.Unix()
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return
	}
	s.store.SetValue(context.Background(), s.key(sessionID, userID), string(raw), recordedFor(a))
}

// Lookup returns the user's last authentication in the session, if known.
func (s *AuthenticationStore) Lookup(sessionID, userID string) (Authentication, bool) {
	if s == nil || s.store == nil || sessionID == "" {
		return Authentication{}, false
	}
	raw, ok, err := s.store.Value(context.Background(), s.key(sessionID, userID))
	if err == nil && !ok {
		// Recorded before records were kept by user.
		// TODO: remove once 0.21.0 is a month old — these last 30 days.
		raw, ok, err = s.store.Value(context.Background(), s.prefix+sessionID)
	}
	if err != nil || !ok {
		return Authentication{}, false
	}
	var stored storedAuthentication
	if err := json.Unmarshal([]byte(raw), &stored); err != nil || stored.At == 0 {
		// A record written before methods were kept is the time alone.
		unix, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return Authentication{}, false
		}
		return Authentication{At: time.Unix(unix, 0)}, true
	}
	a := Authentication{At: time.Unix(stored.At, 0), Methods: stored.Methods, Slides: time.Duration(stored.Slides) * time.Second}
	if stored.Ends != 0 {
		a.Ends = time.Unix(stored.Ends, 0)
	}
	return a, true
}

// credentialsKey names what one user's sign-ins in a session rest on. By user
// too: another person signing in on the same browser does not replace it.
func (s *AuthenticationStore) credentialsKey(sessionID, userID string) string {
	return "session_credentials:" + sessionID + ":" + userID
}

// RecordCredentials notes the credentials u signed in to the session with (or
// keeps it with, having just replaced them), for Outdated. a is the session's
// authentication, which says how long the session can last.
func (s *AuthenticationStore) RecordCredentials(sessionID string, u *user.User, a Authentication) error {
	if s == nil || s.store == nil || sessionID == "" {
		return nil
	}
	return s.store.SetValue(context.Background(), s.credentialsKey(sessionID, u.ID.String()), u.CredentialState(), recordedFor(a))
}

// Outdated reports whether u's password was replaced, or their address first
// proved, since they signed in to the session.
//
// Both end the user's sessions. But the authorization server opens a session,
// and issues a code, only when the browser follows the answer to the login or
// the consent: an answer held back until after the sessions ended would open
// one that nothing ends. So the steps after a sign-in ask again. A session
// nothing is recorded of is not outdated.
func (s *AuthenticationStore) Outdated(sessionID string, u *user.User) (bool, error) {
	if s == nil || s.store == nil || sessionID == "" {
		return false, nil
	}
	state, ok, err := s.store.Value(context.Background(), s.credentialsKey(sessionID, u.ID.String()))
	if err != nil {
		return false, fmt.Errorf("failed to read what a session rests on: %w", err)
	}
	return ok && outdated(state, u), nil
}

// acceptAuthenticatedLogin accepts a login request for a user who has just
// authenticated — by password, second factor, emailed link or social
// provider — and records when and how (body.AMR) against the browser session.
// Accepting a request because the session is being reused must not come
// through here.
//
// slides is how long the session lasts from each use of it, zero for one that
// ends when body says.
//
// clientID is the client the flow was for, "" when the request could not be
// read first.
func acceptAuthenticatedLogin(hc *hydra.Client, store *AuthenticationStore, challenge string, u *user.User, slides time.Duration, body *hydra.AcceptLoginRequest) (resp *hydra.LoginResponse, clientID string, err error) {
	// The request can no longer be read once it has been accepted.
	sessionID := ""
	if req, err := hc.GetLoginRequest(challenge); err == nil {
		sessionID = req.SessionID
		if req.Client != nil {
			clientID = req.Client.ClientID
		}
	}
	if err := store.RecordCredentials(sessionID, u, Authentication{Slides: slides}); err != nil {
		return nil, clientID, fmt.Errorf("failed to record what a session rests on: %w", err)
	}
	resp, err = hc.AcceptLoginRequest(challenge, body)
	if err == nil {
		now := time.Now()
		opened := Authentication{At: now, Methods: body.AMR, Slides: slides}
		if body.RememberFor > 0 {
			opened.Ends = now.Add(time.Duration(body.RememberFor) * time.Second)
		}
		store.Record(sessionID, u.ID.String(), opened)
	}
	return resp, clientID, err
}

// sessionClaim names, in an access token's session data, the login session
// the token was issued in. The API reads it back by introspection to tell
// "this session" from the user's others; it is not part of the token contract.
const sessionClaim = "sid"

// withSession returns claims for an access token with what is known of the
// login session it is issued in: the session's id, and auth_time when the
// session's authentication time is known. The map it is given is left
// untouched: the same claims may also go into the ID token, whose sid and
// auth_time the authorization server sets itself.
func withSession(claims map[string]any, store *AuthenticationStore, sessionID, userID string) map[string]any {
	out := make(map[string]any, len(claims)+2)
	for k, v := range claims {
		out[k] = v
	}
	if sessionID != "" {
		out[sessionClaim] = sessionID
	}
	if a, ok := store.Lookup(sessionID, userID); ok {
		out["auth_time"] = a.At.Unix()
	}
	return out
}
