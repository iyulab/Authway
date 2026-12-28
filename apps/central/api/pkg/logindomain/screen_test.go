package logindomain

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"authway/apps/central/api/pkg/outbound"
)

// The mark is what the login screen's page carries.
func TestScreen_KnowsTheLoginScreen(t *testing.T) {
	page, err := os.ReadFile("../../../../branding/auth-ui/index.html")
	if os.IsNotExist(err) {
		t.Skip("the login screen's source is not here")
	}
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, screenMark) {
		t.Fatalf("the login screen's page does not hold %s", screenMark)
	}
	for name, tc := range map[string]struct {
		answer http.HandlerFunc
		want   bool
	}{
		"the screen":   {func(w http.ResponseWriter, _ *http.Request) { w.Write(page) }, true},
		"another page": {func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<title>Shop</title>")) }, false},
		"an error": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			w.Write(page)
		}, false},
		"a redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://example.com/", http.StatusFound)
		}, false},
	} {
		srv := httptest.NewTLSServer(tc.answer)
		host := strings.TrimPrefix(srv.URL, "https://")
		s := NewWebScreen(outbound.Policy{AllowPrivate: true})
		s.client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
		if got := s.Shows(context.Background(), host); got != tc.want {
			t.Errorf("%s: Shows = %v, want %v", name, got, tc.want)
		}
		if NewWebScreen(outbound.Policy{}).Shows(context.Background(), host) {
			t.Errorf("%s: a private address was looked at", name)
		}
		srv.Close()
	}
}
