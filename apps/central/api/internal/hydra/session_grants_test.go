package hydra

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"authway/apps/central/api/pkg/sessiongrant"
)

type fakeGrants struct {
	grants    []sessiongrant.Grant
	err       error
	forgotten []string
}

func (f *fakeGrants) Of(context.Context, string) ([]sessiongrant.Grant, error) {
	return f.grants, f.err
}

func (f *fakeGrants) Forget(_ context.Context, ids []string) error {
	f.forgotten = append(f.forgotten, ids...)
	return nil
}

// The authorization server lists the consent of session "here" that the user
// was asked for, and one whose session has ended. It says nothing of the
// remembered ones: the second application of "here", and all of "phone".
const listedConsents = `[
	{"consent_request_id":"asked","consent_request":{"login_session_id":"here","client":{"client_id":"web"}}},
	{"consent_request_id":"tool","consent_request":{"login_session_id":"","client":{"client_id":"tool"}}}
]`

func unlistedGrants() *fakeGrants {
	return &fakeGrants{grants: []sessiongrant.Grant{
		{ConsentID: "asked", SessionID: "here", ClientID: "web"},
		{ConsentID: "remembered", SessionID: "here", ClientID: "web-2"},
		{ConsentID: "tool", SessionID: "before", ClientID: "tool"},
		{ConsentID: "tool-here", SessionID: "here", ClientID: "tool"},
		{ConsentID: "phone", SessionID: "phone", ClientID: "web"},
	}}
}

func endingWith(t *testing.T, listStatus int, refuses string, grants *fakeGrants, end func(*Client) error) (ended []string, err error) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.WriteHeader(listStatus)
			_, _ = w.Write([]byte(listedConsents))
			return
		}
		q := r.URL.Query()
		id := q.Get("sid") + q.Get("consent_request_id") + q.Get("subject")
		if id == refuses {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		ended = append(ended, strings.TrimPrefix(r.URL.Path, "/admin/oauth2/auth/sessions/")+":"+id)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	c.Grants = grants
	err = end(c)
	return ended, err
}

func TestSignOutSession(t *testing.T) {
	signOut := func(c *Client) error {
		return c.SignOutSession("user-1", "here", "", func(id string) (bool, error) { return id == "tool", nil })
	}
	for name, tc := range map[string]struct {
		list    int
		refuses string
		readErr error
		want    string
		err     bool
	}{
		"what was given in it, listed or not":         {200, "", nil, "login:here consent:asked consent:remembered", false},
		"one that cannot be ended keeps no other":     {200, "asked", nil, "login:here consent:remembered", true},
		"the list cannot be read":                     {500, "", nil, "login:here consent:asked consent:remembered", true},
		"what was written down cannot be read":        {200, "", errors.New("down"), "login:here consent:asked", true},
		"the applications could not be told, no more": {200, "here", nil, "consent:asked consent:remembered", true},
	} {
		grants := unlistedGrants()
		if tc.readErr != nil {
			grants = &fakeGrants{err: tc.readErr}
		}
		ended, err := endingWith(t, tc.list, tc.refuses, grants, signOut)
		if strings.Join(ended, " ") != tc.want || (err != nil) != tc.err {
			t.Errorf("%s: ended %v, err %v; want %s", name, ended, err, tc.want)
		}
		if tc.refuses == "here" && !errors.Is(err, ErrApplicationsNotNotified) {
			t.Errorf("%s: err %v", name, err)
		}
		if name == "one that cannot be ended keeps no other" && !slices.Equal(grants.forgotten, []string{"remembered"}) {
			t.Errorf("forgot %v", grants.forgotten)
		}
	}
	if ended, err := endingWith(t, 200, "", unlistedGrants(), func(c *Client) error { return c.SignOutSession("user-1", "", "", nil) }); err != nil || !slices.Contains(ended, "consent:user-1") {
		t.Errorf("no session named: ended %v, err %v; want all of them", ended, err)
	}
}

