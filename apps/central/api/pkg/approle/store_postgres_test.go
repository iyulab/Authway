package approle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/tenant"
)

type fixture struct {
	*testing.T
	db     *gorm.DB
	s      *Store
	groups *group.Store
}

func setup(t *testing.T) fixture {
	t.Helper()
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres application tests")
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
	return fixture{t, db, NewStore(db), group.NewStore(db)}
}

func (f fixture) exec(sql string, args ...any) {
	f.Helper()
	if err := f.db.Exec(sql, args...).Error; err != nil {
		f.Fatalf("%s: %v", sql, err)
	}
}

func (f fixture) tenant() uuid.UUID {
	f.Helper()
	name := "approle-" + uuid.New().String()[:8]
	tn, err := tenant.NewService(f.db).CreateTenant(tenant.CreateTenantRequest{Name: name, Slug: name})
	if err != nil {
		f.Fatalf("create tenant: %v", err)
	}
	f.Cleanup(func() {
		f.db.Exec(`DELETE FROM users WHERE tenant_id = ?`, tn.ID)
		f.db.Exec(`DELETE FROM clients WHERE tenant_id = ?`, tn.ID)
		f.db.Exec(`DELETE FROM tenants WHERE id = ?`, tn.ID)
	})
	return tn.ID
}

func (f fixture) user(tenantID uuid.UUID) uuid.UUID {
	f.Helper()
	id := uuid.New()
	f.exec(`INSERT INTO users (id, tenant_id, email, active) VALUES (?, ?, ?, true)`, id, tenantID, id.String()+"@example.com")
	return id
}

func (f fixture) client(tenantID uuid.UUID) (uuid.UUID, string) {
	f.Helper()
	id := uuid.New()
	name := "client-" + id.String()[:8]
	f.exec(`INSERT INTO clients (id, tenant_id, client_id, name, active) VALUES (?, ?, ?, ?, true)`, id, tenantID, name, name)
	return id, name
}

func (f fixture) group(tenantID uuid.UUID, name string, members ...uuid.UUID) uuid.UUID {
	f.Helper()
	g, err := f.groups.Create(context.Background(), tenantID, name, "")
	if err != nil {
		f.Fatal(err)
	}
	for _, m := range members {
		if _, err := f.groups.Add(context.Background(), tenantID, g.ID, m); err != nil {
			f.Fatal(err)
		}
	}
	return g.ID
}

func declaring(keys ...string) Declaration {
	d := Declaration{Roles: []Role{}}
	for _, k := range keys {
		d.Roles = append(d.Roles, Role{Key: k})
	}
	return d
}

func (f fixture) application(tenantID uuid.UUID, name string, audience []string, roles ...string) uuid.UUID {
	f.Helper()
	a, err := f.s.Create(context.Background(), tenantID, name, "", audience)
	if err != nil {
		f.Fatalf("create %q: %v", name, err)
	}
	if _, _, err := f.s.Declare(context.Background(), tenantID, a.ID, declaring(roles...)); err != nil {
		f.Fatalf("declare: %v", err)
	}
	return a.ID
}

func (f fixture) assign(tenantID, application uuid.UUID, role string, to Holder) {
	f.Helper()
	if _, err := f.s.Assign(context.Background(), tenantID, application, role, to); err != nil {
		f.Fatalf("assign %s: %v", role, err)
	}
}

func (f fixture) told(tenantID, user uuid.UUID, client string, audience ...string) Told {
	f.Helper()
	told, err := f.s.Tell(context.Background(), tenantID, user, client, audience)
	if err != nil {
		f.Fatal(err)
	}
	return told
}

func TestAnApplicationIsNamedOnceInItsTenant(t *testing.T) {
	f, ctx := setup(t), context.Background()
	a, b := f.tenant(), f.tenant()

	app, err := f.s.Create(ctx, a, " Orders ", "", []string{"https://b.example", "https://a.example", "https://a.example"})
	if err != nil {
		t.Fatal(err)
	}
	if app.Name != "Orders" || !slices.Equal(app.Audience, []string{"https://a.example", "https://b.example"}) {
		t.Errorf("stored as %q %v", app.Name, app.Audience)
	}
	if _, err := f.s.Create(ctx, a, "ORDERS", "", nil); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name in another case: %v", err)
	}
	f.application(b, "orders", []string{"https://a.example"})

	// A resource server is of one application: two could not both say whose
	// roles a token for it carries.
	var taken *AudienceTakenError
	if _, err := f.s.Create(ctx, a, "Billing", "", []string{"https://a.example"}); !errors.As(err, &taken) || taken.Audience != "https://a.example" {
		t.Errorf("another application's resource server: %v", err)
	}
	if found, total, err := f.s.List(ctx, a, nil, "", 20, 0); err != nil || total != 1 || len(found) != 1 {
		t.Errorf("a refused application stayed: %d %v", total, err)
	}

	none := []string{}
	if got, changed, err := f.s.Update(ctx, a, app.ID, nil, nil, &none); err != nil || !changed || len(got.Audience) != 0 || got.Name != "Orders" {
		t.Errorf("update: %+v %v %v", got, changed, err)
	}
	if _, changed, err := f.s.Update(ctx, a, app.ID, nil, nil, &none); err != nil || changed {
		t.Errorf("the same again: changed %v, %v", changed, err)
	}
	if _, err := f.s.Get(ctx, b, app.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another tenant's application: %v", err)
	}
}

