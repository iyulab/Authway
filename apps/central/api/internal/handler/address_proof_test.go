package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/internal/service/social"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/email"
	"authway/apps/central/api/pkg/user"
)

// proofMailer records what it is asked to send.
type proofMailer struct {
	email.EmailService
	sent []string
}

func (m *proofMailer) SendVerificationEmail(to, _, _, _ string) error {
	m.sent = append(m.sent, "verification to "+to)
	return nil
}

func (m *proofMailer) SendPasswordResetEmail(to, _, _, _ string) error {
	m.sent = append(m.sent, "password_reset to "+to)
	return nil
}

// loginEngine knows the login request "flow-1" and hands every rejection back
// to the application.
func loginEngine(t *testing.T) *hydra.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/requests/login/reject"):
			_, _ = w.Write([]byte(`{"redirect_to":"https://app.example.com/callback?error=access_denied"}`))
		case r.Method == http.MethodGet && r.URL.Query().Get("login_challenge") == "flow-1", r.Method == http.MethodGet && r.URL.Query().Get("challenge") == "flow-1":
			_, _ = w.Write([]byte(`{"challenge":"flow-1","client":{"client_id":"app"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return hydra.NewClient(srv.URL)
}

// A provider sign-in that leads to an account whose address nobody has proved
// stays open and asks for the proof; one that leads to a program's account, or
// is refused for another reason, goes back to the application as before.
func TestFailedSocialSignIn_AsksForTheAddressProofOnlyWhereItHelps(t *testing.T) {
	person := &user.User{ID: uuid.New(), TenantID: uuid.New(), Email: "person@example.com", Active: true}
	program := &user.User{ID: uuid.New(), TenantID: person.TenantID, Email: "program@example.com", Active: true, Kind: user.KindAutomation}
	for name, tc := range map[string]struct {
		refusal error
		asks    bool
	}{
		"unproved address":              {user.RefusedAt(person.ID, social.ErrAccountNotVerified), true},
		"unproved address of a program": {user.RefusedAt(program.ID, social.ErrAccountNotVerified), false},
		"linked to another account":     {user.RefusedAt(person.ID, social.ErrLinkedToAnother), false},
	} {
		t.Run(name, func(t *testing.T) {
			store := newTestRedisClient(t)
			h := NewSocialHandlerWithAllProviders(nil, nil, nil, nil, newFakeUserService(person, program), nil, loginEngine(t), zap.NewNop(), nil, NewOAuthStateStore(store), testFrontendURL, SignInPolicy{})
			app := fiber.New()
			app.Get("/", func(c *fiber.Ctx) error { return h.failSocialSignIn(c, "google", "", "flow-1", tc.refusal) })
			loc, err := url.Parse(get(t, app, "/", "").Header.Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			account, waiting, err := (addressProofs{store}).account(context.Background(), "flow-1")
			if err != nil {
				t.Fatal(err)
			}
			if !tc.asks {
				if loc.Host != "app.example.com" || waiting {
					t.Fatalf("went to %s (waiting %v), want the application and nothing kept", loc, waiting)
				}
				return
			}
			if loc.Scheme+"://"+loc.Host+loc.Path != testFrontendURL+"/confirm-address" || loc.Query().Get("flow") != "flow-1" || loc.Query().Get("provider") != "google" {
				t.Errorf("went to %s, want the screen that offers the proof", loc)
			}
			if !waiting || account != person.ID {
				t.Errorf("kept %v (%v), want the account the sign-in led to", account, waiting)
			}
			if strings.Contains(loc.String(), person.ID.String()) || strings.Contains(loc.String(), "person") {
				t.Errorf("%s names the account", loc)
			}
		})
	}
}

// The mail goes to the account the flow led to and to no other: a flow that
// waits for none sends nothing. An account with a password is mailed a reset,
// since whoever set the password had not proved the address.
func TestSendAddressProof(t *testing.T) {
	db, withPassword, users, repo := resetFixture(t)
	bare, err := users.Create(withPassword.TenantID, &user.CreateUserRequest{Email: "bare-" + uuid.NewString()[:8] + "@example.com", Name: "Bare"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM users WHERE id = ?`, bare.ID) })

	for name, tc := range map[string]struct {
		account  *user.User
		flow     string
		verified bool
		status   int
		answer   map[string]any
		mail     []string
	}{
		"no password":              {account: bare, flow: "flow-1", status: 200, answer: map[string]any{"next": "email_sent", "mail": "verification"}, mail: []string{"verification to " + bare.Email}},
		"a password":               {account: withPassword, flow: "flow-1", status: 200, answer: map[string]any{"next": "email_sent", "mail": "password_reset"}, mail: []string{"password_reset to " + withPassword.Email}},
		"a flow waiting for none":  {flow: "flow-1", status: 400},
		"an unknown flow":          {account: bare, flow: "flow-2", status: 400},
		"an address proved by now": {account: bare, flow: "flow-1", verified: true, status: 200, answer: map[string]any{"next": "form"}},
	} {
		t.Run(name, func(t *testing.T) {
			store, mailer := newTestRedisClient(t), &proofMailer{}
			if tc.account != nil {
				if err := (addressProofs{store}).await(context.Background(), "flow-1", tc.account.ID); err != nil {
					t.Fatal(err)
				}
				if err := db.Exec(`UPDATE users SET email_verified = ? WHERE id = ?`, tc.verified, tc.account.ID).Error; err != nil {
					t.Fatal(err)
				}
			}
			h := (&EmailHandler{emailRepo: repo, emailSvc: mailer, userSvc: users, hydraClient: loginEngine(t), logger: zap.NewNop(), frontendURL: testFrontendURL,
				clientSvc: newFakeClientService(&client.Client{ClientID: "app", TenantID: withPassword.TenantID})}).ProvesAddressesFor(store)
			app := fiber.New()
			app.Post("/login-flows/:flow/address-proof", h.SendAddressProof)
			res, err := app.Test(httptest.NewRequest("POST", "/login-flows/"+tc.flow+"/address-proof", nil), int(20*time.Second/time.Millisecond))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.status {
				t.Fatalf("status %d %s, want %d", res.StatusCode, raw, tc.status)
			}
			if strings.Join(mailer.sent, ",") != strings.Join(tc.mail, ",") {
				t.Errorf("sent %v, want %v", mailer.sent, tc.mail)
			}
			if tc.answer != nil {
				var got map[string]any
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				if len(got) != len(tc.answer) || got["next"] != tc.answer["next"] || got["mail"] != tc.answer["mail"] {
					t.Errorf("answered %s, want %v", raw, tc.answer)
				}
			}
		})
	}
}
