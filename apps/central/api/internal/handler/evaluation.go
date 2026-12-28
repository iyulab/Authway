package handler

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/approle"
	"authway/apps/central/api/pkg/user"
)

const evaluationPath = "/access/v1/evaluation"

// EvaluationHandler answers an application that asks whether a person may do
// something in it, in the shape of the OpenID AuthZEN Authorization API 1.0.
// It judges by the roles the person has now, never by the application's own
// data: true is what is needed, not all that is needed.
type EvaluationHandler struct {
	Callers  *ClientCallers
	Roles    ApplicationRoles
	Users    user.Service
	Standing AccountStanding
	// AutomationAccounts says whether the tenant allows accounts a program
	// operates.
	AutomationAccounts func(tenantID uuid.UUID) bool
	// BaseURL is this API's public address.
	BaseURL string
	Logger  *zap.Logger
}

// ApplicationRoles reads the roles an account has in the application of a
// client (approle.Store).
type ApplicationRoles interface {
	ApplicationOf(ctx context.Context, tenantID uuid.UUID, clientID string) (uuid.UUID, error)
	RolesOf(ctx context.Context, tenantID, applicationID, userID uuid.UUID) ([]approle.Role, error)
}

// EvaluationRequest is the question. What it carries beside this is passed
// over, as the standard asks.
type EvaluationRequest struct {
	Subject struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		// Properties are what the application read in the token it checked.
		Properties map[string]json.RawMessage `json:"properties"`
	} `json:"subject"`
	Action struct {
		Name string `json:"name"`
	} `json:"action"`
	Resource struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"resource"`
}

// missing names the first member the standard requires that is not there.
func (r EvaluationRequest) missing() string {
	for _, m := range []struct{ name, value string }{
		{"subject.type", r.Subject.Type}, {"subject.id", r.Subject.ID}, {"action.name", r.Action.Name},
		{"resource.type", r.Resource.Type}, {"resource.id", r.Resource.ID},
	} {
		if m.value == "" {
			return m.name
		}
	}
	return ""
}

// Metadata handles GET /.well-known/authzen-configuration.
func (h *EvaluationHandler) Metadata(c *fiber.Ctx) error {
	base := strings.TrimRight(h.BaseURL, "/")
	return c.JSON(fiber.Map{"policy_decision_point": base, "access_evaluation_endpoint": base + evaluationPath})
}

// Evaluate handles POST /access/v1/evaluation.
func (h *EvaluationHandler) Evaluate(c *fiber.Ctx) error {
	// The answer is about now.
	c.Set(fiber.HeaderCacheControl, "no-store")
	if id := c.Get(fiber.HeaderXRequestID); id != "" {
		c.Set(fiber.HeaderXRequestID, strings.Clone(id))
	}
	id, secret, ok := clientCredentials(c, IntrospectionRequest{})
	if !ok {
		return refuseCaller(c, "evaluation", callerBasic)
	}
	caller, err := h.Callers.check(id, secret)
	if err != nil {
		return notCaller(c, err, func() error { return refuseCaller(c, "evaluation", callerBasic) })
	}
	var req EvaluationRequest
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Send a JSON object with subject, action and resource")
	}
	if name := req.missing(); name != "" {
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", name+" is required", fiber.Map{"field": name})
	}
	application, err := h.Roles.ApplicationOf(c.UserContext(), caller.TenantID, caller.ClientID)
	if errors.Is(err, approle.ErrNotFound) {
		return approle.NoApplication()
	}
	if err != nil {
		return h.failed(c, err)
	}
	allowed, reason, err := h.decide(c.UserContext(), caller.TenantID, application, req)
	if err != nil {
		return h.failed(c, err)
	}
	if allowed {
		return c.JSON(fiber.Map{"decision": true})
	}
	return c.JSON(fiber.Map{"decision": false, "context": fiber.Map{"reason": reason}})
}

// failed answers a question that could not be judged; the caller takes
// anything but an answer for no.
func (h *EvaluationHandler) failed(c *fiber.Ctx, err error) error {
	h.Logger.Error("A permission could not be evaluated", zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The question could not be judged")
}

func (h *EvaluationHandler) decide(ctx context.Context, tenantID, application uuid.UUID, req EvaluationRequest) (bool, string, error) {
	id, err := uuid.Parse(req.Subject.ID)
	if err != nil || req.Subject.Type != "user" {
		return false, approle.ReasonNotPermitted, nil
	}
	if act, has := req.Subject.Properties["act"]; has && string(act) != "null" {
		return false, approle.ReasonActingForUser, nil
	}
	u, err := h.Users.GetByID(id)
	var unknown *apierror.Public
	if errors.As(err, &unknown) {
		return false, approle.ReasonNotPermitted, nil
	}
	if err != nil {
		return false, "", err
	}
	if u.TenantID != tenantID || !u.Active || (u.IsAutomation() && !h.AutomationAccounts(tenantID)) {
		return false, approle.ReasonNotPermitted, nil
	}
	if why, err := h.Standing.Stopped(ctx, id); err != nil || why != "" {
		return false, approle.ReasonNotPermitted, err
	}
	roles, err := h.Roles.RolesOf(ctx, tenantID, application, id)
	if err != nil {
		return false, "", err
	}
	facts := approle.Facts{Automation: u.IsAutomation(), Now: time.Now(), SignedInAt: numericDate(req.Subject.Properties["auth_time"])}
	// Another type than a list of names is not a fact; it stays empty.
	if json.Unmarshal(req.Subject.Properties["amr"], &facts.Methods) != nil {
		facts.Methods = nil
	}
	allowed, reason := approle.Decide(roles, req.Resource.Type, req.Action.Name, facts)
	return allowed, reason, nil
}

// numericDate reads a time as a token states it, in seconds; anything else is
// the zero time.
func numericDate(raw json.RawMessage) time.Time {
	var seconds *float64
	if json.Unmarshal(raw, &seconds) != nil || seconds == nil || *seconds <= 0 || *seconds > math.MaxInt32*4 {
		return time.Time{}
	}
	return time.Unix(int64(*seconds), 0)
}
