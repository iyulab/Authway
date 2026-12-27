// Package testaccount keeps a tenant's test accounts: accounts signed in to by
// being chosen on the login screen, on an installation that is not production
// and has the option on (test-accounts in dev-docs).
package testaccount

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/emailaddr"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/user"
)

const (
	maxPerTenant = 50
	maxName      = 100
	maxNote      = 200
)

var (
	// ErrNotFound reports a key the tenant has no test account for.
	ErrNotFound = errors.New("test account not found")
	// ErrAddressTaken refuses an address another account of the tenant has.
	ErrAddressTaken = errors.New("another account of the tenant has this address")
	// ErrFull refuses more test accounts than a tenant may have.
	ErrFull = fmt.Errorf("a tenant has at most %d test accounts", maxPerTenant)

	keyForm = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
)

// InvalidError refuses a description, naming the member that is wrong.
type InvalidError struct{ Field, Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// Choice is what the login screen shows of a test account.
type Choice struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Note  string `json:"note,omitempty"`
}

// Account is a test account as an administrator sees it.
type Account struct {
	Choice
	UserID        uuid.UUID       `json:"user_id"`
	EmailVerified bool            `json:"email_verified"`
	Groups        []string        `json:"groups"`
	Claims        claims.ClaimMap `json:"claims"`
}

// Description is the whole of what a test account is. What is left out is its
// default, whatever the account was before.
type Description struct {
	Name string `json:"name"`
	// Email is <key>@test-accounts.invalid when left out.
	Email string `json:"email"`
	// EmailVerified is, when left out, whether nobody can have the address.
	EmailVerified *bool  `json:"email_verified"`
	Note          string `json:"note"`
	// Groups are named; one the tenant does not have is made.
	Groups []string        `json:"groups"`
	Claims claims.ClaimMap `json:"claims"`
}

// Changes are what a Put did besides describing the account.
type Changes struct {
	// Created is the account, when it was made.
	Created *user.User
	// GroupsMade are the groups the tenant did not have.
	GroupsMade []group.Group
	// Joined and Left are the ids of the groups the account went in and out of.
	Joined, Left []uuid.UUID
}

// Record is what is kept of a test account besides the account itself.
type Record struct {
	UserID   uuid.UUID `gorm:"type:uuid;primaryKey"`
	TenantID uuid.UUID `gorm:"type:uuid;not null"`
	Key      string    `gorm:"not null"`
	Note     string    `gorm:"not null"`
}

// TableName names the table test accounts are in.
func (Record) TableName() string { return "test_accounts" }

// Store keeps test accounts. Every method acts in the one tenant it is given.
type Store struct{ db *gorm.DB }

// NewStore returns a Store.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

type row struct {
	UserID        uuid.UUID
	Key           string
	Note          string
	Name          string
	Email         string
	EmailVerified bool
}

const selectRow = `SELECT t.user_id, t.key, t.note, COALESCE(u.name, '') AS name, u.email, u.email_verified
	FROM test_accounts t JOIN users u ON u.id = t.user_id WHERE t.tenant_id = ? `

// Choices are the tenant's test accounts that can sign in, by key.
func (s *Store) Choices(ctx context.Context, tenantID uuid.UUID) ([]Choice, error) {
	var rows []row
	if err := s.db.WithContext(ctx).Raw(selectRow+"AND u.active ORDER BY t.key", tenantID).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list test accounts: %w", err)
	}
	choices := make([]Choice, len(rows))
	for i, r := range rows {
		choices[i] = r.choice()
	}
	return choices, nil
}

func (r row) choice() Choice { return Choice{Key: r.Key, Name: r.Name, Email: r.Email, Note: r.Note} }

// UserOf returns the id of the account the tenant's test account key names.
func (s *Store) UserOf(ctx context.Context, tenantID uuid.UUID, key string) (uuid.UUID, error) {
	r, err := find(s.db.WithContext(ctx), tenantID, key)
	if err != nil {
		return uuid.Nil, err
	}
	return r.UserID, nil
}

// Has reports whether id is a test account.
func (s *Store) Has(ctx context.Context, id uuid.UUID) (bool, error) {
	var is bool
	if err := s.db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM test_accounts WHERE user_id = ?)", id).Scan(&is).Error; err != nil {
		return false, fmt.Errorf("failed to look for a test account: %w", err)
	}
	return is, nil
}

