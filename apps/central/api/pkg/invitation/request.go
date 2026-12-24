package invitation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/emailaddr"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// requestWaits is how long a request waits for an answer.
	requestWaits = 30 * 24 * time.Hour
	// refusalStands is how long a refused address makes no new request.
	refusalStands = 30 * 24 * time.Hour
	// maxWaitingRequests is how many requests may wait in one tenant.
	maxWaitingRequests = 1000
	// tellEvery is the least time between two mails that requests wait.
	tellEvery = 24 * time.Hour
)

// The states of a request.
const (
	RequestWaiting  = "waiting"
	RequestApproved = "approved"
	RequestRefused  = "refused"
	RequestExpired  = "expired"
)

var (
	ErrRequestNotFound = apierror.NewPublic("sign-up request not found")
	// ErrRequestAnswered refuses to answer a request a second time, or one
	// that has run out.
	ErrRequestAnswered = apierror.NewPublic("the sign-up request no longer waits")
	// ErrSignupNotAllowed refuses to let in an address the tenant has stopped
	// letting sign up since it asked.
	ErrSignupNotAllowed = apierror.NewPublic("the organization no longer lets this address sign up")
)

// SignupRequest is someone who proved their address and asked for an account in
// a tenant whose administrators look at each one first (signup_approval).
type SignupRequest struct {
	ID       uuid.UUID `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	TenantID uuid.UUID `json:"tenant_id" gorm:"type:uuid;not null"`
	Email    string    `json:"email" gorm:"not null"`
	// Name is what the person's sign-in provider calls them; "" when they
	// came by a mailed link.
	Name string `json:"name" gorm:"not null"`
	// ClientID is the clients row of the application they came from.
	ClientID *uuid.UUID     `json:"-" gorm:"column:client_id;type:uuid"`
	App      *InvitationApp `json:"client,omitempty" gorm:"-"`
	// Locale is the language they read, for the mail that answers them.
	Locale     string     `json:"-" gorm:"not null"`
	Status     string     `json:"status" gorm:"not null"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	AnsweredAt *time.Time `json:"answered_at"`
}

// TableName is the table of sign-up requests.
func (SignupRequest) TableName() string { return "signup_requests" }

// SignupAsk is a request to be made. The caller has proved the address.
type SignupAsk struct {
	TenantID uuid.UUID
	Email    string
	Name     string
	// ClientID is the OAuth client_id of the application the person came from.
	ClientID string
	Locale   string
}

// NoticeSender mails those who answer requests that some wait.
type NoticeSender interface {
	SendSignupRequestsEmail(toEmail, locale, organization, link string, waiting int, full bool) error
}

// Requests keeps the sign-up requests of tenants that approve each one.
type Requests struct {
	db       *gorm.DB
	mail     NoticeSender
	logger   *zap.Logger
	screens  string
	consoles string
}

// NewRequests wires the requests. screens is the login UI's address, where the
// people page is; console the console's, "" for none.
func NewRequests(db *gorm.DB, mail NoticeSender, logger *zap.Logger, screens, console string) *Requests {
	return &Requests{db: db, mail: mail, logger: logger, screens: strings.TrimRight(screens, "/"), consoles: strings.TrimRight(console, "/")}
}

// Ask makes a request, and returns it when one was made: an address that waits
// already, was refused lately or finds no room left makes none. What the person
// is told is the same in each case.
func (r *Requests) Ask(ctx context.Context, ask SignupAsk) (*SignupRequest, error) {
	db, now := r.db.WithContext(ctx), time.Now()
	email := emailaddr.Normalize(ask.Email)
	if err := db.Model(&SignupRequest{}).
		Where("tenant_id = ? AND email = ? AND status = ? AND expires_at <= ?", ask.TenantID, email, RequestWaiting, now).
		Update("status", RequestExpired).Error; err != nil {
		return nil, fmt.Errorf("failed to end an old sign-up request: %w", err)
	}
	var refused int64
	if err := db.Model(&SignupRequest{}).
		Where("tenant_id = ? AND email = ? AND status = ? AND answered_at > ?", ask.TenantID, email, RequestRefused, now.Add(-refusalStands)).
		Count(&refused).Error; err != nil {
		return nil, fmt.Errorf("failed to look for a refusal: %w", err)
	}
	if refused > 0 {
		return nil, nil
	}
	waiting, err := r.waiting(db, ask.TenantID)
	if err != nil {
		return nil, err
	}
	if waiting >= maxWaitingRequests {
		r.logger.Warn("No room for another sign-up request", zap.String("tenant_id", ask.TenantID.String()))
		r.tell(ctx, ask.TenantID)
		return nil, nil
	}
	req := &SignupRequest{
		TenantID: ask.TenantID, Email: email, Name: shortName(ask.Name), Locale: ask.Locale,
		Status: RequestWaiting, CreatedAt: now, ExpiresAt: now.Add(requestWaits),
	}
	if ask.ClientID != "" {
		var ids []uuid.UUID
		if err := db.Table("clients").Where("tenant_id = ? AND client_id = ? AND deleted_at IS NULL", ask.TenantID, ask.ClientID).Pluck("id", &ids).Error; err != nil {
			return nil, fmt.Errorf("failed to look up the application of a sign-up request: %w", err)
		}
		if len(ids) == 1 {
			req.ClientID = &ids[0]
		}
	}
	// One waits per address (uq_signup_requests_waiting): asking again changes nothing.
	made := db.Clauses(clause.OnConflict{DoNothing: true}).Create(req)
	if made.Error != nil {
		return nil, fmt.Errorf("failed to make a sign-up request: %w", made.Error)
	}
	if made.RowsAffected == 0 {
		return nil, nil
	}
	r.tell(ctx, ask.TenantID)
	return req, nil
}

