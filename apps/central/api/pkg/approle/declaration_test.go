package approle

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestADeclarationIsRefusedForWhatItMayNotHold(t *testing.T) {
	many := func(n int, of string) string {
		all := make([]string, n)
		for i := range all {
			all[i] = strings.ReplaceAll(of, "#", fmt.Sprint(i))
		}
		return strings.Join(all, ",")
	}
	for name, tc := range map[string]struct{ body, field string }{
		"no roles member":           {`{}`, "roles"},
		"not an object":             {`[]`, ""},
		"two documents":             {`{"roles":[]}{"roles":[]}`, "roles"},
		"a key with a space":        {`{"roles":[{"key":"a b"}]}`, "roles[0].key"},
		"an empty key":              {`{"roles":[{"key":""}]}`, "roles[0].key"},
		"keys apart in case":        {`{"roles":[{"key":"Editor"},{"key":"editor"}]}`, "roles[1].key"},
		"too many roles":            {`{"roles":[` + many(maxRoles+1, `{"key":"r#"}`) + `]}`, "roles"},
		"too many permissions":      {`{"roles":[{"key":"a","permissions":[` + many(maxPermissions+1, `{"resource":"o","action":"a#"}`) + `]}]}`, "roles[0].permissions"},
		"no resource":               {`{"roles":[{"key":"a","permissions":[{"action":"read"}]}]}`, "roles[0].permissions[0].resource"},
		"no action":                 {`{"roles":[{"key":"a","permissions":[{"resource":"order"}]}]}`, "roles[0].permissions[0].action"},
		"a condition nobody knows":  {`{"roles":[{"key":"a","permissions":[{"resource":"o","action":"r","when":{"department":"x"}}]}]}`, "roles"},
		"a max_age of nothing":      {`{"roles":[{"key":"a","permissions":[{"resource":"o","action":"r","when":{"max_age":0}}]}]}`, "roles[0].permissions[0].when.max_age"},
		"another kind of account":   {`{"roles":[{"key":"a","permissions":[{"resource":"o","action":"r","when":{"account_kind":"robot"}}]}]}`, "roles[0].permissions[0].when.account_kind"},
		"a condition of null":       {`{"roles":[{"key":"a","permissions":[{"resource":"o","action":"r","when":{"max_age":null}}]}]}`, "when.max_age"},
		"a condition left empty":    {`{"roles":[{"key":"a","permissions":[{"resource":"o","action":"r","when":{"account_kind":""}}]}]}`, "when.account_kind"},
		"a condition of wrong type": {`{"roles":[{"key":"a","permissions":[{"resource":"o","action":"r","when":{"mfa":"yes"}}]}]}`, ""},
	} {
		d, err := ParseDeclaration([]byte(tc.body))
		if err == nil {
			_, err = d.clean()
		}
		var refused *InvalidError
		if !errors.As(err, &refused) {
			t.Errorf("%s: %v, want it refused", name, err)
			continue
		}
		if tc.field != "" && refused.Field != tc.field {
			t.Errorf("%s: field = %q, want %q", name, refused.Field, tc.field)
		}
		if strings.Contains(refused.Reason, "Go ") {
			t.Errorf("%s: the reason speaks of the code: %s", name, refused.Reason)
		}
	}
}

func TestWhatADeclarationLeavesOutIsFilledIn(t *testing.T) {
	d, err := ParseDeclaration([]byte(`{"roles":[{"key":"viewer"},{"key":"editor","name":" Editor ","permissions":[{"resource":"order","action":"read","when":{}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	roles, err := d.clean()
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(roles)
	want := `[{"key":"viewer","name":"viewer","description":"","permissions":[]},{"key":"editor","name":"Editor","description":"","permissions":[{"resource":"order","action":"read"}]}]`
	if string(got) != want {
		t.Errorf("cleaned to\n%s\nwant\n%s", got, want)
	}
}
