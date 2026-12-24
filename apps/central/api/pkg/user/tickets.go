package user

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"authway/apps/central/api/pkg/tokenhash"
)

// TicketLifetime is how long a sign-in ticket can be used after it is issued.
const TicketLifetime = 2 * time.Minute

// ErrTicketNotValid refuses a ticket that is unknown, used, expired, or for
// another client: one answer for all of them.
var ErrTicketNotValid = errors.New("the sign-in ticket is not valid")

// Tickets issues and redeems sign-in tickets: single-use, short-lived secrets
// that sign one account in to one client. A ticket is returned once and
// stored only as a hash.
type Tickets struct {
	db  *gorm.DB
	now func() time.Time
}

func NewTickets(db *gorm.DB) *Tickets {
	return &Tickets{db: db, now: time.Now}
}

// Issue returns a new ticket for userID at clientID.
func (t *Tickets) Issue(userID uuid.UUID, clientID string) (string, time.Time, error) {
	secret, err := tokenhash.Generate()
	if err != nil {
		return "", time.Time{}, err
	}
	now := t.now()
	row := &SignInTicket{
		ID:        uuid.New(),
		UserID:    userID,
		ClientID:  clientID,
		TokenHash: tokenhash.Hash(secret),
		ExpiresAt: now.Add(TicketLifetime),
		CreatedAt: now,
	}
	if err := t.db.Create(row).Error; err != nil {
		return "", time.Time{}, fmt.Errorf("failed to issue a sign-in ticket: %w", err)
	}
	return secret, row.ExpiresAt, nil
}

// Find returns a ticket that can still be used, without using it.
func (t *Tickets) Find(ticket string) (*SignInTicket, error) {
	if ticket == "" {
		return nil, ErrTicketNotValid
	}
	var found []SignInTicket
	if err := t.db.Where("token_hash = ? AND used_at IS NULL AND expires_at > ?", tokenhash.Hash(ticket), t.now()).
		Limit(1).Find(&found).Error; err != nil {
		return nil, fmt.Errorf("failed to read a sign-in ticket: %w", err)
	}
	if len(found) == 0 {
		return nil, ErrTicketNotValid
	}
	return &found[0], nil
}

// Use uses up the ticket Find returned: of two uses one wins.
func (t *Tickets) Use(id, userID uuid.UUID, clientID string) error {
	now := t.now()
	res := t.db.Exec(`UPDATE sign_in_tickets SET used_at = ?
		WHERE id = ? AND user_id = ? AND client_id = ? AND used_at IS NULL AND expires_at > ?`, now, id, userID, clientID, now)
	if res.Error != nil {
		return fmt.Errorf("failed to use a sign-in ticket: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrTicketNotValid
	}
	return nil
}

// Redeem uses ticket at clientID and returns the account it signs in. It is
// used in the statement that checks it, so of two presentations one wins. A
// ticket presented at another client is refused and not used up.
func (t *Tickets) Redeem(ticket, clientID string) (uuid.UUID, error) {
	if ticket == "" {
		return uuid.Nil, ErrTicketNotValid
	}
	var used SignInTicket
	now := t.now()
	res := t.db.Raw(`UPDATE sign_in_tickets SET used_at = ?
		WHERE token_hash = ? AND client_id = ? AND used_at IS NULL AND expires_at > ?
		RETURNING id, user_id`, now, tokenhash.Hash(ticket), clientID, now).Scan(&used)
	if res.Error != nil {
		return uuid.Nil, fmt.Errorf("failed to redeem a sign-in ticket: %w", res.Error)
	}
	if res.RowsAffected == 0 || used.UserID == uuid.Nil {
		return uuid.Nil, ErrTicketNotValid
	}
	return used.UserID, nil
}
