// Package clientdoc lets a client that was never registered sign people in to
// a tenant that trusts it: the client uses an https URL as its client_id, and
// the URL serves a document describing it (OAuth Client ID Metadata Document).
// A tenant opts in by listing the URL prefixes it trusts; the client is then
// registered as one of the tenant's public clients and kept in step with its
// document (dev-docs/client-metadata-documents.md).
package clientdoc

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Policy is what a tenant trusts: the URL prefixes a client_id may start
// with, and the audience and scopes such a client is registered with.
type Policy struct {
	Prefixes []string `json:"prefixes"`
	Audience []string `json:"audience"`
	Scopes   []string `json:"scopes"`
	// AccessTokenStrategy is the access token format the tenant's resource
	// servers take from such a client: "jwt", "opaque", or "" for the
	// deployment's own — as on a registered client.
	AccessTokenStrategy string `json:"access_token_strategy"`
}

// DefaultScopes are the scopes a client is registered with when the tenant
// names none.
var DefaultScopes = []string{"openid", "offline_access", "email", "profile"}

// StoredPolicy is a tenant's policy as the database keeps it.
type StoredPolicy struct {
	TenantID uuid.UUID      `gorm:"type:uuid;primaryKey"`
	Prefixes pq.StringArray `gorm:"type:text[];not null"`
	Audience pq.StringArray `gorm:"type:text[];not null"`
	Scopes   pq.StringArray `gorm:"type:text[];not null"`
	// AccessTokenStrategy: see Policy.
	AccessTokenStrategy string    `gorm:"not null;default:''"`
	UpdatedAt           time.Time `gorm:"not null"`
}

func (StoredPolicy) TableName() string { return "tenant_client_metadata_policy" }

// InvalidError refuses a policy that cannot be one; Reason says why.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// Store keeps the tenants' policies.
type Store struct {
	db *gorm.DB
	// allowHTTP lets prefixes and documents use plain http, for development
	// and tests where the client runs next to the deployment.
	allowHTTP bool
}

// NewStore returns a Store. allowHTTP is the deployment's private-targets
// switch.
func NewStore(db *gorm.DB, allowHTTP bool) *Store { return &Store{db: db, allowHTTP: allowHTTP} }

// Get returns the tenant's policy; a tenant that never set one trusts nothing.
func (s *Store) Get(ctx context.Context, tenantID uuid.UUID) (Policy, error) {
	var row StoredPolicy
	err := s.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Policy{Prefixes: []string{}, Audience: []string{}, Scopes: []string{}}, nil
	}
	if err != nil {
		return Policy{}, err
	}
	return row.policy(), nil
}

func (r StoredPolicy) policy() Policy {
	return Policy{Prefixes: nonNil(r.Prefixes), Audience: nonNil(r.Audience), Scopes: nonNil(r.Scopes), AccessTokenStrategy: r.AccessTokenStrategy}
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// Replace sets the tenant's policy. A prefix that overlaps one another tenant
// lists is refused: one URL belongs to at most one tenant.
func (s *Store) Replace(ctx context.Context, tenantID uuid.UUID, p Policy) (Policy, error) {
	p, err := s.normalize(p)
	if err != nil {
		return Policy{}, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Serializes policy changes, so two tenants cannot claim overlapping
		// prefixes at the same moment.
		if err := tx.Exec("LOCK TABLE tenant_client_metadata_policy IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
			return err
		}
		var others []StoredPolicy
		if err := tx.Where("tenant_id <> ? AND tenant_id IN (SELECT id FROM tenants WHERE deleted_at IS NULL)", tenantID).Find(&others).Error; err != nil {
			return err
		}
		for _, mine := range p.Prefixes {
			for _, other := range others {
				for _, theirs := range other.Prefixes {
					if Matches(mine, theirs) || Matches(theirs, mine) {
						return &InvalidError{Reason: fmt.Sprintf("The prefix %s overlaps one another tenant trusts: a client belongs to one tenant.", mine)}
					}
				}
			}
		}
		row := StoredPolicy{TenantID: tenantID, Prefixes: p.Prefixes, Audience: p.Audience, Scopes: p.Scopes, AccessTokenStrategy: p.AccessTokenStrategy, UpdatedAt: time.Now()}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error
	})
	if err != nil {
		return Policy{}, err
	}
	return p, nil
}

