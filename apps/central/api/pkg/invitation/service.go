package invitation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/emailaddr"
	"authway/apps/central/api/pkg/maillink"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tokenhash"
	"authway/apps/central/api/pkg/user"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Refusals a caller can act on. They are apierror.Public, so their text is safe
// to show, and handlers tell them apart with errors.Is.
var (
	ErrNotFound       = apierror.NewPublic("invitation not found")
	ErrNotPending     = apierror.NewPublic("the invitation is no longer pending")
	ErrTenantNotFound = apierror.NewPublic("tenant not found")
	ErrAlreadyMember  = apierror.NewPublic("user already exists in this organization")
	ErrAlreadyInvited = apierror.NewPublic("pending invitation already exists for this email")
	// ErrUnknownClient is a client_id that names no application of the
	// invitation's tenant — whether it exists elsewhere is not said.
	ErrUnknownClient = apierror.NewPublic("client_id names no application of this organization")
	// ErrUnknownInviter is an inviter_id that names no active account of the
	// invitation's tenant — whether it exists elsewhere is not said.
	ErrUnknownInviter = apierror.NewPublic("inviter_id names no active account of this organization")
	// ErrInviterIsCaller is an inviter_id from a person, who invites themselves.
	ErrInviterIsCaller = apierror.NewPublic("inviter_id is for a caller that is no person; a signed-in person is the inviter")
	// ErrAddressNotAllowed is an address the tenant does not allow inviting
	// (its invite_scope and allowed_domains settings).
	ErrAddressNotAllowed = apierror.NewPublic("this address is not in a domain the organization allows")
)

// EmailSender interface for sending emails
type EmailSender interface {
	// locale is the language of the message (a tag or an Accept-Language value).
	// inviterName is "" when no person invited. approved says the invitation answers the person's own sign-up request.
	SendInvitationEmail(toEmail, locale, inviterName, tenantName, message, inviteURL string, approved bool) error
}

// Inviter is who sends an invitation. The zero value is the system actor (the
// admin API key): there is no user behind it.
type Inviter struct {
	// UserID is the user who invites.
	UserID *uuid.UUID
	// Console says the user is a console account — a user of the system
	// tenant, inviting into a tenant it administers; the admin middleware has
	// checked its membership. Any other user invites into its own tenant only.
	Console bool
}

// Service provides organization invitation functionality
type Service interface {
	// Create issues an invitation from inviter.
	Create(tenantID uuid.UUID, inviter Inviter, req *CreateInvitationRequest) (*Invitation, error)
	// CreateForConsole issues an invitation into the system tenant whose
	// acceptance also gives a console role. The caller has checked that the
	// inviter may give it. The role is no field of a request: the body of an
	// ordinary invitation cannot carry one.
	CreateForConsole(systemTenant uuid.UUID, inviter Inviter, req *CreateInvitationRequest, role ConsoleRole) (*Invitation, error)
	// Approve answers a sign-up request of the tenant yes: it issues the
	// invitation that lets the person in.
	Approve(tenantID, requestID uuid.UUID, inviter Inviter, req *ApproveSignupRequest) (*Invitation, error)
	// Admits says what a first-time sign-in for (tenantID, email) comes to
	// (Gate.Admits). Auto-provisioning paths (magic link, social login) use it
	// to enforce the onboarding policy.
	Admits(tenantID uuid.UUID, email string) (Admission, error)
	// Joined closes the open invitations of an address whose account such a
	// path just made (Gate.Joined).
	Joined(tenantID, userID uuid.UUID, email string) error
	GetByToken(token string) (*Invitation, error)
	// AcceptInvitedUser accepts the pending invitation id for a user who has
	// shown, by a provider that verified it, that they hold the address it was
	// sent to. The user must belong to the invitation's tenant and have that
	// address; the invitation is closed in one conditional step, so two
	// acceptances never both succeed.
	AcceptInvitedUser(id, userID uuid.UUID) error
	// SignInClientID is the OAuth client_id whose sign-in settings an
	// invitation is accepted under: the application it names or, when it
	// names none, the tenant's only live, enabled, non-system client. "" when
	// there is no such client or more than one.
	SignInClientID(inv *Invitation) string
	// PasswordMinLength is the least length of the password accepting an
	// invitation into the tenant may set.
	PasswordMinLength(tenantID uuid.UUID) int
	GetByID(id uuid.UUID) (*Invitation, error)
	// ListByTenant returns one page of a tenant's invitations, newest first,
	// optionally only those in one status, and how many match in total.
	ListByTenant(tenantID uuid.UUID, status InvitationStatus, limit, offset int) ([]Invitation, int64, error)
	// ListForConsole returns the open invitations whose acceptance would now
	// give a console role, newest first.
	ListForConsole() ([]Invitation, error)
	Accept(token string, userID *uuid.UUID, name, password string) (*user.User, error)
	Revoke(id uuid.UUID) error
	// Resend issues a new link for a pending invitation and emails it in locale.
	Resend(id uuid.UUID, locale string) error
	CleanupExpired() (int64, error)
	// PurgeClosed removes the invitations that were accepted, revoked or
	// expired more than closedFor ago — and with them the invited address
	// and the inviter's message.
	PurgeClosed(closedFor time.Duration) (int64, error)
	// OpensLinksAt has the mail of an invitation that names an application
	// with a proved login domain link to the accept page at that host.
	OpensLinksAt(hosts ScreenHosts)
}

