package handler

import (
	"errors"

	"authway/apps/central/api/internal/hydra"
	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/audit"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/group"
	"authway/apps/central/api/pkg/invitation"
	"authway/apps/central/api/pkg/tenantscope"
	"authway/apps/central/api/pkg/user"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

// PeopleHandler serves the people page: a person of the tenant marked as a
// people manager invites, suspends and removes its other people. The tenant is
// the manager's own and never a parameter, and the account screen's token is
// the only one it takes: an application that holds a manager's token cannot
// manage people with it.
type PeopleHandler struct {
	people *user.People
	// manages is People.Manages.
	manages      func(*user.User) (bool, error)
	users        user.Service
	clients      client.Service
	invitations  *invitation.Handler
	mail         *EmailHandler
	hydra        *hydra.Client
	organization func(tenantID uuid.UUID) string
	audits       audit.Service
	logger       *zap.Logger
	groups       PeopleGroups
}

// PeopleGroups is what the page does with the tenant's groups.
type PeopleGroups struct {
	Groups *group.Handler
	// Editable says whether the tenant lets its people managers change who is
	// in its groups.
	Editable func(tenantID uuid.UUID) bool
}

func NewPeopleHandler(people *user.People, users user.Service, clients client.Service, invitations *invitation.Handler, mail *EmailHandler, hc *hydra.Client, organization func(uuid.UUID) string, groups PeopleGroups, audits audit.Service, logger *zap.Logger) *PeopleHandler {
	return &PeopleHandler{people: people, manages: people.Manages, users: users, clients: clients, invitations: invitations, mail: mail, hydra: hc, organization: organization, groups: groups, audits: audits, logger: logger}
}

// RegisterRoutes puts the page's calls under /people. signedIn authenticates
// the person's token; sendLimit bounds the invitation mail one manager can
// have sent.
func (h *PeopleHandler) RegisterRoutes(v1 fiber.Router, signedIn, sendLimit fiber.Handler) {
	people := v1.Group("/people", signedIn, h.manager)
	people.Get("/", h.List)
	people.Get("/organization", h.Organization)
	people.Post("/invitations", sendLimit, h.invitations.CreateInvitation)
	people.Post("/invitations/:id/resend", sendLimit, h.invitations.ResendInvitation)
	people.Delete("/invitations/:id", h.invitations.RevokeInvitation)
	people.Post("/signup-requests/:id/approve", sendLimit, h.invitations.ApproveRequest)
	people.Post("/signup-requests/:id/refuse", h.invitations.RefuseRequest)
	people.Get("/groups", h.editsGroups, h.groups.Groups.List)
	people.Put("/:id/groups/:group", h.editsGroups, h.addToGroup)
	people.Delete("/:id/groups/:group", h.editsGroups, h.removeFromGroup)
	people.Put("/:id", h.Update)
	people.Delete("/:id", h.Delete)
	people.Post("/:id/password-reset", h.SendPasswordReset)
	people.Delete("/:id/sessions", h.EndSessions)
}

// managerLocal is the fiber.Ctx local that holds the manager's account.
const managerLocal = "people_manager"

func managerOf(c *fiber.Ctx) *user.User { return c.Locals(managerLocal).(*user.User) }

// manager lets a call through whose token is the account screen's and whose
// person is a people manager now. What follows is recorded as theirs and
// reaches their tenant only.
func (h *PeopleHandler) manager(c *fiber.Ctx) error {
	id, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Sign in to manage people.")
	}
	clientID, _ := c.Locals("client_id").(string)
	cl, err := h.clients.GetByClientID(clientID)
	if err != nil || !cl.IsAccountScreen() {
		return apierror.Refuse(c, fiber.StatusForbidden, "account_application_required",
			"Manage people on the people page: a token another application holds for you cannot.")
	}
	u, err := h.users.GetByID(id)
	if err != nil || !u.Active || u.TenantID != cl.TenantID {
		return apierror.Refuse(c, fiber.StatusUnauthorized, "unauthorized", "Sign in to manage people.")
	}
	manages, err := h.manages(u)
	if err != nil {
		h.logger.Error("Failed to read whether a person manages people", zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "The people could not be read. Try again shortly.")
	}
	if !manages {
		return apierror.Refuse(c, fiber.StatusForbidden, "people_manager_required", "Only a people manager of the organization can do this.")
	}
	c.Locals(managerLocal, u)
	c.Locals("actor_type", "user")
	c.Locals("actor_id", u.ID)
	c.Locals("actor_email", u.Email)
	tenantscope.SetScope(c, tenantscope.Only(map[uuid.UUID]tenantscope.Role{u.TenantID: tenantscope.RoleService}))
	return c.Next()
}

