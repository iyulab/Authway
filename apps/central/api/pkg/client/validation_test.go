package client

import (
	"authway/apps/central/api/pkg/apierror"
	"testing"

	"github.com/go-playground/validator/v10"
)

// The empty string is the *un-pin* signal for access_token_strategy: the handler
// runs the struct validator before service.Update ever sees the field, so if
// `omitempty` did not short-circuit ahead of `oneof`, a pinned client could never
// be returned to inheriting the deployment-wide strategy — via the API or the
// console. That failure would only surface against a live deployment, so pin it
// here instead. validator.New() matches how the handler builds its validator
// (internal/handler/client.go).
func TestUpdateClientRequest_AccessTokenStrategyValidation(t *testing.T) {
	v := validator.New()

	cases := []struct {
		name     string
		strategy *string
		wantErr  bool
	}{
		{"not provided", nil, false},
		{"empty means un-pin", strPtr(""), false},
		{"jwt", strPtr("jwt"), false},
		{"opaque", strPtr("opaque"), false},
		{"unknown strategy rejected", strPtr("garbage"), true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The struct validator must never be the thing that rejects a
			// strategy — it cannot express "empty is meaningful".
			if err := v.Struct(&UpdateClientRequest{AccessTokenStrategy: c.strategy}); err != nil {
				t.Fatalf("struct validation must stay out of this field's way, got %v", err)
			}

			var got *apierror.Refusal
			if c.strategy != nil {
				got = validateAccessTokenStrategy(*c.strategy)
			}
			if c.wantErr && got == nil {
				t.Fatal("want a apierror.Refusal, got nil")
			}
			if !c.wantErr && got != nil {
				t.Fatalf("want no error, got %+v", got)
			}
			if got != nil && got.Code != "invalid_access_token_strategy" {
				t.Fatalf("unexpected code %q", got.Code)
			}
		})
	}
}

func strPtr(s string) *string { return &s }

