package m2m

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"authway/apps/central/api/internal/hydra"
)

func hydraAdminURL() string {
	if v := os.Getenv("HYDRA_ADMIN_URL"); v != "" {
		return v
	}
	return "http://localhost:4445"
}

// requireHydra fails the test when the authorization server's admin API is not
// there: issuing a client is a round trip to it, and a skipped test would report
// success for a path nothing checked.
func requireHydra(t *testing.T) *hydra.Client {
	t.Helper()
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get(hydraAdminURL() + "/health/ready")
	if err != nil {
		t.Fatalf("the authorization server's admin API is unreachable at %s: %v (set HYDRA_ADMIN_URL)", hydraAdminURL(), err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the authorization server's admin API at %s is not ready: HTTP %d", hydraAdminURL(), resp.StatusCode)
	}
	return hydra.NewClient(hydraAdminURL())
}

type fixture struct {
	db     *gorm.DB
	policy Service
	issuer Issuer
	tenant uuid.UUID
	hydra  *hydra.Client
}

func newFixture(t *testing.T, defaultMax int) fixture {
	t.Helper()
	db := setupPostgres(t)
	h := requireHydra(t)
	policy := NewService(db)
	f := fixture{db: db, policy: policy, issuer: NewIssuer(db, policy, h, defaultMax, zap.NewNop()), tenant: newTenant(t, db), hydra: h}
	t.Cleanup(func() {
		var rows []Client
		db.Where("tenant_id = ?", f.tenant).Find(&rows)
		for _, r := range rows {
			_ = h.DeleteOAuth2Client(r.HydraClientID)
		}
		db.Exec("DELETE FROM m2m_clients WHERE tenant_id = ?", f.tenant)
	})
	return f
}

func (f fixture) register(t *testing.T, doc Document) {
	t.Helper()
	if _, err := f.policy.Replace(context.Background(), f.tenant, doc); err != nil {
		t.Fatalf("register: %v", err)
	}
}

var twoAPIs = Document{Resources: []ResourceView{
	{Audience: "https://a.example.test", Scopes: []string{"a.read", "shared"}},
	{Audience: "https://b.example.test", Scopes: []string{"b.read", "shared"}},
}}

func TestIssueWithinWhatTheTenantAllows(t *testing.T) {
	f := newFixture(t, 1000)
	f.register(t, twoAPIs)
	ctx := context.Background()

	row, creds, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{
		Name: "workspace key", Audience: []string{"https://a.example.test"}, Scopes: []string{"a.read"},
		Metadata: map[string]any{"workspace_id": "w-1", "layer": float64(2), "internal": true},
	})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if creds.ClientID != row.HydraClientID || creds.ClientSecret == "" {
		t.Fatalf("credentials do not match the client: %+v", creds)
	}
	registered, err := f.hydra.GetOAuth2Client(row.HydraClientID)
	if err != nil {
		t.Fatalf("the authorization server should hold the client: %v", err)
	}
	if registered.Scope != "a.read" || len(registered.Audience) != 1 || registered.Audience[0] != "https://a.example.test" {
		t.Fatalf("registered with the wrong audience or scope: %+v", registered)
	}
	if len(registered.GrantTypes) != 1 || registered.GrantTypes[0] != "client_credentials" {
		t.Fatalf("a machine client has the client_credentials grant only, got %v", registered.GrantTypes)
	}
	if row.IssuedBy != nil || row.ExpiresAt != nil || row.Metadata["workspace_id"] != "w-1" {
		t.Fatalf("issued row: %+v", row)
	}
	got, err := f.issuer.ByHydraClientID(row.HydraClientID)
	if err != nil || got.ID != row.ID || !got.Usable(time.Now()) {
		t.Fatalf("ByHydraClientID: %+v, %v", got, err)
	}
}

