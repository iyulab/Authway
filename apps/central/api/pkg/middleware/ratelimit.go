package middleware

import (
	"authway/apps/central/api/pkg/apierror"
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"

	"authway/apps/central/api/pkg/ephemeral"
)

// RateLimitConfig holds rate limiter configuration
type RateLimitConfig struct {
	Store          ephemeral.Store
	MaxAttempts    int
	WindowDuration time.Duration
	BlockDuration  time.Duration
	KeyPrefix      string
	SkipOnError    bool

	// FixedWindow starts the counter's window at its first addition
	// (Store.Hit) instead of moving it with every addition (Store.Count). A
	// limit on failures wants the moving window, so that a guesser who paces
	// his attempts is still counted. A ceiling on ordinary requests wants the
	// fixed one: it has to open again at the end of the window however
	// steadily the requests keep coming.
	FixedWindow bool
	// CountEveryRequest has the middleware count each request itself, whatever
	// the handler makes of it — for an endpoint with no failure to count. It
	// implies FixedWindow.
	CountEveryRequest bool

	// KeyFunc names who is counted — the caller's network address when it is
	// nil. A limit that stands behind authentication counts the authenticated
	// caller instead, so that one who is not let in cannot use up the share of
	// one who is.
	KeyFunc func(c *fiber.Ctx) string
	// Bucket, when set, is counted in place of the route: every route the
	// limiter guards shares one counter (and one block) per caller.
	Bucket string
}

// DefaultRateLimitConfig returns default rate limit settings
func DefaultRateLimitConfig(store ephemeral.Store) RateLimitConfig {
	return RateLimitConfig{
		Store:          store,
		MaxAttempts:    5,
		WindowDuration: time.Minute,
		BlockDuration:  15 * time.Minute,
		KeyPrefix:      "ratelimit:",
		SkipOnError:    true,
	}
}

// realClientIP resolves the actual client IP behind Azure Container Apps' ingress.
//
// ACA's edge proxy is the only path into the container (no VNet, no direct-connect
// bypass), so the immediate TCP peer is always trustworthy. But per Azure's own docs,
// only the RIGHTMOST entry of X-Forwarded-For is appended by ACA itself — anything to
// its left arrives verbatim from the client and is trivially spoofable. Fiber's built-in
// c.IP()/ProxyHeader picks the LEFTMOST entry, which would let a caller bypass rate
// limiting by sending its own X-Forwarded-For header. Falls back to c.IP() (RemoteAddr)
// when the header is absent, e.g. local dev without a proxy in front.
func realClientIP(c *fiber.Ctx) string {
	ips := c.IPs()
	if len(ips) == 0 {
		return c.IP()
	}
	return ips[len(ips)-1]
}