// shortName keeps a name a provider gave to what a list can show.
func shortName(name string) string {
	runes := []rune(strings.TrimSpace(name))
	return string(runes[:min(len(runes), 200)])
}

// waitingRequests are the requests of a tenant that can still be answered: not
// run out, and of an address that got no account another way.
const waitingRequests = `tenant_id = ? AND status = 'waiting' AND expires_at > now() AND NOT EXISTS (
	SELECT 1 FROM users u WHERE u.tenant_id = signup_requests.tenant_id AND u.email = signup_requests.email)`

func (r *Requests) waiting(db *gorm.DB, tenantID uuid.UUID) (int64, error) {
	var n int64
	if err := db.Model(&SignupRequest{}).Where(waitingRequests, tenantID).Count(&n).Error; err != nil {
		return 0, fmt.Errorf("failed to count sign-up requests: %w", err)
	}
	return n, nil
}

// List returns a page of the requests that wait, the oldest first, and how many
// wait in all.
func (r *Requests) List(ctx context.Context, tenantID uuid.UUID, limit, offset int) ([]SignupRequest, int64, error) {
	db := r.db.WithContext(ctx)
	total, err := r.waiting(db, tenantID)
	if err != nil {
		return nil, 0, err
	}
	reqs := []SignupRequest{}
	if err := db.Where(waitingRequests, tenantID).Order("created_at, id").Limit(limit).Offset(offset).Find(&reqs).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to list sign-up requests: %w", err)
	}
	for i := range reqs {
		r.withApp(db, &reqs[i])
	}
	return reqs, total, nil
}

// Get returns a request of the tenant in whatever state, ErrRequestNotFound for
// any other.
func (r *Requests) Get(ctx context.Context, tenantID, id uuid.UUID) (*SignupRequest, error) {
	db := r.db.WithContext(ctx)
	req, err := requestOf(db, tenantID, id)
	if err != nil {
		return nil, err
	}
	r.withApp(db, req)
	return req, nil
}

func requestOf(db *gorm.DB, tenantID, id uuid.UUID) (*SignupRequest, error) {
	var req SignupRequest
	err := db.Where("id = ? AND tenant_id = ?", id, tenantID).Take(&req).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrRequestNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read a sign-up request: %w", err)
	}
	if req.Status == RequestWaiting && !req.ExpiresAt.After(time.Now()) {
		req.Status = RequestExpired
	}
	return &req, nil
}

func (r *Requests) withApp(db *gorm.DB, req *SignupRequest) {
	if req.ClientID == nil {
		return
	}
	var app InvitationApp
	err := db.Table("clients").Where("id = ? AND deleted_at IS NULL", *req.ClientID).Select("client_id, name").Take(&app).Error
	if err == nil {
		req.App = &app
	}
}

// Refuse answers a request no. The person is not told.
func (r *Requests) Refuse(ctx context.Context, tenantID, id uuid.UUID) (*SignupRequest, error) {
	db := r.db.WithContext(ctx)
	req, err := requestOf(db, tenantID, id)
	if err != nil {
		return nil, err
	}
	if err := answer(db, req, RequestRefused); err != nil {
		return nil, err
	}
	return req, nil
}

// answer closes a request that waits, in one conditional step: of two answers
// one counts.
func answer(db *gorm.DB, req *SignupRequest, status string) error {
	now := time.Now()
	res := db.Model(&SignupRequest{}).
		Where("id = ? AND status = ? AND expires_at > ?", req.ID, RequestWaiting, now).
		Updates(map[string]any{"status": status, "answered_at": now})
	if res.Error != nil {
		return fmt.Errorf("failed to answer a sign-up request: %w", res.Error)
	}
	if res.RowsAffected != 1 {
		return ErrRequestAnswered
	}
	req.Status, req.AnsweredAt = status, &now
	return nil
}

