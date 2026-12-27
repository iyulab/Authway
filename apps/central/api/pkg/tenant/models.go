package tenant

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/emailaddr"
)

// Tenant represents an isolation unit in the system
// Each tenant has independent users and applications
// SSO is automatic within a tenant, isolated between tenants
type Tenant struct {
	ID          uuid.UUID      `json:"id" gorm:"type:uuid;primaryKey"`
	Name        string         `json:"name" gorm:"not null"`
	Slug        string         `json:"slug" gorm:"uniqueIndex;not null"`
	Description string         `json:"description"`
	Settings    TenantSettings `json:"settings" gorm:"type:jsonb"`
	Active      bool           `json:"active"`
	// IsSystem marks the tenant whose accounts sign in to the administration
	// console (at most one). It cannot be turned off or deleted.
	IsSystem  bool           `json:"is_system" gorm:"not null;default:false"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"deleted_at,omitempty" gorm:"index"`
	// SignupRequestsToldAt is when those who answer the tenant's sign-up
	// requests were last mailed that some wait (invitation.Requests).
	SignupRequestsToldAt *time.Time `json:"-" gorm:"->"`
}

// TenantSettings contains tenant-specific configuration
type TenantSettings struct {
	// PasswordMinLength is the least length of a password a user of the
	// tenant may set, when it asks for more than every tenant gets (8).
	// Zero means no more than that.
	PasswordMinLength int `json:"password_min_length" validate:"omitempty,min=8,max=72"`
	// SessionTimeout is how many minutes a sign-in session of the tenant's
	// users lasts. Zero means the default; the most a session can last is 30
	// days (43200 minutes).
	SessionTimeout int `json:"session_timeout" validate:"min=0,max=43200"`
	// SlidingSessions counts a session's length from its last use instead of
	// from the sign-in, up to a limit counted from the sign-in. It concerns
	// the sessions opened while it is on.
	SlidingSessions bool `json:"sliding_sessions"`
	// PeopleManagersEditGroups lets the tenant's people managers put people in
	// its groups and take them out. An application may give a group a great
	// deal, so it is not part of being one.
	PeopleManagersEditGroups bool `json:"people_managers_edit_groups"`
	// AllowedDomains are the email domains SignupMode and InviteScope speak of
	// when they are "domains". Accounts that already exist are not affected.
	AllowedDomains []string `json:"allowed_domains" validate:"omitempty,dive,fqdn"`
	// SignupMode is who may make an account without being invited: nobody
	// (SignupModeClosed, also when it is empty), a holder of an address in
	// AllowedDomains, or anyone. An address is proved first in every mode. Read
	// it with Signup.
	SignupMode string `json:"signup_mode" validate:"omitempty,oneof=closed domains open"`
	// SignupApproval is whether signing up is enough (SignupApprovalAuto, also
	// when it is empty) or an administrator looks at each person first
	// (SignupApprovalAdmin). It says nothing of invitations. Read it with
	// ApprovesSignup.
	SignupApproval string `json:"signup_approval" validate:"omitempty,oneof=auto admin"`
	// SignupContact is whom a person without an invitation asks for one: a
	// line of text, or an address the screen links to. The sign-in screens show
	// it where SignupMode is closed. Read it with Contact.
	SignupContact string `json:"signup_contact" validate:"omitempty,max=200"`
	// InviteScope is which addresses an administrator may invite or create an
	// account for: those in AllowedDomains or any. Empty means "domains" when
	// AllowedDomains names any, so that naming domains never lets more in than
	// it says. Read it with AllowsInviting.
	InviteScope string `json:"invite_scope" validate:"omitempty,oneof=domains any"`
	// AuditRetentionDays is how many days the tenant's audit log keeps an
	// entry before it is removed. Zero means DefaultAuditRetentionDays; less
	// than MinAuditRetentionDays is refused.
	AuditRetentionDays int `json:"audit_retention_days" validate:"omitempty,min=30,max=36500"`
	// AutomationAccounts lets administrators create accounts a program
	// operates, which sign in by ticket only. Off, creating one and issuing
	// its tickets are refused, and one that exists cannot sign in.
	AutomationAccounts bool `json:"automation_accounts"`
	// EmailChange is whether people may move their account to another address
	// themselves: EmailChangeOff (also when it is empty) or EmailChangeOn. Read
	// it with ChangesEmail.
	EmailChange string `json:"email_change" validate:"omitempty,oneof=off on"`
}