func find(db *gorm.DB, tenantID uuid.UUID, key string) (*row, error) {
	var rows []row
	if err := db.Raw(selectRow+"AND t.key = ?", tenantID, key).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to read a test account: %w", err)
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// List returns the tenant's test accounts, by key.
func (s *Store) List(ctx context.Context, tenantID uuid.UUID) ([]Account, error) {
	db := s.db.WithContext(ctx)
	var rows []row
	if err := db.Raw(selectRow+"ORDER BY t.key", tenantID).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("failed to list test accounts: %w", err)
	}
	accounts := make([]Account, len(rows))
	for i := range rows {
		a, err := describe(ctx, db, tenantID, &rows[i])
		if err != nil {
			return nil, err
		}
		accounts[i] = *a
	}
	return accounts, nil
}

func describe(ctx context.Context, db *gorm.DB, tenantID uuid.UUID, r *row) (*Account, error) {
	in, err := group.NewStore(db).Of(ctx, tenantID, r.UserID)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(in))
	for i, g := range in {
		names[i] = g.Name
	}
	stored, err := claimsOf(db).List(ctx, r.UserID, tenantID)
	if err != nil {
		return nil, err
	}
	return &Account{Choice: r.choice(), UserID: r.UserID, EmailVerified: r.EmailVerified, Groups: names, Claims: stored}, nil
}

func claimsOf(db *gorm.DB) claims.Service {
	return claims.NewService(claims.NewRepository(db), zap.NewNop())
}

// Put makes the tenant's test account key what d says, creating it when there
// is none. All of it happens or none. admits says whether the tenant gives
// accounts to an address somebody may have; one nobody can have is always taken.
func (s *Store) Put(ctx context.Context, tenantID uuid.UUID, key string, d Description, admits func(email string) bool) (*Account, *Changes, error) {
	d, err := clean(key, d, admits)
	if err != nil {
		return nil, nil, err
	}
	var put *Account
	changes := &Changes{}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Two scripts that describe the same accounts at once take turns.
		if err := tx.Exec("SELECT 1 FROM tenants WHERE id = ? FOR NO KEY UPDATE", tenantID).Error; err != nil {
			return fmt.Errorf("failed to hold the tenant's test accounts: %w", err)
		}
		id, err := account(tx, tenantID, key, d, changes)
		if err != nil {
			return err
		}
		if err := join(ctx, tx, tenantID, id, d.Groups, changes); err != nil {
			return err
		}
		if err := state(ctx, tx, tenantID, id, d.Claims); err != nil {
			return err
		}
		r, err := find(tx, tenantID, key)
		if err != nil {
			return err
		}
		put, err = describe(ctx, tx, tenantID, r)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return put, changes, nil
}

// account makes or updates the account itself and returns its id.
func account(tx *gorm.DB, tenantID uuid.UUID, key string, d Description, changes *Changes) (uuid.UUID, error) {
	existing, err := find(tx, tenantID, key)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return uuid.Nil, err
	}
	var id uuid.UUID
	if existing != nil {
		id = existing.UserID
	}
	var taken bool
	if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM users WHERE tenant_id = ? AND lower(email) = lower(?) AND id <> ?)", tenantID, d.Email, id).Scan(&taken).Error; err != nil {
		return uuid.Nil, fmt.Errorf("failed to look for the address: %w", err)
	}
	if taken {
		return uuid.Nil, ErrAddressTaken
	}
	if existing == nil {
		var have int64
		if err := tx.Raw("SELECT count(*) FROM test_accounts WHERE tenant_id = ?", tenantID).Scan(&have).Error; err != nil {
			return uuid.Nil, fmt.Errorf("failed to count test accounts: %w", err)
		}
		if have >= maxPerTenant {
			return uuid.Nil, ErrFull
		}
		made, err := user.NewService(tx, zap.NewNop()).Create(tenantID, &user.CreateUserRequest{Email: d.Email, Name: d.Name, Kind: user.KindTest})
		if err != nil {
			return uuid.Nil, err
		}
		changes.Created, id = made, made.ID
		if err := tx.Create(&Record{UserID: id, TenantID: tenantID, Key: key}).Error; err != nil {
			return uuid.Nil, fmt.Errorf("failed to keep a test account: %w", err)
		}
	}
	if err := tx.Exec("UPDATE users SET name = ?, email = ?, email_verified = ?, active = true, updated_at = now() WHERE id = ?", d.Name, d.Email, *d.EmailVerified, id).Error; err != nil {
		return uuid.Nil, fmt.Errorf("failed to describe a test account: %w", err)
	}
	// Looked for after the update, which waits for an account that is leaving
	// this very address.
	if err := user.RefuseHeld(tx, tenantID, d.Email); errors.Is(err, user.ErrAddressHeld) {
		return uuid.Nil, ErrAddressTaken
	} else if err != nil {
		return uuid.Nil, err
	}
	if err := tx.Exec("UPDATE test_accounts SET note = ? WHERE user_id = ?", d.Note, id).Error; err != nil {
		return uuid.Nil, fmt.Errorf("failed to describe a test account: %w", err)
	}
	return id, nil
}

