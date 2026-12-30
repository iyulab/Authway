// Package sessiongrant remembers in which login session each grant was made.
//
// The authorization server ends the tokens of a consent that is named by its
// id, and names the consents of a user on request — but only those the user was
// asked for. One it remembered is on no list, nor is a login session all of
// whose consents were remembered (measured against v26.2.0). What signing out
// ends is found here instead.
package sessiongrant

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Grant is a consent whose tokens may still work.
type Grant struct {
	// ConsentID is the authorization server's id of the consent.
	ConsentID string `gorm:"primaryKey"`
	// SessionID is the login session it was given in. It stays when the
	// session has ended.
	SessionID string
	// BrowserID is the browser the session was opened in, "" when unknown.
	BrowserID string
	UserID    uuid.UUID `gorm:"type:uuid"`
	ClientID  string
	// EndsAt is when the last of its tokens has run out and its session is over.
	EndsAt time.Time
}

// TableName names Grant's table.
func (Grant) TableName() string { return "session_grants" }

// Store keeps the grants.
type Store struct{ db *gorm.DB }

// NewStore returns a Store.
func NewStore(db *gorm.DB) *Store { return &Store{db: db} }

// Record notes a grant whose tokens are about to be issued, or issued anew.
func (s *Store) Record(ctx context.Context, g Grant) error {
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "consent_id"}},
		DoUpdates: clause.Assignments(map[string]any{
			"ends_at": gorm.Expr("excluded.ends_at"),
			// A browser once known stays known.
			"browser_id": gorm.Expr("COALESCE(NULLIF(excluded.browser_id, ''), session_grants.browser_id)"),
		}),
	}).Create(&g).Error
	if err != nil {
		return fmt.Errorf("record a session's grant: %w", err)
	}
	return nil
}

// Of returns the grants of a user that may still have tokens or a session. A subject that is
// not an account has none.
func (s *Store) Of(ctx context.Context, subject string) ([]Grant, error) {
	userID, err := uuid.Parse(subject)
	if err != nil {
		return nil, nil
	}
	var grants []Grant
	if err := s.db.WithContext(ctx).Where("user_id = ? AND ends_at > now()", userID).Order("consent_id").Find(&grants).Error; err != nil {
		return nil, fmt.Errorf("read a user's session grants: %w", err)
	}
	return grants, nil
}

// Forget removes grants whose tokens have been ended.
func (s *Store) Forget(ctx context.Context, consentIDs []string) error {
	if len(consentIDs) == 0 {
		return nil
	}
	if err := s.db.WithContext(ctx).Where("consent_id IN ?", consentIDs).Delete(&Grant{}).Error; err != nil {
		return fmt.Errorf("forget session grants: %w", err)
	}
	return nil
}

// PurgeEnded removes the grants of which nothing is left.
func (s *Store) PurgeEnded() (int64, error) {
	done := s.db.Where("ends_at <= now()").Delete(&Grant{})
	return done.RowsAffected, done.Error
}