func TestOnlyWhatIsRegisteredCanBeIssued(t *testing.T) {
	f := newFixture(t, 1000)
	ctx := context.Background()

	cases := []struct {
		name string
		doc  *Document
		req  IssueRequest
	}{
		{"nothing registered", nil, IssueRequest{Name: "k", Audience: []string{"https://a.example.test"}}},
		{"an audience the tenant did not register", &twoAPIs, IssueRequest{Name: "k", Audience: []string{"https://c.example.test"}}},
		{"a scope the API does not give", &twoAPIs, IssueRequest{Name: "k", Audience: []string{"https://a.example.test"}, Scopes: []string{"b.read"}}},
		{"a scope only one of two audiences gives", &twoAPIs, IssueRequest{Name: "k", Audience: []string{"https://a.example.test", "https://b.example.test"}, Scopes: []string{"a.read"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.doc != nil {
				f.register(t, *tc.doc)
			}
			_, _, err := f.issuer.Issue(ctx, f.tenant, nil, tc.req)
			var notAllowed *NotAllowedError
			if !errors.As(err, &notAllowed) {
				t.Fatalf("want *NotAllowedError, got %v", err)
			}
		})
	}

	// …and a scope every named audience gives is allowed.
	f.register(t, twoAPIs)
	if _, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{
		Name: "both", Audience: []string{"https://a.example.test", "https://b.example.test"}, Scopes: []string{"shared"},
	}); err != nil {
		t.Fatalf("a scope both APIs give: %v", err)
	}
	var held int64
	f.db.Model(&Client{}).Where("tenant_id = ?", f.tenant).Count(&held)
	if held != 1 {
		t.Fatalf("a refused request leaves nothing behind: %d clients, want 1", held)
	}
}

func TestTheTenantHoldsOnlyAsManyAsItMay(t *testing.T) {
	f := newFixture(t, 1000)
	f.register(t, Document{Resources: twoAPIs.Resources, MaxClients: intp(2)})
	ctx := context.Background()
	issue := func() error {
		_, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{Name: "k", Audience: []string{"https://a.example.test"}})
		return err
	}
	// Five at once with room for two: exactly two win.
	var wg sync.WaitGroup
	results := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- issue() }()
	}
	wg.Wait()
	close(results)
	won, refused := 0, 0
	for err := range results {
		var limit *LimitError
		switch {
		case err == nil:
			won++
		case errors.As(err, &limit) && limit.Max == 2:
			refused++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if won != 2 || refused != 3 {
		t.Fatalf("with room for 2, %d won and %d were refused", won, refused)
	}

	// A revoked client makes room.
	rows, _, _ := f.issuer.List(ctx, f.tenant, 10, 0)
	if err := f.issuer.Revoke(ctx, f.tenant, rows[0].ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := issue(); err != nil {
		t.Fatalf("after a revoke there is room again: %v", err)
	}
}

func TestTheServerDefaultLimitsATenantThatNamedNone(t *testing.T) {
	f := newFixture(t, 1)
	f.register(t, twoAPIs)
	ctx := context.Background()
	if _, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{Name: "one", Audience: []string{"https://a.example.test"}}); err != nil {
		t.Fatalf("first: %v", err)
	}
	_, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{Name: "two", Audience: []string{"https://a.example.test"}})
	var limit *LimitError
	if !errors.As(err, &limit) || limit.Max != 1 {
		t.Fatalf("want the server's default limit of 1, got %v", err)
	}
}

func TestALifetimeWithinTheTenantsLimit(t *testing.T) {
	f := newFixture(t, 1000)
	f.register(t, Document{Resources: twoAPIs.Resources, MaxLifetimeSeconds: intp(3600)})
	ctx := context.Background()
	req := IssueRequest{Name: "k", Audience: []string{"https://a.example.test"}}

	row, _, err := f.issuer.Issue(ctx, f.tenant, nil, req)
	if err != nil || row.ExpiresAt == nil {
		t.Fatalf("a tenant with a limit gives every client an end: %+v, %v", row, err)
	}
	if d := time.Until(*row.ExpiresAt); d < 3500*time.Second || d > 3600*time.Second {
		t.Fatalf("the default end is the limit, got %s from now", d)
	}
	req.ExpiresIn = intp(7200)
	if _, _, err := f.issuer.Issue(ctx, f.tenant, nil, req); err == nil {
		t.Fatal("a lifetime beyond the limit must be refused")
	}
	req.ExpiresIn = intp(120)
	short, _, err := f.issuer.Issue(ctx, f.tenant, nil, req)
	if err != nil || time.Until(*short.ExpiresAt) > 121*time.Second {
		t.Fatalf("a shorter life is allowed: %+v, %v", short, err)
	}
	if short.Usable(time.Now().Add(time.Hour)) {
		t.Fatal("a client past its end is not usable")
	}
}