func TestARoleSomebodyHasCannotBeLeftOut(t *testing.T) {
	f, ctx := setup(t), context.Background()
	a := f.tenant()
	app := f.application(a, "Orders", nil, "editor", "viewer")
	u := f.user(a)
	f.assign(a, app, "editor", Holder{User: &u})

	var assigned *AssignedError
	if _, _, err := f.s.Declare(ctx, a, app, declaring("viewer", "auditor")); !errors.As(err, &assigned) || !slices.Equal(assigned.Roles, []string{"editor"}) {
		t.Fatalf("leaving out an assigned role: %v", err)
	}
	if roles, err := f.s.Roles(ctx, a, app); err != nil || len(roles) != 2 {
		t.Errorf("a refused declaration was taken in part: %+v %v", roles, err)
	}
	// The unassigned one goes, the kept one keeps who has it, and the order is
	// the document's.
	if _, changed, err := f.s.Declare(ctx, a, app, declaring("auditor", "editor")); err != nil || !changed {
		t.Fatalf("declare: %v %v", changed, err)
	}
	roles, err := f.s.Roles(ctx, a, app)
	if err != nil || len(roles) != 2 || roles[0].Key != "auditor" || roles[1].Key != "editor" {
		t.Errorf("roles = %+v %v", roles, err)
	}
	if _, total, err := f.s.Assignments(ctx, a, app, "editor", 20, 0); err != nil || total != 1 {
		t.Errorf("editor is assigned %d times, %v", total, err)
	}
	if _, changed, err := f.s.Declare(ctx, a, app, declaring("auditor", "editor")); err != nil || changed {
		t.Errorf("the same document again: changed %v, %v", changed, err)
	}
}

// Whichever of the two is first, a role is never left with somebody and
// undeclared, and neither fails for a reason a caller cannot read.
func TestDeclaringAndAssigningAtOnce(t *testing.T) {
	f, ctx := setup(t), context.Background()
	a := f.tenant()
	u := f.user(a)
	for i := range 15 {
		app := f.application(a, fmt.Sprintf("App %d", i), nil, "editor")
		var declared, given error
		var both sync.WaitGroup
		both.Go(func() { _, _, declared = f.s.Declare(ctx, a, app, declaring()) })
		both.Go(func() { _, given = f.s.Assign(ctx, a, app, "editor", Holder{User: &u}) })
		both.Wait()
		var assigned *AssignedError
		if (declared == nil) == (given == nil) || (declared != nil && !errors.As(declared, &assigned)) || (given != nil && !errors.Is(given, ErrNoRole)) {
			t.Fatalf("declared: %v, assigned: %v", declared, given)
		}
	}
}

func TestAClientIsOfOneApplicationOfItsTenant(t *testing.T) {
	f, ctx := setup(t), context.Background()
	a, b := f.tenant(), f.tenant()
	app, other := f.application(a, "Orders", nil), f.application(a, "Billing", nil)
	id, name := f.client(a)
	foreign, _ := f.client(b)

	if added, err := f.s.AddClient(ctx, a, app, id); err != nil || !added {
		t.Fatalf("add: %v %v", added, err)
	}
	if added, err := f.s.AddClient(ctx, a, app, id); err != nil || added {
		t.Errorf("again: %v %v", added, err)
	}
	if _, err := f.s.AddClient(ctx, a, other, id); !errors.Is(err, ErrClientTaken) {
		t.Errorf("to another application: %v", err)
	}
	if _, err := f.s.AddClient(ctx, a, app, foreign); !errors.Is(err, ErrNoClient) {
		t.Errorf("another tenant's client: %v", err)
	}
	// The database holds it too, whatever the code checked.
	if err := f.db.Exec("INSERT INTO application_clients (tenant_id, client_id, application_id) VALUES (?, ?, ?)", a, foreign, app).Error; err == nil {
		t.Error("the database took another tenant's client")
	}
	if got, err := f.s.ApplicationOf(ctx, a, name); err != nil || got != app {
		t.Errorf("application of the client: %v %v", got, err)
	}
	// A deleted client keeps its row, and is the application's no longer.
	f.exec("UPDATE clients SET deleted_at = now() WHERE id = ?", id)
	if _, err := f.s.ApplicationOf(ctx, a, name); !errors.Is(err, ErrNotFound) {
		t.Errorf("application of a deleted client: %v", err)
	}
	if clients, err := f.s.Clients(ctx, a, app); err != nil || len(clients) != 0 {
		t.Errorf("clients = %+v %v", clients, err)
	}
}

