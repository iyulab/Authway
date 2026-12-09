package handler

import (
	"context"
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

// Passkeys belong to the deployment's login screen host, so a client whose
// screen opens at its own proved host is not offered them; one whose host is
// not proved still is.
func TestOffersPasskey_NotAtAClientsOwnHost(t *testing.T) {
	h := &AuthHandler{passkeys: &passkey.Ceremonies{}}
	h.OpensScreensAt(hostsStub{"login.example.org": true})
	for _, tc := range []struct {
		domain string
		want   bool
	}{{"", true}, {"login.example.org", false}, {"unproved.example.org", true}} {
		cl := &client.Client{TenantID: uuid.New(), LoginDomain: tc.domain}
		if got := h.offersPasskey(cl); got != tc.want {
			t.Errorf("login_domain %q: offersPasskey = %v, want %v", tc.domain, got, tc.want)
		}
	}
}