// ScreenHosts answers which host shows the screens of a tenant's application
// whose login domain is host: host while its proof holds, "" otherwise
// (logindomain.Store).
type ScreenHosts interface {
	ScreenHost(ctx context.Context, tenantID uuid.UUID, host string) string
}

type service struct {
	db            *gorm.DB
	userService   user.Service
	tenantService *tenant.Service
	emailSender   EmailSender
	logger        *zap.Logger
	frontendURL   string
	expiry        time.Duration
	screenHosts   ScreenHosts
}

func (s *service) OpensLinksAt(hosts ScreenHosts) { s.screenHosts = hosts }

// linkHost is where the accept page of an invitation that names the
// application clientRow opens: its login domain while that host is proved,
// "" (the deployment's screen) otherwise. The person is joining that
// application's tenant, whose screens open there.
func (s *service) linkHost(tenantID uuid.UUID, clientRow *uuid.UUID) string {
	if s.screenHosts == nil || clientRow == nil {
		return ""
	}
	var domains []string
	err := s.db.Table("clients").Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", *clientRow, tenantID).Pluck("login_domain", &domains).Error
	if err != nil || len(domains) != 1 || domains[0] == "" {
		return ""
	}
	return s.screenHosts.ScreenHost(context.Background(), tenantID, domains[0])
}

// acceptLink is the accept page with token, at host ("" the deployment's
// screen).
func (s *service) acceptLink(host, token string) string {
	base := s.frontendURL
	if host != "" {
		base = "https://" + host
	}
	return maillink.InvitationAccept(base, token)
}

func NewService(db *gorm.DB, userService user.Service, tenantService *tenant.Service, emailSender EmailSender, logger *zap.Logger, frontendURL string) Service {
	return &service{
		db:            db,
		userService:   userService,
		tenantService: tenantService,
		emailSender:   emailSender,
		logger:        logger,
		frontendURL:   frontendURL,
		expiry:        7 * 24 * time.Hour,
	}
}

// generateToken defers to the shared primitive, which emits unpadded base64url.
// The old local version used padded encoding, so every token ended in "=" — a
// character that has to be escaped in the URL path the accept page reads it
// from. See handler.GetInvitationByToken.
func generateToken() (string, error) {
	return tokenhash.Generate()
}

func (s *service) Create(tenantID uuid.UUID, by Inviter, req *CreateInvitationRequest) (*Invitation, error) {
	return s.issue(tenantID, by, req, nil, nil)
}

func (s *service) CreateForConsole(systemTenant uuid.UUID, by Inviter, req *CreateInvitationRequest, role ConsoleRole) (*Invitation, error) {
	return s.issue(systemTenant, by, req, nil, &role)
}

