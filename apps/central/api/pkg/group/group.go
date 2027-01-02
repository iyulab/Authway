// Package group keeps the groups of a tenant's people: a name for a set of
// accounts, said once for every application of the tenant (dev-docs/groups.md).
// What a group may do inside an application is the application's to decide.
package group

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"authway/apps/central/api/pkg/textmatch"
)

const (
	maxPerTenant   = 1000
	maxName        = 100
	maxDescription = 500

	// maxInToken is the most groups a token lists. A person in more gets
	// groups_overage instead: a cut list would look whole.
	maxInToken = 50

	// Scope is what a client asks for to be told a person's groups.
	Scope = "groups"
)

var (
	// ErrNotFound answers a group the tenant does not have.
	ErrNotFound = errors.New("group not found")
	// ErrNoAccount answers an account the tenant does not have.
	ErrNoAccount = errors.New("account not found")
	// ErrNameTaken refuses a name another group of the tenant has.
	ErrNameTaken = errors.New("another group has this name")
	// ErrFull refuses one group more than a tenant may have.
	ErrFull = fmt.Errorf("a tenant may have at most %d groups", maxPerTenant)
)

// InvalidError refuses a value a group cannot have.
type InvalidError struct{ Field, Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// Record is a group as it is stored.
type Record struct {
	ID          uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	TenantID    uuid.UUID `json:"-" gorm:"type:uuid"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName names the table groups are in.
func (Record) TableName() string { return "groups" }

// Membership is an account in a group. The tenant is part of both of its
// foreign keys.
type Membership struct {
	TenantID uuid.UUID `gorm:"type:uuid"`
	GroupID  uuid.UUID `gorm:"type:uuid;primaryKey"`
	UserID   uuid.UUID `gorm:"type:uuid;primaryKey"`
	AddedAt  time.Time `gorm:"autoCreateTime"`
}

// TableName names the table memberships are in.
func (Membership) TableName() string { return "group_members" }

// Group is a set of a tenant's accounts, with how many are in it.
type Group struct {
	Record
	MemberCount int64 `json:"member_count"`
}

// Member is an account in a group. Email and Name are for an administrator;
// a service credential reads them with the scope for reading users.
type Member struct {
	ID    uuid.UUID `json:"id"`
	Email string    `json:"email,omitempty"`
	Name  string    `json:"name,omitempty"`
	// Suspended says the account cannot sign in now; it stays in its groups.
	Suspended bool      `json:"suspended,omitempty"`
	AddedAt   time.Time `json:"added_at"`
}

// Store keeps groups. Every method acts in the one tenant it is given.
type Store struct{ db *gorm.DB }

// NewStore returns a Store.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

const selectGroup = `SELECT g.*, (SELECT count(*) FROM group_members m WHERE m.group_id = g.id) AS member_count FROM groups g `

// List returns one page of the tenant's groups whose name holds the text, by
// name, and how many there are. Empty text is all of them.
func (s *Store) List(ctx context.Context, tenantID uuid.UUID, text string, limit, offset int) ([]Group, int64, error) {
	db := s.db.WithContext(ctx)
	like := textmatch.Contains(text)
	var total int64
	if err := db.Raw("SELECT count(*) FROM groups WHERE tenant_id = ? AND name ILIKE ?", tenantID, like).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count groups: %w", err)
	}
	groups := []Group{}
	if err := db.Raw(selectGroup+"WHERE g.tenant_id = ? AND g.name ILIKE ? ORDER BY lower(g.name) LIMIT ? OFFSET ?", tenantID, like, limit, offset).Scan(&groups).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list groups: %w", err)
	}
	return groups, total, nil
}

// Get returns a group of the tenant.
func (s *Store) Get(ctx context.Context, tenantID, id uuid.UUID) (*Group, error) {
	return get(s.db.WithContext(ctx), tenantID, id)
}

func get(db *gorm.DB, tenantID, id uuid.UUID) (*Group, error) {
	var found []Group
	if err := db.Raw(selectGroup+"WHERE g.tenant_id = ? AND g.id = ?", tenantID, id).Scan(&found).Error; err != nil {
		return nil, fmt.Errorf("failed to read a group: %w", err)
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return &found[0], nil
}

// Named returns the tenant's group with this name, whatever its case.
func (s *Store) Named(ctx context.Context, tenantID uuid.UUID, name string) (*Group, error) {
	var found []Group
	if err := s.db.WithContext(ctx).Raw(selectGroup+"WHERE g.tenant_id = ? AND lower(g.name) = lower(?)", tenantID, strings.TrimSpace(name)).Scan(&found).Error; err != nil {
		return nil, fmt.Errorf("failed to find a group: %w", err)
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return &found[0], nil
}

// Create adds a group to the tenant.
func (s *Store) Create(ctx context.Context, tenantID uuid.UUID, name, description string) (*Group, error) {
	name, description, err := clean(name, description)
	if err != nil {
		return nil, err
	}
	var created *Group
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Two at once must not together pass the most a tenant may have.
		if err := tx.Exec("SELECT 1 FROM tenants WHERE id = ? FOR NO KEY UPDATE", tenantID).Error; err != nil {
			return fmt.Errorf("failed to hold the tenant's groups: %w", err)
		}
		var have int64
		if err := tx.Raw("SELECT count(*) FROM groups WHERE tenant_id = ?", tenantID).Scan(&have).Error; err != nil {
			return fmt.Errorf("failed to count groups: %w", err)
		}
		if have >= maxPerTenant {
			return ErrFull
		}
		id := uuid.New()
		if err := tx.Create(&Record{ID: id, TenantID: tenantID, Name: name, Description: description}).Error; err != nil {
			return named(err, "create")
		}
		created, err = get(tx, tenantID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// Update renames or describes a group; a nil value stays as it is. It reports
// whether anything changed.
func (s *Store) Update(ctx context.Context, tenantID, id uuid.UUID, name, description *string) (*Group, bool, error) {
	var updated *Group
	changed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT 1 FROM groups WHERE tenant_id = ? AND id = ? FOR NO KEY UPDATE", tenantID, id).Error; err != nil {
			return fmt.Errorf("failed to hold a group: %w", err)
		}
		g, err := get(tx, tenantID, id)
		if err != nil {
			return err
		}
		updated = g
		newName, newDescription := g.Name, g.Description
		if name != nil {
			newName = *name
		}
		if description != nil {
			newDescription = *description
		}
		if newName, newDescription, err = clean(newName, newDescription); err != nil {
			return err
		}
		if newName == g.Name && newDescription == g.Description {
			return nil
		}
		if err := tx.Exec("UPDATE groups SET name = ?, description = ?, updated_at = now() WHERE tenant_id = ? AND id = ?", newName, newDescription, tenantID, id).Error; err != nil {
			return named(err, "update")
		}
		changed = true
		updated, err = get(tx, tenantID, id)
		return err
	})
	if err != nil {
		return nil, false, err
	}
	return updated, changed, nil
}

// Delete removes a group and its memberships, and returns what it was.
func (s *Store) Delete(ctx context.Context, tenantID, id uuid.UUID) (*Group, error) {
	var gone []Group
	if err := s.db.WithContext(ctx).Raw("DELETE FROM groups WHERE tenant_id = ? AND id = ? RETURNING *", tenantID, id).Scan(&gone).Error; err != nil {
		return nil, fmt.Errorf("failed to delete a group: %w", err)
	}
	if len(gone) == 0 {
		return nil, ErrNotFound
	}
	return &gone[0], nil
}

// Members returns one page of a group's accounts in the order they were added,
// and how many it has.
func (s *Store) Members(ctx context.Context, tenantID, id uuid.UUID, limit, offset int) ([]Member, int64, error) {
	g, err := s.Get(ctx, tenantID, id)
	if err != nil {
		return nil, 0, err
	}
	members := []Member{}
	err = s.db.WithContext(ctx).Raw(`SELECT u.id, u.email, COALESCE(u.name, '') AS name, NOT u.active AS suspended, m.added_at
		FROM group_members m JOIN users u ON u.id = m.user_id
		WHERE m.tenant_id = ? AND m.group_id = ? ORDER BY m.added_at, u.id LIMIT ? OFFSET ?`, tenantID, id, limit, offset).Scan(&members).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list a group's members: %w", err)
	}
	return members, g.MemberCount, nil
}

// Add puts an account of the tenant in a group. It reports whether the account
// was not in it before.
func (s *Store) Add(ctx context.Context, tenantID, id, userID uuid.UUID) (bool, error) {
	if err := s.both(ctx, tenantID, id, userID); err != nil {
		return false, err
	}
	done := s.db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&Membership{TenantID: tenantID, GroupID: id, UserID: userID})
	var pg *pgconn.PgError
	if errors.As(done.Error, &pg) && pg.Code == foreignKeyViolation {
		// One of the two went between the check and the write.
		if pg.ConstraintName == "fk_group_members_account" {
			return false, ErrNoAccount
		}
		return false, ErrNotFound
	}
	if done.Error != nil {
		return false, fmt.Errorf("failed to add a member: %w", done.Error)
	}
	return done.RowsAffected > 0, nil
}

// AddIf is Add where allowed, which is asked with the group held: what it reads
// of the group, a role that is given to it included, does not change before the
// account is in it. Its error is returned as it is.
func (s *Store) AddIf(ctx context.Context, tenantID, id, userID uuid.UUID, allowed func(held *gorm.DB) error) (added bool, err error) {
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT 1 FROM groups WHERE tenant_id = ? AND id = ? FOR UPDATE", tenantID, id).Error; err != nil {
			return fmt.Errorf("failed to hold a group: %w", err)
		}
		if err := allowed(tx); err != nil {
			return err
		}
		added, err = NewStore(tx).Add(ctx, tenantID, id, userID)
		return err
	})
	return added && err == nil, err
}

// Remove takes an account of the tenant out of a group. It reports whether the
// account was in it.
func (s *Store) Remove(ctx context.Context, tenantID, id, userID uuid.UUID) (bool, error) {
	if err := s.both(ctx, tenantID, id, userID); err != nil {
		return false, err
	}
	done := s.db.WithContext(ctx).Exec("DELETE FROM group_members WHERE tenant_id = ? AND group_id = ? AND user_id = ?", tenantID, id, userID)
	if done.Error != nil {
		return false, fmt.Errorf("failed to remove a member: %w", done.Error)
	}
	return done.RowsAffected > 0, nil
}

// Of returns the groups an account of the tenant is in, by name.
func (s *Store) Of(ctx context.Context, tenantID, userID uuid.UUID) ([]Group, error) {
	if err := s.account(ctx, tenantID, userID); err != nil {
		return nil, err
	}
	groups := []Group{}
	err := s.db.WithContext(ctx).Raw(selectGroup+`JOIN group_members mine ON mine.group_id = g.id
		WHERE mine.tenant_id = ? AND mine.user_id = ? ORDER BY lower(g.name)`, tenantID, userID).Scan(&groups).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list an account's groups: %w", err)
	}
	return groups, nil
}

// Claims are what a token says of an account's groups: their ids, or that
// there are too many to list.
func (s *Store) Claims(ctx context.Context, tenantID, userID uuid.UUID) (map[string]any, error) {
	ids := []string{}
	err := s.db.WithContext(ctx).Raw("SELECT group_id::text FROM group_members WHERE tenant_id = ? AND user_id = ? ORDER BY group_id LIMIT ?", tenantID, userID, maxInToken+1).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("failed to read an account's groups: %w", err)
	}
	if len(ids) > maxInToken {
		return map[string]any{"groups_overage": true}, nil
	}
	return map[string]any{"groups": ids}, nil
}

func (s *Store) both(ctx context.Context, tenantID, id, userID uuid.UUID) error {
	if _, err := s.Get(ctx, tenantID, id); err != nil {
		return err
	}
	return s.account(ctx, tenantID, userID)
}

func (s *Store) account(ctx context.Context, tenantID, userID uuid.UUID) error {
	var known bool
	if err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM users WHERE tenant_id = ? AND id = ?)", tenantID, userID).Scan(&known).Error; err != nil {
		return fmt.Errorf("failed to find an account: %w", err)
	}
	if !known {
		return ErrNoAccount
	}
	return nil
}

// PostgreSQL's error codes (SQLSTATE).
const (
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
)

func named(err error, act string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == uniqueViolation {
		return ErrNameTaken
	}
	return fmt.Errorf("failed to %s a group: %w", act, err)
}

func clean(name, description string) (string, string, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	switch {
	case name == "" || utf8.RuneCountInString(name) > maxName || !printable(name, false):
		return "", "", &InvalidError{Field: "name", Reason: fmt.Sprintf("a group's name is 1 to %d characters on one line", maxName)}
	case utf8.RuneCountInString(description) > maxDescription || !printable(description, true):
		return "", "", &InvalidError{Field: "description", Reason: fmt.Sprintf("a group's description is at most %d characters", maxDescription)}
	}
	return name, description, nil
}

func printable(s string, lines bool) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(lines && (r == '\n' || r == '\r' || r == '\t')) {
			return false
		}
	}
	return true
}
