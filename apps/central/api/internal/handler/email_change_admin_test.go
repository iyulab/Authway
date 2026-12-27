package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/middleware"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"
)

// The address of an account is only its tenant's administrators' to see and
// change. The handler has no store here: a refusal must come before it.
func TestAnAccountsAddress_IsNotAnotherTenantsBusiness(t *testing.T) {
	u := &user.User{ID: uuid.New(), TenantID: uuid.New(), Email: "pat@example.com", Active: true, EmailVerified: true}
	h := &EmailChangeHandler{Users: newFakeUserService(u), Logger: zap.NewNop()}
	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler})
	app.Use(func(c *fiber.Ctx) error {
		tenantscope.SetScope(c, tenantscope.Only(map[uuid.UUID]tenantscope.Role{uuid.New(): tenantscope.RoleAdmin}))
		return c.Next()
	})
	app.Get("/users/:id/email-change", h.GetForAccount)
	app.Post("/users/:id/email-change", h.StartForAccount)
	app.Delete("/users/:id/email-change", h.WithdrawForAccount)
	app.Delete("/users/:id/held-addresses/:held", h.ReleaseForAccount)

	for _, call := range []string{"GET /email-change", "POST /email-change", "DELETE /email-change", "DELETE /held-addresses/" + uuid.NewString()} {
		method, path, _ := strings.Cut(call, " ")
		req := httptest.NewRequest(method, "/users/"+u.ID.String()+path, strings.NewReader(`{"email":"new@example.com"}`))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != fiber.StatusNotFound {
			t.Errorf("%s: status %d, want 404", call, res.StatusCode)
		}
	}
}
