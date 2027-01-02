package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/tokenhash"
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

// RecordCredentials notes that u keeps the session with the credentials they
// have now, having just replaced them, for Outdated. a is the session's
// authentication, which says how long the session can last.
func (s *AuthenticationStore) RecordCredentials(sessionID string, u *user.User, a Authentication) error {
	if s == nil || s.store == nil || sessionID == "" {
		return nil
	}
	standing, err := s.Standing(u)
	if err != nil {
		return err
	}
	return s.recordStanding(sessionID, u, standing, a)
}

// recordStanding is RecordCredentials for a sign-in that began with standing.
func (s *AuthenticationStore) recordStanding(sessionID string, u *user.User, standing string, a Authentication) error {
	if s == nil || s.store == nil || sessionID == "" {
		return nil
	}
	return s.store.SetValue(context.Background(), s.credentialsKey(sessionID, u.ID.String()), standing, recordedFor(a))
}

func sessionsEndedKey(userID string) string { return "sessions_ended:" + userID }

// SessionsEnding notes that the sessions of a user end now, all but keep: what
// was begun before, and only becomes a session later, is Outdated from here on.
// It is hydra.Client's hook of that name, so no way of ending them passes it by.
func (s *AuthenticationStore) SessionsEnding(userID, keep string) error {
	mark, err := tokenhash.Generate()
	if err != nil {
		return err
	}
	// As long as what is recorded of any session: later there is nothing left
	// to compare it with.
	return s.store.SetValue(context.Background(), sessionsEndedKey(userID), mark+" "+keep, longestSlidingSession)
}

func sessionEndedKey(sessionID string) string { return "session_ended:" + sessionID }

// SessionEnding notes that one session ends now, at the request of the
// application asking ("" for none): a consent or a code of it that is still on
// its way is Outdated from here on, and what it was given is not refreshed
// (EndedFor). It is hydra.Client's hook of that name.
func (s *AuthenticationStore) SessionEnding(sessionID, asking string) error {
	return s.store.SetValue(context.Background(), sessionEndedKey(sessionID), "by "+asking, longestSlidingSession)
}

// EndedFor reports whether what a user was given in a session has ended: with
// all their sessions, or with this one. goesOn says whether it outlives a
// sign-out of its own session that the application asking requested.
//
// Ending a session ends its tokens too. This is for the ones that were missed:
// given before Authway knew in which session, or while the authorization server
// could not be reached.
func (s *AuthenticationStore) EndedFor(sessionID, userID string, goesOn func(asking string) (bool, error)) (bool, error) {
	if s == nil || s.store == nil || sessionID == "" {
		return false, nil
	}
	by, ended, err := s.store.Value(context.Background(), sessionEndedKey(sessionID))
	if err != nil {
		return false, fmt.Errorf("failed to read whether a session ended: %w", err)
	}
	if ended {
		if spared, err := goesOn(strings.TrimPrefix(by, "by ")); err != nil || !spared {
			return err == nil, err
		}
	}
	standing, known, err := s.store.Value(context.Background(), s.credentialsKey(sessionID, userID))
	if err != nil {
		return false, fmt.Errorf("failed to read what a session rests on: %w", err)
	}
	if !known {
		return false, nil
	}
	_, begun, _ := strings.Cut(standing, " ")
	return s.endedSince(begun, sessionID, userID)
}

func sessionBrowserKey(sessionID string) string { return "session_browser:" + sessionID }

// RecordBrowser notes in which browser a session is.
func (s *AuthenticationStore) RecordBrowser(sessionID, browserID string) error {
	return s.store.SetValue(context.Background(), sessionBrowserKey(sessionID), browserID, longestSlidingSession)
}

// BrowserOf returns the browser a session is in, "" when it is not known.
func (s *AuthenticationStore) BrowserOf(sessionID string) (string, error) {
	if s == nil || s.store == nil || sessionID == "" {
		return "", nil
	}
	id, _, err := s.store.Value(context.Background(), sessionBrowserKey(sessionID))
	if err != nil {
		return "", fmt.Errorf("failed to read a session's browser: %w", err)
	}
	return id, nil
}

func sessionDeviceKey(sessionID string) string { return "session_device:" + sessionID }

// RecordDevice notes what a session's browser is called, to show its user.
func (s *AuthenticationStore) RecordDevice(sessionID string, d Device) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return s.store.SetValue(context.Background(), sessionDeviceKey(sessionID), string(raw), longestSlidingSession)
}

// DeviceOf returns what RecordDevice noted of a session, the zero Device when
// nothing is known.
func (s *AuthenticationStore) DeviceOf(sessionID string) (Device, error) {
	raw, known, err := s.store.Value(context.Background(), sessionDeviceKey(sessionID))
	if err != nil {
		return Device{}, fmt.Errorf("failed to read a session's device: %w", err)
	}
	var d Device
	if known {
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			return Device{}, fmt.Errorf("failed to read a session's device: %w", err)
		}
	}
	return d, nil
}

