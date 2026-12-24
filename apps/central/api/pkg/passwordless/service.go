package passwordless

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"strings"
	"time"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/crypto"
	"authway/apps/central/api/pkg/emailaddr"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/maillink"
	"authway/apps/central/api/pkg/tokenhash"
	"authway/apps/central/api/pkg/user"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// EmailSender interface for sending emails
type EmailSender interface {
	// code is the link's code as the reader types it (XXXX-XXXX).
	// locale is the language of the message (a tag or an Accept-Language value).
	SendMagicLinkEmail(toEmail, locale, organization, linkURL, code string, isNewUser bool) error
}

// InvitationGate says whether a magic-link sign-in may create a new account
// for (tenantID, email) — invited, or one the tenant lets sign up — or makes a
// request of it.
//
// Onboarding is invitation-only by default (decision D-a/B), but this
// endpoint is public and unauthenticated: without a gate, anyone who knows a
// tenant id could send themselves a magic link and be provisioned into that
// tenant on verify — i.e. public self-registration under another name. A
// tenant may let in the people of its email domains, or anyone
// (tenant.TenantSettings.Signup); every other tenant keeps the invite-only default, and because invitations are keyed on
// (tenant_id, email), that default also closes the arbitrary-tenant_id hole:
// an attacker-chosen tenant has no matching invitation.
type InvitationGate interface {
	Admits(tenantID uuid.UUID, email string) (invitation.Admission, error)
	// Joined closes the open invitations of an address whose account was made.
	Joined(tenantID, userID uuid.UUID, email string) error
}

// ErrAwaitsApproval is returned, with the link, by a verification that proved the
// address of someone who has no account in a tenant whose administrators look
// at each person first. The link is used up; the caller makes the request.
var ErrAwaitsApproval = apierror.NewPublic("an administrator has to approve this address first")

// Service provides passwordless authentication functionality
type Service interface {
	// SendMagicLink emails a link that signs email in to loginFlow. An
	// address that may not sign in gets the same answer and no link.
	// locale is the language of the email (a tag or an Accept-Language value).
	// linkHost is the host the link opens at, "" for the deployment's screen.
	SendMagicLink(tenantID uuid.UUID, email, loginFlow, ipAddress, userAgent, locale, linkHost string) (*MagicLinkResponse, error)
	// VerifyMagicLink consumes the token: it marks the link used and may
	// provision a user. It is not idempotent and must never back a GET.
	VerifyMagicLink(token string) (*MagicLink, *user.User, error)
	// VerifyMagicLinkCode does what VerifyMagicLink does, for the code the
	// email carries instead of the link — typed into the screen that started
	// loginFlow. Wrong codes are counted; after maxCodeAttempts the codes of
	// that sign-in's links stop working.
	VerifyMagicLinkCode(loginFlow, code string) (*MagicLink, *user.User, error)
	// InspectMagicLink reports whether a token is currently redeemable without
	// consuming it or touching any user state.
	InspectMagicLink(token string) (*MagicLink, error)
	CleanupExpired() (int64, error)
}

// FirstProof hands an account whose address nobody had proved to the mailbox
// that just proved it. It returns the account as it is afterwards and whether
// ways in added before were removed. An error leaves the sign-in undone.
type FirstProof func(u *user.User) (after *user.User, removed bool, err error)

type service struct {
	firstProof  FirstProof
	db          *gorm.DB
	userService user.Service
	invitations InvitationGate
	emailSender EmailSender
	logger      *zap.Logger
	frontendURL string
	codes       crypto.Cipher
	tokenExpiry time.Duration
	// organization names a tenant in the mail ("" when it cannot).
	organization func(tenantID uuid.UUID) string
}

// NewService wires the passwordless flow. invitations must not be nil — a nil
// gate is treated as "provisioning denied" rather than "no policy", so a wiring
// mistake fails closed instead of silently restoring self-registration. codes
// seals each link's code at rest (the at-rest cipher). firstProof settles an
// existing account whose address a link is the first to prove.
func NewService(db *gorm.DB, userService user.Service, invitations InvitationGate, emailSender EmailSender, logger *zap.Logger, frontendURL string, codes crypto.Cipher, organization func(tenantID uuid.UUID) string, firstProof FirstProof) Service {
	return &service{
		firstProof:  firstProof,
		db:          db,
		userService: userService,
		invitations: invitations,
		emailSender: emailSender,
		logger:      logger,
		frontendURL: frontendURL,
		codes:       codes,
		tokenExpiry: 15 * time.Minute,

		organization: organization,
	}
}

