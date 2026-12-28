package logindomain

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"time"

	"authway/apps/central/api/pkg/outbound"
)

// screenMark is in every build of the login screen (apps/branding/auth-ui,
// index.html).
var screenMark = []byte("<title>Authway Login</title>")

// Screen says whether a host shows the login screen now, wherever it is served
// from.
type Screen interface {
	Shows(ctx context.Context, host string) bool
}

// WebScreen looks at the host over HTTPS.
type WebScreen struct{ client *http.Client }

// NewWebScreen returns a WebScreen that calls only what policy allows: a
// tenant chose the host.
func NewWebScreen(policy outbound.Policy) *WebScreen {
	client := *policy.Client()
	client.Timeout = 5 * time.Second
	return &WebScreen{client: &client}
}

// Shows implements Screen. A host that does not answer, has no valid
// certificate or sends elsewhere shows nothing.
func (w *WebScreen) Shows(ctx context.Context, host string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/", nil)
	if err != nil {
		return false
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	page, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return err == nil && bytes.Contains(page, screenMark)
}
