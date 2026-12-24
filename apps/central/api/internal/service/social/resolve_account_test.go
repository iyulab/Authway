package social

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/internal/config"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/user"
)

// With the app registration set up to state that the address's domain owner
// verified it, a Microsoft sign-in links the account that has the address.
func TestMicrosoftSignIn_VerifiedAddressLinksTheAccount(t *testing.T) {
	tenantID := uuid.New()
	accounts := newFakeAccounts()
	owner := accounts.add(tenantID, victimEmail)

	svc := NewMicrosoftService(&config.MicrosoftOAuthConfig{ClientID: "ms-app", TenantID: "common"},
		accounts, &stubGate{}, oneTenantClients{tenantID: tenantID}, zap.NewNop())
	svc.httpClient = providerResponses{
		"/oauth2/v2.0/token":     `{"access_token":"at","id_token":"` + unsignedIDToken(t, map[string]any{"email": victimEmail, "xms_edov": true}) + `"}`,
		"graph.microsoft.com/v1": `{"id":"owner-object-id","mail":"` + victimEmail + `"}`,
	}.client()

	got, err := svc.HandleCallbackForClient(context.Background(), "code", "state", "authway_client")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != owner.ID || owner.SubjectAt("microsoft") != "owner-object-id" || !owner.EmailVerified {
		t.Errorf("got %s linked=%q verified=%v, want the owner linked and verified", got.ID, owner.SubjectAt("microsoft"), owner.EmailVerified)
	}
}

// An account whose owner has not proved the address yet is not reached by a
// provider account that has: whoever holds one with that address would take the
// account before its owner had used it. Once the address is verified, the same
// sign-in links it.
func TestGoogleSignIn_AnAccountWhoseAddressIsNotVerifiedIsNotLinked(t *testing.T) {
	tenantID := uuid.New()
	accounts := newFakeAccounts()
	pending := accounts.addUnverified(tenantID, victimEmail)

	svc := NewGoogleService(&config.GoogleOAuthConfig{ClientID: "g-app"}, accounts, &stubGate{answer: invitation.Admitted}, oneTenantClients{tenantID: tenantID}, zap.NewNop())
	svc.httpClient = providerResponses{
		"oauth2.googleapis.com/token": `{"access_token":"at"}`,
		"oauth2/v2/userinfo":          `{"id":"someone","email":"` + victimEmail + `","verified_email":true,"name":"Someone"}`,
	}.client()

	if got, err := svc.HandleCallbackForClient(context.Background(), "code", "state", "authway_client"); !errors.Is(err, ErrAccountNotVerified) {
		t.Fatalf("got %v, %v; want ErrAccountNotVerified", got, err)
	}
	if pending.SubjectAt("google") != "" || accounts.linked != 0 {
		t.Errorf("the unverified account was linked (%q, %d links)", pending.SubjectAt("google"), accounts.linked)
	}

	// An account that is no person's has the address its administrator gave
	// it, which whoever has the mailbox did not agree to.
	pending.EmailVerified = true
	pending.Kind = user.KindTest
	if got, err := svc.HandleCallbackForClient(context.Background(), "code", "state", "authway_client"); !errors.Is(err, ErrAccountNotVerified) || accounts.linked != 0 {
		t.Fatalf("a test account: %v, %v, %d links; want ErrAccountNotVerified", got, err, accounts.linked)
	}

	pending.Kind = user.KindPerson
	if got, err := svc.HandleCallbackForClient(context.Background(), "code", "state", "authway_client"); err != nil || got.ID != pending.ID {
		t.Fatalf("after verifying: %v, %v; want the account", got, err)
	}
}

// Google says whether it verified the address; when it has not, the address
// finds no account.
func TestGoogleSignIn_UnverifiedAddressDoesNotReachAnExistingAccount(t *testing.T) {
	tenantID := uuid.New()
	accounts := newFakeAccounts()
	accounts.add(tenantID, victimEmail)

	svc := NewGoogleService(&config.GoogleOAuthConfig{ClientID: "g-app"}, accounts, &stubGate{answer: invitation.Admitted}, oneTenantClients{tenantID: tenantID}, zap.NewNop())
	svc.httpClient = providerResponses{
		"oauth2.googleapis.com/token": `{"access_token":"at"}`,
		"oauth2/v2/userinfo":          `{"id":"g-1","email":"` + victimEmail + `","verified_email":false}`,
	}.client()

	if _, err := svc.HandleCallbackForClient(context.Background(), "code", "state", "authway_client"); !errors.Is(err, ErrEmailNotVerified) {
		t.Errorf("error = %v, want ErrEmailNotVerified", err)
	}
	if accounts.linked != 0 {
		t.Error("an account was linked on an unverified address")
	}
}

