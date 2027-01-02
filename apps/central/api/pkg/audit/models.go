package audit

import (
	"time"

	"github.com/google/uuid"
)

// AuditAction represents the type of action being audited
type AuditAction string

// Details of the group actions; a webhook event about a group carries them.
const (
	DetailGroupName        = "name"
	DetailGroupDescription = "description"
	DetailUserID           = "user_id"
)

// Details of giving a role and taking it away, beside DetailUserID or
// DetailGroupID; the webhook event carries them.
const (
	DetailRole    = "role"
	DetailGroupID = "group_id"
)

const (
	ActionUserCreated              AuditAction = "user.created"
	ActionUserUpdated              AuditAction = "user.updated"
	ActionUserDeleted              AuditAction = "user.deleted"
	ActionUserLogin                AuditAction = "user.login"
	ActionUserLoginFailed          AuditAction = "user.login_failed"
	ActionUserLogout               AuditAction = "user.logout"
	ActionUserPasswordReset        AuditAction = "user.password_reset"
	ActionUserPasswordChanged      AuditAction = "user.password_changed"
	ActionUserConnectionAdded      AuditAction = "user.connection_added"
	ActionUserConnectionRemoved    AuditAction = "user.connection_removed"
	ActionUserPasskeyAdded         AuditAction = "user.passkey_added"
	ActionUserSignInTicketIssued   AuditAction = "user.sign_in_ticket_issued"
	ActionUserTicketExchanged      AuditAction = "user.sign_in_ticket_exchanged"
	ActionUserTokenExchanged       AuditAction = "user.access_token_exchanged"
	ActionUserTestAccountDescribed AuditAction = "user.test_account_described"
	ActionUserPasskeyRemoved       AuditAction = "user.passkey_removed"
	ActionUserPeopleManagerNamed   AuditAction = "user.people_manager_named"
	ActionUserPeopleManagerRemoved AuditAction = "user.people_manager_removed"
	ActionUserPasskeyRevoked       AuditAction = "user.passkey_revoked"
	ActionUserMFAEnabled           AuditAction = "user.mfa_enabled"
	ActionUserMFADisabled          AuditAction = "user.mfa_disabled"
	ActionUserMFAReset             AuditAction = "user.mfa_reset"
	ActionUserMFAFailed            AuditAction = "user.mfa_failed"
	// ActionUserEmailVerified is an account's address proved. Its details have
	// DetailEarlierWaysRemoved when that removed ways in added before.
	ActionUserEmailVerified AuditAction = "user.email_verified"
	// The address of an account: a change begun, made, and undone by the
	// mailbox of the old address, or a proposed one withdrawn. The details have
	// both as from and to.
	ActionUserEmailChangeStarted   AuditAction = "user.email_change_started"
	ActionUserEmailChangeWithdrawn AuditAction = "user.email_change_withdrawn"
	ActionUserEmailChanged         AuditAction = "user.email_changed"
	ActionUserEmailChangeUndone    AuditAction = "user.email_change_undone"
	// ActionUserAddressReleased is an address held after a change made free by
	// an administrator.
	ActionUserAddressReleased AuditAction = "user.address_released"
	ActionUserClaimsUpdated   AuditAction = "user.claims_updated"
	ActionUserTermsAccepted   AuditAction = "user.terms_accepted"
	// ActionUserSessionsEnded is every session of an account ended by an
	// administrator or a people manager, and nothing else about it.
	ActionUserSessionsEnded             AuditAction = "user.sessions_ended"
	ActionUserSuspended                 AuditAction = "user.suspended"
	ActionUserReactivated               AuditAction = "user.reactivated"
	ActionInvitationCreated             AuditAction = "invitation.created"
	ActionInvitationResent              AuditAction = "invitation.resent"
	ActionInvitationRevoked             AuditAction = "invitation.revoked"
	ActionSignupRequested               AuditAction = "signup.requested"
	ActionSignupRefused                 AuditAction = "signup.refused"
	ActionClientCreated                 AuditAction = "client.created"
	ActionClientUpdated                 AuditAction = "client.updated"
	ActionClientDeleted                 AuditAction = "client.deleted"
	ActionTenantCreated                 AuditAction = "tenant.created"
	ActionTenantUpdated                 AuditAction = "tenant.updated"
	ActionTenantDeleted                 AuditAction = "tenant.deleted"
	ActionTenantTermsPublished          AuditAction = "tenant.terms_published"
	ActionTenantTermsRetired            AuditAction = "tenant.terms_retired"
	ActionTenantM2MPolicySet            AuditAction = "tenant.m2m_policy_set"
	ActionTenantClientMetadataPolicySet AuditAction = "tenant.client_metadata_policy_set"
	ActionTenantLoginDomainAdded        AuditAction = "tenant.login_domain_added"
	ActionTenantLoginDomainProved       AuditAction = "tenant.login_domain_proved"
	ActionTenantLoginDomainRemoved      AuditAction = "tenant.login_domain_removed"
	ActionM2MClientIssued               AuditAction = "m2m_client.issued"
	ActionM2MClientRevoked              AuditAction = "m2m_client.revoked"
	ActionGroupCreated                  AuditAction = "group.created"
	ActionGroupUpdated                  AuditAction = "group.updated"
	ActionGroupDeleted                  AuditAction = "group.deleted"
	ActionGroupMemberAdded              AuditAction = "group.member_added"
	ActionGroupMemberRemoved            AuditAction = "group.member_removed"
	ActionApplicationCreated            AuditAction = "application.created"
	ActionApplicationUpdated            AuditAction = "application.updated"
	ActionApplicationDeleted            AuditAction = "application.deleted"
	ActionApplicationRolesDeclared      AuditAction = "application.roles_declared"
	ActionApplicationClientAdded        AuditAction = "application.client_added"
	ActionApplicationClientRemoved      AuditAction = "application.client_removed"
	ActionRoleAssigned                  AuditAction = "role.assigned"
	ActionRoleUnassigned                AuditAction = "role.unassigned"
	ActionRoleManagersMayAdd            AuditAction = "role.managers_may_add_changed"
	ActionConsentGranted                AuditAction = "consent.granted"
	ActionConsentRevoked                AuditAction = "consent.revoked"
	ActionDelegationGranted             AuditAction = "delegation.granted"
	ActionDelegationRevoked             AuditAction = "delegation.revoked"
	ActionDelegationExchanged           AuditAction = "delegation.exchanged"
	ActionApprovalRequested             AuditAction = "approval.requested"
	ActionApprovalApproved              AuditAction = "approval.approved"
	ActionApprovalDenied                AuditAction = "approval.denied"
	ActionApprovalExchanged             AuditAction = "approval.exchanged"
	ActionWebhookCreated                AuditAction = "webhook.created"
	ActionWebhookUpdated                AuditAction = "webhook.updated"
	ActionWebhookDeleted                AuditAction = "webhook.deleted"
	ActionServiceClientCreated          AuditAction = "service_client.created"
	ActionAgentAccessApproved           AuditAction = "agent_access.approved"
	ActionServiceClientRevoked          AuditAction = "service_client.revoked"
	ActionConsoleSystemTenant           AuditAction = "console.system_tenant_set"
	ActionConsoleMemberPut              AuditAction = "console.membership_set"
	ActionConsoleMemberRemoved          AuditAction = "console.membership_removed"
	ActionSupportAccessStarted          AuditAction = "support_access.started"
	ActionSupportAccessEnded            AuditAction = "support_access.ended"
)

