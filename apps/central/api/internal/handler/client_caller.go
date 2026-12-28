package handler

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/approle"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/middleware"
)

// ClientCallers authenticates a caller as a confidential client, by its
// id and secret. Checking a secret is deliberately slow, and such a caller asks
// about every request it serves, so a pair that was just checked is remembered
// briefly, for as long as the client's secret is the one it was checked
// against. The client itself is read each time.
type ClientCallers struct {
	clients client.Service
	known   *knownCallers
}

// NewClientCallers returns a ClientCallers.
func NewClientCallers(clients client.Service) *ClientCallers {
	return &ClientCallers{clients: clients, known: newKnownCallers(time.Minute)}
}

// errCaller is credentials that are not a confidential client's in force. Any
// other error of check is a failure to tell.
var errCaller = errors.New("not the credentials of a confidential client in force")

// check returns the client the credentials belong to, or errCaller.
func (a *ClientCallers) check(id, secret string) (*client.Client, error) {
	caller, err := a.clients.GetByClientID(id)
	if err != nil {
		return nil, callerError(err)
	}
	// A public client has no secret to prove who it is.
	if caller == nil || caller.Public {
		return nil, errCaller
	}
	key := callerKey(id, secret, caller.ClientSecretHash)
	if !a.known.has(key) {
		if caller, err = a.clients.ValidateClient(id, secret); err != nil {
			return nil, callerError(err)
		}
		a.known.add(key)
	}
	if !a.clients.InForce(caller) {
		return nil, errCaller
	}
	return caller, nil
}

// callerError tells credentials that are wrong from a failure to check them.
func callerError(err error) error {
	var wrong *apierror.Public
	if errors.As(err, &wrong) {
		return errCaller
	}
	return err
}

// notCaller answers a request whose credentials check did not accept. Wrong
// ones count against the caller's address, as a failed sign-in does; a failure
// to check them does not, or a short outage would shut a busy backend out for
// long after it.
func notCaller(c *fiber.Ctx, err error, refuse func() error) error {
	if errors.Is(err, errCaller) {
		middleware.IncrementRateLimitOnFailure(c)
		return refuse()
	}
	return apierror.Refuse(c, fiber.StatusInternalServerError, apierror.CodeForStatus(fiber.StatusInternalServerError), "The credentials could not be checked. Try again")
}

// Require lets a request through that a confidential client in force makes, by
// HTTP Basic, and leaves the client and its tenant for the handler. Wrong
// credentials count against the caller's address, as a failed sign-in does.
func (a *ClientCallers) Require(realm string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id, secret, ok := clientCredentials(c, IntrospectionRequest{})
		if !ok {
			return refuseCaller(c, realm, callerBasic)
		}
		caller, err := a.check(id, secret)
		if err != nil {
			return notCaller(c, err, func() error { return refuseCaller(c, realm, callerBasic) })
		}
		c.Locals(approle.CallerLocal, approle.Caller{TenantID: caller.TenantID, ClientID: caller.ClientID})
		return c.Next()
	}
}

const callerBasic = "authenticate as a confidential client: its id and secret, as HTTP Basic"

func refuseCaller(c *fiber.Ctx, realm, how string) error {
	c.Set(fiber.HeaderWWWAuthenticate, `Basic realm="`+realm+`"`)
	return tokenError(c, fiber.StatusUnauthorized, "invalid_client", how)
}

// clientCredentials reads a client's id and secret from the Authorization
// header (client_secret_basic — both parts form-encoded, RFC 6749 §2.3.1) or
// from the form (client_secret_post).
func clientCredentials(c *fiber.Ctx, form IntrospectionRequest) (id, secret string, ok bool) {
	if header := c.Get(fiber.HeaderAuthorization); strings.HasPrefix(header, "Basic ") {
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(header, "Basic "))
		if err != nil {
			return "", "", false
		}
		idPart, secretPart, found := strings.Cut(string(raw), ":")
		if !found {
			return "", "", false
		}
		if id, err = url.QueryUnescape(idPart); err != nil {
			return "", "", false
		}
		if secret, err = url.QueryUnescape(secretPart); err != nil {
			return "", "", false
		}
	} else {
		id, secret = form.ClientID, form.ClientSecret
	}
	return id, secret, id != "" && secret != ""
}

// knownCallers remembers, for a short time, credentials that were checked and
// found right, by a digest of them and of the hash they were checked against.
type knownCallers struct {
	mu    sync.Mutex
	ttl   time.Duration
	until map[[sha256.Size]byte]time.Time
}

func newKnownCallers(ttl time.Duration) *knownCallers {
	return &knownCallers{ttl: ttl, until: map[[sha256.Size]byte]time.Time{}}
}

func callerKey(id, secret, storedHash string) [sha256.Size]byte {
	return sha256.Sum256([]byte(id + "\x00" + storedHash + "\x00" + secret))
}

func (k *knownCallers) has(key [sha256.Size]byte) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return time.Now().Before(k.until[key])
}

func (k *knownCallers) add(key [sha256.Size]byte) {
	const maxRemembered = 1024
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.until) >= maxRemembered {
		k.until = map[[sha256.Size]byte]time.Time{}
	}
	k.until[key] = time.Now().Add(k.ttl)
}
