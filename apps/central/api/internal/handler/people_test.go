package handler

import (
	"testing"
	"time"

	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// Who the people page's calls let through: an active people manager with the
// account screen's token, and then in their own tenant only.
func TestPeople_WhoMayCall(t *testing.T) {
	tenantID, elsewhere := uuid.New(), uuid.New()
	account := &client.Client{ClientID: "account-app", TenantID: tenantID, System: true, SystemKind: client.SystemKindAccount, Active: true}
	foreign := &client.Client{ClientID: "foreign-account-app", TenantID: elsewhere, System: true, SystemKind: client.SystemKindAccount, Active: true}
	console := &client.Client{ClientID: "console-app", TenantID: tenantID, System: true, SystemKind: client.SystemKindConsole, Active: true}
	app := &client.Client{ClientID: "app", TenantID: tenantID, Active: true}

	for name, tc := range map[string]struct {
		clientID          string
		manager, inactive bool
		status            int
		code              string
	}{
		"a manager on the page":            {clientID: "account-app", manager: true, status: fiber.StatusOK},
		"anyone else on the page":          {clientID: "account-app", status: fiber.StatusForbidden, code: "people_manager_required"},
		"a manager's token in an app":      {clientID: "app", manager: true, status: fiber.StatusForbidden, code: "account_application_required"},
		"a manager's token in the console": {clientID: "console-app", manager: true, status: fiber.StatusForbidden, code: "account_application_required"},
		"no client named":                  {manager: true, status: fiber.StatusForbidden, code: "account_application_required"},
		"a suspended manager":              {clientID: "account-app", manager: true, inactive: true, status: fiber.StatusUnauthorized, code: "unauthorized"},
		"another tenant's account screen":  {clientID: "foreign-account-app", manager: true, status: fiber.StatusUnauthorized, code: "unauthorized"},
	} {
		t.Run(name, func(t *testing.T) {
			u := &user.User{ID: uuid.New(), TenantID: tenantID, Email: "mina@example.com", Active: !tc.inactive, PeopleManager: tc.manager}
			h := &PeopleHandler{users: newFakeUserService(u), clients: newFakeClientService(account, foreign, console, app), manages: func(u *user.User) (bool, error) { return u.PeopleManager, nil }, logger: zap.NewNop()}
			server := fiber.New()
			server.Get("/", func(c *fiber.Ctx) error {
				c.Locals("user_id", u.ID)
				c.Locals("client_id", tc.clientID)
				return c.Next()
			}, h.manager, func(c *fiber.Ctx) error {
				scope, ok := tenantscope.ScopeOf(c)
				if !ok || scope.IsPlatform() {
					t.Error("the call is not held to a tenant")
				}
				if _, in := scope.Role(tenantID); !in {
					t.Error("the call does not reach the manager's own tenant")
				}
				if _, in := scope.Role(elsewhere); in {
					t.Error("the call reaches another tenant")
				}
				if c.Locals("actor_id") != u.ID {
					t.Error("the call is not recorded as the manager's")
				}
				return c.JSON(fiber.Map{})
			})
			status, body := callPasskeys(t, server, fiber.MethodGet, "/", nil)
			if code, _ := body["code"].(string); status != tc.status || code != tc.code {
				t.Errorf("answered %d %q, want %d %q", status, code, tc.status, tc.code)
			}
		})
	}
}

// Deleting a person, changing who manages people and putting someone in a group
// need a recent sign-in, and are refused before anything is read or changed.
func TestPeople_TheGraveActsNeedARecentSignIn(t *testing.T) {
	me := &user.User{ID: uuid.New(), TenantID: uuid.New(), Active: true, PeopleManager: true}
	h := &PeopleHandler{logger: zap.NewNop()}
	server := fiber.New()
	server.Use(func(c *fiber.Ctx) error {
		c.Locals(managerLocal, me)
		c.Locals("auth_time", time.Now().Add(-recentAuthentication-time.Minute))
		return c.Next()
	})
	server.Put("/:id", h.Update)
	server.Delete("/:id", h.Delete)
	server.Put("/:id/groups/:group", h.addToGroup)

	for method, body := range map[string]any{fiber.MethodPut: fiber.Map{"people_manager": true}, fiber.MethodDelete: nil} {
		status, answer := callPasskeys(t, server, method, "/"+uuid.NewString(), body)
		if status != fiber.StatusUnauthorized || answer["code"] != "insufficient_user_authentication" {
			t.Errorf("%s answered %d %v", method, status, answer)
		}
	}
	if status, answer := callPasskeys(t, server, fiber.MethodPut, "/"+uuid.NewString()+"/groups/"+uuid.NewString(), nil); status != fiber.StatusUnauthorized || answer["code"] != "insufficient_user_authentication" {
		t.Errorf("a group answered %d %v", status, answer)
	}
	for _, body := range []any{fiber.Map{}, fiber.Map{"active": true, "people_manager": true}} {
		if status, _ := callPasskeys(t, server, fiber.MethodPut, "/"+uuid.NewString(), body); status != fiber.StatusBadRequest {
			t.Errorf("%v answered %d, want 400", body, status)
		}
	}
}
