package email

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// EmailVerification represents an email verification token.
//
// Only the SHA-256 hash of the token is persisted (TokenHash). Token holds
// the plaintext in-memory only (gorm:"-"), populated by the repository at
// creation time so the caller can place it in the verification email link.
type EmailVerification struct {
	ID        uuid.UUID      `json:"id" gorm:"type:uuid;primaryKey"`
	UserID    uuid.UUID      `json:"user_id" gorm:"type:uuid;index;not null"`
	TokenHash string         `json:"-" gorm:"column:token_hash;uniqueIndex;not null"`
	Token     string         `json:"-" gorm:"-"` // plaintext, in-memory only (email link); never stored
	ExpiresAt time.Time      `json:"expires_at" gorm:"not null"`
	Verified  bool           `json:"verified" gorm:"default:false"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// BeforeCreate sets UUID and default expiration. Token generation/hashing is
// done by the repository (which needs the plaintext to return to the caller).
func (e *EmailVerification) BeforeCreate(tx *gorm.DB) error {
	if e.ID == uuid.Nil {
		e.ID = uuid.New()
	}
	// Default expiration: 6 hours
	if e.ExpiresAt.IsZero() {
		e.ExpiresAt = time.Now().Add(6 * time.Hour)
	}
	return nil
}

// IsExpired checks if the verification token has expired
func (e *EmailVerification) IsExpired() bool {
	return time.Now().After(e.ExpiresAt)
}

// PasswordReset represents a password reset token.
//
// Only the SHA-256 hash of the token is persisted (TokenHash) — a database
// read never yields a usable token. The plaintext lives in Token, which is
// gorm:"-" (never persisted) and is populated in-memory by the repository at
// creation time so the caller can place it in the reset email link.
type PasswordReset struct {
	ID        uuid.UUID      `json:"id" gorm:"type:uuid;primaryKey"`
	UserID    uuid.UUID      `json:"user_id" gorm:"type:uuid;index;not null"`
	TokenHash string         `json:"-" gorm:"column:token_hash;uniqueIndex;not null"`
	Token     string         `json:"-" gorm:"-"` // plaintext, in-memory only (email link); never stored
	ExpiresAt time.Time      `json:"expires_at" gorm:"not null"`
	Used      bool           `json:"used" gorm:"default:false"`
	UsedAt    *time.Time     `json:"used_at"`
	// LinkHost is the host the mailed link opens at (a client's proved login
	// domain), "" for the deployment's own screen.
	LinkHost  string         `json:"-" gorm:"column:link_host;not null;default:''"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// BeforeCreate sets UUID and default expiration. Token generation/hashing is
// done by the repository (which needs the plaintext to return to the caller),
// so it is intentionally not handled here.
func (p *PasswordReset) BeforeCreate(tx *gorm.DB) error {
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	// Default expiration: 1 hour
	if p.ExpiresAt.IsZero() {
		p.ExpiresAt = time.Now().Add(1 * time.Hour)
	}
	return nil
}

// IsExpired checks if the reset token has expired
func (p *PasswordReset) IsExpired() bool {
	return time.Now().After(p.ExpiresAt)
}

// IsValid checks if the token is valid (not used and not expired)
func (p *PasswordReset) IsValid() bool {
	return !p.Used && !p.IsExpired()
}

// MarkAsUsed marks the token as used
func (p *PasswordReset) MarkAsUsed() {
	now := time.Now()
	p.Used = true
	p.UsedAt = &now
}

// SendVerificationRequest represents a request to send verification email.
// ClientID is optional: the OAuth client the request originated from, used to
// resolve the tenant and avoid matching a same-email user in a different
// tenant. Omitted when the caller has no OAuth context (e.g. a bookmarked
// link) — the handler falls back to an unscoped lookup in that case.
type SendVerificationRequest struct {
	Email    string `json:"email" validate:"required,email"`
	ClientID string `json:"client_id" validate:"omitempty"`
}

// VerifyEmailRequest represents a request to verify email
type VerifyEmailRequest struct {
	Token string `json:"token" validate:"required"`
}

// ForgotPasswordRequest represents a request to reset password.
// ClientID is optional — see SendVerificationRequest.
type ForgotPasswordRequest struct {
	Email    string `json:"email" validate:"required,email"`
	ClientID string `json:"client_id" validate:"omitempty"`
}

// ResetPasswordRequest represents a request to reset password with token
type ResetPasswordRequest struct {
	Token       string `json:"token" validate:"required"`
	NewPassword string `json:"new_password" validate:"required,min=8"`
}

// VerifyResetTokenRequest represents a request to verify reset token
type VerifyResetTokenRequest struct {
	Token string `json:"token" validate:"required"`
}
