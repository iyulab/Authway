package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"authway/apps/central/api/internal/hydra"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"
)

// Only a token the authorization server says is not active is refused as one;
// when the server cannot be asked, the caller is told to try again.
func TestJWTAuthTellsAnOutageFromABadToken(t *testing.T) {
	for _, tc := range []struct {
		name          string
		engine        http.HandlerFunc
		status        int
		wantChallenge bool
	}{
		{"inactive", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"active":false}`)) }, fiber.StatusUnauthorized, true},
		{"5xx", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, fiber.StatusServiceUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.engine)
			defer srv.Close()
			app := fiber.New()
			app.Get("/", JWTAuth(zap.NewNop(), hydra.NewClient(srv.URL)), func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("Authorization", "Bearer some-token")
			res, err := app.Test(req, -1)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if res.StatusCode != tc.status {
				t.Errorf("status = %d, want %d", res.StatusCode, tc.status)
			}
			if got := res.Header.Get(fiber.HeaderWWWAuthenticate) != ""; got != tc.wantChallenge {
				t.Errorf("WWW-Authenticate present = %v, want %v", got, tc.wantChallenge)
			}
		})
	}
}