// The address a GitHub profile shows is the person's choice of what to
// display. Only the account's verified addresses may find an account.
func TestGitHubSignIn_ProfileAddressAloneDoesNotReachAnExistingAccount(t *testing.T) {
	tenantID := uuid.New()
	accounts := newFakeAccounts()
	victim := accounts.add(tenantID, victimEmail)

	svc := NewGitHubService(&config.GitHubOAuthConfig{ClientID: "gh-app"}, accounts, &stubGate{answer: invitation.Admitted}, oneTenantClients{tenantID: tenantID}, zap.NewNop())
	svc.httpClient = providerResponses{
		"login/oauth/access_token":   `{"access_token":"at"}`,
		"api.github.com/user/emails": `[{"email":"mallory@example.net","primary":true,"verified":true}]`,
		"api.github.com/user":        `{"id":7,"login":"mallory","email":"` + victimEmail + `"}`,
	}.client()

	got, err := svc.HandleCallbackForClient(context.Background(), "code", "state", "authway_client")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == victim.ID || got.Email != "mallory@example.net" {
		t.Errorf("signed in as %s <%s>, want a separate account on the verified address", got.ID, got.Email)
	}
}

func TestAppleIDToken_ReadsWhetherTheAddressIsVerified(t *testing.T) {
	svc := &AppleService{}
	for claim, want := range map[any]bool{true: true, "true": true, false: false, "false": false} {
		info, err := svc.parseIDToken(unsignedIDToken(t, map[string]any{"sub": "a-1", "email": victimEmail, "email_verified": claim}))
		if err != nil {
			t.Fatal(err)
		}
		if info.EmailVerified != want || info.Sub != "a-1" {
			t.Errorf("email_verified %#v -> %v, want %v", claim, info.EmailVerified, want)
		}
	}
	info, err := svc.parseIDToken(unsignedIDToken(t, map[string]any{"sub": "a-1", "email": victimEmail}))
	if err != nil || info.EmailVerified {
		t.Errorf("no email_verified claim -> %v, %v; want unverified", info, err)
	}
}

