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
	// Role is the role of the application that was given or taken away.
	Role *EventRole `json:"role,omitempty"`
}

// EventRole is a role and whom it was given to or taken from: a Holder of Type
// "user" or "group".
type EventRole struct {
	Key    string   `json:"key"`
	Holder EventRef `json:"holder"`
}

// EventGroup is a group's name and description.
type EventGroup struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// EventRef points at a resource or an actor. A resource's Type is "user",
// "client", "group", "application" or "signup_request". An actor's Type is what the audit log records as actor_type —
// "user", "api_key", "admin_session", "service_client" or "system" — and its
// ID is empty when the actor has none (the system, or the deployment's key).
type EventRef struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`
}

// auditEvents maps what the audit log records to the event it is sent as. An
// audit action without an entry is not a webhook event.
var auditEvents = map[audit.AuditAction]EventType{
	audit.ActionUserCreated:              EventUserCreated,
	audit.ActionUserUpdated:              EventUserUpdated,
	audit.ActionUserDeleted:              EventUserDeleted,
	audit.ActionUserLogin:                EventUserLogin,
	audit.ActionUserLogout:               EventUserLogout,
	audit.ActionUserPasswordReset:        EventUserPasswordChanged,
	audit.ActionUserPasswordChanged:      EventUserPasswordChanged,
	audit.ActionUserEmailChanged:         EventUserEmailChanged,
	audit.ActionUserEmailChangeUndone:    EventUserEmailChanged,
	audit.ActionUserConnectionRemoved:    EventUserUpdated,
	audit.ActionUserMFAEnabled:           EventUserMFAEnabled,
	audit.ActionUserMFADisabled:          EventUserMFADisabled,
	audit.ActionUserMFAReset:             EventUserMFADisabled,
	audit.ActionUserSuspended:            EventUserSuspended,
	audit.ActionUserReactivated:          EventUserReactivated,
	audit.ActionClientCreated:            EventClientCreated,
	audit.ActionClientUpdated:            EventClientUpdated,
	audit.ActionClientDeleted:            EventClientDeleted,
	audit.ActionGroupCreated:             EventGroupCreated,
	audit.ActionGroupUpdated:             EventGroupUpdated,
	audit.ActionGroupDeleted:             EventGroupDeleted,
	audit.ActionGroupMemberAdded:         EventGroupMemberAdded,
	audit.ActionGroupMemberRemoved:       EventGroupMemberRemoved,
	audit.ActionApplicationCreated:       EventApplicationCreated,
	audit.ActionApplicationUpdated:       EventApplicationUpdated,
	audit.ActionApplicationRolesDeclared: EventApplicationUpdated,
	audit.ActionApplicationClientAdded:   EventApplicationUpdated,
	audit.ActionApplicationClientRemoved: EventApplicationUpdated,
	audit.ActionApplicationDeleted:       EventApplicationDeleted,
	audit.ActionRoleAssigned:             EventRoleAssigned,
	audit.ActionRoleUnassigned:           EventRoleUnassigned,
	audit.ActionSignupRequested:          EventSignupRequested,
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
		switch entry.ResourceType {
		case "group":
			aboutGroup(&data, event, entry.Details)
		case "application":
			aboutRole(&data, event, entry.Details)
		}
		if err := webhooks.Trigger(entry.TenantID, event, data); err != nil {
			logger.Error("Failed to send webhook event", zap.String("event", string(event)), zap.Error(err))
		}
	}
}

// aboutRole adds whom a role was given to or taken from.
func aboutRole(data *EventData, event EventType, details string) {
	if event != EventRoleAssigned && event != EventRoleUnassigned {
		return
	}
	text := recorded(details)
	holder := EventRef{Type: "user", ID: text(audit.DetailUserID)}
	if group := text(audit.DetailGroupID); group != "" {
		holder = EventRef{Type: "group", ID: group}
	}
	data.Role = &EventRole{Key: text(audit.DetailRole), Holder: holder}
}

// recorded reads the texts among an entry's details; a missing one is empty.
func recorded(details string) func(key string) string {
	var said map[string]any
	_ = json.Unmarshal([]byte(details), &said)
	return func(key string) string { s, _ := said[key].(string); return s }
}

// aboutGroup adds what an event about a group says beyond its id, from what
// the audit log recorded.
func aboutGroup(data *EventData, event EventType, details string) {
	text := recorded(details)
	switch event {
	case EventGroupMemberAdded, EventGroupMemberRemoved:
		data.Member = &EventRef{Type: "user", ID: text(audit.DetailUserID)}
	default:
		data.Group = &EventGroup{Name: text(audit.DetailGroupName), Description: text(audit.DetailGroupDescription)}
	}
}
