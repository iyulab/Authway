package tenant

import (
	"strings"
	"testing"

	"github.com/go-playground/validator/v10"
)

// password_min_length can raise the least length, not lower it; zero asks
// for nothing more.
func TestTenantSettings_PasswordMinLengthIsBounded(t *testing.T) {
	validate := validator.New()
	for length, ok := range map[int]bool{-1: false, 0: true, 1: false, 7: false, 8: true, 12: true, 72: true, 73: false} {
		settings := TenantSettings{PasswordMinLength: length}
		if err := validate.Struct(UpdateTenantRequest{Settings: &settings}); (err == nil) != ok {
			t.Errorf("password_min_length %d: %v — want accepted=%v", length, err, ok)
		}
	}
}

// allowed_domains names domains.
func TestTenantSettings_AllowedDomains(t *testing.T) {
	validate := validator.New()
	for _, c := range []struct {
		domains []string
		ok      bool
	}{
		{nil, true}, {[]string{}, true}, {[]string{"example.com"}, true}, {[]string{"example.com", "mail.example.org"}, true},
		{[]string{"@example.com"}, false}, {[]string{"someone@example.com"}, false}, {[]string{"not a domain"}, false}, {[]string{""}, false},
	} {
		settings := TenantSettings{AllowedDomains: c.domains}
		if err := validate.Struct(UpdateTenantRequest{Settings: &settings}); (err == nil) != c.ok {
			t.Errorf("allowed_domains %q: %v — want accepted=%v", c.domains, err, c.ok)
		}
	}
}

// Who may sign up and who may be invited are separate, and share the domains.
func TestTenantSettings_WhoMaySignUpAndWhoMayBeInvited(t *testing.T) {
	company := []string{"example.org", "Example.com"}
	for name, c := range map[string]struct {
		settings                  TenantSettings
		insideSignup, insideInv   bool
		outsideSignup, outsideInv bool
	}{
		"nothing set":       {TenantSettings{}, false, true, false, true},
		"open to anyone":    {TenantSettings{SignupMode: "open", InviteScope: "any"}, true, true, true, true},
		"the company alone": {TenantSettings{SignupMode: "domains", InviteScope: "domains", AllowedDomains: company}, true, true, false, false},
		"the company, and partners by invitation": {TenantSettings{SignupMode: "domains", InviteScope: "any", AllowedDomains: company}, true, true, false, true},
		"invitation only":                         {TenantSettings{SignupMode: "closed", InviteScope: "any"}, false, true, false, true},
		"invitation only, inside the company":     {TenantSettings{SignupMode: "closed", InviteScope: "domains", AllowedDomains: company}, false, true, false, false},
		// What must not let more in than it says.
		"domains named and no scope": {TenantSettings{AllowedDomains: company}, false, true, false, false},
		"stored open with domains":   {TenantSettings{SignupMode: "open", AllowedDomains: company}, true, true, false, false},
		"stored domains without any": {TenantSettings{SignupMode: "domains", InviteScope: "domains", AllowedDomains: []string{" "}}, false, false, false, false},
		"a stored mode that is none": {TenantSettings{SignupMode: "invite_only"}, false, true, false, true},
	} {
		for email, want := range map[string][2]bool{
			"a@example.com": {c.insideSignup, c.insideInv}, "a@anywhere.example": {c.outsideSignup, c.outsideInv},
		} {
			if got := [2]bool{c.settings.AllowsSignup(email), c.settings.AllowsInviting(email)}; got != want {
				t.Errorf("%s, %s: may sign up and be invited = %v, want %v", name, email, got, want)
			}
		}
	}
}

// An address is in a domain when its own is that one exactly, ASCII case aside
// — a domain spelled with the Kelvin sign is not the one spelled with "k".
func TestTenantSettings_AnAddressIsInADomain(t *testing.T) {
	settings := TenantSettings{SignupMode: "domains", InviteScope: "domains", AllowedDomains: []string{"example.com", "Book.example"}}
	for address, want := range map[string]bool{
		"a@example.com": true, "a@Example.COM": true, "a@book.example": true, "a@BOOK.EXAMPLE": true,
		"a@boo\u212a.example": false, "a@mail.example.com": false, "a@notexample.com": false, "a@book.example.evil": false,
		"example.com": false, "no-at-sign": false, "a@example.com@elsewhere.example": false,
	} {
		if s, i := settings.AllowsSignup(address), settings.AllowsInviting(address); s != want || i != want {
			t.Errorf("%q: may sign up %v and be invited %v, want %v", address, s, i, want)
		}
	}
}

// Settings that contradict themselves are refused at the member at fault.
func TestTenantSettings_ContradictionsAreRefused(t *testing.T) {
	company := []string{"example.com"}
	for _, c := range []struct {
		settings TenantSettings
		field    string
	}{
		{TenantSettings{}, ""},
		{TenantSettings{AllowedDomains: company}, ""},
		{TenantSettings{SignupMode: "domains", InviteScope: "any", AllowedDomains: company}, ""},
		{TenantSettings{SignupMode: "open", InviteScope: "any"}, ""},
		{TenantSettings{SignupMode: "open", AllowedDomains: company}, "signup_mode"},
		{TenantSettings{SignupMode: "domains"}, "allowed_domains"},
		{TenantSettings{InviteScope: "domains"}, "allowed_domains"},
		{TenantSettings{SignupContact: "help@example.com"}, ""},
		{TenantSettings{SignupContact: "two\nlines"}, "signup_contact"},
	} {
		if field, detail := c.settings.problem(); field != c.field || (detail == "") != (field == "") {
			t.Errorf("%+v: problem at %q (%q), want %q", c.settings, field, detail, c.field)
		}
	}
	validate := validator.New()
	for _, s := range []TenantSettings{{SignupMode: "invite_only"}, {InviteScope: "none"}, {SignupContact: strings.Repeat("가", 201)}} {
		if validate.Struct(UpdateTenantRequest{Settings: &s}) == nil {
			t.Errorf("%+v was accepted", s)
		}
	}
}
