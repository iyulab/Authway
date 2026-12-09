package handler

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

// resourceParameter names a resource server a token is to be for (RFC 8707,
// Resource Indicators for OAuth 2.0), at the authorization request and at the
// token endpoint.
const resourceParameter = "resource"

// errInvalidTarget is the error of RFC 8707 section 2 for a resource indicator
// that is malformed or names a resource server the client may not have.
const errInvalidTarget = "invalid_target"

// targetRefusal reports why a client registered for the resource servers
// registered may not name values as resource indicators, or "" when it may:
// each is an absolute URI without a fragment and is one of registered, compared
// as an exact string — the way a resource server compares its own identifier
// with a token's aud.
func targetRefusal(values, registered []string) string {
	for _, v := range values {
		if !isResourceIndicator(v) {
			return "A resource indicator is an absolute URI without a fragment."
		}
		if !slices.Contains(registered, v) {
			return "The application is not registered for the resource server named."
		}
	}
	return ""
}

// isResourceIndicator reports whether v has the form RFC 8707 section 2 asks
// of a resource indicator: an absolute URI (a URN is one) with no fragment.
func isResourceIndicator(v string) bool {
	if strings.Contains(v, "#") {
		return false
	}
	u, err := url.Parse(v)
	return err == nil && u.IsAbs()
}

// resourcesIn reads the resource indicators of the authorization request at
// requestURL. The authorization server passes the parameter over; it is kept
// only as part of the request's address.
func resourcesIn(requestURL string) []string {
	request, err := url.Parse(requestURL)
	if err != nil {
		return nil
	}
	return request.Query()[resourceParameter]
}

// sameTargets reports whether a and b name the same resource servers, order
// and repeats aside.
func sameTargets(a, b []string) bool {
	for _, v := range a {
		if !slices.Contains(b, v) {
			return false
		}
	}
	for _, v := range b {
		if !slices.Contains(a, v) {
			return false
		}
	}
	return true
}

// jwtAudience reads the aud of a JWT access token issued by the authorization
// server, without verifying it: it comes straight from that server. ok=false
// when token is not a JWT (an opaque token).
func jwtAudience(token string) (audience []string, ok bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	var claims struct {
		Aud json.RawMessage `json:"aud"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return nil, false
	}
	var many []string
	if json.Unmarshal(claims.Aud, &many) == nil {
		return many, true
	}
	var one string
	if json.Unmarshal(claims.Aud, &one) == nil && one != "" {
		return []string{one}, true
	}
	return nil, true
}