// ChangesEmail reports whether people may change the address of their account.
func (s TenantSettings) ChangesEmail() bool { return s.EmailChange == EmailChangeOn }

const (
	// DefaultAuditRetentionDays is how long an audit entry is kept when the
	// tenant has not said: a year, so a sign-in can be traced well after it.
	DefaultAuditRetentionDays = 365
	// MinAuditRetentionDays is the least a tenant may keep its audit log.
	MinAuditRetentionDays = 30
)

const (
	// SignupModeClosed is the default: an account is made only for an address
	// that holds a valid invitation, or by an administrator.
	SignupModeClosed = "closed"
	// SignupModeDomains also lets a first sign-in make the account of an
	// address in the tenant's allowed_domains.
	SignupModeDomains = "domains"
	// SignupModeOpen lets a first sign-in make the account of any address.
	SignupModeOpen = "open"

	// SignupApprovalAuto makes the account of whoever may sign up.
	SignupApprovalAuto = "auto"
	// SignupApprovalAdmin makes a request of it, which someone who may invite
	// answers; a yes is an invitation.
	SignupApprovalAdmin = "admin"

	// InviteScopeDomains keeps invitations to the tenant's allowed_domains.
	InviteScopeDomains = "domains"
	// InviteScopeAny lets any address be invited.
	InviteScopeAny = "any"

	// EmailChangeOff is the default: an application may still find people by
	// their address, and only the tenant knows.
	EmailChangeOff = "off"
	// EmailChangeOn lets people change it on the account screen.
	EmailChangeOn = "on"
)

// Scan implements sql.Scanner for TenantSettings (JSONB support)
func (s *TenantSettings) Scan(value any) error {
	if value == nil {
		return nil
	}

	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("failed to unmarshal JSONB value")
	}

	return json.Unmarshal(bytes, s)
}

// Value implements driver.Valuer for TenantSettings (JSONB support)
func (s TenantSettings) Value() (driver.Value, error) {
	return json.Marshal(s)
}

// TableName specifies the table name for Tenant model
func (Tenant) TableName() string {
	return "tenants"
}

// Signup is the SignupMode in force. A stored value that is none of the modes
// is closed, and "open" next to named domains is "domains": such settings are
// refused now, and what an earlier version stored of them meant that.
func (s TenantSettings) Signup() string {
	switch s.SignupMode {
	case SignupModeOpen:
		if s.namesDomains() {
			return SignupModeDomains
		}
		return SignupModeOpen
	case SignupModeDomains:
		return SignupModeDomains
	}
	return SignupModeClosed
}

// AllowsSignup reports whether the holder of email may make an account without
// an invitation.
func (s TenantSettings) AllowsSignup(email string) bool {
	switch s.Signup() {
	case SignupModeOpen:
		return true
	case SignupModeDomains:
		return s.inDomains(email)
	}
	return false
}

// ApprovesSignup reports whether someone looks at each person who signs up.
// Where nobody may, there is nothing to look at.
func (s TenantSettings) ApprovesSignup() bool {
	return s.SignupApproval == SignupApprovalAdmin && s.Signup() != SignupModeClosed
}

// AllowsInviting reports whether email may be invited, or have its account
// created by an administrator.
func (s TenantSettings) AllowsInviting(email string) bool {
	if s.InviteScope == InviteScopeAny || (s.InviteScope == "" && !s.namesDomains()) {
		return true
	}
	return s.inDomains(email)
}

