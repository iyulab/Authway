// Package logindomain keeps the hosts tenants register for their login screen
// and the proof that a tenant controls each one (dev-docs/login-domains.md).
package logindomain

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ChallengePrefix is the label under the host where the proof is published.
const ChallengePrefix = "_authway-challenge."

// RecheckAfter is how long a proof is taken as read before a flow reads it
// again.
const RecheckAfter = 24 * time.Hour

// ProofLapsesAfter is how long a proof lasts without being read: a host whose
// record could not be read for this long (a DNS that keeps failing) stops
// being proved, as if the record were gone.
const ProofLapsesAfter = RecheckAfter + 72*time.Hour

// RereadAfter is how long a flow leaves a proof alone after a reading of it was
// begun and gave no answer. Reading takes up to five seconds when the DNS
// fails, and every sign-in at the host would wait for it.
const RereadAfter = 5 * time.Minute

// Domain is a host a tenant registered for its login screen.
type Domain struct {
	ID        uuid.UUID  `json:"-" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	TenantID  uuid.UUID  `json:"tenant_id" gorm:"type:uuid;not null"`
	Host      string     `json:"host" gorm:"not null"`
	Challenge string     `json:"-" gorm:"not null"`
	ProvedAt  *time.Time `json:"proved_at"`
	CheckedAt *time.Time `json:"checked_at"`
	CreatedAt time.Time  `json:"created_at"`
}

// TableName pins the table.
func (Domain) TableName() string { return "login_domains" }

// Proved reports whether the tenant has shown it controls the host.
func (d *Domain) Proved() bool { return d.ProvedAt != nil }

// View is what an administrator sees of a registered host: where to publish
// the proof and whether it was found.
type View struct {
	Host       string     `json:"host"`
	Proved     bool       `json:"proved"`
	ProvedAt   *time.Time `json:"proved_at"`
	CheckedAt  *time.Time `json:"checked_at"`
	RecordName string     `json:"record_name"`
	RecordType string     `json:"record_type"`
	RecordData string     `json:"record_value"`
	CreatedAt  time.Time  `json:"created_at"`
	// Hosting is absent for a host not proved, and in a deployment that does
	// not serve its tenants' hosts itself.
	Hosting *HostingView `json:"hosting,omitempty"`
}

// ViewOf describes d to its administrator.
func ViewOf(d *Domain) View {
	return View{
		Host: d.Host, Proved: d.Proved(), ProvedAt: d.ProvedAt, CheckedAt: d.CheckedAt,
		RecordName: ChallengePrefix + d.Host, RecordType: "TXT", RecordData: d.Challenge,
		CreatedAt: d.CreatedAt,
	}
}

var (
	// ErrTaken: another tenant proved it controls the host.
	ErrTaken = errors.New("another tenant proved it controls the host")
	// ErrNotFound: the tenant has no such host.
	ErrNotFound = errors.New("no such login domain")
	// ErrNotProved: the record was not found with the challenge.
	ErrNotProved = errors.New("the challenge record was not found")
)

// InvalidError says why a host cannot be registered.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

// TXTResolver reads TXT records; *net.Resolver is one.
type TXTResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// Store keeps login domains.
type Store struct {
	db       *gorm.DB
	resolver TXTResolver
	reserved map[string]bool
	now      func() time.Time
	// begun is when a flow last began to read a proof again, by the domain's id,
	// until the reading gives an answer. Each process keeps its own.
	begun sync.Map
	// hosting is nil unless the deployment serves its tenants' hosts itself.
	hosting *Hosting
}

// NewStore returns a Store. reserved are the deployment's own hosts (its
// login UI's, its API's, its issuer's), which no tenant may register;
// resolver nil uses the system's.
func NewStore(db *gorm.DB, resolver TXTResolver, reserved ...string) *Store {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	r := map[string]bool{}
	for _, h := range reserved {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			r[h] = true
		}
	}
	return &Store{db: db, resolver: resolver, reserved: r, now: time.Now}
}

// NormalizeHost checks that host can be a login domain and returns its
// canonical form: a lower-case DNS name with at least two labels, no port, no
// scheme, not an IP address, not localhost.
func NormalizeHost(host string) (string, error) {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	switch {
	case h == "":
		return "", &InvalidError{"host is required"}
	case len(h) > 253:
		return "", &InvalidError{"host is too long"}
	case net.ParseIP(h) != nil || net.ParseIP(strings.Trim(h, "[]")) != nil:
		return "", &InvalidError{"host must be a DNS name, not an IP address"}
	case h == "localhost" || strings.HasSuffix(h, ".localhost"):
		return "", &InvalidError{"host must be a public DNS name"}
	case !strings.Contains(h, "."):
		return "", &InvalidError{"host must have at least two labels"}
	}
	for label := range strings.SplitSeq(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", &InvalidError{"host is not a valid DNS name"}
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return "", &InvalidError{"host is not a valid DNS name"}
			}
		}
	}
	return h, nil
}

func newChallenge() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "authway-login-domain=" + base64.RawURLEncoding.EncodeToString(b), nil
}

// Register records host for tenantID with a new challenge. Registering a host
// the tenant already holds returns it unchanged. Any number of tenants may
// register a host, each with its own challenge: a registration claims
// nothing, so no one can keep the host's owner out by registering it first,
// and a domain's new owner can register it while its old owner's proof still
// stands. The host belongs to the tenant that proves it (Verify).
func (s *Store) Register(ctx context.Context, tenantID uuid.UUID, host string) (*Domain, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	if s.reserved[h] {
		return nil, &InvalidError{"host is the deployment's own"}
	}
	if d, err := s.Get(ctx, tenantID, h); !errors.Is(err, ErrNotFound) {
		return d, err
	}
	// Told now rather than once the record is published; Verify decides.
	if err := s.hosting.admits(s.db.WithContext(ctx), tenantID); err != nil {
		return nil, err
	}
	challenge, err := newChallenge()
	if err != nil {
		return nil, err
	}
	d := &Domain{TenantID: tenantID, Host: h, Challenge: challenge}
	res := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "tenant_id"}, {Name: "host"}}, DoNothing: true,
	}).Create(d)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 1 {
		return d, nil
	}
	return s.Get(ctx, tenantID, h)
}

// provedByAnother returns another tenant's proved registration of host, if
// there is one.
func (s *Store) provedByAnother(ctx context.Context, tenantID uuid.UUID, host string) (*Domain, error) {
	var d Domain
	err := s.db.WithContext(ctx).Where("host = ? AND tenant_id <> ? AND proved_at IS NOT NULL", host, tenantID).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// List returns the tenant's hosts.
func (s *Store) List(ctx context.Context, tenantID uuid.UUID) ([]Domain, error) {
	var out []Domain
	err := s.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("host").Find(&out).Error
	return out, err
}

// Get returns the tenant's host.
func (s *Store) Get(ctx context.Context, tenantID uuid.UUID, host string) (*Domain, error) {
	h, err := NormalizeHost(host)
	if err != nil {
		return nil, ErrNotFound
	}
	var d Domain
	err = s.db.WithContext(ctx).Where("tenant_id = ? AND host = ?", tenantID, h).First(&d).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	return &d, err
}

// Remove deletes the tenant's host and clears it from the tenant's clients,
// whose flows then open the deployment's own screen. The passkeys made at the
// host go with it: they can never be used anywhere else.
func (s *Store) Remove(ctx context.Context, tenantID uuid.UUID, host string) error {
	d, err := s.Get(ctx, tenantID, host)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE clients SET login_domain = '' WHERE tenant_id = ? AND login_domain = ?`, tenantID, d.Host).Error; err != nil {
			return err
		}
		if err := forgetPasskeys(tx, tenantID, d.Host); err != nil {
			return err
		}
		return tx.Delete(&Domain{}, "id = ?", d.ID).Error
	})
}

