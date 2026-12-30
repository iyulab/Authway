package sessiongrant

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/tenant"
)

func TestStore(t *testing.T) {
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres session grant tests")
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
	run := uuid.NewString()[:8]
	tn, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "sessiongrant-" + run, Slug: "sessiongrant-" + run})
	if err != nil {
		t.Fatal(err)
	}
	account := func() uuid.UUID {
		id := uuid.New()
		if err := db.Exec("INSERT INTO users (id, tenant_id, email, name) VALUES (?, ?, ?, 'x')", id, tn.ID, id.String()+"@example.test").Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	ctx, s, user, other := context.Background(), NewStore(db), account(), account()
	record := func(consent string, user uuid.UUID, ends time.Duration) {
		t.Helper()
		if err := s.Record(ctx, Grant{ConsentID: run + consent, SessionID: "s", UserID: user, ClientID: "app", EndsAt: time.Now().Add(ends)}); err != nil {
			t.Fatal(err)
		}
	}
	of := func(user uuid.UUID) (ids string) {
		t.Helper()
		grants, err := s.Of(ctx, user.String())
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range grants {
			ids += g.ConsentID[len(run):]
		}
		return ids
	}

	record("a", user, time.Hour)
	record("b", user, -time.Minute)
	record("c", user, time.Hour)
	record("d", other, time.Hour)
	if got := of(user); got != "ac" {
		t.Errorf("the user's grants: %q, want those that have not run out", got)
	}
	record("b", user, time.Hour) // refreshed
	if got := of(user); got != "abc" {
		t.Errorf("after a refresh: %q", got)
	}
	for _, browser := range []string{"", "b-1", ""} {
		if err := s.Record(ctx, Grant{ConsentID: run + "a", SessionID: "s", BrowserID: browser, UserID: user, ClientID: "app", EndsAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if grants, err := s.Of(ctx, user.String()); err != nil || grants[0].BrowserID != "b-1" {
		t.Errorf("the browser, once known, is %v (%v)", grants, err)
	}
	if err := s.Forget(ctx, []string{run + "a"}); err != nil {
		t.Fatal(err)
	}
	record("c", user, -time.Minute)
	if _, err := s.PurgeEnded(); err != nil {
		t.Fatal(err)
	}
	var left int64
	db.Model(&Grant{}).Where("consent_id LIKE ?", run+"%").Count(&left)
	if got := of(user); got != "b" || left != 2 {
		t.Errorf("left %q and %d rows, want b and the other user's", got, left)
	}
	if grants, err := s.Of(ctx, "not-an-account"); err != nil || len(grants) != 0 {
		t.Errorf("a subject that is no account: %v %v", grants, err)
	}
	if err := s.Forget(ctx, nil); err != nil {
		t.Error(err)
	}
}
