package user

import (
	"errors"
	"fmt"
	"time"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/crypto"
	"authway/apps/central/api/pkg/emailaddr"
	"authway/apps/central/api/pkg/tokenhash"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
)

// AddressHeldFor is how long the address an account moved away from stays the
// account's: nobody else can have it, and its mailbox can undo the change.
const AddressHeldFor = 7 * 24 * time.Hour

// undoneBefore is how long before a change what was added to the account goes
// with it when it is undone: whoever moves an account that is not theirs may
// give themselves a way in first.
const undoneBefore = 7 * 24 * time.Hour

var (
	// ErrAddressHeld refuses an account for an address another one moved away
	// from lately.
	ErrAddressHeld = apierror.NewPublic("this address belonged to an account until lately; it is free a week after the account moved away")
	// ErrAddressTaken refuses to move an account to an address that is not free.
	ErrAddressTaken = errors.New("another account of the tenant has this address, or had it until lately")
	// ErrAddressMoved refuses a change begun at an address the account no
	// longer has, or that nobody has proved: its mailbox has yet to say whose
	// the account is.
	ErrAddressMoved = errors.New("the account's address changed since this was begun")
	// ErrNoSuchChange is an undo of a change that cannot be undone: undone
	// already, too long ago, or never made.
	ErrNoSuchChange = errors.New("there is no change to undo")
	// ErrResetOver refuses a password for a reset that was used or withdrawn.
	ErrResetOver = errors.New("the password reset is over")
)

// HeldAddress is an address an account moved away from.
type HeldAddress struct {
	ID       uuid.UUID `gorm:"type:uuid;primaryKey"`
	TenantID uuid.UUID `gorm:"type:uuid;not null"`
	UserID   uuid.UUID `gorm:"type:uuid;not null"`
	Email    string    `gorm:"not null"`
	// UndoTokenHash finds the change its mailbox can undo; nil when an
	// administrator had proposed the change, which has no undo.
	UndoTokenHash *string
	// UndoToken is the token itself, sealed, until its mail has gone out; the
	// mail is worded in Locale and due at TellAfter, nil once it went.
	UndoToken *string
	Locale    string
	TellAfter *time.Time
	ChangedAt time.Time `gorm:"not null"`
	HeldUntil time.Time `gorm:"not null"`
}

func (HeldAddress) TableName() string { return "held_addresses" }

// Undoable reports whether the address's mailbox can undo the change.
func (h HeldAddress) Undoable() bool { return h.UndoTokenHash != nil }

// HeldBy returns the account the address is held for in the tenant, uuid.Nil
// when it is not held.
func HeldBy(db *gorm.DB, tenantID uuid.UUID, email string) (uuid.UUID, error) {
	var held []HeldAddress
	if err := db.Where("tenant_id = ? AND email = ? AND held_until > ?", tenantID, emailaddr.Normalize(email), time.Now()).Limit(1).Find(&held).Error; err != nil {
		return uuid.Nil, fmt.Errorf("failed to look for a held address: %w", err)
	}
	if len(held) == 0 {
		return uuid.Nil, nil
	}
	return held[0].UserID, nil
}

// RefuseHeld is ErrAddressHeld when the address is held in the tenant.
func RefuseHeld(db *gorm.DB, tenantID uuid.UUID, email string) error {
	holder, err := HeldBy(db, tenantID, email)
	if err == nil && holder != uuid.Nil {
		return ErrAddressHeld
	}
	return err
}

// Addresses moves accounts from one address to another, and back.
type Addresses struct {
	db   *gorm.DB
	seal crypto.Cipher
}

// NewAddresses returns an Addresses over db; seal keeps the tokens of mails
// that have yet to go out.
func NewAddresses(db *gorm.DB, seal crypto.Cipher) *Addresses { return &Addresses{db, seal} }

// Holder is HeldBy.
func (a *Addresses) Holder(tenantID uuid.UUID, email string) (uuid.UUID, error) {
	return HeldBy(a.db, tenantID, email)
}

// Moved is a change that was made.
type Moved struct {
	// From is the address the account left, held until Until.
	From      string
	At, Until time.Time
	// UndoToken undoes the change, given to the mailbox of From. It is empty
	// when an administrator had proposed the change.
	UndoToken string
}

