package logindomain

import (
	"errors"
	"net/http/httptest"
	"testing"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

type oneTenant struct{ tenant tenant.Tenant }

func (o oneTenant) GetTenantByID(uuid.UUID) (*tenant.Tenant, error) { return &o.tenant, nil }

// The system tenant's accounts include operators, so its login domains are the
// platform's to manage — a role held in that tenant is not enough.
func TestSystemTenantsLoginDomainsAreThePlatformsToManage(t *testing.T) {
	id := uuid.New()
	owner := tenantscope.Only(map[uuid.UUID]tenantscope.Role{id: tenantscope.RoleOwner})
	for _, tc := range []struct {
		name   string
		system bool
		scope  tenantscope.Scope
		want   int
	}{
		{"admin key, system tenant", true, tenantscope.All(), fiber.StatusOK},
		{"operator with support access, system tenant", true, tenantscope.Operator(map[uuid.UUID]tenantscope.Role{id: tenantscope.RoleOwner}), fiber.StatusOK},
		{"owner, system tenant", true, owner, fiber.StatusForbidden},
		{"owner, another tenant", false, owner, fiber.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHandler(nil, oneTenant{tenant.Tenant{ID: id, IsSystem: tc.system}}, nil, zap.NewNop())
			app := fiber.New()
			app.Get("/:id", func(c *fiber.Ctx) error {
				tenantscope.SetScope(c, tc.scope)
				if _, err := h.tenantOf(c); err != nil {
					var refused *apierror.Refusal
					if errors.As(err, &refused) {
						return apierror.Write(c, refused)
					}
					return err
				}
				return c.SendStatus(fiber.StatusOK)
			})
			res, err := app.Test(httptest.NewRequest("GET", "/"+id.String(), nil), -1)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tc.want {
				t.Errorf("status = %d, want %d", res.StatusCode, tc.want)
			}
		})
	}
}
