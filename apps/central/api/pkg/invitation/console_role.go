package invitation

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ConsoleRole is the console membership an invitation into the system tenant
// gives whoever accepts it.
type ConsoleRole struct {
	Role string
	// TenantID is the tenant an owner or admin administers; nil for an operator.
	TenantID *uuid.UUID
}

// errNotPending is a close that found the invitation accepted, revoked or
// expired already.
var errNotPending = apierror.NewPublic("invitation cannot be accepted")

// closeFor marks a pending invitation accepted by userID and gives the console
// role it carries, in one transaction: an invitation revoked, expired or
// accepted since it was read is not closed, so it gives its role at most once.
// Every way an invitation is accepted ends here.
func closeFor(db *gorm.DB, id, userID uuid.UUID, now time.Time) error {
	return db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&Invitation{}).
			Where("id = ? AND status = ? AND expires_at > ?", id, StatusPending, now).
			Updates(map[string]any{"status": StatusAccepted, "accepted_at": now, "accepted_user_id": userID})
		if res.Error != nil {
			return fmt.Errorf("failed to update invitation: %w", res.Error)
		}
		if res.RowsAffected != 1 {
			return errNotPending
		}
		return giveConsoleRole(tx, id, userID, now)
	})
}

// givesConsoleRole is true of an invitations row that still gives the console
// role it carries: its tenant is still the system tenant, the tenant to
// administer is there, and an operator who sent it is still one and not suspended.
const givesConsoleRole = `(invitations.console_role IS NOT NULL
	AND EXISTS (SELECT 1 FROM tenants s WHERE s.id = invitations.tenant_id AND s.is_system AND s.deleted_at IS NULL)
	AND (invitations.console_tenant_id IS NULL OR EXISTS (
	     SELECT 1 FROM tenants t WHERE t.id = invitations.console_tenant_id AND t.deleted_at IS NULL AND NOT t.is_system))
	AND (invitations.console_by_key OR EXISTS (
	     SELECT 1 FROM console_memberships m JOIN users o ON o.id = m.user_id
	      WHERE m.user_id = invitations.inviter_id AND m.role = 'operator' AND o.active AND o.tenant_id = invitations.tenant_id)))`

// giveConsoleRole gives the membership the invitation carries, if it still may
// (givesConsoleRole) and the account has the address that was invited. Otherwise
// the account administers nothing and an operator may give it a role; an account
// that has a role there keeps the one it has.
func giveConsoleRole(tx *gorm.DB, id, userID uuid.UUID, now time.Time) error {
	var given struct {
		ID       uuid.UUID
		TenantID *uuid.UUID
		Role     string
	}
	res := tx.Raw(`
		INSERT INTO console_memberships (id, user_id, tenant_id, role, created_at)
		SELECT gen_random_uuid(), u.id, i.console_tenant_id, i.console_role, ?
		  FROM invitations i
		  JOIN users u ON u.id = ? AND u.tenant_id = i.tenant_id AND lower(u.email) = lower(i.email)
		 WHERE i.id = ? AND i.id IN (SELECT id FROM invitations WHERE `+givesConsoleRole+`)
		ON CONFLICT DO NOTHING
		RETURNING id, tenant_id, role`, now.UTC(), userID, id).Scan(&given)
	if res.Error != nil {
		return fmt.Errorf("failed to give the console role of an invitation: %w", res.Error)
	}
	if given.ID == uuid.Nil {
		return nil
	}
	// Recorded with the membership, or neither: nobody comes to administer
	// without a trace. As every membership's, it goes in the record of the
	// tenant administered, or the platform's.
	entry := &audit.AuditLog{
		ActorType: "system", Action: audit.ActionConsoleMemberPut, Severity: audit.SeverityInfo,
		ResourceType: "console_membership", ResourceID: given.ID.String(), Success: true,
	}
	if given.TenantID != nil {
		entry.TenantID = *given.TenantID
	}
	details, err := json.Marshal(map[string]string{"user_id": userID.String(), "role": given.Role, "invitation_id": id.String()})
	if err != nil {
		return err
	}
	entry.Details = string(details)
	if err := tx.Create(entry).Error; err != nil {
		return fmt.Errorf("failed to record a console role: %w", err)
	}
	return nil
}

// joinedBy closes every open invitation of the address, and gives what they
// carry, for an account just made another way.
func joinedBy(db *gorm.DB, tenantID, userID uuid.UUID, email string, now time.Time) error {
	var open []uuid.UUID
	if err := db.Model(&Invitation{}).
		Where("tenant_id = ? AND email = ? AND status = ? AND expires_at > ?", tenantID, email, StatusPending, now).
		Pluck("id", &open).Error; err != nil {
		return fmt.Errorf("failed to read the invitations of a new member: %w", err)
	}
	for _, id := range open {
		if err := closeFor(db, id, userID, now); err != nil && !errors.Is(err, errNotPending) {
			return fmt.Errorf("failed to close the invitations of a new member: %w", err)
		}
	}
	return nil
}
