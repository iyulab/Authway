package clientdoc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"authway/apps/central/api/pkg/client"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// staleServes is how long the registration last read serves when the
// document cannot be reached again.
const staleServes = 24 * time.Hour

// The authorization server matches a 127.0.0.1 or [::1] redirect URI on any
// port to the same URI without one (RFC 8252 section 7.3), but a localhost
// one only exactly; so a localhost redirect URI with a port is written into
// the registration, kept for portsKeep after it was last used — longer than
// any sign-in takes, so a port is never taken away while a sign-in that uses
// it is under way. At most maxPorts are kept: past that a new port is refused
// until older ones lapse, and none is ever pushed out by a newer one. One
// network address may add newPortsPerAddress within portsKeep.
const (
	portsKeep          = time.Hour
	portsTouch         = 10 * time.Minute
	maxPorts           = 100
	newPortsPerAddress = 10
)

// Clients is what the admitter needs of the client registry.
type Clients interface {
	Create(req *client.CreateClientRequest) (*client.Client, *client.ClientCredentials, error)
	Update(id uuid.UUID, req *client.UpdateClientRequest) (*client.Client, client.SyncStatus, error)
	Enabled(c *client.Client) bool
}

// Counter counts the events of one key within a window (ephemeral.Store).
type Counter interface {
	Hit(ctx context.Context, key string, window time.Duration) (int64, error)
}

// Admitter lets a client whose client_id is the address of its metadata
// document in, when a tenant trusts that address: it registers the client
// with the tenant, or brings the registration up to date with the document.
// Letting in is only the authorization endpoint's early answer; whether such
// a client may be used at all is Vouches, which every step that issues
// anything asks (client.Service.InForce).
type Admitter struct {
	db      *gorm.DB
	store   *Store
	fetcher *Fetcher
	clients Clients
	counter Counter
	logger  *zap.Logger
	now     func() time.Time

	// One admission per client at a time within this process.
	locks [64]sync.Mutex
}

// NewAdmitter returns an Admitter.
func NewAdmitter(db *gorm.DB, store *Store, fetcher *Fetcher, clients Clients, counter Counter, logger *zap.Logger) *Admitter {
	return &Admitter{db: db, store: store, fetcher: fetcher, clients: clients, counter: counter, logger: logger, now: time.Now}
}

// Vouches reports whether a client registered from its metadata document may
// still be used: its tenant still trusts its address, and its document, read
// last, described it — within its lifetime, or within staleServes of it when
// the document could not be reached since.
func (a *Admitter) Vouches(c *client.Client) bool {
	if c.MetadataDocumentReadAt == nil {
		return true
	}
	if c.MetadataDocumentRefusedAt != nil {
		return false
	}
	tenantID, _, ok, err := a.store.Covering(context.Background(), c.ClientID)
	if err != nil || !ok || tenantID != c.TenantID {
		return false
	}
	good := *c.MetadataDocumentReadAt
	if c.MetadataDocumentFreshUntil != nil {
		good = *c.MetadataDocumentFreshUntil
	}
	return a.now().Before(good.Add(staleServes))
}

