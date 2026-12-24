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

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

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
		case strings.Contains(r.URL.Path, "/sessions"):
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			w.WriteHeader(http.StatusNoContent)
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

// link connects a provider account, as a person inside the account would.
func link(t *testing.T, db *gorm.DB, u *user.User) {
	t.Helper()
	if err := db.Exec(`INSERT INTO user_identities (id, tenant_id, user_id, provider, subject) VALUES (?, ?, ?, 'google', ?)`,
		uuid.New(), u.TenantID, u.ID, uuid.NewString()).Error; err != nil {
		t.Fatal(err)
	}
}

// A reset that is the first proof of the address leaves whoever used the
// account before no way back in; one for an address already proved takes
// nothing from its owner.
func TestResetPassword_FirstProofRemovesWhatWasAddedBefore(t *testing.T) {
	for name, proved := range map[string]bool{"first proof": false, "already proved": true} {
		t.Run(name, func(t *testing.T) {
			db, u, users, repo := resetFixture(t)
			link(t, db, u)
			clientID, app := "app-"+uuid.NewString()[:8], uuid.New()
			for _, s := range []struct {
				sql  string
				args []any
			}{
				{`UPDATE users SET email_verified = ?, totp_enabled = true, totp_secret = 'sealed' WHERE id = ?`, []any{proved, u.ID}},
				{`INSERT INTO clients (id, tenant_id, client_id, name) VALUES (?, ?, ?, 'App')`, []any{app, u.TenantID, clientID}},
				{`INSERT INTO sign_in_tickets (id, user_id, client_id, token_hash, expires_at, created_at) VALUES (?, ?, ?, ?, now() + interval '1 hour', now())`, []any{uuid.New(), u.ID, clientID, uuid.NewString()}},
				{`INSERT INTO delegation_grants (id, tenant_id, user_id, client_id, scopes, handle_hash, created_at) VALUES (?, ?, ?, ?, '{}', ?, now())`, []any{uuid.New(), u.TenantID, u.ID, app, uuid.NewString()}},
			} {
				if err := db.Exec(s.sql, s.args...).Error; err != nil {
					t.Fatalf("%s: %v", s.sql, err)
				}
			}
			reset, err := repo.CreatePasswordReset(u.ID, "")
			if err != nil {
				t.Fatal(err)
			}
			ways := user.NewAddressProofs(db)
			h := (&EmailHandler{emailRepo: repo, userSvc: users, hydraClient: loginEngine(t), validator: validator.New(), logger: zap.NewNop()}).ProvesAddressesFor(newTestRedisClient(t), ways)
			req := httptest.NewRequest("POST", "/api/v1/email/reset-password", strings.NewReader(`{"token":"`+reset.Token+`","new_password":"a new password 22"}`))
			req.Header.Set("Content-Type", "application/json")
			res, err := emailApp(h).Test(req, -1)
			if err != nil {
				t.Fatal(err)
			}
			if raw, _ := io.ReadAll(res.Body); res.StatusCode != 200 {
				t.Fatalf("status %d %s", res.StatusCode, raw)
			}
			after, err := users.GetByID(u.ID)
			if err != nil {
				t.Fatal(err)
			}
			kept, err := ways.InUse(u.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !after.EmailVerified || kept != proved || after.TOTPEnabled != proved {
				t.Errorf("verified %v, provider account kept %v, second factor %v; want verified and the rest %v", after.EmailVerified, kept, after.TOTPEnabled, proved)
			}
			for _, left := range []string{`SELECT count(*) FROM sign_in_tickets WHERE user_id = ?`, `SELECT count(*) FROM delegation_grants WHERE user_id = ? AND revoked_at IS NULL`} {
				var n int64
				if err := db.Raw(left, u.ID).Scan(&n).Error; err != nil {
					t.Fatal(err)
				}
				if (n > 0) != proved {
					t.Errorf("%s: %d left, want any: %v", left, n, proved)
				}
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

	inUse, err := users.Create(withPassword.TenantID, &user.CreateUserRequest{Email: "used-" + uuid.NewString()[:8] + "@example.com", Name: "Used"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM users WHERE id = ?`, inUse.ID) })
	link(t, db, inUse)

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
		"someone signs in already": {account: inUse, flow: "flow-1", status: 409},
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
				clientSvc: newFakeClientService(&client.Client{ClientID: "app", TenantID: withPassword.TenantID})}).ProvesAddressesFor(store, user.NewAddressProofs(db))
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
