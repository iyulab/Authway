package outbound

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The check is made at connect time: a server on loopback is refused before
// any request is sent, and reached when private targets are allowed.
func TestClient_RefusesThisHostUnlessAllowed(t *testing.T) {
	hits := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer ts.Close()

	_, err := Policy{}.Client().Post(ts.URL, "application/json", nil)
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("expected ErrRefused, got %v", err)
	}
	if hits != 0 {
		t.Fatal("the request must not reach the server")
	}

	resp, err := Policy{AllowPrivate: true}.Client().Post(ts.URL, "application/json", nil)
	if err != nil {
		t.Fatalf("allowed client: %v", err)
	}
	resp.Body.Close()
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
}

// A redirect is the answer of the address given, not a way to send the call
// somewhere else.
func TestClient_DoesNotFollowRedirects(t *testing.T) {
	followed := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { followed = true }))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	resp, err := Policy{AllowPrivate: true}.Client().Post(redirect.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || followed {
		t.Fatalf("status %d, followed %v; want 307 and not followed", resp.StatusCode, followed)
	}
}
