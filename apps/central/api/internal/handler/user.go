package handler

import (
	"authway/apps/central/api/pkg/serviceclient"
	"authway/apps/central/api/pkg/tenantscope"
	"errors"
	"strconv"
	"strings"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/internal/service"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/console"
	"authway/apps/central/api/pkg/user"
	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

type UserHandler struct {
	services     *service.Services
	hydraClient  *hydra.Client
	logger       *zap.Logger
	validator    *validator.Validate
	auditService audit.Service
	people       *user.People
	operators    *console.Service
}

// KeepsAnOperator refuses whoever suspends or deletes the last operator, but the
// admin key: it needs none to come back in.
func (h *UserHandler) KeepsAnOperator(operators *console.Service) { h.operators = operators }

// endingAccount runs end, which suspends or deletes the account id for the
// caller of c, unless KeepsAnOperator says no.
func (h *UserHandler) endingAccount(c *fiber.Ctx, id uuid.UUID, end func() error) error {
	_, account := c.Locals(console.AccountLocal).(uuid.UUID)
	scope, _ := tenantscope.ScopeOf(c)
	if adminKey := scope.IsPlatform() && !account; adminKey || h.operators == nil {
		return end()
	}
	return h.operators.EndingAccount(c.Context(), id, end)
}

// NamesPeopleManagers lets a user update name a people manager.
func (h *UserHandler) NamesPeopleManagers(people *user.People) *UserHandler {
	h.people = people
	return h
}

func NewUserHandler(services *service.Services, hydraClient *hydra.Client, logger *zap.Logger, auditService audit.Service) *UserHandler {
	return &UserHandler{
		services:     services,
		hydraClient:  hydraClient,
		logger:       logger,
		validator:    validator.New(),
		auditService: auditService,
	}
}

// logAudit emits a best-effort audit entry for a user admin write path. See
// ClientHandler.logAudit — same contract: nil auditService is tolerated, and
// LogAsync may drop on buffer overflow (not acceptable for auth-failure paths,
// which use sync Log instead).
func (h *UserHandler) logAudit(c *fiber.Ctx, tenantID uuid.UUID, action audit.AuditAction, resourceID string, extra map[string]any) {
	if h.auditService == nil {
		return
	}
	entry := audit.EntryFromFiber(c, tenantID, action, "user", resourceID)
	for k, v := range extra {
		entry.Details[k] = v
	}
	h.auditService.LogAsync(entry)
}

// List handles listing users with pagination and optional tenant filtering
func (h *UserHandler) List(c *fiber.Ctx) error {
	// Parse query parameters
	limitStr := c.Query("limit", "20")
	offsetStr := c.Query("offset", "0")
	// The tenant a call names in X-Tenant-ID, as everywhere else in the admin
	// API; tenant_id in the query is the older way of saying it. A call that
	// names none lists every tenant's users — when its caller administers every
	// tenant; any other caller names one of its tenants.
	tenantID, named, err := tenantscope.Named(c)
	if err != nil {
		return err
	}
	if scope, _ := tenantscope.ScopeOf(c); !named && !scope.IsAll() {
		return apierror.Refuse(c, fiber.StatusBadRequest, "tenant_required",
			"name the tenant with the "+tenantscope.Header+" header or the tenant_id query parameter")
	}

	limit, err := strconv.Atoi(limitStr)
	switch {
	case err != nil || limit < 1:
		limit = 20
	case limit > 100:
		// A page holds at most 100; asking for more gets the most, not the default.
		limit = 100
	}

	offset, err := strconv.Atoi(offsetStr)
	if err != nil || offset < 0 {
		offset = 0
	}

	var users []*user.User
	var total int64

	// If tenant_id is provided, filter by tenant
	if named {
		list := h.services.UserService.GetByTenant
		if serviceclient.IsAgent(c) {
			list = h.services.UserService.AutomationByTenant
		}
		users, total, err = list(tenantID, limit, offset)
		if err != nil {
			h.logger.Error("Failed to list users by tenant", zap.Error(err), zap.String("tenant_id", tenantID.String()))
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to retrieve users")
		}
	} else {
		users, total, err = h.services.UserService.List(limit, offset)
		if err != nil {
			h.logger.Error("Failed to list users", zap.Error(err))
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to retrieve users")
		}
	}

	// Convert to public user objects
	publicUsers := make([]user.PublicUser, len(users))
	for i, u := range users {
		publicUsers[i] = u.ToPublic()
	}

	return c.JSON(fiber.Map{
		"users":  publicUsers,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// SearchUsersRequest finds a tenant's users by what someone answering them
// knows: the whole address, or some text of the name or the address. Either
// travels in the body, not the URL, so it stays out of access logs.
type SearchUsersRequest struct {
	Email string `json:"email" validate:"required_without=Text,excluded_with=Text,omitempty,email"`
	Text  string `json:"text" validate:"max=200"`
	// Limit and Offset page through what Text finds.
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// Search lists the users of the request's tenant with the given address, or
// whose name or address holds the given text, compared without regard to case.
func (h *UserHandler) Search(c *fiber.Ctx) error {
	tenantID, err := tenantscope.FromRequest(c)
	if err != nil {
		return err
	}
	var req SearchUsersRequest
	if err := c.BodyParser(&req); err != nil {
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", "Invalid request body", fiber.Map{"field": "email"})
	}
	req.Text = strings.TrimSpace(req.Text)
	if err := h.validator.Struct(&req); err != nil {
		return apierror.Invalid(c, err)
	}
	var found []*user.User
	var total int64
	if req.Email != "" {
		found, err = h.services.UserService.FindByEmail(tenantID, req.Email)
		total = int64(len(found))
	} else {
		if req.Limit < 1 {
			req.Limit = 20
		}
		found, total, err = h.services.UserService.Search(tenantID, req.Text, min(req.Limit, 100), max(req.Offset, 0))
	}
	if err != nil {
		h.logger.Error("Failed to search users", zap.Error(err), zap.String("tenant_id", tenantID.String()))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "Failed to search users")
	}
	users := make([]user.PublicUser, len(found))
	for i, u := range found {
		users[i] = u.ToPublic()
	}
	return c.JSON(fiber.Map{"users": users, "total": total})
}

// admit refuses, as not found, a user of another tenant than the request
// names. A missing user is left to the caller's own answer.
func (h *UserHandler) admit(c *fiber.Ctx, id uuid.UUID) error {
	found, err := h.services.UserService.GetByID(id)
	if err != nil {
		return nil
	}
	return tenantscope.Admit(c, found.TenantID, "User not found")
}

// Get handles getting a specific user by ID
func (h *UserHandler) Get(c *fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid user ID")
	}
	if err := h.admit(c, id); err != nil {
		return err
	}

	foundUser, err := h.services.UserService.GetByID(id)
	if err != nil {
		h.logger.Error("Failed to get user", zap.Error(err), zap.String("id", idStr))
		return fiber.NewError(fiber.StatusNotFound, "User not found")
	}

	return c.JSON(fiber.Map{
		"user": foundUser.ToPublic(),
	})
}

// Update handles updating user information
func (h *UserHandler) Update(c *fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid user ID")
	}
	if err := h.admit(c, id); err != nil {
		return err
	}

	var req user.UpdateUserRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if err := h.validator.Struct(&req); err != nil {
		return apierror.Invalid(c, err)
	}

	// Before-state snapshot for audit diff. A miss surfaces as the same 404
	// Update would raise, so we let Update own the canonical error path.
	beforeUser, _ := h.services.UserService.GetByID(id)

	if req.PeopleManager != nil {
		if err := h.namePeopleManager(c, beforeUser, *req.PeopleManager); err != nil {
			return err
		}
	}

	var updatedUser *user.User
	update := func() (err error) {
		updatedUser, err = h.services.UserService.Update(id, &req)
		return err
	}
	if req.Active != nil && !*req.Active {
		err = h.endingAccount(c, id, update)
	} else {
		err = update()
	}
	if errors.Is(err, console.ErrLastOperator) {
		return refuseLastOperator()
	}
	if err != nil {
		h.logger.Error("Failed to update user", zap.Error(err), zap.String("id", idStr))
		return fiber.NewError(fiber.StatusNotFound, apierror.Message(err, "user not found"))
	}

	h.logger.Info("User updated successfully", zap.String("id", idStr))

	if beforeUser != nil && beforeUser.Active != updatedUser.Active {
		action := audit.ActionUserSuspended
		if updatedUser.Active {
			action = audit.ActionUserReactivated
		}
		h.logAudit(c, updatedUser.TenantID, action, updatedUser.ID.String(), map[string]any{"email": updatedUser.Email})
	}
	if req.Name != nil || req.AvatarURL != nil {
		h.logProfileChange(c, beforeUser, updatedUser)
	}
	// Suspending ends the account's sessions, so its refresh tokens stop
	// working and its applications are told; signing in again is refused at
	// the sign-in steps. Asked again, it ends them again — a suspension whose
	// sessions could not be ended is completed by repeating it.
	if req.Active != nil && !*req.Active {
		if err := h.hydraClient.RevokeUserSessions(updatedUser.ID.String()); err != nil && !errors.Is(err, hydra.ErrApplicationsNotNotified) {
			h.logger.Error("Suspended a user, but could not end their sessions", zap.String("id", idStr), zap.Error(err))
			return apierror.RefuseWith(c, fiber.StatusBadGateway, "authorization_server_unavailable",
				"The account is suspended, but its sessions could not be ended",
				fiber.Map{"hint": "Send the same request again to end them."})
		}
	}

	return c.JSON(fiber.Map{
		"message": "User updated successfully",
		"user":    updatedUser.ToPublic(),
	})
}

// namePeopleManager marks the account a people manager, or no longer one. Who
// manages the tenant's people is its owner's to say, and the platform's: a
// caller that administers only its contents is refused.
func (h *UserHandler) namePeopleManager(c *fiber.Ctx, u *user.User, manager bool) error {
	if u == nil || h.people == nil {
		return fiber.NewError(fiber.StatusNotFound, "user not found")
	}
	scope, _ := tenantscope.ScopeOf(c)
	if role, _ := scope.Role(u.TenantID); role != tenantscope.RoleOwner && !scope.IsPlatform() {
		return apierror.Reject(fiber.StatusForbidden, "insufficient_scope", "Only an owner of the tenant can say who manages its people.")
	}
	if u.PeopleManager == manager {
		return nil
	}
	if err := h.people.Name(u, manager); errors.Is(err, user.ErrCannotManagePeople) {
		return apierror.Reject(fiber.StatusConflict, "cannot_manage_people", err.Error())
	} else if err != nil {
		h.logger.Error("Failed to name a people manager", zap.String("id", u.ID.String()), zap.Error(err))
		return apierror.Reject(fiber.StatusInternalServerError, "internal_server_error", "The people manager could not be changed.")
	}
	h.logAudit(c, u.TenantID, managerChange(manager), u.ID.String(), map[string]any{"email": u.Email})
	return nil
}

// logProfileChange records an administrator's change to a user's name or
// picture, with what each was before when it changed.
func (h *UserHandler) logProfileChange(c *fiber.Ctx, beforeUser, updatedUser *user.User) {
	auditDetails := map[string]any{
		"email": updatedUser.Email,
	}
	if beforeUser != nil {
		if !stringPtrEqual(beforeUser.Name, updatedUser.Name) {
			auditDetails["name_before"] = stringPtrValue(beforeUser.Name)
			auditDetails["name_after"] = stringPtrValue(updatedUser.Name)
		}
		if !stringPtrEqual(beforeUser.AvatarURL, updatedUser.AvatarURL) {
			auditDetails["avatar_url_before"] = stringPtrValue(beforeUser.AvatarURL)
			auditDetails["avatar_url_after"] = stringPtrValue(updatedUser.AvatarURL)
		}
	}
	h.logAudit(c, updatedUser.TenantID, audit.ActionUserUpdated, updatedUser.ID.String(), auditDetails)
}

// Delete handles deleting a user
func (h *UserHandler) Delete(c *fiber.Ctx) error {
	idStr := c.Params("id")
	id, err := uuid.Parse(idStr)
	if err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid user ID")
	}
	if err := h.admit(c, id); err != nil {
		return err
	}
	if err := h.Remove(c, id); err != nil {
		return err
	}
	return c.JSON(fiber.Map{
		"message": "User deleted successfully",
	})
}

// Remove deletes the account id for the caller of c, its sessions and tokens
// with it, and records that. The caller was let act on the account's tenant.
func (h *UserHandler) Remove(c *fiber.Ctx, id uuid.UUID) error {
	// Snapshot before deletion — the row disappears, so without this the audit
	// entry cannot answer "which tenant did the deleted user belong to?"
	beforeUser, err := h.services.UserService.GetByID(id)
	if err != nil {
		return fiber.NewError(fiber.StatusNotFound, apierror.Message(err, "user not found"))
	}

	// The user's sessions and tokens end with the account.
	err = h.endingAccount(c, id, func() error {
		return removeAccount(h.hydraClient, id, h.services.UserService.Delete)
	})
	if errors.Is(err, console.ErrLastOperator) {
		return refuseLastOperator()
	}
	if err != nil {
		h.logger.Error("Failed to delete user", zap.Error(err), zap.String("id", id.String()))
		return apierror.Reject(fiber.StatusBadGateway, "authorization_server_unavailable", "The user could not be deleted. Try again shortly.")
	}

	h.logger.Info("User deleted successfully", zap.String("id", id.String()))

	if beforeUser != nil {
		h.logAudit(c, beforeUser.TenantID, audit.ActionUserDeleted, beforeUser.ID.String(), map[string]any{
			"email": beforeUser.Email,
		})
	}
	return nil
}

func stringPtrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func stringPtrValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