func (s *service) Approve(tenantID, requestID uuid.UUID, by Inviter, req *ApproveSignupRequest) (*Invitation, error) {
	asked, err := requestOf(s.db, tenantID, requestID)
	if err != nil {
		return nil, err
	}
	if asked.Status != RequestWaiting {
		return nil, ErrRequestAnswered
	}
	locale := req.Locale
	if locale == "" {
		locale = asked.Locale
	}
	return s.issue(tenantID, by, &CreateInvitationRequest{Email: asked.Email, Message: req.Message, Locale: locale}, asked, nil)
}

// issue makes an invitation and mails it: the inviter's own, or the answer to
// the sign-up request asked. role, when set, is given with its acceptance.
func (s *service) issue(tenantID uuid.UUID, by Inviter, req *CreateInvitationRequest, asked *SignupRequest, role *ConsoleRole) (*Invitation, error) {
	email := emailaddr.Normalize(req.Email)
	inviterID := by.UserID
	t, err := s.tenantService.GetTenantByID(tenantID)
	if err != nil {
		return nil, ErrTenantNotFound
	}
	// A nil inviter is the system actor (admin API key): there is no user row to
	// look up, and requiring one is what made a fresh instance un-bootstrappable.
	inviterName := SystemInviterName
	if req.InviterID != "" {
		if inviterID != nil {
			return nil, ErrInviterIsCaller
		}
		named, err := uuid.Parse(req.InviterID)
		if err != nil {
			return nil, ErrUnknownInviter
		}
		var inviter user.User
		err = s.db.Where("id = ? AND tenant_id = ? AND active", named, tenantID).Take(&inviter).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrUnknownInviter
		}
		if err != nil {
			return nil, fmt.Errorf("failed to look up the inviter: %w", err)
		}
		inviterID, inviterName = &inviter.ID, displayName(&inviter)
	} else if inviterID != nil {
		inviter, err := s.userService.GetByID(*inviterID)
		if err != nil {
			return nil, apierror.NewPublic("inviter not found")
		}
		if inviter.TenantID != tenantID && !by.Console {
			return nil, apierror.NewPublic("inviter belongs to a different organization")
		}
		inviterName = displayName(inviter)
	}
	existingUser, _ := s.userService.GetByEmailAndTenant(tenantID, email)
	if existingUser != nil {
		return nil, ErrAlreadyMember
	}
	if err := user.RefuseHeld(s.db, tenantID, email); err != nil {
		return nil, err
	}
	var app *InvitationApp
	var clientRow *uuid.UUID
	if asked != nil {
		if !t.Settings.AllowsSignup(email) {
			return nil, ErrSignupNotAllowed
		}
		if asked.ClientID != nil {
			id, found, err := s.findApp(s.db.Where("id = ? AND tenant_id = ?", *asked.ClientID, tenantID))
			if err != nil {
				return nil, err
			}
			if found != nil {
				clientRow, app = &id, found
			}
		}
	} else {
		if !t.Settings.AllowsInviting(email) {
			return nil, ErrAddressNotAllowed
		}
		var existing Invitation
		// One that gives a console role replaces an open one: whoever sets a
		// deployment up sends it again once the mail works.
		if err := s.db.Where("tenant_id = ? AND email = ? AND status = ?", tenantID, email, StatusPending).First(&existing).Error; err == nil && role == nil {
			return nil, ErrAlreadyInvited
		}
	}
	if req.ClientID != "" {
		id, found, err := s.tenantApp(tenantID, req.ClientID)
		if err != nil {
			return nil, err
		}
		if found == nil {
			return nil, ErrUnknownClient
		}
		clientRow, app = &id, found
	}
	token, err := generateToken()
	if err != nil {
		return nil, fmt.Errorf("failed to generate token: %w", err)
	}
	invitation := &Invitation{
		TenantID:  tenantID,
		InviterID: inviterID,
		Email:     email,
		TokenHash: tokenhash.Hash(token),
		Status:    StatusPending,
		Message:   req.Message,
		ExpiresAt: time.Now().Add(s.expiry),
		ClientID:  clientRow,
		LinkHost:  s.linkHost(tenantID, clientRow),
	}
	if asked != nil {
		invitation.SignupRequestID = &asked.ID
	}
	if role != nil {
		invitation.ConsoleRole, invitation.ConsoleTenantID = &role.Role, role.TenantID
		invitation.ConsoleByKey = by.UserID == nil
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if asked != nil {
			if err := answer(tx, asked, RequestApproved); err != nil {
				return err
			}
		} else if err := tx.Model(&SignupRequest{}).Where("tenant_id = ? AND email = ? AND status = ?", tenantID, email, RequestWaiting).
			// Inviting someone who waits answers them too.
			Updates(map[string]any{"status": RequestApproved, "answered_at": time.Now()}).Error; err != nil {
			return fmt.Errorf("failed to answer a sign-up request: %w", err)
		}
		// One that is open lets a person who asked in no more, or they would not
		// have asked.
		if role != nil {
			// Two sent at once take turns, so that the later replaces the earlier.
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "console_invitation:"+tenantID.String()+":"+email).Error; err != nil {
				return fmt.Errorf("failed to wait for another invitation: %w", err)
			}
		}
		if asked != nil || role != nil {
			if err := tx.Model(&Invitation{}).Where("tenant_id = ? AND email = ? AND status = ?", tenantID, email, StatusPending).
				Update("status", StatusRevoked).Error; err != nil {
				return fmt.Errorf("failed to replace an invitation: %w", err)
			}
		}
		if err := tx.Create(invitation).Error; err != nil {
			return fmt.Errorf("failed to create invitation: %w", err)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	invitation.TenantName = t.Name
	invitation.InviterName = inviterName
	invitation.App = app
	if s.emailSender != nil {
		inviteURL := s.acceptLink(invitation.LinkHost, token)
		if err := s.emailSender.SendInvitationEmail(email, req.Locale, mailedInviter(inviterID, inviterName), t.Name, req.Message, inviteURL, asked != nil); err != nil {
			s.logger.Error("Failed to send invitation email", zap.Error(err), zap.String("email", email))
		}
	}
	s.logger.Info("Invitation created", zap.String("invitation_id", invitation.ID.String()), zap.String("email", email), zap.String("tenant_id", tenantID.String()))
	return invitation, nil
}

