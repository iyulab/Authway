// Package notice tells the owner of an account when how the account signs in
// changes — a password set or changed, a passkey added or removed, a second
// factor turned on or off, a provider account connected or disconnected — so a
// change the owner did not make is seen, not only recorded.
//
// The audit log is the one place every such change passes through, so the
// notice listens there, as webhooks do: a notice goes out for exactly the
// changes that are recorded as made, and for no other.
package notice

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/email"
	"authway/apps/central/api/pkg/user"
)

// Mailer sends the notice. It is the mail service.
type Mailer interface {
	SendSignInChangeEmail(toEmail, locale, organization string, change email.SignInChange, provider string, at time.Time) error
}

// Accounts reads the account a change was made to.
type Accounts interface {
	GetByID(id uuid.UUID) (*user.User, error)
}

// Limiter counts hits in a window: the store that counts the rate limits.
type Limiter interface {
	Hit(ctx context.Context, key string, window time.Duration) (int64, error)
}

// PerAccountPerHour is how many notices one account is sent in an hour. A
// change that repeats — a passkey added and removed in a loop — does not turn
// the owner's inbox into the way to reach them.
const PerAccountPerHour = 10

// changes maps what the audit log records to what the notice says.
var changes = map[audit.AuditAction]email.SignInChange{
	audit.ActionUserPasswordChanged:   email.ChangePasswordChanged,
	audit.ActionUserPasswordReset:     email.ChangePasswordReset,
	audit.ActionUserPasskeyAdded:      email.ChangePasskeyAdded,
	audit.ActionUserPasskeyRemoved:    email.ChangePasskeyRemoved,
	audit.ActionUserPasskeyRevoked:    email.ChangePasskeyRemoved,
	audit.ActionUserMFAEnabled:        email.ChangeTwoStepOn,
	audit.ActionUserMFADisabled:       email.ChangeTwoStepOff,
	audit.ActionUserMFAReset:          email.ChangeTwoStepOff,
	audit.ActionUserConnectionAdded:   email.ChangeConnectionAdded,
	audit.ActionUserConnectionRemoved: email.ChangeConnectionRemoved,
	audit.ActionUserEmailVerified:     email.ChangeEarlierWaysRemoved,
}

// FromAudit returns a function that sends the notice, if any, for an audit
// entry that has been recorded. Subscribe it to the audit service. It sends
// only for a change that succeeded, to an account that exists in the tenant of
// the entry, is a person's, is not suspended and has an address it has verified — an address
// nobody has proved is theirs is not written to on an account's say-so.
// organization names a tenant for the message; the notice is sent in the
// language of the request that made the change.
func FromAudit(mailer Mailer, accounts Accounts, organization func(uuid.UUID) string, limit Limiter, logger *zap.Logger) func(audit.AuditLog) {
	return func(entry audit.AuditLog) {
		change, ok := changes[entry.Action]
		if !ok || !entry.Success || entry.TenantID == uuid.Nil {
			return
		}
		id, err := uuid.Parse(entry.ResourceID)
		if err != nil {
			return
		}
		details := detailsOf(entry)
		if change == email.ChangeEarlierWaysRemoved && details[audit.DetailEarlierWaysRemoved] != true {
			return // the address was proved, and nothing else changed
		}
		if change == email.ChangePasswordChanged && details["first_password"] == true {
			change = email.ChangePasswordAdded
		}
		provider, _ := details["provider"].(string)

		account, err := accounts.GetByID(id)
		if err != nil || account == nil || account.TenantID != entry.TenantID || !account.Active || !account.IsPerson() || !account.EmailVerified || account.Email == "" {
			return
		}
		if limit != nil {
			hits, err := limit.Hit(context.Background(), "ratelimit:signinchange:"+account.ID.String(), time.Hour)
			if err == nil && hits > PerAccountPerHour {
				logger.Warn("Not telling an account of another change in how it signs in: it has been told of too many this hour",
					zap.String("user_id", account.ID.String()), zap.String("action", string(entry.Action)))
				return
			}
		}
		at := entry.CreatedAt
		if at.IsZero() {
			at = time.Now()
		}
		if err := mailer.SendSignInChangeEmail(account.Email, entry.Locale, organization(entry.TenantID), change, provider, at); err != nil {
			// The change stands; only the notice is lost, and the audit log has the change.
			logger.Warn("A change in how an account signs in could not be told to its owner",
				zap.String("user_id", account.ID.String()), zap.String("action", string(entry.Action)), zap.Error(err))
		}
	}
}

func detailsOf(entry audit.AuditLog) map[string]any {
	var out map[string]any
	if err := json.Unmarshal([]byte(entry.Details), &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}
