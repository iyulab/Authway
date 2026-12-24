package logindomain

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/user"
)

func setupPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres login domain tests")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := database.RunMigrations(db, zap.NewNop()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func fixtureTenant(t *testing.T, db *gorm.DB) uuid.UUID {
	t.Helper()
	suffix := uuid.New().String()[:8]
	tn, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "logindomain-" + suffix, Slug: "logindomain-" + suffix})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM clients WHERE tenant_id = ?`, tn.ID)
		db.Exec(`DELETE FROM login_domains WHERE tenant_id = ?`, tn.ID)
		db.Exec(`DELETE FROM tenants WHERE id = ?`, tn.ID)
	})
	return tn.ID
}

// fakeDNS answers TXT lookups from a table; a name it does not hold is not
// found, and down makes every lookup fail as an outage would.
type fakeDNS struct {
	mu      sync.Mutex
	records map[string][]string
	down    bool
	lookups int
}

func (f *fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookups++
	if f.down {
		return nil, &net.DNSError{Err: "server misbehaving", Name: name, IsTemporary: true}
	}
	if r, ok := f.records[name]; ok {
		return r, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (f *fakeDNS) publish(name string, values ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records[name] = values
}

func (f *fakeDNS) withdraw(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.records, name)
}

func uniqueHost() string { return "login-" + uuid.New().String()[:8] + ".example.org" }

func TestNormalizeHost(t *testing.T) {
	for _, bad := range []string{"", "localhost", "a.localhost", "example", "10.0.0.1", "[::1]", "https://login.example.org", "login.example.org:8443", "-a.example.org", "a_b.example.org", "a..example.org"} {
		if _, err := NormalizeHost(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if h, err := NormalizeHost("  Login.Example.ORG. "); err != nil || h != "login.example.org" {
		t.Errorf("got %q, %v; want login.example.org", h, err)
	}
}

// Registering claims nothing: a tenant that registers a host first cannot
// keep its owner out. The host belongs to the tenant that proves it, and a
// proof that still holds keeps everyone else out.
func TestRegister_AHostBelongsToTheTenantThatProvesIt(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	dns := &fakeDNS{records: map[string][]string{}}
	s := NewStore(db, dns, "auth.example.com", "api.example.com")
	squatter, owner, late := fixtureTenant(t, db), fixtureTenant(t, db), fixtureTenant(t, db)
	host := uniqueHost()

	first, err := s.Register(ctx, squatter, host)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	again, err := s.Register(ctx, squatter, host)
	if err != nil || again.Challenge != first.Challenge {
		t.Errorf("registering again: %v, challenge changed %v", err, again.Challenge != first.Challenge)
	}
	mine, err := s.Register(ctx, owner, host)
	if err != nil {
		t.Fatalf("the owner registering a host another tenant registered first: %v", err)
	}
	if mine.Challenge == first.Challenge {
		t.Fatal("two tenants were given the same challenge")
	}
	dns.publish(ChallengePrefix+host, mine.Challenge)
	if _, err := s.Verify(ctx, owner, host); err != nil {
		t.Fatalf("the owner proving it: %v", err)
	}
	if _, err := s.Verify(ctx, squatter, host); !errors.Is(err, ErrNotProved) {
		t.Errorf("the squatter: %v, want ErrNotProved", err)
	}
	lateReg, err := s.Register(ctx, late, host)
	if err != nil {
		t.Fatalf("registering a host another tenant proved: %v", err)
	}
	dns.publish(ChallengePrefix+host, mine.Challenge, lateReg.Challenge)
	if _, err := s.Verify(ctx, late, host); !errors.Is(err, ErrTaken) {
		t.Errorf("proving a host while another tenant's proof holds: %v, want ErrTaken", err)
	}
	if got := s.ScreenHost(ctx, squatter, host); got != "" {
		t.Errorf("the squatter's clients open screens at %q", got)
	}

	var invalid *InvalidError
	if _, err := s.Register(ctx, owner, "API.example.com"); !errors.As(err, &invalid) {
		t.Errorf("the deployment's own host: %v, want refused", err)
	}
	if !s.Belongs(ctx, owner, host) || s.Belongs(ctx, fixtureTenant(t, db), host) {
		t.Error("Belongs does not follow the registration")
	}
}

// When a domain changes hands, the new owner's proof ends the old one's; while
// the old proof holds, it does not.
func TestVerify_ADomainThatChangedHandsMovesToItsNewOwner(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	dns := &fakeDNS{records: map[string][]string{}}
	s := NewStore(db, dns)
	before, after := fixtureTenant(t, db), fixtureTenant(t, db)
	host := uniqueHost()
	old, _ := s.Register(ctx, before, host)
	dns.publish(ChallengePrefix+host, old.Challenge)
	if _, err := s.Verify(ctx, before, host); err != nil {
		t.Fatal(err)
	}
	next, err := s.Register(ctx, before, host)
	if err != nil || next.Challenge != old.Challenge {
		t.Fatalf("re-registering a proved host: %v", err)
	}
	// The new owner registers while the old proof still stands ...
	mine, err := s.Register(ctx, after, host)
	if err != nil {
		t.Fatalf("the new owner registering: %v", err)
	}
	// ... and cannot prove it while the old record is there ...
	dns.publish(ChallengePrefix+host, old.Challenge, mine.Challenge)
	if _, err := s.Verify(ctx, after, host); !errors.Is(err, ErrTaken) {
		t.Fatalf("both records published: %v, want ErrTaken", err)
	}
	// ... but once it is gone, the proof moves.
	dns.publish(ChallengePrefix+host, mine.Challenge)
	if _, err := s.Verify(ctx, after, host); err != nil {
		t.Fatalf("the old record gone: %v", err)
	}
	if got := s.ScreenHost(ctx, before, host); got != "" {
		t.Errorf("the old owner still opens screens at %q", got)
	}
	if got := s.ScreenHost(ctx, after, host); got != host {
		t.Errorf("the new owner: %q, want the host", got)
	}
}

func TestVerify_ProvesOnlyWithTheChallengeAndScreensFollowTheProof(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	dns := &fakeDNS{records: map[string][]string{}}
	s := NewStore(db, dns)
	now := time.Now()
	s.now = func() time.Time { return now }
	tenantID := fixtureTenant(t, db)
	host := uniqueHost()
	d, err := s.Register(ctx, tenantID, host)
	if err != nil {
		t.Fatal(err)
	}
	name := ChallengePrefix + host

	if _, err := s.Verify(ctx, tenantID, host); !errors.Is(err, ErrNotProved) {
		t.Fatalf("no record: %v, want ErrNotProved", err)
	}
	dns.publish(name, "authway-login-domain=someone-elses")
	if _, err := s.Verify(ctx, tenantID, host); !errors.Is(err, ErrNotProved) {
		t.Fatalf("another value: %v, want ErrNotProved", err)
	}
	if got := s.ScreenHost(ctx, tenantID, host); got != "" {
		t.Fatalf("an unproved host opens screens: %q", got)
	}
	if ok, _ := s.ProvedOrigin("https://" + host); ok {
		t.Fatal("an unproved host is admitted as an origin")
	}

	dns.publish(name, "v=spf1 -all", d.Challenge)
	if _, err := s.Verify(ctx, tenantID, host); err != nil {
		t.Fatalf("with the challenge: %v", err)
	}
	if got := s.ScreenHost(ctx, tenantID, host); got != host {
		t.Fatalf("a proved host: %q, want it", got)
	}
	if got := s.ScreenHost(ctx, fixtureTenant(t, db), host); got != "" {
		t.Fatalf("another tenant's client naming the host: %q", got)
	}
	if ok, _ := s.ProvedOrigin("https://" + host); !ok {
		t.Fatal("a proved host is not admitted as an origin")
	}
	for _, o := range []string{"http://" + host, "https://" + host + ":8443", "https://" + host + "/x"} {
		if ok, _ := s.ProvedOrigin(o); ok {
			t.Errorf("%q is admitted", o)
		}
	}

	// Within a day the proof is not read again: an outage moves nothing.
	dns.withdraw(name)
	if got := s.ScreenHost(ctx, tenantID, host); got != host {
		t.Fatalf("within a day: %q, want the host", got)
	}
	// A day on, a resolver outage keeps the last answer ...
	now = now.Add(RecheckAfter + time.Minute)
	dns.down = true
	if got := s.ScreenHost(ctx, tenantID, host); got != host {
		t.Fatalf("outage: %q, want the host kept", got)
	}
	// ... but not for ever: a proof that cannot be read for ProofLapsesAfter
	// ends, and the origin is no longer admitted either.
	now = now.Add(ProofLapsesAfter)
	if ok, _ := s.ProvedOrigin("https://" + host); ok {
		t.Fatal("an origin is admitted on a proof not read for too long")
	}
	if got := s.ScreenHost(ctx, tenantID, host); got != "" {
		t.Fatalf("outage past the limit: %q, want the deployment's screen", got)
	}
	// Proved again, a record that is gone ends it: the domain changed hands.
	dns.down = false
	dns.publish(name, d.Challenge)
	if _, err := s.Verify(ctx, tenantID, host); err != nil {
		t.Fatal(err)
	}
	now = now.Add(RecheckAfter + time.Minute)
	dns.withdraw(name)
	if got := s.ScreenHost(ctx, tenantID, host); got != "" {
		t.Fatalf("record gone: %q, want the deployment's screen", got)
	}
	if ok, _ := s.ProvedOrigin("https://" + host); ok {
		t.Fatal("a lapsed host is still admitted as an origin")
	}
}

// While the DNS fails, the sign-ins at a host do not each wait for it: one in
// RereadAfter tries, and the record is read as soon as it can be.
func TestScreenHost_AnOutageIsNotWaitedForByEverySignIn(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	tenantID := fixtureTenant(t, db)
	dns := &fakeDNS{records: map[string][]string{}}
	s := NewStore(db, dns)
	now := time.Now()
	s.now = func() time.Time { return now }
	host := uniqueHost()
	d, err := s.Register(ctx, tenantID, host)
	if err != nil {
		t.Fatal(err)
	}
	dns.publish(ChallengePrefix+host, d.Challenge)
	if _, err := s.Verify(ctx, tenantID, host); err != nil {
		t.Fatal(err)
	}
	signIns := func(when string, wantLookups int) {
		t.Helper()
		before := dns.lookups
		for range 3 {
			if got := s.ScreenHost(ctx, tenantID, host); got != host {
				t.Fatalf("%s: %q, want the host kept", when, got)
			}
		}
		if got := dns.lookups - before; got != wantLookups {
			t.Errorf("%s: three sign-ins read the record %d times, want %d", when, got, wantLookups)
		}
	}

	now = now.Add(RecheckAfter + time.Minute)
	dns.down = true
	signIns("the outage begins", 1)
	now = now.Add(RereadAfter - time.Second)
	signIns("just after", 0)
	now = now.Add(time.Second)
	signIns("later in the outage", 1)
	dns.down = false
	now = now.Add(RereadAfter)
	signIns("the DNS answers again", 1)
	now = now.Add(RecheckAfter)
	signIns("the next day", 1)

	// The limit is kept to the moment, whenever the last reading was tried.
	dns.down = true
	now = now.Add(ProofLapsesAfter - time.Second)
	signIns("a second before the limit", 1)
	now = now.Add(time.Second)
	if got := s.ScreenHost(ctx, tenantID, host); got != "" {
		t.Errorf("past the limit: %q, want the deployment's screen", got)
	}
}

func TestRemove_ClearsTheHostFromTheTenantsClients(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	s := NewStore(db, &fakeDNS{records: map[string][]string{}})
	tenantID := fixtureTenant(t, db)
	host := uniqueHost()
	if _, err := s.Register(ctx, tenantID, host); err != nil {
		t.Fatal(err)
	}
	clientID := "ld-" + uuid.New().String()[:8]
	if err := db.Exec(`INSERT INTO clients (id, tenant_id, client_id, name, login_domain) VALUES (gen_random_uuid(), ?, ?, 'ld', ?)`, tenantID, clientID, host).Error; err != nil {
		t.Fatalf("insert client: %v", err)
	}
	if err := s.Remove(ctx, tenantID, host); err != nil {
		t.Fatalf("remove: %v", err)
	}
	var left string
	db.Raw(`SELECT login_domain FROM clients WHERE client_id = ?`, clientID).Scan(&left)
	if left != "" {
		t.Errorf("the client still names %q", left)
	}
	if s.Belongs(ctx, tenantID, host) {
		t.Error("the host is still registered")
	}
}

// fixturePasskey stores a passkey of a new account of tenantID made for rpID
// ("" for the deployment's screen) and returns its id.
func fixturePasskey(t *testing.T, db *gorm.DB, tenantID uuid.UUID, rpID string) uuid.UUID {
	t.Helper()
	u := &user.User{ID: uuid.New(), TenantID: tenantID, Email: uuid.New().String()[:8] + "@example.com", Active: true}
	if err := db.Create(u).Error; err != nil {
		t.Fatalf("create account: %v", err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM users WHERE id = ?`, u.ID) })
	id := uuid.New()
	if err := db.Exec(`INSERT INTO user_passkeys (id, tenant_id, user_id, credential_id, public_key, rp_id) VALUES (?, ?, ?, ?, ?, ?)`,
		id, tenantID, u.ID, []byte(id.String()), []byte("key"), rpID).Error; err != nil {
		t.Fatalf("insert passkey: %v", err)
	}
	return id
}

