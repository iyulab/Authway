package m2m

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"authway/apps/central/api/pkg/client"
)

// InvalidError is a document the tenant's limits or names do not allow.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

const (
	maxResources         = 100
	maxScopesPerResource = 50
	maxScopeLength       = 255
	maxClientsCeiling    = 1_000_000
	minLifetimeSeconds   = 60
	// Ten years — a limit longer than any client should live is no limit.
	maxLifetimeSeconds = 10 * 365 * 24 * 3600
)

// Service keeps what each tenant allows.
type Service interface {
	// Get returns what the tenant allows. A tenant that registered nothing has
	// no resources and no limits of its own.
	Get(ctx context.Context, tenantID uuid.UUID) (Document, error)
	// Replace makes doc what the tenant allows, all at once: the APIs not in
	// doc stop being allowed, and a limit left null goes back to the server's
	// default. An invalid doc is an *InvalidError and changes nothing.
	Replace(ctx context.Context, tenantID uuid.UUID, doc Document) (Document, error)
}

type service struct {
	db  *gorm.DB
	now func() time.Time
}

// NewService returns a Service storing in db.
func NewService(db *gorm.DB) Service {
	return &service{db: db, now: time.Now}
}

// isScopeToken reports whether value is one OAuth scope (RFC 6749 §3.3):
// printable ASCII without a space, a double quote or a backslash.
func isScopeToken(value string) bool {
	if value == "" || len(value) > maxScopeLength {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c < 0x21 || c > 0x7E || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// check validates doc and returns it in the shape it is stored: audiences and
// scopes as given (they are case-sensitive identifiers), none repeated, and an
// API with no scopes holding an empty list rather than none.
func check(doc Document) (Document, error) {
	if len(doc.Resources) > maxResources {
		return Document{}, &InvalidError{Reason: fmt.Sprintf("at most %d APIs can be registered", maxResources)}
	}
	seenAudience := make(map[string]bool, len(doc.Resources))
	resources := make([]ResourceView, 0, len(doc.Resources))
	for _, r := range doc.Resources {
		if !client.IsAudience(r.Audience) {
			return Document{}, &InvalidError{Reason: "each audience must be an identifier of 1 to 255 characters without whitespace"}
		}
		if seenAudience[r.Audience] {
			return Document{}, &InvalidError{Reason: "an audience can be registered once: " + r.Audience}
		}
		seenAudience[r.Audience] = true
		if len(r.Scopes) > maxScopesPerResource {
			return Document{}, &InvalidError{Reason: fmt.Sprintf("at most %d scopes can be allowed on one API", maxScopesPerResource)}
		}
		seenScope := make(map[string]bool, len(r.Scopes))
		scopes := make([]string, 0, len(r.Scopes))
		for _, s := range r.Scopes {
			if !isScopeToken(s) {
				return Document{}, &InvalidError{Reason: "each scope must be 1 to 255 printable characters without a space, a double quote or a backslash"}
			}
			if seenScope[s] {
				return Document{}, &InvalidError{Reason: "a scope can be allowed once on an API: " + strings.TrimSpace(s)}
			}
			seenScope[s] = true
			scopes = append(scopes, s)
		}
		resources = append(resources, ResourceView{Audience: r.Audience, Scopes: scopes})
	}
	if doc.MaxClients != nil && (*doc.MaxClients < 1 || *doc.MaxClients > maxClientsCeiling) {
		return Document{}, &InvalidError{Reason: fmt.Sprintf("max_clients must be between 1 and %d, or null", maxClientsCeiling)}
	}
	if doc.MaxLifetimeSeconds != nil && (*doc.MaxLifetimeSeconds < minLifetimeSeconds || *doc.MaxLifetimeSeconds > maxLifetimeSeconds) {
		return Document{}, &InvalidError{Reason: fmt.Sprintf("max_lifetime_seconds must be between %d and %d, or null", minLifetimeSeconds, maxLifetimeSeconds)}
	}
	return Document{Resources: resources, MaxClients: doc.MaxClients, MaxLifetimeSeconds: doc.MaxLifetimeSeconds}, nil
}

func (s *service) Get(ctx context.Context, tenantID uuid.UUID) (Document, error) {
	return read(s.db.WithContext(ctx), tenantID)
}

func read(db *gorm.DB, tenantID uuid.UUID) (Document, error) {
	var rows []Resource
	if err := db.Where("tenant_id = ?", tenantID).Order("audience").Find(&rows).Error; err != nil {
		return Document{}, fmt.Errorf("failed to read the tenant's registered APIs: %w", err)
	}
	doc := Document{Resources: make([]ResourceView, 0, len(rows))}
	for _, r := range rows {
		scopes := []string(r.Scopes)
		if scopes == nil {
			scopes = []string{}
		}
		doc.Resources = append(doc.Resources, ResourceView{Audience: r.Audience, Scopes: scopes})
	}
	var policy Policy
	err := db.Where("tenant_id = ?", tenantID).Take(&policy).Error
	switch {
	case err == nil:
		doc.MaxClients = policy.MaxClients
		doc.MaxLifetimeSeconds = policy.MaxLifetimeSeconds
	case err != gorm.ErrRecordNotFound:
		return Document{}, fmt.Errorf("failed to read the tenant's limits: %w", err)
	}
	return doc, nil
}

func (s *service) Replace(ctx context.Context, tenantID uuid.UUID, doc Document) (Document, error) {
	doc, err := check(doc)
	if err != nil {
		return Document{}, err
	}
	var out Document
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ?", tenantID).Delete(&Resource{}).Error; err != nil {
			return fmt.Errorf("failed to clear the tenant's registered APIs: %w", err)
		}
		now := s.now()
		for _, r := range doc.Resources {
			row := Resource{ID: uuid.New(), TenantID: tenantID, Audience: r.Audience, Scopes: r.Scopes, CreatedAt: now}
			if err := tx.Create(&row).Error; err != nil {
				return fmt.Errorf("failed to register an API: %w", err)
			}
		}
		if doc.MaxClients == nil && doc.MaxLifetimeSeconds == nil {
			if err := tx.Where("tenant_id = ?", tenantID).Delete(&Policy{}).Error; err != nil {
				return fmt.Errorf("failed to clear the tenant's limits: %w", err)
			}
		} else {
			row := Policy{TenantID: tenantID, MaxClients: doc.MaxClients, MaxLifetimeSeconds: doc.MaxLifetimeSeconds, UpdatedAt: now}
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "tenant_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"max_clients", "max_lifetime_seconds", "updated_at"}),
			}).Create(&row).Error; err != nil {
				return fmt.Errorf("failed to set the tenant's limits: %w", err)
			}
		}
		var err error
		out, err = read(tx, tenantID)
		return err
	})
	if err != nil {
		return Document{}, err
	}
	return out, nil
}
