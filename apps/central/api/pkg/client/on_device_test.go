package client

import "testing"

func TestOnDevice(t *testing.T) {
	for name, tc := range map[string]struct {
		c    Client
		want bool
	}{
		"a loopback address":         {Client{Public: true, RedirectURIs: []string{"http://127.0.0.1/callback", "http://[::1]/callback"}}, true},
		"localhost":                  {Client{Public: true, RedirectURIs: []string{"http://localhost:47821/callback"}}, true},
		"a scheme of its own":        {Client{Public: true, RedirectURIs: []string{"com.example.app:/callback"}}, true},
		"a code shown on a device":   {Client{Public: true, GrantTypes: []string{deviceCodeGrant}}, true},
		"a web page":                 {Client{Public: true, RedirectURIs: []string{"https://app.example.com/callback"}}, false},
		"a web page also run here":   {Client{Public: true, RedirectURIs: []string{"http://localhost:3000", "https://app.example.com"}}, false},
		"a page on the network":      {Client{Public: true, RedirectURIs: []string{"http://192.168.0.10/callback"}}, false},
		"a server under development": {Client{RedirectURIs: []string{"http://localhost:5000/callback"}}, false},
		"nothing to sign in with":    {Client{Public: true}, false},
	} {
		if got := tc.c.OnDevice(); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
