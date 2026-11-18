package email

import (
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

func invitationMessage(locale, inviterName, tenantName, message, link string) (mail.Message, error) {
	return mail.Render("invitation", locale, map[string]any{
		"link": link, "inviterName": inviterName, "tenantName": tenantName, "message": message,
	})
}

// signInChangeMessage renders the notice of a change to how an account signs
// in. The time is told in UTC, to the minute, the same in every language.
func signInChangeMessage(locale, organization string, change SignInChange, provider string, at time.Time) (mail.Message, error) {
	vars := map[string]any{"organization": organization, "provider": provider, string(change): true}
	if !at.IsZero() {
		vars["at"] = at.UTC().Format("2006-01-02 15:04 UTC")
	}
	return mail.Render("signinchange", locale, vars)
}

func magicLinkMessage(locale, organization, link, code string, isNewUser bool) (mail.Message, error) {
	return mail.Render("magiclink", locale, map[string]any{
		"link": link, "organization": organization, "code": code, "newUser": isNewUser,
	})
}
