package handler

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/internal/middleware"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"
)

// An administrator ends the sessions of an account of their tenants, and is
// told when they could not be ended.
func TestEndingTheSessionsOfAnAccount(t *testing.T) {
	u := &user.User{ID: uuid.New(), TenantID: uuid.New(), Email: "pat@example.com", Active: true}
	reaching := func(tenant uuid.UUID) tenantscope.Scope {
		return tenantscope.Only(map[uuid.UUID]tenantscope.Role{tenant: tenantscope.RoleAdmin})
	}
	for name, tc := range map[string]struct {
		id     string
		scope  tenantscope.Scope
		err    error
		status int
		ended  int
	}{
		"ended":                        {u.ID.String(), reaching(u.TenantID), nil, fiber.StatusNoContent, 1},
		"an application was not told":  {u.ID.String(), reaching(u.TenantID), fmt.Errorf("%w: refused", hydra.ErrApplicationsNotNotified), fiber.StatusNoContent, 1},
		"the server cannot be reached": {u.ID.String(), reaching(u.TenantID), errors.New("unreachable"), fiber.StatusBadGateway, 1},
		"an account of another tenant": {u.ID.String(), reaching(uuid.New()), nil, fiber.StatusNotFound, 0},
		"no such account":              {uuid.NewString(), reaching(u.TenantID), nil, fiber.StatusNotFound, 0},
		"an id that is not one":        {"pat", reaching(u.TenantID), nil, fiber.StatusNotFound, 0},
	} {
		t.Run(name, func(t *testing.T) {
			sessions := &endedSessions{err: tc.err}
			h := &AccountSessionsHandler{Users: newFakeUserService(u), Sessions: sessions, Logger: zap.NewNop()}
			app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler})
			app.Use(func(c *fiber.Ctx) error { tenantscope.SetScope(c, tc.scope); return c.Next() })
			app.Delete("/users/:id/sessions", h.End)
			res, err := app.Test(httptest.NewRequest("DELETE", "/users/"+tc.id+"/sessions", nil), -1)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tc.status || len(sessions.ended) != tc.ended {
				t.Errorf("answered %d and ended the sessions of %v, want %d and %d", res.StatusCode, sessions.ended, tc.status, tc.ended)
			}
			if tc.ended == 1 && sessions.ended[0] != u.ID.String() {
				t.Errorf("ended the sessions of %s", sessions.ended[0])
			}
		})
	}
}
