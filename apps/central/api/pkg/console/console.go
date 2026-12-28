// Package console holds the accounts that administer Authway and what each
// may administer.
//
// A console account is a user of one tenant, the system tenant
// (tenants.is_system): it signs in like any user — password, second factor,
// providers, invitation — and the console presents its access token to the
// administration API. A membership says what the account administers:
// RoleOperator every tenant, as the admin key does, or RoleOwner/RoleAdmin one
// tenant.
package console

import (
	"context"
	"errors"
	"slices"
	"time"

	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Audience is the audience of the access tokens the administration API takes
// from a console account. The console's client is registered with it in the
// system tenant; a token without it — a token any other application of that
// tenant holds — administers nothing.
const Audience = client.ConsoleAudience

// RoleOperator takes the platform's actions on every tenant, and reaches
// into one through support access.
const RoleOperator = "operator"

// Membership is what one console account administers.
type Membership struct {
	ID        uuid.UUID  `json:"id" gorm:"type:uuid;primaryKey"`
	UserID    uuid.UUID  `json:"user_id" gorm:"type:uuid;not null"`
	TenantID  *uuid.UUID `json:"tenant_id" gorm:"type:uuid"`
	Role      string     `json:"role" gorm:"size:16;not null"`
	CreatedAt time.Time  `json:"created_at" gorm:"not null"`
}

// Account is whom a listed membership is of.
type Account struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	// Active is false while the account is suspended: it administers nothing.
	Active bool `json:"active"`
}

// Listed is a membership with its account.
type Listed struct {
	Membership
	Account Account `json:"account" gorm:"embedded;embeddedPrefix:account_"`
}

// TableName is the table of memberships.
func (Membership) TableName() string { return "console_memberships" }

var (
	// ErrNoSystemTenant: no tenant has been chosen for console accounts.
	ErrNoSystemTenant = errors.New("console: no system tenant")
	// ErrNotConsoleAccount: the user is not an account of the system tenant.
	ErrNotConsoleAccount = errors.New("console: not an account of the system tenant")
	// ErrUnknownTenant: the membership names a tenant that does not exist.
	ErrUnknownTenant = errors.New("console: unknown tenant")
	// ErrInvalidRole: the role does not fit the membership (operator without
	// a tenant, owner or admin with one).
	ErrInvalidRole = errors.New("console: invalid role")
	// ErrSystemTenantInUse: console accounts of the current system tenant
	// still hold memberships, so it cannot be replaced.
	ErrSystemTenantInUse = errors.New("console: the system tenant has members")
	// ErrNotFound: no such membership.
	ErrNotFound = errors.New("console: membership not found")
	// ErrLastOperator: without the membership no account in force would be an
	// operator.
	ErrLastOperator = errors.New("console: the last operator")
	// ErrSystemTenantMembership: the system tenant is administered by
	// operators only. Its users are the console accounts; whoever could
	// change them — an address, a password, a suspension — could take an
	// operator's account.
	ErrSystemTenantMembership = errors.New("console: the system tenant is administered by operators only")
)

// Service reads and changes console memberships.
type Service struct {
	db *gorm.DB
}

// NewService returns a Service on db.
func NewService(db *gorm.DB) *Service { return &Service{db: db} }

// SystemTenant returns the tenant whose accounts sign in to the console.
func (s *Service) SystemTenant(ctx context.Context) (*tenant.Tenant, error) {
	var t tenant.Tenant
	err := s.db.WithContext(ctx).Where("is_system").Take(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNoSystemTenant
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// SystemTenantID returns the id of the tenant whose accounts sign in to the
// console.
func (s *Service) SystemTenantID(ctx context.Context) (uuid.UUID, error) {
	t, err := s.SystemTenant(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	return t.ID, nil
}

// SetSystemTenant makes the tenant the one whose accounts sign in to the
// console. Replacing a system tenant whose accounts hold memberships is
// refused — those accounts would keep memberships nobody can use.
func (s *Service) SetSystemTenant(ctx context.Context, id uuid.UUID) (*tenant.Tenant, error) {
	var chosen tenant.Tenant
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&chosen).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrUnknownTenant
			}
			return err
		}
		if chosen.IsSystem {
			return nil
		}
		var members int64
		if err := tx.Model(&Membership{}).Count(&members).Error; err != nil {
			return err
		}
		if members > 0 {
			return ErrSystemTenantInUse
		}
		if err := tx.Model(&tenant.Tenant{}).Where("is_system").Update("is_system", false).Error; err != nil {
			return err
		}
		if err := tx.Model(&chosen).Update("is_system", true).Error; err != nil {
			return err
		}
		chosen.IsSystem = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &chosen, nil
}

