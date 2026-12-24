package invitation

import (
	"testing"

	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/user"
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

// A person who came in without opening their invitation is not left on the list
// as invited, and nobody else's invitation is closed with it.
func TestJoined_AcceptsTheOpenInvitationOfThatPerson(t *testing.T) {
	db := setupPostgres(t)
	svc, ts, users, _ := newTestServiceWithSender(t, db)
	here, elsewhere := freshTenant(t, ts), freshTenant(t, ts)

	invite := func(tenantID uuid.UUID, email string) uuid.UUID {
		t.Helper()
		inv, err := svc.Create(tenantID, Inviter{}, &CreateInvitationRequest{Email: email})
		if err != nil {
			t.Fatalf("create invitation: %v", err)
		}
		return inv.ID
	}
	email := "joined-" + here.Slug + "@example.test"
	theirs := invite(here.ID, email)
	others := []uuid.UUID{invite(here.ID, "still-out-"+here.Slug+"@example.test"), invite(elsewhere.ID, email)}

	u, err := users.Create(here.ID, &user.CreateUserRequest{Email: email, Name: "Joined"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	for range 2 { // nothing open the second time is no error
		if err := svc.Joined(here.ID, u.ID, "JOINED-"+here.Slug+"@example.test"); err != nil {
			t.Fatalf("Joined: %v", err)
		}
	}

	got, err := svc.GetByID(theirs)
	if err != nil || got.Status != StatusAccepted || got.AcceptedAt == nil || got.AcceptedBy == nil || *got.AcceptedBy != u.ID {
		t.Fatalf("their invitation = %+v (%v), want accepted by them", got, err)
	}
	for _, id := range others {
		if got, err := svc.GetByID(id); err != nil || got.Status != StatusPending {
			t.Errorf("another invitation = %+v (%v), want pending", got, err)
		}
	}
}