// Admit makes clientID a registered client of the tenant that trusts it, so
// the authorization server takes an authorization request of it with
// redirectURI; from is the network address the request came from. A
// *RefusedError says why a client is not let in.
func (a *Admitter) Admit(ctx context.Context, clientID, redirectURI, from string) error {
	if err := CheckClientID(clientID, a.store.allowHTTP); err != nil {
		return err
	}
	tenantID, policy, ok, err := a.store.Covering(ctx, clientID)
	if err != nil {
		return err
	}
	if !ok {
		existing, err := a.registered(ctx, clientID)
		if err != nil {
			return err
		}
		if existing != nil && existing.MetadataDocumentReadAt == nil {
			// Registered by an administrator: theirs, not the document's.
			return nil
		}
		return refused("No tenant of this server trusts the client %s.", clientID)
	}

	// Admissions of one client are serialized; the locks are a fixed set, so
	// addresses anyone may send cannot grow them.
	lock := &a.locks[fnv32(clientID)%uint32(len(a.locks))]
	lock.Lock()
	defer lock.Unlock()

	existing, err := a.registered(ctx, clientID)
	if err != nil {
		return err
	}
	if existing != nil && existing.MetadataDocumentReadAt == nil {
		return nil
	}
	if existing != nil {
		if existing.TenantID != tenantID {
			return refused("The client %s belongs to another tenant than the one that trusts it now; an administrator removes it there first.", clientID)
		}
		if !a.clients.Enabled(existing) {
			return refused("The client %s is turned off.", clientID)
		}
	}

	now := a.now()
	if existing != nil && existing.MetadataDocumentRefusedAt == nil &&
		existing.MetadataDocumentFreshUntil != nil && now.Before(*existing.MetadataDocumentFreshUntil) {
		return a.withRedirect(ctx, existing, redirectURI, from, now)
	}
	doc, keep, err := a.fetcher.Fetch(ctx, clientID)
	if err != nil {
		var refusal *RefusedError
		if !errors.As(err, &refusal) || existing == nil {
			return err
		}
		if refusal.Transient && existing.MetadataDocumentRefusedAt == nil && a.Vouches(existing) {
			a.logger.Warn("A client's metadata document could not be reached again; the registration last read serves",
				zap.String("client_id", clientID), zap.String("reason", refusal.Reason))
			return a.withRedirect(ctx, existing, redirectURI, from, now)
		}
		if !refusal.Transient {
			// The document no longer describes the client: it is refused
			// everywhere (Vouches) until its document does again. The
			// registration stays, so a document put right brings it back.
			if uerr := a.db.Model(&client.Client{}).Where("id = ?", existing.ID).
				Update("metadata_document_refused_at", now).Error; uerr != nil {
				return uerr
			}
		}
		return err
	}
	var used map[string]int64
	if existing != nil {
		used = existing.MetadataDocumentPorts
	}
	redirects, ports, added, err := withPort(doc.RedirectURIs, used, redirectURI, now)
	if err != nil {
		return err
	}
	if added {
		if err := a.countNewPort(ctx, from); err != nil {
			return err
		}
	}
	if existing == nil {
		created, _, err := a.clients.Create(&client.CreateClientRequest{
			FromMetadataDocument:    true,
			TenantID:                tenantID.String(),
			ClientID:                clientID,
			Name:                    doc.DisplayName(),
			Description:             "Registered from its client ID metadata document",
			Public:                  true,
			RedirectURIs:            redirects,
			PostLogoutRedirectURIs:  doc.RedirectURIs,
			GrantTypes:              doc.GrantTypes,
			Scopes:                  policy.Scopes,
			Audience:                policy.Audience,
			AccessTokenStrategy:     policy.AccessTokenStrategy,
			TokenEndpointAuthMethod: client.AuthMethodNone,
		})
		if err != nil {
			return fmt.Errorf("registering a client from its metadata document: %w", err)
		}
		return a.markRead(created.ID, now, keep, ports)
	}
	_, status, err := a.clients.Update(existing.ID, &client.UpdateClientRequest{
		Name:                   doc.DisplayName(),
		RedirectURIs:           redirects,
		PostLogoutRedirectURIs: doc.RedirectURIs,
		GrantTypes:             doc.GrantTypes,
		Scopes:                 policy.Scopes,
		Audience:               nonNil(policy.Audience),
		AccessTokenStrategy:    &policy.AccessTokenStrategy,
	})
	if err != nil {
		return fmt.Errorf("bringing a client up to date with its metadata document: %w", err)
	}
	if !status.OK() {
		return a.notTold(existing.ID, ports, fmt.Errorf("bringing a client up to date with its metadata document: the authorization server was not told: %s", status.Error))
	}
	return a.markRead(existing.ID, now, keep, ports)
}

// countNewPort counts a new localhost port against the address that asked
// for it.
func (a *Admitter) countNewPort(ctx context.Context, from string) error {
	if a.counter == nil {
		return nil
	}
	n, err := a.counter.Hit(ctx, "clientdoc:newport:"+from, portsKeep)
	if err != nil {
		return nil // the per-address bound is best effort; the ceiling holds regardless
	}
	if n > newPortsPerAddress {
		return unreachable("Too many new loopback ports were asked for from this address lately; try again later.")
	}
	return nil
}

// withRedirect registers a localhost redirect URI with a port for a client
// whose document is still fresh.
func (a *Admitter) withRedirect(ctx context.Context, existing *client.Client, redirectURI, from string, now time.Time) error {
	ports := existing.MetadataDocumentPorts
	own := documentURIs(existing)
	redirects, kept, added, err := withPort(own, ports, redirectURI, now)
	if err != nil || (!added && maps.Equal(kept, ports)) {
		return err
	}
	if added {
		if err := a.countNewPort(ctx, from); err != nil {
			return err
		}
	}
	if !slices.Equal(redirects, []string(existing.RedirectURIs)) {
		_, status, err := a.clients.Update(existing.ID, &client.UpdateClientRequest{RedirectURIs: redirects, PostLogoutRedirectURIs: own})
		if err != nil {
			return err
		}
		if !status.OK() {
			return a.notTold(existing.ID, kept, fmt.Errorf("registering a loopback port: the authorization server was not told: %s", status.Error))
		}
	}
	return a.db.Model(&client.Client{}).Where("id = ?", existing.ID).
		Update("metadata_document_ports", jsonPorts(kept)).Error
}

// notTold keeps the ports of a registration that is stored and did not reach
// the authorization server, and has the next sign-in read the document again,
// which registers the whole of it there.
func (a *Admitter) notTold(id uuid.UUID, ports map[string]int64, cause error) error {
	err := a.db.Model(&client.Client{}).Where("id = ?", id).Updates(map[string]any{
		"metadata_document_fresh_until": nil,
		"metadata_document_ports":       jsonPorts(ports),
	}).Error
	return errors.Join(cause, err)
}

