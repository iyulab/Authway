package webhook

import (
	"testing"

	"authway/apps/central/api/pkg/outbound"
)

func TestValidateURL_RefusesLocalAddressesUnlessAllowed(t *testing.T) {
	strict, lax := &service{}, &service{policy: outbound.Policy{AllowPrivate: true}}
	for _, u := range []string{"http://127.0.0.1:8080/hook", "http://localhost/hook", "https://10.0.0.5/hook", "http://[::1]/hook"} {
		if strict.validateURL(u) == nil {
			t.Errorf("%s: expected a refusal", u)
		}
		if err := lax.validateURL(u); err != nil {
			t.Errorf("%s with private targets allowed: %v", u, err)
		}
	}
	// No one's server: refused even where private targets are allowed.
	for _, u := range []string{"http://169.254.169.254/latest", "http://0.0.0.0/hook"} {
		if strict.validateURL(u) == nil || lax.validateURL(u) == nil {
			t.Errorf("%s: must be refused whatever the setting", u)
		}
	}
	if err := strict.validateURL("https://hooks.example.com/authway"); err != nil {
		t.Errorf("public URL refused: %v", err)
	}
}
