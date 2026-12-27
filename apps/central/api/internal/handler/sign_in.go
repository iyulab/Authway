package handler

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"authway/apps/central/api/pkg/ephemeral"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/terms"
	"authway/apps/central/api/pkg/tokenhash"
	"authway/apps/central/api/pkg/user"
)

// signIn takes a login flow from "this user has proved who they are by one
// means" to its end. Every means of signing in — a password, an emailed link,
// another identity provider — ends here, so a user who has a second factor is
// asked for it whichever way they came in.
type signIn struct {
	hydra           *hydra.Client
	users           user.Service
	logger          *zap.Logger
	authentications *AuthenticationStore
	accepted        *AcceptedFlowStore
	pending         *MFAChallengeStore
	owing           *TermsChallengeStore
	sessions        SessionPolicy
	terms           TermsLedger
	// testAccounts is whether the installation has test accounts on; where it
	// has not, one that is there from before is let in to nothing.
	testAccounts bool
}

// SignInPolicy is what a deployment decides about the sign-ins it completes:
// how long the session lasts, and which documents the user must have
// accepted first. A nil Terms asks for none.
type SignInPolicy struct {
	Sessions SessionPolicy
	Terms    TermsLedger
}

func newSignIn(hc *hydra.Client, users user.Service, logger *zap.Logger, store ephemeral.Store, policy SignInPolicy) *signIn {
	return &signIn{
		hydra:           hc,
		users:           users,
		logger:          logger,
		sessions:        policy.Sessions,
		terms:           policy.Terms,
		authentications: NewAuthenticationStore(store),
		accepted:        NewAcceptedFlowStore(store),
		pending:         NewMFAChallengeStore(store),
		owing:           NewTermsChallengeStore(store),
	}
}

// signInStep is what a login flow needs next: exactly one of MFAChallenge,
// TermsChallenge and RedirectTo is set.
type signInStep struct {
	// MFAChallenge is set while the user still owes a second factor. It
	// proves the first one passed — the flow id alone must not open the
	// second step.
	MFAChallenge string
	// TermsChallenge is set while the user still owes the tenant's documents,
	// Terms. It proves every factor passed, as MFAChallenge proves the first.
	TermsChallenge string
	Terms          []terms.Document
	// RedirectTo is set once the flow has been accepted.
	RedirectTo string
	// Standing is what the finished sign-in rested on (AuthenticationStore.Standing).
	Standing string
	// Replayed is set when the flow had already been accepted for this user
	// and RedirectTo is the answer given then: nothing new was signed in.
	Replayed bool
}

// errAccountSuspended refuses a sign-in to an account an administrator has
// suspended. Every way of signing in passes the steps below, so it is checked
// there: after the user proved who they are (the refusal says nothing to
// anyone who has not), and again where a flow is accepted.
var errAccountSuspended = errors.New("the account is suspended")

// errNotThisWay refuses a sign-in to an account a program operates by any
// means but a ticket, and to a test account by any but choosing it. The account's address is its administrator's assertion,
// so whoever reads that mailbox — or holds a provider account with the same
// address — must not get in. It is answered as a wrong credential is.
var errNotThisWay = errors.New("the account does not sign in this way")

// admits refuses u at a step of a sign-in by method: a suspended account, and
// an account that is not a person's signing in by anything but its one way.
func admits(u *user.User, method signInMethod) error {
	if !u.Active {
		return errAccountSuspended
	}
	if u.IsAutomation() && !method.isTicket() {
		return errNotThisWay
	}
	if u.IsTest() != (method.audit == byChoice.audit) {
		return errNotThisWay
	}
	return nil
}

// admits is the same, and refuses a test account where they are off: also one
// that chose while they were on and still owes a step.
func (s *signIn) admits(u *user.User, method signInMethod) error {
	if u.IsTest() && !s.testAccounts {
		return errNotThisWay
	}
	return admits(u, method)
}

// errSecondFactorNotStarted is a failure to park a sign-in for its second
// factor, as opposed to the authorization server refusing the flow.
var errSecondFactorNotStarted = errors.New("could not start the second factor step")

// errStandingUnknown is a failure to read what a sign-in rests on.
var errStandingUnknown = errors.New("could not read what the sign-in rests on")

