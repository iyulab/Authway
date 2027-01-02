// Package serviceclient implements tenant-scoped M2M provisioning
// credentials for consumer apps that need to programmatically create OAuth
// clients without full admin access.
package serviceclient

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
)

// ServiceClient maps a Hydra client_credentials OAuth2Client to exactly one
// Authway tenant with an explicit scope allowlist. Hydra is the credential
// store (client_id/client_secret); this row exists only for the tenant +
// scope mapping Hydra has no concept of.
type ServiceClient struct {
	ID            uuid.UUID      `json:"id" gorm:"type:uuid;primaryKey"`
	TenantID      uuid.UUID      `json:"tenant_id" gorm:"type:uuid;not null;index"`
	HydraClientID string         `json:"hydra_client_id" gorm:"column:hydra_client_id;uniqueIndex;not null"`
	Name          string         `json:"name" gorm:"not null"`
	GrantedScopes pq.StringArray `json:"granted_scopes" gorm:"type:text[];column:granted_scopes;not null;default:'{}'"`
	// ApplicationID is the one application whose roles the credential may read
	// and give; nil is every application of the tenant.
	ApplicationID *uuid.UUID `json:"application_id" gorm:"type:uuid;column:application_id"`
	RevokedAt     *time.Time `json:"revoked_at" gorm:"column:revoked_at"`
	// Kind is KindService, or KindAgent for one an owner of the tenant approved
	// for an agent: that one has an end and ApprovedBy.
	Kind       string     `json:"kind" gorm:"not null;default:service"`
	ExpiresAt  *time.Time `json:"expires_at" gorm:"column:expires_at"`
	ApprovedBy string     `json:"approved_by" gorm:"column:approved_by;not null;default:''"`
	CreatedAt  time.Time  `json:"created_at"`
}

const (
	KindService = "service"
	KindAgent   = "agent"
)

// What an agent may be allowed (dev-docs/agent-access.md). Apart from the
// admin.* scopes: a route admits an agent only by naming one of these, and
// then narrows what it reaches.
const (
	// AgentAccounts: accounts of the kind automation, and nothing about a
	// person's.
	AgentAccounts = "agent.accounts"
	// AgentClients: register applications, and change those it registered.
	AgentClients = "agent.clients"
	// AgentAllClients: change any of the tenant's applications.
	AgentAllClients = "agent.clients:all"
)

// AgentPermissions are all of them.
var AgentPermissions = []string{AgentAccounts, AgentClients, AgentAllClients}

// TableName pins the table name explicitly — GORM's pluralization of
// "ServiceClient" already produces "service_clients", but every other model
// in this codebase pins it explicitly rather than relying on inference.
func (ServiceClient) TableName() string {
	return "service_clients"
}

func (sc *ServiceClient) BeforeCreate(tx *gorm.DB) error {
	if sc.ID == uuid.Nil {
		sc.ID = uuid.New()
	}
	return nil
}

// IsRevoked reports whether this credential has been revoked.
func (sc *ServiceClient) IsRevoked() bool {
	return sc.RevokedAt != nil
}

// Usable reports whether the credential is good at now: not revoked and not
// past its end.
func (sc *ServiceClient) Usable(now time.Time) bool {
	return !sc.IsRevoked() && (sc.ExpiresAt == nil || now.Before(*sc.ExpiresAt))
}

// HasScope reports whether this credential was granted scope.
func (sc *ServiceClient) HasScope(scope string) bool {
	for _, s := range sc.GrantedScopes {
		if s == scope {
			return true
		}
	}
	return false
}
