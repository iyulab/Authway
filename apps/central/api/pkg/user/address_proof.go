package user

import (
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// AddressProofs settles what an account nobody had proved the address of keeps
// when its mailbox proves it. Whoever used the account before may be someone
// else than the owner of the mailbox.
type AddressProofs struct{ db *gorm.DB }

func NewAddressProofs(db *gorm.DB) *AddressProofs { return &AddressProofs{db} }

// credentialTables hold the ways in, other than the password, that a signed-in
// person adds to an account.
var credentialTables = []string{"user_passkeys", "user_identities"}

// InUse reports whether the account has a passkey or a provider account: then
// someone signs in to it already, and connects another way from inside.
func (p *AddressProofs) InUse(account uuid.UUID) (bool, error) {
	for _, table := range credentialTables {
		var n int64
		if err := p.db.Table(table).Where("user_id = ?", account).Count(&n).Error; err != nil {
			return false, fmt.Errorf("failed to count %s: %w", table, err)
		}
		if n > 0 {
			return true, nil
		}
	}
	return false, nil
}

// ClaimByReset marks the address proved by a password reset and, when it was
// not proved before, removes every passkey and provider account added until
// then, in one step. The caller has replaced the password and ended the
// account's sessions. An address already proved keeps everything.
func (p *AddressProofs) ClaimByReset(account uuid.UUID) error {
	return p.db.Transaction(func(tx *gorm.DB) error {
		first := tx.Model(&User{}).Where("id = ? AND NOT email_verified", account).Update("email_verified", true)
		if first.Error != nil {
			return fmt.Errorf("failed to mark the address proved: %w", first.Error)
		}
		if first.RowsAffected == 0 {
			return nil
		}
		for _, table := range credentialTables {
			if err := tx.Exec("DELETE FROM "+table+" WHERE user_id = ?", account).Error; err != nil {
				return fmt.Errorf("failed to clear %s: %w", table, err)
			}
		}
		return nil
	})
}
