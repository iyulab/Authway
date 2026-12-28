package logindomain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Site is the static site that serves the login screen, and the hosts it
// serves it at.
type Site interface {
	// Find returns how host stands at the site, or errNoSuchHost.
	Find(ctx context.Context, host string) (SiteHost, error)
	// Add has the site serve host.
	Add(ctx context.Context, host string) (SiteHost, error)
	// Retry has the site look at a host again that it could not serve.
	Retry(ctx context.Context, host string) (SiteHost, error)
	// Remove has the site stop serving host. A host it does not serve is no error.
	Remove(ctx context.Context, host string) error
}

// SiteHost is how a host stands at the site: pending until the host points at
// the site and has a certificate, then active; failed when the site gave up.
// Message is the site's reason for one that is not active.
type SiteHost struct {
	Status  string
	Message string
}

const (
	hostPending = "pending"
	hostActive  = "active"
	hostFailed  = "failed"
	// hostElsewhere is Hosting's, never the site's: the site does not serve
	// the host, and the login screen is there all the same.
	hostElsewhere = "elsewhere"
)

// errNoSuchHost: the site does not serve the host.
var errNoSuchHost = errors.New("the site has no such host")

// PagesSite is a Cloudflare Pages project.
type PagesSite struct {
	base   string
	token  string
	client *http.Client
}

// NewPagesSite returns the Pages project of account, reached with an API token
// that may edit Pages. apiURL "" is Cloudflare's.
func NewPagesSite(apiURL, account, project, token string) *PagesSite {
	if apiURL == "" {
		apiURL = "https://api.cloudflare.com/client/v4"
	}
	return &PagesSite{
		base:   strings.TrimRight(apiURL, "/") + "/accounts/" + url.PathEscape(account) + "/pages/projects/" + url.PathEscape(project) + "/domains",
		token:  token,
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

// pagesNoSuchDomain is the code of "the domain you have requested does not exist".
const pagesNoSuchDomain = 8000021

func (p *PagesSite) call(ctx context.Context, method, host string, body any) (SiteHost, error) {
	target := p.base
	if host != "" {
		target += "/" + url.PathEscape(host)
	}
	var payload io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return SiteHost{}, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return SiteHost{}, err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return SiteHost{}, fmt.Errorf("reach the login screen's hosting: %w", err)
	}
	defer resp.Body.Close()
	var answer struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result *struct {
			Status     string `json:"status"`
			Validation struct {
				Error string `json:"error_message"`
			} `json:"validation_data"`
			Verification struct {
				Error string `json:"error_message"`
			} `json:"verification_data"`
		} `json:"result"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer)
	// A project that does not exist is 404 too.
	if resp.StatusCode == http.StatusNotFound && len(answer.Errors) > 0 && answer.Errors[0].Code == pagesNoSuchDomain {
		return SiteHost{}, errNoSuchHost
	}
	if resp.StatusCode >= 300 || decodeErr != nil || !answer.Success {
		reason := resp.Status
		if len(answer.Errors) > 0 {
			reason = fmt.Sprintf("%s (%d)", answer.Errors[0].Message, answer.Errors[0].Code)
		}
		return SiteHost{}, fmt.Errorf("the login screen's hosting refused %s: %s", method, reason)
	}
	if answer.Result == nil {
		return SiteHost{Status: hostPending}, nil
	}
	message := answer.Result.Verification.Error
	if message == "" {
		message = answer.Result.Validation.Error
	}
	switch answer.Result.Status {
	case "active":
		return SiteHost{Status: hostActive}, nil
	case "initializing", "pending":
		return SiteHost{Status: hostPending, Message: message}, nil
	}
	// deactivated, blocked, error
	if message == "" {
		message = answer.Result.Status
	}
	return SiteHost{Status: hostFailed, Message: message}, nil
}

// Find implements Site.
func (p *PagesSite) Find(ctx context.Context, host string) (SiteHost, error) {
	return p.call(ctx, http.MethodGet, host, nil)
}

// Add implements Site.
func (p *PagesSite) Add(ctx context.Context, host string) (SiteHost, error) {
	return p.call(ctx, http.MethodPost, "", map[string]string{"name": host})
}

// Retry implements Site.
func (p *PagesSite) Retry(ctx context.Context, host string) (SiteHost, error) {
	return p.call(ctx, http.MethodPatch, host, nil)
}

// Remove implements Site.
func (p *PagesSite) Remove(ctx context.Context, host string) error {
	if _, err := p.call(ctx, http.MethodDelete, host, nil); err != nil && !errors.Is(err, errNoSuchHost) {
		return err
	}
	return nil
}
