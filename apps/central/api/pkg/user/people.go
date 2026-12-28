package user

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/textmatch"
)

// ErrLastPeopleManager refuses an act that would leave a tenant that has a
// people manager without an active one.
var ErrLastPeopleManager = errors.New("this is the only active people manager; name another first")

// ErrCannotManagePeople refuses to mark an account that is no person's, or one
// of the console's own tenant: console membership administers those.
var ErrCannotManagePeople = errors.New("an account a program operates, or one of the console's own tenant, cannot manage people")

// People is what a tenant's people managers do with its accounts. A manager's
// acts are bound by the rule that the last active manager stays, whoever asks;
// an administrator's (Name) are not. Accounts programs operate are not people:
// no act here finds them.
type People struct{ db *gorm.DB }

func NewPeople(db *gorm.DB) *People { return &People{db} }

// The states a person is listed in.
const (
	PersonActive    = "active"
	PersonSuspended = "suspended"
	PersonInvited   = "invited"
	PersonWaiting   = "waiting"
)

// Person is an account of the tenant, or an invitation nobody has accepted yet
// (State is PersonInvited, and ID is the invitation's), or a request to sign up
// nobody has answered yet (PersonWaiting, and the request's).
type Person struct {
	ID            uuid.UUID  `json:"id"`
	Email         string     `json:"email"`
	Name          string     `json:"name"`
	State         string     `json:"state"`
	PeopleManager bool       `json:"people_manager"`
	LastLoginAt   *time.Time `json:"last_login_at"`
	// ExpiresAt is when an invitation or a request ends; nil for an account.
	ExpiresAt *time.Time `json:"expires_at"`
	// LastPeopleManager says the account cannot be suspended, deleted or
	// unmarked here: it is the only active people manager.
	LastPeopleManager bool `json:"last_people_manager"`
	// Groups are the tenant's groups the account is in, by name.
	Groups []PersonGroup `json:"groups" gorm:"-"`
}

// PersonGroup is a group as the people page shows it.
type PersonGroup struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// PeopleQuery asks for a page of a tenant's people. State and Text are empty
// for everyone; Text is looked for in names and addresses.
type PeopleQuery struct {
	State, Text   string
	Limit, Offset int
}

const listedPeople = `
SELECT id, email, COALESCE(name, '') AS name, CASE WHEN active THEN 'active' ELSE 'suspended' END AS state,
       people_manager, last_login_at, NULL::timestamptz AS expires_at,
       people_manager AND active AND NOT EXISTS (
         SELECT 1 FROM users o WHERE o.tenant_id = users.tenant_id AND o.people_manager AND o.active AND o.id <> users.id
       ) AS last_people_manager
FROM users WHERE tenant_id = @tenant AND account_kind = 'person'
UNION ALL
SELECT id, email, '', 'invited', false, NULL, expires_at, false
FROM invitations WHERE tenant_id = @tenant AND status = 'pending'
UNION ALL
SELECT id, email, name, 'waiting', false, NULL, expires_at, false
FROM signup_requests r WHERE tenant_id = @tenant AND status = 'waiting' AND expires_at > now()
  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.tenant_id = r.tenant_id AND u.email = r.email)`

// List returns a page of the tenant's people and how many match in all: the
// one who asks first, then who waits for an answer, then open invitations, then
// everyone by name.
func (p *People) List(tenantID, asker uuid.UUID, q PeopleQuery) ([]Person, int64, error) {
	args := map[string]any{
		"tenant": tenantID, "asker": asker, "state": q.State,
		"text":  textmatch.Contains(q.Text),
		"limit": q.Limit, "offset": q.Offset,
	}
	matching := "FROM (" + listedPeople + ") people WHERE (@state = '' OR state = @state) AND (name ILIKE @text OR email ILIKE @text)"
	var total int64
	if err := p.db.Raw("SELECT count(*) "+matching, args).Scan(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count people: %w", err)
	}
	people := []Person{}
	err := p.db.Raw("SELECT * "+matching+`
		ORDER BY id = @asker DESC, state = 'waiting' DESC, state = 'invited' DESC, lower(COALESCE(NULLIF(name, ''), email)), id
		LIMIT @limit OFFSET @offset`, args).Scan(&people).Error
	if err != nil {
		return nil, 0, fmt.Errorf("failed to list people: %w", err)
	}
	if err := p.withGroups(tenantID, people); err != nil {
		return nil, 0, err
	}
	return people, total, nil
}

func (p *People) withGroups(tenantID uuid.UUID, people []Person) error {
	at := make(map[uuid.UUID]int, len(people))
	ids := make([]uuid.UUID, len(people))
	for i := range people {
		people[i].Groups = []PersonGroup{}
		at[people[i].ID], ids[i] = i, people[i].ID
	}
	if len(ids) == 0 {
		return nil
	}
	var in []struct {
		UserID, ID uuid.UUID
		Name       string
	}
	err := p.db.Raw(`SELECT m.user_id, g.id, g.name FROM group_members m JOIN groups g ON g.id = m.group_id
		WHERE m.tenant_id = ? AND m.user_id IN ? ORDER BY lower(g.name)`, tenantID, ids).Scan(&in).Error
	if err != nil {
		return fmt.Errorf("failed to list the groups people are in: %w", err)
	}
	for _, m := range in {
		i := at[m.UserID]
		people[i].Groups = append(people[i].Groups, PersonGroup{ID: m.ID, Name: m.Name})
	}
	return nil
}

