package handler

import (
	"slices"
	"strings"
)

// signInMethod is a way a user proves who they are: the name the audit log
// records it under, and the Authentication Method Reference values (the amr
// claim of the ID token) that tell a relying party the same thing.
//
// The values are those of RFC 8176 where one applies: pwd, otp, and mfa when
// more than one factor was used. It registers none for an emailed link or
// for another identity provider; those are "email" and "fed".
type signInMethod struct {
	audit string
	amr   []string
	// provider names the identity provider of a sign-in through one.
	provider string
}

var (
	byPassword    = signInMethod{audit: "password", amr: []string{"pwd"}}
	byEmailedLink = signInMethod{audit: "magic_link", amr: []string{"email"}}
	// byPasskey: the device's key proved possession (hwk) and the device
	// verified the user - a PIN, a fingerprint - before it signed (mfa): the
	// ceremony requires both, so the sign-in is multi-factor in itself.
	byPasskey = signInMethod{audit: "passkey", amr: []string{"hwk", "mfa"}}
	// byTicket: a single-use ticket an administrator or the tenant's service
	// credential asked for (see accounts-without-mail in dev-docs).
	byTicket = signInMethod{audit: "ticket", amr: []string{"ticket"}}
	// byChoice: a test account chosen on the login screen of a development
	// installation (see test-accounts in dev-docs). Nothing was proved.
	byChoice = signInMethod{audit: "test", amr: []string{"test"}}
)

// isTicket reports whether m began with a sign-in ticket, a second factor
// after it included.
func (m signInMethod) isTicket() bool {
	return m.audit == byTicket.audit || strings.HasPrefix(m.audit, byTicket.audit+"+")
}

// byProvider is a sign-in through another identity provider.
func byProvider(provider string) signInMethod {
	return signInMethod{audit: "social", amr: []string{"fed"}, provider: provider}
}

// withTOTP is m followed by a code from the user's authenticator app.
func (m signInMethod) withTOTP() signInMethod {
	return m.followedBy("totp", "otp", "mfa")
}

// withRecoveryCode is m followed by one of the user's recovery codes.
func (m signInMethod) withRecoveryCode() signInMethod {
	return m.followedBy("recovery_code", "mfa")
}

func (m signInMethod) followedBy(second string, amr ...string) signInMethod {
	// A value is listed once: a second factor after a passkey adds otp, and
	// mfa is already there.
	joined := append([]string{}, m.amr...)
	for _, v := range amr {
		if !slices.Contains(joined, v) {
			joined = append(joined, v)
		}
	}
	return signInMethod{
		audit:    m.audit + "+" + second,
		amr:      joined,
		provider: m.provider,
	}
}

// details is what the audit log records about a completed sign-in by m: the
// same fields whichever handler finished it. The flow id is not among them: it
// identifies a sign-in in progress, and the log is kept and read.
func (m signInMethod) details(keepSignedIn bool) map[string]any {
	d := map[string]any{
		"remember": keepSignedIn,
		"method":   m.audit,
	}
	if m.provider != "" {
		d["provider"] = m.provider
	}
	return d
}

// firstFactor is the method a parked sign-in recorded as its first one. A
// sign-in parked before the method was recorded came in by password — the
// only way to reach the second step at the time.
func firstFactor(audit, provider string) signInMethod {
	switch audit {
	case byEmailedLink.audit:
		return byEmailedLink
	case byPasskey.audit:
		return byPasskey
	case byTicket.audit:
		return byTicket
	case byChoice.audit:
		return byChoice
	case "social":
		return byProvider(provider)
	default:
		return byPassword
	}
}
