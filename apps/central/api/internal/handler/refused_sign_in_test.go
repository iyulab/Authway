package handler

import (
	"testing"

	"github.com/gofiber/fiber/v2"

	"authway/apps/central/api/pkg/audit"
)

// A refused sign-in is recorded against the account it was made at, so the
// account's refused sign-ins can be asked for; who tried stays anonymous.
func TestRefusedSignIn_NamesTheAccountItWasMadeAgainst(t *testing.T) {
	u := buildTestUser(t, "correct-horse", false)
	app, _, log, _ := newReplayTestApp(t, "", u)

	if status, _ := doJSON(t, app, "/login-flows/c1/password", `{"email":"user@example.com","password":"wrong"}`); status != fiber.StatusUnauthorized {
		t.Fatalf("wrong password: status %d, want 401", status)
	}
	if status, _ := doJSON(t, app, "/login-flows/c2/password", `{"email":"nobody@example.com","password":"wrong"}`); status != fiber.StatusUnauthorized {
		t.Fatalf("unknown address: status %d, want 401", status)
	}

	refused := log.entriesOf(audit.ActionUserLoginFailed)
	if len(refused) != 2 {
		t.Fatalf("recorded %d refused sign-ins, want 2", len(refused))
	}
	for _, e := range refused {
		if e.ResourceType != "user" || e.ActorType != "anonymous" || e.ActorID != nil {
			t.Errorf("entry %+v: want resource type user, an anonymous actor and no actor id", e)
		}
	}
	if refused[0].ResourceID != u.ID.String() {
		t.Errorf("wrong password recorded against %q, want the account %s", refused[0].ResourceID, u.ID)
	}
	if refused[1].ResourceID != "" {
		t.Errorf("an address with no account recorded against %q, want none", refused[1].ResourceID)
	}
}
