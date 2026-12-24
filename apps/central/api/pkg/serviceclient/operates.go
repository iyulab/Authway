package serviceclient

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Operated keeps which agent operates an automation account, so that what the
// agent signed in ends with its access.
type Operated struct{ db *gorm.DB }

func NewOperated(db *gorm.DB) *Operated { return &Operated{db: db} }

const ended = "(s.revoked_at IS NOT NULL OR s.expires_at <= now())"

// ClientEnded reports whether clientID is a service credential that was
// revoked or is past its end.
func (o *Operated) ClientEnded(ctx context.Context, clientID string) (bool, error) {
	return o.any(ctx, "SELECT EXISTS (SELECT 1 FROM service_clients s WHERE s.hydra_client_id = ? AND "+ended+")", clientID)
}

// AccountEnded reports whether the account is operated by an agent whose
// access ended.
func (o *Operated) AccountEnded(ctx context.Context, userID uuid.UUID) (bool, error) {
	return o.any(ctx, "SELECT EXISTS (SELECT 1 FROM users u JOIN service_clients s ON s.id = u.operated_by WHERE u.id = ? AND "+ended+")", userID)
}

func (o *Operated) any(ctx context.Context, query string, of any) (bool, error) {
	var is bool
	if err := o.db.WithContext(ctx).Raw(query, of).Scan(&is).Error; err != nil {
		return false, fmt.Errorf("failed to read whether an agent's access ended: %w", err)
	}
	return is, nil
}

// Another reports whether an agent other than by operates the account; by is
// uuid.Nil for an administrator.
func (o *Operated) Another(ctx context.Context, userID, by uuid.UUID) (bool, error) {
	return o.any(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE id = ? AND operated_by IS NOT NULL AND operated_by <> '"+by.String()+"')", userID)
}

// By says that agent by operates the account from now on, or no agent when it
// is uuid.Nil.
func (o *Operated) By(ctx context.Context, userID, by uuid.UUID) error {
	var agent any
	if by != uuid.Nil {
		agent = by
	}
	if err := o.db.WithContext(ctx).Exec("UPDATE users SET operated_by = ? WHERE id = ? AND account_kind = 'automation'", agent, userID).Error; err != nil {
		return fmt.Errorf("failed to keep which agent operates an account: %w", err)
	}
	return nil
}