// Organization handles GET /api/v1/people/organization: what the page shows
// around the list.
func (h *PeopleHandler) Organization(c *fiber.Ctx) error {
	me := managerOf(c)
	applications, err := h.people.Applications(me.TenantID)
	if err != nil {
		return h.failed(c, "read the tenant's applications", err)
	}
	return c.JSON(fiber.Map{
		"name":         h.organization(me.TenantID),
		"me":           me.ID,
		"applications": applications,
		// An invitation and a password reset go by mail. Where there is none
		// (sends_mail false) inviting answers with the link instead.
		"sends_mail":   true,
		"edits_groups": h.groups.Editable(me.TenantID),
	})
}

// editsGroups lets a call through where the tenant lets its people managers
// change its groups.
func (h *PeopleHandler) editsGroups(c *fiber.Ctx) error {
	if !h.groups.Editable(managerOf(c).TenantID) {
		return apierror.Refuse(c, fiber.StatusForbidden, "groups_not_editable", "An administrator of the organization keeps its groups.")
	}
	return c.Next()
}

// addToGroup handles PUT /api/v1/people/:id/groups/:group. An application may
// give a group's members a great deal, so it needs a recent sign-in, as naming a
// manager does; taking someone out does not, as suspending them does not.
func (h *PeopleHandler) addToGroup(c *fiber.Ctx) error {
	if !signedInRecently(c) {
		return refuseStaleSignIn(c, "Sign in again to put someone in a group.")
	}
	return h.setGroup(c, true)
}

// removeFromGroup handles DELETE /api/v1/people/:id/groups/:group.
func (h *PeopleHandler) removeFromGroup(c *fiber.Ctx) error { return h.setGroup(c, false) }

func (h *PeopleHandler) setGroup(c *fiber.Ctx, in bool) error {
	id, ok := h.named(c)
	groupID, err := uuid.Parse(c.Params("group"))
	if !ok || err != nil {
		return h.notFound(c)
	}
	me := managerOf(c)
	if _, err := h.people.Get(me.TenantID, id); err != nil {
		return h.refused(c, "read a person", err)
	}
	return h.groups.Groups.SetMember(c, me.TenantID, groupID, id, in, true)
}

// List handles GET /api/v1/people?state=&q=&limit=&offset=.
func (h *PeopleHandler) List(c *fiber.Ctx) error {
	q := user.PeopleQuery{State: c.Query("state"), Text: c.Query("q"), Limit: c.QueryInt("limit", 50), Offset: max(c.QueryInt("offset", 0), 0)}
	switch q.State {
	case "", user.PersonActive, user.PersonInvited, user.PersonSuspended, user.PersonWaiting:
	default:
		return apierror.RefuseWith(c, fiber.StatusBadRequest, "invalid_request", "state must be one of active, invited, suspended, waiting", fiber.Map{"field": "state"})
	}
	if q.Limit < 1 {
		q.Limit = 50
	}
	q.Limit = min(q.Limit, 100)
	me := managerOf(c)
	people, total, err := h.people.List(me.TenantID, me.ID, q)
	if err != nil {
		return h.failed(c, "list people", err)
	}
	return c.JSON(fiber.Map{"people": people, "total": total, "limit": q.Limit, "offset": q.Offset})
}

// UpdatePersonRequest changes one thing about a person.
type UpdatePersonRequest struct {
	// Active false suspends the account and ends its sessions; true lifts it.
	Active *bool `json:"active"`
	// PeopleManager names the person a people manager, or no longer one.
	PeopleManager *bool `json:"people_manager"`
}

// Update handles PUT /api/v1/people/:id.
func (h *PeopleHandler) Update(c *fiber.Ctx) error {
	id, ok := h.named(c)
	if !ok {
		return h.notFound(c)
	}
	var req UpdatePersonRequest
	if err := c.BodyParser(&req); err != nil || (req.Active == nil) == (req.PeopleManager == nil) {
		return apierror.Refuse(c, fiber.StatusBadRequest, "invalid_request", "Send either active or people_manager.")
	}
	me := managerOf(c)
	if req.PeopleManager != nil {
		if !signedInRecently(c) {
			return refuseStaleSignIn(c, "Sign in again to change who manages people.")
		}
		u, err := h.people.SetManager(me.TenantID, id, *req.PeopleManager)
		if err != nil {
			return h.refused(c, "change a people manager", err)
		}
		h.record(c, managerChange(*req.PeopleManager), u)
		return c.JSON(fiber.Map{"message": "Changed"})
	}
	u, err := h.people.SetActive(me.TenantID, id, *req.Active)
	if err != nil {
		return h.refused(c, "suspend or restore a person", err)
	}
	if *req.Active {
		h.record(c, audit.ActionUserReactivated, u)
		return c.JSON(fiber.Map{"message": "Changed"})
	}
	h.record(c, audit.ActionUserSuspended, u)
	if err := endEverySession(h.hydra, h.logger, u.ID); err != nil {
		h.logger.Error("Suspended a person, but could not end their sessions", zap.String("user_id", u.ID.String()), zap.Error(err))
		return apierror.RefuseWith(c, fiber.StatusBadGateway, "authorization_server_unavailable",
			"The account is suspended, but its sessions could not be ended",
			fiber.Map{"hint": "Send the same request again to end them."})
	}
	return c.JSON(fiber.Map{"message": "Changed"})
}

