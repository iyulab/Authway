package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"authway/apps/central/api/internal/config"
	"authway/apps/central/api/internal/database"
	"authway/apps/central/api/internal/handler"
	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/internal/middleware"
	"authway/apps/central/api/internal/service"
	"authway/apps/central/api/internal/service/social"
	"authway/apps/central/api/internal/telemetry"
	"authway/apps/central/api/pkg/admin"
	"authway/apps/central/api/pkg/agentaccess"
	"authway/apps/central/api/pkg/approle"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/clientdoc"
	"authway/apps/central/api/pkg/console"
	"authway/apps/central/api/pkg/crypto"
	"authway/apps/central/api/pkg/delegation"
	"authway/apps/central/api/pkg/email"
	"authway/apps/central/api/pkg/ephemeral"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/logindomain"
	"authway/apps/central/api/pkg/m2m"
	"authway/apps/central/api/pkg/mfa"
	ratelimitmw "authway/apps/central/api/pkg/middleware"
	"authway/apps/central/api/pkg/outbound"
	"authway/apps/central/api/pkg/passkey"
	"authway/apps/central/api/pkg/pwned"
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/sessiongrant"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/terms"
	"authway/apps/central/api/pkg/testaccount"
	"authway/apps/central/api/pkg/user"
	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// mailSenders is how many messages are handed to the mail service at once.
const mailSenders = 8

// server is the API as it serves: its routes, the work it does in the
// background once serving, and what has to finish when it stops.
type server struct {
	app *fiber.App
	// startBackground starts the periodic clean-ups; once, after newServer.
	startBackground func()
	// shutdown stops taking requests, lets the ones in progress finish, and
	// sends what was handed over to send.
	shutdown func(ctx context.Context)
}