// A device whose every consent was remembered is on no list of the
// authorization server: changing the password left its tokens working, and its
// applications were not told of any sign-out.
func TestEndingTheOtherSessionsReachesThoseTheListLeavesOut(t *testing.T) {
	ended, err := endingWith(t, 200, "", unlistedGrants(), func(c *Client) error { return c.RevokeOtherSessions("user-1", "here") })
	if want := "login:before login:phone consent:tool consent:phone"; err != nil || strings.Join(ended, " ") != want {
		t.Errorf("ended %v, err %v; want %s", ended, err, want)
	}
	ended, err = endingWith(t, 200, "", unlistedGrants(), func(c *Client) error { return c.RevokeUserSessions("user-1") })
	if want := "login:here login:before login:phone login:user-1 consent:user-1"; err != nil || strings.Join(ended, " ") != want {
		t.Errorf("ended %v, err %v; want %s", ended, err, want)
	}
}

// A sign-in on its way is stopped by the note, so the note comes first.
func TestSignOutSession_IsNotedFirst(t *testing.T) {
	c, calls := sessionsServer(t, http.StatusOK, `[]`)
	c.SessionEnding = func(sessionID, asking string) error {
		if sessionID != "here" || asking != "web" || len(*calls) != 0 {
			t.Errorf("noted %q after %v", sessionID, *calls)
		}
		return errors.New("store unreachable")
	}
	if err := c.SignOutSession("user-1", "here", "web", nil); err == nil || errors.Is(err, ErrApplicationsNotNotified) {
		t.Errorf("err = %v, want the failure to note it", err)
	}
}

// Signing in again gives the browser another session: signing out of the last
// ends what was given in all of them, and nothing of another browser.
func TestSignOutSession_ReachesTheEarlierSessionsOfTheBrowser(t *testing.T) {
	for name, known := range map[string]string{"known of the session": "b-1", "known of what it was given": ""} {
		grants := &fakeGrants{grants: []sessiongrant.Grant{
			{ConsentID: "now", SessionID: "here", BrowserID: "b-1", ClientID: "web"},
			{ConsentID: "earlier", SessionID: "before", BrowserID: "b-1", ClientID: "web"},
			{ConsentID: "tool", SessionID: "before", BrowserID: "b-1", ClientID: "tool"},
			{ConsentID: "phone", SessionID: "phone", BrowserID: "b-2", ClientID: "web"},
			{ConsentID: "old", SessionID: "old", ClientID: "web"},
		}}
		var noted []string
		ended, err := endingWith(t, 200, "", grants, func(c *Client) error {
			c.BrowserOf = func(string) (string, error) { return known, nil }
			c.SessionEnding = func(sessionID, _ string) error { noted = append(noted, sessionID); return nil }
			return c.SignOutSession("user-1", "here", "", func(id string) (bool, error) { return id == "tool", nil })
		})
		// "asked" is on the authorization server's own list.
		if want := "login:here login:before consent:asked consent:now consent:earlier"; err != nil || strings.Join(ended, " ") != want {
			t.Errorf("%s: ended %v, err %v; want %s", name, ended, err, want)
		}
		if strings.Join(noted, " ") != "here before" {
			t.Errorf("%s: noted %v", name, noted)
		}
	}
	ended, err := endingWith(t, 200, "", unlistedGrants(), func(c *Client) error {
		c.BrowserOf = func(string) (string, error) { return "", errors.New("unreachable") }
		return c.SignOutSession("user-1", "here", "", nil)
	})
	if err == nil || !slices.Contains(ended, "consent:remembered") {
		t.Errorf("the browser cannot be read: ended %v, err %v; want its own session ended and the failure told", ended, err)
	}
	ended, err = endingWith(t, 200, "", unlistedGrants(), func(c *Client) error {
		return c.SignOutSession("user-1", "here", "", func(id string) (bool, error) {
			if id == "tool" {
				return false, errors.New("unreachable")
			}
			return false, nil
		})
	})
	if want := "login:here consent:asked consent:remembered"; err == nil || strings.Join(ended, " ") != want {
		t.Errorf("whether it stays cannot be told: ended %v, err %v; want %s and the failure told", ended, err, want)
	}
}