// documentURIs are the redirect URIs of c its document lists: those
// registered, without the localhost ports kept beside them. A sign-out may
// return to these only. The authorization server refuses a registration whose
// sign-out addresses name a port its redirect URIs do not, and a port goes an
// hour after its last use.
func documentURIs(c *client.Client) []string {
	return slices.DeleteFunc(slices.Clone([]string(c.RedirectURIs)), func(r string) bool { _, ok := c.MetadataDocumentPorts[r]; return ok })
}

func (a *Admitter) registered(ctx context.Context, clientID string) (*client.Client, error) {
	var c client.Client
	err := a.db.WithContext(ctx).Where("client_id = ?", clientID).Take(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (a *Admitter) markRead(id uuid.UUID, at time.Time, keep time.Duration, ports map[string]int64) error {
	return a.db.Model(&client.Client{}).Where("id = ?", id).Updates(map[string]any{
		"metadata_document_read_at":     at,
		"metadata_document_fresh_until": at.Add(keep),
		"metadata_document_refused_at":  nil,
		"metadata_document_ports":       jsonPorts(ports),
	}).Error
}

func jsonPorts(ports map[string]int64) string {
	if ports == nil {
		ports = map[string]int64{}
	}
	b, _ := json.Marshal(ports)
	return string(b)
}

// withPort is the redirect URIs to register — the document's own, then the
// localhost URIs with a port used within portsKeep, oldest first — and those
// ports with when each was last used, once requested is counted. added says
// whether requested is a port not kept before. A new port beyond maxPorts is
// refused; no port in use is ever pushed out.
func withPort(document []string, used map[string]int64, requested string, now time.Time) ([]string, map[string]int64, bool, error) {
	kept := map[string]int64{}
	for uri, at := range used {
		if now.Sub(time.Unix(at, 0)) < portsKeep && needsPort(document, uri) {
			kept[uri] = at
		}
	}
	added := false
	if needsPort(document, requested) {
		at, ok := kept[requested]
		switch {
		case ok && now.Sub(time.Unix(at, 0)) < portsTouch:
		case !ok && len(kept) >= maxPorts:
			return nil, nil, false, unreachable("The client has used too many loopback ports lately; try again later.")
		default:
			kept[requested] = now.Unix()
			added = !ok
		}
	}
	ports := slices.Collect(maps.Keys(kept))
	slices.SortFunc(ports, func(x, y string) int {
		if c := cmp.Compare(kept[x], kept[y]); c != 0 {
			return c
		}
		return strings.Compare(x, y)
	})
	return append(slices.Clone(document), ports...), kept, added, nil
}

// needsPort reports whether uri is a localhost redirect URI with a port that
// one of the document's portless ones lets in: the one kind the authorization
// server does not match on its own.
func needsPort(document []string, uri string) bool {
	u, err := url.Parse(uri)
	return err == nil && u.Hostname() == "localhost" && u.Port() != "" &&
		!slices.Contains(document, uri) && LoopbackMatch(document, uri)
}

// Apply brings the tenant's clients registered from a document in line with
// its policy: one whose address the policy no longer trusts is turned off,
// which ends its tokens; one it still trusts takes the policy's audience and
// scopes. It says how many it turned off and how many it changed.
func (a *Admitter) Apply(ctx context.Context, tenantID uuid.UUID, policy Policy) (turned, changed int, err error) {
	var listed []client.Client
	if err := a.db.WithContext(ctx).
		Where("tenant_id = ? AND metadata_document_read_at IS NOT NULL AND active = true", tenantID).
		Find(&listed).Error; err != nil {
		return 0, 0, err
	}
	off := false
	for _, c := range listed {
		own := documentURIs(&c)
		req := &client.UpdateClientRequest{Active: &off, PostLogoutRedirectURIs: own}
		if policy.Covers(c.ClientID) {
			if slices.Equal([]string(c.Scopes), policy.Scopes) && slices.Equal([]string(c.Audience), policy.Audience) &&
				strategyOf(&c) == policy.AccessTokenStrategy {
				continue
			}
			req = &client.UpdateClientRequest{PostLogoutRedirectURIs: own, Scopes: policy.Scopes, Audience: nonNil(policy.Audience), AccessTokenStrategy: &policy.AccessTokenStrategy}
		}
		if _, status, err := a.clients.Update(c.ID, req); err != nil {
			return turned, changed, err
		} else if !status.OK() {
			return turned, changed, fmt.Errorf("bringing a client in line with its tenant's policy: the authorization server was not told: %s", status.Error)
		}
		if req.Active != nil {
			turned++
		} else {
			changed++
		}
	}
	return turned, changed, nil
}

func fnv32(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

// strategyOf is a client's access token strategy, "" when it inherits the
// deployment's.
func strategyOf(c *client.Client) string {
	if c.AccessTokenStrategy == nil {
		return ""
	}
	return *c.AccessTokenStrategy
}
