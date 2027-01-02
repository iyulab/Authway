// Package approle keeps the roles of a tenant's applications: what each
// application declares, and which people and groups have them
// (dev-docs/application-roles.md). What needs the application's own data, and
// refusing a request, stay the application's.
package approle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/textmatch"
)

const (
	maxPerTenant = 100
	maxAudiences = 50
	maxAudience  = 500

	// Scope is what a client asks for to be told a person's roles in the
	// application it belongs to.
	Scope = "roles"
)

var (
	// ErrNotFound answers an application the tenant does not have.
	ErrNotFound = errors.New("application not found")
	// ErrNoRole answers a role the application does not declare.
	ErrNoRole = errors.New("role not found")
	// ErrNoAccount answers an account the tenant does not have.
	ErrNoAccount = errors.New("account not found")
	// ErrNoGroup answers a group the tenant does not have.
	ErrNoGroup = errors.New("group not found")
	// ErrNoClient answers a client the tenant does not have.
	ErrNoClient = errors.New("client not found")
	// ErrNameTaken refuses a name another application of the tenant has.
	ErrNameTaken = errors.New("another application has this name")
	// ErrClientTaken refuses a client that belongs to another application.
	ErrClientTaken = errors.New("the client belongs to another application")
	// ErrFull refuses one application more than a tenant may have.
	ErrFull = fmt.Errorf("a tenant may have at most %d applications", maxPerTenant)
)

// InvalidError refuses a value an application or its declaration cannot have.
type InvalidError struct{ Field, Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// AssignedError refuses a declaration that leaves out roles somebody has.
type AssignedError struct{ Roles []string }

func (e *AssignedError) Error() string { return "a role that is left out is still assigned" }

// AudienceTakenError refuses a resource server that is another application's.
type AudienceTakenError struct{ Audience string }

func (e *AudienceTakenError) Error() string {
	return fmt.Sprintf("the resource server %q is another application's", e.Audience)
}

// Application is what several clients are ways into.
type Application struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	// Audience is the resource servers that are its own, by the value they
	// check in a token's aud.
	Audience    []string  `json:"audience" gorm:"-"`
	Audiences   string    `json:"-"`
	ClientCount int64     `json:"client_count"`
	RoleCount   int64     `json:"role_count"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Client is one of an application's clients.
type Client struct {
	ID       uuid.UUID `json:"id"`
	ClientID string    `json:"client_id"`
	Name     string    `json:"name"`
}

// Holder is who has a role: a person or a group, one of the two.
type Holder struct{ User, Group *uuid.UUID }

// Assignment is a role somebody has.
type Assignment struct {
	Role       string        `json:"role"`
	User       *HolderPerson `json:"user,omitempty"`
	Group      *HolderGroup  `json:"group,omitempty"`
	AssignedAt time.Time     `json:"assigned_at"`
	// ManagersMayAdd is there for a group: whether the tenant's people managers
	// may put somebody in it although it has this role.
	ManagersMayAdd *bool `json:"managers_may_add,omitempty"`
}

// HolderPerson is an account that has a role. Email and Name are for an
// administrator; a service credential reads them with the scope for users.
type HolderPerson struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email,omitempty"`
	Name      string    `json:"name,omitempty"`
	Suspended bool      `json:"suspended,omitempty"`
}

// HolderGroup is a group that has a role.
type HolderGroup struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Held is the roles a person or a group has in one application.
type Held struct {
	ID    uuid.UUID  `json:"id"`
	Name  string     `json:"name"`
	Roles []HeldRole `json:"roles"`
}

// HeldRole is a role with how it was come by.
type HeldRole struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Direct is a role given to the person or the group itself.
	Direct bool `json:"direct"`
	// Groups are the person's groups that have the role.
	Groups []HolderGroup `json:"groups"`
}

// Store keeps applications and their roles. Every method acts in the one
// tenant it is given.
type Store struct{ db *gorm.DB }