// DetailEarlierWaysRemoved: see ActionUserEmailVerified.
const DetailEarlierWaysRemoved = "earlier_ways_removed"

// AuditSeverity represents the severity level of the audit event
type AuditSeverity string

const (
	SeverityInfo     AuditSeverity = "info"
	SeverityWarning  AuditSeverity = "warning"
	SeverityError    AuditSeverity = "error"
	SeverityCritical AuditSeverity = "critical"
)

// Actions lists every action an entry can carry, with what it records.
// Every action listed is one the API records: an action nothing records is
// not offered as a filter.
var Actions = []struct {
	Action      AuditAction
	Description string
}{
	{ActionUserCreated, "User account created"},
	{ActionUserUpdated, "User account updated"},
	{ActionUserDeleted, "User account deleted"},
	{ActionUserLogin, "User signed in"},
	{ActionUserLoginFailed, "Sign-in refused"},
	{ActionUserLogout, "User signed out"},
	{ActionUserPasswordReset, "Password reset with an emailed link"},
	{ActionUserPasswordChanged, "Password changed by its owner"},
	{ActionUserConnectionAdded, "Sign-in provider account added by its owner"},
	{ActionUserConnectionRemoved, "Sign-in provider unlinked by its owner"},
	{ActionUserPasskeyAdded, "Passkey registered by its owner"},
	{ActionUserSignInTicketIssued, "Sign-in ticket issued by an administrator"},
	{ActionUserTicketExchanged, "Sign-in ticket exchanged for an access token"},
	{ActionUserTokenExchanged, "User's access token exchanged for one of another resource server"},
	{ActionUserTestAccountDescribed, "Test account created or described by an administrator"},
	{ActionUserPasskeyRemoved, "Passkey removed by its owner"},
	{ActionUserPasskeyRevoked, "Passkey removed by an administrator"},
	{ActionUserPeopleManagerNamed, "User named a people manager of the tenant"},
	{ActionUserPeopleManagerRemoved, "User no longer a people manager of the tenant"},
	{ActionUserMFAEnabled, "MFA enabled"},
	{ActionUserMFADisabled, "MFA disabled"},
	{ActionUserMFAReset, "MFA turned off by an administrator"},
	{ActionUserMFAFailed, "MFA code refused"},
	{ActionUserEmailVerified, "Email address verified"},
	{ActionUserEmailChangeStarted, "Change of address begun by the account's owner, or proposed by an administrator"},
	{ActionUserEmailChangeWithdrawn, "Proposed address withdrawn by an administrator"},
	{ActionUserEmailChanged, "Address of the account changed"},
	{ActionUserEmailChangeUndone, "Change of address undone by the old address"},
	{ActionUserAddressReleased, "Held address of the account made free by an administrator"},
	{ActionUserClaimsUpdated, "Claims stored for the user set or removed"},
	{ActionUserTermsAccepted, "User accepted the documents of the tenant at sign-in"},
	{ActionUserSessionsEnded, "Every session of a user ended by an administrator"},
	{ActionUserSuspended, "User account suspended by an administrator"},
	{ActionUserReactivated, "User account suspension lifted by an administrator"},
	{ActionInvitationCreated, "Invitation sent"},
	{ActionInvitationResent, "Invitation sent again"},
	{ActionInvitationRevoked, "Invitation revoked"},
	{ActionSignupRequested, "Person who proved their address asked for an account"},
	{ActionSignupRefused, "Sign-up request refused"},
	{ActionClientCreated, "OAuth client created"},
	{ActionClientUpdated, "OAuth client updated"},
	{ActionClientDeleted, "OAuth client deleted"},
	{ActionTenantCreated, "Tenant created"},
	{ActionTenantUpdated, "Tenant updated"},
	{ActionTenantDeleted, "Tenant deleted"},
	{ActionTenantTermsPublished, "A version of a document the tenant's users accept made current"},
	{ActionTenantTermsRetired, "A document the tenant's users accept no longer asked for"},
	{ActionTenantM2MPolicySet, "What the tenant allows its service credential to issue as machine-to-machine clients was set"},
	{ActionTenantClientMetadataPolicySet, "The addresses of client metadata documents the tenant trusts were set"},
	{ActionTenantLoginDomainAdded, "A host was registered for the tenant's login screen"},
	{ActionTenantLoginDomainProved, "The tenant proved it controls a login screen host"},
	{ActionTenantLoginDomainRemoved, "A login screen host was removed"},
	{ActionM2MClientIssued, "A machine-to-machine client was issued"},
	{ActionM2MClientRevoked, "A machine-to-machine client was revoked"},
	{ActionGroupCreated, "Group created"},
	{ActionGroupUpdated, "Group renamed or described"},
	{ActionGroupDeleted, "Group deleted"},
	{ActionGroupMemberAdded, "User added to a group"},
	{ActionGroupMemberRemoved, "User removed from a group"},
	{ActionApplicationCreated, "Application created"},
	{ActionApplicationUpdated, "Application renamed, described or given other resource servers"},
	{ActionApplicationDeleted, "Application deleted, with its roles and who had them"},
	{ActionApplicationRolesDeclared, "Roles of an application declared"},
	{ActionApplicationClientAdded, "Client added to an application"},
	{ActionApplicationClientRemoved, "Client removed from an application"},
	{ActionRoleAssigned, "Role given to a user or a group"},
	{ActionRoleUnassigned, "Role taken from a user or a group"},
	{ActionRoleManagersMayAdd, "Whether people managers may add to a group that has a role changed"},
	{ActionConsentGranted, "Consent granted"},
	{ActionConsentRevoked, "Consent revoked"},
	{ActionDelegationGranted, "User let a client act for them while they are away"},
	{ActionDelegationRevoked, "Delegation to a client revoked"},
	{ActionDelegationExchanged, "Client exchanged a delegation for a user's token"},
	{ActionApprovalRequested, "Client asked a user to approve an action"},
	{ActionApprovalApproved, "User approved a client's request"},
	{ActionApprovalDenied, "User denied a client's request"},
	{ActionApprovalExchanged, "Client received the token of an approval"},
	{ActionWebhookCreated, "Webhook created"},
	{ActionWebhookUpdated, "Webhook updated"},
	{ActionWebhookDeleted, "Webhook deleted"},
	{ActionServiceClientCreated, "Service client created"},
	{ActionAgentAccessApproved, "Access for an agent approved"},
	{ActionServiceClientRevoked, "Service client revoked"},
	{ActionConsoleSystemTenant, "Tenant whose accounts sign in to the console chosen"},
	{ActionConsoleMemberPut, "Console account given a role"},
	{ActionConsoleMemberRemoved, "Console account's role removed"},
	{ActionSupportAccessStarted, "Operator opened support access to the tenant"},
	{ActionSupportAccessEnded, "Operator's support access to the tenant ended"},
}

