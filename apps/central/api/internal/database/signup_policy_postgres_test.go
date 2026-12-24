package database_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
)

// Every tenant goes on taking people in as it did before the two settings
// were told apart.
func TestSignupPolicyMigrationKeepsWhatEachTenantDid(t *testing.T) {
	db := setup(t)
	sql, err := os.ReadFile("migrations/073_signup_policy.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	defer tx.Rollback()

	for before, want := range map[string][2]string{
		`{}`: {"closed", "any"},
		`{"signup_mode":"","allowed_domains":null}`:                     {"closed", "any"},
		`{"signup_mode":"invite_only","allowed_domains":["a.example"]}`: {"closed", "domains"},
		`{"signup_mode":"open","allowed_domains":[]}`:                   {"open", "any"},
		`{"signup_mode":"open","allowed_domains":[""]}`:                 {"open", "any"},
		`{"signup_mode":"open","allowed_domains":["a.example"]}`:        {"domains", "domains"},
		// Saved by the new version already.
		`{"signup_mode":"domains","invite_scope":"any","allowed_domains":["a.example"]}`: {"domains", "any"},
	} {
		id := uuid.New()
		if err := tx.Exec("INSERT INTO tenants (id, name, slug, settings) VALUES (?, ?, ?, ?::jsonb)", id, "policy", "policy-"+id.String(), before).Error; err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := tx.Exec(string(sql)).Error; err != nil {
				t.Fatal(err)
			}
		}
		var stored string
		if err := tx.Raw("SELECT settings::text FROM tenants WHERE id = ?", id).Scan(&stored).Error; err != nil {
			t.Fatal(err)
		}
		var got struct {
			SignupMode  string `json:"signup_mode"`
			InviteScope string `json:"invite_scope"`
		}
		if err := json.Unmarshal([]byte(stored), &got); err != nil || got.SignupMode != want[0] || got.InviteScope != want[1] {
			t.Errorf("%s became %s (%v), want %v", before, stored, err, want)
		}
	}
}
