package tenant

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Service handles tenant operations
type Service struct {
	db *gorm.DB
}

// NewService creates a new tenant service
func NewService(db *gorm.DB) *Service {
	return &Service{db: db}
}

// CreateTenant creates a new tenant
func (s *Service) CreateTenant(req CreateTenantRequest) (*Tenant, error) {
	// Check if slug already exists (including soft-deleted records)
	var existing Tenant
	err := s.db.Unscoped().Where("slug = ?", req.Slug).First(&existing).Error

	if err == nil {
		// Slug exists
		if existing.DeletedAt.Valid {
			// Soft-deleted tenant found, restore it with new data
			existing.Name = req.Name
			existing.Description = req.Description
			existing.Settings = req.Settings
			existing.Active = true
			existing.DeletedAt = gorm.DeletedAt{} // Clear deleted_at

			if err := s.db.Unscoped().Save(&existing).Error; err != nil {
				return nil, fmt.Errorf("failed to restore tenant: %w", err)
			}
			return &existing, nil
		}
		// Active tenant with same slug exists
		return nil, ErrDuplicateSlug
	}

	// Handle errors other than "not found"
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("failed to check existing tenant: %w", err)
	}

	// Create new tenant
	tenant := &Tenant{
		Name:        req.Name,
		Slug:        req.Slug,
		Description: req.Description,
		Settings:    req.Settings,
		Active:      true,
	}

	if err := s.db.Create(tenant).Error; err != nil {
		return nil, fmt.Errorf("failed to create tenant: %w", err)
	}

	return tenant, nil
}

// GetTenantBySlug retrieves tenant by slug
func (s *Service) GetTenantBySlug(slug string) (*Tenant, error) {
	var tenant Tenant
	if err := s.db.Where("slug = ? AND deleted_at IS NULL", slug).First(&tenant).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("failed to get tenant: %w", err)
	}
	return &tenant, nil
}

// GetTenantByID retrieves tenant by ID
func (s *Service) GetTenantByID(id uuid.UUID) (*Tenant, error) {
	var tenant Tenant
	if err := s.db.Where("id = ? AND deleted_at IS NULL", id).First(&tenant).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("failed to get tenant: %w", err)
	}
	return &tenant, nil
}

// Name is the tenant's name — the organization an account belongs to, as
// mail to the account names it — or "" when it cannot be read.
func (s *Service) Name(id uuid.UUID) string {
	t, err := s.GetTenantByID(id)
	if err != nil {
		return ""
	}
	return t.Name
}

// SignupMode is who may make an account in the tenant without an invitation
// (TenantSettings.Signup); SignupModeClosed for a tenant that cannot be read,
// which is the answer invitation.Gate gives it too. It is a property of the
// tenant, not of any address, so a screen may show it to anyone who holds one
// of the tenant's application ids.
func (s *Service) SignupMode(id uuid.UUID) string {
	t, err := s.GetTenantByID(id)
	if err != nil {
		return SignupModeClosed
	}
	return t.Settings.Signup()
}

// ApprovesSignup reports whether an administrator looks at each person who
// signs up in the tenant (TenantSettings.ApprovesSignup).
func (s *Service) ApprovesSignup(id uuid.UUID) bool {
	t, err := s.GetTenantByID(id)
	return err == nil && t.Settings.ApprovesSignup()
}

// SignupDomains are the email domains a person may sign themselves up from in
// the tenant: its allowed_domains where the mode is domains, nil in the others.
func (s *Service) SignupDomains(id uuid.UUID) []string {
	t, err := s.GetTenantByID(id)
	if err != nil || t.Settings.Signup() != SignupModeDomains {
		return nil
	}
	return t.Settings.AllowedDomains
}

// SignupContact is whom the tenant has a person without an invitation ask (its
// signup_contact setting); "" when it names nobody, takes people in by
// themselves, or cannot be read.
func (s *Service) SignupContact(id uuid.UUID) string {
	t, err := s.GetTenantByID(id)
	if err != nil {
		return ""
	}
	return t.Settings.Contact()
}

// AutomationAccounts reports whether the tenant allows accounts a program
// operates (its automation_accounts setting); false when it cannot be read.
func (s *Service) AutomationAccounts(id uuid.UUID) bool {
	t, err := s.GetTenantByID(id)
	return err == nil && t.Settings.AutomationAccounts
}

