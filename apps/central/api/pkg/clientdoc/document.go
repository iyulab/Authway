package clientdoc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"authway/apps/central/api/pkg/outbound"
)

// Limits on reading a document.
const (
	maxDocumentBytes = 5 << 10
	readTimeout      = 5 * time.Second
	minLifetime      = 5 * time.Minute
	maxLifetime      = 24 * time.Hour
	defaultLifetime  = time.Hour
	maxURLLength     = 512
)

// RefusedError refuses a client: its client_id, its document or the tenant's
// policy does not let it in. Reason is said to the person at the error screen.
// Transient marks a document that could not be reached (no connection, no
// answer in time, a server error), as against one that answered and was
// refused: only the first lets a registration read before serve on.
type RefusedError struct {
	Reason    string
	Transient bool
}

func (e *RefusedError) Error() string { return e.Reason }

func refused(format string, args ...any) error {
	return &RefusedError{Reason: fmt.Sprintf(format, args...)}
}

func unreachable(format string, args ...any) error {
	return &RefusedError{Reason: fmt.Sprintf(format, args...), Transient: true}
}

// Document is what a client says about itself (the registration metadata of
// RFC 7591 that a client ID metadata document carries).
type Document struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// IsClientIDURL reports whether a client_id is one this package answers for:
// an address, not a registered identifier.
func IsClientIDURL(clientID string) bool {
	return strings.HasPrefix(clientID, "https://") || strings.HasPrefix(clientID, "http://")
}

// CheckClientID accepts a client_id that may name a document: an https URL
// (http where allowHTTP) with a path, without credentials, fragment or dot
// segments.
func CheckClientID(clientID string, allowHTTP bool) error {
	u, err := url.Parse(clientID)
	switch {
	case err != nil || len(clientID) > maxURLLength:
		return refused("The client_id is not a usable address.")
	case u.Scheme != "https" && !(allowHTTP && u.Scheme == "http"):
		return refused("A client_id that is an address is an https address.")
	case u.Host == "" || u.User != nil || u.Fragment != "" || strings.Contains(clientID, "#"):
		return refused("The client_id address names a host, without credentials or a fragment.")
	case u.RawQuery != "" || u.ForceQuery || strings.Contains(clientID, "?"):
		// A query can make an address under a trusted path answer with
		// something else; a document is named by its path alone.
		return refused("The client_id address has no query.")
	case u.Path == "" || u.Path == "/":
		return refused("The client_id address has a path.")
	case u.Host != strings.ToLower(u.Host) || u.Port() == "443" || (u.Scheme == "http" && u.Port() == "80"):
		// Trusted prefixes are compared as text, so an address is taken in
		// one spelling only: a lowercase host, no default port.
		return refused("The client_id address is written with a lowercase host and without its default port.")
	case strings.ContainsAny(u.EscapedPath(), "%\\;") || u.RawPath != "":
		// Percent-encoding, backslashes and parameters let one path be
		// spelled several ways, and trusted entries are compared as text.
		return refused("The client_id address has a plain path, without percent-encoding, backslashes or parameters.")
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return refused("The client_id address has no dot segments.")
		}
	}
	return nil
}

// Fetcher reads documents.
type Fetcher struct {
	client    *http.Client
	allowHTTP bool
}

// NewFetcher returns a Fetcher that connects only where policy allows.
func NewFetcher(policy outbound.Policy) *Fetcher {
	return &Fetcher{client: policy.Client(), allowHTTP: policy.AllowPrivate}
}

// Fetch reads and checks the document at clientID, and says how long it may
// be kept.
func (f *Fetcher) Fetch(ctx context.Context, clientID string) (*Document, time.Duration, error) {
	if err := CheckClientID(clientID, f.allowHTTP); err != nil {
		return nil, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, clientID, nil)
	if err != nil {
		return nil, 0, refused("The client_id is not a usable address.")
	}
	req.Header.Set("Accept", "application/json")
	res, err := f.client.Do(req)
	if err != nil {
		if errors.Is(err, outbound.ErrRefused) {
			return nil, 0, refused("The client's document is at an address this server does not call.")
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return nil, 0, unreachable("The client's document did not arrive in time.")
		}
		return nil, 0, unreachable("The client's document could not be read.")
	}
	defer res.Body.Close()
	if res.StatusCode >= 500 {
		return nil, 0, unreachable("The client's document answered %d.", res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		return nil, 0, refused("The client's document answered %d, not 200.", res.StatusCode)
	}
	if mt, _, err := mime.ParseMediaType(res.Header.Get("Content-Type")); err != nil || (mt != "application/json" && !strings.HasSuffix(mt, "+json")) {
		return nil, 0, refused("The client's document is not JSON.")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxDocumentBytes+1))
	if err != nil {
		return nil, 0, refused("The client's document could not be read.")
	}
	if len(body) > maxDocumentBytes {
		return nil, 0, refused("The client's document is larger than %d bytes.", maxDocumentBytes)
	}
	doc, err := Parse(body, clientID)
	if err != nil {
		return nil, 0, err
	}
	return doc, lifetime(res.Header.Get("Cache-Control")), nil
}

