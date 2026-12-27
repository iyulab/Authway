package webhook

import (
	"encoding/json"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/audit"
)

// EventData is the data of every event except test. It names what the event
// is about and who caused it, and nothing more: a receiver that needs the
// details asks the admin API for them, so no profile data travels in a
// delivery or rests in its recorded payload.
type EventData struct {
	Resource EventRef `json:"resource"`
	Actor    EventRef `json:"actor"`
	// Group is what a created, updated or deleted group is called: an
	// application that shows groups needs nothing else of them.
	Group *EventGroup `json:"group,omitempty"`
	// Member is the account added to a group or removed from it.
	Member *EventRef `json:"member,omitempty"`
}

// EventGroup is a group's name and description.
type EventGroup struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// EventRef points at a resource or an actor. A resource's Type is "user",
// "client", "group" or "signup_request". An actor's Type is what the audit log records as actor_type —
// "user", "api_key", "admin_session", "service_client" or "system" — and its
// ID is empty when the actor has none (the system, or the deployment's key).
type EventRef struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`
}

// auditEvents maps what the audit log records to the event it is sent as. An
// audit action without an entry is not a webhook event.
var auditEvents = map[audit.AuditAction]EventType{
	audit.ActionUserCreated:           EventUserCreated,
	audit.ActionUserUpdated:           EventUserUpdated,
	audit.ActionUserDeleted:           EventUserDeleted,
	audit.ActionUserLogin:             EventUserLogin,
	audit.ActionUserLogout:            EventUserLogout,
	audit.ActionUserPasswordReset:     EventUserPasswordChanged,
	audit.ActionUserPasswordChanged:   EventUserPasswordChanged,
	audit.ActionUserEmailChanged:      EventUserEmailChanged,
	audit.ActionUserEmailChangeUndone: EventUserEmailChanged,
	audit.ActionUserConnectionRemoved: EventUserUpdated,
	audit.ActionUserMFAEnabled:        EventUserMFAEnabled,
	audit.ActionUserMFADisabled:       EventUserMFADisabled,
	audit.ActionUserMFAReset:          EventUserMFADisabled,
	audit.ActionUserSuspended:         EventUserSuspended,
	audit.ActionUserReactivated:       EventUserReactivated,
	audit.ActionClientCreated:         EventClientCreated,
	audit.ActionClientUpdated:         EventClientUpdated,
	audit.ActionClientDeleted:         EventClientDeleted,
	audit.ActionGroupCreated:          EventGroupCreated,
	audit.ActionGroupUpdated:          EventGroupUpdated,
	audit.ActionGroupDeleted:          EventGroupDeleted,
	audit.ActionGroupMemberAdded:      EventGroupMemberAdded,
	audit.ActionGroupMemberRemoved:    EventGroupMemberRemoved,
	audit.ActionSignupRequested:       EventSignupRequested,
}

// FromAudit returns a function that sends the webhook event, if any, for an
// audit entry that has been recorded. Subscribe it to the audit service: the
// audit log is the one place every lifecycle event passes through, so an
// event is sent for exactly what is recorded. Failed operations send nothing.
func FromAudit(webhooks Service, logger *zap.Logger) func(audit.AuditLog) {
	return func(entry audit.AuditLog) {
		event, ok := auditEvents[entry.Action]
		if !ok || !entry.Success || entry.TenantID == uuid.Nil {
			return
		}
		data := EventData{
			Resource: EventRef{Type: entry.ResourceType, ID: entry.ResourceID},
			Actor:    EventRef{Type: entry.ActorType},
		}
		if entry.ActorID != nil {
			data.Actor.ID = entry.ActorID.String()
		}
		if entry.ResourceType == "group" {
			aboutGroup(&data, event, entry.Details)
		}
		if err := webhooks.Trigger(entry.TenantID, event, data); err != nil {
			logger.Error("Failed to send webhook event", zap.String("event", string(event)), zap.Error(err))
		}
	}
}

// aboutGroup adds what an event about a group says beyond its id, from what
// the audit log recorded.
func aboutGroup(data *EventData, event EventType, details string) {
	var recorded map[string]any
	if err := json.Unmarshal([]byte(details), &recorded); err != nil {
		return
	}
	text := func(key string) string { s, _ := recorded[key].(string); return s }
	switch event {
	case EventGroupMemberAdded, EventGroupMemberRemoved:
		data.Member = &EventRef{Type: "user", ID: text(audit.DetailUserID)}
	default:
		data.Group = &EventGroup{Name: text(audit.DetailGroupName), Description: text(audit.DetailGroupDescription)}
	}
}
