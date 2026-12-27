package email

import "time"

// EmailService interface defines email operations
type EmailService interface {
	// organization is the name of the tenant the account belongs to: one
	// address can have accounts in several, and the mail says which one it is
	// about. "" leaves it out.
	//
	// locale is the language of the message: a language tag or an
	// Accept-Language value (mail.Negotiate reads it); "" is the default.
	//
	// linkURL is the page the mail leads to, with its token: the caller builds
	// it (package maillink), because it depends on the application the mail was
	// asked from.
	SendVerificationEmail(toEmail, locale, organization, linkURL string) error
	SendPasswordResetEmail(toEmail, locale, organization, linkURL string) error
	// approved says the invitation answers the person's own sign-up request.
	SendInvitationEmail(toEmail, locale, inviterName, tenantName, message, inviteURL string, approved bool) error
	// SendSignupRequestsEmail tells one of those who answer them that waiting
	// people asked for an account; full says no more are taken until some are
	// answered. link opens where they are answered.
	SendSignupRequestsEmail(toEmail, locale, organization, link string, waiting int, full bool) error
	SendMagicLinkEmail(toEmail, locale, organization, linkURL, code string, isNewUser bool) error
	// SendAddressCodeEmail sends the code that moves an account to toEmail.
	SendAddressCodeEmail(toEmail, locale, organization, code string) error
	// SendAddressTakenEmail tells the owner of an address someone asked to
	// move their account to that it has an account already.
	SendAddressTakenEmail(toEmail, locale, organization string) error
	// SendAddressChangedEmail tells the address an account moved away from,
	// with a link that undoes it until until.
	SendAddressChangedEmail(toEmail, locale, organization, undoURL string, at, until time.Time) error
	// SendAddressMovedEmail tells it of a change an administrator had proposed,
	// which has no undo.
	SendAddressMovedEmail(toEmail, locale, organization string, at time.Time) error
	// SendSignInChangeEmail tells the account's owner that how the account
	// signs in changed. It carries no link and no secret: what changed, when,
	// and what to do if the owner did not do it. provider names the provider
	// of a connected account, for the changes that are about one, and may be "".
	SendSignInChangeEmail(toEmail, locale, organization string, change SignInChange, provider string, at time.Time) error
}

// SignInChange is a change to how an account signs in. Its value is the name
// of the boolean packages/mail's signinchange message reads.
type SignInChange string

const (
	ChangePasswordChanged   SignInChange = "passwordChanged"
	ChangePasswordAdded     SignInChange = "passwordAdded"
	ChangePasswordReset     SignInChange = "passwordReset"
	ChangePasskeyAdded      SignInChange = "passkeyAdded"
	ChangePasskeyRemoved    SignInChange = "passkeyRemoved"
	ChangeTwoStepOn         SignInChange = "twoStepOn"
	ChangeTwoStepOff        SignInChange = "twoStepOff"
	ChangeConnectionAdded   SignInChange = "connectionAdded"
	ChangeConnectionRemoved SignInChange = "connectionRemoved"
	// The mailbox proved an address nobody had proved: ways in added before
	// were removed.
	ChangeEarlierWaysRemoved SignInChange = "earlierWaysRemoved"
)
