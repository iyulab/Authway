package email

import (
	"strconv"
	"time"

	"authway/packages/mail"
)

// The messages themselves are files every Authway implementation renders
// (packages/mail); these name each message's values.

func verificationMessage(locale, organization, link string) (mail.Message, error) {
	return mail.Render("verification", locale, map[string]any{"link": link, "organization": organization})
}

func resetMessage(locale, organization, link string) (mail.Message, error) {
	return mail.Render("reset", locale, map[string]any{"link": link, "organization": organization})
}

func invitationMessage(locale, inviterName, tenantName, message, link string, approved bool) (mail.Message, error) {
	return mail.Render("invitation", locale, map[string]any{
		"link": link, "inviterName": inviterName, "tenantName": tenantName, "message": message,
		// The person asked for the account: the mail says how to finish.
		"signUp": approved, "approved": approved,
	})
}

func signupRequestsMessage(locale, organization, link string, waiting int, full bool) (mail.Message, error) {
	return mail.Render("signuprequests", locale, map[string]any{
		"link": link, "organization": organization, "waiting": strconv.Itoa(waiting), "full": full,
	})
}

// signInChangeMessage renders the notice of a change to how an account signs
// in. The time is told in UTC, to the minute, the same in every language.
func signInChangeMessage(locale, organization string, change SignInChange, provider string, at time.Time) (mail.Message, error) {
	vars := map[string]any{"organization": organization, "provider": provider, string(change): true}
	if !at.IsZero() {
		vars["at"] = toTheMinute(at)
	}
	return mail.Render("signinchange", locale, vars)
}

func magicLinkMessage(locale, organization, link, code string, isNewUser bool) (mail.Message, error) {
	return mail.Render("magiclink", locale, map[string]any{
		"link": link, "organization": organization, "code": code, "newUser": isNewUser,
	})
}

func addressCodeMessage(locale, organization, code string) (mail.Message, error) {
	return mail.Render("addresscode", locale, map[string]any{"organization": organization, "code": code})
}

func addressTakenMessage(locale, organization string) (mail.Message, error) {
	return mail.Render("addresstaken", locale, map[string]any{"organization": organization})
}

func addressChangedMessage(locale, organization, link string, at, until time.Time) (mail.Message, error) {
	return mail.Render("addresschanged", locale, map[string]any{
		"link": link, "organization": organization, "at": toTheMinute(at), "until": toTheMinute(until),
	})
}

func addressMovedMessage(locale, organization string, at time.Time) (mail.Message, error) {
	return mail.Render("addressmoved", locale, map[string]any{"organization": organization, "at": toTheMinute(at)})
}

// toTheMinute writes a time the same in every language.
func toTheMinute(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
