package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"

	"authway/apps/central/api/internal/hydra"

	"go.uber.org/zap"
)

// Drift is a client whose record at the authorization server differs from what
// Authway would send for it. Every create and update writes the whole record,
// so the next change to such a client also changes the fields listed here —
// whatever the change asked for.
type Drift struct {
	ClientID string `json:"client_id"`
	TenantID string `json:"tenant_id"`
	// Missing is true when the authorization server has no client with this id.
	Missing bool `json:"missing,omitempty"`
	// Deleted is true when Authway deleted the client and the authorization
	// server still holds it — the delete did not reach the server, and the
	// client can still be issued tokens there. Reconciling removes it.
	Deleted bool `json:"deleted,omitempty"`
	// Fields are the registration fields that differ, by their wire names.
	Fields []DriftField `json:"fields,omitempty"`
}

// DriftField is one differing field: what Authway holds and what the
// authorization server holds. Secrets are never compared or shown.
type DriftField struct {
	Name    string `json:"name"`
	Authway any    `json:"authway,omitempty"`
	Engine  any    `json:"engine,omitempty"`
}

// EngineDrift compares every client's record at the authorization server with
// the one Authway would write, and returns the clients that differ. It writes
// nothing. A client the server could not be asked about makes the whole call
// fail, so an empty answer always means "all compared, none differ".
func (s *service) EngineDrift() ([]Drift, error) {
	var clients []*Client
	if err := s.db.Order("created_at, id").Find(&clients).Error; err != nil {
		return nil, fmt.Errorf("failed to list clients: %w", err)
	}
	drifts := []Drift{}
	for _, c := range clients {
		have, err := s.hydraClient.GetOAuth2Client(c.ClientID)
		if errors.Is(err, hydra.ErrClientNotFound) {
			drifts = append(drifts, Drift{ClientID: c.ClientID, TenantID: c.TenantID.String(), Missing: true})
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read client %s from the authorization server: %w", c.ClientID, err)
		}
		fields, err := registrationDrift(s.registration(c, ""), have)
		if err != nil {
			return nil, fmt.Errorf("failed to compare client %s: %w", c.ClientID, err)
		}
		if len(fields) > 0 {
			drifts = append(drifts, Drift{ClientID: c.ClientID, TenantID: c.TenantID.String(), Fields: fields})
		}
	}
	deleted, err := s.deletedClients()
	if err != nil {
		return nil, err
	}
	for _, c := range deleted {
		if _, err := s.hydraClient.GetOAuth2Client(c.ClientID); errors.Is(err, hydra.ErrClientNotFound) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("failed to read deleted client %s from the authorization server: %w", c.ClientID, err)
		}
		drifts = append(drifts, Drift{ClientID: c.ClientID, TenantID: c.TenantID.String(), Deleted: true})
	}
	s.logger.Info("Compared clients with the authorization server",
		zap.Int("clients", len(clients)), zap.Int("differing", len(drifts)))
	return drifts, nil
}

// deletedClients are the deleted clients whose removal from the server is not
// known to have happened — a delete that failed there, or one from before
// that was recorded. A client_id is never given out again, so the server's
// record under one of these ids can only be what that delete left behind.
// Only the ids and the tenant are read: nothing else of a deleted client is
// needed, and its sealed fields may be sealed under a key this process does
// not hold.
func (s *service) deletedClients() ([]*Client, error) {
	var clients []*Client
	if err := s.db.Unscoped().Select("id", "client_id", "tenant_id").Where("deleted_at IS NOT NULL AND engine_removal_pending").Order("created_at, id").Find(&clients).Error; err != nil {
		return nil, fmt.Errorf("failed to list deleted clients: %w", err)
	}
	return clients, nil
}

// registrationDrift lists the fields of the registration Authway sends that the
// authorization server holds differently. Only the fields Authway sends are
// compared — the server adds its own (timestamps, defaults for fields Authway
// does not manage). An absent, null, empty or false value on either side is the
// same: that is how an omitted field and its zero value arrive.
func registrationDrift(want, have *hydra.OAuth2Client) ([]DriftField, error) {
	w, err := wireFields(want)
	if err != nil {
		return nil, err
	}
	h, err := wireFields(have)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(w))
	for name := range w {
		names = append(names, name)
	}
	// A field Authway omits when empty still has to be empty at the server.
	for name := range h {
		if _, ok := w[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var fields []DriftField
	for _, name := range names {
		if name == "client_secret" || name == "client_id" {
			continue
		}
		a, e := zeroToNil(w[name]), zeroToNil(h[name])
		if !reflect.DeepEqual(a, e) {
			fields = append(fields, DriftField{Name: name, Authway: a, Engine: e})
		}
	}
	return fields, nil
}

// wireFields is a registration as its JSON fields, decoded generically so that
// key lists (jwks) compare by value rather than by formatting.
func wireFields(c *hydra.OAuth2Client) (map[string]any, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func zeroToNil(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		if x == "" {
			return nil
		}
	case bool:
		if !x {
			return nil
		}
	case float64:
		if x == 0 {
			return nil
		}
	case []any:
		if len(x) == 0 {
			return nil
		}
	case map[string]any:
		if len(x) == 0 {
			return nil
		}
	}
	return v
}