// normalize checks a policy and puts it in its stored shape.
func (s *Store) normalize(p Policy) (Policy, error) {
	out := Policy{Prefixes: []string{}, Audience: []string{}, Scopes: []string{}, AccessTokenStrategy: p.AccessTokenStrategy}
	switch p.AccessTokenStrategy {
	case "", "jwt", "opaque":
	default:
		return Policy{}, &InvalidError{Reason: `The access token strategy is "jwt", "opaque", or empty for the deployment's own.`}
	}
	for _, prefix := range p.Prefixes {
		if err := s.checkPrefix(prefix); err != nil {
			return Policy{}, err
		}
		if !slices.Contains(out.Prefixes, prefix) {
			out.Prefixes = append(out.Prefixes, prefix)
		}
	}
	for _, a := range p.Audience {
		if a == "" || len(a) > 255 || strings.ContainsAny(a, " \t\r\n") {
			return Policy{}, &InvalidError{Reason: "An audience is a non-empty identifier without whitespace, at most 255 characters."}
		}
		if !slices.Contains(out.Audience, a) {
			out.Audience = append(out.Audience, a)
		}
	}
	scopes := p.Scopes
	if len(scopes) == 0 {
		scopes = DefaultScopes
	}
	for _, sc := range scopes {
		if sc == "" || len(sc) > 100 || strings.ContainsAny(sc, " \t\r\n\"\\") {
			return Policy{}, &InvalidError{Reason: "A scope is a non-empty token without whitespace, quotes or backslashes."}
		}
		if !slices.Contains(out.Scopes, sc) {
			out.Scopes = append(out.Scopes, sc)
		}
	}
	if len(out.Prefixes) > 20 || len(out.Audience) > 20 || len(out.Scopes) > 50 {
		return Policy{}, &InvalidError{Reason: "At most 20 prefixes, 20 audiences and 50 scopes."}
	}
	return out, nil
}

// checkPrefix accepts a URL prefix with a scheme, a host and a path that
// starts with "/": the path is what keeps "https://client.example" from also
// covering "https://client.example.attacker.test".
func (s *Store) checkPrefix(prefix string) error {
	u, err := url.Parse(prefix)
	switch {
	case err != nil || len(prefix) > 512:
		return &InvalidError{Reason: fmt.Sprintf("%q is not a URL prefix.", prefix)}
	case u.Scheme != "https" && !(s.allowHTTP && u.Scheme == "http"):
		return &InvalidError{Reason: fmt.Sprintf("%s: a client's address is https.", prefix)}
	case u.Host == "" || u.User != nil:
		return &InvalidError{Reason: fmt.Sprintf("%s: a prefix names a host, without credentials.", prefix)}
	case !strings.HasPrefix(u.Path, "/") || u.RawQuery != "" || u.Fragment != "" || strings.Contains(prefix, "#") || strings.Contains(prefix, "?"):
		return &InvalidError{Reason: fmt.Sprintf("%s: a prefix has a path (at least \"/\") and no query or fragment.", prefix)}
	case u.Host != strings.ToLower(u.Host) || u.Port() == "443" || (u.Scheme == "http" && u.Port() == "80"):
		return &InvalidError{Reason: fmt.Sprintf("%s: a prefix is written as client addresses are, with a lowercase host and without its default port.", prefix)}
	}
	return nil
}

// Covering returns the tenant whose policy trusts clientID, and that policy.
func (s *Store) Covering(ctx context.Context, clientID string) (uuid.UUID, Policy, bool, error) {
	var rows []StoredPolicy
	if err := s.db.WithContext(ctx).Where("cardinality(prefixes) > 0 AND tenant_id IN (SELECT id FROM tenants WHERE deleted_at IS NULL)").Find(&rows).Error; err != nil {
		return uuid.Nil, Policy{}, false, err
	}
	for _, row := range rows {
		for _, prefix := range row.Prefixes {
			if Matches(prefix, clientID) {
				return row.TenantID, row.policy(), true, nil
			}
		}
	}
	return uuid.Nil, Policy{}, false, nil
}

// Covers reports whether the policy trusts clientID.
func (p Policy) Covers(clientID string) bool {
	return slices.ContainsFunc(p.Prefixes, func(prefix string) bool { return Matches(prefix, clientID) })
}

// Matches reports whether a trusted entry covers an address. An entry ending
// in "/" covers the addresses under that path, at a path boundary; any other
// entry is one document's address and covers that address only — so
// https://a.example/oauth never covers https://a.example/oauth-evil.
func Matches(entry, address string) bool {
	if strings.HasSuffix(entry, "/") {
		return strings.HasPrefix(address, entry)
	}
	return address == entry
}