// mailedInviter is who the mail says invited: "" when no person did, and the
// mail then names nobody.
func mailedInviter(id *uuid.UUID, name string) string {
	if id == nil {
		return ""
	}
	return name
}

// displayName prefers the user's name and falls back to their email, which is
// the only field guaranteed to be present.
func displayName(u *user.User) string {
	if u.Name != nil && *u.Name != "" {
		return *u.Name
	}
	return u.Email
}

// hydrate fills the derived TenantName/InviterName fields, which are not
// columns. Lookup failures are non-fatal: a missing tenant or a deleted inviter
// must not turn a readable invitation into an error, so the field is simply
// left at its zero value (inviter falls back to "system", matching a NULL
// inviter_id).
// tenantApp finds the tenant's application whose OAuth client_id is
// clientID: its row id and what an invitation shows of it. nil when the
// tenant has no such (live) client. The clients table is read directly, as
// Gate reads tenants: an invitation needs four columns, not the client
// service.
func (s *service) tenantApp(tenantID uuid.UUID, clientID string) (uuid.UUID, *InvitationApp, error) {
	return s.findApp(s.db.Where("tenant_id = ? AND client_id = ?", tenantID, clientID))
}

func (s *service) findApp(scope *gorm.DB) (uuid.UUID, *InvitationApp, error) {
	var row struct {
		ID               uuid.UUID
		ClientID         string
		Name             string
		InitiateLoginURI string
		ClientURI        string
	}
	err := scope.Table("clients").Where("deleted_at IS NULL").
		Select("id, client_id, name, initiate_login_uri, client_uri").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, nil, nil
	}
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("failed to look up the application: %w", err)
	}
	return row.ID, &InvitationApp{ClientID: row.ClientID, Name: row.Name, InitiateLoginURI: row.InitiateLoginURI, ClientURI: row.ClientURI}, nil
}