// RateLimit creates a rate limiting middleware
func RateLimit(cfg RateLimitConfig) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if cfg.Store == nil {
			return c.Next()
		}
		ctx := context.Background()
		ip := realClientIP(c)
		if cfg.KeyFunc != nil {
			ip = cfg.KeyFunc(c)
		}
		// Count per route, not per request path: on a route such as
		// /api/v1/login-flows/:flow/password every new flow id would otherwise
		// start a fresh counter, and starting a new flow costs an attacker one
		// request.
		path := c.Route().Path
		if cfg.Bucket != "" {
			path = cfg.Bucket
		}
		key := fmt.Sprintf("%s%s:%s", cfg.KeyPrefix, path, ip)
		blockKey := fmt.Sprintf("%sblock:%s:%s", cfg.KeyPrefix, path, ip)
		ttl, blocked, err := cfg.Store.Remaining(ctx, blockKey)
		if err != nil && !cfg.SkipOnError {
			return apierror.Refuse(c, fiber.StatusInternalServerError, apierror.CodeForStatus(fiber.StatusInternalServerError), "rate limit error")
		}
		if blocked {
			return apierror.RefuseWith(c, fiber.StatusTooManyRequests, "too_many_requests", "Too many attempts. Try again later.", fiber.Map{"retry_after": int(ttl.Seconds())})
		}
		if cfg.CountEveryRequest {
			n, err := cfg.Store.Hit(ctx, key, cfg.WindowDuration)
			if err != nil {
				if !cfg.SkipOnError {
					return apierror.Refuse(c, fiber.StatusInternalServerError, apierror.CodeForStatus(fiber.StatusInternalServerError), "rate limit error")
				}
				return c.Next()
			}
			if int(n) > cfg.MaxAttempts {
				cfg.Store.SetValue(ctx, blockKey, "1", cfg.BlockDuration)
				cfg.Store.Remove(ctx, key)
				return apierror.RefuseWith(c, fiber.StatusTooManyRequests, "too_many_requests", "Too many attempts. Try again later.", fiber.Map{"retry_after": int(cfg.BlockDuration.Seconds())})
			}
			return c.Next()
		}
		countStr, _, _ := cfg.Store.Value(ctx, key)
		count, _ := strconv.ParseInt(countStr, 10, 64)
		if int(count) >= cfg.MaxAttempts {
			cfg.Store.SetValue(ctx, blockKey, "1", cfg.BlockDuration)
			cfg.Store.Remove(ctx, key)
			return apierror.RefuseWith(c, fiber.StatusTooManyRequests, "too_many_requests", "Too many attempts. Try again later.", fiber.Map{"retry_after": int(cfg.BlockDuration.Seconds())})
		}
		c.Locals("rate_limit_key", key)
		c.Locals("rate_limit_cfg", cfg)
		return c.Next()
	}
}

// IncrementRateLimitOnFailure increments rate limit counter on failed attempt
func IncrementRateLimitOnFailure(c *fiber.Ctx) {
	key, ok := c.Locals("rate_limit_key").(string)
	if !ok || key == "" {
		return
	}
	cfg, ok := c.Locals("rate_limit_cfg").(RateLimitConfig)
	if !ok || cfg.Store == nil {
		return
	}
	if cfg.FixedWindow || cfg.CountEveryRequest {
		cfg.Store.Hit(context.Background(), key, cfg.WindowDuration)
		return
	}
	cfg.Store.Count(context.Background(), key, cfg.WindowDuration)
}

// ResetRateLimitOnSuccess resets rate limit counter on successful attempt
func ResetRateLimitOnSuccess(c *fiber.Ctx) {
	key, ok := c.Locals("rate_limit_key").(string)
	if !ok || key == "" {
		return
	}
	cfg, ok := c.Locals("rate_limit_cfg").(RateLimitConfig)
	if !ok || cfg.Store == nil {
		return
	}
	cfg.Store.Remove(context.Background(), key)
}

// LoginRateLimit creates rate limiting specifically for login endpoints
func LoginRateLimit(store ephemeral.Store) fiber.Handler {
	cfg := RateLimitConfig{
		Store:          store,
		MaxAttempts:    5,
		WindowDuration: time.Minute,
		BlockDuration:  15 * time.Minute,
		KeyPrefix:      "ratelimit:login:",
		SkipOnError:    true,
	}
	return RateLimit(cfg)
}

// MagicLinkRateLimit limits sign-in link emails. The handler counts every
// request (each one may send an email), not just failures.
// MagicLinkRateLimit bounds the sign-in emails one network address asks for.
// It is a ceiling for an address many people share (an office, a mobile
// carrier); how many links one mailbox receives is limited per mailbox, by
// the passwordless service.
func MagicLinkRateLimit(store ephemeral.Store) fiber.Handler {
	return RateLimit(RateLimitConfig{
		Store:          store,
		MaxAttempts:    20,
		WindowDuration: 15 * time.Minute,
		BlockDuration:  15 * time.Minute,
		KeyPrefix:      "ratelimit:magiclink:",
		SkipOnError:    true,
		FixedWindow:    true,
	})
}

// RegisterRateLimit creates rate limiting for registration endpoints
func RegisterRateLimit(store ephemeral.Store) fiber.Handler {
	cfg := RateLimitConfig{
		Store:          store,
		MaxAttempts:    3,
		WindowDuration: time.Minute,
		BlockDuration:  30 * time.Minute,
		KeyPrefix:      "ratelimit:register:",
		SkipOnError:    true,
	}
	return RateLimit(cfg)
}