// NewStore returns a Store.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// A client is kept when it is deleted, so its place in an application is read
// together with the client.
const selectApplication = `SELECT a.id, a.name, a.description, a.created_at, a.updated_at,
	(SELECT count(*) FROM application_clients ac JOIN clients c ON c.id = ac.client_id AND c.deleted_at IS NULL WHERE ac.application_id = a.id) AS client_count,
	(SELECT COALESCE(json_agg(x.audience ORDER BY x.audience COLLATE "C"), '[]')::text FROM application_audiences x WHERE x.tenant_id = a.tenant_id AND x.application_id = a.id) AS audiences,
	(SELECT count(*) FROM application_roles r WHERE r.tenant_id = a.tenant_id AND r.application_id = a.id) AS role_count
	FROM applications a `

func applications(db *gorm.DB, query string, args ...any) ([]Application, error) {
	found := []Application{}
	if err := db.Raw(selectApplication+query, args...).Scan(&found).Error; err != nil {
		return nil, fmt.Errorf("failed to read applications: %w", err)
	}
	for i := range found {
		if err := json.Unmarshal([]byte(found[i].Audiences), &found[i].Audience); err != nil {
			return nil, fmt.Errorf("failed to read an application's resource servers: %w", err)
		}
	}
	return found, nil
}

// List returns one page of the tenant's applications whose name holds the
// text, by name, and how many there are. Empty text is all of them; only, when
// it is not nil, is the one application to look at.
func (s *Store) List(ctx context.Context, tenantID uuid.UUID, only *uuid.UUID, text string, limit, offset int) ([]Application, int64, error) {
	db, like := s.db.WithContext(ctx), textmatch.Contains(text)
	var total int64
	if err := db.Raw("SELECT count(*) FROM applications WHERE tenant_id = ? AND name ILIKE ? AND (?::uuid IS NULL OR id = ?)", tenantID, like, only, only).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count applications: %w", err)
	}
	found, err := applications(db, "WHERE a.tenant_id = ? AND a.name ILIKE ? AND (?::uuid IS NULL OR a.id = ?) ORDER BY lower(a.name) LIMIT ? OFFSET ?", tenantID, like, only, only, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	return found, total, nil
}

// Get returns an application of the tenant.
func (s *Store) Get(ctx context.Context, tenantID, id uuid.UUID) (*Application, error) {
	return get(s.db.WithContext(ctx), tenantID, id)
}

func get(db *gorm.DB, tenantID, id uuid.UUID) (*Application, error) {
	found, err := applications(db, "WHERE a.tenant_id = ? AND a.id = ?", tenantID, id)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, ErrNotFound
	}
	return &found[0], nil
}

