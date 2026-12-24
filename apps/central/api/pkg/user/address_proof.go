package user

import (
	"fmt"
	"maps"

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

// NeedsNewPassword reports whether a link that only proves the address must
// lead to a new password first: nobody proved the address before, and the
// account already has a way in that whoever used it until now knows or holds.
// Proving the address alone would leave them that way in.
func (p *AddressProofs) NeedsNewPassword(u *User) (bool, error) {
	if u.EmailVerified {
		return false, nil
	}
	if u.PasswordHash != "" {
		return true, nil
	}
	return p.InUse(u.ID)
}

// handedOut ends, for one account, what lets someone act in it or for it
// without its password: the ways in added to it, unused sign-in tickets, and
// what its former user let applications do.
var handedOut = []string{
	`DELETE FROM user_passkeys WHERE user_id = ?`,
	`DELETE FROM user_identities WHERE user_id = ?`,
	`DELETE FROM sign_in_tickets WHERE user_id = ?`,
	`DELETE FROM approval_requests WHERE user_id = ?`,
	`UPDATE delegation_grants SET revoked_at = now() WHERE user_id = ? AND revoked_at IS NULL`,
}

// ClaimByReset marks the address proved by a password reset and, when it was
// not proved before, takes away in the same step everything its former user
// left: ways in, tickets, delegations, approvals, and the second factor, which
// only that user could answer. The caller has replaced the password and ended
// the account's sessions. An address already proved keeps everything.
func (p *AddressProofs) ClaimByReset(account uuid.UUID) error {
	return p.claim(account, nil)
}

// ClaimByLink does what ClaimByReset does for a mailed link that chooses no
// password: a password set before the proof goes too. The person signs in with
// a mailed link, or sets a password by a reset. The caller has ended the
// account's sessions.
func (p *AddressProofs) ClaimByLink(account uuid.UUID) error {
	return p.claim(account, map[string]any{"password_hash": ""})
}

func (p *AddressProofs) claim(account uuid.UUID, also map[string]any) error {
	changes := map[string]any{
		"email_verified": true,
		"totp_enabled":   false, "totp_secret": nil, "totp_verified_at": nil, "totp_last_step": nil, "recovery_codes": nil,
	}
	maps.Copy(changes, also)
	return p.db.Transaction(func(tx *gorm.DB) error {
		first := tx.Model(&User{}).Where("id = ? AND NOT email_verified", account).Updates(changes)
		if first.Error != nil {
			return fmt.Errorf("failed to mark the address proved: %w", first.Error)
		}
		if first.RowsAffected == 0 {
			return nil
		}
		for _, statement := range handedOut {
			if err := tx.Exec(statement, account).Error; err != nil {
				return fmt.Errorf("failed to clear what the account had handed out: %w", err)
			}
		}
		return nil
	})
}
