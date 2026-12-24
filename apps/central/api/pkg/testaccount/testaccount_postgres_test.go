package testaccount

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/tenant"
)

func anyone(string) bool { return true }

func setup(t *testing.T) (*gorm.DB, uuid.UUID) {
	t.Helper()
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres test account tests")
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
	slug := "testaccount-" + uuid.NewString()[:8]
	tn, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: slug, Slug: slug})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() {
		db.Exec(`DELETE FROM users WHERE tenant_id = ?`, tn.ID)
		db.Exec(`DELETE FROM tenants WHERE id = ?`, tn.ID)
	})
	return db, tn.ID
}

// A description that is refused at its last part leaves nothing of the parts
// before it: no account, no group.
func TestPut_IsAllOrNothing(t *testing.T) {
	db, tn := setup(t)
	s := NewStore(db)
	ctx := context.Background()

	var reserved *claims.ReservedClaimError
	_, _, err := s.Put(ctx, tn, "viewer", Description{Name: "Vera", Groups: []string{"Readers"}, Claims: claims.ClaimMap{"sub": "x"}}, anyone)
	if !errors.As(err, &reserved) {
		t.Fatalf("a claim the issuer sets: %v, want ReservedClaimError", err)
	}
	if got, err := s.List(ctx, tn); err != nil || len(got) != 0 {
		t.Errorf("accounts after a refusal: %v, %v", got, err)
	}
	if _, err := group.NewStore(db).Named(ctx, tn, "readers"); !errors.Is(err, group.ErrNotFound) {
		t.Errorf("group after a refusal: %v, want ErrNotFound", err)
	}
}

// What a Put changed is what is recorded: nothing the second time.
func TestPut_SaysWhatItChanged(t *testing.T) {
	db, tn := setup(t)
	s := NewStore(db)
	ctx := context.Background()
	d := Description{Name: "Vera", Groups: []string{"Readers", " readers "}}

	_, first, err := s.Put(ctx, tn, "viewer", d, anyone)
	if err != nil {
		t.Fatal(err)
	}
	if first.Created == nil || len(first.GroupsMade) != 1 || len(first.Joined) != 1 {
		t.Errorf("first: %+v, want one account, one group and one membership", first)
	}
	_, again, err := s.Put(ctx, tn, "viewer", d, anyone)
	if err != nil {
		t.Fatal(err)
	}
	if again.Created != nil || len(again.GroupsMade)+len(again.Joined)+len(again.Left) != 0 {
		t.Errorf("again: %+v, want no change", again)
	}
}

// A suspended test account is not offered; one of another tenant is not found.
func TestChoices_AreTheTenantsActiveOnes(t *testing.T) {
	db, tn := setup(t)
	s := NewStore(db)
	ctx := context.Background()
	put, _, err := s.Put(ctx, tn, "viewer", Description{Name: "Vera"}, anyone)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Choices(ctx, tn); len(got) != 1 || got[0].Email != "viewer@test-accounts.invalid" {
		t.Errorf("choices %+v, want the one account", got)
	}
	if _, err := s.UserOf(ctx, uuid.New(), "viewer"); !errors.Is(err, ErrNotFound) {
		t.Errorf("from another tenant: %v, want ErrNotFound", err)
	}
	db.Exec("UPDATE users SET active = false WHERE id = ?", put.UserID)
	if got, _ := s.Choices(ctx, tn); len(got) != 0 {
		t.Errorf("choices %+v, want none while it is suspended", got)
	}
}

// An application may take a verified address for the person who has it.
func TestClean_AnAddressSomebodyMayHave(t *testing.T) {
	company := func(email string) bool { return email == "vera@company.example" }
	for _, tc := range []struct {
		email              string
		accepted, verified bool
	}{
		{"", true, true},
		{"vera@somewhere.test", true, true},
		{"vera@company.example", true, false},
		{"vera@elsewhere.example", false, false},
		{"vera@test", false, false},
	} {
		d, err := clean("viewer", Description{Name: "Vera", Email: tc.email}, company)
		if (err == nil) != tc.accepted || (err == nil && *d.EmailVerified != tc.verified) {
			t.Errorf("%q: %v, verified %v; want accepted=%v, verified=%v", tc.email, err, d.EmailVerified != nil && *d.EmailVerified, tc.accepted, tc.verified)
		}
	}
	said := true
	if d, err := clean("viewer", Description{Name: "Vera", Email: "vera@company.example", EmailVerified: &said}, company); err != nil || !*d.EmailVerified {
		t.Errorf("said to be verified: %v, %v", *d.EmailVerified, err)
	}
}