// Parse checks a document read from clientID.
func Parse(body []byte, clientID string) (*Document, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, refused("The client's document is not a JSON object.")
	}
	// A secret in a document anyone can read is no secret; a document that
	// carries one is not a client this server takes.
	for _, secret := range []string{"client_secret", "client_secret_expires_at"} {
		if _, ok := fields[secret]; ok {
			return nil, refused("The client's document carries a client secret.")
		}
	}
	var doc Document
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, refused("The client's document has a field of the wrong type.")
	}
	if doc.ClientID != clientID {
		return nil, refused("The client's document names another client_id than its address.")
	}
	if doc.TokenEndpointAuthMethod != "none" {
		return nil, refused("Only a public client (token_endpoint_auth_method none) is taken from a document.")
	}
	if len(doc.GrantTypes) == 0 {
		doc.GrantTypes = []string{"authorization_code"}
	}
	// One document describes the client to every server; a grant this one has
	// no use for is left out of the registration (RFC 7591 section 3.2.1).
	doc.GrantTypes = slices.DeleteFunc(doc.GrantTypes, func(g string) bool {
		return g != "authorization_code" && g != "refresh_token"
	})
	if !slices.Contains(doc.GrantTypes, "authorization_code") {
		return nil, refused("The client's document does not ask for authorization_code.")
	}
	for _, r := range doc.ResponseTypes {
		if r != "code" {
			return nil, refused("The client's document asks for the response type %q; only code is taken.", r)
		}
	}
	if len(doc.RedirectURIs) == 0 || len(doc.RedirectURIs) > 10 {
		return nil, refused("The client's document lists between one and ten redirect URIs.")
	}
	for _, r := range doc.RedirectURIs {
		u, err := url.Parse(r)
		if err != nil || u.Scheme == "" || u.Fragment != "" || len(r) > maxURLLength {
			return nil, refused("The client's document lists a redirect URI that is not one: %q.", r)
		}
		if u.Scheme == "http" && !isLoopback(u.Hostname()) {
			return nil, refused("A redirect URI over plain http is on this machine only (localhost, 127.0.0.1, [::1]).")
		}
	}
	doc.ClientName = strings.TrimSpace(doc.ClientName)
	if !utf8.ValidString(doc.ClientName) || len([]rune(doc.ClientName)) > 80 || strings.ContainsFunc(doc.ClientName, hiddenRune) {
		return nil, refused("The client's name is longer than 80 characters.")
	}
	return &doc, nil
}

// DisplayName is the name people see: the document's name followed by the
// address's host, so a document cannot pass itself off as another
// application.
func (d *Document) DisplayName() string {
	host := ""
	if u, err := url.Parse(d.ClientID); err == nil {
		host = u.Host
	}
	if d.ClientName == "" {
		return host
	}
	return d.ClientName + " (" + host + ")"
}

// lifetime is how long a document may be kept, from its Cache-Control.
func lifetime(cacheControl string) time.Duration {
	for _, directive := range strings.Split(cacheControl, ",") {
		directive = strings.TrimSpace(strings.ToLower(directive))
		if directive == "no-store" || directive == "no-cache" {
			return minLifetime
		}
		if v, ok := strings.CutPrefix(directive, "max-age="); ok {
			if seconds, err := strconv.Atoi(v); err == nil {
				return min(max(time.Duration(seconds)*time.Second, minLifetime), maxLifetime)
			}
		}
	}
	return defaultLifetime
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// LoopbackMatch reports whether redirectURI is registered on the address
// space of this machine: the same as a registered loopback URI that has no
// port, on any port (RFC 8252 section 7.3).
func LoopbackMatch(registered []string, redirectURI string) bool {
	r, err := url.Parse(redirectURI)
	if err != nil || r.Scheme != "http" || !isLoopback(r.Hostname()) {
		return false
	}
	for _, reg := range registered {
		u, err := url.Parse(reg)
		if err != nil || u.Port() != "" || u.Scheme != r.Scheme || u.Hostname() != r.Hostname() {
			continue
		}
		if u.Path == r.Path && u.RawQuery == r.RawQuery {
			return true
		}
	}
	return false
}

// hiddenRune is a control or format character (Unicode Cc, Cf — line breaks,
// bidirectional overrides and isolates, zero-width joiners): a name people see
// beside the client's host must read as it is, without text that reorders or
// hides what follows.
func hiddenRune(r rune) bool {
	return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r)
}
