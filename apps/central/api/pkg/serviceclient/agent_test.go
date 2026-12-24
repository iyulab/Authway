package serviceclient

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func TestUsable(t *testing.T) {
	now := time.Now()
	past, ahead := now.Add(-time.Second), now.Add(time.Second)
	for name, tc := range map[string]struct {
		sc   ServiceClient
		want bool
	}{
		"no end":         {ServiceClient{}, true},
		"before its end": {ServiceClient{ExpiresAt: &ahead}, true},
		"past its end":   {ServiceClient{ExpiresAt: &past}, false},
		"revoked":        {ServiceClient{ExpiresAt: &ahead, RevokedAt: &past}, false},
	} {
		if got := tc.sc.Usable(now); got != tc.want {
			t.Errorf("%s: usable = %v", name, got)
		}
	}
}

// An agent's request for an account no program operates is answered as for one
// that does not exist; any other caller's passes.
func TestAgentsReachOnly(t *testing.T) {
	program, person := uuid.New(), uuid.New()
	for name, tc := range map[string]struct {
		agent bool
		id    string
		want  int
	}{
		"an agent at a program's account": {true, program.String(), 200},
		"an agent at a person's":          {true, person.String(), 404},
		"an agent at no id":               {true, "me", 404},
		"an administrator at a person's":  {false, person.String(), 200},
	} {
		app := fiber.New()
		app.Get("/users/:id", func(c *fiber.Ctx) error {
			if tc.agent {
				c.Locals(AgentLocal, []string{AgentAccounts})
			}
			return c.Next()
		}, AgentsReachOnly("id", func(id uuid.UUID) bool { return id == program }), func(c *fiber.Ctx) error { return c.SendStatus(200) })
		res, err := app.Test(httptest.NewRequest("GET", "/users/"+tc.id, nil))
		if err != nil || res.StatusCode != tc.want {
			t.Errorf("%s: %v %v, want %d", name, res.StatusCode, err, tc.want)
		}
	}
}