// The system tenant EnsureSystemTenant makes.
const (
	systemTenantName = "Authway console"
	systemTenantSlug = "console"
)

// EnsureSystemTenant returns the system tenant, making one where none has been
// chosen: a tenant of its own, which people join by invitation. A tenant that
// has its slug already, or had it when it was deleted, is somebody's and is not
// taken over (ErrNoSystemTenant).
func (s *Service) EnsureSystemTenant(ctx context.Context) (t *tenant.Tenant, created bool, err error) {
	if t, err = s.SystemTenant(ctx); !errors.Is(err, ErrNoSystemTenant) {
		return t, false, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Of two first calls at once one makes it, and the other finds it.
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('authway.system_tenant'))`).Error; err != nil {
			return err
		}
		in := NewService(tx)
		if t, err = in.SystemTenant(ctx); !errors.Is(err, ErrNoSystemTenant) {
			return err
		}
		var taken int64
		if err := tx.Unscoped().Model(&tenant.Tenant{}).Where("slug = ?", systemTenantSlug).Count(&taken).Error; err != nil {
			return err
		}
		if taken > 0 {
			return ErrNoSystemTenant
		}
		created = true
		t, err = tenant.NewService(tx).CreateTenant(tenant.CreateTenantRequest{
			Name: systemTenantName, Slug: systemTenantSlug,
			Description: "The accounts that administer Authway.",
		})
		if err != nil {
			return err
		}
		t, err = in.SetSystemTenant(ctx, t.ID)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return t, created, nil
}

// CheckGrant refuses a role that could not be given: one that does not fit the
// tenant (ErrInvalidRole), or a tenant that is not there or is the system
// tenant.
func (s *Service) CheckGrant(ctx context.Context, tenantID *uuid.UUID, role string) error {
	if !fits(tenantID, role) {
		return ErrInvalidRole
	}
	if tenantID == nil {
		return nil
	}
	var t tenant.Tenant
	err := s.db.WithContext(ctx).Where("id = ?", *tenantID).Take(&t).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ErrUnknownTenant
	case err != nil:
		return err
	case t.IsSystem:
		return ErrSystemTenantMembership
	}
	return nil
}

// fits reports whether a membership may have the role: operator without a
// tenant, owner or admin with one.
func fits(tenantID *uuid.UUID, role string) bool {
	if tenantID == nil {
		return role == RoleOperator
	}
	return role == string(tenantscope.RoleOwner) || role == string(tenantscope.RoleAdmin)
}

// MembershipsOf returns the memberships of a console account.
func (s *Service) MembershipsOf(ctx context.Context, userID uuid.UUID) ([]Membership, error) {
	var ms []Membership
	err := s.db.WithContext(ctx).Where("user_id = ?", userID).Order("created_at").Find(&ms).Error
	return ms, err
}

// ScopeOf turns an account's memberships, and the tenants it holds open
// support access to, into what it administers. An operator takes the
// platform's actions and reaches into the tenants it has opened support
// access to — as their owner — and no others: a tenant membership it also
// holds does not count, since giving roles is the platform's and an operator
// could otherwise give itself one and enter unrecorded.
func ScopeOf(ms []Membership, support map[uuid.UUID]uuid.UUID) tenantscope.Scope {
	tenants := map[uuid.UUID]tenantscope.Role{}
	if !IsOperator(ms) {
		for _, m := range ms {
			if m.TenantID != nil {
				tenants[*m.TenantID] = tenantscope.Role(m.Role)
			}
		}
		return tenantscope.Only(tenants)
	}
	for id := range support {
		tenants[id] = tenantscope.RoleOwner
	}
	return tenantscope.Operator(tenants)
}

// List returns the memberships of the given tenants, or, with all set, every
// membership — operators included — each with its account.
func (s *Service) List(ctx context.Context, tenants []uuid.UUID, all bool) ([]Listed, error) {
	q := s.db.WithContext(ctx).Table("console_memberships m").
		Select("m.*, u.email AS account_email, coalesce(u.name, '') AS account_name, u.active AS account_active").
		Joins("JOIN users u ON u.id = m.user_id").Order("m.created_at, m.id")
	ms := []Listed{}
	if !all {
		if len(tenants) == 0 {
			return ms, nil
		}
		q = q.Where("m.tenant_id IN ?", tenants)
	}
	err := q.Scan(&ms).Error
	return ms, err
}

// Get returns a membership by id.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (*Membership, error) {
	var m Membership
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// Put gives a console account a role: in the tenant, or, with tenantID nil,
// the operator role. An account holds one role per tenant; putting another
// replaces it. created reports whether the membership is new.
func (s *Service) Put(ctx context.Context, userID uuid.UUID, tenantID *uuid.UUID, role string) (m *Membership, created bool, err error) {
	if !fits(tenantID, role) {
		return nil, false, ErrInvalidRole
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var system tenant.Tenant
		if err := tx.Where("is_system").Take(&system).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNoSystemTenant
			}
			return err
		}
		var accounts int64
		if err := tx.Table("users").Where("id = ? AND tenant_id = ?", userID, system.ID).Count(&accounts).Error; err != nil {
			return err
		}
		if accounts == 0 {
			return ErrNotConsoleAccount
		}
		if tenantID != nil && *tenantID == system.ID {
			return ErrSystemTenantMembership
		}
		if tenantID != nil {
			var tenants int64
			if err := tx.Model(&tenant.Tenant{}).Where("id = ?", *tenantID).Count(&tenants).Error; err != nil {
				return err
			}
			if tenants == 0 {
				return ErrUnknownTenant
			}
		}
		q := tx.Where("user_id = ?", userID)
		if tenantID == nil {
			q = q.Where("tenant_id IS NULL")
		} else {
			q = q.Where("tenant_id = ?", *tenantID)
		}
		var existing Membership
		switch err := q.Take(&existing).Error; {
		case err == nil:
			if err := tx.Model(&existing).Update("role", role).Error; err != nil {
				return err
			}
			existing.Role = role
			m = &existing
			return nil
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return err
		}
		m = &Membership{ID: uuid.New(), UserID: userID, TenantID: tenantID, Role: role, CreatedAt: time.Now().UTC()}
		created = true
		return tx.Create(m).Error
	})
	if err != nil {
		return nil, false, err
	}
	return m, created, nil
}

// RemoveKeepingAnOperator deletes a membership unless it is the last operator's:
// without one nobody could sign in to give the role again.
func (s *Service) RemoveKeepingAnOperator(ctx context.Context, id uuid.UUID) error {
	return s.operatorsInTurn(ctx, func(tx *gorm.DB) error {
		in := NewService(tx)
		m, err := in.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := in.Remove(ctx, id); err != nil || m.Role != RoleOperator {
			return err
		}
		return anOperatorBeside(tx, uuid.Nil)
	})
}

// EndingAccount runs end, which deletes or suspends the account, unless the
// account is the last operator's (ErrLastOperator). An operator administers with
// an account in force only: while end runs no other operator leaves, and when it
// fails nothing has changed.
func (s *Service) EndingAccount(ctx context.Context, userID uuid.UUID, end func() error) error {
	ms, err := s.MembershipsOf(ctx, userID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(ms, func(m Membership) bool { return m.Role == RoleOperator }) {
		return end()
	}
	return s.operatorsInTurn(ctx, func(tx *gorm.DB) error {
		if err := anOperatorBeside(tx, userID); err != nil {
			return err
		}
		return end()
	})
}

// operatorsInTurn runs change in a transaction while no other operator is being
// taken away: two who leave at once must not both.
func (s *Service) operatorsInTurn(ctx context.Context, change func(tx *gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('authway.last_operator'))`).Error; err != nil {
			return err
		}
		return change(tx)
	})
}

// anOperatorBeside is ErrLastOperator when no account in force but userID's is
// an operator.
func anOperatorBeside(tx *gorm.DB, userID uuid.UUID) error {
	var others int64
	if err := tx.Table("console_memberships m").Joins("JOIN users u ON u.id = m.user_id").
		Where("m.role = ? AND u.active AND u.id <> ?", RoleOperator, userID).Count(&others).Error; err != nil {
		return err
	}
	if others == 0 {
		return ErrLastOperator
	}
	return nil
}

// Remove deletes a membership.
func (s *Service) Remove(ctx context.Context, id uuid.UUID) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&Membership{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