// PasswordResetRateLimit creates rate limiting for password reset
func PasswordResetRateLimit(store ephemeral.Store) fiber.Handler {
	cfg := RateLimitConfig{
		Store:          store,
		MaxAttempts:    3,
		WindowDuration: time.Hour,
		BlockDuration:  time.Hour,
		KeyPrefix:      "ratelimit:pwreset:",
		SkipOnError:    true,
	}
	return RateLimit(cfg)
}

// APIRateLimit creates general API rate limiting
func APIRateLimit(store ephemeral.Store, maxRequests int, window time.Duration) fiber.Handler {
	cfg := RateLimitConfig{
		Store:          store,
		MaxAttempts:    maxRequests,
		WindowDuration: window,
		BlockDuration:  window,
		KeyPrefix:      "ratelimit:api:",
		SkipOnError:    true,
	}
	return RateLimit(cfg)
}

// FlowStartRateLimit bounds the requests one network address makes to the
// endpoints that start a step of a sign-in — the provider redirect, the passkey
// ceremony — each of which stores state for a few minutes and asks the
// authorization server about the flow. There is no failure to count, so every
// request counts, and the ceiling is high enough for an office that signs in
// together behind one address; the cost to an attacker of a block is a minute.
func FlowStartRateLimit(store ephemeral.Store) fiber.Handler {
	return RateLimit(RateLimitConfig{
		Store:             store,
		MaxAttempts:       120,
		WindowDuration:    time.Minute,
		BlockDuration:     time.Minute,
		KeyPrefix:         "ratelimit:flowstart:",
		SkipOnError:       true,
		CountEveryRequest: true,
	})
}

// DefaultRedemptionsPer15Minutes is what one address may redeem emailed tokens
// at when a deployment does not say otherwise.
const DefaultRedemptionsPer15Minutes = 60

// TokenRedemptionRateLimit bounds the requests one network address makes to the
// endpoints that redeem a token sent by email — accepting an invitation,
// resetting a password. A token is long and random, so guessing one is not the
// worry; the worry is that each redemption costs a password hash and a
// database round trip and nothing else limited how many an address could ask
// for. Every request counts; an office that onboards a team behind one address
// stays far below the ceiling. The ceiling is perWindow requests in 15 minutes
// (DefaultRedemptionsPer15Minutes when it is not above zero); a run of the
// conformance suite, which onboards one user per scenario from one address,
// raises it.
func TokenRedemptionRateLimit(store ephemeral.Store, perWindow int) fiber.Handler {
	if perWindow <= 0 {
		perWindow = DefaultRedemptionsPer15Minutes
	}
	return RateLimit(RateLimitConfig{
		Store:             store,
		MaxAttempts:       perWindow,
		WindowDuration:    15 * time.Minute,
		BlockDuration:     15 * time.Minute,
		KeyPrefix:         "ratelimit:redeem:",
		SkipOnError:       true,
		CountEveryRequest: true,
	})
}

// MailRequestRateLimit bounds the requests one network address makes to the
// endpoints that send a message to an address the caller names — a password
// reset, a verification. Anyone can ask, for anyone's address, so the message
// reaches a person who did not; this is the ceiling per source, and the mailbox
// has its own (see the email handler), since a source can be many. Every
// request counts.
func MailRequestRateLimit(store ephemeral.Store) fiber.Handler {
	return RateLimit(RateLimitConfig{
		Store:             store,
		MaxAttempts:       20,
		WindowDuration:    15 * time.Minute,
		BlockDuration:     15 * time.Minute,
		KeyPrefix:         "ratelimit:mailrequest:",
		SkipOnError:       true,
		CountEveryRequest: true,
	})
}

// DefaultM2MIssuePerHour is how many machine-to-machine clients one caller may
// ask to have issued in an hour.
const DefaultM2MIssuePerHour = 60