// Create adds an application to the tenant.
func (s *Store) Create(ctx context.Context, tenantID uuid.UUID, name, description string, audience []string) (*Application, error) {
	name, description, err := cleanText(name, description, "name", "description")
	if err != nil {
		return nil, err
	}
	if audience, err = cleanAudience(audience); err != nil {
		return nil, err
	}
	var created *Application
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Two at once must not together pass the most a tenant may have.
		if err := tx.Exec("SELECT 1 FROM tenants WHERE id = ? FOR NO KEY UPDATE", tenantID).Error; err != nil {
			return fmt.Errorf("failed to hold the tenant's applications: %w", err)
		}
		var have int64
		if err := tx.Raw("SELECT count(*) FROM applications WHERE tenant_id = ?", tenantID).Scan(&have).Error; err != nil {
			return fmt.Errorf("failed to count applications: %w", err)
		}
		if have >= maxPerTenant {
			return ErrFull
		}
		id := uuid.New()
		if err := tx.Exec("INSERT INTO applications (id, tenant_id, name, description) VALUES (?, ?, ?, ?)", id, tenantID, name, description).Error; err != nil {
			return named(err, "create")
		}
		if err := setAudience(tx, tenantID, id, audience); err != nil {
			return err
		}
		created, err = get(tx, tenantID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// Update renames or describes an application; a nil value stays as it is. It
// reports whether anything changed.
func (s *Store) Update(ctx context.Context, tenantID, id uuid.UUID, name, description *string, audience *[]string) (*Application, bool, error) {
	var updated *Application
	changed := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		a, err := held(tx, tenantID, id)
		if err != nil {
			return err
		}
		updated = a
		newName, newDescription := a.Name, a.Description
		if name != nil {
			newName = *name
		}
		if description != nil {
			newDescription = *description
		}
		if newName, newDescription, err = cleanText(newName, newDescription, "name", "description"); err != nil {
			return err
		}
		newAudience := a.Audience
		if audience != nil {
			if newAudience, err = cleanAudience(*audience); err != nil {
				return err
			}
		}
		others := !slices.Equal(newAudience, a.Audience)
		if newName == a.Name && newDescription == a.Description && !others {
			return nil
		}
		if others {
			if err := setAudience(tx, tenantID, id, newAudience); err != nil {
				return err
			}
		}
		if err := tx.Exec("UPDATE applications SET name = ?, description = ?, updated_at = now() WHERE tenant_id = ? AND id = ?", newName, newDescription, tenantID, id).Error; err != nil {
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

// setAudience makes these the application's resource servers, and no others.
func setAudience(tx *gorm.DB, tenantID, id uuid.UUID, audience []string) error {
	if err := tx.Exec("DELETE FROM application_audiences WHERE tenant_id = ? AND application_id = ?", tenantID, id).Error; err != nil {
		return fmt.Errorf("failed to replace an application's resource servers: %w", err)
	}
	for _, a := range audience {
		err := tx.Exec("INSERT INTO application_audiences (tenant_id, audience, application_id) VALUES (?, ?, ?)", tenantID, a, id).Error
		if violated(err, uniqueViolation) != "" {
			return &AudienceTakenError{Audience: a}
		}
		if err != nil {
			return fmt.Errorf("failed to add a resource server to an application: %w", err)
		}
	}
	return nil
}

// cleanAudience returns the values sorted, each once.
func cleanAudience(audience []string) ([]string, error) {
	cleaned := []string{}
	for _, a := range audience {
		if a == "" || len(a) > maxAudience || strings.TrimSpace(a) != a || !printable(a, false) {
			return nil, invalid("audience", "a resource server is named by 1 to %d characters, as in a token's aud", maxAudience)
		}
		cleaned = append(cleaned, a)
	}
	slices.Sort(cleaned)
	cleaned = slices.Compact(cleaned)
	if len(cleaned) > maxAudiences {
		return nil, invalid("audience", "an application may have at most %d resource servers", maxAudiences)
	}
	return cleaned, nil
}

// held reads an application and keeps other changes to it waiting until the
// transaction ends.
func held(tx *gorm.DB, tenantID, id uuid.UUID) (*Application, error) {
	if err := tx.Exec("SELECT 1 FROM applications WHERE tenant_id = ? AND id = ? FOR NO KEY UPDATE", tenantID, id).Error; err != nil {
		return nil, fmt.Errorf("failed to hold an application: %w", err)
	}
	return get(tx, tenantID, id)
}

// Delete removes an application with its roles and who had them, and returns
// what it was. Its clients stay.
func (s *Store) Delete(ctx context.Context, tenantID, id uuid.UUID) (*Application, error) {
	var gone []Application
	if err := s.db.WithContext(ctx).Raw("DELETE FROM applications WHERE tenant_id = ? AND id = ? RETURNING id, name, description, created_at, updated_at", tenantID, id).Scan(&gone).Error; err != nil {
		return nil, fmt.Errorf("failed to delete an application: %w", err)
	}
	if len(gone) == 0 {
		return nil, ErrNotFound
	}
	return &gone[0], nil
}

type roleRow struct {
	Key, Name, Description string
	Permissions            string
}

// Roles returns what an application declares, in the order it did.
func (s *Store) Roles(ctx context.Context, tenantID, id uuid.UUID) ([]Role, error) {
	db := s.db.WithContext(ctx)
	if _, err := get(db, tenantID, id); err != nil {
		return nil, err
	}
	return roles(db, tenantID, id)
}

func roles(db *gorm.DB, tenantID, id uuid.UUID) ([]Role, error) {
	var rows []roleRow
	if err := db.Raw("SELECT key, name, description, permissions::text AS permissions FROM application_roles WHERE tenant_id = ? AND application_id = ? ORDER BY position", tenantID, id).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read an application's roles: %w", err)
	}
	declared := make([]Role, len(rows))
	for i, r := range rows {
		declared[i] = Role{Key: r.Key, Name: r.Name, Description: r.Description}
		if err := json.Unmarshal([]byte(r.Permissions), &declared[i].Permissions); err != nil {
			return nil, fmt.Errorf("failed to read the permissions of a role: %w", err)
		}
	}
	return declared, nil
}

// Declare replaces everything an application declares. It reports whether
// anything changed. A role somebody has cannot be left out (*AssignedError).
func (s *Store) Declare(ctx context.Context, tenantID, id uuid.UUID, d Declaration) ([]Role, bool, error) {
	declared, err := d.clean()
	if err != nil {
		return nil, false, err
	}
	changed := false
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := held(tx, tenantID, id); err != nil {
			return err
		}
		before, err := roles(tx, tenantID, id)
		if err != nil {
			return err
		}
		if same(before, declared) {
			return nil
		}
		changed = true
		keys := make([]string, len(declared))
		for i, r := range declared {
			keys[i] = r.Key
		}
		var leftOut []string
		for _, r := range before {
			if !slices.Contains(keys, r.Key) {
				leftOut = append(leftOut, r.Key)
			}
		}
		if len(leftOut) > 0 {
			var still []string
			if err := tx.Raw("SELECT DISTINCT role_key FROM role_assignments WHERE tenant_id = ? AND application_id = ? AND role_key IN ? ORDER BY role_key", tenantID, id, leftOut).Scan(&still).Error; err != nil {
				return fmt.Errorf("failed to read who has a role: %w", err)
			}
			if len(still) > 0 {
				return &AssignedError{Roles: still}
			}
			err := tx.Exec("DELETE FROM application_roles WHERE tenant_id = ? AND application_id = ? AND key IN ?", tenantID, id, leftOut).Error
			if violated(err, foreignKeyViolation) != "" {
				// One was given between the check and the delete.
				return &AssignedError{Roles: leftOut}
			}
			if err != nil {
				return fmt.Errorf("failed to remove a role: %w", err)
			}
		}
		for i, r := range declared {
			permissions, err := json.Marshal(r.Permissions)
			if err != nil {
				return fmt.Errorf("failed to write the permissions of a role: %w", err)
			}
			if err := tx.Exec(`INSERT INTO application_roles (tenant_id, application_id, key, name, description, permissions, position)
				VALUES (?, ?, ?, ?, ?, ?::jsonb, ?)
				ON CONFLICT (tenant_id, application_id, key) DO UPDATE
				SET name = excluded.name, description = excluded.description, permissions = excluded.permissions, position = excluded.position`,
				tenantID, id, r.Key, r.Name, r.Description, string(permissions), i).Error; err != nil {
				return fmt.Errorf("failed to declare a role: %w", err)
			}
		}
		if err := tx.Exec("UPDATE applications SET updated_at = now() WHERE tenant_id = ? AND id = ?", tenantID, id).Error; err != nil {
			return fmt.Errorf("failed to update an application: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return declared, changed, nil
}

func same(a, b []Role) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// Clients returns an application's clients, by name.
func (s *Store) Clients(ctx context.Context, tenantID, id uuid.UUID) ([]Client, error) {
	if _, err := s.Get(ctx, tenantID, id); err != nil {
		return nil, err
	}
	clients := []Client{}
	err := s.db.WithContext(ctx).Raw(`SELECT c.id, c.client_id, c.name FROM application_clients ac
		JOIN clients c ON c.id = ac.client_id AND c.tenant_id = ac.tenant_id AND c.deleted_at IS NULL
		WHERE ac.tenant_id = ? AND ac.application_id = ? ORDER BY lower(c.name), c.id`, tenantID, id).Scan(&clients).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list an application's clients: %w", err)
	}
	return clients, nil
}

// AddClient says a client of the tenant is one of the application's. It
// reports whether it was not before. A client of another application is
// refused: taking it from there would take its roles from its tokens.
func (s *Store) AddClient(ctx context.Context, tenantID, id, clientID uuid.UUID) (bool, error) {
	if err := s.clientOf(ctx, tenantID, id, clientID); err != nil {
		return false, err
	}
	db := s.db.WithContext(ctx)
	done := db.Exec("INSERT INTO application_clients (tenant_id, client_id, application_id) VALUES (?, ?, ?) ON CONFLICT (client_id) DO NOTHING", tenantID, clientID, id)
	switch violated(done.Error, foreignKeyViolation) {
	case "fk_application_clients_application":
		return false, ErrNotFound
	case "fk_application_clients_client":
		return false, ErrNoClient
	}
	if done.Error != nil {
		return false, fmt.Errorf("failed to add a client to an application: %w", done.Error)
	}
	if done.RowsAffected > 0 {
		return true, nil
	}
	var here bool
	if err := db.Raw("SELECT EXISTS (SELECT 1 FROM application_clients WHERE client_id = ? AND application_id = ?)", clientID, id).Scan(&here).Error; err != nil {
		return false, fmt.Errorf("failed to read a client's application: %w", err)
	}
	if !here {
		return false, ErrClientTaken
	}
	return false, nil
}

// RemoveClient takes a client out of an application. It reports whether it was
// in it.
func (s *Store) RemoveClient(ctx context.Context, tenantID, id, clientID uuid.UUID) (bool, error) {
	if err := s.clientOf(ctx, tenantID, id, clientID); err != nil {
		return false, err
	}
	done := s.db.WithContext(ctx).Exec("DELETE FROM application_clients WHERE tenant_id = ? AND application_id = ? AND client_id = ?", tenantID, id, clientID)
	if done.Error != nil {
		return false, fmt.Errorf("failed to remove a client from an application: %w", done.Error)
	}
	return done.RowsAffected > 0, nil
}

func (s *Store) clientOf(ctx context.Context, tenantID, id, clientID uuid.UUID) error {
	if _, err := s.Get(ctx, tenantID, id); err != nil {
		return err
	}
	return s.known(ctx, "SELECT EXISTS (SELECT 1 FROM clients WHERE tenant_id = ? AND id = ? AND deleted_at IS NULL)", tenantID, clientID, ErrNoClient)
}

func (s *Store) known(ctx context.Context, query string, tenantID, id uuid.UUID, otherwise error) error {
	var known bool
	if err := s.db.WithContext(ctx).Raw(query, tenantID, id).Scan(&known).Error; err != nil {
		return fmt.Errorf("failed to look for what a request names: %w", err)
	}
	if !known {
		return otherwise
	}
	return nil
}

func (s *Store) holder(ctx context.Context, tenantID uuid.UUID, h Holder) error {
	if h.Group != nil {
		return s.known(ctx, "SELECT EXISTS (SELECT 1 FROM groups WHERE tenant_id = ? AND id = ?)", tenantID, *h.Group, ErrNoGroup)
	}
	return s.known(ctx, "SELECT EXISTS (SELECT 1 FROM users WHERE tenant_id = ? AND id = ?)", tenantID, *h.User, ErrNoAccount)
}

func (s *Store) role(ctx context.Context, tenantID, id uuid.UUID, role string) error {
	if _, err := s.Get(ctx, tenantID, id); err != nil {
		return err
	}
	var known bool
	if err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM application_roles WHERE tenant_id = ? AND application_id = ? AND key = ?)", tenantID, id, role).Scan(&known).Error; err != nil {
		return fmt.Errorf("failed to find a role: %w", err)
	}
	if !known {
		return ErrNoRole
	}
	return nil
}

// Assign gives a role to a person or a group. It reports whether they did not
// have it before. A group's is closed to people managers; see AssignGroup.
func (s *Store) Assign(ctx context.Context, tenantID, id uuid.UUID, role string, to Holder) (bool, error) {
	return s.assign(ctx, tenantID, id, role, to, false)
}

func (s *Store) assign(ctx context.Context, tenantID, id uuid.UUID, role string, to Holder, managersMayAdd bool) (bool, error) {
	if err := s.role(ctx, tenantID, id, role); err != nil {
		return false, err
	}
	if err := s.holder(ctx, tenantID, to); err != nil {
		return false, err
	}
	done := s.db.WithContext(ctx).Exec("INSERT INTO role_assignments (tenant_id, application_id, role_key, user_id, group_id, managers_may_add) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING", tenantID, id, role, to.User, to.Group, managersMayAdd)
	// One of them went between the check and the write.
	switch violated(done.Error, foreignKeyViolation) {
	case "fk_role_assignments_application":
		return false, ErrNotFound
	case "fk_role_assignments_role":
		return false, ErrNoRole
	case "fk_role_assignments_account":
		return false, ErrNoAccount
	case "fk_role_assignments_group":
		return false, ErrNoGroup
	}
	if done.Error != nil {
		return false, fmt.Errorf("failed to assign a role: %w", done.Error)
	}
	return done.RowsAffected > 0, nil
}

// AssignGroup gives a role to a group and says whether people managers may put
// somebody in the group although it has this role. It reports whether the group
// did not have the role before, and whether what was said of the managers
// changed on one it had.
func (s *Store) AssignGroup(ctx context.Context, tenantID, id uuid.UUID, role string, groupID uuid.UUID, managersMayAdd bool) (given, changed bool, err error) {
	given, err = s.assign(ctx, tenantID, id, role, Holder{Group: &groupID}, managersMayAdd)
	if err != nil || given {
		return given, false, err
	}
	// The group is held, as it is while somebody is put in it: once this has
	// answered, nobody is added on what was said before.
	done := s.db.WithContext(ctx).Exec("WITH held AS MATERIALIZED (SELECT id FROM groups WHERE tenant_id = ? AND id = ? FOR UPDATE) UPDATE role_assignments SET managers_may_add = ? WHERE tenant_id = ? AND application_id = ? AND role_key = ? AND group_id IN (SELECT id FROM held) AND managers_may_add <> ?", tenantID, groupID, managersMayAdd, tenantID, id, role, managersMayAdd)
	if done.Error != nil {
		return false, false, fmt.Errorf("failed to say who may add to a group with a role: %w", done.Error)
	}
	return false, done.RowsAffected > 0, nil
}

// Unassign takes a role from a person or a group. It reports whether they had
// it. A person may still have it through a group.
func (s *Store) Unassign(ctx context.Context, tenantID, id uuid.UUID, role string, from Holder) (bool, error) {
	if err := s.role(ctx, tenantID, id, role); err != nil {
		return false, err
	}
	if err := s.holder(ctx, tenantID, from); err != nil {
		return false, err
	}
	column, value := "user_id", from.User
	if from.Group != nil {
		column, value = "group_id", from.Group
	}
	done := s.db.WithContext(ctx).Exec("DELETE FROM role_assignments WHERE tenant_id = ? AND application_id = ? AND role_key = ? AND "+column+" = ?", tenantID, id, role, value)
	if done.Error != nil {
		return false, fmt.Errorf("failed to take a role away: %w", done.Error)
	}
	return done.RowsAffected > 0, nil
}

// Assignments returns one page of who has the roles of an application, groups
// first, and how many there are. An empty role is every role.
func (s *Store) Assignments(ctx context.Context, tenantID, id uuid.UUID, role string, limit, offset int) ([]Assignment, int64, error) {
	if _, err := s.Get(ctx, tenantID, id); err != nil {
		return nil, 0, err
	}
	db := s.db.WithContext(ctx)
	var total int64
	if err := db.Raw("SELECT count(*) FROM role_assignments WHERE tenant_id = ? AND application_id = ? AND (? = '' OR role_key = ?)", tenantID, id, role, role).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count role assignments: %w", err)
	}
	var rows []struct {
		RoleKey                    string
		UserID, GroupID            *uuid.UUID
		Email, UserName, GroupName string
		Suspended, ManagersMayAdd  bool
		AssignedAt                 time.Time
	}
	if err := db.Raw(`SELECT ra.role_key, ra.user_id, ra.group_id, ra.assigned_at, ra.managers_may_add,
			COALESCE(u.email, '') AS email, COALESCE(u.name, '') AS user_name, COALESCE(NOT u.active, false) AS suspended,
			COALESCE(g.name, '') AS group_name
		FROM role_assignments ra
		JOIN application_roles r ON r.tenant_id = ra.tenant_id AND r.application_id = ra.application_id AND r.key = ra.role_key
		LEFT JOIN users u ON u.id = ra.user_id LEFT JOIN groups g ON g.id = ra.group_id
		WHERE ra.tenant_id = ? AND ra.application_id = ? AND (? = '' OR ra.role_key = ?)
		ORDER BY r.position, ra.group_id IS NULL, ra.assigned_at, ra.group_id, ra.user_id LIMIT ? OFFSET ?`,
		tenantID, id, role, role, limit, offset).Scan(&rows).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list role assignments: %w", err)
	}
	found := make([]Assignment, len(rows))
	for i, r := range rows {
		found[i] = Assignment{Role: r.RoleKey, AssignedAt: r.AssignedAt}
		if r.GroupID != nil {
			found[i].Group = &HolderGroup{ID: *r.GroupID, Name: r.GroupName}
			found[i].ManagersMayAdd = &r.ManagersMayAdd
		} else if r.UserID != nil {
			found[i].User = &HolderPerson{ID: *r.UserID, Email: r.Email, Name: r.UserName, Suspended: r.Suspended}
		}
	}
	return found, total, nil
}

