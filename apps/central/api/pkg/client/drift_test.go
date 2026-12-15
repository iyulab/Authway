package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"authway/apps/central/api/internal/hydra"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

func registered() *hydra.OAuth2Client {
	return (&Client{
		ClientID:     "app",
		Name:         "App",
		RedirectURIs: []string{"https://app.example/callback"},
		GrantTypes:   []string{"authorization_code", "refresh_token"},
		Scopes:       []string{"openid", "profile"},
	}).hydraRegistration("")
}

func TestRegistrationDrift_SameRecordHasNone(t *testing.T) {
	fields, err := registrationDrift(registered(), registered())
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 0 {
		t.Fatalf("drift = %+v, want none", fields)
	}
}

// The case that broke a client's sign-in: the server held another way to
// authenticate than Authway, and the next update — of its redirect URIs —
// changed it.
func TestRegistrationDrift_NamesTheDifferingAuthMethod(t *testing.T) {
	engine := registered()
	engine.TokenEndpointAuthMethod = AuthMethodSecretBasic
	fields, err := registrationDrift(registered(), engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 1 || fields[0].Name != "token_endpoint_auth_method" ||
		fields[0].Authway != AuthMethodSecret || fields[0].Engine != AuthMethodSecretBasic {
		t.Fatalf("drift = %+v, want token_endpoint_auth_method post→basic", fields)
	}
}

// What the server adds or fills in for a field Authway leaves empty is not a
// difference; a value where Authway sends none is.
func TestRegistrationDrift_EmptyIsEmptyOnEitherSide(t *testing.T) {
	engine := registered()
	engine.Audience = nil      // Authway sends []
	engine.SkipConsent = false // Authway sends false
	engine.BackChannelLogoutURI = ""
	fields, err := registrationDrift(registered(), engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 0 {
		t.Fatalf("drift = %+v, want none", fields)
	}

	engine.BackChannelLogoutURI = "https://app.example/logout"
	fields, err = registrationDrift(registered(), engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 1 || fields[0].Name != "backchannel_logout_uri" || fields[0].Authway != nil {
		t.Fatalf("drift = %+v, want backchannel_logout_uri set only at the server", fields)
	}
}

func TestRegistrationDrift_NeverComparesTheSecret(t *testing.T) {
	engine := registered()
	engine.ClientSecret = "held-by-the-server"
	fields, err := registrationDrift(registered(), engine)
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 0 {
		t.Fatalf("drift = %+v, want none", fields)
	}
}

// engineHolding answers the admin API's client read from a fixed set; any
// other id is 404, and fail makes every read a 500.
func engineHolding(t *testing.T, clients map[string]*hydra.OAuth2Client, fail bool) *hydra.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/admin/clients/") {
			t.Errorf("unexpected engine call %s %s — drift must only read", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		c, ok := clients[strings.TrimPrefix(r.URL.Path, "/admin/clients/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(c)
	}))
	t.Cleanup(srv.Close)
	return hydra.NewClient(srv.URL)
}

func TestEngineDrift_ListsDifferingAndMissingClients(t *testing.T) {
	db := setupPostgres(t)
	tenantID := uuid.MustParse(seedTenant(t, db))
	ids := []string{"drift-same-" + uuid.NewString()[:8], "drift-basic-" + uuid.NewString()[:8], "drift-gone-" + uuid.NewString()[:8]}
	engine := map[string]*hydra.OAuth2Client{}
	for i, id := range ids {
		c := &Client{
			TenantID: tenantID, ClientID: id, Name: id, Active: true,
			RedirectURIs: []string{"https://app.example/callback"},
			GrantTypes:   []string{"authorization_code"},
			Scopes:       []string{"openid"},
		}
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("seed client: %v", err)
		}
		t.Cleanup(func() { db.Exec(`DELETE FROM clients WHERE client_id = ?`, id) })
		reg := c.hydraRegistration("")
		if i == 1 {
			reg.TokenEndpointAuthMethod = AuthMethodSecretBasic
		}
		if i < 2 {
			engine[id] = reg
		}
	}
	// Every other client in the database is held by the engine as Authway
	// writes it, so only the seeded differences show.
	var others []*Client
	if err := db.Where("client_id NOT IN ?", ids).Find(&others).Error; err != nil {
		t.Fatal(err)
	}
	svc := newService(db, zap.NewNop(), nil)
	for _, c := range others {
		engine[c.ClientID] = svc.registration(c, "")
	}
	svc.hydraClient = engineHolding(t, engine, false)

	drifts, err := svc.EngineDrift()
	if err != nil {
		t.Fatal(err)
	}
	// Other packages' tests share the database and may add or change clients
	// meanwhile, so only this test's clients are judged.
	drifts = driftsOf(drifts, ids...)
	got := map[string]Drift{}
	for _, d := range drifts {
		got[d.ClientID] = d
	}
	if len(drifts) != 2 {
		t.Fatalf("drifts = %+v, want exactly the basic one and the missing one", drifts)
	}
	if d := got[ids[1]]; len(d.Fields) != 1 || d.Fields[0].Name != "token_endpoint_auth_method" {
		t.Errorf("drift of %s = %+v, want token_endpoint_auth_method", ids[1], d)
	}
	if d := got[ids[2]]; !d.Missing {
		t.Errorf("drift of %s = %+v, want missing", ids[2], d)
	}
}

// A server that cannot be read is an error, never an empty list: an empty list
// says every client was compared.
func TestEngineDrift_UnreadableServerIsAnError(t *testing.T) {
	db := setupPostgres(t)
	svc := newService(db, zap.NewNop(), engineHolding(t, nil, true))
	var n int64
	db.Model(&Client{}).Count(&n)
	if n == 0 {
		t.Skip("no client rows to read")
	}
	if _, err := svc.EngineDrift(); err == nil {
		t.Fatal("EngineDrift succeeded although the server answered 500")
	}
}

// engineStoring is engineHolding that also takes PUTs and DELETEs: a client it
// holds is replaced by what is written or removed, one it does not hold answers
// 404.
func engineStoring(t *testing.T, clients map[string]*hydra.OAuth2Client) *hydra.Client {
	return (&storingEngine{clients: clients}).serve(t)
}

// storingEngine is the server engineStoring runs, with the clients it was
// asked to delete recorded and, while refuseDeletes is set, answered 503.
type storingEngine struct {
	clients       map[string]*hydra.OAuth2Client
	refuseDeletes bool
	deleted       []string
}

func (e *storingEngine) serve(t *testing.T) *hydra.Client {
	t.Helper()
	clients := e.clients
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/admin/clients/")
		if r.Method == http.MethodDelete {
			e.deleted = append(e.deleted, id)
			if e.refuseDeletes {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		held, ok := clients[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodDelete {
			delete(clients, id)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPut {
			var written hydra.OAuth2Client
			if err := json.NewDecoder(r.Body).Decode(&written); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			clients[id] = &written
			held = &written
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(held)
	}))
	t.Cleanup(srv.Close)
	return hydra.NewClient(srv.URL)
}

// Reconciling writes each client's whole registration, so afterwards the
// server differs from Authway in no field; a client the server does not hold
// is counted as failed, not silently passed over.
func TestSyncAllClientsToHydra_LeavesNoDrift(t *testing.T) {
	db := setupPostgres(t)
	tenantID := uuid.MustParse(seedTenant(t, db))
	ids := []string{"sync-basic-" + uuid.NewString()[:8], "sync-uri-" + uuid.NewString()[:8], "sync-gone-" + uuid.NewString()[:8]}
	engine := map[string]*hydra.OAuth2Client{}
	for i, id := range ids {
		c := &Client{
			TenantID: tenantID, ClientID: id, Name: id, Active: true,
			RedirectURIs: []string{"https://app.example/callback"},
			GrantTypes:   []string{"authorization_code"},
			Scopes:       []string{"openid"},
			ClientURI:    "https://app.example",
		}
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("seed client: %v", err)
		}
		t.Cleanup(func() { db.Exec(`DELETE FROM clients WHERE client_id = ?`, id) })
		reg := c.hydraRegistration("")
		switch i {
		case 0:
			reg.TokenEndpointAuthMethod = AuthMethodSecretBasic
			engine[id] = reg
		case 1:
			reg.ClientURI = ""
			engine[id] = reg
		}
	}
	var others []*Client
	if err := db.Where("client_id NOT IN ?", ids).Find(&others).Error; err != nil {
		t.Fatal(err)
	}
	svc := newService(db, zap.NewNop(), nil)
	for _, c := range others {
		engine[c.ClientID] = svc.registration(c, "")
	}
	svc.hydraClient = engineStoring(t, engine)

	// Other packages' tests share the database and may add or change clients
	// meanwhile, so counts are not judged — only this test's clients are.
	_, failed, err := svc.SyncAllClientsToHydra()
	if err != nil {
		t.Fatal(err)
	}
	if failed < 1 {
		t.Fatalf("failed %d; want the client the server does not hold counted", failed)
	}
	if m := engine[ids[0]].TokenEndpointAuthMethod; m != AuthMethodSecret {
		t.Errorf("auth method of %s at the server = %q, want %q", ids[0], m, AuthMethodSecret)
	}
	if u := engine[ids[1]].ClientURI; u != "https://app.example" {
		t.Errorf("client_uri of %s at the server = %q, want it written", ids[1], u)
	}
	drifts, err := svc.EngineDrift()
	if err != nil {
		t.Fatal(err)
	}
	drifts = driftsOf(drifts, ids...)
	if len(drifts) != 1 || drifts[0].ClientID != ids[2] || !drifts[0].Missing {
		t.Fatalf("drift after sync = %+v, want only the client the server does not hold", drifts)
	}
}

// A client deleted while the authorization server could not be reached stays
// there, able to take tokens, and a second delete finds nothing in Authway to
// delete. Drift names it, and reconciling removes it — and visits only such
// clients, not every client ever deleted.
func TestDeletedClientLeftAtTheServer_IsListedAndRemoved(t *testing.T) {
	db := setupPostgres(t)
	tenantID := uuid.MustParse(seedTenant(t, db))
	// Rows deleted before this test (or before migration 067) are not this
	// test's concern: clear their marks so only its own clients are visited.
	db.Exec(`UPDATE clients SET engine_removal_pending = false`)
	left := "deleted-left-" + uuid.NewString()[:8]
	gone := "deleted-gone-" + uuid.NewString()[:8]
	engine := map[string]*hydra.OAuth2Client{}
	var others []*Client
	if err := db.Find(&others).Error; err != nil {
		t.Fatal(err)
	}
	svc := newService(db, zap.NewNop(), nil)
	for _, c := range others {
		engine[c.ClientID] = svc.registration(c, "")
	}
	server := &storingEngine{clients: engine}
	svc.hydraClient = server.serve(t)

	ids := map[string]uuid.UUID{}
	for _, id := range []string{left, gone} {
		c := &Client{
			TenantID: tenantID, ClientID: id, Name: id, Active: true,
			RedirectURIs: []string{"https://app.example/callback"},
			GrantTypes:   []string{"client_credentials"},
			Scopes:       []string{"openid"},
		}
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("seed client: %v", err)
		}
		t.Cleanup(func() { db.Unscoped().Exec(`DELETE FROM clients WHERE client_id = ?`, id) })
		engine[id] = c.hydraRegistration("")
		ids[id] = c.ID
	}
	if status, err := svc.Delete(ids[gone]); err != nil || !status.OK() {
		t.Fatalf("delete %s: %+v, %v", gone, status, err)
	}
	server.refuseDeletes = true
	if status, err := svc.Delete(ids[left]); err != nil || status.State != SyncStateFailed {
		t.Fatalf("delete %s with the server refusing: %+v, %v; want a failed sync", left, status, err)
	}
	server.refuseDeletes = false

	drifts, err := svc.EngineDrift()
	if err != nil {
		t.Fatal(err)
	}
	// Other packages' tests share the database, so only this test's two
	// clients are judged.
	if drifts = driftsOf(drifts, left, gone); len(drifts) != 1 || drifts[0].ClientID != left || !drifts[0].Deleted {
		t.Fatalf("drift = %+v, want only %s, deleted yet held", drifts, left)
	}

	server.deleted = nil
	if _, _, err := svc.SyncAllClientsToHydra(); err != nil {
		t.Fatal(err)
	}
	if _, held := engine[left]; held {
		t.Fatalf("the server still holds %s after reconciling", left)
	}
	if n, g := countOf(server.deleted, left), countOf(server.deleted, gone); n != 1 || g != 0 {
		t.Fatalf("reconciling deleted %s %d times and %s %d times; want once, and never — only the client whose delete failed", left, n, gone, g)
	}
	if drifts, err := svc.EngineDrift(); err != nil || len(driftsOf(drifts, left, gone)) != 0 {
		t.Fatalf("drift after sync = %+v, %v; want none of this test's clients", drifts, err)
	}
	server.deleted = nil
	if _, _, err := svc.SyncAllClientsToHydra(); err != nil || countOf(server.deleted, left)+countOf(server.deleted, gone) != 0 {
		t.Fatalf("a second reconciliation deleted %v (err %v), want none of this test's clients", server.deleted, err)
	}
}

// driftsOf keeps the drift of the named clients only.
func driftsOf(drifts []Drift, ids ...string) []Drift {
	kept := []Drift{}
	for _, d := range drifts {
		for _, id := range ids {
			if d.ClientID == id {
				kept = append(kept, d)
			}
		}
	}
	return kept
}

func countOf(ids []string, id string) int {
	n := 0
	for _, x := range ids {
		if x == id {
			n++
		}
	}
	return n
}
