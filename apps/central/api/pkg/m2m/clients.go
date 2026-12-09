package m2m

import (
	"context"
	"crypto/rand"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/client"
)

// Metadata is what an issued client's tokens carry under ext: a flat object of
// strings, numbers and booleans the tenant's own service chose (a workspace id,
// a layer). It is stored as JSON.
type Metadata map[string]any

// Value stores m as JSON; none stores an empty object.
func (m Metadata) Value() (driver.Value, error) {
	if m == nil {
		return "{}", nil
	}
	b, err := json.Marshal(map[string]any(m))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan reads what Value stored.
func (m *Metadata) Scan(src any) error {
	var raw []byte
	switch v := src.(type) {
	case nil:
		*m = Metadata{}
		return nil
	case []byte:
		raw = v
	case string:
		raw = []byte(v)
	default:
		return fmt.Errorf("m2m: cannot read metadata from %T", src)
	}
	out := Metadata{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	*m = out
	return nil
}

// Client is a machine-to-machine client issued within a tenant's registration:
// the authorization server holds its credentials, this row what the
// authorization server has no place for.
type Client struct {
	ID            uuid.UUID      `gorm:"type:uuid;primaryKey"`
	TenantID      uuid.UUID      `gorm:"type:uuid;not null"`
	HydraClientID string         `gorm:"column:hydra_client_id;not null"`
	Name          string         `gorm:"not null"`
	Audience      pq.StringArray `gorm:"type:text[];not null"`
	Scopes        pq.StringArray `gorm:"type:text[];not null"`
	Metadata      Metadata       `gorm:"type:jsonb;not null"`
	// AuthMethod is how the client sends its secret at the token endpoint.
	AuthMethod string     `gorm:"column:token_endpoint_auth_method;not null"`
	IssuedBy   *uuid.UUID `gorm:"type:uuid"`
	ExpiresAt  *time.Time `gorm:""`
	RevokedAt  *time.Time `gorm:""`
	CreatedAt  time.Time  `gorm:"not null"`
}

// TableName names Client's table.
func (Client) TableName() string { return "m2m_clients" }

// Usable reports whether the client may be given a token at now: not revoked
// and not past its end.
func (c *Client) Usable(now time.Time) bool {
	if c.RevokedAt != nil {
		return false
	}
	return c.ExpiresAt == nil || now.Before(*c.ExpiresAt)
}

// ClientView is a client as the API shows it (M2MClient in the contract). It
// never carries the secret.
type ClientView struct {
	ID       uuid.UUID      `json:"id"`
	ClientID string         `json:"client_id"`
	Name     string         `json:"name"`
	Audience []string       `json:"audience"`
	Scopes   []string       `json:"scopes"`
	Metadata map[string]any `json:"metadata"`
	// TokenEndpointAuthMethod is how the client sends its secret:
	// client_secret_post or client_secret_basic.
	TokenEndpointAuthMethod string     `json:"token_endpoint_auth_method"`
	IssuedBy                *uuid.UUID `json:"issued_by"`
	ExpiresAt               *time.Time `json:"expires_at"`
	RevokedAt               *time.Time `json:"revoked_at"`
	CreatedAt               time.Time  `json:"created_at"`
}

// View is c as the API shows it.
func (c *Client) View() ClientView {
	md := map[string]any(c.Metadata)
	if md == nil {
		md = map[string]any{}
	}
	return ClientView{
		ID: c.ID, ClientID: c.HydraClientID, Name: c.Name,
		Audience: nonNil(c.Audience), Scopes: nonNil(c.Scopes), Metadata: md,
		TokenEndpointAuthMethod: c.AuthMethod,
		IssuedBy:                c.IssuedBy, ExpiresAt: c.ExpiresAt, RevokedAt: c.RevokedAt, CreatedAt: c.CreatedAt,
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// IssueRequest is the body of POST /api/v1/m2m-clients.
type IssueRequest struct {
	Name      string         `json:"name"`
	Audience  []string       `json:"audience"`
	Scopes    []string       `json:"scopes"`
	Metadata  map[string]any `json:"metadata"`
	ExpiresIn *int           `json:"expires_in"`
	// TokenEndpointAuthMethod is how the client will send its secret:
	// client_secret_post (the default) or client_secret_basic.
	TokenEndpointAuthMethod string `json:"token_endpoint_auth_method"`
}

// Credentials are what an issued client authenticates with. The secret is
// shown once, in the answer to the request that issued the client.
type Credentials struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// NotAllowedError refuses a request for what the tenant's registration does
// not allow: an API it did not register, a scope the API does not give, a
// lifetime beyond the limit.
type NotAllowedError struct{ Reason string }

func (e *NotAllowedError) Error() string { return e.Reason }

// LimitError refuses a request that would take the tenant past the number of
// clients it may hold.
type LimitError struct{ Max int }

func (e *LimitError) Error() string {
	return fmt.Sprintf("the tenant already holds %d machine-to-machine clients, the most it may", e.Max)
}

// ErrNotFound is a client the tenant does not have.
var ErrNotFound = errors.New("machine-to-machine client not found")

// Issuer issues, lists and revokes a tenant's machine-to-machine clients
// within what the tenant's registration allows (Service).
type Issuer interface {
	// Issue creates a client for the tenant. issuedBy is the service
	// credential that asked, nil for an administrator. The returned secret is
	// the only time it exists outside the authorization server.
	Issue(ctx context.Context, tenantID uuid.UUID, issuedBy *uuid.UUID, req IssueRequest) (*Client, *Credentials, error)
	// List returns the tenant's clients, newest first, revoked ones too.
	List(ctx context.Context, tenantID uuid.UUID, limit, offset int) ([]Client, int64, error)
	// Get returns one of the tenant's clients; ErrNotFound for another's.
	Get(ctx context.Context, tenantID, id uuid.UUID) (*Client, error)
	// Revoke ends the client at once: no new token is issued to it. Revoking
	// one already revoked is not an error.
	Revoke(ctx context.Context, tenantID, id uuid.UUID) error
	// StillAllowed reports whether the tenant's registration still allows what the
	// client was issued for — every audience registered, every scope given by
	// every audience. Narrowing the registration ends the clients it no longer
	// covers, at their next token and their next introspection.
	StillAllowed(ctx context.Context, c *Client) (bool, error)
	// ByHydraClientID finds a client by the id it authenticates with.
	ByHydraClientID(hydraClientID string) (*Client, error)
}

type issuer struct {
	db            *gorm.DB
	policy        Service
	hydra         *hydra.Client
	logger        *zap.Logger
	defaultMax    int
	now           func() time.Time
	maxNameLength int
}

// NewIssuer returns an Issuer storing in db and registering with the
// authorization server through hydraClient. defaultMaxClients is how many a
// tenant may hold when its registration names no limit.
func NewIssuer(db *gorm.DB, policy Service, hydraClient *hydra.Client, defaultMaxClients int, logger *zap.Logger) Issuer {
	return &issuer{db: db, policy: policy, hydra: hydraClient, logger: logger, defaultMax: defaultMaxClients, now: time.Now, maxNameLength: 200}
}

var metadataKey = regexp.MustCompile(`^[a-z0-9_.-]{1,64}$`)

const (
	maxMetadataKeys  = 16
	maxMetadataBytes = 2048
	maxMetadataValue = 256
	minLifetime      = 60
)

// checkMetadata refuses metadata a token should not carry.
func checkMetadata(md map[string]any) error {
	if len(md) > maxMetadataKeys {
		return &InvalidError{Reason: fmt.Sprintf("metadata may have at most %d keys", maxMetadataKeys)}
	}
	for k, v := range md {
		if !metadataKey.MatchString(k) {
			return &InvalidError{Reason: "a metadata key is 1 to 64 lowercase letters, digits, '.', '_' or '-'"}
		}
		if claims.IsReserved(k) {
			return &InvalidError{Reason: "a metadata key cannot be one the token's issuer sets: " + k}
		}
		switch x := v.(type) {
		case bool, float64:
		case string:
			if len(x) > maxMetadataValue {
				return &InvalidError{Reason: fmt.Sprintf("a metadata value is at most %d characters", maxMetadataValue)}
			}
		default:
			return &InvalidError{Reason: "a metadata value is a string, a number or a boolean: " + k}
		}
	}
	encoded, err := json.Marshal(md)
	if err != nil || len(encoded) > maxMetadataBytes {
		return &InvalidError{Reason: fmt.Sprintf("metadata may take up to %d bytes as JSON", maxMetadataBytes)}
	}
	return nil
}

func (i *issuer) Issue(ctx context.Context, tenantID uuid.UUID, issuedBy *uuid.UUID, req IssueRequest) (*Client, *Credentials, error) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > i.maxNameLength {
		return nil, nil, &InvalidError{Reason: fmt.Sprintf("name must be 1 to %d characters", i.maxNameLength)}
	}
	if len(req.Audience) == 0 {
		return nil, nil, &InvalidError{Reason: "name at least one audience"}
	}
	if err := checkMetadata(req.Metadata); err != nil {
		return nil, nil, err
	}
	authMethod := req.TokenEndpointAuthMethod
	switch authMethod {
	case "":
		authMethod = client.AuthMethodSecret
	case client.AuthMethodSecret, client.AuthMethodSecretBasic:
	default:
		return nil, nil, &InvalidError{Reason: "token_endpoint_auth_method must be client_secret_post or client_secret_basic"}
	}

	if on, err := i.tenantOn(ctx, tenantID); err != nil {
		return nil, nil, err
	} else if !on {
		return nil, nil, &NotAllowedError{Reason: "the tenant is turned off"}
	}
	doc, err := i.policy.Get(ctx, tenantID)
	if err != nil {
		return nil, nil, err
	}
	scopes, err := allowed(doc, req.Audience, req.Scopes)
	if err != nil {
		return nil, nil, err
	}
	expires, err := expiry(doc, req.ExpiresIn, i.now())
	if err != nil {
		return nil, nil, err
	}
	limit := i.defaultMax
	if doc.MaxClients != nil {
		limit = *doc.MaxClients
	}

	clientID, secret, err := generate()
	if err != nil {
		return nil, nil, err
	}
	md := Metadata(req.Metadata)
	if md == nil {
		md = Metadata{}
	}
	row := &Client{
		ID: uuid.New(), TenantID: tenantID, HydraClientID: clientID, Name: req.Name,
		Audience: req.Audience, Scopes: scopes, Metadata: md, AuthMethod: authMethod, IssuedBy: issuedBy,
		ExpiresAt: expires, CreatedAt: i.now(),
	}
	// The count and the insert are one step: two requests that both see room
	// for one more cannot both take it.
	err = i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "m2m_clients:"+tenantID.String()).Error; err != nil {
			return fmt.Errorf("failed to serialize issuing: %w", err)
		}
		var held int64
		if err := tx.Model(&Client{}).
			Where("tenant_id = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", tenantID, i.now()).
			Count(&held).Error; err != nil {
			return fmt.Errorf("failed to count the tenant's clients: %w", err)
		}
		if int(held) >= limit {
			return &LimitError{Max: limit}
		}
		if err := tx.Create(row).Error; err != nil {
			return fmt.Errorf("failed to record the client: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	if _, err := i.hydra.CreateOAuth2Client(&hydra.OAuth2Client{
		ClientID:                clientID,
		ClientSecret:            secret,
		ClientName:              req.Name,
		Audience:                req.Audience,
		GrantTypes:              []string{"client_credentials"},
		ResponseTypes:           []string{},
		Scope:                   strings.Join(scopes, " "),
		TokenEndpointAuthMethod: authMethod,
	}); err != nil {
		// A row without a client in the authorization server would count against
		// the tenant's limit and name a credential that does not exist.
		i.db.WithContext(ctx).Delete(&Client{}, "id = ?", row.ID)
		i.logger.Error("Failed to register a machine-to-machine client with the authorization server, rolled back",
			zap.Error(err), zap.String("hydra_client_id", clientID), zap.String("tenant_id", tenantID.String()))
		return nil, nil, fmt.Errorf("failed to register the client with the authorization server: %w", err)
	}
	return row, &Credentials{ClientID: clientID, ClientSecret: secret}, nil
}

// allowed returns the scopes to register: the ones asked for, each of which
// every named audience allows. A client naming several APIs gets a scope only
// when all of them give it — a token carries one scope list and every audience,
// so a scope one API allows must not ride on a token for another.
func allowed(doc Document, audience, scopes []string) ([]string, error) {
	byAudience := make(map[string]map[string]bool, len(doc.Resources))
	for _, r := range doc.Resources {
		set := make(map[string]bool, len(r.Scopes))
		for _, s := range r.Scopes {
			set[s] = true
		}
		byAudience[r.Audience] = set
	}
	seen := map[string]bool{}
	for _, a := range audience {
		if _, ok := byAudience[a]; !ok {
			return nil, &NotAllowedError{Reason: "the tenant has not registered this audience: " + a}
		}
		if seen[a] {
			return nil, &InvalidError{Reason: "an audience can be named once: " + a}
		}
		seen[a] = true
	}
	given := map[string]bool{}
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if given[s] {
			return nil, &InvalidError{Reason: "a scope can be named once: " + s}
		}
		given[s] = true
		for _, a := range audience {
			if !byAudience[a][s] {
				return nil, &NotAllowedError{Reason: fmt.Sprintf("the scope %q is not one that %s allows", s, a)}
			}
		}
		out = append(out, s)
	}
	return out, nil
}

// expiry works out when a client ends: as asked, within the tenant's longest
// lifetime, and at that longest lifetime when it asked for none and there is one.
func expiry(doc Document, expiresIn *int, now time.Time) (*time.Time, error) {
	seconds := 0
	switch {
	case expiresIn != nil:
		if *expiresIn < minLifetime {
			return nil, &InvalidError{Reason: fmt.Sprintf("expires_in is at least %d seconds", minLifetime)}
		}
		seconds = *expiresIn
		if doc.MaxLifetimeSeconds != nil && seconds > *doc.MaxLifetimeSeconds {
			return nil, &NotAllowedError{Reason: fmt.Sprintf("the tenant allows a client to live at most %d seconds", *doc.MaxLifetimeSeconds)}
		}
	case doc.MaxLifetimeSeconds != nil:
		seconds = *doc.MaxLifetimeSeconds
	default:
		return nil, nil
	}
	at := now.Add(time.Duration(seconds) * time.Second)
	return &at, nil
}

func generate() (clientID, secret string, err error) {
	id := make([]byte, 16)
	sec := make([]byte, 32)
	if _, err = rand.Read(id); err != nil {
		return "", "", fmt.Errorf("crypto/rand failed: %w", err)
	}
	if _, err = rand.Read(sec); err != nil {
		return "", "", fmt.Errorf("crypto/rand failed: %w", err)
	}
	return "authway_m2m_" + base64.RawURLEncoding.EncodeToString(id), base64.RawURLEncoding.EncodeToString(sec), nil
}

func (i *issuer) List(ctx context.Context, tenantID uuid.UUID, limit, offset int) ([]Client, int64, error) {
	var total int64
	if err := i.db.WithContext(ctx).Model(&Client{}).Where("tenant_id = ?", tenantID).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count the tenant's clients: %w", err)
	}
	var rows []Client
	if err := i.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("created_at DESC, id").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list the tenant's clients: %w", err)
	}
	return rows, total, nil
}

