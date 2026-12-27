package invitation

import (
	"fmt"
	"time"

	"authway/apps/central/api/pkg/emailaddr"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/user"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Gate answers the one question the auto-provisioning paths need: has this
// address been invited into this tenant?
//
// It is deliberately separate from Service. Enforcing invitation-only onboarding
// needs nothing but a database read, while Service needs mail delivery, the
// tenant service and a base URL — and social login is constructed long before
// any of those exist. Depending on the full service here would mean reordering
// startup to satisfy a single SELECT.
type Gate struct {
	db *gorm.DB
}

func NewGate(db *gorm.DB) *Gate {
	return &Gate{db: db}
}

// Admission is what becomes of a first sign-in with a proved address.
type Admission int

const (
	// NotAdmitted makes no account and says so to nobody.
	NotAdmitted Admission = iota
	// Admitted makes the account.
	Admitted
	// ByApproval makes a sign-up request, which someone answers.
	ByApproval
)

// Admits decides what a first-time sign-in for (tenantID, email) comes to: the
// address holds a valid invitation, or the tenant lets it sign up (signup_mode)
// — at once, or after somebody looked (signup_approval). The caller has proved
// the address. An invitation is found by the address, not by its link: an
// invited person may come in by a provider without opening it.
//
// This is the single policy decision every auto-provisioning path (social
// login, magic link) must consult. Errors are returned rather than swallowed so
// callers can fail closed.
func (g *Gate) Admits(tenantID uuid.UUID, email string) (Admission, error) {
	// An address an account moved away from lately is nobody's to join with.
	if holder, err := user.HeldBy(g.db, tenantID, email); err != nil {
		return NotAdmitted, err
	} else if holder != uuid.Nil {
		return NotAdmitted, nil
	}
	settings, err := g.settings(tenantID)
	if err != nil {
		return NotAdmitted, err
	}
	signsUp := settings.AllowsSignup(email)
	if signsUp && !settings.ApprovesSignup() {
		return Admitted, nil
	}
	var open []Invitation
	if err := g.db.Where("tenant_id = ? AND email = ? AND status = ? AND expires_at > ?",
		tenantID, emailaddr.Normalize(email), StatusPending, time.Now()).Find(&open).Error; err != nil {
		return NotAdmitted, fmt.Errorf("failed to check invitations: %w", err)
	}
	for i := range open {
		if open[i].allowedBy(settings) {
			return Admitted, nil
		}
	}
	if signsUp {
		return ByApproval, nil
	}
	return NotAdmitted, nil
}

// Joined closes the open invitations of an address whose account was just made
// without one being accepted: the person came in by a mailed sign-in link or a
// provider. What the invitation was for has happened, so it is accepted, by them.
// None open is no error.
func (g *Gate) Joined(tenantID, userID uuid.UUID, email string) error {
	now := time.Now()
	err := g.db.Model(&Invitation{}).
		Where("tenant_id = ? AND email = ? AND status = ? AND expires_at > ?", tenantID, emailaddr.Normalize(email), StatusPending, now).
		Updates(map[string]any{"status": StatusAccepted, "accepted_at": now, "accepted_user_id": userID}).Error
	if err != nil {
		return fmt.Errorf("failed to close the invitations of a new member: %w", err)
	}
	return nil
}

// settings reads the tenant's settings directly — Gate depends on nothing but
// a database read (see the type doc above), and a tenant lookup by ID is the
// same shape of dependency HasValidInvitation already has. A tenant that is
// not there has the settings of one that set nothing: invitation only.
func (g *Gate) settings(tenantID uuid.UUID) (tenant.TenantSettings, error) {
	var row struct{ Settings tenant.TenantSettings }
	if err := g.db.Raw(`SELECT settings FROM tenants WHERE id = ?`, tenantID).Scan(&row).Error; err != nil {
		return tenant.TenantSettings{}, fmt.Errorf("failed to read tenant sign-up settings: %w", err)
	}
	return row.Settings, nil
}
