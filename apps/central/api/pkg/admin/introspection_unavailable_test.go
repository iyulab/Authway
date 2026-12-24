package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"authway/apps/central/api/internal/hydra"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// A token that could not be checked is not a refused token: the caller is told
// to try again (503), not to throw its credential away (401).
func TestATokenThatCouldNotBeCheckedIsNotRefused(t *testing.T) {
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(down.Close)
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	for name, url := range map[string]string{"answers 5xx": down.URL, "does not answer": gone.URL} {
		engine := hydra.NewClient(url)
		h := newTestHandler("api-key-xyz", &stubService{})
		h.UseConsoleAccounts(engine, fakeAccounts{system: uuid.New()})
		for leg, mw := range map[string]fiber.Handler{
			"console":         h.GetAdminConsoleAuth(),
			"service account": h.GetClientAuth(engine, &fakeServiceClientService{}, "admin.users:read"),
		} {
			t.Run(leg+"/"+name, func(t *testing.T) {
				req := httptest.NewRequest("GET", "/protected", nil)
				req.Header.Set("Authorization", "Bearer some-token")
				res, err := consoleApp(h, mw).Test(req, -1)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = res.Body.Close() }()
				var body struct {
					Code string `json:"code"`
				}
				if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if res.StatusCode != fiber.StatusServiceUnavailable || body.Code != "temporarily_unavailable" {
					t.Errorf("answered %d %q, want 503 temporarily_unavailable", res.StatusCode, body.Code)
				}
			})
		}
	}
}
