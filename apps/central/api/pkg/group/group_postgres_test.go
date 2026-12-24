package group

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/tenant"
)

func setupPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres group tests")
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
	tn, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "group-" + suffix, Slug: "group-" + suffix})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM users WHERE tenant_id = ?`, tn.ID)
		db.Exec(`DELETE FROM tenants WHERE id = ?`, tn.ID)
	})
	return tn.ID
}

func fixtureUser(t *testing.T, db *gorm.DB, tenantID uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := db.Exec(`INSERT INTO users (id, tenant_id, email, active) VALUES (?, ?, ?, true)`, id, tenantID, id.String()+"@example.com").Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func mustCreate(t *testing.T, s *Store, tenantID uuid.UUID, name string) *Group {
	t.Helper()
	g, err := s.Create(context.Background(), tenantID, name, "")
	if err != nil {
		t.Fatalf("create %q: %v", name, err)
	}
	return g
}

func TestNamesAreUniqueInTheTenantRegardlessOfCase(t *testing.T) {
	db := setupPostgres(t)
	s, ctx := NewStore(db), context.Background()
	a, b := fixtureTenant(t, db), fixtureTenant(t, db)

	g := mustCreate(t, s, a, " Development ")
	if g.Name != "Development" {
		t.Errorf("name = %q, want it trimmed", g.Name)
	}
	if _, err := s.Create(ctx, a, "DEVELOPMENT", ""); !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name in another case: %v, want ErrNameTaken", err)
	}
	mustCreate(t, s, b, "development")

	other := mustCreate(t, s, a, "Site")
	taken := "development"
	if _, _, err := s.Update(ctx, a, other.ID, &taken, nil); !errors.Is(err, ErrNameTaken) {
		t.Errorf("rename to a taken name: %v, want ErrNameTaken", err)
	}
	recased := "development"
	if got, changed, err := s.Update(ctx, a, g.ID, &recased, nil); err != nil || !changed || got.ID != g.ID || got.Name != recased {
		t.Errorf("change of case = %+v, %v, %v", got, changed, err)
	}
	if _, changed, err := s.Update(ctx, a, g.ID, &recased, nil); err != nil || changed {
		t.Errorf("the same name again: changed %v, %v; want nothing changed", changed, err)
	}

	for _, bad := range []string{"", "  ", strings.Repeat("x", 101), "two\nlines"} {
		var invalid *InvalidError
		if _, err := s.Create(ctx, a, bad, ""); !errors.As(err, &invalid) || invalid.Field != "name" {
			t.Errorf("name %q: %v, want it refused", bad, err)
		}
	}
}

func TestAnotherTenantsGroupsAndAccountsAreNotFound(t *testing.T) {
	db := setupPostgres(t)
	s, ctx := NewStore(db), context.Background()
	a, b := fixtureTenant(t, db), fixtureTenant(t, db)
	inA, inB := fixtureUser(t, db, a), fixtureUser(t, db, b)
	g := mustCreate(t, s, a, "team")

	if _, err := s.Add(ctx, a, g.ID, inB); !errors.Is(err, ErrNoAccount) {
		t.Errorf("another tenant's account: %v, want ErrNoAccount", err)
	}
	if _, err := s.Add(ctx, b, g.ID, inB); !errors.Is(err, ErrNotFound) {
		t.Errorf("another tenant's group: %v, want ErrNotFound", err)
	}
	if _, err := s.Get(ctx, b, g.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get: %v", err)
	}
	if _, err := s.Delete(ctx, b, g.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Delete: %v", err)
	}
	if _, err := s.Of(ctx, b, inA); !errors.Is(err, ErrNoAccount) {
		t.Errorf("Of: %v", err)
	}
	// The database refuses it too, whatever the code checks.
	for _, tenantID := range []uuid.UUID{a, b} {
		if err := db.Exec("INSERT INTO group_members (tenant_id, group_id, user_id) VALUES (?, ?, ?)", tenantID, g.ID, inB).Error; err == nil {
			t.Errorf("the database took a member of another tenant (tenant_id %s)", tenantID)
		}
	}
}

func TestMembersComeAndGo(t *testing.T) {
	db := setupPostgres(t)
	s, ctx := NewStore(db), context.Background()
	tenantID := fixtureTenant(t, db)
	mina, bo := fixtureUser(t, db, tenantID), fixtureUser(t, db, tenantID)
	team, site := mustCreate(t, s, tenantID, "team"), mustCreate(t, s, tenantID, "site")

	for i, want := range []bool{true, false} {
		if added, err := s.Add(ctx, tenantID, team.ID, mina); err != nil || added != want {
			t.Errorf("add #%d = %v, %v; want %v", i+1, added, err, want)
		}
	}
	for _, in := range []struct{ group, user uuid.UUID }{{team.ID, bo}, {site.ID, mina}} {
		if _, err := s.Add(ctx, tenantID, in.group, in.user); err != nil {
			t.Fatal(err)
		}
	}
	members, total, err := s.Members(ctx, tenantID, team.ID, 1, 1)
	if err != nil || total != 2 || len(members) != 1 || members[0].ID != bo {
		t.Errorf("second page of members = %+v, %d, %v", members, total, err)
	}
	of, err := s.Of(ctx, tenantID, mina)
	if err != nil || len(of) != 2 || of[0].Name != "site" || of[1].MemberCount != 2 {
		t.Errorf("groups of an account = %+v, %v", of, err)
	}

	for i, want := range []bool{true, false} {
		if removed, err := s.Remove(ctx, tenantID, team.ID, mina); err != nil || removed != want {
			t.Errorf("remove #%d = %v, %v; want %v", i+1, removed, err, want)
		}
	}

	// A deleted account leaves its groups, and a deleted group its members.
	if err := db.Exec("DELETE FROM users WHERE id = ?", bo).Error; err != nil {
		t.Fatal(err)
	}
	if g, err := s.Get(ctx, tenantID, team.ID); err != nil || g.MemberCount != 0 {
		t.Errorf("after its account is deleted: %+v, %v", g, err)
	}
	if gone, err := s.Delete(ctx, tenantID, site.ID); err != nil || gone.Name != "site" {
		t.Errorf("Delete = %+v, %v", gone, err)
	}
	if of, err := s.Of(ctx, tenantID, mina); err != nil || len(of) != 0 {
		t.Errorf("after the group is deleted: %+v, %v", of, err)
	}
}

func TestATokenListsAtMostFiftyGroups(t *testing.T) {
	db := setupPostgres(t)
	s, ctx := NewStore(db), context.Background()
	tenantID := fixtureTenant(t, db)
	mina := fixtureUser(t, db, tenantID)

	said, err := s.Claims(ctx, tenantID, mina)
	if ids, ok := said["groups"].([]string); err != nil || !ok || ids == nil || len(ids) != 0 {
		t.Errorf("in no group: %v, %v; want an empty list", said, err)
	}
	for i := range maxInToken {
		g := mustCreate(t, s, tenantID, fmt.Sprintf("g%d", i))
		if _, err := s.Add(ctx, tenantID, g.ID, mina); err != nil {
			t.Fatal(err)
		}
	}
	said, err = s.Claims(ctx, tenantID, mina)
	if ids, _ := said["groups"].([]string); err != nil || len(ids) != maxInToken {
		t.Errorf("in %d groups: %v, %v", maxInToken, said, err)
	}
	if _, err := s.Add(ctx, tenantID, mustCreate(t, s, tenantID, "one more").ID, mina); err != nil {
		t.Fatal(err)
	}
	said, err = s.Claims(ctx, tenantID, mina)
	if _, listed := said["groups"]; err != nil || listed || said["groups_overage"] != true {
		t.Errorf("in more: %v, %v; want groups_overage alone", said, err)
	}
}

func TestATenantHasAtMostAThousandGroups(t *testing.T) {
	db := setupPostgres(t)
	s := NewStore(db)
	tenantID := fixtureTenant(t, db)
	if err := db.Exec("INSERT INTO groups (tenant_id, name) SELECT ?, 'g' || n FROM generate_series(1, ?) n", tenantID, maxPerTenant-1).Error; err != nil {
		t.Fatal(err)
	}
	mustCreate(t, s, tenantID, "the last")
	if _, err := s.Create(context.Background(), tenantID, "one more", ""); !errors.Is(err, ErrFull) {
		t.Errorf("one more: %v, want ErrFull", err)
	}
}