// OfUser returns the roles an account has, its own and those of its groups, by
// application.
func (s *Store) OfUser(ctx context.Context, tenantID, userID uuid.UUID) ([]Held, error) {
	if err := s.holder(ctx, tenantID, Holder{User: &userID}); err != nil {
		return nil, err
	}
	return s.held(ctx, tenantID, `ra.user_id = ? OR ra.group_id IN (SELECT group_id FROM group_members WHERE tenant_id = ra.tenant_id AND user_id = ?)`, false, userID, userID)
}

// OfGroup returns the roles a group carries, by application.
func (s *Store) OfGroup(ctx context.Context, tenantID, groupID uuid.UUID) ([]Held, error) {
	if err := s.holder(ctx, tenantID, Holder{Group: &groupID}); err != nil {
		return nil, err
	}
	return s.held(ctx, tenantID, "ra.group_id = ?", true, groupID)
}

func (s *Store) held(ctx context.Context, tenantID uuid.UUID, who string, ofGroup bool, args ...any) ([]Held, error) {
	var rows []struct {
		ID                              uuid.UUID
		Name, Key, RoleName, GroupsName string
		GroupID                         *uuid.UUID
	}
	err := s.db.WithContext(ctx).Raw(`SELECT a.id, a.name, r.key, r.name AS role_name, ra.group_id, COALESCE(g.name, '') AS groups_name
		FROM role_assignments ra JOIN applications a ON a.id = ra.application_id
		JOIN application_roles r ON r.tenant_id = ra.tenant_id AND r.application_id = ra.application_id AND r.key = ra.role_key
		LEFT JOIN groups g ON g.id = ra.group_id
		WHERE ra.tenant_id = ? AND (`+who+`) ORDER BY lower(a.name), a.id, r.position, lower(g.name)`, append([]any{tenantID}, args...)...).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list the roles somebody has: %w", err)
	}
	all := []Held{}
	for _, row := range rows {
		if len(all) == 0 || all[len(all)-1].ID != row.ID {
			all = append(all, Held{ID: row.ID, Name: row.Name, Roles: []HeldRole{}})
		}
		in := &all[len(all)-1]
		if len(in.Roles) == 0 || in.Roles[len(in.Roles)-1].Key != row.Key {
			in.Roles = append(in.Roles, HeldRole{Key: row.Key, Name: row.RoleName, Groups: []HolderGroup{}})
		}
		role := &in.Roles[len(in.Roles)-1]
		if row.GroupID == nil || ofGroup {
			role.Direct = true
		} else {
			role.Groups = append(role.Groups, HolderGroup{ID: *row.GroupID, Name: row.GroupsName})
		}
	}
	return all, nil
}