func TestARoleIsHadByAPersonOrThroughAGroup(t *testing.T) {
	f, ctx := setup(t), context.Background()
	a, b := f.tenant(), f.tenant()
	app := f.application(a, "Orders", nil, "viewer", "editor", "admin")
	f.application(a, "Billing", nil, "admin")
	id, client := f.client(a)
	if _, err := f.s.AddClient(ctx, a, app, id); err != nil {
		t.Fatal(err)
	}
	u, stranger := f.user(a), f.user(b)
	sales, foreign := f.group(a, "Sales", u), f.group(b, "Sales", stranger)

	if told := f.told(a, u, client); told.Roles == nil || len(told.Roles) != 0 {
		t.Errorf("with none: %#v, want an empty list", told.Roles)
	}
	f.assign(a, app, "viewer", Holder{User: &u})
	f.assign(a, app, "viewer", Holder{Group: &sales})
	f.assign(a, app, "editor", Holder{Group: &sales})
	if added, err := f.s.Assign(ctx, a, app, "viewer", Holder{User: &u}); err != nil || added {
		t.Errorf("twice: %v %v", added, err)
	}
	for name, tc := range map[string]struct {
		role string
		to   Holder
		want error
	}{
		"a role not declared":      {"owner", Holder{User: &u}, ErrNoRole},
		"another tenant's account": {"viewer", Holder{User: &stranger}, ErrNoAccount},
		"another tenant's group":   {"viewer", Holder{Group: &foreign}, ErrNoGroup},
	} {
		if _, err := f.s.Assign(ctx, a, app, tc.role, tc.to); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if told := f.told(a, u, client); !slices.Equal(told.Roles, []string{"editor", "viewer"}) {
		t.Errorf("told %v", told.Roles)
	}

	held, err := f.s.OfUser(ctx, a, u)
	if err != nil || len(held) != 1 || len(held[0].Roles) != 2 {
		t.Fatalf("held = %+v %v", held, err)
	}
	if v, e := held[0].Roles[0], held[0].Roles[1]; v.Key != "viewer" || !v.Direct || len(v.Groups) != 1 || e.Key != "editor" || e.Direct || e.Groups[0].Name != "Sales" {
		t.Errorf("held = %+v", held[0].Roles)
	}
	if carries, err := f.s.GroupCarries(ctx, a, sales, uuid.Nil); err != nil || !carries {
		t.Errorf("Sales carries a role: %v %v", carries, err)
	}
	// People managers may add to it when every role it has says so.
	closed := func(want bool, when string) {
		t.Helper()
		if got, err := f.s.GroupClosedToManagers(ctx, a, sales); err != nil || got != want {
			t.Errorf("%s: closed to people managers %v %v, want %v", when, got, err, want)
		}
	}
	say := func(role string, may, wantGiven, wantChanged bool) {
		t.Helper()
		if given, changed, err := f.s.AssignGroup(ctx, a, app, role, sales, may); err != nil || given != wantGiven || changed != wantChanged {
			t.Errorf("%s %v: given %v changed %v %v", role, may, given, changed, err)
		}
	}
	closed(true, "as given")
	say("viewer", true, false, true)
	say("viewer", true, false, false)
	closed(true, "one of two open")
	say("editor", true, false, true)
	closed(false, "both open")
	if given, err := f.s.Assign(ctx, a, app, "viewer", Holder{Group: &sales}); err != nil || given {
		t.Errorf("given again: %v %v", given, err)
	}
	closed(false, "one given again without a word of managers")
	say("editor", false, false, true)
	closed(true, "one shut again")

	// Somebody being added is in the group before it is shut or given a role:
	// neither answers while they could still be let in on what was so before.
	for name, change := range map[string]func() error{
		"shut": func() error { _, _, err := f.s.AssignGroup(ctx, a, app, "viewer", sales, false); return err },
		"given a role": func() error {
			if _, err := f.s.Unassign(ctx, a, app, "editor", Holder{Group: &sales}); err != nil {
				return err
			}
			_, err := f.s.Assign(ctx, a, app, "editor", Holder{Group: &sales})
			return err
		},
	} {
		done := make(chan error, 1)
		if _, err := f.groups.AddIf(ctx, a, sales, u, func(held *gorm.DB) error {
			if _, err := NewStore(held).GroupClosedToManagers(ctx, a, sales); err != nil {
				return err
			}
			go func() { done <- change() }()
			select {
			case err := <-done:
				t.Errorf("%s: answered while somebody was being added (%v)", name, err)
				done <- err
			case <-time.After(300 * time.Millisecond):
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused := errors.New("refused")
	if added, err := f.groups.AddIf(ctx, a, sales, u, func(*gorm.DB) error { return refused }); added || !errors.Is(err, refused) {
		t.Errorf("added %v, %v, though it was refused", added, err)
	}

	// Taken from the person, the role is still theirs through the group; out of
	// the group, it is not.
	if gone, err := f.s.Unassign(ctx, a, app, "viewer", Holder{User: &u}); err != nil || !gone {
		t.Errorf("take away: %v %v", gone, err)
	}
	if told := f.told(a, u, client); !slices.Equal(told.Roles, []string{"editor", "viewer"}) {
		t.Errorf("told %v", told.Roles)
	}
	if _, err := f.groups.Remove(ctx, a, sales, u); err != nil {
		t.Fatal(err)
	}
	if told := f.told(a, u, client); len(told.Roles) != 0 {
		t.Errorf("told %v after leaving the group", told.Roles)
	}
	// Deleting the group takes its roles with it, so a role may go after.
	if _, err := f.groups.Delete(ctx, a, sales); err != nil {
		t.Fatal(err)
	}
	if _, total, err := f.s.Assignments(ctx, a, app, "", 20, 0); err != nil || total != 0 {
		t.Errorf("%d assignments left, %v", total, err)
	}
}

func TestAnAccessTokenSaysRolesOnlyToTheApplicationsOwnResourceServers(t *testing.T) {
	f, ctx := setup(t), context.Background()
	a := f.tenant()
	shop := f.application(a, "Shop", []string{"https://shop.example", "https://stock.example"}, "admin")
	f.application(a, "Payroll", []string{"https://payroll.example"}, "admin")
	id, client := f.client(a)
	if _, err := f.s.AddClient(ctx, a, shop, id); err != nil {
		t.Fatal(err)
	}
	u := f.user(a)
	f.assign(a, shop, "admin", Holder{User: &u})

	for name, tc := range map[string]struct {
		audience []string
		want     bool
	}{
		"for none":                {nil, true},
		"for its own":             {[]string{"https://shop.example", "https://stock.example"}, true},
		"for another's":           {[]string{"https://payroll.example"}, false},
		"for its own and another": {[]string{"https://shop.example", "https://payroll.example"}, false},
		"for nobody's":            {[]string{"https://elsewhere.example"}, false},
	} {
		told := f.told(a, u, client, tc.audience...)
		if told.InAccessToken != tc.want || !slices.Equal(told.Roles, []string{"admin"}) {
			t.Errorf("%s: %+v", name, told)
		}
	}
	_, loose := f.client(a)
	if told := f.told(a, u, loose); told.Roles != nil || told.InAccessToken {
		t.Errorf("a client of no application is told %+v", told)
	}
}

func TestDeletingTakesTheAssignmentsAlong(t *testing.T) {
	f, ctx := setup(t), context.Background()
	a := f.tenant()
	app := f.application(a, "Orders", []string{"https://orders.example"}, "editor")
	id, name := f.client(a)
	if _, err := f.s.AddClient(ctx, a, app, id); err != nil {
		t.Fatal(err)
	}
	u, gone := f.user(a), f.user(a)
	f.assign(a, app, "editor", Holder{User: &u})
	f.assign(a, app, "editor", Holder{User: &gone})

	f.exec("DELETE FROM users WHERE id = ?", gone)
	if _, total, err := f.s.Assignments(ctx, a, app, "", 20, 0); err != nil || total != 1 {
		t.Errorf("after an account went: %d, %v", total, err)
	}
	if _, err := f.s.Delete(ctx, a, app); err != nil {
		t.Fatalf("delete an application whose role is assigned: %v", err)
	}
	if told := f.told(a, u, name); told.Roles != nil {
		t.Errorf("told %v of an application that is gone", told.Roles)
	}
	// Its name, its client and its resource server are free again.
	again := f.application(a, "Orders", []string{"https://orders.example"}, "editor")
	if added, err := f.s.AddClient(ctx, a, again, id); err != nil || !added {
		t.Errorf("the client again: %v %v", added, err)
	}
	f.assign(a, again, "editor", Holder{User: &u})
	// A tenant goes whole as well.
	f.exec("DELETE FROM clients WHERE tenant_id = ?", a)
	f.exec("DELETE FROM users WHERE tenant_id = ?", a)
	f.exec("DELETE FROM tenants WHERE id = ?", a)
}
