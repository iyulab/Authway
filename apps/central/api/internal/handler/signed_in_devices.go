package handler

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"go.uber.org/zap"

	"authway/apps/central/api/pkg/apierror"
	"authway/apps/central/api/pkg/client"
	"authway/apps/central/api/pkg/sessiongrant"
	"authway/apps/central/api/pkg/user"
)

// Device is what is kept of the browser a session is in: what its user would
// call it, and nothing that tells where it is or which of two alike it is.
type Device struct {
	// Browser and System are names ("Chrome", "Windows"), "" when not known.
	Browser string `json:"browser"`
	System  string `json:"system"`
}

// named is a name and what a User-Agent says of it. The first that matches
// counts: a browser also names the ones it is built on or wants to pass for.
type named struct {
	name string
	said []string
}

var browserNames = []named{
	{"Edge", []string{"Edg/", "EdgA/", "EdgiOS/"}},
	{"Opera", []string{"OPR/", "OPT/"}},
	{"Samsung Internet", []string{"SamsungBrowser/"}},
	{"Whale", []string{"Whale/"}},
	{"Firefox", []string{"Firefox/", "FxiOS/"}},
	{"Chrome", []string{"Chrome/", "CriOS/"}},
	{"Safari", []string{"Safari/"}},
}

var systemNames = []named{
	{"iPhone", []string{"iPhone"}},
	{"iPad", []string{"iPad"}},
	{"Android", []string{"Android"}},
	{"Windows", []string{"Windows NT"}},
	{"ChromeOS", []string{"CrOS"}},
	{"macOS", []string{"Macintosh"}},
	{"Linux", []string{"Linux"}},
}

// deviceOf names the browser and the system of a User-Agent header.
func deviceOf(userAgent string) Device {
	name := func(known []named) string {
		for _, n := range known {
			if slices.ContainsFunc(n.said, func(s string) bool { return strings.Contains(userAgent, s) }) {
				return n.name
			}
		}
		return ""
	}
	return Device{Browser: name(browserNames), System: name(systemNames)}
}

// GrantReader tells which grants of a user may still have tokens or a session
// (sessiongrant.Store).
type GrantReader interface {
	Of(ctx context.Context, subject string) ([]sessiongrant.Grant, error)
}

// SignedInDevicesHandler shows a user the browsers they are signed in on.
type SignedInDevicesHandler struct {
	clients  client.Service
	users    user.Service
	grants   GrantReader
	sessions *AuthenticationStore
	logger   *zap.Logger
}

// NewSignedInDevicesHandler returns a SignedInDevicesHandler.
func NewSignedInDevicesHandler(clients client.Service, users user.Service, grants GrantReader, sessions *AuthenticationStore, logger *zap.Logger) *SignedInDevicesHandler {
	return &SignedInDevicesHandler{clients: clients, users: users, grants: grants, sessions: sessions, logger: logger}
}

type signedInDevice struct {
	Device
	// SignedInAt is absent when it is not known.
	SignedInAt *time.Time `json:"signed_in_at,omitempty"`
	Current    bool       `json:"current"`
}

// List serves GET /api/v1/users/signed-in-devices: one entry for each browser in
// which the user signed in and something given there still works. Sessions of one
// browser are one entry, with its last sign-in.
func (h *SignedInDevicesHandler) List(c *fiber.Ctx) error {
	u := accountScreenUser(c, h.clients, h.users, false, "see where you are signed in", "See where you are signed in on the account screen")
	if u == nil {
		return nil
	}
	subject := u.ID.String()
	devices, err := h.of(c.UserContext(), subject, c.Locals("session_id"))
	if err != nil {
		h.logger.Error("Failed to read where a user is signed in", zap.String("user_id", subject), zap.Error(err))
		return apierror.Refuse(c, fiber.StatusInternalServerError, "internal_error", "Where you are signed in could not be read. Try again shortly.")
	}
	return c.JSON(fiber.Map{"devices": devices})
}

func (h *SignedInDevicesHandler) of(ctx context.Context, subject string, current any) ([]signedInDevice, error) {
	grants, err := h.grants.Of(ctx, subject)
	if err != nil {
		return nil, err
	}
	here, _ := current.(string)
	sessions := map[string]bool{}
	byBrowser := map[string]*signedInDevice{}
	for _, g := range grants {
		if sessions[g.SessionID] {
			continue
		}
		sessions[g.SessionID] = true
		key := g.BrowserID
		if key == "" {
			key = "session " + g.SessionID
		}
		d := byBrowser[key]
		if d == nil {
			d = &signedInDevice{}
			byBrowser[key] = d
		}
		d.Current = d.Current || (here != "" && g.SessionID == here)
		if d.Device == (Device{}) {
			if d.Device, err = h.sessions.DeviceOf(g.SessionID); err != nil {
				return nil, err
			}
		}
		if a, known := h.sessions.Lookup(g.SessionID, subject); known && (d.SignedInAt == nil || a.At.After(*d.SignedInAt)) {
			at := a.At.UTC()
			d.SignedInAt = &at
		}
	}
	devices := make([]signedInDevice, 0, len(byBrowser))
	for _, d := range byBrowser {
		devices = append(devices, *d)
	}
	slices.SortFunc(devices, func(a, b signedInDevice) int {
		if a.Current != b.Current {
			if a.Current {
				return -1
			}
			return 1
		}
		var x, y time.Time
		if a.SignedInAt != nil {
			x = *a.SignedInAt
		}
		if b.SignedInAt != nil {
			y = *b.SignedInAt
		}
		if order := y.Compare(x); order != 0 {
			return order
		}
		return strings.Compare(a.Browser+a.System, b.Browser+b.System)
	})
	return devices, nil
}
