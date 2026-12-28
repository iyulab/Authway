package approle

import (
	"testing"
	"time"
)

func TestARoleAllowsOnlyWithEveryConditionMet(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ten := 600
	editor := Role{Key: "editor", Permissions: []Permission{
		{Resource: "order", Action: "read"},
		{Resource: "order", Action: "approve", When: &Condition{MFA: true, MaxAge: &ten}},
		{Resource: "order", Action: "export", When: &Condition{AccountKind: AccountPerson}},
		{Resource: "order", Action: "sync", When: &Condition{AccountKind: AccountAutomation}},
	}}
	// A second role that allows the same under less.
	clerk := Role{Key: "clerk", Permissions: []Permission{{Resource: "order", Action: "approve", When: &Condition{MaxAge: &ten}}}}
	ago := func(d time.Duration) time.Time { return now.Add(-d) }

	for name, tc := range map[string]struct {
		roles            []Role
		resource, action string
		facts            Facts
		want             bool
		reason           string
	}{
		"no role":                      {nil, "order", "read", Facts{}, false, ReasonNotPermitted},
		"without a condition":          {[]Role{editor}, "order", "read", Facts{}, true, ""},
		"another action":               {[]Role{editor}, "order", "delete", Facts{}, false, ReasonNotPermitted},
		"another resource":             {[]Role{editor}, "invoice", "read", Facts{}, false, ReasonNotPermitted},
		"in another case":              {[]Role{editor}, "Order", "read", Facts{}, false, ReasonNotPermitted},
		"both met":                     {[]Role{editor}, "order", "approve", Facts{SignedInAt: ago(time.Minute), Methods: []string{"pwd", "otp", "mfa"}}, true, ""},
		"at the very end":              {[]Role{editor}, "order", "approve", Facts{SignedInAt: ago(10 * time.Minute), Methods: []string{"mfa"}}, true, ""},
		"a second too late":            {[]Role{editor}, "order", "approve", Facts{SignedInAt: ago(10*time.Minute + time.Second), Methods: []string{"mfa"}}, false, ReasonSignInTooOld},
		"no second factor":             {[]Role{editor}, "order", "approve", Facts{SignedInAt: ago(time.Minute), Methods: []string{"pwd"}}, false, ReasonSecondFactor},
		"neither":                      {[]Role{editor}, "order", "approve", Facts{}, false, ReasonSecondFactor},
		"a time nobody knows":          {[]Role{editor}, "order", "approve", Facts{Methods: []string{"mfa"}}, false, ReasonSignInTooOld},
		"a time to come":               {[]Role{editor}, "order", "approve", Facts{SignedInAt: ago(-2 * time.Minute), Methods: []string{"mfa"}}, false, ReasonSignInTooOld},
		"clocks a little apart":        {[]Role{editor}, "order", "approve", Facts{SignedInAt: ago(-30 * time.Second), Methods: []string{"mfa"}}, true, ""},
		"another role asks for less":   {[]Role{editor, clerk}, "order", "approve", Facts{SignedInAt: ago(time.Minute)}, true, ""},
		"the easier cure of two":       {[]Role{editor, clerk}, "order", "approve", Facts{SignedInAt: ago(time.Hour)}, false, ReasonSignInTooOld},
		"a program where people may":   {[]Role{editor}, "order", "export", Facts{Automation: true}, false, ReasonAccountKind},
		"a person where programs may":  {[]Role{editor}, "order", "sync", Facts{}, false, ReasonAccountKind},
		"a program where programs may": {[]Role{editor}, "order", "sync", Facts{Automation: true}, true, ""},
	} {
		tc.facts.Now = now
		got, reason := Decide(tc.roles, tc.resource, tc.action, tc.facts)
		if got != tc.want || reason != tc.reason {
			t.Errorf("%s: %v %q, want %v %q", name, got, reason, tc.want, tc.reason)
		}
	}
}
