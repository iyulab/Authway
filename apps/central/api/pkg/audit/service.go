package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Service provides audit logging functionality
type Service interface {
	Log(ctx context.Context, entry *AuditEntry) error
	LogAsync(entry *AuditEntry)
	Query(query *AuditLogQuery) ([]AuditLog, int64, error)
	GetByID(id uuid.UUID) (*AuditLog, error)
	GetUserActivity(tenantID, userID uuid.UUID, limit int) ([]AuditLog, error)
	GetRecentSecurityEvents(tenantID uuid.UUID, hours int) ([]AuditLog, error)
	PurgeOldLogs(tenantID uuid.UUID, retentionDays int) (int64, error)
	// PurgeExpired removes, across every tenant, the entries older than the
	// tenant keeps them (its settings' audit_retention_days, or
	// defaultDays) — entries of a tenant that no longer exists, or of none,
	// after defaultDays.
	PurgeExpired(defaultDays int) (int64, error)
	// RetentionDays is how long the tenant keeps its entries: its
	// audit_retention_days, or defaultDays when it has not said.
	RetentionDays(tenantID uuid.UUID, defaultDays int) (int, error)
	// Subscribe registers fn to be called with each entry once it has been
	// recorded — the audit log is the one place every lifecycle event passes
	// through, so whatever else must hear of them (webhooks) listens here.
	// Call it while wiring the server, before any entry is logged; fn must
	// not block.
	Subscribe(fn func(AuditLog))
}

type service struct {
	db          *gorm.DB
	logger      *zap.Logger
	async       chan *AuditEntry
	subscribers []func(AuditLog)
}

func (s *service) Subscribe(fn func(AuditLog)) {
	s.subscribers = append(s.subscribers, fn)
}

func NewService(db *gorm.DB, logger *zap.Logger) Service {
	s := &service{
		db:     db,
		logger: logger,
		async:  make(chan *AuditEntry, 1000),
	}
	go s.processAsyncLogs()
	return s
}

func (s *service) processAsyncLogs() {
	for entry := range s.async {
		if err := s.Log(context.Background(), entry); err != nil {
			s.logger.Error("Failed to write async audit log", zap.Error(err), zap.String("action", string(entry.Action)))
		}
	}
}

func (s *service) Log(ctx context.Context, entry *AuditEntry) error {
	detailsJSON := "{}"
	if entry.Details != nil {
		if bytes, err := json.Marshal(entry.Details); err == nil {
			detailsJSON = string(bytes)
		}
	}
	severity := entry.Severity
	if severity == "" {
		severity = SeverityInfo
	}
	actorType := entry.ActorType
	if actorType == "" {
		if entry.ActorID != nil {
			actorType = "user"
		} else {
			actorType = "system"
		}
	}
	auditLog := &AuditLog{
		TenantID:     entry.TenantID,
		ActorID:      entry.ActorID,
		ActorEmail:   clip(entry.ActorEmail, 255),
		ActorType:    actorType,
		Action:       entry.Action,
		Severity:     severity,
		ResourceType: clip(entry.ResourceType, 100),
		ResourceID:   clip(entry.ResourceID, 255),
		IPAddress:    clip(entry.IPAddress, 45),
		UserAgent:    clip(entry.UserAgent, 512),
		Details:      detailsJSON,
		Success:      entry.Success,
		ErrorMsg:     strings.ToValidUTF8(entry.ErrorMsg, ""),
		Locale:       entry.Locale,
	}
	if err := s.db.WithContext(ctx).Create(auditLog).Error; err != nil {
		return fmt.Errorf("failed to create audit log: %w", err)
	}
	for _, fn := range s.subscribers {
		fn(*auditLog)
	}
	return nil
}

func (s *service) LogAsync(entry *AuditEntry) {
	select {
	case s.async <- entry:
	default:
		s.logger.Warn("Audit log buffer full, dropping log", zap.String("action", string(entry.Action)))
	}
}

func (s *service) Query(query *AuditLogQuery) ([]AuditLog, int64, error) {
	db := s.db.Model(&AuditLog{}).Where("tenant_id = ?", query.TenantID)
	if query.ActorID != nil {
		db = db.Where("actor_id = ?", *query.ActorID)
	}
	if query.Action != "" {
		db = db.Where("action = ?", query.Action)
	}
	if query.ResourceType != "" {
		db = db.Where("resource_type = ?", query.ResourceType)
	}
	if query.ResourceID != "" {
		db = db.Where("resource_id = ?", query.ResourceID)
	}
	if query.UserID != nil {
		db = db.Where("(actor_id = ? OR (resource_type = 'user' AND resource_id = ?) OR details->>'user_id' = ?)", *query.UserID, query.UserID.String(), query.UserID.String())
	}
	if query.Severity != "" {
		db = db.Where("severity = ?", query.Severity)
	}
	if query.Success != nil {
		db = db.Where("success = ?", *query.Success)
	}
	if query.StartTime != nil {
		db = db.Where("created_at >= ?", *query.StartTime)
	}
	if query.EndTime != nil {
		db = db.Where("created_at <= ?", *query.EndTime)
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count audit logs: %w", err)
	}
	limit := query.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	var logs []AuditLog
	if err := db.Order("created_at DESC").Offset(query.Offset).Limit(limit).Find(&logs).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to query audit logs: %w", err)
	}
	if err := s.addresses(logs); err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}