// join puts the account in the groups named and in no other.
func join(ctx context.Context, tx *gorm.DB, tenantID, id uuid.UUID, names []string, changes *Changes) error {
	groups := group.NewStore(tx)
	in, err := groups.Of(ctx, tenantID, id)
	if err != nil {
		return err
	}
	leaving := map[uuid.UUID]bool{}
	for _, g := range in {
		leaving[g.ID] = true
	}
	for _, name := range names {
		g, err := groups.Named(ctx, tenantID, name)
		if errors.Is(err, group.ErrNotFound) {
			if g, err = groups.Create(ctx, tenantID, name, ""); err == nil {
				changes.GroupsMade = append(changes.GroupsMade, *g)
			}
		}
		if err != nil {
			return err
		}
		delete(leaving, g.ID)
		joined, err := groups.Add(ctx, tenantID, g.ID, id)
		if err != nil {
			return err
		}
		if joined {
			changes.Joined = append(changes.Joined, g.ID)
		}
	}
	for g := range leaving {
		if _, err := groups.Remove(ctx, tenantID, g, id); err != nil {
			return err
		}
		changes.Left = append(changes.Left, g)
	}
	return nil
}

// state makes the claims stored for the account exactly want.
func state(ctx context.Context, tx *gorm.DB, tenantID, id uuid.UUID, want claims.ClaimMap) error {
	service := claimsOf(tx)
	have, err := service.List(ctx, id, tenantID)
	if err != nil {
		return err
	}
	patch := maps.Clone(want)
	if patch == nil {
		patch = claims.ClaimMap{}
	}
	for key := range have {
		if _, stays := want[key]; !stays {
			patch[key] = nil
		}
	}
	if len(patch) == 0 {
		return nil
	}
	_, err = service.Patch(ctx, id, tenantID, patch)
	return err
}

// reserved reports whether no one can have the address: its name is kept from
// ever resolving (RFC 2606).
func reserved(email string) bool {
	domain := email[strings.LastIndex(email, "@")+1:]
	return strings.HasSuffix(domain, ".invalid") || strings.HasSuffix(domain, ".test")
}

func clean(key string, d Description, admits func(email string) bool) (Description, error) {
	if !keyForm.MatchString(key) {
		return d, &InvalidError{Field: "key", Reason: "a test account's key is 1 to 40 lower-case letters, digits and hyphens"}
	}
	d.Name, d.Note, d.Email = strings.TrimSpace(d.Name), strings.TrimSpace(d.Note), emailaddr.Normalize(d.Email)
	if d.Name == "" || utf8.RuneCountInString(d.Name) > maxName {
		return d, &InvalidError{Field: "name", Reason: fmt.Sprintf("name is 1 to %d characters", maxName)}
	}
	if utf8.RuneCountInString(d.Note) > maxNote {
		return d, &InvalidError{Field: "note", Reason: fmt.Sprintf("note is at most %d characters", maxNote)}
	}
	if d.Email == "" {
		// A name that never resolves (RFC 2606): no mail can reach anyone.
		d.Email = key + "@test-accounts.invalid"
	} else if at := strings.LastIndex(d.Email, "@"); at < 1 || at == len(d.Email)-1 || strings.ContainsAny(d.Email, " \t\r\n") {
		return d, &InvalidError{Field: "email", Reason: "email is not an address"}
	} else if !reserved(d.Email) && !admits(d.Email) {
		return d, &InvalidError{Field: "email", Reason: "the tenant does not give accounts to this address; use one under .test or .invalid"}
	}
	if d.EmailVerified == nil {
		// An application may take a verified address for the person who has
		// it, so one somebody may have counts as verified only when said.
		verified := reserved(d.Email)
		d.EmailVerified = &verified
	}
	d.Groups = slices.Clone(d.Groups)
	for i, name := range d.Groups {
		d.Groups[i] = strings.TrimSpace(name)
	}
	return d, nil
}
