package passwordless

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"

	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/pkg/crypto"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tokenhash"
	"authway/apps/central/api/pkg/user"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// stubEmailSender captures the last magic-link email instead of delivering
// it. Migration 019 stopped storing the plaintext token (only its hash is
// persisted — see MagicLink.TokenHash), so a raw DB read can no longer
// recover the token a test needs to call VerifyMagicLink/InspectMagicLink
// with. The outbound link is the only place the plaintext still appears.
type stubEmailSender struct {
	lastLinkURL      string
	lastCode         string
	lastOrganization string
	lastLocale       string
	refuse           error
}

func (s *stubEmailSender) SendMagicLinkEmail(toEmail, locale, organization, linkURL, code string, isNewUser bool) error {
	s.lastLinkURL, s.lastCode, s.lastOrganization, s.lastLocale = linkURL, code, organization, locale
	return s.refuse
}

// tokenFromLinkURL extracts the token query parameter a magic-link email
// points at, mirroring what the auth UI does when the link is opened.
func tokenFromLinkURL(t *testing.T, linkURL string) string {
	t.Helper()
	u, err := url.Parse(linkURL)
	if err != nil {
		t.Fatalf("parse link URL %q: %v", linkURL, err)
	}
	token := u.Query().Get("token")
	if token == "" {
		t.Fatalf("link URL %q carried no token", linkURL)
	}
	return token
}

