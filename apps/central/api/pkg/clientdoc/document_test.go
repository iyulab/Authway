package clientdoc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"authway/apps/central/api/pkg/outbound"
)

func TestCheckClientID_TakesAnHTTPSAddressWithAPath(t *testing.T) {
	for _, ok := range []string{"https://claude.ai/oauth/claude-code-client-metadata", "https://client.example/a/b.json"} {
		if err := CheckClientID(ok, false); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"http://client.example/c.json", // plain http outside development
		"https://client.example", "https://client.example/",
		"https://user:pw@client.example/c.json",
		"https://client.example/c.json#x",
		"https://client.example/a/../c.json", "https://client.example/./c.json",
		// Encoded dot segments and slashes decode to the same.
		"https://client.example/a/%2e%2e/c.json", "https://client.example/a%2F..%2Fc.json",
		// One spelling only: prefixes are compared as text.
		"https://Client.example/c.json", "https://client.example:443/c.json",
		// A query can make an address under a trusted path answer otherwise.
		"https://client.example/c.json?x=1", "https://client.example/c.json?",
		"https://client.example/" + strings.Repeat("a", 600),
	} {
		if err := CheckClientID(bad, false); err == nil {
			t.Errorf("%s taken", bad)
		}
	}
	if err := CheckClientID("http://localhost:9/c.json", true); err != nil {
		t.Errorf("plain http in development refused: %v", err)
	}
}

const claudeLike = `{"client_id":"https://client.example/meta","client_name":"Tool","redirect_uris":["http://localhost/callback","http://127.0.0.1/callback"],"grant_types":["authorization_code","refresh_token"],"response_types":["code"],"token_endpoint_auth_method":"none"}`

func TestParse_TakesAPublicClientThatIsTheAddress(t *testing.T) {
	doc, err := Parse([]byte(claudeLike), "https://client.example/meta")
	if err != nil {
		t.Fatal(err)
	}
	if doc.DisplayName() != "Tool (client.example)" {
		t.Errorf("display name %q", doc.DisplayName())
	}
	// One document describes the client to every server: a grant this one has
	// no use for is left out, not a reason to refuse it.
	wide := strings.Replace(claudeLike, `"refresh_token"]`, `"refresh_token","urn:ietf:params:oauth:grant-type:jwt-bearer","client_credentials"]`, 1)
	if doc, err := Parse([]byte(wide), "https://client.example/meta"); err != nil || !slices.Equal(doc.GrantTypes, []string{"authorization_code", "refresh_token"}) {
		t.Errorf("a document with more grants: %+v, %v", doc, err)
	}
	refusedAs := func(body, why string) {
		t.Helper()
		var r *RefusedError
		if _, err := Parse([]byte(body), "https://client.example/meta"); !errors.As(err, &r) {
			t.Errorf("%s: %v, want a refusal", why, err)
		}
	}
	replace := func(old, new string) string { return strings.Replace(claudeLike, old, new, 1) }
	refusedAs(replace(`"https://client.example/meta"`, `"https://client.example/other"`), "another client_id")
	refusedAs(replace(`"none"`, `"client_secret_basic"`), "a secret method")
	refusedAs(replace(`,"token_endpoint_auth_method":"none"`, ``), "no method (a secret by default)")
	refusedAs(replace(`"client_name":"Tool"`, `"client_name":"Tool","client_secret":"s"`), "a secret in the document")
	refusedAs(replace(`"authorization_code","refresh_token"]`, `"client_credentials"]`), "a document without authorization_code")
	refusedAs(replace(`["http://localhost/callback","http://127.0.0.1/callback"]`, `[]`), "no redirect URI")
	refusedAs(replace(`"http://localhost/callback"`, `"http://client.example/callback"`), "plain http off this machine")
	refusedAs(`[1]`, "not an object")
}

