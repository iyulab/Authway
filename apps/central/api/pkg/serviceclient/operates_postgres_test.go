package serviceclient

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// What an agent operates ends with its access, and is taken up again by an
// administrator or another agent.
func TestOperatedPostgres(t *testing.T) {
	db := setupPostgres(t)
	tenantID, ctx := fixtureTenant(t, db), context.Background()
	o := NewOperated(db)
	account, person := uuid.New(), uuid.New()
	for id, kind := range map[uuid.UUID]string{account: "automation", person: "person"} {
		if err := db.Exec("INSERT INTO users (id, tenant_id, email, password_hash, account_kind, active) VALUES (?, ?, ?, '', ?, true)", id, tenantID, id.String()+"@example.test", kind).Error; err != nil {
			t.Fatal(err)
		}
	}
	agent := func(ends string) uuid.UUID {
		id := uuid.New()
		if err := db.Exec("INSERT INTO service_clients (id, tenant_id, hydra_client_id, name, granted_scopes, kind, expires_at) VALUES (?, ?, ?, 'a', '{}', 'agent', now() + CAST(? AS interval))", id, tenantID, id.String(), ends).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	live, over := agent("1 day"), agent("-1 second")
	check := func(what string, got bool, err error, want bool) {
		t.Helper()
		if err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", what, got, err, want)
		}
	}
	by := func(id, agent uuid.UUID) {
		t.Helper()
		if err := o.By(ctx, id, agent); err != nil {
			t.Fatal(err)
		}
	}

	is, err := o.AccountEnded(ctx, account)
	check("nobody's account ended", is, err, false)
	by(account, live)
	is, err = o.AccountEnded(ctx, account)
	check("a live agent's account ended", is, err, false)
	is, err = o.Another(ctx, account, live)
	check("another than the one", is, err, false)
	is, err = o.Another(ctx, account, uuid.Nil)
	check("another than an administrator", is, err, true)
	if err := db.Exec("UPDATE service_clients SET revoked_at = now() WHERE id = ?", live).Error; err != nil {
		t.Fatal(err)
	}
	is, err = o.AccountEnded(ctx, account)
	check("a revoked agent's account ended", is, err, true)
	by(account, uuid.Nil)
	is, err = o.AccountEnded(ctx, account)
	check("an administrator's account ended", is, err, false)
	by(account, over)
	is, err = o.AccountEnded(ctx, account)
	check("an expired agent's account ended", is, err, true)

	by(person, over)
	is, err = o.AccountEnded(ctx, person)
	check("a person's account ended", is, err, false)
	is, err = o.ClientEnded(ctx, over.String())
	check("an expired credential ended", is, err, true)
	is, err = o.ClientEnded(ctx, "no-such-client")
	check("no credential ended", is, err, false)
}