func passkeyExists(t *testing.T, db *gorm.DB, id uuid.UUID) bool {
	t.Helper()
	var n int64
	db.Raw(`SELECT count(*) FROM user_passkeys WHERE id = ?`, id).Scan(&n)
	return n == 1
}

// Removing a host deletes the passkeys made at it, and only those: the
// deployment's passkeys and another host's stay.
func TestRemove_DeletesThePasskeysMadeAtTheHost(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	s := NewStore(db, &fakeDNS{records: map[string][]string{}})
	tenantID, other := fixtureTenant(t, db), fixtureTenant(t, db)
	host, elsewhere := uniqueHost(), uniqueHost()
	if _, err := s.Register(ctx, tenantID, host); err != nil {
		t.Fatal(err)
	}
	atHost := fixturePasskey(t, db, tenantID, host)
	deployment := fixturePasskey(t, db, tenantID, "")
	atOtherHost := fixturePasskey(t, db, tenantID, elsewhere)
	othersAtHost := fixturePasskey(t, db, other, host)

	if err := s.Remove(ctx, tenantID, host); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if passkeyExists(t, db, atHost) {
		t.Error("a passkey made at the removed host is still there")
	}
	for name, id := range map[string]uuid.UUID{"the deployment's": deployment, "another host's": atOtherHost, "another tenant's at the host": othersAtHost} {
		if !passkeyExists(t, db, id) {
			t.Errorf("%s passkey was deleted", name)
		}
	}
}

