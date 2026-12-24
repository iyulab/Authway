package logindomain

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPagesSite(t *testing.T) {
	ctx := context.Background()
	var asked, answer string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = strings.TrimSpace(r.Method + " " + r.URL.Path + " " + string(body))
		if r.Header.Get("Authorization") != "Bearer token-1" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	site := NewPagesSite(srv.URL, "acct", "screens", "token-1")
	const domains = "/accounts/acct/pages/projects/screens/domains"

	for _, tc := range []struct {
		result string
		want   SiteHost
	}{
		{`{"status":"initializing"}`, SiteHost{Status: hostPending}},
		{`{"status":"pending","verification_data":{"error_message":"CNAME record not set"}}`, SiteHost{Status: hostPending, Message: "CNAME record not set"}},
		{`{"status":"active"}`, SiteHost{Status: hostActive}},
		{`{"status":"error","verification_data":{"error_message":"CNAME record not set"}}`, SiteHost{Status: hostFailed, Message: "CNAME record not set"}},
		{`{"status":"blocked"}`, SiteHost{Status: hostFailed, Message: "blocked"}},
	} {
		answer = `{"success":true,"result":` + tc.result + `}`
		if got, err := site.Find(ctx, "login.example.org"); err != nil || got != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.result, got, err, tc.want)
		}
	}
	if want := "GET " + domains + "/login.example.org"; asked != want {
		t.Errorf("Find asked %q, want %q", asked, want)
	}
	if _, err := site.Add(ctx, "login.example.org"); err != nil || asked != "POST "+domains+` {"name":"login.example.org"}` {
		t.Errorf("Add asked %q: %v", asked, err)
	}
	if _, err := site.Retry(ctx, "login.example.org"); err != nil || asked != "PATCH "+domains+"/login.example.org" {
		t.Errorf("Retry asked %q: %v", asked, err)
	}

	status, answer = http.StatusNotFound, `{"success":false,"errors":[{"code":8000021,"message":"not found"}]}`
	if _, err := site.Find(ctx, "login.example.org"); !errors.Is(err, errNoSuchHost) {
		t.Errorf("a host the site does not have: %v", err)
	}
	if err := site.Remove(ctx, "login.example.org"); err != nil {
		t.Errorf("removing a host the site does not have: %v", err)
	}
	answer = `{"success":false,"errors":[{"code":8000007,"message":"Project not found"}]}`
	if _, err := site.Find(ctx, "login.example.org"); err == nil || errors.Is(err, errNoSuchHost) {
		t.Errorf("a project that does not exist: %v", err)
	}
	status, answer = http.StatusForbidden, `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`
	if _, err := site.Find(ctx, "login.example.org"); err == nil || errors.Is(err, errNoSuchHost) {
		t.Errorf("a refused token: %v", err)
	}
}
