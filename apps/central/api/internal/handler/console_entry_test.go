package handler

import "testing"

// A console page signs in back to the address it is served at.
func TestCallbackFor(t *testing.T) {
	callbacks := []string{"https://admin.example.com/callback", "https://login.example.org/console/callback"}
	for _, tc := range []struct{ name, origin, self, want string }{
		{"the first address", "https://admin.example.com", "https://api.example.com", callbacks[0]},
		{"another address", "https://login.example.org", "https://api.example.com", callbacks[1]},
		{"a page that shares the API's origin", "", "https://login.example.org", callbacks[1]},
		{"an unknown page", "https://login.example.org.evil.example", "https://api.example.com", callbacks[0]},
	} {
		if got := callbackFor(callbacks, tc.origin, tc.self); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := callbackFor(nil, "", ""); got != "" {
		t.Errorf("without a callback: %q", got)
	}
}
