package client

import (
	"testing"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// A client is changed by reading its row and writing it back. What an
// administrator withdrew in between stays withdrawn.
func TestUpdate_DoesNotBringBackAWithdrawnExchange(t *testing.T) {
	db := setupPostgres(t)
	svc := NewService(db, zap.NewNop(), stubHydra(t))
	created, _, err := svc.Create(&CreateClientRequest{
		TenantID: seedTenant(t, db), Name: "exchange-" + uuid.NewString()[:8],
		GrantTypes: []string{TokenExchangeGrant}, Scopes: []string{"openid"},
		ExchangesTokensFor: []string{"https://a.example.com"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { db.Exec(`DELETE FROM clients WHERE id = ?`, created.ID) })
	if got := stored(t, db, created.ID, "exchanges_tokens_for::text"); got != "{https://a.example.com}" {
		t.Fatalf("registered with %s", got)
	}

	withdrawn := false
	const hook = "test:withdraw"
	if err := db.Callback().Update().Before("gorm:update").Register(hook, func(*gorm.DB) {
		if !withdrawn {
			withdrawn = true
			db.Exec(`UPDATE clients SET exchanges_tokens_for = '{}' WHERE id = ?`, created.ID)
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove(hook) })

	name := "renamed"
	if _, _, err := svc.Update(created.ID, &UpdateClientRequest{Name: name}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := stored(t, db, created.ID, "exchanges_tokens_for::text"); !withdrawn || got != "{}" {
		t.Errorf("after an unrelated change: %s (withdrawn %v)", got, withdrawn)
	}
	if got := stored(t, db, created.ID, "name"); got != name {
		t.Errorf("name %q", got)
	}
}
