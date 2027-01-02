package serviceclient

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/hydra"
)

// allowedScopes are the admin-API scopes a service_client may be granted,
// each reaching only its own tenant. Extend this (and the
// CreateServiceClientRequest.Scopes validator tag, and the contract's enum)
// when a consumer needs another; do not pre-add scopes nothing requests yet.
var allowedScopes = map[string]bool{
	"admin.clients:write": true,
	// Read and write the claims stored for the tenant's users
	// (GET/PATCH /api/v1/users/{id}/claims).
	"admin.claims:write": true,
	// Publish and retire the documents the tenant's users accept at sign-in,
	// and read what they accepted (/api/v1/tenants/{id}/terms,
	// /api/v1/users/{id}/terms-acceptances).
	"admin.terms:write": true,
	// List, read and find by email the tenant's users (GET /api/v1/users,
	// GET /api/v1/users/{id}, POST /api/v1/users/search) — what a product's
	// own support console needs to answer its users.
	"admin.users:read": true,
	// Change a user of the tenant: suspend and reactivate, name and picture
	// (PUT /api/v1/users/{id}). Deleting an account stays with the admin API.
	"admin.users:write": true,
	// Read the tenant's audit log (GET /api/v1/audit/* — not the purge).
	"admin.audit:read": true,
	// Issue, list and revoke machine-to-machine clients for the tenant's own
	// APIs, within what an administrator registered (/api/v1/m2m-clients).
	"admin.m2m-clients:write": true,
	// Invite people into the tenant, resend and revoke the invitations, and
	// list them (/api/v1/invitations) — what an application that admits its
	// own users needs, without the administration key at runtime. An
	// invitation may only name one of the tenant's own applications.
	"admin.invitations:write": true,
	// Read the tenant's groups and who is in them (GET /api/v1/groups/*,
	// /api/v1/users/{id}/groups). Apart from admin.users:*: a credential that
	// invites people cannot put them where an application gives them more.
	"admin.groups:read": true,
	// Create, rename and delete the tenant's groups, and add and remove their
	// members.
	"admin.groups:write": true,
	// Read the tenant's applications, their roles and who has them
	// (GET /api/v1/applications/*).
	"admin.applications:read": true,
	// Create, change and delete applications, say which clients and resource
	// servers are theirs, and declare their roles: an administrator's power
	// over what every role of the tenant means.
	"admin.applications:write": true,
	// Give a role to a person or a group, and take it away. Also what it takes
	// to put somebody in a group that carries a role.
	"admin.role-assignments:write": true,
}

// The grant_types a scoped-service-authenticated client-creation request may
// request are restricted separately, at the request-validation layer for
// that endpoint — a service_client must never be able to mint another
// client_credentials client. That restriction has nothing to do with this
// package, which always registers grant_types=[client_credentials] for the
// service_client's own Hydra registration, unconditionally, so no
// grant-type allowlist lives here.

type CreateServiceClientRequest struct {
	Name   string   `json:"name" validate:"required"`
	Scopes []string `json:"scopes" validate:"required,min=1,dive,oneof=admin.clients:write admin.claims:write admin.terms:write admin.users:read admin.users:write admin.audit:read admin.m2m-clients:write admin.invitations:write admin.groups:read admin.groups:write admin.applications:read admin.applications:write admin.role-assignments:write"`
	// ApplicationID holds the credential to the roles of one application of
	// the tenant. It is refused when it is there and names none: an empty value
	// or null must not give a credential that reaches them all.
	ApplicationID json.RawMessage `json:"application_id"`
}

type ClientCredentials struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