func TestValidateClientConfig(t *testing.T) {
	tests := []struct {
		name           string
		public         bool
		clientSecret   string
		grantTypes     []string
		redirectURIs   []string
		allowedOrigins []string
		wantCode       string // "" means expect nil
	}{
		// --- Public client violations ----
		{
			name:         "public client with secret rejected",
			public:       true,
			clientSecret: "leaked-secret",
			grantTypes:   []string{"authorization_code"},
			wantCode:     "public_client_with_secret",
		},
		{
			name:       "public client cannot use client_credentials",
			public:     true,
			grantTypes: []string{"authorization_code", "client_credentials"},
			wantCode:   "public_client_with_client_credentials",
		},
		{
			name:         "the password grant is not offered",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"authorization_code", "password"},
			redirectURIs: []string{"https://app.example/callback"},
			wantCode:     "unsupported_grant_type",
		},
		{
			name:           "the implicit grant is not offered",
			public:         true,
			grantTypes:     []string{"authorization_code", "implicit"},
			redirectURIs:   []string{"https://app.example/callback"},
			allowedOrigins: []string{"https://app.example"},
			wantCode:       "unsupported_grant_type",
		},
		{
			name:       "an unknown grant is refused",
			public:     true,
			grantTypes: []string{"foo"},
			wantCode:   "unsupported_grant_type",
		},
		{
			name:       "the device grant is offered",
			public:     true,
			grantTypes: []string{"urn:ietf:params:oauth:grant-type:device_code"},
			wantCode:   "",
		},
		{
			name:           "public client with auth code requires allowed_origins",
			public:         true,
			grantTypes:     []string{"authorization_code"},
			redirectURIs:   []string{"https://app.example/callback"},
			allowedOrigins: nil,
			wantCode:       "public_client_missing_allowed_origins",
		},
		{
			name:           "public client with auth code AND allowed_origins is OK",
			public:         true,
			grantTypes:     []string{"authorization_code"},
			redirectURIs:   []string{"https://app.example/callback"},
			allowedOrigins: []string{"https://app.example"},
			wantCode:       "",
		},

		{
			name:         "native client on a loopback IP needs no allowed_origins",
			public:       true,
			grantTypes:   []string{"authorization_code"},
			redirectURIs: []string{"http://127.0.0.1/callback", "http://[::1]/callback"},
			wantCode:     "",
		},
		{
			name:         "native client on a private-use scheme needs no allowed_origins",
			public:       true,
			grantTypes:   []string{"authorization_code"},
			redirectURIs: []string{"com.example.app:/oauth2redirect"},
			wantCode:     "",
		},
		{
			name:         "localhost is a web page, not a native loopback",
			public:       true,
			grantTypes:   []string{"authorization_code"},
			redirectURIs: []string{"http://localhost:3000/callback"},
			wantCode:     "public_client_missing_allowed_origins",
		},
		{
			name:         "one web redirect among native ones still needs allowed_origins",
			public:       true,
			grantTypes:   []string{"authorization_code"},
			redirectURIs: []string{"http://127.0.0.1/callback", "https://app.example/callback"},
			wantCode:     "public_client_missing_allowed_origins",
		},

		{
			name:         "redirect URI without a scheme is refused",
			public:       false,
			grantTypes:   []string{"authorization_code"},
			redirectURIs: []string{"/callback"},
			wantCode:     "invalid_redirect_uri",
		},
		{
			name:         "redirect URI with a fragment is refused",
			public:       false,
			grantTypes:   []string{"authorization_code"},
			redirectURIs: []string{"https://app.example/callback#section"},
			wantCode:     "invalid_redirect_uri",
		},
		{
			name:         "empty redirect URI is refused",
			public:       false,
			grantTypes:   []string{"authorization_code"},
			redirectURIs: []string{""},
			wantCode:     "invalid_redirect_uri",
		},

		// --- Confidential client (default ASP.NET-style) ----
		{
			name:         "confidential client with auth code (typical ASP.NET)",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"authorization_code", "refresh_token"},
			redirectURIs: []string{"https://app.example/signin-oidc"},
			wantCode:     "",
		},
		{
			name:         "confidential M2M client (client_credentials)",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"client_credentials"},
			wantCode:     "",
		},
		{
			name:         "confidential client with bogus grant rejected",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"unknown_grant"},
			wantCode:     "unsupported_grant_type",
		},
		{
			name:       "confidential client with no grants is allowed (defaults applied later)",
			public:     false,
			grantTypes: nil,
			wantCode:   "",
		},

		// --- redirect_uris conditional on grant type ----
		// Regression: redirect_uris used to be unconditionally required, forcing
		// M2M clients to register a dummy URI that then polluted the logout config.
		{
			name:         "M2M client without redirect_uris is OK",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"client_credentials"},
			redirectURIs: nil,
			wantCode:     "",
		},
		{
			name:         "confidential auth_code without redirect_uris rejected",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"authorization_code", "refresh_token"},
			redirectURIs: nil,
			wantCode:     "redirect_grant_without_redirect_uris",
		},
		{
			name:           "public auth_code without redirect_uris rejected",
			public:         true,
			grantTypes:     []string{"authorization_code"},
			redirectURIs:   nil,
			allowedOrigins: []string{"https://app.example"},
			wantCode:       "redirect_grant_without_redirect_uris",
		},
		{
			name:         "confidential auth_code without redirect_uris rejected",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"authorization_code", "refresh_token"},
			redirectURIs: nil,
			wantCode:     "redirect_grant_without_redirect_uris",
		},
		{
			name:         "refresh_token-only client needs no redirect_uris",
			public:       false,
			clientSecret: "real-secret",
			grantTypes:   []string{"refresh_token"},
			redirectURIs: nil,
			wantCode:     "",
		},
		{
			name:         "client-type violations outrank the missing redirect_uri",
			public:       true,
			clientSecret: "leaked-secret",
			grantTypes:   []string{"authorization_code"},
			redirectURIs: nil,
			wantCode:     "public_client_with_secret",
		},

		// --- Case insensitivity / whitespace tolerance ----
		{
			name:       "grant_types are case-insensitive",
			public:     true,
			grantTypes: []string{"  Client_Credentials "},
			wantCode:   "public_client_with_client_credentials",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := validateClientConfig(tt.public, tt.clientSecret, tt.grantTypes, tt.redirectURIs, tt.allowedOrigins, false)
			if tt.wantCode == "" {
				if got != nil {
					t.Fatalf("want nil, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("want code=%s, got nil", tt.wantCode)
			}
			if got.Code != tt.wantCode {
				t.Fatalf("want code=%s, got %s (msg=%s)", tt.wantCode, got.Code, got.Message)
			}
			if got.Hint == "" {
				t.Errorf("apierror.Refusal missing Hint — every violation should be actionable")
			}
			if got.Field == "" {
				t.Errorf("apierror.Refusal missing Field")
			}
		})
	}
}