// These tests guard the invitation-only policy on the magic-link path. The
// endpoint is public and unauthenticated, and before the gate existed it
// provisioned a user for any (email, tenant_id) pair a caller supplied — public
// self-registration in all but name, against a system that had declared
// self-registration removed.
//
// They run against real Postgres for the same reason the invitation tests do:
// the behaviour spans magic_link_tokens, invitations and users together.
func setupPostgres(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("MIGRATE_SMOKE_DSN")
	if dsn == "" {
		t.Skip("MIGRATE_SMOKE_DSN not set; skipping live Postgres passwordless tests")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := database.RunMigrations(db, zap.NewNop()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

type fixture struct {
	db         *gorm.DB
	svc        Service
	invitation invitation.Service
	tenant     *tenant.Tenant
	sender     *stubEmailSender
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db := setupPostgres(t)
	tenantService := tenant.NewService(db)
	userService := user.NewService(db, zap.NewNop())
	invService := invitation.NewService(db, userService, tenantService, nil, zap.NewNop(), "http://localhost:3001")

	suffix := uuid.New().String()[:8]
	tn, err := tenantService.CreateTenant(tenant.CreateTenantRequest{
		Name: "gate-test-" + suffix,
		Slug: "gate-test-" + suffix,
	})
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM tenants WHERE id = ?`, tn.ID) })

	sender := &stubEmailSender{}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	cipher, err := crypto.NewCipher(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(db, userService, invService, sender, zap.NewNop(), "http://localhost:3001", cipher, tenantService.Name,
		func(u *user.User) (*user.User, bool, error) {
			if err := user.NewAddressProofs(db).ClaimByLink(u.ID); err != nil {
				return nil, false, err
			}
			after, err := userService.GetByID(u.ID)
			return after, u.PasswordHash != "", err
		})
	return &fixture{db: db, svc: svc, invitation: invService, tenant: tn, sender: sender}
}

// lastToken returns the plaintext token from the most recently sent magic
// link. It must be read from the outbound email, not the database — see
// stubEmailSender.
func (f *fixture) lastToken(t *testing.T) string {
	t.Helper()
	return tokenFromLinkURL(t, f.sender.lastLinkURL)
}

func (f *fixture) linkCount(t *testing.T, email string) int64 {
	t.Helper()
	var n int64
	if err := f.db.Raw(
		`SELECT count(*) FROM magic_link_tokens WHERE tenant_id = ? AND email = ?`,
		f.tenant.ID, email,
	).Scan(&n).Error; err != nil {
		t.Fatalf("count links: %v", err)
	}
	return n
}

// TestSendMagicLink_UninvitedAddress_IssuesNoToken is the primary regression
// guard: an uninvited address must get no usable link, while the response stays
// indistinguishable from success so the endpoint cannot be used to enumerate
// who belongs to a tenant.
func TestSendMagicLink_UninvitedAddress_IssuesNoToken(t *testing.T) {
	f := newFixture(t)
	email := fmt.Sprintf("stranger-%s@example.com", uuid.New().String()[:8])

	resp, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", "")
	if err != nil {
		t.Fatalf("response must not reveal that the address is uninvited, got error: %v", err)
	}
	if resp == nil || resp.Message == "" {
		t.Fatal("expected the same success-shaped response as an invited address")
	}
	if n := f.linkCount(t, email); n != 0 {
		t.Errorf("no magic link may be issued for an uninvited address, found %d", n)
	}

	var users int64
	f.db.Raw(`SELECT count(*) FROM users WHERE tenant_id = ? AND email = ?`, f.tenant.ID, email).Scan(&users)
	if users != 0 {
		t.Errorf("no user may be provisioned for an uninvited address, found %d", users)
	}
}

// TestMagicLink_InvitedAddress_ProvisionsUser confirms the gate is a gate and
// not a wall: an invited address still onboards end to end.
func TestMagicLink_InvitedAddress_ProvisionsUser(t *testing.T) {
	f := newFixture(t)
	email := fmt.Sprintf("invited-%s@example.com", uuid.New().String()[:8])

	inv, err := f.invitation.Create(f.tenant.ID, invitation.Inviter{}, &invitation.CreateInvitationRequest{Email: email})
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	defer f.db.Exec(`DELETE FROM invitations WHERE id = ?`, inv.ID)

	if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
		t.Fatalf("send: %v", err)
	}
	if n := f.linkCount(t, email); n != 1 {
		t.Fatalf("expected exactly one magic link, found %d", n)
	}

	token := f.lastToken(t)

	_, u, err := f.svc.VerifyMagicLink(token)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	defer f.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID)
	if u.Email != email || u.TenantID != f.tenant.ID {
		t.Errorf("provisioned the wrong user: %s in %v", u.Email, u.TenantID)
	}
}

// TestVerifyMagicLink_RevokedInvitation_Denies covers the window between send
// and verify. Holding a link is not proof of eligibility — the invitation can
// be revoked in the meantime, and verify must re-check rather than trust the
// decision made at send time.
func TestVerifyMagicLink_RevokedInvitation_Denies(t *testing.T) {
	f := newFixture(t)
	email := fmt.Sprintf("revoked-%s@example.com", uuid.New().String()[:8])

	inv, err := f.invitation.Create(f.tenant.ID, invitation.Inviter{}, &invitation.CreateInvitationRequest{Email: email})
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	defer f.db.Exec(`DELETE FROM invitations WHERE id = ?`, inv.ID)

	if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
		t.Fatalf("send: %v", err)
	}
	token := f.lastToken(t)

	if err := f.invitation.Revoke(inv.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}

	if _, _, err := f.svc.VerifyMagicLink(token); err == nil {
		f.db.Exec(`DELETE FROM users WHERE tenant_id = ? AND email = ?`, f.tenant.ID, email)
		t.Fatal("a link whose invitation was revoked must not provision a user")
	}
}

// TestSendMagicLink_ExistingUser_IsUnaffected pins that the gate applies to
// provisioning only. An existing member logging in never needs an invitation.
func TestSendMagicLink_ExistingUser_IsUnaffected(t *testing.T) {
	f := newFixture(t)
	userService := user.NewService(f.db, zap.NewNop())
	email := fmt.Sprintf("member-%s@example.com", uuid.New().String()[:8])

	u, err := userService.Create(f.tenant.ID, &user.CreateUserRequest{
		Email: email, Password: "correct-horse-battery", Name: "Member",
	})
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	defer f.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID)

	if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
		t.Fatalf("send: %v", err)
	}
	if n := f.linkCount(t, email); n != 1 {
		t.Fatalf("an existing member must still receive a login link, found %d", n)
	}
	// The mail names the organization the account is in: one address can
	// have accounts in several.
	if f.sender.lastOrganization != f.tenant.Name {
		t.Errorf("mail names organization %q, want %q", f.sender.lastOrganization, f.tenant.Name)
	}

	var tokenType string
	f.db.Raw(`SELECT token_type FROM magic_link_tokens WHERE tenant_id = ? AND email = ?`, f.tenant.ID, email).Scan(&tokenType)
	if tokenType != string(TokenTypeLogin) {
		t.Errorf("token_type = %q, want %q", tokenType, TokenTypeLogin)
	}
}

// TestSendMagicLink_RefusedMail_AnswersLikeUninvited: a link the sender
// refuses (its queue is full) gets the same answer as an address that may not
// sign in — an error here would tell a caller which addresses may.
func TestSendMagicLink_RefusedMail_AnswersLikeUninvited(t *testing.T) {
	f := newFixture(t)
	userService := user.NewService(f.db, zap.NewNop())
	member := fmt.Sprintf("member-%s@example.com", uuid.New().String()[:8])
	u, err := userService.Create(f.tenant.ID, &user.CreateUserRequest{Email: member, Password: "correct-horse-battery", Name: "Member"})
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	defer f.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID)

	stranger := fmt.Sprintf("stranger-%s@example.com", uuid.New().String()[:8])
	f.sender.refuse = errors.New("mail queue is full")

	got, err := f.svc.SendMagicLink(f.tenant.ID, member, "flow-1", "127.0.0.1", "test", "", "")
	if err != nil {
		t.Fatalf("send to member with refused mail: %v — must answer as if sent", err)
	}
	want, err := f.svc.SendMagicLink(f.tenant.ID, stranger, "flow-1", "127.0.0.1", "test", "", "")
	if err != nil {
		t.Fatalf("send to stranger: %v", err)
	}
	if got.Message != want.Message {
		t.Errorf("member answered %q, stranger %q — they must match", got.Message, want.Message)
	}
}

// TestInspectMagicLink_DoesNotConsume guards the status endpoint's contract.
// It used to call VerifyMagicLink, so merely *checking* a link marked it used
// and provisioned the user — an email scanner that prefetches links consumed
// them before the recipient clicked.
func TestInspectMagicLink_DoesNotConsume(t *testing.T) {
	f := newFixture(t)
	email := fmt.Sprintf("inspect-%s@example.com", uuid.New().String()[:8])

	inv, err := f.invitation.Create(f.tenant.ID, invitation.Inviter{}, &invitation.CreateInvitationRequest{Email: email})
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	defer f.db.Exec(`DELETE FROM invitations WHERE id = ?`, inv.ID)
	if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
		t.Fatalf("send: %v", err)
	}
	token := f.lastToken(t)

	// Inspect repeatedly — a read must be repeatable.
	for i := range 3 {
		if _, err := f.svc.InspectMagicLink(token); err != nil {
			t.Fatalf("inspect #%d: %v", i+1, err)
		}
	}

	var used *string
	f.db.Raw(`SELECT used_at::text FROM magic_link_tokens WHERE token_hash = ?`, tokenhash.Hash(token)).Scan(&used)
	if used != nil {
		t.Errorf("inspecting marked the link used (used_at=%v)", *used)
	}
	var users int64
	f.db.Raw(`SELECT count(*) FROM users WHERE tenant_id = ? AND email = ?`, f.tenant.ID, email).Scan(&users)
	if users != 0 {
		t.Errorf("inspecting provisioned a user (%d)", users)
	}

	// And the link must still be redeemable afterwards.
	_, u, err := f.svc.VerifyMagicLink(token)
	if err != nil {
		t.Fatalf("verify after inspect: %v", err)
	}
	f.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID)
}

// TestVerifyMagicLink_IsSingleUse guards the token claim. Verification used to
// read the row, check "not used", then write — so two requests could both pass
// the check and both redeem one link. The claim is now a single conditional
// UPDATE, which exactly one caller can win.
func TestVerifyMagicLink_IsSingleUse(t *testing.T) {
	f := newFixture(t)
	email := fmt.Sprintf("single-%s@example.com", uuid.New().String()[:8])

	inv, err := f.invitation.Create(f.tenant.ID, invitation.Inviter{}, &invitation.CreateInvitationRequest{Email: email})
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	defer f.db.Exec(`DELETE FROM invitations WHERE id = ?`, inv.ID)
	if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
		t.Fatalf("send: %v", err)
	}
	token := f.lastToken(t)

	_, u, err := f.svc.VerifyMagicLink(token)
	if err != nil {
		t.Fatalf("first verify: %v", err)
	}
	defer f.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID)

	// Following the link proves control of the address, and that must be
	// stored — not only set on the returned value.
	var verified bool
	if err := f.db.Raw(`SELECT email_verified FROM users WHERE id = ?`, u.ID).Scan(&verified).Error; err != nil {
		t.Fatalf("read back: %v", err)
	}
	if !verified {
		t.Error("email_verified was not saved after redeeming a magic link")
	}

	if _, _, err := f.svc.VerifyMagicLink(token); err == nil {
		t.Error("a magic link must be redeemable only once")
	}
}

// TestAdmits_FailsClosed pins the wiring contract: a service built without
// an invitation gate denies provisioning instead of falling back to "no policy".
func TestAdmits_FailsClosed(t *testing.T) {
	f := newFixture(t)
	userService := user.NewService(f.db, zap.NewNop())
	ungated := NewService(f.db, userService, nil, nil, zap.NewNop(), "http://localhost:3001", nil, nil, nil).(*service)

	if ungated.admits(f.tenant.ID, "anyone@example.com") != invitation.NotAdmitted {
		t.Error("a missing invitation gate must deny provisioning, not allow it")
	}
}

// The sign-in email is written in the language the request asked for.
func TestSendMagicLink_IsWrittenInTheLocaleOfTheRequest(t *testing.T) {
	f := newFixture(t)
	email := fmt.Sprintf("locale-%s@example.com", uuid.New().String()[:8])
	inv, err := f.invitation.Create(f.tenant.ID, invitation.Inviter{}, &invitation.CreateInvitationRequest{Email: email})
	if err != nil {
		t.Fatalf("invite: %v", err)
	}
	defer f.db.Exec(`DELETE FROM invitations WHERE id = ?`, inv.ID)

	if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "ko", ""); err != nil {
		t.Fatalf("send: %v", err)
	}
	if f.sender.lastLocale != "ko" {
		t.Errorf("sent in %q, want ko", f.sender.lastLocale)
	}
}

// A link sent before the account was suspended, or to the address an
// administrator gave a program's account, signs no one in: following it leaves
// the account as it was, and a program's account is sent none.
func TestVerifyMagicLink_LeavesAnAccountItCannotSignInTo(t *testing.T) {
	f := newFixture(t)
	users := user.NewService(f.db, zap.NewNop())
	for name, change := range map[string]string{
		"suspended": `UPDATE users SET active = false WHERE id = ?`,
		"a program": `UPDATE users SET account_kind = 'automation' WHERE id = ?`,
	} {
		t.Run(name, func(t *testing.T) {
			email := fmt.Sprintf("kept-%s@example.com", uuid.New().String()[:8])
			u, err := users.Create(f.tenant.ID, &user.CreateUserRequest{Email: email, Name: "Kept"})
			if err != nil {
				t.Fatal(err)
			}
			defer f.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID)
			if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
				t.Fatal(err)
			}
			token := f.lastToken(t)
			if err := f.db.Exec(change, u.ID).Error; err != nil {
				t.Fatal(err)
			}
			if _, _, err := f.svc.VerifyMagicLink(token); err != nil {
				t.Fatal(err)
			}
			if after, err := users.GetByID(u.ID); err != nil || after.EmailVerified {
				t.Errorf("err %v, the address counts as proved: %v", err, err == nil && after.EmailVerified)
			}
			f.sender.lastLinkURL = ""
			if _, err := f.svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
				t.Fatal(err)
			}
			if f.sender.lastLinkURL != "" {
				t.Error("another link was sent")
			}
		})
	}
}

// A proved address is what makes an account the person's (an administrator's
// sign-in tickets stop there), so a sign-in whose proof cannot be recorded
// does not go through.
func TestVerifyMagicLink_FailsWhenTheProvedAddressCannotBeRecorded(t *testing.T) {
	f := newFixture(t)
	users := user.NewService(f.db, zap.NewNop())
	email := fmt.Sprintf("unrecorded-%s@example.com", uuid.New().String()[:8])
	u, err := users.Create(f.tenant.ID, &user.CreateUserRequest{Email: email, Name: "Created"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	defer f.db.Exec(`DELETE FROM users WHERE id = ?`, u.ID)

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	cipher, err := crypto.NewCipher(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(f.db, users, f.invitation, f.sender, zap.NewNop(), "http://localhost:3001", cipher, func(uuid.UUID) string { return "" },
		func(*user.User) (*user.User, bool, error) { return nil, false, errors.New("database unavailable") })
	if _, err := svc.SendMagicLink(f.tenant.ID, email, "flow-1", "127.0.0.1", "test", "", ""); err != nil {
		t.Fatalf("send: %v", err)
	}
	if _, _, err := svc.VerifyMagicLink(f.lastToken(t)); err == nil {
		t.Fatal("the sign-in went through with its proved address unrecorded")
	}
}