type Service interface {
	// Create provisions a new service_client: generates credentials,
	// registers a client_credentials OAuth2Client in Hydra, and persists the
	// tenant + scope mapping. ClientCredentials.ClientSecret is returned
	// exactly once — it is never stored by this service.
	Create(tenantID uuid.UUID, req *CreateServiceClientRequest) (*ServiceClient, *ClientCredentials, error)
	// CreateAgent issues the credential an owner of the tenant approved for an
	// agent, good until ends.
	CreateAgent(tenantID uuid.UUID, name string, permissions []string, ends time.Time, approvedBy string) (*ServiceClient, *ClientCredentials, error)
	// GetByHydraClientID looks up the tenant/scope mapping for a Hydra
	// client_id extracted from a validated introspection response. Used by
	// the scoped-service-auth middleware path.
	GetByHydraClientID(hydraClientID string) (*ServiceClient, error)
	// ListByTenant returns a tenant's service_client credentials, paginated,
	// newest first. Never carries a secret — ServiceClient itself has no
	// secret field; the raw secret exists only transiently in the
	// ClientCredentials Create returns once.
	ListByTenant(tenantID uuid.UUID, limit, offset int) ([]*ServiceClient, int64, error)
	// Revoke marks the credential revoked (blocking every future request
	// through GetByHydraClientID's caller regardless of Hydra state) and
	// best-effort deletes the underlying Hydra client so no new token can be
	// minted against it. The DB write is authoritative and always applied
	// even if the Hydra delete fails — see the comment on Revoke below.
	// tenantID scopes the lookup: a service_client belonging to a different
	// tenant is reported not-found, never revoked.
	Revoke(tenantID, id uuid.UUID) error
}

type service struct {
	db          *gorm.DB
	logger      *zap.Logger
	hydraClient *hydra.Client
}

// ErrScopeNotAllowed is a scope a service credential may not be granted.
var ErrScopeNotAllowed = errors.New("scope is not allowed for service clients")

// ErrTenantNotFound is a tenant that does not exist or is inactive.
var ErrTenantNotFound = errors.New("tenant not found or inactive")

// ErrUnknownApplication is an application_id that names none of the tenant's.
var ErrUnknownApplication = errors.New("application_id names no application of this tenant")

// ErrNotHeldToOne is an application_id beside scopes it would not hold: one
// that changes every application, or none that concerns an application.
var ErrNotHeldToOne = errors.New("application_id goes with admin.role-assignments:write or admin.applications:read, and not with admin.applications:write, which changes every application")

// ErrNotFound is a service credential the tenant does not have.
var ErrNotFound = errors.New("service client not found")

func NewService(db *gorm.DB, logger *zap.Logger, hydraClient *hydra.Client) Service {
	return &service{db: db, logger: logger, hydraClient: hydraClient}
}

func (s *service) Create(tenantID uuid.UUID, req *CreateServiceClientRequest) (*ServiceClient, *ClientCredentials, error) {
	for _, scope := range req.Scopes {
		if !allowedScopes[scope] {
			return nil, nil, fmt.Errorf("%w: %q", ErrScopeNotAllowed, scope)
		}
	}
	sc := &ServiceClient{TenantID: tenantID, Name: req.Name, GrantedScopes: req.Scopes, Kind: KindService}
	if req.ApplicationID != nil {
		if sc.HasScope("admin.applications:write") || !sc.HasScope("admin.role-assignments:write") && !sc.HasScope("admin.applications:read") {
			return nil, nil, ErrNotHeldToOne
		}
		var named string
		if err := json.Unmarshal(req.ApplicationID, &named); err != nil {
			return nil, nil, ErrUnknownApplication
		}
		id, err := uuid.Parse(named)
		if err != nil {
			return nil, nil, ErrUnknownApplication
		}
		var known bool
		if err := s.db.Raw("SELECT EXISTS(SELECT 1 FROM applications WHERE tenant_id = ? AND id = ?)", tenantID, id).Scan(&known).Error; err != nil {
			return nil, nil, fmt.Errorf("failed to look up the application: %w", err)
		}
		if !known {
			return nil, nil, ErrUnknownApplication
		}
		sc.ApplicationID = &id
	}
	return s.issue(sc)
}

func (s *service) CreateAgent(tenantID uuid.UUID, name string, permissions []string, ends time.Time, approvedBy string) (*ServiceClient, *ClientCredentials, error) {
	if len(permissions) == 0 {
		return nil, nil, ErrScopeNotAllowed
	}
	for _, p := range permissions {
		if !slices.Contains(AgentPermissions, p) {
			return nil, nil, fmt.Errorf("%w: %q", ErrScopeNotAllowed, p)
		}
	}
	return s.issue(&ServiceClient{TenantID: tenantID, Name: name, GrantedScopes: permissions, Kind: KindAgent, ExpiresAt: &ends, ApprovedBy: approvedBy})
}