func (i *issuer) Get(ctx context.Context, tenantID, id uuid.UUID) (*Client, error) {
	var c Client
	err := i.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Take(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the client: %w", err)
	}
	return &c, nil
}

func (i *issuer) Revoke(ctx context.Context, tenantID, id uuid.UUID) error {
	c, err := i.Get(ctx, tenantID, id)
	if err != nil {
		return err
	}
	if c.RevokedAt == nil {
		now := i.now()
		if err := i.db.WithContext(ctx).Model(&Client{}).Where("id = ? AND revoked_at IS NULL", c.ID).Update("revoked_at", now).Error; err != nil {
			return fmt.Errorf("failed to revoke the client: %w", err)
		}
	}
	// The row is what ends the client; the authorization server's copy goes
	// after, and a failure there leaves a client no token can be issued to.
	if err := i.hydra.DeleteOAuth2Client(c.HydraClientID); err != nil {
		i.logger.Warn("Failed to delete a revoked machine-to-machine client from the authorization server — the revocation stands",
			zap.Error(err), zap.String("hydra_client_id", c.HydraClientID))
	}
	return nil
}

// tenantOn reports whether a tenant is on and not deleted.
func (i *issuer) tenantOn(ctx context.Context, tenantID uuid.UUID) (bool, error) {
	var active []bool
	if err := i.db.WithContext(ctx).Table("tenants").Where("id = ? AND deleted_at IS NULL", tenantID).Pluck("active", &active).Error; err != nil {
		return false, fmt.Errorf("failed to read the tenant: %w", err)
	}
	return len(active) == 1 && active[0], nil
}

func (i *issuer) ByHydraClientID(hydraClientID string) (*Client, error) {
	var c Client
	err := i.db.Where("hydra_client_id = ?", hydraClientID).Take(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read the client: %w", err)
	}
	return &c, nil
}

func (i *issuer) StillAllowed(ctx context.Context, c *Client) (bool, error) {
	// A tenant turned off or deleted stops its clients as it stops its
	// applications: no token, and the ones out there are answered inactive.
	if on, err := i.tenantOn(ctx, c.TenantID); err != nil || !on {
		return false, err
	}
	doc, err := i.policy.Get(ctx, c.TenantID)
	if err != nil {
		return false, err
	}
	_, err = allowed(doc, c.Audience, c.Scopes)
	var notAllowed *NotAllowedError
	if errors.As(err, &notAllowed) {
		return false, nil
	}
	return err == nil, err
}