// Delete handles DELETE /api/v1/people/:id.
func (h *PeopleHandler) Delete(c *fiber.Ctx) error {
	id, ok := h.named(c)
	if !ok {
		return h.notFound(c)
	}
	if !signedInRecently(c) {
		return refuseStaleSignIn(c, "Sign in again to delete an account.")
	}
	me := managerOf(c)
	u, err := h.people.Get(me.TenantID, id)
	if err != nil {
		return h.refused(c, "delete a person", err)
	}
	if err := removePerson(h.hydra, h.people, u); err != nil {
		return h.refused(c, "delete a person", err)
	}
	h.record(c, audit.ActionUserDeleted, u)
	return c.JSON(fiber.Map{"message": "Deleted"})
}

// removePerson is removeAccount for an act the last people manager is kept
// from. It asks before the sessions end, so that a refusal changes nothing.
func removePerson(hc *hydra.Client, people *user.People, u *user.User) error {
	if err := people.MayGo(u); err != nil {
		return err
	}
	return removeAccount(hc, u.ID, func(id uuid.UUID) error { return people.Delete(u.TenantID, id) })
}

// SendPasswordReset handles POST /api/v1/people/:id/password-reset: the person
// is mailed a link; the manager never sees it.
func (h *PeopleHandler) SendPasswordReset(c *fiber.Ctx) error {
	id, ok := h.named(c)
	if !ok {
		return h.notFound(c)
	}
	u, err := h.people.Get(managerOf(c).TenantID, id)
	if err != nil {
		return h.refused(c, "read a person", err)
	}
	if !u.Active {
		return apierror.Refuse(c, fiber.StatusConflict, "account_suspended", "Lift the suspension first: a suspended account cannot sign in with a new password.")
	}
	clientID, _ := c.Locals("client_id").(string)
	sent, err := h.mail.MailReset(c, u, clientID)
	if err != nil {
		return h.failed(c, "mail a password reset", err)
	}
	if !sent {
		return apierror.Refuse(c, fiber.StatusTooManyRequests, "too_many_requests", "This person was sent several password reset mails lately. Try again later.")
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"message": "A password reset link has been sent"})
}

func (h *PeopleHandler) named(c *fiber.Ctx) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Params("id"))
	return id, err == nil
}

func (h *PeopleHandler) notFound(c *fiber.Ctx) error {
	return apierror.Refuse(c, fiber.StatusNotFound, "not_found", "Nobody here has that id.")
}

func (h *PeopleHandler) refused(c *fiber.Ctx, what string, err error) error {
	switch {
	case errors.Is(err, user.ErrUserNotFound):
		return h.notFound(c)
	case errors.Is(err, user.ErrLastPeopleManager):
		return refuseLastPeopleManager(c)
	}
	return h.failed(c, what, err)
}

func (h *PeopleHandler) failed(c *fiber.Ctx, what string, err error) error {
	h.logger.Error("People page: failed to "+what, zap.Error(err))
	return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_server_error", "This could not be done. Try again shortly.")
}

func refuseLastPeopleManager(c *fiber.Ctx) error {
	return apierror.Refuse(c, fiber.StatusConflict, "last_people_manager", "This is the only active people manager. Name another first.")
}

func managerChange(manager bool) audit.AuditAction {
	if manager {
		return audit.ActionUserPeopleManagerNamed
	}
	return audit.ActionUserPeopleManagerRemoved
}

func (h *PeopleHandler) record(c *fiber.Ctx, action audit.AuditAction, u *user.User) {
	if h.audits == nil {
		return
	}
	entry := audit.EntryFromFiber(c, u.TenantID, action, "user", u.ID.String())
	entry.Details["email"] = u.Email
	h.audits.LogAsync(entry)
}