// issue registers sc with new credentials and stores it.
func (s *service) issue(sc *ServiceClient) (*ServiceClient, *ClientCredentials, error) {
	tenantID := sc.TenantID
	var tenantExists bool
	if err := s.db.Raw("SELECT EXISTS(SELECT 1 FROM tenants WHERE id = ? AND active = true)", tenantID).Scan(&tenantExists).Error; err != nil {
		return nil, nil, fmt.Errorf("failed to verify tenant: %w", err)
	}
	if !tenantExists {
		return nil, nil, ErrTenantNotFound
	}

	clientID, err := generateHydraClientID()
	if err != nil {
		return nil, nil, err
	}
	clientSecret, err := generateHydraClientSecret()
	if err != nil {
		return nil, nil, err
	}

	sc.HydraClientID = clientID
	if err := s.db.Create(sc).Error; err != nil {
		return nil, nil, fmt.Errorf("failed to create service client: %w", err)
	}

	_, err = s.hydraClient.CreateOAuth2Client(&hydra.OAuth2Client{
		ClientID:                clientID,
		ClientSecret:            clientSecret,
		ClientName:              sc.Name,
		GrantTypes:              []string{"client_credentials"},
		ResponseTypes:           []string{},
		Scope:                   strings.Join(sc.GrantedScopes, " "),
		TokenEndpointAuthMethod: "client_secret_post",
	})
	if err != nil {
		// Hydra registration failed — roll back the DB row so a retry with
		// the same name doesn't leave an orphaned mapping to a Hydra client
		// that doesn't exist. Mirrors client.Service.Create's rollback
		// direction for the same reason (pkg/client/service.go).
		s.db.Delete(sc)
		s.logger.Error("Failed to register service client in Hydra, rolled back DB row",
			zap.Error(err), zap.String("hydra_client_id", clientID), zap.String("tenant_id", tenantID.String()))
		return nil, nil, fmt.Errorf("failed to register service client in Hydra: %w", err)
	}

	s.logger.Info("Service client created", zap.String("id", sc.ID.String()),
		zap.String("hydra_client_id", clientID), zap.String("tenant_id", tenantID.String()))

	return sc, &ClientCredentials{ClientID: clientID, ClientSecret: clientSecret}, nil
}

func (s *service) GetByHydraClientID(hydraClientID string) (*ServiceClient, error) {
	var sc ServiceClient
	if err := s.db.Where("hydra_client_id = ?", hydraClientID).First(&sc).Error; err != nil {
		return nil, fmt.Errorf("service client not found: %w", err)
	}
	return &sc, nil
}

func (s *service) ListByTenant(tenantID uuid.UUID, limit, offset int) ([]*ServiceClient, int64, error) {
	var scs []*ServiceClient
	var total int64

	if err := s.db.Model(&ServiceClient{}).Where("tenant_id = ?", tenantID).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count service clients: %w", err)
	}

	if err := s.db.Where("tenant_id = ?", tenantID).Order("created_at DESC").Limit(limit).Offset(offset).Find(&scs).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list service clients: %w", err)
	}

	return scs, total, nil
}

func (s *service) Revoke(tenantID, id uuid.UUID) error {
	var sc ServiceClient
	if err := s.db.Where("tenant_id = ?", tenantID).First(&sc, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("failed to find the service client: %w", err)
	}

	if err := s.db.Model(&sc).Update("revoked_at", gorm.Expr("NOW()")).Error; err != nil {
		return fmt.Errorf("failed to revoke service client: %w", err)
	}

	// Best-effort: the DB revoked_at write above is what actually blocks
	// every future request (GetByHydraClientID's caller checks IsRevoked()
	// on every introspection), so a Hydra-side failure here does not leave
	// the credential usable — it only means Hydra could still issue a new
	// token for a client_id this service will now always reject.
	if err := s.hydraClient.DeleteOAuth2Client(sc.HydraClientID); err != nil {
		s.logger.Warn("Failed to delete Hydra client during revoke (DB revoke still applied)",
			zap.Error(err), zap.String("hydra_client_id", sc.HydraClientID))
	}

	return nil
}

func generateHydraClientID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("crypto/rand failed generating service client id: %w", err)
	}
	return fmt.Sprintf("authway_svc_%s", base64.URLEncoding.EncodeToString(b)[:22]), nil
}

func generateHydraClientSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("crypto/rand failed generating service client secret: %w", err)
	}
	return strings.ReplaceAll(base64.URLEncoding.EncodeToString(b), "=", ""), nil
}
