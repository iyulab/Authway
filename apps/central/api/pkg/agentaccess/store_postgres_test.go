package agentaccess

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/serviceclient"
	"go.uber.org/zap"
)

// Nothing is decided or collected after its end, and an approval gives the
// agent its own ten minutes to collect.
func TestStore_RequestsEnd(t *testing.T) {
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping against a live Postgres")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(db, zap.NewNop()); err != nil {
		t.Fatal(err)
	}
	var tenant struct{ ID string }
	if err := db.Raw("SELECT id FROM tenants LIMIT 1").Scan(&tenant).Error; err != nil || tenant.ID == "" {
		t.Fatalf("a tenant to approve for: %v", err)
	}
	ctx := t.Context()
	at := time.Now()
	s := &Store{db: db, now: func() time.Time { return at }}
	permissions := []string{serviceclient.AgentAccounts}

	late, lateSecret, err := s.Ask(ctx, "late", permissions, 30)
	if err != nil {
		t.Fatal(err)
	}
	taken, secret, err := s.Ask(ctx, "taken", permissions, 30)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Delete(&Request{}, "id IN ?", []any{late.ID, taken.ID}) })
	if taken.SecretHash == secret {
		t.Fatal("the secret itself is kept")
	}

	at = at.Add(Lifetime - time.Minute)
	if _, err := s.Approve(ctx, taken.ID, uuid.MustParse(tenant.ID), permissions, 30, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	at = at.Add(2 * time.Minute)
	if _, err := s.Approve(ctx, late.ID, uuid.MustParse(tenant.ID), permissions, 30, "owner@example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("approving a request past its end: %v", err)
	}
	if _, _, err := s.Collect(ctx, lateSecret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("collecting a request past its end: %v", err)
	}
	if _, mine, err := s.Collect(ctx, secret); err != nil || !mine {
		t.Fatalf("collecting an approved request: %v, %v", mine, err)
	}
	if err := s.PutBack(ctx, taken.ID); err != nil {
		t.Fatal(err)
	}
	if _, mine, err := s.Collect(ctx, secret); err != nil || !mine {
		t.Fatalf("collecting one put back: %v, %v", mine, err)
	}
	at = at.Add(Lifetime)
	if _, _, err := s.Collect(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a collected request past its end: %v", err)
	}
}