func TestLoopbackMatch_TakesAnyPortOfAPortlessLoopbackURI(t *testing.T) {
	registered := []string{"http://localhost/callback", "http://127.0.0.1/callback", "https://app.example/cb"}
	for _, ok := range []string{"http://localhost:47821/callback", "http://127.0.0.1:5/callback"} {
		if !LoopbackMatch(registered, ok) {
			t.Errorf("%s not matched", ok)
		}
	}
	for _, bad := range []string{"http://localhost:47821/other", "http://evil.example:80/callback", "https://app.example:8443/cb", "http://[::1]:5/callback"} {
		if LoopbackMatch(registered, bad) {
			t.Errorf("%s matched", bad)
		}
	}
	if LoopbackMatch([]string{"http://localhost:1000/callback"}, "http://localhost:2000/callback") {
		t.Error("a registered port is kept")
	}
}

func TestWithPort_KeepsAPortWhileItCouldBeInUseAndPushesNoneOut(t *testing.T) {
	document := []string{"http://localhost/callback"}
	now := time.Unix(1_800_000_000, 0)
	port := func(n int) string { return fmt.Sprintf("http://localhost:%d/callback", 1000+n) }

	// Not a port of a document's loopback URI: nothing is registered.
	for _, other := range []string{"http://localhost:x/callback", "https://elsewhere.example/cb", "http://localhost:1000/other"} {
		if got, kept, _, err := withPort(document, nil, other, now); err != nil || !slices.Equal(got, document) || len(kept) != 0 {
			t.Errorf("%s: %v %v %v", other, got, kept, err)
		}
	}

	// The ports anyone asks for fill up to the ceiling; the first is still there.
	var used map[string]int64
	for n := range maxPorts {
		var err error
		_, used, _, err = withPort(document, used, port(n), now.Add(time.Duration(n)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
	}
	got, _, _, err := withPort(document, used, port(maxPorts), now.Add(time.Minute))
	var refusal *RefusedError
	if got != nil || !errors.As(err, &refusal) || !refusal.Transient {
		t.Fatalf("a port past the ceiling: %v %v", got, err)
	}
	if _, ok := used[port(0)]; !ok {
		t.Fatal("the first port was pushed out")
	}

	// Once the hour has passed, the old ones lapse and a new port is taken.
	got, kept, changed, err := withPort(document, used, port(maxPorts), now.Add(portsKeep+2*time.Minute))
	if err != nil || !changed || got[0] != document[0] || len(kept) != 1 || got[1] != port(maxPorts) {
		t.Fatalf("after an hour: %v %v %v", got, kept, err)
	}

	// A port used again soon after changes nothing.
	if _, _, changed, _ := withPort(document, kept, port(maxPorts), now.Add(portsKeep+3*time.Minute)); changed {
		t.Error("a port used again within minutes was written again")
	}
}

func TestLifetime_FollowsCacheControlWithinBounds(t *testing.T) {
	cases := map[string]time.Duration{
		"":                    time.Hour,
		"public, max-age=300": 5 * time.Minute,
		"max-age=10":          5 * time.Minute,
		"max-age=999999":      24 * time.Hour,
		"no-store":            5 * time.Minute,
		"max-age=7200":        2 * time.Hour,
	}
	for header, want := range cases {
		if got := lifetime(header); got != want {
			t.Errorf("%q: %v, want %v", header, got, want)
		}
	}
}

func TestFetch_ReadsWithinItsLimitsAndFollowsNoRedirect(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	doc := func(id string) string { return strings.ReplaceAll(claudeLike, "https://client.example/meta", id) }
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "max-age=600")
		_, _ = w.Write([]byte(doc(srv.URL + "/ok")))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pad":"` + strings.Repeat("x", 6000) + `"}`))
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(doc(srv.URL + "/html")))
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ok", http.StatusFound) })

	lax := NewFetcher(outbound.Policy{AllowPrivate: true})
	got, keep, err := lax.Fetch(context.Background(), srv.URL+"/ok")
	if err != nil || got.ClientName != "Tool" || keep != 10*time.Minute {
		t.Fatalf("ok: %v %v %v", got, keep, err)
	}
	for _, path := range []string{"/big", "/html", "/moved"} {
		var r *RefusedError
		if _, _, err := lax.Fetch(context.Background(), srv.URL+path); !errors.As(err, &r) {
			t.Errorf("%s: %v, want a refusal", path, err)
		}
	}
	// This machine is not called outside development, whatever the name.
	strict := &Fetcher{client: outbound.Policy{}.Client(), allowHTTP: true}
	var r *RefusedError
	if _, _, err := strict.Fetch(context.Background(), srv.URL+"/ok"); !errors.As(err, &r) || !strings.Contains(r.Reason, "does not call") {
		t.Errorf("loopback: %v", err)
	}
}

