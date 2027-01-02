package clientdoc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/outbound"
	"authway/apps/central/api/pkg/tenant"
)

func setupPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres clientdoc tests")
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
	tn, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "clientdoc-" + suffix, Slug: "clientdoc-" + suffix})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM clients WHERE tenant_id = ?`, tn.ID)
		db.Exec(`DELETE FROM tenants WHERE id = ?`, tn.ID)
	})
	return tn.ID
}

// dbClients keeps registrations in the clients table, as the client service
// does, without an authorization server.
type dbClients struct{ db *gorm.DB }

func (d dbClients) Create(req *client.CreateClientRequest) (*client.Client, *client.ClientCredentials, error) {
	tid := uuid.MustParse(req.TenantID)
	c := &client.Client{ID: uuid.New(), TenantID: tid, ClientID: req.ClientID, Name: req.Name, Public: true, Active: true,
		RedirectURIs: req.RedirectURIs, PostLogoutRedirectURIs: req.PostLogoutRedirectURIs, GrantTypes: req.GrantTypes, Scopes: req.Scopes, Audience: pq.StringArray(nonNil(req.Audience))}
	if len(req.PostLogoutRedirectURIs) == 0 {
		c.PostLogoutRedirectURIs = req.RedirectURIs
	}
	if req.FromMetadataDocument {
		read := time.Now()
		c.MetadataDocumentReadAt = &read
	}
	return c, nil, d.db.Create(c).Error
}

func (d dbClients) Update(id uuid.UUID, req *client.UpdateClientRequest) (*client.Client, client.SyncStatus, error) {
	set := map[string]any{}
	if req.RedirectURIs != nil {
		set["redirect_uris"] = pq.StringArray(req.RedirectURIs)
	}
	if req.Active != nil {
		set["active"] = *req.Active
	}
	if req.PostLogoutRedirectURIs != nil {
		set["post_logout_redirect_uris"] = pq.StringArray(req.PostLogoutRedirectURIs)
	}
	if len(set) > 0 {
		if err := d.db.Model(&client.Client{}).Where("id = ?", id).Updates(set).Error; err != nil {
			return nil, client.SyncStatus{}, err
		}
	}
	// The authorization server takes a sign-out address only on the host and
	// port of a registered redirect URI.
	var c client.Client
	if err := d.db.Where("id = ?", id).Take(&c).Error; err != nil {
		return nil, client.SyncStatus{}, err
	}
	for _, out := range c.PostLogoutRedirectURIs {
		if !slices.ContainsFunc(c.RedirectURIs, func(r string) bool { return origin(r) == origin(out) }) {
			return nil, client.SyncStatus{}, fmt.Errorf("post_logout_redirect_uri %q matches no redirect URI", out)
		}
	}
	return nil, client.SyncStatus{State: client.SyncStateOK}, nil
}

func origin(uri string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	return u.Scheme + "://" + u.Host
}

func (dbClients) Enabled(c *client.Client) bool { return c.Active }

type fakeCounter struct{ n atomic.Int64 }

func (f *fakeCounter) Hit(context.Context, string, time.Duration) (int64, error) {
	return f.n.Add(1), nil
}

// publisher serves one document, answering what status says.
type publisher struct {
	srv    *httptest.Server
	status atomic.Int64
}

func newPublisher(t *testing.T) *publisher {
	p := &publisher{}
	p.status.Store(http.StatusOK)
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := int(p.status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=300")
		id := "http://" + r.Host + r.URL.Path
		_, _ = w.Write([]byte(strings.ReplaceAll(claudeLike, "https://client.example/meta", id)))
	}))
	t.Cleanup(p.srv.Close)
	return p
}

type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func newAdmitter(t *testing.T, db *gorm.DB, counter Counter) (*Admitter, *Store, *clock) {
	store := NewStore(db, true)
	a := NewAdmitter(db, store, NewFetcher(outbound.Policy{AllowPrivate: true}), dbClients{db}, counter, zap.NewNop())
	c := &clock{at: time.Now()}
	a.now = c.now
	return a, store, c
}

func trust(t *testing.T, store *Store, tenantID uuid.UUID, entries ...string) {
	t.Helper()
	if _, err := store.Replace(context.Background(), tenantID, Policy{Prefixes: entries}); err != nil {
		t.Fatal(err)
	}
}

func reread(t *testing.T, a *Admitter, clientID string) *client.Client {
	t.Helper()
	c, err := a.registered(context.Background(), clientID)
	if err != nil || c == nil {
		t.Fatalf("registration of %s: %v %v", clientID, c, err)
	}
	return c
}

// A document client is used only while its tenant trusts its address and its
// document, read last, described it: a document that cannot be reached
// serves on for a day, one that answers and refuses ends it at once, and one
// put right brings it back.
func TestAdmitter_VouchesOnlyWhileTheDocumentAndTheTenantDo(t *testing.T) {
	db := setupPostgres(t)
	tid := fixtureTenant(t, db)
	pub := newPublisher(t)
	a, store, clk := newAdmitter(t, db, nil)
	ctx := context.Background()
	id := pub.srv.URL + "/tool-" + uuid.NewString()[:8] + ".json"
	trust(t, store, tid, pub.srv.URL+"/")

	if err := a.Admit(ctx, id, "http://localhost/callback", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	c := reread(t, a, id)
	if c.MetadataDocumentReadAt == nil || !a.Vouches(c) {
		t.Fatalf("a client let in is not vouched for: %+v", c)
	}

	// Past its lifetime, the document cannot be reached: the registration
	// serves on, for a day past the lifetime and no longer.
	pub.status.Store(http.StatusBadGateway)
	clk.at = clk.at.Add(10 * time.Minute)
	if err := a.Admit(ctx, id, "http://localhost/callback", "192.0.2.1"); err != nil {
		t.Fatalf("an unreachable document refused a client read before: %v", err)
	}
	clk.at = clk.at.Add(staleServes)
	if a.Vouches(reread(t, a, id)) {
		t.Fatal("a registration served on past a day without its document")
	}

	// The document answers and refuses: the client is refused at once, its
	// registration kept.
	clk.at = time.Now().Add(10 * time.Minute)
	pub.status.Store(http.StatusNotFound)
	var refusal *RefusedError
	if err := a.Admit(ctx, id, "http://localhost/callback", "192.0.2.1"); !errors.As(err, &refusal) || refusal.Transient {
		t.Fatalf("a gone document: %v", err)
	}
	if a.Vouches(reread(t, a, id)) {
		t.Fatal("a client its document refused is still vouched for")
	}
	pub.status.Store(http.StatusBadGateway)
	if err := a.Admit(ctx, id, "http://localhost/callback", "192.0.2.1"); err == nil {
		t.Fatal("a refused client was served on while its document is unreachable")
	}

	// Put right, it comes back.
	pub.status.Store(http.StatusOK)
	if err := a.Admit(ctx, id, "http://localhost/callback", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if !a.Vouches(reread(t, a, id)) {
		t.Fatal("a document put right did not bring its client back")
	}

	// The tenant no longer trusts the address, or another tenant does.
	trust(t, store, tid)
	if a.Vouches(reread(t, a, id)) {
		t.Fatal("a client its tenant no longer trusts is vouched for")
	}
	other := fixtureTenant(t, db)
	trust(t, store, other, pub.srv.URL+"/")
	if a.Vouches(reread(t, a, id)) {
		t.Fatal("a client is vouched for by another tenant's trust")
	}
	if err := a.Admit(ctx, id, "http://localhost/callback", "192.0.2.1"); !errors.As(err, &refusal) {
		t.Fatalf("a client of one tenant let in for another: %v", err)
	}
	trust(t, store, other)
}

// The port a client was first let in with goes an hour after its last use, and
// takes nothing with it that keeps the client out: a sign-out address never
// names it, and one an earlier registration kept is put right.
func TestAdmitter_LetsAClientInAfterItsFirstPortIsGone(t *testing.T) {
	db := setupPostgres(t)
	tid := fixtureTenant(t, db)
	pub := newPublisher(t)
	a, store, clk := newAdmitter(t, db, nil)
	ctx := context.Background()
	id := pub.srv.URL + "/tool-" + uuid.NewString()[:8] + ".json"
	trust(t, store, tid, pub.srv.URL+"/")
	defer trust(t, store, tid)

	const first = "http://localhost:51234/callback"
	if err := a.Admit(ctx, id, first, "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	c := reread(t, a, id)
	own := []string{"http://localhost/callback", "http://127.0.0.1/callback"}
	if !slices.Equal([]string(c.PostLogoutRedirectURIs), own) || !slices.Contains(c.RedirectURIs, first) {
		t.Fatalf("registered with sign-out addresses %v and redirect URIs %v", c.PostLogoutRedirectURIs, c.RedirectURIs)
	}

	stale := func() {
		if err := db.Model(&client.Client{}).Where("id = ?", c.ID).
			Update("post_logout_redirect_uris", pq.StringArray(append(slices.Clone(own), first))).Error; err != nil {
			t.Fatal(err)
		}
	}
	stale()
	clk.at = clk.at.Add(portsKeep + time.Minute)
	if err := a.Admit(ctx, id, "http://localhost:47821/callback", "192.0.2.1"); err != nil {
		t.Fatalf("after its first port was gone: %v", err)
	}
	c = reread(t, a, id)
	if !slices.Equal([]string(c.PostLogoutRedirectURIs), own) || slices.Contains(c.RedirectURIs, first) {
		t.Fatalf("brought up to date with sign-out addresses %v and redirect URIs %v", c.PostLogoutRedirectURIs, c.RedirectURIs)
	}

	// While the document is fresh, a new port is written without reading it.
	stale()
	if err := a.Admit(ctx, id, "http://localhost:47822/callback", "192.0.2.1"); err != nil {
		t.Fatalf("a port of a fresh document: %v", err)
	}
	// Turning the client off is not refused over it either.
	stale()
	if turned, _, err := a.Apply(ctx, tid, Policy{}); err != nil || turned != 1 {
		t.Fatalf("turned off %d: %v", turned, err)
	}
}

// outage is an authorization server that may be out of reach: a change is then
// stored here and not there.
type outage struct {
	dbClients
	down bool
	told []string
}

func (o *outage) Update(id uuid.UUID, req *client.UpdateClientRequest) (*client.Client, client.SyncStatus, error) {
	c, status, err := o.dbClients.Update(id, req)
	if err == nil && o.down {
		return c, client.SyncStatus{State: client.SyncStateFailed, Error: "out of reach"}, nil
	}
	o.told = req.RedirectURIs
	return c, status, err
}

// A port that was stored while the authorization server was out of reach is
// registered there at the next sign-in, not taken for one it knows.
func TestAdmitter_RegistersAgainWhatTheAuthorizationServerMissed(t *testing.T) {
	db := setupPostgres(t)
	tid := fixtureTenant(t, db)
	pub := newPublisher(t)
	a, store, _ := newAdmitter(t, db, nil)
	server := &outage{dbClients: dbClients{db}}
	a.clients = server
	ctx := context.Background()
	id := pub.srv.URL + "/tool-" + uuid.NewString()[:8] + ".json"
	trust(t, store, tid, pub.srv.URL+"/")
	defer trust(t, store, tid)
	if err := a.Admit(ctx, id, "http://127.0.0.1:50001/callback", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}

	const port = "http://localhost:47821/callback"
	server.down = true
	if err := a.Admit(ctx, id, port, "192.0.2.1"); err == nil {
		t.Fatal("let in with a port the authorization server does not know")
	}
	server.down = false
	if err := a.Admit(ctx, id, port, "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(server.told, port) {
		t.Fatalf("the authorization server was told %v", server.told)
	}
	if c := reread(t, a, id); len(c.PostLogoutRedirectURIs) != 2 || len(c.RedirectURIs) != 3 {
		t.Fatalf("registered %v, signing out to %v", c.RedirectURIs, c.PostLogoutRedirectURIs)
	}
}

// A localhost port is written for the request that asks for it, up to the
// bound one address has; a 127.0.0.1 port is never written, the authorization
// server matching it on its own.
func TestAdmitter_WritesLocalhostPortsOnlyWithinTheAddressBound(t *testing.T) {
	db := setupPostgres(t)
	tid := fixtureTenant(t, db)
	pub := newPublisher(t)
	counter := &fakeCounter{}
	a, store, _ := newAdmitter(t, db, counter)
	ctx := context.Background()
	id := pub.srv.URL + "/tool-" + uuid.NewString()[:8] + ".json"
	trust(t, store, tid, pub.srv.URL+"/")
	defer trust(t, store, tid)

	if err := a.Admit(ctx, id, "http://127.0.0.1:50001/callback", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	if got := reread(t, a, id).RedirectURIs; len(got) != 2 || counter.n.Load() != 0 {
		t.Fatalf("a 127.0.0.1 port was written: %v (counted %d)", got, counter.n.Load())
	}
	for port := range newPortsPerAddress {
		if err := a.Admit(ctx, id, "http://localhost:"+strconv.Itoa(50100+port)+"/callback", "192.0.2.1"); err != nil {
			t.Fatalf("port %d: %v", port, err)
		}
	}
	var refusal *RefusedError
	if err := a.Admit(ctx, id, "http://localhost:50999/callback", "192.0.2.1"); !errors.As(err, &refusal) || !refusal.Transient {
		t.Fatalf("a port past the address bound: %v", err)
	}
	c := reread(t, a, id)
	if len(c.RedirectURIs) != 2+newPortsPerAddress || len(c.MetadataDocumentPorts) != newPortsPerAddress {
		t.Fatalf("ports kept: %v %v", c.RedirectURIs, c.MetadataDocumentPorts)
	}
	// A port already kept is used again without counting.
	before := counter.n.Load()
	if err := a.Admit(ctx, id, "http://localhost:50100/callback", "192.0.2.1"); err != nil || counter.n.Load() != before {
		t.Fatalf("a kept port: %v (counted %d more)", err, counter.n.Load()-before)
	}
}