func generateToken() (string, error) {
	return tokenhash.Generate()
}

// A link's code: eight letters from an alphabet without vowels (no words, and
// nothing that reads as another letter or a digit) — the shape RFC 8628 §6.1
// recommends for codes people type, and the one the device sign-in uses.
const (
	codeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	codeLength   = 8
	// maxCodeAttempts wrong codes end the codes of a sign-in's links.
	maxCodeAttempts = 5
	// At most maxLinksPerMailbox links go to one address in mailboxWindow.
	maxLinksPerMailbox = 5
	mailboxWindow      = 15 * time.Minute
)

func generateCode() (string, error) {
	b := make([]byte, codeLength)
	limit := big.NewInt(int64(len(codeAlphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		b[i] = codeAlphabet[n.Int64()]
	}
	return string(b), nil
}

// normalizeCode reads a code as typed: any case, with or without the hyphen
// or spaces.
func normalizeCode(typed string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(typed) {
		if r != '-' && r != ' ' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// displayCode is how the email shows a code: XXXX-XXXX.
func displayCode(code string) string {
	return code[:4] + "-" + code[4:]
}

var errInvalidCode = apierror.NewPublic("this code is not valid; check it, or ask for a new email")

// organizationOf is the tenant's name for a mail, or "" without one.
func (s *service) organizationOf(tenantID uuid.UUID) string {
	if s.organization == nil {
		return ""
	}
	return s.organization(tenantID)
}

// admits says what a sign-in by this address, which has no account, comes to.
// It fails closed on a missing gate or a lookup error: the safe answer to "is
// this address allowed in?" is no.
func (s *service) admits(tenantID uuid.UUID, email string) invitation.Admission {
	if s.invitations == nil {
		s.logger.Error("Invitation gate not wired; denying magic-link provisioning")
		return invitation.NotAdmitted
	}
	admission, err := s.invitations.Admits(tenantID, email)
	if err != nil {
		s.logger.Error("Provisioning check failed; denying provisioning", zap.Error(err))
		return invitation.NotAdmitted
	}
	return admission
}

func (s *service) SendMagicLink(tenantID uuid.UUID, email, loginFlow, ipAddress, userAgent, locale, linkHost string) (*MagicLinkResponse, error) {
	email = emailaddr.Normalize(email)
	token, err := generateToken()
	if err != nil {
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}
	code, err := generateCode()
	if err != nil {
		return nil, fmt.Errorf("failed to generate code: %w", err)
	}
	sealedCode, err := s.codes.Encrypt(code)
	if err != nil {
		return nil, fmt.Errorf("failed to seal code: %w", err)
	}
	expiresAt := time.Now().Add(s.tokenExpiry)
	tokenType := TokenTypeLogin
	if existing, err := s.userService.GetByEmailAndTenant(tenantID, email); err == nil && (!existing.Active || !existing.IsPerson()) {
		// A suspended account, or one that is not a person's, could not sign in with the link; it is sent
		// nothing, and the answer is the one every address gets.
		s.logger.Warn("Magic link suppressed for an account it could not sign in to",
			zap.String("user_id", existing.ID.String()), zap.String("tenant_id", tenantID.String()))
		return &MagicLinkResponse{
			Message:   "Magic link sent to your email",
			ExpiresAt: expiresAt,
		}, nil
	} else if err != nil {
		// No user yet — this link would provision one, or prove the address of
		// someone an administrator looks at first; the tenant decides whose.
		if s.admits(tenantID, email) == invitation.NotAdmitted {
			// Deliberately indistinguishable from success: a differing response
			// would turn this public endpoint into a membership oracle. No link
			// is created, so there is nothing to verify later.
			s.logger.Warn("Magic link suppressed for uninvited address",
				zap.String("email", email), zap.String("tenant_id", tenantID.String()))
			return &MagicLinkResponse{
				Message:   "Magic link sent to your email",
				ExpiresAt: expiresAt,
			}, nil
		}
		tokenType = TokenTypeRegister
	}
	// A mailbox gets a few links at a time, however many network addresses ask
	// for them. Past that no link is made and the answer stays the same — a
	// refusal would tell that the address can sign in, since an address that
	// cannot never has links to count.
	var recent int64
	if err := s.db.Model(&MagicLink{}).
		Where("tenant_id = ? AND email = ? AND created_at > ?", tenantID, email, time.Now().Add(-mailboxWindow)).
		Count(&recent).Error; err != nil {
		return nil, fmt.Errorf("failed to count recent links: %w", err)
	}
	if recent >= maxLinksPerMailbox {
		s.logger.Warn("Magic link suppressed: too many for this address",
			zap.String("email", email), zap.String("tenant_id", tenantID.String()))
		return &MagicLinkResponse{
			Message:   "Magic link sent to your email",
			ExpiresAt: expiresAt,
		}, nil
	}
	magicLink := &MagicLink{
		TenantID:   tenantID,
		Email:      email,
		TokenHash:  tokenhash.Hash(token),
		TokenType:  tokenType,
		LoginFlow:  loginFlow,
		LinkHost:   linkHost,
		CodeSealed: sealedCode,
		IPAddress:  ipAddress,
		UserAgent:  userAgent,
		ExpiresAt:  expiresAt,
	}
	if err := s.db.Create(magicLink).Error; err != nil {
		return nil, fmt.Errorf("failed to create magic link: %w", err)
	}
	// frontendURL is the auth UI, not the API — this link is opened by a
	// human, and the page redeems the token only when they confirm.
	base := s.frontendURL
	if linkHost != "" {
		base = "https://" + linkHost
	}
	linkURL := maillink.MagicLink(base, token, displayCode(code))
	if s.emailSender != nil {
		isNewUser := tokenType == TokenTypeRegister
		// A link that could not be handed to the sender gets the same answer
		// as one that was: the answer must not depend on the address.
		if err := s.emailSender.SendMagicLinkEmail(email, locale, s.organizationOf(tenantID), linkURL, displayCode(code), isNewUser); err != nil {
			s.logger.Error("Failed to send magic link email", zap.Error(err), zap.String("email", email))
		}
	}
	s.logger.Info("Magic link sent", zap.String("email", email), zap.String("token_type", string(tokenType)), zap.String("tenant_id", tenantID.String()))
	return &MagicLinkResponse{
		Message:   "Magic link sent to your email",
		ExpiresAt: expiresAt,
	}, nil
}

func (s *service) InspectMagicLink(token string) (*MagicLink, error) {
	var magicLink MagicLink
	if err := s.db.Where("token_hash = ?", tokenhash.Hash(token)).First(&magicLink).Error; err != nil {
		return nil, apierror.NewPublic("invalid or expired token")
	}
	if magicLink.IsExpired() {
		return nil, apierror.NewPublic("magic link has expired")
	}
	if magicLink.IsUsed() {
		return nil, apierror.NewPublic("magic link has already been used")
	}
	return &magicLink, nil
}

func (s *service) VerifyMagicLink(token string) (*MagicLink, *user.User, error) {
	// Claim the token with a single conditional UPDATE. Read-then-write let two
	// concurrent requests both pass the "not used" check and both redeem the
	// same link; here exactly one UPDATE can match, and the loser sees the same
	// error as any stale token.
	now := time.Now()
	claim := s.db.Model(&MagicLink{}).
		Where("token_hash = ? AND used_at IS NULL AND expires_at > ?", tokenhash.Hash(token), now).
		Update("used_at", now)
	if claim.Error != nil {
		return nil, nil, fmt.Errorf("failed to mark token as used: %w", claim.Error)
	}
	if claim.RowsAffected == 0 {
		return nil, nil, apierror.NewPublic("invalid, expired or already used token")
	}

	var magicLink MagicLink
	if err := s.db.Where("token_hash = ?", tokenhash.Hash(token)).First(&magicLink).Error; err != nil {
		return nil, nil, apierror.NewPublic("invalid or expired token")
	}
	return s.signIn(&magicLink)
}

func (s *service) VerifyMagicLinkCode(loginFlow, code string) (*MagicLink, *user.User, error) {
	typed := normalizeCode(code)
	now := time.Now()
	live := func() *gorm.DB {
		return s.db.Model(&MagicLink{}).
			Where("login_flow = ? AND used_at IS NULL AND expires_at > ? AND code_sealed <> ''", loginFlow, now)
	}

	if len(typed) == codeLength {
		var candidates []MagicLink
		if err := live().Where("code_attempts < ?", maxCodeAttempts).Find(&candidates).Error; err != nil {
			return nil, nil, fmt.Errorf("failed to look up the sign-in's links: %w", err)
		}
		for i := range candidates {
			stored, err := s.codes.Decrypt(candidates[i].CodeSealed)
			if err != nil || subtle.ConstantTimeCompare([]byte(stored), []byte(typed)) != 1 {
				continue
			}
			// Claimed by a single conditional UPDATE, like the link: of two
			// requests with the right code exactly one signs in.
			claim := s.db.Model(&MagicLink{}).
				Where("id = ? AND used_at IS NULL AND expires_at > ? AND code_attempts < ?", candidates[i].ID, now, maxCodeAttempts).
				Update("used_at", now)
			if claim.Error != nil {
				return nil, nil, fmt.Errorf("failed to mark the link as used: %w", claim.Error)
			}
			if claim.RowsAffected == 1 {
				return s.signIn(&candidates[i])
			}
			break
		}
	}

	if err := live().Update("code_attempts", gorm.Expr("code_attempts + 1")).Error; err != nil {
		s.logger.Error("Failed to count a wrong sign-in code", zap.Error(err))
	}
	return nil, nil, errInvalidCode
}

// signIn finds — or, for an invited address, creates — the user a redeemed
// link signs in.
func (s *service) signIn(magicLink *MagicLink) (*MagicLink, *user.User, error) {
	var u *user.User
	var err error
	u, err = s.userService.GetByEmailAndTenant(magicLink.TenantID, magicLink.Email)
	if err != nil {
		// Re-check at the moment of creation, not just at send time: the
		// invitation may have been revoked or expired in between, and the link
		// itself is not proof of eligibility.
		switch s.admits(magicLink.TenantID, magicLink.Email) {
		case invitation.Admitted:
		case invitation.ByApproval:
			return magicLink, nil, ErrAwaitsApproval
		default:
			return nil, nil, apierror.NewPublic("no account for this address; ask an administrator for an invitation")
		}
		createReq := &user.CreateUserRequest{
			Email:    magicLink.Email,
			Password: "",
			Name:     "",
		}
		u, err = s.userService.Create(magicLink.TenantID, createReq)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create user: %w", err)
		}
		if err := s.markEmailVerified(u); err != nil {
			return nil, nil, err
		}
		// The person is in either way; an invitation left open only expires later.
		if err := s.invitations.Joined(magicLink.TenantID, u.ID, magicLink.Email); err != nil {
			s.logger.Error("An invitation stays open after its person joined", zap.String("user_id", u.ID.String()), zap.Error(err))
		}
		s.logger.Info("Created user via magic link", zap.String("user_id", u.ID.String()), zap.String("email", u.Email))
	} else {
		// An account the link cannot sign in to (the sign-in step refuses it)
		// is left as it is.
		if !u.EmailVerified && u.Active && u.IsPerson() {
			// Whoever used the account until now may be someone else than the
			// owner of the mailbox.
			if u, magicLink.RemovedEarlierWays, err = s.firstProof(u); err != nil {
				return nil, nil, fmt.Errorf("failed to hand the account to its mailbox: %w", err)
			}
		}
		s.logger.Info("User authenticated via magic link", zap.String("user_id", u.ID.String()), zap.String("email", u.Email))
	}
	return magicLink, u, nil
}

// markEmailVerified records that the user proved control of the address by
// following the link. The sign-in fails when it cannot be recorded: a proved
// address is what makes the account the person's (an administrator may give a
// sign-in ticket to a person's account only until it has a way in of its own),
// so it is never left unrecorded behind a sign-in that went through.
func (s *service) markEmailVerified(u *user.User) error {
	if err := s.userService.UpdateEmailVerified(u.ID, true); err != nil {
		s.logger.Error("Failed to mark email verified after magic link", zap.String("user_id", u.ID.String()), zap.Error(err))
		return fmt.Errorf("failed to record the proved address: %w", err)
	}
	u.EmailVerified = true
	return nil
}

func (s *service) CleanupExpired() (int64, error) {
	result := s.db.Where("expires_at < ?", time.Now()).Delete(&MagicLink{})
	if result.Error != nil {
		return 0, fmt.Errorf("failed to cleanup expired magic links: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		s.logger.Info("Cleaned up expired magic links", zap.Int64("deleted", result.RowsAffected))
	}
	return result.RowsAffected, nil
}