// Severities lists the severities an entry can carry.
var Severities = []struct {
	Severity    AuditSeverity
	Description string
}{
	{SeverityInfo, "Informational events"},
	{SeverityWarning, "Warning events"},
	{SeverityError, "Error events"},
	{SeverityCritical, "Critical security events"},
}

func knownAction(a string) bool {
	for _, x := range Actions {
		if string(x.Action) == a {
			return true
		}
	}
	return false
}

func knownSeverity(v string) bool {
	for _, x := range Severities {
		if string(x.Severity) == v {
			return true
		}
	}
	return false
}

// MinRetentionDays is the shortest retention a purge accepts.
const MinRetentionDays = 30

// AuditLog represents an audit log entry
type AuditLog struct {
	ID           uuid.UUID     `json:"id" gorm:"type:uuid;primaryKey;default:gen_random_uuid()"`
	TenantID     uuid.UUID     `json:"tenant_id" gorm:"type:uuid;not null;index"`
	ActorID      *uuid.UUID    `json:"actor_id" gorm:"type:uuid;index"`
	ActorEmail   string        `json:"actor_email" gorm:"size:255"`
	ActorType    string        `json:"actor_type" gorm:"size:50"`
	Action       AuditAction   `json:"action" gorm:"size:100;not null;index"`
	Severity     AuditSeverity `json:"severity" gorm:"size:20;default:info"`
	ResourceType string        `json:"resource_type" gorm:"size:100"`
	ResourceID   string        `json:"resource_id" gorm:"size:255"`
	// ResourceEmail is the address the account the entry is about has when the
	// entry is read. It is not recorded: a deleted account has none.
	ResourceEmail string    `json:"resource_email,omitempty" gorm:"-"`
	IPAddress     string    `json:"ip_address" gorm:"size:45"`
	UserAgent     string    `json:"user_agent" gorm:"size:512"`
	Details       string    `json:"details" gorm:"type:jsonb"`
	Success       bool      `json:"success"`
	ErrorMsg      string    `json:"error_msg" gorm:"type:text"`
	CreatedAt     time.Time `json:"created_at" gorm:"index"`
	// Locale is the language preference of the request that caused the entry
	// (its Accept-Language value). It is not recorded: a subscriber that
	// writes to the person the entry is about reads it from the entry it is
	// handed, and nothing keeps it.
	Locale string `json:"-" gorm:"-"`
}

// AuditLogQuery represents query parameters for audit log search
type AuditLogQuery struct {
	TenantID     uuid.UUID
	ActorID      *uuid.UUID
	Action       AuditAction
	ResourceType string
	ResourceID   string
	// UserID is an account the entry was made by or is about.
	UserID    *uuid.UUID
	Severity  AuditSeverity
	Success   *bool
	StartTime *time.Time
	EndTime   *time.Time
	Limit     int
	Offset    int
}

// AuditEntry represents the data needed to create an audit log
type AuditEntry struct {
	TenantID     uuid.UUID
	ActorID      *uuid.UUID
	ActorEmail   string
	ActorType    string
	Action       AuditAction
	Severity     AuditSeverity
	ResourceType string
	ResourceID   string
	IPAddress    string
	UserAgent    string
	Details      map[string]any
	Success      bool
	ErrorMsg     string
	// Locale is the language preference of the request; see AuditLog.Locale.
	Locale string
}
