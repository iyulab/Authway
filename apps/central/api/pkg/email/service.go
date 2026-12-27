package email

import (
	"fmt"
	"strings"
	"time"

	"authway/packages/mail"
	"go.uber.org/zap"
)

// Service sends Authway's mail through any SMTP server — the standard way a
// deployment hands mail over, with no particular mail service assumed.
type Service struct {
	transport smtpTransport
	fromEmail string
	fromName  string
	logger    *zap.Logger
}

// Config is how to reach the SMTP server and whom the mail is from.
type Config struct {
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string // empty: the server is not asked to authenticate
	SMTPPassword string
	// SMTPSecurity is one of SMTPSecurityAuto, SMTPSecurityTLS,
	// SMTPSecurityStartTLS and SMTPSecurityNone.
	SMTPSecurity string
	FromEmail    string
	FromName     string
}

// NewService creates a new email service
func NewService(config Config, logger *zap.Logger) *Service {
	return &Service{
		transport: smtpTransport{
			host:     config.SMTPHost,
			port:     config.SMTPPort,
			username: config.SMTPUsername,
			password: config.SMTPPassword,
			security: config.SMTPSecurity,
		},
		fromEmail: config.FromEmail,
		fromName:  config.FromName,
		logger:    logger,
	}
}

// SendVerificationEmail sends an email verification link
func (s *Service) SendVerificationEmail(toEmail, locale, organization, linkURL string) error {
	return s.send(toEmail)(verificationMessage(locale, organization, linkURL))
}

// SendPasswordResetEmail sends a password reset link
func (s *Service) SendPasswordResetEmail(toEmail, locale, organization, linkURL string) error {
	return s.send(toEmail)(resetMessage(locale, organization, linkURL))
}

// SendInvitationEmail sends a tenant invitation link via SMTP
func (s *Service) SendInvitationEmail(toEmail, locale, inviterName, tenantName, message, inviteURL string, approved bool) error {
	return s.send(toEmail)(invitationMessage(locale, inviterName, tenantName, message, inviteURL, approved))
}

// SendSignupRequestsEmail tells one who answers them that sign-up requests wait.
func (s *Service) SendSignupRequestsEmail(toEmail, locale, organization, link string, waiting int, full bool) error {
	return s.send(toEmail)(signupRequestsMessage(locale, organization, link, waiting, full))
}

// SendMagicLinkEmail sends a passwordless magic link via SMTP
func (s *Service) SendMagicLinkEmail(toEmail, locale, organization, linkURL, code string, isNewUser bool) error {
	return s.send(toEmail)(magicLinkMessage(locale, organization, linkURL, code, isNewUser))
}

// SendSignInChangeEmail tells the owner that how the account signs in changed.
func (s *Service) SendSignInChangeEmail(toEmail, locale, organization string, change SignInChange, provider string, at time.Time) error {
	return s.send(toEmail)(signInChangeMessage(locale, organization, change, provider, at))
}

// SendAddressCodeEmail sends the code that moves an account to toEmail.
func (s *Service) SendAddressCodeEmail(toEmail, locale, organization, code string) error {
	return s.send(toEmail)(addressCodeMessage(locale, organization, code))
}

// SendAddressTakenEmail tells the owner of an address that it has an account.
func (s *Service) SendAddressTakenEmail(toEmail, locale, organization string) error {
	return s.send(toEmail)(addressTakenMessage(locale, organization))
}

// SendAddressChangedEmail tells the address an account moved away from.
func (s *Service) SendAddressChangedEmail(toEmail, locale, organization, undoURL string, at, until time.Time) error {
	return s.send(toEmail)(addressChangedMessage(locale, organization, undoURL, at, until))
}

// SendAddressMovedEmail tells it of a change an administrator had proposed.
func (s *Service) SendAddressMovedEmail(toEmail, locale, organization string, at time.Time) error {
	return s.send(toEmail)(addressMovedMessage(locale, organization, at))
}

// send sends a rendered message to `to`; a message that failed to render is
// not sent.
func (s *Service) send(to string) func(mail.Message, error) error {
	return func(m mail.Message, err error) error {
		if err != nil {
			return err
		}
		return s.sendEmail(to, m)
	}
}

// sendEmail sends an email via SMTP. A failure worth trying again wraps
// ErrTransient (Async retries it).
func (s *Service) sendEmail(to string, m mail.Message) error {
	message, err := smtpMessage(s.fromName, s.fromEmail, to, m, time.Now())
	if err != nil {
		return err
	}
	if err := s.transport.send(s.fromEmail, to, message); err != nil {
		return fmt.Errorf("failed to send email: %w", err)
	}
	s.logger.Info("Email sent", zap.String("to", to), zap.String("subject", m.Subject))
	return nil
}

// ValidateEmail performs basic email validation
func ValidateEmail(email string) bool {
	email = strings.TrimSpace(email)
	if len(email) < 3 || len(email) > 254 {
		return false
	}
	if !strings.Contains(email, "@") {
		return false
	}
	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		return false
	}
	if len(parts[0]) < 1 || len(parts[1]) < 3 {
		return false
	}
	return strings.Contains(parts[1], ".")
}
