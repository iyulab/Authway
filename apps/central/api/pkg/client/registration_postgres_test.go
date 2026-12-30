package client

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// registeringEngine holds clients under their ids as the authorization server
// does: a create under an id in use is 409. While failing it keeps what it is
// sent and answers 500, as a server that finished after its caller gave up.
type registeringEngine struct {
	clients map[string]hydra.OAuth2Client
	failing bool
}

func (e *registeringEngine) serve(t *testing.T) *hydra.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/admin/clients"), "/")
		held, ok := e.clients[id]
		switch {
		case r.Method == http.MethodPost:
			var c hydra.OAuth2Client
			_ = json.NewDecoder(r.Body).Decode(&c)
			if _, taken := e.clients[c.ClientID]; taken {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"Unable to insert or update resource because a resource with that value exists already"}`))
				return
			}
			e.clients[c.ClientID] = c
			if e.failing {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(c)
		case !ok:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodDelete:
			delete(e.clients, id)
			w.WriteHeader(http.StatusNoContent)
		default:
			_ = json.NewEncoder(w).Encode(held)
		}
	}))
	t.Cleanup(srv.Close)
	return hydra.NewClient(srv.URL)
}

func chosenClient(tenantID, clientID, secret string) *CreateClientRequest {
	return &CreateClientRequest{
		TenantID: tenantID, Name: "Chosen id", ClientID: clientID, ClientSecret: secret,
		GrantTypes: []string{"client_credentials"}, Scopes: []string{"openid"},
	}
}

func wantRefusal(t *testing.T, err error, status int, code string) {
	t.Helper()
	var refusal *apierror.Refusal
	if !errors.As(err, &refusal) || refusal.Status != status || refusal.Code != code {
		t.Fatalf("err = %v, want %d %s", err, status, code)
	}
}

func forget(t *testing.T, db *gorm.DB, clientID string) {
	t.Cleanup(func() { db.Exec(`DELETE FROM clients WHERE client_id = ?`, clientID) })
}

// A registration the server did not confirm may be there all the same. The
// caller is told to try again, the next try registers what it says — not what
// the first left — and reconciling removes one never tried again.
func TestCreate_UnconfirmedRegistrationIsNotLeftBehind(t *testing.T) {
	db := setupPostgres(t)
	tenantID := seedTenant(t, db)
	engine := &registeringEngine{clients: map[string]hydra.OAuth2Client{}, failing: true}
	svc := newService(db, zap.NewNop(), engine.serve(t))
	again, never := "unconfirmed-again-"+uuid.NewString()[:8], "unconfirmed-never-"+uuid.NewString()[:8]
	for _, id := range []string{again, never} {
		forget(t, db, id)
		_, _, err := svc.Create(chosenClient(tenantID, id, "first-secret-0123456789"))
		wantRefusal(t, err, http.StatusServiceUnavailable, "temporarily_unavailable")
		if _, err := svc.GetByClientID(id); err == nil {
			t.Fatalf("%s is registered although the server did not confirm it", id)
		}
	}

	engine.failing = false
	if _, _, err := svc.Create(chosenClient(tenantID, again, "second-secret-0123456789")); err != nil {
		t.Fatalf("second try: %v", err)
	}
	if got := engine.clients[again].ClientSecret; got != "second-secret-0123456789" {
		t.Fatalf("the server holds the secret %q, want the one the caller was answered with", got)
	}

	left, err := svc.deletedClients()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range left {
		found = found || c.ClientID == never
		if c.ClientID == again {
			t.Fatalf("%s is registered and also awaits removal", again)
		}
	}
	if !found {
		t.Fatalf("%s does not await removal at the server", never)
	}
}

// The authorization server holds credentials of every kind under one set of
// ids. A client_id that names one — of any tenant, recorded here or not — is
// refused, and what the server holds stays as it was.
func TestCreate_RefusesTheIDOfAnotherCredential(t *testing.T) {
	db := setupPostgres(t)
	tenantID := seedTenant(t, db)
	service, machine, unknown := "svc-"+uuid.NewString(), "m2m-"+uuid.NewString(), "unknown-"+uuid.NewString()
	if err := db.Exec(`INSERT INTO service_clients (tenant_id, hydra_client_id, name) VALUES (?, ?, 'other')`, tenantID, service).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM service_clients WHERE hydra_client_id = ?`, service) })
	if err := db.Exec(`INSERT INTO m2m_clients (id, tenant_id, hydra_client_id, name, audience, scopes) VALUES (?, ?, ?, 'other', '{}', '{}')`, uuid.New(), tenantID, machine).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM m2m_clients WHERE hydra_client_id = ?`, machine) })

	for _, held := range []bool{true, false} {
		engine := &registeringEngine{clients: map[string]hydra.OAuth2Client{}}
		ids := []string{service, machine}
		if held {
			ids = append(ids, unknown)
			for _, id := range ids {
				engine.clients[id] = hydra.OAuth2Client{ClientID: id, ClientSecret: "theirs"}
			}
		}
		svc := newService(db, zap.NewNop(), engine.serve(t))
		for _, id := range ids {
			forget(t, db, id)
			_, _, err := svc.Create(chosenClient(tenantID, id, "mine-0123456789-0123456789"))
			wantRefusal(t, err, http.StatusConflict, "client_id_taken")
			if held && engine.clients[id].ClientSecret != "theirs" {
				t.Fatalf("the registration under %s was written over", id)
			}
			var rows int64
			db.Unscoped().Model(&Client{}).Where("client_id = ?", id).Count(&rows)
			if rows != 0 {
				t.Fatalf("a refused client_id left %d rows", rows)
			}
		}
	}
}

// While a client_id is held, by a registration on this or another instance,
// nobody else registers it or removes what was left under it; and a
// reconciliation that listed it before it was registered anew leaves the new
// client alone.
func TestClientID_IsHeldWhileItIsRegistered(t *testing.T) {
	db := setupPostgres(t)
	tenantID := seedTenant(t, db)
	engine := &registeringEngine{clients: map[string]hydra.OAuth2Client{}, failing: true}
	server := engine.serve(t)
	svc, other := newService(db, zap.NewNop(), server), newService(db, zap.NewNop(), server)
	id := "held-" + uuid.NewString()[:8]
	forget(t, db, id)
	_, _, err := svc.Create(chosenClient(tenantID, id, "first-secret-0123456789"))
	wantRefusal(t, err, http.StatusServiceUnavailable, "temporarily_unavailable")
	engine.failing = false
	listed, err := svc.deletedClients()
	if err != nil {
		t.Fatal(err)
	}

	held, err := svc.holdClientID(id, func() {
		_, _, err := other.Create(chosenClient(tenantID, id, "second-secret-0123456789"))
		wantRefusal(t, err, http.StatusServiceUnavailable, "temporarily_unavailable")
		if _, left := engine.clients[id]; !left {
			t.Error("a request that does not hold the client_id removed what is under it")
		}
	})
	if err != nil || !held {
		t.Fatalf("held = %v, %v", held, err)
	}

	if _, _, err := other.Create(chosenClient(tenantID, id, "second-secret-0123456789")); err != nil {
		t.Fatalf("registering once it is free: %v", err)
	}
	for _, c := range listed {
		if c.ClientID != id {
			continue
		}
		if removed, err := svc.removeLeftover(c); err != nil || removed {
			t.Fatalf("removeLeftover of a client registered anew = %v, %v; want nothing removed", removed, err)
		}
	}
	if got := engine.clients[id].ClientSecret; got != "second-secret-0123456789" {
		t.Fatalf("the server holds %q, want the new registration", got)
	}
}
