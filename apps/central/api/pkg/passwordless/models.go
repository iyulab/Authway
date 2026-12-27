package passwordless

import (
	"time"

	"github.com/google/uuid"
)

// MagicLinkTokenType represents the type of magic link
type MagicLinkTokenType string

const (
	TokenTypeLogin    MagicLinkTokenType = "login"
	TokenTypeRegister MagicLinkTokenType = "register"
	TokenTypeVerify   MagicLinkTokenType = "verify"
)

// MagicLink represents a magic link token for passwordless authentication
// TableName maps to magic_link_tokens (created by migration 006)
func (MagicLink) TableName() string { return "magic_link_tokens" }

type MagicLink struct {
	ID       uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	TenantID uuid.UUID `json:"tenant_id" gorm:"type:uuid;not null;index"`
	Email    string    `json:"email" gorm:"size:255;not null;index"`
	// TokenHash is the SHA-256 hex digest of the emailed token. The plaintext
	// never touches the database — a magic link is a login factor on its own,
	// so a DB read must not yield a usable one. See migration 019.
	TokenHash string             `json:"-" gorm:"column:token_hash;size:64;not null;uniqueIndex"`
	TokenType MagicLinkTokenType `json:"token_type" gorm:"size:50;not null"`
	// LoginFlow is the login flow the link signs in to. Redeeming the link
	// completes that flow, so the application receives ordinary OAuth tokens.
	LoginFlow string `json:"-" gorm:"column:login_flow"`
	// LinkHost is the host the link opens at: the login domain of the flow's
	// application when it was sent, "" for the deployment's own screen.
	LinkHost string `json:"-" gorm:"column:link_host;not null;default:''"`
	// CodeSealed is the code the email carries alongside the link, sealed with
	// the at-rest key: typed into the screen that started the sign-in, it does
	// what the link does, for a reader who opened the mail on another device.
	// A code is short, so a plain hash of it would be easy to reverse.
	CodeSealed string `json:"-" gorm:"column:code_sealed;not null;default:''"`
	// CodeAttempts counts wrong codes entered for this link's sign-in. At
	// typedcode.MaxAttempts the code stops working; the link itself still does.
	CodeAttempts int        `json:"-" gorm:"column:code_attempts;not null;default:0"`
	IPAddress    string     `json:"ip_address" gorm:"size:45"`
	UserAgent    string     `json:"user_agent" gorm:"size:512"`
	UsedAt       *time.Time `json:"used_at"`
	ExpiresAt    time.Time  `json:"expires_at" gorm:"not null;index"`
	CreatedAt    time.Time  `json:"created_at"`
	// RemovedEarlierWays is set on a link that was just redeemed when it was
	// the first proof of the account's address and ways in added before it
	// were removed.
	RemovedEarlierWays bool `json:"-" gorm:"-"`
}

// IsExpired checks if the magic link has expired
func (m *MagicLink) IsExpired() bool {
	return time.Now().After(m.ExpiresAt)
}

// IsUsed checks if the magic link has been used
func (m *MagicLink) IsUsed() bool {
	return m.UsedAt != nil
}

// MagicLinkResponse represents the response after sending a magic link
type MagicLinkResponse struct {
	Message   string    `json:"message"`
	ExpiresAt time.Time `json:"expires_at"`
}
