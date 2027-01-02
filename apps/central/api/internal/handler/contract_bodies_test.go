package handler

import (
	"authway/apps/central/api/pkg/agentaccess"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"authway/apps/central/api/pkg/approle"
	"authway/apps/central/api/pkg/claims"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/clientdoc"
	"authway/apps/central/api/pkg/console"
	"authway/apps/central/api/pkg/email"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/logindomain"
	"authway/apps/central/api/pkg/m2m"
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/tenant"
	"authway/apps/central/api/pkg/terms"
	"authway/apps/central/api/pkg/testaccount"
	"authway/apps/central/api/pkg/user"
	"authway/apps/central/api/pkg/webhook"
)

// The members a request body is read into are the members the published
// contract declares for it — no more (a member the contract does not name is
// one no caller can rely on, and one a second implementation will not have)
// and no fewer (a declared member the server ignores is a false promise).
func TestRequestBodies_AreTheContractsOwn(t *testing.T) {
	declared := contractRequestBodies(t)
	// Not read here, where administrators are the console's members (capabilities.installation_settings).
	for _, op := range []string{"PUT /api/v1/people/{id}", "PUT /api/v1/users/{id}"} {
		if !declared[op].members["administrator"] {
			t.Errorf("%s: the contract no longer declares administrator, which this test sets aside", op)
		}
		delete(declared[op].members, "administrator")
	}
	// Read only to refuse it: a signed-in person is the inviter.
	declared["POST /api/v1/people/invitations"].members["inviter_id"] = true
	for _, tc := range []struct {
		op   string
		body any
	}{
		{"POST /api/v1/login-flows/{flow}/password", PasswordLoginRequest{}},
		{"POST /api/v1/login-flows/{flow}/ticket", TicketLoginRequest{}},
		{"POST /api/v1/login-flows/{flow}/test-account", ChooseTestAccountRequest{}},
		{"PUT /api/v1/test-accounts/{key}", testaccount.Description{}},
		{"POST /api/v1/users", CreateAccountRequest{}},
		{"POST /api/v1/users/{id}/sign-in-tickets", IssueTicketRequest{}},
		{"POST /api/v1/login-flows/{flow}/mfa", VerifyMFALoginRequest{}},
		{"POST /api/v1/login-flows/{flow}/mfa/recovery", VerifyMFALoginRequest{}},
		{"POST /api/v1/login-flows/{flow}/terms", AcceptTermsRequest{}},
		{"POST /api/v1/login-flows/{flow}/terms/decline", DeclineTermsRequest{}},
		{"POST /api/v1/login-flows/{flow}/magic-link", sendMagicLinkRequest{}},
		{"POST /api/v1/login-flows/{flow}/magic-link/code", magicLinkCodeRequest{}},
		{"POST /api/v1/magic-links/inspect", magicLinkTokenRequest{}},
		{"POST /api/v1/magic-links/redeem", magicLinkTokenRequest{}},
		{"POST /api/v1/consent-flows/{flow}/accept", AcceptConsentRequest{}},
		{"POST /api/v1/logout-flows/{flow}", completeLogoutRequest{}},
		{"POST /api/v1/device-flows/{flow}", DeviceCodeSubmission{}},
		{"POST /api/v1/users/password", user.ChangePasswordRequest{}},
		{"POST /api/v1/users/connections/link/complete", CompleteConnectionLinkRequest{}},
		{"POST /api/v1/users/passkeys/register/finish", finishRegistrationRequest{}},
		{"POST /api/v1/login-flows/{flow}/passkey/finish", PasskeyLoginRequest{}},
		{"POST /api/v1/login-flows/{flow}/passkey-offer/begin", passkeyOfferBeginRequest{}},
		{"POST /api/v1/login-flows/{flow}/passkey-offer/finish", passkeyOfferFinishRequest{}},
		{"POST /api/v1/users/email-change", StartEmailChangeRequest{}},
		{"POST /api/v1/users/{id}/email-change", StartEmailChangeRequest{}},
		{"POST /api/v1/users/email-change/confirm", ConfirmEmailChangeRequest{}},
		{"POST /api/v1/email-changes/undo", UndoEmailChangeRequest{}},
		{"POST /api/v1/users/search", SearchUsersRequest{}},
		{"POST /api/v1/users/mfa/verify", VerifyMFARequest{}},
		{"POST /api/v1/email/send-verification", email.SendVerificationRequest{}},
		{"POST /api/v1/email/forgot-password", email.ForgotPasswordRequest{}},
		{"POST /api/v1/email/reset-password", email.ResetPasswordRequest{}},
		{"POST /api/v1/invitations", invitation.CreateInvitationRequest{}},
		{"POST /api/v1/invitations/{id}/resend", invitation.ResendInvitationRequest{}},
		{"POST /api/v1/invitations/accept", invitation.AcceptInvitationRequest{}},
		{"POST /api/v1/people/invitations", invitation.CreateInvitationRequest{}},
		{"POST /api/v1/people/invitations/{id}/resend", invitation.ResendInvitationRequest{}},
		{"POST /api/v1/signup-requests/{id}/approve", invitation.ApproveSignupRequest{}},
		{"POST /api/v1/people/signup-requests/{id}/approve", invitation.ApproveSignupRequest{}},
		{"PUT /api/v1/people/{id}", UpdatePersonRequest{}},
		{"POST /api/v1/tenants", tenant.CreateTenantRequest{}},
		{"PUT /api/v1/tenants/{id}", tenant.UpdateTenantRequest{}},
		{"POST /api/v1/tenants/{id}/service-clients", serviceclient.CreateServiceClientRequest{}},
		{"POST /api/v1/agent-access-requests", agentaccess.AskRequest{}},
		{"POST /api/v1/agent-access-requests/collect", agentaccess.CollectRequest{}},
		{"POST /api/v1/agent-access-requests/{id}/approve", agentaccess.ApproveRequest{}},
		{"PUT /api/v1/tenants/{id}/terms/{kind}", terms.PublishRequest{}},
		{"PUT /api/v1/tenants/{id}/m2m-policy", m2m.Document{}},
		{"PUT /api/v1/tenants/{id}/client-metadata-policy", clientdoc.Policy{}},
		{"POST /api/v1/tenants/{id}/login-domains", logindomain.AddRequest{}},
		{"POST /api/v1/m2m-clients", m2m.IssueRequest{}},
		{"POST /api/v1/groups", group.CreateRequest{}},
		{"PUT /api/v1/groups/{id}", group.UpdateRequest{}},
		{"POST /api/v1/applications", approle.CreateRequest{}},
		{"PUT /api/v1/applications/{id}", approle.UpdateRequest{}},
		{"PUT /api/v1/applications/{id}/roles", approle.Declaration{}},
		{"PUT /api/v1/application/roles", approle.Declaration{}},
		{"PUT /api/v1/applications/{id}/roles/{role}/groups/{group_id}", approle.GroupRoleRequest{}},
		{"POST /access/v1/evaluation", EvaluationRequest{}},
		{"POST /api/v1/clients", client.CreateClientRequest{}},
		{"PUT /api/v1/clients/{id}", client.UpdateClientRequest{}},
		{"POST /api/v1/webhooks", webhook.CreateWebhookRequest{}},
		{"PATCH /api/v1/webhooks/{id}", webhook.UpdateWebhookRequest{}},
		{"PUT /api/v1/users/{id}", user.UpdateUserRequest{}},
		{"PUT /api/v1/console/system-tenant", console.PutSystemTenantRequest{}},
		{"PUT /api/v1/console/memberships", console.PutMembershipRequest{}},
		{"POST /api/v1/console/invitations", ConsoleInvitationRequest{}},
		{"POST /api/v1/console/invitations/{id}/resend", invitation.ResendInvitationRequest{}},
		{"POST /api/v1/console/support-access", console.StartSupportAccessRequest{}},
		{"PATCH /api/v1/users/{id}/claims", claims.PatchClaimsRequest{}},
		{"DELETE /api/v1/users/mfa", FactorProofRequest{}},
		{"POST /api/v1/users/mfa/recovery/regenerate", FactorProofRequest{}},
		{"POST /api/v1/oauth2/introspect", IntrospectionRequest{}},
	} {
		inContract, ok := declared[tc.op]
		if !ok {
			t.Errorf("%s: the contract declares no body", tc.op)
			continue
		}
		delete(declared, tc.op)
		accepted := members(reflect.TypeOf(tc.body), inContract.tag)
		if extra, missing := setDiff(accepted, inContract.members), setDiff(inContract.members, accepted); len(extra) > 0 || len(missing) > 0 {
			t.Errorf("%s: read but not in the contract %v; in the contract but not read %v", tc.op, extra, missing)
		}
	}
	// Not served here, where an emailed sign-in link makes the account (capabilities.signup_link).
	delete(declared, "POST /api/v1/login-flows/{flow}/sign-up")
	// Nor these, which here are settings of a tenant (capabilities.installation_settings).
	delete(declared, "PUT /api/v1/installation/name")
	delete(declared, "PUT /api/v1/installation/mail")
	delete(declared, "PUT /api/v1/installation/signup")
	// Every other body the contract declares is held to what the server reads.
	for op := range declared {
		t.Errorf("%s: the contract declares a body this test does not compare with the one the server reads", op)
	}
}

