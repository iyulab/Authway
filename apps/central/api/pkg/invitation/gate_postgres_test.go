package invitation

import (
	"testing"

	"authway/apps/central/api/pkg/tenant"
	"github.com/google/uuid"
)

// TestAdmits_InviteOnlyTenant guards the default: a tenant with no
// signup_mode set (every tenant created before this field existed, and every
// tenant created without explicitly opting into open signup) behaves exactly
// like an invitation check alone always did.
func TestAdmits_InviteOnlyTenant(t *testing.T) {
	db := setupPostgres(t)
	ts := tenant.NewService(db)
	tn := freshTenant(t, ts)
	gate := NewGate(db)

	admission, err := gate.Admits(tn.ID, "uninvited@example.com")
	if err != nil {
		t.Fatalf("Admits: %v", err)
	}
	if admission != NotAdmitted {
		t.Fatal("expected an uninvited address to be denied on an invite-only tenant")
	}
}

// TestAdmits_OpenSignupTenant_BypassesInvitationCheck guards the actual
// point of the feature: an "open" tenant must admit an address that holds no
// invitation at all.
func TestAdmits_OpenSignupTenant_BypassesInvitationCheck(t *testing.T) {
	db := setupPostgres(t)
	ts := tenant.NewService(db)
	suffix := uuid.New().String()[:8]
	tn, err := ts.CreateTenant(tenant.CreateTenantRequest{
		Name:     "open-signup-test-" + suffix,
		Slug:     "open-signup-test-" + suffix,
		Settings: tenant.TenantSettings{SignupMode: tenant.SignupModeOpen},
	})
	if err != nil {
		t.Fatalf("CreateTenant: %v", err)
	}
	gate := NewGate(db)

	admission, err := gate.Admits(tn.ID, "anyone@example.com")
	if err != nil {
		t.Fatalf("Admits: %v", err)
	}
	if admission != Admitted {
		t.Fatal("expected an uninvited address to be allowed on an open-signup tenant")
	}
}

// TestAdmits_OpenSignupTenant_ScopedPerTenant guards against the
// obvious way this could go wrong: one tenant opting into open signup must
// not relax the check for any other tenant.
func TestAdmits_OpenSignupTenant_ScopedPerTenant(t *testing.T) {
	db := setupPostgres(t)
	ts := tenant.NewService(db)
	suffix := uuid.New().String()[:8]
	openTenant, err := ts.CreateTenant(tenant.CreateTenantRequest{
		Name:     "open-scope-test-" + suffix,
		Slug:     "open-scope-test-" + suffix,
		Settings: tenant.TenantSettings{SignupMode: tenant.SignupModeOpen},
	})
	if err != nil {
		t.Fatalf("CreateTenant (open): %v", err)
	}
	closedTenant := freshTenant(t, ts)
	gate := NewGate(db)

	if allowed, err := gate.Admits(openTenant.ID, "anyone@example.com"); err != nil || allowed != Admitted {
		t.Fatalf("Admits (open tenant) = %v, %v; want Admitted, nil", allowed, err)
	}
	if allowed, err := gate.Admits(closedTenant.ID, "anyone@example.com"); err != nil || allowed != NotAdmitted {
		t.Fatalf("Admits (closed tenant) = %v, %v; want NotAdmitted, nil", allowed, err)
	}
}