// Move gives the account admitted, as it was when the request was let in, the
// address to, which its person has just proved, and holds the one it had. Another
// address or password since then refuses it: whoever sent the request is out. What was mailed to the old address
// stops working, and what waits for a person to come in with the new one is
// over: they are in. The mail that tells the old address, in locale, waits for
// NextToTell; it lets the address undo the change, unless an administrator had
// proposed it: then both agreed. Without mayChoose, only an address an
// administrator proposes will do.
func (a *Addresses) Move(admitted *User, to, locale string, mayChoose bool) (*Moved, error) {
	from := admitted.Email
	to = emailaddr.Normalize(to)
	now := time.Now().UTC()
	moved := &Moved{From: from, At: now, Until: now.Add(AddressHeldFor)}
	err := a.db.Transaction(func(tx *gorm.DB) error {
		u, err := lockedAccount(tx, admitted.ID)
		if err != nil {
			return err
		}
		if u.CredentialState() != admitted.CredentialState() || !u.EmailVerified || !u.Active || !u.IsPerson() {
			return ErrAddressMoved
		}
		if err := tx.Exec(`DELETE FROM held_addresses WHERE tenant_id = ? AND email IN (?, ?) AND held_until <= ?`, u.TenantID, from, to, now).Error; err != nil {
			return err
		}
		held := HeldAddress{ID: uuid.New(), TenantID: u.TenantID, UserID: u.ID, Email: from, Locale: locale, ChangedAt: now, TellAfter: &now, HeldUntil: moved.Until}
		// Taken, so that a proposal withdrawn at this moment either stands here or
		// was withdrawn before.
		agreed := tx.Exec(`DELETE FROM proposed_addresses WHERE user_id = ? AND from_email = ? AND email = ? AND expires_at > ?`, u.ID, from, to, now)
		if agreed.Error != nil {
			return agreed.Error
		}
		if agreed.RowsAffected == 0 {
			if !mayChoose {
				return ErrAddressMoved
			}
			if moved.UndoToken, err = tokenhash.Generate(); err != nil {
				return err
			}
			sealed, err := a.seal.Encrypt(moved.UndoToken)
			if err != nil {
				return err
			}
			hash := tokenhash.Hash(moved.UndoToken)
			held.UndoTokenHash, held.UndoToken = &hash, &sealed
		}
		if err := tx.Exec(`DELETE FROM proposed_addresses WHERE user_id = ?`, u.ID).Error; err != nil {
			return err
		}
		if err := tx.Create(&held).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE users SET email = ?, email_verified = true, updated_at = now() WHERE id = ?`, to, u.ID).Error; err != nil {
			return err
		}
		// Looked for last: the update waits for whoever is leaving this very
		// address, and by then it is held for them.
		if holder, err := HeldBy(tx, u.TenantID, to); err != nil {
			return err
		} else if holder != uuid.Nil {
			return ErrAddressTaken
		}
		// A console role an invitation carried is not given this way: the
		// account was somebody's before it had the address.
		for _, closed := range []struct {
			what string
			with []any
		}{
			{`UPDATE invitations SET status = 'accepted', accepted_at = now(), accepted_user_id = ?, updated_at = now()
				WHERE tenant_id = ? AND email = ? AND status = 'pending'`, []any{u.ID, u.TenantID, to}},
			{`UPDATE signup_requests SET status = 'approved', answered_at = now()
				WHERE tenant_id = ? AND email = ? AND status = 'waiting'`, []any{u.TenantID, to}},
		} {
			if err := tx.Exec(closed.what, closed.with...).Error; err != nil {
				return err
			}
		}
		return voidMailed(tx, u.TenantID, u.ID, from)
	})
	switch {
	case err == nil:
		return moved, nil
	case violatesUnique(err):
		return nil, ErrAddressTaken
	case errors.Is(err, ErrAddressMoved), errors.Is(err, ErrAddressTaken), errors.Is(err, ErrUserNotFound):
		return nil, err
	}
	return nil, fmt.Errorf("failed to move an account to another address: %w", err)
}

// Told is an old address that has yet to hear that its account moved away.
type Told struct {
	ID       uuid.UUID
	TenantID uuid.UUID
	Address  string
	Locale   string
	// UndoToken is what its mail undoes the change with, empty when it cannot.
	UndoToken string
	At, Until time.Time
}

// NextToTell returns an old address whose mail is due, nil when none is. It is
// due again later, each time after longer, until HasBeenTold.
func (a *Addresses) NextToTell() (*Told, error) {
	var due []HeldAddress
	if err := a.db.Raw(`UPDATE held_addresses SET tell_after = now() + GREATEST(interval '1 minute', now() - changed_at)
		WHERE id = (SELECT id FROM held_addresses WHERE tell_after <= now() AND changed_at > ?
			ORDER BY tell_after LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING *`, time.Now().Add(-AddressHeldFor)).Scan(&due).Error; err != nil {
		return nil, fmt.Errorf("failed to look for an address to tell: %w", err)
	}
	if len(due) == 0 {
		return nil, nil
	}
	h := due[0]
	token := ""
	if h.UndoToken != nil {
		var err error
		if token, err = a.seal.Decrypt(*h.UndoToken); err != nil {
			return nil, fmt.Errorf("failed to open the token of a held address: %w", err)
		}
	}
	return &Told{ID: h.ID, TenantID: h.TenantID, Address: h.Email, Locale: h.Locale, UndoToken: token, At: h.ChangedAt, Until: h.HeldUntil}, nil
}

// HasBeenTold notes that the mail went out, and forgets its token.
func (a *Addresses) HasBeenTold(id uuid.UUID) error {
	return a.db.Exec(`UPDATE held_addresses SET undo_token = NULL, tell_after = NULL WHERE id = ?`, id).Error
}

// UndoneBy returns the account whose change the token undoes; ErrNoSuchChange
// when there is none. It changes nothing.
func (a *Addresses) UndoneBy(token string) (uuid.UUID, error) {
	held, err := undoable(a.db, token)
	if err != nil {
		return uuid.Nil, err
	}
	return held.UserID, nil
}

// Undo gives the account the address back whose mailbox holds token, and takes
// away what whoever moved it may have left: the password, the passkeys,
// provider accounts and second factor added since or shortly before, and what
// lets a program act for the account. Changes made after it are undone with it.
// It returns the account as it is now, and the address it left. The caller ends
// the account's sessions, before and after.
func (a *Addresses) Undo(token string) (account *User, left string, err error) {
	err = a.db.Transaction(func(tx *gorm.DB) error {
		held, err := undoable(tx, token)
		if err != nil {
			return err
		}
		u, err := lockedAccount(tx, held.UserID)
		if err != nil {
			return err
		}
		// Asked again under the lock: another undo may have gone first.
		if held, err = undoable(tx, token); err != nil {
			return err
		}
		left = u.Email
		since := held.ChangedAt.Add(-undoneBefore)
		for _, step := range []struct {
			what string
			with []any
		}{
			{`DELETE FROM held_addresses WHERE user_id = ? AND changed_at >= ?`, []any{u.ID, held.ChangedAt}},
			{`DELETE FROM proposed_addresses WHERE user_id = ?`, []any{u.ID}},
			{`UPDATE users SET email = ?, email_verified = true, password_hash = '', updated_at = now() WHERE id = ?`, []any{held.Email, u.ID}},
			{`UPDATE users SET totp_enabled = false, totp_secret = NULL, totp_verified_at = NULL, totp_last_step = NULL, recovery_codes = NULL
				WHERE id = ? AND (NOT totp_enabled OR totp_verified_at >= ?)`, []any{u.ID, since}},
			{`DELETE FROM user_passkeys WHERE user_id = ? AND created_at >= ?`, []any{u.ID, since}},
			{`DELETE FROM user_identities WHERE user_id = ? AND linked_at >= ?`, []any{u.ID, since}},
			{`DELETE FROM sign_in_tickets WHERE user_id = ?`, []any{u.ID}},
			{`DELETE FROM approval_requests WHERE user_id = ?`, []any{u.ID}},
			{`UPDATE delegation_grants SET revoked_at = now() WHERE user_id = ? AND created_at >= ? AND revoked_at IS NULL`, []any{u.ID, since}},
		} {
			if err := tx.Exec(step.what, step.with...).Error; err != nil {
				return err
			}
		}
		if err := voidMailed(tx, u.TenantID, u.ID, left); err != nil {
			return err
		}
		account, err = lockedAccount(tx, u.ID)
		return err
	})
	if err != nil && !errors.Is(err, ErrNoSuchChange) {
		err = fmt.Errorf("failed to undo a change of address: %w", err)
	}
	return account, left, err
}

// PurgeHeld removes the addresses held and proposed whose time is up. One that
// was freed early stays until it has been told.
func (a *Addresses) PurgeHeld() (int64, error) {
	now := time.Now()
	if err := a.db.Exec(`DELETE FROM proposed_addresses WHERE expires_at <= ?`, now).Error; err != nil {
		return 0, err
	}
	done := a.db.Exec(`DELETE FROM held_addresses WHERE held_until <= ? AND (tell_after IS NULL OR changed_at <= ?)`, now, now.Add(-AddressHeldFor))
	return done.RowsAffected, done.Error
}

func undoable(db *gorm.DB, token string) (*HeldAddress, error) {
	var held []HeldAddress
	if err := db.Where("undo_token_hash = ? AND held_until > ?", tokenhash.Hash(token), time.Now()).Limit(1).Find(&held).Error; err != nil {
		return nil, fmt.Errorf("failed to look for a change of address: %w", err)
	}
	if len(held) == 0 {
		return nil, ErrNoSuchChange
	}
	return &held[0], nil
}

// lockedAccount reads the account and holds it until the transaction ends.
func lockedAccount(tx *gorm.DB, account uuid.UUID) (*User, error) {
	if err := lockAccount(tx, account); err != nil {
		return nil, err
	}
	var u User
	if err := tx.Where("id = ?", account).First(&u).Error; err != nil {
		return nil, err
	}
	return &u, nil
}

// voidMailed ends what was mailed to an address the account no longer has:
// sign-in links and their codes, password resets and verification links.
func voidMailed(tx *gorm.DB, tenantID, account uuid.UUID, address string) error {
	for _, step := range []struct {
		what string
		with []any
	}{
		{`UPDATE magic_link_tokens SET used_at = now() WHERE tenant_id = ? AND email = ? AND used_at IS NULL`, []any{tenantID, address}},
		{`DELETE FROM password_resets WHERE user_id = ?`, []any{account}},
		{`DELETE FROM email_verifications WHERE user_id = ?`, []any{account}},
	} {
		if err := tx.Exec(step.what, step.with...).Error; err != nil {
			return err
		}
	}
	return nil
}

func violatesUnique(err error) bool {
	var refused *pgconn.PgError
	return errors.As(err, &refused) && refused.Code == uniqueViolation
}
