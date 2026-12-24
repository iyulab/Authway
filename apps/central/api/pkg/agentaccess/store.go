// Package agentaccess lets a program that builds or tests an application ask
// for access to a tenant, and an owner of the tenant decide once what it may
// do and until when (dev-docs/agent-access.md).
package agentaccess

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/tokenhash"
)

const (
	// Lifetime is how long a request waits for its decision, and an approved
	// one to be collected.
	Lifetime = 10 * time.Minute
	// PollInterval is how often an agent may ask whether it is decided.
	PollInterval = 5 * time.Second

	DefaultDays = 90
	MaxDays     = 365
)

const (
	StatusWaiting   = "waiting"
	StatusApproved  = "approved"
	StatusRefused   = "refused"
	StatusCollected = "collected"
)

var (
	// ErrNotFound is a request that does not exist or is past its end.
	ErrNotFound = errors.New("the request does not exist, or has expired")
	// ErrDecided is a request someone decided already.
	ErrDecided = errors.New("the request was decided already")
	// ErrMoreThanAsked is an approval of more than the agent asked for.
	ErrMoreThanAsked = errors.New("more than was asked cannot be approved")
)

// Request is an agent's request for access. Its secret is what the agent
// collects the credential with; only its hash is kept.
type Request struct {
	ID          uuid.UUID      `gorm:"type:uuid;primaryKey"`
	SecretHash  string         `gorm:"not null"`
	UserCode    string         `gorm:"not null"`
	Name        string         `gorm:"not null"`
	Permissions pq.StringArray `gorm:"type:text[];not null"`
	Days        int            `gorm:"not null"`
	Status      string         `gorm:"not null"`
	TenantID    *uuid.UUID     `gorm:"type:uuid"`
	ApprovedBy  string         `gorm:"not null"`
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// TableName names Request's table.
func (Request) TableName() string { return "agent_access_requests" }

// Store keeps the requests.
type Store struct {
	db  *gorm.DB
	now func() time.Time
}

// NewStore returns a Store.
func NewStore(db *gorm.DB) *Store { return &Store{db: db, now: time.Now} }

// codeLetters leaves out what is read as something else, and vowels, so that a
// code spells nothing (RFC 8628 section 6.1).
const codeLetters = "BCDFGHJKLMNPQRSTVWXZ"

func newCode() (string, error) {
	code := make([]byte, 0, 9)
	for i := range 8 {
		if i == 4 {
			code = append(code, '-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(codeLetters))))
		if err != nil {
			return "", err
		}
		code = append(code, codeLetters[n.Int64()])
	}
	return string(code), nil
}

// Ask keeps a new request and returns it with its secret.
func (s *Store) Ask(ctx context.Context, name string, permissions []string, days int) (*Request, string, error) {
	secret, err := tokenhash.Generate()
	if err != nil {
		return nil, "", err
	}
	code, err := newCode()
	if err != nil {
		return nil, "", err
	}
	now := s.now().UTC()
	// Nothing is left of the ones nobody will ask about again.
	if err := s.db.WithContext(ctx).Where("expires_at < ?", now.Add(-24*time.Hour)).Delete(&Request{}).Error; err != nil {
		return nil, "", fmt.Errorf("failed to clear old agent access requests: %w", err)
	}
	r := &Request{
		ID: uuid.New(), SecretHash: tokenhash.Hash(secret), UserCode: code, Name: name,
		Permissions: permissions, Days: days, Status: StatusWaiting,
		CreatedAt: now, ExpiresAt: now.Add(Lifetime),
	}
	if err := s.db.WithContext(ctx).Create(r).Error; err != nil {
		return nil, "", fmt.Errorf("failed to keep an agent access request: %w", err)
	}
	return r, secret, nil
}

// Get returns a request that is not past its end.
func (s *Store) Get(ctx context.Context, id uuid.UUID) (*Request, error) {
	return s.one(ctx, "id = ?", id)
}

func (s *Store) one(ctx context.Context, where string, arg any) (*Request, error) {
	var found []Request
	if err := s.db.WithContext(ctx).Where(where, arg).Where("expires_at > ?", s.now().UTC()).Limit(1).Find(&found).Error; err != nil {
		return nil, fmt.Errorf("failed to read an agent access request: %w", err)
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return &found[0], nil
}

// Approve decides a waiting request: tenantID, and of what was asked, what is
// allowed and for how long. It is then collected within another Lifetime.
func (s *Store) Approve(ctx context.Context, id, tenantID uuid.UUID, permissions []string, days int, by string) (*Request, error) {
	r, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(permissions) == 0 || days < 1 || days > r.Days {
		return nil, ErrMoreThanAsked
	}
	for _, p := range permissions {
		if !slices.Contains(r.Permissions, p) {
			return nil, ErrMoreThanAsked
		}
	}
	return s.decide(ctx, id, map[string]any{
		"status": StatusApproved, "tenant_id": tenantID, "permissions": pq.StringArray(permissions),
		"days": days, "approved_by": by, "expires_at": s.now().UTC().Add(Lifetime),
	})
}

// Refuse decides a waiting request against the agent.
func (s *Store) Refuse(ctx context.Context, id uuid.UUID) (*Request, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return nil, err
	}
	return s.decide(ctx, id, map[string]any{"status": StatusRefused})
}

func (s *Store) decide(ctx context.Context, id uuid.UUID, to map[string]any) (*Request, error) {
	res := s.db.WithContext(ctx).Model(&Request{}).Where("id = ? AND status = ?", id, StatusWaiting).Updates(to)
	if res.Error != nil {
		return nil, fmt.Errorf("failed to decide an agent access request: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, ErrDecided
	}
	return s.Get(ctx, id)
}

// Collect returns the request secret names. When it was approved it is
// collected by this call: of two, one gets it, and the other is told it was
// collected.
func (s *Store) Collect(ctx context.Context, secret string) (r *Request, mine bool, err error) {
	r, err = s.one(ctx, "secret_hash = ?", tokenhash.Hash(secret))
	if err != nil || r.Status != StatusApproved {
		return r, false, err
	}
	res := s.db.WithContext(ctx).Model(&Request{}).Where("id = ? AND status = ?", r.ID, StatusApproved).Update("status", StatusCollected)
	if res.Error != nil {
		return nil, false, fmt.Errorf("failed to collect an agent access request: %w", res.Error)
	}
	return r, res.RowsAffected == 1, nil
}

// PutBack lets an approved request be collected again, after the credential
// could not be made.
func (s *Store) PutBack(ctx context.Context, id uuid.UUID) error {
	return s.db.WithContext(ctx).Model(&Request{}).Where("id = ? AND status = ?", id, StatusCollected).Update("status", StatusApproved).Error
}

// known are the permissions a request may name.
func known(permission string) bool {
	return slices.Contains(serviceclient.AgentPermissions, permission)
}