// An entry ending in "/" covers addresses under that path, at a path
// boundary; any other entry is one address.
func TestMatches_AtAPathBoundaryOrExactly(t *testing.T) {
	cases := []struct {
		entry, address string
		want           bool
	}{
		{"https://a.example/oauth/", "https://a.example/oauth/tool", true},
		{"https://a.example/oauth/", "https://a.example/oauth-evil/tool", false},
		{"https://a.example/oauth/meta", "https://a.example/oauth/meta", true},
		{"https://a.example/oauth/meta", "https://a.example/oauth/meta-evil", false},
		{"https://a.example/oauth/meta", "https://a.example/oauth/meta/x", false},
	}
	for _, c := range cases {
		if got := Matches(c.entry, c.address); got != c.want {
			t.Errorf("Matches(%s, %s) = %v", c.entry, c.address, got)
		}
	}
}

// A path spelled with encoding, a backslash or parameters is refused: entries
// are compared as text.
func TestCheckClientID_RefusesAPathThatIsNotPlain(t *testing.T) {
	for _, bad := range []string{
		"https://client.example/a%41/c.json", "https://client.example/a\\b", "https://client.example/a;x/c.json",
	} {
		if err := CheckClientID(bad, false); err == nil {
			t.Errorf("%s taken", bad)
		}
	}
}

// A name that carries control or format characters (a bidirectional override,
// a line break) could make the host beside it read as something else.
func TestParse_RefusesANameWithHiddenCharacters(t *testing.T) {
	for _, name := range []string{"Tool‮evil", "Tool\nother", "To​ol"} {
		body := strings.Replace(claudeLike, `"Tool"`, strconv.Quote(name), 1)
		if _, err := Parse([]byte(body), "https://client.example/meta"); err == nil {
			t.Errorf("%q taken", name)
		}
	}
}

// Only a document that could not be reached lets the registration read before
// serve on; one that answered and was refused does not.
func TestFetch_SaysWhichRefusalsAreTransient(t *testing.T) {
	codes := map[int]bool{http.StatusNotFound: false, http.StatusGone: false, http.StatusBadGateway: true}
	for code, transient := range codes {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
		_, _, err := NewFetcher(outbound.Policy{AllowPrivate: true}).Fetch(context.Background(), srv.URL+"/meta")
		srv.Close()
		var refusal *RefusedError
		if !errors.As(err, &refusal) || refusal.Transient != transient {
			t.Errorf("%d: %v, want transient %v", code, err, transient)
		}
	}
}

func TestNormalize_TakesAKnownAccessTokenFormatOnly(t *testing.T) {
	s := NewStore(nil, false)
	for _, strategy := range []string{"", "jwt", "opaque"} {
		p, err := s.normalize(Policy{Prefixes: []string{"https://client.example/"}, AccessTokenStrategy: strategy})
		if err != nil || p.AccessTokenStrategy != strategy {
			t.Errorf("%q: got %q, %v", strategy, p.AccessTokenStrategy, err)
		}
	}
	for _, strategy := range []string{"JWT", "none", " jwt"} {
		if _, err := s.normalize(Policy{AccessTokenStrategy: strategy}); err == nil {
			t.Errorf("%q was taken", strategy)
		}
	}
}