// lastEnding returns the mark of the last SessionsEnding of a user, and the
// session it spared; both "" when there was none.
func (s *AuthenticationStore) lastEnding(userID string) (mark, spared string, err error) {
	if s == nil || s.store == nil {
		return "", "", nil
	}
	v, _, err := s.store.Value(context.Background(), sessionsEndedKey(userID))
	if err != nil {
		return "", "", fmt.Errorf("failed to read when the sessions ended: %w", err)
	}
	mark, spared, _ = strings.Cut(v, " ")
	return mark, spared, nil
}

// Standing is what a sign-in of u begun now rests on, for lapsed: u's
// credentials, and that their sessions have not been ended since.
func (s *AuthenticationStore) Standing(u *user.User) (string, error) {
	mark, _, err := s.lastEnding(u.ID.String())
	if err != nil {
		return "", err
	}
	return u.CredentialState() + " " + mark, nil
}

// lapsed reports whether a sign-in of u that rested on standing may no longer
// go on: u's password was replaced or their address first proved since, or
// their sessions were ended — unless it is of sessionID, the one spared.
// Whoever began it may no longer have a way in. One recorded before standings
// were kept has none.
func (s *AuthenticationStore) lapsed(standing, sessionID string, u *user.User) (bool, error) {
	if standing == "" {
		return false, nil
	}
	credentials, begun, _ := strings.Cut(standing, " ")
	if credentials != u.CredentialState() {
		return true, nil
	}
	return s.endedSince(begun, sessionID, u.ID.String())
}

// endedSince reports whether a user's sessions were ended, sessionID not
// spared, after the ending begun names.
func (s *AuthenticationStore) endedSince(begun, sessionID, userID string) (bool, error) {
	mark, spared, err := s.lastEnding(userID)
	if err != nil {
		return false, err
	}
	return mark != "" && mark != begun && (sessionID == "" || sessionID != spared), nil
}

// Outdated reports whether u's password was replaced, their address first
// proved, or their sessions or this one ended, since they signed in to it.
//
// The first two end the user's sessions too. But the authorization server opens a session,
// and issues a code, only when the browser follows the answer to the login or
// the consent: an answer held back until after the sessions ended would open
// one that nothing ends. So the steps after a sign-in ask again. A session
// nothing is recorded of is not outdated.
func (s *AuthenticationStore) Outdated(sessionID string, u *user.User) (bool, error) {
	if s == nil || s.store == nil || sessionID == "" {
		return false, nil
	}
	if _, ended, err := s.store.Value(context.Background(), sessionEndedKey(sessionID)); err != nil || ended {
		return ended, err
	}
	state, ok, err := s.store.Value(context.Background(), s.credentialsKey(sessionID, u.ID.String()))
	if err != nil {
		return false, fmt.Errorf("failed to read what a session rests on: %w", err)
	}
	if !ok {
		return false, nil
	}
	return s.lapsed(state, sessionID, u)
}

// acceptAuthenticatedLogin accepts a login request for a user who has just
// authenticated — by password, second factor, emailed link or social
// provider — and records when and how (body.AMR) against the browser session.
// Accepting a request because the session is being reused must not come
// through here.
//
// standing is what the sign-in rested on when it began (see Standing).
//
// slides is how long the session lasts from each use of it, zero for one that
// ends when body says.
//
// clientID is the client the flow was for, "" when the request could not be
// read first.
func acceptAuthenticatedLogin(hc *hydra.Client, store *AuthenticationStore, challenge string, u *user.User, standing string, slides time.Duration, body *hydra.AcceptLoginRequest) (resp *hydra.LoginResponse, clientID string, err error) {
	// The request can no longer be read once it has been accepted.
	sessionID := ""
	if req, err := hc.GetLoginRequest(challenge); err == nil {
		sessionID = req.SessionID
		if req.Client != nil {
			clientID = req.Client.ClientID
		}
	}
	if err := store.recordStanding(sessionID, u, standing, Authentication{Slides: slides}); err != nil {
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
// login session it is issued in: the session's id, and auth_time and amr when
// how the session was authenticated is known. An API that holds only the access
// token has to know both to judge how the user signed in. The map it is given is left
// untouched: the same claims may also go into the ID token, whose sid,
// auth_time and amr the authorization server sets itself.
func withSession(claims map[string]any, store *AuthenticationStore, sessionID, userID string) map[string]any {
	out := make(map[string]any, len(claims)+3)
	for k, v := range claims {
		out[k] = v
	}
	if sessionID != "" {
		out[sessionClaim] = sessionID
	}
	if a, ok := store.Lookup(sessionID, userID); ok {
		out["auth_time"] = a.At.Unix()
		if len(a.Methods) > 0 {
			out["amr"] = a.Methods
		}
	}
	return out
}