// Get returns a person's account in the tenant, ErrUserNotFound for any other.
func (p *People) Get(tenantID, id uuid.UUID) (*User, error) { return person(p.db, tenantID, id) }

func person(db *gorm.DB, tenantID, id uuid.UUID) (*User, error) {
	var u User
	err := db.Where("id = ? AND tenant_id = ? AND account_kind = ?", id, tenantID, KindPerson).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read a person: %w", err)
	}
	return &u, nil
}

// MayGo reports ErrLastPeopleManager when the account is the tenant's only
// active people manager. It holds nothing: an act decides again as it changes.
func (p *People) MayGo(u *User) error { return mayGo(p.db, u) }

func mayGo(db *gorm.DB, u *User) error {
	if !u.PeopleManager || !u.Active {
		return nil
	}
	var others int64
	err := db.Model(&User{}).Where("tenant_id = ? AND people_manager AND active AND id <> ?", u.TenantID, u.ID).Count(&others).Error
	if err != nil {
		return fmt.Errorf("failed to count people managers: %w", err)
	}
	if others == 0 {
		return ErrLastPeopleManager
	}
	return nil
}

// change runs act on the person's account as it is with the tenant's other
// changes to people held back, so that two that each leave one manager do not
// together leave none.
func (p *People) change(tenantID, id uuid.UUID, act func(tx *gorm.DB, u *User) error) (*User, error) {
	var changed *User
	err := p.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT 1 FROM tenants WHERE id = ? FOR NO KEY UPDATE", tenantID).Error; err != nil {
			return fmt.Errorf("failed to hold the tenant's people: %w", err)
		}
		u, err := person(tx, tenantID, id)
		if err != nil {
			return err
		}
		changed = u
		return act(tx, u)
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

func set(tx *gorm.DB, u *User, column string, value bool) error {
	// By table: the model does not let a whole account's save write the mark.
	err := tx.Table("users").Where("id = ?", u.ID).Updates(map[string]any{column: value, "updated_at": time.Now()}).Error
	if err != nil {
		return fmt.Errorf("failed to change a person: %w", err)
	}
	return nil
}

// SetActive suspends the person's account or lifts the suspension. The caller
// ends the sessions of one it suspended.
func (p *People) SetActive(tenantID, id uuid.UUID, active bool) (*User, error) {
	return p.change(tenantID, id, func(tx *gorm.DB, u *User) error {
		if !active {
			if err := mayGo(tx, u); err != nil {
				return err
			}
		}
		err := set(tx, u, "active", active)
		u.Active = active
		return err
	})
}

// SetManager names the person a people manager, or no longer one.
func (p *People) SetManager(tenantID, id uuid.UUID, manager bool) (*User, error) {
	return p.change(tenantID, id, func(tx *gorm.DB, u *User) error {
		if !manager {
			if err := mayGo(tx, u); err != nil {
				return err
			}
		}
		err := set(tx, u, "people_manager", manager)
		u.PeopleManager = manager
		return err
	})
}

// Delete removes the person's account (see Service.Delete).
func (p *People) Delete(tenantID, id uuid.UUID) error {
	_, err := p.change(tenantID, id, func(tx *gorm.DB, u *User) error {
		if err := mayGo(tx, u); err != nil {
			return err
		}
		if err := remove(tx, u.ID).Error; err != nil {
			return fmt.Errorf("failed to delete a person: %w", err)
		}
		return nil
	})
	return err
}

// Manages says whether the account manages its tenant's people now. Nobody
// does the console's own: who may suspend or delete those is the console's to
// say, whatever mark an account has from before its tenant became the console's.
func (p *People) Manages(u *User) (bool, error) {
	if !u.PeopleManager {
		return false, nil
	}
	console, err := p.ofConsole(u)
	return err == nil && !console, err
}

// ofConsole says whether the account is one of the console's own tenant.
func (p *People) ofConsole(u *User) (bool, error) {
	var n int64
	if err := p.db.Table("tenants").Where("id = ? AND is_system", u.TenantID).Count(&n).Error; err != nil {
		return false, fmt.Errorf("failed to read the tenant: %w", err)
	}
	return n > 0, nil
}

// Name is SetManager for an administrator, who may leave a tenant without a
// people manager: they can always name another.
func (p *People) Name(u *User, manager bool) error {
	if manager {
		console, err := p.ofConsole(u)
		if err != nil {
			return err
		}
		if !u.IsPerson() || console {
			return ErrCannotManagePeople
		}
	}
	if err := set(p.db, u, "people_manager", manager); err != nil {
		return err
	}
	u.PeopleManager = manager
	return nil
}

// Application is one of the tenant's applications people sign in to.
type Application struct {
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
}

// Applications lists what an invitation can be for, by name.
func (p *People) Applications(tenantID uuid.UUID) ([]Application, error) {
	apps := []Application{}
	err := p.db.Table("clients").Select("client_id, name").
		Where("tenant_id = ? AND deleted_at IS NULL AND active AND NOT is_system AND 'authorization_code' = ANY(grant_types)", tenantID).
		Order("lower(name), client_id").Scan(&apps).Error
	if err != nil {
		return nil, fmt.Errorf("failed to list the tenant's applications: %w", err)
	}
	return apps, nil
}