// addresses fills in the address of each account the entries are about.
func (s *service) addresses(logs []AuditLog) error {
	var ids []uuid.UUID
	for _, l := range logs {
		if id, err := uuid.Parse(l.ResourceID); err == nil && l.ResourceType == "user" {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []struct {
		ID       uuid.UUID
		TenantID uuid.UUID
		Email    string
	}
	if err := s.db.Table("users").Select("id, tenant_id, email").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return fmt.Errorf("failed to read the addresses of the audited accounts: %w", err)
	}
	emails := make(map[string]string, len(rows))
	for _, r := range rows {
		emails[r.TenantID.String()+r.ID.String()] = r.Email
	}
	for i := range logs {
		if logs[i].ResourceType == "user" {
			logs[i].ResourceEmail = emails[logs[i].TenantID.String()+logs[i].ResourceID]
		}
	}
	return nil
}

// ErrNotFound reports that no audit log entry has the requested id.
var ErrNotFound = errors.New("audit log not found")

func (s *service) GetByID(id uuid.UUID) (*AuditLog, error) {
	var log AuditLog
	err := s.db.Where("id = ?", id).First(&log).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get audit log: %w", err)
	}
	return &log, nil
}

func (s *service) GetUserActivity(tenantID, userID uuid.UUID, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	var logs []AuditLog
	if err := s.db.Where("tenant_id = ? AND actor_id = ?", tenantID, userID).Order("created_at DESC").Limit(limit).Find(&logs).Error; err != nil {
		return nil, fmt.Errorf("failed to get user activity: %w", err)
	}
	return logs, nil
}

func (s *service) GetRecentSecurityEvents(tenantID uuid.UUID, hours int) ([]AuditLog, error) {
	if hours <= 0 || hours > 168 {
		hours = 24
	}
	since := time.Now().Add(-time.Duration(hours) * time.Hour)
	// What an administrator looking for trouble wants first: refused
	// authentication, and changes to how an account is protected, to whether
	// it exists or to the claims its tokens carry. Every action here is one the
	// API records.
	securityActions := []AuditAction{
		ActionUserLoginFailed,
		ActionUserMFAFailed,
		ActionUserMFADisabled,
		ActionUserMFAReset,
		ActionUserPasswordReset,
		ActionUserPasswordChanged,
		ActionUserEmailChanged,
		ActionUserEmailChangeUndone,
		ActionUserDeleted,
		ActionUserClaimsUpdated,
		ActionConsentRevoked,
		ActionDelegationGranted,
		ActionDelegationRevoked,
	}
	var logs []AuditLog
	if err := s.db.Where("tenant_id = ? AND action IN ? AND created_at >= ?", tenantID, securityActions, since).Order("created_at DESC").Find(&logs).Error; err != nil {
		return nil, fmt.Errorf("failed to get security events: %w", err)
	}
	return logs, nil
}

func (s *service) PurgeExpired(defaultDays int) (int64, error) {
	result := s.db.Exec(`DELETE FROM audit_logs a
		WHERE a.created_at < NOW() - make_interval(days => COALESCE(
			(SELECT NULLIF((t.settings->>'audit_retention_days')::int, 0) FROM tenants t WHERE t.id = a.tenant_id),
			?))`, defaultDays)
	if result.Error != nil {
		return 0, fmt.Errorf("failed to purge expired audit logs: %w", result.Error)
	}
	return result.RowsAffected, nil
}

func (s *service) RetentionDays(tenantID uuid.UUID, defaultDays int) (int, error) {
	var days int
	err := s.db.Raw(`SELECT COALESCE(NULLIF((settings->>'audit_retention_days')::int, 0), ?) FROM tenants WHERE id = ?`,
		defaultDays, tenantID).Scan(&days).Error
	if err != nil {
		return 0, fmt.Errorf("failed to read the audit retention: %w", err)
	}
	if days == 0 {
		days = defaultDays
	}
	return days, nil
}

func (s *service) PurgeOldLogs(tenantID uuid.UUID, retentionDays int) (int64, error) {
	if retentionDays < MinRetentionDays {
		retentionDays = MinRetentionDays
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	result := s.db.Where("tenant_id = ? AND created_at < ?", tenantID, cutoff).Delete(&AuditLog{})
	if result.Error != nil {
		return 0, fmt.Errorf("failed to purge audit logs: %w", result.Error)
	}
	s.logger.Info("Purged old audit logs", zap.String("tenant_id", tenantID.String()), zap.Int64("deleted", result.RowsAffected), zap.Int("retention_days", retentionDays))
	return result.RowsAffected, nil
}

// clip makes what a caller chose fit the column that keeps it: valid UTF-8, and
// no more than most characters. A header such as User-Agent is the caller's,
// and an entry whose value the database refuses is not written at all — which
// would let a caller choose which of their own actions are never recorded.
func clip(s string, most int) string {
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most])
}