// ApplicationOf returns the application of the tenant's client with this
// client_id; ErrNotFound when it belongs to none.
func (s *Store) ApplicationOf(ctx context.Context, tenantID uuid.UUID, clientID string) (uuid.UUID, error) {
	var ids []uuid.UUID
	if err := s.db.WithContext(ctx).Raw(`SELECT ac.application_id FROM application_clients ac
		JOIN clients c ON c.id = ac.client_id AND c.tenant_id = ac.tenant_id AND c.deleted_at IS NULL
		WHERE ac.tenant_id = ? AND c.client_id = ?`, tenantID, clientID).Scan(&ids).Error; err != nil {
		return uuid.Nil, fmt.Errorf("failed to read a client's application: %w", err)
	}
	if len(ids) == 0 {
		return uuid.Nil, ErrNotFound
	}
	return ids[0], nil
}

// has is what makes a role somebody's: given to them, or to a group they are in.
const has = `ra.tenant_id = ? AND ra.application_id = ? AND (ra.user_id = ?
	OR ra.group_id IN (SELECT m.group_id FROM group_members m WHERE m.tenant_id = ra.tenant_id AND m.user_id = ?))`

// Told is what the tokens a client gets say of an account's roles.
type Told struct {
	// Roles are the keys, in the application the client belongs to. It is nil
	// when the client belongs to none: the tokens then do not mention roles.
	Roles []string
	// InAccessToken is whether an access token says them: only one for the
	// application's own resource servers does. Another application would take
	// them for its own.
	InAccessToken bool
}