// Contact is what the sign-in screens tell someone who needs an invitation:
// nothing where a person may sign up by themselves.
func (s TenantSettings) Contact() string {
	if s.Signup() != SignupModeClosed {
		return ""
	}
	return strings.TrimSpace(s.SignupContact)
}

// problem names the member of the settings that contradicts another, and why;
// "" when none does.
func (s TenantSettings) problem() (field, detail string) {
	switch {
	case s.SignupMode == SignupModeOpen && s.namesDomains():
		return "signup_mode", "open lets any address sign up, but allowed_domains names some: use domains, or name none"
	case s.SignupMode == SignupModeDomains && !s.namesDomains():
		return "allowed_domains", "signup_mode is domains, so allowed_domains has to name at least one"
	case s.InviteScope == InviteScopeDomains && !s.namesDomains():
		return "allowed_domains", "invite_scope is domains, so allowed_domains has to name at least one"
	case strings.ContainsFunc(s.SignupContact, unicode.IsControl):
		return "signup_contact", "is one line of text"
	}
	return "", ""
}

func (s TenantSettings) namesDomains() bool {
	return slices.ContainsFunc(s.AllowedDomains, func(d string) bool { return strings.TrimSpace(d) != "" })
}

// inDomains reports whether the domain of email is one of AllowedDomains
// exactly — a subdomain is a different domain.
func (s TenantSettings) inDomains(email string) bool {
	at := strings.LastIndex(email, "@")
	return at >= 0 && slices.ContainsFunc(s.AllowedDomains, func(d string) bool {
		d = strings.TrimSpace(d)
		return d != "" && emailaddr.Equal(email[at+1:], d)
	})
}

// BeforeCreate sets UUID if not provided
func (t *Tenant) BeforeCreate(tx *gorm.DB) error {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}

	// Set default settings if not provided
	if t.Settings.PasswordMinLength == 0 {
		t.Settings.PasswordMinLength = 8
	}
	if t.Settings.SessionTimeout == 0 {
		t.Settings.SessionTimeout = 60
	}

	return nil
}

// PublicTenant returns tenant data safe for public consumption. Settings
// carries nothing sensitive (no secrets — verification/password/session/
// domain/signup policy only), so it is included in full rather than
// re-filtered field by field.
type PublicTenant struct {
	ID          uuid.UUID      `json:"id"`
	Name        string         `json:"name"`
	Slug        string         `json:"slug"`
	Description string         `json:"description"`
	Settings    TenantSettings `json:"settings"`
	Active      bool           `json:"active"`
	IsSystem    bool           `json:"is_system"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// ToPublic converts Tenant to PublicTenant
func (t *Tenant) ToPublic() PublicTenant {
	return PublicTenant{
		ID:          t.ID,
		Name:        t.Name,
		Slug:        t.Slug,
		Description: t.Description,
		Settings:    t.Settings,
		Active:      t.Active,
		IsSystem:    t.IsSystem,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

// CreateTenantRequest represents the request to create a new tenant
type CreateTenantRequest struct {
	Name        string         `json:"name" validate:"required,min=2,max=255"`
	Slug        string         `json:"slug" validate:"required,min=2,max=100"`
	Description string         `json:"description" validate:"max=1000"`
	Settings    TenantSettings `json:"settings"`
}

// UpdateTenantRequest represents the request to update a tenant
type UpdateTenantRequest struct {
	Name string `json:"name" validate:"omitempty,min=2,max=255"`
	// Description changes only when named; an empty string clears it.
	Description *string         `json:"description" validate:"omitempty,max=1000"`
	Settings    *TenantSettings `json:"settings"`
	Active      *bool           `json:"active"` // Pointer to allow explicit false
}

// DefaultTenantID is the UUID of the default tenant
var DefaultTenantID = uuid.MustParse("00000000-0000-0000-0000-000000000001")

// IsDefaultTenant checks if this is the default tenant
func (t *Tenant) IsDefaultTenant() bool {
	return t.ID == DefaultTenantID || t.Slug == "default"
}
