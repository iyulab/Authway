package logindomain

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/tenant"
)

// fakeSite serves the hosts it holds; down makes every call fail, refuses
// only adding.
type fakeSite struct {
	hosts         map[string]SiteHost
	down, refuses bool
	retried       int
}

var errSite = errors.New("the site does not answer")

func (f *fakeSite) Find(_ context.Context, host string) (SiteHost, error) {
	if f.down {
		return SiteHost{}, errSite
	}
	if s, ok := f.hosts[host]; ok {
		return s, nil
	}
	return SiteHost{}, errNoSuchHost
}

func (f *fakeSite) Add(_ context.Context, host string) (SiteHost, error) {
	if f.down || f.refuses {
		return SiteHost{}, errSite
	}
	f.hosts[host] = SiteHost{Status: hostPending}
	return f.hosts[host], nil
}

func (f *fakeSite) Retry(_ context.Context, host string) (SiteHost, error) {
	f.retried++
	f.hosts[host] = SiteHost{Status: hostPending}
	return f.hosts[host], nil
}

func (f *fakeSite) Remove(_ context.Context, host string) error {
	if f.down {
		return errSite
	}
	delete(f.hosts, host)
	return nil
}

// shownAt shows the login screen at the hosts it holds.
type shownAt map[string]bool

func (s shownAt) Shows(_ context.Context, host string) bool { return s[host] }

type hostedFixture struct {
	db      *gorm.DB
	dns     *fakeDNS
	site    *fakeSite
	shown   shownAt
	store   *Store
	hosting *Hosting
	tenant  uuid.UUID
}

func newHosted(t *testing.T, room, perTenant int) *hostedFixture {
	t.Helper()
	db := setupPostgres(t)
	f := &hostedFixture{db: db, dns: &fakeDNS{records: map[string][]string{}}, site: &fakeSite{hosts: map[string]SiteHost{}}, shown: shownAt{}}
	f.store = NewStore(db, f.dns)
	f.hosting = f.store.NewHosting(f.site, f.shown, "site.example.net", room, perTenant, zap.NewNop())
	f.tenant = fixtureTenant(t, db)
	return f
}

// prove registers and proves a host, and has the hosting follow.
func (f *hostedFixture) prove(t *testing.T) string {
	t.Helper()
	host := uniqueHost()
	t.Cleanup(func() { f.db.Exec(`DELETE FROM login_domain_hosting WHERE host = ?`, host) })
	d, err := f.store.Register(context.Background(), f.tenant, host)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	f.dns.publish(ChallengePrefix+host, d.Challenge)
	if _, err := f.store.Verify(context.Background(), f.tenant, host); err != nil {
		t.Fatalf("verify: %v", err)
	}
	f.hosting.Settle(context.Background(), host)
	return host
}