// When a host changes hands, the old owner's passkeys for it go with its proof.
func TestVerify_TheOldOwnersPasskeysGoWithItsProof(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	dns := &fakeDNS{records: map[string][]string{}}
	s := NewStore(db, dns)
	before, after := fixtureTenant(t, db), fixtureTenant(t, db)
	host := uniqueHost()
	old, _ := s.Register(ctx, before, host)
	dns.publish(ChallengePrefix+host, old.Challenge)
	if _, err := s.Verify(ctx, before, host); err != nil {
		t.Fatal(err)
	}
	oldKey := fixturePasskey(t, db, before, host)
	oldDeploymentKey := fixturePasskey(t, db, before, "")

	mine, _ := s.Register(ctx, after, host)
	dns.publish(ChallengePrefix+host, mine.Challenge)
	if _, err := s.Verify(ctx, after, host); err != nil {
		t.Fatalf("the new owner proving: %v", err)
	}
	if passkeyExists(t, db, oldKey) {
		t.Error("the old owner's passkey for the host survived the change of hands")
	}
	if !passkeyExists(t, db, oldDeploymentKey) {
		t.Error("the old owner's own passkey was deleted")
	}
}

// The same when the old owner's proof had already lapsed before the new owner
// proved the host: its passkeys there would otherwise work again the day it
// proves the host anew.
func TestVerify_ALapsedOwnersPasskeysGoWhenAnotherProvesTheHost(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	dns := &fakeDNS{records: map[string][]string{}}
	s := NewStore(db, dns)
	before, after := fixtureTenant(t, db), fixtureTenant(t, db)
	host := uniqueHost()
	old, _ := s.Register(ctx, before, host)
	dns.publish(ChallengePrefix+host, old.Challenge)
	if _, err := s.Verify(ctx, before, host); err != nil {
		t.Fatal(err)
	}
	oldKey := fixturePasskey(t, db, before, host)
	// The record goes; the old owner's proof lapses on its next check.
	dns.records = map[string][]string{}
	if _, err := s.Verify(ctx, before, host); !errors.Is(err, ErrNotProved) {
		t.Fatalf("the lapsed owner's check: %v, want ErrNotProved", err)
	}
	if !passkeyExists(t, db, oldKey) {
		t.Fatal("a lapsed proof deleted its passkeys; they should only stop being offered")
	}

	mine, _ := s.Register(ctx, after, host)
	dns.publish(ChallengePrefix+host, mine.Challenge)
	if _, err := s.Verify(ctx, after, host); err != nil {
		t.Fatalf("the new owner proving: %v", err)
	}
	if passkeyExists(t, db, oldKey) {
		t.Error("the lapsed owner's passkey for the host survived the change of hands")
	}
}