// AllowAutomationAccounts turns the tenant's automation_accounts setting on
// and leaves the others as they are, also those someone changes meanwhile.
func (s *Service) AllowAutomationAccounts(id uuid.UUID) error {
	res := s.db.Exec(`UPDATE tenants SET settings = jsonb_set(settings::jsonb, '{automation_accounts}', 'true'), updated_at = now()
		WHERE id = ? AND deleted_at IS NULL`, id)
	if res.Error != nil {
		return fmt.Errorf("failed to update tenant: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// SessionTimeout is how long a sign-in session of the tenant's users lasts
// (its session_timeout setting), or zero when the tenant has none or cannot
// be read — the caller then applies its default.
func (s *Service) SessionTimeout(id uuid.UUID) time.Duration {
	tenant, err := s.GetTenantByID(id)
	if err != nil {
		return 0
	}
	return time.Duration(tenant.Settings.SessionTimeout) * time.Minute
}

// SlidingSessions reports whether the tenant's sessions go on while they are
// used (its sliding_sessions setting); false when it cannot be read.
func (s *Service) SlidingSessions(id uuid.UUID) bool {
	t, err := s.GetTenantByID(id)
	return err == nil && t.Settings.SlidingSessions
}

// PeopleManagersEditGroups reports whether the tenant lets its people managers
// change who is in its groups; false when it cannot be read.
func (s *Service) PeopleManagersEditGroups(id uuid.UUID) bool {
	t, err := s.GetTenantByID(id)
	return err == nil && t.Settings.PeopleManagersEditGroups
}

// PasswordMinLength is the least password length the tenant asks of its
// users (its password_min_length setting), or zero when it asks for none or
// cannot be read — the rule every tenant gets then stands alone.
func (s *Service) PasswordMinLength(id uuid.UUID) int {
	tenant, err := s.GetTenantByID(id)
	if err != nil {
		return 0
	}
	return tenant.Settings.PasswordMinLength
}

// ListTenants lists all active tenants
func (s *Service) ListTenants() ([]Tenant, error) {
	var tenants []Tenant
	if err := s.db.Where("deleted_at IS NULL").Order("created_at DESC").Find(&tenants).Error; err != nil {
		return nil, fmt.Errorf("failed to list tenants: %w", err)
	}
	return tenants, nil
}

// UpdateTenant updates tenant information
func (s *Service) UpdateTenant(id uuid.UUID, req UpdateTenantRequest) (*Tenant, error) {
	tenant, err := s.GetTenantByID(id)
	if err != nil {
		return nil, err
	}

	// Prevent updating default tenant slug or deletion
	if tenant.IsDefaultTenant() && req.Active != nil && !*req.Active {
		return nil, ErrCannotDeactivateDefault
	}
	// Turning the system tenant off would lock every console account out.
	if tenant.IsSystem && req.Active != nil && !*req.Active {
		return nil, ErrSystemTenantProtected
	}

	// Update fields
	if req.Name != "" {
		tenant.Name = req.Name
	}
	if req.Description != nil {
		tenant.Description = *req.Description
	}
	if req.Settings != nil {
		tenant.Settings = *req.Settings
	}
	if req.Active != nil {
		tenant.Active = *req.Active
	}

	if err := s.db.Save(tenant).Error; err != nil {
		return nil, fmt.Errorf("failed to update tenant: %w", err)
	}

	return tenant, nil
}

// DeleteTenant soft deletes a tenant
func (s *Service) DeleteTenant(id uuid.UUID) error {
	tenant, err := s.GetTenantByID(id)
	if err != nil {
		return err
	}

	// Prevent deleting default tenant
	if tenant.IsDefaultTenant() {
		return ErrCannotDeleteDefault
	}
	if tenant.IsSystem {
		return ErrSystemTenantProtected
	}

	// Check if tenant has active (non-deleted) users
	var userCount int64
	if err := s.db.Table("users").Where("tenant_id = ?", id).Count(&userCount).Error; err != nil {
		return fmt.Errorf("failed to check user count: %w", err)
	}
	if userCount > 0 {
		return ErrHasUsers
	}

	// Check if tenant has active (non-deleted) clients
	var clientCount int64
	// Clients Authway registered itself (the account screen's) do not count:
	// they go with the tenant (Handler.OnDeleted).
	if err := s.db.Table("clients").Where("tenant_id = ? AND deleted_at IS NULL AND NOT is_system", id).Count(&clientCount).Error; err != nil {
		return fmt.Errorf("failed to check client count: %w", err)
	}
	if clientCount > 0 {
		return ErrHasClients
	}

	// Check if tenant has active (non-revoked) scoped service_client
	// credentials. These are the same kind of standing access ErrHasClients
	// guards against — soft-deleting the tenant here without also revoking
	// them would leave a working credential for a tenant that no longer
	// admin-manages it (the create-time existence check other packages run
	// is a raw `active = true` query that a soft delete alone doesn't clear).
	var serviceClientCount int64
	if err := s.db.Table("service_clients").Where("tenant_id = ? AND revoked_at IS NULL", id).Count(&serviceClientCount).Error; err != nil {
		return fmt.Errorf("failed to check service client count: %w", err)
	}
	if serviceClientCount > 0 {
		return ErrHasServiceClients
	}

	// Machine-to-machine clients the tenant issued are standing access of the
	// same kind, and the authorization server holds their credentials.
	var m2mCount int64
	if err := s.db.Table("m2m_clients").Where("tenant_id = ? AND revoked_at IS NULL", id).Count(&m2mCount).Error; err != nil {
		return fmt.Errorf("failed to check machine-to-machine client count: %w", err)
	}
	if m2mCount > 0 {
		return ErrHasM2MClients
	}

	// The row stays (soft delete), so what hangs on it does not go by itself:
	// its login domains would go on being proved, and served.
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM login_domains WHERE tenant_id = ?`, id).Error; err != nil {
			return err
		}
		return tx.Delete(tenant).Error
	}); err != nil {
		return fmt.Errorf("failed to delete tenant: %w", err)
	}

	return nil
}

// GetDefaultTenant retrieves the default tenant. It looks up by
// DefaultTenantID first, falling back to the "default" slug — the same
// dual check EnsureDefaultTenant already performs (below) and IsDefaultTenant
// already treats as equivalent (models.go), because 000_initial_schema.sql
// seeds the default tenant with a database-generated UUID, never
// DefaultTenantID. On any normally-migrated database the ID lookup always
// misses; only a database that ran a since-removed code path that honored
// the constant would hit it.
func (s *Service) GetDefaultTenant() (*Tenant, error) {
	t, err := s.GetTenantByID(DefaultTenantID)
	if err == nil {
		return t, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	return s.GetTenantBySlug("default")
}

// EnsureDefaultTenant ensures the default tenant exists
func (s *Service) EnsureDefaultTenant() error {
	var tenant Tenant

	// Use Silent logger to suppress expected "record not found" logs
	silentDB := s.db.Session(&gorm.Session{Logger: s.db.Logger.LogMode(logger.Silent)})

	// Check by ID first (including soft-deleted)
	err := silentDB.Unscoped().Where("id = ?", DefaultTenantID).First(&tenant).Error
	if err == nil {
		// Default tenant exists (active or soft-deleted)
		if tenant.DeletedAt.Valid {
			// Restore soft-deleted default tenant
			return s.db.Model(&tenant).Update("deleted_at", nil).Error
		}
		return nil
	}

	// Check by slug (in case ID is different but slug exists)
	err = silentDB.Unscoped().Where("slug = ?", "default").First(&tenant).Error
	if err == nil {
		// Tenant with slug 'default' exists, just return (don't create duplicate)
		if tenant.DeletedAt.Valid {
			return s.db.Model(&tenant).Update("deleted_at", nil).Error
		}
		return nil
	}

	// Both checks failed with non-RecordNotFound error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return fmt.Errorf("failed to check default tenant: %w", err)
	}

	// Create default tenant
	defaultTenant := &Tenant{
		ID:          DefaultTenantID,
		Name:        "Default",
		Slug:        "default",
		Description: "Default tenant for backward compatibility and initial setup",
		Settings: TenantSettings{
			PasswordMinLength: 8,
			SessionTimeout:    60,
			AllowedDomains:    []string{},
		},
		Active: true,
	}

	if err := s.db.Create(defaultTenant).Error; err != nil {
		return fmt.Errorf("failed to create default tenant: %w", err)
	}

	return nil
}

// CreateSingleTenant creates a single tenant for Single Tenant Mode
func (s *Service) CreateSingleTenant(name, slug string) (*Tenant, error) {
	// Check if tenant already exists
	var existing Tenant
	if err := s.db.Where("slug = ?", slug).First(&existing).Error; err == nil {
		// Tenant already exists, return it
		return &existing, nil
	}

	// Create new tenant
	tenant := &Tenant{
		Name:        name,
		Slug:        slug,
		Description: fmt.Sprintf("Single tenant for %s", name),
		Settings: TenantSettings{
			PasswordMinLength: 8,
			SessionTimeout:    60,
			AllowedDomains:    []string{},
		},
		Active: true,
	}

	if err := s.db.Create(tenant).Error; err != nil {
		return nil, fmt.Errorf("failed to create single tenant: %w", err)
	}

	return tenant, nil
}