// contractBody is the members of an operation's request body, and the struct
// tag that names them on the Go side: json, or form for a form body.
type contractBody struct {
	members map[string]bool
	tag     string
}

// contractRequestBodies maps "METHOD path" to the members of its body.
func contractRequestBodies(t *testing.T) map[string]contractBody {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "packages", "contract", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	type body struct {
		Ref     string `yaml:"$ref"`
		Content map[string]struct {
			Schema struct {
				Ref        string         `yaml:"$ref"`
				Properties map[string]any `yaml:"properties"`
			} `yaml:"schema"`
		} `yaml:"content"`
	}
	var doc struct {
		// A path item holds its parameters beside its operations, so each
		// operation is decoded on its own.
		Paths      map[string]map[string]yaml.Node `yaml:"paths"`
		Components struct {
			RequestBodies map[string]body `yaml:"requestBodies"`
			Schemas       map[string]struct {
				Properties map[string]any `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	out := map[string]contractBody{}
	for path, item := range doc.Paths {
		for method, node := range item {
			var op struct {
				RequestBody *body `yaml:"requestBody"`
			}
			if method == "parameters" || node.Decode(&op) != nil || op.RequestBody == nil {
				continue
			}
			b := *op.RequestBody
			if b.Ref != "" {
				b = doc.Components.RequestBodies[b.Ref[strings.LastIndex(b.Ref, "/")+1:]]
			}
			tag := "json"
			media, ok := b.Content["application/json"]
			if !ok {
				tag = "form"
				if media, ok = b.Content["application/x-www-form-urlencoded"]; !ok {
					t.Errorf("%s %s: a body neither JSON nor a form", strings.ToUpper(method), path)
					continue
				}
			}
			members := map[string]bool{}
			// A body may name a component schema instead of spelling its members.
			properties := media.Schema.Properties
			if media.Schema.Ref != "" {
				properties = doc.Components.Schemas[media.Schema.Ref[strings.LastIndex(media.Schema.Ref, "/")+1:]].Properties
			}
			for name := range properties {
				members[name] = true
			}
			out[strings.ToUpper(method)+" "+path] = contractBody{members: members, tag: tag}
		}
	}
	return out
}

// members are the names a struct is read by, under the given tag.
func members(typ reflect.Type, tag string) map[string]bool {
	out := map[string]bool{}
	for i := 0; i < typ.NumField(); i++ {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get(tag), ",")
		if name != "" && name != "-" {
			out[name] = true
		}
	}
	return out
}

func setDiff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