func (s *service) hydrate(invs ...*Invitation) {
	tenantNames := map[uuid.UUID]string{}
	inviterNames := map[uuid.UUID]string{}
	for _, inv := range invs {
		if inv.ClientID != nil {
			// A client deleted since leaves the invitation without one.
			if _, app, err := s.findApp(s.db.Where("id = ?", *inv.ClientID)); err == nil {
				inv.App = app
			}
		}
		if _, ok := tenantNames[inv.TenantID]; !ok {
			if t, err := s.tenantService.GetTenantByID(inv.TenantID); err == nil {
				tenantNames[inv.TenantID] = t.Name
			} else {
				tenantNames[inv.TenantID] = ""
			}
		}
		inv.TenantName = tenantNames[inv.TenantID]

		inv.InviterName = SystemInviterName
		if inv.InviterID == nil {
			continue
		}
		if _, ok := inviterNames[*inv.InviterID]; !ok {
			if u, err := s.userService.GetByID(*inv.InviterID); err == nil {
				inviterNames[*inv.InviterID] = displayName(u)
			} else {
				inviterNames[*inv.InviterID] = SystemInviterName
			}
		}
		inv.InviterName = inviterNames[*inv.InviterID]
	}
}

func (s *service) PasswordMinLength(tenantID uuid.UUID) int {
	return s.userService.LeastPasswordLength(tenantID)
}

// Admits delegates to Gate so the policy has exactly one implementation,
// whichever way a caller reaches it.
func (s *service) Admits(tenantID uuid.UUID, email string) (Admission, error) {
	return NewGate(s.db).Admits(tenantID, email)
}

func (s *service) Joined(tenantID, userID uuid.UUID, email string) error {
	return NewGate(s.db).Joined(tenantID, userID, email)
}

func (s *service) GetByToken(token string) (*Invitation, error) {
	var inv Invitation
	if err := s.db.Where("token_hash = ?", tokenhash.Hash(token)).First(&inv).Error; err != nil {
		return nil, apierror.NewPublic("invitation not found")
	}
	s.hydrate(&inv)
	if inv.App == nil {
		// An invitation that names no application still has somewhere to send
		// the person who accepts it when the tenant has one to send them to.
		if app, err := s.soleTenantApp(inv.TenantID); err != nil {
			s.logger.Warn("Could not look up the tenant's application for an invitation",
				zap.String("tenant_id", inv.TenantID.String()), zap.Error(err))
		} else {
			inv.App = app
		}
	}
	return &inv, nil
}

func (s *service) SignInClientID(inv *Invitation) string {
	if inv.ClientID != nil {
		var row struct{ ClientID string }
		err := s.db.Table("clients").Where("id = ? AND deleted_at IS NULL AND active", *inv.ClientID).
			Select("client_id").Take(&row).Error
		if err != nil {
			return ""
		}
		return row.ClientID
	}
	var rows []struct{ ClientID string }
	err := s.db.Table("clients").
		Where("tenant_id = ? AND deleted_at IS NULL AND active AND (system_kind IS NULL OR system_kind = '')", inv.TenantID).
		Select("client_id").Limit(2).Find(&rows).Error
	if err != nil || len(rows) != 1 {
		return ""
	}
	return rows[0].ClientID
}

// soleTenantApp is the tenant's one application a person can be sent to: the
// only live, enabled, non-system client with an https address to start a
// sign-in at (initiate_login_uri) or a home page (client_uri). nil when there
// is none or more than one — then which application is meant is not for
// Authway to guess, and the screen says it does not know. Registering a
// second such client therefore takes the destination away again; an
// invitation that must always lead somewhere names its client_id.
func (s *service) soleTenantApp(tenantID uuid.UUID) (*InvitationApp, error) {
	var rows []struct {
		ClientID         string
		Name             string
		InitiateLoginURI string
		ClientURI        string
	}
	err := s.db.Table("clients").
		Where("tenant_id = ? AND deleted_at IS NULL AND active AND (system_kind IS NULL OR system_kind = '')", tenantID).
		Where("(initiate_login_uri LIKE 'https://%' OR client_uri LIKE 'https://%')").
		Select("client_id, name, initiate_login_uri, client_uri").
		Limit(2).Find(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("failed to look up the tenant's applications: %w", err)
	}
	if len(rows) != 1 {
		return nil, nil
	}
	r := rows[0]
	return &InvitationApp{ClientID: r.ClientID, Name: r.Name, InitiateLoginURI: r.InitiateLoginURI, ClientURI: r.ClientURI}, nil
}

