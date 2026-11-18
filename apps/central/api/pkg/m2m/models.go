// Package m2m keeps what a tenant's service credential may issue as machine-
// to-machine clients: the APIs it may name and the scopes each allows, and the
// limits it works within.
//
// An administrator registers the APIs (audiences) a tenant may issue clients
// for, with the scopes allowed on each, and may set how many clients the
// tenant holds and how long one lives. A tenant that registered nothing issues
// nothing: the feature is closed until the tenant names what it allows.
package m2m

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Resource is one API a tenant may issue clients for, and the scopes allowed
// on it.
type Resource struct {
	ID        uuid.UUID      `gorm:"type:uuid;primaryKey"`
	TenantID  uuid.UUID      `gorm:"type:uuid;not null"`
	Audience  string         `gorm:"not null"`
	Scopes    pq.StringArray `gorm:"type:text[];not null"`
	CreatedAt time.Time      `gorm:"not null"`
}

// TableName names Resource's table.
func (Resource) TableName() string { return "tenant_m2m_resources" }

// Policy is a tenant's limits. A nil limit is the server's default (clients)
// or no limit (lifetime).
type Policy struct {
	TenantID           uuid.UUID `gorm:"type:uuid;primaryKey"`
	MaxClients         *int      `gorm:""`
	MaxLifetimeSeconds *int      `gorm:""`
	UpdatedAt          time.Time `gorm:"not null"`
}

// TableName names Policy's table.
func (Policy) TableName() string { return "tenant_m2m_policy" }

// ResourceView is a resource as the API shows it (M2MResource in the contract).
type ResourceView struct {
	Audience string   `json:"audience"`
	Scopes   []string `json:"scopes"`
}

// Document is what a tenant allows, as the API shows it and takes it
// (M2MPolicy in the contract): the APIs and the limits in one document, so a
// replacement is one change.
type Document struct {
	Resources          []ResourceView `json:"resources"`
	MaxClients         *int           `json:"max_clients"`
	MaxLifetimeSeconds *int           `json:"max_lifetime_seconds"`
}