// Tell reads what tokens for the client say of the account, an access token
// among them being for these resource servers.
func (s *Store) Tell(ctx context.Context, tenantID, userID uuid.UUID, clientID string, audience []string) (Told, error) {
	id, err := s.ApplicationOf(ctx, tenantID, clientID)
	if errors.Is(err, ErrNotFound) {
		return Told{}, nil
	}
	if err != nil {
		return Told{}, err
	}
	told := Told{Roles: []string{}}
	db := s.db.WithContext(ctx)
	if err := db.Raw("SELECT DISTINCT ra.role_key FROM role_assignments ra WHERE "+has+" ORDER BY ra.role_key", tenantID, id, userID, userID).Scan(&told.Roles).Error; err != nil {
		return Told{}, fmt.Errorf("failed to read an account's roles: %w", err)
	}
	var own []string
	if len(audience) > 0 {
		if err := db.Raw("SELECT audience FROM application_audiences WHERE tenant_id = ? AND application_id = ? AND audience IN ?", tenantID, id, audience).Scan(&own).Error; err != nil {
			return Told{}, fmt.Errorf("failed to read an application's resource servers: %w", err)
		}
	}
	told.InAccessToken = !slices.ContainsFunc(audience, func(a string) bool { return !slices.Contains(own, a) })
	return told, nil
}