func (s *service) GetByID(id uuid.UUID) (*Invitation, error) {
	var inv Invitation
	if err := s.db.Where("id = ?", id).First(&inv).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("failed to get invitation: %w", err)
	}
	s.hydrate(&inv)
	return &inv, nil
}

func (s *service) ListByTenant(tenantID uuid.UUID, status InvitationStatus, limit, offset int) ([]Invitation, int64, error) {
	q := s.db.Model(&Invitation{}).Where("tenant_id = ?", tenantID)
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count invitations: %w", err)
	}
	var invitations []Invitation
	if err := q.Order("created_at DESC").Limit(limit).Offset(offset).Find(&invitations).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list invitations: %w", err)
	}
	s.hydrateAll(invitations)
	return invitations, total, nil
}

func (s *service) ListForConsole() ([]Invitation, error) {
	invitations := []Invitation{}
	if err := s.db.Where("status = ? AND expires_at > ? AND "+givesConsoleRole, StatusPending, time.Now()).
		Order("created_at DESC").Find(&invitations).Error; err != nil {
		return nil, fmt.Errorf("failed to list console invitations: %w", err)
	}
	s.hydrateAll(invitations)
	return invitations, nil
}

// hydrateAll hydrates a slice in place (the elements, not copies).
func (s *service) hydrateAll(invs []Invitation) {
	ptrs := make([]*Invitation, len(invs))
	for i := range invs {
		ptrs[i] = &invs[i]
	}
	s.hydrate(ptrs...)
}

func (s *service) Accept(token string, userID *uuid.UUID, name, password string) (*user.User, error) {
	inv, err := s.GetByToken(token)
	if err != nil {
		return nil, err
	}
	if !inv.CanBeAccepted() {
		if inv.IsExpired() {
			return nil, apierror.NewPublic("invitation has expired")
		}
		return nil, apierror.NewPublic(fmt.Sprintf("invitation cannot be accepted (status: %s)", inv.Status))
	}
	var u *user.User
	if userID != nil {
		u, err = s.userService.GetByID(*userID)
		if err != nil {
			return nil, apierror.NewPublic("user not found")
		}
		if u.TenantID != inv.TenantID {
			return nil, apierror.NewPublic("user belongs to a different organization")
		}
	} else {
		existingUser, _ := s.userService.GetByEmailAndTenant(inv.TenantID, inv.Email)
		if existingUser != nil {
			return nil, apierror.NewPublic("user already exists, please log in to accept")
		}
		if password == "" {
			return nil, apierror.NewPublic("password is required for new users")
		}
		// An invitation sent before the tenant narrowed its domains.
		if t, err := s.tenantService.GetTenantByID(inv.TenantID); err == nil && !inv.allowedBy(t.Settings) {
			if inv.SignupRequestID != nil {
				return nil, ErrSignupNotAllowed
			}
			return nil, ErrAddressNotAllowed
		}
		userName := name
		if userName == "" {
			userName = inv.Email
		}
		createReq := &user.CreateUserRequest{
			Email:    inv.Email,
			Password: password,
			Name:     userName,
		}
		u, err = s.userService.Create(inv.TenantID, createReq)
		if err != nil {
			return nil, fmt.Errorf("failed to create user: %w", err)
		}
		// The invitation reached the address it was sent to: accepting it is
		// the proof of the address that a verification mail would ask for.
		if err := s.userService.UpdateEmailVerified(u.ID, true); err != nil {
			return nil, fmt.Errorf("failed to mark the invited address verified: %w", err)
		}
		u.EmailVerified = true
		s.logger.Info("User created via invitation", zap.String("user_id", u.ID.String()), zap.String("email", u.Email))
	}
	if err := s.closeAccepted(inv, u.ID); err != nil {
		return nil, err
	}
	s.logger.Info("Invitation accepted", zap.String("invitation_id", inv.ID.String()), zap.String("user_id", u.ID.String()))
	return u, nil
}

// closeAccepted closes a pending invitation for userID (closeFor).
func (s *service) closeAccepted(inv *Invitation, userID uuid.UUID) error {
	now := time.Now()
	if err := closeFor(s.db, inv.ID, userID, now); err != nil {
		return err
	}
	inv.Status, inv.AcceptedAt, inv.AcceptedBy = StatusAccepted, &now, &userID
	return nil
}

