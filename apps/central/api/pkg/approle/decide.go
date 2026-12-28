package approle

import (
	"slices"
	"time"
)

// Why somebody may not. A caller acts on these: it has the person sign in
// again, or with a second factor.
const (
	ReasonNotPermitted  = "not_permitted"
	ReasonSignInTooOld  = "sign_in_too_old"
	ReasonSecondFactor  = "second_factor_needed"
	ReasonAccountKind   = "account_kind"
	ReasonActingForUser = "acting_for_user"
)

// clockSkew is how far ahead of this clock a sign-in may lie.
const clockSkew = time.Minute

// Facts are what a decision rests on beside the roles.
type Facts struct {
	// Automation is whether a program operates the account.
	Automation bool
	// SignedInAt is when the person proved who they are; zero is not known.
	SignedInAt time.Time
	// Methods are how (amr).
	Methods []string
	Now     time.Time
}

// unmet says which condition does not hold, or "". When several do not, it is
// the one whose cure comes last: signing in anew with a second factor cures an
// old sign-in too.
func (w *Condition) unmet(f Facts) string {
	if w == nil {
		return ""
	}
	if w.AccountKind != "" && (w.AccountKind == AccountAutomation) != f.Automation {
		return ReasonAccountKind
	}
	if w.MFA && !slices.Contains(f.Methods, "mfa") {
		return ReasonSecondFactor
	}
	if w.MaxAge != nil {
		age := f.Now.Sub(f.SignedInAt)
		if f.SignedInAt.IsZero() || age < -clockSkew || age > time.Duration(*w.MaxAge)*time.Second {
			return ReasonSignInTooOld
		}
	}
	return ""
}

// curable orders the reasons by how little the person has to do about them.
var curable = map[string]int{ReasonSignInTooOld: 3, ReasonSecondFactor: 2, ReasonAccountKind: 1, ReasonNotPermitted: 0}

// Decide says whether one of the roles allows the action on the type of
// resource, and when none does, why not: the reason that is easiest to cure.
func Decide(roles []Role, resource, action string, f Facts) (bool, string) {
	reason := ReasonNotPermitted
	for _, r := range roles {
		for _, p := range r.Permissions {
			if p.Resource != resource || p.Action != action {
				continue
			}
			unmet := p.When.unmet(f)
			if unmet == "" {
				return true, ""
			}
			if curable[unmet] > curable[reason] {
				reason = unmet
			}
		}
	}
	return false, reason
}