func TestRevokeEndsTheClientAndOnlyForItsTenant(t *testing.T) {
	f := newFixture(t, 1000)
	f.register(t, twoAPIs)
	ctx := context.Background()
	row, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{Name: "k", Audience: []string{"https://a.example.test"}})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	stranger := newTenant(t, f.db)
	if _, err := f.issuer.Get(ctx, stranger, row.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another tenant sees it as one that does not exist, got %v", err)
	}
	if err := f.issuer.Revoke(ctx, stranger, row.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another tenant cannot revoke it, got %v", err)
	}
	if got, _ := f.issuer.Get(ctx, f.tenant, row.ID); got.RevokedAt != nil {
		t.Fatal("a refused revoke by another tenant changed nothing")
	}

	if err := f.issuer.Revoke(ctx, f.tenant, row.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if err := f.issuer.Revoke(ctx, f.tenant, row.ID); err != nil {
		t.Fatalf("revoking again is not an error: %v", err)
	}
	got, _ := f.issuer.Get(ctx, f.tenant, row.ID)
	if got.RevokedAt == nil || got.Usable(time.Now()) {
		t.Fatalf("revoked client is still usable: %+v", got)
	}
	if _, err := f.hydra.GetOAuth2Client(row.HydraClientID); err == nil {
		t.Fatal("the authorization server's copy should be gone")
	}
	rows, total, _ := f.issuer.List(ctx, f.tenant, 10, 0)
	if total != 1 || len(rows) != 1 || rows[0].RevokedAt == nil {
		t.Fatalf("a revoked client stays in the list, marked: %+v", rows)
	}
	other, total, _ := f.issuer.List(ctx, stranger, 10, 0)
	if total != 0 || len(other) != 0 {
		t.Fatalf("another tenant lists none of it: %+v", other)
	}
}

func TestMetadataCarriedInTokensIsChecked(t *testing.T) {
	f := newFixture(t, 1000)
	f.register(t, twoAPIs)
	ctx := context.Background()
	long := make([]byte, maxMetadataValue+1)
	for i := range long {
		long[i] = 'x'
	}
	many := map[string]any{}
	for i := 0; i < maxMetadataKeys+1; i++ {
		many["k"+string(rune('a'+i))] = true
	}
	for name, md := range map[string]map[string]any{
		"a reserved name":    {"tenant_id": "other"},
		"the ext name":       {"ext": "x"},
		"an underscore name": {"_internal": "x"},
		"an upper-case name": {"WorkspaceID": "x"},
		"a nested object":    {"k": map[string]any{"a": 1}},
		"a list":             {"k": []any{"a"}},
		"a null":             {"k": nil},
		"a long value":       {"k": string(long)},
		"too many keys":      many,
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{Name: "k", Audience: []string{"https://a.example.test"}, Metadata: md})
			var invalid *InvalidError
			if !errors.As(err, &invalid) {
				t.Fatalf("want *InvalidError, got %v", err)
			}
		})
	}
	var held int64
	f.db.Model(&Client{}).Where("tenant_id = ?", f.tenant).Count(&held)
	if held != 0 {
		t.Fatalf("refused metadata leaves no client behind, got %d", held)
	}
}

// A tenant turned off stops its machine-to-machine clients as it stops its
// applications: none is issued, and the ones it holds may be given no token
// (the token hook and introspection ask StillAllowed) until it is on again.
func TestATenantTurnedOffStopsItsClients(t *testing.T) {
	f := newFixture(t, 1000)
	f.register(t, twoAPIs)
	ctx := context.Background()
	row, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{Name: "k", Audience: []string{"https://a.example.test"}})
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if ok, err := f.issuer.StillAllowed(ctx, row); err != nil || !ok {
		t.Fatalf("a client of a tenant that is on may be given a token: %v %v", ok, err)
	}

	if err := f.db.Exec("UPDATE tenants SET active = false WHERE id = ?", f.tenant).Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := f.issuer.StillAllowed(ctx, row); err != nil || ok {
		t.Fatalf("a client of a tenant turned off was still allowed: %v %v", ok, err)
	}
	var notAllowed *NotAllowedError
	if _, _, err := f.issuer.Issue(ctx, f.tenant, nil, IssueRequest{Name: "k2", Audience: []string{"https://a.example.test"}}); !errors.As(err, &notAllowed) {
		t.Fatalf("a tenant turned off issued a client: %v", err)
	}

	if err := f.db.Exec("UPDATE tenants SET active = true WHERE id = ?", f.tenant).Error; err != nil {
		t.Fatal(err)
	}
	if ok, err := f.issuer.StillAllowed(ctx, row); err != nil || !ok {
		t.Fatalf("turned on again, its client may be given a token: %v %v", ok, err)
	}
	if err := f.db.Exec("UPDATE tenants SET deleted_at = now() WHERE id = ?", f.tenant).Error; err != nil {
		t.Fatal(err)
	}
	if ok, _ := f.issuer.StillAllowed(ctx, row); ok {
		t.Fatal("a client of a deleted tenant was still allowed")
	}
}
