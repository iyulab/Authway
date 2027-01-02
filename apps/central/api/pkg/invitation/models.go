package invitation

import (
	"time"

	"authway/apps/central/api/pkg/tenant"

	"github.com/google/uuid"
)

// InvitationStatus represents the status of an invitation
type InvitationStatus string

const (
	StatusPending  InvitationStatus = "pending"
	StatusAccepted InvitationStatus = "accepted"
	StatusExpired  InvitationStatus = "expired"
	StatusRevoked  InvitationStatus = "revoked"
)

// SystemInviterName is the display name used when an invitation was created by
// the system actor (admin API key) rather than by a signed-in user. Such an
// invitation has a NULL inviter_id — there is no user row behind it.
const SystemInviterName = "system"

// Invitation represents an organization/tenant invitation.
//
// Column mapping is authoritative in migrations/006 (+ 016); the struct follows
// it. TenantName/InviterName are NOT columns — they are derived at read time
// from tenants/users, so the invitation row never carries a second, drifting
// copy of a name that lives elsewhere.
type Invitation struct {
	ID       uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	TenantID uuid.UUID `json:"tenant_id" gorm:"type:uuid;not null;index"`
	// InviterID is NULL for invitations created by the system actor (admin API
	// key). The FK is ON DELETE SET NULL, so deleting a user orphans their
	// invitations rather than destroying them.
	InviterID *uuid.UUID `json:"inviter_id" gorm:"type:uuid"`
	Email     string     `json:"email" gorm:"size:255;not null;index"`
	// TokenHash is the SHA-256 hex digest of the invitation token. The
	// plaintext never touches the database — an invitation token grants
	// account-creation capability on its own, so a DB read must not yield a
	// usable one.
	TokenHash  string           `json:"-" gorm:"column:token_hash;size:64;not null;uniqueIndex"`
	Status     InvitationStatus `json:"status" gorm:"size:20;default:pending;index"`
	Message    string           `json:"message" gorm:"type:text"`
	AcceptedAt *time.Time       `json:"accepted_at"`
	AcceptedBy *uuid.UUID       `json:"accepted_by" gorm:"column:accepted_user_id;type:uuid"`
	ExpiresAt  time.Time        `json:"expires_at" gorm:"not null"`
	CreatedAt  time.Time        `json:"created_at"`
	UpdatedAt  time.Time        `json:"updated_at"`

	// Derived, never persisted — hydrated by the service on read.
	TenantName  string `json:"tenant_name" gorm:"-"`
	InviterName string `json:"inviter_name" gorm:"-"`

	// ClientID, when set, is the application the invitation is for (the
	// clients row). The accepted user is sent on to it (App).
	ClientID *uuid.UUID     `json:"-" gorm:"column:client_id;type:uuid"`
	App      *InvitationApp `json:"client,omitempty" gorm:"-"`
	// LinkHost is the host the mailed link opens at: the login domain of the
	// application, proved when the link was sent; "" is the deployment's own
	// screen. The token is redeemed only while the tenant still proves it.
	LinkHost string `json:"-" gorm:"column:link_host;not null;default:''"`
	// SignupRequestID is the sign-up request the invitation answers, when it
	// answers one. The request may be gone.
	SignupRequestID *uuid.UUID `json:"signup_request_id,omitempty" gorm:"column:signup_request_id;type:uuid"`

	// ConsoleRole and ConsoleTenantID are the console membership accepting the
	// invitation gives (ConsoleRole the type); nil gives none. ConsoleByKey
	// says the admin key sent it, not an operator.
	ConsoleRole     *string    `json:"console_role,omitempty" gorm:"column:console_role;size:16"`
	ConsoleTenantID *uuid.UUID `json:"console_tenant_id,omitempty" gorm:"column:console_tenant_id;type:uuid"`
	ConsoleByKey    bool       `json:"-" gorm:"column:console_by_key;not null"`
}

// allowedBy reports whether the tenant's settings still let the invitation in.
// One that answers a sign-up request is held to who may sign up: the tenant let
// the person ask, whomever it lets be invited.
func (i *Invitation) allowedBy(s tenant.TenantSettings) bool {
	if i.SignupRequestID != nil {
		return s.AllowsSignup(i.Email)
	}
	return s.AllowsInviting(i.Email)
}

// IsExpired checks if the invitation has expired
func (i *Invitation) IsExpired() bool {
	return time.Now().After(i.ExpiresAt)
}

// CanBeAccepted checks if the invitation can still be accepted
func (i *Invitation) CanBeAccepted() bool {
	return i.Status == StatusPending && !i.IsExpired()
}

// CreateInvitationRequest represents the request to create an invitation
type CreateInvitationRequest struct {
	Email string `json:"email" validate:"required,email"`
	// Message is the inviter's own words, shown in the mail.
	Message string `json:"message" validate:"max=1000"`
	// ClientID optionally names the application the invitation is for, by
	// its OAuth client_id — one of the tenant's clients.
	ClientID string `json:"client_id"`
	// InviterID optionally names who invites, for a caller that is no person
	// itself (the admin key, a service credential): the id of an account of the
	// tenant. The mail says the account's own name — a caller writes none.
	InviterID string `json:"inviter_id" validate:"omitempty,uuid"`
	// Locale optionally names the language the invitation email is written in
	// ("ko", "en"), over the request's Accept-Language. The one who invites
	// knows the language of the one invited; a server calling on an
	// application's behalf sends no Accept-Language at all. A language Authway
	// has no strings for is refused, not answered in another. The handler
	// replaces it with the locale the email is written in.
	Locale string `json:"locale" validate:"omitempty,max=35"`
}

// ApproveSignupRequest is the optional body of an approval: what an invitation
// takes, but the address and the application, which the request names. Without a
// locale the mail is written in the language the person read when they asked.
type ApproveSignupRequest struct {
	Message string `json:"message" validate:"max=1000"`
	Locale  string `json:"locale" validate:"omitempty,max=35"`
}

// ResendInvitationRequest is the optional body of a resend: the language of
// the new email, with the same meaning as on a new invitation.
type ResendInvitationRequest struct {
	Locale string `json:"locale" validate:"omitempty,max=35"`
}

// InvitationApp is the application an invitation is for, as the screen that
// accepts it needs it: what to call it, and where to send the user next
// (OpenID Connect Core 1.0 section 4 — the application starts the sign-in).
type InvitationApp struct {
	ClientID         string `json:"client_id"`
	Name             string `json:"name"`
	InitiateLoginURI string `json:"initiate_login_uri,omitempty"`
	ClientURI        string `json:"client_uri,omitempty"`
}

// AcceptInvitationRequest represents the request to accept an invitation
type AcceptInvitationRequest struct {
	Token    string `json:"token" validate:"required"`
	Password string `json:"password"` // optional if user already exists
	Name     string `json:"name"`     // optional if user already exists
}

// InvitationResponse represents the invitation details response
type InvitationResponse struct {
	ID          string    `json:"id"`
	TenantName  string    `json:"tenant_name"`
	InviterName string    `json:"inviter_name"`
	Email       string    `json:"email"`
	Message     string    `json:"message"`
	ExpiresAt   time.Time `json:"expires_at"`
	// Client is the application the invitation is for, when it names one.
	Client *InvitationApp `json:"client,omitempty"`
	// SignInWith lists the providers the person can accept the invitation
	// with instead of choosing a password.
	SignInWith []string `json:"sign_in_with,omitempty"`
}