// ExpireAndTell ends the requests that ran out, and tells the tenants whose
// requests came in after the last mail once a day has passed since it.
func (r *Requests) ExpireAndTell(ctx context.Context) error {
	db := r.db.WithContext(ctx)
	if err := db.Model(&SignupRequest{}).Where("status = ? AND expires_at <= ?", RequestWaiting, time.Now()).
		Update("status", RequestExpired).Error; err != nil {
		return fmt.Errorf("failed to end sign-up requests: %w", err)
	}
	var due []uuid.UUID
	err := db.Raw(`SELECT DISTINCT t.id FROM tenants t JOIN signup_requests r ON r.tenant_id = t.id AND r.status = 'waiting'
		WHERE t.signup_requests_told_at IS NULL OR (t.signup_requests_told_at < ? AND r.created_at > t.signup_requests_told_at)`,
		time.Now().Add(-tellEvery)).Scan(&due).Error
	if err != nil {
		return fmt.Errorf("failed to find tenants with new sign-up requests: %w", err)
	}
	for _, id := range due {
		r.tell(ctx, id)
	}
	return nil
}

// PurgeClosed removes the requests that were answered or ran out more than
// closedFor ago, which has to be longer than a refusal stands.
func (r *Requests) PurgeClosed(closedFor time.Duration) (int64, error) {
	res := r.db.Where("status <> ? AND COALESCE(answered_at, expires_at) < ?", RequestWaiting, time.Now().Add(-closedFor)).Delete(&SignupRequest{})
	if res.Error != nil {
		return 0, fmt.Errorf("failed to purge sign-up requests: %w", res.Error)
	}
	return res.RowsAffected, nil
}

// tell mails the tenant's administrators and people managers that requests
// wait, at most once in tellEvery. It is best effort: the request stands
// whether or not anybody could be told.
func (r *Requests) tell(ctx context.Context, tenantID uuid.UUID) {
	if r.mail == nil {
		return
	}
	if err := r.tellNow(ctx, tenantID); err != nil {
		r.logger.Error("Failed to tell that sign-up requests wait", zap.String("tenant_id", tenantID.String()), zap.Error(err))
	}
}

func (r *Requests) tellNow(ctx context.Context, tenantID uuid.UUID) error {
	db, now := r.db.WithContext(ctx), time.Now()
	waiting, err := r.waiting(db, tenantID)
	if err != nil || waiting == 0 {
		return err
	}
	// The one that moves the time sends.
	mine := db.Exec(`UPDATE tenants SET signup_requests_told_at = ? WHERE id = ? AND deleted_at IS NULL
		AND (signup_requests_told_at IS NULL OR signup_requests_told_at < ?)`, now, tenantID, now.Add(-tellEvery))
	if mine.Error != nil || mine.RowsAffected == 0 {
		return mine.Error
	}
	var newest struct {
		Organization, Locale string
		ClientID             string
	}
	if err := db.Raw(`SELECT t.name AS organization, r.locale, COALESCE(c.client_id, '') AS client_id
		FROM signup_requests r JOIN tenants t ON t.id = r.tenant_id LEFT JOIN clients c ON c.id = r.client_id
		WHERE r.tenant_id = ? AND r.status = 'waiting' ORDER BY r.created_at DESC LIMIT 1`, tenantID).Scan(&newest).Error; err != nil {
		return err
	}
	var to []struct {
		Email   string
		Console bool
	}
	if err := db.Raw(`SELECT email, false AS console FROM users
			WHERE tenant_id = @tenant AND people_manager AND active AND account_kind = 'person'
		UNION ALL
		SELECT u.email, true FROM console_memberships m JOIN users u ON u.id = m.user_id
			WHERE m.tenant_id = @tenant AND u.active`, map[string]any{"tenant": tenantID}).Scan(&to).Error; err != nil {
		return err
	}
	for _, one := range to {
		link := r.screens + "/people?client_id=" + newest.ClientID
		if one.Console {
			if r.consoles == "" {
				continue
			}
			link = r.consoles + "/invitations"
		}
		// They read what the people who ask read: the tenant's language is
		// not known otherwise.
		if err := r.mail.SendSignupRequestsEmail(one.Email, newest.Locale, newest.Organization, link, int(waiting), waiting >= maxWaitingRequests); err != nil {
			r.logger.Error("Failed to mail that sign-up requests wait", zap.String("tenant_id", tenantID.String()), zap.Error(err))
		}
	}
	return nil
}
