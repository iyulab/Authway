package user

import (
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// peopleOf is a tenant with a people manager, two other people and an account
// a program operates.
func peopleOf(t *testing.T, db *gorm.DB) (people *People, tenantID uuid.UUID, manager, other, third, program *User) {
	t.Helper()
	svc, ts := newTestService(t, db)
	people, tenantID = NewPeople(db), freshTenant(t, db, ts).ID
	t.Cleanup(func() {
		db.Exec(`DELETE FROM invitations WHERE tenant_id = ?`, tenantID)
		db.Exec(`DELETE FROM users WHERE tenant_id = ?`, tenantID)
	})
	accounts := make([]*User, 4)
	for i := range accounts {
		accounts[i] = newAccount(t, svc, tenantID, "correct-horse-9")
	}
	manager, other, third, program = accounts[0], accounts[1], accounts[2], accounts[3]
	if err := db.Exec(`UPDATE users SET account_kind = 'automation' WHERE id = ?`, program.ID).Error; err != nil {
		t.Fatal(err)
	}
	program.Kind = KindAutomation
	if err := people.Name(manager, true); err != nil {
		t.Fatal(err)
	}
	return
}

func TestPeople_TheLastManagerStays(t *testing.T) {
	db := setupPostgres(t)
	people, tenantID, manager, other, _, program := peopleOf(t, db)

	acts := map[string]func(uuid.UUID) error{
		"suspend": func(id uuid.UUID) error { _, err := people.SetActive(tenantID, id, false); return err },
		"unmark":  func(id uuid.UUID) error { _, err := people.SetManager(tenantID, id, false); return err },
		"delete":  func(id uuid.UUID) error { return people.Delete(tenantID, id) },
	}
	for name, act := range acts {
		if err := act(manager.ID); !errors.Is(err, ErrLastPeopleManager) {
			t.Errorf("%s the only manager = %v, want ErrLastPeopleManager", name, err)
		}
	}
	// A suspended manager does not count.
	if _, err := people.SetManager(tenantID, other.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := people.SetActive(tenantID, other.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := acts["delete"](manager.ID); !errors.Is(err, ErrLastPeopleManager) {
		t.Errorf("delete beside a suspended manager = %v, want ErrLastPeopleManager", err)
	}
	if _, err := people.SetActive(tenantID, other.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := acts["delete"](manager.ID); err != nil {
		t.Errorf("delete one of two managers = %v", err)
	}

	// Not people here: a program's account, and anyone of another tenant.
	if err := acts["delete"](program.ID); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("delete a program's account = %v, want ErrUserNotFound", err)
	}
	if _, err := people.SetActive(uuid.New(), other.ID, false); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("suspend from another tenant = %v, want ErrUserNotFound", err)
	}
	if err := people.Name(program, true); !errors.Is(err, ErrCannotManagePeople) {
		t.Errorf("name a program's account = %v, want ErrCannotManagePeople", err)
	}
	// An administrator can always name another, so is not held to it.
	if err := people.Name(other, false); err != nil {
		t.Errorf("an administrator unmarking the last manager = %v", err)
	}
}

// Two managers who each remove the other at the same time leave one.
func TestPeople_ManagersRacingLeaveOne(t *testing.T) {
	db := setupPostgres(t)
	people, tenantID, a, b, _, _ := peopleOf(t, db)
	for range 5 {
		for _, u := range []*User{a, b} {
			if err := people.Name(u, true); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, u := range []*User{a, b} {
			wg.Go(func() { _, errs[i] = people.SetManager(tenantID, u.ID, false) })
		}
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("removing both at once answered %v and %v, want one refused", errs[0], errs[1])
		}
	}
}

func TestPeople_List(t *testing.T) {
	db := setupPostgres(t)
	people, tenantID, manager, other, third, program := peopleOf(t, db)
	for id, name := range map[uuid.UUID]string{manager.ID: "Zoe", other.ID: "Bo 100%", third.ID: "Ann"} {
		db.Exec(`UPDATE users SET name = ? WHERE id = ?`, name, id)
	}
	if _, err := people.SetActive(tenantID, third.ID, false); err != nil {
		t.Fatal(err)
	}
	for status, address := range map[string]string{"pending": "invited@example.com", "revoked": "gone@example.com"} {
		err := db.Exec(`INSERT INTO invitations (id, tenant_id, email, token_hash, status, expires_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, now() + interval '7 days', now(), now())`, uuid.New(), tenantID, address, uuid.NewString(), status).Error
		if err != nil {
			t.Fatal(err)
		}
	}
	list := func(q PeopleQuery) []Person {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 50
		}
		page, _, err := people.List(tenantID, manager.ID, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}

	all := list(PeopleQuery{})
	if len(all) != 4 || all[0].ID != manager.ID || all[1].State != PersonInvited || all[2].ID != third.ID || all[3].ID != other.ID {
		t.Fatalf("listed %+v, want the asker, the invitation, then by name", all)
	}
	if !all[0].PeopleManager || !all[0].LastPeopleManager || all[2].State != PersonSuspended || all[1].ExpiresAt == nil {
		t.Errorf("listed %+v", all)
	}
	for _, p := range all {
		if p.ID == program.ID {
			t.Error("an account a program operates is listed")
		}
	}
	for _, name := range []string{"beta", "Alpha"} {
		id := uuid.New()
		if err := db.Exec(`INSERT INTO groups (id, tenant_id, name, description) VALUES (?, ?, ?, '')`, id, tenantID, name).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`INSERT INTO group_members (group_id, tenant_id, user_id) VALUES (?, ?, ?)`, id, tenantID, other.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	all = list(PeopleQuery{})
	if in := all[3].Groups; len(in) != 2 || in[0].Name != "Alpha" || in[1].Name != "beta" {
		t.Errorf("the groups of a person in two are %+v", in)
	}
	if all[0].Groups == nil || len(all[0].Groups) != 0 || len(all[1].Groups) != 0 {
		t.Errorf("a person in none and an invitation have %+v and %+v", all[0].Groups, all[1].Groups)
	}
	if got := list(PeopleQuery{Text: "0%"}); len(got) != 1 || got[0].ID != other.ID {
		t.Errorf("searching for a percent sign found %+v", got)
	}
	if got := list(PeopleQuery{State: PersonSuspended}); len(got) != 1 || got[0].ID != third.ID {
		t.Errorf("the suspended are %+v", got)
	}
	page, total, err := people.List(tenantID, manager.ID, PeopleQuery{Limit: 1, Offset: 3})
	if err != nil || total != 4 || len(page) != 1 || page[0].ID != other.ID {
		t.Errorf("the last page is %+v of %d (%v)", page, total, err)
	}
}

// Saving a whole account does not write the mark.
func TestPeople_AnUpdateOfTheAccountKeepsTheMark(t *testing.T) {
	db := setupPostgres(t)
	_, _, manager, _, _, _ := peopleOf(t, db)
	svc, _ := newTestService(t, db)
	name := "Renamed"
	if _, err := svc.Update(manager.ID, &UpdateUserRequest{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if after, err := svc.GetByID(manager.ID); err != nil || !after.PeopleManager {
		t.Errorf("err %v; the mark is gone", err)
	}
}

// A mark from before the tenant became the console's gives nothing there.
func TestPeople_NobodyManagesTheConsolesAccounts(t *testing.T) {
	db := setupPostgres(t)
	_, tenantID, manager, other, _, _ := peopleOf(t, db)
	tx := db.Begin()
	t.Cleanup(func() { tx.Rollback() })
	people := NewPeople(tx)
	for account, want := range map[*User]bool{manager: true, other: false} {
		if manages, err := people.Manages(account); err != nil || manages != want {
			t.Errorf("manages = %v, %v; want %v", manages, err, want)
		}
	}
	tx.Exec(`UPDATE tenants SET is_system = false WHERE is_system`)
	if err := tx.Exec(`UPDATE tenants SET is_system = true WHERE id = ?`, tenantID).Error; err != nil {
		t.Fatal(err)
	}
	if manages, err := people.Manages(manager); err != nil || manages {
		t.Errorf("in the console's tenant: manages = %v, %v", manages, err)
	}
}
