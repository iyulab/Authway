package passkey

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"authway/apps/central/api/pkg/passkey/passkeytest"
	"authway/apps/central/api/pkg/user"
)

const (
	hostA       = "login.example.org"
	hostAOrigin = "https://login.example.org"
	hostB       = "sign-in.example.net"
)

// at is the ceremonies of a login domain host.
func (f *fixture) at(t *testing.T, host string) *Ceremonies {
	t.Helper()
	c, err := f.c.At(host)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// registerAt gives u a passkey made on the screen at host.
func (f *fixture) registerAt(t *testing.T, c *Ceremonies, origin, rpID string, u *user.User) *passkeytest.Device {
	t.Helper()
	dev := passkeytest.New(t)
	id, options := begin(t, c, u)
	body := dev.Register(t, options, passkeytest.GoodRegistration(origin, rpID, options))
	if _, err := c.FinishRegistration(context.Background(), u, id, body, "device"); err != nil {
		t.Fatalf("register at %q: %v", rpID, err)
	}
	return dev
}

// A passkey made at a host is stored under it and signs its owner in there.
func TestAt_APasskeyMadeAtAHostSignsInThere(t *testing.T) {
	f := newFixture(t)
	tenant := uuid.New()
	u := f.newUser(tenant, "pat@example.com")
	host := f.at(t, hostA)
	dev := f.registerAt(t, host, hostAOrigin, hostA, u)
	if got := f.keys.rows[len(f.keys.rows)-1].RPID; got != hostA {
		t.Fatalf("stored rp_id = %q, want %q", got, hostA)
	}

	id, options := beginLogin(t, host, "flow-1", tenant)
	got, err := host.FinishLogin(context.Background(), "flow-1", tenant, id, dev.SignIn(t, dev.GoodSignIn(hostAOrigin, hostA, options)))
	if err != nil || got.User.ID != u.ID {
		t.Fatalf("FinishLogin at the host = %v, %v; want the owner", got, err)
	}
}

// Each relying party accepts only its own passkeys: the deployment's are not
// taken at a host, a host's are not taken at the deployment or at another host
// — even when the device answers as if it were on the right page.
func TestAt_APasskeyWorksOnlyWhereItWasMade(t *testing.T) {
	f := newFixture(t)
	tenant := uuid.New()
	u := f.newUser(tenant, "pat@example.com")
	deploymentKey := f.register(t, u)
	hostKey := f.registerAt(t, f.at(t, hostA), hostAOrigin, hostA, u)

	for _, tc := range []struct {
		name         string
		c            *Ceremonies
		dev          *passkeytest.Device
		origin, rpID string
	}{
		{"the deployment's passkey at a host", f.at(t, hostA), deploymentKey, hostAOrigin, hostA},
		{"a host's passkey at the deployment", f.c, hostKey, testOrigin, testRPID},
		{"a host's passkey at another host", f.at(t, hostB), hostKey, "https://" + hostB, hostB},
	} {
		id, options := beginLogin(t, tc.c, "flow-1", tenant)
		answer := tc.dev.SignIn(t, tc.dev.GoodSignIn(tc.origin, tc.rpID, options))
		if _, err := tc.c.FinishLogin(context.Background(), "flow-1", tenant, id, answer); !errors.Is(err, ErrRejected) {
			t.Errorf("%s: FinishLogin = %v, want ErrRejected", tc.name, err)
		}
	}
}

// A host's ceremonies run on https://host and nowhere else: not another port,
// not plain http, not the deployment's page.
func TestAt_OnlyTheHostsOwnPageMayAnswer(t *testing.T) {
	f := newFixture(t)
	tenant := uuid.New()
	u := f.newUser(tenant, "pat@example.com")
	host := f.at(t, hostA)
	dev := f.registerAt(t, host, hostAOrigin, hostA, u)

	for _, origin := range []string{hostAOrigin + ":8443", "http://" + hostA, testOrigin} {
		id, options := beginLogin(t, host, "flow-1", tenant)
		if _, err := host.FinishLogin(context.Background(), "flow-1", tenant, id, dev.SignIn(t, dev.GoodSignIn(origin, hostA, options))); !errors.Is(err, ErrRejected) {
			t.Errorf("origin %s: FinishLogin = %v, want ErrRejected", origin, err)
		}
	}
	// Registration too.
	other := passkeytest.New(t)
	id, options := begin(t, host, u)
	body := other.Register(t, options, passkeytest.GoodRegistration(hostAOrigin+":8443", hostA, options))
	if _, err := host.FinishRegistration(context.Background(), u, id, body, ""); !errors.Is(err, ErrRejected) {
		t.Errorf("registration from another port = %v, want ErrRejected", err)
	}
}

// A ceremony begun for one relying party is not finished as another's.
func TestAt_ACeremonyBelongsToItsRelyingParty(t *testing.T) {
	f := newFixture(t)
	tenant := uuid.New()
	u := f.newUser(tenant, "pat@example.com")
	dev := f.registerAt(t, f.at(t, hostA), hostAOrigin, hostA, u)

	id, options := beginLogin(t, f.at(t, hostA), "flow-1", tenant)
	answer := dev.SignIn(t, dev.GoodSignIn(hostAOrigin, hostA, options))
	if _, err := f.at(t, hostB).FinishLogin(context.Background(), "flow-1", tenant, id, answer); !errors.Is(err, ErrCeremonyNotFound) {
		t.Fatalf("finished at another host = %v, want ErrCeremonyNotFound", err)
	}
	regID, regOptions := begin(t, f.at(t, hostA), u)
	body := passkeytest.New(t).Register(t, regOptions, passkeytest.GoodRegistration(hostAOrigin, hostA, regOptions))
	if _, err := f.c.FinishRegistration(context.Background(), u, regID, body, ""); !errors.Is(err, ErrCeremonyNotFound) {
		t.Fatalf("a host's registration finished at the deployment = %v, want ErrCeremonyNotFound", err)
	}
}

// A registration at a host excludes only the passkeys made there: the
// deployment's passkey on the same device does not stop the device from
// making one for the host.
func TestAt_ARegistrationExcludesOnlyThatHostsPasskeys(t *testing.T) {
	f := newFixture(t)
	tenant := uuid.New()
	u := f.newUser(tenant, "pat@example.com")
	f.register(t, u)
	reg, err := f.at(t, hostA).BeginRegistration(context.Background(), u, u.Email)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(reg.Options.CredentialExcludeList); n != 0 {
		t.Fatalf("a host's registration excludes %d passkeys of the deployment, want 0", n)
	}
}
