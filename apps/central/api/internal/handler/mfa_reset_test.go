package handler

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/middleware"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"
)

// An administrator turns off the second factor of a person who lost it. The
// sessions end first, and only an administrator of the account's tenant finds it.
func TestResettingTheSecondFactor(t *testing.T) {
	reset := func(enabled bool, sessions *fakeSessions, scope ...tenantscope.Scope) (int, *fakeMFAService, *user.User) {
		u := &user.User{ID: uuid.New(), TenantID: uuid.New(), Email: "pat@example.com", Active: true, TOTPEnabled: enabled}
		factors := &fakeMFAService{enabled: enabled}
		h := NewMFAHandler(factors, newFakeUserService(u), zap.NewNop(), nil, sessions)
		app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler})
		for _, sc := range scope {
			app.Use(func(c *fiber.Ctx) error { tenantscope.SetScope(c, sc); return c.Next() })
		}
		app.Delete("/users/:id/mfa", h.ResetForAccount)
		res, err := app.Test(httptest.NewRequest("DELETE", "/users/"+u.ID.String()+"/mfa", nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, factors, u
	}

	sessions := &fakeSessions{}
	status, factors, u := reset(true, sessions)
	if status != fiber.StatusNoContent || factors.resets != 1 {
		t.Fatalf("status %d, resets %d, want 204 and one", status, factors.resets)
	}
	if len(sessions.calls) != 1 || sessions.calls[0] != [2]string{u.ID.String(), ""} {
		t.Errorf("asked to end %v, want every session of the account", sessions.calls)
	}

	if status, factors, _ := reset(true, &fakeSessions{err: errors.New("unreachable")}); status != fiber.StatusBadGateway || factors.resets != 0 {
		t.Errorf("sessions not ended: status %d, resets %d, want 502 and the factor kept", status, factors.resets)
	}

	sessions = &fakeSessions{}
	if status, factors, _ := reset(false, sessions); status != fiber.StatusConflict || factors.resets != 0 || len(sessions.calls) != 0 {
		t.Errorf("no second factor: status %d, resets %d, sessions ended %v, want 409 and nothing done", status, factors.resets, sessions.calls)
	}

	sessions = &fakeSessions{}
	elsewhere := tenantscope.Only(map[uuid.UUID]tenantscope.Role{uuid.New(): tenantscope.RoleAdmin})
	if status, factors, _ := reset(true, sessions, elsewhere); status != fiber.StatusNotFound || factors.resets != 0 || len(sessions.calls) != 0 {
		t.Errorf("an administrator of another tenant: status %d, resets %d, sessions ended %v, want 404 and nothing done", status, factors.resets, sessions.calls)
	}
}