// A mail link's token is redeemed only while its tenant still proves the host
// the link opens at — whoever presents it, so a program sending no Origin is
// held to it too — and from a page there or on the deployment's own origins.
// A token whose link opens at the deployment's screen is not redeemed from a
// login domain.
func TestLinkGuard_RedeemsOnlyWhileTheHostIsTheTenantsAndFromItsPages(t *testing.T) {
	db := setupPostgres(t)
	ctx := context.Background()
	dns := &fakeDNS{records: map[string][]string{}}
	s := NewStore(db, dns)
	now := time.Now()
	s.now = func() time.Time { return now }
	tenantID, other := fixtureTenant(t, db), fixtureTenant(t, db)
	host := uniqueHost()
	origin := "https://" + host
	const self = "https://api.example.com"
	guard := NewLinkGuard(s, "https://auth.example.com/", "")

	check := func(what string, tenant uuid.UUID, linkHost, origin string, want error) {
		t.Helper()
		if got := guard.Check(ctx, tenant, linkHost, origin, self); !errors.Is(got, want) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	check("a deployment link with no page", other, "", "", nil)
	check("a deployment link from the deployment's screen", other, "", "https://auth.example.com", nil)
	check("a deployment link from the API's own origin", other, "", self, nil)
	check("a deployment link from elsewhere", other, "", "https://evil.example", ErrForeignPage)
	check("a link to a host never proved", tenantID, host, "", ErrLinkLapsed)

	d, err := s.Register(ctx, tenantID, host)
	if err != nil {
		t.Fatal(err)
	}
	dns.publish(ChallengePrefix+host, d.Challenge)
	if _, err := s.Verify(ctx, tenantID, host); err != nil {
		t.Fatal(err)
	}
	check("the host's link from its page", tenantID, host, origin, nil)
	check("the host's link from the deployment's screen", tenantID, host, "https://auth.example.com", nil)
	check("the host's link with no page", tenantID, host, "", nil)
	check("the host's link from elsewhere", tenantID, host, "https://evil.example", ErrForeignPage)
	check("the host's link over plain http", tenantID, host, "http://"+host, ErrForeignPage)
	check("another tenant's token at the host", other, host, origin, ErrLinkLapsed)
	check("a deployment link from the login domain", tenantID, "", origin, ErrForeignPage)

	dns.withdraw(ChallengePrefix + host)
	now = now.Add(RecheckAfter + time.Minute)
	check("the host's link once the record is gone", tenantID, host, "", ErrLinkLapsed)
}
