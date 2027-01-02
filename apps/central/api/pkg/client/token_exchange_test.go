package client

import "testing"

func TestValidateTokenExchange(t *testing.T) {
	own := []string{"https://a.example.com"}
	grant := []string{TokenExchangeGrant}
	for name, tc := range map[string]struct {
		servers []string
		public  bool
		grants  []string
		another bool
		code    string
	}{
		"none named":                  {nil, true, nil, true, ""},
		"an administrator's":          {own, false, grant, false, ""},
		"public":                      {own, true, grant, false, "exchanges_tokens_for_without_grant"},
		"without the grant":           {own, false, []string{"authorization_code"}, false, "exchanges_tokens_for_without_grant"},
		"registered by somebody else": {own, false, grant, true, "exchanges_tokens_for_not_allowed"},
		"no identifier":               {[]string{""}, false, grant, false, "invalid_audience"},
	} {
		refused := validateTokenExchange(tc.servers, tc.public, tc.grants, tc.another)
		code := ""
		if refused != nil {
			code = refused.Code
			if refused.Field != "exchanges_tokens_for" {
				t.Errorf("%s: field %q", name, refused.Field)
			}
		}
		if code != tc.code {
			t.Errorf("%s: %q, want %q", name, code, tc.code)
		}
	}
}
