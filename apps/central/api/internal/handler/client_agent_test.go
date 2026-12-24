package handler

import (
	"testing"

	"authway/apps/central/api/pkg/client"
)

func TestOthersKept(t *testing.T) {
	const page, local = "https://app.example.com/callback", "http://localhost:3000/callback"
	theirs := &client.Client{RedirectURIs: []string{page, "http://127.0.0.1:9/cb"}, AllowedOrigins: []string{"https://app.example.com"}}
	text := "x"
	for name, tc := range map[string]struct {
		asked client.AgentUpdateClientRequest
		ok    bool
	}{
		"nothing of its addresses":            {client.AgentUpdateClientRequest{Name: "x", Scopes: []string{"openid"}}, true},
		"an address on localhost":             {client.AgentUpdateClientRequest{RedirectURIs: []string{page, local}}, true},
		"an origin on localhost":              {client.AgentUpdateClientRequest{AllowedOrigins: []string{"https://app.example.com", "http://localhost:3000"}}, true},
		"an address elsewhere":                {client.AgentUpdateClientRequest{RedirectURIs: []string{page, "https://other.example.com/cb"}}, false},
		"a host that begins like localhost":   {client.AgentUpdateClientRequest{RedirectURIs: []string{page, "http://localhost.example.com/cb"}}, false},
		"a user name that reads as localhost": {client.AgentUpdateClientRequest{RedirectURIs: []string{page, "http://localhost@example.com/cb"}}, false},
		"an application's scheme":             {client.AgentUpdateClientRequest{RedirectURIs: []string{page, "com.example.app:/cb"}}, false},
		"its own address taken away":          {client.AgentUpdateClientRequest{RedirectURIs: []string{local}}, false},
		"an origin elsewhere":                 {client.AgentUpdateClientRequest{AllowedOrigins: []string{"https://app.example.com", "https://other.example.com"}}, false},
		"where a sign-out returns":            {client.AgentUpdateClientRequest{PostLogoutRedirectURIs: []string{"https://other.example.com"}}, false},
		"its grants":                          {client.AgentUpdateClientRequest{GrantTypes: []string{"authorization_code"}}, false},
		"what is called at a sign-out":        {client.AgentUpdateClientRequest{BackChannelLogoutURI: &text}, false},
	} {
		if err := othersKept(theirs, &tc.asked); (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}
