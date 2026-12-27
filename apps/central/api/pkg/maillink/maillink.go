// Package maillink builds the URLs Authway puts in outgoing mail.
//
// Every one of these is opened by a human in a browser, so they must point at
// the auth UI — never at this API. Two ways this goes wrong: building the links
// from the API's own base URL (every one of them 404s), and naming an API route
// the UI does not serve.
//
// Centralising them means the route shape is stated once and can be checked
// against the UI's router — see maillink_test.go.
package maillink

import (
	"fmt"
	"net/url"
)

// Paths mirror the client-side routes declared in
// apps/branding/auth-ui/src/App.tsx. Changing one without changing the other
// breaks mail delivery silently, so the contract test pins them together.
const (
	PathInvitationAccept = "/invitation/accept"
	PathMagicLink        = "/magic-link"
	PathVerifyEmail      = "/verify-email"
	PathResetPassword    = "/reset-password"
	PathUndoEmailChange  = "/undo-email-change"
)

// AllPaths is what the deploy-time and contract checks iterate over.
func AllPaths() []string {
	return []string{PathInvitationAccept, PathMagicLink, PathVerifyEmail, PathResetPassword, PathUndoEmailChange}
}

func withToken(frontendURL, path, token string) string {
	return fmt.Sprintf("%s%s?token=%s", frontendURL, path, url.QueryEscape(token))
}

// InvitationAccept is where an invited person lands to create their account.
func InvitationAccept(frontendURL, token string) string {
	return withToken(frontendURL, PathInvitationAccept, token)
}

// MagicLink is a login factor: the page POSTs the token back to the API. The
// link also carries the code the email shows, so that a page opened on another
// device than the one signing in can show the code to type there.
func MagicLink(frontendURL, token, code string) string {
	return withToken(frontendURL, PathMagicLink, token) + "&code=" + url.QueryEscape(code)
}

// VerifyEmail confirms ownership of an address. clientID is the application the
// mail was asked from, or "" (see askedFrom).
func VerifyEmail(frontendURL, token, clientID string) string {
	return withToken(frontendURL, PathVerifyEmail, token) + askedFrom(clientID)
}

// ResetPassword opens the set-a-new-password form. clientID is the application
// the mail was asked from, or "" (see askedFrom).
func ResetPassword(frontendURL, token, clientID string) string {
	return withToken(frontendURL, PathResetPassword, token) + askedFrom(clientID)
}

// UndoEmailChange opens the page that puts an account back at the address the
// mail went to.
func UndoEmailChange(frontendURL, token string) string {
	return withToken(frontendURL, PathUndoEmailChange, token)
}

// askedFrom names the application in a link, so that the page can ask for
// another mail when the link no longer works. An address may have an account in
// several tenants, and only the application tells which one is meant.
func askedFrom(clientID string) string {
	if clientID == "" {
		return ""
	}
	return "&client_id=" + url.QueryEscape(clientID)
}
