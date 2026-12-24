package handler

import (
	"context"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/passkey"
)

// hostsStub proves the hosts named in it.
type hostsStub map[string]bool

func (h hostsStub) ScreenHost(_ context.Context, _ uuid.UUID, host string) string {
	if h[host] {
		return host
	}
	return ""
}

// A client is offered passkeys wherever its screen opens: at its own proved
// host they are the host's own.
func TestOffersPasskey_AlsoAtAClientsOwnHost(t *testing.T) {
	h := &AuthHandler{passkeys: &passkey.Ceremonies{}}
	h.OpensScreensAt(hostsStub{"login.example.org": true})
	for _, tc := range []struct {
		domain string
		want   bool
	}{{"", true}, {"login.example.org", true}, {"unproved.example.org", true}} {
		cl := &client.Client{TenantID: uuid.New(), LoginDomain: tc.domain}
		if got := h.offersPasskey(cl); got != tc.want {
			t.Errorf("login_domain %q: offersPasskey = %v, want %v", tc.domain, got, tc.want)
		}
	}
}

// The console names no login domain; its sign-in opens at the host it returns
// to where the system tenant proves that host, and nowhere else but on the
// deployment's screen. No other client's redirect decides anything.
func TestLoginHostOf_TheConsoleOpensWhereItIsServed(t *testing.T) {
	h := &AuthHandler{}
	h.OpensScreensAt(hostsStub{"login.example.org": true})
	console := &client.Client{TenantID: uuid.New(), SystemKind: client.SystemKindConsole}
	app := &client.Client{TenantID: uuid.New(), LoginDomain: "login.example.org"}
	plain := &client.Client{TenantID: uuid.New()}
	asked := func(redirect string) string {
		return "https://issuer.example/oauth2/auth?client_id=x&redirect_uri=" + url.QueryEscape(redirect)
	}
	for _, tc := range []struct {
		name string
		cl   *client.Client
		url  string
		want string
	}{
		{"console at the proved host", console, asked("https://login.example.org/console/callback"), "login.example.org"},
		{"console at its own host", console, asked("https://admin.example.com/callback"), ""},
		{"console over http", console, asked("http://login.example.org/console/callback"), ""},
		{"console without a redirect", console, "https://issuer.example/oauth2/auth", ""},
		{"an application with a login domain", app, asked("https://app.example/cb"), "login.example.org"},
		{"an application that returns to the host", plain, asked("https://login.example.org/cb"), ""},
	} {
		if got := h.loginHostOf(context.Background(), tc.cl, tc.url); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