func (s *service) AcceptInvitedUser(id, userID uuid.UUID) error {
	inv, err := s.GetByID(id)
	if err != nil {
		return err
	}
	if !inv.CanBeAccepted() {
		return apierror.NewPublic("invitation cannot be accepted")
	}
	u, err := s.userService.GetByID(userID)
	if err != nil {
		return apierror.NewPublic("user not found")
	}
	if u.TenantID != inv.TenantID || !emailaddr.Equal(u.Email, inv.Email) {
		return apierror.NewPublic("user is not the invited one")
	}
	if err := s.closeAccepted(inv, u.ID); err != nil {
		return err
	}
	s.logger.Info("Invitation accepted", zap.String("invitation_id", inv.ID.String()), zap.String("user_id", u.ID.String()))
	return nil
}

// changePending changes an invitation that is still pending. One accepted since
// it was read is left as it is (ErrNotPending): it has let its person in, and
// maybe given them a role.
func (s *service) changePending(id uuid.UUID, change map[string]any) error {
	res := s.db.Model(&Invitation{}).Where("id = ? AND status = ?", id, StatusPending).Updates(change)
	if res.Error != nil {
		return fmt.Errorf("failed to update invitation: %w", res.Error)
	}
	if res.RowsAffected != 1 {
		return ErrNotPending
	}
	return nil
}

func (s *service) Revoke(id uuid.UUID) error {
	inv, err := s.GetByID(id)
	if err != nil {
		return err
	}
	if inv.Status != StatusPending {
		return ErrNotPending
	}
	if err := s.changePending(id, map[string]any{"status": StatusRevoked}); err != nil {
		return err
	}
	s.logger.Info("Invitation revoked", zap.String("invitation_id", inv.ID.String()))
	return nil
}

func (s *service) Resend(id uuid.UUID, locale string) error {
	inv, err := s.GetByID(id)
	if err != nil {
		return err
	}
	if inv.Status != StatusPending {
		return ErrNotPending
	}
	token, err := generateToken()
	if err != nil {
		return fmt.Errorf("failed to generate new token: %w", err)
	}
	inv.TokenHash = tokenhash.Hash(token)
	inv.ExpiresAt = time.Now().Add(s.expiry)
	inv.LinkHost = s.linkHost(inv.TenantID, inv.ClientID)
	if err := s.changePending(id, map[string]any{"token_hash": inv.TokenHash, "expires_at": inv.ExpiresAt, "link_host": inv.LinkHost}); err != nil {
		return err
	}
	if s.emailSender != nil {
		inviteURL := s.acceptLink(inv.LinkHost, token)
		if err := s.emailSender.SendInvitationEmail(inv.Email, locale, mailedInviter(inv.InviterID, inv.InviterName), inv.TenantName, inv.Message, inviteURL, inv.SignupRequestID != nil); err != nil {
			s.logger.Error("Failed to resend invitation email", zap.Error(err), zap.String("email", inv.Email))
		}
	}
	s.logger.Info("Invitation resent", zap.String("invitation_id", inv.ID.String()))
	return nil
}

func (s *service) PurgeClosed(closedFor time.Duration) (int64, error) {
	result := s.db.Where("status IN ? AND updated_at < ?", []InvitationStatus{StatusAccepted, StatusRevoked, StatusExpired}, time.Now().Add(-closedFor)).Delete(&Invitation{})
	if result.Error != nil {
		return 0, fmt.Errorf("failed to purge closed invitations: %w", result.Error)
	}
	return result.RowsAffected, nil
}

func (s *service) CleanupExpired() (int64, error) {
	result := s.db.Model(&Invitation{}).Where("status = ? AND expires_at < ?", StatusPending, time.Now()).Update("status", StatusExpired)
	if result.Error != nil {
		return 0, fmt.Errorf("failed to cleanup expired invitations: %w", result.Error)
	}
	if result.RowsAffected > 0 {
		s.logger.Info("Marked expired invitations", zap.Int64("count", result.RowsAffected))
	}
	return result.RowsAffected, nil
}