// present reads the proof: whether a TXT record at the challenge name holds
// the challenge.
func (s *Store) present(ctx context.Context, d *Domain) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	records, err := s.resolver.LookupTXT(ctx, ChallengePrefix+d.Host)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return false, nil
		}
		return false, fmt.Errorf("read %s%s: %w", ChallengePrefix, d.Host, err)
	}
	for _, r := range records {
		if strings.TrimSpace(r) == d.Challenge {
			return true, nil
		}
	}
	return false, nil
}

// Verify reads the proof now and records the answer. ErrNotProved when the
// record is not there. A host proves for one tenant at a time: while another
// tenant's proof of it still holds, ErrTaken; when that proof is gone (the
// domain changed hands), it ends and this one takes its place. ErrFull when the
// deployment serves its tenants' hosts itself and has no room for this one.
func (s *Store) Verify(ctx context.Context, tenantID uuid.UUID, host string) (*Domain, error) {
	d, err := s.Get(ctx, tenantID, host)
	if err != nil {
		return nil, err
	}
	ok, err := s.present(ctx, d)
	if err != nil {
		return nil, err
	}
	if ok {
		other, err := s.provedByAnother(ctx, tenantID, d.Host)
		if err != nil {
			return nil, err
		}
		if other != nil {
			still, err := s.present(ctx, other)
			if err != nil {
				return nil, err
			}
			if still {
				return nil, ErrTaken
			}
			// The old owner's proof ends; its passkeys for the host go below.
			if err := s.db.WithContext(ctx).Model(&Domain{}).Where("id = ?", other.ID).Update("proved_at", nil).Error; err != nil {
				return nil, err
			}
		}
	}
	now := s.now()
	d.CheckedAt = &now
	if ok {
		if d.ProvedAt == nil {
			d.ProvedAt = &now
		}
	} else {
		d.ProvedAt = nil
	}
	if err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if ok && s.hosting != nil {
			// Proofs that race for the last place are counted one by one, and
			// whether this one needs a place is what holds now, not what held
			// before the DNS was read.
			if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('authway.login_domain_hosting'))`).Error; err != nil {
				return err
			}
			var held Domain
			err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&held, "id = ?", d.ID).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if !held.Proved() {
				if err := s.hosting.admits(tx, tenantID); err != nil {
					return err
				}
			}
		}
		if err := tx.Model(&Domain{}).Where("id = ?", d.ID).
			Updates(map[string]any{"proved_at": d.ProvedAt, "checked_at": d.CheckedAt}).Error; err != nil {
			return err
		}
		if !ok {
			return nil
		}
		// The host is this tenant's now. Every other tenant's passkeys for it
		// go — whether that tenant's proof ended just above or had lapsed
		// before: the host is no longer theirs to sign in at, and must not
		// become so again by proving it anew.
		return tx.Exec(`DELETE FROM user_passkeys WHERE rp_id = ? AND tenant_id <> ?`, d.Host, tenantID).Error
	}); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(err.Error(), "uq_login_domains_proved_host") {
			return nil, ErrTaken // another tenant proved it at the same moment
		}
		return nil, err
	}
	if !ok {
		return d, ErrNotProved
	}
	return d, nil
}

// ScreenHost answers where a flow of a client of tenantID whose login domain
// is host shows its screen: host while its proof holds, "" (the deployment's
// own screen) otherwise. A proof older than RecheckAfter is read again first;
// when the record is gone the host stops being proved. When the record cannot
// be read the last answer stands for a while, so a resolver outage does not
// move every flow — but not past ProofLapsesAfter since it was last read,
// after which the host stops being proved as if the record were gone. While it
// stands, one flow reads and the others do not wait for it (RereadAfter).
func (s *Store) ScreenHost(ctx context.Context, tenantID uuid.UUID, host string) string {
	if host == "" {
		return ""
	}
	d, err := s.Get(ctx, tenantID, host)
	if err != nil || !d.Proved() {
		return ""
	}
	if d.CheckedAt != nil && s.now().Sub(*d.CheckedAt) < RecheckAfter {
		return d.Host
	}
	if !s.lapsed(d) && s.readLately(d) {
		return d.Host
	}
	ok, err := s.present(ctx, d)
	if err != nil {
		if s.lapsed(d) {
			_ = s.db.WithContext(ctx).Model(&Domain{}).Where("id = ?", d.ID).Update("proved_at", nil).Error
			return ""
		}
		return d.Host
	}
	s.begun.Delete(d.ID)
	now := s.now()
	updates := map[string]any{"checked_at": now}
	if !ok {
		updates["proved_at"] = nil
	}
	_ = s.db.WithContext(ctx).Model(&Domain{}).Where("id = ?", d.ID).Updates(updates).Error
	if !ok {
		return ""
	}
	return d.Host
}

// readLately reports whether a flow began to read d's proof within RereadAfter
// and has had no answer. When none did, the caller is the one that reads.
func (s *Store) readLately(d *Domain) bool {
	now := s.now()
	if at, loaded := s.begun.LoadOrStore(d.ID, now); loaded {
		// Of the flows that find it due again, one reads.
		return now.Sub(at.(time.Time)) < RereadAfter || !s.begun.CompareAndSwap(d.ID, at, now)
	}
	return false
}

// lapsed reports whether d's proof has gone unread for ProofLapsesAfter.
func (s *Store) lapsed(d *Domain) bool {
	last := d.ProvedAt
	if d.CheckedAt != nil {
		last = d.CheckedAt
	}
	return last == nil || s.now().Sub(*last) >= ProofLapsesAfter
}

// ProvedOrigin reports whether origin is https://<host> for a proved login
// domain whose proof was read within ProofLapsesAfter.
func (s *Store) ProvedOrigin(origin string) (bool, error) {
	host, ok := strings.CutPrefix(origin, "https://")
	if !ok || host == "" || strings.ContainsAny(host, "/:") {
		return false, nil
	}
	var n int64
	err := s.db.Model(&Domain{}).
		Where("host = ? AND proved_at IS NOT NULL AND checked_at > ?", host, s.now().Add(-ProofLapsesAfter)).
		Count(&n).Error
	return n > 0, err
}

// Belongs reports whether host is registered to tenantID (proved or not).
func (s *Store) Belongs(ctx context.Context, tenantID uuid.UUID, host string) bool {
	_, err := s.Get(ctx, tenantID, host)
	return err == nil
}

// forgetPasskeys deletes the passkeys tenantID's people made at host
// (user_passkeys.rp_id). They are no account's way in, so deleting them locks
// no one out.
func forgetPasskeys(tx *gorm.DB, tenantID uuid.UUID, host string) error {
	return tx.Exec(`DELETE FROM user_passkeys WHERE tenant_id = ? AND rp_id = ?`, tenantID, host).Error
}

// ErrLinkLapsed is a mail link's token whose link opens at a host its tenant
// no longer proves: the proof lapsed, or another tenant proved the host since
// the mail was sent.
var ErrLinkLapsed = errors.New("the host this link was sent to is no longer the tenant's login domain")

// ErrForeignPage is a page that may not redeem the token it presents.
var ErrForeignPage = errors.New("this page may not use the link")

// LinkGuard decides whether a mail link's token — an invitation's, a password
// reset's — may be redeemed. A token remembers the host its link opens at
// (linkHost, "" for the deployment's own screen):
//
//   - it is redeemed only while its tenant still proves that host, whoever
//     presents it, so a host that changed hands or lapsed since the mail was
//     sent redeems nothing, not even from a program that sends no Origin;
//   - a browser page presents it from that host or from the deployment's own
//     origins; any other page is refused.
type LinkGuard struct {
	store *Store
	own   map[string]bool
}

// NewLinkGuard guards with store's proofs; ownOrigins are the deployment's
// own origins (its screens, its API, the CORS list).
func NewLinkGuard(store *Store, ownOrigins ...string) *LinkGuard {
	own := map[string]bool{}
	for _, o := range ownOrigins {
		if o = strings.TrimRight(o, "/"); o != "" {
			own[o] = true
		}
	}
	return &LinkGuard{store: store, own: own}
}

// Check answers whether a token of tenantID whose link opens at linkHost may
// be redeemed now by a page on origin ("" when the request names none) sent
// to self, the origin the request was made to: nil, ErrLinkLapsed or
// ErrForeignPage.
func (g *LinkGuard) Check(ctx context.Context, tenantID uuid.UUID, linkHost, origin, self string) error {
	if linkHost != "" && (g.store == nil || g.store.ScreenHost(ctx, tenantID, linkHost) != linkHost) {
		return ErrLinkLapsed
	}
	switch {
	case origin == "", origin == self, g.own[origin]:
		return nil
	case linkHost != "" && origin == "https://"+linkHost:
		return nil
	}
	return ErrForeignPage
}
