package user

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// User represents a user in the system
// Users are isolated by tenant - same email can exist in different tenants
type User struct {
	ID            uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	TenantID      uuid.UUID `json:"tenant_id" gorm:"type:uuid;not null"`
	Email         string    `json:"email" gorm:"not null"`
	PasswordHash  string    `json:"-" gorm:"not null"`
	Name          *string   `json:"name"`
	AvatarURL     *string   `json:"avatar_url"`
	EmailVerified bool      `json:"email_verified" gorm:"default:false"`
	// Active is false while an administrator has suspended the account: it
	// cannot sign in (see the sign-in steps) and its sessions were ended.
	Active bool `json:"active"`
	// Kind says who operates the account: a person (KindPerson), or a program
	// (KindAutomation) that signs in by ticket only. It is set when the
	// account is created and never changes.
	Kind string `json:"account_kind" gorm:"column:account_kind;not null;default:person"`

	// Identities are the provider accounts the account signs in with, filled
	// in by the user service whenever it returns an account. Within a tenant a
	// provider account belongs to one account (unique on tenant, provider and
	// subject in user_identities).
	Identities []LinkedIdentity `json:"-" gorm:"-"`

	// MFA/TOTP fields
	TOTPSecret     *string    `json:"-" gorm:"column:totp_secret"`
	TOTPEnabled    bool       `json:"totp_enabled" gorm:"default:false"`
	TOTPVerifiedAt *time.Time `json:"totp_verified_at"`
	// TOTPLastStep is the time step of the last authenticator code accepted,
	// so that a code is accepted once (RFC 6238 section 5.2).
	TOTPLastStep  *int64  `json:"-" gorm:"column:totp_last_step"`
	RecoveryCodes *string `json:"-" gorm:"column:recovery_codes"` // JSON array of hashed codes

	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// The kinds of account. Every account an invitation or a sign-in creates is a
// person's; an administrator may create either.
const (
	KindPerson     = "person"
	KindAutomation = "automation"
)

// IsAutomation reports whether a program operates the account.
func (u *User) IsAutomation() bool { return u.Kind == KindAutomation }

// HasAWayIn reports whether a person's account is past its first way in: it
// has a password, a passkey or a provider account, it has signed in at all, or
// someone proved its address — an emailed link needs no stored credential, and
// an account that has been used or claimed is the person's, never to be entered
// around them. An account an administrator creates starts with none of these.
// Passkeys are not loaded with the account, so the caller says how many it has.
func (u *User) HasAWayIn(passkeys int) bool {
	return u.PasswordHash != "" || passkeys > 0 || len(u.Identities) > 0 || u.LastLoginAt != nil || u.EmailVerified
}

// BeforeCreate sets UUID if not provided
func (u *User) BeforeCreate(tx *gorm.DB) error {
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	if u.Kind == "" {
		u.Kind = KindPerson
	}
	return nil
}

// PublicUser returns user data safe for public consumption
type PublicUser struct {
	ID            uuid.UUID `json:"id"`
	TenantID      uuid.UUID `json:"tenant_id"`
	Email         string    `json:"email"`
	Name          string    `json:"name"`
	AvatarURL     string    `json:"avatar_url"`
	EmailVerified bool      `json:"email_verified"`
	Active        bool      `json:"active"`
	AccountKind   string    `json:"account_kind"`
	// Connections are the sign-in providers the account is linked to. (The
	// stored provider column said "local" for every account — nothing set it.)
	Connections []string   `json:"connections"`
	TOTPEnabled bool       `json:"totp_enabled"`
	LastLoginAt *time.Time `json:"last_login_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// ToPublic converts User to PublicUser
func (u *User) ToPublic() PublicUser {
	var name, avatarURL string
	if u.Name != nil {
		name = *u.Name
	}
	if u.AvatarURL != nil {
		avatarURL = *u.AvatarURL
	}

	return PublicUser{
		ID:            u.ID,
		TenantID:      u.TenantID,
		Email:         u.Email,
		Name:          name,
		AvatarURL:     avatarURL,
		EmailVerified: u.EmailVerified,
		Active:        u.Active,
		AccountKind:   u.kindOrPerson(),
		Connections:   append([]string{}, u.LinkedProviders()...),
		TOTPEnabled:   u.TOTPEnabled,
		LastLoginAt:   u.LastLoginAt,
		CreatedAt:     u.CreatedAt,
		UpdatedAt:     u.UpdatedAt,
	}
}

func (u *User) kindOrPerson() string {
	if u.Kind == "" {
		return KindPerson
	}
	return u.Kind
}

// CreateUserRequest represents the request to create a new user
type CreateUserRequest struct {
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"omitempty,min=8"` // Optional for social login
	Name     string `json:"name" validate:"required"`
	// Kind is KindPerson when left empty.
	Kind string `json:"account_kind"`
}

// SignInTicket is a single-use, short-lived secret that signs one account in
// to one client (see the sign-in ticket service). Only its hash is stored.
type SignInTicket struct {
	ID        uuid.UUID  `gorm:"type:uuid;primaryKey"`
	UserID    uuid.UUID  `gorm:"type:uuid;not null"`
	ClientID  string     `gorm:"not null"`
	TokenHash string     `gorm:"not null"`
	ExpiresAt time.Time  `gorm:"not null"`
	UsedAt    *time.Time
	CreatedAt time.Time
}

func (SignInTicket) TableName() string { return "sign_in_tickets" }

// UpdateUserRequest changes a user's profile: a field left out stays as it
// is, and an empty one is cleared.
type UpdateUserRequest struct {
	Name      *string `json:"name"`
	AvatarURL *string `json:"avatar_url"`
	// Active false suspends the account: it cannot sign in, and its sessions
	// end. True lifts the suspension. Left out, it stays as it is.
	Active *bool `json:"active"`
}

// LoginRequest represents the login request
type LoginRequest struct {
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"required"`
}

// LoginWithMFARequest represents login with MFA code
type LoginWithMFARequest struct {
	Email    string `json:"email" validate:"required,email"`
	Password string `json:"password" validate:"required"`
	TOTPCode string `json:"totp_code" validate:"required,len=6"`
}

// ChangePasswordRequest is a signed-in user setting a new password. An
// account that has one proves it with CurrentPassword; an account without
// one (signed in by link or by another provider) sends none. How long the new
// one must be is the tenant's rule (see checkPassword).
type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}