// GroupCarries reports whether a group of the tenant has a role in any
// application but besides, which may be uuid.Nil.
func (s *Store) GroupCarries(ctx context.Context, tenantID, groupID, besides uuid.UUID) (bool, error) {
	var carries bool
	if err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM role_assignments WHERE tenant_id = ? AND group_id = ? AND application_id <> ?)", tenantID, groupID, besides).Scan(&carries).Error; err != nil {
		return false, fmt.Errorf("failed to read whether a group has a role: %w", err)
	}
	return carries, nil
}

// GroupClosedToManagers reports whether a group of the tenant has a role, in any
// application, that people managers may not give by putting somebody in it.
func (s *Store) GroupClosedToManagers(ctx context.Context, tenantID, groupID uuid.UUID) (bool, error) {
	var closed bool
	if err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM role_assignments WHERE tenant_id = ? AND group_id = ? AND NOT managers_may_add)", tenantID, groupID).Scan(&closed).Error; err != nil {
		return false, fmt.Errorf("failed to read whether people managers may add to a group: %w", err)
	}
	return closed, nil
}

// RolesOf returns the roles an account has now in an application, with what
// each allows.
func (s *Store) RolesOf(ctx context.Context, tenantID, id, userID uuid.UUID) ([]Role, error) {
	declared, err := roles(s.db.WithContext(ctx), tenantID, id)
	if err != nil {
		return nil, err
	}
	var keys []string
	if err := s.db.WithContext(ctx).Raw("SELECT DISTINCT ra.role_key FROM role_assignments ra WHERE "+has, tenantID, id, userID, userID).Scan(&keys).Error; err != nil {
		return nil, fmt.Errorf("failed to read an account's roles: %w", err)
	}
	return slices.DeleteFunc(declared, func(r Role) bool { return !slices.Contains(keys, r.Key) }), nil
}

// PostgreSQL's error codes (SQLSTATE).
const (
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
)

// violated is the name of the constraint an error of this code is about, or
// empty when the error is another.
func violated(err error, code string) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == code {
		return pg.ConstraintName
	}
	return ""
}

func named(err error, act string) error {
	if violated(err, uniqueViolation) != "" {
		return ErrNameTaken
	}
	return fmt.Errorf("failed to %s an application: %w", act, err)
}