func TestResolveAccount(t *testing.T) {
	tenantID := uuid.New()
	verified := Identity{Provider: "google", Subject: "g-1", Email: victimEmail, EmailVerified: true, Name: "Vic"}

	t.Run("a linked account is found by the link, whatever address the provider reports", func(t *testing.T) {
		accounts := newFakeAccounts()
		owner := accounts.add(tenantID, victimEmail)
		owner.NoteLinked("google", "g-1")
		other := accounts.add(tenantID, "moved@example.com")

		got, err := resolveAccount(accounts, &stubGate{}, zap.NewNop(), tenantID,
			Identity{Provider: "google", Subject: "g-1", Email: other.Email, EmailVerified: false})
		if err != nil || got.ID != owner.ID {
			t.Errorf("got %v, %v; want the linked account", got, err)
		}
	})

	t.Run("a link made by a sign-in arriving together wins, and its account is used", func(t *testing.T) {
		accounts := newFakeAccounts()
		byAddress := accounts.add(tenantID, victimEmail)
		racer := accounts.add(tenantID, "racer@example.com")
		accounts.linkedMeanwhile = racer

		got, err := resolveAccount(accounts, &stubGate{}, zap.NewNop(), tenantID, verified)
		if err != nil || got.ID != racer.ID {
			t.Fatalf("got %v, %v; want the account the provider account is linked to", got, err)
		}
		if byAddress.SubjectAt("google") != "" {
			t.Errorf("the account found by address was linked: %q", byAddress.SubjectAt("google"))
		}
	})

	t.Run("a suspended account is refused before anything is linked to it", func(t *testing.T) {
		accounts := newFakeAccounts()
		suspended := accounts.add(tenantID, victimEmail)
		suspended.Active = false

		got, err := resolveAccount(accounts, &stubGate{answer: invitation.Admitted}, zap.NewNop(), tenantID, verified)
		if !errors.Is(err, ErrAccountSuspended) {
			t.Fatalf("got %v, %v; want ErrAccountSuspended", got, err)
		}
		if user.RefusedAccount(err) != suspended.ID {
			t.Errorf("the refusal names account %v, want the suspended one", user.RefusedAccount(err))
		}
		if suspended.SubjectAt("google") != "" || accounts.linked != 0 {
			t.Errorf("the suspended account was linked (%q, %d links)", suspended.SubjectAt("google"), accounts.linked)
		}
	})

	t.Run("a link in another tenant does not count", func(t *testing.T) {
		accounts := newFakeAccounts()
		elsewhere := accounts.add(uuid.New(), victimEmail)
		elsewhere.NoteLinked("google", "g-1")

		_, err := resolveAccount(accounts, &stubGate{}, zap.NewNop(), tenantID, verified)
		if !errors.Is(err, ErrNotInvited) {
			t.Errorf("error = %v, want ErrNotInvited (no account in this tenant)", err)
		}
		if user.RefusedAccount(err) != uuid.Nil {
			t.Errorf("a refusal with no account in the tenant names %v", user.RefusedAccount(err))
		}
	})

	t.Run("an address already linked to another provider account is refused", func(t *testing.T) {
		accounts := newFakeAccounts()
		owner := accounts.add(tenantID, victimEmail)
		owner.NoteLinked("google", "g-original")

		_, err := resolveAccount(accounts, &stubGate{answer: invitation.Admitted}, zap.NewNop(), tenantID, verified)
		if !errors.Is(err, ErrLinkedToAnother) || owner.SubjectAt("google") != "g-original" {
			t.Errorf("error = %v, link = %q; want ErrLinkedToAnother and the link unchanged", err, owner.SubjectAt("google"))
		}
		if user.RefusedAccount(err) != owner.ID {
			t.Errorf("the refusal names account %v, want the address's", user.RefusedAccount(err))
		}
	})

	t.Run("an invited address gets a linked, verified account", func(t *testing.T) {
		accounts := newFakeAccounts()
		gate := &stubGate{answer: invitation.Admitted}
		got, err := resolveAccount(accounts, gate, zap.NewNop(), tenantID, verified)
		if err != nil {
			t.Fatal(err)
		}
		if got.SubjectAt("google") != "g-1" || !got.EmailVerified || got.Name == nil || *got.Name != "Vic" {
			t.Errorf("created %+v, want it linked, verified and named", got)
		}
		if len(gate.joined) != 1 || gate.joined[0] != got.ID {
			t.Errorf("invitations closed for %v, want for the new account", gate.joined)
		}
		if _, err := resolveAccount(accounts, gate, zap.NewNop(), tenantID, verified); err != nil || len(gate.joined) != 1 {
			t.Errorf("a later sign-in: %v, closed for %v; want nothing closed again", err, gate.joined)
		}
	})

	t.Run("a sign-in that accepts its invitation afterwards finds it open", func(t *testing.T) {
		gate := &stubGate{answer: invitation.Admitted}
		if _, err := resolveAccount(newFakeAccounts(), leavesOpen{gate}, zap.NewNop(), tenantID, verified); err != nil {
			t.Fatal(err)
		}
		if len(gate.joined) != 0 {
			t.Error("the invitation was closed before the caller could accept it")
		}
	})

	t.Run("an uninvited or unverified address creates nothing", func(t *testing.T) {
		for _, tc := range []struct {
			id   Identity
			gate *stubGate
			want error
		}{
			{verified, &stubGate{}, ErrNotInvited},
			{Identity{Provider: "google", Subject: "g-1", Email: victimEmail}, &stubGate{answer: invitation.Admitted}, ErrEmailNotVerified},
		} {
			accounts := newFakeAccounts()
			if _, err := resolveAccount(accounts, tc.gate, zap.NewNop(), tenantID, tc.id); !errors.Is(err, tc.want) {
				t.Errorf("error = %v, want %v", err, tc.want)
			}
			if len(accounts.users) != 0 {
				t.Errorf("created %d account(s), want none", len(accounts.users))
			}
		}
	})

	t.Run("a failed lookup is a failure, not a new account", func(t *testing.T) {
		accounts := newFakeAccounts()
		accounts.lookupErr = errors.New("connection reset")
		if _, err := resolveAccount(accounts, &stubGate{answer: invitation.Admitted}, zap.NewNop(), tenantID, verified); err == nil {
			t.Error("want an error when the link lookup fails")
		}
		if len(accounts.users) != 0 {
			t.Error("created an account although the lookup failed")
		}
	})
}