func (f *hostedFixture) view(t *testing.T, host string) (HostingView, bool) {
	t.Helper()
	domains, err := f.store.List(context.Background(), f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := f.hosting.Views(context.Background(), domains)[host]
	return v, ok
}

func (f *hostedFixture) serves(host string) bool { _, ok := f.site.hosts[host]; return ok }

// The site serves a host from its proof to the proof's end, and whoever looks
// sees it become ready.
func TestHosting_FollowsTheProof(t *testing.T) {
	f := newHosted(t, 1<<30, 10)
	ctx := context.Background()
	host := f.prove(t)
	if v, ok := f.view(t, host); !ok || v.Status != hostPending || v.Target != "site.example.net" {
		t.Fatalf("after the proof: %+v, %v", v, ok)
	}

	f.site.hosts[host] = SiteHost{Status: hostActive}
	f.db.Exec(`UPDATE login_domain_hosting SET checked_at = ? WHERE host = ?`, time.Now().Add(-time.Minute), host)
	if v, _ := f.view(t, host); v.Status != hostActive {
		t.Errorf("once the site serves it: %+v", v)
	}

	if err := f.store.Remove(ctx, f.tenant, host); err != nil {
		t.Fatal(err)
	}
	f.hosting.Settle(ctx, host)
	if f.serves(host) {
		t.Error("the site still serves a host that was removed")
	}
}

// A host that shows the login screen from elsewhere waits for nothing, keeps
// its place at the site, and is the site's once it points there.
func TestHosting_AScreenServedFromElsewhere(t *testing.T) {
	f := newHosted(t, 1<<30, 10)
	ctx := context.Background()
	host := f.prove(t)
	f.shown[host] = true
	f.site.hosts[host] = SiteHost{Status: hostFailed, Message: "CNAME record not set"}
	f.hosting.Reconcile(ctx)
	if v, _ := f.view(t, host); v.Status != hostElsewhere || v.Message != "" || v.Target != "site.example.net" {
		t.Errorf("shown from elsewhere: %+v", v)
	}
	if !f.serves(host) {
		t.Error("the host lost its place at the site")
	}
	f.site.hosts[host] = SiteHost{Status: hostActive}
	f.hosting.Reconcile(ctx)
	if v, _ := f.view(t, host); v.Status != hostActive {
		t.Errorf("once it points at the site: %+v", v)
	}
	f.site.hosts[host] = SiteHost{Status: hostPending}
	delete(f.shown, host)
	f.hosting.Reconcile(ctx)
	if v, _ := f.view(t, host); v.Status != hostPending {
		t.Errorf("once it shows nothing: %+v", v)
	}
}

// Looks that use up the request's time neither lose what is known nor change it.
func TestHosting_ALookCutShort(t *testing.T) {
	f := newHosted(t, 1<<30, 10)
	host := f.prove(t)
	f.shown[host] = true
	f.hosting.Reconcile(context.Background())
	f.db.Exec(`UPDATE login_domain_hosting SET checked_at = ? WHERE host = ?`, time.Now().Add(-time.Hour), host)
	domains, err := f.store.List(context.Background(), f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.hosting.screen = cutShort{cancel}
	if v := f.hosting.Views(ctx, domains)[host]; v.Status != hostElsewhere {
		t.Errorf("hosting = %+v, want what was known", v)
	}
}

// cutShort ends the request while it looks.
type cutShort struct{ end context.CancelFunc }

func (c cutShort) Shows(context.Context, string) bool { c.end(); return false }

// A host no flow uses loses its place too once its record is gone.
func TestHosting_ReconcileEndsALapsedProof(t *testing.T) {
	f := newHosted(t, 1<<30, 10)
	host := f.prove(t)
	f.dns.withdraw(ChallengePrefix + host)
	f.hosting.Reconcile(context.Background())
	if !f.serves(host) {
		t.Fatal("a proof read today was read again")
	}
	f.db.Exec(`UPDATE login_domains SET checked_at = ? WHERE host = ?`, time.Now().Add(-RecheckAfter-time.Minute), host)
	f.hosting.Reconcile(context.Background())
	if f.serves(host) {
		t.Error("the site still serves a host whose record is gone")
	}
	if _, ok := f.view(t, host); ok {
		t.Error("a host not proved still has a hosting")
	}
}

// A tenant's hosts go with it.
func TestHosting_ADeletedTenantsHostsAreTakenOff(t *testing.T) {
	f := newHosted(t, 1<<30, 10)
	host := f.prove(t)
	if err := tenant.NewService(f.db).DeleteTenant(f.tenant); err != nil {
		t.Fatal(err)
	}
	f.hosting.Reconcile(context.Background())
	if f.serves(host) {
		t.Error("the site still serves the host of a deleted tenant")
	}
}

// What the site did not do at the time is done later, and an outage does not
// make a served host look broken.
func TestHosting_ReconcileMakesGoodWhatFailed(t *testing.T) {
	f := newHosted(t, 1<<30, 10)
	ctx := context.Background()
	f.site.refuses = true
	host := f.prove(t)
	if v, _ := f.view(t, host); v.Status != hostFailed || v.Message == "" || v.Message == errSite.Error() {
		t.Errorf("a refused host: %+v", v)
	}
	// Shown from elsewhere, it still has no place to move to.
	f.shown[host] = true
	f.hosting.Reconcile(ctx)
	if v, _ := f.view(t, host); v.Status != hostFailed {
		t.Errorf("a refused host that shows the screen: %+v", v)
	}
	delete(f.shown, host)
	f.site.refuses = false
	f.hosting.Reconcile(ctx)
	if v, _ := f.view(t, host); !f.serves(host) || v.Status != hostPending {
		t.Errorf("after the next try: %+v, served %v", v, f.serves(host))
	}

	f.site.hosts[host] = SiteHost{Status: hostFailed, Message: "CNAME record not set"}
	f.hosting.Reconcile(ctx)
	if f.site.retried != 1 {
		t.Errorf("the site was asked to look again %d times, want once", f.site.retried)
	}

	f.site.hosts[host] = SiteHost{Status: hostActive}
	f.hosting.Reconcile(ctx)
	f.site.down = true
	f.hosting.Reconcile(ctx)
	if v, _ := f.view(t, host); v.Status != hostActive {
		t.Errorf("while the site does not answer: %+v", v)
	}
	if err := f.store.Remove(ctx, f.tenant, host); err != nil {
		t.Fatal(err)
	}
	f.hosting.Settle(ctx, host)
	f.site.down = false
	f.hosting.Reconcile(ctx)
	if f.serves(host) {
		t.Error("a host removed during the outage is still served")
	}
}

// A host an operator added to the site by hand is shown and never taken off.
func TestHosting_LeavesTheOperatorsHosts(t *testing.T) {
	f := newHosted(t, 1<<30, 10)
	ctx := context.Background()
	host := uniqueHost()
	f.site.hosts[host] = SiteHost{Status: hostActive}
	d, err := f.store.Register(ctx, f.tenant, host)
	if err != nil {
		t.Fatal(err)
	}
	f.dns.publish(ChallengePrefix+host, d.Challenge)
	if _, err := f.store.Verify(ctx, f.tenant, host); err != nil {
		t.Fatal(err)
	}
	f.hosting.Settle(ctx, host)
	if v, _ := f.view(t, host); v.Status != hostActive {
		t.Errorf("hosting = %+v, want active", v)
	}
	if err := f.store.Remove(ctx, f.tenant, host); err != nil {
		t.Fatal(err)
	}
	f.hosting.Settle(ctx, host)
	if !f.serves(host) {
		t.Error("a host the operator added was taken off")
	}
}

// One tenant cannot use up the site, a full site takes no more, and what is
// proved already can be read again.
func TestHosting_Room(t *testing.T) {
	f := newHosted(t, 1<<30, 1)
	ctx := context.Background()
	spare, err := f.store.Register(ctx, f.tenant, uniqueHost())
	if err != nil {
		t.Fatal(err)
	}
	f.dns.publish(ChallengePrefix+spare.Host, spare.Challenge)
	host := f.prove(t)
	if _, err := f.store.Verify(ctx, f.tenant, spare.Host); !errors.Is(err, ErrFull) {
		t.Errorf("proving one more: %v, want ErrFull", err)
	}
	if _, err := f.store.Register(ctx, f.tenant, uniqueHost()); !errors.Is(err, ErrFull) {
		t.Errorf("registering one more: %v, want ErrFull", err)
	}
	if _, err := f.store.Verify(ctx, f.tenant, host); err != nil {
		t.Errorf("reading a proof again: %v", err)
	}
	if _, err := f.store.Register(ctx, f.tenant, host); err != nil {
		t.Errorf("registering a host held already: %v", err)
	}

	// Proofs at the same moment do not take one place twice.
	race := newHosted(t, 1<<30, 1)
	var hosts []string
	for range 4 {
		d, err := race.store.Register(ctx, race.tenant, uniqueHost())
		if err != nil {
			t.Fatal(err)
		}
		race.dns.publish(ChallengePrefix+d.Host, d.Challenge)
		hosts = append(hosts, d.Host)
	}
	results := make(chan error, len(hosts))
	for _, host := range hosts {
		go func() {
			_, err := race.store.Verify(ctx, race.tenant, host)
			results <- err
		}()
	}
	proved := 0
	for range hosts {
		switch err := <-results; {
		case err == nil:
			proved++
		case !errors.Is(err, ErrFull):
			t.Errorf("a proof in the race: %v", err)
		}
	}
	if proved != 1 {
		t.Errorf("%d of 4 racing proofs took the one place", proved)
	}

	full := newHosted(t, 0, 10)
	if _, err := full.store.Register(ctx, full.tenant, uniqueHost()); !errors.Is(err, ErrFull) {
		t.Errorf("a full site: %v, want ErrFull", err)
	}
}
