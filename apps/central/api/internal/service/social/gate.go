package social

import (
	"errors"

	"authway/apps/central/api/pkg/invitation"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// InvitationGate says whether a social sign-in may create a new account
// for (tenantID, email) — invited, or one the tenant lets sign up — or makes a
// request of it.
//
// Onboarding is invitation-only by default (decision D-a/B), and social login
// was the last path that ignored it: a first-time OAuth sign-in provisioned
// an account for whoever completed the flow, so anyone with a Google account
// could join a tenant they were never invited to. A tenant may let in
// the people of its email domains, or anyone (tenant.TenantSettings.Signup);
// every other tenant keeps the invite-only default. Just-in-time provisioning is normal for a general-purpose IdP,
// but Authway defaults to invitation-only membership.
//
// Satisfied by invitation.Service and invitation.Gate.
type InvitationGate interface {
	Admits(tenantID uuid.UUID, email string) (invitation.Admission, error)
	// Joined closes the open invitations of an address whose account was made.
	Joined(tenantID, userID uuid.UUID, email string) error
}

// leavesOpen is the gate of a sign-in that accepts an invitation by itself
// afterwards (HandleCallbackForInvitation's caller): an invitation is accepted
// once, so it must not be closed on the way there.
type leavesOpen struct{ InvitationGate }

func (leavesOpen) Joined(uuid.UUID, uuid.UUID, string) error { return nil }

// admits says what a social sign-in without an account comes to. It fails
// closed on a missing gate or a lookup error: the safe answer to "is this
// person allowed in?" is no, and a wiring mistake must not silently reopen
// self-registration.
//
// This governs account *creation* only. Signing in to an account that already
// exists never consults it, so existing members are unaffected.
func admits(gate InvitationGate, logger *zap.Logger, tenantID uuid.UUID, email string) invitation.Admission {
	if gate == nil {
		logger.Error("Invitation gate not wired; denying social provisioning")
		return invitation.NotAdmitted
	}
	admission, err := gate.Admits(tenantID, email)
	if err != nil {
		logger.Error("Provisioning check failed; denying social provisioning", zap.Error(err))
		return invitation.NotAdmitted
	}
	return admission
}

// ErrNotInvited is returned when a social sign-in would have to create an
// account for an address nobody invited. The wording is deliberately the same
// across providers so the UI can present one message.
var ErrNotInvited = errors.New("no account for this address; ask an administrator for an invitation")

// AwaitsApproval is returned when a social sign-in would have to create an
// account in a tenant whose administrators look at each person first. The
// provider has verified the address, so the caller makes the request.
type AwaitsApproval struct {
	Email string
	Name  string
}

func (*AwaitsApproval) Error() string { return "an administrator has to approve this address first" }