// M2M clients now legitimately carry no redirect_uris; the Hydra payload must
// still say `[]`, never `null`.
func TestNonNilURIs(t *testing.T) {
	if got := nonNilURIs(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil must become an empty non-nil slice, got %#v", got)
	}
	in := []string{"https://app.example/cb"}
	if got := nonNilURIs(in); len(got) != 1 || got[0] != in[0] {
		t.Fatalf("non-nil input must pass through unchanged, got %#v", got)
	}
}

// A client that is not pinned must send no access_token_strategy at all, so the
// omitempty tag drops it and Hydra falls back to the deployment-wide setting.
// Client update is a PUT full-replace, so this is also how a pin gets cleared.
func TestDerefStrategy(t *testing.T) {
	if got := derefStrategy(nil); got != "" {
		t.Fatalf("unpinned client must send an empty strategy, got %q", got)
	}
	for _, s := range []string{"jwt", "opaque"} {
		v := s
		if got := derefStrategy(&v); got != s {
			t.Fatalf("pinned client must send %q, got %q", s, got)
		}
	}
}

func TestSyncStatus_OK(t *testing.T) {
	cases := []struct {
		state string
		want  bool
	}{
		{SyncStateOK, true},
		{SyncStateSkipped, true},
		{SyncStateFailed, false},
		{"", false},        // zero-value SyncStatus must NOT report OK — we
		{"unknown", false}, // don't want callers to mistake an uninitialized
		// status for "no problem".
	}
	for _, c := range cases {
		s := SyncStatus{State: c.state}
		if got := s.OK(); got != c.want {
			t.Errorf("SyncStatus{State:%q}.OK() = %v, want %v", c.state, got, c.want)
		}
	}
}

func TestClient_AllowsSignInMethod(t *testing.T) {
	cases := []struct {
		name   string
		client Client
		method string
		want   bool
	}{
		{"default list allows password", Client{}, "email", true},
		{"default list allows google", Client{}, "google", true},
		{"default list excludes github", Client{}, "github", false},
		{"a listed email allows password", Client{EnabledAuthProviders: []string{"email"}}, "email", true},
		{"explicit list is honoured", Client{EnabledAuthProviders: []string{"github"}}, "github", true},
		{"explicit list drops the default", Client{EnabledAuthProviders: []string{"github"}}, "email", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.client.AllowsSignInMethod(tc.method); got != tc.want {
				t.Fatalf("AllowsSignInMethod(%q) = %v, want %v", tc.method, got, tc.want)
			}
		})
	}
}

// An address is the client_id of a client registered from its metadata
// document; a request body cannot take it.
func TestValidateChosenClientID_ReservesAddressesForMetadataDocuments(t *testing.T) {
	for _, id := range []string{"https://claude.ai/oauth/client", "http://localhost/client"} {
		if r := validateChosenClientID(id, false); r == nil || r.Code != "invalid_client_id" {
			t.Errorf("%q: %v, want invalid_client_id", id, r)
		}
		if r := validateChosenClientID(id, true); r != nil {
			t.Errorf("%q from its document refused: %v", id, r)
		}
	}
}

func TestValidateChosenClientID_RefusesTheFormOfAUserID(t *testing.T) {
	for _, id := range []string{"6f1c1e0e-3b4a-4f2a-9d55-6a2b1c3d4e5f", "6F1C1E0E-3B4A-4F2A-9D55-6A2B1C3D4E5F", "{6f1c1e0e-3b4a-4f2a-9d55-6a2b1c3d4e5f}", "urn:uuid:6f1c1e0e-3b4a-4f2a-9d55-6a2b1c3d4e5f", "6f1c1e0e3b4a4f2a9d556a2b1c3d4e5f"} {
		if r := validateChosenClientID(id, false); r == nil || r.Code != "invalid_client_id" {
			t.Errorf("%q: %v, want invalid_client_id", id, r)
		}
	}
	for _, id := range []string{"", "bohm-desktop", "authway_3ieY-CYyuMSC1Y8KElqBPw"} {
		if r := validateChosenClientID(id, false); r != nil {
			t.Errorf("%q refused: %v", id, r)
		}
	}
}