// afterFirstFactor continues flow for a user who has just proved who they are
// by first. A user with a second factor is parked until they give it; anyone
// else is signed in. keepSignedIn is the user's choice to stay signed in on
// this browser (see SessionPolicy).
func (s *signIn) afterFirstFactor(flow string, u *user.User, first signInMethod, keepSignedIn bool) (signInStep, error) {
	if err := s.admits(u, first); err != nil {
		return signInStep{}, err
	}
	standing, err := s.authentications.Standing(u)
	if err != nil {
		return signInStep{}, fmt.Errorf("%w: %w", errStandingUnknown, err)
	}
	if !u.TOTPEnabled {
		return s.proved(flow, u, first, keepSignedIn, standing)
	}
	challenge, err := tokenhash.Generate()
	if err != nil {
		return signInStep{}, fmt.Errorf("%w: %w", errSecondFactorNotStarted, err)
	}
	s.pending.Set(challenge, &pendingMFALogin{
		HydraChallenge: flow,
		UserID:         u.ID,
		First:          first.audit,
		Provider:       first.provider,
		KeepSignedIn:   keepSignedIn,
		Standing:       standing,
		CreatedAt:      time.Now(),
	})
	return signInStep{MFAChallenge: challenge}, nil
}

// replay answers a submit of a flow that was already accepted, for owner and
// to: the same answer for the user it was accepted for, none for anyone else.
func replay(owner uuid.UUID, to string, u *user.User) (string, bool, error) {
	if owner != u.ID {
		return "", false, fmt.Errorf("%w: the flow was accepted for another user", hydra.ErrFlowExpired)
	}
	return to, true, nil
}

// accept signs u in to flow by method and returns where the browser goes next.
//
// Every sign-in opens a session at the authorization server. Without one the
// user's next application asks them to sign in again, a logout has nothing to
// end, and applications are not told when the user is signed out elsewhere —
// none of which a user asked for by leaving "keep me signed in" unticked.
// That choice decides only how long the session lasts.
//
// A flow is signed in to once. Asked again — the screen is still up while the
// browser follows the redirect — the user it was accepted for gets the same
// redirect, replayed set, and nothing is signed in a second time; anyone else
// is told the flow is over.
//
// An account a program operates gets no session: its next authorization
// request, from any client, asks for a sign-in again, so a ticket opens one
// client once and never single sign-on to the tenant's others.
//
// standing is what the sign-in rested on when its first factor passed
// (AuthenticationStore.Standing). It is carried from there and recorded with
// the session, never read again on the way: sessions ended in between end this
// one too.
func (s *signIn) accept(flow string, u *user.User, method signInMethod, keepSignedIn bool, standing string) (redirectTo string, replayed bool, err error) {
	if err := s.admits(u, method); err != nil {
		return "", false, err
	}
	if owner, to, ok := s.accepted.Recall(flow); ok {
		return replay(owner, to, u)
	}
	// Two submits that overlap are one sign-in: the second waits for the
	// first's answer instead of having the flow accepted again.
	if !s.accepted.Begin(flow) {
		if owner, to, ok := s.accepted.Await(flow); ok {
			return replay(owner, to, u)
		}
		// The other submit did not get the flow accepted; this one tries.
	}
	defer s.accepted.End(flow)
	// What u proved themselves with may have been replaced, or the account
	// suspended, while this sign-in was on its way.
	now, err := s.users.GetByID(u.ID)
	if err != nil {
		return "", false, err
	}
	if err := s.admits(now, method); err != nil {
		return "", false, err
	}
	if u.CredentialState() != now.CredentialState() {
		return "", false, fmt.Errorf("%w: the account's credentials changed during the sign-in", hydra.ErrFlowExpired)
	}
	if ended, err := s.authentications.lapsed(standing, "", now); err != nil {
		return "", false, fmt.Errorf("%w: %w", errStandingUnknown, err)
	} else if ended {
		return "", false, fmt.Errorf("%w: the account's sessions ended during the sign-in", hydra.ErrFlowExpired)
	}
	resp, clientID, err := acceptAuthenticatedLogin(s.hydra, s.authentications, flow, now, standing, s.sessions.sliding(u.TenantID, keepSignedIn), &hydra.AcceptLoginRequest{
		Subject:     u.ID.String(),
		Remember:    !u.IsAutomation(),
		RememberFor: int(s.sessions.lifetime(u.TenantID, keepSignedIn).Seconds()),
		AMR:         method.amr,
		Context: map[string]any{
			"email":     u.Email,
			"name":      u.Name,
			"tenant_id": u.TenantID.String(),
		},
	})
	if err != nil {
		return "", false, err
	}
	s.accepted.Remember(flow, u.ID, resp.RedirectTo, clientID)
	// The user is signed in whether or not this is recorded.
	if err := s.users.UpdateLastLogin(u.ID); err != nil {
		s.logger.Error("Failed to update last login time", zap.Error(err))
	}
	return resp.RedirectTo, false, nil
}
