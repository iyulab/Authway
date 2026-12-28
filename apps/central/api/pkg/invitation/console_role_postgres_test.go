package invitation

import (
	"fmt"
	"testing"
	"time"

	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/user"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// systemTenant makes a tenant the system tenant for the test, and gives the
// place back to the one that had it.
func systemTenant(t *testing.T, db *gorm.DB, ts *tenant.Service) *tenant.Tenant {
	t.Helper()
	var previous []uuid.UUID
	db.Raw(`SELECT id FROM tenants WHERE is_system AND deleted_at IS NULL`).Scan(&previous)
	tn := freshTenant(t, ts)
	mark := func(id uuid.UUID, on bool) {
		if err := db.Exec(`UPDATE tenants SET is_system = ? WHERE id = ?`, on, id).Error; err != nil {
			t.Fatalf("mark the system tenant: %v", err)
		}
	}
	for _, id := range previous {
		mark(id, false)
	}
	mark(tn.ID, true)
	t.Cleanup(func() {
		db.Exec(`UPDATE tenants SET is_system = false WHERE id = ?`, tn.ID)
		for _, id := range previous {
			db.Exec(`UPDATE tenants SET is_system = true WHERE id = ?`, id)
		}
	})
	return tn
}

func rolesOf(t *testing.T, db *gorm.DB, id uuid.UUID) []string {
	t.Helper()
	var roles []string
	if err := db.Raw(`SELECT role || COALESCE(' ' || tenant_id::text, '') FROM console_memberships WHERE user_id = ? ORDER BY 1`, id).Scan(&roles).Error; err != nil {
		t.Fatalf("read memberships: %v", err)
	}
	return roles
}

func address() string { return fmt.Sprintf("console-%s@example.com", uuid.New().String()[:8]) }

const password = "correct-horse-battery"

// An invitation carries a console role through every way of accepting it, and
// gives it only while it still may.
func TestConsoleInvitationGivesItsRole(t *testing.T) {
	db := setupPostgres(t)
	svc, ts, us, sender := newTestServiceWithSender(t, db)
	system := systemTenant(t, db, ts)
	administered := freshTenant(t, ts)

	invite := func(t *testing.T, by Inviter, role ConsoleRole) (*Invitation, string, string) {
		t.Helper()
		email := address()
		inv, err := svc.CreateForConsole(system.ID, by, &CreateInvitationRequest{Email: email}, role)
		if err != nil {
			t.Fatalf("invite: %v", err)
		}
		return inv, email, tokenFromLinkURL(t, sender.lastLinkURL)
	}
	accept := func(t *testing.T, token string) *user.User {
		t.Helper()
		u, err := svc.Accept(token, nil, "Somebody", password)
		if err != nil {
			t.Fatalf("accept: %v", err)
		}
		return u
	}
	want := func(t *testing.T, id uuid.UUID, roles ...string) {
		t.Helper()
		if got := rolesOf(t, db, id); fmt.Sprint(got) != fmt.Sprint(roles) {
			t.Errorf("memberships %v, want %v", got, roles)
		}
	}
	operator := func(t *testing.T) uuid.UUID {
		t.Helper()
		_, _, token := invite(t, Inviter{}, ConsoleRole{Role: "operator"})
		return accept(t, token).ID
	}

	t.Run("operator, by the admin key, on the record", func(t *testing.T) {
		id := operator(t)
		want(t, id, "operator")
		var recorded int64
		db.Raw(`SELECT count(*) FROM audit_logs WHERE action = 'console.membership_set' AND details->>'user_id' = ?`, id.String()).Scan(&recorded)
		if recorded != 1 {
			t.Errorf("%d audit entries for the new operator, want 1", recorded)
		}
	})

	t.Run("owner of one tenant", func(t *testing.T) {
		_, _, token := invite(t, Inviter{}, ConsoleRole{Role: "owner", TenantID: &administered.ID})
		want(t, accept(t, token).ID, "owner "+administered.ID.String())
	})

	t.Run("an account made by a mailed link or a provider", func(t *testing.T) {
		_, email, _ := invite(t, Inviter{}, ConsoleRole{Role: "operator"})
		u, err := us.Create(system.ID, &user.CreateUserRequest{Email: email, Name: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Joined(system.ID, u.ID, email); err != nil {
			t.Fatal(err)
		}
		want(t, u.ID, "operator")
	})

	t.Run("accepted at a provider", func(t *testing.T) {
		inv, email, _ := invite(t, Inviter{}, ConsoleRole{Role: "operator"})
		u, err := us.Create(system.ID, &user.CreateUserRequest{Email: email, Name: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.AcceptInvitedUser(inv.ID, u.ID); err != nil {
			t.Fatal(err)
		}
		want(t, u.ID, "operator")
	})

	t.Run("not to an account with another address", func(t *testing.T) {
		_, _, token := invite(t, Inviter{}, ConsoleRole{Role: "operator"})
		u, err := us.Create(system.ID, &user.CreateUserRequest{Email: address(), Name: "x"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Accept(token, &u.ID, "", ""); err != nil {
			t.Fatal(err)
		}
		want(t, u.ID)
	})

	for name, undo := range map[string]string{
		"an operator who is one no more": `DELETE FROM console_memberships WHERE user_id = ?`,
		"a suspended operator":           `UPDATE users SET active = false WHERE id = ?`,
		"an operator who was deleted":    `DELETE FROM users WHERE id = ?`,
	} {
		t.Run("not when sent by "+name, func(t *testing.T) {
			inviter := operator(t)
			_, _, token := invite(t, Inviter{UserID: &inviter, Console: true}, ConsoleRole{Role: "operator"})
			if err := db.Exec(undo, inviter).Error; err != nil {
				t.Fatal(err)
			}
			want(t, accept(t, token).ID)
		})
	}

	t.Run("when sent by an operator who still is one", func(t *testing.T) {
		inviter := operator(t)
		_, _, token := invite(t, Inviter{UserID: &inviter, Console: true}, ConsoleRole{Role: "admin", TenantID: &administered.ID})
		want(t, accept(t, token).ID, "admin "+administered.ID.String())
	})

	t.Run("not when its tenant is the system tenant no more", func(t *testing.T) {
		_, _, token := invite(t, Inviter{}, ConsoleRole{Role: "operator"})
		db.Exec(`UPDATE tenants SET is_system = false WHERE id = ?`, system.ID)
		defer db.Exec(`UPDATE tenants SET is_system = true WHERE id = ?`, system.ID)
		want(t, accept(t, token).ID)
	})

	t.Run("sending it again replaces the open one", func(t *testing.T) {
		first, email, token := invite(t, Inviter{}, ConsoleRole{Role: "operator"})
		if _, err := svc.CreateForConsole(system.ID, Inviter{}, &CreateInvitationRequest{Email: email}, ConsoleRole{Role: "admin", TenantID: &administered.ID}); err != nil {
			t.Fatalf("send again: %v", err)
		}
		if got, _ := svc.GetByID(first.ID); got == nil || got.Status != StatusRevoked {
			t.Errorf("the first invitation is still open")
		}
		if _, err := svc.Accept(token, nil, "x", password); err == nil {
			t.Error("the replaced link still works")
		}
		want(t, accept(t, tokenFromLinkURL(t, sender.lastLinkURL)).ID, "admin "+administered.ID.String())
	})

	t.Run("an ordinary invitation gives none", func(t *testing.T) {
		if _, err := svc.Create(system.ID, Inviter{}, &CreateInvitationRequest{Email: address()}); err != nil {
			t.Fatal(err)
		}
		want(t, accept(t, tokenFromLinkURL(t, sender.lastLinkURL)).ID)
	})
}

// Revoking or resending decides on the row as it is, not as it was read: one
// accepted meanwhile stays accepted, and its token is not made anew.
func TestChangePendingLeavesAnAcceptedInvitation(t *testing.T) {
	db := setupPostgres(t)
	svc, ts, _, sender := newTestServiceWithSender(t, db)
	inv, err := svc.Create(freshTenant(t, ts).ID, Inviter{}, &CreateInvitationRequest{Email: address()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Accept(tokenFromLinkURL(t, sender.lastLinkURL), nil, "x", password); err != nil {
		t.Fatal(err)
	}
	if err := svc.(*service).changePending(inv.ID, map[string]any{"status": StatusRevoked, "expires_at": time.Now()}); err != ErrNotPending {
		t.Errorf("changed an accepted invitation: %v", err)
	}
	if got, _ := svc.GetByID(inv.ID); got.Status != StatusAccepted {
		t.Errorf("status %s, want accepted", got.Status)
	}
}