// newServer connects to the database (migrating it) and the other services
// the configuration names, and registers every route. It starts nothing in
// the background: a test can build the server to read its routes.
func newServer(cfg *config.Config, zapLogger *zap.Logger) (*server, error) {
	// Initialize the at-rest cipher — for TOTP secrets, and for the credentials
	// clients hold at other identity providers. Fail-closed: a malformed
	// key aborts startup. An empty key is permitted only in non-production (the
	// config validator already rejects an empty key in production).
	totpCipher, err := crypto.NewCipher(cfg.Security.TOTPEncryptionKey, cfg.Security.TOTPPreviousKeys...)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize TOTP cipher: %w", err)
	}
	if !totpCipher.Enabled() {
		zapLogger.Warn("At-rest encryption disabled — no AUTHWAY_TOTP_ENCRYPTION_KEY set (TOTP secrets and provider credentials stored as plaintext; development only)")
	}

	// Initialize database
	db, err := database.Connect(cfg.Database, cfg.App.Environment)
	if err != nil {
		return nil, err // already says it failed to connect to the database
	}

	// Run database migrations automatically
	zapLogger.Info("Running database migrations")
	if err := database.RunMigrations(db, zapLogger); err != nil {
		return nil, fmt.Errorf("failed to run database migrations: %w", err)
	}
	zapLogger.Info("Database migrations completed successfully")

	// Store every TOTP secret sealed with the current key (sealing plaintext,
	// resealing what a previous key sealed). Idempotent and a no-op when no
	// key is configured. Non-fatal by design — Decrypt reads plaintext and
	// opens values sealed with any configured key, so a transient DB error
	// here must not block the whole IdP from starting.
	if err := mfa.ResealTOTPSecrets(db, totpCipher, zapLogger); err != nil {
		zapLogger.Error("Resealing TOTP secrets failed (non-fatal; validation unaffected)", zap.Error(err))
	}

	// Initialize Tenant Service
	tenantService := tenant.NewService(db)

	// Tenant initialization based on mode
	if cfg.Tenant.SingleTenantMode {
		// Single Tenant Mode: Create dedicated tenant
		zapLogger.Info("Starting in Single Tenant Mode",
			zap.String("tenant_name", cfg.Tenant.TenantName),
			zap.String("tenant_slug", cfg.Tenant.TenantSlug))

		if cfg.Tenant.TenantName == "" || cfg.Tenant.TenantSlug == "" {
			return nil, errors.New("single tenant mode requires TENANT_NAME and TENANT_SLUG")
		}

		_, err := tenantService.CreateSingleTenant(cfg.Tenant.TenantName, cfg.Tenant.TenantSlug)
		if err != nil {
			return nil, fmt.Errorf("failed to create single tenant: %w", err)
		}
	} else {
		// Multi-Tenant Mode: Ensure default tenant exists
		zapLogger.Info("Starting in Multi-Tenant Mode")

		if err := tenantService.EnsureDefaultTenant(); err != nil {
			return nil, fmt.Errorf("failed to ensure default tenant: %w", err)
		}
	}

	// Initialize Redis
	// Sign-in state: in Redis, which every instance shares, or — for a
	// deployment of one instance — in this process.
	var signInState ephemeral.Store
	if cfg.Redis.Enabled {
		redisClient, err := database.ConnectRedis(cfg.Redis)
		if err != nil {
			return nil, err // already says it failed to connect to Redis
		}
		if cfg.Redis.KeyPrefix != "" {
			zapLogger.Info("Redis keys carry this deployment's prefix", zap.String("key_prefix", cfg.Redis.KeyPrefix))
		}
		signInState = ephemeral.NewRedis(redisClient)
	} else {
		zapLogger.Warn("Redis is off (AUTHWAY_REDIS_ENABLED=false): sign-in state is kept in this process — run one instance only, or a sign-in started on one is not found on another")
		signInState = ephemeral.NewMemory(context.Background())
	}

	// Initialize Hydra client
	hydraClient := hydra.NewClient(cfg.Hydra.AdminURL)
	sessionRecords := handler.NewAuthenticationStore(signInState)
	hydraClient.SessionsEnding, hydraClient.SessionEnding = sessionRecords.SessionsEnding, sessionRecords.SessionEnding
	hydraClient.BrowserOf = sessionRecords.BrowserOf
	sessionGrants := sessiongrant.NewStore(db)
	hydraClient.Grants = sessionGrants

	// Initialize validator
	validate := validator.New()

	// Initialize services
	// The audit log records each account as it is created, whichever path
	// created it.
	auditService := audit.NewService(db, zapLogger)
	userOptions := []user.Option{
		user.PasswordMinLength(tenantService.PasswordMinLength),
		user.OnCreated(func(u *user.User) {
			if u.Recorded {
				return
			}
			auditService.LogAsync(&audit.AuditEntry{
				TenantID:     u.TenantID,
				Action:       audit.ActionUserCreated,
				Severity:     audit.SeverityInfo,
				ActorType:    "system",
				ResourceType: "user",
				ResourceID:   u.ID.String(),
				Success:      true,
			})
		}),
	}
	// Off unless the deployment turns it on: then it asks nobody outside.
	if cfg.BreachedPassword.Check {
		breaches, err := pwned.New(cfg.BreachedPassword.APIURL, pwned.WithCache(signInState, pwned.DefaultCacheTTL))
		if err != nil {
			return nil, fmt.Errorf("AUTHWAY_BREACHED_PASSWORD_API_URL: %w", err)
		}
		userOptions = append(userOptions, user.PasswordBreachCheck(breaches))
		zapLogger.Info("Passwords that are set are checked against known data breaches (AUTHWAY_BREACHED_PASSWORD_CHECK)")
	}
	userService := user.NewService(db, zapLogger, userOptions...)
	// The credentials clients hold at other identity providers are sealed with
	// the same at-rest key as the second-factor secrets.
	client.SealSecretsWith(totpCipher)
	// The token exchange of delegations (set up below, once the client
	// service exists): a deleted client's trust at the authorization server
	// goes with it.
	var exchanger *delegation.Exchanger
	// Whether a client registered from its metadata document may still be
	// used is the admitter's to say (set below, once it exists); until then
	// such a client may not.
	var documentsVouch func(*client.Client) bool
	// The hosts tenants register for their login screens; the deployment's
	// own hosts are never one of them.
	loginDomains := logindomain.NewStore(db, nil, hostOf(cfg.App.FrontendURL), hostOf(cfg.App.BaseURL), hostOf(cfg.Hydra.PublicURL))
	var loginHosting *logindomain.Hosting
	if lh := cfg.LoginHosting; lh.Enabled() {
		target := lh.Target
		if target == "" {
			target = lh.Project + ".pages.dev"
		}
		loginHosting = loginDomains.NewHosting(logindomain.NewPagesSite("", lh.AccountID, lh.Project, lh.APIToken),
			logindomain.NewWebScreen(outbound.Policy{AllowPrivate: cfg.Security.AllowPrivateTargets}), target, lh.MaxHosts, lh.MaxHostsPerTenant, zapLogger)
	}
	clientService := client.NewService(db, zapLogger, hydraClient,
		client.LoginDomainsOf(func(tenantID uuid.UUID, host string) bool {
			return loginDomains.Belongs(context.Background(), tenantID, host)
		}),
		client.VouchedBy(func(c *client.Client) bool { return documentsVouch != nil && documentsVouch(c) }),
		client.CallableAddresses(outbound.Policy{AllowPrivate: cfg.Security.AllowPrivateTargets}),
		client.OnDeleted(func(clientID string) {
			if exchanger == nil {
				return
			}
			if err := exchanger.Distrust(clientID); err != nil {
				zapLogger.Error("Failed to remove the authorization server's trust for a deleted client", zap.Error(err), zap.String("client_id", clientID))
			}
		}))
	if err := client.ResealStoredSecrets(clientService, zapLogger); err != nil {
		zapLogger.Error("Resealing stored provider secrets failed (non-fatal; they still read, and it is retried on next start)", zap.Error(err))
	}
	// Social sign-in may only create an account for an invited address
	// (invitation-only onboarding). The gate is a read-only view of the
	// invitations table, so it exists well before the invitation service does.
	invitationGate := invitation.NewGate(db)
	googleService := social.NewGoogleService(&cfg.Google, userService, invitationGate, clientService, zapLogger)
	githubService := social.NewGitHubService(&cfg.GitHub, userService, invitationGate, clientService, zapLogger)
	microsoftService := social.NewMicrosoftService(&cfg.Microsoft, userService, invitationGate, clientService, zapLogger)
	appleService := social.NewAppleService(&cfg.Apple, userService, invitationGate, clientService, zapLogger)

	// Initialize Claims Service
	claimsRepo := claims.NewRepository(db)
	claimsService := claims.NewService(claimsRepo, zapLogger)
	termsService := terms.NewService(db)

	// Initialize email services
	var emailService email.EmailService

	if cfg.Email.UseSendway {
		// Use Sendway (Production)
		zapLogger.Info("Using Sendway Email Service",
			zap.String("baseURL", cfg.Email.SendwayBaseURL))

		sendwayConfig := email.SendwayEmailConfig{
			BaseURL: cfg.Email.SendwayBaseURL,
			APIKey:  cfg.Email.SendwayAPIKey,
			Senders: mailSenders,
		}
		emailService = email.NewSendwayEmailService(sendwayConfig, zapLogger)
	} else {
		zapLogger.Info("Sending mail through SMTP",
			zap.String("smtpHost", cfg.Email.SMTPHost), zap.Int("smtpPort", cfg.Email.SMTPPort),
			zap.String("security", cfg.Email.SMTPSecurity), zap.Bool("authenticates", cfg.Email.SMTPUser != ""))

		smtpConfig := email.Config{
			SMTPHost:     cfg.Email.SMTPHost,
			SMTPPort:     cfg.Email.SMTPPort,
			SMTPUsername: cfg.Email.SMTPUser,
			SMTPPassword: cfg.Email.SMTPPassword,
			SMTPSecurity: cfg.Email.SMTPSecurity,
			FromEmail:    cfg.Email.FromEmail,
			FromName:     cfg.Email.FromName,
		}
		emailService = email.NewService(smtpConfig, zapLogger)
	}

	// Requests that send mail answer without waiting for the mail service:
	// mailSenders at once, and up to 256 messages waiting for one.
	mailer := email.NewAsync(emailService, zapLogger, mailSenders, 256)

	emailRepo := email.NewRepository(db)

	// Create services struct for handlers
	services := &service.Services{
		UserService:   userService,
		ClientService: clientService,
	}

	// Initialize Application Insights telemetry client (optional)
	telemetryClient := telemetry.NewClient(&cfg.ApplicationInsights, zapLogger)

	// Initialize Fiber app
	app := fiber.New(fiber.Config{
		ErrorHandler: middleware.ErrorHandler,
		// Login, consent and logout flow ids are Hydra challenges of 1-2 KB and
		// travel in URLs. Fiber's 4 KB default for the request line plus headers
		// leaves too little room once cookies are added: at the issuer's address
		// a browser sends one session for each tenant.
		ReadBufferSize: 32 * 1024,
	})

	// Middleware
	app.Use(logger.New())
	app.Use(recover.New())
	// The deployment's own origins come from configuration; an application's
	// origins come from its client registration, so a new application needs
	// no redeploy.
	app.Use(middleware.CORS(cfg.CORS.AllowedOrigins,
		middleware.RememberOrigins(clientService.AllowsOrigin, time.Minute),
		middleware.RememberOrigins(loginDomains.ProvedOrigin, time.Minute)))
	app.Use(middleware.RequestLogger(zapLogger))
	app.Use(telemetry.RequestTracking(telemetryClient, zapLogger))

	// Health check. It names the migrations this binary ships, so a deployment
	// can check the database against what was deployed.
	shippedMigrations, err := database.ShippedVersions()
	if err != nil {
		return nil, fmt.Errorf("failed to read the migrations built into the binary: %w", err)
	}
	app.Get("/health", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"status":     "ok",
			"service":    "authway",
			"version":    cfg.App.Version,
			"migrations": shippedMigrations,
			"timestamp":  c.Context().Time(),
		})
	})

	// Public configuration endpoint for OIDC discovery
	// Clients can use this to discover the Hydra (OIDC Authority) URL
	// Bootstrap document for an application or the SDK: the OIDC issuer, the
	// backend that serves Authway's own API, and the login UI. Everything else
	// an application needs comes from the issuer's OpenID Connect discovery
	// document. It is the one such document — the contract describes it.
	app.Get("/.well-known/authway-config", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"issuer":  cfg.Hydra.PublicURL,
			"api_url": cfg.App.BaseURL,
			// The login UI's public address. Advertised so applications can
			// link to it, and so the deploy gate can read back the value this
			// instance actually got — a wrong one means every emailed link 404s.
			"auth_ui": cfg.App.FrontendURL,
			"version": cfg.App.Version,
		})
	})

	// Feature services (audit, webhooks, invitations, ...) are initialized
	// early so the audit.Service is available to wire into write-path handlers
	// below. Route registration still happens later once jwtAuth/adminAuth are
	// constructed.
	addressProofs := user.NewAddressProofs(db)
	consoleURL := ""
	if urls := cfg.App.ConsoleURLs(); len(urls) > 0 {
		consoleURL = urls[0]
	}
	newFeatureServices := InitNewFeatureServices(db, zapLogger, userService, tenantService, mailer, auditService, cfg.App.FrontendURL, consoleURL, cfg.Security.AllowPrivateTargets, totpCipher, signInState, handler.FirstProofByLink(hydraClient, addressProofs, userService, zapLogger))

	serviceClientService := serviceclient.NewService(db, zapLogger, hydraClient)
	operated := serviceclient.NewOperated(db)
	serviceClientHandler := handler.NewServiceClientHandler(serviceClientService, zapLogger, newFeatureServices.AuditService)

	// Admin handler depends on audit.Service so auth failures surface in
	// audit_logs (see pkg/admin/handler.go logAuthFailure).
	adminHandler := admin.NewHandler(zapLogger, cfg.Admin.APIKey, newFeatureServices.AuditService)

	// Initialize MFA Service — constructed before authHandler because Login()
	// now needs it to gate acceptance on TOTPEnabled.
	mfaService := mfa.NewService(db, userService, zapLogger, cfg.App.Name, totpCipher)

	// Initialize handlers
	// Every sign-in opens a session as long as its tenant says, and owes the
	// documents its tenant asks its users to accept.
	signInPolicy := handler.SignInPolicy{
		Sessions: handler.SessionPolicy{Timeout: tenantService.SessionTimeout, Slides: tenantService.SlidingSessions},
		Terms:    termsService,
	}
	socialHandler := handler.NewSocialHandlerWithAllProviders(googleService, githubService, microsoftService, appleService, userService, clientService, hydraClient, zapLogger, newFeatureServices.AuditService, handler.NewOAuthStateStore(signInState), cfg.App.FrontendURL, signInPolicy)
	// A consent to a client's delegation scope grants a delegation.
	delegationService := delegation.NewService(db, cfg.TestAccounts.Enabled)
	approvals := delegation.NewApprovals(db)
	delegationHandler := delegation.NewHandler(delegationService, hydraClient, newFeatureServices.AuditService, zapLogger)
	authHandler := handler.NewAuthHandler(userService, clientService, claimsService, mfaService, hydraClient, zapLogger, newFeatureServices.AuditService, signInState, socialHandler, signInPolicy)
	authHandler.GrantsDelegations(delegationService)
	authHandler.AnnouncesSignupMode(tenantService.SignupMode)
	authHandler.AnnouncesSignupDomains(tenantService.SignupDomains)
	authHandler.AnnouncesSignupContact(tenantService.SignupContact)
	authHandler.AnnouncesSignupApproval(tenantService.ApprovesSignup)
	socialHandler.PassesOnRequests(newFeatureServices.InvitationHandler)
	// Passkeys are scoped to the login UI's host. Where that cannot be a
	// relying party id (an IP address, an id the host is not within) they are
	// off, and the endpoints say so; nothing else depends on them.
	passkeyService := user.NewPasskeyService(db, zapLogger)
	var passkeyCeremonies *passkey.Ceremonies
	if rpID, rpOrigins, rpErr := cfg.PasskeyRelyingParty(); rpErr != nil {
		zapLogger.Warn("Passkeys are not available", zap.Error(rpErr))
	} else if ceremonies, newErr := passkey.New(passkey.Config{RPID: rpID, RPName: cfg.App.Name, Origins: rpOrigins}, signInState, passkeyService, userService); newErr != nil {
		zapLogger.Warn("Passkeys are not available", zap.Error(newErr))
	} else {
		passkeyCeremonies = ceremonies
	}
	authHandler.GrantsPasskeys(passkeyCeremonies)
	// Accounts an administrator creates without mail sign in first — or, if a
	// program operates them, only — by single-use tickets.
	signInTickets := user.NewTickets(db)
	// The passkeys that are an account's own ways in: not a login domain's.
	passkeyCount := func(id uuid.UUID) (int, error) {
		keys, err := passkeyService.List(id)
		n := 0
		for _, k := range keys {
			if k.IsAWayIn() {
				n++
			}
		}
		return n, err
	}
	authHandler.AcceptsTickets(signInTickets, tenantService.AutomationAccounts, passkeyCount)
	testAccounts := testaccount.NewStore(db)
	if cfg.TestAccounts.Enabled {
		authHandler.OffersTestAccounts(testAccounts)
		zapLogger.Warn("Test accounts are on: anyone who reaches the login screen can sign in as one (AUTHWAY_TEST_ACCOUNTS_ENABLED)", zap.String("environment", cfg.App.Environment))
	}
	authHandler.OpensScreensAt(loginDomains)
	// A mail link of an invitation, a sign-in or a reset asked from an application with
	// a proved login domain opens at that host. Its token is redeemed only
	// while the tenant still proves the host, from a page there or on the
	// deployment's own origins.
	mailLinks := logindomain.NewLinkGuard(loginDomains, append([]string{originOf(cfg.App.FrontendURL), originOf(cfg.App.BaseURL)}, cfg.CORS.AllowedOrigins...)...)
	newFeatureServices.InvitationService.OpensLinksAt(loginDomains)
	newFeatureServices.InvitationHandler.ChecksLinksWith(mailLinks)
	authHandler.OffersHostPasskeys(handler.NewPasskeyOfferStore(signInState), passkeyService.List)
	createdAccounts := handler.NewCreatedAccounts(userService, signInTickets, clientService, tenantService.GetTenantByID, passkeyCount, newFeatureServices.AuditService, zapLogger).KeepsOperators(operated, hydraClient)
	passkeyHandler := handler.NewPasskeyHandler(userService, passkeyService, clientService, passkeyCeremonies, tenantService.Name, newFeatureServices.AuditService, zapLogger)
	passkeyHandler.RevokesSessionsWith(hydraClient)
	clientHandler := handler.NewClientHandler(services, zapLogger, newFeatureServices.AuditService)
	emailHandler := handler.NewEmailHandler(emailRepo, mailer, userService, clientService, hydraClient, validate, zapLogger, newFeatureServices.AuditService, tenantService.Name, cfg.App.FrontendURL).LimitsMailPerAccount(signInState).AnnouncesSignupMode(tenantService.SignupMode).AnnouncesSignupContact(tenantService.SignupContact).OpensScreensAt(loginDomains, mailLinks).ProvesAddressesFor(signInState, addressProofs)
	people := user.NewPeople(db)
	authHandler.KeepsAPeopleManager(people)
	groups := group.NewStore(db)
	groupHandler := group.NewHandler(groups, tenantService, newFeatureServices.AuditService, zapLogger)
	authHandler.TellsGroups(groups.Claims)
	applicationRoles := approle.NewStore(db)
	applicationHandler := approle.NewHandler(applicationRoles, tenantService, newFeatureServices.AuditService, zapLogger)
	groupHandler.GuardsAdding(applicationHandler.GuardGroup)
	userHandler := handler.NewUserHandler(services, hydraClient, zapLogger, newFeatureServices.AuditService).NamesPeopleManagers(people)
	peopleHandler := handler.NewPeopleHandler(people, userService, clientService, newFeatureServices.InvitationHandler, emailHandler, hydraClient, tenantService.Name, handler.PeopleGroups{Groups: groupHandler, Editable: tenantService.PeopleManagersEditGroups}, newFeatureServices.AuditService, zapLogger)
	addresses := user.NewAddresses(db, totpCipher)
	emailChangeHandler := &handler.EmailChangeHandler{
		Users: userService, Clients: clientService, Addresses: addresses, Tenants: tenantService.GetTenantByID,
		Pending: signInState, Codes: totpCipher, Mail: mailer, Send: emailService, Sessions: hydraClient,
		Authentications: handler.NewAuthenticationStore(signInState), Reset: emailHandler.MailReset,
		FrontendURL: cfg.App.FrontendURL, Validate: validate, Audit: newFeatureServices.AuditService, Logger: zapLogger,
	}
	mfaHandler := handler.NewMFAHandler(mfaService, userService, zapLogger, newFeatureServices.AuditService, hydraClient)

	// The authorization server sends the browser here to start a login; it is
	// handed on to the login UI with an opaque flow id. The paths sit under
	// /flows so the API and the login UI can share one origin: the UI's own
	// screens are /login, /consent, /logout and /device.
	flowEntryHandler := handler.NewFlowEntryHandler(cfg.App.FrontendURL, authHandler)
	flowEntryHandler.OpensScreensWith(authHandler)
	flowEntryHandler.KnowsBrowsersWith(handler.NewBrowsers(hydraClient, sessionRecords, strings.HasPrefix(cfg.App.BaseURL, "https://"), zapLogger))
	loginRateLimit := ratelimitmw.LoginRateLimit(signInState)
	// Neither has a failure to count: every request counts, against a ceiling an
	// office signing in together behind one address stays far below.
	flowStartLimit := ratelimitmw.FlowStartRateLimit(signInState)
	redeemLimit := ratelimitmw.TokenRedemptionRateLimit(signInState, cfg.Limits.RedemptionsPer15Minutes)
	mailLimit := ratelimitmw.MailRequestRateLimit(signInState)
	app.Get("/flows/login", flowEntryHandler.Login)
	app.Get("/flows/consent", flowEntryHandler.Consent)
	app.Get("/flows/logout", flowEntryHandler.Logout)
	app.Get("/flows/device", flowEntryHandler.Device)

	// Onboarding is invitation-only — public self-registration removed (D-a/B).
	// Users are created by accepting an invitation (POST
	// /api/v1/invitations/accept). There is deliberately no admin "create user"
	// endpoint: an admin onboards someone by issuing an invitation with the
	// admin API key (system-actor invite, NULL inviter_id — migration 016).
	// First-time social and magic-link sign-ins pass the same gate
	// (invitation.Gate.Admits), which a tenant opens with signup_mode.

	// Social provider callbacks. Sign-in starts at
	// /api/v1/login-flows/:flow/social/:provider.
	app.Get("/auth/google/callback", socialHandler.GoogleCallback)
	app.Get("/auth/github/callback", socialHandler.GitHubCallback)
	app.Get("/auth/microsoft/callback", socialHandler.MicrosoftCallback)
	app.Post("/auth/apple/callback", socialHandler.AppleCallback) // Apple uses POST with form_post response mode
	app.Get("/auth/apple/callback", socialHandler.AppleCallback)

	// The token endpoint discovery advertises: it passes every grant the
	// authorization server knows on to it unchanged, and answers the ones
	// Authway assembles itself.
	// What a tenant allows its service credential to issue as machine-to-machine
	// clients, and the clients issued within it.
	m2mService := m2m.NewService(db)
	m2mIssuer := m2m.NewIssuer(db, m2mService, hydraClient, cfg.Limits.M2MClientsPerTenant, zapLogger)
	registrations := handler.RegisteredClients(clientService, serviceClientService, m2mIssuer)
	logoutFlowHandler := handler.NewLogoutFlowHandler(hydraClient, authHandler, registrations, zapLogger)
	tokenEndpoint := handler.NewTokenEndpoint(cfg.Hydra.EngineURL(), registrations, zapLogger)
	tokenEndpoint.ReadsAudiencesWith(hydraClient)
	// A client exchanges a delegation there (RFC 8693): the authorization
	// server issues the token by its assertion grant, on an assertion signed
	// with a key kept in the database. Without the key, no exchange.
	if signer, err := delegation.LoadSigner(db, totpCipher); err != nil {
		zapLogger.Error("Token exchange is off: the delegation signing key could not be loaded", zap.Error(err))
	} else {
		exchanger = delegation.NewExchanger(delegationService, signer, hydraClient, handler.ClientExchangeScopes(clientService), cfg.App.BaseURL)
		// A client acting for a user may ask them to approve one action; the
		// user answers on the login UI's approval screen.
		exchanger.HandlesApprovals(approvals, handler.NewEngineClientAuth(cfg.Hydra.EngineURL(), clientService, signInState, zapLogger), strings.TrimRight(cfg.App.FrontendURL, "/")+"/approve")
		tokenEndpoint.ExchangesDelegations(exchanger, newFeatureServices.AuditService)
	}
	app.Post("/oauth2/token", tokenEndpoint.Token)
	// The authorization endpoint discovery advertises: every request goes on
	// to the authorization server's, and a client named by the address of its
	// metadata document is first registered with the tenant that trusts it
	// (dev-docs/client-metadata-documents.md).
	clientDocuments := clientdoc.NewStore(db, cfg.Security.AllowPrivateTargets)
	clientAdmitter := clientdoc.NewAdmitter(db, clientDocuments, clientdoc.NewFetcher(outbound.Policy{AllowPrivate: cfg.Security.AllowPrivateTargets}), clientService, signInState, zapLogger)
	documentsVouch = clientAdmitter.Vouches
	authorizationEndpoint := handler.NewAuthorizationEndpoint(cfg.Hydra.PublicURL, strings.TrimRight(cfg.App.FrontendURL, "/")+"/error", clientAdmitter, clientService, zapLogger)
	// Letting such a client in may read its document and register a loopback
	// port, for anyone who sends the request: those requests are bounded per
	// address, the rest pass untouched.
	documentClientLimit := handler.OnlyForDocumentClients(ratelimitmw.FlowStartRateLimit(signInState))
	app.Get("/oauth2/authorize", documentClientLimit, authorizationEndpoint.Authorize)
	app.Post("/oauth2/authorize", documentClientLimit, authorizationEndpoint.Authorize)
	// The authorization server's browser endpoints, for a deployment that routes
	// the issuer's address here: one session per tenant in a browser
	// (dev-docs/tenant-sessions.md).
	sessionFront := handler.NewSessionFront(cfg.Hydra.EngineURL(), cfg.Hydra.PublicURL, cfg.App.BaseURL, strings.TrimRight(cfg.App.FrontendURL, "/")+"/error", registrations, hydraClient, authHandler, zapLogger)
	app.Get("/oauth2/auth", sessionFront.Authorize)
	app.Post("/oauth2/auth", sessionFront.Authorize)
	app.Get("/oauth2/device/verify", sessionFront.Authorize)
	app.Get("/oauth2/sessions/logout", sessionFront.SignOut)
	app.Post("/oauth2/sessions/logout", sessionFront.SignOut)
	if exchanger.OffersApprovals() {
		app.Post("/oauth2/approval-requests", tokenEndpoint.ApprovalRequests)
	}
	// The provider's metadata as Authway offers it — reached at the issuer's
	// address where the deployment routes it here (docs/DEPLOYMENT.md).
	discovery := handler.NewDiscovery(cfg.Hydra.EngineURL(), cfg.App.BaseURL, exchanger != nil, exchanger.OffersApprovals(), zapLogger)
	app.Get("/.well-known/openid-configuration", discovery.Serve)
	app.Get("/.well-known/oauth-authorization-server", discovery.Serve)
	accountStanding := handler.AccountStanding{Agents: operated}
	if !cfg.TestAccounts.Enabled {
		accountStanding.IsTestAccount = testAccounts.Has
	}
	// Whether a person may do something in an application: the application asks
	// (OpenID AuthZEN Authorization API 1.0, dev-docs/application-roles.md).
	evaluation := &handler.EvaluationHandler{
		Callers: handler.NewClientCallers(clientService), Roles: applicationRoles, Users: userService,
		Standing: accountStanding, AutomationAccounts: tenantService.AutomationAccounts, BaseURL: cfg.App.BaseURL, Logger: zapLogger,
	}
	app.Get("/.well-known/authzen-configuration", evaluation.Metadata)
	app.Post("/access/v1/evaluation", ratelimitmw.LoginRateLimit(signInState), evaluation.Evaluate)
	// The authorization server calls this before it issues a token. Served
	// only when the deployment set the key the authorization server presents.
	if len(cfg.Hydra.TokenHookKeys) > 0 {
		authHandler.TellsRoles(applicationRoles)
		// A ticket is used up by the hook, so without one none is exchanged.
		if exchanger != nil {
			exchanger.ExchangesAccessTokens(&handler.AccessTokenExchange{
				Tokens: hydraClient, Clients: clientService, Users: userService, Accounts: accountStanding, Sessions: sessionRecords, Registrations: registrations,
			})
			exchanger.ExchangesTickets(handler.NewTicketExchange(authHandler, signInTickets, clientService, zapLogger))
		}
		hook := handler.NewTokenHook(cfg.Hydra.TokenHookKeys, exchanger, registrations, zapLogger).RefusesOutdatedSignIns(userService, signInState).RefusesAccounts(accountStanding).TellsRoles(applicationRoles).TellsGroups(groups.Claims).RecordsGrants(sessionGrants)
		app.Post("/internal/token-hook", hook.Hook)
	}

	// API routes
	// API v1 routes
	v1 := app.Group("/api/v1")

	// Email verification and password reset routes
	emailHandler.RegisterRoutes(v1, redeemLimit, mailLimit)

	// What this deployment offers, so screens show only what works.
	capabilities := handler.NewCapabilitiesHandler(socialHandler)
	if passkeyCeremonies != nil {
		capabilities.OffersPasskeys()
	}
	if cfg.BreachedPassword.Check {
		capabilities.ChecksBreachedPasswords()
	}
	if exchanger != nil {
		capabilities.ExchangesDelegations()
	}
	agentScreen := ""
	if urls := cfg.App.ConsoleURLs(); len(urls) > 0 {
		agentScreen = urls[0]
		capabilities.GivesAgentsAccess()
	}
	if exchanger.OffersTickets() {
		capabilities.ExchangesTickets()
	}
	if exchanger.OffersAccessTokens() {
		capabilities.ExchangesAccessTokens()
	}
	if exchanger.OffersApprovals() {
		capabilities.TakesApprovalRequests()
	}
	if len(cfg.Hydra.TokenHookKeys) > 0 {
		capabilities.TellsApplicationRoles()
	}
	if cfg.TestAccounts.Enabled {
		capabilities.OffersTestAccounts()
	}
	v1.Get("/capabilities", capabilities.Get)
	v1.Get("/account-entry", handler.NewAccountEntryHandler(clientService, cfg.App.FrontendURL, zapLogger).Get)

	// A resource server asks whether a token is still good (RFC 7662). The
	// caller is a confidential client, not a user and not an administrator.
	// Wrong credentials count against the caller's address like failed
	// sign-ins do: each one costs a deliberately slow secret check.
	v1.Post("/oauth2/introspect", ratelimitmw.LoginRateLimit(signInState), handler.NewIntrospectionHandler(clientService, hydraClient, zapLogger).WithMachineClients(m2mIssuer).TellsRoles(applicationRoles).Introspect)

	// What the sign-in screen should do with a login flow: show the form (and
	// which sign-in methods the client allows) or redirect.
	v1.Get("/login-flows/:flow", authHandler.GetLoginFlow)
	v1.Post("/login-flows/:flow/password", loginRateLimit, authHandler.SubmitPassword)
	v1.Post("/login-flows/:flow/ticket", loginRateLimit, authHandler.SubmitTicket)
	v1.Post("/login-flows/:flow/test-account", loginRateLimit, authHandler.ChooseTestAccount)
	v1.Post("/login-flows/:flow/passkey/begin", flowStartLimit, authHandler.BeginPasskeyLogin)
	v1.Post("/login-flows/:flow/passkey/finish", loginRateLimit, authHandler.FinishPasskeyLogin)
	// A sign-in accepted at a login domain may make a passkey for the host.
	v1.Post("/login-flows/:flow/passkey-offer/begin", flowStartLimit, authHandler.BeginPasskeyOffer)
	v1.Post("/login-flows/:flow/passkey-offer/finish", loginRateLimit, authHandler.FinishPasskeyOffer)
	v1.Post("/login-flows/:flow/mfa", loginRateLimit, authHandler.VerifyMFALogin)
	v1.Post("/login-flows/:flow/mfa/recovery", loginRateLimit, authHandler.VerifyMFARecoveryLogin)
	// The documents the user's tenant asks them to accept, once every factor
	// has passed. The terms_challenge is the credential, as mfa_challenge is.
	v1.Get("/login-flows/:flow/terms", authHandler.GetOwedTerms)
	v1.Post("/login-flows/:flow/terms", authHandler.AcceptTerms)
	v1.Post("/login-flows/:flow/terms/decline", authHandler.DeclineTerms)
	// A page navigation (not fetch): the browser goes on to the provider.
	v1.Get("/login-flows/:flow/social/:provider", flowStartLimit, socialHandler.StartSocialLogin)

	// Accepting an invitation with a provider: the accept screen offers it
	// (the lookup's sign_in_with), the start is a page navigation, and the
	// receipt is what the screen shows once it is accepted.
	socialHandler.SetInvitations(newFeatureServices.InvitationService)
	socialHandler.ChecksInvitationLinksWith(mailLinks)
	newFeatureServices.InvitationHandler.SetSignInOffer(socialHandler.OfferForInvitation)
	v1.Get("/invitations/token/:token/social/:provider", flowStartLimit, socialHandler.StartInvitationSocial)
	v1.Get("/invitations/receipts/:id", socialHandler.InvitationReceipt)

	// Emailed sign-in links: sent from the login screen, redeemed from the
	// link's landing page in the same browser.
	magicLinkHandler := handler.NewMagicLinkFlowHandler(authHandler, newFeatureServices.PasswordlessService).ChecksLinksWith(mailLinks).PassesOnRequests(newFeatureServices.InvitationHandler)
	v1.Post("/login-flows/:flow/magic-link", ratelimitmw.MagicLinkRateLimit(signInState), magicLinkHandler.Send)
	v1.Post("/login-flows/:flow/address-proof", mailLimit, emailHandler.SendAddressProof)
	v1.Post("/login-flows/:flow/approval-awaited", authHandler.ApprovalAwaited)
	v1.Post("/magic-links/inspect", magicLinkHandler.Inspect)
	v1.Post("/magic-links/redeem", loginRateLimit, magicLinkHandler.Redeem)
	v1.Post("/login-flows/:flow/magic-link/code", loginRateLimit, magicLinkHandler.RedeemCode)

	// Consent and logout screens: what to ask, and the user's answer.
	v1.Get("/consent-flows/:flow", authHandler.GetConsentFlow)
	v1.Post("/consent-flows/:flow/accept", authHandler.AcceptConsent)
	v1.Post("/consent-flows/:flow/reject", authHandler.RejectConsent)
	v1.Post("/logout-flows/:flow", logoutFlowHandler.CompleteLogout)
	// A device sign-in (RFC 8628): the code the user typed on the device page.
	deviceFlowHandler := handler.NewDeviceFlowHandler(hydraClient, zapLogger)
	v1.Post("/device-flows/:flow", loginRateLimit, deviceFlowHandler.SubmitUserCode)

	// JWT middleware for authenticated routes (supports both JWT and opaque tokens)
	jwtAuth := middleware.JWTAuth(zapLogger, hydraClient, db)
	// What changes the account itself: a test account is its description's,
	// shared by whoever chooses it, and nobody's to change from inside.
	ownAccount := middleware.RefuseTestAccounts(testAccounts.Has, zapLogger)

	// The signed-in user's own profile. There is no lookup by id: any signed-in
	// user could read another's email and name with it, whatever their tenant.
	v1.Get("/profile/me", jwtAuth, authHandler.ProfileMe)
	v1.Delete("/profile/me", jwtAuth, ownAccount, authHandler.DeleteMe)
	v1.Post("/users/password", jwtAuth, ownAccount, loginRateLimit, authHandler.ChangePassword)
	// Moving the account to another address: the account application's token
	// only, and a code from the new mailbox. The old one undoes it.
	v1.Get("/users/email-change", jwtAuth, emailChangeHandler.Get)
	v1.Post("/users/email-change", jwtAuth, ownAccount, emailChangeHandler.Start)
	v1.Delete("/users/email-change", jwtAuth, ownAccount, emailChangeHandler.Cancel)
	v1.Post("/users/email-change/confirm", jwtAuth, ownAccount, emailChangeHandler.Confirm)
	v1.Post("/email-changes/undo", redeemLimit, emailChangeHandler.Undo)
	v1.Get("/users/connections", jwtAuth, authHandler.ListConnections)
	v1.Delete("/users/connections/:connection", jwtAuth, ownAccount, authHandler.RemoveConnection)
	// Adding another provider account: the token's user starts it, the browser
	// goes to the provider and back, and the token completes it.
	v1.Get("/users/connections/available", jwtAuth, socialHandler.ListLinkableProviders)
	v1.Post("/users/connections/:provider/link", jwtAuth, ownAccount, loginRateLimit, socialHandler.StartConnectionLink)
	v1.Get("/users/connections/link/:ticket", socialHandler.RunConnectionLink)
	v1.Post("/users/connections/link/complete", jwtAuth, ownAccount, loginRateLimit, socialHandler.CompleteConnectionLink)
	// The user's passkeys: the account application's token only.
	v1.Get("/users/passkeys", jwtAuth, passkeyHandler.List)
	v1.Post("/users/passkeys/register/begin", jwtAuth, ownAccount, passkeyHandler.BeginRegistration)
	v1.Post("/users/passkeys/register/finish", jwtAuth, ownAccount, loginRateLimit, passkeyHandler.FinishRegistration)
	v1.Delete("/users/passkeys/:id", jwtAuth, ownAccount, passkeyHandler.Remove)
	// Where the user is signed in: the account application's token only.
	v1.Get("/users/signed-in-devices", jwtAuth, handler.NewSignedInDevicesHandler(clientService, userService, sessionGrants, sessionRecords, zapLogger).List)
	// What the user let clients do for them while they are away, and taking
	// it back.
	v1.Get("/users/delegations", jwtAuth, delegationHandler.ListMine)
	v1.Delete("/users/delegations/:id", jwtAuth, delegationHandler.RevokeMine)
	// What a client asks the user to approve, and the user's answer — on the
	// approval screen (the account application's token only).
	approvalHandler := handler.NewApprovalHandler(approvals, clientService, newFeatureServices.AuditService, zapLogger)
	v1.Get("/users/approvals/:id", jwtAuth, approvalHandler.Get)
	v1.Post("/users/approvals/:id/approve", jwtAuth, approvalHandler.Approve)
	v1.Post("/users/approvals/:id/deny", jwtAuth, approvalHandler.Deny)

	// Logout route - direct session revocation.
	// Requires a valid bearer token: the subject to revoke is taken from the
	// validated token, so a caller can only revoke their own sessions.
	v1.Post("/logout", jwtAuth, authHandler.Logout)

	// Admin auth — accepts EITHER the long-lived AUTHWAY_ADMIN_API_KEY (for
	// programmatic callers like CI/curl) or a console account's access token.
	// Fail-closed on missing key.
	adminAuth := adminHandler.GetAdminConsoleAuth()

	// Accepts either full admin auth or a scoped service_client credential —
	// see admin.Handler.GetClientAuth and ClientHandler.createScoped.
	clientCreateAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.clients:write", serviceclient.AgentClients)
	// An agent changes the applications it registered, or with a permission of
	// its own any of them (agentMayTouch); no other service credential does.
	clientChangeAuth := adminHandler.GetAgentAuth(hydraClient, serviceClientService, serviceclient.AgentClients, serviceclient.AgentAllClients)
	// Of accounts, an agent reaches those a program operates.
	agentAccountsAuth := func(param string) fiber.Handler {
		return serviceclient.AgentsReachOnly(param, func(id uuid.UUID) bool {
			u, err := userService.GetByID(id)
			return err == nil && u.IsAutomation()
		})
	}

	// Client management routes (admin-only — config changes affect OAuth security posture)
	v1.Post("/clients", clientCreateAuth, clientHandler.Create)
	// Which clients the authorization server holds differently from Authway —
	// read only; registered before /clients/:id so the name is not an id.
	v1.Get("/clients/engine-drift", adminAuth, tenantscope.RequirePlatform(), clientHandler.EngineDrift)
	v1.Get("/clients/:id", clientChangeAuth, clientHandler.Get)
	v1.Put("/clients/:id", clientChangeAuth, clientHandler.Update)
	v1.Delete("/clients/:id", clientChangeAuth, clientHandler.Delete)
	v1.Get("/clients", clientChangeAuth, clientHandler.List)
	v1.Post("/clients/:id/regenerate-secret", clientChangeAuth, clientHandler.RegenerateSecret)

	// Client Google OAuth configuration routes (admin-only)

	// Client Hydra sync (admin operation for one-time migration)
	v1.Post("/clients/sync-hydra", adminAuth, tenantscope.RequirePlatform(), clientHandler.SyncToHydra)

	// Claims stored for a user go into the tokens issued to them, so only a
	// trusted party writes them: the admin API, or a tenant's service
	// credential granted admin.claims:write (scoped to that tenant's users).
	claimsHandler := claims.NewHandler(claimsService, userService, auditService, zapLogger)
	claimsAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.claims:write", serviceclient.AgentAccounts)
	v1.Get("/users/:id/claims", claimsAuth, agentAccountsAuth("id"), claimsHandler.List)
	v1.Patch("/users/:id/claims", claimsAuth, agentAccountsAuth("id"), claimsHandler.Patch)

	// The documents a tenant's users accept at sign-in: the tenant's own
	// business, so its service credential may keep them (admin.terms:write),
	// as may the admin API.
	termsHandler := terms.NewHandler(termsService, tenantService, userService, auditService, zapLogger)
	termsAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.terms:write")
	v1.Get("/tenants/:id/terms", termsAuth, termsHandler.List)
	v1.Put("/tenants/:id/terms/:kind", termsAuth, termsHandler.Publish)
	v1.Delete("/tenants/:id/terms/:kind", termsAuth, termsHandler.Retire)
	v1.Get("/users/:id/terms-acceptances", termsAuth, termsHandler.Acceptances)

	// MFA management routes (authenticated users). Registered before the
	// admin routes on /users/:id: a route matches in the order it was
	// registered, and "mfa" would otherwise be taken for a user id — which
	// is how turning the second factor off was answered by the admin route
	// (401) instead of ever reaching its handler.
	v1.Post("/users/mfa/setup", jwtAuth, ownAccount, mfaHandler.SetupMFA)
	v1.Post("/users/mfa/verify", jwtAuth, ownAccount, mfaHandler.VerifyMFA)
	v1.Delete("/users/mfa", jwtAuth, ownAccount, loginRateLimit, mfaHandler.DisableMFA)
	v1.Get("/users/mfa/status", jwtAuth, mfaHandler.GetMFAStatus)
	v1.Post("/users/mfa/recovery/regenerate", jwtAuth, ownAccount, loginRateLimit, mfaHandler.RegenerateRecoveryCodes)

	// User management routes. A tenant's service credential may read its
	// users (admin.users:read) and change them (admin.users:write) — what a
	// product's own support console needs; deleting an account stays with the
	// admin API.
	usersReadAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.users:read")
	accountsReadAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.users:read", serviceclient.AgentAccounts)
	usersWriteAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.users:write", serviceclient.AgentAccounts)
	v1.Get("/delegations", adminAuth, delegationHandler.List)
	v1.Delete("/delegations/:id", adminAuth, delegationHandler.Revoke)
	v1.Get("/users", accountsReadAuth, userHandler.List)
	v1.Post("/users", usersWriteAuth, createdAccounts.Create)
	v1.Post("/users/:id/sign-in-tickets", usersWriteAuth, agentAccountsAuth("id"), createdAccounts.IssueTicket)
	// An account's passkeys, for recovering from a lost device. Removing one
	// can reopen the account to a sign-in ticket, so it is the admin API's
	// alone, as deleting the account is.
	v1.Get("/users/:id/passkeys", usersReadAuth, passkeyHandler.ListForAccount)
	v1.Delete("/users/:id/passkeys/:passkey", adminAuth, passkeyHandler.RemoveForAccount)
	// So is turning off a second factor its owner has lost: it takes away what
	// stands between a stolen password and the account.
	v1.Delete("/users/:id/mfa", adminAuth, mfaHandler.ResetForAccount)
	// And moving an account to another address, which its person finishes.
	v1.Get("/users/:id/email-change", adminAuth, emailChangeHandler.GetForAccount)
	v1.Post("/users/:id/email-change", adminAuth, emailChangeHandler.StartForAccount)
	v1.Delete("/users/:id/email-change", adminAuth, emailChangeHandler.WithdrawForAccount)
	v1.Delete("/users/:id/held-addresses/:held", adminAuth, emailChangeHandler.ReleaseForAccount)
	// Who may suspend an account may do the lesser thing.
	accountSessions := &handler.AccountSessionsHandler{Users: userService, Sessions: hydraClient, Audit: newFeatureServices.AuditService, Logger: zapLogger}
	v1.Delete("/users/:id/sessions", usersWriteAuth, agentAccountsAuth("id"), accountSessions.End)
	v1.Post("/users/search", usersReadAuth, userHandler.Search)
	v1.Get("/users/:id", accountsReadAuth, agentAccountsAuth("id"), userHandler.Get)
	v1.Put("/users/:id", usersWriteAuth, agentAccountsAuth("id"), userHandler.Update)
	v1.Delete("/users/:id", adminHandler.GetAgentAuth(hydraClient, serviceClientService, serviceclient.AgentAccounts), agentAccountsAuth("id"), userHandler.Delete)

	// Groups of a tenant's people, told to its applications (dev-docs/groups.md).
	groupsReadAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.groups:read")
	groupsWriteAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.groups:write")
	// An agent reads what groups there are and puts its accounts in them.
	groupsNamedAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.groups:read", serviceclient.AgentAccounts)
	groupMemberAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.groups:write", serviceclient.AgentAccounts)
	v1.Get("/groups", groupsNamedAuth, groupHandler.List)
	v1.Post("/groups", groupsWriteAuth, groupHandler.Create)
	v1.Get("/groups/:id", groupsReadAuth, groupHandler.Get)
	v1.Put("/groups/:id", groupsWriteAuth, groupHandler.Update)
	v1.Delete("/groups/:id", groupsWriteAuth, groupHandler.Delete)
	v1.Get("/groups/:id/members", groupsReadAuth, groupHandler.Members)
	v1.Put("/groups/:id/members/:user", groupMemberAuth, agentAccountsAuth("user"), groupHandler.AddMember)
	v1.Delete("/groups/:id/members/:user", groupMemberAuth, agentAccountsAuth("user"), groupHandler.RemoveMember)
	v1.Get("/users/:id/groups", groupsNamedAuth, agentAccountsAuth("id"), groupHandler.OfUser)

	// The applications of a tenant, their roles and who has them
	// (dev-docs/application-roles.md).
	applicationsRead := adminHandler.GetClientAuth(hydraClient, serviceClientService, approle.ScopeRead)
	applicationsWrite := adminHandler.GetClientAuth(hydraClient, serviceClientService, approle.ScopeWrite)
	rolesAssign := adminHandler.GetClientAuth(hydraClient, serviceClientService, approle.ScopeAssign)
	v1.Get("/applications", applicationsRead, applicationHandler.List)
	v1.Post("/applications", applicationsWrite, applicationHandler.Create)
	v1.Get("/applications/:id", applicationsRead, approle.Reached, applicationHandler.Get)
	v1.Put("/applications/:id", applicationsWrite, approle.Reached, applicationHandler.Update)
	v1.Delete("/applications/:id", applicationsWrite, approle.Reached, applicationHandler.Delete)
	v1.Get("/applications/:id/roles", applicationsRead, approle.Reached, applicationHandler.Roles)
	v1.Put("/applications/:id/roles", applicationsWrite, approle.Reached, applicationHandler.Declare)
	v1.Get("/applications/:id/clients", applicationsRead, approle.Reached, applicationHandler.Clients)
	v1.Put("/applications/:id/clients/:client", applicationsWrite, approle.Reached, applicationHandler.AddClient)
	v1.Delete("/applications/:id/clients/:client", applicationsWrite, approle.Reached, applicationHandler.RemoveClient)
	v1.Get("/applications/:id/assignments", applicationsRead, approle.Reached, applicationHandler.Assignments)
	v1.Put("/applications/:id/roles/:role/users/:user", rolesAssign, approle.Reached, applicationHandler.Assign)
	v1.Delete("/applications/:id/roles/:role/users/:user", rolesAssign, approle.Reached, applicationHandler.Unassign)
	v1.Put("/applications/:id/roles/:role/groups/:group", rolesAssign, approle.Reached, applicationHandler.AssignGroup)
	v1.Delete("/applications/:id/roles/:role/groups/:group", rolesAssign, approle.Reached, applicationHandler.Unassign)
	// An application declares its own roles, as the client it signs people in by.
	ownApplication := handler.NewClientCallers(clientService)
	v1.Get("/application/roles", ratelimitmw.LoginRateLimit(signInState), ownApplication.Require("application"), applicationHandler.OwnRoles)
	v1.Put("/application/roles", ratelimitmw.LoginRateLimit(signInState), ownApplication.Require("application"), applicationHandler.DeclareOwn)
	v1.Get("/users/:id/roles", applicationsRead, applicationHandler.OfUser)
	v1.Get("/groups/:id/roles", applicationsRead, applicationHandler.OfGroup)

	// Accounts for trying applications; nothing is there where they are off.
	if cfg.TestAccounts.Enabled {
		testAccountHandler := testaccount.NewHandler(testAccounts, tenantService, userHandler.Remove, auditService, zapLogger)
		v1.Get("/test-accounts", adminAuth, testAccountHandler.List)
		v1.Put("/test-accounts/:key", adminAuth, testAccountHandler.Put)
		v1.Delete("/test-accounts/:key", adminAuth, testAccountHandler.Delete)
	}

	// Tenant Management API routes (Admin only)
	tenantHandler := tenant.NewHandler(tenantService, validate, newFeatureServices.AuditService)
	tenantHandler.OnDeleted(clientService.DeleteSystemClients)
	tenantHandler.OnTurned(clientService.TenantTurned)
	tenantHandler.RegisterRoutes(app, adminAuth)

	// Service client provisioning — admin-only, since
	// this mints new M2M credentials. The credentials it mints are what
	// clientCreateAuth (above) accepts on POST /clients.
	v1.Post("/tenants/:id/service-clients", adminAuth, tenantscope.RequireOwnerOf("id"), serviceClientHandler.Create)
	v1.Get("/tenants/:id/service-clients", adminAuth, tenantscope.RequireOwnerOf("id"), serviceClientHandler.List)
	v1.Delete("/tenants/:id/service-clients/:service_client_id", adminAuth, tenantscope.RequireOwnerOf("id"), serviceClientHandler.Revoke)

	// An agent asks for access to a tenant, and an owner decides on the console
	// (dev-docs/agent-access.md). Without a console there is no such screen.
	if agentScreen != "" {
		agentAccessHandler := agentaccess.NewHandler(agentaccess.NewStore(db), serviceClientService, tenantService, func(id uuid.UUID) string {
			u, err := userService.GetByID(id)
			if err != nil {
				return ""
			}
			return u.Email
		}, auditService, agentScreen, zapLogger)
		v1.Post("/agent-access-requests", ratelimitmw.AgentAccessRateLimit(signInState), agentAccessHandler.Ask)
		v1.Post("/agent-access-requests/collect", ratelimitmw.AgentCollectRateLimit(signInState), agentAccessHandler.Collect)
		v1.Get("/agent-access-requests/:id", adminAuth, agentAccessHandler.Get)
		v1.Post("/agent-access-requests/:id/approve", adminAuth, agentAccessHandler.Approve)
		v1.Post("/agent-access-requests/:id/refuse", adminAuth, agentAccessHandler.Refuse)
	}

	// What the tenant allows its service credential to issue as machine-to-machine
	// clients — the APIs it may name, the scopes on each, and the limits. Only an
	// administrator sets it: the credential it limits never does.
	m2mHandler := m2m.NewHandler(m2mService, tenantService, auditService, zapLogger)
	v1.Get("/tenants/:id/m2m-policy", adminAuth, tenantscope.RequireOwnerOf("id"), m2mHandler.Get)
	loginDomainsHandler := logindomain.NewHandler(loginDomains, tenantService, auditService, zapLogger)
	v1.Get("/tenants/:id/login-domains", adminAuth, tenantscope.RequireOwnerOf("id"), loginDomainsHandler.List)
	v1.Post("/tenants/:id/login-domains", adminAuth, tenantscope.RequireOwnerOf("id"), loginDomainsHandler.Add)
	v1.Post("/tenants/:id/login-domains/:host/verify", adminAuth, tenantscope.RequireOwnerOf("id"), loginDomainsHandler.Verify)
	v1.Delete("/tenants/:id/login-domains/:host", adminAuth, tenantscope.RequireOwnerOf("id"), loginDomainsHandler.Remove)
	v1.Put("/tenants/:id/m2m-policy", adminAuth, tenantscope.RequireOwnerOf("id"), m2mHandler.Put)
	// The addresses of client metadata documents the tenant trusts, and what
	// a client registered from one may ask for. Only an administrator sets it.
	clientDocumentsHandler := clientdoc.NewHandler(clientDocuments, clientAdmitter, tenantService, auditService, zapLogger)
	v1.Get("/tenants/:id/client-metadata-policy", adminAuth, tenantscope.RequireOwnerOf("id"), clientDocumentsHandler.Get)
	// Trusting another publisher's addresses claims them for one tenant across
	// the platform, so only an operator sets it.
	v1.Put("/tenants/:id/client-metadata-policy", adminAuth, tenantscope.RequirePlatform(), clientDocumentsHandler.Put)

	// The clients themselves: the tenant's service credential issues, lists and
	// revokes them within that policy; an administrator may too.
	m2mClientHandler := m2m.NewClientHandler(m2mIssuer, tenantService, auditService, zapLogger)
	m2mAuth := adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.m2m-clients:write")
	v1.Post("/m2m-clients", m2mAuth, ratelimitmw.M2MIssueRateLimit(signInState, cfg.Limits.M2MIssuePerHour), m2mClientHandler.Issue)
	v1.Get("/m2m-clients", m2mAuth, m2mClientHandler.List)
	v1.Get("/m2m-clients/:id", m2mAuth, m2mClientHandler.Get)
	v1.Delete("/m2m-clients/:id", m2mAuth, m2mClientHandler.Revoke)

	// Console accounts: users of the system tenant whose memberships say what
	// they administer. The admin middleware takes their access tokens beside
	// the admin key.
	consoleService := console.NewService(db)
	adminHandler.UseConsoleAccounts(hydraClient, consoleService)
	authHandler.KeepsAnOperator(consoleService)
	userHandler.KeepsAnOperator(consoleService)
	// Public: which client the console signs console accounts in with.
	// Registered before the authenticated /console routes.
	v1.Get("/console/entry", handler.NewConsoleEntryHandler(clientService, consoleService, cfg.App.ConsoleURLs(), zapLogger).Get)
	consoleHandler := console.NewHandler(consoleService, newFeatureServices.AuditService, zapLogger)
	consoleHandler.RegisterRoutes(v1, adminAuth)
	v1.Post("/console/invitations", adminAuth, tenantscope.RequirePlatform(), ratelimitmw.InvitationSendRateLimit(signInState, cfg.Limits.InvitationsPerHour),
		handler.NewConsoleInvitationHandler(clientService, consoleService, userService, consoleHandler, newFeatureServices.InvitationHandler, cfg.App.ConsoleURLs(), zapLogger).Invite)
	v1.Get("/console/invitations", adminAuth, tenantscope.RequirePlatform(), newFeatureServices.InvitationHandler.ListConsoleInvitations)
	v1.Post("/console/invitations/:id/resend", adminAuth, tenantscope.RequirePlatform(), ratelimitmw.InvitationSendRateLimit(signInState, cfg.Limits.InvitationsPerHour), newFeatureServices.InvitationHandler.ResendConsoleInvitation)
	v1.Delete("/console/invitations/:id", adminAuth, tenantscope.RequirePlatform(), newFeatureServices.InvitationHandler.RevokeConsoleInvitation)

	// ======================================
	// Register New Feature Services routes (Phase 1.7)
	// Services were constructed earlier so audit.Service could be injected
	// into ClientHandler; route registration waits for jwtAuth/adminAuth.
	// ======================================
	// adminAuth (declared above) accepts console accounts and the API key.
	invitationSendLimit := ratelimitmw.InvitationSendRateLimit(signInState, cfg.Limits.InvitationsPerHour)
	peopleHandler.RegisterRoutes(v1, jwtAuth, invitationSendLimit)
	newFeatureServices.RegisterRoutes(v1, jwtAuth, adminAuth,
		adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.audit:read"),
		adminHandler.GetClientAuth(hydraClient, serviceClientService, "admin.invitations:write"),
		invitationSendLimit, redeemLimit)

	startBackground := func() {
		// Support access lasts an hour; its end goes into the tenant's audit log
		// within the next quarter hour, and at start for any that ended while no
		// instance ran.
		go func() {
			consoleHandler.CloseExpiredSupport(context.Background())
			ticker := time.NewTicker(15 * time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				consoleHandler.CloseExpiredSupport(context.Background())
			}
		}()
		newFeatureServices.StartBackgroundCleanupTasks(zapLogger)

		// The login screen's hosting follows the proofs of login domains; this
		// makes good what a request could not finish, and ends lapsed ones.
		if loginHosting != nil {
			go func() {
				for {
					loginHosting.Reconcile(context.Background())
					time.Sleep(time.Hour)
				}
			}()
		}

		// Old addresses whose mail did not go out when their account moved.
		go func() {
			ticker := time.NewTicker(1 * time.Minute)
			defer ticker.Stop()
			for range ticker.C {
				emailChangeHandler.TellOldAddresses()
			}
		}()

		// Cleanup the verification and reset links
		// that can no longer be used, periodically
		go func() {
			ticker := time.NewTicker(1 * time.Hour)
			defer ticker.Stop()
			for range ticker.C {
				if err := emailRepo.CleanupExpiredTokens(); err != nil {
					zapLogger.Error("Failed to cleanup expired email links", zap.Error(err))
				}
				if _, err := sessionGrants.PurgeEnded(); err != nil {
					zapLogger.Error("Failed to remove what is known of ended sessions", zap.Error(err))
				}
				if _, err := addresses.PurgeHeld(); err != nil {
					zapLogger.Error("Failed to free the addresses held long enough", zap.Error(err))
				}
			}
		}()
	}

	shutdown := func(ctx context.Context) {
		if err := app.ShutdownWithContext(ctx); err != nil {
			zapLogger.Warn("HTTP shutdown did not finish", zap.Error(err))
		}
		if err := mailer.Close(ctx); err != nil {
			zapLogger.Warn("Mail still being sent at shutdown was dropped", zap.Error(err))
		}
		if err := newFeatureServices.WebhookService.Close(ctx); err != nil {
			zapLogger.Warn("Webhook deliveries still being made at shutdown were dropped", zap.Error(err))
		}
		telemetryClient.Flush()
	}

	return &server{app: app, startBackground: startBackground, shutdown: shutdown}, nil
}

// hostOf is the lower-case host of a configured address, or "".
// originOf is the scheme and host of address ("" when it has none).
func originOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func hostOf(address string) string {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
