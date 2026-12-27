package user

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"authway/apps/central/api/pkg/emailaddr"
)

// AddressProposedFor is how long an address an administrator proposed waits
// for the account's person.
const AddressProposedFor = 7 * 24 * time.Hour

// ErrHeldWithUndo refuses to free an address whose mailbox can still undo the
// change: that is the person's protection, and not an administrator's to end.
var ErrHeldWithUndo = errors.New("the address can still undo the change")

// ProposedAddress is the address an administrator would have an account move
// to. It says nothing about who has the address, and only the account's person
// can make the change.
type ProposedAddress struct {
	UserID    uuid.UUID `gorm:"type:uuid;primaryKey"`
	TenantID  uuid.UUID `gorm:"type:uuid;not null"`
	FromEmail string    `gorm:"not null"`
	Email     string    `gorm:"not null"`
	ExpiresAt time.Time `gorm:"not null"`
}

func (ProposedAddress) TableName() string { return "proposed_addresses" }

// Propose keeps to as the address the account should move to from from, in the
// place of one proposed before. ErrAddressMoved when the account is not a
// person's at a proved from.
func (a *Addresses) Propose(account uuid.UUID, from, to string) (*ProposedAddress, error) {
	proposed := &ProposedAddress{UserID: account, FromEmail: from, Email: emailaddr.Normalize(to), ExpiresAt: time.Now().UTC().Add(AddressProposedFor)}
	err := a.db.Transaction(func(tx *gorm.DB) error {
		u, err := lockedAccount(tx, account)
		if err != nil {
			return err
		}
		if u.Email != from || !u.EmailVerified || !u.IsPerson() {
			return ErrAddressMoved
		}
		proposed.TenantID = u.TenantID
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, UpdateAll: true}).Create(proposed).Error
	})
	if err != nil {
		if errors.Is(err, ErrAddressMoved) {
			return nil, err
		}
		return nil, fmt.Errorf("failed to propose an address: %w", err)
	}
	return proposed, nil
}

// Proposed returns the address proposed for the account as it is, nil when
// none waits.
func (a *Addresses) Proposed(u *User) (*ProposedAddress, error) { return proposedFor(a.db, u) }

func proposedFor(db *gorm.DB, u *User) (*ProposedAddress, error) {
	var found []ProposedAddress
	if err := db.Where("user_id = ? AND from_email = ? AND expires_at > ?", u.ID, u.Email, time.Now()).Limit(1).Find(&found).Error; err != nil {
		return nil, fmt.Errorf("failed to look for a proposed address: %w", err)
	}
	if len(found) == 0 {
		return nil, nil
	}
	return &found[0], nil
}

// WithdrawProposed forgets the address proposed for the account, and reports
// whether there was one.
func (a *Addresses) WithdrawProposed(account uuid.UUID) (bool, error) {
	done := a.db.Exec(`DELETE FROM proposed_addresses WHERE user_id = ?`, account)
	return done.RowsAffected > 0, done.Error
}

// Set gives an account a program operates the address to, unproved as at its
// creation: there is nobody to ask. The address it had is free at once. It
// returns that address; ErrAddressMoved for any other kind of account.
func (a *Addresses) Set(account uuid.UUID, to string) (from string, err error) {
	to = emailaddr.Normalize(to)
	err = a.db.Transaction(func(tx *gorm.DB) error {
		u, err := lockedAccount(tx, account)
		if err != nil {
			return err
		}
		if !u.IsAutomation() {
			return ErrAddressMoved
		}
		from = u.Email
		if err := tx.Exec(`UPDATE users SET email = ?, email_verified = false, updated_at = now() WHERE id = ?`, to, u.ID).Error; err != nil {
			return err
		}
		// Looked for last, as in Move.
		if holder, err := HeldBy(tx, u.TenantID, to); err != nil {
			return err
		} else if holder != uuid.Nil {
			return ErrAddressTaken
		}
		return voidMailed(tx, u.TenantID, u.ID, from)
	})
	switch {
	case err == nil:
		return from, nil
	case violatesUnique(err):
		return "", ErrAddressTaken
	case errors.Is(err, ErrAddressMoved), errors.Is(err, ErrAddressTaken):
		return "", err
	}
	return "", fmt.Errorf("failed to set the address of an account: %w", err)
}

// HeldFor returns the addresses held for the account, the latest first.
func (a *Addresses) HeldFor(account uuid.UUID) ([]HeldAddress, error) {
	held := []HeldAddress{}
	if err := a.db.Where("user_id = ? AND held_until > ?", account, time.Now()).Order("changed_at DESC").Find(&held).Error; err != nil {
		return nil, fmt.Errorf("failed to look for the addresses held for an account: %w", err)
	}
	return held, nil
}

// Release frees an address held for the account, and returns it.
// ErrNoSuchChange when it is not held for it, ErrHeldWithUndo when its mailbox
// can undo the change.
func (a *Addresses) Release(account, id uuid.UUID) (string, error) {
	var held []HeldAddress
	if err := a.db.Where("id = ? AND user_id = ? AND held_until > ?", id, account, time.Now()).Limit(1).Find(&held).Error; err != nil {
		return "", fmt.Errorf("failed to look for a held address: %w", err)
	}
	if len(held) == 0 {
		return "", ErrNoSuchChange
	}
	if held[0].Undoable() {
		return "", ErrHeldWithUndo
	}
	// Free from now on, by the clock that asks whether it is held; the row stays
	// for the mail that has yet to go out.
	if err := a.db.Exec(`UPDATE held_addresses SET held_until = ? WHERE id = ?`, time.Now(), held[0].ID).Error; err != nil {
		return "", fmt.Errorf("failed to free a held address: %w", err)
	}
	return held[0].Email, nil
}