// AgentAccessRateLimit bounds how many requests for an agent's access one
// address makes: each is a row, and a screen someone may be sent to.
func AgentAccessRateLimit(store ephemeral.Store) fiber.Handler {
	return RateLimit(RateLimitConfig{
		Store:             store,
		MaxAttempts:       20,
		WindowDuration:    time.Hour,
		BlockDuration:     time.Hour,
		KeyPrefix:         "ratelimit:agent-access:",
		SkipOnError:       true,
		CountEveryRequest: true,
	})
}

// AgentCollectRateLimit bounds how often one address asks how its requests
// stand: several agents behind one address, each at the interval it was told.
func AgentCollectRateLimit(store ephemeral.Store) fiber.Handler {
	return RateLimit(RateLimitConfig{
		Store:             store,
		MaxAttempts:       120,
		WindowDuration:    time.Minute,
		BlockDuration:     time.Minute,
		KeyPrefix:         "ratelimit:agent-collect:",
		SkipOnError:       true,
		CountEveryRequest: true,
	})
}

// M2MIssueRateLimit bounds the requests one authenticated caller makes to issue
// a machine-to-machine client. A tenant's backend issues them on a person's
// action, far below the ceiling; each one is a client created in the
// authorization server, so a loop that runs away — or a leaked credential — is
// stopped here before the tenant's own limit on how many it may hold is
// reached. Every request counts. perHour at or below zero is the default.
//
// It stands behind authentication and counts the service credential that is let
// in (an administrator, who has no credential id, by network address): a caller
// who is refused never reaches it, so it cannot use up the share of the one who
// is. A block lasts as long as the window: a shorter one would open a new window
// before the old one ended and let more than the ceiling through in an hour.
func M2MIssueRateLimit(store ephemeral.Store, perHour int) fiber.Handler {
	if perHour <= 0 {
		perHour = DefaultM2MIssuePerHour
	}
	return RateLimit(RateLimitConfig{
		Store:          store,
		MaxAttempts:    perHour,
		WindowDuration: time.Hour,
		BlockDuration:  time.Hour,
		KeyPrefix:      "ratelimit:m2m-issue:",
		SkipOnError:    true,
		KeyFunc: func(c *fiber.Ctx) string {
			if id, ok := c.Locals("service_client_id").(uuid.UUID); ok {
				return "credential:" + id.String()
			}
			return "address:" + realClientIP(c)
		},
		CountEveryRequest: true,
	})
}

// DefaultInvitationsPerHour is how many invitations one service credential,
// or one people manager, may send, or send again, in an hour, when no limit is configured.
const DefaultInvitationsPerHour = 100

// InvitationSendRateLimit bounds the invitation mail a tenant's service
// credential, or a person on the people page, can have sent: creating and
// resending count alike, per credential or person, per hour. An administrator (the administration key, the
// console) is not counted — the credential is what an application holds at
// runtime, and what would send mail in Authway's name if it leaked.
func InvitationSendRateLimit(store ephemeral.Store, perHour int) fiber.Handler {
	if perHour <= 0 {
		perHour = DefaultInvitationsPerHour
	}
	limit := RateLimit(RateLimitConfig{
		Store:          store,
		MaxAttempts:    perHour,
		WindowDuration: time.Hour,
		BlockDuration:  time.Hour,
		KeyPrefix:      "ratelimit:invitations:",
		SkipOnError:    true,
		// Creating and resending send the same mail: one share for both.
		Bucket: "send",
		KeyFunc: func(c *fiber.Ctx) string {
			if credential, ok := c.Locals("service_client_id").(uuid.UUID); ok {
				return "credential:" + credential.String()
			}
			return "person:" + c.Locals("user_id").(uuid.UUID).String()
		},
		CountEveryRequest: true,
	})
	return func(c *fiber.Ctx) error {
		_, credential := c.Locals("service_client_id").(uuid.UUID)
		_, person := c.Locals("user_id").(uuid.UUID)
		if !credential && !person {
			return c.Next()
		}
		return limit(c)
	}
}
