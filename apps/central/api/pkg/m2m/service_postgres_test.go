package m2m

import (
	"context"
	"errors"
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
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres m2m tests")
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

func newTenant(t *testing.T, db *gorm.DB) uuid.UUID {
	t.Helper()
	suffix := uuid.New().String()[:8]
	tn, err := tenant.NewService(db).CreateTenant(tenant.CreateTenantRequest{Name: "m2m-test-" + suffix, Slug: "m2m-test-" + suffix})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() { db.Exec("DELETE FROM tenants WHERE id = ?", tn.ID) })
	return tn.ID
}

func intp(n int) *int { return &n }

func TestReplaceThenGet(t *testing.T) {
	db := setupPostgres(t)
	svc := NewService(db)
	ctx := context.Background()
	tenantID := newTenant(t, db)

	empty, err := svc.Get(ctx, tenantID)
	if err != nil {
		t.Fatalf("Get on a tenant that registered nothing: %v", err)
	}
	if empty.Resources == nil || len(empty.Resources) != 0 || empty.MaxClients != nil || empty.MaxLifetimeSeconds != nil {
		t.Fatalf("a tenant that registered nothing allows nothing and has no limits of its own, got %+v", empty)
	}

	doc := Document{
		Resources: []ResourceView{
			{Audience: "https://api.example.test/law", Scopes: []string{"law.read", "law.write"}},
			{Audience: "https://api.example.test/models", Scopes: []string{}},
		},
		MaxClients:         intp(500),
		MaxLifetimeSeconds: intp(86400),
	}
	got, err := svc.Replace(ctx, tenantID, doc)
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if len(got.Resources) != 2 || got.Resources[0].Audience != "https://api.example.test/law" || len(got.Resources[0].Scopes) != 2 {
		t.Fatalf("what was registered comes back ordered by audience, got %+v", got.Resources)
	}
	if got.Resources[1].Scopes == nil || len(got.Resources[1].Scopes) != 0 {
		t.Fatalf("an API with no scopes shows an empty list, got %#v", got.Resources[1].Scopes)
	}
	if got.MaxClients == nil || *got.MaxClients != 500 || got.MaxLifetimeSeconds == nil || *got.MaxLifetimeSeconds != 86400 {
		t.Fatalf("limits not kept: %+v", got)
	}

	again, err := svc.Get(ctx, tenantID)
	if err != nil || len(again.Resources) != 2 || *again.MaxClients != 500 {
		t.Fatalf("Get after Replace: %+v, %v", again, err)
	}
}

func TestReplaceIsTheWholeDocument(t *testing.T) {
	db := setupPostgres(t)
	svc := NewService(db)
	ctx := context.Background()
	tenantID := newTenant(t, db)

	if _, err := svc.Replace(ctx, tenantID, Document{
		Resources:  []ResourceView{{Audience: "a", Scopes: []string{"x"}}, {Audience: "b", Scopes: []string{"y"}}},
		MaxClients: intp(10),
	}); err != nil {
		t.Fatalf("first Replace: %v", err)
	}
	got, err := svc.Replace(ctx, tenantID, Document{Resources: []ResourceView{{Audience: "b", Scopes: []string{"z"}}}})
	if err != nil {
		t.Fatalf("second Replace: %v", err)
	}
	if len(got.Resources) != 1 || got.Resources[0].Audience != "b" || got.Resources[0].Scopes[0] != "z" {
		t.Fatalf("an API left out stops being allowed and one kept takes its new scopes, got %+v", got.Resources)
	}
	if got.MaxClients != nil {
		t.Fatalf("a limit left null goes back to the default, got %d", *got.MaxClients)
	}
	var rows int64
	db.Model(&Policy{}).Where("tenant_id = ?", tenantID).Count(&rows)
	if rows != 0 {
		t.Fatalf("a tenant with no limits keeps no policy row, got %d", rows)
	}
}

func TestReplaceRefusesAndChangesNothing(t *testing.T) {
	db := setupPostgres(t)
	svc := NewService(db)
	ctx := context.Background()
	tenantID := newTenant(t, db)
	if _, err := svc.Replace(ctx, tenantID, Document{Resources: []ResourceView{{Audience: "keep", Scopes: []string{"s"}}}}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	bad := []struct {
		name string
		doc  Document
	}{
		{"audience with a space", Document{Resources: []ResourceView{{Audience: "a b"}}}},
		{"empty audience", Document{Resources: []ResourceView{{Audience: ""}}}},
		{"audience twice", Document{Resources: []ResourceView{{Audience: "a"}, {Audience: "a"}}}},
		{"scope with a space", Document{Resources: []ResourceView{{Audience: "a", Scopes: []string{"x y"}}}}},
		{"scope with a quote", Document{Resources: []ResourceView{{Audience: "a", Scopes: []string{`x"y`}}}}},
		{"scope twice", Document{Resources: []ResourceView{{Audience: "a", Scopes: []string{"x", "x"}}}}},
		{"max_clients zero", Document{MaxClients: intp(0)}},
		{"max_clients above the ceiling", Document{MaxClients: intp(maxClientsCeiling + 1)}},
		{"lifetime below a minute", Document{MaxLifetimeSeconds: intp(59)}},
		{"too many APIs", Document{Resources: manyResources(maxResources + 1)}},
		{"too many scopes", Document{Resources: []ResourceView{{Audience: "a", Scopes: manyScopes(maxScopesPerResource + 1)}}}},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Replace(ctx, tenantID, tc.doc)
			var invalid *InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("want an *InvalidError, got %v", err)
			}
			kept, err := svc.Get(ctx, tenantID)
			if err != nil || len(kept.Resources) != 1 || kept.Resources[0].Audience != "keep" {
				t.Fatalf("a refused document changes nothing, got %+v, %v", kept, err)
			}
		})
	}
}

func TestOneTenantsDocumentIsNotAnothers(t *testing.T) {
	db := setupPostgres(t)
	svc := NewService(db)
	ctx := context.Background()
	one, other := newTenant(t, db), newTenant(t, db)
	// The same audience may be registered by two tenants: the token's tenant_id tells them apart.
	if _, err := svc.Replace(ctx, one, Document{Resources: []ResourceView{{Audience: "shared", Scopes: []string{"a"}}}}); err != nil {
		t.Fatalf("one: %v", err)
	}
	if _, err := svc.Replace(ctx, other, Document{Resources: []ResourceView{{Audience: "shared", Scopes: []string{"b"}}}}); err != nil {
		t.Fatalf("other: %v", err)
	}
	got, _ := svc.Get(ctx, one)
	if len(got.Resources) != 1 || got.Resources[0].Scopes[0] != "a" {
		t.Fatalf("another tenant's registration must not show or change this one's, got %+v", got.Resources)
	}
}

func manyResources(n int) []ResourceView {
	out := make([]ResourceView, n)
	for i := range out {
		out[i] = ResourceView{Audience: "api-" + strings.Repeat("x", i%5) + uuid.New().String()}
	}
	return out
}

func manyScopes(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "scope-" + uuid.New().String()
	}
	return out
}

func TestScopeToken(t *testing.T) {
	for value, want := range map[string]bool{
		"read": true, "law.read": true, "urn:x:y": true, "a/b": true, "x~y": true,
		"": false, "a b": false, `a"b`: false, `a\b`: false, "tab\tx": false, "é": false,
		strings.Repeat("a", maxScopeLength):   true,
		strings.Repeat("a", maxScopeLength+1): false,
	} {
		if got := isScopeToken(value); got != want {
			t.Errorf("isScopeToken(%q) = %v, want %v", value, got, want)
		}
	}
}
